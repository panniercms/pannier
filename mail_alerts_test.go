package pannier_test

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0035, phase 3: the backup connection, the alerts
// and the Domain check. They send only to fake SMTP servers, post only to
// httptest servers and read DNS only from a fake resolver.

// alertApp is mailApp, with the Pannier for its test hooks.
func alertApp(t *testing.T, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	vars := map[string]string{"MAIL_MAILER": "pannier", "PANNIER_MAIL_PRIVATE_HOSTS": "allow"}
	for k, v := range env {
		vars[k] = v
	}
	client, g := testkit.NewAppWith(t, nil, laravel.Options{Jobs: []any{testkit.SendJob{}}}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	return client, g
}

// usePrimary saves the fake on port (locked by MAIL_PORT) as the primary
// connection, without a sign-in.
func usePrimary(t *testing.T, client *laraveltest.Client, port int) {
	t.Helper()
	settings := testkit.SMTPSettings(port)
	settings["username"], settings["secret"] = "", ""
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")
}

// useBackup saves the fake on port as the backup connection. A fake's port
// is not one the admin may type, so the row is moved to it afterwards.
func useBackup(t *testing.T, client *laraveltest.Client, port int) {
	t.Helper()
	client.From("/admin/mail/backup").PutJSON("/admin/mail/backup", map[string]any{
		"kind": "smtp", "host": "127.0.0.1", "port": 2525, "encryption": "none", "auth": "none",
	}).AssertRedirect("/admin/mail/backup")
	if _, err := db.Table(mailsettings.ConnectionsTable).WhereEq("role", mailsettings.Backup).Update(client.Context(), db.Values{"port": port}); err != nil {
		t.Fatal(err)
	}
}

// hookServer is an alert webhook that records what it receives.
type hookServer struct {
	*httptest.Server
	mu    sync.Mutex
	texts []string
}

func newHook(t *testing.T, g *pannier.Pannier) *hookServer {
	h := &hookServer{}
	h.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		h.mu.Lock()
		h.texts = append(h.texts, body["text"])
		h.mu.Unlock()
	}))
	t.Cleanup(h.Close)
	pool := x509.NewCertPool()
	pool.AddCert(h.Certificate())
	g.SetMailAlertRoots(pool)
	return h
}

func (h *hookServer) received() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.texts...)
}

func send(ctx context.Context, to string) error {
	return mail.To(mail.Addr(to)).Send(ctx, mail.Message{Subject: "Hi", Text: "Hello"})
}

func alertState(t *testing.T, ctx context.Context, cause string) mailsettings.AlertState {
	t.Helper()
	states, err := mailsettings.AlertStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range states {
		if s.Cause == cause {
			return s
		}
	}
	return mailsettings.AlertState{}
}

func alertLogRows(t *testing.T, ctx context.Context, mailable string) []maillog.Entry {
	t.Helper()
	page, err := maillog.List(ctx, maillog.Query{Mailable: mailable})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func subjectOf(m fakesmtp.Received) string {
	for _, line := range strings.Split(m.Data, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "Subject: "); ok {
			return s
		}
	}
	return ""
}

