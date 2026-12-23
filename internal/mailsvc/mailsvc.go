// Package mailsvc holds Pannier's mail commands and checks (ADR 0035):
// pannier:mail (test, status, prune), pannier:reencrypt, and
// pannier:doctor's look at mail. The mailers, settings and log are in
// internal/mailsettings and internal/maillog; the root package registers
// them (mail.go).
package mailsvc

import (
	"context"
	"flag"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/webhooks"
)

// Status says which mailer sends the site's email and how (pannier:mail
// status, the Mail tool and pannier:doctor).
type Status struct {
	Mailer  string
	Managed bool
	// Settings are the pannier mailer's, with the environment over them.
	Settings mailsettings.Settings
	SetUp    bool
	Secret   string
}

// ReadStatus reads the status of the pannier mailer t.
func ReadStatus(ctx context.Context, t *mailsettings.Transport) (Status, error) {
	env := t.Env
	st := Status{Mailer: env.Mailer, Managed: env.Managed()}
	s, err := mailsettings.Load(ctx, env)
	if err != nil {
		return st, err
	}
	st.Settings, st.SetUp, st.Secret = s, s.SetUp(ctx), s.Connection.SecretState(ctx)
	if !st.Managed {
		st.SetUp = env.Mailer != "log"
	}
	return st, nil
}

// Command is pannier:mail: it sends a test email or says how mail is
// set up.
type Command struct {
	// Tester sends the test email through the pannier mailer.
	Tester *mailsettings.Tester
	to     string
}

func (*Command) Name() string { return brand.Slug + ":mail" }
func (*Command) Description() string {
	return "Send a test email (test --to you@example.com), show which mailer and connection send the site's email (status), or delete email log rows past their retention (prune)"
}

func (*Command) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "test, status or prune", Required: true}}
}

func (m *Command) Flags(flags *flag.FlagSet) {
	flags.StringVar(&m.to, "to", "", "test: the `address` to send the test email to")
}

func (m *Command) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 {
		return console.Usagef("give an action: %s:mail test --to you@example.com, or %s:mail status", brand.Slug, brand.Slug)
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	switch c.Args[0] {
	case "status":
		return m.status(ctx, c)
	case "prune":
		return m.prune(ctx, c)
	case "test":
		if m.to == "" {
			return console.Usagef("give the address to send to: %s:mail test --to you@example.com", brand.Slug)
		}
		res, err := m.Tester.Test(ctx, nil, m.to)
		if err != nil {
			return cli.Explain(c, err)
		}
		mailsettings.RecordTest(ctx, cli.SystemActor(cli.CommandLine), res)
		printTest(c, res)
		if !res.OK {
			return console.Exit(1)
		}
		return nil
	}
	return console.Usagef("unknown action %q: use test, status or prune", c.Args[0])
}

func (m *Command) status(ctx context.Context, c *console.Console) error {
	st, err := ReadStatus(ctx, m.Tester.Transport)
	if err != nil {
		return err
	}
	c.Linef("Default mailer: %s", st.Mailer)
	if !st.Managed {
		c.Linef("The application's code and environment decide how mail is sent; the admin's Mail tool is read-only.")
		return nil
	}
	s := st.Settings
	switch conn := s.Connection; {
	case conn == nil:
		c.Warn("No connection is set up.")
		if m.Tester.Transport.Env.Local {
			c.Line("In this local environment emails are written to the log.")
		} else {
			c.Line("Email is not sent until a connection is chosen in the admin's Mail tool.")
		}
	case conn.Kind == mailsettings.KindSMTP:
		port := conn.Port
		if port == 0 {
			port = conn.Encryption.DefaultPort()
		}
		c.Linef("Connection: SMTP at %s:%d, encryption %s, sign-in %s", conn.Host, port, orDefault(string(conn.Encryption), "starttls"), orDefault(string(conn.Auth), "auto"))
	default:
		c.Linef("Connection: %s", conn.Kind)
	}
	if s.Connection != nil {
		c.Linef("Password or key: %s", secretWords(st.Secret))
	}
	if s.FromAddress != "" {
		c.Linef("Sender: %s <%s>, always used: %v", s.FromName, s.FromAddress, s.ForceFrom)
	}
	if len(s.Locked) == 0 {
		c.Line("No field is set by the environment.")
		return nil
	}
	var fields []string
	for field, variable := range s.Locked {
		fields = append(fields, field+" ("+variable+")")
	}
	slices.Sort(fields)
	c.Linef("Set by the environment: %s", strings.Join(fields, ", "))
	return nil
}

