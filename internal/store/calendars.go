package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Blocked ranges (ADR 0050, calendar sync): the events of a calendar a
// lane imports, such as a booking site's calendar for a room, kept as the
// ranges they take in the collection's own form, dates or date-times in
// UTC. The collection's NoOverlap rule on its timeline's lanes and range
// refuses a write that overlaps one, as it refuses a record in the way,
// and names the calendar. They are not records: they have no history, and
// each successful fetch replaces its calendar's ranges whole. Their
// calendars are kept by internal/calendar.

// BlocksTable holds the blocked ranges.
var BlocksTable = brand.Table("calendar_blocks")

// BlocksMigration creates the blocked ranges' table.
var BlocksMigration = db.Migration{
	Name: "2026_12_17_000020_create_pannier_calendar_blocks_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, BlocksTable, func(table *schema.Blueprint) {
			table.ID()
			// The imported calendar the range came from.
			table.String("source_id").Length(36)
			// Its name, as the refusal and the timeline say it.
			table.String("source").Length(80)
			table.String("collection").Length(64)
			table.String("lane").Length(36)
			// [start_at, end_at) as the collection's start and end fields
			// hold them: "2026-12-19", or "2026-12-19T14:00:00Z".
			table.String("start_at").Length(32)
			table.String("end_at").Length(32)
			table.Index("collection", "lane", "start_at")
			table.Index("source_id")
		})
	},
}

// Block is a blocked range.
type Block struct {
	// SourceID is the imported calendar's ID, and Source its name.
	SourceID string `db:"source_id" json:"sourceId"`
	Source   string `db:"source" json:"source"`
	// Collection and Lane say where it blocks: the lane is the record of
	// the timeline's lanes, such as a room.
	Collection string `db:"collection" json:"-"`
	Lane       string `db:"lane" json:"lane"`
	// Start and End are the range [Start, End), in the form of the
	// collection's start and end fields.
	Start string `db:"start_at" json:"start"`
	End   string `db:"end_at" json:"end"`
}

// CanonicalID is a record's ID as calendar sync stores and compares it:
// lower case. A record's ID is a UUID; PostgreSQL reads one in any case as
// the same record, while the calendar tables hold text, so a lane's ID is
// lowered before it is stored or compared there.
func CanonicalID(id string) string { return strings.ToLower(id) }

// ErrBlocksUnavailable is a collection's blocked ranges that cannot be
// read because their table does not exist, or calendar sync's migrations
// have not all run (pannier:migrate not run): what is free cannot be told.
var ErrBlocksUnavailable = errors.New("store: the blocked ranges' table does not exist or its migrations have not all run; run pannier:migrate")

// CanonicalLanesMigration names calendar sync's migration that lowers the
// lane IDs of rows written before IDs were stored lower case, and clears
// old failure details (internal/calendar). Until Laravel Go's migrations
// table records it, a blocked range may name its lane in another case,
// which the lower-case comparisons here miss: the blocked ranges are not
// ready (BlocksReady).
const CanonicalLanesMigration = "2026_12_18_000030_canonicalize_pannier_calendar_lanes"

// migrationsTable is Laravel Go's table of the migrations that have run
// (db.Migrator), which records a migration in the transaction it runs in.
const migrationsTable = "migrations"

// MigrationRan reports whether Laravel Go's migrations table records the
// migration called name: an explicit mark that it ran to the end, where
// the tables and columns it leaves behind may exist before its data is
// put right. An error is a database that could not say.
func MigrationRan(ctx context.Context, name string) (bool, error) {
	ok, err := schema.HasTable(ctx, migrationsTable)
	if err != nil || !ok {
		return false, err
	}
	n, err := db.Table(migrationsTable).WhereEq("migration", name).Count(ctx)
	return n > 0, err
}

// ReplaceBlocks replaces the ranges of one imported calendar with blocks,
// which must all be of its collection and lane, in one transaction. It
// locks the lane's row first, as NoOverlap does, so a write checking that
// lane sees the old ranges or the new, never half. A lane that does not
// exist (deleted meanwhile) is ErrNotFound, and nothing is written.
func ReplaceBlocks(ctx context.Context, sourceID, source, collection, lanesTable, lane string, blocks []Block) error {
	lane = CanonicalID(lane)
	return db.Transaction(ctx, func(ctx context.Context) error {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(lanesTable).Select("id").WhereEq("id", lane).LockForUpdate().GetInto(ctx, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrNotFound
		}
		if _, err := db.Table(BlocksTable).WhereEq("source_id", sourceID).Delete(ctx); err != nil {
			return err
		}
		for i := 0; i < len(blocks); i += 200 {
			batch := make([]db.Values, 0, 200)
			for _, b := range blocks[i:min(i+200, len(blocks))] {
				batch = append(batch, db.Values{
					"source_id": sourceID, "source": source, "collection": collection, "lane": lane,
					"start_at": b.Start, "end_at": b.End,
				})
			}
			if err := db.Table(BlocksTable).Insert(ctx, batch...); err != nil {
				return err
			}
		}
		return nil
	})
}

