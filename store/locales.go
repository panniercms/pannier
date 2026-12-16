package store

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Content localisation (ADR 0029). A collection with localized fields keeps
// the default locale's values in its own columns, as before, and every
// other locale's in its locales table (schema.LocalesTable): one row per
// record and locale, with a nullable column per localized field. NULL
// there means "not translated": the value falls back along the locale's
// chain (schema.Registry.Chain).
//
// A read in another locale selects from a derived table that joins the
// locales table once per locale in the chain and resolves each localized
// column with COALESCE, under the column's own name. Everything that
// builds a query on a source (filters, sorting, search, expansion, unique
// checks) then compares resolved values without knowing about locales;
// source.from returns that table. Equality on a localized field
// (whereLocalizedEq) is the exception: a condition on the resolved columns
// would scan, so it looks the value up in the tables themselves. The raw
// column of each locale in the chain is selected too ("_0_title",
// "_m_title" for the default), for filters on localized links.

// ByLocale holds a localized field's values by locale code, as a read with
// ?locale=* and a version snapshot give them. A nil value is a missing
// translation.
type ByLocale map[string]any

// The keys a record of a localized collection has besides its fields.
const (
	// LocaleKey holds the locale the record was read in, or "*".
	LocaleKey = "_locale"
	// LocalesKey lists the locales the record has, the default first.
	LocalesKey = "_locales"
	// FallbackKey maps each field whose value came from another locale to
	// that locale's code.
	FallbackKey = "_fallback"
	// localizedKey lists, in a version snapshot, the fields whose values
	// are ByLocale objects. A snapshot from before a field was localized
	// holds its plain value, which reads as the default locale's.
	localizedKey = "_localized"
)

// localeView is the locale a read resolves localized fields in. A nil
// view is the default locale.
type localeView struct {
	// code is the locale asked for, or schema.AllLocales.
	code string
	// chain lists the locales other than the default to look in, in order;
	// each is one join.
	chain []string
	// main says the default locale's columns end the chain.
	main bool
}

// all reports whether the view returns every locale (?locale=*).
func (v *localeView) all() bool { return v != nil && v.code == schema.AllLocales }

// joins reports whether reading through v needs the locales table.
func (v *localeView) joins() bool { return v != nil && len(v.chain) > 0 }

// viewOf returns the view of a read in locale code, nil for the default
// locale, or an InvalidError keyed "locale" for a code that is not a
// locale. Without locales configured, the code is ignored.
func (s *Store) viewOf(code string, fallback bool) (*localeView, error) {
	reg := s.reg
	if len(reg.Locales()) == 0 || code == "" || code == reg.DefaultLocale() {
		return nil, nil
	}
	if code == schema.AllLocales {
		return &localeView{code: code, main: true}, nil
	}
	chain := reg.Chain(code, fallback)
	if chain == nil {
		return nil, invalidField("locale", unknownLocale(reg, code))
	}
	v := &localeView{code: code}
	for _, c := range chain {
		if c == reg.DefaultLocale() {
			v.main = true
			continue
		}
		v.chain = append(v.chain, c)
	}
	return v, nil
}

// unknownLocale is the message for a code that is not a locale.
func unknownLocale(reg *schema.Registry, code string) i18n.Message {
	return i18n.M("server.locale.unknown", "locale", code, "locales", strings.Join(reg.LocaleCodes(), ", "))
}

// viewCode returns the code of the locale v reads.
func (s *Store) viewCode(v *localeView) string {
	if v == nil {
		return s.reg.DefaultLocale()
	}
	return v.code
}

// sideTable returns the locales table of src's records.
func (src source) sideTable() string { return schema.LocalesTableOf(src.table) }

// sideLink returns the locales link table of a localized many-to-many
// field for src's records: its links in every locale but the default.
func (src source) sideLink(f *schema.Field) string { return schema.LocalesLinkTableOf(src.table, f) }

// localizedLinks returns c's localized many-to-many fields. Each has a
// column in the locales table that marks the locales with a list of
// their own, and its links there in a locales link table (sideLink).
func localizedLinks(c *schema.Collection) []*schema.Field {
	var out []*schema.Field
	for _, f := range c.LocalizedFields() {
		if !f.HasColumn() {
			out = append(out, f)
		}
	}
	return out
}

// in returns src read through view v, when its collection is localized.
func (src source) in(v *localeView) source {
	if v != nil && src.c.IsLocalized() {
		src.view = v
	} else {
		src.view = nil
	}
	return src
}

