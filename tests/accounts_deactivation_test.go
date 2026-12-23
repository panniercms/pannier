package tests

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0038's phase 1c: deactivating users and signing
// out everywhere, through the session epoch the admin checks on every
// request.

const signedOutMessage = "You were signed out. Sign in again."

// signInRemembered signs in with "remember me" and returns the remember
// cookie's value, decrypted.
func signInRemembered(t *testing.T, client *laraveltest.Client, email string) string {
	t.Helper()
	res := client.From("/admin/login").PostJSON("/admin/login", map[string]any{
		"email": email, "password": "long-enough-password", "remember": true,
	})
	c := res.Cookie("remember_web")
	if c == nil || c.Value == "" {
		t.Fatal("signing in with remember me set no remember cookie")
	}
	return c.Value
}

// withRememberCookie is a new browser that holds only the remember cookie,
// as one whose session expired. The value is the decrypted one, which the
// test client sends past cookie decryption.
func withRememberCookie(client *laraveltest.Client, value string) *laraveltest.Client {
	return client.NewBrowser().WithCookie("remember_web", value)
}

func mustUser(t *testing.T, client *laraveltest.Client, email string) accounts.User {
	t.Helper()
	u, err := accounts.FindUserByEmail(client.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// "Sign out everywhere else" ends the other browser on its next request,
// and keeps the one it was pressed in.
func TestSignOutEverywhereElse(t *testing.T) {
	laptop := newClient(t)
	laptop.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, laptop, "edith@example.com")
	testkit.SignIn(laptop, "edith@example.com", "long-enough-password")
	phone := laptop.NewBrowser()
	testkit.SignIn(phone, "edith@example.com", "long-enough-password")
	laptop.Get("/admin/").AssertOK().AssertAuthenticated()
	phone.Get("/admin/").AssertOK().AssertAuthenticated()

	phone.From("/admin/account").Post("/admin/account/sign-out-others", nil).AssertRedirect("/admin/account")
	phone.Get("/admin/").AssertOK().AssertAuthenticated().AssertSessionHas(accounts.SessionEpochKey, "1")

	laptop.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	laptop.Get("/admin/login").AssertOK().AssertGuest().AssertProp("flash.status", signedOutMessage)
	laptop.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")

	got := events(t, laptop, audit.SignedOutEverywhere)
	if len(got) != 1 || got[0].ActorID != edith.ID || got[0].SubjectID != edith.ID || got[0].Data["except_current"] != true {
		t.Fatalf("got %+v, want one auth.signed_out_everywhere by Edith, except the current session", got)
	}
	// The epoch is not a version: Edith's history has only her creation.
	if history, err := version.List(laptop.Context(), "pannier_users", edith.ID); err != nil || len(history) != 1 {
		t.Fatalf("got %d versions, %v; want only the create", len(history), err)
	}
	// An Inertia visit that changes something is sent to the sign-in page
	// with a 303, so the browser follows it with a GET.
	testkit.SignIn(laptop, "edith@example.com", "long-enough-password")
	phone.From("/admin/account").Post("/admin/account/sign-out-others", nil)
	laptop.WithoutRedirects().WithHeader("X-Inertia", "true").
		Patch("/admin/account", url.Values{"name": {"Mallory"}, "email": {"edith@example.com"}}).
		AssertStatus(http.StatusSeeOther).AssertHeader("Location", "/admin/login")
	if mustUser(t, laptop, "edith@example.com").Name != "Edith" {
		t.Fatal("a session signed out everywhere changed the account")
	}
	// A request that expects JSON, such as a presence heartbeat, gets a
	// 401 rather than the sign-in page.
	testkit.SignIn(laptop, "edith@example.com", "long-enough-password")
	phone.From("/admin/account").Post("/admin/account/sign-out-others", nil)
	laptop.PostJSON("/admin/presence/leave", map[string]any{"session": "x"}).AssertUnauthorized().
		AssertJSONPath("message", signedOutMessage)
}

// A remember cookie issued before a sign out everywhere is refused; one
// issued after it is accepted, and its new session stamped.
func TestRememberCookiesAndSignOutEverywhere(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()

	before := signInRemembered(t, client, "edith@example.com")
	withRememberCookie(client, before).Get("/admin/").AssertOK().AssertAuthenticated()

	client.Command("pannier:user edith@example.com --sign-out").AssertSuccessful().AssertErrorOutputContains("Signed edith@example.com")
	client.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	withRememberCookie(client, before).WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")

	after := signInRemembered(t, client.NewBrowser(), "edith@example.com")
	withRememberCookie(client, after).Get("/admin/").AssertOK().AssertAuthenticated().
		AssertSessionHas(accounts.SessionEpochKey, "1")

	// An administrator signing Edith out on Users does the same.
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	admin := client.NewBrowser()
	testkit.SignIn(admin, "ada@example.com", "long-enough-password")
	edith := mustUser(t, client, "edith@example.com")
	admin.From("/admin/users/"+edith.ID).Post("/admin/users/"+edith.ID+"/sign-out", nil).AssertRedirect("/admin/users/" + edith.ID)
	withRememberCookie(client, after).WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	admin.Get("/admin/").AssertOK().AssertAuthenticated()
	got := events(t, client, audit.SignedOutEverywhere)
	if len(got) != 2 || got[0].ActorName != "Ada" && got[0].ActorName != "ada" || got[0].SubjectID != edith.ID || got[0].Data["except_current"] != false {
		t.Fatalf("got %+v, want Ada's sign out of Edith last", got)
	}
}

// A session that signed in before the release that added the epoch has no
// stamp: it is accepted once and stamped with the current epoch.
func TestASessionWithoutTheStampIsAcceptedAndStamped(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/forget-epoch", func(r *web.Request) *web.Response {
			r.Session().Forget(accounts.SessionEpochKey)
			return web.NoContent()
		})
	}}}, nil)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/forget-epoch").AssertNoContent().AssertSessionMissing(accounts.SessionEpochKey)
	client.Get("/admin/").AssertOK().AssertAuthenticated().AssertSessionHas(accounts.SessionEpochKey, "0")

	// Stamped, it ends with the next sign out everywhere like any other.
	client.Command("pannier:user edith@example.com --sign-out").AssertSuccessful()
	client.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
}

