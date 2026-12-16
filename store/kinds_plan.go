package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/richtext"
	pannierschema "github.com/panniercms/pannier/schema"
)

// A field's kind, or a setting that decides which values it holds (a text
// field's length, a select field's options, a decimal's places, a
// relation's target), can change in the models. The planner compares each
// field with the shape it recorded when it last applied a plan, and plans
// one of these:
//
//   - widened: every stored value stays valid as it is, such as a longer
//     text field or a slug that becomes text. A safe step changes the
//     column type if it differs (Column.Change); nothing is rewritten.
//   - converted: each stored value is converted as if the record were saved
//     again with it: the old value, as reads return it, is validated as
//     input for the new field (Field.Normalize), after a few exact
//     adjustments such as a date becoming midnight UTC. A value the new
//     field cannot hold exactly is cleared. The plan counts them first: a
//     step that clears none is risky, and fails if by the time it runs it
//     would clear some; a step that clears some is destructive and says how
//     many, with an example.
//   - toMany: a relation becomes a many-to-many field, or a select a
//     multi-select (ADR 0041). Its IDs or values move to the new link
//     table.
//   - refused: there is no sensible mapping, such as text to a relation or
//     a rich text document to an integer. The plan says what to do instead
//     and cannot be applied.
//
// A converted column is copied into a new column of the new type, row by
// row through the store's own formats, and then replaces the old one: SQLite
// rebuilds a table on Column.Change without converting its values, and
// PostgreSQL's casts accept values that Pannier's validation does not (any
// date format, for one), so the count would not match what is kept.
// Conversions append no versions, like decimalToText and renames: they
// change how a value is stored, not what an editor wrote, and the history
// keeps the old values. Restoring an old version validates them against the
// new kind, as any save does.

// change says what a field's new declaration does to its stored values.
type change int

const (
	unchanged change = iota
	widened
	converted
	toMany
	refused
)

// isTextKind reports whether values of kind k are strings stored in a text
// column.
func isTextKind(k pannierschema.Kind) bool {
	switch k {
	case pannierschema.KindText, pannierschema.KindLongText, pannierschema.KindSlug, pannierschema.KindSelect,
		pannierschema.KindEmail, pannierschema.KindURL, pannierschema.KindColor:
		return true
	}
	return false
}

func isNumberKind(k pannierschema.Kind) bool {
	return k == pannierschema.KindInteger || k == pannierschema.KindDecimal
}

func isTimeKind(k pannierschema.Kind) bool {
	return k == pannierschema.KindDate || k == pannierschema.KindDateTime
}

func isDocumentKind(k pannierschema.Kind) bool {
	return k == pannierschema.KindRichText || k == pannierschema.KindJSON
}

func isIDKind(k pannierschema.Kind) bool {
	return k == pannierschema.KindRelation || k == pannierschema.KindRelations || k == pannierschema.KindMedia
}

// field returns the field a recorded shape describes, as far as values are
// concerned.
func (s *fieldShape) field(name string) *pannierschema.Field {
	return &pannierschema.Field{
		Name: name, Label: strings.ReplaceAll(name, "_", " "), Kind: pannierschema.Kind(s.Kind),
		MaxLength: s.Max, Places: s.Places, Options: s.Options, Target: s.Target,
	}
}

