package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	dbschema "go.laravel.com/schema"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests use the accounts package directly, inside a running
// application, because hashing passwords needs the application's scope.

var console = access.SystemPrincipal("Test")

func TestRolesAreData(t *testing.T) {
	ctx := newClient(t).Context()

	roles, err := accounts.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 4 || roles[0].Name != "admin" {
		t.Fatalf("got roles %v, want admin first of four (with Public)", roles)
	}

	_, err = accounts.CreateRole(ctx, console, accounts.RoleInput{Name: "Bad Name", Label: ""})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || invalid.Errors.Messages("name") == nil || invalid.Errors.Messages("label") == nil {
		t.Fatalf("got %v, want name and label errors", err)
	}

	author, err := accounts.CreateRole(ctx, console, accounts.RoleInput{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{"articles": {access.Update, access.Read, access.Read}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := author.Def().Permissions["articles"]; len(got) != 2 || got[0] != access.Read {
		t.Fatalf("permissions were not normalized: %v", got)
	}
	if _, err := accounts.CreateRole(ctx, console, accounts.RoleInput{Name: "author", Label: "Again"}); !errors.As(err, &invalid) {
		t.Fatalf("got %v, want a duplicate-name error", err)
	}

	if _, err := accounts.UpdateRole(ctx, console, "admin", accounts.RoleInput{Label: "Admin", Super: false}); !errors.As(err, &invalid) {
		t.Fatalf("got %v, want admin to stay super", err)
	}

	if _, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: "Mary", Email: "mary@example.com", Password: "long-enough-password", Role: "author",
	}); err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if err := accounts.DeleteRole(ctx, console, "author"); !errors.As(err, &conflict) || !strings.Contains(conflict.Message, "1 user(s)") {
		t.Fatalf("got %v, want a role-in-use conflict", err)
	}
	if err := accounts.DeleteRole(ctx, console, "admin"); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want the admin role to be undeletable", err)
	}
	if err := accounts.DeleteRole(ctx, console, "viewer"); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.FindRole(ctx, "viewer"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v, want the viewer role gone", err)
	}
}

func TestUsersMustHaveAnExistingRole(t *testing.T) {
	ctx := newClient(t).Context()
	_, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: "Bo", Email: "bo@example.com", Password: "long-enough-password", Role: "ghost",
	})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || invalid.Errors.Messages("role") == nil {
		t.Fatalf("got %v, want a role error", err)
	}
}

func TestTheLastAdministratorStays(t *testing.T) {
	ctx := newClient(t).Context()
	ada, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: "Ada", Email: "ada@example.com", Password: "long-enough-password", Role: access.Admin,
	})
	if err != nil {
		t.Fatal(err)
	}
	var invalid *store.InvalidError
	var conflict *store.ConflictError
	if _, err := accounts.UpdateUser(ctx, console, ada.ID, accounts.UserChanges{
		Name: ada.Name, Email: ada.Email, Role: access.Editor,
	}); !errors.As(err, &invalid) || invalid.Errors.Messages("role") == nil {
		t.Fatalf("got %v, want the last administrator to keep the role", err)
	}
	if err := accounts.DeleteUser(ctx, console, ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want the last administrator to stay", err)
	}

	if _, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: "Grace", Email: "grace@example.com", Password: "long-enough-password", Role: access.Admin,
	}); err != nil {
		t.Fatal(err)
	}
	if err := accounts.DeleteUser(ctx, console, ada.ID); err != nil {
		t.Fatalf("with a second administrator, deleting failed: %v", err)
	}
}

