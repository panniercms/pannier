package tests

import (
	"encoding/json"
	"errors"
	"io"
	"mime/quotedprintable"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0038's phase 1b: invites and password reset on
// Pannier's own link table.

var linkPattern = regexp.MustCompile(`^(https?://[^/]+)(/admin/(invite|reset)/([A-Za-z0-9_-]{43}))$`)

// shownLink returns the path of the link a response flashed to copy, and
// checks it was built from base, the application's APP_URL.
func shownLink(t *testing.T, res *webtest.Response, base string) string {
	t.Helper()
	var link string
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.link", func(s string) bool { link = s; return linkPattern.MatchString(s) }).Etc()
	})
	m := linkPattern.FindStringSubmatch(link)
	if m == nil {
		t.Fatalf("no link was shown: %q", link)
	}
	if m[1] != base {
		t.Fatalf("the link %q was not built from APP_URL %q", link, base)
	}
	return m[2]
}

const testAppURL = "http://localhost"

// invite invites someone from an administrator's browser, with mail not set
// up, and returns the link's path.
func invite(t *testing.T, admin *laraveltest.Client, body map[string]any) string {
	t.Helper()
	return shownLink(t, admin.PostJSON("/admin/users/invites", body).AssertRedirectContains("/admin/users/invites/"), testAppURL)
}

// acceptInvite opens the link in a guest's browser and accepts it.
func acceptInvite(t *testing.T, guest *laraveltest.Client, path, name string) *webtest.Response {
	t.Helper()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/invite")
	return guest.PostJSON("/admin/invite", map[string]any{"name": name, "password": "long-enough-password"}).
		AssertRedirect("/admin/")
}

func secretOf(path string) string { return path[strings.LastIndex(path, "/")+1:] }

