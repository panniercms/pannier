package tests

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/notifications"
	tasknames "github.com/panniercms/pannier/internal/tasks"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0031's phase 2: token expiry, scopes, rotation,
// rate limits and service accounts, and ADR 0042's token notifications.

func onlyToken(t *testing.T, client *laraveltest.Client, email string) accounts.Token {
	t.Helper()
	u := mustUser(t, client, email)
	list, err := accounts.ListTokens(client.Context(), u.ID)
	if err != nil || len(list) == 0 {
		t.Fatalf("tokens of %s: %v %v", email, list, err)
	}
	return list[0]
}

func TestTokensExpire(t *testing.T) {
	client := newClient(t)
	plain := testkit.TokenWith(t, client, "ada@example.com", "admin", "--expires 30")
	tok := onlyToken(t, client, "ada@example.com")
	if tok.ExpiresAt == nil || tok.ExpiresAt.Sub(client.Now()) < 29*24*time.Hour || tok.ExpiresAt.Sub(client.Now()) > 31*24*time.Hour {
		t.Fatalf("a 30-day token expires at %v", tok.ExpiresAt)
	}
	never := testkit.TokenWith(t, client, "grace@example.com", "editor", "--expires never")
	if onlyToken(t, client, "grace@example.com").ExpiresAt != nil {
		t.Fatal("a token made with --expires never has an expiry date")
	}
	// The command's default is 90 days, as the admin's.
	testkit.TokenWith(t, client, "alan@example.com", "viewer", "")
	if d := onlyToken(t, client, "alan@example.com").LifetimeDays(); d != accounts.DefaultTokenLifetime {
		t.Fatalf("the default lifetime is %d days", d)
	}

	api := client.WithToken(plain)
	api.GetJSON("/api/v1/articles").AssertOK()
	client.Travel(31 * 24 * time.Hour)
	want := "This token expired on " + tok.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC") + "."
	for range 2 {
		api.GetJSON("/api/v1/articles").AssertUnauthorized().AssertJSONMatches(func(j *webtest.JSON) {
			j.Where("message", func(m string) bool { return strings.HasPrefix(m, want) }).Etc()
		})
	}
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Late"}).AssertUnauthorized()
	// Recorded once an hour, never as a use.
	expired := events(t, client, audit.TokenExpiredUsed)
	if len(expired) != 1 || expired[0].SubjectID != tok.ID || expired[0].Outcome != audit.Denied {
		t.Fatalf("expired uses recorded as %+v", expired)
	}
	// A token that never expires keeps working.
	client.WithToken(never).GetJSON("/api/v1/articles").AssertOK()

	// A token made before expiry existed has none, and keeps working.
	legacy := testkit.TokenWith(t, client, "old@example.com", "viewer", "")
	if _, err := db.Table(accounts.Token{}.TableName()).WhereEq("user_id", mustUser(t, client, "old@example.com").ID).
		Update(client.Context(), db.Values{"expires_at": nil}); err != nil {
		t.Fatal(err)
	}
	client.Travel(400 * 24 * time.Hour)
	client.WithToken(legacy).GetJSON("/api/v1/articles").AssertOK()
}

func TestAnExpiredTokensScheduleFails(t *testing.T) {
	client := newClient(t)
	testkit.TokenWith(t, client, "ada@example.com", "admin", "--expires 1")
	tok := onlyToken(t, client, "ada@example.com")
	client.Travel(25 * time.Hour)
	_, err := accounts.FindPrincipal(client.Context(), access.Token, tok.ID)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("an expired token's principal: %v", err)
	}
}

