package store

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/richtext"
	pannierschema "github.com/panniercms/pannier/schema"
)

// The database cannot check the IDs inside a group's or blocks field's
// JSON (ADR 0025), so the store checks them on every write and lists them
// in a table of its own: which record holds which ID, at which path. A
// delete looks there as well as at relation columns and link tables, so a
// file used inside a page's sections counts as in use. The table is
// derived data: RebuildReferences fills it again from the records.

// ReferencesTable lists the references held inside items.
var ReferencesTable = brand.Table("references")

// ReferencesMigration creates the references table.
var ReferencesMigration = db.Migration{
	Name: "2026_12_08_000020_create_pannier_references_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, ReferencesTable, func(table *schema.Blueprint) {
			table.String("collection").Length(63)
			table.UUID("record_id")
			// Working and published copies are indexed apart (ADR 0024).
			table.Boolean("published")
			// Field names joined by dots, without item positions:
			// sections.image.
			table.String("path").Length(200)
			// The locale whose values hold the reference, or "" for the
			// collection's own columns (ADR 0029). Databases created
			// before it get the column from ReferencesLocaleMigration.
			table.String("locale").Length(35).Default("")
			// A collection's name, or @media for the media library.
			table.String("target").Length(63)
			table.UUID("target_id")
			table.Index("collection", "record_id")
			table.Index("target", "target_id")
		})
	},
}

// ReferencesLocaleMigration adds the locale column to the references
// table of a database created before content localisation (ADR 0029).
var ReferencesLocaleMigration = db.Migration{
	Name: "2026_12_08_000090_add_locale_to_pannier_references",
	Run: func(ctx context.Context) error {
		if ok, err := schema.HasColumn(ctx, ReferencesTable, "locale"); err != nil || ok {
			return err
		}
		return schema.Alter(ctx, ReferencesTable, func(table *schema.Blueprint) {
			table.String("locale").Length(35).Default("")
		})
	},
}

// itemRef is one row of the references table, without its record.
type itemRef struct {
	path, target, targetID string
}

// refTarget is what a reference field inside items points at: its target
// collection, or the media library.
func refTarget(f *pannierschema.Field) string {
	if f.Kind == pannierschema.KindMedia {
		return access.Media
	}
	return f.Target
}

// itemRefs returns the distinct references held inside the items of r, a
// record of c, and the images inside its rich text (ADR 0026), in a stable
// order.
func itemRefs(c *pannierschema.Collection, r Record) []itemRef {
	seen := map[itemRef]bool{}
	var out []itemRef
	add := func(path, target string, ids []string) {
		for _, id := range ids {
			ref := itemRef{path: path, target: target, targetID: id}
			if looksLikeUUID(id) && !seen[ref] {
				seen[ref] = true
				out = append(out, ref)
			}
		}
	}
	addLink := func(path string, v any) {
		if target, id, ok := linkRef(v); ok {
			add(path, target, []string{id})
		}
	}
	for _, f := range c.Fields {
		if f.Kind == pannierschema.KindRichText && f.Images {
			add(f.Name, access.Media, imageIDs(r[f.Name]))
		}
		if f.Kind == pannierschema.KindLink {
			addLink(f.Name, r[f.Name])
		}
		if !f.IsList() {
			continue
		}
		pannierschema.WalkItems(f, r[f.Name], f.Name, func(sf *pannierschema.Field, item map[string]any, _, path string) {
			switch sf.Kind {
			case pannierschema.KindRelation, pannierschema.KindRelations, pannierschema.KindMedia:
				add(path, refTarget(sf), linkedIDs(item[sf.Name]))
			case pannierschema.KindLink:
				addLink(path, item[sf.Name])
			case pannierschema.KindRichText:
				if sf.Images {
					add(path, access.Media, imageIDs(item[sf.Name]))
				}
			}
		})
	}
	return out
}

// hasItemRefs reports whether c's records can hold references the
// database cannot check: inside the items of lists, images in rich text,
// or links (ADR 0040).
func hasItemRefs(c *pannierschema.Collection) bool {
	return len(c.ItemReferences()) > 0 || len(c.ImageFields()) > 0 || len(c.LinkFields()) > 0
}

// holdsRefs reports whether a change to field f can change the references
// a record holds outside its columns and link tables.
func holdsRefs(f *pannierschema.Field) bool {
	return f.IsList() || (f.Kind == pannierschema.KindRichText && f.Images) || f.Kind == pannierschema.KindLink
}

