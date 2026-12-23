package store_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	dbschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover multi-selects (ADR 0041 phase 3): Select with Many,
// values in a side table like many-to-many links, in the options' order.

func topicCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "posts", Singular: "Post", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Select("topics", []string{"news", "events", "jobs", "press"}, schema.Many, schema.MaxItems(3)),
			schema.Select("regions", []string{"europe", "asia", "americas"}, schema.Many, schema.MinItems(2), schema.Required),
			// A rule with a multi-select as the controlling field.
			schema.Text("visa_note", schema.When(schema.Eq("topics", "events"))),
		}},
	}
}

func values(v any) []string {
	switch v := v.(type) {
	case []string:
		return v
	case []any:
		out := []string{}
		for _, s := range v {
			out = append(out, s.(string))
		}
		return out
	}
	return nil
}

func TestMultiSelectKeepsTheOptionsOrderWithoutDuplicates(t *testing.T) {
	ctx, s := setup(t, topicCollections()...)
	p, err := s.Create(ctx, admin, "posts", map[string]any{
		"title": "One", "topics": []any{"jobs", "news", "jobs", " press "}, "regions": []string{"asia", "europe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := p["id"].(string)
	if got := values(p["topics"]); !slices.Equal(got, []string{"news", "jobs", "press"}) {
		t.Fatalf("written topics = %v", got)
	}
	r, err := s.Get(ctx, admin, "posts", id, store.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := values(r["topics"]); !slices.Equal(got, []string{"news", "jobs", "press"}) {
		t.Fatalf("read topics = %v", got)
	}
	if got := values(r["regions"]); !slices.Equal(got, []string{"europe", "asia"}) {
		t.Fatalf("read regions = %v", got)
	}
	// The rows are an index of the values.
	n, err := db.Table("posts__topics").WhereEq("record_id", id).Count(ctx)
	if err != nil || n != 3 {
		t.Fatalf("side table rows = %d, %v", n, err)
	}

	// The same selection in another order changes nothing: no version.
	same, err := s.Update(ctx, admin, "posts", id, map[string]any{"topics": []any{"press", "jobs", "news"}})
	if err != nil {
		t.Fatal(err)
	}
	if same[schema.VersionKey] != r[schema.VersionKey] {
		t.Fatalf("an equal selection wrote version %v", same[schema.VersionKey])
	}

	// Null is none, and reads as [].
	cleared, err := s.Update(ctx, admin, "posts", id, map[string]any{"topics": nil})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cleared["topics"], []string{}) {
		t.Fatalf("cleared = %#v", cleared["topics"])
	}
	snap, err := version.Get(ctx, "posts", id, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(snap.Changed, "topics") {
		t.Fatalf("version 2 changed %v", snap.Changed)
	}
	if old, _ := version.Get(ctx, "posts", id, 1); !reflect.DeepEqual(values(old.Snapshot["topics"]), []string{"news", "jobs", "press"}) {
		t.Fatalf("version 1 holds %#v", old.Snapshot["topics"])
	}

	// Refused: an option it does not have, too many, too few, and none
	// for a required one.
	_, err = s.Update(ctx, admin, "posts", id, map[string]any{"topics": []any{"news", "sport"}})
	assertInvalid(t, err, "topics", "The topics field must be a list of options from: news, events, jobs, press.")
	_, err = s.Update(ctx, admin, "posts", id, map[string]any{"topics": "news"})
	assertInvalid(t, err, "topics", "The topics field must be a list of options from: news, events, jobs, press.")
	_, err = s.Update(ctx, admin, "posts", id, map[string]any{"topics": []any{"news", "events", "jobs", "press"}})
	assertInvalid(t, err, "topics", "The topics field may hold at most 3 items.")
	_, err = s.Update(ctx, admin, "posts", id, map[string]any{"regions": []any{"asia"}})
	assertInvalid(t, err, "regions", "The regions field needs at least 2 items.")
	_, err = s.Update(ctx, admin, "posts", id, map[string]any{"regions": []any{}})
	assertInvalid(t, err, "regions", "The regions field is required.")

	// Restoring an old version brings its values back.
	restored, err := s.Restore(ctx, admin, "posts", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := values(restored["topics"]); !slices.Equal(got, []string{"news", "jobs", "press"}) {
		t.Fatalf("restored topics = %v", got)
	}

	// Deleting a record deletes its values.
	if err := s.Delete(ctx, admin, "posts", id); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.Table("posts__topics").Count(ctx); n != 0 {
		t.Fatalf("%d rows left after delete", n)
	}
}

func TestMultiSelectRegistryChecks(t *testing.T) {
	for _, tc := range []struct {
		field *schema.Field
		want  string
	}{
		{schema.Text("topics", schema.Many), "Many applies to a select field"},
		{schema.Select("topics", nil, schema.Many), "needs at least one option"},
		{schema.Select("topics", []string{"a", "a"}, schema.Many), `option "a" is listed twice`},
		{schema.Select("topics", []string{"a"}, schema.Many, schema.Unique), "cannot be unique"},
		{schema.Select("topics", []string{"a"}, schema.Many, schema.Default([]string{"b"})), "default must be a list of its options"},
		{schema.Select("topics", []string{"a", "b"}, schema.Many, schema.MinItems(3)), "MinItems"},
		{schema.Select("topics", []string{"a"}, schema.MaxItems(2)), "only a group, blocks, multi-select or relations field"},
	} {
		_, err := schema.NewRegistry(&schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title"), tc.field}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.field.Name, err, tc.want)
		}
	}
	// A default is a list of options, in any order.
	reg, err := schema.NewRegistry(&schema.Collection{Name: "posts", Fields: []*schema.Field{
		schema.Text("title"), schema.Select("topics", []string{"a", "b"}, schema.Many, schema.Default([]string{"b", "a"})),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if f := reg.Collection("posts").Field("topics"); f.Kind != schema.KindMultiSelect || f.Sortable() || f.HasColumn() {
		t.Fatalf("topics = %+v", f)
	}
}

// listIDs returns the titles of the posts a list with filters returns.
func listTitles(t *testing.T, ctx context.Context, s *store.Store, collection string, filters ...store.Filter) []string {
	t.Helper()
	page, err := s.List(ctx, admin, collection, store.ListOptions{Filters: filters, Sort: "title", Limit: 100})
	if err != nil {
		t.Fatalf("list %v: %v", filters, err)
	}
	var out []string
	for _, r := range page.Items {
		out = append(out, r["title"].(string))
	}
	return out
}

func TestMultiSelectFilters(t *testing.T) {
	ctx, s := setup(t, topicCollections()...)
	for title, topics := range map[string][]any{
		"a": {"news"},
		"b": {"news", "jobs"},
		"c": {"jobs", "press"},
		"d": {},
	} {
		if _, err := s.Create(ctx, admin, "posts", map[string]any{"title": title, "topics": topics, "regions": []any{"europe", "asia"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		op     string
		values []string
		want   []string
	}{
		{"any", []string{"news", "press"}, []string{"a", "b", "c"}},
		{"any", []string{"events"}, nil},
		{"all", []string{"news", "jobs"}, []string{"b"}},
		{"none", []string{"news"}, []string{"c", "d"}},
		{"eq", []string{"jobs"}, []string{"b", "c"}},
		{"ne", []string{"jobs"}, []string{"a", "d"}},
		{"null", []string{"true"}, []string{"d"}},
		{"null", []string{"false"}, []string{"a", "b", "c"}},
	} {
		got := listTitles(t, ctx, s, "posts", store.Filter{Path: "topics", Op: tc.op, Values: tc.values})
		if !slices.Equal(got, tc.want) {
			t.Errorf("topics %s %v = %v, want %v", tc.op, tc.values, got, tc.want)
		}
	}
	// Refused: an option it does not have, an operator lists do not take,
	// and sorting.
	for _, tc := range []struct {
		filter store.Filter
		want   string
	}{
		{store.Filter{Path: "topics", Op: "any", Values: []string{"sport"}}, "The topics filter takes its options: news, events, jobs, press."},
		{store.Filter{Path: "topics", Op: "in", Values: []string{"news"}}, "The in operator cannot be used on topics, a multiselect field. Use one of: eq, ne, null, any, all, none."},
	} {
		_, err := s.List(ctx, admin, "posts", store.ListOptions{Filters: []store.Filter{tc.filter}})
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || !slices.Contains(invalid.Errors.Messages(tc.filter.Param()), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.filter.Param(), err, tc.want)
		}
	}
	if _, err := s.List(ctx, admin, "posts", store.ListOptions{Sort: "topics"}); err == nil {
		t.Error("sorting by a multi-select was allowed")
	}

	// The side table is unique per record and value, and indexed on the
	// value for these filters.
	for _, columns := range [][]string{{"value", "record_id"}} {
		if ok, err := dbschema.HasIndex(ctx, "posts__topics", columns...); err != nil || !ok {
			t.Errorf("index on %v: %v, %v", columns, ok, err)
		}
	}
	if db.From(ctx).Dialect() == db.SQLite {
		var plan []struct {
			Detail string `db:"detail"`
		}
		if err := db.SelectInto(ctx, &plan, `explain query plan select record_id from "posts__topics" where "value" in ('news', 'press')`); err != nil {
			t.Fatal(err)
		}
		if len(plan) == 0 || !strings.Contains(plan[0].Detail, "INDEX") {
			t.Errorf("the any filter's lookup does not use an index: %+v", plan)
		}
	}
}

func TestRulesOnAMultiSelect(t *testing.T) {
	ctx, s := setup(t, topicCollections()...)
	regions := []any{"europe", "asia"}
	// Shown while topics holds events.
	_, err := s.Create(ctx, admin, "posts", map[string]any{"title": "A", "topics": []any{"news"}, "regions": regions, "visa_note": "Bring a passport"})
	assertInvalid(t, err, "visa_note", "The visa note field is only used when topics includes any of events. Leave it out, or send null.")
	p, err := s.Create(ctx, admin, "posts", map[string]any{"title": "B", "topics": []any{"news", "events"}, "regions": regions, "visa_note": "Bring a passport"})
	if err != nil {
		t.Fatal(err)
	}
	// Taking events out clears it on save.
	u, err := s.Update(ctx, admin, "posts", p["id"].(string), map[string]any{"topics": []any{"news"}})
	if err != nil {
		t.Fatal(err)
	}
	if u["visa_note"] != nil {
		t.Fatalf("visa note = %v, want it cleared", u["visa_note"])
	}
}

func multiSelectDrafts() []*schema.Collection {
	return []*schema.Collection{
		{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Select("topics", []string{"news", "events", "jobs"}, schema.Many),
			schema.Select("audience", []string{"students", "parents", "staff"}, schema.Many, schema.Localized),
		}},
	}
}

func TestMultiSelectPublishedAndLocalizedCopies(t *testing.T) {
	ctx, s := setupLocales(t, multiSelectDrafts())
	p := mustCreate(t, ctx, s, "posts", map[string]any{"title": "Open day", "topics": []any{"events", "news"}, "audience": []any{"parents", "students"}})
	id := p["id"].(string)
	read := func(opts store.ReadOptions) store.Record {
		t.Helper()
		return readIn(t, ctx, s, "posts", id, opts)
	}

	// Per-locale selections, with fallback.
	mustUpdateIn(t, ctx, s, "posts", id, "es", map[string]any{"audience": []any{"staff", "parents"}})
	es := read(store.ReadOptions{Draft: true, Locale: "es"})
	if got := values(es["audience"]); !slices.Equal(got, []string{"parents", "staff"}) {
		t.Fatalf("es audience = %v", got)
	}
	de := read(store.ReadOptions{Draft: true, Locale: "de"})
	if got := values(de["audience"]); !slices.Equal(got, []string{"students", "parents"}) || de[store.FallbackKey].(map[string]string)["audience"] != "en" {
		t.Fatalf("de falls back to en: %v", de)
	}
	// An empty list is a value in a locale.
	mustUpdateIn(t, ctx, s, "posts", id, "de", map[string]any{"audience": []any{}})
	if de := read(store.ReadOptions{Draft: true, Locale: "de"}); !reflect.DeepEqual(de["audience"], []string{}) {
		t.Fatalf("de with none = %#v", de["audience"])
	}
	// Filters in a locale read its own selection.
	page, err := s.List(ctx, admin, "posts", store.ListOptions{Draft: true, Locale: "es", Filters: []store.Filter{{Path: "audience", Op: "any", Values: []string{"staff"}}}})
	if err != nil || page.Total != 1 {
		t.Fatalf("es any staff: %v, %v", page.Total, err)
	}
	page, err = s.List(ctx, admin, "posts", store.ListOptions{Draft: true, Filters: []store.Filter{{Path: "audience", Op: "any", Values: []string{"staff"}}}})
	if err != nil || page.Total != 0 {
		t.Fatalf("en any staff: %v, %v", page.Total, err)
	}

	// Nothing is on the site until it is published; publishing copies the
	// rows, of every locale.
	if n, _ := db.Table("posts__published__topics").Count(ctx); n != 0 {
		t.Fatalf("%d published rows before publishing", n)
	}
	mustPublish(t, ctx, s, "posts", id)
	live := read(store.ReadOptions{})
	if got := values(live["topics"]); !slices.Equal(got, []string{"news", "events"}) {
		t.Fatalf("published topics = %v", got)
	}
	if live := read(store.ReadOptions{Locale: "es"}); !slices.Equal(values(live["audience"]), []string{"parents", "staff"}) {
		t.Fatalf("published es audience = %v", live["audience"])
	}
	// A later edit stays off the site until published again.
	mustUpdateIn(t, ctx, s, "posts", id, "", map[string]any{"topics": []any{"jobs"}})
	if live := read(store.ReadOptions{}); !slices.Equal(values(live["topics"]), []string{"news", "events"}) {
		t.Fatalf("published topics after an edit = %v", live["topics"])
	}
	page, err = s.List(ctx, admin, "posts", store.ListOptions{Filters: []store.Filter{{Path: "topics", Op: "eq", Values: []string{"events"}}}})
	if err != nil || page.Total != 1 {
		t.Fatalf("published copies filtered by events: %v, %v", page.Total, err)
	}
}

func TestMultiSelectValuesSurviveACopy(t *testing.T) {
	// Duplicating reads a record in every locale and creates a new one
	// from its values through the normal create path.
	ctx, s := setupLocales(t, multiSelectDrafts())
	p := mustCreate(t, ctx, s, "posts", map[string]any{"title": "Open day", "topics": []any{"events", "news"}, "audience": []any{"parents"}})
	id := p["id"].(string)
	mustUpdateIn(t, ctx, s, "posts", id, "es", map[string]any{"title": "Día", "audience": []any{"staff"}})
	all := readIn(t, ctx, s, "posts", id, store.ReadOptions{Draft: true, Locale: schema.AllLocales})
	input := map[string]any{}
	for _, f := range []string{"title", "topics", "audience"} {
		input[f] = all[f]
	}
	copied, err := s.CreateIn(ctx, editor, "posts", schema.AllLocales, input)
	if err != nil {
		t.Fatal(err)
	}
	cid := copied["id"].(string)
	if got := values(readIn(t, ctx, s, "posts", cid, store.ReadOptions{Draft: true})["topics"]); !slices.Equal(got, []string{"news", "events"}) {
		t.Fatalf("copied topics = %v", got)
	}
	if got := values(readIn(t, ctx, s, "posts", cid, store.ReadOptions{Draft: true, Locale: "es"})["audience"]); !slices.Equal(got, []string{"staff"}) {
		t.Fatalf("copied es audience = %v", got)
	}
	if n, _ := db.Table("posts__topics").WhereEq("record_id", cid).Count(ctx); n != 2 {
		t.Fatalf("the copy has %d rows of its own", n)
	}
}
