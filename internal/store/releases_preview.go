package store

import (
	"context"
	"slices"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Previewing a release (ADR 0031, section 3; ADR 0032): a read of published
// copies with the release laid over them. A collection's records are its
// published table without the records the release holds, and the release
// table's rows for the release (minus the records it unpublishes), so
// filters, sorting, search and paging run over what the site would show
// once the release is published. The records a release holds are then
// read from their pinned versions, with their many-to-many links and
// every locale; filters on those links, and on other locales' values, see
// the published ones.

// checkRelease checks a read through a release: read on access.Releases,
// and a release that exists. Previewing also needs the preview action on
// each collection the read reaches, which allowRead asks for.
func (s *Store) checkRelease(ctx context.Context, p access.Principal, id string) error {
	if id == "" {
		return nil
	}
	if d := s.decide(ctx, p, access.Read, access.Releases); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	_, err := findRelease(ctx, id)
	return err
}

// throughRelease returns src as a read through release id sees it, for a
// collection with drafts read in its published copies.
func throughRelease(src source, id string) source {
	if id != "" && src.published && src.c.Drafts {
		src.release = id
	}
	return src
}

// base returns the table src's queries start from: its table, or for a
// read through a release, the published copies with the release laid over
// them, under the published table's name so every condition that names it
// still applies.
func (src source) base(alias string) *db.Query {
	if src.release == "" {
		if alias == src.table {
			return db.Table(src.table)
		}
		return db.Table(src.table + " as " + alias)
	}
	return db.TableSub(src.overlay(), alias)
}

// overlay is the union of published copies and release copies that a read
// through a release sees.
func (src source) overlay() *db.Query {
	c := src.c
	pub := src.table
	rel := pannierschema.ReleaseTable(c)
	held := db.Table(ReleaseItemTable).Select("subject_id").
		WhereEq("release_id", src.release).WhereEq("subject", c.Name)
	var columns []string
	for _, col := range systemColumns {
		columns = append(columns, col.name)
	}
	for _, f := range columnFields(c) {
		columns = append(columns, f.Name)
	}
	quote := func(s string) string { return `"` + s + `"` }
	var live, pinned []string
	for _, col := range columns {
		live = append(live, quote(pub)+"."+quote(col))
		pinned = append(pinned, `"r".`+quote(col))
	}
	live = append(live, quote(pub)+"."+quote(publishedAtColumn), quote(pub)+"."+quote(firstPublishedAtColumn))
	// A record the release publishes for the first time has not been
	// published yet: it reads as published when it was last saved.
	pinned = append(pinned,
		`coalesce("p".`+quote(publishedAtColumn)+`, "r".`+quote("updated_at")+`) as `+quote(publishedAtColumn),
		`coalesce("p".`+quote(firstPublishedAtColumn)+`, "r".`+quote("created_at")+`) as `+quote(firstPublishedAtColumn))
	first := db.Table(pub).SelectRaw(strings.Join(live, ", ")).WhereNotIn("id", held)
	second := db.Table(rel+" as r").
		LeftJoinOn(pub+" as p", func(j *db.Query) *db.Query { return j.WhereColumn("p.id", "=", "r.id") }).
		SelectRaw(strings.Join(pinned, ", ")).
		WhereEq("r."+releaseIDColumn, src.release)
	return first.UnionAll(second)
}

// layRelease replaces the values of the records a release holds with their
// pinned versions: every field, many-to-many links and locales included,
// as the read's locale and field view see them.
func (s *Store) layRelease(ctx context.Context, sh *shape, records []Record) error {
	src := sh.src
	if src.release == "" || sh.c == nil || len(records) == 0 {
		return nil
	}
	c := sh.c
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r["id"].(string))
	}
	var rows []releaseItemRow
	if err := db.Table(ReleaseItemTable).WhereEq("release_id", src.release).WhereEq("subject", c.Name).
		WhereEq("action", string(ReleasePublish)).WhereIn("subject_id", ids).GetInto(ctx, &rows); err != nil {
		return err
	}
	numbers := map[string]int64{}
	for _, r := range rows {
		numbers[r.SubjectID] = r.Version
	}
	pinned, err := version.Pinned(ctx, c.Name, numbers)
	if err != nil {
		return err
	}
	for _, r := range records {
		v, ok := pinned[r["id"].(string)]
		if !ok {
			continue
		}
		main, side, _, err := s.snapshotOf(c, v, nil, sh.fv)
		if err != nil {
			return err
		}
		for _, f := range c.Fields {
			if _, ok := main[f.Name]; !ok && f.RenamedFrom != "" {
				main[f.Name] = main[f.RenamedFrom]
			}
		}
		rec := main
		if c.IsLocalized() {
			rec = s.viewRecord(c, main, side, src.view)
		}
		for key := range r {
			if key == PublishedAtKey || key == FirstPublishedAtKey {
				continue
			}
			if value, ok := rec[key]; ok {
				if f := c.Field(key); f != nil && (f.Kind == pannierschema.KindRelations || f.Kind == pannierschema.KindMultiSelect) && value == nil {
					value = []string{}
				}
				r[key] = value
			}
		}
	}
	return nil
}

// releaseVisible returns which of the IDs, records of target, a read
// through a release finds: those published and not unpublished by the
// release, and those the release publishes.
func releaseVisible(ctx context.Context, release string, target *pannierschema.Collection, ids []string) (map[string]bool, error) {
	found, err := existingIDs(ctx, pannierschema.PublishedTable(target), ids)
	if err != nil {
		return nil, err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	if len(ids) == 0 {
		return found, nil
	}
	var rows []releaseItemRow
	if err := db.Table(ReleaseItemTable).WhereEq("release_id", release).WhereEq("subject", target.Name).
		WhereIn("subject_id", ids).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		found[r.SubjectID] = r.Action == string(ReleasePublish)
	}
	return found, nil
}
