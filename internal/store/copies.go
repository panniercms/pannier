package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/validation"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// A collection with drafts (ADR 0024) keeps two copies of each record: the
// working copy in the collection's own table, which every save changes,
// and the published copy in its published table, which publishing writes.
// Reads return published copies unless they ask for drafts. A collection
// without drafts has one table, whose records are all published.

// source is a table that holds a collection's records: the collection's own
// table (the working copies, for a collection with drafts) or its
// published table.
type source struct {
	c         *schema.Collection
	table     string
	published bool
	// view is the locale reads resolve localized fields in, or nil for the
	// default locale (ADR 0029, locales.go).
	view *localeView
	// rule narrows the records a read reaches to those the principal owns
	// (ADR 0043, owner.go), or is nil for every record. from applies it.
	rule *recordRule
	// release is the ID of the release a read of published copies sees
	// laid over them (ADR 0031, releases_preview.go), or "".
	release string
}

// reaching returns src narrowed to the records rule reaches.
func (src source) reaching(rule *recordRule) source {
	src.rule = rule
	return src
}

// working returns c's own table.
func working(c *schema.Collection) source { return source{c: c, table: c.Name} }

// published returns the published table of c, a collection with drafts.
func published(c *schema.Collection) source {
	return source{c: c, table: schema.PublishedTable(c), published: true}
}

// readSource returns where a read of c finds its records: the working
// copies when it asks for drafts or c has none, else the published copies.
func readSource(c *schema.Collection, draft bool) source {
	if c.Drafts && !draft {
		return published(c)
	}
	return working(c)
}

// link returns the link table of a many-to-many field for this table's
// records.
func (src source) link(f *schema.Field) string { return schema.LinkTableOf(src.table, f) }

// metaColumns returns the columns this table has besides the system
// columns and fields: the working table of a collection with drafts records
// which version is published, and a published table when it was published.
// Both record when the record was first published, which the working table
// keeps after an unpublish and the published table copies, so reads of
// either filter and sort by it on a column of their own.
func (src source) metaColumns() []string {
	switch {
	case src.published:
		return []string{publishedAtColumn, firstPublishedAtColumn}
	case src.c.Drafts:
		return []string{publishedVersionColumn, firstPublishedAtColumn}
	}
	return nil
}

// The columns that drafts add. Their leading underscore keeps them apart
// from field names, which start with a letter.
const (
	publishedVersionColumn = "_published_version"
	publishedAtColumn      = "_published_at"
	firstPublishedAtColumn = "_first_published_at"
)

// The keys a record of a collection with drafts has besides its fields and
// system fields. Every one starts with an underscore.
const (
	// StatusKey holds a working copy's status: StatusDraft, StatusPublished
	// or StatusChanged.
	StatusKey = "_status"
	// PublishedVersionKey holds the number of the version whose content is
	// published, or nil.
	PublishedVersionKey = publishedVersionColumn
	// PublishedAtKey holds when the record was last published, or nil.
	PublishedAtKey = publishedAtColumn
	// FirstPublishedAtKey holds when the record was first published, or
	// nil when it never was. Publishing again does not change it, and it
	// stays after an unpublish.
	FirstPublishedAtKey = firstPublishedAtColumn
	// ScheduleKey holds the record's schedule (see ScheduleSummary), or nil.
	ScheduleKey = "_schedule"
)

// The statuses of a working copy.
const (
	// StatusDraft: the record has never been published, or was unpublished.
	StatusDraft = "draft"
	// StatusPublished: the published copy holds the latest save.
	StatusPublished = "published"
	// StatusChanged: the record is published, and saved again since.
	StatusChanged = "changed"
)

// StatusScheduled is not a status of its own but what ListOptions.Status
// calls a record with a publish or unpublish scheduled (see Schedule).
const StatusScheduled = "scheduled"

// listStatuses are the values ListOptions.Status takes.
var listStatuses = []string{StatusDraft, StatusPublished, StatusChanged, StatusScheduled}