func TestTokensFollowTheirUser(t *testing.T) {
	ctx := newClient(t).Context()
	grace, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: "Grace", Email: "grace@example.com", Password: "long-enough-password", Role: access.Editor,
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, tok, err := accounts.CreateToken(ctx, console, grace, accounts.TokenInput{Name: "Deploy", Role: access.Viewer})
	if err != nil {
		t.Fatal(err)
	}
	if found, err := accounts.FindToken(ctx, plain, accounts.AudienceAPI); err != nil || found.ID != tok.ID {
		t.Fatalf("FindToken: %v", err)
	}
	if list, err := accounts.ListTokens(ctx, grace.ID); err != nil || len(list) != 1 {
		t.Fatalf("ListTokens: %d tokens, %v", len(list), err)
	}
	if err := accounts.RevokeToken(ctx, console, tok.ID); err != nil {
		t.Fatal(err)
	}
	if found, err := accounts.FindToken(ctx, plain, accounts.AudienceAPI); err != nil || found != nil {
		t.Fatalf("a revoked token still works (%v)", err)
	}

	plain, _, err = accounts.CreateToken(ctx, console, grace, accounts.TokenInput{Name: "Other", Role: access.Editor})
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.DeleteUser(ctx, console, grace.ID); err != nil {
		t.Fatal(err)
	}
	if found, err := accounts.FindToken(ctx, plain, accounts.AudienceAPI); err != nil || found != nil {
		t.Fatalf("a deleted user's token still works (%v)", err)
	}
}

