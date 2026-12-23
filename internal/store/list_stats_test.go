package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

func suggestionCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Fields: []*schema.Field{schema.Text("name")}},
		{Name: "posts", Drafts: true, Fields: []*schema.Field{
			schema.Text("title"),
			schema.Select("category", []string{"a", "b"}),
			schema.Integer("rank"),
			schema.Integer("score"),
			schema.Text("code", schema.Unique),
			schema.DateTime("date", schema.Indexed),
			schema.LongText("body"),
			schema.Relation("author", "authors"),
		}},
	}
}

func listTimes(t *testing.T, ctx context.Context, s *store.Store, times int, opts store.ListOptions) {
	t.Helper()
	for range times {
		if _, err := s.List(ctx, admin, "posts", opts); err != nil {
			t.Fatalf("%+v: %v %+v", opts, err, err)
		}
	}
}

func suggested(t *testing.T, ctx context.Context, s *store.Store) []string {
	t.Helper()
	got, err := s.IndexSuggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Since.IsZero() || got.Suggestions == nil {
		t.Fatalf("since %v, suggestions %v", got.Since, got.Suggestions)
	}
	var out []string
	for _, sg := range got.Suggestions {
		if sg.Records != 3 || sg.Lists < 2 || sg.Slow != sg.Lists || sg.Average < 0 {
			t.Fatalf("evidence: %+v", sg)
		}
		out = append(out, fmt.Sprintf("%s.%s:%s", sg.Collection, sg.Field, sg.Use))
	}
	return out
}

func TestIndexSuggestions(t *testing.T) {
	ctx, s := setup(t, suggestionCollections()...)
	for i := range 3 {
		mustCreate(t, ctx, s, "posts", map[string]any{"title": fmt.Sprint("Post ", i), "code": fmt.Sprint(i), "rank": i, "score": i})
	}
	author := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	store.SetListThresholds(s, 0, 2, 3)
	filter := func(path, op string) store.ListOptions {
		return store.ListOptions{Draft: true, Filters: []store.Filter{{Path: path, Op: op, Values: []string{"1"}}}}
	}
	listTimes(t, ctx, s, 2, store.ListOptions{Draft: true, Sort: "-category"})
	listTimes(t, ctx, s, 2, filter("rank", "gte"))
	listTimes(t, ctx, s, 2, store.ListOptions{Sort: "score", Filters: []store.Filter{{Path: "score", Values: []string{"1"}}}})
	// Not suggested: one list, a unique field, a declared index, a
	// filter an index cannot serve, a long text, a relation, a field of
	// what a relation points to, and the default order.
	listTimes(t, ctx, s, 1, store.ListOptions{Draft: true, Sort: "title"})
	listTimes(t, ctx, s, 2, filter("code", "eq"))
	listTimes(t, ctx, s, 2, store.ListOptions{Draft: true, Sort: "-date"})
	listTimes(t, ctx, s, 2, filter("title", "contains"))
	listTimes(t, ctx, s, 2, filter("body", "ne"))
	listTimes(t, ctx, s, 2, store.ListOptions{Draft: true, Filters: []store.Filter{{Path: "author", Values: []string{author}}}})
	listTimes(t, ctx, s, 2, filter("author.name", "eq"))
	listTimes(t, ctx, s, 2, store.ListOptions{Draft: true})

	got := suggested(t, ctx, s)
	// A field both sorted and filtered by is suggested once.
	want := map[string]bool{"posts.category:sort": true, "posts.rank:filter": true, "posts.score:sort": true, "posts.score:filter": true}
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("unexpected suggestion %s in %v", g, got)
		}
	}

	// An index the application made itself counts.
	if _, err := db.Exec(ctx, "create index app_posts_rank on posts (rank)"); err != nil {
		t.Fatal(err)
	}
	if got := suggested(t, ctx, s); len(got) != 2 {
		t.Fatalf("after the application's index: %v", got)
	}

	// Too few records, or no slow lists, suggest nothing.
	store.SetListThresholds(s, 0, 2, 4)
	if got := suggested(t, ctx, s); len(got) != 0 {
		t.Fatalf("with 3 of 4 records: %v", got)
	}
	store.SetListThresholds(s, time.Hour, 2, 3)
	listTimes(t, ctx, s, 6, store.ListOptions{Draft: true, Sort: "-category"})
	got = suggested(t, ctx, s)
	for _, g := range got {
		if g == "posts.category:sort" {
			t.Fatalf("category is slow in 2 of 8 lists, still suggested: %v", got)
		}
	}
}