// from starts a query on src's records, with localized columns resolved in
// src's locale.
// A read that reaches only the principal's own records (src.rule) gets
// the record rule as an indexed condition, so counts and pages only ever
// see what it reaches (ADR 0043).
func (src source) from() *db.Query {
	if !src.view.joins() {
		return src.rule.where(src.base(src.table), src.table)
	}
	return src.rule.where(db.TableSub(src.resolved(), src.table), src.table)
}

// rawColumn names the column of the derived table that holds a localized
// field's own value in the chain's locale i, or in the default locale for
// i == -1.
func rawColumn(f *schema.Field, i int) string {
	if i < 0 {
		return "_m_" + f.Name
	}
	return fmt.Sprintf("_%d_%s", i, f.Name)
}

// resolved returns the derived table of src's records in src's locale.
func (src source) resolved() *db.Query {
	v := src.view
	side := src.sideTable()
	q := src.base("m")
	for i, code := range v.chain {
		alias := fmt.Sprintf("l%d", i)
		q = q.LeftJoinOn(side+" as "+alias, func(j *db.Query) *db.Query {
			return j.WhereColumn(alias+".record_id", "=", "m.id").WhereEq(alias+".locale", code)
		})
	}
	quote := func(s string) string { return `"` + s + `"` }
	var items []string
	for _, col := range systemColumns {
		items = append(items, `"m".`+quote(col.name))
	}
	for _, meta := range src.metaColumns() {
		items = append(items, `"m".`+quote(meta))
	}
	for _, f := range columnFields(src.c) {
		if !f.Localized {
			items = append(items, `"m".`+quote(f.Name))
			continue
		}
		var parts []string
		for i := range v.chain {
			column := fmt.Sprintf(`"l%d".%s`, i, quote(f.Name))
			parts = append(parts, column)
			items = append(items, column+" as "+quote(rawColumn(f, i)))
		}
		if v.main {
			parts = append(parts, `"m".`+quote(f.Name))
			items = append(items, `"m".`+quote(f.Name)+" as "+quote(rawColumn(f, -1)))
		}
		value := parts[0]
		if len(parts) > 1 {
			value = "coalesce(" + strings.Join(parts, ", ") + ")"
		}
		items = append(items, value+" as "+quote(f.Name))
	}
	// A localized many-to-many field's mark in each locale of the chain,
	// for filters on its links (whereLinked).
	for _, f := range localizedLinks(src.c) {
		for i := range v.chain {
			items = append(items, fmt.Sprintf(`"l%d".%s as %s`, i, quote(f.Name), quote(rawColumn(f, i))))
		}
	}
	return q.SelectRaw(strings.Join(items, ", "))
}

// whereLinked adds "the record links to a target narrow selects" (or,
// with not, "does not") on a many-to-many field f of src's records, q being
// a query on src.from(). narrow narrows a query on a link table's
// record_id and target_id; nil keeps every link. A localized field read in
// another locale compares the list a read returns: the links of the first
// locale in the chain that has a list of its own, else the default's.
func whereLinked(src source, q *db.Query, f *schema.Field, not bool, narrow func(*db.Query) *db.Query) *db.Query {
	links := func(table string) *db.Query {
		l := db.Table(table).Select("record_id")
		if narrow != nil {
			l = narrow(l)
		}
		return l
	}
	in := func(w *db.Query, sub *db.Query) *db.Query {
		if not {
			return w.WhereNotIn("id", sub)
		}
		return w.WhereIn("id", sub)
	}
	v := src.view
	if !f.Localized || !v.joins() {
		return in(q, links(src.link(f)))
	}
	return q.WhereGroup(func(w *db.Query) *db.Query {
		for i, code := range v.chain {
			w = w.OrWhereGroup(func(w *db.Query) *db.Query {
				for j := range i {
					w = w.WhereNull(rawColumn(f, j))
				}
				return in(w.WhereNotNull(rawColumn(f, i)), links(src.sideLink(f)).WhereEq("locale", code))
			})
		}
		// No locale in the chain has a list of its own.
		return w.OrWhereGroup(func(w *db.Query) *db.Query {
			for j := range v.chain {
				w = w.WhereNull(rawColumn(f, j))
			}
			switch {
			case v.main:
				return in(w, links(src.link(f)))
			case not:
				return w // No list links to anything.
			}
			return w.WhereRaw("1 = 0")
		})
	})
}

