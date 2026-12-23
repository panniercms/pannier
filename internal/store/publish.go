package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// PublishOptions say what Publish publishes.
type PublishOptions struct {
	// Expect is the version of the record the caller last saw, as
	// "_version" in the API. Publishing is refused with a ConflictError
	// when the record was saved after it, so nobody publishes a change they
	// have not seen. A publish or unpublish since does not count. Zero skips
	// the check.
	Expect int64
	// Version publishes the record as it was at this earlier version (a
	// create or update), whose snapshot is validated and published, rather
	// than the working copy. The working copy stays as it is. Zero publishes
	// the working copy.
	Version int64
	// Bypass is the written reason for publishing, in a collection with a
	// review workflow (ADR 0031), a version that is not approved. Only a
	// full-access role (or the system) may, never an agent; the reason is
	// kept as the changeset's note, which Activity shows. Empty publishes
	// approved versions only.
	Bypass string
}

// Publish copies a record of a collection with drafts to its published
// table, which is what reads return by default, and returns the published
// copy. It needs the publish action.
//
// The values published are checked with every rule, Required included,
// and with unique values across every record's working and published
// copies. Hooks run with Op version.Published.
// The record's version goes up by one, and the new version, with operation
// "publish", holds the published record. Publishing what is published
// already writes nothing.
func (s *Store) Publish(ctx context.Context, p access.Principal, collection, id string, opts PublishOptions) (Record, error) {
	c, err := s.allowDrafts(ctx, p, access.Publish, collection)
	if err != nil {
		return nil, err
	}
	if opts.Bypass, err = s.allowBypass(ctx, p, opts.Bypass); err != nil {
		return nil, err
	}
	ctx = withBypass(ctx, opts.Bypass)
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		return s.publish(ctx, p, c, id, opts)
	})
	if err != nil {
		return nil, err
	}
	if record, err = s.omitForWriter(ctx, p, c, record); err != nil {
		return nil, err
	}
	return record, s.withImageFiles(ctx, c, []Record{record})
}

// PublishItem names one record for PublishAll.
type PublishItem struct {
	Collection string         `json:"collection"`
	ID         string         `json:"id"`
	Options    PublishOptions `json:"-"`
}

