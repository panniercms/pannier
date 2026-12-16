package tests

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/mailer"
)

// These tests cover ADR 0042's phase 1b: accepted invitations, reset
// links used, and email that could not be sent, through a worker and on
// the sync queue connection.

// ofKind returns the user's rows of one kind, newest first.
func ofKind(t *testing.T, client *laraveltest.Client, user, kind string) []notifications.Item {
	t.Helper()
	var out []notifications.Item
	for _, it := range rows(t, client, user) {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	return out
}

// An accepted invitation tells the inviter, not the invitee; one made by a
// command tells nobody.
func TestAnAcceptedInviteNotifiesTheInviter(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	adaID := mustUser(t, client, "ada@example.com").ID
	makeUser(t, client, "bob@example.com", "Bob", "admin")
	bobID := mustUser(t, client, "bob@example.com").ID

	path := invite(t, ada, map[string]any{"email": "grace@example.com", "role": "editor", "name": "Grace"})
	acceptInvite(t, client.NewBrowser(), path, "Grace Hopper")
	grace := mustUser(t, client, "grace@example.com")

	got := ofKind(t, client, adaID, notifications.InviteAccepted)
	if len(got) != 1 {
		t.Fatalf("Ada has %d items, want 1", len(got))
	}
	it := got[0]
	if it.SubjectName() != access.Users || it.SubjectRecord() != grace.ID || it.ActorID == nil || *it.ActorID != grace.ID {
		t.Fatalf("item %+v", it)
	}
	if it.Values()["name"] != "Grace Hopper" || it.Values()["role"] != "Editor" {
		t.Fatalf("data %v", it.Values())
	}
	if n := len(rows(t, client, grace.ID)); n != 0 {
		t.Fatalf("the invitee has %d items", n)
	}
	if n := len(rows(t, client, bobID)); n != 0 {
		t.Fatalf("another administrator has %d items", n)
	}

	// The panel shows it, with a link to the new person.
	ada.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.kind", "invite.accepted").
		AssertJSONPath("items.0.text", "Grace Hopper accepted your invitation and joined as Editor.").
		AssertJSONPath("items.0.href", "/admin/users/"+grace.ID)

	// An invitation printed by pannier:user tells nobody.
	out := client.Command("pannier:user hedy@example.com --invite --role editor").AssertSuccessful()
	link := mailedLink.FindStringSubmatch(out.Stdout)
	if link == nil {
		t.Fatalf("no link in %s", out.Stdout)
	}
	acceptInvite(t, client.NewBrowser(), link[1], "Hedy")
	if n := len(ofKind(t, client, adaID, notifications.InviteAccepted)); n != 1 {
		t.Fatalf("Ada has %d items after a command's invitation, want still 1", n)
	}
}

// A reset link an administrator made tells them when it is used; one the
// person asked for with "Forgot password?" tells nobody.
func TestAResetLinkUsedNotifiesWhoMadeIt(t *testing.T) {
	client, fake := mailClient(t)
	adaID := mustUser(t, client, "ada@example.com").ID
	makeUser(t, client, "edith@example.com", "Edith", "editor")
	edith := mustUser(t, client, "edith@example.com")

	page := "/admin/users/" + edith.ID
	path := shownLink(t, client.From(page).PostJSON(page+"/reset-link", map[string]any{"delivery": "shown"}).AssertRedirect(page), testAppURL)
	guest := client.NewBrowser()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/reset")
	guest.PostJSON("/admin/reset", map[string]any{"password": "a-brand-new-password"}).AssertRedirect("/admin/")

	got := ofKind(t, client, adaID, notifications.ResetLinkUsed)
	if len(got) != 1 || got[0].SubjectRecord() != edith.ID || got[0].Values()["name"] != "Edith" {
		t.Fatalf("Ada has %+v", got)
	}
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.text", "Edith set a new password with the link you made.").
		AssertJSONPath("items.0.href", "/admin/users/"+edith.ID)
	if n := len(rows(t, client, edith.ID)); n != 0 {
		t.Fatalf("Edith has %d items", n)
	}

	// A maker who was deactivated meanwhile is told nothing.
	bob := browser(t, client, "bob@example.com", "admin")
	bobID := mustUser(t, client, "bob@example.com").ID
	path = shownLink(t, bob.From(page).PostJSON(page+"/reset-link", map[string]any{"delivery": "shown"}).AssertRedirect(page), testAppURL)
	client.Command("pannier:user bob@example.com --deactivate").AssertSuccessful()
	guest = client.NewBrowser()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/reset")
	guest.PostJSON("/admin/reset", map[string]any{"password": "yet-another-password"}).AssertRedirect("/admin/")
	if n := len(ofKind(t, client, bobID, notifications.ResetLinkUsed)); n != 0 {
		t.Fatalf("a deactivated maker has %d items", n)
	}

	// "Forgot password?": Edith did it herself.
	client.NewBrowser().PostJSON("/admin/forgot-password", map[string]any{"email": "edith@example.com"}).AssertRedirect("/admin/forgot-password")
	var m []string
	for _, msg := range messagesTo(fake, "edith@example.com") {
		if found := mailedLink.FindStringSubmatch(decoded(msg.Data)); found != nil {
			m = found
		}
	}
	if m == nil {
		t.Fatal("no reset link was emailed")
	}
	guest = client.NewBrowser()
	guest.WithoutRedirects().Get(m[1]).AssertRedirect("/admin/reset")
	guest.PostJSON("/admin/reset", map[string]any{"password": "another-new-password"}).AssertRedirect("/admin/")
	if n := len(ofKind(t, client, adaID, notifications.ResetLinkUsed)); n != 1 {
		t.Fatalf("Ada has %d items after a self-service reset, want still 1", n)
	}
	if n := len(rows(t, client, edith.ID)); n != 0 {
		t.Fatalf("Edith has %d items", n)
	}
}

// failingMail is mailClient with an editor, who may not touch the mail
// settings, and the server refusing every email for good.
func failingMail(t *testing.T, env map[string]string) (*laraveltest.Client, *fakesmtp.Server, string, string) {
	t.Helper()
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port)
	for k, v := range env {
		vars[k] = v
	}
	client := mailApp(t, vars)
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	makeUser(t, client, "edith@example.com", "Edith", "editor")
	fake.SetMailReply("550 5.7.1 Relaying denied for grace@example.com")
	return client, fake, mustUser(t, client, "ada@example.com").ID, mustUser(t, client, "edith@example.com").ID
}

