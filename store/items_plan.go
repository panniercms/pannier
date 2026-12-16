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
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/brand"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Inside a group's or blocks field's JSON there are no columns for the
// planner to compare (ADR 0025). So it records the shape of every field it
// last applied in a row of its own table, and compares the models with that,
// without reading records: a sub-field or block type that says RenamedFrom
// becomes a risky step that rewrites the stored items, and one that is gone
// a destructive step that strips it. The same record tells the planner when
// a field's kind changed, top-level or inside items (see kinds_plan.go).

// SchemaTable holds what the planner recorded about the models.
var SchemaTable = brand.Table("schema")

// SchemaMigration creates the planner's table.
var SchemaMigration = db.Migration{
	Name: "2026_12_08_000030_create_pannier_schema_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, SchemaTable, func(table *schema.Blueprint) {
			table.String("name").Length(100).Primary()
			table.Text("state")
			table.Timestamp("updated_at")
		})
	},
}

// fieldShapesRow is the row that holds the field shapes. legacyShapesRow
// is the row an earlier build kept for lists only, with kinds only; it is
// read when the first is missing, and replaced by it.
const (
	fieldShapesRow  = "field_shapes"
	legacyShapesRow = "item_shapes"
)

// fieldShape is what the planner records about a field, top-level or inside
// items: its kind, the settings that decide which values it holds, and,
// for a list, its items' fields.
type fieldShape struct {
	Kind string `json:"kind"`
	// Max is a text kind's length limit (Field.MaxLen), 0 for none.
	Max     int                               `json:"max,omitempty"`
	Places  int                               `json:"places,omitempty"`
	Options []string                          `json:"options,omitempty"`
	Target  string                            `json:"target,omitempty"`
	Fields  map[string]*fieldShape            `json:"fields,omitempty"`
	Blocks  map[string]map[string]*fieldShape `json:"blocks,omitempty"`
	// Localized says a top-level field has values per locale, in the
	// collection's locales table (ADR 0029).
	Localized bool `json:"localized,omitempty"`
	// legacy says the shape was read from legacyShapesRow: only its kind
	// is known, and its settings are taken to be unchanged.
	legacy bool
}

// fieldShapes are the shapes of every field, by collection and field.
type fieldShapes map[string]map[string]*fieldShape

func shapeOf(f *pannierschema.Field) *fieldShape {
	s := &fieldShape{Kind: string(f.Kind), Localized: f.Localized}
	switch f.Kind {
	case pannierschema.KindDecimal:
		s.Places = f.Places
	case pannierschema.KindRelation, pannierschema.KindRelations:
		s.Target = f.Target
	case pannierschema.KindSelect, pannierschema.KindMultiSelect:
		s.Options = slices.Clone(f.Options)
	}
	if isTextKind(f.Kind) {
		s.Max = f.MaxLen()
	}
	if !f.IsList() {
		return s
	}
	fields := func(list []*pannierschema.Field) map[string]*fieldShape {
		out := map[string]*fieldShape{}
		for _, sf := range list {
			out[sf.Name] = shapeOf(sf)
		}
		return out
	}
	if f.Kind == pannierschema.KindGroup {
		s.Fields = fields(f.Fields)
		return s
	}
	s.Blocks = map[string]map[string]*fieldShape{}
	for _, b := range f.Blocks {
		s.Blocks[b.Name] = fields(b.Fields)
	}
	return s
}

// markLegacy marks a shape, and the shapes inside it, as legacy.
func (s *fieldShape) markLegacy() {
	s.legacy = true
	for _, sf := range s.Fields {
		sf.markLegacy()
	}
	for _, fields := range s.Blocks {
		for _, sf := range fields {
			sf.markLegacy()
		}
	}
}

// declaredShapes returns the field shapes the models declare.
func declaredShapes(reg *pannierschema.Registry) fieldShapes {
	out := fieldShapes{}
	for _, c := range reg.Collections() {
		out[c.Name] = map[string]*fieldShape{}
		for _, f := range c.Fields {
			out[c.Name][f.Name] = shapeOf(f)
		}
	}
	return out
}