func TestScopesNarrowAToken(t *testing.T) {
	client := newClient(t)
	plain := testkit.TokenWith(t, client, "ada@example.com", "admin", "--allow articles=read --allow @media=read")
	api := client.WithToken(plain)
	api.GetJSON("/api/v1/articles").AssertOK()
	api.GetJSON("/api/v1/media").AssertOK()
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertForbidden().
		AssertJSONPath("message", "The token API token may not create articles: its permissions leave it out.")
	api.GetJSON("/api/v1/authors").AssertForbidden()

	// A scope the role does not allow is refused when the token is made.
	client.Command("pannier:user vic@example.com --role viewer --password " + testkit.Password).AssertSuccessful()
	client.Command("pannier:token vic@example.com --allow articles=read,create").
		AssertFailed().AssertErrorOutputContains("A token's permissions narrow its role")

	// What the Public role allows is still readable: a token never shows
	// less than no token.
	changeRole(t, client, "public", "Public", map[string][]access.Action{"authors": {access.Read}})
	api.GetJSON("/api/v1/authors").AssertOK()

	// Scopes are in the token's version, without the secret.
	tok := onlyToken(t, client, "ada@example.com")
	v, err := version.Get(client.Context(), tok.TableName(), tok.ID, 1)
	if err != nil || !slices.Contains(v.Changed, "permissions") || v.Snapshot["permissions"] == nil {
		t.Fatalf("the created version: %+v %v", v, err)
	}
	if _, ok := v.Snapshot["hash"]; ok {
		t.Fatal("the snapshot holds the hash")
	}
}

// An application's authorizer does not escape the scopes.
func TestScopesApplyToAnApplicationsAuthorizer(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return roles }
	})
	plain := testkit.TokenWith(t, client, "ada@example.com", "admin", "--allow articles=read")
	client.WithToken(plain).PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertForbidden()
}

func TestRotationKeepsTheOldSecretForTheGracePeriod(t *testing.T) {
	client := newClient(t)
	old := testkit.TokenWith(t, client, "ada@example.com", "admin", "--expires 30 --allow articles=read")
	tok := onlyToken(t, client, "ada@example.com")
	client.Travel(10 * 24 * time.Hour)
	out := client.Command("pannier:token " + tok.ID + " --rotate --grace 1h").AssertSuccessful().Stdout
	fresh := testkit.TokenPattern.FindString(out)
	if fresh == "" || fresh == old {
		t.Fatalf("rotation printed %q", out)
	}
	rotated := onlyToken(t, client, "ada@example.com")
	if rotated.ID != tok.ID || rotated.Name != tok.Name || !rotated.Scoped() || rotated.LifetimeDays() != 30 {
		t.Fatalf("rotation changed the settings: %+v", rotated)
	}
	if !rotated.ExpiresAt.After(*tok.ExpiresAt) {
		t.Fatal("rotation did not start the lifetime again")
	}
	client.WithToken(old).GetJSON("/api/v1/articles").AssertOK()
	client.WithToken(fresh).GetJSON("/api/v1/articles").AssertOK()
	used := events(t, client, audit.TokenUsed)
	if used[0].Data["previous_secret"] != true {
		t.Fatalf("a use of the old secret is not marked: %+v", used)
	}
	client.Travel(61 * time.Minute)
	client.WithToken(old).GetJSON("/api/v1/articles").AssertUnauthorized()
	client.WithToken(fresh).GetJSON("/api/v1/articles").AssertOK()

	// Versioned, naming the secret without its value.
	v, err := version.Get(client.Context(), tok.TableName(), tok.ID, 2)
	if err != nil || v.Op != version.Updated || !slices.Contains(v.Changed, "secret") || !slices.Contains(v.Changed, "expires_at") {
		t.Fatalf("the rotation's version: %+v %v", v, err)
	}

	// With no grace period, the old secret stops at once.
	out = client.Command("pannier:token " + tok.ID + " --rotate --grace 0").AssertSuccessful().Stdout
	client.WithToken(fresh).GetJSON("/api/v1/articles").AssertUnauthorized()
	client.WithToken(testkit.TokenPattern.FindString(out)).GetJSON("/api/v1/articles").AssertOK()

	// An expired token's old secret never comes back through a grace period.
	client.Travel(31 * 24 * time.Hour)
	last := testkit.TokenPattern.FindString(out)
	client.WithToken(last).GetJSON("/api/v1/articles").AssertUnauthorized()
	out = client.Command("pannier:token " + tok.ID + " --rotate").AssertSuccessful().Stdout
	client.WithToken(last).GetJSON("/api/v1/articles").AssertUnauthorized()
	client.WithToken(testkit.TokenPattern.FindString(out)).GetJSON("/api/v1/articles").AssertOK()
}

