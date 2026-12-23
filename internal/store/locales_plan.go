package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	pannierschema "github.com/panniercms/pannier/schema"
)

// The planner's steps for content localisation (ADR 0029):
//
//   - A field that becomes localized: a safe step adds its column to the
//     locales table, creating the table if needed. Existing values stay
//     in the collection's own columns, which are the default locale's.
//   - A field that stops being localized: a destructive step drops its
//     column from the locales table, counting the values per locale. The
//     default locale's values stay. The last one drops the table.
//   - A locale removed from the locales: a destructive step deletes its
//     rows, counting them.
//   - A locale added, or a fallback changed: nothing to apply.
//   - The default locale changed: a risky step swaps the old and new
//     default's values between the own columns and the locales table. A
//     record with no value in the new default keeps the old one.
//   - A localized field's kind changed: ADR 0019's rules, applied to its
//     column in the locales table as to its own column.
//
// A localized many-to-many field has a column in the locales table too, a
// mark that the locale has a list of its own, and its links there in a
// locales link table (schema.LocalesLinkTable), which linkSteps creates
// with the other link tables. Unlocalizing it drops both in one step,
// removing a locale deletes its links with its rows, and changing the
// default swaps links as it swaps values.

// localesRow is the SchemaTable row that records the default locale the
// planner last applied.
const localesRow = "locales"

// localeState is what the planner records about the locales.
type localeState struct {
	Default string `json:"default"`
}

// recordedLocales reads the default locale the planner last applied, or
// "" when none was recorded.
func recordedLocales(ctx context.Context) (string, error) {
	ok, err := schema.HasTable(ctx, SchemaTable)
	if err != nil || !ok {
		return "", err
	}
	var rows []struct {
		State string `db:"state"`
	}
	if err := db.Table(SchemaTable).Select("state").WhereEq("name", localesRow).GetInto(ctx, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	var state localeState
	if err := json.Unmarshal([]byte(rows[0].State), &state); err != nil {
		return "", fmt.Errorf("store: %s holds locales that cannot be read: %w", SchemaTable, err)
	}
	return state.Default, nil
}

// recordLocalesStep records the default locale for the next plan.
func recordLocalesStep(def string) Step {
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Record the default locale (%s), for the next plan to compare with", def),
		apply: func(ctx context.Context) error {
			data, err := json.Marshal(localeState{Default: def})
			if err != nil {
				return err
			}
			return db.Table(SchemaTable).UpdateOrInsert(ctx, db.Values{"name": localesRow},
				db.Values{"state": string(data), "updated_at": time.Now().UTC()})
		},
	}
}

// isSideTable reports whether table is the locales table of one of c's
// copies, and not a link table that happens to have its name.
func isSideTable(c *pannierschema.Collection, table string) bool {
	if isLinkTable(c, table) {
		return false
	}
	return table == pannierschema.LocalesTable(c) || table == pannierschema.LocalesTableOf(pannierschema.PublishedTable(c))
}

// sideSteps compares the locales table of src with the models.
func sideSteps(ctx context.Context, reg *pannierschema.Registry, src source, recorded map[string]*fieldShape, have map[string]bool, oldDefault string) ([]Step, error) {
	c := src.c
	table := src.sideTable()
	if isLinkTable(c, table) {
		return nil, nil
	}
	switch {
	case !c.IsLocalized() && have[table]:
		step, err := dropSideTable(ctx, src, have)
		return []Step{step}, err
	case !c.IsLocalized():
		return nil, nil
	case !have[table]:
		return []Step{createSideTable(src)}, nil
	}
	steps, err := alterSide(ctx, src, recorded, have)
	if err != nil {
		return nil, err
	}
	removed, err := removedLocaleSteps(ctx, reg, src, have)
	if err != nil {
		return nil, err
	}
	steps = append(steps, removed...)
	if oldDefault != "" && oldDefault != reg.DefaultLocale() {
		step, err := swapDefaultStep(ctx, src, oldDefault, reg.DefaultLocale())
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	return steps, nil
}

// createSideTable creates the locales table of src's records.
func createSideTable(src source) Step {
	table := src.sideTable()
	var names []string
	for _, f := range src.c.LocalizedFields() {
		names = append(names, f.Name)
	}
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Create table %s for the values of %s in other locales than the default", table, strings.Join(names, ", ")),
		apply: func(ctx context.Context) error {
			sqlite := isSQLite(ctx)
			return schema.Create(ctx, table, func(t *schema.Blueprint) {
				t.UUID("record_id")
				t.String("locale").Length(pannierschema.MaxLocaleLength)
				for _, f := range src.c.LocalizedFields() {
					addSideColumn(t, f, sqlite)
				}
				t.Timestamp("updated_at")
				t.String("updated_by").Length(100).Nullable()
				t.Primary("record_id", "locale")
				t.Index("locale")
				t.Foreign("record_id").References(src.table, "id").CascadeOnDelete()
			})
		},
	}
}