// whereLocalizedEq adds "field = one of values" on a localized field f of
// src's records, q being a query on src.from(), as a read in src's locale
// resolves the field: the value of the first locale in the chain that has
// one, else the default's. A condition on the derived table's resolved
// columns would cover both sides of its joins, so the database would scan
// both tables. It is written instead as "id in" a union of lookups on the
// tables themselves, one per locale in the chain, each of which uses an
// index on (locale, field) or (field) when there is one (unique fields have
// both):
//
//	id in (select record_id from side where locale = 'el' and slug = ?
//	  union all
//	  select id from main as m where slug = ? and not exists (select 1 from
//	    side where record_id = m.id and locale in ('el') and slug is not null))
//
// A locale's value counts only where no locale before it in the chain has
// one, which the primary key on (record_id, locale) answers.
func whereLocalizedEq(src source, q *db.Query, f *schema.Field, values []any) *db.Query {
	match := func(w *db.Query, column string) *db.Query {
		if len(values) == 1 {
			return w.WhereEq(column, values[0])
		}
		return w.WhereIn(column, values)
	}
	v := src.view
	if !v.joins() {
		return match(q, f.Name)
	}
	side := src.sideTable()
	// untranslated keeps the rows whose record (its ID in column id) has
	// no value of its own in any of codes.
	untranslated := func(w *db.Query, id string, codes []string) *db.Query {
		if len(codes) == 0 {
			return w
		}
		own := db.Table(side+" as p").SelectRaw("1").WhereColumn("p.record_id", "=", id).WhereNotNull("p." + f.Name)
		if len(codes) == 1 {
			own = own.WhereEq("p.locale", codes[0])
		} else {
			own = own.WhereIn("p.locale", codes)
		}
		return w.WhereNotExists(own)
	}
	var ids *db.Query
	add := func(sub *db.Query) {
		if ids == nil {
			ids = sub
		} else {
			ids = ids.UnionAll(sub)
		}
	}
	for i, code := range v.chain {
		sub := db.Table(side+" as s").Select("s.record_id").WhereEq("s.locale", code)
		add(untranslated(match(sub, "s."+f.Name), "s.record_id", v.chain[:i]))
	}
	if v.main {
		sub := db.Table(src.table + " as m").Select("m.id")
		add(untranslated(match(sub, "m."+f.Name), "m.id", v.chain))
	}
	return q.WhereIn("id", ids)
}

// whereSearch adds the search of a list, a LIKE pattern, on the field
// named title of src's records. A read in one locale compares the value it
// resolves there. A read of every locale (schema.AllLocales) also looks in
// the locales table, so a localized title matches in any locale: one more
// scan of that table, as a pattern with a leading wildcard scans anyway.
func whereSearch(src source, q *db.Query, title, pattern string) *db.Query {
	if f := src.c.Field(title); !src.view.all() || f == nil || !f.Localized {
		return whereLike(q, pattern, title)
	}
	side := whereLike(db.Table(src.sideTable()).Select("record_id"), pattern, title)
	return q.WhereGroup(func(w *db.Query) *db.Query {
		return whereLike(w, pattern, title).OrWhereGroup(func(w *db.Query) *db.Query {
			return w.WhereIn("id", side)
		})
	})
}

// --- The locales table -------------------------------------------------------

// sideType returns the struct type a row of c's locales table is scanned
// into, as rowType does for its own table.
func sideType(c *schema.Collection) reflect.Type {
	fields := []reflect.StructField{
		{Name: "RecordID", Type: reflect.TypeFor[string](), Tag: `db:"record_id"`},
		{Name: "Locale", Type: reflect.TypeFor[string](), Tag: `db:"locale"`},
		{Name: "UpdatedAt", Type: reflect.TypeFor[time.Time](), Tag: `db:"updated_at"`},
		{Name: "UpdatedBy", Type: reflect.TypeFor[*string](), Tag: `db:"updated_by"`},
	}
	for i, f := range c.LocalizedFields() {
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("F%d", i), Type: sideGoType(f), Tag: reflect.StructTag(fmt.Sprintf(`db:"%s"`, f.Name)),
		})
	}
	return reflect.StructOf(fields)
}