// Deactivating a user ends their session, refuses their remember cookie,
// token and password at once; reactivating them gives back their token and
// their password, not their sessions.
func TestADeactivatedUserIsShutOutAtOnce(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	plain := testkit.Token(t, client, "edith@example.com", "editor")
	edith := mustUser(t, client, "edith@example.com")
	api := client.NewBrowser().WithToken(plain)
	api.GetJSON("/api/v1/articles").AssertOK()

	remembered := signInRemembered(t, client, "edith@example.com")
	client.Get("/admin/").AssertOK()

	admin := client.NewBrowser()
	testkit.SignIn(admin, "ada@example.com", "long-enough-password")
	admin.Get("/admin/users/"+edith.ID).AssertOK().AssertProp("selected.user.manageable", true).
		AssertProp("selected.user.schedules", float64(0))
	admin.From("/admin/users/"+edith.ID).Post("/admin/users/"+edith.ID+"/deactivate", nil).AssertRedirect("/admin/users/" + edith.ID)

	// The session, the remember cookie and the token, at once.
	client.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	withRememberCookie(client, remembered).WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	api.GetJSON("/api/v1/articles").AssertUnauthorized().AssertJSONPath("message", "This token's user is deactivated.")
	api.GetJSON("/api/v1/articles").AssertUnauthorized()
	denied := slices.DeleteFunc(events(t, client, audit.TokenUsed), func(e audit.Event) bool { return e.Outcome != audit.Denied })
	if len(denied) != 1 || denied[0].Data["reason"] != "deactivated" {
		t.Fatalf("got %+v, want one refused token use, coalesced", denied)
	}

	// The password: refused with the reason, which only someone who knows
	// it learns; a wrong one gets the usual answer.
	testkit.SignIn(client, "edith@example.com", "long-enough-password").AssertUnprocessable().
		AssertJSONPath("errors.signIn.0", "This account is deactivated. Ask an administrator to reactivate it.")
	testkit.SignIn(client, "edith@example.com", "wrong password").AssertUnprocessable().
		AssertJSONPath("errors.signIn.0", "Wrong email or password.")
	failed := events(t, client, audit.SignInFailed)
	if len(failed) != 2 || failed[1].Data["reason"] != "deactivated" || failed[1].ActorID != edith.ID {
		t.Fatalf("got %+v, want the refusal recorded with the reason deactivated", failed)
	}

	// The version, and the Users list's filters.
	history, err := version.List(client.Context(), "pannier_users", edith.ID)
	if err != nil || len(history) < 2 || !slices.Equal(history[0].Changed, []string{"deactivated"}) ||
		history[0].Snapshot["deactivated"] != true || history[0].ActorID != mustUser(t, client, "ada@example.com").ID {
		t.Fatalf("got %+v, %v; want a version by Ada that changed deactivated", history, err)
	}
	admin.Get("/admin/users").AssertProp("status", "active").AssertProp("statuses.2.name", "deactivated").AssertProp("statuses.2.count", float64(1)).
		AssertProp("users.0.email", "ada@example.com")
	admin.Get("/admin/users?status=deactivated").AssertProp("users.0.email", "edith@example.com").
		AssertProp("users.0.deactivatedBy", "Ada")
	admin.Get("/admin/users/"+edith.ID).AssertProp("status", "deactivated")

	// Reactivating: the token works again and the password signs in; the
	// old remember cookie stays refused.
	client.Command("pannier:user edith@example.com --reactivate").AssertSuccessful()
	api.GetJSON("/api/v1/articles").AssertOK()
	withRememberCookie(client, remembered).WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/admin/").AssertOK().AssertAuthenticated()
	history, _ = version.List(client.Context(), "pannier_users", edith.ID)
	if history[0].Snapshot["deactivated"] != false || history[0].ActorKind != access.System {
		t.Fatalf("got %+v, want the reactivation by the command", history[0])
	}
}