// addSideColumn adds a localized field's column to a locales table. A
// unique field is unique per locale.
func addSideColumn(t *schema.Blueprint, f *pannierschema.Field, sqlite bool) {
	if !f.HasColumn() {
		// A many-to-many field's or multi-select's mark: true where the
		// locale has a list of its own, its links or values being in the
		// field's locales link table.
		t.Boolean(f.Name).Nullable()
		return
	}
	plain := *f
	plain.Unique = false
	addFieldColumn(t, &plain, sqlite)
	if f.Unique {
		t.Unique("locale", f.Name)
	}
}

// countPerLocale counts the rows of a locales table by locale, those whose
// column is set when column is not "".
func countPerLocale(ctx context.Context, table, column string) (map[string]int, int, error) {
	var rows []struct {
		Locale string `db:"locale"`
		N      int64  `db:"n"`
	}
	q := db.Table(table).Select("locale").SelectRaw("count(*) as n").GroupBy("locale").OrderBy("locale")
	if column != "" {
		q = q.WhereNotNull(column)
	}
	if err := q.GetInto(ctx, &rows); err != nil {
		return nil, 0, err
	}
	out, total := map[string]int{}, 0
	for _, r := range rows {
		out[r.Locale] = int(r.N)
		total += int(r.N)
	}
	return out, total, nil
}

