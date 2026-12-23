package tests

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// The email log (ADR 0035, phase 2): statuses through retries to a final
// failure, events without addresses, the prune, erasure by address and by
// submission, the sending cap, and the Log tab.

// mailEvents collects pannier.MailSent and pannier.MailFailed.
type mailEvents struct {
	mu     sync.Mutex
	sent   []pannier.MailSent
	failed []pannier.MailFailed
}

func (m *mailEvents) listeners() []laravel.Listener {
	return []laravel.Listener{
		laravel.Listen(func(_ context.Context, e pannier.MailSent) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.sent = append(m.sent, e)
			return nil
		}),
		laravel.Listen(func(_ context.Context, e pannier.MailFailed) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.failed = append(m.failed, e)
			return nil
		}),
	}
}

// loggedMailApp is an application whose pannier mailer sends to a fake SMTP
// server, with a contact form and an admin signed in.
func loggedMailApp(t *testing.T, configure func(*pannier.Config), options laravel.Options, env ...string) (*laraveltest.Client, *fakesmtp.Server, *laraveltest.Client) {
	t.Helper()
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port, env...)
	vars["MAIL_MAILER"], vars["PANNIER_MAIL_PRIVATE_HOSTS"] = "pannier", "allow"
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		formSite(false)(cfg)
		if configure != nil {
			configure(cfg)
		}
	}, options, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	return client, fake, client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
}