func secretWords(state string) string {
	switch state {
	case mailsettings.SecretSet:
		return "saved, encrypted with APP_KEY"
	case mailsettings.SecretEnv:
		return "set by the environment"
	case mailsettings.SecretPreviousKey:
		return "saved, encrypted with a key of APP_PREVIOUS_KEYS (run " + brand.Slug + ":reencrypt)"
	case mailsettings.SecretUnreadable:
		return "saved, but no key of this server can read it: enter it again in the Mail tool"
	}
	return "none"
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// printTest prints a test's steps and conversation.
func printTest(c *console.Console, res mailsettings.TestResult) {
	for _, s := range res.Steps {
		mark := "✓"
		if !s.OK {
			mark = "✗"
		}
		line := mark + " " + s.Stage
		switch {
		case s.Stage == mailer.StageConnect && s.OK:
			line = fmt.Sprintf("%s Connected to %s (%s)", mark, s.Host, s.Address)
		case s.Stage == mailer.StageTLS && s.OK:
			line = fmt.Sprintf("%s Started %s", mark, s.TLSVersion)
			if s.CertExpires != nil {
				line += "; the certificate is valid until " + s.CertExpires.Format("2006-01-02")
			}
		case s.Stage == mailer.StageAuth && s.OK:
			line = fmt.Sprintf("%s Signed in as %s with %s", mark, s.Username, s.Mechanism)
		case s.Stage == mailer.StageRcpt && len(s.Refused) > 0:
			line = fmt.Sprintf("%s Refused: %s", mark, strings.Join(s.Refused, ", "))
		case s.Stage == mailer.StageData && s.OK:
			line = fmt.Sprintf("%s Sent the message (%d bytes)", mark, s.Size)
		case !s.OK:
			line = fmt.Sprintf("%s %s failed: %s", mark, s.Stage, strings.TrimSpace(fmt.Sprintf("%s %s %s", codeText(s.Code), s.Enhanced, s.Reply)))
		}
		c.Line(line)
	}
	if res.Status != 0 {
		c.Linef("The provider answered HTTP %d: %s", res.Status, res.Message)
	}
	switch {
	case res.OK:
		c.Success("The test email was sent.")
	case res.Advice == "not_set_up":
		c.Error("Mail is not set up: choose a connection in the admin's Mail tool, or set PANNIER_MAIL_CONNECTION.")
	case res.Advice == "unreadable":
		c.Error("The saved password or API key cannot be read with this server's key. Enter it again in the Mail tool.")
	default:
		c.Errorf("The test email was not sent: %s", res.Error)
	}
	if len(res.Conversation) > 0 {
		c.Line("")
		c.Line("The conversation:")
		for _, l := range res.Conversation {
			who := "S:"
			if l.Client {
				who = "C:"
			}
			c.Linef("  %s %s", who, l.Text)
		}
	}
}

func codeText(code int) string {
	if code == 0 {
		return ""
	}
	return fmt.Sprint(code)
}

// reencryptCommand encrypts again with the current APP_KEY every value
// Pannier encrypts: the mail settings' password or API key, the AI
// provider's key (ADR 0053), the webhooks' secrets and custom headers
// (ADR 0045), the TOTP secrets of people's authenticator apps (ADR 0038),
// and the imported calendars' addresses (ADR 0050).
type Reencrypt struct{}

func (*Reencrypt) Name() string { return brand.Slug + ":reencrypt" }
func (*Reencrypt) Description() string {
	return "Encrypt again with the current APP_KEY every value Pannier stores encrypted, after a key rotation"
}

func (*Reencrypt) Run(ctx context.Context, c *console.Console) error {
	moved, unreadable, err := mailsettings.Reencrypt(ctx)
	if err != nil {
		return err
	}
	hooksMoved, hooksUnreadable, err := webhooks.Reencrypt(ctx)
	if err != nil {
		return err
	}
	// TOTP secrets (ADR 0038, phase 2b).
	factorsMoved, factorsUnreadable, err := accounts.ReencryptFactors(ctx)
	if err != nil {
		return err
	}
	// The AI provider's key (ADR 0053).
	aiMoved, aiUnreadable, err := ai.Reencrypt(ctx)
	if err != nil {
		return err
	}
	if aiMoved {
		moved++
	}
	// The imported calendars' addresses (ADR 0050, calendar sync).
	calendarsMoved, calendarsUnreadable, err := calendar.Reencrypt(ctx)
	if err != nil {
		return err
	}
	c.Successf("Moved %d value(s) to the current key.", moved+hooksMoved+factorsMoved+calendarsMoved)
	if unreadable > 0 {
		c.Warnf("%d value(s) cannot be read with APP_KEY or APP_PREVIOUS_KEYS; enter them again in the Mail tool.", unreadable)
	}
	if hooksUnreadable > 0 {
		c.Warnf("%s cannot be read with APP_KEY or APP_PREVIOUS_KEYS; enter their URLs again, rotate their secrets and enter their headers again in Settings → Webhooks.", cli.Counted(hooksUnreadable, "webhook", "webhooks"))
	}
	if factorsUnreadable > 0 {
		c.Warnf("%s cannot be read with APP_KEY or APP_PREVIOUS_KEYS; those people sign in with a recovery code or a passkey and set it up again on Account, or an administrator removes it on Users.", cli.Counted(factorsUnreadable, "authenticator app secret", "authenticator app secrets"))
	}
	if aiUnreadable {
		c.Warnf("The AI provider key cannot be read with APP_KEY or APP_PREVIOUS_KEYS; enter it again in Settings → AI.")
	}
	if calendarsUnreadable > 0 {
		c.Warnf("%s cannot be read with APP_KEY or APP_PREVIOUS_KEYS; remove those calendars on Calendar sync and add them again.", cli.Counted(calendarsUnreadable, "imported calendar's address", "imported calendars' addresses"))
	}
	if unreadable > 0 || hooksUnreadable > 0 || factorsUnreadable > 0 || aiUnreadable || calendarsUnreadable > 0 {
		return console.Exit(1)
	}
	return nil
}

// Doctor is pannier:doctor's look at mail (ADR 0035, section 4): t is the
// pannier mailer, and tester sends through it.
func Doctor(e *doctor.Env, t *mailsettings.Transport, tester *mailsettings.Tester) []doctor.Result {
	if t == nil {
		return nil
	}
	env := t.Env
	var results []doctor.Result
	if env.CAFile != "" {
		if _, err := mailer.LoadCAFile(env.CAFile); err != nil {
			results = append(results, doctor.Fail("mail certificate authority", err.Error(), "point MAIL_CA_FILE at a readable PEM file"))
		}
	}
	if !env.Managed() {
		if env.Mailer == "log" && env.Production {
			return append(results, doctor.Fail("mail", "the default mailer is log, so email is written to the log instead of being sent",
				"set MAIL_MAILER=pannier and set mail up in the admin's Mail tool, or choose another mailer"))
		}
		return append(results, doctor.OK("mail", "sent through the %s mailer, set up in the application's code", env.Mailer))
	}
	if e.Reach() != nil {
		return results
	}
	st, err := ReadStatus(e.Ctx, t)
	if err != nil {
		return append(results, doctor.Warn("mail", "could not read the mail settings: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again"))
	}
	s := st.Settings
	switch {
	case s.Connection == nil && env.Production:
		results = append(results, doctor.Fail("mail", "no connection is set up, so no email is sent",
			"choose SMTP or Resend in the admin's Mail tool, or set PANNIER_MAIL_CONNECTION and its variables"))
	case s.Connection == nil:
		results = append(results, doctor.OK("mail", "not set up; in this environment emails are written to the log"))
	case st.Secret == mailsettings.SecretUnreadable:
		results = append(results, doctor.Warn("mail", "the saved password or API key cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so no email is sent",
			"enter it again in the admin's Mail tool"))
	case !st.SetUp:
		results = append(results, doctor.Warn("mail", "the "+s.Connection.Kind+" connection is missing a setting", "complete it in the admin's Mail tool"))
	default:
		results = append(results, doctor.OK("mail", "sent through %s", describeConnection(s.Connection)))
	}
	if st.Secret == mailsettings.SecretPreviousKey {
		results = append(results, doctor.Warn("mail key", "the saved password or API key needs a key of APP_PREVIOUS_KEYS",
			"run `"+brand.Slug+":reencrypt`, then remove the old key from APP_PREVIOUS_KEYS"))
	}
	if s.Connection != nil {
		if s.FromAddress == "" || strings.EqualFold(s.FromAddress, "hello@example.com") {
			results = append(results, doctor.Warn("mail sender", "emails are sent from Laravel Go's default address, hello@example.com",
				"set the sender in the admin's Mail tool, or MAIL_FROM_ADDRESS"))
		}
		if c := s.Connection; c.Kind == mailsettings.KindSMTP && c.Encryption == mailer.NoEncryption && !loopbackHost(c.Host) {
			results = append(results, doctor.Warn("mail encryption", "SMTP to "+c.Host+" is not encrypted, so emails cross the network in the clear",
				"choose STARTTLS or TLS, unless the relay is on a network you trust"))
		}
	}
	if c := s.Backup; c != nil {
		switch c.SecretState(e.Ctx) {
		case mailsettings.SecretUnreadable:
			results = append(results, doctor.Warn("mail backup", "the backup connection's password or API key cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so it cannot take over",
				"enter it again in the Mail tool's Backup connection tab"))
		case mailsettings.SecretPreviousKey:
			results = append(results, doctor.Warn("mail backup", "the backup connection's password or API key needs a key of APP_PREVIOUS_KEYS",
				"run `"+brand.Slug+":reencrypt`, then remove the old key from APP_PREVIOUS_KEYS"))
		}
		if s.Connection == nil {
			results = append(results, doctor.Warn("mail backup", "a backup connection is saved but no main connection, so it is not used",
				"choose the main connection in the admin's Mail tool"))
		}
	}
	switch s.WebhookState(e.Ctx) {
	case mailsettings.SecretUnreadable:
		results = append(results, doctor.Warn("mail alerts", "the alert webhook's URL cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so no alert reaches it",
			"enter it again in the Mail tool's Alerts tab"))
	case mailsettings.SecretPreviousKey:
		results = append(results, doctor.Warn("mail alerts", "the alert webhook's URL needs a key of APP_PREVIOUS_KEYS",
			"run `"+brand.Slug+":reencrypt`, then remove the old key from APP_PREVIOUS_KEYS"))
	}
	if e.Network && s.Connection != nil {
		results = append(results, checkDomain(e, tester)...)
	}
	if env.QueueConnection == "sync" && env.Production {
		results = append(results, doctor.Warn("mail queue", "QUEUE_CONNECTION is sync, so email is sent while the page waits and is not tried again",
			"use the database or redis queue connection and run a queue worker"))
	}
	return results
}

// checkDomain is pannier:doctor --network's Domain check (ADR 0035,
// section 6): the From domain's SPF, DKIM and DMARC records. Problems are
// warnings: the site still sends, but mailbox providers may file its
// email as spam.
func checkDomain(e *doctor.Env, tester *mailsettings.Tester) []doctor.Result {
	rep, err := tester.CheckDomain(e.Ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("mail domain", "could not read the mail settings: "+err.Error(), "")}
	}
	if rep.Domain == "" {
		return []doctor.Result{doctor.Warn("mail domain", "no From address is set, so its domain cannot be checked", "set the sender in the admin's Mail tool")}
	}
	fixes := map[string]string{
		"spf":   "publish one TXT record starting with v=spf1 at " + rep.Domain + " that names the servers that send for it, with at most 10 DNS lookups",
		"dkim":  "publish the DKIM key your provider gives you; for SMTP, type its selector in the Mail tool's Domain check",
		"dmarc": "publish a TXT record at _dmarc." + rep.Domain + ", such as v=DMARC1; p=none, then move to quarantine or reject",
	}
	var out []doctor.Result
	for _, c := range rep.Checks {
		name := "mail " + c.Check
		text := i18n.English(c.Message)
		switch c.Status {
		case mailsettings.DomainOK, mailsettings.DomainInfo:
			out = append(out, doctor.OK(name, "%s", text))
		default:
			out = append(out, doctor.Warn(name, text, fixes[c.Check]))
		}
	}
	return out
}

func describeConnection(c *mailsettings.Connection) string {
	if c.Kind != mailsettings.KindSMTP {
		return c.Kind
	}
	port := c.Port
	if port == 0 {
		port = c.Encryption.DefaultPort()
	}
	return fmt.Sprintf("SMTP at %s:%d", c.Host, port)
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// prune is pannier:mail prune.
func (m *Command) prune(ctx context.Context, c *console.Console) error {
	if !maillog.Ready(ctx) {
		c.Warnf("The email log's table does not exist yet: run `%s:migrate`.", brand.Slug)
		return nil
	}
	n, err := maillog.Prune(ctx, clock.Now(ctx), cli.SystemActor(cli.CommandLine))
	if err != nil {
		return err
	}
	c.Successf("Deleted %s past the log's retention.", cli.Counted(n, "email log row", "email log rows"))
	return nil
}
