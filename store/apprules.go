package store

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/schema"
)

// Rules of an application (ADR 0043, section 3): an authorizer that
// implements access.FieldAuthorizer or access.RecordAuthorizer restricts
// fields and records on top of the roles. The roles' rules always apply
// (fields.go, owner.go); these only add to them, on every path the roles'
// rules take, since they enter through the same two places: the field
// view and the record rule.

// appRecords narrows d, a decision that allows action on c (on every
// record, or on own records when rule is the own rule), with the
// application's record rule. A refusal from the application refuses the
// action.
func (s *Store) appRecords(ctx context.Context, p access.Principal, action access.Action, c *schema.Collection, d access.Decision, rule *recordRule) (access.Decision, *recordRule, error) {
	if !d.Allowed || p.Kind == access.System {
		return d, rule, nil
	}
	ra, ok := s.auth.(access.RecordAuthorizer)
	if !ok {
		return d, rule, nil
	}
	app, ad := ra.DecideRecords(ctx, p, action, c.Name)
	if !ad.Allowed {
		return ad, nil, nil
	}
	if app == nil {
		return d, rule, nil
	}
	me := access.Owns(p)
	if me == "" {
		// "$me" for someone who owns nothing matches no record.
		me = access.OwnerRef(nobody)
	}
	next := &recordRule{me: me, app: bindMe(app, me), refusal: ad, c: c}
	if rule != nil {
		next.rule = rule.rule
	}
	if err := checkAppRule(c, next.app); err != nil {
		slog.ErrorContext(ctx, "pannier: the application's record rule cannot be used", "collection", c.Name, "action", string(action), "error", err)
		return d, nil, err
	}
	return d, next, nil
}

// nobody is a user ID no user has.
const nobody = "00000000-0000-0000-0000-000000000000"

// checkAppRule compiles rule against c without running it: every field it
// names must be one records can be filtered by, with one of its filter
// operators (ADR 0043: "checked on first use, a 500 with a clear log line
// rather than a silent full scan").
func checkAppRule(c *schema.Collection, rule *schema.Rule) error {
	_, err := compileApp(db.Table(c.Name), "id", working(c), rule, "", 0)
	return err
}

// appWhere adds the application's rule to q, a query on table. A rule that
// does not compile (checkAppRule refused it already) matches nothing.
func (r *recordRule) appWhere(q *db.Query, table string) *db.Query {
	if r == nil || r.app == nil {
		return q
	}
	src := source{c: r.c, table: table, published: table != r.c.Name}
	next, err := compileApp(q, table+".id", src, r.app, r.me, 0)
	if err != nil {
		return q.WhereRaw("1 = 0")
	}
	return next
}

// compileApp adds rule to q as "idColumn IN (the IDs of src's records that
// match)", one subquery per comparison, made by the filters' own condition,
// so a rule and the same filter[...] agree; and, or and not combine them.
func compileApp(q *db.Query, idColumn string, src source, rule *schema.Rule, me string, depth int) (*db.Query, error) {
	if depth > schema.MaxRuleDepth {
		return nil, fmt.Errorf("the rule nests deeper than %d", schema.MaxRuleDepth)
	}
	switch {
	case rule == nil:
		return q, nil
	case rule.Not != nil:
		sub, err := compileApp(db.Table(src.table).Select("id"), "id", src, rule.Not, me, depth+1)
		if err != nil {
			return nil, err
		}
		return q.WhereNotIn(idColumn, sub), nil
	case rule.And != nil:
		for _, sub := range rule.And {
			var err error
			if q, err = compileApp(q, idColumn, src, sub, me, depth+1); err != nil {
				return nil, err
			}
		}
		return q, nil
	case rule.Or != nil:
		var failed error
		q = q.WhereGroup(func(w *db.Query) *db.Query {
			for i, sub := range rule.Or {
				group := func(g *db.Query) *db.Query {
					next, err := compileApp(g, idColumn, src, sub, me, depth+1)
					if err != nil {
						failed = err
						return g
					}
					return next
				}
				if i == 0 {
					w = w.WhereGroup(group)
				} else {
					w = w.OrWhereGroup(group)
				}
			}
			return w
		})
		return q, failed
	}
	if rule.Field == "" || rule.Field[0] == '/' {
		return nil, fmt.Errorf("a comparison names no field of %s", src.c.Name)
	}
	raw, err := ruleRaw(rule.Op, rule.Value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rule.Field, err)
	}
	t := filterTable{src: source{c: src.c, table: src.table, published: src.published}, me: me}
	sub, problem := condition(t, db.Table(src.table).Select("id"), rule.Field, rule.Op, raw)
	if problem != "" {
		return nil, fmt.Errorf("%s %s: %s", rule.Field, rule.Op, problem)
	}
	return q.WhereIn(idColumn, sub), nil
}

