package accounts

import (
	"cmp"
	"context"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// SessionUserIDLength is the size of the sessions table's user_id column:
// a user's ID is a UUID written as text, 36 characters.
const SessionUserIDLength = 36

// SessionsMigration creates the table Laravel Go's database session driver
// (SESSION_DRIVER=database) uses, named by SESSION_TABLE ("sessions" by
// default). It has the columns of Laravel Go's session.CreateTable, but
// user_id is text: Pannier's user IDs are UUIDs, and the driver writes them as
// strings, which session.CreateTable's BigInteger column cannot hold on
// PostgreSQL.
//
// Every install gets the table, whichever driver it uses, so switching to
// the database driver needs no migration. When the table already exists, as
// when the application created it with session.CreateTable, the migration
// only turns an integer user_id into text and otherwise leaves it alone.
// The table is on the default connection; an application that sets
// SESSION_CONNECTION creates it on that connection itself.
var SessionsMigration = db.Migration{
	Name: "2026_12_09_000110_create_sessions_table",
	Run: func(ctx context.Context) error {
		table := SessionTable(ctx)
		exists, err := schema.HasTable(ctx, table)
		if err != nil {
			return err
		}
		if !exists {
			return schema.Create(ctx, table, func(table *schema.Blueprint) {
				table.String("id").Primary()
				table.String("user_id").Length(SessionUserIDLength).Nullable().Index()
				table.String("ip_address").Length(45).Nullable()
				table.Text("user_agent").Nullable()
				table.LongText("payload")
				table.Timestamp("last_activity").Index()
			})
		}
		// A table of the application's own that only shares the name is not
		// the session driver's; leave it alone.
		driver, err := schema.HasColumns(ctx, table, "id", "user_id", "payload", "last_activity")
		if err != nil || !driver {
			return err
		}
		columns, err := schema.Columns(ctx, table)
		if err != nil {
			return err
		}
		for _, c := range columns {
			if c.Name == "user_id" && strings.Contains(strings.ToLower(c.Type), "int") {
				return schema.Alter(ctx, table, func(table *schema.Blueprint) {
					table.String("user_id").Length(SessionUserIDLength).Nullable().Change()
				})
			}
		}
		return nil
	},
}

// SessionTable is the database session driver's table: SESSION_TABLE, or
// "sessions" when it is unset or ctx carries no application, as when a test
// migrates a bare connection.
func SessionTable(ctx context.Context) (table string) {
	defer func() {
		if recover() != nil {
			table = "sessions"
		}
	}()
	return cmp.Or(config.From(ctx).Session.Table, "sessions")
}