func TestTokenRateLimits(t *testing.T) {
	// Off by default, as before.
	client := newClient(t)
	api := client.WithToken(testkit.TokenWith(t, client, "ada@example.com", "admin", ""))
	for range 5 {
		api.GetJSON("/api/v1/articles").AssertOK()
	}
	// A token's own limit, counted per token.
	limited := client.WithToken(testkit.TokenWith(t, client, "grace@example.com", "editor", "--rate-limit 2"))
	limited.GetJSON("/api/v1/articles").AssertOK()
	limited.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	limited.GetJSON("/api/v1/articles").AssertTooManyRequests()
	api.GetJSON("/api/v1/articles").AssertOK()
}

// One application per test: on PostgreSQL a second one in the same test
// waits on the first one's database transaction.
func TestTheSitesTokenRateLimit(t *testing.T) {
	// The site's limit applies to tokens without their own.
	site := newClientWith(t, func(cfg *pannier.Config) { cfg.TokenRateLimit = 1 })
	first := site.WithToken(testkit.TokenWith(t, site, "ada@example.com", "admin", ""))
	second := site.WithToken(testkit.TokenWith(t, site, "grace@example.com", "editor", ""))
	first.GetJSON("/api/v1/articles").AssertOK()
	first.GetJSON("/api/v1/articles").AssertTooManyRequests()
	second.GetJSON("/api/v1/articles").AssertOK()
	// Guests keep their own, separate limit.
	site.GetJSON("/api/v1/articles").AssertForbidden()
}

func TestServiceAccounts(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password " + testkit.Password).AssertSuccessful()
	client.Command("pannier:user deploy@example.com --service --name Deploy --role editor").AssertSuccessful()
	bot := mustUser(t, client, "deploy@example.com")
	if !bot.IsService() || bot.Password != "" {
		t.Fatalf("the service account: %+v", bot)
	}
	// It cannot sign in, whatever is typed, and gets no reset link.
	testkit.SignIn(client, "deploy@example.com", testkit.Password).AssertInvalid("signIn")
	client.Command("pannier:user deploy@example.com --reset").AssertFailed()

	// It owns tokens, which work like anyone's and stay within its role.
	plain := testkit.TokenPattern.FindString(client.Command("pannier:token deploy@example.com --name CI").AssertSuccessful().Stdout)
	client.WithToken(plain).PostJSON("/api/v1/articles", map[string]any{"title": "Deployed"}).AssertCreated()
	client.Command("pannier:token deploy@example.com --role admin").AssertFailed()

	// In the admin: created without an email, and given tokens there.
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.From("/admin/users").PostJSON("/admin/users/service", map[string]any{"name": "Search indexer", "role": "viewer"}).
		AssertRedirectContains("/admin/users/")
	indexer := ""
	users, _ := accounts.ListUsers(client.Context())
	for _, u := range users {
		if u.Name == "Search indexer" {
			indexer = u.ID
			if !u.IsService() || u.ContactEmail() != "" {
				t.Fatalf("the admin's service account: %+v", u)
			}
		}
	}
	client.Get("/admin/users/" + indexer).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.user.service", true).Equals("selected.user.email", "").Etc()
	})
	client.From("/admin/users/"+indexer).PostJSON("/admin/users/"+indexer+"/tokens", map[string]any{
		"name": "Indexer", "expires_in": 365, "scoped": true, "permissions": map[string][]string{"articles": {"read"}},
	}).AssertRedirect("/admin/users/" + indexer).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.token", func(tok string) bool { return testkit.TokenPattern.MatchString(tok) }).
			Equals("selected.tokens.0.name", "Indexer").Equals("selected.tokens.0.lifetime_days", float64(365)).
			Equals("selected.tokens.0.permissions.articles.0", "read").Etc()
	})
	// A person's tokens are theirs: on Users they may only be revoked.
	ada := mustUser(t, client, "ada@example.com")
	grace := makeUser(t, client, "grace@example.com", "Grace", "editor")
	client.From("/admin/users/"+grace.ID).PostJSON("/admin/users/"+grace.ID+"/tokens", map[string]any{"name": "Mine"}).
		AssertRedirect("/admin/users/" + grace.ID)
	if list, _ := accounts.ListTokens(client.Context(), grace.ID); len(list) != 0 {
		t.Fatal("an administrator made a token for a person")
	}

	// A service account never counts as the administrator Pannier keeps.
	client.Command("pannier:user root-bot@example.com --service --role admin").AssertSuccessful()
	if err := accounts.DeleteUser(client.Context(), system, ada.ID); err == nil {
		t.Fatal("the last person with full access was deleted while a service account had it")
	}
	// And never receives notifications.
	if _, err := accounts.DeactivateUser(client.Context(), system, grace.ID); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, client, mustUser(t, client, "root-bot@example.com").ID); len(got) != 0 {
		t.Fatalf("a service account was notified: %+v", got)
	}
}

