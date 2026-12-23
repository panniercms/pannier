package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/validation"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// Filters narrow a list of records (ADR 0023). The HTTP layer parses
// filter[<path>][<op>]=<value> into Filter values; everything else happens
// here. A path is resolved against the registry, so a column name never
// comes from the request, and every value is converted to the field's own
// type and bound as a parameter.

// Filter is one condition on a list of records. Conditions are joined with
// AND.
type Filter struct {
	// Path names a field ("status"), the system fields id, _created_at or
	// _updated_at, _first_published_at in a collection with drafts, _path
	// in a tree collection (eq, starts, null; ADR 0040), or a
	// field of what a relation, many-to-many or media field
	// points to ("author.name", "tags.name", "cover.mime_type"). Through a
	// many-to-many field, a condition matches when any linked record
	// matches. A multi-select takes eq and ne ("holds this option" and
	// "does not"), any, all, none and null.
	Path string
	// Op is one of FilterOperators. Empty means "eq".
	Op string
	// Values are the operands as text. in, nin, any, all and none take one
	// or more; null takes "true" or "false"; the others take exactly one.
	Values []string
}

// Param returns the query parameter the filter is written as, such as
// "filter[tags.name]" or "filter[published_at][gte]". Errors are keyed by it.
func (f Filter) Param() string {
	if f.Op == "" {
		return "filter[" + f.Path + "]"
	}
	return "filter[" + f.Path + "][" + f.Op + "]"
}

// The limits on one request (ADR 0023).
const (
	// MaxFilters is the most conditions a list request may have.
	MaxFilters = 20
	// MaxFilterValues is the most values one operator may take.
	MaxFilterValues = 100
	// MaxExpand is the most paths a request may expand.
	MaxExpand = 10
	// MaxExpandDepth is the most hops an expanded path may follow.
	MaxExpandDepth = 3
)

// FilterOperators lists every filter operator. The list is public API: an
// operator may be added in a minor release, never removed or changed.
var FilterOperators = []string{
	"eq", "ne", "in", "nin", "lt", "lte", "gt", "gte", "contains", "starts", "null", "any", "all", "none",
}

// multiValued are the operators that take one or more values.
var multiValued = []string{"in", "nin", "any", "all", "none"}

// rangeSQL maps the range operators to SQL. The SQL never comes from the
// request.
var rangeSQL = map[string]string{"lt": "<", "lte": "<=", "gt": ">", "gte": ">="}

// filterKind is what a filter path ends at: a field kind, or one of the
// system fields that may be filtered.
type filterKind string

const (
	kindID        filterKind = "id"
	kindTimestamp filterKind = "timestamp"
	// kindFirstPublished is _first_published_at, a timestamp that is empty
	// for a record never published.
	kindFirstPublished filterKind = "first published"
	// kindOwner is _owner (ADR 0043): a user, or empty. "me" stands for the
	// caller's user.
	kindOwner filterKind = "owner"
)

// operatorsFor returns the operators a kind allows, in FilterOperators
// order.
func operatorsFor(kind filterKind) []string {
	switch kind {
	case kindID:
		return []string{"eq", "ne", "in", "nin"}
	case kindTimestamp:
		return []string{"eq", "ne", "lt", "lte", "gt", "gte"}
	case kindFirstPublished:
		return []string{"eq", "ne", "lt", "lte", "gt", "gte", "null"}
	case kindOwner:
		return []string{"eq", "ne", "in", "nin", "null"}
	}
	if schema.Kind(kind) == schema.KindRichText {
		return nil // Rules may test it with null; filters cannot.
	}
	// One table for filters and rules (ADR 0041).
	return schema.Operators(schema.Kind(kind))
}

// decisions memoises permission decisions for one principal within one
// store call. The default authorizer reads the roles from the database for
// each decision, and expanding and filtering through other collections asks
// again for each one.
//
// It also knows whether the call reads drafts: then every collection with
// drafts that the call reaches is read from its working copies, which needs
// the preview action; otherwise from its published copies.
type decisions struct {
	s     *Store
	p     access.Principal
	draft bool
	// release is the release a read of published copies sees laid over
	// them (releases_preview.go), or "". It reads like drafts: it needs
	// the preview action.
	release string
	memo    map[[2]string]access.Decision
	// fields memoises the field view of each collection the call reads,
	// and roles the roles it was made from (fields.go).
	fields map[string]*fieldView
	// history says the call reads versions: field rules apply as the role
	// says, never softened for what the site shows.
	history bool
	roles   *access.Policy
	rolesOK bool
	// rules memoises the record rule of each collection the call reads
	// (owner.go): nil reaches every record.
	rules   map[string]*recordRule
	reached map[[2]string]reached
	// view is the locale the call reads localized fields in, nil for the
	// default; it applies to every localized collection the call reaches.
	view *localeView
}

