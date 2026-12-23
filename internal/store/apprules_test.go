package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Rules of an application (ADR 0043, phase 3): access.FieldAuthorizer and
// access.RecordAuthorizer only add to the roles' rules.

// appAuth is an application's authorizer: the roles, plus rules of its own.
type appAuth struct{ access.Policy }

// DecideFields hides See also from contributors and makes Related
// read-only for them.
func (a appAuth) DecideFields(_ context.Context, p access.Principal, subject string) access.FieldRules {
	if subject == "posts" && p.Role == "contributor" {
		return access.FieldRules{"see_also": access.FieldHidden, "related": access.FieldReadOnly}
	}
	return nil
}

// DecideRecords lets editors read only posts whose title starts with
// "Mary", update none called "Mary 1", and delete none.
func (a appAuth) DecideRecords(_ context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject != "posts" || p.Role != access.Editor {
		return nil, access.Unrestricted
	}
	switch action {
	case access.Read, access.Preview:
		return schema.Starts("title", "Mary"), access.Allow(i18n.M("Editors here read Mary's posts only."))
	case access.Update:
		return schema.Ne("title", "Mary 1"), access.Allow(i18n.M("Mary 1 is frozen."))
	case access.Delete:
		return nil, access.Deny(i18n.M("Nobody deletes posts here."))
	}
	return nil, access.Unrestricted
}

func appStore(fx ownFixture, a access.Authorizer, roles ...access.RoleDef) *store.Store {
	if len(roles) == 0 {
		roles = ownRoles()
	}
	policy := access.NewPolicy(roles...)
	return store.New(fx.s.Registry(), store.WithAuthorizer(a), store.WithPrincipals(people),
		store.WithRoles(func(context.Context) (access.Policy, error) { return policy, nil }))
}

func TestAnApplicationAuthorizerCannotRemoveTheRolesRules(t *testing.T) {
	fx := setupOwn(t)
	roles := ownRoles()
	for i := range roles {
		if roles[i].Name == "contributor" {
			roles[i].Fields = map[string]access.FieldRules{"posts": {"related": access.FieldHidden}}
		}
	}
	// An AuthorizerFunc that allows everything: the roles' field rule and
	// own grants still apply, since the store takes them from the roles.
	allowAll := access.AuthorizerFunc(func(context.Context, access.Principal, access.Action, string) access.Decision {
		return access.Allow(i18n.M("Anything goes."))
	})
	s := appStore(fx, allowAll, roles...)
	got, err := s.Get(fx.ctx, mary, "posts", fx.grace)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := got["related"]; has {
		t.Errorf("the role's hidden field is shown: %v", got)
	}
	if _, err := s.Update(fx.ctx, mary, "posts", fx.marys[0], map[string]any{"related": fx.grace}); !isDenied(err, "The Contributor role may not change Related.") {
		t.Errorf("a write to the role's hidden field: %v", err)
	}
}

func TestAnApplicationRuleNarrowsRecords(t *testing.T) {
	fx := setupOwn(t)
	s := appStore(fx, appAuth{access.NewPolicy(ownRoles()...)})
	ctx := fx.ctx

	page, err := s.List(ctx, boss, "posts", store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("an editor lists %d of %d posts, want Mary's 3", len(page.Items), page.Total)
	}
	for _, r := range page.Items {
		if !strings.HasPrefix(r["title"].(string), "Mary") {
			t.Errorf("listed %v", r["title"])
		}
	}
	// Drafts too, and filters, through the same rule.
	page, err = s.List(ctx, boss, "posts", store.ListOptions{Draft: true, Filters: []store.Filter{{Path: "title", Op: "ne", Values: []string{"Mary 0"}}}})
	if err != nil || page.Total != 2 {
		t.Fatalf("drafts with a filter: %d, %v", page.Total, err)
	}
	// Another's record outside the rule is one that does not exist.
	if _, err := s.Get(ctx, boss, "posts", fx.grace); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a record outside the rule: %v", err)
	}
	// Update: a record the editor reads but the rule leaves out is refused
	// with the application's reason.
	if _, err := s.Update(ctx, boss, "posts", fx.marys[1], map[string]any{"title": "Mary 1b"}); !isDenied(err, "Mary 1 is frozen.") {
		t.Errorf("update outside the rule: %v", err)
	}
	if _, err := s.Update(ctx, boss, "posts", fx.marys[0], map[string]any{"title": "Mary zero"}); err != nil {
		t.Errorf("update inside the rule: %v", err)
	}
	// A refusing decision refuses the action on every record.
	if err := s.Delete(ctx, boss, "posts", fx.marys[0]); !isDenied(err, "Nobody deletes posts here.") {
		t.Errorf("delete: %v", err)
	}
	// Others are not narrowed; the system never is.
	if page, err := s.List(ctx, mary, "posts", store.ListOptions{}); err != nil || page.Total != 4 {
		t.Errorf("a contributor lists %d, %v", page.Total, err)
	}
	if page, err := s.List(ctx, access.SystemPrincipal("seed"), "posts", store.ListOptions{}); err != nil || page.Total != 4 {
		t.Errorf("the system lists %d, %v", page.Total, err)
	}
	// "Used by" and expand go through the same rule.
	if d, err := s.CanRecord(ctx, boss, access.Update, "posts", store.Record{"id": fx.marys[1], "title": "Mary 1", "_owner": access.OwnerRef(maryID)}); err != nil || d.Allowed || d.Reason != "Mary 1 is frozen." {
		t.Errorf("CanRecord: %+v, %v", d, err)
	}
}