// RenameBlocks gives an imported calendar's ranges its new name.
func RenameBlocks(ctx context.Context, sourceID, source string) error {
	_, err := db.Table(BlocksTable).WhereEq("source_id", sourceID).Update(ctx, db.Values{"source": source})
	return err
}

// DeleteBlocks forgets an imported calendar's ranges.
func DeleteBlocks(ctx context.Context, sourceID string) error {
	_, err := db.Table(BlocksTable).WhereEq("source_id", sourceID).Delete(ctx)
	return err
}

// BlocksReady reports whether the blocked ranges' table exists and
// calendar sync's last migration of them (CanonicalLanesMigration) has
// run; an error is a database that could not say.
func BlocksReady(ctx context.Context) (bool, error) {
	ok, err := schema.HasTable(ctx, BlocksTable)
	if err != nil || !ok {
		return false, err
	}
	return MigrationRan(ctx, CanonicalLanesMigration)
}

// Blocks returns every range of collection that overlaps [from, to) in the
// lanes named, or in every lane when lanes is empty, by start, in one
// query, so a range is never missed between pages: a site's availability
// must see them all. It reads no permission: the caller decides who may
// see them (the timeline shows a lane's ranges to whoever sees the lane).
// Without the table (pannier:migrate not run) it is ErrBlocksUnavailable,
// never an empty answer, which would say every lane is free.
func Blocks(ctx context.Context, collection string, lanes []string, from, to string) ([]Block, error) {
	ready, err := BlocksReady(ctx)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, ErrBlocksUnavailable
	}
	q := db.Table(BlocksTable).WhereEq("collection", collection).WhereLt("start_at", to).WhereGt("end_at", from)
	if len(lanes) > 0 {
		canonical := make([]string, len(lanes))
		for i, l := range lanes {
			canonical[i] = CanonicalID(l)
		}
		q = q.WhereIn("lane", canonical)
	}
	out := []Block{}
	if err := q.Select("source_id", "source", "collection", "lane", "start_at", "end_at").
		OrderBy("start_at").OrderBy("id").GetInto(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// checkBlocks refuses a write whose range overlaps a blocked range of its
// lane, when o is the collection's NoOverlap rule on its timeline's lanes
// and range. The lane is locked already (checkOverlap).
func (s *Store) checkBlocks(ctx context.Context, p access.Principal, c *pannierschema.Collection, o *pannierschema.Overlap, group, start, end any) error {
	if !c.ImportsCalendars() || c.LaneOverlap() != o {
		return nil
	}
	lane, _ := group.(string)
	if lane == "" {
		return nil
	}
	lane = CanonicalID(lane)
	// Fail closed: without the table there is no telling what is blocked.
	ready, err := BlocksReady(ctx)
	if err != nil {
		return fmt.Errorf("store: blocked ranges: %w", err)
	}
	if !ready {
		return NewConflictError(i18n.M("server.calendars.notMigrated"))
	}
	var found []Block
	err = db.Table(BlocksTable).WhereEq("collection", c.Name).WhereEq("lane", lane).
		WhereLt("start_at", rangeText(end)).WhereGt("end_at", rangeText(start)).
		Select("source_id", "source", "collection", "lane", "start_at", "end_at").
		OrderBy("start_at").Limit(1).GetInto(ctx, &found)
	if err != nil {
		return fmt.Errorf("store: blocked ranges: %w", err)
	}
	if len(found) == 0 {
		return nil
	}
	b := found[0]
	if name, ok := s.groupTitle(ctx, p, c, o, group); ok {
		return invalidField(o.Start, i18n.M("server.rules.blocked", "group", name, "source", b.Source, "start", i18n.Date(b.Start), "end", i18n.Date(b.End)))
	}
	// A lane the writer may not read: neither it nor its calendar's name.
	return invalidField(o.Start, i18n.M("server.rules.blockedHidden", "group", c.FieldLabel(c.Field(o.Group))))
}

// Holding returns which of the records named hold their lane, as the
// collection's NoOverlap rule on its timeline's lanes and range decides
// (Unless, a cancelled booking, does not), read from the stored values
// whatever a reader may see of them. Without such a rule every record
// holds. A calendar feed leaves out the others.
func (s *Store) Holding(ctx context.Context, collection string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, ErrUnknownCollection
	}
	o := c.LaneOverlap()
	if o == nil || o.Unless == nil || len(ids) == 0 {
		return out, nil
	}
	for i := 0; i < len(ids); i += 500 {
		q := db.Table(c.Name).Select("id").WhereIn("id", ids[i:min(i+500, len(ids))])
		q, err := compileApp(q, "id", working(c), o.Unless, "", 0)
		if err != nil {
			return nil, fmt.Errorf("store: rule %s: %w", o.Group, err)
		}
		var rows []struct {
			ID string `db:"id"`
		}
		if err := q.GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.ID] = false
		}
	}
	return out, nil
}

// BlockValue writes an instant as a range's value of a field of kind: a
// date in loc, or a date-time in UTC.
func BlockValue(kind pannierschema.Kind, t time.Time, loc *time.Location) string {
	if kind == pannierschema.KindDate {
		return t.In(loc).Format(time.DateOnly)
	}
	return t.UTC().Format(time.RFC3339)
}