func (s *Store) decisions(p access.Principal, draft bool) *decisions {
	return &decisions{s: s, p: p, draft: draft, memo: map[[2]string]access.Decision{}, fields: map[string]*fieldView{},
		rules: map[string]*recordRule{}, reached: map[[2]string]reached{}}
}

// source returns the table this call reads c's records from, narrowed to
// the records it reaches (allowRead decides which, before).
func (d *decisions) source(c *schema.Collection) source {
	return throughRelease(readSource(c, d.draft), d.release).in(d.view).reaching(d.rules[c.Name])
}

// reached is a memoised Store.reach.
type reached struct {
	decision access.Decision
	rule     *recordRule
}

// reach is Store.reach, memoised for the call.
func (d *decisions) reach(ctx context.Context, action access.Action, subject string) (access.Decision, *recordRule, error) {
	key := [2]string{string(action), subject}
	if r, ok := d.reached[key]; ok {
		return r.decision, r.rule, nil
	}
	decision, rule, err := d.s.reach(ctx, d.p, action, subject)
	if err != nil {
		return decision, nil, err
	}
	d.reached[key] = reached{decision, rule}
	return decision, rule, nil
}

func (d *decisions) decide(ctx context.Context, action access.Action, subject string) access.Decision {
	key := [2]string{string(action), subject}
	if decision, ok := d.memo[key]; ok {
		return decision
	}
	decision := d.s.decide(ctx, d.p, action, subject)
	d.memo[key] = decision
	return decision
}

// allowRead returns an error unless the principal may read subject. It
// also returns the field view of subject for the principal (fields.go):
// the private fields and the fields its role hides, which it then cannot
// see, filter, sort by or choose, as if they did not exist.
func (d *decisions) allowRead(ctx context.Context, subject string) (*fieldView, error) {
	action := access.Read
	c := d.s.reg.Collection(subject)
	if c != nil && (d.draft || (d.release != "" && c.Drafts)) {
		action = historyAction(c)
	}
	decision, rule, err := d.reach(ctx, action, subject)
	if err != nil {
		return nil, err
	}
	if !decision.Allowed {
		return nil, &DeniedError{Decision: decision}
	}
	d.rules[subject] = rule
	if c == nil {
		return newFieldView(&schema.Collection{Name: subject}, HidesPrivate(d.p, decision), nil, "", nil), nil
	}
	if fv, ok := d.fields[subject]; ok {
		return fv, nil
	}
	if d.roles == nil {
		policy, ok, err := d.s.policy(ctx)
		if err != nil {
			return nil, err
		}
		d.roles, d.rolesOK = &policy, ok
	}
	// A read through a release shows pinned versions that are not
	// published yet, so the softening of field rules for what the site
	// already shows does not apply to it.
	published := !d.history && (!d.draft || !c.Drafts) && (d.release == "" || !c.Drafts)
	fv := d.s.fieldViewOf(ctx, *d.roles, d.rolesOK, d.p, decision, c, published)
	d.fields[subject] = fv
	return fv, nil
}

// visible returns c's field with this name, or nil when there is none or
// the field view hides it: a hidden field is treated exactly like one that
// does not exist, so it cannot be probed.
func visible(c *schema.Collection, name string, fv *fieldView) *schema.Field {
	if f := c.Field(name); fv.usable(f) {
		return f
	}
	return nil
}

// mediaCollection describes the media library's filterable columns, so a
// path through a media field ("cover.mime_type") is resolved like a path
// through a relation. It is never registered or migrated.
var mediaCollection = &schema.Collection{
	Name: MediaTable, Label: "the media library", Singular: "Media item",
	Fields: []*schema.Field{
		schema.Text("filename"), schema.Text("mime_type"), schema.Text("alt", schema.Max(500)),
		schema.Integer("size"), schema.Integer("width"), schema.Integer("height"),
	},
}

