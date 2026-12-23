package tests

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/passkeytest"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0038's phase 2a through the admin, with answers
// passkeytest builds in code: adding passkeys on Account after proving who
// you are, signing in with one, challenges used once, removing the
// password with two passkeys, and administrators removing a user's.

// The test application's APP_URL is http://localhost, so passkeys belong
// to "localhost" and answers must come from that origin.
const passkeyOrigin = testAppURL

// addPasskey adds a passkey for the signed-in user of client, as Account
// does, and returns its ID.
func addPasskey(t *testing.T, client *laraveltest.Client, a *passkeytest.Authenticator) string {
	t.Helper()
	options := client.From("/admin/account").PostJSON("/admin/account/passkeys/options", nil).AssertOK()
	answer, _, err := a.Create([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	res := client.From("/admin/account").PostJSON("/admin/account/passkeys", map[string]any{"credential": json.RawMessage(answer)}).AssertOK()
	id, _ := res.JSON[map[string]map[string]any]()["passkey"]["id"].(string)
	if id == "" {
		t.Fatalf("no passkey in %s", res.Body)
	}
	return id
}

// passkeySignIn signs in on the sign-in page of guest with a, and returns
// the answer it posted, for replaying.
func passkeySignIn(t *testing.T, guest *laraveltest.Client, a *passkeytest.Authenticator) (*webtest.Response, []byte) {
	t.Helper()
	options := guest.From("/admin/login").PostJSON("/admin/passkeys/options", map[string]any{"conditional": true}).AssertOK()
	answer, err := a.Get([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	return guest.From("/admin/login").PostJSON("/admin/passkeys/sign-in", map[string]any{"credential": json.RawMessage(answer)}), answer
}

func TestPasskeyAddedOnAccountSignsIn(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")

	client.Get("/admin/login").AssertRedirect("/admin/")
	page := client.Get("/admin/account").AssertOK().AssertProp("passkeys.available", true).AssertProp("passkeys.hasPassword", true)
	if page.Prop[any]("passkeys.confirmedUntil") == nil {
		t.Fatal("a fresh sign-in does not count as proving who you are")
	}

	a := passkeytest.New(passkeyOrigin)
	a.CounterStep = 1
	id := addPasskey(t, client, a)
	client.Get("/admin/account").AssertProp("passkeys.list.0.name", "iCloud Keychain").
		AssertProp("flash.status", "The passkey iCloud Keychain was added.")
	client.From("/admin/account").PatchJSON("/admin/account/passkeys/"+id, map[string]any{"name": "Work laptop"}).
		AssertRedirect("/admin/account")
	client.Get("/admin/account").AssertProp("passkeys.list.0.name", "Work laptop")

	// The sign-in page offers passkeys; a guest signs in with one.
	guest := client.NewBrowser()
	guest.Get("/admin/login").AssertOK().AssertProp("passkeys", true)
	res, answer := passkeySignIn(t, guest, a)
	res.AssertOK().AssertJSONPath("location", "/admin/")
	guest.Get("/admin/").AssertOK().AssertAuthenticated()

	signedIn := events(t, client, audit.SignedIn)
	last := signedIn[0]
	if last.ActorID != edith.ID || last.Data["method"] != "passkey" {
		t.Fatalf("got %+v, want Edith's sign-in with a passkey", last)
	}
	keys, _ := accounts.ListPasskeys(client.Context(), edith.ID)
	if keys[0].LastUsedAt == nil || keys[0].SignCount != 2 {
		t.Fatalf("got %+v, want the use and the counter recorded", keys[0])
	}

	// The same answer again is refused: its challenge was used.
	other := client.NewBrowser()
	other.From("/admin/login").PostJSON("/admin/passkeys/sign-in", map[string]any{"credential": json.RawMessage(answer)}).
		AssertUnprocessable().AssertJSONPath("message", "The passkey request expired or was already used. Try again.")
	other.Get("/admin/").AssertGuest()

	// Versions name the passkey: added, then renamed.
	history, err := version.List(client.Context(), "pannier_passkeys", id)
	if err != nil || len(history) != 2 || history[0].Op != version.Updated || history[0].Snapshot["name"] != "Work laptop" {
		t.Fatalf("got %+v, %v", history, err)
	}
	if _, ok := history[1].Snapshot["public_key"]; ok {
		t.Fatal("a passkey's version holds its public key")
	}
}

// An answer from another origin, a challenge older than 5 minutes, a
// deactivated user: each refused and recorded.
func TestPasskeySignInRefusals(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	a := passkeytest.New(passkeyOrigin)
	addPasskey(t, client, a)

	phish := *a
	phish.Origin = "https://pannier.example.net"
	res, _ := passkeySignIn(t, client.NewBrowser(), &phish)
	res.AssertUnprocessable()
	failed := events(t, client, audit.SignInFailed)
	if len(failed) != 1 || failed[0].Data["reason"] != "passkey" || failed[0].Data["passkey"] != accounts.PasskeyInvalid || failed[0].ActorID != edith.ID {
		t.Fatalf("got %+v, want one failed passkey sign-in naming Edith", failed)
	}

	// A challenge kept longer than 5 minutes is refused.
	late := client.NewBrowser()
	options := late.From("/admin/login").PostJSON("/admin/passkeys/options", nil).AssertOK()
	answer, err := a.Get([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	client.Travel(6 * time.Minute)
	late.From("/admin/login").PostJSON("/admin/passkeys/sign-in", map[string]any{"credential": json.RawMessage(answer)}).
		AssertUnprocessable()

	// A deactivated user's passkey works no more, and says so.
	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful()
	res, _ = passkeySignIn(t, client.NewBrowser(), a)
	res.AssertUnprocessable().AssertJSONPath("message", "This account is deactivated. Ask an administrator to reactivate it.")
	failed = events(t, client, audit.SignInFailed)
	if failed[0].Data["reason"] != "deactivated" || failed[0].Data["method"] != "passkey" {
		t.Fatalf("got %+v, want the deactivated sign-in recorded", failed[0])
	}
}

// Without a host name in APP_URL there are no passkeys.
func TestNoPasskeysOnAnIPAddress(t *testing.T) {
	ip, _ := testkit.NewAppWith(t, nil, laravelOptions(), map[string]string{"APP_URL": "http://127.0.0.1:8123"})
	ip.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	ip.Get("/admin/login").AssertProp("passkeys", false)
	ip.From("/admin/login").PostJSON("/admin/passkeys/options", nil).AssertNotFound()
}

// With cookie sessions the browser holds the challenge, so a saved cookie
// could bring it back; the cache store's claim refuses it the second time.
func TestPasskeyChallengeWorksOnceWithCookieSessions(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravelOptions(), map[string]string{"SESSION_DRIVER": "cookie", "SESSION_COOKIE": "pannier_session"})
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	a := passkeytest.New(passkeyOrigin)
	addPasskey(t, client, a)

	guest := client.NewBrowser()
	options := guest.From("/admin/login").PostJSON("/admin/passkeys/options", nil).AssertOK()
	saved := options.Cookie("pannier_session")
	if saved == nil {
		t.Fatal("no session cookie")
	}
	answer, err := a.Get([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	guest.From("/admin/login").PostJSON("/admin/passkeys/sign-in", map[string]any{"credential": json.RawMessage(answer)}).AssertOK()
	replay := client.NewBrowser().WithCookie("pannier_session", saved.Value)
	replay.From("/admin/login").PostJSON("/admin/passkeys/sign-in", map[string]any{"credential": json.RawMessage(answer)}).
		AssertUnprocessable()
	replay.Get("/admin/").AssertGuest()
}

// Adding a passkey needs proof of who you are in the last 5 minutes: a
// password or a passkey.
func TestAddingAPasskeyNeedsConfirmation(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	a := passkeytest.New(passkeyOrigin)
	addPasskey(t, client, a)

	client.Travel(6 * time.Minute)
	client.From("/admin/account").PostJSON("/admin/account/passkeys/options", nil).
		AssertForbidden().AssertJSONPath("confirm", true)
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "wrong-password-here"}).
		AssertUnprocessable()
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "long-enough-password"}).AssertOK()
	addPasskey(t, client, passkeytest.New(passkeyOrigin))

	// With a passkey.
	client.Travel(6 * time.Minute)
	options := client.From("/admin/account").PostJSON("/admin/account/confirm/options", nil).AssertOK()
	answer, err := a.Get([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"credential": json.RawMessage(answer)}).AssertOK()
	client.From("/admin/account").PostJSON("/admin/account/passkeys/options", nil).AssertOK()
}

// Two passkeys let you remove your password; then you keep two, sign in
// with them only, and "Forgot password?" or a reset link gives you a
// password back.
func TestRemovingThePassword(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	laptop := passkeytest.New(passkeyOrigin)
	first := addPasskey(t, client, laptop)

	client.From("/admin/account").Delete("/admin/account/password").AssertRedirect("/admin/account").
		AssertProp("flash.error", "Add at least 2 passkeys before you remove your password, so one lost device cannot lock you out.")

	phone := passkeytest.New(passkeyOrigin)
	phone.Synced = true
	second := addPasskey(t, client, phone)
	other := client.NewBrowser()
	testkit.SignIn(other, "edith@example.com", "long-enough-password")

	client.From("/admin/account").Delete("/admin/account/password").AssertRedirect("/admin/account").
		AssertProp("flash.status", "Your password was removed. Sign in with a passkey from now on.")
	client.Get("/admin/account").AssertOK().AssertAuthenticated().AssertProp("passkeys.hasPassword", false)
	// Like any password change, it ends the other sessions.
	other.Get("/admin/").AssertGuest()
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "long-enough-password").AssertInvalid("signIn")

	history, _ := version.List(client.Context(), "pannier_users", edith.ID)
	if !slices.Equal(history[0].Changed, []string{"password"}) || history[0].Snapshot["password"] != false {
		t.Fatalf("got %+v, want a version naming the password", history[0])
	}

	// Two passkeys and no password: neither can go.
	client.From("/admin/account").Delete("/admin/account/passkeys/"+first).AssertRedirect("/admin/account").
		AssertProp("passkeys.list.1.id", second).
		AssertProp("flash.error", "You have no password, so you need at least 2 passkeys. Add another one or set a password first.")

	// Changing the address needs a passkey's proof now, not a password.
	client.Travel(6 * time.Minute)
	client.From("/admin/account").PatchJSON("/admin/account", map[string]any{"name": "Edith", "email": "edith@example.org", "current_password": "long-enough-password"}).
		AssertInvalid("current_password")
	options := client.From("/admin/account").PostJSON("/admin/account/confirm/options", nil).AssertOK()
	answer, err := phone.Get([]byte(options.Body))
	if err != nil {
		t.Fatal(err)
	}
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"credential": json.RawMessage(answer)}).AssertOK()
	client.From("/admin/account").PatchJSON("/admin/account", map[string]any{"name": "Edith", "email": "edith@example.org"}).
		AssertRedirect("/admin/account")

	// She signs in with the phone; an administrator's reset link gives her a
	// password back.
	res, _ := passkeySignIn(t, client.NewBrowser(), phone)
	res.AssertOK()
	client.Command("pannier:user edith@example.org --reset").AssertSuccessful()
	if mustUser(t, client, "edith@example.org").HasPassword() {
		t.Fatal("a reset link set a password before it was used")
	}
}

