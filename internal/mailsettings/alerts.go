package mailsettings

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/netguard"
)

// Failure alerts (ADR 0035, section 6). An alert has a cause; the first
// failure of a cause after a success raises one at once, then at most one
// an hour carries the count since the last, and a send that succeeds
// afterwards closes the cause with one "sending works again" message.
//
// Alerts go out three ways, none of which can loop:
//
//   - in the admin, always: the pannier package turns them into
//     notifications (ADR 0042) and the home page's warnings;
//   - by email, only through the other connection: an alert about the
//     primary goes through the backup and one about the backup through the
//     primary; with no other connection, or when both failed, no email.
//     Alert emails are marked (AlertMailable): their own failure is logged
//     and raises nothing;
//   - by a Slack-style webhook, {"text": "…"}, whose failure is logged and
//     raises nothing.

// The causes of an alert.
const (
	// CauseFailed is an email that failed for good.
	CauseFailed = "failed"
	// CauseNotSent is an email not sent because mail is not set up, in
	// production.
	CauseNotSent = "not_sent"
	// CauseUnreadable is a saved secret that no key can read.
	CauseUnreadable = "unreadable"
	// CauseCap is the site's sending cap reached.
	CauseCap = "cap"
	// CauseFailover is the primary connection failing while the backup
	// sends.
	CauseFailover = "failover"
	// CauseRecovered is the message that sending works again.
	CauseRecovered = "recovered"
)

// Causes lists the causes of an alert, in the order the Alerts tab shows
// them.
var Causes = []string{CauseFailed, CauseFailover, CauseUnreadable, CauseNotSent, CauseCap}

// AlertMailable is the email log's name of an alert email.
const AlertMailable = brand.Slug + ".MailAlert"

// AlertEvery is the least time between two alerts of one cause.
const AlertEvery = time.Hour

// About says which connection an alert is about: the primary, the backup,
// both, or neither (the cap, mail not set up, an application's mailer).
const (
	AboutPrimary = Primary
	AboutBackup  = Backup
	AboutBoth    = "both"
	AboutNone    = ""
)

// AlertRecipient is a person an alert email goes to.
type AlertRecipient struct {
	Email, Name string
	// Language is their language tag; "" is the site's default.
	Language string
}

// Alert is one alert as the channels send it.
type Alert struct {
	Cause  string
	About  string
	Reason string
	// Count is how many failures it covers; Limit the sending cap's.
	Count int
	Limit int
}

// Alerts raises and delivers the alerts.
type Alerts struct {
	Transport *Transport
	// Recipients are the active users who may update the mail settings.
	Recipients func(ctx context.Context) ([]AlertRecipient, error)
	// Write renders a message in a language ("" is the site's default);
	// nil writes English.
	Write func(language string, m i18n.Message) string
	// Notify tells the admin (ADR 0042) about an alert; nil tells nobody.
	Notify func(ctx context.Context, a Alert)
	// Webhook posts to the alert webhook.
	Webhook *Webhook
	// Limit is the sending cap an hour, for the cap's alert.
	Limit int
	// URL is the Mail tool's address, for the email's button.
	URL func(ctx context.Context) string
	// Site names the site.
	Site func(ctx context.Context) string
}

// AlertState is the state of one cause, for the Alerts tab.
type AlertState struct {
	Cause      string     `json:"cause" db:"cause"`
	Connection string     `json:"connection" db:"connection"`
	Reason     string     `json:"reason" db:"reason"`
	Open       bool       `json:"open" db:"open"`
	Count      int        `json:"count" db:"count"`
	Total      int        `json:"total" db:"total"`
	OpenedAt   *time.Time `json:"openedAt" db:"opened_at"`
	AlertedAt  *time.Time `json:"alertedAt" db:"alerted_at"`
	ResolvedAt *time.Time `json:"resolvedAt" db:"resolved_at"`
	UpdatedAt  time.Time  `json:"updatedAt" db:"updated_at"`
}

var alertColumns = []string{"cause", "connection", "reason", "open", "count", "total", "opened_at", "alerted_at", "resolved_at", "updated_at"}

