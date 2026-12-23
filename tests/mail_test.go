package tests

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0035, phase 1: the mail settings, their secrets
// and locks, the pannier mailer, the Mail tool and the test email. They
// send only to the fake SMTP server in internal/fakesmtp.

// mailApp starts the application with the pannier mailer and the given
// environment, and signs Ada in as an administrator.
//
// A fake server's port is not one the admin may type, so tests that send
// to one set MAIL_PORT (see onPort).
func mailApp(t *testing.T, env map[string]string) *laraveltest.Client {
	t.Helper()
	vars := map[string]string{"MAIL_MAILER": "pannier", "PANNIER_MAIL_PRIVATE_HOSTS": "allow"}
	for k, v := range env {
		vars[k] = v
	}
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Jobs: []any{testkit.SendJob{}}}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	return client
}

func TestMailSettingsAreEncryptedAndVersionedWithoutTheSecret(t *testing.T) {
	client := mailApp(t, nil)
	ctx := client.Context()
	settings := testkit.SMTPSettings(2525)
	settings["host"] = "smtp.example.com"
	settings["encryption"] = "starttls"
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")

	var rows []struct {
		Secret string `db:"secret"`
	}
	if err := db.Table(mailsettings.ConnectionsTable).Select("secret").GetInto(ctx, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("connections: %v, %v", rows, err)
	}
	if rows[0].Secret == "" || strings.Contains(rows[0].Secret, testkit.MailPassword) {
		t.Fatalf("the password is stored as %q", rows[0].Secret)
	}
	if plain, err := crypt.DecryptString(ctx, rows[0].Secret); err != nil || plain != testkit.MailPassword {
		t.Fatalf("the stored password decrypts to %q, %v", plain, err)
	}

	s, err := mailsettings.Load(ctx, testkit.MailEnv(client))
	if err != nil {
		t.Fatal(err)
	}
	history, err := version.List(ctx, access.Mail, s.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("versions: %+v, %v", history, err)
	}
	v := history[0]
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), testkit.MailPassword) || strings.Contains(string(raw), rows[0].Secret) {
		t.Fatalf("the version holds the secret: %s", raw)
	}
	if secret, _ := v.Snapshot["smtp_password"].(map[string]any); secret["set"] != true {
		t.Fatalf("the snapshot says %v about the password", v.Snapshot["smtp_password"])
	}
	if v.Op != version.Created || v.ActorName != "Ada" || !testkit.ContainsAll(v.Changed, "host", "smtp_password", "from_address") {
		t.Fatalf("the version is %+v", v)
	}

	// The page gets that a password is saved, never the password.
	res := client.Get("/admin/mail").AssertOK().AssertInertia("Mail")
	if strings.Contains(res.Body, testkit.MailPassword) || strings.Contains(res.Body, rows[0].Secret) {
		t.Fatal("the page holds the secret")
	}
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.secret.state", "set").Equals("mail.secret.setBy", "Ada").
			Equals("mail.settings.host", "smtp.example.com").Etc()
	})

	// Saving with an empty secret keeps it; a change of host is a version.
	settings["secret"] = ""
	settings["host"] = "smtp2.example.com"
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")
	history, _ = version.List(ctx, access.Mail, s.ID)
	if len(history) != 2 || strings.Join(history[0].Changed, ",") != "host" {
		t.Fatalf("the second version is %+v", history[0])
	}
	if s, _ := mailsettings.Load(ctx, testkit.MailEnv(client)); s.Connection.SecretState(ctx) != mailsettings.SecretSet {
		t.Fatal("an empty secret did not keep the saved one")
	}

	// Activity shows the change to people who may read the mail settings.
	client.Get("/admin/activity").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("groups", func(groups []any) bool {
			raw, _ := json.Marshal(groups)
			return strings.Contains(string(raw), `"mail.updated"`) && !strings.Contains(string(raw), testkit.MailPassword)
		}).Etc()
	})
}