// filterTable is the table a condition applies to, with what the caller may
// see of it.
type filterTable struct {
	src source
	fv  *fieldView
	// visible returns, for a relation or many-to-many field, the table its
	// values must be in to count, or "" when every value counts. In a read
	// of published copies, a relation to a record that is not published is
	// empty (see Store.visibleTargets), and filters agree.
	visible func(f *schema.Field) string
	// me is what "me" means in a filter on _owner: the caller's owner
	// reference, or "" for a caller who owns nothing.
	me string
}

// filterTable returns src as this call filters it.
func (d *decisions) filterTable(src source, fv *fieldView) filterTable {
	t := filterTable{src: src, fv: fv, me: access.Owns(d.p)}
	if !d.draft {
		t.visible = func(f *schema.Field) string { return d.s.visibleTargets(src, f) }
	}
	return t
}

// applyFilters adds the filters to q, a query on src's table. Problems are
// added to errs; a filter through a collection the principal may not read
// is an error. fv says whether src's private fields are hidden.
func (s *Store) applyFilters(ctx context.Context, dec *decisions, src source, fv *fieldView, q *db.Query, filters []Filter, errs *validation.Errors) (*db.Query, error) {
	if len(filters) > MaxFilters {
		errs.Add("filter", fmt.Sprintf("A request may have at most %d filters, not %d.", MaxFilters, len(filters)))
		return q, nil
	}
	for _, f := range filters {
		next, problem, err := s.filter(ctx, dec, src, fv, q, f)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			errs.Add(f.Param(), problem)
			continue
		}
		q = next
	}
	return q, nil
}

// filter adds one filter to q. It returns a message for a filter that
// cannot be applied.
func (s *Store) filter(ctx context.Context, dec *decisions, src source, fv *fieldView, q *db.Query, f Filter) (*db.Query, string, error) {
	c := src.c
	op := cmpOr(f.Op, "eq")
	if !slices.Contains(FilterOperators, op) {
		return nil, fmt.Sprintf("There is no filter operator called %q. Use one of: %s.", op, strings.Join(FilterOperators, ", ")), nil
	}
	if len(f.Values) > MaxFilterValues {
		return nil, fmt.Sprintf("A filter may take at most %d values, not %d.", MaxFilterValues, len(f.Values)), nil
	}
	if f.Path == schema.PathKey && c.Tree {
		next, problem := s.pathFilter(src, q, op, f.Values)
		return next, problem, nil
	}
	if f.Path == LocalesKey && c.IsLocalized() {
		next, problem := s.localesFilter(src, q, op, f.Values)
		return next, problem, nil
	}
	head, rest, through := strings.Cut(f.Path, ".")
	if lf := visible(c, head, fv); !through && lf != nil && lf.Kind == schema.KindLink && op == "eq" {
		return s.linkFilter(ctx, dec, src, q, lf, f.Values)
	}
	if !through {
		next, problem := condition(dec.filterTable(src, fv), q, head, op, f.Values)
		return next, problem, nil
	}
	if strings.Contains(rest, ".") {
		return nil, "A filter may go through one relation or media field, such as author.name.", nil
	}
	field := visible(c, head, fv)
	if field == nil {
		return nil, noField(c, head), nil
	}
	switch field.Kind {
	case schema.KindRelation, schema.KindRelations:
		target := s.reg.Collection(field.Target)
		targetView, err := dec.allowRead(ctx, target.Name)
		if err != nil {
			return nil, "", err
		}
		// The target's published table, in a read of published copies:
		// a record that is not published matches nothing.
		tsrc := dec.source(target)
		sub, problem := condition(dec.filterTable(tsrc, targetView), tsrc.from().Select("id"), rest, op, f.Values)
		if problem != "" {
			return nil, problem, nil
		}
		if field.Kind == schema.KindRelation {
			return q.WhereIn(field.Name, sub), "", nil
		}
		return whereLinked(src, q, field, false, func(l *db.Query) *db.Query { return l.WhereIn("target_id", sub) }), "", nil
	case schema.KindMedia:
		// An expanded or filtered media item needs only that the record
		// holding it is readable (ADR 0023): media URLs are public anyway.
		media := filterTable{src: source{c: mediaCollection, table: MediaTable}}
		sub, problem := condition(media, db.Table(MediaTable).Select("id"), rest, op, f.Values)
		if problem != "" {
			return nil, problem, nil
		}
		return q.WhereIn(field.Name, sub), "", nil
	}
	if field.IsList() {
		return nil, fmt.Sprintf("Records cannot be filtered by what is inside the items of %s; only filter[%s][null] works on a list.", head, head), nil
	}
	return nil, fmt.Sprintf("%s is a %s field. A filter can only go through a relation, many-to-many or media field.", head, field.Kind), nil
}