// AlertStates reads the state of every cause that was ever raised.
func AlertStates(ctx context.Context) ([]AlertState, error) {
	var rows []AlertState
	if err := db.Table(AlertsTable).Select(alertColumns...).OrderBy("cause").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].UpdatedAt = rows[i].UpdatedAt.UTC()
	}
	if rows == nil {
		rows = []AlertState{}
	}
	return rows, nil
}

// OpenAlerts counts the causes that are open, for the Mail tool's tab.
func OpenAlerts(ctx context.Context) (int, error) {
	return db.Table(AlertsTable).WhereEq("open", true).Count(ctx)
}

// roleOf is the role in an email log connection such as "backup:smtp".
func roleOf(connection string) string {
	role, _, _ := strings.Cut(connection, ":")
	return role
}

// Failed is told about an email that failed for good, through connection
// (the email log's, such as "primary:smtp"), for reason (one of
// FailureReasons).
func (a *Alerts) Failed(ctx context.Context, connection, reason string) {
	cause, about := CauseFailed, AboutNone
	switch roleOf(connection) {
	case Primary:
		about = AboutPrimary
	case Backup:
		// The backup is tried only after the primary failed.
		about = AboutBoth
	}
	if reason == FailedNotSetUp {
		s, err := Load(ctx, a.Transport.Env)
		if err != nil {
			reportAlert(ctx, err)
			return
		}
		switch {
		case s.Connection != nil && s.Connection.SecretState(ctx) == SecretUnreadable:
			cause = CauseUnreadable
		case a.Transport.Env.Production:
			cause = CauseNotSent
		default:
			// Outside production, mail not set up is a Home warning only.
			return
		}
	}
	a.raise(ctx, Alert{Cause: cause, About: about, Reason: reason})
}

// Cap is told that the sending cap was reached.
func (a *Alerts) Cap(ctx context.Context) {
	a.raise(ctx, Alert{Cause: CauseCap, About: AboutNone, Reason: "cap", Limit: a.Limit})
}

// FailedOver is told that the primary failed with err and the backup sent
// the email.
func (a *Alerts) FailedOver(ctx context.Context, err error) {
	cause := CauseFailover
	var notSetUp *NotSetUpError
	if errors.As(err, &notSetUp) && notSetUp.Unreadable {
		cause = CauseUnreadable
	}
	a.raise(ctx, Alert{Cause: cause, About: AboutPrimary, Reason: FailureReason(err)})
}

// Sent is told about an email sent through connection: it closes the
// causes that sending through it shows are over, and sends one "sending
// works again" message when any was open.
func (a *Alerts) Sent(ctx context.Context, connection string) {
	role := roleOf(connection)
	causes := []string{CauseFailed, CauseNotSent, CauseCap}
	if role == Primary {
		// Only the primary sending shows the primary works again.
		causes = append(causes, CauseFailover, CauseUnreadable)
	}
	resolved, err := a.resolve(ctx, causes)
	if err != nil {
		reportAlert(ctx, err)
		return
	}
	if len(resolved) == 0 {
		return
	}
	about := AboutNone
	if role == Primary || role == Backup {
		about = role
	}
	a.deliver(ctx, Alert{Cause: CauseRecovered, About: about})
}

// raise records a failure of al.Cause and delivers the alert when one is
// due: the first since the cause was closed, or an hour after the last.
func (a *Alerts) raise(ctx context.Context, al Alert) {
	due, count, err := a.record(ctx, al)
	if err != nil {
		reportAlert(ctx, err)
		return
	}
	if !due {
		return
	}
	al.Count = count
	a.deliver(ctx, al)
}