// compareField compares a field with its recorded shape. For a refused
// change it also says why.
func compareField(old *fieldShape, f *pannierschema.Field) (change, string) {
	from, to := old.field(f.Name), f
	if from.Kind == to.Kind {
		switch {
		case (to.Kind == pannierschema.KindRelation || to.Kind == pannierschema.KindRelations) && from.Target != "" && from.Target != to.Target:
			return refused, fmt.Sprintf("its stored IDs name records in %s, not %s", from.Target, to.Target)
		case old.legacy:
			return unchanged, ""
		case to.Kind == pannierschema.KindMultiSelect:
			// Options removed: their values are taken out of each list.
			if slices.ContainsFunc(from.Options, func(o string) bool { return !slices.Contains(to.Options, o) }) {
				return converted, ""
			}
			if !slices.Equal(from.Options, to.Options) {
				return widened, ""
			}
		case isTextKind(to.Kind):
			if !textWidens(from, to) {
				return converted, ""
			}
			if from.MaxLen() != to.MaxLen() || !slices.Equal(from.Options, to.Options) {
				return widened, ""
			}
		case to.Kind == pannierschema.KindDecimal && from.Places != to.Places:
			return converted, ""
		}
		return unchanged, ""
	}
	switch {
	case from.IsList() || to.IsList():
		return refused, "the items of a list are not converted to or from another kind"
	case to.Kind == pannierschema.KindLink:
		return linkFrom(from, to)
	case from.Kind == pannierschema.KindLink:
		if to.Kind == pannierschema.KindURL {
			return converted, ""
		}
		return refused, "only a link's address has another form, as a URL field"
	case from.Kind == pannierschema.KindRelation && to.Kind == pannierschema.KindRelations:
		if from.Target != "" && from.Target != to.Target {
			return refused, fmt.Sprintf("its stored IDs name records in %s, not %s", from.Target, to.Target)
		}
		return toMany, ""
	case from.Kind == pannierschema.KindRelations && to.Kind == pannierschema.KindRelation:
		return refused, "a record may link to several records, and a relation holds one"
	case from.Kind == pannierschema.KindSelect && to.Kind == pannierschema.KindMultiSelect:
		return toMany, ""
	case from.Kind == pannierschema.KindMultiSelect && to.Kind == pannierschema.KindSelect:
		return refused, "a record may hold several options, and a select holds one"
	case from.Kind == pannierschema.KindMultiSelect || to.Kind == pannierschema.KindMultiSelect:
		return refused, "a multi-select is converted only from a select"
	case isIDKind(from.Kind) || isIDKind(to.Kind):
		return refused, "IDs of records and media are not converted to or from other values"
	case isTextKind(from.Kind) && isTextKind(to.Kind):
		if textWidens(from, to) {
			return widened, ""
		}
		return converted, ""
	case isTextKind(from.Kind) && (isNumberKind(to.Kind) || isTimeKind(to.Kind) || isDocumentKind(to.Kind) || to.Kind == pannierschema.KindBoolean):
		return converted, ""
	case (isNumberKind(from.Kind) || isTimeKind(from.Kind) || from.Kind == pannierschema.KindBoolean) && isTextKind(to.Kind):
		return converted, ""
	case isNumberKind(from.Kind) && isNumberKind(to.Kind),
		isTimeKind(from.Kind) && isTimeKind(to.Kind),
		isDocumentKind(from.Kind) && isDocumentKind(to.Kind):
		return converted, ""
	case isDocumentKind(from.Kind):
		return refused, fmt.Sprintf("a %s value has no exact %s form", from.Kind, to.Kind)
	}
	return refused, fmt.Sprintf("there is no conversion from %s to %s", from.Kind, to.Kind)
}

// linkFrom compares a field that becomes a link (ADR 0040): a URL or text
// becomes a link to an address, a relation one to a record, a media field
// one to a file.
func linkFrom(from, to *pannierschema.Field) (change, string) {
	switch {
	case isTextKind(from.Kind):
		if !to.AllowsLink(pannierschema.LinkURL) {
			return refused, "the link does not allow addresses"
		}
	case from.Kind == pannierschema.KindRelation:
		if !to.AllowsLink(pannierschema.LinkRecord) || from.Target != "" && !slices.Contains(to.Targets, from.Target) {
			return refused, fmt.Sprintf("the link cannot point at records in %s", from.Target)
		}
	case from.Kind == pannierschema.KindMedia:
		if !to.AllowsLink(pannierschema.LinkMedia) {
			return refused, "the link does not allow files"
		}
	default:
		return refused, fmt.Sprintf("there is no conversion from %s to link", from.Kind)
	}
	return converted, ""
}

// textWidens reports whether every value text field from accepts is valid
// in text field to as it is.
func textWidens(from, to *pannierschema.Field) bool {
	if !isTextKind(from.Kind) || !isTextKind(to.Kind) {
		return false
	}
	switch {
	case from.Kind == to.Kind:
		if to.Kind == pannierschema.KindSelect && slices.ContainsFunc(from.Options, func(o string) bool { return !slices.Contains(to.Options, o) }) {
			return false
		}
	case to.Kind == pannierschema.KindText || to.Kind == pannierschema.KindLongText:
		// Long text keeps spaces around a value that text trims.
		if from.Kind == pannierschema.KindLongText {
			return false
		}
	default:
		return false
	}
	return to.MaxLen() == 0 || (from.MaxLen() != 0 && to.MaxLen() >= from.MaxLen())
}