// The primary is tried first, then the backup; the log says which sent
// it; the alert about the primary goes out through the backup, and when the
// primary works again one "sending works again" email goes through it.
func TestMailBackupTakesOverAndAlertsThroughIt(t *testing.T) {
	primary := &fakesmtp.Server{MailReply: "451 4.3.0 Try again later"}
	backup := &fakesmtp.Server{}
	pport, bport := primary.Start(t), backup.Start(t)
	client, _ := alertApp(t, testkit.OnPort(pport))
	ctx := client.Context()
	usePrimary(t, client, pport)
	useBackup(t, client, bport)

	if err := send(ctx, "reader@example.com"); err != nil {
		t.Fatalf("the backup did not take over: %v", err)
	}
	got := backup.Messages()
	if len(got) != 2 || got[0].To[0] != "reader@example.com" || got[0].From != "site@example.com" {
		t.Fatalf("the backup received %+v", got)
	}
	if got[1].To[0] != "ada@example.com" || !strings.Contains(subjectOf(got[1]), "main mail connection") {
		t.Fatalf("the alert was %+v (subject %q)", got[1], subjectOf(got[1]))
	}
	if len(primary.Messages()) != 0 {
		t.Fatal("the primary accepted something")
	}
	rows := alertLogRows(t, ctx, "")
	var sent, alerts int
	for _, r := range rows {
		switch r.Mailable {
		case mailsettings.AlertMailable:
			alerts++
		default:
			if r.Connection != "backup:smtp" || r.Status != maillog.Sent {
				t.Fatalf("the log row is %+v", r)
			}
			sent++
		}
	}
	if sent != 1 || alerts != 1 {
		t.Fatalf("the log has %d emails and %d alerts", sent, alerts)
	}
	if s := alertState(t, ctx, mailsettings.CauseFailover); !s.Open || s.Connection != mailsettings.Primary {
		t.Fatalf("the failover alert is %+v", s)
	}

	// In the admin: a notification, and the Alerts tab's count.
	items, err := db.Table(notifications.Table).WhereEq("kind", notifications.MailAlert).Count(ctx)
	if err != nil || items != 1 {
		t.Fatalf("mail.alert notifications: %d, %v", items, err)
	}
	client.Get("/admin/mail/alerts").AssertOK().AssertInertia("MailAlerts").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("openAlerts", float64(1)).Count("alerts.states", 1).Equals("alerts.backupSetUp", true).Etc()
	})

	// A second failure within the hour sends no second alert.
	if err := send(ctx, "reader@example.com"); err != nil {
		t.Fatal(err)
	}
	if n := len(backup.Messages()); n != 3 {
		t.Fatalf("the backup received %d emails, want 3 (no second alert)", n)
	}

	// The primary works again: one message that sending works, through
	// the primary, and the cause closes.
	primary.SetMailReply("")
	if err := send(ctx, "reader@example.com"); err != nil {
		t.Fatal(err)
	}
	got = primary.Messages()
	if len(got) != 2 || got[1].To[0] != "ada@example.com" || !strings.Contains(subjectOf(got[1]), "being sent again") {
		t.Fatalf("the primary received %+v", got)
	}
	if s := alertState(t, ctx, mailsettings.CauseFailover); s.Open || s.ResolvedAt == nil {
		t.Fatalf("the failover alert is still %+v", s)
	}
	if err := send(ctx, "reader@example.com"); err != nil {
		t.Fatal(err)
	}
	if n := len(primary.Messages()); n != 3 {
		t.Fatalf("a second success sent another message: %d", n)
	}
}

// The pair is permanent only when both connections refused for good, so
// the queue tries again otherwise.
func TestMailFailoverJoinsPermanence(t *testing.T) {
	primary := &fakesmtp.Server{MailReply: "550 5.7.1 Not allowed"}
	backup := &fakesmtp.Server{MailReply: "451 4.3.0 Try again later"}
	pport, bport := primary.Start(t), backup.Start(t)
	client, _ := alertApp(t, testkit.OnPort(pport))
	usePrimary(t, client, pport)
	useBackup(t, client, bport)

	res := client.Attempt(testkit.SendJob{To: "reader@example.com"})
	if res.Outcome != queue.Failed || !res.Retryable {
		t.Fatalf("a permanent and a temporary error gave %s (retryable %v), want a retry", res.Outcome, res.Retryable)
	}
	var failover *mailsettings.FailoverError
	if !errors.As(res.Err, &failover) {
		t.Fatalf("the error is %T %v", res.Err, res.Err)
	}
	backup.SetMailReply("554 5.7.1 Relay denied")
	if res := client.Attempt(testkit.SendJob{To: "reader@example.com"}); res.Outcome != queue.Failed || res.Retryable {
		t.Fatalf("two permanent errors gave %s (retryable %v), want it to stop", res.Outcome, res.Retryable)
	}
}

// When both connections fail there is no connection to alert through: the
// alert shows in the admin and at the webhook, and no alert email is even
// tried, so an alert cannot fail and raise another.
func TestMailAlertsDoNotLoopWhenBothConnectionsFail(t *testing.T) {
	primary := &fakesmtp.Server{MailReply: "550 5.7.1 Not allowed"}
	backup := &fakesmtp.Server{MailReply: "550 5.7.1 Not allowed"}
	pport, bport := primary.Start(t), backup.Start(t)
	client, g := alertApp(t, testkit.OnPort(pport))
	ctx := client.Context()
	hook := newHook(t, g)
	usePrimary(t, client, pport)
	useBackup(t, client, bport)
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{
		"alert_to": "ops@example.com", "alerts_on": true, "alert_webhook": hook.URL + "/services/T0K3N",
	}).AssertRedirect("/admin/mail/alerts")

	for range 3 {
		if err := send(ctx, "reader@example.com"); err == nil {
			t.Fatal("the email was sent")
		}
	}
	if rows := alertLogRows(t, ctx, mailsettings.AlertMailable); len(rows) != 0 {
		t.Fatalf("alert emails were tried: %+v", rows)
	}
	texts := hook.received()
	if len(texts) != 1 || !strings.Contains(texts[0], "could not be sent") || !strings.Contains(texts[0], "Both the main and the backup connection failed.") {
		t.Fatalf("the webhook received %q", texts)
	}
	s := alertState(t, ctx, mailsettings.CauseFailed)
	if !s.Open || s.Connection != mailsettings.AboutBoth || s.Total != 3 || s.Count != 2 {
		t.Fatalf("the alert is %+v", s)
	}
}