// record counts a failure and reports whether an alert is due, with the
// count it carries. Two servers that count at once are kept apart by the
// count they read: the update that loses is tried again.
func (a *Alerts) record(ctx context.Context, al Alert) (due bool, count int, err error) {
	if !alertsReady(ctx) {
		return false, 0, nil
	}
	for range 5 {
		now := date.Now(ctx).UTC().Truncate(time.Microsecond)
		var rows []AlertState
		if err := db.Table(AlertsTable).Select(alertColumns...).WhereEq("cause", al.Cause).GetInto(ctx, &rows); err != nil {
			return false, 0, err
		}
		if len(rows) == 0 {
			n, err := db.Table(AlertsTable).InsertOrIgnore(ctx, db.Values{
				"cause": al.Cause, "connection": al.About, "reason": clipText(al.Reason, 30), "open": true, "count": 0, "total": 1,
				"opened_at": now, "alerted_at": now, "updated_at": now,
			})
			if err != nil {
				return false, 0, err
			}
			if n == 1 {
				return true, 1, nil
			}
			continue // another server inserted it first
		}
		r := rows[0]
		values := db.Values{"connection": al.About, "reason": clipText(al.Reason, 30), "updated_at": now}
		switch {
		case !r.Open:
			values["open"], values["count"], values["total"] = true, 0, 1
			values["opened_at"], values["alerted_at"], values["resolved_at"] = now, now, nil
			due, count = true, 1
		case r.AlertedAt == nil || now.Sub(r.AlertedAt.UTC()) >= AlertEvery:
			values["count"], values["total"], values["alerted_at"] = 0, r.Total+1, now
			due, count = true, r.Count+1
		default:
			values["count"], values["total"] = r.Count+1, r.Total+1
		}
		n, err := db.Table(AlertsTable).WhereEq("cause", al.Cause).WhereEq("open", r.Open).WhereEq("total", r.Total).Update(ctx, values)
		if err != nil {
			return false, 0, err
		}
		if n == 1 {
			return due, count, nil
		}
	}
	return false, 0, errors.New("mail: the alert's state changed too often to record")
}

// resolve closes the open causes among causes and returns them.
func (a *Alerts) resolve(ctx context.Context, causes []string) ([]string, error) {
	if !alertsReady(ctx) {
		return nil, nil
	}
	var rows []AlertState
	if err := db.Table(AlertsTable).Select(alertColumns...).WhereEq("open", true).WhereIn("cause", causes).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	var resolved []string
	now := date.Now(ctx).UTC().Truncate(time.Microsecond)
	for _, r := range rows {
		n, err := db.Table(AlertsTable).WhereEq("cause", r.Cause).WhereEq("open", true).Update(ctx, db.Values{
			"open": false, "count": 0, "resolved_at": now, "updated_at": now,
		})
		if err != nil {
			return resolved, err
		}
		if n == 1 {
			resolved = append(resolved, r.Cause)
		}
	}
	return resolved, nil
}

// deliver sends an alert in the admin, by email through the other
// connection, and to the webhook. Each channel's failure is logged and
// raises nothing.
func (a *Alerts) deliver(ctx context.Context, al Alert) {
	if a.Notify != nil {
		a.Notify(ctx, al)
	}
	s, err := Load(ctx, a.Transport.Env)
	if err != nil {
		reportAlert(ctx, err)
		return
	}
	if hook, err := s.webhookURL(ctx); err != nil {
		slog.WarnContext(ctx, "pannier: the mail alert webhook's URL cannot be read with this server's key")
	} else if hook != "" && a.Webhook != nil {
		if err := a.Webhook.Post(ctx, hook, a.webhookText(ctx, al)); err != nil {
			slog.WarnContext(ctx, "pannier: the mail alert webhook failed", "cause", al.Cause, "error", err.Error())
		}
	}
	if !s.AlertsOn {
		return
	}
	conn, role := a.through(ctx, s, al)
	if conn == nil {
		return
	}
	if err := a.email(ctx, s, conn, role, al); err != nil {
		slog.WarnContext(ctx, "pannier: the mail alert email failed", "cause", al.Cause, "through", role, "error", err.Error())
	}
}

// through chooses the connection an alert email goes through: the other
// one than the alert is about, or, for "sending works again", the one that
// just worked. None when that connection is not set up, the alert is about
// both, or about the cap (an alert email would wait behind it).
func (a *Alerts) through(ctx context.Context, s Settings, al Alert) (*Connection, string) {
	if al.Cause == CauseRecovered {
		switch al.About {
		case AboutPrimary:
			if s.SetUp(ctx) {
				return s.Connection, Primary
			}
		case AboutBackup:
			if s.BackupSetUp(ctx) {
				return s.Backup, Backup
			}
		}
		return nil, ""
	}
	switch al.About {
	case AboutPrimary:
		if s.BackupSetUp(ctx) {
			return s.Backup, Backup
		}
	case AboutBackup:
		if s.SetUp(ctx) {
			return s.Connection, Primary
		}
	}
	return nil, ""
}