// describeCounts writes counts per locale as "el: 3, de: 1".
func describeCounts(counts map[string]int) string {
	var parts []string
	for _, code := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s: %d", code, counts[code]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// dropSideTable drops the locales table of a collection that no longer has
// localized fields, and its locales link tables.
func dropSideTable(ctx context.Context, src source, have map[string]bool) (Step, error) {
	table := src.sideTable()
	counts, _, err := countPerLocale(ctx, table, "")
	if err != nil {
		return Step{}, err
	}
	links := sideLinkTables(src, have)
	also := ""
	if len(links) > 0 {
		also = " and " + strings.Join(links, ", ")
	}
	return Step{
		Risk: Destructive,
		Summary: fmt.Sprintf("Drop table %s%s: no field is localized any more, so the values in other locales than the default are lost (rows per locale: %s); the default locale's stay",
			table, also, describeCounts(counts)),
		apply: func(ctx context.Context) error {
			for _, t := range links {
				if err := schema.Drop(ctx, t); err != nil {
					return err
				}
			}
			return schema.Drop(ctx, table)
		},
	}, nil
}

// sideLinkTables lists the locales link tables of src's records that
// exist, those of fields no longer localized included, in order.
func sideLinkTables(src source, have map[string]bool) []string {
	var out []string
	for _, t := range slices.Sorted(maps.Keys(have)) {
		if have[t] && isSideLinkTable(src, t) {
			out = append(out, t)
		}
	}
	return out
}

// isSideLinkTable reports whether table is a locales link table of src's
// records, and not a link table that happens to have its name.
func isSideLinkTable(src source, table string) bool {
	return strings.HasPrefix(table, src.sideTable()+"__") && !isLinkTable(src.c, table)
}

// alterSide compares the columns of src's locales table with c's localized
// fields and their recorded shapes. tables lists the tables that exist.
func alterSide(ctx context.Context, src source, recorded map[string]*fieldShape, tables map[string]bool) ([]Step, error) {
	c, table := src.c, src.sideTable()
	links := sideLinkTables(src, tables)
	columns, err := schema.Columns(ctx, table)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, col := range columns {
		have[col.Name] = true
	}
	indexes, err := schema.Indexes(ctx, table)
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{"record_id": true, "locale": true, "updated_at": true, "updated_by": true}
	var steps []Step
	for _, f := range c.LocalizedFields() {
		kept[f.Name] = true
		old := recordedFor(recorded, f)
		if old != nil && !old.Localized {
			old = nil // Its column here is new, or left from before: as declared.
		}
		switch {
		case have[f.Name]:
			kinds, converting, err := sideKindSteps(ctx, src, f, old, f.Name)
			if err != nil {
				return nil, err
			}
			steps = append(steps, kinds...)
			if !converting {
				steps = append(steps, sideUniqueSteps(table, f, indexes)...)
			}
		case f.RenamedFrom != "" && have[f.RenamedFrom]:
			kept[f.RenamedFrom] = true
			steps = append(steps, renameColumn(table, f))
			kinds, _, err := sideKindSteps(ctx, src, f, old, f.RenamedFrom)
			if err != nil {
				return nil, err
			}
			steps = append(steps, kinds...)
		default:
			summary := fmt.Sprintf("Add column %s.%s (%s): %s.%s is localized; its existing values are the default locale's", table, f.Name, f.Kind, c.Name, f.Name)
			if !f.HasColumn() {
				summary = fmt.Sprintf("Add column %s.%s (marks the locales with their own %s): %s.%s is localized; its existing links are the default locale's",
					table, f.Name, strings.ToLower(f.Label), c.Name, f.Name)
			}
			steps = append(steps, Step{
				Risk:    Safe,
				Summary: summary,
				apply: func(ctx context.Context) error {
					return schema.Alter(ctx, table, func(t *schema.Blueprint) { addSideColumn(t, f, isSQLite(ctx)) })
				},
			})
		}
	}
	for _, col := range columns {
		if kept[col.Name] {
			continue
		}
		if link := src.sideTable() + "__" + col.Name; slices.Contains(links, link) {
			step, err := dropSideLinks(ctx, src, col.Name, link)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step)
			continue
		}
		step, err := dropSideColumn(ctx, src, col.Name)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	return steps, nil
}

// dropSideColumn drops the column of a field that is no longer localized
// (or no longer exists), and then the rows left without any value.
func dropSideColumn(ctx context.Context, src source, column string) (Step, error) {
	table := src.sideTable()
	counts, _, err := countPerLocale(ctx, table, column)
	if err != nil {
		return Step{}, err
	}
	return Step{
		Risk: Destructive,
		Summary: fmt.Sprintf("Drop column %s.%s: the field is no longer localized, so its values in other locales than the default are lost (%s); the default locale's stay",
			table, column, describeCounts(counts)),
		apply: func(ctx context.Context) error {
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(column) }); err != nil {
				return err
			}
			return deleteEmptySideRows(ctx, src)
		},
	}, nil
}

// dropSideLinks drops a many-to-many field's locales link table and its
// mark in the locales table, once the field is no longer localized (or no
// longer exists), and then the rows left without any value. It counts the
// links per locale.
func dropSideLinks(ctx context.Context, src source, column, link string) (Step, error) {
	counts, _, err := countPerLocale(ctx, link, "")
	if err != nil {
		return Step{}, err
	}
	table := src.sideTable()
	return Step{
		Risk: Destructive,
		Summary: fmt.Sprintf("Drop link table %s and column %s.%s: the field is no longer localized, so its links in other locales than the default are lost (%s); the default locale's stay",
			link, table, column, describeCounts(counts)),
		apply: func(ctx context.Context) error {
			if err := schema.Drop(ctx, link); err != nil {
				return err
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(column) }); err != nil {
				return err
			}
			return deleteEmptySideRows(ctx, src)
		},
	}, nil
}

// deleteEmptySideRows deletes the rows of src's locales table that hold no
// value, so the record no longer counts as having that locale.
func deleteEmptySideRows(ctx context.Context, src source) error {
	columns, err := schema.Columns(ctx, src.sideTable())
	if err != nil {
		return err
	}
	q := db.Table(src.sideTable())
	n := 0
	for _, col := range columns {
		switch col.Name {
		case "record_id", "locale", "updated_at", "updated_by":
			continue
		}
		q = q.WhereNull(col.Name)
		n++
	}
	if n == 0 {
		_, err = db.Table(src.sideTable()).Delete(ctx)
		return err
	}
	_, err = q.Delete(ctx)
	return err
}