// setRole gives the user with email a role, as an administrator would.
func setRole(t *testing.T, ctx context.Context, email string, role access.Role) {
	t.Helper()
	u, err := accounts.FindUserByEmail(ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.UpdateUser(ctx, console, u.ID, accounts.UserChanges{Name: u.Name, Email: u.Email, Role: role}); err != nil {
		t.Fatal(err)
	}
}

// A token never does more than its user's current role (ADR 0031, phase 0):
// it is checked on every request, not only when it is made.
func TestATokenStopsWhenItsUserIsDemoted(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	editorToken := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	out := client.Command("pannier:token grace@example.com --role viewer").AssertSuccessful()
	viewerToken := client.WithToken(testkit.TokenPattern.FindString(out.Stdout))

	editorToken.PostJSON("/api/v1/articles", map[string]any{"title": "Before"}).AssertCreated()

	setRole(t, ctx, "grace@example.com", access.Viewer)
	want := `The token "API token" no longer works: its role, Editor, allows more than its user's role, Viewer. ` +
		"A token never does more than its user. Create a new token with a role the user's role covers, and revoke this one."
	editorToken.PostJSON("/api/v1/articles", map[string]any{"title": "After"}).AssertForbidden().AssertJSONPath("message", want)
	editorToken.GetJSON("/api/v1/articles").AssertForbidden().AssertJSONPath("message", want)
	// A token the new role still covers keeps working.
	viewerToken.GetJSON("/api/v1/articles").AssertOK()
	viewerToken.PostJSON("/api/v1/articles", map[string]any{"title": "No"}).AssertForbidden().
		AssertJSONPath("message", "The Viewer role may not create articles.")

	// Giving the role back makes the token work again: nothing was revoked.
	setRole(t, ctx, "grace@example.com", access.Editor)
	editorToken.PostJSON("/api/v1/articles", map[string]any{"title": "Again"}).AssertCreated()
}

func TestATokenStopsWhenItsUsersRoleLosesPermissions(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	if _, err := accounts.CreateRole(ctx, console, accounts.RoleInput{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{access.AllCollections: {access.Read, access.Preview, access.Create}},
	}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user mary@example.com --role author --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:token mary@example.com --role viewer").AssertSuccessful()
	viewerToken := client.WithToken(testkit.TokenPattern.FindString(out.Stdout))
	viewerToken.GetJSON("/api/v1/articles").AssertOK()

	if _, err := accounts.UpdateRole(ctx, console, "author", accounts.RoleInput{
		Label: "Author", Permissions: map[string][]access.Action{"articles": {access.Read, access.Create}},
	}); err != nil {
		t.Fatal(err)
	}
	viewerToken.GetJSON("/api/v1/articles").AssertForbidden().
		AssertJSONPath("message", `The token "API token" no longer works: its role, Viewer, allows more than its user's role, Author. `+
			"A token never does more than its user. Create a new token with a role the user's role covers, and revoke this one.")
}

func TestADeletedUsersTokenStopsAndIsVersioned(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	plain := testkit.Token(t, client, "grace@example.com", "editor")
	api := client.WithToken(plain)
	api.GetJSON("/api/v1/articles").AssertOK()

	grace, err := accounts.FindUserByEmail(ctx, "grace@example.com")
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := accounts.ListTokens(ctx, grace.ID)
	if err != nil || len(tokens) != 1 {
		t.Fatalf("got %d tokens, %v", len(tokens), err)
	}
	if err := accounts.DeleteUser(ctx, console, grace.ID); err != nil {
		t.Fatal(err)
	}
	api.GetJSON("/api/v1/articles").AssertUnauthorized()

	tokenHistory, err := version.List(ctx, "pannier_tokens", tokens[0].ID)
	if err != nil || len(tokenHistory) != 2 || tokenHistory[0].Op != version.Deleted {
		t.Fatalf("token history: %+v, %v; want created then deleted", tokenHistory, err)
	}
	userHistory, err := version.List(ctx, "pannier_users", grace.ID)
	if err != nil || userHistory[0].Op != version.Deleted {
		t.Fatalf("user history: %+v, %v", userHistory, err)
	}
	if tokenHistory[0].ChangesetID != userHistory[0].ChangesetID || tokenHistory[0].ActorName != console.Name {
		t.Fatalf("the token's deletion is not part of the user's: %+v vs %+v", tokenHistory[0], userHistory[0])
	}
	if tokenHistory[0].Snapshot["name"] != "API token" || tokenHistory[0].Snapshot["role"] != "editor" {
		t.Fatalf("token snapshot: %v", tokenHistory[0].Snapshot)
	}
}

func TestAScheduleFailsWhenItsTokenOutranksItsUser(t *testing.T) {
	client := newDraftsClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Launch"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()

	setRole(t, client.Context(), "grace@example.com", access.Viewer)
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertFailed().
		AssertErrorOutputContains(`API token may no longer publish. The token "API token" no longer works`)
}

// Every role has a history, written by the migrations as the system.
func TestRolesHaveVersionsFromTheirMigrations(t *testing.T) {
	ctx := newClient(t).Context()
	roles, err := accounts.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		history, err := version.List(ctx, "pannier_roles", r.ID)
		if err != nil || len(history) != 1 || history[0].Op != version.Created || history[0].ActorName != "Pannier upgrade" {
			t.Fatalf("%s: history %+v, %v; want one version created by the upgrade", r.Name, history, err)
		}
	}
}

func TestVersionsAreIndexedByTime(t *testing.T) {
	ctx := newClient(t).Context()
	ok, err := dbschema.HasIndex(ctx, "pannier_versions", "created_at")
	if err != nil || !ok {
		t.Fatalf("no index on pannier_versions.created_at (%v)", err)
	}
}

func TestSignInIsThrottled(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	wrong := map[string]any{"email": "ada@example.com", "password": "not-the-password"}
	right := map[string]any{"email": "Ada@example.com", "password": "long-enough-password"}

	for range 5 {
		client.From("/admin/login").PostJSON("/admin/login", wrong).AssertUnprocessable()
	}
	res := client.From("/admin/login").PostJSON("/admin/login", wrong).AssertTooManyRequests().AssertHeaderPresent("Retry-After")
	if msg, _ := res.JSON[map[string]any]()["message"].(string); !strings.HasPrefix(msg, "Too many failed sign-in attempts. Try again in ") {
		t.Fatalf("message %q", msg)
	}
	// While throttled, even the right password waits.
	client.From("/admin/login").PostJSON("/admin/login", right).AssertTooManyRequests()
	// Another address is not affected.
	client.WithIP("203.0.113.7").From("/admin/login").PostJSON("/admin/login", wrong).AssertUnprocessable()

	// The admin gets its login page back, with the message above the form.
	client.From("/admin/login").WithHeader("X-Inertia", "true").Post("/admin/login", url.Values{"email": {"ada@example.com"}, "password": {"not-the-password"}}).
		AssertStatus(http.StatusTooManyRequests).
		AssertHeaderPresent("Retry-After").
		AssertInertia("Login").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Where("errors.signIn", func(m string) bool {
				return strings.HasPrefix(m, "Too many failed sign-in attempts.")
			}).Etc()
		})

	client.Travel(2 * time.Minute)
	client.From("/admin/login").PostJSON("/admin/login", right).AssertRedirect("/admin/")
}