// ruleRaw writes a rule's value as the text of filter values.
func ruleRaw(op string, value any) ([]string, error) {
	one := func(v any) (string, error) {
		switch x := v.(type) {
		case string:
			return x, nil
		case bool:
			return strconv.FormatBool(x), nil
		case int:
			return strconv.Itoa(x), nil
		case int64:
			return strconv.FormatInt(x, 10), nil
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64), nil
		case json.Number:
			return x.String(), nil
		case time.Time:
			return x.UTC().Format(time.RFC3339), nil
		}
		return "", fmt.Errorf("a rule's value cannot be %T", v)
	}
	switch list := value.(type) {
	case []any:
		out := make([]string, len(list))
		for i, v := range list {
			text, err := one(v)
			if err != nil {
				return nil, err
			}
			out[i] = text
		}
		return out, nil
	case []string:
		return list, nil
	}
	if value == nil && op != "null" {
		return nil, fmt.Errorf("the %s operator needs a value", op)
	}
	text, err := one(value)
	if err != nil {
		return nil, err
	}
	return []string{text}, nil
}

// appHolds evaluates the application's rule on a stored record with the
// rule evaluator. The rule may name the record's fields and the system
// fields id and _owner.
func (r *recordRule) appHolds(record Record) bool {
	if r == nil || r.app == nil {
		return true
	}
	fields := append([]*schema.Field{ownerField, idField}, r.c.Fields...)
	values := schema.Values{}
	for _, f := range fields {
		if v, ok := record[f.Name]; ok {
			values[f.Name] = v
		}
	}
	return r.app.Holds(fields, values, nil, nil)
}

// idField is the system field id as the rule evaluator sees it.
var idField = &schema.Field{Name: "id", Kind: schema.KindText}

// refused is the refusal of action on a record outside the application's
// rule: the reason the application gave, or a sentence of Pannier's own.
func (r *recordRule) refused(action access.Action, c *schema.Collection) access.Decision {
	if r.refusal.Reason != "" || r.refusal.Text.Key != "" {
		return access.Decision{Reason: r.refusal.Reason, Text: r.refusal.Text}
	}
	return access.Deny(i18n.M("server.access.appRecord", "action", access.ActionText(action)))
}

// withID returns a version's snapshot as a record with its ID.
func withID(snapshot map[string]any, id string) Record {
	out := Record{"id": id}
	for k, v := range snapshot {
		out[k] = v
	}
	return out
}

// appFields returns the application's field rules on c for p
// (access.FieldAuthorizer), or nil. published says the call reads what the
// site shows; then, as for the roles' rules, a field hidden from p but
// shown to guests is read-only rather than hidden, since sending a token
// never shows less than sending none.
func (s *Store) appFields(ctx context.Context, policy access.Policy, ok bool, p access.Principal, c *schema.Collection, published bool) access.FieldRules {
	if p.Kind == access.System {
		return nil
	}
	fa, isFA := s.auth.(access.FieldAuthorizer)
	if !isFA {
		return nil
	}
	rules := cleanFields(fa.DecideFields(ctx, p, c.Name))
	if len(rules) == 0 || !published || p.Kind == access.Guest || !ok {
		return rules
	}
	public, found := policy.Role(access.Public)
	if !found || !public.Allows(access.Read, c.Name) {
		return rules
	}
	guest := cleanFields(fa.DecideFields(ctx, access.GuestPrincipal(), c.Name))
	publicRules := access.MergeFields(public.Fields[c.Name], guest)
	out := access.FieldRules{}
	for path, state := range rules {
		if state == access.FieldHidden && publicRules.State(path) != access.FieldHidden {
			state = access.FieldReadOnly
		}
		out[path] = state
	}
	return out
}

// cleanFields keeps the rules with a known state and a path.
func cleanFields(rules access.FieldRules) access.FieldRules {
	var out access.FieldRules
	for path, state := range rules {
		if path == "" || (state != access.FieldReadOnly && state != access.FieldHidden) {
			continue
		}
		if out == nil {
			out = access.FieldRules{}
		}
		out[path] = state
	}
	return out
}

// Narrowed reports how p's read of collection is narrower than the
// permissions of p's role say: records, when an own grant or the
// application's record rule (access.RecordAuthorizer) limits p to some
// records; fields, when the application's field rules
// (access.FieldAuthorizer) hide or lock some fields. Code that lets p hand
// a role's reading on to something that outlives the request, such as a
// calendar feed, refuses when p is narrowed, since the role's stored
// permissions (access.RoleDef.Covers) cannot show that p reads as much.
func (s *Store) Narrowed(ctx context.Context, p access.Principal, collection string) (records, fields bool, err error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return false, false, ErrUnknownCollection
	}
	if p.Kind == access.System {
		return false, false, nil
	}
	d, rule, err := s.reach(ctx, p, access.Read, collection)
	if err != nil {
		return false, false, err
	}
	records = !d.Allowed || rule != nil
	if fa, ok := s.auth.(access.FieldAuthorizer); ok {
		fields = len(cleanFields(fa.DecideFields(ctx, p, c.Name))) > 0
	}
	return records, fields, nil
}
