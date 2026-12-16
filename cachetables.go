package pannier

import (
	"cmp"
	"context"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// cacheTablesMigration creates the tables Laravel Go's database cache
// store (CACHE_STORE=database, or a failover list that names it) keeps its
// values and locks in: DB_CACHE_TABLE ("cache") and DB_CACHE_LOCK_TABLE
// ("cache_locks"), with the columns of Laravel Go's cache.CreateTables.
// Pannier counts its rate limits, sign-in lockouts, agent limits and the
// redirects' reload token in the cache, so without the tables every one
// of those requests failed on the database store.
//
// Every install gets the tables, whichever store it uses, so switching to
// the database store needs no migration, as for the sessions table
// (accounts.SessionsMigration). A table that already exists, as when the
// application created it with cache.CreateTables, is left alone, which
// cache.CreateTables itself would refuse. The tables are on the default
// connection; an application that sets DB_CACHE_CONNECTION or
// DB_CACHE_LOCK_CONNECTION creates them on that connection itself, and
// pannier:doctor says when the store does not work.
var cacheTablesMigration = db.Migration{
	Name: "2026_12_09_000615_create_cache_tables",
	Run: func(ctx context.Context) error {
		values, locks := cacheTables(ctx)
		if err := createMissing(ctx, values, func(table *schema.Blueprint) {
			table.String("key").Primary()
			table.MediumText("value")
			table.Timestamp("expiration").Index()
		}); err != nil {
			return err
		}
		return createMissing(ctx, locks, func(table *schema.Blueprint) {
			table.String("key").Primary()
			table.String("owner")
			table.Timestamp("expiration").Index()
		})
	},
}

func createMissing(ctx context.Context, name string, define func(*schema.Blueprint)) error {
	exists, err := schema.HasTable(ctx, name)
	if err != nil || exists {
		return err
	}
	return schema.Create(ctx, name, define)
}

// cacheTables are the database cache store's tables, as configured, or
// Laravel Go's defaults when ctx carries no application, as when a test
// migrates a bare connection.
func cacheTables(ctx context.Context) (values, locks string) {
	values, locks = "cache", "cache_locks"
	defer func() { _ = recover() }()
	cfg := config.From(ctx).Cache
	return cmp.Or(cfg.Table, values), cmp.Or(cfg.LockTable, locks)
}