// writeReferences replaces the references the record id of src holds
// inside items with those r holds. It does nothing for a collection whose
// lists hold no references.
func writeReferences(ctx context.Context, src source, id string, r Record) error {
	if !hasItemRefs(src.c) {
		return nil
	}
	if err := deleteReferences(ctx, src, id); err != nil {
		return err
	}
	return insertReferences(ctx, src, id, "", itemRefs(src.c, r))
}

// writeAllReferences is writeReferences for a record of a localized
// collection: main is its default copy and side its other locales'
// values, whose references are listed under their locale.
func writeAllReferences(ctx context.Context, src source, id string, main Record, side map[string]Record) error {
	if err := writeReferences(ctx, src, id, main); err != nil || !hasItemRefs(src.c) {
		return err
	}
	for _, code := range slices.Sorted(maps.Keys(side)) {
		if err := insertReferences(ctx, src, id, code, itemRefs(src.c, side[code])); err != nil {
			return err
		}
	}
	return nil
}

func insertReferences(ctx context.Context, src source, id, locale string, refs []itemRef) error {
	if len(refs) == 0 {
		return nil
	}
	rows := make([]db.Values, len(refs))
	for i, ref := range refs {
		rows[i] = db.Values{
			"collection": src.c.Name, "record_id": id, "published": src.published,
			"path": ref.path, "target": ref.target, "target_id": ref.targetID, "locale": locale,
		}
	}
	// Large lists insert in batches, well below any database's limit on
	// bound parameters.
	for chunk := range slices.Chunk(rows, 200) {
		if err := db.Table(ReferencesTable).Insert(ctx, chunk...); err != nil {
			return err
		}
	}
	return nil
}

// deleteReferences removes the references of the record id of src.
func deleteReferences(ctx context.Context, src source, id string) error {
	if !hasItemRefs(src.c) {
		return nil
	}
	_, err := db.Table(ReferencesTable).WhereEq("collection", src.c.Name).WhereEq("record_id", id).
		WhereEq("published", src.published).Delete(ctx)
	return err
}

// itemUse counts the records of one collection that hold a target inside
// their items.
type itemUse struct {
	collection string
	published  bool
	records    int
}

// itemUses returns which records hold the target (a collection's name or
// access.Media) with this ID inside their items, by collection and copy.
// Published copies count only with publishedToo.
func itemUses(ctx context.Context, target, id string, publishedToo bool) ([]itemUse, error) {
	var rows []struct {
		Collection string `db:"collection"`
		RecordID   string `db:"record_id"`
		Published  bool   `db:"published"`
	}
	q := db.Table(ReferencesTable).Select("collection", "record_id", "published").
		WhereEq("target", target).WhereEq("target_id", id).Distinct().
		OrderBy("collection").OrderBy("published")
	if !publishedToo {
		q = q.WhereEq("published", false)
	}
	if err := q.GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	var uses []itemUse
	for _, row := range rows {
		if n := len(uses); n > 0 && uses[n-1].collection == row.Collection && uses[n-1].published == row.Published {
			uses[n-1].records++
			continue
		}
		uses = append(uses, itemUse{collection: row.Collection, published: row.Published, records: 1})
	}
	return uses, nil
}

// itemTargets returns every target that references inside items can point
// at, across the registry.
func itemTargets(reg *pannierschema.Registry) map[string]bool {
	targets := map[string]bool{}
	for _, c := range reg.Collections() {
		for _, it := range c.ItemReferences() {
			targets[refTarget(it.Field)] = true
		}
		if len(c.ImageFields()) > 0 {
			targets[access.Media] = true
		}
		for _, it := range c.LinkFields() {
			if it.Field.AllowsLink(pannierschema.LinkMedia) {
				targets[access.Media] = true
			}
			if it.Field.AllowsLink(pannierschema.LinkRecord) {
				for _, name := range it.Field.Targets {
					targets[name] = true
				}
			}
		}
	}
	return targets
}

// inUseInItems returns a ConflictError when records hold the target with
// this ID inside their items, or nil. document is what one record of the
// target is called, such as "author", or "" for a file.
func (s *Store) inUseInItems(ctx context.Context, target, id string, document any, publishedToo bool) error {
	if !s.itemTargets[target] {
		return nil
	}
	uses, err := itemUses(ctx, target, id, publishedToo)
	if err != nil || len(uses) == 0 {
		return err
	}
	use := uses[0]
	var label any = use.collection
	if c := s.reg.Collection(use.collection); c != nil {
		label = c.PluralLabel()
	}
	return NewConflictError(usedBy(document, use.records, use.published, label))
}