// assertNowhere fails when the secret is in an audit event or a version.
func assertNowhere(t *testing.T, client *laraveltest.Client, secret string) {
	t.Helper()
	events, err := audit.List(client.Context(), audit.Query{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	versions, err := version.Feed(client.Context(), version.FeedQuery{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{events, versions} {
		data, _ := json.Marshal(v)
		if strings.Contains(string(data), secret) {
			t.Fatalf("the link's secret is stored: %s", data)
		}
	}
	rows, err := db.Table(accounts.LinksTable).Pluck[string](client.Context(), "hash")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if strings.Contains(h, secret) {
			t.Fatal("the link table holds the secret")
		}
	}
}

func linkRow(t *testing.T, client *laraveltest.Client, email string) accounts.Link {
	t.Helper()
	l, err := model.Query[accounts.Link]().WhereEq("email", email).OrderByDesc("created_at").First(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestAnInviteIsShownOnceAndAcceptedOnce(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")

	res := ada.PostJSON("/admin/users/invites", map[string]any{"email": " Grace@Example.com ", "role": "editor", "name": "Grace"}).
		AssertRedirectContains("/admin/users/invites/").
		AssertProp("flash.status", "Invitation created for grace@example.com. Copy the link below and send it yourself.").
		AssertProp("selected.invite.email", "grace@example.com").AssertProp("status", "invited")
	path := shownLink(t, res, testAppURL)
	// Shown once: the next page has no link.
	ada.Get("/admin/users?status=invited").AssertProp("flash.link", "").
		AssertProp("statuses.1.name", "invited").AssertProp("statuses.1.count", float64(1)).
		AssertProp("invites.0.email", "grace@example.com").AssertProp("invites.0.invitedBy", "ada").
		AssertProp("invites.0.expired", false)

	// Opening the link changes nothing, and moves the secret out of the URL.
	guest := client.NewBrowser()
	for range 2 {
		guest.WithoutRedirects().Get(path).AssertRedirect("/admin/invite").
			AssertHeader("Referrer-Policy", "no-referrer").AssertHeader("Cache-Control", "no-store")
	}
	if l := linkRow(t, client, "grace@example.com"); l.UsedAt != nil {
		t.Fatal("opening the link spent it")
	}
	guest.Get("/admin/invite").AssertOK().AssertInertia("AcceptInvite").
		AssertProp("inviter", "ada").AssertProp("role", "Editor").AssertProp("email", "grace@example.com").
		AssertProp("name", "Grace").AssertHeader("Cache-Control", "no-store").AssertDontSee(secretOf(path))

	guest.PostJSON("/admin/invite", map[string]any{"name": "Grace Hopper", "password": "short"}).AssertInvalid("password")
	guest.PostJSON("/admin/invite", map[string]any{"name": "Grace Hopper", "password": "long-enough-password"}).
		AssertRedirect("/admin/").AssertProp("flash.status", "Welcome to Laravel.")
	guest.Get("/admin/").AssertOK().AssertAuthenticated()

	grace := mustUser(t, client, "grace@example.com")
	if grace.Role != "editor" || grace.Name != "Grace Hopper" {
		t.Fatalf("created %+v", grace)
	}
	// The version names the inviter; invite.accepted the new user.
	history, err := version.List(client.Context(), "pannier_users", grace.ID)
	if err != nil || len(history) != 1 || history[0].ActorName != "ada" {
		t.Fatalf("got %+v, %v; want one version by Ada", history, err)
	}
	accepted := events(t, client, audit.InviteAccepted)
	if len(accepted) != 1 || accepted[0].ActorID != grace.ID || accepted[0].Data["inviter"] != "ada" ||
		accepted[0].Data["link_id"] == nil || accepted[0].ChangesetID != history[0].ChangesetID {
		t.Fatalf("got %+v; want invite.accepted by Grace in the version's changeset", accepted)
	}
	if sent := events(t, client, audit.InviteSent); len(sent) != 1 || sent[0].Data["delivery"] != "shown" || sent[0].Data["role"] != "editor" {
		t.Fatalf("got %+v; want invite.sent", sent)
	}

	// Once: the link is spent, and says so without saying how.
	again := client.NewBrowser()
	again.Get(path).AssertStatus(http.StatusGone).AssertInertia("LinkExpired").
		AssertProp("message", "This link has expired or was already used. Ask for a new one.")
	if refused := events(t, client, audit.InviteRefused); len(refused) != 1 || refused[0].Data["reason"] != "used" {
		t.Fatalf("got %+v; want one invite.refused", refused)
	}
	again.Get(path).AssertStatus(http.StatusGone)
	if refused := events(t, client, audit.InviteRefused); len(refused) != 1 {
		t.Fatalf("got %d invite.refused; want them coalesced per hour", len(refused))
	}
	ada.Get("/admin/users?status=invited").AssertProp("statuses.1.count", float64(0))
	assertNowhere(t, client, secretOf(path))
}

func TestANewLinkReplacesTheOldOneAndRevokingEndsIt(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	first := invite(t, ada, map[string]any{"email": "grace@example.com", "role": "editor"})
	id := linkRow(t, client, "grace@example.com").ID

	second := shownLink(t, ada.PostJSON("/admin/users/invites/"+id+"/link", nil).
		AssertRedirect("/admin/users/invites/"+id), testAppURL)
	// Inviting the same address again also replaces the link.
	third := invite(t, ada, map[string]any{"email": "grace@example.com", "role": "viewer"})
	if linkRow(t, client, "grace@example.com").ID != id {
		t.Fatal("a second invite to the same address made a second row")
	}
	guest := client.NewBrowser()
	guest.Get(first).AssertStatus(http.StatusGone)
	guest.Get(second).AssertStatus(http.StatusGone)
	guest.WithoutRedirects().Get(third).AssertRedirect("/admin/invite")
	guest.Get("/admin/invite").AssertProp("role", "Viewer")

	// Re-sending by email needs mail.
	ada.From("/admin/users/invites/"+id).PostJSON("/admin/users/invites/"+id+"/resend", nil).
		AssertProp("flash.error", "Mail is not set up, so nothing can be emailed. Get a link to copy instead.")

	ada.DeleteJSON("/admin/users/invites/"+id, nil).AssertRedirect("/admin/users?status=invited").
		AssertProp("invites", []any{})
	guest.PostJSON("/admin/invite", map[string]any{"name": "Grace", "password": "long-enough-password"}).
		AssertStatus(http.StatusGone)
	if _, err := accounts.FindUserByEmail(client.Context(), "grace@example.com"); err == nil {
		t.Fatal("a revoked invite created a user")
	}
	if revoked := events(t, client, audit.InviteRevoked); len(revoked) != 1 || revoked[0].Data["reason"] != "revoked" {
		t.Fatalf("got %+v", revoked)
	}
	if resent := events(t, client, audit.InviteResent); len(resent) != 1 {
		t.Fatalf("got %d invite.resent, want 1", len(resent))
	}
}

func TestAnInviteExpires(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	path := invite(t, ada, map[string]any{"email": "grace@example.com", "role": "editor"})
	if _, err := db.Table(accounts.LinksTable).WhereEq("email", "grace@example.com").
		Update(client.Context(), db.Values{"expires_at": time.Now().UTC().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	client.NewBrowser().Get(path).AssertStatus(http.StatusGone)
	// Still listed, marked expired, so the inviter sees why nobody came.
	ada.Get("/admin/users?status=invited").AssertProp("invites.0.expired", true)
}

func TestAnInviteNeverGrantsMoreThanItsInviterMayNow(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	bob := browser(t, client, "bob@example.com", "admin")
	path := invite(t, bob, map[string]any{"email": "grace@example.com", "role": "admin"})

	// Bob is made an editor: his role no longer covers the invited one.
	setRole(t, client.Context(), "bob@example.com", "editor")
	guest := client.NewBrowser()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/invite")
	guest.Get("/admin/invite").AssertStatus(http.StatusGone).
		AssertProp("message", "This invitation is no longer valid. Ask for a new one.")
	guest.PostJSON("/admin/invite", map[string]any{"name": "Grace", "password": "long-enough-password"}).
		AssertStatus(http.StatusGone)
	if _, err := accounts.FindUserByEmail(client.Context(), "grace@example.com"); err == nil {
		t.Fatal("the invite of an inviter who was demoted created a user")
	}
	if refused := events(t, client, audit.InviteRefused); len(refused) != 1 || refused[0].Data["reason"] != "inviter" {
		t.Fatalf("got %+v", refused)
	}

	// Deactivating an inviter revokes the invites they sent.
	setRole(t, client.Context(), "bob@example.com", "admin")
	path = invite(t, bob, map[string]any{"email": "hedy@example.com", "role": "editor"})
	bobID := mustUser(t, client, "bob@example.com").ID
	ada.From("/admin/users/"+bobID).PostJSON("/admin/users/"+bobID+"/deactivate", nil).AssertRedirect("/admin/users/" + bobID)
	client.NewBrowser().Get(path).AssertStatus(http.StatusGone)
	revoked := events(t, client, audit.InviteRevoked)
	// Both of Bob's: Hedy's, and Grace's that his demotion had stopped.
	if len(revoked) != 2 || revoked[0].Data["reason"] != "deactivated" || revoked[0].ActorName != "Deactivation" {
		t.Fatalf("got %+v; want the invite revoked with the deactivation", revoked)
	}
}

func TestAnInviteRefusesAnAddressThatHasAnAccount(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	ada.PostJSON("/admin/users/invites", map[string]any{"email": "edith@example.com", "role": "editor"}).
		AssertInvalid("email").AssertJSONPath("errors.email.0", "Edith already has this address.")
	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful()
	ada.PostJSON("/admin/users/invites", map[string]any{"email": "edith@example.com", "role": "editor"}).
		AssertJSONPath("errors.email.0", "Edith already has this address, and is deactivated. Reactivate them instead.")
	ada.PostJSON("/admin/users/invites", map[string]any{"email": "not an address", "role": "editor"}).AssertInvalid("email")

	// Someone who signs up meanwhile takes the address: the invite stops.
	path := invite(t, ada, map[string]any{"email": "lin@example.com", "role": "editor"})
	client.Command("pannier:user lin@example.com --role viewer --password long-enough-password").AssertSuccessful()
	guest := client.NewBrowser()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/invite")
	guest.PostJSON("/admin/invite", map[string]any{"name": "Lin", "password": "long-enough-password"}).AssertStatus(http.StatusGone)
}

func TestAResetLinkSetsThePasswordAndEndsOtherSessions(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	laptop := client.NewBrowser()
	testkit.SignIn(laptop, "edith@example.com", "long-enough-password")
	laptop.Get("/admin/").AssertOK().AssertAuthenticated()

	page := "/admin/users/" + edith.ID
	path := shownLink(t, ada.From(page).PostJSON(page+"/reset-link", map[string]any{"delivery": "shown"}).
		AssertRedirect(page).AssertProp("flash.status", "Copy the reset link for Edith below and send it to them yourself."), testAppURL)
	if l := linkRow(t, client, "edith@example.com"); time.Until(l.ExpiresAt) < 23*time.Hour {
		t.Fatalf("a copied reset link works until %v, want 24 hours", l.ExpiresAt)
	}

	guest := client.NewBrowser()
	guest.WithoutRedirects().Get(path).AssertRedirect("/admin/reset").AssertHeader("Referrer-Policy", "no-referrer")
	guest.Get("/admin/reset").AssertOK().AssertInertia("ResetPassword").AssertProp("email", "edith@example.com")
	guest.PostJSON("/admin/reset", map[string]any{"password": "short"}).AssertInvalid("password")
	guest.PostJSON("/admin/reset", map[string]any{"password": "a-brand-new-password"}).AssertRedirect("/admin/")
	guest.Get("/admin/").AssertOK().AssertAuthenticated()

	// Laravel Go's password fingerprint ends the other session.
	laptop.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "long-enough-password").AssertUnprocessable()
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "a-brand-new-password").AssertRedirect("/admin/")

	history, _ := version.List(client.Context(), "pannier_users", edith.ID)
	if len(history[0].Changed) != 1 || history[0].Changed[0] != "password" || history[0].ActorID != edith.ID {
		t.Fatalf("latest version %+v; want a password change by Edith", history[0])
	}
	if got := events(t, client, audit.PasswordReset); len(got) != 1 || got[0].ActorID != edith.ID {
		t.Fatalf("got %+v", got)
	}
	if got := events(t, client, audit.PasswordResetLink); len(got) != 1 || got[0].ActorName != "ada" || got[0].Data["delivery"] != "shown" {
		t.Fatalf("got %+v", got)
	}
	client.NewBrowser().Get(path).AssertStatus(http.StatusGone)
	assertNowhere(t, client, secretOf(path))

	// Never for yourself, never for a deactivated user, never by email
	// without mail.
	me := "/admin/users/" + mustUser(t, client, "ada@example.com").ID
	ada.From(me).PostJSON(me+"/reset-link", map[string]any{"delivery": "shown"}).AssertProp("flash.link", "").
		AssertProp("flash.error", `To change your own password, use your Account page or "Forgot password?".`)
	ada.From(page).PostJSON(page+"/reset-link", map[string]any{"delivery": "mail"}).
		AssertProp("flash.error", "Mail is not set up, so nothing can be emailed. Get a link to copy instead.")

	// Changing the email address revokes a pending reset link.
	path = shownLink(t, ada.From(page).PostJSON(page+"/reset-link", nil), testAppURL)
	ada.From(page).PatchJSON(page, map[string]any{"name": "Edith", "email": "edith@example.org", "role": "editor"}).AssertRedirect(page)
	client.NewBrowser().Get(path).AssertStatus(http.StatusGone)

	client.Command("pannier:user edith@example.org --deactivate").AssertSuccessful()
	ada.From(page).PostJSON(page+"/reset-link", nil).
		AssertProp("flash.error", "Edith is deactivated, so no reset link is made. Reactivate them first.")
}

// Two tabs submitting the same link at once cannot both succeed.
func TestALinkWorksOnceUnderConcurrentSubmits(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:user edith@example.com --reset").AssertSuccessful().Stdout
	secret := secretOf(strings.TrimSpace(out[strings.Index(out, "http"):]))

	var wg sync.WaitGroup
	results := make([]error, 4)
	for i := range results {
		wg.Go(func() {
			_, results[i] = accounts.ResetPassword(db.Concurrent(client.Context()), secret, "another-long-password")
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		var refused *accounts.LinkRefusedError
		switch {
		case err == nil:
			ok++
		case !errors.As(err, &refused):
			t.Fatalf("a concurrent submit failed with %v, want a refusal", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d submits succeeded, want exactly 1 (%v)", ok, results)
	}
}

func TestLinksAreBuiltFromAppURLWhateverTheHost(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"APP_URL": "https://cms.example.com"})
	ada := browser(t, client, "ada@example.com", "admin")
	res := ada.WithHeader("Host", "evil.example").WithHeader("X-Forwarded-Host", "evil.example").
		PostJSON("/admin/users/invites", map[string]any{"email": "grace@example.com", "role": "editor"})
	shownLink(t, res, "https://cms.example.com")

	out := client.Command("pannier:user hedy@example.com --invite --role viewer").AssertSuccessful().Stdout
	if !strings.Contains(out, "https://cms.example.com/admin/invite/") {
		t.Fatalf("pannier:user --invite printed %q", out)
	}
	client.Command("pannier:user ada@example.com --reset").AssertSuccessful().AssertOutputContains("https://cms.example.com/admin/reset/")
	client.Command("pannier:user ada@example.com --invite").AssertFailed()
	client.Command("pannier:user nobody@example.com --reset").AssertFailed()
	client.Command("pannier:user hedy@example.com --invite --mail").AssertFailed().
		AssertErrorOutputContains("Mail is not set up")
}

func TestAccountLinksArePruned(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	invite(t, ada, map[string]any{"email": "old@example.com", "role": "editor"})
	invite(t, ada, map[string]any{"email": "new@example.com", "role": "editor"})
	if _, err := db.Table(accounts.LinksTable).WhereEq("email", "old@example.com").
		Update(client.Context(), db.Values{"expires_at": time.Now().UTC().Add(-31 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:accounts prune").AssertSuccessful().AssertErrorOutputContains("Deleted 1 link")
	if n, _ := db.Table(accounts.LinksTable).Count(client.Context()); n != 1 {
		t.Fatalf("%d links left, want 1", n)
	}
	if got := events(t, client, audit.LinksPruned); len(got) != 1 || got[0].Data["count"] != float64(1) {
		t.Fatalf("got %+v", got)
	}
}

func TestLinkPagesAreThrottled(t *testing.T) {
	client := newClient(t)
	guest := client.NewBrowser()
	unknown := "/admin/reset/" + strings.Repeat("a", 43)
	for range 10 {
		guest.Get(unknown).AssertStatus(http.StatusGone)
	}
	guest.Get(unknown).AssertStatus(http.StatusTooManyRequests)
	// A secret that names no link is not recorded.
	if got := events(t, client, audit.PasswordResetRefused); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// --- With mail -------------------------------------------------------------------

// mailClient is mailApp with mail set up on a fake server.
func mailClient(t *testing.T) (*laraveltest.Client, *fakesmtp.Server) {
	t.Helper()
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	client := mailApp(t, testkit.OnPort(port))
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	return client, fake
}

func messagesTo(fake *fakesmtp.Server, address string) []fakesmtp.Received {
	var out []fakesmtp.Received
	for _, m := range fake.Messages() {
		for _, to := range m.To {
			if strings.EqualFold(to, address) {
				out = append(out, m)
			}
		}
	}
	return out
}

// decoded undoes the quoted-printable encoding of an email's parts.
func decoded(data string) string {
	out, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(data)))
	if err != nil {
		return data
	}
	return string(out)
}

var mailedLink = regexp.MustCompile(`http://localhost(/admin/(invite|reset)/[A-Za-z0-9_-]{43})`)

func TestForgotPasswordAnswersTheSameForEveryAddress(t *testing.T) {
	client, fake := mailClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user dora@example.com --name Dora --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user dora@example.com --deactivate").AssertSuccessful()

	guest := client.NewBrowser()
	guest.Get("/admin/login").AssertProp("forgot", true)
	guest.Get("/admin/forgot-password").AssertOK().AssertInertia("ForgotPassword")
	const answer = "If this address belongs to an account, we've sent a link to it. It works for 60 minutes."
	for _, email := range []string{"edith@example.com", "nobody@example.com", "dora@example.com", "EDITH@example.com"} {
		guest.WithoutRedirects().From("/admin/forgot-password").
			PostJSON("/admin/forgot-password", map[string]any{"email": email}).AssertRedirect("/admin/forgot-password")
		guest.Get("/admin/forgot-password").AssertProp("flash.status", answer)
	}
	// One email: the second request for Edith was within the minute, and
	// nobody and the deactivated Dora get nothing.
	got := messagesTo(fake, "edith@example.com")
	if len(got) != 1 || len(fake.Messages()) != 1 {
		t.Fatalf("sent %d emails (%d to Edith), want 1", len(fake.Messages()), len(got))
	}
	data := decoded(got[0].Data)
	if !strings.Contains(data, "Reset your password") || !strings.Contains(data, "60 minutes") {
		t.Fatalf("the email: %s", data)
	}
	path := mailedLink.FindStringSubmatch(data)
	if path == nil {
		t.Fatalf("no link in the email: %s", got[0].Data)
	}
	if l := linkRow(t, client, "edith@example.com"); time.Until(l.ExpiresAt) > time.Hour {
		t.Fatalf("an emailed reset link works until %v, want 60 minutes", l.ExpiresAt)
	}
	requested := events(t, client, audit.PasswordResetRequested)
	if len(requested) != 3 {
		t.Fatalf("got %d password.reset_requested, want Edith twice and Dora once", len(requested))
	}
	for _, e := range requested {
		if e.ActorID != "" || (e.Data["title"] != "Edith" && e.Data["title"] != "Dora") {
			t.Fatalf("got %+v", e)
		}
	}
	all, _ := json.Marshal(requested)
	if strings.Contains(string(all), "nobody") {
		t.Fatal("an unknown address was stored")
	}

	// Resetting sends "Your password was changed".
	guest.WithoutRedirects().Get(path[1]).AssertRedirect("/admin/reset")
	guest.PostJSON("/admin/reset", map[string]any{"password": "a-brand-new-password"}).AssertRedirect("/admin/")
	if got := messagesTo(fake, "edith@example.com"); len(got) != 2 || !strings.Contains(decoded(got[1].Data), "Your password was changed") {
		t.Fatalf("got %d emails to Edith; want the notice", len(got))
	}

	// The limit per IP address answers 429 with Retry-After.
	other := client.NewBrowser()
	// Four requests above, six here: ten an hour.
	for range 6 {
		other.From("/admin/forgot-password").PostJSON("/admin/forgot-password", map[string]any{"email": "nobody@example.com"})
	}
	other.From("/admin/forgot-password").PostJSON("/admin/forgot-password", map[string]any{"email": "nobody@example.com"}).
		AssertStatus(http.StatusTooManyRequests).AssertHeader("Retry-After", "360")
}

func TestInvitesAndNoticesAreEmailedInTheRecipientsLanguage(t *testing.T) {
	client, fake := mailClient(t)
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{
		"email": "grace@example.com", "role": "editor", "language": "el",
	}).AssertRedirectContains("/admin/users/invites/").
		AssertProp("flash.status", "Invitation sent to grace@example.com. It works for 7 days.").AssertProp("flash.link", "")
	got := messagesTo(fake, "grace@example.com")
	if len(got) != 1 {
		t.Fatalf("sent %d invitations, want 1", len(got))
	}
	data := decoded(got[0].Data)
	if !strings.Contains(data, "Subject: =?") || strings.Contains(data, "invited you to") {
		t.Fatalf("the invitation is not in Greek: %s", data)
	}
	path := mailedLink.FindStringSubmatch(data)
	if path == nil {
		t.Fatalf("no link in the invitation: %s", data)
	}
	guest := client.NewBrowser()
	acceptInvite(t, guest, path[1], "Grace")
	grace := mustUser(t, client, "grace@example.com")
	if grace.Language == nil || *grace.Language != "el" {
		t.Fatalf("Grace's language: %v", grace.Language)
	}

	// Changing a password or address on Account tells the owner.
	guest.From("/admin/account").PatchJSON("/admin/account", map[string]any{
		"name": "Grace", "email": "grace@example.org", "password": "", "current_password": "long-enough-password",
	}).AssertRedirect("/admin/account")
	old := messagesTo(fake, "grace@example.com")
	if len(old) != 2 || !strings.Contains(decoded(old[1].Data), "g***@example.org") {
		t.Fatalf("the old address got %d emails; want the notice with the new address hidden", len(old))
	}

	// Deactivating with "Tell them by email".
	client.From("/admin/users/"+grace.ID).PostJSON("/admin/users/"+grace.ID+"/deactivate", map[string]any{"notify": true}).
		AssertRedirect("/admin/users/" + grace.ID)
	if got := messagesTo(fake, "grace@example.org"); len(got) != 1 {
		t.Fatalf("got %d emails to the new address; want the deactivation notice", len(got))
	}
	// Without it, nothing.
	client.Command("pannier:user hedy@example.com --role editor --password long-enough-password").AssertSuccessful()
	hedy := mustUser(t, client, "hedy@example.com")
	client.PostJSON("/admin/users/"+hedy.ID+"/deactivate", nil)
	if got := messagesTo(fake, "hedy@example.com"); len(got) != 0 {
		t.Fatalf("got %d emails; deactivating without the box sends none", len(got))
	}
}