// condition adds a condition on one field of t to q, a query on t's table.
// When t hides private fields, they are treated as unknown.
func condition(t filterTable, q *db.Query, name, op string, raw []string) (*db.Query, string) {
	c, fv := t.src.c, t.fv
	var (
		kind  filterKind
		field *schema.Field
	)
	switch name {
	case "id":
		kind = kindID
	case schema.CreatedAtKey, schema.UpdatedAtKey:
		kind = kindTimestamp
	case FirstPublishedAtKey:
		if !c.Drafts {
			return nil, fmt.Sprintf("%s have no drafts, so they cannot be filtered by when they were first published.", c.Label)
		}
		kind = kindFirstPublished
	case schema.OwnerKey:
		if !systemUsable(name, fv) {
			// Hidden like the other author keys: as if it did not exist.
			return nil, noField(c, name)
		}
		kind = kindOwner
	default:
		if field = visible(c, name, fv); field == nil {
			if slices.Contains(schema.SystemFields, name) && systemUsable(name, fv) {
				return nil, fmt.Sprintf("Records cannot be filtered by %s.", name)
			}
			return nil, noField(c, name)
		}
		if field.Kind == schema.KindRichText {
			return nil, fmt.Sprintf("Records cannot be filtered by %s.", name)
		}
		kind = filterKind(field.Kind)
	}

	allowed := operatorsFor(kind)
	if !slices.Contains(allowed, op) {
		what := "a " + string(kind) + " field"
		if field == nil {
			what = "a system field"
		}
		return nil, fmt.Sprintf("The %s operator cannot be used on %s, %s. Use one of: %s.", op, name, what, strings.Join(allowed, ", "))
	}
	if column, ok := schema.SystemColumn(name); ok {
		// A system field's key is not its column's name.
		name = column
	}

	// In a read of published copies, a relation to a record that is not
	// published counts as empty: visible selects the IDs that count.
	var visible func() *db.Query
	if field != nil && t.visible != nil && (field.Kind == schema.KindRelation || field.Kind == schema.KindRelations) {
		if table := t.visible(field); table != "" {
			visible = func() *db.Query { return db.Table(table).Select("id") }
		}
	}
	// linked adds "the record links to a visible target that narrow
	// keeps" (or, with not, "does not") on a many-to-many field.
	linked := func(q *db.Query, not bool, narrow func(*db.Query) *db.Query) *db.Query {
		return whereLinked(t.src, q, field, not, func(l *db.Query) *db.Query {
			if visible != nil {
				l = l.WhereIn("target_id", visible())
			}
			if narrow != nil {
				l = narrow(l)
			}
			return l
		})
	}
	// orHidden adds "or the relation is to a record this read cannot see"
	// to a condition on a relation column.
	orHidden := func(w *db.Query) *db.Query {
		if visible == nil {
			return w
		}
		return w.OrWhereGroup(func(w *db.Query) *db.Query { return w.WhereNotIn(name, visible()) })
	}
	onlyVisible := func(q *db.Query) *db.Query {
		if visible == nil {
			return q
		}
		return q.WhereIn(name, visible())
	}

	switch {
	case op == "null":
		if len(raw) != 1 || (raw[0] != "true" && raw[0] != "false") {
			return nil, "The null operator takes true (empty) or false (set)."
		}
		empty := raw[0] == "true"
		if field != nil && !field.HasColumn() {
			return linked(q, empty, nil), ""
		}
		if empty {
			return q.WhereGroup(func(w *db.Query) *db.Query { return orHidden(w.WhereNull(name)) }), ""
		}
		return onlyVisible(q.WhereNotNull(name)), ""
	case slices.Contains(multiValued, op):
		if len(raw) == 0 {
			return nil, fmt.Sprintf("The %s operator needs at least one value; repeat the parameter for several.", op)
		}
	case len(raw) != 1:
		return nil, fmt.Sprintf("The %s operator takes one value. Use in or any for several.", op)
	}

	values := make([]any, 0, len(raw))
	for _, r := range raw {
		if kind == kindOwner {
			v, problem := ownerFilterValue(r, t.me)
			if problem != "" {
				return nil, problem
			}
			values = append(values, v)
			continue
		}
		v, problem := filterValue(field, kind, op, r)
		if problem != "" {
			return nil, problem
		}
		values = append(values, v)
	}

	if field != nil && (field.Kind == schema.KindRelations || field.Kind == schema.KindMultiSelect) {
		// A multi-select's values are in its side table (ADR 0041), which
		// is indexed on (value, record_id).
		column := linkColumn(field)
		targets := func(l *db.Query) *db.Query { return l.WhereIn(column, values) }
		switch op {
		case "eq", "any":
			return linked(q, false, targets), ""
		case "ne", "none":
			return linked(q, true, targets), ""
		case "all":
			for _, v := range values {
				q = linked(q, false, func(l *db.Query) *db.Query { return l.WhereEq(column, v) })
			}
			return q, ""
		}
	}

	if field != nil && field.Localized && t.src.view.joins() && visible == nil && (op == "eq" || op == "in") {
		return whereLocalizedEq(t.src, q, field, values), ""
	}
	switch op {
	case "eq":
		return onlyVisible(q.WhereEq(name, values[0])), ""
	case "ne":
		// Unlike SQL's <>, ne keeps records where the field is empty.
		return q.WhereGroup(func(w *db.Query) *db.Query { return orHidden(w.WhereDistinctFrom(name, values[0])) }), ""
	case "in":
		return onlyVisible(q.WhereIn(name, values)), ""
	case "nin":
		if kind == kindID {
			return q.WhereNotIn(name, values), ""
		}
		// Like ne, nin keeps records where the field is empty.
		return q.WhereGroup(func(w *db.Query) *db.Query {
			return orHidden(w.WhereNull(name).OrWhereGroup(func(w *db.Query) *db.Query { return w.WhereNotIn(name, values) }))
		}), ""
	case "lt", "lte", "gt", "gte":
		if field != nil && field.Kind == schema.KindDecimal {
			return whereDecimalRange(q, name, rangeSQL[op], values[0]), ""
		}
		return q.Where(name, rangeSQL[op], values[0]), ""
	case "contains":
		return whereLike(q, "%"+escapeLike(raw[0])+"%", name), ""
	case "starts":
		return whereLike(q, escapeLike(raw[0])+"%", name), ""
	}
	return nil, fmt.Sprintf("The %s operator cannot be used on %s.", op, name)
}