// PublishAll publishes several records in one transaction and one
// changeset: all of them or, when one fails, none. The admin uses it to
// publish a record together with the unpublished records it links to (see
// UnpublishedLinks). It returns the published copies in order.
func (s *Store) PublishAll(ctx context.Context, p access.Principal, items []PublishItem) ([]Record, error) {
	collections := make([]*schema.Collection, len(items))
	for i, item := range items {
		c, err := s.allowDrafts(ctx, p, access.Publish, item.Collection)
		if err != nil {
			return nil, err
		}
		collections[i] = c
		if items[i].Options.Bypass, err = s.allowBypass(ctx, p, item.Options.Bypass); err != nil {
			return nil, err
		}
		if items[i].Options.Bypass != "" && !bypassing(ctx) {
			// One changeset, one note: the first reason given.
			ctx = withBypass(ctx, items[i].Options.Bypass)
		}
	}
	ctx = version.InChangeset(ctx)
	records, err := db.TransactionValue(ctx, func(ctx context.Context) ([]Record, error) {
		// Every record's row first, in one order (docs/hooks.md, "Locks"),
		// then each is published in the caller's order.
		keys := make([]recordKey, len(items))
		for i, item := range items {
			keys[i] = recordKey{collections[i].Name, item.ID}
		}
		if err := s.lockRecords(ctx, keys); err != nil {
			return nil, err
		}
		out := make([]Record, len(items))
		for i, item := range items {
			record, err := s.publish(ctx, p, collections[i], item.ID, item.Options)
			if err != nil {
				return nil, err
			}
			out[i] = record
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	for i, r := range records {
		if records[i], err = s.omitForWriter(ctx, p, collections[i], r); err != nil {
			return nil, err
		}
		if err := s.withImageFiles(ctx, collections[i], []Record{records[i]}); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// Unpublish removes a record's published copy, so reads that do not ask
// for drafts no longer find it, and returns the working copy, which stays
// as it is. It needs the publish action. Hooks run with Op
// version.Unpublished, and a version with operation "unpublish" records
// the published copy as it was. Unpublishing a record that is not published
// writes nothing.
func (s *Store) Unpublish(ctx context.Context, p access.Principal, collection, id string) (Record, error) {
	c, err := s.allowDrafts(ctx, p, access.Publish, collection)
	if err != nil {
		return nil, err
	}
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		return s.unpublish(ctx, p, c, id)
	})
	if err != nil {
		return nil, err
	}
	return s.decorated(ctx, p, c, record)
}

// allowDrafts is allow for the actions on a collection with drafts.
//
// Publish may reach only own records (ADR 0043): publish and unpublish
// check the record itself.
func (s *Store) allowDrafts(ctx context.Context, p access.Principal, action access.Action, collection string) (*schema.Collection, error) {
	c, err := s.allowSome(ctx, p, action, collection)
	if err != nil {
		return nil, err
	}
	if !c.Drafts {
		return nil, ErrNoDrafts
	}
	return c, nil
}

// publish publishes a record in a transaction the caller started. A record
// published already is left as it is, and runs no hooks.
func (s *Store) publish(ctx context.Context, p access.Principal, c *schema.Collection, id string, opts PublishOptions) (Record, error) {
	current, err := s.findForWrite(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if err := s.ownerCheck(ctx, p, access.Publish, c, current); err != nil {
		return nil, err
	}
	saves, err := version.LatestSaves(ctx, c.Name, []string{id})
	if err != nil {
		return nil, err
	}
	latest := saves[id]
	if opts.Expect != 0 && (opts.Expect > current[schema.VersionKey].(int64) || latest > opts.Expect) {
		return nil, NewConflictError(i18n.M("server.publish.stale",
			"document", c.SingularLabel().InSentence(), "version", opts.Expect, "latest", latest))
	}

	from, source := current, latest
	var snap map[string]any
	if opts.Version != 0 && opts.Version != latest {
		v, err := version.Get(ctx, c.Name, id, opts.Version)
		if errors.Is(err, version.ErrNotFound) {
			return nil, invalidField("version", i18n.M("server.publish.noVersion", "document", c.SingularLabel().InSentence(), "version", opts.Version))
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(version.Saves, v.Op) {
			return nil, invalidField("version", i18n.M("server.publish.notSave", "version", opts.Version, "op", string(v.Op)))
		}
		snap, from, source = v.Snapshot, fromSnapshot(v.Snapshot), opts.Version
	}
	if pv, ok := current[PublishedVersionKey].(int64); ok && pv == source {
		record, rows, err := s.findAll(ctx, published(c), id)
		if err != nil || !c.IsLocalized() {
			return record, err
		}
		return s.viewRecord(c, record, rows, nil), nil
	}
	// The review workflow's gate (ADR 0031): an unapproved version waits
	// for its approvals, or for a full-access role's reason.
	skipped, err := s.checkGate(ctx, p, c, id, current, source, opts.Bypass)
	if err != nil {
		return nil, err
	}
	if skipped {
		// The publish's version says so (ADR 0052).
		ctx = noteCause(ctx, c.Name, id, version.Cause{WithoutApproval: true})
	}

	previous, err := s.find(ctx, published(c), id)
	if errors.Is(err, ErrNotFound) {
		previous = nil
	} else if err != nil {
		return nil, err
	}
	if c.IsLocalized() {
		return s.publishLocalized(ctx, p, c, id, current, snap, source, previous)
	}
	input, err := jsonInput(c, from)
	if err != nil {
		return nil, err
	}
	event := Event{Op: version.Published, Collection: c, Principal: p, ID: id}
	values, err := s.prepare(ctx, &event, input, prep{mode: schema.Create, previous: previous, id: id, stored: true})
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	first, err := firstPublished(ctx, c, id, current, now)
	if err != nil {
		return nil, err
	}
	row := db.Values{
		"version":              source,
		"created_at":           parseTime(current[schema.CreatedAtKey]),
		"created_by":           current[schema.CreatedByKey],
		ownerColumn:            current[schema.OwnerKey],
		"updated_at":           parseTime(from[schema.UpdatedAtKey]),
		"updated_by":           from[schema.UpdatedByKey],
		publishedAtColumn:      now,
		firstPublishedAtColumn: first,
	}
	maps.Copy(row, columnValues(c, values))
	pub := published(c)
	if previous == nil {
		row["id"] = id
		err = db.Table(pub.table).Insert(ctx, row)
	} else {
		_, err = db.Table(pub.table).WhereEq("id", id).Update(ctx, row)
	}
	if err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, pub, id, values); err != nil {
		return nil, err
	}
	next := current[schema.VersionKey].(int64) + 1
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, db.Values{
		"version": next, publishedVersionColumn: source, firstPublishedAtColumn: first,
	}); err != nil {
		return nil, err
	}

	record, err := s.find(ctx, pub, id)
	if err != nil {
		return nil, err
	}
	if err := writeReferences(ctx, pub, id, record); err != nil {
		return nil, err
	}
	var changed []string
	for _, f := range c.Fields {
		if previous == nil || !sameValue(previous[f.Name], record[f.Name]) {
			changed = append(changed, f.Name)
		}
	}
	slices.Sort(changed)
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Published, changed, clean(record))
	if err != nil {
		return nil, err
	}
	event.Record = record
	return record, s.finish(ctx, &event, v)
}

// firstPublished returns when the record whose working copy is current was
// first published, for a publish at now: what its working copy records,
// which an unpublish keeps. A working copy without it was never published,
// or was deleted and restored, which makes a new row: then the first
// publish its history holds, or now.
func firstPublished(ctx context.Context, c *schema.Collection, id string, current Record, now time.Time) (time.Time, error) {
	if s, ok := current[FirstPublishedAtKey].(string); ok {
		if t, ok := parseStoredTime(s); ok {
			return t.UTC(), nil
		}
	}
	var rows []struct {
		CreatedAt time.Time `db:"created_at"`
	}
	err := db.Table(version.Table).
		Select("created_at").
		WhereEq("subject", c.Name).
		WhereEq("subject_id", id).
		WhereEq("op", string(version.Published)).
		OrderBy("number").
		Limit(1).
		GetInto(ctx, &rows)
	if err != nil {
		return time.Time{}, err
	}
	if len(rows) == 1 {
		return rows[0].CreatedAt.UTC(), nil
	}
	return now, nil
}

// unpublish unpublishes a record in a transaction the caller started and
// returns its working copy. Unpublishing a record that is not published
// writes nothing and runs no hooks.
func (s *Store) unpublish(ctx context.Context, p access.Principal, c *schema.Collection, id string) (Record, error) {
	current, err := s.findForWrite(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if err := s.ownerCheck(ctx, p, access.Publish, c, current); err != nil {
		return nil, err
	}
	if current[PublishedVersionKey] == nil {
		return current, nil
	}
	previous, err := s.find(ctx, published(c), id)
	if err != nil {
		return nil, err
	}
	event := Event{Op: version.Unpublished, Collection: c, Principal: p, ID: id, Previous: previous, Record: previous}
	if err := s.before(ctx, &event); err != nil {
		return nil, err
	}
	snap := clean(previous)
	if c.IsLocalized() {
		rows, err := s.loadSide(ctx, published(c), []string{id})
		if err != nil {
			return nil, err
		}
		snap = s.fullSnapshot(c, previous, rows[id])
	}
	if err := deleteRow(ctx, published(c), id); err != nil {
		return nil, err
	}
	next := current[schema.VersionKey].(int64) + 1
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, db.Values{"version": next, publishedVersionColumn: nil}); err != nil {
		return nil, err
	}
	v, err := version.Append(causedBy(ctx, &event, nil), p, c.Name, id, version.Unpublished, nil, snap)
	if err != nil {
		return nil, err
	}
	if err := s.finish(ctx, &event, v); err != nil {
		return nil, err
	}
	return s.find(ctx, working(c), id)
}

// publishLocalized is publish for a collection with localized fields: it
// publishes every locale at once, from the working copy, or from snap, the
// snapshot of version source, when it is not nil. previous is the
// published copy before, or nil.
func (s *Store) publishLocalized(ctx context.Context, p access.Principal, c *schema.Collection, id string, current Record, snap map[string]any, source int64, previous Record) (Record, error) {
	if err := s.allowLocales(ctx, p, c, access.Publish, []string{s.reg.DefaultLocale()}); err != nil {
		return nil, err
	}
	main := current
	var side map[string]Record
	if snap == nil {
		rows, err := s.loadSide(ctx, working(c), []string{id})
		if err != nil {
			return nil, err
		}
		side = rows[id]
	} else {
		var err error
		if main, side, _, err = s.snapshotOf(c, version.Version{Snapshot: snap}, nil, nil); err != nil {
			return nil, err
		}
	}
	pubRows, err := s.loadSide(ctx, published(c), []string{id})
	if err != nil {
		return nil, err
	}
	var previousView Record
	if previous != nil {
		previousView = s.viewRecord(c, previous, pubRows[id], nil)
	}
	input, err := s.localizedInput(c, main, side, true)
	if err != nil {
		return nil, err
	}
	lw, splitErrs := s.splitInput(c, input, schema.AllLocales)
	event := Event{Op: version.Published, Collection: c, Principal: p, ID: id}
	values, sideValues, err := s.prepareLocalized(ctx, &event, lw, splitErrs, prep{mode: schema.Create, previous: previousView, id: id, stored: true})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	first, err := firstPublished(ctx, c, id, current, now)
	if err != nil {
		return nil, err
	}
	row := db.Values{
		"version":              source,
		"created_at":           parseTime(current[schema.CreatedAtKey]),
		"created_by":           current[schema.CreatedByKey],
		ownerColumn:            current[schema.OwnerKey],
		"updated_at":           parseTime(main[schema.UpdatedAtKey]),
		"updated_by":           main[schema.UpdatedByKey],
		publishedAtColumn:      now,
		firstPublishedAtColumn: first,
	}
	maps.Copy(row, columnValues(c, values))
	pub := published(c)
	if previous == nil {
		row["id"] = id
		err = db.Table(pub.table).Insert(ctx, row)
	} else {
		_, err = db.Table(pub.table).WhereEq("id", id).Update(ctx, row)
	}
	if err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, pub, id, values); err != nil {
		return nil, err
	}
	var updated map[string]Record
	if snap == nil {
		updated = side
	}
	if err := s.replaceSide(ctx, pub, id, sideValues, updated, p); err != nil {
		return nil, err
	}
	next := current[schema.VersionKey].(int64) + 1
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, db.Values{
		"version": next, publishedVersionColumn: source, firstPublishedAtColumn: first,
	}); err != nil {
		return nil, err
	}
	record, rows, err := s.findAll(ctx, pub, id)
	if err != nil {
		return nil, err
	}
	if err := writeAllReferences(ctx, pub, id, record, rows); err != nil {
		return nil, err
	}
	var changed []string
	for _, f := range c.Fields {
		if !f.Localized {
			if previous == nil || !sameValue(previous[f.Name], record[f.Name]) {
				changed = append(changed, f.Name)
			}
			continue
		}
		before, after := ByLocale{}, s.byLocale(f, record[f.Name], rows)
		if previous != nil {
			before = s.byLocale(f, previous[f.Name], pubRows[id])
		}
		for _, code := range s.reg.LocaleCodes() {
			if !sameSide(before[code], after[code]) {
				changed = append(changed, f.Name+"."+code)
			}
		}
	}
	slices.Sort(changed)
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Published, changed, s.fullSnapshot(c, record, rows))
	if err != nil {
		return nil, err
	}
	event.Record = s.viewRecord(c, record, rows, nil)
	return event.Record, s.finish(ctx, &event, v)
}