// whereStatus keeps the working copies in src with any of the statuses,
// with the same rules as Status: a draft has no published version; a
// published record has no save after the version it published; a changed
// one has. Problems are added to errs.
func whereStatus(src source, q *db.Query, statuses []string, errs *validation.Errors) *db.Query {
	if len(statuses) == 0 {
		return q
	}
	if !src.c.Drafts {
		errs.Add("status", fmt.Sprintf("%s have no drafts, so they cannot be filtered by status.", src.c.Label))
		return q
	}
	if src.published {
		errs.Add("status", "Only working copies can be filtered by status; read drafts to filter by it.")
		return q
	}
	for _, st := range statuses {
		if !slices.Contains(listStatuses, st) {
			errs.Add("status", fmt.Sprintf("There is no status called %q. Use one of: %s.", st, strings.Join(listStatuses, ", ")))
			return q
		}
	}
	table, vt := src.table, version.Table
	publishedVersion := table + "." + publishedVersionColumn
	saves := make([]string, len(version.Saves))
	for i, op := range version.Saves {
		saves[i] = string(op)
	}
	laterSave := func() *db.Query {
		return db.Table(vt).
			WhereEq(vt+".subject", src.c.Name).
			WhereColumn(vt+".subject_id", "=", table+".id").
			WhereIn(vt+".op", saves).
			WhereColumn(vt+".number", ">", publishedVersion)
	}
	condition := func(status string) func(w *db.Query) *db.Query {
		return func(w *db.Query) *db.Query {
			switch status {
			case StatusDraft:
				return w.WhereNull(publishedVersion)
			case StatusPublished:
				return w.WhereNotNull(publishedVersion).WhereNotExists(laterSave())
			case StatusChanged:
				return w.WhereNotNull(publishedVersion).WhereExists(laterSave())
			}
			return w.WhereExists(db.Table(ScheduleTable).
				WhereEq(ScheduleTable+".subject", src.c.Name).
				WhereColumn(ScheduleTable+".subject_id", "=", table+".id"))
		}
	}
	return q.WhereGroup(func(w *db.Query) *db.Query {
		for i, st := range statuses {
			if i == 0 {
				w = w.WhereGroup(condition(st))
			} else {
				w = w.OrWhereGroup(condition(st))
			}
		}
		return w
	})
}

// Status returns a working copy's status from the version it has published
// (nil when none) and the number of its latest save.
func Status(publishedVersion any, latestSave int64) string {
	n, ok := publishedVersion.(int64)
	switch {
	case !ok:
		return StatusDraft
	case n == latestSave:
		return StatusPublished
	}
	return StatusChanged
}

// clean returns a copy of r as a version snapshot holds it: without the
// keys that drafts and locales add, since a snapshot holds a record's
// content, not what was true about publishing at the time, and with the
// system fields under their column names ("version", "created_at"). A
// snapshot is stored data, like the columns, so it keeps the names it has
// always had (ADR 0023); fromSnapshot reads it back.
func clean(r Record) Record {
	out := Record{}
	for key, v := range r {
		if column, ok := schema.SystemColumn(key); ok {
			out[column] = v
		} else if !strings.HasPrefix(key, "_") {
			out[key] = v
		}
	}
	return out
}

// fromSnapshot returns a copy of snap, a version snapshot, as a Record:
// the system fields under their keys ("_version", "_created_at"), and
// without the other keys starting with an underscore, which only say how
// the snapshot is stored.
func fromSnapshot(snap map[string]any) Record {
	out := Record{}
	for key, v := range snap {
		if i := slices.Index(schema.SystemColumns, key); i >= 0 {
			key = schema.SystemFields[i]
		} else if strings.HasPrefix(key, "_") {
			continue
		}
		out[key] = v
	}
	return out
}