// sideUniqueSteps adds or removes the unique index on (locale, field).
func sideUniqueSteps(table string, f *pannierschema.Field, indexes []db.IndexInfo) []Step {
	index := ""
	for _, ix := range indexes {
		if ix.Unique && !ix.Primary && slices.Equal(ix.Columns, []string{"locale", f.Name}) {
			index = ix.Name
		}
	}
	switch {
	case f.Unique && index == "":
		return []Step{{
			Risk:    Risky,
			Summary: fmt.Sprintf("Add a unique index on %s (locale, %s) (fails if two records share a value in one locale)", table, f.Name),
			apply: func(ctx context.Context) error {
				return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Unique("locale", f.Name) })
			},
		}}
	case !f.Unique && index != "":
		return []Step{{
			Risk:    Safe,
			Summary: fmt.Sprintf("Remove the unique index on %s (locale, %s)", table, f.Name),
			apply: func(ctx context.Context) error {
				return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropUnique(index) })
			},
		}}
	}
	return nil
}

// removedLocaleSteps deletes the rows of locales no longer configured, and
// their links in src's locales link tables.
func removedLocaleSteps(ctx context.Context, reg *pannierschema.Registry, src source, have map[string]bool) ([]Step, error) {
	table := src.sideTable()
	counts, _, err := countPerLocale(ctx, table, "")
	if err != nil {
		return nil, err
	}
	links := sideLinkTables(src, have)
	var steps []Step
	for _, code := range slices.Sorted(maps.Keys(counts)) {
		if _, ok := reg.Locale(code); ok {
			continue
		}
		summary := fmt.Sprintf("Delete the %d row(s) of %s in locale %s, which is no longer one of the locales", counts[code], table, code)
		for _, link := range links {
			n, err := db.Table(link).WhereEq("locale", code).Count(ctx)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				summary += fmt.Sprintf(", and its %d link(s) in %s", n, link)
			}
		}
		steps = append(steps, Step{
			Risk:    Destructive,
			Summary: summary,
			apply: func(ctx context.Context) error {
				for _, link := range links {
					if _, err := db.Table(link).WhereEq("locale", code).Delete(ctx); err != nil {
						return err
					}
				}
				_, err := db.Table(table).WhereEq("locale", code).Delete(ctx)
				return err
			},
		})
	}
	return steps, nil
}

// sideKindSteps is columnKindSteps for a column of src's locales table.
func sideKindSteps(ctx context.Context, src source, f *pannierschema.Field, old *fieldShape, column string) (steps []Step, converting bool, err error) {
	if old == nil {
		return nil, false, nil
	}
	from := old.field(f.Name)
	ch, _ := compareField(old, f)
	switch ch {
	case widened:
		if st, ok := widenColumn(src.sideTable(), from, f); ok {
			return []Step{st}, false, nil
		}
	case converted:
		st, err := convertSideColumn(ctx, src, from, f, column)
		return []Step{st}, true, err
	case refused, toMany:
		return nil, true, nil // Said once, for the collection's own table.
	}
	return nil, false, nil
}

// convertSideColumn is convertColumn for a column of a locales table.
func convertSideColumn(ctx context.Context, src source, from, to *pannierschema.Field, column string) (Step, error) {
	table := src.sideTable()
	counted, err := convertSideRows(ctx, table, column, from, to, "")
	if err != nil {
		return Step{}, err
	}
	risk := Risky
	if counted.failed > 0 {
		risk = Destructive
	}
	summary := fmt.Sprintf("Change %s.%s from %s to %s: %s", table, to.Name, describeField(from), describeField(to), counted.describe())
	return Step{
		Risk:    risk,
		Summary: summary,
		apply: func(ctx context.Context) error {
			name := to.Name
			temporary := *to
			temporary.Name, temporary.Unique = "_"+string(to.Kind)+"_"+name, false
			if len(temporary.Name) > 63 {
				temporary.Name = temporary.Name[:63]
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { addFieldColumn(t, &temporary, isSQLite(ctx)) }); err != nil {
				return err
			}
			done, err := convertSideRows(ctx, table, column, from, to, temporary.Name)
			if err != nil {
				return err
			}
			if risk != Destructive && done.failed > 0 {
				return done.stale()
			}
			indexes, err := schema.Indexes(ctx, table)
			if err != nil {
				return err
			}
			for _, ix := range indexes {
				if ix.Unique && !ix.Primary && slices.Contains(ix.Columns, column) {
					if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropUnique(ix.Name) }); err != nil {
						return err
					}
				}
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(column) }); err != nil {
				return err
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.RenameColumn(temporary.Name, name) }); err != nil {
				return err
			}
			if err := deleteEmptySideRows(ctx, src); err != nil {
				return err
			}
			if !to.Unique {
				return nil
			}
			return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Unique("locale", name) })
		},
	}, nil
}