func TestMailSettingsAreValidated(t *testing.T) {
	client := mailApp(t, nil)
	client.From("/admin/mail").PutJSON("/admin/mail", map[string]any{
		"kind": "smtp", "host": "smtp://bad host", "port": 8025, "encryption": "maybe",
		"from_address": "not an address", "from_name": "Line\nbreak", "reply_to": "nope",
	}).AssertUnprocessable().
		AssertJSONPath("errors.host.0", "Enter a host name such as smtp.example.com, without a scheme or a port.").
		AssertJSONPath("errors.port.0", "Choose port 25, 465, 587 or 2525. Set MAIL_PORT in the server's environment to use another.").
		AssertJSONPath("errors.encryption.0", "Choose STARTTLS, TLS or no encryption.").
		AssertJSONPath("errors.from_address.0", "Enter a valid email address, such as hello@example.com.").
		AssertJSONPath("errors.from_name.0", "The name may not contain line breaks or control characters.").
		AssertJSONPath("errors.reply_to.0", "Enter a valid email address, such as hello@example.com.")
}

// Without PANNIER_MAIL_PRIVATE_HOSTS, the admin may not name a private
// address.
func TestMailSettingsRefusePrivateHosts(t *testing.T) {
	strict := mailApp(t, map[string]string{"PANNIER_MAIL_PRIVATE_HOSTS": "no"})
	strict.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(25)).AssertUnprocessable().
		AssertJSONPath("errors.host.0", "This address is private or on this server. Set MAIL_HOST in the server's environment to use it.")
}

func TestMailEnvironmentLocksFields(t *testing.T) {
	client := mailApp(t, map[string]string{
		"MAIL_HOST": "smtp.env.example", "MAIL_PASSWORD": "from-the-environment", "MAIL_PORT": "2525",
	})
	client.Get("/admin/mail").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.locked.host", "MAIL_HOST").Equals("mail.locked.smtp_password", "MAIL_PASSWORD").
			Equals("mail.locked.port", "MAIL_PORT").Missing("mail.locked.from_address").
			Equals("mail.settings.kind", "smtp").Equals("mail.settings.host", "smtp.env.example").
			Equals("mail.secret.state", "env").Etc()
	})
	res := client.Get("/admin/mail")
	if strings.Contains(res.Body, "from-the-environment") {
		t.Fatal("the page holds the environment's password")
	}
	// The admin cannot change a locked field; the rest is saved.
	settings := testkit.SMTPSettings(587)
	settings["host"] = "smtp.admin.example"
	settings["secret"] = ""
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")
	client.Get("/admin/mail").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.settings.host", "smtp.env.example").Equals("mail.settings.port", 2525).
			Equals("mail.settings.from_address", "site@example.com").Etc()
	})
}

func TestMailSubjectIsNotCoveredByEverything(t *testing.T) {
	client := mailApp(t, nil)
	ctx := client.Context()
	if _, err := accounts.CreateRole(ctx, console, accounts.RoleInput{
		Name: "everything", Label: "Everything",
		Permissions: map[string][]access.Action{access.AllCollections: access.Actions, access.Users: {access.Read}},
	}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user eve@example.com --role everything --password long-enough-password").AssertSuccessful()
	client.Post("/admin/logout", nil)
	eve, _ := accounts.FindUserByEmail(ctx, "eve@example.com")
	if d := (accounts.Authorizer{}).Decide(ctx, eve.Principal(), access.Read, access.Mail); d.Allowed {
		t.Fatal("* covers @mail")
	}
	// The Public role can never be given it.
	_, err := accounts.UpdateRole(ctx, console, "public", accounts.RoleInput{
		Label: "Public", Permissions: map[string][]access.Action{access.Mail: {access.Read}},
	})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || !strings.Contains(strings.Join(invalid.Errors.Messages("permissions"), " "), "mail settings") {
		t.Fatalf("got %v, want Public refused @mail", err)
	}
	// Only read, update and delete apply.
	role, err := accounts.CreateRole(ctx, console, accounts.RoleInput{
		Name: "postmaster", Label: "Postmaster", Permissions: map[string][]access.Action{access.Mail: access.Actions},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := role.Def().Permissions[access.Mail]; len(got) != 3 {
		t.Fatalf("@mail kept %v", got)
	}

	testkit.SignIn(client, "eve@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/mail").AssertForbidden()
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(25))
	client.PostJSON("/admin/mail/test", map[string]any{"to": "eve@example.com"}).AssertForbidden()
	if s, _ := mailsettings.Load(ctx, testkit.MailEnv(client)); s.Connection != nil {
		t.Fatal("a user without @mail changed the settings")
	}
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.tools.mail", false).Equals("mailWarning", nil).Etc()
	})
}

