// Package testdb opens a database for tests of Pannier's core packages.
//
// Tests use an in-memory SQLite database by default. Set
// PANNIER_TEST_DATABASE_URL to a PostgreSQL URL to run the same tests against
// PostgreSQL; CI does both. Each test starts from empty tables, so Postgres
// test packages must not run in parallel (go test -p 1).
package testdb

import (
	"context"
	"os"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
)

// Open returns a context carrying a fresh database with migrations applied.
func Open(t testing.TB, migrations ...db.Migration) context.Context {
	t.Helper()
	return OpenListening(t, nil, migrations...)
}

// OpenListening is Open with a listener that sees every query, for tests
// that count them.
func OpenListening(t testing.TB, listener func(context.Context, db.ExecutedQuery), migrations ...db.Migration) context.Context {
	t.Helper()
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	conn, err := db.Open(db.Config{URL: url, Name: "test", Listener: listener}, sqlite.Driver, postgres.Driver)
	if err != nil {
		t.Fatalf("testdb: open %s: %v", url, err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx := conn.Context(t.Context())
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Fresh(ctx); err != nil {
		t.Fatalf("testdb: migrate: %v", err)
	}
	return ctx
}