// describeField names a field's kind and the settings that decide its
// values, such as "text (255 characters)".
func describeField(f *pannierschema.Field) string {
	switch {
	case f.Kind == pannierschema.KindSelect:
		return fmt.Sprintf("select (%s)", strings.Join(f.Options, ", "))
	case f.Kind == pannierschema.KindMultiSelect:
		return fmt.Sprintf("multi-select (%s)", strings.Join(f.Options, ", "))
	case isTextKind(f.Kind) && f.MaxLen() > 0:
		return fmt.Sprintf("%s (%d characters)", f.Kind, f.MaxLen())
	case f.Kind == pannierschema.KindDecimal:
		return fmt.Sprintf("decimal (%d places)", f.Places)
	case f.Kind == pannierschema.KindRelation || f.Kind == pannierschema.KindRelations:
		return fmt.Sprintf("%s to %s", f.Kind, f.Target)
	}
	return string(f.Kind)
}

// insteadHint is the path a refused change suggests.
const insteadHint = "Instead, add a new field of the new kind, copy the values across in your own code, then remove the old field"

func refuseStep(what string, from, to *pannierschema.Field, why string) Step {
	return Step{
		Risk:    Refused,
		Summary: fmt.Sprintf("Cannot change %s from %s to %s: %s. %s", what, describeField(from), describeField(to), why, insteadHint),
		apply:   func(context.Context) error { return ErrRefused },
	}
}

// convertValue converts v, a value of field from as reads return it, to a
// value of field to, as a write would store it. problem says why a value
// cannot be converted, and is empty when it can.
func convertValue(from, to *pannierschema.Field, v any) (out any, problem string) {
	input := v
	switch s, _ := v.(string); {
	case from.Kind == pannierschema.KindLink:
		link := pannierschema.ReadLink(v)
		if pannierschema.LinkKind(str(link["type"])) != pannierschema.LinkURL {
			return nil, fmt.Sprintf("it links to a %s, not an address", str(link["type"]))
		}
		input = link["url"]
	case isTextKind(to.Kind):
		switch x := v.(type) {
		case int64:
			input = strconv.FormatInt(x, 10)
		case bool:
			input = strconv.FormatBool(x)
		}
	case from.Kind == pannierschema.KindDecimal && to.Kind == pannierschema.KindInteger:
		var r big.Rat
		if _, ok := r.SetString(s); !ok {
			return nil, "it is not a number"
		}
		if !r.IsInt() {
			return nil, "it has digits after the point"
		}
		input = r.Num().String()
	case from.Kind == pannierschema.KindDate && to.Kind == pannierschema.KindDateTime:
		input = s + "T00:00:00Z"
	case from.Kind == pannierschema.KindDateTime && to.Kind == pannierschema.KindDate:
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, "it is not a date and time"
		}
		if t = t.UTC(); t.Hour() != 0 || t.Minute() != 0 || t.Second() != 0 {
			return nil, "it has a time of day other than midnight UTC"
		}
		input = t.Format(time.DateOnly)
	case from.Kind == pannierschema.KindRelation && to.Kind == pannierschema.KindRelations,
		from.Kind == pannierschema.KindSelect && to.Kind == pannierschema.KindMultiSelect:
		input = []any{v}
	case from.Kind == pannierschema.KindMultiSelect && to.Kind == pannierschema.KindMultiSelect:
		// Options removed: the values left.
		var kept []any
		for _, o := range linkedIDs(v) {
			if slices.Contains(to.Options, o) {
				kept = append(kept, o)
			}
		}
		input = kept
	case to.Kind == pannierschema.KindLink:
		switch from.Kind {
		case pannierschema.KindRelation:
			input = map[string]any{"type": string(pannierschema.LinkRecord), "collection": from.Target, "id": s}
		case pannierschema.KindMedia:
			input = map[string]any{"type": string(pannierschema.LinkMedia), "id": s}
		default:
			input = map[string]any{"type": string(pannierschema.LinkURL), "url": s}
		}
	case from.Kind == pannierschema.KindJSON && to.Kind == pannierschema.KindRichText:
		raw, _ := v.(json.RawMessage)
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, "it is not valid JSON"
		}
		input = decoded
	}
	out, err := to.Normalize(input)
	if err != nil {
		return nil, strings.TrimSuffix(err.Error(), ".")
	}
	if out == nil {
		return nil, "it would be empty"
	}
	return out, ""
}