// assertMailFailed checks the user's one mail.failed item: its count, and
// that it keeps a reason code only, never an address or the server's
// reply.
func assertMailFailed(t *testing.T, client *laraveltest.Client, user string, count int, reason string) {
	t.Helper()
	got := ofKind(t, client, user, notifications.MailFailed)
	if len(got) != 1 {
		t.Fatalf("%d mail.failed items, want 1", len(got))
	}
	it := got[0]
	if it.Count != count || it.SubjectName() != access.Mail || it.SubjectRecord() != "" || it.ActorKind != access.System {
		t.Fatalf("item %+v, want count %d", it, count)
	}
	data, _ := json.Marshal(it.Data.V)
	if string(data) != `{"reason":"`+reason+`"}` {
		t.Fatalf("data %s", data)
	}
	for _, leak := range []string{"@", "550", "Relaying"} {
		if strings.Contains(string(data), leak) || strings.Contains(it.ActorName, leak) {
			t.Fatalf("the item keeps %q: %s", leak, data)
		}
	}
}

// On the sync queue connection, which the reference app ships, each email
// that cannot be sent is one more on one item a day for each person who
// may update the mail settings: Pannier's notice jobs through their Failed
// method, the emails with a link through their call sites. Nobody else is
// told, and the change that sent the email stands.
func TestFailedEmailNotifiesOnSync(t *testing.T) {
	client, _, adaID, edithID := failingMail(t, nil)
	if !mailsettings.DeliveredOnSync(client.Context()) {
		t.Fatal("the test application does not deliver on sync")
	}

	// An invitation (laravel.mail.deliver) whose email is refused: the
	// invite is still made.
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{"email": "grace@example.com", "role": "editor"}).
		AssertRedirectContains("/admin/users/invites/")
	if _, err := accounts.FindInvite(client.Context(), linkRow(t, client, "grace@example.com").ID); err != nil {
		t.Fatalf("the invite was not kept: %v", err)
	}
	assertMailFailed(t, client, adaID, 1, mailsettings.FailedRefused)

	// A deactivation notice (a Pannier mail job).
	makeUser(t, client, "hedy@example.com", "Hedy", "editor")
	hedy := mustUser(t, client, "hedy@example.com")
	client.From("/admin/users/"+hedy.ID).PostJSON("/admin/users/"+hedy.ID+"/deactivate", map[string]any{"notify": true}).
		AssertRedirect("/admin/users/" + hedy.ID)
	if u := mustUser(t, client, "hedy@example.com"); u.Active() {
		t.Fatal("the deactivation did not stand")
	}
	assertMailFailed(t, client, adaID, 2, mailsettings.FailedRefused)

	if n := len(rows(t, client, edithID)); n != 0 {
		t.Fatalf("an editor has %d items", n)
	}
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.kind", "mail.failed").AssertJSONPath("items.0.tone", "danger").
		AssertJSONPath("items.0.href", "/admin/mail").
		AssertJSONPath("items.0.text", "2 emails could not be sent. The latest: the mail server refused the email.")

	// Once read, the next failure starts a new item.
	if _, err := notifications.MarkAllRead(client.Context(), adaID, notifications.All, client.Now()); err != nil {
		t.Fatal(err)
	}
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{"email": "lin@example.com", "role": "editor"}).
		AssertRedirectContains("/admin/users/invites/")
	if got := ofKind(t, client, adaID, notifications.MailFailed); len(got) != 2 || got[0].Count != 1 || got[0].ReadAt != nil {
		t.Fatalf("after reading, got %+v", got)
	}

	// A new day starts a new item too.
	client.Travel(24 * time.Hour)
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{"email": "mary@example.com", "role": "editor"}).
		AssertRedirectContains("/admin/users/invites/")
	if got := ofKind(t, client, adaID, notifications.MailFailed); len(got) != 3 || got[0].Count != 1 {
		t.Fatalf("on the next day, got %d items", len(got))
	}
}