// An administrator whose role covers the user's removes their passkey (a
// lost device), within the same rule; one whose role does not, cannot.
func TestAdministratorsRemoveAUsersPasskeys(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user vera@example.com --name Vera --role viewer --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	ada := mustUser(t, client, "ada@example.com")

	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	id := addPasskey(t, client, passkeytest.New(passkeyOrigin))
	client.From("/admin/account").Post("/admin/logout", nil)

	viewer := client.NewBrowser()
	testkit.SignIn(viewer, "vera@example.com", "long-enough-password")
	viewer.From("/admin/users/" + edith.ID).Delete("/admin/users/" + edith.ID + "/passkeys/" + id).AssertForbidden()

	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.Get("/admin/users/"+edith.ID).AssertOK().AssertProp("selected.user.passkeys.0.name", "iCloud Keychain").
		AssertProp("selected.user.hasPassword", true)
	client.From("/admin/users/"+edith.ID).Delete("/admin/users/"+edith.ID+"/passkeys/"+id).AssertRedirect("/admin/users/"+edith.ID).
		AssertProp("flash.status", "The passkey iCloud Keychain of Edith was removed.")
	history, _ := version.List(client.Context(), "pannier_passkeys", id)
	if len(history) != 2 || history[0].Op != version.Deleted || history[0].ActorID != ada.ID {
		t.Fatalf("got %+v, want the removal by Ada", history)
	}
	// Activity names it.
	if page := client.Get("/admin/activity?group=auth").AssertOK(); !strings.Contains(page.Body, "passkey.removed") ||
		!strings.Contains(page.Body, "passkey.added") {
		t.Fatal("Activity does not list the passkey being added and removed")
	}
}