func TestThePannierMailerSendsThroughTheSettings(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	client := mailApp(t, testkit.OnPort(port))
	ctx := client.Context()

	// Not set up: nothing is sent, and the error is permanent.
	err := mail.To(mail.Addr("ada@example.com")).Send(ctx, mail.Message{Subject: "Hi", Text: "Hello"})
	if !mailsettings.IsNotSetUp(err) {
		t.Fatalf("got %v, want not set up", err)
	}
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mailWarning.reason", "none").Equals("pannier.tools.mail", true).Etc()
	})

	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	err = mail.To(mail.Addr("ada@example.com")).Send(ctx, mail.Message{
		From: mail.Addr("someone@elsewhere.example"), Subject: "Hi", Text: "Hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := fake.Messages()
	if len(got) != 1 || got[0].From != "site@example.com" || !strings.Contains(got[0].Data, "From: \"The Site\" <site@example.com>") {
		t.Fatalf("the sender was not forced: %+v", got)
	}
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mailWarning", nil).Etc()
	})
}

func TestMailJobsRetryTemporaryAndStopOnPermanentErrors(t *testing.T) {
	fake := &fakesmtp.Server{MailReply: "451 4.3.0 Try again later"}
	client := mailApp(t, testkit.OnPort(fake.Start(t)))

	settings := testkit.SMTPSettings(0)
	settings["username"], settings["secret"] = "", ""
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")
	res := client.Attempt(testkit.SendJob{To: "ada@example.com"})
	if res.Outcome != queue.Failed || !res.Retryable {
		t.Fatalf("a 4xx reply gave %s (retryable %v, %v), want a retry", res.Outcome, res.Retryable, res.Err)
	}

	fake.SetMailReply("550 5.7.1 Not allowed")
	if res := client.Attempt(testkit.SendJob{To: "ada@example.com"}); res.Outcome != queue.Failed || res.Retryable {
		t.Fatalf("a 5xx reply gave %s (retryable %v), want it to stop", res.Outcome, res.Retryable)
	}

	// Mail not set up stops at once too.
	settings["kind"] = ""
	client.From("/admin/mail").PutJSON("/admin/mail", settings).AssertRedirect("/admin/mail")
	if res := client.Attempt(testkit.SendJob{To: "ada@example.com"}); res.Outcome != queue.Failed || res.Retryable {
		t.Fatalf("mail not set up gave %s (retryable %v), want it to stop", res.Outcome, res.Retryable)
	}

	if mailsettings.JobOptions.Tries != 5 || len(mailsettings.JobOptions.Backoff) != 4 {
		t.Fatalf("job options %+v", mailsettings.JobOptions)
	}
}