// With a worker, an email with a link that fails for good is told through
// queue.JobFailed, and Pannier's notice jobs through their Failed method,
// once each. A temporary error that later succeeds tells nobody, and the
// Mail tool's test email never does.
func TestFailedEmailNotifiesThroughAWorker(t *testing.T) {
	client, fake, adaID, edithID := failingMail(t, map[string]string{"QUEUE_CONNECTION": "database"})
	ctx := client.Context()
	if err := queue.CreateTables(ctx); err != nil {
		t.Fatal(err)
	}
	if mailsettings.DeliveredOnSync(ctx) {
		t.Fatal("the test application delivers on sync")
	}
	work := func() { client.Command("queue:work --stop-when-empty").AssertSuccessful() }

	// Queued, not run: nothing yet.
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{"email": "grace@example.com", "role": "editor"}).
		AssertRedirectContains("/admin/users/invites/")
	if n := len(rows(t, client, adaID)); n != 0 {
		t.Fatalf("%d items before the worker ran", n)
	}
	work()
	assertMailFailed(t, client, adaID, 1, mailsettings.FailedRefused)

	makeUser(t, client, "hedy@example.com", "Hedy", "editor")
	hedy := mustUser(t, client, "hedy@example.com")
	client.From("/admin/users/"+hedy.ID).PostJSON("/admin/users/"+hedy.ID+"/deactivate", map[string]any{"notify": true}).
		AssertRedirect("/admin/users/" + hedy.ID)
	work()
	assertMailFailed(t, client, adaID, 2, mailsettings.FailedRefused)
	if n := len(rows(t, client, edithID)); n != 0 {
		t.Fatalf("an editor has %d items", n)
	}

	// A temporary refusal is tried again, and then the email goes.
	fake.SetMailReply("451 4.3.0 Try again later")
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{"email": "lin@example.com", "role": "editor"}).
		AssertRedirectContains("/admin/users/invites/")
	work()
	fake.SetMailReply("")
	client.Travel(2 * time.Minute)
	work()
	if got := messagesTo(fake, "lin@example.com"); len(got) != 1 {
		t.Fatalf("Lin got %d invitations after the retry, want 1", len(got))
	}
	assertMailFailed(t, client, adaID, 2, mailsettings.FailedRefused)

	// The Mail tool's test email is not a job, and tells nobody.
	fake.SetMailReply("550 5.7.1 Relaying denied")
	client.PostJSON("/admin/mail/test", map[string]any{"to": "ada@example.com"}).AssertOK().AssertJSONPath("ok", false)
	work()
	assertMailFailed(t, client, adaID, 2, mailsettings.FailedRefused)
}

// Each kind of failure has a reason the admin can say in words.
func TestMailFailureReasons(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&mailsettings.NotSetUpError{}, mailsettings.FailedNotSetUp},
		{&mail.RejectedError{Status: 422, Err: errors.New("bad sender")}, mailsettings.FailedRejected},
		{errors.New("boom"), mailsettings.FailedOther},
		{&mailer.SMTPError{Stage: mailer.StageConnect, Kind: mailer.KindUnreachable}, mailsettings.FailedUnreachable},
		{&mailer.SMTPError{Stage: mailer.StageTLS, Kind: mailer.KindCertificate}, mailsettings.FailedCertificate},
		{&mailer.SMTPError{Stage: mailer.StageAuth, Kind: mailer.KindReply, Code: 535}, mailsettings.FailedSignInRefused},
		{&mailer.SMTPError{Stage: mailer.StageRcpt, Kind: mailer.KindReply, Code: 550}, mailsettings.FailedRefused},
	} {
		if got := mailsettings.FailureReason(tc.err); got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.err, got, tc.want)
		}
	}
	for _, code := range mailsettings.FailureReasons {
		if !i18n.Has("server.notification.mailReason." + code) {
			t.Errorf("no English for the reason %s", code)
		}
	}
}