// sideGoType is goType for a column of a locales table, where a
// many-to-many field has its mark (addSideColumn).
func sideGoType(f *schema.Field) reflect.Type {
	if !f.HasColumn() {
		return reflect.TypeFor[*bool]()
	}
	return goType(f)
}

// sideRows maps a record's ID to its values in each locale other than the
// default, by locale code. Each locale's Record holds every localized field
// (nil when not translated) and the row's updated_at and updated_by.
type sideRows map[string]map[string]Record

// loadSide reads the rows of src's locales table for the records ids.
func (s *Store) loadSide(ctx context.Context, src source, ids []string) (sideRows, error) {
	out := sideRows{}
	c := src.c
	if !c.IsLocalized() || len(ids) == 0 {
		return out, nil
	}
	typ := s.sideTypes[c.Name]
	localized := c.LocalizedFields()
	for chunk := range slices.Chunk(ids, 500) {
		rows := reflect.New(reflect.SliceOf(typ))
		columns := []string{"record_id", "locale", "updated_at", "updated_by"}
		for _, f := range localized {
			columns = append(columns, f.Name)
		}
		if err := db.Table(src.sideTable()).Select(columns...).WhereIn("record_id", chunk).GetInto(ctx, rows.Interface()); err != nil {
			return nil, err
		}
		list := rows.Elem()
		for i := range list.Len() {
			row := list.Index(i)
			id, code := row.Field(0).String(), row.Field(1).String()
			r := Record{"updated_at": plain(row.Field(2).Interface()), "updated_by": plain(row.Field(3).Interface())}
			for j, f := range localized {
				r[f.Name] = presentSide(f, plain(row.Field(4+j).Interface()))
			}
			if out[id] == nil {
				out[id] = map[string]Record{}
			}
			out[id][code] = r
		}
	}
	// A many-to-many field's links in the locales that have a list.
	for _, f := range localizedLinks(c) {
		lists, err := loadSideLinks(ctx, src, f, ids, nil)
		if err != nil {
			return nil, err
		}
		for id, rows := range out {
			for code, r := range rows {
				if r[f.Name] != nil {
					r[f.Name] = orNoLinks(lists[id][code])
				}
			}
		}
	}
	return out, nil
}

// loadSideLinks reads a localized many-to-many field's links in src's
// locales link table for the records ids, in the locales codes (nil for
// all), by record and locale.
func loadSideLinks(ctx context.Context, src source, f *schema.Field, ids, codes []string) (map[string]map[string][]string, error) {
	out := map[string]map[string][]string{}
	for chunk := range slices.Chunk(ids, 500) {
		var links []struct {
			RecordID string `db:"record_id"`
			Locale   string `db:"locale"`
			TargetID string `db:"target_id"`
		}
		q := db.Table(src.sideLink(f)).Select("record_id", "locale", linkColumn(f)+" as target_id").WhereIn("record_id", chunk)
		if codes != nil {
			q = q.WhereIn("locale", codes)
		}
		if err := q.OrderBy("record_id").OrderBy("locale").OrderBy("position").GetInto(ctx, &links); err != nil {
			return nil, err
		}
		for _, l := range links {
			if out[l.RecordID] == nil {
				out[l.RecordID] = map[string][]string{}
			}
			out[l.RecordID][l.Locale] = append(out[l.RecordID][l.Locale], l.TargetID)
		}
	}
	for _, lists := range out {
		for code, list := range lists {
			lists[code] = inOptionOrder(f, list)
		}
	}
	return out, nil
}

// orNoLinks returns ids, or an empty list for none.
func orNoLinks(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

// resolveLinks sets each localized many-to-many field of records, read
// from src in a locale other than the default, to its list there: the
// links of the first locale in the chain with a list of its own, else the
// default locale's links, which records hold, or none without fallback.
func resolveLinks(ctx context.Context, src source, records []Record, keep map[string]bool) error {
	v := src.view
	if !v.joins() || len(records) == 0 {
		return nil
	}
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r["id"].(string)
	}
	for _, f := range localizedLinks(src.c) {
		if keep != nil && !keep[f.Name] {
			continue
		}
		marked := map[string]map[string]bool{}
		for chunk := range slices.Chunk(ids, 500) {
			var rows []struct {
				RecordID string `db:"record_id"`
				Locale   string `db:"locale"`
			}
			err := db.Table(src.sideTable()).Select("record_id", "locale").WhereIn("record_id", chunk).
				WhereIn("locale", v.chain).WhereNotNull(f.Name).GetInto(ctx, &rows)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if marked[row.RecordID] == nil {
					marked[row.RecordID] = map[string]bool{}
				}
				marked[row.RecordID][row.Locale] = true
			}
		}
		if len(marked) == 0 && v.main {
			continue // Every record reads the default locale's links.
		}
		lists, err := loadSideLinks(ctx, src, f, ids, v.chain)
		if err != nil {
			return err
		}
	records:
		for _, r := range records {
			id := r["id"].(string)
			for _, code := range v.chain {
				if marked[id][code] {
					r[f.Name] = orNoLinks(lists[id][code])
					continue records
				}
			}
			if !v.main {
				r[f.Name] = []string{}
			}
		}
	}
	return nil
}