// convertSideRows is convertRows for a locales table, whose rows are keyed
// by record and locale.
func convertSideRows(ctx context.Context, table, column string, from, to *pannierschema.Field, into string) (tally, error) {
	var t tally
	row := reflect.StructOf([]reflect.StructField{
		{Name: "RecordID", Type: reflect.TypeFor[string](), Tag: `db:"record_id"`},
		{Name: "Locale", Type: reflect.TypeFor[string](), Tag: `db:"locale"`},
		{Name: "Value", Type: goType(from), Tag: `db:"value"`},
	})
	var after *sideKey
	for {
		rows := reflect.New(reflect.SliceOf(row))
		q := db.Table(table).Select("record_id", "locale", column+" as value").WhereNotNull(column).
			OrderBy("record_id").OrderBy("locale").Limit(500)
		if after != nil {
			k := *after
			q = q.WhereGroup(func(w *db.Query) *db.Query {
				return w.WhereGt("record_id", k.id).OrWhereGroup(func(w *db.Query) *db.Query {
					return w.WhereEq("record_id", k.id).WhereGt("locale", k.locale)
				})
			})
		}
		if err := q.GetInto(ctx, rows.Interface()); err != nil {
			return t, err
		}
		list := rows.Elem()
		for i := range list.Len() {
			k := sideKey{id: list.Index(i).Field(0).String(), locale: list.Index(i).Field(1).String()}
			after = &k
			value := present(from, plain(list.Index(i).Field(2).Interface()))
			if value == nil {
				continue
			}
			t.values++
			out, problem := convertValue(from, to, value)
			if problem != "" {
				t.fail(value, problem)
				continue
			}
			if into == "" {
				continue
			}
			if _, err := db.Table(table).WhereEq("record_id", k.id).WhereEq("locale", k.locale).Update(ctx, db.Values{into: columnValue(out)}); err != nil {
				return t, err
			}
		}
		if list.Len() < 500 {
			return t, nil
		}
	}
}

// swapDefaultStep changes the default locale of src's records from old to
// def: for each record with values in def, those values move to the
// collection's own columns and the old default's move to the locales
// table under old. A field with no value in def keeps the old default's.
func swapDefaultStep(ctx context.Context, src source, old, def string) (Step, error) {
	table := src.sideTable()
	n, err := db.Table(table).WhereEq("locale", def).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	return Step{
		Risk: Risky,
		Summary: fmt.Sprintf("Change the default locale of %s from %s to %s: swap the values of %d record(s) that have values in %s between %s and %s; the others keep their %s values as the default",
			src.table, old, def, n, def, src.table, table, old),
		apply: func(ctx context.Context) error { return swapDefault(ctx, src, old, def) },
	}, nil
}