// recordedShapes reads the field shapes the planner last applied. It returns
// none when its table does not exist yet: a fresh database, or a dry run
// before Pannier's own migrations.
func recordedShapes(ctx context.Context) (fieldShapes, bool, error) {
	ok, err := schema.HasTable(ctx, SchemaTable)
	if err != nil || !ok {
		return fieldShapes{}, false, err
	}
	shapes := fieldShapes{}
	for _, row := range []string{fieldShapesRow, legacyShapesRow} {
		var rows []struct {
			State string `db:"state"`
		}
		if err := db.Table(SchemaTable).Select("state").WhereEq("name", row).GetInto(ctx, &rows); err != nil {
			return nil, false, err
		}
		if len(rows) == 0 {
			continue
		}
		if err := json.Unmarshal([]byte(rows[0].State), &shapes); err != nil {
			return nil, false, fmt.Errorf("store: %s holds field shapes that cannot be read: %w", SchemaTable, err)
		}
		if row == legacyShapesRow {
			for _, fields := range shapes {
				for _, s := range fields {
					s.markLegacy()
				}
			}
		}
		break
	}
	return shapes, true, nil
}

// recordShapes stores the field shapes, for the next plan to compare with.
// names are the fields whose shapes changed.
func recordShapes(shapes fieldShapes, names []string) Step {
	listed := names
	if len(names) > 6 {
		listed = append(slices.Clone(names[:5]), fmt.Sprintf("and %d more", len(names)-5))
	}
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Record the shapes of %s, for the next plan to compare with", strings.Join(listed, ", ")),
		apply: func(ctx context.Context) error {
			data, err := json.Marshal(shapes)
			if err != nil {
				return err
			}
			if _, err := db.Table(SchemaTable).WhereEq("name", legacyShapesRow).Delete(ctx); err != nil {
				return err
			}
			return db.Table(SchemaTable).UpdateOrInsert(ctx, db.Values{"name": fieldShapesRow},
				db.Values{"state": string(data), "updated_at": time.Now().UTC()})
		},
	}
}

// changedShapes names the fields, as collection.field, whose recorded shape
// differs from the declared one, or that are recorded no longer.
func changedShapes(declared, recorded fieldShapes) []string {
	var names []string
	shapeJSON := func(s *fieldShape) string {
		data, _ := json.Marshal(s)
		return string(data)
	}
	for c, fields := range declared {
		for f, s := range fields {
			if old, ok := recorded[c][f]; !ok || old.legacy || shapeJSON(old) != shapeJSON(s) {
				names = append(names, c+"."+f)
			}
		}
	}
	for c, fields := range recorded {
		for f := range fields {
			if _, ok := declared[c][f]; !ok {
				names = append(names, c+"."+f)
			}
		}
	}
	slices.Sort(names)
	return names
}

// hop leads from a list's items into a list inside them: the block type
// the item must have ("" in a group) and the list field to follow.
type hop struct{ block, field string }

// listOp changes the items of one list in place and returns the list and
// how many items it changed.
type listOp func(items []any) ([]any, int)

// itemStep is a planned rewrite of the stored items of one list field. A
// step without op changes nothing stored. A step with a tally converts
// values: its risk and the end of its summary are settled by counting what
// it would clear.
type itemStep struct {
	risk    Risk
	summary string
	hops    []hop
	op      listOp
	tally   *tally
}

// itemSteps compares a list field with its recorded shape and returns the
// rewrites that bring stored items in line: renames first, then removals,
// parents before what is inside them.
func itemSteps(f *pannierschema.Field, recorded *fieldShape, where string) []itemStep {
	if recorded == nil || recorded.Kind != string(f.Kind) {
		return nil // New, or its kind changed: refused with its column.
	}
	return diffList(f, recorded, nil, where)
}