// presentSide is present for a value of the locales table, where NULL is
// a missing translation and an empty list is a value.
func presentSide(f *schema.Field, v any) any {
	if v == nil {
		return nil
	}
	return present(f, v)
}

// sideColumnValue is columnValue for the locales table: an empty list is
// kept as "[]", since NULL there would fall back, and a many-to-many
// field's list is a mark, its links being in its locales link table.
func sideColumnValue(f *schema.Field, value any) any {
	if !f.HasColumn() {
		// A many-to-many field's mark: the locale has a list of its own.
		if value == nil {
			return nil
		}
		return true
	}
	if items, ok := value.([]map[string]any); ok && items != nil && len(items) == 0 && f.IsList() {
		return "[]"
	}
	return columnValue(value)
}

// localesOf returns the locales a record has, in configured order: the
// default, and each locale with a row in side.
func (s *Store) localesOf(side map[string]Record) []string {
	out := []string{}
	for _, code := range s.reg.LocaleCodes() {
		if _, ok := side[code]; ok || code == s.reg.DefaultLocale() {
			out = append(out, code)
		}
	}
	return out
}

// lookup returns a localized field's value in view v from a record's
// default value and its other locales, and the locale it came from ("" for
// none).
func (s *Store) lookup(v *localeView, f *schema.Field, main any, side map[string]Record) (any, string) {
	if v == nil {
		if main == nil {
			return nil, ""
		}
		return main, s.reg.DefaultLocale()
	}
	for _, code := range v.chain {
		if value := side[code][f.Name]; value != nil {
			return value, code
		}
	}
	if v.main && main != nil {
		return main, s.reg.DefaultLocale()
	}
	return nil, ""
}

// byLocale returns a localized field's value in every locale.
func (s *Store) byLocale(f *schema.Field, main any, side map[string]Record) ByLocale {
	out := ByLocale{}
	for _, code := range s.reg.LocaleCodes() {
		if code == s.reg.DefaultLocale() {
			out[code] = main
			continue
		}
		out[code] = side[code][f.Name]
	}
	return out
}

// viewRecord returns main, a record's default copy as find reads it, in
// view v: localized fields resolved (or, for every locale, ByLocale
// values), with the keys of a localized record.
func (s *Store) viewRecord(c *schema.Collection, main Record, side map[string]Record, v *localeView) Record {
	r := maps.Clone(main)
	for _, f := range c.LocalizedFields() {
		if v.all() {
			r[f.Name] = s.byLocale(f, main[f.Name], side)
			continue
		}
		r[f.Name], _ = s.lookup(v, f, main[f.Name], side)
		if !f.HasColumn() && r[f.Name] == nil {
			r[f.Name] = []string{} // No list: no links, as reads give it.
		}
	}
	s.markLocales(c, r, side, v, nil)
	return r
}

// markLocales adds the keys a localized record has to r, which holds its
// values in view v: _locale, _locales and, unless v is every locale,
// _fallback for the fields in keep (nil for every field).
func (s *Store) markLocales(c *schema.Collection, r Record, side map[string]Record, v *localeView, keep map[string]bool) {
	r[LocaleKey] = s.viewCode(v)
	r[LocalesKey] = s.localesOf(side)
	if v.all() {
		return
	}
	fallback := map[string]string{}
	for _, f := range c.LocalizedFields() {
		if keep != nil && !keep[f.Name] {
			continue
		}
		if r[f.Name] == nil {
			continue
		}
		from := s.reg.DefaultLocale()
		hit := false
		if v != nil {
			for _, code := range v.chain {
				if side[code][f.Name] != nil {
					from, hit = code, true
					break
				}
			}
		}
		// An empty list found in no locale is nothing to fall back to.
		if !hit && isEmptyList(r[f.Name]) {
			continue
		}
		if from != s.viewCode(v) {
			fallback[f.Name] = from
		}
	}
	r[FallbackKey] = fallback
}