// LinkedRecord is a record that another record's relation points at.
type LinkedRecord struct {
	// Field is the relation or many-to-many field that points at it, or
	// its path when the field is inside the items of a group or blocks
	// field ("sections.author").
	Field      string `json:"field"`
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// Title is the value of its collection's title field.
	Title any `json:"title"`
}

// UnpublishedLinks lists the records that a record's working copy links to
// which are not published, so the admin can offer to publish them with it
// (PublishAll): once the record is published, its relations to them read
// as empty until they are published too. Targets the principal may not
// preview are left out. It needs the preview action on collection.
func (s *Store) UnpublishedLinks(ctx context.Context, p access.Principal, collection, id string) ([]LinkedRecord, error) {
	dec := s.decisions(p, true)
	c, _, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return nil, err
	}
	if err := s.reachesRecord(ctx, c, dec.rules[c.Name], id); err != nil {
		return nil, err
	}
	current, err := s.find(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	// Publishing publishes every locale, so a localized relation's targets
	// in each locale count (ADR 0029).
	side, err := s.loadSide(ctx, working(c), []string{id})
	if err != nil {
		return nil, err
	}
	out := []LinkedRecord{}
	// Relations at the top level and inside the items of groups and blocks,
	// where Field is the path, such as sections.articles.
	type linkField struct {
		path   string
		target string
		ids    []string
	}
	var fields []linkField
	for _, f := range c.Fields {
		switch {
		case f.Kind == schema.KindRelation || f.Kind == schema.KindRelations:
			ids := linkedIDs(current[f.Name])
			if f.Localized {
				for _, code := range s.reg.LocaleCodes() {
					for _, other := range linkedIDs(side[id][code][f.Name]) {
						if !slices.Contains(ids, other) {
							ids = append(slices.Clone(ids), other)
						}
					}
				}
			}
			fields = append(fields, linkField{path: f.Name, target: f.Target, ids: ids})
		case f.IsList():
			byPath := map[string]int{}
			schema.WalkItems(f, current[f.Name], f.Name, func(sf *schema.Field, item map[string]any, _, path string) {
				if sf.Kind != schema.KindRelation && sf.Kind != schema.KindRelations {
					return
				}
				key := path + " " + sf.Target
				i, ok := byPath[key]
				if !ok {
					i = len(fields)
					byPath[key] = i
					fields = append(fields, linkField{path: path, target: sf.Target})
				}
				for _, id := range linkedIDs(item[sf.Name]) {
					if !slices.Contains(fields[i].ids, id) {
						fields[i].ids = append(fields[i].ids, id)
					}
				}
			})
		}
	}
	for _, lf := range fields {
		target := s.reg.Collection(lf.target)
		ids := lf.ids
		if !target.Drafts || len(ids) == 0 {
			continue
		}
		if _, err := dec.allowRead(ctx, target.Name); err != nil {
			continue
		}
		rows, err := s.query(ctx, working(target), db.Table(target.Name).WhereIn("id", ids).WhereNull(publishedVersionColumn))
		if err != nil {
			return nil, err
		}
		byID := map[string]Record{}
		for _, r := range rows {
			byID[r["id"].(string)] = r
		}
		for _, linked := range ids {
			if r, ok := byID[linked]; ok {
				out = append(out, LinkedRecord{Field: lf.path, Collection: target.Name, ID: linked, Title: r[target.TitleField]})
			}
		}
	}
	return out, nil
}