// At most one alert an hour per cause, carrying the count since the last;
// then one message when sending works again. Without a backup, no alert
// email is sent about the primary.
func TestMailAlertsAreThrottledAndRecover(t *testing.T) {
	primary := &fakesmtp.Server{MailReply: "550 5.7.1 Not allowed"}
	pport := primary.Start(t)
	client, g := alertApp(t, testkit.OnPort(pport))
	ctx := client.Context()
	hook := newHook(t, g)
	usePrimary(t, client, pport)
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{
		"alerts_on": true, "alert_webhook": hook.URL + "/services/T0K3N",
	}).AssertRedirect("/admin/mail/alerts")

	for range 3 {
		_ = send(ctx, "reader@example.com")
	}
	if texts := hook.received(); len(texts) != 1 || !strings.Contains(texts[0], "1 email from") {
		t.Fatalf("the webhook received %q, want one alert", texts)
	}
	client.Travel(61 * time.Minute)
	ctx = client.Context()
	_ = send(ctx, "reader@example.com")
	texts := hook.received()
	if len(texts) != 2 || !strings.Contains(texts[1], "3 emails could not be sent since the last alert") {
		t.Fatalf("the webhook received %q, want a second alert counting 3", texts)
	}
	if rows := alertLogRows(t, ctx, mailsettings.AlertMailable); len(rows) != 0 {
		t.Fatalf("an alert email went out without a backup: %+v", rows)
	}

	primary.SetMailReply("")
	if err := send(ctx, "reader@example.com"); err != nil {
		t.Fatal(err)
	}
	texts = hook.received()
	if len(texts) != 3 || !strings.Contains(texts[2], "being sent again") {
		t.Fatalf("the webhook received %q, want the recovery", texts)
	}
	for _, text := range texts {
		if strings.Contains(text, "T0K3N") {
			t.Fatal("the webhook's own URL was posted")
		}
	}
	// The recovery's email goes through the connection that worked.
	if got := primary.Messages(); len(got) != 2 || got[1].To[0] != "ada@example.com" {
		t.Fatalf("the primary received %+v", got)
	}
	if s := alertState(t, ctx, mailsettings.CauseFailed); s.Open {
		t.Fatalf("the alert is still open: %+v", s)
	}
}

// The alert settings: validated, the webhook a secret that never reaches
// the page or a version, and refused when private or not HTTPS.
func TestMailAlertSettings(t *testing.T) {
	client, _ := alertApp(t, map[string]string{"PANNIER_MAIL_PRIVATE_HOSTS": "no"})
	ctx := client.Context()
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{
		"alert_to": "ops@example.com\nnot an address", "alerts_on": true, "alert_webhook": "http://hooks.example.com/x",
	}).AssertUnprocessable().
		AssertJSONPath("errors.alert_to.0", "not an address is not a valid email address. Enter one address per line.").
		AssertJSONPath("errors.alert_webhook.0", "The webhook's address must start with https://.")
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{
		"alert_webhook": "https://10.0.0.8/hook",
	}).AssertUnprocessable().
		AssertJSONPath("errors.alert_webhook.0", "This address is private or on this server. Alerts go only to public addresses.")

	const hook = "https://hooks.example.com/services/T000/B000/SECRETTOKEN"
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{
		"alert_to": "Ops@Example.com, ops@example.com; noc@example.com", "alerts_on": false, "alert_webhook": hook,
	}).AssertRedirect("/admin/mail/alerts")
	res := client.Get("/admin/mail/alerts").AssertOK()
	if strings.Contains(res.Body, "SECRETTOKEN") {
		t.Fatal("the page holds the webhook's URL")
	}
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("alerts.to", "ops@example.com\nnoc@example.com").Equals("alerts.alertsOn", false).
			Equals("alerts.webhook", "set").Etc()
	})
	s, _ := mailsettings.Load(ctx, testkit.MailEnv(client))
	history, err := version.List(ctx, access.Mail, s.ID)
	if err != nil || len(history) == 0 {
		t.Fatalf("versions %v", err)
	}
	raw, _ := json.Marshal(history[0])
	if strings.Contains(string(raw), "SECRETTOKEN") || !testkit.ContainsAll(history[0].Changed, "alert_to", "alert_webhook", "alerts_on") {
		t.Fatalf("the version is %s", raw)
	}
	// Remove takes it away.
	client.From("/admin/mail/alerts").PutJSON("/admin/mail/alerts", map[string]any{"remove_webhook": true}).AssertRedirect("/admin/mail/alerts")
	client.Get("/admin/mail/alerts").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("alerts.webhook", "none").Etc()
	})
}