func isEmptyList(v any) bool {
	if ids, ok := v.([]string); ok {
		return len(ids) == 0
	}
	items, ok := v.([]map[string]any)
	return ok && len(items) == 0
}

// withLocales gives records of a localized collection, read through sh,
// the keys of a localized record, and for every locale (?locale=*) their
// localized fields' values in each locale. It costs one query.
func (s *Store) withLocales(ctx context.Context, sh *shape, records []Record) error {
	c := sh.c
	if c == nil || !c.IsLocalized() || len(records) == 0 {
		return nil
	}
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r["id"].(string)
	}
	side, err := s.loadSide(ctx, sh.src, ids)
	if err != nil {
		return err
	}
	v := sh.src.view
	if v.all() {
		if err := s.hideUnpublishedSide(ctx, sh, side); err != nil {
			return err
		}
	}
	for _, r := range records {
		rows := side[r["id"].(string)]
		if v.all() {
			for _, f := range c.LocalizedFields() {
				if _, kept := r[f.Name]; kept && (sh.fields == nil || sh.fields[f.Name]) {
					r[f.Name] = s.byLocale(f, r[f.Name], rows)
				}
			}
		}
		s.markLocales(c, r, rows, v, sh.fields)
	}
	return nil
}

// hideUnpublishedSide is hideUnpublished for the relations of localized
// fields in other locales, read for every locale.
func (s *Store) hideUnpublishedSide(ctx context.Context, sh *shape, side sideRows) error {
	if sh.draft {
		return nil
	}
	for _, f := range sh.c.LocalizedFields() {
		if f.Kind != schema.KindRelation && f.Kind != schema.KindRelations {
			continue
		}
		table := s.visibleTargets(sh.src, f)
		if table == "" {
			continue
		}
		var ids []string
		for _, rows := range side {
			for _, r := range rows {
				ids = append(ids, linkedIDs(r[f.Name])...)
			}
		}
		found, err := existingIDs(ctx, table, ids)
		if err != nil {
			return err
		}
		for _, rows := range side {
			for _, r := range rows {
				switch v := r[f.Name].(type) {
				case string:
					if !found[v] {
						r[f.Name] = nil
					}
				case []string:
					r[f.Name] = slices.DeleteFunc(slices.Clone(v), func(id string) bool { return !found[id] })
				}
			}
		}
	}
	return nil
}

// --- Snapshots ---------------------------------------------------------------

// fullSnapshot returns what a version of a localized record holds: its
// content without the keys drafts add, each localized field as ByLocale
// over every locale, and _localized naming them.
func (s *Store) fullSnapshot(c *schema.Collection, main Record, side map[string]Record) Record {
	out := clean(main)
	if !c.IsLocalized() {
		return out
	}
	var names []string
	for _, f := range c.LocalizedFields() {
		out[f.Name] = s.byLocale(f, main[f.Name], side)
		names = append(names, f.Name)
	}
	out[localizedKey] = names
	return out
}

// splitSnapshot reads a version snapshot of a localized collection as the
// default copy and the other locales' values. Values are as JSON decoding
// made them; snapshotValue converts them as reads have them. A field the
// snapshot holds as a plain value, from before it was localized, is the
// default locale's.
func (s *Store) splitSnapshot(c *schema.Collection, snap map[string]any) (Record, map[string]Record) {
	main := fromSnapshot(snap)
	side := map[string]Record{}
	listed := map[string]bool{}
	if names, ok := snap[localizedKey].([]any); ok {
		for _, n := range names {
			if name, ok := n.(string); ok {
				listed[name] = true
			}
		}
	} else if names, ok := snap[localizedKey].([]string); ok {
		for _, name := range names {
			listed[name] = true
		}
	}
	for _, f := range c.LocalizedFields() {
		if !listed[f.Name] {
			continue
		}
		values, _ := snap[f.Name].(map[string]any)
		if values == nil {
			if b, ok := snap[f.Name].(ByLocale); ok {
				values = b
			}
		}
		main[f.Name] = values[s.reg.DefaultLocale()]
		for code, value := range values {
			if code == s.reg.DefaultLocale() || value == nil {
				continue
			}
			if _, ok := s.reg.Locale(code); !ok {
				continue // A locale removed since.
			}
			if side[code] == nil {
				side[code] = Record{}
			}
			side[code][f.Name] = value
		}
	}
	for _, rows := range side {
		for _, f := range c.LocalizedFields() {
			if _, ok := rows[f.Name]; !ok {
				rows[f.Name] = nil
			}
		}
	}
	return main, side
}

