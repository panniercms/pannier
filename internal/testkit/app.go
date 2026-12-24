// Package testkit holds the helpers that Pannier's black-box tests share:
// the tests in tests/ and the few beside the code in the root package that
// need a hook from export_test.go. It is for tests only.
package testkit

import (
	"maps"
	"os"
	"regexp"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Password is the password the tests give the users they create.
const Password = "long-enough-password"

// SignIn signs in to the admin with the email and password.
func SignIn(client *laraveltest.Client, email, password string) *webtest.Response {
	return client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": email, "password": password})
}

// NewAppWith runs Pannier, configured by configure, inside a Laravel Go
// application with the given options, such as its routes or packages
// beside Pannier, and environment
// variables that replace the tests' own. It uses SQLite in memory, or the
// PostgreSQL database PANNIER_TEST_DATABASE_URL names.
func NewAppWith(t *testing.T, configure func(*pannier.Config), options laravel.Options, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	cfg := pannier.Config{Collections: []*schema.Collection{
		{Name: "authors", Singular: "Author", Fields: []*schema.Field{schema.Text("name", schema.Required), schema.Email("email", schema.Private)}},
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title", schema.Unique),
			schema.Select("status", []string{"draft", "published"}, schema.Default("draft")),
			schema.Relation("author", "authors"),
			schema.Relations("reviewers", "authors"),
			schema.RichText("body"),
			schema.JSON("meta"),
			schema.Email("contact"),
			schema.URL("website"),
			schema.Color("accent"),
			schema.Media("cover", schema.Accept("image/*")),
		}},
	}}
	if configure != nil {
		configure(&cfg)
	}
	cms := pannier.MustNew(cfg)
	return NewAppFor(t, cms, options, env), cms
}

// NewAppFor is NewAppWith for a Pannier the test made, so that routes in
// options can use it, as a site's routes/web.go uses its content.Pannier.
func NewAppFor(t *testing.T, cms *pannier.Pannier, options laravel.Options, env map[string]string) *laraveltest.Client {
	t.Helper()
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	// Pannier first, then any the test adds, such as a payment provider's.
	options.Packages = append([]laravel.Package{cms}, options.Packages...)
	options.Drivers = []db.Driver{sqlite.Driver, postgres.Driver}
	vars := map[string]string{
		"APP_ENV":           "testing",
		"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"APP_CIPHER":        "aes-256-gcm",
		"BCRYPT_ROUNDS":     "4",
		"DATABASE_URL":      url,
		"SESSION_DRIVER":    "memory",
		"CACHE_STORE":       "memory",
		"QUEUE_CONNECTION":  "sync",
		"OTEL_SDK_DISABLED": "true",
	}
	maps.Copy(vars, env)
	OnlySite(t)
	client := laraveltest.New(t, options,
		laraveltest.Env(vars),
		laraveltest.RefreshDatabase,
		laraveltest.FakeDisk("public", "local"),
	)
	plan, err := store.PlanMigration(client.Context(), cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client
}

// TokenPattern matches an API token in pannier:token's output.
var TokenPattern = regexp.MustCompile(`pannier_1_[A-Za-z0-9_-]{43}`)

// Token creates a user with the role and returns an API token for them.
func Token(t *testing.T, client *laraveltest.Client, email, role string) string {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password " + Password).AssertSuccessful()
	out := client.Command("pannier:token " + email).AssertSuccessful()
	plain := TokenPattern.FindString(out.Stdout)
	if plain == "" {
		t.Fatalf("no token in output: %s", out.Stdout)
	}
	return plain
}

// TokenWith creates a user with the role and a token for them with the
// extra pannier:token flags, and returns the token's text.
func TokenWith(t *testing.T, client *laraveltest.Client, email, role, flags string) string {
	t.Helper()
	if _, err := accounts.FindUserByEmail(client.Context(), email); err != nil {
		client.Command("pannier:user " + email + " --role " + role + " --password " + Password).AssertSuccessful()
	}
	out := client.Command("pannier:token " + email + " " + flags).AssertSuccessful()
	plain := TokenPattern.FindString(out.Stdout)
	if plain == "" {
		t.Fatalf("no token in output: %s", out.Stdout)
	}
	return plain
}