// recordVersions reads each snapshot of versions as a Record
// (fromSnapshot), for a caller outside the store.
func recordVersions(versions []version.Version) []version.Version {
	for i := range versions {
		if versions[i].Snapshot != nil {
			versions[i].Snapshot = fromSnapshot(versions[i].Snapshot)
		}
	}
	return versions
}

// withStatus adds to working copies of c, a collection with drafts, what
// they say about publishing: _status, _published_version, _published_at,
// _first_published_at (a column of the working table) and _schedule. It
// costs three queries for any number of records.
func (s *Store) withStatus(ctx context.Context, c *schema.Collection, records []Record) error {
	if !c.Drafts || len(records) == 0 {
		return nil
	}
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r["id"].(string)
	}
	saves, err := version.LatestSaves(ctx, c.Name, ids)
	if err != nil {
		return err
	}
	var rows []struct {
		ID          string    `db:"id"`
		PublishedAt time.Time `db:"_published_at"`
	}
	if err := db.Table(schema.PublishedTable(c)).Select("id", publishedAtColumn).WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
		return err
	}
	publishedAt := map[string]any{}
	for _, row := range rows {
		publishedAt[row.ID] = plain(row.PublishedAt)
	}
	schedules, err := schedulesOf(ctx, c.Name, ids)
	if err != nil {
		return err
	}
	for _, r := range records {
		id := r["id"].(string)
		for _, key := range []string{PublishedVersionKey, FirstPublishedAtKey} {
			if _, ok := r[key]; !ok {
				r[key] = nil
			}
		}
		r[StatusKey] = Status(r[PublishedVersionKey], saves[id])
		r[PublishedAtKey] = publishedAt[id]
		r[ScheduleKey] = ScheduleSummary(schedules[id])
	}
	return nil
}

// decorated returns a working copy as a write returns it: with its status,
// for a collection with drafts, and the files of its rich text images.
func (s *Store) decorated(ctx context.Context, p access.Principal, c *schema.Collection, r Record) (Record, error) {
	if err := s.withStatus(ctx, c, []Record{r}); err != nil {
		return nil, err
	}
	r, err := s.omitForWriter(ctx, p, c, r)
	if err != nil {
		return nil, err
	}
	return r, s.withImageFiles(ctx, c, []Record{r})
}

// omitForWriter returns a record a write returns without what its writer's
// role hides (ADR 0043), as a read would. It copies the record first: the
// hooks of the write may still be given it whole.
func (s *Store) omitForWriter(ctx context.Context, p access.Principal, c *schema.Collection, r Record) (Record, error) {
	fv, err := s.writeFields(ctx, p, c)
	if err != nil || fv == nil {
		return r, err
	}
	r = maps.Clone(r)
	fv.omit(r)
	return r, nil
}

// hideUnpublished empties the relation and many-to-many values of records
// that point at records the read cannot see: in a read of published
// copies, a record that is not published reads as nil and is left out of
// a list (ADR 0024). Expanded fields need nothing here, because expanding
// reads the target's published table already.
func (s *Store) hideUnpublished(ctx context.Context, sh *shape, records []Record) error {
	if sh.draft || sh.c == nil || len(records) == 0 {
		return nil
	}
	if err := s.hideUnpublishedInItems(ctx, sh, records); err != nil {
		return err
	}
	for _, f := range sh.c.Fields {
		if (f.Kind != schema.KindRelation && f.Kind != schema.KindRelations) || sh.expand[f.Name] != nil {
			continue
		}
		if sh.fields != nil && !sh.fields[f.Name] {
			continue
		}
		table := s.visibleTargets(sh.src, f)
		if table == "" {
			continue
		}
		var ids []string
		for _, r := range records {
			ids = append(ids, linkedIDs(r[f.Name])...)
		}
		found, err := s.visibleIDs(ctx, sh.src, f.Target, table, ids)
		if err != nil {
			return err
		}
		for _, r := range records {
			switch v := r[f.Name].(type) {
			case string:
				if !found[v] {
					r[f.Name] = nil
				}
			case []string:
				kept := []string{}
				for _, id := range v {
					if found[id] {
						kept = append(kept, id)
					}
				}
				r[f.Name] = kept
			}
		}
	}
	return nil
}