// logRows are the log's rows, without the alert emails (ADR 0035, phase
// 3), which a success after a failure sends.
func logRows(t *testing.T, client *laraveltest.Client) []maillog.Entry {
	t.Helper()
	page, err := maillog.List(client.Context(), maillog.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var rows []maillog.Entry
	for _, e := range page.Items {
		if e.Mailable != mailsettings.AlertMailable {
			rows = append(rows, e)
		}
	}
	return rows
}

func TestTheEmailLogFollowsAnEmailThroughRetries(t *testing.T) {
	events := &mailEvents{}
	// A worker's queue, so a temporary refusal is tried again.
	client, fake, api := loggedMailApp(t, nil, laravel.Options{Listeners: events.listeners()}, "QUEUE_CONNECTION", "database")
	publishContact(t, api, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	var mails []struct {
		ID string `db:"id"`
	}
	if err := db.Table(store.SubmissionMailTable).Select("id").GetInto(client.Context(), &mails); err != nil || len(mails) != 1 {
		t.Fatalf("mail rows %v %v", mails, err)
	}
	job := pannier.SendSubmissionMail{ID: mails[0].ID}

	// A temporary refusal waits for another try, twice, on one row.
	fake.SetMailReply("451 4.3.0 Try again later")
	client.Attempt(job).AssertFailed()
	client.Attempt(job, queuetest.Number(2)).AssertFailed()
	rows := logRows(t, client)
	if len(rows) != 1 || rows[0].Status != maillog.Retrying || rows[0].Attempts != 2 || rows[0].Mailable != "pannier.SubmissionNotification" ||
		rows[0].Error == nil || !strings.Contains(*rows[0].Error, "451") || rows[0].Connection != "primary:smtp" {
		t.Fatalf("after two tries: %+v", rows)
	}
	if len(rows[0].Recipients) != 1 || rows[0].Recipients[0].Email != "team@example.com" {
		t.Fatalf("recipients %+v", rows[0].Recipients)
	}
	client.AssertDatabaseHas(maillog.RecipientsTable, db.Values{"log_id": rows[0].ID, "email": "team@example.com"})

	// The last try's Failed turns it failed, with a final MailFailed.
	if err := job.Failed(client.Context(), errors.New("451")); err != nil {
		t.Fatal(err)
	}
	if rows = logRows(t, client); rows[0].Status != maillog.Failed {
		t.Fatalf("after the last try: %+v", rows[0])
	}

	// Sent again and accepted: the same row.
	fake.SetMailReply("")
	client.Attempt(job).AssertSucceeded()
	rows = logRows(t, client)
	if len(rows) != 1 || rows[0].Status != maillog.Sent || rows[0].SentAt == nil || rows[0].Attempts != 3 {
		t.Fatalf("after sending: %+v", rows)
	}

	// The events say what happened, without an address or a subject.
	events.mu.Lock()
	defer events.mu.Unlock()
	// The success after a failure also sent the alert that sending works
	// again (ADR 0035, phase 3); it is not this email's.
	events.sent = slices.DeleteFunc(events.sent, func(e pannier.MailSent) bool { return e.Mailable == mailsettings.AlertMailable })
	if len(events.sent) != 1 || events.sent[0].ID != rows[0].ID || events.sent[0].Mailable != "pannier.SubmissionNotification" {
		t.Fatalf("sent events %+v", events.sent)
	}
	final := 0
	for _, e := range events.failed {
		if e.Final {
			final++
		}
	}
	if len(events.failed) != 3 || final != 1 || !events.failed[2].Final {
		t.Fatalf("failed events %+v", events.failed)
	}
	for _, e := range []any{events.sent, events.failed} {
		b, _ := json.Marshal(e)
		text := string(b)
		for _, f := range events.failed {
			text += f.Err.Error()
		}
		if strings.Contains(text, "@") || strings.Contains(text, "Contact") {
			t.Fatalf("an event holds an address or a subject: %s", text)
		}
	}
}

func TestTheEmailLogIsPrunedAndErasedWithAPerson(t *testing.T) {
	client, _, api := loggedMailApp(t, nil, laravel.Options{})
	publishContact(t, api, map[string]any{"send_confirmation": true})
	sub := client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"].(string)
	// A notification and the confirmation to ada@example.com.
	if rows := logRows(t, client); len(rows) != 2 {
		t.Fatalf("log rows %+v", rows)
	}
	// An email to the address that no submission explains, found by address.
	if _, err := pannier.From(client.Context()).System("Test").Mail().Test(client.Context(), "ada@example.com"); err != nil {
		t.Fatal(err)
	}

	admin := client.From("/admin/submissions")
	admin.PostJSON("/admin/submissions/person", map[string]any{"email": "ada@example.com"}).AssertOK().AssertJSONPath("mailLog", float64(2))
	admin.PostJSON("/admin/submissions/person/erase", map[string]any{"email": "ada@example.com", "ids": []string{sub}, "note": "Ticket 9"}).
		AssertOK().AssertJSONPath("other", float64(3))
	// The notification to the team went with its submission; the rest by
	// address.
	if rows := logRows(t, client); len(rows) != 0 {
		t.Fatalf("log rows after erasure %+v", rows)
	}
	client.AssertDatabaseCount(maillog.RecipientsTable, 0)

	// Retention: rows go after 30 days, recorded with the count.
	if _, err := pannier.From(client.Context()).System("Test").Mail().Test(client.Context(), "grace@example.com"); err != nil {
		t.Fatal(err)
	}
	client.Travel(29 * 24 * time.Hour)
	client.Command("pannier:mail prune").AssertSuccessful()
	if rows := logRows(t, client); len(rows) != 1 {
		t.Fatalf("pruned too early: %+v", rows)
	}
	client.Travel(2 * 24 * time.Hour)
	client.Command("pannier:mail prune").AssertSuccessful()
	if rows := logRows(t, client); len(rows) != 0 {
		t.Fatalf("not pruned: %+v", rows)
	}
	pruned := events(t, client, maillog.AuditPruned)
	if len(pruned) != 1 || pruned[0].Data["count"] != float64(1) {
		t.Fatalf("pruned events %+v", pruned)
	}
}

func TestTheSendingCapHoldsEmailsBack(t *testing.T) {
	client, fake, api := loggedMailApp(t, func(cfg *pannier.Config) { cfg.Mail.MaxPerHour = 1 }, laravel.Options{})
	publishContact(t, api, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	before := len(fake.Messages())
	client.WithIP("203.0.113.3").PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	if n := len(fake.Messages()); n != before {
		t.Fatalf("an email over the cap was sent: %d, then %d", before, n)
	}
	// On a worker it waits rather than fails.
	var mails []struct {
		ID string `db:"id"`
	}
	if err := db.Table(store.SubmissionMailTable).OrderByDesc("created_at").Select("id").GetInto(client.Context(), &mails); err != nil {
		t.Fatal(err)
	}
	client.Attempt(pannier.SendSubmissionMail{ID: mails[0].ID}).AssertReleased()
	client.Travel(time.Hour + time.Minute)
	client.Attempt(pannier.SendSubmissionMail{ID: mails[0].ID}).AssertSucceeded()
}

func TestTheLogTabAndSendAgain(t *testing.T) {
	client, fake, api := loggedMailApp(t, nil, laravel.Options{})
	publishContact(t, api, nil)
	fake.SetMailReply("550 5.7.1 Not allowed")
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	rows := logRows(t, client)
	if len(rows) != 1 || rows[0].Status != maillog.Failed {
		t.Fatalf("rows %+v", rows)
	}
	client.Get("/admin/mail/log?status=failed&recipient=TEAM@example.com").AssertOK()
	fake.SetMailReply("")
	client.From("/admin/mail/log").Post("/admin/mail/log/"+rows[0].ID+"/resend", nil).AssertRedirect("/admin/mail/log")
	if rows = logRows(t, client); rows[0].Status != maillog.Sent {
		t.Fatalf("after Send again: %+v", rows[0])
	}
	// Who sent it again is recorded once, as the Mail tool's action, not
	// also as the submission's.
	resent := events(t, client, audit.MailResent)
	if len(resent) != 1 || resent[0].Data["source"] != "submission" || resent[0].ActorKind != access.User {
		t.Fatalf("mail.resent = %+v", resent)
	}
	if again := events(t, client, audit.SubmissionMailResent); len(again) != 0 {
		t.Fatalf("submission.mail_resent = %+v; want none from the log", again)
	}
	client.From("/admin/mail/log").DeleteJSON("/admin/mail/log", map[string]any{"ids": []string{rows[0].ID}}).AssertRedirect("/admin/mail/log")
	if rows = logRows(t, client); len(rows) != 0 {
		t.Fatalf("not deleted: %+v", rows)
	}
	deleted := events(t, client, audit.MailLogDeleted)
	if len(deleted) != 1 || deleted[0].Data["count"] != float64(1) {
		t.Fatalf("mail.log_deleted = %+v", deleted)
	}
}

func TestLoggedWrapsAnyTransport(t *testing.T) {
	var sent []*mail.Email
	app := mail.Transport(transportFunc(func(_ context.Context, e *mail.Email) error {
		sent = append(sent, e)
		return nil
	}))
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Mailers: map[string]mail.Transport{"postal": mailer.Logged("postal", app)}},
		map[string]string{"MAIL_MAILER": "postal"})
	if err := mail.To(mail.Addr("Ada@Example.com")).Send(client.Context(), testMailable{}); err != nil {
		t.Fatal(err)
	}
	rows := logRows(t, client)
	if len(sent) != 1 || len(rows) != 1 || rows[0].Connection != "mailer:postal" || rows[0].Status != maillog.Sent || rows[0].Recipients[0].Email != "ada@example.com" {
		t.Fatalf("sent %d, rows %+v", len(sent), rows)
	}
	// The local API reads it, for @mail readers only.
	page, err := pannier.From(client.Context()).System("Dashboard").Mail().Log().Status(pannier.MailLogSent).Get(client.Context())
	if err != nil || page.Total != 1 {
		t.Fatalf("local API: %+v %v", page, err)
	}
	if _, err := pannier.From(client.Context()).Public().Mail().Log().Get(client.Context()); err == nil {
		t.Fatal("the Public role read the email log")
	}
}

type transportFunc func(ctx context.Context, e *mail.Email) error

func (f transportFunc) Send(ctx context.Context, e *mail.Email) error { return f(ctx, e) }

type testMailable struct{}

func (testMailable) Build(ctx context.Context) mail.Message {
	return mail.Message{Subject: "Hello", Text: "Hi"}
}

func TestProviderConnectionsFromTheAdmin(t *testing.T) {
	client := mailApp(t, nil)
	from := map[string]any{"from_address": "site@example.com", "force_from": true}
	with := func(m map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range from {
			out[k] = v
		}
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	page := client.From("/admin/mail")
	// Each provider's fields are checked.
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "mailgun", "secret": "key-0001", "domain": "not a domain", "region": "mars"})).
		AssertUnprocessable().AssertJSONPath("errors.domain.0", "Enter a domain name, such as mg.example.com.").
		AssertJSONPath("errors.region.0", "Choose the US or the EU region.")
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "ses", "region": "Europe", "access_key_id": "lower"})).
		AssertUnprocessable().AssertJSONPath("errors.region.0", "Enter an AWS region, such as eu-west-1.").
		AssertJSONPath("errors.access_key_id.0", "An access key ID has capital letters and digits only, such as AKIAIOSFODNN7EXAMPLE.")
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "postmark"})).AssertUnprocessable().
		AssertJSONPath("errors.postmark_token.0", "Enter the API key.")
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "app", "mailer": "postal"})).AssertUnprocessable().
		AssertJSONPath("errors.kind.0", `"app" is not a connection. Choose one from the list.`)

	// Saved, with the secret encrypted and never on the page.
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "mailgun", "secret": "mailgun-key-0001", "domain": "mg.example.com", "region": "eu"})).
		AssertRedirect("/admin/mail")
	body := client.Get("/admin/mail").AssertOK().Body
	if strings.Contains(body, "mailgun-key-0001") || !strings.Contains(body, "mg.example.com") {
		t.Fatal("the Mail page holds the key, or lacks the domain")
	}
	client.AssertDatabaseHas("pannier_mail_connections", db.Values{"kind": "mailgun", "host": "mg.example.com", "region": "eu"})
	client.AssertDatabaseMissing("pannier_mail_connections", db.Values{"secret": "mailgun-key-0001"})
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "ses", "region": "eu-west-1", "access_key_id": "AKIAIOSFODNN7EXAMPLE", "secret": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})).
		AssertRedirect("/admin/mail")
	page.PutJSON("/admin/mail", with(map[string]any{"kind": "postmark", "secret": "postmark-token-0001", "message_stream": "outbound"})).
		AssertRedirect("/admin/mail")
	client.AssertDatabaseHas("pannier_mail_connections", db.Values{"kind": "postmark", "host": "outbound"})
}

