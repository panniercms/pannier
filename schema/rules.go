package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/richtext"
)

// Rules make a field depend on the values of others (ADR 0041,
// docs/rules.md). A rule is a small JSON value written with the helpers
// below (Eq, In, Null, And …) and attached to a field with When or
// RequiredWhen:
//
//	schema.Select("type", []string{"article", "video"}, schema.Required),
//	schema.URL("video_url", schema.Required, schema.When(schema.Eq("type", "video"))),
//
// The operators are the filter operators of the delivery API, with the
// same list per kind (Operators), combined with and, or and not. The store
// evaluates rules on every write with this file's evaluator, the admin with
// admin/src/lib/rules.ts; both run the vectors in schema/testdata/rules.

// Rule is one condition on a record's values: a comparison (Field, Op and
// Value), or And, Or or Not of other rules. Exactly one of the four shapes
// is set. Build rules with the helpers rather than by hand.
type Rule struct {
	// Field names the field compared: a sibling (another top-level field,
	// or another sub-field of the same item), or with a leading "/" a
	// top-level field of the record, so a sub-field can follow it.
	Field string
	// Op is one of the field kind's Operators.
	Op string
	// Value is what the field is compared with: one value, a list for in,
	// nin, any, all and none, and true ("is empty") or false ("has a
	// value") for null.
	Value any
	And   []*Rule
	Or    []*Rule
	Not   *Rule
}

// MaxRuleDepth is how deeply and, or and not may nest.
const MaxRuleDepth = 4

// Eq holds while field equals value.
func Eq(field string, value any) *Rule { return &Rule{Field: field, Op: "eq", Value: value} }

// Ne holds while field does not equal value, including while it is empty.
func Ne(field string, value any) *Rule { return &Rule{Field: field, Op: "ne", Value: value} }

// In holds while field equals one of values.
func In(field string, values ...any) *Rule { return &Rule{Field: field, Op: "in", Value: values} }

// Nin holds while field equals none of values, including while it is
// empty.
func Nin(field string, values ...any) *Rule { return &Rule{Field: field, Op: "nin", Value: values} }

// Lt holds while field is less than value: numbers, dates and times.
func Lt(field string, value any) *Rule { return &Rule{Field: field, Op: "lt", Value: value} }

// Lte holds while field is at most value.
func Lte(field string, value any) *Rule { return &Rule{Field: field, Op: "lte", Value: value} }

// Gt holds while field is more than value.
func Gt(field string, value any) *Rule { return &Rule{Field: field, Op: "gt", Value: value} }

// Gte holds while field is at least value.
func Gte(field string, value any) *Rule { return &Rule{Field: field, Op: "gte", Value: value} }

// Contains holds while a text field contains text, ignoring case.
func Contains(field, text string) *Rule { return &Rule{Field: field, Op: "contains", Value: text} }

// Starts holds while a text field starts with text, ignoring case.
func Starts(field, text string) *Rule { return &Rule{Field: field, Op: "starts", Value: text} }

// Null holds while field is empty: null, "", an empty list or an empty
// rich text document.
func Null(field string) *Rule { return &Rule{Field: field, Op: "null", Value: true} }

// NotNull holds while field has a value.
func NotNull(field string) *Rule { return &Rule{Field: field, Op: "null", Value: false} }

// Any holds while a many-to-many field links to at least one of ids, or a
// multi-select holds at least one of these options.
func Any(field string, ids ...string) *Rule { return &Rule{Field: field, Op: "any", Value: ids} }

// All holds while a many-to-many field links to every one of ids, or a
// multi-select holds every one of these options.
func All(field string, ids ...string) *Rule { return &Rule{Field: field, Op: "all", Value: ids} }

// None holds while a many-to-many field links to none of ids, or a
// multi-select holds none of these options.
func None(field string, ids ...string) *Rule { return &Rule{Field: field, Op: "none", Value: ids} }

// And holds while every one of rules holds.
func And(rules ...*Rule) *Rule { return &Rule{And: rules} }

// Or holds while at least one of rules holds.
func Or(rules ...*Rule) *Rule { return &Rule{Or: rules} }

// Not holds while rule does not.
func Not(rule *Rule) *Rule { return &Rule{Not: rule} }

// When shows a field only while rule holds (ADR 0041). While it does not,
// the field is hidden: the admin leaves it out of the form, validation
// skips it (Required means "required when shown"), a write clears its
// value (the version before keeps it), and input that sets it is refused.
//
//	schema.Date("ends_on", schema.When(schema.Eq("multi_day", true)))
func When(rule *Rule) Option { return func(f *Field) { f.When = rule } }