func TestNobodyDeactivatesThemselvesOrTheLastAdministrator(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	ada := mustUser(t, client, "ada@example.com")
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.From("/admin/users/"+ada.ID).Post("/admin/users/"+ada.ID+"/deactivate", nil).AssertRedirect("/admin/users/"+ada.ID).AssertProp("flash.error",
		"You cannot deactivate your own account. Ask another administrator, or delete your account instead.")
	if !mustUser(t, client, "ada@example.com").Active() {
		t.Fatal("Ada deactivated herself")
	}
	client.Command("pannier:user ada@example.com --deactivate").AssertFailed().
		AssertErrorOutputContains("This is the last user with full access.")

	// An editor may not deactivate anyone; refusals are recorded.
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	editor := client.NewBrowser()
	testkit.SignIn(editor, "edith@example.com", "long-enough-password")
	editor.From("/admin/").Post("/admin/users/"+ada.ID+"/deactivate", nil)
	if !mustUser(t, client, "ada@example.com").Active() {
		t.Fatal("an editor deactivated Ada")
	}
	if denied := events(t, client, audit.AccessDenied); len(denied) == 0 {
		t.Fatal("the refusal was not recorded")
	}
}

// A schedule set by a user who is deactivated fails when due, with a
// reason that says why.
func TestADeactivatedUsersScheduleFails(t *testing.T) {
	client := newDraftsClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	id := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor")).
		PostJSON("/api/v1/articles", map[string]any{"title": "Launch"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	client.From("/admin/collections/articles/"+id).PutJSON("/admin/collections/articles/"+id+"/schedule",
		map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)})

	admin := client.NewBrowser()
	testkit.SignIn(admin, "ada@example.com", "long-enough-password")
	admin.Get("/admin/users/"+edith.ID).AssertProp("selected.user.schedules", float64(1))

	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful()
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertFailed().
		AssertErrorOutputContains("Edith is deactivated, so the schedule they set did not run. Set it again.")
}

// The local API refuses a request whose signed-in user is deactivated.
func TestTheLocalAPIRefusesADeactivatedUser(t *testing.T) {
	client, g := newApp(t, nil, nil)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	if _, err := accounts.DeactivateUser(client.Context(), console, edith.ID); err != nil {
		t.Fatal(err)
	}
	edith = mustUser(t, client, "edith@example.com")
	ctx := auth.WithUser(client.Context(), &edith)
	_, err := g.Viewer(ctx).Collection("articles").List(ctx)
	var denied *store.DeniedError
	if !errors.As(err, &denied) || denied.Error() != "Edith is deactivated." {
		t.Fatalf("got %v, want a refusal that says Edith is deactivated", err)
	}
}

// Applications hear of deactivation and reactivation through Laravel Go
// events with the user's ID.
func TestDeactivationDispatchesEvents(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	dispatched := eventtest.New(client, eventtest.Only(pannier.UserDeactivated{}, pannier.UserReactivated{}))
	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful()
	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful().AssertOutputContains("already deactivated")
	client.Command("pannier:user edith@example.com --reactivate").AssertSuccessful()
	dispatched.AssertDispatchedTimes[pannier.UserDeactivated](1)
	dispatched.AssertDispatchedTimes[pannier.UserReactivated](1)
	if got := dispatched.Dispatched[pannier.UserDeactivated](); len(got) != 1 || got[0].UserID != edith.ID {
		t.Fatalf("got %+v, want Edith's ID", got)
	}
	client.Command("pannier:user edith@example.com --deactivate --sign-out").AssertFailed()
}