// checkItemRefs adds an error for every relation, many-to-many and media
// value inside the items of values' lists that points at nothing, or at a
// file of a type its field does not accept. It costs one query per target
// collection, and one for the media library, not one per item.
func (s *Store) checkItemRefs(ctx context.Context, c *pannierschema.Collection, values pannierschema.Values, errs *i18n.Problems) error {
	if err := checkImages(ctx, c, values, errs); err != nil {
		return err
	}
	if err := s.checkLinks(ctx, c, values, errs); err != nil {
		return err
	}
	type occurrence struct {
		f   *pannierschema.Field
		at  string
		ids []string
	}
	byTarget := map[string][]occurrence{}
	for _, f := range c.Fields {
		v, ok := values[f.Name]
		if !ok || !f.IsList() {
			continue
		}
		pannierschema.WalkItems(f, v, f.Name, func(sf *pannierschema.Field, item map[string]any, at, _ string) {
			switch sf.Kind {
			case pannierschema.KindRelation, pannierschema.KindRelations, pannierschema.KindMedia:
			default:
				return
			}
			if ids := linkedIDs(item[sf.Name]); len(ids) > 0 && errs.Messages(at) == nil {
				byTarget[refTarget(sf)] = append(byTarget[refTarget(sf)], occurrence{f: sf, at: at, ids: ids})
			}
		})
	}
	for _, target := range slices.Sorted(maps.Keys(byTarget)) {
		var ids []string
		for _, o := range byTarget[target] {
			ids = append(ids, o.ids...)
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if target == access.Media {
			types := map[string]string{}
			for chunk := range slices.Chunk(ids, 500) {
				var rows []struct {
					ID       string `db:"id"`
					MimeType string `db:"mime_type"`
				}
				if err := db.Table(MediaTable).Select("id", "mime_type").WhereIn("id", chunk).GetInto(ctx, &rows); err != nil {
					return err
				}
				for _, r := range rows {
					types[r.ID] = r.MimeType
				}
			}
			for _, o := range byTarget[target] {
				label := strings.ToLower(o.f.Label)
				mime, ok := types[strings.ToLower(o.ids[0])]
				switch {
				case !ok:
					errs.Add(o.at, i18n.M("server.store.mediaGone", "field", label))
				case !o.f.Accepts(mime):
					errs.Add(o.at, i18n.M("server.store.mediaType", "field", label, "types", describeTypes(o.f.Accept), "type", mime))
				}
			}
			continue
		}
		found := map[string]bool{}
		for chunk := range slices.Chunk(ids, 500) {
			some, err := existingIDs(ctx, target, chunk)
			if err != nil {
				return err
			}
			maps.Copy(found, some)
		}
		targetLabel := target
		if tc := s.reg.Collection(target); tc != nil {
			targetLabel = strings.ToLower(tc.Label)
		}
		for _, o := range byTarget[target] {
			if !slices.ContainsFunc(o.ids, func(id string) bool { return !found[strings.ToLower(id)] }) {
				continue
			}
			if o.f.Kind == pannierschema.KindRelations {
				errs.Add(o.at, i18n.M("server.store.relationsGone", "field", strings.ToLower(o.f.Label), "collection", targetLabel))
			} else {
				errs.Add(o.at, i18n.M("server.store.relationGone", "field", strings.ToLower(o.f.Label), "collection", targetLabel))
			}
		}
	}
	return nil
}

// imageIDs returns the media IDs of the images in a rich text value.
func imageIDs(v any) []string {
	var ids []string
	for _, img := range richtext.Images(docOf(v)) {
		ids = append(ids, img.Media())
	}
	return ids
}

// docOf returns a rich text value as a document: as reads and validation
// give it, as JSON text from the database, or as JSON decoding made it.
func docOf(v any) *richtext.Node {
	switch d := v.(type) {
	case nil:
		return nil
	case *richtext.Node:
		return d
	case string:
		doc, _ := richtext.Parse([]byte(d))
		return doc
	}
	doc, _ := richtext.Decode(v)
	return doc
}

// checkImages adds an error for every image in values' rich text that is
// not an image in the media library, with one query for all of them.
func checkImages(ctx context.Context, c *pannierschema.Collection, values pannierschema.Values, errs *i18n.Problems) error {
	type occurrence struct {
		at  string
		img richtext.Image
	}
	var found []occurrence
	collect := func(at string, v any) {
		if errs.Messages(at) != nil {
			return
		}
		for _, img := range richtext.Images(docOf(v)) {
			found = append(found, occurrence{at: at, img: img})
		}
	}
	for _, f := range c.Fields {
		v, ok := values[f.Name]
		if !ok {
			continue
		}
		if f.Kind == pannierschema.KindRichText && f.Images {
			collect(f.Name, v)
		}
		if f.IsList() {
			pannierschema.WalkItems(f, v, f.Name, func(sf *pannierschema.Field, item map[string]any, at, _ string) {
				if sf.Kind == pannierschema.KindRichText && sf.Images {
					collect(at, item[sf.Name])
				}
			})
		}
	}
	if len(found) == 0 {
		return nil
	}
	ids := make([]string, 0, len(found))
	for _, o := range found {
		ids = append(ids, o.img.Media())
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	types := map[string]string{}
	for chunk := range slices.Chunk(ids, 500) {
		var rows []struct {
			ID       string `db:"id"`
			MimeType string `db:"mime_type"`
		}
		if err := db.Table(MediaTable).Select("id", "mime_type").WhereIn("id", chunk).GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			types[r.ID] = r.MimeType
		}
	}
	for _, o := range found {
		mime, ok := types[o.img.Media()]
		switch {
		case !ok:
			errs.Add(o.at, i18n.M("server.store.imageGone", "path", o.img.Path))
		case !strings.HasPrefix(mime, "image/"):
			errs.Add(o.at, i18n.M("server.store.imageType", "path", o.img.Path, "type", mime))
		}
	}
	return nil
}

// RebuildReferences fills the references table again from the records of
// every collection, working and published copies, and returns how many
// references it holds. Pannier keeps the table up to date by itself; run
// this (pannier:references --rebuild) after writing to collection tables
// outside Pannier.
func RebuildReferences(ctx context.Context, reg *pannierschema.Registry) (int, error) {
	total := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Table(ReferencesTable).Delete(ctx); err != nil {
			return err
		}
		for _, c := range reg.Collections() {
			n, err := rebuildCollection(ctx, c)
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	})
	return total, err
}