func TestMailTestEmailShowsStepsWithoutSecrets(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	client := mailApp(t, testkit.OnPort(port))

	// The form's values, not saved: the test uses them.
	res := client.PostJSON("/admin/mail/test", map[string]any{"to": "ada@example.com", "settings": testkit.SMTPSettings(port)}).AssertOK().
		AssertJSONPath("ok", true).AssertJSONPath("kind", "smtp").AssertJSONPath("steps.0.stage", "connect")
	if strings.Contains(res.Body, testkit.MailPassword) {
		t.Fatalf("the result holds the password: %s", res.Body)
	}
	if !strings.Contains(res.Body, "AUTH PLAIN [hidden]") {
		t.Fatalf("the conversation is missing: %s", res.Body)
	}
	got := fake.Messages()
	if len(got) != 1 || !strings.Contains(got[0].Data, "test email from") {
		t.Fatalf("the server received %+v", got)
	}
	if s, _ := mailsettings.Load(client.Context(), testkit.MailEnv(client)); s.Connection != nil {
		t.Fatal("the test saved the settings")
	}

	// A wrong password: the plain-words advice, and no secret anywhere.
	wrong := testkit.SMTPSettings(port)
	wrong["secret"] = "not-the-password"
	client.PostJSON("/admin/mail/test", map[string]any{"to": "ada@example.com", "settings": wrong}).AssertOK().
		AssertJSONPath("ok", false).AssertJSONPath("advice", "auth").AssertJSONPath("code", 535)

	// Recorded without the recipient.
	tests := events(t, client, audit.MailTestSent)
	if len(tests) != 2 || tests[0].Outcome != audit.Failed || tests[1].Outcome != audit.OK || tests[0].Data["host"] != "127.0.0.1" {
		t.Fatalf("recorded %+v", tests)
	}
	raw, _ := json.Marshal(tests)
	if strings.Contains(string(raw), "ada@example.com") {
		t.Fatalf("the audit log holds the recipient: %s", raw)
	}

	// Ten an hour.
	for range 8 {
		client.PostJSON("/admin/mail/test", map[string]any{"to": "ada@example.com", "settings": testkit.SMTPSettings(port)}).AssertOK()
	}
	client.PostJSON("/admin/mail/test", map[string]any{"to": "ada@example.com", "settings": testkit.SMTPSettings(port)}).AssertStatus(429)
}

func TestMailPageWorksAfterTheKeyChanges(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	client := mailApp(t, nil)
	ctx := client.Context()
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(25)).AssertRedirect("/admin/mail")
	// As after a restore under another key.
	if _, err := db.Table(mailsettings.ConnectionsTable).Update(ctx, db.Values{"secret": other.EncryptString(testkit.MailPassword)}); err != nil {
		t.Fatal(err)
	}
	client.Get("/admin/mail").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.secret.state", "unreadable").Equals("mail.setUp", false).Etc()
	})
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mailWarning.reason", "unreadable").Etc()
	})
	err = mail.To(mail.Addr("ada@example.com")).Send(ctx, mail.Message{Subject: "Hi", Text: "Hello"})
	var notSetUp *mailsettings.NotSetUpError
	if !errors.As(err, &notSetUp) || !notSetUp.Unreadable || !notSetUp.Permanent() {
		t.Fatalf("got %v", err)
	}
}

// With the old key in APP_PREVIOUS_KEYS the secret is read, and
// pannier:reencrypt moves it to the current key.
func TestMailSecretMovesToTheNewKey(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	rotated := mailApp(t, map[string]string{"APP_PREVIOUS_KEYS": otherKey})
	rctx := rotated.Context()
	rotated.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(25)).AssertRedirect("/admin/mail")
	if _, err := db.Table(mailsettings.ConnectionsTable).Update(rctx, db.Values{"secret": other.EncryptString(testkit.MailPassword)}); err != nil {
		t.Fatal(err)
	}
	rotated.Get("/admin/mail").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.secret.state", "previous_key").Etc()
	})
	rotated.Command("pannier:reencrypt").AssertSuccessful().AssertErrorOutputContains("Moved 1 value(s)")
	rotated.Get("/admin/mail").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("mail.secret.state", "set").Etc()
	})
}

func TestMailCommands(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	client := mailApp(t, testkit.OnPort(port, "MAIL_FROM_ADDRESS", "env@example.com"))
	client.Command("pannier:mail status").AssertSuccessful().AssertErrorOutputContains("No connection is set up").
		AssertOutputContains("from_address (MAIL_FROM_ADDRESS)")
	client.Command("pannier:mail test --to ada@example.com").AssertFailed()

	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	out := client.Command("pannier:mail test --to ada@example.com").AssertSuccessful().
		AssertOutputContains("Signed in as hello@example.com with LOGIN").AssertOutputContains("C: AUTH LOGIN")
	if strings.Contains(out.Stdout, testkit.MailPassword) {
		t.Fatal("the command printed the password")
	}
	if got := fake.Messages(); len(got) != 1 || got[0].From != "env@example.com" {
		t.Fatalf("the server received %+v", got)
	}
	client.Command("pannier:mail status").AssertSuccessful().AssertOutputContains("SMTP at 127.0.0.1")
}
