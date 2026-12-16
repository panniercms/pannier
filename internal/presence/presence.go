// Package presence records who has a document open in the admin (ADR 0028).
//
// Each open editor posts a heartbeat every BeatEvery; the heartbeat writes
// one row per browser tab to Table. A row seen within FreshFor counts;
// older rows are ignored and deleted now and then. Everything goes through
// the database, so it works on several servers and with both drivers.
//
// The package only stores and reads rows. Who may see them is decided by
// the admin handlers, which check the collection's permissions first.
package presence

import (
	"context"
	"math/rand/v2"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
)

// Table holds one row per open editor tab.
var Table = brand.Table("presence")

// Migration creates Table.
var Migration = db.Migration{
	Name: "2026_12_08_000060_create_pannier_presence_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, Table, func(table *schema.Blueprint) {
			// The user's ID and the tab's session, so a user can only
			// ever write their own rows.
			table.String("id").Length(191).Primary()
			table.UUID("user_id")
			table.Foreign("user_id").References(accounts.User{}.TableName(), "id").CascadeOnDelete()
			table.String("session").Length(64)
			table.String("collection").Length(100)
			table.String("record_id").Length(64)
			table.Boolean("editing")
			table.BigInteger("based_on")
			table.Timestamp("started_at")
			table.Timestamp("seen_at").Index()
			table.Index("collection", "record_id")
		})
	},
}

const (
	// BeatEvery is how often an open editor sends a heartbeat.
	BeatEvery = 15 * time.Second
	// FreshFor is how recent a row must be to count: three beats, so one
	// late beat does not make someone vanish.
	FreshFor = 45 * time.Second
	// pruneOdds is one in how many heartbeats also deletes stale rows.
	pruneOdds = 10
)

// Visit is what a heartbeat reports about one tab.
type Visit struct {
	UserID     string
	Session    string
	Collection string
	RecordID   string
	// Editing is true while the tab has unsaved changes.
	Editing bool
	// BasedOn is the version the tab's editor started from.
	BasedOn int64
}

// Row is a fresh row, with its user's name.
type Row struct {
	ID         string    `db:"id"`
	UserID     string    `db:"user_id"`
	Session    string    `db:"session"`
	Collection string    `db:"collection"`
	RecordID   string    `db:"record_id"`
	Editing    bool      `db:"editing"`
	BasedOn    int64     `db:"based_on"`
	StartedAt  time.Time `db:"started_at"`
	SeenAt     time.Time `db:"seen_at"`
	Name       string    `db:"name"`
}

func rowID(userID, session string) string { return userID + "/" + session }

// Beat records v at now. A tab that stays on the same document keeps the
// time it opened it; a tab that moved to another document starts again.
func Beat(ctx context.Context, v Visit, now time.Time) error {
	now = now.UTC()
	id := rowID(v.UserID, v.Session)
	n, err := db.Table(Table).WhereEq("id", id).
		WhereEq("collection", v.Collection).WhereEq("record_id", v.RecordID).
		Update(ctx, db.Values{"editing": v.Editing, "based_on": v.BasedOn, "seen_at": now})
	if err != nil {
		return err
	}
	if n == 0 {
		_, err = db.Table(Table).Upsert(ctx, []db.Values{{
			"id": id, "user_id": v.UserID, "session": v.Session,
			"collection": v.Collection, "record_id": v.RecordID,
			"editing": v.Editing, "based_on": v.BasedOn, "started_at": now, "seen_at": now,
		}}, []string{"id"}, []string{"collection", "record_id", "editing", "based_on", "started_at", "seen_at"})
		if err != nil {
			return err
		}
	}
	if rand.IntN(pruneOdds) == 0 {
		return Prune(ctx, now)
	}
	return nil
}

// Leave deletes a tab's row, when the tab closes or leaves the document.
func Leave(ctx context.Context, userID, session string) error {
	_, err := db.Table(Table).WhereEq("id", rowID(userID, session)).Delete(ctx)
	return err
}

// Prune deletes the rows that are no longer fresh at now.
func Prune(ctx context.Context, now time.Time) error {
	_, err := db.Table(Table).Where("seen_at", "<", now.UTC().Add(-FreshFor)).Delete(ctx)
	return err
}

// On returns the fresh rows of a collection's records, earliest first: of
// the records ids names, or of every record when ids is nil. It is one
// query, for an editor's heartbeat and for a page of the document list.
func On(ctx context.Context, collection string, ids []string, now time.Time) ([]Row, error) {
	if ids != nil && len(ids) == 0 {
		return nil, nil
	}
	users := accounts.User{}.TableName()
	q := db.Table(Table+" as p").
		Join(users+" as u", "u.id", "=", "p.user_id").
		Select("p.id", "p.user_id", "p.session", "p.collection", "p.record_id", "p.editing",
			"p.based_on", "p.started_at", "p.seen_at", "u.name").
		Where("p.collection", "=", collection).
		Where("p.seen_at", ">=", now.UTC().Add(-FreshFor))
	if ids != nil {
		q = q.WhereIn("p.record_id", ids)
	}
	var rows []Row
	err := q.OrderBy("p.started_at").OrderBy("p.id").GetInto(ctx, &rows)
	return rows, err
}

// Clear deletes every row: after a restore, the rows that came with the
// backup describe tabs that were open when it was made. Before the
// migration has created the table, it does nothing.
func Clear(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, Table); err != nil || !has {
		return err
	}
	_, err := db.Table(Table).Delete(ctx)
	return err
}
