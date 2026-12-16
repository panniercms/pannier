package schema

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// What rules do to a write (ADR 0041): after the input is merged with the
// stored record, each When rule is evaluated on the merged values. A field
// whose rule fails is hidden: validation skips it, its value is cleared
// (unless KeepWhenHidden), and input that sets it is refused. RequiredWhen
// makes a shown field required while its rule holds.

// Check is what validating a write needs besides its input, current
// values and mode.
type Check struct {
	// Draft skips Required, as for the working copy of a collection with
	// drafts (ValidateDraft).
	Draft bool
	// Stored says the input is a stored record being copied, as when
	// publishing or restoring a version: values of hidden fields are
	// cleared rather than refused.
	Stored bool
	// Views returns, for a collection with localized fields, the record as
	// it reads in each content locale other than the default, given its
	// default locale's and shared values after the write (main). A shared
	// field is hidden only when its rule fails in every locale. Nil for
	// one locale.
	Views func(main Values) []Values
}

// LocaleCheck is Check for ValidateLocaleWith.
type LocaleCheck struct {
	// Stored is as in Check.
	Stored bool
	// Fallback is the record as it would read in the locale without values
	// of its own: the shared values after the write, and each localized
	// field's value from the locales it falls back to. Rules on the
	// locale's fields are evaluated on it, with the locale's own values
	// over it. Nil evaluates no rules.
	Fallback Values
}

// ValidateWith is Validate with the options of check.
func (c *Collection) ValidateWith(input map[string]any, mode Mode, current Values, check Check) (Values, i18n.Problems) {
	return c.validateWith(input, mode, current, check)
}

// hasRules reports whether a field of c, or of its items, has a rule.
func (c *Collection) hasRules() bool {
	return slices.ContainsFunc(c.Fields, func(f *Field) bool { return f.HasRules() || listHasRules(f) })
}

// listHasRules reports whether a sub-field of list field f, at any depth,
// has a rule.
func listHasRules(f *Field) bool {
	if !f.IsList() {
		return false
	}
	var fields []*Field
	fields = append(fields, f.Fields...)
	for _, b := range f.Blocks {
		fields = append(fields, b.Fields...)
	}
	return slices.ContainsFunc(fields, func(sf *Field) bool { return sf.HasRules() || listHasRules(sf) })
}

// ruleRun is one evaluation of c's rules during a write.
type ruleRun struct {
	c        *Collection
	input    map[string]any
	out      Values
	mode     Mode
	current  Values
	required bool
	stored   bool
	errs     *i18n.Problems
}

// apply evaluates the rules of c on the write's values and changes out:
// hidden values are cleared and refused when the input sets them, and
// conditionally required fields checked. views are the record in other
// locales, for shared fields.
func (r *ruleRun) apply(views []Values) {
	c := r.c
	merged := Values{}
	for _, f := range c.Fields {
		if v, ok := r.out[f.Name]; ok {
			merged[f.Name] = v
		} else if r.mode == Update {
			merged[f.Name] = r.current[f.Name]
		}
	}
	top := newScope(c.Fields, merged, nil)
	others := make([]*ruleScope, len(views))
	for i, v := range views {
		others[i] = newScope(c.Fields, v, nil)
	}
	hidden := func(f *Field) bool {
		if !top.isHidden(f) {
			return false
		}
		if f.Localized {
			return true
		}
		// A shared field shows in every locale in which its rule holds.
		for _, o := range others {
			if !o.isHidden(f) {
				return false
			}
		}
		return true
	}
	for _, f := range c.Fields {
		if f.When != nil && hidden(f) {
			r.hide(f, merged)
			continue
		}
		if f.HasRules() && r.required && r.errs.Messages(f.Name) == nil {
			need := f.Required || (f.RequiredWhen != nil && f.RequiredWhen.holds(top))
			if need && blank(f, merged[f.Name]) {
				r.errs.Add(f.Name, r.c.requiredMessage(f))
			}
		}
	}
	for _, f := range c.Fields {
		if !listHasRules(f) || (f.When != nil && hidden(f) && !f.KeepWhenHidden) {
			continue
		}
		var cur []map[string]any
		if r.current != nil {
			cur = itemMaps(r.current[f.Name])
		}
		if value, ok := r.out[f.Name]; ok {
			r.items(f, itemMaps(value), cur, f.Name, top, !r.stored)
			continue
		}
		if r.mode != Update || len(cur) == 0 {
			continue
		}
		// The list is not in the input, but a "/" rule may hide some of
		// its sub-fields now: clear them in a copy, and write it if any.
		items := cloneItems(cur)
		if r.items(f, items, cur, f.Name, top, false) {
			r.out[f.Name] = items
		}
	}
}

