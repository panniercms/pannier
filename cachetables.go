package pannier

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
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
// cache.CreateTables itself would refuse. It creates the tables
// store.FrameworkTablesOf lists, which Pannier also reserves: those on the
// default connection. An application that sets DB_CACHE_CONNECTION or
// DB_CACHE_LOCK_CONNECTION to another connection creates them there
// itself, and pannier:doctor says when the store does not work.
var cacheTablesMigration = db.Migration{
	Name: "2026_12_09_000615_create_cache_tables",
	Run: func(ctx context.Context) error {
		if err := store.CheckFrameworkTableNames(ctx); err != nil {
			return err
		}
		for _, t := range store.FrameworkTablesOf(ctx) {
			var define func(*schema.Blueprint)
			switch t.Kind {
			case store.TableCache:
				define = func(table *schema.Blueprint) {
					table.String("key").Primary()
					table.MediumText("value")
					table.Timestamp("expiration").Index()
				}
			case store.TableCacheLocks:
				define = func(table *schema.Blueprint) {
					table.String("key").Primary()
					table.String("owner")
					table.Timestamp("expiration").Index()
				}
			default:
				continue
			}
			if err := createMissing(ctx, t.Name, define); err != nil {
				return err
			}
		}
		return nil
	},
}

// createMissing creates the framework table name unless it exists. One
// that exists without the columns and unique keys Laravel Go's has is
// another table in its place, such as a collection's, and an error
// (store.CheckFrameworkTable).
func createMissing(ctx context.Context, name string, define func(*schema.Blueprint)) error {
	if err := store.CheckFrameworkTable(ctx, name); err != nil {
		return err
	}
	exists, err := schema.HasTable(ctx, name)
	if err != nil || exists {
		return err
	}
	return schema.Create(ctx, name, define)
}