// tally counts what a conversion does to the stored values.
type tally struct {
	values, failed   int
	example, problem string
}

func (t *tally) fail(v any, problem string) {
	t.failed++
	if t.example == "" {
		t.example, t.problem = exampleOf(v), problem
	}
}

// describe says what the conversion does, for a step's summary.
func (t *tally) describe() string {
	switch {
	case t.values == 0:
		return "no values are stored yet"
	case t.failed == 0:
		return fmt.Sprintf("all %d stored value(s) convert", t.values)
	}
	return fmt.Sprintf("%d of %d stored value(s) cannot be converted and are cleared (versions keep them), such as %s: %s",
		t.failed, t.values, t.example, t.problem)
}

// stale is the error of a step planned to clear nothing that would now
// clear values.
func (t *tally) stale() error {
	return fmt.Errorf("%d stored value(s) cannot be converted, written since the plan was made; plan again to review them", t.failed)
}

// exampleOf quotes a value for a summary, cut to 40 characters.
func exampleOf(v any) string {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case json.RawMessage:
		s = string(x)
	case *richtext.Node, map[string]any:
		data, _ := json.Marshal(x)
		s = string(data)
	default:
		s = fmt.Sprint(x)
	}
	if utf8.RuneCountInString(s) > 40 {
		s = string([]rune(s)[:40]) + "…"
	}
	return strconv.Quote(s)
}

// --- Columns -----------------------------------------------------------------

// recordedFor returns the recorded shape of f, under its old name when it
// says RenamedFrom and was recorded under that.
func recordedFor(recorded map[string]*fieldShape, f *pannierschema.Field) *fieldShape {
	if old, ok := recorded[f.Name]; ok {
		return old
	}
	if f.RenamedFrom != "" {
		return recorded[f.RenamedFrom]
	}
	return nil
}

// columnKindSteps compares a field that has a column with its recorded
// shape. column is where its values are when the plan is made: its old
// name when the plan renames it. converting says the steps replace the
// column, unique index included, so the unique steps must leave it alone.
func columnKindSteps(ctx context.Context, src source, f *pannierschema.Field, old *fieldShape, column string) (steps []Step, converting bool, err error) {
	if old == nil {
		return nil, false, nil
	}
	from := old.field(f.Name)
	ch, why := compareField(old, f)
	switch ch {
	case widened:
		if st, ok := widenColumn(src.table, from, f); ok {
			return []Step{st}, false, nil
		}
	case converted:
		st, err := convertColumn(ctx, src, from, f, column)
		return []Step{st}, true, err
	case refused:
		if src.published {
			return nil, true, nil // Said once, for the working table.
		}
		return []Step{refuseStep(src.c.Name+"."+f.Name, from, f, why)}, true, nil
	}
	return nil, false, nil
}

// textColumn is the column type a text kind is stored in, for comparing.
func textColumn(f *pannierschema.Field) string {
	if f.Kind == pannierschema.KindLongText {
		return "text"
	}
	return fmt.Sprintf("varchar(%d)", f.MaxLen())
}

// widenColumn changes a text column to hold more. It reports false when
// nothing is worth a step: the column stays and so does the kind.
func widenColumn(table string, from, f *pannierschema.Field) (Step, bool) {
	same := textColumn(from) == textColumn(f)
	if same && from.Kind == f.Kind {
		return Step{}, false
	}
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Change %s.%s from %s to %s: every stored value stays valid", table, f.Name, describeField(from), describeField(f)),
		apply: func(ctx context.Context) error {
			if same {
				return nil
			}
			return schema.Alter(ctx, table, func(t *schema.Blueprint) {
				if f.Kind == pannierschema.KindLongText {
					t.Text(f.Name).Nullable().Change()
					return
				}
				t.String(f.Name).Length(f.MaxLen()).Nullable().Change()
			})
		},
	}, true
}

