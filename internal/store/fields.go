package store

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The field view (ADR 0043, section 1): for one principal and one
// collection, which fields a call hides and which it may not change. It is
// computed once per collection per call, from the decision the call already
// made and the principal's role, and every read and write path asks it.
// Private fields (schema.Private) are one more source of hidden fields.

// fieldView is what one principal may see and change of one collection.
// The nil view hides nothing and locks nothing (the system, a super role).
type fieldView struct {
	c *schema.Collection
	// private hides the collection's private fields and the system fields
	// that name who made a record (HidesPrivate).
	private bool
	// rules are the field rules on c, by path: the role's and the
	// application's (access.FieldAuthorizer), the most restricted of each.
	// role is the label of the role, for reasons; roleRules and app are
	// the two sources apart, so a reason names the one that decided.
	rules     access.FieldRules
	role      string
	roleRules access.FieldRules
	app       access.FieldRules
	// shown are the hidden paths of a write view that published reads
	// show anyway, because the Public role reads them (ADR 0043, "a token
	// never shows less than none"): the stored value sent back is
	// accepted, as for a read-only field, since it is no secret.
	shown map[string]bool
}

// newFieldView returns the view of c with these rules (the role's, then the
// application's), or nil when it restricts nothing. A rule on a field's old
// name (RenamedFrom) applies to the field under its new name, so a rename
// never loses a restriction.
func newFieldView(c *schema.Collection, private bool, rules access.FieldRules, role string, app access.FieldRules) *fieldView {
	if !private && len(rules) == 0 && len(app) == 0 {
		return nil
	}
	rules, app = renamed(c, rules), renamed(c, app)
	return &fieldView{c: c, private: private, rules: access.MergeFields(rules, app), role: role, roleRules: rules, app: app}
}

// renamed returns rules with each rule on a field's old name also under
// its new name.
func renamed(c *schema.Collection, rules access.FieldRules) access.FieldRules {
	if len(rules) == 0 {
		return rules
	}
	rules = maps.Clone(rules)
	for _, f := range c.Fields {
		if f.RenamedFrom == "" {
			continue
		}
		for path, state := range rules {
			if rest, ok := strings.CutPrefix(path, f.RenamedFrom); ok && (rest == "" || rest[0] == '.') {
				if _, set := rules[f.Name+rest]; !set {
					rules[f.Name+rest] = state
				}
			}
		}
	}
	return rules
}

// byApp reports whether the application's rules, not the role's, decide
// the state of path, so a reason names the site's rules.
func (v *fieldView) byApp(path string) bool {
	return v.app.State(path) != "" && v.roleRules.State(path) != v.rules.State(path)
}

// hidesPrivate reports whether the view hides private fields and the
// author keys.
func (v *fieldView) hidesPrivate() bool { return v != nil && v.private }

// state returns the state of a field path for this view.
func (v *fieldView) state(path string) access.FieldState {
	if v == nil {
		return ""
	}
	return v.rules.State(path)
}

// hides reports whether top-level field f is hidden.
func (v *fieldView) hides(f *schema.Field) bool {
	if v == nil || f == nil {
		return false
	}
	return (v.private && f.Private) || v.state(f.Name) == access.FieldHidden
}

// usable reports whether the caller may see, filter, sort by or choose f;
// a nil field (a system field) is usable here.
func (v *fieldView) usable(f *schema.Field) bool { return !v.hides(f) }

// locks reports whether the caller may not change path: it is read-only or
// hidden, or a private field hidden from it.
func (v *fieldView) locks(path string) bool {
	if v == nil {
		return false
	}
	if f := v.c.Field(strings.Split(path, ".")[0]); f != nil && v.private && f.Private {
		return true
	}
	return v.state(path) != ""
}

// subRules reports whether a rule names a sub-field of list field f, so its
// items must be walked.
func (v *fieldView) subRules(f *schema.Field) bool {
	if v == nil || len(v.rules) == 0 || !f.IsList() {
		return false
	}
	for path := range v.rules {
		if strings.HasPrefix(path, f.Name+".") {
			return true
		}
	}
	return false
}

// itemPath is the rule path of sub-field sf in item of list field f: the
// list and the sub-field for a group, with the block type between for
// blocks.
func itemPath(f *schema.Field, item map[string]any, sf *schema.Field) string {
	if f.Kind == schema.KindBlocks {
		t, _ := item[schema.TypeField].(string)
		return f.Name + "." + t + "." + sf.Name
	}
	return f.Name + "." + sf.Name
}