// hideUnpublishedInItems is hideUnpublished for the relations inside the
// items of groups and blocks: one query per table of targets.
func (s *Store) hideUnpublishedInItems(ctx context.Context, sh *shape, records []Record) error {
	type hit struct {
		f     *schema.Field
		item  map[string]any
		table string
	}
	var hits []hit
	ids := map[string][]string{}
	targetOf := map[string]string{}
	for _, f := range sh.c.Fields {
		if !f.IsList() || (sh.fields != nil && !sh.fields[f.Name]) {
			continue
		}
		for _, r := range records {
			schema.WalkItems(f, r[f.Name], f.Name, func(sf *schema.Field, item map[string]any, _, path string) {
				if (sf.Kind != schema.KindRelation && sf.Kind != schema.KindRelations) || sh.expand[path] != nil {
					return
				}
				if table := s.visibleTargets(sh.src, sf); table != "" {
					targetOf[table] = sf.Target
					hits = append(hits, hit{f: sf, item: item, table: table})
					ids[table] = append(ids[table], linkedIDs(item[sf.Name])...)
				}
			})
		}
	}
	found := map[string]map[string]bool{}
	for _, table := range slices.Sorted(maps.Keys(ids)) {
		visible, err := s.visibleIDs(ctx, sh.src, targetOf[table], table, ids[table])
		if err != nil {
			return err
		}
		found[table] = visible
	}
	for _, h := range hits {
		switch v := h.item[h.f.Name].(type) {
		case string:
			if !found[h.table][v] {
				h.item[h.f.Name] = nil
			}
		case []string:
			h.item[h.f.Name] = slices.DeleteFunc(slices.Clone(v), func(id string) bool { return !found[h.table][id] })
		}
	}
	return nil
}

// visibleTargets returns the table whose IDs a relation field of src may
// point at in a read of published copies, or "" when every ID it holds is
// visible: the target's published table when it has drafts, and the
// target's table when src is itself a published table, whose values were
// checked when they were published and may point at records deleted since.
func (s *Store) visibleTargets(src source, f *schema.Field) string {
	target := s.reg.Collection(f.Target)
	if target == nil || (!target.Drafts && !src.published) {
		return ""
	}
	return readSource(target, false).table
}

// visibleIDs returns which of the IDs, records of target, a read of src
// finds in table: existingIDs, or for a read through a release, what the
// release shows.
func (s *Store) visibleIDs(ctx context.Context, src source, target, table string, ids []string) (map[string]bool, error) {
	if c := s.reg.Collection(target); src.release != "" && c != nil && c.Drafts {
		return releaseVisible(ctx, src.release, c, ids)
	}
	return existingIDs(ctx, table, ids)
}

// existingIDs returns which of the IDs table holds.
func existingIDs(ctx context.Context, table string, ids []string) (map[string]bool, error) {
	found := map[string]bool{}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := db.Table(table).WhereIn("id", ids).Pluck[string](ctx, "id")
	if err != nil {
		return nil, err
	}
	for _, id := range rows {
		found[id] = true
	}
	return found, nil
}

// jsonInput returns a record's field values as a request would send them,
// so they can be validated again: a stored record holds documents, lists
// and raw JSON, a snapshot what JSON decoding made of them.
func jsonInput(c *schema.Collection, r Record) (map[string]any, error) {
	values := map[string]any{}
	for _, f := range c.Fields {
		values[f.Name] = r[f.Name]
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var input map[string]any
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, err
	}
	return input, nil
}

// parseTime reads a time a Record holds as text.
func parseTime(v any) time.Time {
	s, _ := v.(string)
	if t, ok := parseStoredTime(s); ok {
		return t.UTC()
	}
	return time.Now().UTC()
}