func TestTheAccountPageMakesAndRotatesTokens(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password " + testkit.Password).AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.Get("/admin/account").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("tokenForm.defaultLifetime", float64(90)).Equals("tokenForm.lifetimes.2", float64(365)).
			Equals("tokenForm.subjects.0.name", "*").Etc()
	})
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{
		"name": "CI", "expires_in": 30, "scoped": true, "permissions": map[string][]string{},
	}).AssertInvalidMessage("permissions", "Choose at least one permission, or let the token do everything its role allows.")
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{
		"name": "CI", "expires_in": 30, "rate_limit": 60,
	}).AssertRedirect("/admin/account")
	tok := onlyToken(t, client, "ada@example.com")
	if tok.LifetimeDays() != 30 || tok.RateLimit == nil || *tok.RateLimit != 60 || tok.Scoped() {
		t.Fatalf("the token: %+v", tok)
	}
	client.From("/admin/account").PostJSON("/admin/account/tokens/"+tok.ID+"/rotate", map[string]any{"grace_hours": 24}).
		AssertRedirect("/admin/account").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.token", func(tok string) bool { return testkit.TokenPattern.MatchString(tok) }).
			Where("tokens.0.previous_until", func(s string) bool { return s != "" }).Etc()
	})
	// Someone else's token is not found through your Account.
	makeUser(t, client, "grace@example.com", "Grace", "editor")
	other := testkit.TokenWith(t, client, "grace@example.com", "editor", "")
	_ = other
	client.From("/admin/account").PostJSON("/admin/account/tokens/"+onlyToken(t, client, "grace@example.com").ID+"/rotate", map[string]any{}).
		AssertNotFound()
}

func TestTokenExpiryNotifiesOnce(t *testing.T) {
	client := newClient(t)
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	testkit.TokenWith(t, client, "ada@example.com", "admin", "--expires 10 --name Deploy")
	client.Command("pannier:user bot@example.com --service --name Bot --role editor").AssertSuccessful()
	client.Command("pannier:token bot@example.com --name CI --expires 30").AssertSuccessful()

	client.Command("pannier:tokens notify").AssertSuccessful()
	if got := rows(t, client, ada.ID); len(got) != 0 {
		t.Fatalf("told about a token 10 days away: %+v", got)
	}
	client.Travel(4 * 24 * time.Hour)
	client.Command("pannier:tokens notify").AssertSuccessful()
	client.Command("pannier:tokens notify").AssertSuccessful()
	got := rows(t, client, ada.ID)
	if len(got) != 1 || got[0].Kind != notifications.TokenExpiring || got[0].SubjectName() != notifications.Account {
		t.Fatalf("an expiring token notified %+v", got)
	}
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/recent").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Where("items.0.text", func(s string) bool { return strings.HasPrefix(s, "Your API token Deploy expires on ") }).Etc()
	}).AssertJSONPath("items.0.href", "/admin/account")

	// Expired: told once more.
	client.Travel(7 * 24 * time.Hour)
	client.Command("pannier:tokens notify").AssertSuccessful()
	client.Command("pannier:tokens notify").AssertSuccessful()
	got = rows(t, client, ada.ID)
	if len(got) != 2 || got[0].Kind != notifications.TokenExpired {
		t.Fatalf("an expired token notified %+v", got)
	}

	// The service account's token goes to the people who manage it.
	client.Travel(15 * 24 * time.Hour)
	client.Command("pannier:tokens notify").AssertSuccessful()
	got = rows(t, client, ada.ID)
	bot := mustUser(t, client, "bot@example.com")
	if got[0].Kind != notifications.TokenExpiring || notifications.TokenOwner(got[0]) != bot.ID {
		t.Fatalf("a service account's token notified %+v", got[0])
	}
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.href", "/admin/users/"+bot.ID)

	// Rotating clears the notice, so the new date is told again.
	tok := onlyToken(t, client, "ada@example.com")
	client.Command("pannier:token " + tok.ID + " --rotate --expires 3").AssertSuccessful()
	client.Command("pannier:tokens notify").AssertSuccessful()
	if n := len(rows(t, client, ada.ID)); n != 4 {
		t.Fatalf("after a rotation: %d items", n)
	}
}

