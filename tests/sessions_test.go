package tests

import (
	"maps"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/testkit"
)

// These tests cover SESSION_DRIVER=database: Pannier creates the sessions
// table itself, with a user_id that holds its UUID user IDs.

// newDatabaseSessionsApp runs Pannier with database sessions. Its /end-others
// route ends the signed-in user's other sessions, as a password change does.
func newDatabaseSessionsApp(t *testing.T, env map[string]string) *laraveltest.Client {
	t.Helper()
	vars := map[string]string{"SESSION_DRIVER": "database"}
	maps.Copy(vars, env)
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Post("/end-others", func(r *web.Request) *web.Response {
			return auth.Session[accounts.User]{}.Handle(r, func(r *web.Request) *web.Response {
				u := accounts.Current(r)
				if u == nil {
					return web.Abort(401)
				}
				r.Session().DestroyOtherSessions(u.AuthIdentifier())
				return web.NoContent()
			})
		})
	}}}, vars)
	return client
}

// sessionUsers returns the user_id of each row in the sessions table.
func sessionUsers(t *testing.T, client *laraveltest.Client, table string) []*string {
	t.Helper()
	ids, err := db.Table(table).OrderBy("last_activity").Pluck[*string](client.Context(), "user_id")
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// signedInRows counts the rows in table that belong to id.
func signedInRows(t *testing.T, client *laraveltest.Client, table, id string) int {
	t.Helper()
	n, err := db.Table(table).Where("user_id", "=", id).Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDatabaseSessions(t *testing.T) {
	client := newDatabaseSessionsApp(t, nil)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith, err := accounts.FindUserByEmail(client.Context(), "edith@example.com")
	if err != nil {
		t.Fatal(err)
	}

	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/admin/").AssertOK().AssertAuthenticated()
	if n := signedInRows(t, client, "sessions", edith.ID); n != 1 {
		t.Fatalf("got %d session rows for %s, want 1: %v", n, edith.ID, sessionUsers(t, client, "sessions"))
	}

	// The same user on a second device has a row of their own.
	laptop := client.NewBrowser()
	testkit.SignIn(laptop, "edith@example.com", "long-enough-password")
	laptop.Get("/admin/").AssertOK().AssertAuthenticated()
	if n := signedInRows(t, client, "sessions", edith.ID); n != 2 {
		t.Fatalf("got %d session rows after a second sign-in, want 2", n)
	}

	// Ending the other sessions deletes the first device's row, so it is
	// signed out, and keeps the laptop's.
	laptop.From("/admin/").Post("/end-others", nil).AssertNoContent()
	if n := signedInRows(t, client, "sessions", edith.ID); n != 1 {
		t.Fatalf("got %d session rows after ending the others, want 1", n)
	}
	client.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
	laptop.Get("/admin/").AssertOK().AssertAuthenticated()

	// Signing out deletes the laptop's row.
	laptop.Post("/admin/logout", nil).AssertRedirect("/admin/login")
	if n := signedInRows(t, client, "sessions", edith.ID); n != 0 {
		t.Fatalf("got %d session rows after signing out, want 0", n)
	}
	laptop.WithoutRedirects().Get("/admin/").AssertRedirect("/admin/login")
}

func TestDatabaseSessionsHonourSessionTable(t *testing.T) {
	client := newDatabaseSessionsApp(t, map[string]string{"SESSION_TABLE": "pannier_sessions"})
	// A PostgreSQL test database is migrated once and kept between tests, so
	// run the migration again under this test's SESSION_TABLE. On SQLite the
	// table is already there and the migration leaves it alone.
	if err := accounts.SessionsMigration.Run(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	ada, err := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.Get("/admin/").AssertOK().AssertAuthenticated()
	if n := signedInRows(t, client, "pannier_sessions", ada.ID); n != 1 {
		t.Fatalf("got %d rows in pannier_sessions, want 1", n)
	}
}

// A sessions table made by Laravel Go's session.CreateTable, with an integer
// user_id, is changed to hold Pannier's IDs, and a table that is already
// right is left alone.
func TestSessionsMigrationFixesAnIntegerUserID(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	if err := schema.Drop(ctx, "sessions"); err != nil {
		t.Fatal(err)
	}
	if err := schema.Create(ctx, "sessions", func(table *schema.Blueprint) {
		table.String("id").Primary()
		table.BigInteger("user_id").Nullable().Index()
		table.String("ip_address").Length(45).Nullable()
		table.Text("user_agent").Nullable()
		table.LongText("payload")
		table.Timestamp("last_activity").Index()
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := accounts.SessionsMigration.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	columns, err := schema.Columns(ctx, "sessions")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range columns {
		if c.Name == "user_id" && (strings.Contains(strings.ToLower(c.Type), "int") || !c.Nullable) {
			t.Fatalf("user_id is still %s (nullable %v)", c.Type, c.Nullable)
		}
	}
	if indexed, err := schema.HasIndex(ctx, "sessions", "user_id"); err != nil || !indexed {
		t.Fatalf("user_id lost its index (indexed %v, err %v)", indexed, err)
	}
}