// rebuildCollection lists again the references inside the items of c's
// records, and returns how many there are.
func rebuildCollection(ctx context.Context, c *pannierschema.Collection) (int, error) {
	if _, err := db.Table(ReferencesTable).WhereEq("collection", c.Name).Delete(ctx); err != nil {
		return 0, err
	}
	if !hasItemRefs(c) {
		return 0, nil
	}
	total := 0
	for _, src := range copiesOf(c) {
		if ok, err := schema.HasTable(ctx, src.table); err != nil || !ok {
			if err != nil {
				return 0, err
			}
			continue
		}
		for _, f := range c.Fields {
			if !holdsRefs(f) {
				continue
			}
			err := eachListValueAs(ctx, src.table, f.Name, refsAlias, func(id string, value string) error {
				r := Record{f.Name: value}
				if f.IsList() {
					r[f.Name] = f.ReadItems(value)
				}
				refs := itemRefs(c, r)
				total += len(refs)
				return insertReferences(ctx, src, id, "", refs)
			})
			if err != nil {
				return 0, err
			}
			if !f.Localized {
				continue
			}
			if ok, err := schema.HasTable(ctx, src.sideTable()); err != nil || !ok {
				if err != nil {
					return 0, err
				}
				continue
			}
			err = eachSideValueAs(ctx, src.sideTable(), f.Name, refsAlias, func(k sideKey, value string) error {
				r := Record{f.Name: value}
				if f.IsList() {
					r[f.Name] = f.ReadItems(value)
				}
				refs := itemRefs(c, r)
				total += len(refs)
				return insertReferences(ctx, src, k.id, k.locale, refs)
			})
			if err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}

// sideKey names a row of a locales table.
type sideKey struct{ id, locale string }

// refsAlias is the name rebuilding the references reads a column as. It
// differs from the one a kind conversion reads the same column as earlier
// in the same plan, because PostgreSQL refuses a cached statement whose
// result type changed ("cached plan must not change result type").
const refsAlias = "refs_value"

// eachSideValue is eachListValue for a locales table, whose rows are keyed
// by record and locale.
func eachSideValue(ctx context.Context, table, column string, fn func(k sideKey, value string) error) error {
	return eachSideValueAs(ctx, table, column, "value", fn)
}

// eachSideValueAs is eachSideValue reading the column as alias.
func eachSideValueAs(ctx context.Context, table, column, alias string, fn func(k sideKey, value string) error) error {
	var after *sideKey
	for {
		q := db.Table(table).Select("record_id", "locale", column+" as "+alias).WhereNotNull(column).
			OrderBy("record_id").OrderBy("locale").Limit(500)
		if after != nil {
			k := *after
			q = q.WhereGroup(func(w *db.Query) *db.Query {
				return w.WhereGt("record_id", k.id).OrWhereGroup(func(w *db.Query) *db.Query {
					return w.WhereEq("record_id", k.id).WhereGt("locale", k.locale)
				})
			})
		}
		rows, err := valueRows(ctx, q, alias, "record_id", "locale")
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.value != nil && strings.TrimSpace(*row.value) != "" {
				if err := fn(sideKey{id: row.keys[0], locale: row.keys[1]}, *row.value); err != nil {
					return err
				}
			}
		}
		if len(rows) < 500 {
			return nil
		}
		last := rows[len(rows)-1]
		after = &sideKey{id: last.keys[0], locale: last.keys[1]}
	}
}

// eachListValue calls fn with the ID and JSON text of every row of table
// whose column is set, in batches, in order of ID.
func eachListValue(ctx context.Context, table, column string, fn func(id, value string) error) error {
	return eachListValueAs(ctx, table, column, "value", fn)
}

// eachListValueAs is eachListValue reading the column as alias.
func eachListValueAs(ctx context.Context, table, column, alias string, fn func(id, value string) error) error {
	after := ""
	for {
		q := db.Table(table).Select("id", column+" as "+alias).WhereNotNull(column).OrderBy("id").Limit(500)
		if after != "" {
			q = q.WhereGt("id", after)
		}
		rows, err := valueRows(ctx, q, alias, "id")
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.value != nil && strings.TrimSpace(*row.value) != "" {
				if err := fn(row.keys[0], *row.value); err != nil {
					return err
				}
			}
		}
		if len(rows) < 500 {
			return nil
		}
		after = rows[len(rows)-1].keys[0]
	}
}