func diffList(f *pannierschema.Field, recorded *fieldShape, hops []hop, where string) []itemStep {
	if f.Kind == pannierschema.KindGroup {
		return diffFields(f.Fields, recorded.Fields, hops, "", "", where, "the items of "+where)
	}
	var steps []itemStep
	matched := map[string]bool{}
	for _, b := range f.Blocks {
		fields, ok := recorded.Blocks[b.Name]
		oldName := ""
		if ok {
			matched[b.Name] = true
		} else if b.RenamedFrom != "" {
			if fields, ok = recorded.Blocks[b.RenamedFrom]; ok {
				matched[b.RenamedFrom] = true
				oldName = b.RenamedFrom
				steps = append(steps, itemStep{
					risk:    Risky,
					summary: fmt.Sprintf("Rename block type %s to %s in %s (rewrites stored items)", b.RenamedFrom, b.Name, where),
					hops:    hops, op: renameType(b.RenamedFrom, b.Name),
				})
			}
		}
		if ok {
			steps = append(steps, diffFields(b.Fields, fields, hops, b.Name, oldName, where, fmt.Sprintf("the %s blocks of %s", b.Name, where))...)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(recorded.Blocks)) {
		if !matched[name] {
			steps = append(steps, itemStep{
				risk:    Destructive,
				summary: fmt.Sprintf("Remove block type %s from %s and the %%d item(s) of that type (if it was renamed, add RenamedFrom: %q to the new block)", name, where, name),
				hops:    hops, op: removeType(name),
			})
		}
	}
	return steps
}

// diffFields compares the sub-fields of the items at path (a group's, or
// one block type's) with their recorded shapes. where describes them.
// oldBlock is the block type's name before a rename this plan makes, so
// that a conversion counts its items before the rename is applied.
func diffFields(fields []*pannierschema.Field, recorded map[string]*fieldShape, hops []hop, block, oldBlock, path, where string) []itemStep {
	var steps []itemStep
	matched := map[string]bool{}
	for _, sf := range fields {
		old, ok := recorded[sf.Name]
		if ok {
			matched[sf.Name] = true
		} else if sf.RenamedFrom != "" {
			if old, ok = recorded[sf.RenamedFrom]; ok {
				matched[sf.RenamedFrom] = true
				steps = append(steps, itemStep{
					risk:    Risky,
					summary: fmt.Sprintf("Rename sub-field %s to %s in %s (rewrites stored items)", sf.RenamedFrom, sf.Name, where),
					hops:    hops, op: renameKey(block, sf.RenamedFrom, sf.Name),
				})
			}
		}
		switch {
		case !ok:
		case sf.IsList() && old.Kind == string(sf.Kind):
			inner := append(slices.Clone(hops), hop{block: block, field: sf.Name})
			steps = append(steps, diffList(sf, old, inner, path+"."+sf.Name)...)
		default:
			if st, changed := subFieldKindStep(sf, old, hops, block, oldBlock, where); changed {
				steps = append(steps, st)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(recorded)) {
		if !matched[name] {
			steps = append(steps, itemStep{
				risk:    Destructive,
				summary: fmt.Sprintf("Remove sub-field %s from %s and the values %%d item(s) hold (if it was renamed, add schema.RenamedFrom(%q) to the new sub-field)", name, where, name),
				hops:    hops, op: removeKey(block, name),
			})
		}
	}
	return steps
}

// eachItem calls fn on the items of a block type, or every item for "".
func eachItem(items []any, block string, fn func(item map[string]any) bool) int {
	n := 0
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok || (block != "" && item[pannierschema.TypeField] != block) {
			continue
		}
		if fn(item) {
			n++
		}
	}
	return n
}

// renameKey moves a sub-field's value to its new name. An item that has
// the new name already is left as it is, so the step can run twice.
func renameKey(block, old, name string) listOp {
	return func(items []any) ([]any, int) {
		return items, eachItem(items, block, func(item map[string]any) bool {
			value, ok := item[old]
			if !ok {
				return false
			}
			if _, taken := item[name]; !taken {
				item[name] = value
			}
			delete(item, old)
			return true
		})
	}
}

// removeKey strips a sub-field. It counts the items that held a value.
func removeKey(block, name string) listOp {
	return func(items []any) ([]any, int) {
		return items, eachItem(items, block, func(item map[string]any) bool {
			value, ok := item[name]
			delete(item, name)
			return ok && value != nil
		})
	}
}

func renameType(old, name string) listOp {
	return func(items []any) ([]any, int) {
		return items, eachItem(items, old, func(item map[string]any) bool {
			item[pannierschema.TypeField] = name
			return true
		})
	}
}

// removeType strips the items of a block type.
func removeType(name string) listOp {
	return func(items []any) ([]any, int) {
		kept := make([]any, 0, len(items))
		for _, raw := range items {
			if item, ok := raw.(map[string]any); ok && item[pannierschema.TypeField] == name {
				continue
			}
			kept = append(kept, raw)
		}
		return kept, len(items) - len(kept)
	}
}

// rewriteList applies op to the list that hops lead to from items, in
// every item, and returns the new top-level list and how many items op
// changed.
func rewriteList(items []any, hops []hop, op listOp) ([]any, int) {
	if len(hops) == 0 {
		return op(items)
	}
	n := 0
	eachItem(items, hops[0].block, func(item map[string]any) bool {
		inner, ok := item[hops[0].field].([]any)
		if !ok {
			return false
		}
		rewritten, changed := rewriteList(inner, hops[1:], op)
		item[hops[0].field] = rewritten
		n += changed
		return changed > 0
	})
	return items, n
}

// rewriteColumn applies a step to the stored items of one column of every
// table that holds c's records, in batches. With write false it only
// counts. Tables and columns that do not exist yet are skipped.
func rewriteColumn(ctx context.Context, c *pannierschema.Collection, column string, st itemStep, write bool) (int, error) {
	total := 0
	for _, src := range copiesOf(c) {
		if ok, err := schema.HasTable(ctx, src.table); err != nil || !ok {
			if err != nil {
				return 0, err
			}
			continue
		}
		if ok, err := schema.HasColumn(ctx, src.table, column); err != nil || !ok {
			if err != nil {
				return 0, err
			}
			continue
		}
		err := eachListValue(ctx, src.table, column, func(id, value string) error {
			items, ok := decodeItems(value)
			if !ok {
				return nil // Not a list: left for the next save to report.
			}
			rewritten, n := rewriteList(items, st.hops, st.op)
			total += n
			if n == 0 || !write {
				return nil
			}
			var stored any
			if len(rewritten) > 0 {
				data, err := json.Marshal(rewritten)
				if err != nil {
					return err
				}
				stored = string(data)
			}
			_, err := db.Table(src.table).WhereEq("id", id).Update(ctx, db.Values{column: stored})
			return err
		})
		if err != nil {
			return 0, err
		}
		n, err := rewriteSideColumn(ctx, src, column, st, write)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// rewriteSideColumn is rewriteColumn for the column of a localized list in
// src's locales table, if it has one.
func rewriteSideColumn(ctx context.Context, src source, column string, st itemStep, write bool) (int, error) {
	table := src.sideTable()
	if !src.c.IsLocalized() || isLinkTable(src.c, table) {
		return 0, nil
	}
	if ok, err := schema.HasTable(ctx, table); err != nil || !ok {
		return 0, err
	}
	if ok, err := schema.HasColumn(ctx, table, column); err != nil || !ok {
		return 0, err
	}
	total := 0
	err := eachSideValue(ctx, table, column, func(k sideKey, value string) error {
		items, ok := decodeItems(value)
		if !ok {
			return nil
		}
		rewritten, n := rewriteList(items, st.hops, st.op)
		total += n
		if n == 0 || !write {
			return nil
		}
		data, err := json.Marshal(rewritten)
		if err != nil {
			return err
		}
		_, err = db.Table(table).WhereEq("record_id", k.id).WhereEq("locale", k.locale).Update(ctx, db.Values{column: string(data)})
		return err
	})
	return total, err
}

// decodeItems reads stored JSON as a list, keeping numbers as they are.
func decodeItems(value string) ([]any, bool) {
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	var items []any
	if err := dec.Decode(&items); err != nil {
		return nil, false
	}
	return items, true
}

// listSteps returns the steps that bring the stored items of c's lists in
// line with recorded, the shapes the planner last applied.
func listSteps(ctx context.Context, c *pannierschema.Collection, recorded map[string]*fieldShape) ([]Step, error) {
	var steps []Step
	for _, f := range c.Fields {
		if !f.IsList() {
			continue
		}
		old, ok := recorded[f.Name]
		if !ok && f.RenamedFrom != "" {
			old = recorded[f.RenamedFrom]
		}
		// Values are counted where the items are now: under the old name
		// when the column is renamed in the same plan.
		column := f.Name
		if has, err := schema.HasColumn(ctx, c.Name, column); err == nil && !has && f.RenamedFrom != "" {
			column = f.RenamedFrom
		}
		for _, st := range itemSteps(f, old, c.Name+"."+f.Name) {
			summary, risk := st.summary, st.risk
			switch {
			case st.tally != nil:
				*st.tally = tally{}
				if _, err := rewriteColumn(ctx, c, column, st, false); err != nil {
					return nil, err
				}
				summary += ": " + st.tally.describe()
				if st.tally.failed > 0 {
					risk = Destructive
				}
			case st.risk == Destructive:
				n, err := rewriteColumn(ctx, c, column, st, false)
				if err != nil {
					return nil, err
				}
				summary = fmt.Sprintf(summary, n)
			}
			steps = append(steps, Step{
				Risk:    risk,
				Summary: summary,
				apply: func(ctx context.Context) error {
					if st.op == nil {
						return nil
					}
					if st.tally != nil {
						*st.tally = tally{}
					}
					if _, err := rewriteColumn(ctx, c, f.Name, st, true); err != nil {
						return err
					}
					if st.tally != nil && risk != Destructive && st.tally.failed > 0 {
						return st.tally.stale()
					}
					return nil
				},
			})
		}
	}
	return steps, nil
}

// rebuildStep lists the references inside c's items again, after steps
// that moved, renamed or removed them.
func rebuildStep(c *pannierschema.Collection) Step {
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Update the index of references inside the items of %s", c.Name),
		apply: func(ctx context.Context) error {
			_, err := rebuildCollection(ctx, c)
			return err
		},
	}
}