// swapDefault carries out swapDefaultStep.
func swapDefault(ctx context.Context, src source, old, def string) error {
	table := src.sideTable()
	columns, err := schema.Columns(ctx, table)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, col := range columns {
		have[col.Name] = true
	}
	var fields, links []*pannierschema.Field
	for _, f := range src.c.LocalizedFields() {
		switch {
		case have[f.Name] && f.HasColumn():
			fields = append(fields, f)
		case have[f.Name]:
			ok, err := schema.HasTable(ctx, src.sideLink(f))
			if err != nil {
				return err
			}
			if ok {
				links = append(links, f)
			}
		}
	}
	structOf := func(key string) reflect.Type {
		sf := []reflect.StructField{{Name: "Key", Type: reflect.TypeFor[string](), Tag: reflect.StructTag(fmt.Sprintf(`db:"%s"`, key))}}
		for i, f := range fields {
			sf = append(sf, reflect.StructField{Name: fmt.Sprintf("F%d", i), Type: goType(f), Tag: reflect.StructTag(fmt.Sprintf(`db:"%s"`, f.Name))})
		}
		return reflect.StructOf(sf)
	}
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	newRows := reflect.New(reflect.SliceOf(structOf("record_id")))
	if err := db.Table(table).Select(append([]string{"record_id"}, names...)...).WhereEq("locale", def).GetInto(ctx, newRows.Interface()); err != nil {
		return err
	}
	list := newRows.Elem()
	if list.Len() == 0 {
		return nil
	}
	ids := make([]string, list.Len())
	for i := range list.Len() {
		ids[i] = list.Index(i).Field(0).String()
	}
	mainValues := map[string][]any{}
	for chunk := range slices.Chunk(ids, 500) {
		rows := reflect.New(reflect.SliceOf(structOf("id")))
		if err := db.Table(src.table).Select(append([]string{"id"}, names...)...).WhereIn("id", chunk).GetInto(ctx, rows.Interface()); err != nil {
			return err
		}
		for i := range rows.Elem().Len() {
			r := rows.Elem().Index(i)
			values := make([]any, len(fields))
			for j := range fields {
				values[j] = plain(r.Field(1 + j).Interface())
			}
			mainValues[r.Field(0).String()] = values
		}
	}
	// Unique columns are cleared first, so values that trade places
	// between records never meet in the index.
	clear := db.Values{}
	for _, f := range fields {
		if f.Unique {
			clear[f.Name] = nil
		}
	}
	if len(clear) > 0 {
		for chunk := range slices.Chunk(ids, 500) {
			if _, err := db.Table(src.table).WhereIn("id", chunk).Update(ctx, clear); err != nil {
				return err
			}
		}
	}
	// The many-to-many fields whose list each record has in def.
	listed := map[string]map[string]bool{}
	for _, f := range links {
		listed[f.Name] = map[string]bool{}
		for chunk := range slices.Chunk(ids, 500) {
			marked, err := db.Table(table).WhereEq("locale", def).WhereIn("record_id", chunk).WhereNotNull(f.Name).Pluck[string](ctx, "record_id")
			if err != nil {
				return err
			}
			for _, id := range marked {
				listed[f.Name][id] = true
			}
		}
	}
	now := time.Now().UTC()
	for i := range list.Len() {
		id := list.Index(i).Field(0).String()
		before := mainValues[id]
		if before == nil {
			continue
		}
		mainRow, oldRow := db.Values{}, db.Values{"record_id": id, "locale": old, "updated_at": now}
		for j, f := range fields {
			value := plain(list.Index(i).Field(1 + j).Interface())
			if value == nil {
				value = before[j]
			}
			mainRow[f.Name] = value
			oldRow[f.Name] = before[j]
		}
		if len(mainRow) > 0 {
			if _, err := db.Table(src.table).WhereEq("id", id).Update(ctx, mainRow); err != nil {
				return err
			}
		}
		// A many-to-many field's links: the old default's become its own
		// list in old, and def's, when it has a list, the default's.
		for _, f := range links {
			previous, err := linksOf(ctx, src.link(f), linkColumn(f), id, "")
			if err != nil {
				return err
			}
			if listed[f.Name][id] {
				next, err := linksOf(ctx, src.sideLink(f), linkColumn(f), id, def)
				if err != nil {
					return err
				}
				if err := writeLinks(ctx, src, id, pannierschema.Values{f.Name: next}); err != nil {
					return err
				}
			}
			if _, err := db.Table(src.sideLink(f)).WhereEq("record_id", id).WhereIn("locale", []string{def, old}).Delete(ctx); err != nil {
				return err
			}
			if err := writeSideLinks(ctx, src, f, id, old, previous); err != nil {
				return err
			}
			oldRow[f.Name] = true
		}
		if _, err := db.Table(table).WhereEq("record_id", id).WhereIn("locale", []string{def, old}).Delete(ctx); err != nil {
			return err
		}
		if err := db.Table(table).Insert(ctx, oldRow); err != nil {
			return err
		}
	}
	return deleteEmptySideRows(ctx, src)
}

// linksOf returns the targets record id links to in a link table, in
// order: in locale code of a locales link table, or in a link table for "".
// column is the table's linkColumn.
func linksOf(ctx context.Context, table, column, id, code string) ([]string, error) {
	q := db.Table(table).WhereEq("record_id", id)
	if code != "" {
		q = q.WhereEq("locale", code)
	}
	ids, err := q.OrderBy("position").Pluck[string](ctx, column)
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}