// snapshotLocalized reports which fields a snapshot holds per locale.
func snapshotLocalized(snap map[string]any) bool {
	_, ok := snap[localizedKey]
	return ok
}

// snapshotValue converts a value of a snapshot as snapshot() converts the
// top-level values: lists as the schema reads them, rich text decoded.
func snapshotValue(f *schema.Field, v any) any {
	if v == nil {
		return nil
	}
	if f.IsList() {
		return f.ReadItems(v)
	}
	if f.Kind == schema.KindRichText {
		if doc, err := richtext.Decode(v); err == nil && doc != nil {
			return doc
		}
	}
	if f.Kind == schema.KindRelations || f.Kind == schema.KindMultiSelect {
		return orNoLinks(linkedIDs(v))
	}
	if f.Kind == schema.KindLink {
		if link := schema.ReadLink(v); link != nil {
			return link
		}
		return nil
	}
	return v
}

// changedNames returns the names a version's Changed lists for changes,
// the field names of a write: a localized field's name with the locale's
// code ("title.de"), a shared field's alone.
func changedName(f *schema.Field, code string) string {
	if f != nil && f.Localized {
		return f.Name + "." + code
	}
	if f == nil {
		return code
	}
	return f.Name
}

// --- Filters -------------------------------------------------------------------

// localesFilter adds a condition on _locales, the locales a record has:
// any (also eq and in), all and none of the codes.
func (s *Store) localesFilter(src source, q *db.Query, op string, raw []string) (*db.Query, string) {
	switch op {
	case "eq", "in", "any", "all", "none":
	default:
		return nil, fmt.Sprintf("The %s operator cannot be used on _locales. Use one of: any, all, none.", op)
	}
	// Locale codes hold no commas, so de,el is two values as well.
	var split []string
	for _, v := range raw {
		split = append(split, strings.Split(v, ",")...)
	}
	raw = split
	if len(raw) == 0 {
		return nil, fmt.Sprintf("The %s operator needs at least one value; repeat the parameter for several.", op)
	}
	if op == "eq" && len(raw) != 1 {
		return nil, "The eq operator takes one value. Use any for several."
	}
	var codes []string
	hasDefault := false
	for _, code := range raw {
		code = strings.TrimSpace(code)
		if _, ok := s.reg.Locale(code); !ok {
			return nil, i18n.English(unknownLocale(s.reg, code))
		}
		if code == s.reg.DefaultLocale() {
			hasDefault = true
			continue
		}
		codes = append(codes, code)
	}
	side := func() *db.Query { return db.Table(src.sideTable()).Select("record_id") }
	switch op {
	case "all":
		for _, code := range codes {
			q = q.WhereIn("id", side().WhereEq("locale", code))
		}
		return q, ""
	case "none":
		if hasDefault {
			return q.WhereRaw("1 = 0"), "" // Every record has the default locale.
		}
		return q.WhereNotIn("id", side().WhereIn("locale", codes)), ""
	}
	if hasDefault {
		return q, ""
	}
	return q.WhereIn("id", side().WhereIn("locale", codes)), ""
}

// --- Writes --------------------------------------------------------------------

// localeWrite is the input of a write to a localized collection, split by
// where it goes.
type localeWrite struct {
	// locale is the locale the write was asked for: a code, or
	// schema.AllLocales.
	locale string
	// main holds the shared fields and the default locale's values.
	main map[string]any
	// side holds each other locale's values of localized fields.
	side map[string]map[string]any
}