// AlertEmail is an alert email's content, every sentence already written
// in the recipient's language.
type AlertEmail struct {
	Subject string
	Heading string
	Before  []string
	Button  string
	URL     string
	After   []string
	Footer  string
}

// Build renders mails/alert.
func (e AlertEmail) Build(ctx context.Context) mail.Message {
	return mail.Message{Subject: e.Subject, View: brand.Slug + "::mails.alert", Data: e}
}

// email sends the alert to the recipients through conn, one email per
// language, each in the email log as an alert.
func (a *Alerts) email(ctx context.Context, s Settings, conn *Connection, role string, al Alert) error {
	byLanguage := map[string][]mail.Address{}
	var order []string
	seen := map[string]bool{}
	add := func(email, name, language string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" || seen[email] {
			return
		}
		seen[email] = true
		if _, ok := byLanguage[language]; !ok {
			order = append(order, language)
		}
		byLanguage[language] = append(byLanguage[language], mail.Address{Email: email, Name: name})
	}
	if a.Recipients != nil {
		people, err := a.Recipients(ctx)
		if err != nil {
			return err
		}
		for _, p := range people {
			add(p.Email, p.Name, p.Language)
		}
	}
	for _, addr := range s.AlertTo {
		add(addr, "", "")
	}
	transport, err := a.Transport.connect(ctx, conn, role, false, 0)
	if err != nil {
		return err
	}
	var errs []error
	for _, language := range order {
		content := a.content(ctx, language, al)
		to := byLanguage[language]
		m := mail.To(to[0])
		if len(to) > 1 {
			// One email; the others in Bcc, so no one sees the other
			// addresses.
			bcc := make([]mail.Recipient, 0, len(to)-1)
			for _, r := range to[1:] {
				bcc = append(bcc, r)
			}
			m = m.BCC(bcc...)
		}
		rendered, err := m.Render(ctx, content)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rendered = s.Sender(rendered, a.Transport.Env.DefaultFrom)
		sendCtx := maillog.WithOrigin(ctx, maillog.Origin{Mailable: AlertMailable})
		err = maillog.Send(sendCtx, role+":"+conn.Kind, rendered, func(ctx context.Context) error {
			return transport.Send(ctx, rendered)
		})
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Alerts) write(language string, m i18n.Message) string {
	if a.Write == nil {
		return i18n.English(m)
	}
	return a.Write(language, m)
}

func (a *Alerts) site(ctx context.Context) string {
	if a.Site == nil {
		return brand.Name
	}
	return a.Site(ctx)
}

// sentences are an alert's subject and paragraphs in language.
func (a *Alerts) sentences(ctx context.Context, language string, al Alert) (subject string, body []string) {
	w := func(key string, params ...any) string { return a.write(language, i18n.M(key, params...)) }
	site := a.site(ctx)
	code := al.Reason
	if !slices.Contains(FailureReasons, code) {
		code = FailedOther
	}
	reason := a.write(language, i18n.M("server.notification.mailReason."+code))
	count := max(al.Count, 1)
	switch al.Cause {
	case CauseFailed:
		subject = w("server.mail.alert.subject.failed", "count", count, "site", site)
		body = append(body, w("server.mail.alert.body.failed", "count", count, "reason", reason))
		if al.About == AboutBoth {
			body = append(body, w("server.mail.alert.body.both"))
		}
	case CauseNotSent:
		subject = w("server.mail.alert.subject.not_sent", "site", site)
		body = append(body, w("server.mail.alert.body.not_sent", "count", count))
	case CauseUnreadable:
		subject = w("server.mail.alert.subject.unreadable", "site", site)
		body = append(body, w("server.mail.alert.body.unreadable"))
	case CauseCap:
		subject = w("server.mail.alert.subject.cap", "site", site)
		body = append(body, w("server.mail.alert.body.cap", "count", max(al.Limit, 1)))
	case CauseFailover:
		subject = w("server.mail.alert.subject.failover", "site", site)
		body = append(body, w("server.mail.alert.body.failover", "count", count, "reason", reason))
	case CauseRecovered:
		subject = w("server.mail.alert.subject.recovered", "site", site)
		return subject, append(body, w("server.mail.alert.body.recovered"))
	}
	return subject, append(body, w("server.mail.alert.next"))
}