// convertColumn converts a column's values to field to, one by one, into a
// new column of to's type that then replaces it.
func convertColumn(ctx context.Context, src source, from, to *pannierschema.Field, column string) (Step, error) {
	counted, err := convertRows(ctx, src.table, column, from, to, "")
	if err != nil {
		return Step{}, err
	}
	risk := Risky
	if counted.failed > 0 {
		risk = Destructive
	}
	summary := fmt.Sprintf("Change %s.%s from %s to %s: %s", src.table, to.Name, describeField(from), describeField(to), counted.describe())
	if to.Unique {
		summary += " (fails if two records end up with the same value)"
	}
	return Step{
		Risk:    risk,
		Summary: summary,
		apply: func(ctx context.Context) error {
			// The new column's leading underscore keeps it apart from field
			// names, and it is gone before the next step runs. Its name
			// differs per field and kind, because PostgreSQL drivers cache a
			// statement with the parameter types it was first prepared with.
			table, name := src.table, to.Name
			temporary := *to
			temporary.Name, temporary.Unique = "_"+string(to.Kind)+"_"+name, false
			if len(temporary.Name) > 63 {
				temporary.Name = temporary.Name[:63]
			}
			err := schema.Alter(ctx, table, func(t *schema.Blueprint) { addFieldColumn(t, &temporary, isSQLite(ctx)) })
			if err != nil {
				return err
			}
			done, err := convertRows(ctx, table, name, from, to, temporary.Name)
			if err != nil {
				return err
			}
			if risk != Destructive && done.failed > 0 {
				return done.stale()
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(name) }); err != nil {
				return err
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.RenameColumn(temporary.Name, name) }); err != nil {
				return err
			}
			if !to.Unique {
				return nil
			}
			return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Unique(name) })
		},
	}, nil
}

// convertRows converts the values in a column of table from field from to
// field to, in batches. With into set it writes each converted value to
// that column; else it only counts.
func convertRows(ctx context.Context, table, column string, from, to *pannierschema.Field, into string) (tally, error) {
	var t tally
	row := reflect.StructOf([]reflect.StructField{
		{Name: "ID", Type: reflect.TypeFor[string](), Tag: `db:"id"`},
		{Name: "Value", Type: goType(from), Tag: `db:"value"`},
	})
	after := ""
	for {
		rows := reflect.New(reflect.SliceOf(row))
		q := db.Table(table).Select("id", column+" as value").WhereNotNull(column).OrderBy("id").Limit(500)
		if after != "" {
			q = q.WhereGt("id", after)
		}
		if err := q.GetInto(ctx, rows.Interface()); err != nil {
			return t, err
		}
		list := rows.Elem()
		for i := range list.Len() {
			id := list.Index(i).Field(0).String()
			after = id
			value := present(from, plain(list.Index(i).Field(1).Interface()))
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
			if _, err := db.Table(table).WhereEq("id", id).Update(ctx, db.Values{into: columnValue(out)}); err != nil {
				return t, err
			}
		}
		if list.Len() < 500 {
			return t, nil
		}
	}
}