// hidesSub reports whether sub-field name of list field f is hidden in
// every item that can hold it (for a filter or an expand, which do not
// name the block type) or in any of them (when any is true).
func (v *fieldView) hidesSub(f *schema.Field, name string, any bool) bool {
	if v == nil || len(v.rules) == 0 {
		return false
	}
	if f.Kind != schema.KindBlocks {
		return v.state(f.Name+"."+name) == access.FieldHidden
	}
	seen, hidden := 0, 0
	for _, b := range f.Blocks {
		if !slices.ContainsFunc(b.Fields, func(sf *schema.Field) bool { return sf.Name == name }) {
			continue
		}
		seen++
		if v.state(f.Name+"."+b.Name+"."+name) == access.FieldHidden {
			hidden++
		}
	}
	if any {
		return hidden > 0
	}
	return seen > 0 && hidden == seen
}

// omit deletes from r what the view hides: hidden top-level fields, hidden
// sub-fields from each item (keeping _key), and, when private fields are
// hidden, the private fields and the author keys. A localized collection's
// rows of other locales hold the same fields, so it applies to them too.
func (v *fieldView) omit(r Record) {
	if v == nil || r == nil {
		return
	}
	for _, f := range v.c.Fields {
		if v.hides(f) {
			delete(r, f.Name)
			continue
		}
		if v.subRules(f) {
			if value, ok := r[f.Name]; ok {
				r[f.Name] = v.omitItems(f, value)
			}
		}
	}
	if v.private {
		for _, key := range schema.AuthorKeys {
			delete(r, key)
		}
	}
}

// omitItems returns list field f's items without their hidden sub-fields.
// It copies the items it changes, so a stored record shared with another
// reader stays whole.
func (v *fieldView) omitItems(f *schema.Field, value any) any {
	switch items := value.(type) {
	case []map[string]any:
		out := make([]map[string]any, len(items))
		for i, item := range items {
			out[i] = v.omitItem(f, item)
		}
		return out
	case []any:
		out := make([]any, len(items))
		for i, raw := range items {
			if item, ok := raw.(map[string]any); ok {
				out[i] = v.omitItem(f, item)
			} else {
				out[i] = raw
			}
		}
		return out
	case map[string]any:
		// A localized list read with locale=*: one list per locale.
		out := make(map[string]any, len(items))
		for code, list := range items {
			out[code] = v.omitItems(f, list)
		}
		return out
	}
	return value
}

func (v *fieldView) omitItem(f *schema.Field, item map[string]any) map[string]any {
	fields, ok := f.ItemFieldsOf(item)
	if !ok {
		return item
	}
	var out map[string]any
	for _, sf := range fields {
		if v.state(itemPath(f, item, sf)) != access.FieldHidden {
			continue
		}
		if _, has := item[sf.Name]; !has {
			continue
		}
		if out == nil {
			out = maps.Clone(item)
		}
		delete(out, sf.Name)
	}
	if out == nil {
		return item
	}
	return out
}