func TestSignInIsThrottledPerAddress(t *testing.T) {
	client := newClient(t)
	for i := range 20 {
		client.From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": fmt.Sprintf("guess%d@example.com", i), "password": "not-the-password"}).
			AssertUnprocessable()
	}
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "someone-else@example.com", "password": "not-the-password"}).
		AssertTooManyRequests()
}

// One line has a whole IPv6 /64 network, so its addresses count as one
// client; another network does not.
func TestSignInIsThrottledPerIPv6Network(t *testing.T) {
	client := newClient(t)
	try := func(ip, email string) *webtest.Response {
		return client.NewBrowser().WithIP(ip).From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": email, "password": "not-the-password"})
	}
	for i := range 20 {
		try(fmt.Sprintf("2001:db8:1:2::%x", i+1), fmt.Sprintf("guess%d@example.com", i)).AssertUnprocessable()
	}
	try("2001:db8:1:2:ffff::1", "someone@example.com").AssertTooManyRequests()
	try("2001:db8:1:3::1", "someone@example.com").AssertUnprocessable()
}

// A slow guess spread over many addresses is limited per email address too
// (ADR 0038, note of 2026-12-11): 10 attempts in 15 minutes from anywhere,
// keyed by the address typed, whether or not an account has it, with the
// same answer either way. A successful sign-in clears it.
func TestSignInIsThrottledPerEmailAcrossAddresses(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	from := func(i int) *laraveltest.Client {
		return client.NewBrowser().WithIP(fmt.Sprintf("203.0.113.%d", i+1))
	}
	attempt := func(c *laraveltest.Client, email, password string) *webtest.Response {
		return c.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": email, "password": password})
	}
	message := func(res *webtest.Response) string {
		msg, _ := res.JSON[map[string]any]()["message"].(string)
		return msg
	}

	for _, email := range []string{"ada@example.com", "nobody@example.com"} {
		for i := range 10 {
			attempt(from(i), email, "not-the-password").AssertUnprocessable()
		}
		res := attempt(from(10), email, "not-the-password").AssertTooManyRequests().AssertHeaderPresent("Retry-After")
		if !strings.HasPrefix(message(res), "Too many failed sign-in attempts. Try again in ") {
			t.Fatalf("%s: message %q", email, message(res))
		}
	}
	// While throttled, even the right password waits, typed in any case.
	attempt(from(11), " Ada@Example.com", "long-enough-password").AssertTooManyRequests()
	// Other accounts are not affected.
	client.Command("pannier:user grace@example.com --role editor --password long-enough-password").AssertSuccessful()
	attempt(from(12), "grace@example.com", "not-the-password").AssertUnprocessable()

	// It refills: one more try every 90 seconds.
	client.Travel(91 * time.Second)
	attempt(from(13), "ada@example.com", "long-enough-password").AssertRedirect("/admin/")

	// A successful sign-in clears it: 10 more wrong passwords are checked.
	for i := range 10 {
		attempt(from(20+i), "ada@example.com", "not-the-password").AssertUnprocessable()
	}
	attempt(from(30), "ada@example.com", "not-the-password").AssertTooManyRequests()
}

// The per-email count is taken atomically, as the others are: a burst
// from many addresses at once gets no more than 10 tries.
func TestSignInPerEmailLimitHoldsUnderABurst(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	browsers := make([]*laraveltest.Client, 16)
	for i := range browsers {
		browsers[i] = client.NewBrowser().WithIP(fmt.Sprintf("198.51.100.%d", i+1))
	}
	got := burst(len(browsers), func(i int) *webtest.Response {
		return testkit.SignIn(browsers[i], "edith@example.com", "wrong password")
	})
	if got[http.StatusUnprocessableEntity] > 10 || got[http.StatusTooManyRequests] < len(browsers)-10 {
		t.Fatalf("a burst of %d wrong passwords from as many addresses got %v: more than 10 were checked", len(browsers), got)
	}
}