// manySteps compares c's many-to-many fields with their recorded shapes. A
// relation that became one moves its IDs to the link table, which the plan
// creates before these steps run; any other kind that became one is
// refused.
func manySteps(ctx context.Context, c *pannierschema.Collection, recorded map[string]*fieldShape, have map[string]bool) ([]Step, error) {
	var steps []Step
	for _, f := range c.Fields {
		if f.Kind != pannierschema.KindRelations && f.Kind != pannierschema.KindMultiSelect {
			continue
		}
		old := recordedFor(recorded, f)
		if old == nil {
			continue
		}
		ch, why := compareField(old, f)
		switch ch {
		case refused:
			steps = append(steps, refuseStep(c.Name+"."+f.Name, old.field(f.Name), f, why))
			continue
		case converted:
			// A multi-select's options removed (ADR 0041).
			for _, src := range copiesOf(c) {
				st, err := optionsRemovedStep(ctx, src, f, old.field(f.Name), have)
				if err != nil {
					return nil, err
				}
				if st != nil {
					steps = append(steps, *st)
				}
			}
			continue
		case toMany:
		default:
			continue
		}
		for _, src := range copiesOf(c) {
			if !have[src.table] {
				continue
			}
			column := ""
			for _, name := range []string{f.Name, f.RenamedFrom} {
				if name == "" || column != "" {
					continue
				}
				ok, err := schema.HasColumn(ctx, src.table, name)
				if err != nil {
					return nil, err
				}
				if ok {
					column = name
				}
			}
			if column == "" {
				continue
			}
			st, err := toManyStep(ctx, src, f, column)
			if err != nil {
				return nil, err
			}
			steps = append(steps, st)
		}
		if !f.Localized || !old.Localized {
			continue
		}
		// Each locale's ID, in the locales table, moves to the locales
		// link table (ADR 0029). The column, renamed by then if it was,
		// becomes the field's mark.
		for _, src := range copiesOf(c) {
			if !have[src.sideTable()] {
				continue
			}
			column := ""
			for _, name := range []string{f.Name, f.RenamedFrom} {
				if name == "" || column != "" {
					continue
				}
				ok, err := schema.HasColumn(ctx, src.sideTable(), name)
				if err != nil {
					return nil, err
				}
				if ok {
					column = name
				}
			}
			if column == "" {
				continue
			}
			st, err := sideToManyStep(ctx, src, f, column)
			if err != nil {
				return nil, err
			}
			steps = append(steps, st)
		}
	}
	return steps, nil
}

// sideToManyStep is toManyStep for a localized relation's column in src's
// locales table: each locale's ID moves to the field's locales link table,
// and the column becomes the mark of the locales that have a list.
// column is the column's name when the plan was made; a rename in the same
// plan runs first.
func sideToManyStep(ctx context.Context, src source, f *pannierschema.Field, column string) (Step, error) {
	table, link := src.sideTable(), src.sideLink(f)
	selected := func(column string) *db.Query {
		q := db.Table(table).Select("record_id", "locale", column).SelectRaw("0").WhereNotNull(column)
		switch {
		case f.Kind == pannierschema.KindMultiSelect:
			q = q.WhereIn(column, options(f))
		case !src.published:
			q = q.WhereIn(column, db.Table(f.Target).Select("id"))
		}
		return q
	}
	total, err := db.Table(table).WhereNotNull(column).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	kept, err := selected(column).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	risk, what := Risky, fmt.Sprintf("all %d link(s) are kept", total)
	if total == 0 {
		what = "no values are stored yet"
	}
	if kept < total {
		risk = Destructive
		what = droppedValues(f, total-kept, total)
	}
	change := "relation to relations: move its IDs"
	if f.Kind == pannierschema.KindMultiSelect {
		change = "select to multi-select: move its values"
	}
	return Step{
		Risk: risk,
		Summary: fmt.Sprintf("Change %s.%s from %s to link table %s, keeping the column to mark the locales with a list; %s",
			table, f.Name, change, link, what),
		apply: func(ctx context.Context) error {
			column := f.Name
			if _, err := db.Table(link).InsertUsing(ctx, []string{"record_id", "locale", linkColumn(f), "position"}, selected(column)); err != nil {
				return err
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(column) }); err != nil {
				return err
			}
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { addSideColumn(t, f, isSQLite(ctx)) }); err != nil {
				return err
			}
			listed := db.Table(link).Select("record_id").WhereColumn(link+".record_id", "=", table+".record_id").WhereColumn(link+".locale", "=", table+".locale")
			if _, err := db.Table(table).WhereExists(listed).Update(ctx, db.Values{column: true}); err != nil {
				return err
			}
			return deleteEmptySideRows(ctx, src)
		},
	}, nil
}