// RequiredWhen keeps a field shown and makes it required while rule holds:
//
//	schema.Text("offer_code", schema.RequiredWhen(schema.Gt("price", "0")))
func RequiredWhen(rule *Rule) Option { return func(f *Field) { f.RequiredWhen = rule } }

// KeepWhenHidden keeps the value of a field that When hides, rather than
// clearing it on save, and accepts input to it; validation still skips it.
// For the rare field whose value should survive, such as a sale price
// shown only while an item is on sale.
func KeepWhenHidden(f *Field) { f.KeepWhenHidden = true }

// HasRules reports whether the field has When or RequiredWhen.
func (f *Field) HasRules() bool { return f.When != nil || f.RequiredWhen != nil }

// --- JSON --------------------------------------------------------------------

// MarshalJSON writes the rule in its JSON form:
// {"field": …, "op": …, "value": …}, {"and": […]}, {"or": […]} or
// {"not": …}.
func (r *Rule) MarshalJSON() ([]byte, error) {
	switch {
	case r == nil:
		return []byte("null"), nil
	case r.Not != nil:
		return json.Marshal(map[string]any{"not": r.Not})
	case r.And != nil:
		return json.Marshal(map[string]any{"and": r.And})
	case r.Or != nil:
		return json.Marshal(map[string]any{"or": r.Or})
	}
	return json.Marshal(struct {
		Field string `json:"field"`
		Op    string `json:"op"`
		Value any    `json:"value"`
	}{r.Field, r.Op, r.Value})
}

