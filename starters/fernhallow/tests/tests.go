// Package tests builds the site for feature tests, from the same
// bootstrap.Options the binary runs.
package tests

import (
	"os"
	"testing"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/bootstrap"
	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// New returns a test client with a fresh database, the collections'
// tables made, and files stored on a fake disk. PANNIER_TEST_DATABASE_URL
// runs the tests on PostgreSQL.
func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_URL":           "http://example.com",
			"APP_DEBUG":         "true",
			"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"BCRYPT_ROUNDS":     "4",
			"CACHE_STORE":       "memory",
			"DATABASE_URL":      url,
			"OTEL_SDK_DISABLED": "true",
			"QUEUE_CONNECTION":  "sync",
			"SESSION_DRIVER":    "memory",
		}),
		laraveltest.RefreshDatabase,
		laraveltest.FakeDisk("public"),
	}, with...)
	client := laraveltest.New(t, bootstrap.Options(), with...)
	// pannier:migrate opens a connection of its own; a test runs in a
	// transaction, so the plan is applied in it instead.
	plan, err := store.PlanMigration(client.Context(), content.Pannier.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client
}

// Seeded returns a test client with the demo content loaded. It skips the
// test when there is no demo content: a site installed with
// `pannier-new --no-seed`, or one whose seed/ is deleted.
func Seeded(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	// Tests run in their package's directory, tests/feature.
	if _, err := os.Stat("../../seed/seed.json"); err != nil {
		t.Skip("no demo content in seed/; these tests check the site with it")
	}
	client := New(t, with...)
	client.Command("pannier:seed fernhallow").AssertSuccessful()
	return client
}
