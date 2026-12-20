package pannier_test

import (
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/agents"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// With CACHE_STORE=database, everything that counts in the cache works on
// the tables Pannier's own migrations make, under the configured names:
// agent tool calls (their limits), the API's throttles and a lock. Before
// Pannier made the tables, every one of these failed as an internal error.
func TestTheDatabaseCacheStoreWorks(t *testing.T) {
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "products", Singular: "Product", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
		}})
		cfg.Agents = &agents.Config{}
	}, laravel.Options{}, map[string]string{
		"CACHE_STORE":         "database",
		"DB_CACHE_TABLE":      "site_cache",
		"DB_CACHE_LOCK_TABLE": "site_cache_locks",
	})
	// A PostgreSQL test database is migrated once and kept between tests, so
	// run the migration again under this test's table names. On SQLite the
	// tables are already there and the migration leaves them alone.
	if err := pannier.CacheTablesMigration.Run(client.Context()); err != nil {
		t.Fatal(err)
	}

	agent := testkit.AgentToken(t, client, "ada@example.com", "editor", "")
	s := testkit.Connect(t, client, agent, "")
	for range 2 {
		testkit.MustCall(t, s, "list_records", map[string]any{"collection": "products"})
	}

	rest := testkit.Token(t, client, "grace@example.com", "editor")
	client.WithToken(rest).GetJSON("/api/v1/products").AssertOK()
	// A guest is throttled per address, and a failed sign-in counts towards
	// a lockout.
	client.GetJSON("/api/v1/articles").AssertForbidden()
	if res := testkit.SignIn(client, "ada@example.com", "not-the-password"); res.Status >= 500 {
		t.Fatalf("a failed sign-in: %d %s", res.Status, res.Body)
	}

	ctx := client.Context()
	lock := cache.Lock("pannier-test", time.Minute)
	if got, err := lock.Acquire(ctx); err != nil || !got {
		t.Fatalf("lock: %v, %v", got, err)
	}
	if _, err := lock.Release(ctx); err != nil {
		t.Fatal(err)
	}
	// The counts are in the configured table.
	if n, err := db.Table("site_cache").Count(ctx); err != nil || n == 0 {
		t.Fatalf("site_cache holds %d rows (%v)", n, err)
	}
}