func (a *Alerts) content(ctx context.Context, language string, al Alert) AlertEmail {
	subject, body := a.sentences(ctx, language, al)
	e := AlertEmail{
		Subject: subject, Heading: subject, Before: body,
		Footer: a.write(language, i18n.M("server.mail.alert.footer", "site", a.site(ctx))),
	}
	if a.URL != nil {
		e.Button, e.URL = a.write(language, i18n.M("server.mail.alert.button")), a.URL(ctx)
	}
	return e
}

// webhookText is the webhook's message, in the site's default language.
func (a *Alerts) webhookText(ctx context.Context, al Alert) string {
	subject, body := a.sentences(ctx, "", al)
	text := subject + "\n" + strings.Join(body, " ")
	if a.URL != nil {
		if u := a.URL(ctx); u != "" {
			text += "\n" + u
		}
	}
	return text
}

// Webhook posts {"text": "…"} to an alert webhook: HTTPS to a public
// address, checked at dial time; redirects are not followed and the
// response is not read beyond its status (ADR 0035, section 8).
type Webhook struct {
	// AllowPrivate lets the URL reach private and loopback addresses
	// (PANNIER_MAIL_PRIVATE_HOSTS=allow); metadata addresses never.
	AllowPrivate bool
	// RootCAs replaces the system's certificate authorities, for tests.
	RootCAs *x509.CertPool
	// Timeout is the whole request's; 10 seconds when zero.
	Timeout time.Duration
}

// ErrWebhookRedirect is a webhook that answered with a redirect, which is
// not followed.
var ErrWebhookRedirect = errors.New("mail: the alert webhook answered with a redirect, which is not followed")

// Post sends text to rawURL.
func (w *Webhook) Post(ctx context.Context, rawURL, text string) error {
	if _, ok := checkWebhookURL(rawURL, w.AllowPrivate); !ok {
		return errors.New("mail: the alert webhook's URL is not an https:// URL to a public host")
	}
	timeout := w.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: netguard.Control(w.AllowPrivate)}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil, // a proxy would dial for us, past the guard
			DialContext:         dialer.DialContext,
			TLSClientConfig:     &tls.Config{RootCAs: w.RootCAs, MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: 5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", brand.Name+"-Mail-Alerts")
	res, err := client.Do(req)
	if err != nil {
		var guard *netguard.Error
		if errors.As(err, &guard) {
			return guard
		}
		// The URL holds a token: name the host only.
		return fmt.Errorf("mail: the alert webhook at %s could not be reached", hostOfURL(rawURL))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return ErrWebhookRedirect
	case res.StatusCode >= 400:
		return fmt.Errorf("mail: the alert webhook at %s answered HTTP %d", hostOfURL(rawURL), res.StatusCode)
	}
	return nil
}

func hostOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	return u.Hostname()
}

// checkWebhookURL reports whether raw may be the alert webhook: an
// https:// URL with a host, no user or password, at most 2000 characters,
// and not a private address typed as such unless allowPrivate (a name that
// resolves to one is refused when connecting).
func checkWebhookURL(raw string, allowPrivate bool) (i18n.Message, bool) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2000 || u.Host == "" || u.User != nil || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
		return i18n.M("server.mail.webhookInvalid"), false
	}
	if u.Scheme != "https" {
		return i18n.M("server.mail.webhookHTTPS"), false
	}
	host := u.Hostname()
	if addr, err := netip.ParseAddr(host); err == nil {
		if e := netguard.Check(addr, allowPrivate); e != nil {
			return i18n.M("server.mail.webhookPrivate"), false
		}
	} else if strings.EqualFold(host, "localhost") && !allowPrivate {
		return i18n.M("server.mail.webhookPrivate"), false
	}
	return i18n.Message{}, true
}

// alertsReady reports whether the alerts' table exists.
func alertsReady(ctx context.Context) bool { return audit.Ready(ctx, AlertsTable) }

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// reportAlert reports an alert's own error: it never stops an email.
func reportAlert(ctx context.Context, err error) {
	defer func() { _ = recover() }()
	laravel.Report(ctx, err)
}