// The backup connection is versioned with its secret as "set", is used
// only while a primary exists, and its host may be private only with
// PANNIER_MAIL_PRIVATE_HOSTS=allow, even when MAIL_HOST sets the primary's.
func TestMailBackupSettings(t *testing.T) {
	client, _ := alertApp(t, map[string]string{"PANNIER_MAIL_PRIVATE_HOSTS": "no", "MAIL_HOST": "127.0.0.1"})
	ctx := client.Context()
	client.From("/admin/mail/backup").PutJSON("/admin/mail/backup", map[string]any{
		"kind": "smtp", "host": "10.1.2.3", "port": 587,
	}).AssertUnprocessable().AssertJSONPath("errors.host.0", "This address is private or on this server. Set MAIL_HOST in the server's environment to use it.")

	client.From("/admin/mail/backup").PutJSON("/admin/mail/backup", map[string]any{
		"kind": "postmark", "secret": "postmark-token-0123456789", "message_stream": "outbound",
	}).AssertRedirect("/admin/mail/backup")
	res := client.Get("/admin/mail/backup").AssertOK().AssertInertia("MailBackup")
	if strings.Contains(res.Body, "postmark-token-0123456789") {
		t.Fatal("the page holds the backup's token")
	}
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("backup.settings.kind", "postmark").Equals("backup.secret.state", "set").
			Equals("backup.secret.hint", "6789").Equals("backup.locked", map[string]any{}).Etc()
	})
	s, _ := mailsettings.Load(ctx, testkit.MailEnv(client))
	if s.Backup == nil || s.BackupSetUp(ctx) {
		t.Fatal("a backup without a primary counts as set up")
	}
	history, _ := version.List(ctx, access.Mail, s.ID)
	raw, _ := json.Marshal(history[0])
	if strings.Contains(string(raw), "postmark-token") || !testkit.ContainsAll(history[0].Changed, "backup_kind", "backup_postmark_token", "backup_message_stream") {
		t.Fatalf("the version is %s", raw)
	}
	// Removing it.
	client.From("/admin/mail/backup").PutJSON("/admin/mail/backup", map[string]any{"kind": ""}).AssertRedirect("/admin/mail/backup")
	if s, _ := mailsettings.Load(ctx, testkit.MailEnv(client)); s.Backup != nil {
		t.Fatal("the backup was not removed")
	}
}

// fakeResolver answers the Domain check from a map, never the network.
type fakeResolver map[string][]string

func (f fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if r, ok := f[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestMailDomainCheck(t *testing.T) {
	client, g := alertApp(t, nil)
	g.SetMailResolver(fakeResolver{
		"example.com":               {"v=spf1 include:spf.mtasv.net -all"},
		"s1._domainkey.example.com": {"v=DKIM1; k=rsa; p=MIGfMA0GCSqGSIb3DQEB"},
		"_dmarc.example.com":        {"v=DMARC1; p=none"},
	})
	client.From("/admin/mail").PutJSON("/admin/mail", map[string]any{
		"kind": "postmark", "secret": "postmark-token-0123456789", "from_address": "hello@example.com", "force_from": true,
	}).AssertRedirect("/admin/mail")
	client.Get("/admin/mail/domain").AssertOK().AssertInertia("MailDomain").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("domain.domain", "example.com").Equals("domain.kind", "postmark").Equals("domain.selector", "").Etc()
	})
	client.PostJSON("/admin/mail/domain/check", nil).AssertOK().
		AssertJSONPath("domain", "example.com").
		AssertJSONPath("checks.0.check", "spf").AssertJSONPath("checks.0.status", "ok").
		AssertJSONPath("checks.1.check", "dkim").AssertJSONPath("checks.1.code", "dkim.no_selector").
		AssertJSONPath("checks.2.check", "dmarc").AssertJSONPath("checks.2.status", "warn").
		AssertJSONPath("checks.2.text", "The DMARC record at _dmarc.example.com has the policy none: mailbox providers report failures but still deliver them.")

	client.From("/admin/mail/domain").PutJSON("/admin/mail/domain", map[string]any{"dkim_selector": "S1._domainkey.example.com"}).AssertRedirect("/admin/mail/domain")
	client.PostJSON("/admin/mail/domain/check", nil).AssertOK().
		AssertJSONPath("selector", "s1").AssertJSONPath("checks.1.status", "ok").
		AssertJSONPath("checks.1.name", "s1._domainkey.example.com")
	client.From("/admin/mail/domain").PutJSON("/admin/mail/domain", map[string]any{"dkim_selector": "bad selector!"}).
		AssertUnprocessable().AssertJSONPath("errors.dkim_selector.0", "Enter the selector only, such as s1 or google: letters, digits, hyphens and dots.")
}