func TestTheTokenExpiryTaskIsScheduled(t *testing.T) {
	client := newClient(t)
	out := client.Command("schedule:list --json").AssertSuccessful().Stdout
	var tasks []map[string]any
	if err := json.Unmarshal([]byte(out), &tasks); err != nil {
		t.Fatalf("schedule:list: %v\n%s", err, out)
	}
	for _, task := range tasks {
		if task["command"] == tasknames.TokenExpiry && task["on_one_server"] == true {
			return
		}
	}
	t.Fatalf("%s is not scheduled: %s", tasknames.TokenExpiry, out)
}

// Creating or rotating a token shows a new secret, which outlives the
// session, so it needs "Confirm it's you" in the last 5 minutes (ADR 0038,
// note of 2026-12-11); revoking only removes access and does not.
func TestTokenSecretsNeedConfirmation(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password " + testkit.Password).AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.Get("/admin/account").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("tokenForm.identity.confirmedUntil", func(s string) bool { return s != "" }).
			Equals("tokenForm.identity.hasPassword", true).Equals("tokenForm.identity.hasPasskeys", false).Etc()
	})
	// Signing in counts as proof, for 5 minutes.
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{"name": "First"}).AssertRedirect("/admin/account")

	client.Travel(6 * time.Minute)
	client.Get("/admin/account").AssertProp("tokenForm.identity.confirmedUntil", nil)
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{"name": "CI"}).
		AssertForbidden().AssertJSONPath("confirm", true)
	// The admin's form gets it as an error, so its dialog stays open and asks.
	client.From("/admin/account").WithHeader("X-Inertia", "true").PostJSON("/admin/account/tokens", map[string]any{"name": "CI"}).
		AssertInvalid("confirm")
	tok := onlyToken(t, client, "ada@example.com")
	client.From("/admin/account").PostJSON("/admin/account/tokens/"+tok.ID+"/rotate", map[string]any{}).
		AssertForbidden().AssertJSONPath("confirm", true)
	if after := onlyToken(t, client, "ada@example.com"); after.RotatedAt != nil {
		t.Fatal("a token was rotated without confirmation")
	}

	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": testkit.Password}).AssertOK()
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{"name": "CI"}).AssertRedirect("/admin/account")
	client.From("/admin/account").PostJSON("/admin/account/tokens/"+tok.ID+"/rotate", map[string]any{}).AssertRedirect("/admin/account")

	// Revoking asks for nothing.
	client.Travel(6 * time.Minute)
	client.From("/admin/account").Delete("/admin/account/tokens/" + tok.ID).AssertRedirect("/admin/account")

	// A service account's tokens, on Users: the administrator confirms.
	client.From("/admin/users").PostJSON("/admin/users/service", map[string]any{"name": "Indexer", "role": "viewer"}).
		AssertRedirectContains("/admin/users/")
	var indexer string
	users, _ := accounts.ListUsers(client.Context())
	for _, u := range users {
		if u.Name == "Indexer" {
			indexer = u.ID
		}
	}
	client.Get("/admin/users/"+indexer).AssertProp("tokenForm.identity.confirmedUntil", nil)
	client.From("/admin/users/"+indexer).PostJSON("/admin/users/"+indexer+"/tokens", map[string]any{"name": "Index"}).
		AssertForbidden().AssertJSONPath("confirm", true)
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": testkit.Password}).AssertOK()
	client.From("/admin/users/"+indexer).PostJSON("/admin/users/"+indexer+"/tokens", map[string]any{"name": "Index"}).
		AssertRedirect("/admin/users/" + indexer)
}