// hide handles top-level field f, which its rule hides.
func (r *ruleRun) hide(f *Field, merged Values) {
	value, given := r.out[f.Name]
	_, inInput := r.input[f.Name]
	if inInput && given && !r.stored && !f.KeepWhenHidden && !blank(f, value) &&
		(r.current == nil || !sameStored(value, r.current[f.Name])) && r.errs.Messages(f.Name) == nil {
		r.errs.Add(f.Name, r.c.hiddenMessage(f))
	}
	if f.KeepWhenHidden {
		return
	}
	switch {
	case r.mode == Create:
		delete(r.out, f.Name)
	case given || !blank(f, r.current[f.Name]):
		r.out[f.Name] = nil
	}
	merged[f.Name] = nil
}

// items applies the rules of list field f's sub-fields to items, whose
// stored versions (by _key) are in cur. at is f's error path. fromInput
// says the items were sent, so a value in a hidden sub-field is refused
// unless the item had it already. It reports whether it changed an item.
func (r *ruleRun) items(f *Field, items, cur []map[string]any, at string, root *ruleScope, fromInput bool) bool {
	before := map[string]map[string]any{}
	for _, item := range cur {
		if key, ok := item[KeyField].(string); ok {
			before[key] = item
		}
	}
	changed := false
	for i, item := range items {
		fields, ok := f.ItemFieldsOf(item)
		if !ok {
			continue
		}
		key, _ := item[KeyField].(string)
		prev := before[key]
		scope := newScope(fields, item, root)
		for _, sf := range fields {
			path := at + "." + strconv.Itoa(i) + "." + sf.Name
			if sf.When != nil && scope.isHidden(sf) {
				value := item[sf.Name]
				if fromInput && !sf.KeepWhenHidden && !blank(sf, value) && !isDefault(sf, value) &&
					(prev == nil || !sameStored(value, prev[sf.Name])) && r.errs.Messages(path) == nil {
					r.errs.Add(path, r.c.hiddenMessage(sf))
				}
				if !sf.KeepWhenHidden && !blank(sf, value) {
					item[sf.Name] = emptyItemValue(sf)
					changed = true
				}
				continue
			}
			if sf.HasRules() && r.required && r.errs.Messages(path) == nil {
				need := sf.Required || (sf.RequiredWhen != nil && sf.RequiredWhen.holds(scope))
				if need && blank(sf, item[sf.Name]) {
					r.errs.Add(path, r.c.requiredMessage(sf))
				}
			}
			if listHasRules(sf) {
				var nested []map[string]any
				if prev != nil {
					nested = itemMaps(prev[sf.Name])
				}
				if r.items(sf, itemMaps(item[sf.Name]), nested, at+"."+strconv.Itoa(i)+"."+sf.Name, root, fromInput) {
					changed = true
				}
			}
		}
	}
	return changed
}

// emptyItemValue is a cleared sub-field's value as an item holds it.
func emptyItemValue(f *Field) any {
	if f.IsList() {
		return []map[string]any{}
	}
	return itemValue(f, nil)
}