// toManyStep moves the IDs of a relation column into the link table of the
// many-to-many field it became, and drops the column. A working copy's link
// table checks that its targets exist, so IDs of deleted records are left
// out there; a published copy keeps them, as published links do.
func toManyStep(ctx context.Context, src source, f *pannierschema.Field, column string) (Step, error) {
	selected := func() *db.Query {
		q := db.Table(src.table).Select("id", column).SelectRaw("0").WhereNotNull(column)
		switch {
		case f.Kind == pannierschema.KindMultiSelect:
			q = q.WhereIn(column, options(f))
		case !src.published:
			q = q.WhereIn(column, db.Table(f.Target).Select("id"))
		}
		return q
	}
	total, err := db.Table(src.table).WhereNotNull(column).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	kept, err := selected().Count(ctx)
	if err != nil {
		return Step{}, err
	}
	link := src.link(f)
	risk, what := Risky, fmt.Sprintf("all %d link(s) are kept", total)
	if total == 0 {
		what = "no values are stored yet"
	}
	if kept < total {
		risk = Destructive
		what = droppedValues(f, total-kept, total)
	}
	change := "relation to relations: move its IDs"
	if f.Kind == pannierschema.KindMultiSelect {
		change = "select to multi-select: move its values"
	}
	return Step{
		Risk: risk,
		Summary: fmt.Sprintf("Change %s.%s from %s to link table %s and drop the column; %s",
			src.table, f.Name, change, link, what),
		apply: func(ctx context.Context) error {
			if _, err := db.Table(link).InsertUsing(ctx, []string{"record_id", linkColumn(f), "position"}, selected()); err != nil {
				return err
			}
			return schema.Alter(ctx, src.table, func(t *schema.Blueprint) { t.DropColumn(column) })
		},
	}, nil
}

// options returns a multi-select's options as query values.
func options(f *pannierschema.Field) []any {
	out := make([]any, len(f.Options))
	for i, o := range f.Options {
		out[i] = o
	}
	return out
}

// droppedValues says how many of the stored values moving to a link table
// are dropped, and why.
func droppedValues(f *pannierschema.Field, dropped, total int) string {
	if f.Kind == pannierschema.KindMultiSelect {
		return fmt.Sprintf("%d of %d stored value(s) are not among its options and are dropped (versions keep them)", dropped, total)
	}
	return fmt.Sprintf("%d of %d stored ID(s) name %s records that no longer exist and are dropped", dropped, total, f.Target)
}

// optionsRemovedStep takes the values of options a multi-select no longer
// has out of src's link tables (its locales link table too), counted: risky
// when none are stored, else destructive. It returns nil for a copy whose
// tables do not exist yet.
func optionsRemovedStep(ctx context.Context, src source, f, from *pannierschema.Field, have map[string]bool) (*Step, error) {
	tables := []string{}
	for _, t := range []string{src.link(f), src.sideLink(f)} {
		if have[t] {
			tables = append(tables, t)
		}
	}
	if len(tables) == 0 {
		return nil, nil
	}
	var removed []string
	for _, o := range from.Options {
		if !slices.Contains(f.Options, o) {
			removed = append(removed, o)
		}
	}
	gone := func(table string) *db.Query { return db.Table(table).WhereNotIn("value", options(f)) }
	count := func(ctx context.Context) (int, error) {
		n := 0
		for _, t := range tables {
			some, err := gone(t).Count(ctx)
			if err != nil {
				return 0, err
			}
			n += some
		}
		return n, nil
	}
	n, err := count(ctx)
	if err != nil {
		return nil, err
	}
	risk, what := Risky, "no record holds them"
	if n > 0 {
		risk, what = Destructive, fmt.Sprintf("%d stored value(s) are taken out of their lists (versions keep them)", n)
	}
	return &Step{
		Risk: risk,
		Summary: fmt.Sprintf("Remove option(s) %s from %s.%s, a multi-select: %s",
			strings.Join(removed, ", "), src.table, f.Name, what),
		apply: func(ctx context.Context) error {
			now, err := count(ctx)
			if err != nil {
				return err
			}
			if risk != Destructive && now > 0 {
				return fmt.Errorf("%d stored value(s) of removed options were written since the plan was made; plan again to review them", now)
			}
			for _, t := range tables {
				if _, err := gone(t).Delete(ctx); err != nil {
					return err
				}
			}
			return nil
		},
	}, nil
}