// pannier:doctor says where passkeys belong, and warns when they cannot.
func TestDoctorChecksPasskeys(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Passkeys = pannier.Passkeys{RPID: "example.com", Origins: []string{"https://admin.example.com"}}
	})
	client.Command("pannier:doctor").AssertOutputContains("The passkey relying party ID example.com does not match APP_URL's host localhost")
}

func TestDoctorNamesThePasskeyRelyingParty(t *testing.T) {
	newClient(t).Command("pannier:doctor").AssertOutputContains("for localhost, from http://localhost")
}

// laravelOptions are no application options, for newAppWith.
func laravelOptions() laravel.Options { return laravel.Options{} }

// A password set on Account, by someone who had one or by someone who
// signs in with passkeys only, ends the other sessions and keeps this one.
func TestSettingAPasswordKeepsThisBrowser(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	other := client.NewBrowser()
	testkit.SignIn(other, "edith@example.com", "long-enough-password")
	client.From("/admin/account").PatchJSON("/admin/account", map[string]any{
		"name": "Edith", "email": "edith@example.com", "password": "another-long-password", "current_password": "long-enough-password",
	}).AssertRedirect("/admin/account")
	client.Get("/admin/").AssertAuthenticated()
	other.Get("/admin/").AssertGuest()

	// Without a password, a passkey's proof lets her set one.
	addPasskey(t, client, passkeytest.New(passkeyOrigin))
	addPasskey(t, client, passkeytest.New(passkeyOrigin))
	client.From("/admin/account").Delete("/admin/account/password").AssertRedirect("/admin/account")
	client.From("/admin/account").PatchJSON("/admin/account", map[string]any{
		"name": "Edith", "email": "edith@example.com", "password": "a-third-long-password",
	}).AssertRedirect("/admin/account")
	client.Get("/admin/account").AssertAuthenticated().AssertProp("passkeys.hasPassword", true)
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "a-third-long-password").AssertRedirect("/admin/")
}