func TestAnApplicationRuleAddsToAnOwnGrant(t *testing.T) {
	fx := setupOwn(t)
	// Mary's own posts, and of those only the ones not called "Mary 2".
	a := ruleAuth{access.NewPolicy(ownRoles()...), func(p access.Principal, action access.Action) *schema.Rule {
		if p.Role == "reader" && action == access.Read {
			return schema.Ne("title", "Mary 2")
		}
		return nil
	}}
	s := appStore(fx, a)
	page, err := s.List(fx.ctx, reader, "posts", store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 {
		t.Errorf("the reader lists %d posts, want 2 of her own", page.Total)
	}
	view, err := s.View(fx.ctx, reader, "posts")
	if err != nil {
		t.Fatal(err)
	}
	if r := view.Reach(access.Read); r.Reach != access.ReachOwn || r.Rule == nil {
		t.Errorf("the view says %+v", r)
	}
}

func TestAnApplicationFieldRuleAddsUp(t *testing.T) {
	fx := setupOwn(t)
	roles := ownRoles()
	for i := range roles {
		if roles[i].Name == "contributor" {
			// The role hides Related; the application only makes it
			// read-only. The most restricted wins.
			roles[i].Fields = map[string]access.FieldRules{"posts": {"related": access.FieldHidden}}
		}
	}
	s := appStore(fx, appAuth{access.NewPolicy(roles...)}, roles...)
	ctx := fx.ctx
	got, err := s.Get(ctx, mary, "posts", fx.marys[0], store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"see_also", "related"} {
		if _, has := got[name]; has {
			t.Errorf("%s is shown: %v", name, got)
		}
	}
	if _, err := s.Update(ctx, mary, "posts", fx.marys[0], map[string]any{"see_also": []any{fx.grace}}); !isDenied(err, "This site's own rules do not let you change See also.") {
		t.Errorf("a write to the application's hidden field: %v", err)
	}
	// Filtering by it answers as for a field that does not exist.
	_, hidden := s.List(ctx, mary, "posts", store.ListOptions{Filters: []store.Filter{{Path: "see_also", Op: "null", Values: []string{"true"}}}})
	_, unknown := s.List(ctx, mary, "posts", store.ListOptions{Filters: []store.Filter{{Path: "nothing", Op: "null", Values: []string{"true"}}}})
	if hidden == nil || unknown == nil || strings.ReplaceAll(hidden.Error(), "see_also", "X") != strings.ReplaceAll(unknown.Error(), "nothing", "X") {
		t.Errorf("filters: %v / %v", hidden, unknown)
	}
	view, err := s.View(ctx, mary, "posts")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]store.FieldLimit{
		"related":  {Path: "related", State: access.FieldHidden, Application: false},
		"see_also": {Path: "see_also", State: access.FieldHidden, Application: true},
	}
	if len(view.Fields) != len(want) {
		t.Fatalf("the view: %+v", view.Fields)
	}
	for _, f := range view.Fields {
		w := want[f.Path]
		if f.State != w.State || f.Application != w.Application {
			t.Errorf("%s: %+v", f.Path, f)
		}
	}
	if got := i18n.English(view.Reason("related")); got != "The Contributor role may not change Related." {
		t.Errorf("reason: %q", got)
	}
	// The editor reads everything; the application restricts nobody else.
	if got, err := s.Get(ctx, boss, "posts", fx.marys[0]); err != nil || got["see_also"] == nil && !slices.Contains(mapsKeys(got), "see_also") {
		t.Errorf("the editor: %v, %v", got, err)
	}
}

func TestAnApplicationRuleThatCannotBeCompiledFails(t *testing.T) {
	fx := setupOwn(t)
	a := ruleAuth{access.NewPolicy(ownRoles()...), func(p access.Principal, action access.Action) *schema.Rule {
		return schema.Eq("nothing", "x")
	}}
	s := appStore(fx, a)
	_, err := s.List(fx.ctx, boss, "posts", store.ListOptions{})
	var denied *store.DeniedError
	if err == nil || errors.As(err, &denied) || !strings.Contains(err.Error(), "nothing") {
		t.Errorf("a rule on a field records cannot be filtered by: %v", err)
	}
}

func TestScopedForwardsTheApplicationsRules(t *testing.T) {
	a := access.Scoped(appAuth{access.NewPolicy(ownRoles()...)})
	fa, ok := a.(access.FieldAuthorizer)
	if !ok {
		t.Fatal("Scoped hides FieldAuthorizer")
	}
	if got := fa.DecideFields(context.Background(), mary, "posts"); got.State("see_also") != access.FieldHidden {
		t.Errorf("forwarded rules: %v", got)
	}
	ra := a.(access.RecordAuthorizer)
	if rule, d := ra.DecideRecords(context.Background(), boss, access.Delete, "posts"); rule != nil || d.Allowed {
		t.Errorf("forwarded record decision: %v %+v", rule, d)
	}
	// An authorizer without rules forwards none.
	plain := access.Scoped(access.NewPolicy(ownRoles()...)).(access.RecordAuthorizer)
	if rule, d := plain.DecideRecords(context.Background(), boss, access.Delete, "posts"); rule != nil || !d.Allowed {
		t.Errorf("no rules: %v %+v", rule, d)
	}
}

// ruleAuth is the roles plus a record rule from a function.
type ruleAuth struct {
	access.Policy
	rule func(access.Principal, access.Action) *schema.Rule
}

func (a ruleAuth) DecideRecords(_ context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject != "posts" {
		return nil, access.Unrestricted
	}
	return a.rule(p, action), access.Unrestricted
}

func mapsKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