func TestTheAdminMayChooseAnOfferedMailer(t *testing.T) {
	var sent int
	app := transportFunc(func(context.Context, *mail.Email) error { sent++; return nil })
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) { cfg.Mail.Offer = []string{"postal"} },
		laravel.Options{Mailers: map[string]mail.Transport{"postal": app}},
		map[string]string{"MAIL_MAILER": "pannier"})
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", map[string]any{"kind": "app", "mailer": "postal", "from_address": "site@example.com", "force_from": true}).
		AssertRedirect("/admin/mail")
	if err := mail.To(mail.Addr("ada@example.com")).Send(client.Context(), testMailable{}); err != nil {
		t.Fatal(err)
	}
	rows := logRows(t, client)
	if sent != 1 || len(rows) != 1 || rows[0].Connection != "primary:app" || rows[0].FromAddress != "site@example.com" {
		t.Fatalf("sent %d, rows %+v", sent, rows)
	}
}

// The log mailer, Laravel Go's default while nothing is set up, delivers
// nothing: what it writes to the server's log is in the email log too, as
// logged rather than sent, and it is neither the last email sent nor a
// MailSent.
func TestTheLogMailerIsInTheEmailLogAsLogged(t *testing.T) {
	events := &mailEvents{}
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Listeners: events.listeners()}, map[string]string{"MAIL_MAILER": "log"})
	if err := mail.To(mail.Addr("ada@example.com")).Send(client.Context(), testMailable{}); err != nil {
		t.Fatal(err)
	}
	rows := logRows(t, client)
	if len(rows) != 1 || rows[0].Connection != "log" || rows[0].Status != pannier.MailLogLogged || rows[0].SentAt != nil {
		t.Fatalf("rows %+v", rows)
	}
	if last, err := maillog.LastSent(client.Context()); err != nil || !last.IsZero() {
		t.Fatalf("last sent %v, %v", last, err)
	}
	if len(events.sent) != 0 {
		t.Fatalf("MailSent: %+v", events.sent)
	}
	// The Log tab offers the status.
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/mail/log?status=logged").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("total", float64(1)).Equals("filters.status", "logged").Etc()
	})
}