// whereDecimalRange compares a decimal column with a bound. SQLite stores
// decimals as text (ADR 0019), which would compare in alphabetical order, so
// there the column and the bound are compared as numbers. A comparison as
// REAL is exact up to about 15 significant digits.
func whereDecimalRange(q *db.Query, column, op string, value any) *db.Query {
	return q.WhereGroupOn(func(conn *db.DB, w *db.Query) *db.Query {
		if d := conn.Dialect(); d == db.SQLite {
			if text, ok := value.(string); ok {
				if n, err := strconv.ParseFloat(text, 64); err == nil {
					return w.WhereRaw("cast("+d.Quote(column)+" as real) "+op+" ?", n)
				}
			}
		}
		return w.Where(column, op, value)
	})
}

// ownerFilterValue converts a value of a filter on _owner: "me" for the
// caller's user, a user's ID, or "user:<id>".
func ownerFilterValue(raw, me string) (any, string) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "me" {
		if me == "" {
			// Owns nothing, so matches nothing.
			return access.OwnerRef(""), ""
		}
		return me, ""
	}
	id := access.OwnerID(raw)
	if id == "" {
		id = raw
	}
	if !looksLikeUUID(id) {
		return nil, "The owner must be me, the ID of a user, or user: followed by the ID."
	}
	return access.OwnerRef(id), ""
}