// splitInput splits a write's input by locale. For schema.AllLocales a
// localized field takes an object keyed by locale code; errors are keyed by
// path, such as "title.de".
func (s *Store) splitInput(c *schema.Collection, input map[string]any, locale string) (localeWrite, i18n.Problems) {
	def := s.reg.DefaultLocale()
	lw := localeWrite{locale: locale, main: map[string]any{}, side: map[string]map[string]any{}}
	var errs i18n.Problems
	for key, value := range input {
		f := c.Field(key)
		if f == nil || !f.Localized {
			lw.main[key] = value
			continue
		}
		switch locale {
		case def:
			lw.main[key] = value
		case schema.AllLocales:
			values, ok := value.(map[string]any)
			if b, isBy := value.(ByLocale); isBy {
				values, ok = b, true
			}
			if !ok {
				errs.Add(key, i18n.M("server.locale.allObject", "field", c.FieldLabel(f).InSentence(), "code", def))
				continue
			}
			for code, v := range values {
				if _, known := s.reg.Locale(code); !known {
					errs.Add(key+"."+code, unknownLocale(s.reg, code))
					continue
				}
				if code == def {
					lw.main[key] = v
					continue
				}
				if lw.side[code] == nil {
					lw.side[code] = map[string]any{}
				}
				lw.side[code][key] = v
			}
		default:
			if lw.side[locale] == nil {
				lw.side[locale] = map[string]any{}
			}
			lw.side[locale][key] = value
		}
	}
	return lw, errs
}

// pathFor returns the error key of a problem at key, the path of a value
// in locale code, for a write in locale: with every locale, a localized
// field's path gains the code after its name ("sections.de.0.heading").
func (s *Store) pathFor(c *schema.Collection, lw localeWrite, key, code string) string {
	if lw.locale != schema.AllLocales {
		return key
	}
	head, rest, nested := strings.Cut(key, ".")
	if f := c.Field(head); f == nil || !f.Localized {
		return key
	}
	if nested {
		return head + "." + code + "." + rest
	}
	return head + "." + code
}

// mergeErrors adds errs to into, each key turned into its path for locale
// code.
func (s *Store) mergeErrors(c *schema.Collection, lw localeWrite, code string, errs i18n.Problems, into *i18n.Problems) {
	for _, p := range errs {
		into.Add(s.pathFor(c, lw, p.Field, code), p.Message)
	}
}

// eventValues returns the values of a write as Event.Values holds them:
// for one locale, the shared fields and that locale's values together;
// for every locale, localized fields as objects keyed by locale code.
func (s *Store) eventValues(c *schema.Collection, lw localeWrite, main schema.Values, side map[string]schema.Values) schema.Values {
	def := s.reg.DefaultLocale()
	out := schema.Values{}
	for key, v := range main {
		if f := c.Field(key); lw.locale == schema.AllLocales && f != nil && f.Localized {
			continue
		}
		if f := c.Field(key); lw.locale != def && lw.locale != schema.AllLocales && f != nil && f.Localized {
			continue
		}
		out[key] = v
	}
	switch lw.locale {
	case def:
	case schema.AllLocales:
		for _, f := range c.LocalizedFields() {
			values := map[string]any{}
			if v, ok := main[f.Name]; ok {
				values[def] = v
			}
			for code, sv := range side {
				if v, ok := sv[f.Name]; ok {
					values[code] = v
				}
			}
			if len(values) > 0 {
				out[f.Name] = values
			}
		}
	default:
		maps.Copy(out, side[lw.locale])
	}
	return out
}

// --- Showing a value ----------------------------------------------------------

// ValueIn returns what to show of a value that may be held per locale (a
// ByLocale, or the map[string]any a version snapshot decodes to) for
// someone working in locale: its value there, else along the locale's
// fallback chain, else the first locale in configured order that has one.
// It also returns the code of the locale the value came from. A value that
// is not per locale is returned as it is, with an empty code. An empty
// locale is the default locale.
//
// It is for titles and labels, where "Untitled" for a record that has a
// title in another language would be wrong; reads use the chain alone.
func (s *Store) ValueIn(value any, locale string) (any, string) {
	var values map[string]any
	switch v := value.(type) {
	case ByLocale:
		values = v
	case map[string]any:
		// A rich text document is a map too; per locale, every key is a
		// locale's code.
		for code := range v {
			if _, ok := s.reg.Locale(code); !ok {
				return value, ""
			}
		}
		values = v
	default:
		return value, ""
	}
	present := func(code string) bool {
		v, ok := values[code]
		return ok && v != nil && v != ""
	}
	locale = cmpOr(locale, s.reg.DefaultLocale())
	for _, code := range s.reg.Chain(locale, true) {
		if present(code) {
			return values[code], code
		}
	}
	for _, code := range s.reg.LocaleCodes() {
		if present(code) {
			return values[code], code
		}
	}
	return nil, ""
}