// valueRow is a row eachListValue and eachSideValue read: its keys and the
// column's text.
type valueRow struct {
	keys  []string
	value *string
}

// valueRows runs q, which selects the key columns and a value as alias.
func valueRows(ctx context.Context, q *db.Query, alias string, keys ...string) ([]valueRow, error) {
	fields := make([]reflect.StructField, 0, len(keys)+1)
	for i, k := range keys {
		fields = append(fields, reflect.StructField{Name: fmt.Sprintf("K%d", i), Type: reflect.TypeFor[string](), Tag: reflect.StructTag(`db:"` + k + `"`)})
	}
	fields = append(fields, reflect.StructField{Name: "V", Type: reflect.TypeFor[*string](), Tag: reflect.StructTag(`db:"` + alias + `"`)})
	list := reflect.New(reflect.SliceOf(reflect.StructOf(fields)))
	if err := q.GetInto(ctx, list.Interface()); err != nil {
		return nil, err
	}
	out := make([]valueRow, list.Elem().Len())
	for i := range out {
		row := list.Elem().Index(i)
		for j := range keys {
			out[i].keys = append(out[i].keys, row.Field(j).String())
		}
		out[i].value, _ = row.Field(len(keys)).Interface().(*string)
	}
	return out, nil
}

// usedBy says that count records of collection still use a record called
// document (nil for a file), so it cannot be deleted. Both are names: a
// string, or an i18n.Label.
func usedBy(document any, count int, published bool, collection any) i18n.Message {
	switch {
	case document == nil && published:
		return i18n.M("server.media.usedByPublished", "count", count, "collection", collection)
	case document == nil:
		return i18n.M("server.media.usedBy", "count", count, "collection", collection)
	case published:
		return i18n.M("server.store.usedByPublished", "document", document, "count", count, "collection", collection)
	}
	return i18n.M("server.store.usedBy", "document", document, "count", count, "collection", collection)
}