// filterValue converts one value to what the column stores, with the same
// normalisation as a write.
func filterValue(f *schema.Field, kind filterKind, op, raw string) (any, string) {
	if strings.TrimSpace(raw) == "" {
		return nil, "This filter needs a value. Use [null]=true to find empty values."
	}
	switch kind {
	case kindID:
		if !looksLikeUUID(strings.TrimSpace(raw)) {
			return nil, "The id must be the ID of a record."
		}
		return strings.ToLower(strings.TrimSpace(raw)), ""
	case kindTimestamp, kindFirstPublished:
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
		if err != nil {
			return nil, "The value must be a date and time with a UTC offset, such as 2026-03-01T09:30:00Z."
		}
		return t.UTC(), ""
	}
	if op == "contains" || op == "starts" {
		if limit := f.MaxLen(); limit > 0 && len([]rune(raw)) > limit {
			return nil, fmt.Sprintf("The value must not be longer than %d characters.", limit)
		}
		return raw, ""
	}
	switch f.Kind {
	case schema.KindRelations:
		if !looksLikeUUID(strings.TrimSpace(raw)) {
			return nil, fmt.Sprintf("The %s filter takes IDs of records in %s.", strings.ToLower(f.Label), f.Target)
		}
		return strings.ToLower(strings.TrimSpace(raw)), ""
	case schema.KindMultiSelect:
		if v := strings.TrimSpace(raw); slices.Contains(f.Options, v) {
			return v, ""
		}
		return nil, fmt.Sprintf("The %s filter takes its options: %s.", strings.ToLower(f.Label), strings.Join(f.Options, ", "))
	case schema.KindRelation, schema.KindMedia:
		raw = strings.ToLower(raw)
	}
	v, err := f.Normalize(raw)
	if err != nil {
		return nil, err.Error()
	}
	if v == nil {
		return nil, "This filter needs a value. Use [null]=true to find empty values."
	}
	return v, ""
}

// whereLike adds a LIKE condition that ignores case in every script (see
// foldedLike) and matches when any of the columns matches.
func whereLike(q *db.Query, pattern string, columns ...string) *db.Query {
	return q.WhereGroupOn(func(conn *db.DB, w *db.Query) *db.Query {
		d := conn.Dialect()
		for i, column := range columns {
			if i == 0 {
				w = w.WhereRaw(foldedLike(d, d.Quote(column)), pattern)
			} else {
				w = w.OrWhereRaw(foldedLike(d, d.Quote(column)), pattern)
			}
		}
		return w
	})
}

func noField(c *schema.Collection, name string) string {
	return fmt.Sprintf("There is no field %s in %s.", name, strings.ToLower(c.Label))
}

// linkFilter adds filter[<link>][eq]=<collection>:<id> (or media:<id>):
// the records whose link points there, answered from the references
// index (ADR 0040). In a read of published copies, a link to a record that
// is not published matches nothing, as for relations.
func (s *Store) linkFilter(ctx context.Context, dec *decisions, src source, q *db.Query, f *schema.Field, raw []string) (*db.Query, string, error) {
	if len(raw) != 1 {
		return nil, "The eq operator takes one value. Use in or any for several.", nil
	}
	collection, id, ok := schema.ParseLinkRef(raw[0])
	if !ok {
		return nil, fmt.Sprintf("The %s filter takes what a link points at, such as pages:<id> or media:<id>.", strings.ToLower(f.Label)), nil
	}
	target := access.Media
	if collection != "" {
		if !f.AllowsLink(schema.LinkRecord) || !slices.Contains(f.Targets, collection) {
			return nil, fmt.Sprintf("%s does not link to records in %s.", f.Label, collection), nil
		}
		target = collection
	} else if !f.AllowsLink(schema.LinkMedia) {
		return nil, fmt.Sprintf("%s does not link to files.", f.Label), nil
	}
	refs := db.Table(ReferencesTable).Select("record_id").WhereEq("collection", src.c.Name).
		WhereEq("published", src.published).WhereEq("path", f.Name).WhereEq("target", target).WhereEq("target_id", id)
	if tc := s.reg.Collection(collection); tc != nil {
		if _, err := dec.allowRead(ctx, tc.Name); err != nil {
			return nil, "", err
		}
		if tc.Drafts && !dec.draft {
			refs = refs.WhereIn("target_id", db.Table(schema.PublishedTable(tc)).Select("id"))
		}
	}
	return q.WhereIn("id", refs), "", nil
}
