package access

import (
	"maps"
	"slices"
	"strings"
)

// Field rules (ADR 0043, section 1) restrict, per role, what the role may do
// with single fields of a collection: a field is editable (the default, never
// stored), read-only or hidden. They only take away from what Permissions
// give; a super role has none.

// FieldState is what a role may do with one field.
type FieldState string

// The states a field rule may hold. Editable is the absence of a rule.
const (
	// FieldReadOnly shows the field and never lets the role change it.
	FieldReadOnly FieldState = "read"
	// FieldHidden leaves the field out of everything the role reads, and
	// refuses every write to it.
	FieldHidden FieldState = "hidden"
)

// FieldRules map field paths of one collection to their state. A path is a
// top-level field ("slug"), a group's sub-field ("sections.caption") or a
// block type's sub-field ("body.quote.source": field, block type,
// sub-field). A rule on a group or blocks field covers every item.
type FieldRules map[string]FieldState

// rank orders states from the least to the most restricted.
func (s FieldState) rank() int {
	switch s {
	case FieldReadOnly:
		return 1
	case FieldHidden:
		return 2
	}
	return 0
}

// State returns the state of path: its own rule, or the most restricted
// rule of a field it is inside ("sections" for "sections.caption"); ""
// when the path is editable.
func (r FieldRules) State(path string) FieldState {
	state := r[path]
	for i := strings.LastIndexByte(path, '.'); i > 0; i = strings.LastIndexByte(path[:i], '.') {
		if outer := r[path[:i]]; outer.rank() > state.rank() {
			state = outer
		}
	}
	return state
}

// normalizeFields keeps the rules of named collections only, with known
// states and non-empty paths; the Public role keeps only hidden rules,
// since it never writes.
func normalizeFields(name Role, fields map[string]FieldRules) map[string]FieldRules {
	clean := map[string]FieldRules{}
	for subject, rules := range fields {
		if subject == "" || subject == AllCollections || strings.HasPrefix(subject, "@") {
			continue
		}
		kept := FieldRules{}
		for path, state := range rules {
			if path == "" || (state != FieldReadOnly && state != FieldHidden) {
				continue
			}
			if name == Public && state != FieldHidden {
				continue
			}
			kept[path] = state
		}
		if len(kept) > 0 {
			clean[subject] = kept
		}
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

// coversFields reports whether every field r restricts is at least as
// restricted in other, on each collection other may read or write, its
// own records only included: a role that hides a field cannot give or
// edit a role that shows it.
func (r RoleDef) coversFields(other RoleDef) bool {
	for _, subject := range slices.Sorted(maps.Keys(r.Fields)) {
		if !slices.ContainsFunc(Actions, func(a Action) bool { return other.Reaches(a, subject) > ReachNone }) {
			continue
		}
		mine, theirs := r.Fields[subject], other.Fields[subject]
		for path, state := range mine {
			if theirs.State(path).rank() < state.rank() {
				return false
			}
		}
	}
	return true
}

// FieldsFor returns the field rules that apply to pr on subject, and the
// label of the role they come from, for reasons.
//
// viaPublic says the action is allowed only through the Public role
// (Decision.ViaPublic): then Public's rules apply. published says the call
// reads published copies (or a collection without drafts): when Public
// may read subject too, a field is hidden only when both the principal's
// role and Public hide it, since sending a token never shows less than
// sending none. Super roles and the system have no rules.
func (p Policy) FieldsFor(pr Principal, subject string, viaPublic, published bool) (FieldRules, string) {
	if pr.Kind == System {
		return nil, ""
	}
	public, ok := p.roles[Public]
	if !ok {
		public = PublicRole()
	}
	publicRules := public.Fields[subject]
	role, ok := p.roles[pr.Role]
	if pr.Kind == Guest || viaPublic || !ok {
		return publicRules, public.label()
	}
	if role.Super {
		return nil, role.label()
	}
	rules := role.Fields[subject]
	if !published || len(rules) == 0 || !public.Allows(Read, subject) {
		return rules, role.label()
	}
	out := FieldRules{}
	for path, state := range rules {
		if state != FieldHidden || publicRules.State(path) == FieldHidden {
			out[path] = state
		} else if state == FieldHidden {
			// Shown on the site, so shown here; never written in a read.
			out[path] = FieldReadOnly
		}
	}
	return out, role.label()
}