// omitChanged removes the hidden fields from a version's list of changed
// fields ("title", "title.de", "sections"); a list whose items changed only
// in hidden sub-fields still names the list, since items may have moved.
func (v *fieldView) omitChanged(changed []string) []string {
	if v == nil || len(changed) == 0 {
		return changed
	}
	out := make([]string, 0, len(changed))
	for _, name := range changed {
		head, _, _ := strings.Cut(name, ".")
		if f := v.c.Field(head); f != nil && v.hides(f) {
			continue
		}
		if v.private && slices.Contains(schema.AuthorKeys, head) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// omitVersion removes from a version what the view hides: hidden values
// from its snapshot (in every locale of a localized one) and hidden fields
// from Changed. A version whose changes were all hidden keeps its number
// and an empty Changed; the admin reads it as "Changes to fields you
// cannot see".
func omitVersion(v *fieldView, ver *version.Version) {
	if v == nil {
		return
	}
	v.omit(ver.Snapshot)
	ver.Changed = v.omitChanged(ver.Changed)
	ver.Cause.AI = v.omitAI(ver.Cause.AI)
}

// omitAI removes from an "ai" cause (ADR 0053) the fields the view hides;
// the cause stays, saying AI helped, when it names none the reader sees.
func (v *fieldView) omitAI(cause *version.AICause) *version.AICause {
	if v == nil || cause == nil {
		return cause
	}
	out := *cause
	out.Fields = v.omitChanged(cause.Fields)
	return &out
}

// --- Where the rules come from ------------------------------------------------

// WithRoles gives the store the roles whose field rules (ADR 0043) it
// applies, read for each call: Pannier passes the roles stored in the
// database. The roles' rules apply whatever authorizer the store asks,
// so an application's own authorizer cannot switch them off. Without it,
// the store uses its authorizer when that is an access.Policy, and no
// field rules otherwise.
func WithRoles(load func(context.Context) (access.Policy, error)) Option {
	return func(s *Store) { s.roles = load }
}

// policy returns the roles to take field rules from, or false when there
// are none to take.
func (s *Store) policy(ctx context.Context) (access.Policy, bool, error) {
	if s.roles != nil {
		p, err := s.roles(ctx)
		return p, err == nil, err
	}
	if p, ok := s.inner.(access.Policy); ok {
		return p, true, nil
	}
	return access.Policy{}, false, nil
}

// fieldViewOf returns the field view of c for p after d (a read or write
// decision on c): the role's field rules and the application's. published
// says the call reads what the site shows: published copies, or a
// collection without drafts outside its history.
func (s *Store) fieldViewOf(ctx context.Context, policy access.Policy, ok bool, p access.Principal, d access.Decision, c *schema.Collection, published bool) *fieldView {
	var rules access.FieldRules
	var role string
	if ok {
		rules, role = policy.FieldsFor(p, c.Name, p.Kind == access.Guest || d.ViaPublic, published)
	}
	return newFieldView(c, HidesPrivate(p, d), rules, role, s.appFields(ctx, policy, ok, p, c, published))
}

// HiddenFields returns those of fields, top-level fields of collection,
// that p may not see, filter or sort by when it lists what the site shows
// (List without Draft): those its role's or the application's field rules
// hide, and private ones when p is shown none. It returns a *DeniedError
// when p may not read the collection. Code that lists records as a role
// later, such as a calendar feed, checks with it that the fields it
// filters and sorts on stay readable.
func (s *Store) HiddenFields(ctx context.Context, p access.Principal, collection string, fields ...string) ([]string, error) {
	c, fv, err := s.allowWith(ctx, s.decisions(p, false), collection)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range fields {
		if f := c.Field(name); f != nil && !fv.usable(f) {
			out = append(out, name)
		}
	}
	return out, nil
}

// viewOfDecision computes the field view of c for p after decision d,
// reading the roles.
func (s *Store) viewOfDecision(ctx context.Context, p access.Principal, d access.Decision, c *schema.Collection, published bool) (*fieldView, error) {
	policy, ok, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	return s.fieldViewOf(ctx, policy, ok, p, d, c, published), nil
}

// writeView is the field view of a write by p to c: the role's rules,
// with nothing published to soften them. Private fields are not locked:
// a principal that may write may write them (ADR 0039 keeps agents' writes
// to private fields to their scopes).
func (s *Store) writeFields(ctx context.Context, p access.Principal, c *schema.Collection) (*fieldView, error) {
	if p.Kind == access.System {
		return nil, nil
	}
	policy, ok, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	var rules access.FieldRules
	var role string
	if ok {
		rules, role = policy.FieldsFor(p, c.Name, false, false)
	}
	fv := newFieldView(c, false, rules, role, s.appFields(ctx, policy, ok, p, c, false))
	if fv == nil {
		return nil, nil
	}
	var published access.FieldRules
	if ok {
		published, _ = policy.FieldsFor(p, c.Name, false, true)
	}
	published = access.MergeFields(published, s.appFields(ctx, policy, ok, p, c, true))
	for path, state := range fv.rules {
		if state == access.FieldHidden && published.State(path) != access.FieldHidden {
			if fv.shown == nil {
				fv.shown = map[string]bool{}
			}
			fv.shown[path] = true
		}
	}
	return fv, nil
}

// secret reports whether path is hidden from the writer and not shown by
// published reads either: any value for it is refused.
func (v *fieldView) secret(path string) bool {
	if v.state(path) != access.FieldHidden {
		return false
	}
	for p := path; ; {
		if v.shown[p] {
			return false
		}
		i := strings.LastIndexByte(p, '.')
		if i < 0 {
			return true
		}
		p = p[:i]
	}
}

// --- Reasons ---------------------------------------------------------------------

// fieldAt returns the field a rule path names in c: a top-level field, a
// group's sub-field ("sections.caption") or a block type's sub-field
// ("body.quote.source"); nil when there is none.
func fieldAt(c *schema.Collection, path string) *schema.Field {
	parts := strings.Split(path, ".")
	f := c.Field(parts[0])
	switch {
	case f == nil:
		return nil
	case len(parts) == 1:
		return f
	case f.Kind == schema.KindGroup && len(parts) == 2:
		for _, sf := range f.Fields {
			if sf.Name == parts[1] {
				return sf
			}
		}
	case f.Kind == schema.KindBlocks && len(parts) == 3:
		for _, b := range f.Blocks {
			if b.Name == parts[1] {
				return b.Field(parts[2])
			}
		}
	}
	return nil
}

// fieldLabel names the field at path for a reason.
func fieldLabel(c *schema.Collection, path string) i18n.Label {
	if f := fieldAt(c, path); f != nil {
		return c.FieldLabel(f)
	}
	return i18n.Label{Text: path}
}

// reason is why the role, or the site's own rules, may not change path.
func (v *fieldView) reason(path string) i18n.Message {
	if v.byApp(path) {
		if v.state(path) == access.FieldReadOnly {
			return i18n.M("server.fields.readOnlyApp", "field", fieldLabel(v.c, path))
		}
		return i18n.M("server.fields.hiddenApp", "field", fieldLabel(v.c, path))
	}
	if v.state(path) == access.FieldReadOnly {
		return i18n.M("server.fields.readOnly", "role", v.role, "field", fieldLabel(v.c, path))
	}
	return i18n.M("server.fields.hidden", "role", v.role, "field", fieldLabel(v.c, path))
}

// --- Writes ----------------------------------------------------------------------

// A write may not change a field its writer's role makes read-only or
// hidden (ADR 0043): a read-only value that differs from the stored one is
// refused with the reason, the stored value sent back is accepted, and any
// value for a hidden field is refused, null included. Hidden sub-fields of
// items are kept by _key: an item sent without them keeps its stored
// values. On create, both take their defaults.

// deniedField is the refusal of a write to path.
func (v *fieldView) deniedField(path string) error {
	return &DeniedError{Decision: access.Deny(v.reason(path))}
}

// deniedClear is the refusal of a write whose editor rules would clear
// path, which the role may not change.
func (v *fieldView) deniedClear(path string) error {
	if v.byApp(path) {
		return &DeniedError{Decision: access.Deny(i18n.M("server.fields.clearedApp", "field", fieldLabel(v.c, path)))}
	}
	return &DeniedError{Decision: access.Deny(i18n.M("server.fields.cleared", "role", v.role, "field", fieldLabel(v.c, path)))}
}

// asItems returns a list field's value as its items.
func asItems(value any) []map[string]any {
	switch v := value.(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// byKey indexes items by _key.
func byKey(items []map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(items))
	for _, item := range items {
		if key, ok := item[schema.KeyField].(string); ok && key != "" {
			out[key] = item
		}
	}
	return out
}

// admitInput checks a write's input against the writer's view before it is
// validated: a value for a hidden field, or for a hidden sub-field inside
// an item, is refused, and the items of a list with hidden sub-fields get
// those sub-fields' stored values back by _key, so validation and the
// write see them. stored returns field f's stored value in a locale
// (empty for the write's own); it is nil for a create.
func (s *Store) admitInput(v *fieldView, input map[string]any, locale string, stored func(f *schema.Field, code string) any) (map[string]any, error) {
	if v == nil || len(v.rules) == 0 {
		return input, nil
	}
	var out map[string]any
	for _, f := range v.c.Fields {
		raw, given := input[f.Name]
		if !given {
			continue
		}
		if v.secret(f.Name) {
			return nil, v.deniedField(f.Name)
		}
		if !v.subRules(f) {
			continue
		}
		admit := func(value any, code string) (any, error) {
			var cur map[string]map[string]any
			if stored != nil {
				cur = byKey(asItems(stored(f, code)))
			}
			return v.admitItems(f, value, cur)
		}
		var next any
		var err error
		if perLocale, ok := raw.(map[string]any); ok && f.Localized && locale == schema.AllLocales {
			m := make(map[string]any, len(perLocale))
			for code, value := range perLocale {
				if m[code], err = admit(value, code); err != nil {
					return nil, err
				}
			}
			next = m
		} else if next, err = admit(raw, locale); err != nil {
			return nil, err
		}
		if out == nil {
			out = maps.Clone(input)
		}
		out[f.Name] = next
	}
	if out == nil {
		return input, nil
	}
	return out, nil
}

// admitItems is admitInput for the items of list field f, whose stored
// items by _key are cur.
func (v *fieldView) admitItems(f *schema.Field, value any, cur map[string]map[string]any) (any, error) {
	raw, ok := value.([]any)
	if !ok {
		if items, isItems := value.([]map[string]any); isItems {
			raw = make([]any, len(items))
			for i, item := range items {
				raw[i] = item
			}
		} else {
			return value, nil // Not a list: validation says so.
		}
	}
	out := make([]any, len(raw))
	for i, r := range raw {
		item, ok := r.(map[string]any)
		if !ok {
			out[i] = r
			continue
		}
		fields, ok := f.ItemFieldsOf(item)
		if !ok {
			out[i] = r
			continue
		}
		key, _ := item[schema.KeyField].(string)
		prev := cur[key]
		next, cloned := item, false
		for _, sf := range fields {
			path := itemPath(f, item, sf)
			if v.state(path) != access.FieldHidden {
				continue
			}
			if _, has := item[sf.Name]; has {
				if v.secret(path) {
					return nil, v.deniedField(path)
				}
				continue // Shown on the site: compared once validated.
			}
			if prev == nil {
				continue
			}
			if old, has := prev[sf.Name]; has {
				if !cloned {
					next, cloned = maps.Clone(item), true
				}
				next[sf.Name] = old
			}
		}
		out[i] = next
	}
	return out, nil
}

// storedIn returns a stored field's value in a locale, for admitInput:
// the record's own for a shared field or the default locale (code empty),
// else the locale's row.
func (s *Store) storedIn(current Record, side map[string]Record) func(f *schema.Field, code string) any {
	return func(f *schema.Field, code string) any {
		if !f.Localized || code == "" || code == s.reg.DefaultLocale() || code == schema.AllLocales {
			return current[f.Name]
		}
		return side[code][f.Name]
	}
}

// checkLocked refuses validated values that change what the view locks.
// stored is the record (or one locale's row) before the write, nil when it
// had none; create says the record is new, so a locked field must keep its
// default. input is what the write was given, to tell a change the input
// asks for from one an editor rule makes (clearing a hidden field).
func (v *fieldView) checkLocked(input map[string]any, values schema.Values, stored Record, create bool) error {
	if v == nil || len(v.rules) == 0 {
		return nil
	}
	for _, f := range v.c.Fields {
		value, ok := values[f.Name]
		if !ok {
			continue
		}
		_, given := input[f.Name]
		if v.state(f.Name) != "" {
			// On create, what the input did not give is Pannier's own: a
			// default, or a slug made from its source.
			if create && (!given || emptyValue(value) || defaultOf(f, value)) {
				continue
			}
			if !create && sameValue(stored[f.Name], value) {
				continue
			}
			if !create && emptyValue(value) && emptyValue(stored[f.Name]) {
				continue
			}
			if !given {
				return v.deniedClear(f.Name)
			}
			return v.deniedField(f.Name)
		}
		if !v.subRules(f) {
			continue
		}
		cur := byKey(asItems(stored[f.Name]))
		for _, item := range asItems(value) {
			fields, ok := f.ItemFieldsOf(item)
			if !ok {
				continue
			}
			key, _ := item[schema.KeyField].(string)
			prev := cur[key]
			for _, sf := range fields {
				path := itemPath(f, item, sf)
				if v.state(path) == "" {
					continue
				}
				now := item[sf.Name]
				if prev == nil {
					if emptyValue(now) || defaultOf(sf, now) {
						continue
					}
				} else if sameJSON(prev[sf.Name], now) || (emptyValue(prev[sf.Name]) && emptyValue(now)) {
					continue
				}
				if !given {
					return v.deniedClear(path)
				}
				return v.deniedField(path)
			}
		}
	}
	return nil
}

// emptyValue reports whether a value holds nothing: nil, empty text, an
// empty list, false.
func emptyValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case bool:
		return !v
	case []string:
		return len(v) == 0
	case []any:
		return len(v) == 0
	case []map[string]any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// defaultOf reports whether value is f's default.
func defaultOf(f *schema.Field, value any) bool {
	if f.Default == nil {
		return false
	}
	d, err := f.Normalize(f.Default)
	return err == nil && sameJSON(d, value)
}

// lockedPaths lists the paths of c the view locks, in form order: a
// top-level field, or a sub-field of a group or block type.
func (v *fieldView) lockedPaths() []string {
	if v == nil {
		return nil
	}
	var out []string
	for _, f := range v.c.Fields {
		if v.state(f.Name) != "" {
			out = append(out, f.Name)
			continue
		}
		if !v.subRules(f) {
			continue
		}
		if f.Kind == schema.KindGroup {
			for _, sf := range f.Fields {
				if v.state(f.Name+"."+sf.Name) != "" {
					out = append(out, f.Name+"."+sf.Name)
				}
			}
			continue
		}
		for _, b := range f.Blocks {
			for _, sf := range b.Fields {
				if path := f.Name + "." + b.Name + "." + sf.Name; v.state(path) != "" {
					out = append(out, path)
				}
			}
		}
	}
	return out
}

// keepLocked changes the input that restores a version (or copies a
// record) so that what the view locks keeps its current value: a locked
// field is left out (an update keeps it; a create gives its default), a
// hidden sub-field is left out of each item (admitInput puts the stored
// value back by _key), and a read-only sub-field takes the current item's
// value, or none in an item that is not there now. It returns the paths
// whose value the input would have changed, in form order. current is nil
// for a record that does not exist now.
func (s *Store) keepLocked(v *fieldView, values map[string]any, current Record, side map[string]Record) []string {
	if v == nil || len(v.rules) == 0 {
		return nil
	}
	var now map[string]any
	if current != nil {
		now, _ = s.localizedInput(v.c, current, side, true)
	}
	var kept []string
	for _, path := range v.lockedPaths() {
		head, _, sub := strings.Cut(path, ".")
		f := v.c.Field(head)
		value, ok := values[head]
		if !ok {
			continue
		}
		if !sub {
			if !sameJSON(value, now[head]) && (!emptyValue(value) || !emptyValue(now[head])) {
				kept = append(kept, path)
			}
			delete(values, head)
			continue
		}
		changed := false
		keep := func(items any, cur any) {
			before := byKey(asItems(cur))
			for _, item := range asItems(items) {
				fields, ok := f.ItemFieldsOf(item)
				if !ok {
					continue
				}
				for _, sf := range fields {
					if itemPath(f, item, sf) != path {
						continue
					}
					key, _ := item[schema.KeyField].(string)
					prev, had := before[key]
					was, has := item[sf.Name]
					if has && !emptyValue(was) && (!had || !sameJSON(was, prev[sf.Name])) {
						changed = true
					}
					if v.state(path) == access.FieldReadOnly && had {
						item[sf.Name] = prev[sf.Name]
					} else {
						delete(item, sf.Name)
					}
				}
			}
		}
		if byLocale, ok := value.(map[string]any); ok && f.Localized {
			curLocales, _ := now[head].(map[string]any)
			for code, items := range byLocale {
				keep(items, curLocales[code])
			}
		} else {
			keep(value, now[head])
		}
		if changed {
			kept = append(kept, path)
		}
	}
	return kept
}

// FieldRulesFor returns the field rules (ADR 0043) that apply when p
// writes, or reads the working copies of, collection: read-only and
// hidden paths, and the label of the role they come from, for reasons.
// The admin's editor uses them to lock inputs and leave fields out. Nil
// rules restrict nothing.
func (s *Store) FieldRulesFor(ctx context.Context, p access.Principal, collection string) (access.FieldRules, string, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, "", ErrUnknownCollection
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil || fv == nil {
		return nil, "", err
	}
	out := access.FieldRules{}
	for _, path := range fv.lockedPaths() {
		out[path] = fv.state(path)
	}
	return out, fv.role, nil
}

// --- Checking a role ---------------------------------------------------------------

// NeverHidden reports whether field f of c may be read-only but never
// hidden (ADR 0043): the title, a slug's source and a tree's parent, which
// name, link and place a record.
func NeverHidden(c *schema.Collection, f *schema.Field) bool {
	if f.Name == c.TitleField || (c.Tree && f.Name == schema.ParentField) {
		return true
	}
	return slices.ContainsFunc(c.Fields, func(other *schema.Field) bool {
		return other.Kind == schema.KindSlug && other.Source == f.Name
	})
}

// RequiredWithoutDefault reports whether a write must give f a value: it
// is required, has no default and is not a slug filled from its source.
func RequiredWithoutDefault(f *schema.Field) bool {
	return f.Required && f.Default == nil && (f.Kind != schema.KindSlug || f.Source == "")
}

// CheckRoleFields checks a role's field rules against the collections
// (ADR 0043), as saving the role does: every rule must name a collection
// and one of its fields (a group's or block type's sub-field included);
// the title, a slug's source and a tree's parent may be read-only but not
// hidden; the Public role holds hidden rules only; and a role that may
// create records, or add items, may not lock a required field without a
// default. Problems are keyed "fields". It also refuses own grants
// ("update:own") on a single collection, whose one record belongs to
// nobody in particular; those are keyed "permissions".
func (s *Store) CheckRoleFields(def access.RoleDef) i18n.Problems {
	var errs i18n.Problems
	if def.Super {
		return nil
	}
	for _, subject := range slices.Sorted(maps.Keys(def.Permissions)) {
		c := s.reg.Collection(subject)
		if c == nil || !c.Single {
			continue
		}
		if slices.ContainsFunc(def.Permissions[subject], func(a access.Action) bool { _, own := access.Owned(a); return own }) {
			errs.Add("permissions", i18n.M("server.roles.ownSingle", "collection", c.PluralLabel()))
		}
	}
	role := def.Label
	if role == "" {
		role = string(def.Name)
	}
	for _, subject := range slices.Sorted(maps.Keys(def.Fields)) {
		c := s.reg.Collection(subject)
		if c == nil {
			errs.Add("fields", i18n.M("server.roles.fieldsCollection", "subject", subject))
			continue
		}
		rules := def.Fields[subject]
		for _, path := range slices.Sorted(maps.Keys(rules)) {
			state := rules[path]
			f := fieldAt(c, path)
			if f == nil {
				errs.Add("fields", i18n.M("server.roles.fieldUnknown", "collection", c.PluralLabel(), "path", path))
				continue
			}
			if state != access.FieldReadOnly && state != access.FieldHidden {
				errs.Add("fields", i18n.M("server.roles.fieldState", "field", c.FieldLabel(f), "state", string(state)))
				continue
			}
			top := !strings.Contains(path, ".")
			if def.Name == access.Public && state != access.FieldHidden {
				errs.Add("fields", i18n.M("server.roles.fieldPublicReadOnly", "field", c.FieldLabel(f)))
				continue
			}
			if top && state == access.FieldHidden && NeverHidden(c, f) {
				errs.Add("fields", i18n.M("server.roles.fieldNeverHidden", "field", c.FieldLabel(f), "collection", c.PluralLabel()))
				continue
			}
			if !RequiredWithoutDefault(f) {
				continue
			}
			writes := def.Allows(access.Create, subject) || (!top && def.Reaches(access.Update, subject) >= access.ReachOwn)
			if writes && def.Name != access.Public {
				errs.Add("fields", i18n.M("server.roles.fieldRequired", "role", role, "collection", c.PluralLabel().InSentence(), "field", c.FieldLabel(f)))
			}
		}
	}
	return errs
}

// hidesAnchor reports whether a comment's anchor (store.Thread.Path) is a
// field the view hides: a top-level field, or a sub-field of an item
// ("sections.<key>.heading"), hidden in any block type that has it.
func (v *fieldView) hidesAnchor(path string) bool {
	if v == nil || path == "" {
		return false
	}
	parts := strings.Split(path, ".")
	f := v.c.Field(parts[0])
	if f == nil {
		return false
	}
	if v.hides(f) {
		return true
	}
	return len(parts) == 3 && f.IsList() && v.hidesSub(f, parts[2], true)
}