// refusedLink reports whether table is a link table that a refused change
// keeps: one of a many-to-many field whose kind changed to another.
func refusedLink(c *pannierschema.Collection, recorded map[string]*fieldShape, table string) bool {
	name, ok := strings.CutPrefix(table, pannierschema.LocalesTableOf(pannierschema.PublishedTable(c))+"__")
	if !ok {
		name, ok = strings.CutPrefix(table, pannierschema.PublishedTable(c)+"__")
	}
	if !ok {
		name, ok = strings.CutPrefix(table, pannierschema.LocalesTable(c)+"__")
	}
	if !ok {
		name, _ = strings.CutPrefix(table, c.Name+"__")
	}
	f := c.Field(name)
	if f == nil {
		for _, candidate := range c.Fields {
			if candidate.RenamedFrom == name {
				f = candidate
			}
		}
	}
	old := recorded[name]
	return f != nil && old != nil && f.Kind != pannierschema.Kind(old.Kind) &&
		(old.Kind == string(pannierschema.KindRelations) || old.Kind == string(pannierschema.KindMultiSelect))
}

// --- Items -------------------------------------------------------------------

// subFieldKindStep compares a sub-field with its recorded shape. It
// reports false when nothing changed that items need to know.
func subFieldKindStep(sf *pannierschema.Field, old *fieldShape, hops []hop, block, oldBlock, where string) (itemStep, bool) {
	from := old.field(sf.Name)
	ch, why := compareField(old, sf)
	what := fmt.Sprintf("sub-field %s in %s", sf.Name, where)
	switch ch {
	case widened:
		if from.Kind == sf.Kind {
			return itemStep{}, false // A longer limit or more options.
		}
		return itemStep{
			risk:    Safe,
			summary: fmt.Sprintf("Change %s from %s to %s: every stored value stays valid", what, describeField(from), describeField(sf)),
		}, true
	case converted, toMany:
		t := &tally{}
		return itemStep{
			risk:    Risky,
			summary: fmt.Sprintf("Change %s from %s to %s (rewrites stored items)", what, describeField(from), describeField(sf)),
			hops:    hops, op: convertKey(block, oldBlock, sf, from, t), tally: t,
		}, true
	case refused:
		st := refuseStep(what, from, sf, why)
		return itemStep{risk: st.Risk, summary: st.Summary}, true
	}
	return itemStep{}, false
}

// convertKey converts a sub-field's values to its new kind. A value it
// cannot convert is cleared. It finds the sub-field and block type under
// their old names too, so that a plan that also renames them counts the
// values before the renames are applied.
func convertKey(block, oldBlock string, to, from *pannierschema.Field, t *tally) listOp {
	// A group holding the old sub-field reads a stored value as reads did.
	reader := &pannierschema.Field{Kind: pannierschema.KindGroup, Fields: []*pannierschema.Field{from}}
	convert := func(item map[string]any) bool {
		key := to.Name
		raw, ok := item[key]
		if !ok && to.RenamedFrom != "" {
			key = to.RenamedFrom
			raw, ok = item[key]
		}
		if !ok || raw == nil {
			return false
		}
		value := reader.ReadItems([]any{map[string]any{from.Name: raw}})[0][from.Name]
		if value == nil || reflect.DeepEqual(value, []string{}) {
			return false
		}
		t.values++
		out, problem := convertValue(from, to, value)
		if problem != "" {
			t.fail(value, problem)
			item[key] = nil
			if to.Kind == pannierschema.KindRelations || to.Kind == pannierschema.KindMultiSelect {
				item[key] = []string{}
			}
			return true
		}
		if sameJSON(raw, out) {
			return false
		}
		item[key] = out
		return true
	}
	return func(items []any) ([]any, int) {
		n := eachItem(items, block, convert)
		if oldBlock != "" {
			n += eachItem(items, oldBlock, convert)
		}
		return items, n
	}
}

// sameJSON reports whether two values have the same JSON.
func sameJSON(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && canonicalJSON(ja) == canonicalJSON(jb)
}

// ErrRefused is returned by Apply when the plan holds a change Pannier does
// not make; the step's summary says what to do instead.
var ErrRefused = errors.New("store: the plan holds a change Pannier cannot make; see the refused step for what to do instead")
