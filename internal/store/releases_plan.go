package store

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// The release tables (ADR 0031, section 3) in the schema planner. Each
// collection with drafts has one, <collection>__release, with the columns
// of its own table and a _release_id, keyed by (id, _release_id): one row
// per record and release, holding the version the release pins. Its rows
// are derived from the release items, so the planner never converts them:
// when the collection's columns change, it rebuilds the table from the
// pinned versions, a safe step. A collection whose drafts are turned off
// loses its release table; its items stay, invalid, until they are removed.
//
// The release tables hold the default locale's column values only. Many-to-
// many links and other locales' values of the records a release holds are
// read from the pinned versions when a preview returns them.

// releaseSteps returns the steps that create, rebuild or drop the release
// tables. recorded holds the fields' shapes when the planner last applied a
// plan.
func releaseSteps(ctx context.Context, reg *pannierschema.Registry, have map[string]bool, recorded fieldShapes) ([]Step, error) {
	var steps []Step
	for _, c := range reg.Collections() {
		table := pannierschema.ReleaseTable(c)
		switch {
		case c.Drafts && !have[table]:
			n, err := pinnedCount(ctx, c, have)
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{
				Risk:    Safe,
				Summary: fmt.Sprintf("Create table %s for the release copies of %s (%d to fill in)", table, c.Name, n),
				apply:   func(ctx context.Context) error { return rebuildReleaseTable(ctx, reg, c, false) },
			})
		case c.Drafts:
			stale, err := releaseTableStale(ctx, c, recorded[c.Name])
			if err != nil {
				return nil, err
			}
			if !stale {
				continue
			}
			n, err := pinnedCount(ctx, c, have)
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{
				Risk:    Safe,
				Summary: fmt.Sprintf("Rebuild table %s from the %d version(s) releases pin, for the new fields of %s", table, n, c.Name),
				apply:   func(ctx context.Context) error { return rebuildReleaseTable(ctx, reg, c, true) },
			})
		case have[table]:
			n, err := pinnedCount(ctx, c, have)
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{
				Risk: Risky,
				Summary: fmt.Sprintf("Drop table %s: %s no longer has drafts, so its %d document(s) in releases cannot be published with them until they are removed",
					table, c.Name, n),
				apply: func(ctx context.Context) error { return schema.Drop(ctx, table) },
			})
		}
	}
	return steps, nil
}

// isReleaseTable reports whether table is c's release table.
func isReleaseTable(c *pannierschema.Collection, table string) bool {
	return table == pannierschema.ReleaseTable(c) && !isLinkTable(c, table)
}

// pinnedCount counts the items of c that publish a version: the rows its
// release table holds once filled.
func pinnedCount(ctx context.Context, c *pannierschema.Collection, have map[string]bool) (int, error) {
	if !have[ReleaseItemTable] {
		return 0, nil
	}
	return db.Table(ReleaseItemTable).WhereEq("subject", c.Name).WhereEq("action", string(ReleasePublish)).Count(ctx)
}

// releaseTableStale reports whether c's release table no longer has the
// columns c's table has, or one of its columns changes kind or size in this
// plan.
func releaseTableStale(ctx context.Context, c *pannierschema.Collection, recorded map[string]*fieldShape) (bool, error) {
	for _, f := range columnFields(c) {
		old := recordedFor(recorded, f)
		now := shapeOf(f)
		if old != nil && !old.legacy && (old.Kind != now.Kind || old.Max != now.Max || old.Places != now.Places) {
			return true, nil
		}
	}
	columns, err := schema.Columns(ctx, pannierschema.ReleaseTable(c))
	if err != nil {
		return false, err
	}
	have := map[string]bool{}
	for _, col := range columns {
		have[col.Name] = true
	}
	want := releaseColumns(c)
	if len(have) != len(want) {
		return true, nil
	}
	for _, name := range want {
		if !have[name] {
			return true, nil
		}
	}
	return false, nil
}

// releaseColumns names the columns of c's release table.
func releaseColumns(c *pannierschema.Collection) []string {
	var out []string
	for _, col := range systemColumns {
		out = append(out, col.name)
	}
	out = append(out, releaseIDColumn)
	for _, f := range columnFields(c) {
		out = append(out, f.Name)
	}
	return out
}

// rebuildReleaseTable creates c's release table, dropping it first when
// drop is set, and fills it from the versions the items of c pin.
func rebuildReleaseTable(ctx context.Context, reg *pannierschema.Registry, c *pannierschema.Collection, drop bool) error {
	table := pannierschema.ReleaseTable(c)
	if drop {
		if err := schema.Drop(ctx, table); err != nil {
			return err
		}
	}
	sqlite := isSQLite(ctx)
	if err := schema.Create(ctx, table, func(t *schema.Blueprint) {
		t.UUID("id")
		t.BigInteger("version")
		t.Timestamp("created_at")
		t.Timestamp("updated_at")
		t.String("created_by").Length(100).Nullable()
		t.String("updated_by").Length(100).Nullable()
		t.String(ownerColumn).Length(100).Nullable()
		t.UUID(releaseIDColumn).Index()
		for _, f := range columnFields(c) {
			// No unique index: one record is in several releases, and
			// publishing checks unique values against the live records.
			g := *f
			g.Unique = false
			addFieldColumn(t, &g, sqlite)
		}
		t.Primary("id", releaseIDColumn)
	}); err != nil {
		return err
	}
	ok, err := schema.HasTable(ctx, ReleaseItemTable)
	if err != nil || !ok {
		return err
	}
	var rows []releaseItemRow
	if err := db.Table(ReleaseItemTable).WhereEq("subject", c.Name).WhereEq("action", string(ReleasePublish)).GetInto(ctx, &rows); err != nil {
		return err
	}
	s := &Store{reg: reg}
	for _, r := range rows {
		v, err := version.Get(ctx, c.Name, r.SubjectID, r.Version)
		if err != nil {
			continue // A record whose history is gone: its item is invalid.
		}
		row, err := s.releaseCopyRow(c, v)
		if err != nil {
			return err
		}
		row[releaseIDColumn] = r.ReleaseID
		if err := db.Table(table).Insert(ctx, row); err != nil {
			return err
		}
	}
	return nil
}