// UnmarshalJSON reads a rule's JSON form. Numbers are kept as json.Number,
// so a decimal loses no digits.
func (r *Rule) UnmarshalJSON(data []byte) error {
	var raw struct {
		Field string          `json:"field"`
		Op    string          `json:"op"`
		Value json.RawMessage `json:"value"`
		And   []*Rule         `json:"and"`
		Or    []*Rule         `json:"or"`
		Not   *Rule           `json:"not"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = Rule{Field: raw.Field, Op: raw.Op, And: raw.And, Or: raw.Or, Not: raw.Not}
	if len(raw.Value) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw.Value))
		dec.UseNumber()
		if err := dec.Decode(&r.Value); err != nil {
			return err
		}
	}
	return nil
}

// --- Operators ---------------------------------------------------------------

// Operators returns the operators that rules and the delivery API's filters
// (ADR 0023) allow on a field of kind k, in a fixed order. Rich text,
// JSON, groups and blocks may only be tested with null (filters cannot
// test rich text at all).
func Operators(k Kind) []string {
	switch k {
	case KindText, KindSlug:
		return []string{"eq", "ne", "in", "nin", "contains", "starts", "null"}
	case KindLongText:
		return []string{"eq", "ne", "contains", "starts", "null"}
	case KindSelect, KindRelation, KindMedia:
		return []string{"eq", "ne", "in", "nin", "null"}
	case KindInteger, KindDecimal, KindDate, KindDateTime:
		return []string{"eq", "ne", "in", "nin", "lt", "lte", "gt", "gte", "null"}
	case KindRelations, KindMultiSelect:
		// eq and ne on a list: "holds this one" and "does not".
		return []string{"eq", "ne", "null", "any", "all", "none"}
	case KindJSON, KindGroup, KindBlocks, KindRichText:
		return []string{"null"}
	case KindLink:
		// eq compares what the link points at, "pages:<id>" or
		// "media:<id>" (ADR 0040).
		return []string{"eq", "null"}
	}
	// Boolean, email, URL and colour.
	return []string{"eq", "ne", "null"}
}

// listOps are the operators that take a list of values.
var listOps = []string{"in", "nin", "any", "all", "none"}

// --- Evaluating --------------------------------------------------------------

// ruleScope is what a rule is evaluated against: a list of sibling fields
// with their values, and for an item's sub-fields the record's top level
// (root), which names starting with "/" read. A field hidden by its own
// rule reads as empty.
type ruleScope struct {
	fields []*Field
	values map[string]any
	root   *ruleScope
	hidden map[string]bool
	busy   map[string]bool
}

func newScope(fields []*Field, values map[string]any, root *ruleScope) *ruleScope {
	return &ruleScope{fields: fields, values: values, root: root, hidden: map[string]bool{}, busy: map[string]bool{}}
}

// lookup returns the field a rule names and its value.
func (s *ruleScope) lookup(name string) (*Field, any) {
	sc := s
	if rest, ok := strings.CutPrefix(name, "/"); ok {
		name = rest
		if s.root != nil {
			sc = s.root
		}
	}
	f := fieldNamed(sc.fields, name)
	if f == nil || sc.isHidden(f) {
		return f, nil
	}
	return f, sc.values[name]
}

// isHidden reports whether f's When rule fails in s.
func (s *ruleScope) isHidden(f *Field) bool {
	if f.When == nil {
		return false
	}
	if h, ok := s.hidden[f.Name]; ok {
		return h
	}
	if s.busy[f.Name] {
		return false // A cycle, which the registry refuses at startup.
	}
	s.busy[f.Name] = true
	h := !f.When.holds(s)
	delete(s.busy, f.Name)
	s.hidden[f.Name] = h
	return h
}

// holds evaluates the rule in s.
func (r *Rule) holds(s *ruleScope) bool {
	switch {
	case r == nil:
		return true
	case r.Not != nil:
		return !r.Not.holds(s)
	case r.And != nil:
		for _, sub := range r.And {
			if !sub.holds(s) {
				return false
			}
		}
		return true
	case r.Or != nil:
		for _, sub := range r.Or {
			if sub.holds(s) {
				return true
			}
		}
		return false
	}
	f, v := s.lookup(r.Field)
	if f == nil {
		return false
	}
	return matches(f, r.Op, r.Value, v)
}

// Holds evaluates rule against the values of fields, siblings of the field
// the rule is on. root holds the record's top-level fields and values for
// a rule on a sub-field (names starting with "/"); nil for a top-level
// field. A field hidden by its own When rule reads as empty.
func (r *Rule) Holds(fields []*Field, values Values, rootFields []*Field, rootValues Values) bool {
	var root *ruleScope
	if rootFields != nil {
		root = newScope(rootFields, rootValues, nil)
	}
	return r.holds(newScope(fields, values, root))
}

// matches compares a field's value v with a rule's operator and value.
func matches(f *Field, op string, want, v any) bool {
	empty := blank(f, v)
	if op == "null" {
		b, _ := want.(bool)
		return empty == b
	}
	if f.Kind == KindRelations || f.Kind == KindMultiSelect {
		have, wants := idList(v), idList(want)
		if f.Kind == KindMultiSelect {
			// Options compare as text, case and all.
			have, wants = textList(v), textList(want)
		}
		hits := 0
		for _, w := range wants {
			if slices.Contains(have, w) {
				hits++
			}
		}
		switch op {
		case "eq", "any":
			return hits > 0
		case "ne", "none":
			return hits == 0
		case "all":
			return len(wants) > 0 && hits == len(wants)
		}
		return false
	}
	if empty {
		return op == "ne" || op == "nin"
	}
	switch op {
	case "eq":
		return equalAs(f, v, want)
	case "ne":
		return !equalAs(f, v, want)
	case "in", "nin":
		in := slices.ContainsFunc(asList(want), func(w any) bool { return equalAs(f, v, w) })
		return in == (op == "in")
	case "lt", "lte", "gt", "gte":
		c, ok := compareAs(f, v, want)
		if !ok {
			return false
		}
		switch op {
		case "lt":
			return c < 0
		case "lte":
			return c <= 0
		case "gt":
			return c > 0
		}
		return c >= 0
	case "contains", "starts":
		// As the delivery API's search does (internal/store/fold.go): lower case,
		// and σ for a final sigma, so "ΛΌΓΟΣ" contains "λόγος".
		have, wantText := foldText(text(v)), foldText(text(want))
		if op == "contains" {
			return strings.Contains(have, wantText)
		}
		return strings.HasPrefix(have, wantText)
	}
	return false
}

// blank reports whether v leaves f empty: null, "", an empty list or an
// empty rich text document.
func blank(f *Field, v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return x == ""
	case json.RawMessage:
		return len(x) == 0 || string(x) == "null"
	case *richtext.Node:
		return richtext.IsEmpty(x)
	}
	if f.Kind == KindRichText {
		doc, err := richtext.Decode(v)
		return err == nil && richtext.IsEmpty(doc)
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice {
		return rv.Len() == 0
	}
	return false
}

// asList returns a rule's or a value's list as []any; a single value is a
// list of one.
func asList(v any) []any {
	rv := reflect.ValueOf(v)
	if v == nil {
		return nil
	}
	if rv.Kind() != reflect.Slice {
		return []any{v}
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

// idList returns record IDs in lower case.
func idList(v any) []string {
	var out []string
	for _, x := range asList(v) {
		if s, ok := x.(string); ok {
			out = append(out, strings.ToLower(strings.TrimSpace(s)))
		}
	}
	return out
}

// textList returns the strings in a value or a rule's list, as they are.
func textList(v any) []string {
	var out []string
	for _, x := range asList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// text writes a scalar value as text.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// equalAs compares two values as f's kind compares them: numbers exactly
// ("10.50" equals "10.5"), times as instants, colours and IDs ignoring case,
// text exactly.
func equalAs(f *Field, a, b any) bool {
	switch f.Kind {
	case KindInteger, KindDecimal, KindDateTime:
		c, ok := compareAs(f, a, b)
		return ok && c == 0
	case KindBoolean:
		x, okA := a.(bool)
		y, okB := b.(bool)
		return okA && okB && x == y
	case KindRelation, KindMedia:
		return strings.EqualFold(text(a), text(b))
	case KindLink:
		ref := LinkRef(a)
		return ref != "" && strings.EqualFold(ref, strings.TrimSpace(text(b)))
	case KindColor:
		return expandColor(text(a)) == expandColor(text(b))
	}
	return text(a) == text(b)
}

// compareAs orders two values of f's kind: numbers by value, dates by day,
// date-times as instants. ok is false when either cannot be read.
func compareAs(f *Field, a, b any) (int, bool) {
	switch f.Kind {
	case KindInteger, KindDecimal:
		x, okA := number(a)
		y, okB := number(b)
		if !okA || !okB {
			return 0, false
		}
		return x.Cmp(y), true
	case KindDateTime:
		x, okA := instant(a)
		y, okB := instant(b)
		if !okA || !okB {
			return 0, false
		}
		return x.Compare(y), true
	case KindDate:
		return strings.Compare(text(a), text(b)), true
	}
	return strings.Compare(text(a), text(b)), true
}

// number reads an exact number from a JSON number, an integer, a float or
// decimal text.
func number(v any) (*big.Rat, bool) {
	s := ""
	switch x := v.(type) {
	case int:
		return new(big.Rat).SetInt64(int64(x)), true
	case int64:
		return new(big.Rat).SetInt64(x), true
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	default:
		return nil, false
	}
	if !decimalPattern.MatchString(s) || s == "" || s == "+" || s == "-" || s == "." {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// instant reads a date-time, to the millisecond, as the admin does.
func instant(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x.Truncate(time.Millisecond), true
	case string:
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(x))
		if err != nil {
			return time.Time{}, false
		}
		return t.Truncate(time.Millisecond), true
	}
	return time.Time{}, false
}

// expandColor writes a colour as lower-case "#rrggbb".
func expandColor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) == 4 && s[0] == '#' {
		return string([]byte{'#', s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	return s
}

// --- Checking ----------------------------------------------------------------

// checkRules checks the rules of c's fields and of its items' sub-fields:
// names, operators, values, cycles, and the fields that may not have one.
// It runs after the fields are checked and the title field is known.
func (c *Collection) checkRules() error {
	where := func(f *Field) string { return fmt.Sprintf("collection %q, field %q", c.Name, f.Name) }
	for _, f := range c.Fields {
		if err := c.checkFieldRules(f, c.Fields, nil, where(f)); err != nil {
			return err
		}
		switch {
		case !f.HasRules():
		case f.Name == c.TitleField:
			return fmt.Errorf("%s: the title field names the record everywhere, so it cannot have a rule", where(f))
		case f.Required && f.Unique:
			return fmt.Errorf("%s: a required unique field cannot have a rule; make it optional, or drop the rule", where(f))
		}
	}
	if err := checkCycles(c.Fields, fmt.Sprintf("collection %q", c.Name), true); err != nil {
		return err
	}
	for _, f := range c.Fields {
		if f.IsList() {
			if err := c.checkItemRules(f, where(f)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkItemRules checks the rules on the sub-fields of list field f, at
// every depth.
func (c *Collection) checkItemRules(f *Field, where string) error {
	check := func(fields []*Field, at string) error {
		for _, sf := range fields {
			sw := fmt.Sprintf("%s, sub-field %q", at, sf.Name)
			if err := c.checkFieldRules(sf, fields, c.Fields, sw); err != nil {
				return err
			}
			if sf.IsList() {
				if err := c.checkItemRules(sf, sw); err != nil {
					return err
				}
			}
		}
		return checkCycles(fields, at, false)
	}
	if f.Kind == KindGroup {
		return check(f.Fields, where)
	}
	for _, b := range f.Blocks {
		if err := check(b.Fields, fmt.Sprintf("%s, block %q", where, b.Name)); err != nil {
			return err
		}
	}
	return nil
}

// checkFieldRules checks f's rules among its siblings; root is the
// record's top-level fields for a sub-field, nil for a top-level field.
func (c *Collection) checkFieldRules(f *Field, siblings, root []*Field, where string) error {
	if f.KeepWhenHidden && f.When == nil {
		return fmt.Errorf("%s: KeepWhenHidden keeps the value of a field that When hides, but the field has no When", where)
	}
	if f.RequiredWhen != nil && f.Collapsed {
		return fmt.Errorf("%s: a field that can be required cannot be collapsed; editors would have to open it to fill it in", where)
	}
	if f.HasRules() {
		for _, other := range siblings {
			if other.Kind == KindSlug && other.Source == f.Name {
				return fmt.Errorf("%s: it is the source of slug %q, so it cannot have a rule", where, other.Name)
			}
		}
	}
	for _, r := range []*Rule{f.When, f.RequiredWhen} {
		if r == nil {
			continue
		}
		if err := checkRule(r, f, siblings, root, 0); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	if f.When != nil {
		f.whenNote = c.ruleMessage(f.When, siblings, root)
	}
	if f.RequiredWhen != nil {
		f.requiredWhenNote = c.ruleMessage(f.RequiredWhen, siblings, root)
	}
	return nil
}

// resolveRuleField returns the field a rule names, from self's siblings or,
// with a leading "/", the record's top level.
func resolveRuleField(name string, siblings, root []*Field) (*Field, bool) {
	if rest, ok := strings.CutPrefix(name, "/"); ok {
		if root == nil {
			return fieldNamed(siblings, rest), true
		}
		return fieldNamed(root, rest), false
	}
	return fieldNamed(siblings, name), true
}

func checkRule(r *Rule, self *Field, siblings, root []*Field, depth int) error {
	shapes := 0
	for _, set := range []bool{r.Field != "" || r.Op != "", r.And != nil, r.Or != nil, r.Not != nil} {
		if set {
			shapes++
		}
	}
	if shapes != 1 {
		return fmt.Errorf("a rule is a comparison (field, op and value), and, or or not, exactly one of them")
	}
	if r.And != nil || r.Or != nil || r.Not != nil {
		if depth >= MaxRuleDepth {
			return fmt.Errorf("rules nest and, or and not at most %d deep", MaxRuleDepth)
		}
		subs := append(slices.Clone(r.And), r.Or...)
		if r.Not != nil {
			subs = append(subs, r.Not)
		}
		if len(subs) == 0 {
			return fmt.Errorf("and and or need at least one rule")
		}
		for _, sub := range subs {
			if sub == nil {
				return fmt.Errorf("a rule inside and, or or not is nil")
			}
			if err := checkRule(sub, self, siblings, root, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	f, sibling := resolveRuleField(r.Field, siblings, root)
	if f == nil {
		if strings.HasPrefix(r.Field, "/") {
			return fmt.Errorf("the rule names %q, which is not a field of the collection", r.Field)
		}
		if root != nil {
			return fmt.Errorf("the rule names %q, which is not a sub-field of the same item; name a field of the record with a leading /", r.Field)
		}
		return fmt.Errorf("the rule names %q, which is not a field of the collection", r.Field)
	}
	if sibling && f == self {
		return fmt.Errorf("the rule names the field it is on")
	}
	ops := Operators(f.Kind)
	if !slices.Contains(ops, r.Op) {
		return fmt.Errorf("the rule uses %q on %q, a %s field, which allows %s", r.Op, r.Field, f.Kind, strings.Join(ops, ", "))
	}
	return checkRuleValue(r, f)
}

// checkRuleValue reports a rule value that is not valid for f.
func checkRuleValue(r *Rule, f *Field) error {
	switch {
	case r.Op == "null":
		if _, ok := r.Value.(bool); !ok {
			return fmt.Errorf("null on %q takes true (is empty) or false (has a value), not %v", r.Field, r.Value)
		}
		return nil
	case slices.Contains(listOps, r.Op):
		rv := reflect.ValueOf(r.Value)
		if r.Value == nil || rv.Kind() != reflect.Slice || rv.Len() == 0 {
			return fmt.Errorf("%s on %q takes a list of one or more values", r.Op, r.Field)
		}
	case r.Value == nil:
		return fmt.Errorf("%s on %q needs a value; use null to test for an empty field", r.Op, r.Field)
	case reflect.ValueOf(r.Value).Kind() == reflect.Slice:
		return fmt.Errorf("%s on %q takes one value; use in for several", r.Op, r.Field)
	case r.Op == "contains" || r.Op == "starts":
		if s, ok := r.Value.(string); !ok || s == "" {
			return fmt.Errorf("%s on %q takes some text", r.Op, r.Field)
		}
		return nil
	}
	for _, v := range asList(r.Value) {
		if err := ruleValueValid(f, v); err != nil {
			return fmt.Errorf("value %v for %q: %w", v, r.Field, err)
		}
	}
	return nil
}

// ruleValueValid reports whether v is a value field f can hold, in a form
// both evaluators read the same way.
func ruleValueValid(f *Field, v any) error {
	switch f.Kind {
	case KindBoolean:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("a boolean field is compared with true or false")
		}
		return nil
	case KindInteger, KindDecimal:
		if _, ok := number(v); !ok {
			return fmt.Errorf("it is not a number")
		}
		if _, isString := v.(string); !isString && f.Kind == KindDecimal {
			if _, isNumber := v.(json.Number); !isNumber {
				return fmt.Errorf("write a decimal as text, such as %q, so it keeps its digits", decimalExample(f.Places))
			}
		}
	case KindRelation, KindMedia, KindRelations:
		if s, ok := v.(string); !ok || !looksLikeID(s) {
			return fmt.Errorf("it is not a record ID")
		}
		return nil
	case KindMultiSelect:
		if s, ok := v.(string); !ok || !slices.Contains(f.Options, s) {
			return fmt.Errorf("it is not one of the options: %s", strings.Join(f.Options, ", "))
		}
		return nil
	case KindLink:
		s, _ := v.(string)
		collection, _, ok := ParseLinkRef(s)
		if !ok {
			return fmt.Errorf(`a link is compared with "collection:id" or "media:id"`)
		}
		if collection != "" && !slices.Contains(f.Targets, collection) && len(f.Targets) > 0 {
			return fmt.Errorf("the field does not link to %s", collection)
		}
		return nil
	}
	if _, isString := v.(string); !isString && f.Kind != KindInteger && f.Kind != KindDecimal {
		return fmt.Errorf("a %s field is compared with text", f.Kind)
	}
	if _, problem := f.normalize(v); problem != nil {
		return fmt.Errorf("%s", i18n.English(problem.message(nil, f)))
	}
	return nil
}

// checkCycles refuses fields whose When rules depend on each other, such
// as A shown when B is set and B shown when A is set. top says whether
// fields are the collection's own, for which "/name" is a sibling too.
func checkCycles(fields []*Field, where string, top bool) error {
	deps := map[string][]string{}
	for _, f := range fields {
		if f.When == nil {
			continue
		}
		for _, name := range f.When.names() {
			if rest, ok := strings.CutPrefix(name, "/"); ok {
				if !top {
					continue // An item's "/" names are outside it.
				}
				name = rest
			}
			deps[f.Name] = append(deps[f.Name], name)
		}
	}
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		switch state[name] {
		case 1:
			i := slices.Index(path, name)
			return fmt.Errorf("%s: the rules of %s depend on each other, so none of them could ever be shown", where, strings.Join(append(path[i:], name), " → "))
		case 2:
			return nil
		}
		state[name] = 1
		for _, dep := range deps[name] {
			if err := visit(dep, append(path, name)); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	for _, f := range fields {
		if err := visit(f.Name, nil); err != nil {
			return err
		}
	}
	return nil
}

// names returns the field names a rule reads.
func (r *Rule) names() []string {
	if r == nil {
		return nil
	}
	if r.Field != "" {
		return []string{r.Field}
	}
	var out []string
	for _, sub := range r.And {
		out = append(out, sub.names()...)
	}
	for _, sub := range r.Or {
		out = append(out, sub.names()...)
	}
	return append(out, r.Not.names()...)
}

// foldText lower-cases s and turns a final sigma into σ, the fold the
// store's text search uses, so a rule and the same API filter agree.
func foldText(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ς", "σ")
}
