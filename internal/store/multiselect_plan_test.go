package store_test

import (
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Kind changes of multi-selects (ADR 0041's rows for ADR 0019's table).

func audiencePosts(audience *schema.Field) []*schema.Collection {
	return []*schema.Collection{{Name: "posts", Drafts: true, Fields: []*schema.Field{schema.Text("title"), audience}}}
}

func TestPlanMovesASelectToAMultiSelect(t *testing.T) {
	ctx, s := setup(t, audiencePosts(schema.Select("audience", []string{"students", "parents", "staff"}))...)
	one, err := s.Create(ctx, admin, "posts", map[string]any{"title": "One", "audience": "parents", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Two", "audience": "staff"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Three"}); err != nil {
		t.Fatal(err)
	}

	// Staff is no longer an option: its value is dropped, and counted.
	cs := audiencePosts(schema.Select("audience", []string{"students", "parents", "alumni"}, schema.Many))
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		"[safe] Create table posts__audience for the values of posts.audience (multi-select)",
		"[safe] Create table posts__published__audience for the values of posts__published.audience (multi-select)",
		"[destructive] Change posts.audience from select to multi-select: move its values to link table posts__audience and drop the column; 1 of 2 stored value(s) are not among its options and are dropped (versions keep them)",
		"[risky] Change posts__published.audience from select to multi-select: move its values to link table posts__published__audience and drop the column; all 1 link(s) are kept",
		"[safe] Rebuild table posts__release from the 0 version(s) releases pin, for the new fields of posts",
		"[safe] Record the shapes of posts.audience, for the next plan to compare with",
	)
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	forgetStatements(ctx)
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s2 := store.New(reg)
	for _, tc := range []struct {
		id    string
		draft bool
		want  []string
	}{
		{one["id"].(string), false, []string{"parents"}},
		{one["id"].(string), true, []string{"parents"}},
		{two["id"].(string), true, []string{}},
	} {
		r, err := s2.Get(ctx, admin, "posts", tc.id, store.ReadOptions{Draft: tc.draft})
		if err != nil {
			t.Fatal(err)
		}
		if got := values(r["audience"]); !slices.Equal(got, tc.want) {
			t.Errorf("%s (draft %v) audience = %v, want %v", r["title"], tc.draft, got, tc.want)
		}
	}
	// It is a multi-select now: filters and writes.
	page, err := s2.List(ctx, admin, "posts", store.ListOptions{Draft: true, Filters: []store.Filter{{Path: "audience", Op: "any", Values: []string{"parents"}}}})
	if err != nil || page.Total != 1 {
		t.Fatalf("any parents: %d, %v", page.Total, err)
	}
	if _, err := s2.Update(ctx, admin, "posts", two["id"].(string), map[string]any{"audience": []any{"alumni", "students"}}); err != nil {
		t.Fatal(err)
	}

	// Taking an option away takes its values out of each list, counted.
	removed := audiencePosts(schema.Select("audience", []string{"students", "parents"}, schema.Many))
	p, reg = plan(t, ctx, removed...)
	wantPlan(t, p,
		"[destructive] Remove option(s) alumni from posts.audience, a multi-select: 1 stored value(s) are taken out of their lists (versions keep them)",
		"[risky] Remove option(s) alumni from posts__published.audience, a multi-select: no record holds them",
		"[safe] Record the shapes of posts.audience, for the next plan to compare with",
	)
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	r, err := store.New(reg).Get(ctx, admin, "posts", two["id"].(string), store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := values(r["audience"]); !slices.Equal(got, []string{"students"}) {
		t.Fatalf("after removing alumni: %v", got)
	}

	// Adding options and reordering them is safe: nothing to rewrite.
	more := audiencePosts(schema.Select("audience", []string{"parents", "students", "teachers"}, schema.Many))
	p, reg = plan(t, ctx, more...)
	wantPlan(t, p, "[safe] Record the shapes of posts.audience, for the next plan to compare with")
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("posts__audience").Insert(ctx, db.Values{"record_id": one["id"], "value": "students", "position": 1}); err != nil {
		t.Fatal(err)
	}
	r, err = store.New(reg).Get(ctx, admin, "posts", one["id"].(string), store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := values(r["audience"]); !slices.Equal(got, []string{"parents", "students"}) {
		t.Fatalf("read in the new options' order: %v", got)
	}
}

func TestPlanRefusesAMultiSelectToAnotherKind(t *testing.T) {
	ctx, _ := setup(t, refusals(
		schema.Select("ref", []string{"a", "b"}, schema.Many),
		schema.Select("body", []string{"a", "b"}, schema.Many),
		schema.Text("tags"),
		schema.Relation("author", "authors"),
	)...)
	p, _ := plan(t, ctx, refusals(
		schema.Select("ref", []string{"a", "b"}),
		schema.Text("body"),
		schema.Select("tags", []string{"a"}, schema.Many),
		schema.Relation("author", "authors"),
	)...)
	instead := ". Instead, add a new field of the new kind, copy the values across in your own code, then remove the old field"
	wantPlan(t, p,
		"[refused] Cannot change posts.ref from multi-select (a, b) to select (a, b): a record may hold several options, and a select holds one"+instead,
		"[refused] Cannot change posts.body from multi-select (a, b) to text (255 characters): a multi-select is converted only from a select"+instead,
		"[refused] Cannot change posts.tags from text (255 characters) to multi-select (a): a multi-select is converted only from a select"+instead,
		// Refused, so never applied.
		"[safe] Create table posts__tags for the values of posts.tags (multi-select)",
		"[safe] Record the shapes of posts.body, posts.ref, posts.tags, for the next plan to compare with",
	)
	if err := p.Apply(ctx, true); !errors.Is(err, store.ErrRefused) {
		t.Fatalf("got %v, want the plan refused", err)
	}
}

func TestPlanMovesALocalizedSelectToAMultiSelect(t *testing.T) {
	field := func(many bool) []*schema.Collection {
		opts := []schema.Option{schema.Localized}
		if many {
			opts = append(opts, schema.Many)
		}
		return []*schema.Collection{{Name: "posts", Fields: []*schema.Field{
			schema.Text("title", schema.Localized), schema.Select("audience", []string{"students", "parents"}, opts...),
		}}}
	}
	ctx, s := setupLocales(t, field(false))
	p := mustCreate(t, ctx, s, "posts", map[string]any{"title": "One", "audience": "parents"})
	id := p["id"].(string)
	mustUpdateIn(t, ctx, s, "posts", id, "es", map[string]any{"audience": "students"})

	reg, err := schema.NewRegistryWith(localeSettings(), field(true)...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, true); err != nil {
		t.Fatalf("%v\n%s", err, plan)
	}
	forgetStatements(ctx)
	s2 := store.New(reg)
	for code, want := range map[string][]string{"": {"parents"}, "es": {"students"}, "de": {"parents"}} {
		r, err := s2.Get(ctx, admin, "posts", id, store.ReadOptions{Locale: code})
		if err != nil {
			t.Fatal(err)
		}
		if got := values(r["audience"]); !slices.Equal(got, want) {
			t.Errorf("in %q: %v, want %v", code, got, want)
		}
	}
}