// isDefault reports whether v is f's default, which a new item gets
// without the input setting it.
func isDefault(f *Field, v any) bool {
	if f.Default == nil {
		return false
	}
	d, problem := f.normalize(f.Default)
	return problem == nil && sameStored(d, v)
}

// sameStored reports whether two values are the same once stored.
func sameStored(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// cloneItems copies items and the lists inside them, so clearing a value
// leaves the stored record as it was.
func cloneItems(items []map[string]any) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, item := range items {
		m := maps.Clone(item)
		for k, v := range m {
			if nested, ok := v.([]map[string]any); ok {
				m[k] = cloneItems(nested)
			}
		}
		out[i] = m
	}
	return out
}

// hiddenMessage refuses input to a field its rule hides.
func (c *Collection) hiddenMessage(f *Field) i18n.Message {
	return i18n.M("server.validation.hidden", "field", c.fieldName(f), "condition", f.whenNote)
}

// HiddenFields returns the names of the top-level fields of c that their
// When rule hides for a record with these values.
func (c *Collection) HiddenFields(values Values) []string {
	var out []string
	scope := newScope(c.Fields, values, nil)
	for _, f := range c.Fields {
		if f.When != nil && scope.isHidden(f) {
			out = append(out, f.Name)
		}
	}
	return out
}

// HiddenValues returns the fields of a stored record (as reads return it)
// that hold a value their rule hides and that a save would clear: names of
// top-level fields, and paths with item positions inside lists
// ("sections.0.button_link"). A rule added to a field leaves stored values
// alone until each record is saved; pannier:migrate --dry-run and
// pannier:doctor count them with this.
func (c *Collection) HiddenValues(record Values) []string {
	if !c.hasRules() {
		return nil
	}
	var out []string
	top := newScope(c.Fields, record, nil)
	for _, f := range c.Fields {
		if f.When != nil && top.isHidden(f) {
			if !f.KeepWhenHidden && !blank(f, record[f.Name]) {
				out = append(out, f.Name)
			}
			continue
		}
		if listHasRules(f) {
			out = appendHiddenItems(out, f, itemMaps(record[f.Name]), f.Name, top)
		}
	}
	return out
}

func appendHiddenItems(out []string, f *Field, items []map[string]any, at string, root *ruleScope) []string {
	for i, item := range items {
		fields, ok := f.ItemFieldsOf(item)
		if !ok {
			continue
		}
		scope := newScope(fields, item, root)
		for _, sf := range fields {
			path := at + "." + strconv.Itoa(i) + "." + sf.Name
			if sf.When != nil && scope.isHidden(sf) {
				if !sf.KeepWhenHidden && !blank(sf, item[sf.Name]) {
					out = append(out, path)
				}
				continue
			}
			if listHasRules(sf) {
				out = appendHiddenItems(out, sf, itemMaps(item[sf.Name]), path, root)
			}
		}
	}
	return out
}

// --- Describing --------------------------------------------------------------

// WhenMessage returns the condition of the field's When rule in words
// ("type is video"), for API documentation and messages; the zero Message
// without one, or before the registry checked the field.
func (f *Field) WhenMessage() i18n.Message { return f.whenNote }

// RequiredWhenMessage is WhenMessage for RequiredWhen.
func (f *Field) RequiredWhenMessage() i18n.Message { return f.requiredWhenNote }

// ruleMessage writes a checked rule in words.
func (c *Collection) ruleMessage(r *Rule, siblings, root []*Field) i18n.Message {
	join := func(key string, rules []*Rule) i18n.Message {
		part := func(sub *Rule) i18n.Message {
			m := c.ruleMessage(sub, siblings, root)
			if sub.And != nil || sub.Or != nil {
				return i18n.M("server.rule.group", "rule", m)
			}
			return m
		}
		m := part(rules[0])
		for _, sub := range rules[1:] {
			m = i18n.M(key, "a", m, "b", part(sub))
		}
		return m
	}
	switch {
	case r.Not != nil:
		return i18n.M("server.rule.not", "rule", c.ruleMessage(r.Not, siblings, root))
	case r.And != nil:
		return join("server.rule.and", r.And)
	case r.Or != nil:
		return join("server.rule.or", r.Or)
	}
	f, _ := resolveRuleField(r.Field, siblings, root)
	name := c.fieldName(f)
	if f.Kind == KindBoolean && (r.Op == "eq" || r.Op == "ne") {
		on, _ := r.Value.(bool)
		if r.Op == "ne" {
			on = !on
		}
		if on {
			return i18n.M("server.rule.on", "field", name)
		}
		return i18n.M("server.rule.off", "field", name)
	}
	if r.Op == "null" {
		if empty, _ := r.Value.(bool); empty {
			return i18n.M("server.rule.empty", "field", name)
		}
		return i18n.M("server.rule.filled", "field", name)
	}
	values := make([]string, 0, 1)
	for _, v := range asList(r.Value) {
		values = append(values, text(v))
	}
	op := r.Op
	if (f.Kind == KindRelations || f.Kind == KindMultiSelect) && (op == "eq" || op == "ne") {
		op = map[string]string{"eq": "any", "ne": "none"}[op]
	}
	return i18n.M("server.rule."+op, "field", name, "value", strings.Join(values, ", "))
}

// localeRules applies the rules of c's localized fields to a write in a
// locale other than the default (ValidateLocaleWith), and returns the
// fields they hide there.
func (c *Collection) localeRules(input map[string]any, out, current Values, check LocaleCheck, required bool, errs *i18n.Problems) map[string]bool {
	hidden := map[string]bool{}
	if check.Fallback == nil || !c.hasRules() {
		return hidden
	}
	view := maps.Clone(check.Fallback)
	for _, f := range c.Fields {
		if !f.Localized {
			continue
		}
		if v, ok := out[f.Name]; ok {
			if v != nil {
				view[f.Name] = v
			}
		} else if current[f.Name] != nil {
			view[f.Name] = current[f.Name]
		}
	}
	scope := newScope(c.Fields, view, nil)
	run := ruleRun{c: c, input: input, out: out, mode: Update, current: current, required: required, stored: check.Stored, errs: errs}
	hasValues := slices.ContainsFunc(c.Fields, func(f *Field) bool {
		if !f.Localized {
			return false
		}
		if v, ok := out[f.Name]; ok {
			return v != nil
		}
		return current[f.Name] != nil
	})
	for _, f := range c.Fields {
		if !f.Localized {
			continue
		}
		if f.When != nil && scope.isHidden(f) {
			hidden[f.Name] = true
			value, given := out[f.Name]
			_, inInput := input[f.Name]
			if inInput && given && !check.Stored && !f.KeepWhenHidden && !blank(f, value) &&
				!sameStored(value, current[f.Name]) && errs.Messages(f.Name) == nil {
				errs.Add(f.Name, c.hiddenMessage(f))
			}
			if !f.KeepWhenHidden && (given || current[f.Name] != nil) {
				out[f.Name] = nil
			}
			continue
		}
		if f.HasRules() && required && hasValues && errs.Messages(f.Name) == nil {
			need := f.Required || (f.RequiredWhen != nil && f.RequiredWhen.holds(scope))
			if need && blank(f, view[f.Name]) {
				errs.Add(f.Name, c.requiredMessage(f))
			}
		}
		if listHasRules(f) {
			cur := itemMaps(current[f.Name])
			if value, ok := out[f.Name]; ok {
				run.items(f, itemMaps(value), cur, f.Name, scope, !check.Stored)
			} else if len(cur) > 0 {
				items := cloneItems(cur)
				if run.items(f, items, cur, f.Name, scope, false) {
					out[f.Name] = items
				}
			}
		}
	}
	return hidden
}
