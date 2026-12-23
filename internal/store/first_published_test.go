package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover _first_published_at (ADR 0024, note of 2026-12-09).

// timeOf parses a time a Record holds.
func timeOf(t *testing.T, v any) time.Time {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("not a time: %#v", v)
	}
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestFirstPublishedAtStaysThroughRepublishAndUnpublish(t *testing.T) {
	var seen []any
	ctx, s := setupDrafts(t, store.WithHooks("articles", store.Hooks{
		AfterWrite: func(_ context.Context, e store.Event) {
			if e.Op == version.Published {
				seen = append(seen, e.Record[store.FirstPublishedAtKey])
			}
		},
	}))
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})
	id := a["id"].(string)
	if v, ok := a[store.FirstPublishedAtKey]; !ok || v != nil {
		t.Fatalf("a new draft was never published: %v", a)
	}

	// The first publish sets it, to when it was published.
	pub := mustPublish(t, ctx, s, "articles", id)
	first := pub[store.FirstPublishedAtKey]
	if first == nil || first != pub[store.PublishedAtKey] {
		t.Fatalf("first publish: _first_published_at %v, _published_at %v", first, pub[store.PublishedAtKey])
	}
	if w := draft(t, ctx, s, "articles", id); w[store.FirstPublishedAtKey] != first {
		t.Fatalf("working copy = %v", w)
	}
	if len(seen) != 1 || seen[0] != first {
		t.Fatalf("hooks saw %v", seen)
	}

	// Publishing again moves _published_at only.
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Hello again"}); err != nil {
		t.Fatal(err)
	}
	again := mustPublish(t, ctx, s, "articles", id)
	if again[store.FirstPublishedAtKey] != first || !timeOf(t, again[store.PublishedAtKey]).After(timeOf(t, first)) {
		t.Fatalf("republish: %v", again)
	}

	// An unpublish keeps it on the working copy, and a later publish too.
	w, err := s.Unpublish(ctx, editor, "articles", id)
	if err != nil || w[store.FirstPublishedAtKey] != first || w[store.PublishedAtKey] != nil {
		t.Fatalf("unpublish = %v, %v", w, err)
	}
	back := mustPublish(t, ctx, s, "articles", id)
	if back[store.FirstPublishedAtKey] != first {
		t.Fatalf("publish after unpublish: %v", back)
	}
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got[store.FirstPublishedAtKey] != first {
		t.Fatalf("published read = %v, %v", got, err)
	}
	if len(seen) != 3 || seen[2] != first {
		t.Fatalf("hooks saw %v", seen)
	}

	// Version snapshots hold content, not what was true about publishing.
	history, _ := s.History(ctx, admin, "articles", id)
	if _, ok := history[0].Snapshot[store.FirstPublishedAtKey]; ok {
		t.Fatalf("snapshot = %v", history[0].Snapshot)
	}

	// Fields narrows the fields; the keys drafts add always come along.
	page, err := s.List(ctx, viewer, "articles", store.ListOptions{Fields: []string{"title"}})
	if err != nil || len(page.Items) != 1 || page.Items[0][store.FirstPublishedAtKey] != first {
		t.Fatalf("narrowed list = %v, %v", page.Items, err)
	}
}

func TestFirstPublishedAtComesBackFromHistoryAfterARestore(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	first := mustPublish(t, ctx, s, "articles", id)[store.FirstPublishedAtKey]
	if err := s.Delete(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	restored, err := s.Restore(ctx, editor, "articles", id, 1)
	if err != nil || restored[store.StatusKey] != store.StatusDraft {
		t.Fatalf("restore = %v, %v", restored, err)
	}
	// The first publish version, appended a moment after the publish.
	got := mustPublish(t, ctx, s, "articles", id)[store.FirstPublishedAtKey]
	if d := timeOf(t, got).Sub(timeOf(t, first)); d < 0 || d > time.Second {
		t.Fatalf("a restored record was first published %v, not %v", got, first)
	}
}

func TestFirstPublishedAtIsNotInput(t *testing.T) {
	ctx, s := setupDrafts(t)
	_, err := s.Create(ctx, editor, "articles", map[string]any{"title": "Hello", store.FirstPublishedAtKey: "2020-01-01T00:00:00Z"})
	assertInvalid(t, err, store.FirstPublishedAtKey, "The _first_published_at field does not exist in articles.")
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	_, err = s.Update(ctx, editor, "articles", id, map[string]any{store.FirstPublishedAtKey: nil})
	assertInvalid(t, err, store.FirstPublishedAtKey, "The _first_published_at field does not exist in articles.")
}

func TestRecordsSortAndFilterByFirstPublishedAt(t *testing.T) {
	ctx, s := setupDrafts(t)
	older := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Older"})["id"].(string)
	newer := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Newer"})["id"].(string)
	mustCreate(t, ctx, s, "articles", map[string]any{"title": "Never"})
	mustPublish(t, ctx, s, "articles", older)
	middle := mustPublish(t, ctx, s, "articles", newer)[store.FirstPublishedAtKey].(string)
	// Publishing the older one again makes it the last published, not the
	// first.
	if _, err := s.Update(ctx, editor, "articles", older, map[string]any{"body": "Fixed a typo"}); err != nil {
		t.Fatal(err)
	}
	mustPublish(t, ctx, s, "articles", older)

	ids := func(page store.Page) string {
		var out []string
		for _, r := range page.Items {
			out = append(out, r["title"].(string))
		}
		return strings.Join(out, ",")
	}
	list := func(opts store.ListOptions) string {
		t.Helper()
		page, err := s.List(ctx, editor, "articles", opts)
		if err != nil {
			t.Fatal(err)
		}
		return ids(page)
	}
	if got := list(store.ListOptions{Sort: "-" + store.FirstPublishedAtKey}); got != "Newer,Older" {
		t.Fatalf("newest first published first: %s", got)
	}
	if got := list(store.ListOptions{Sort: "-" + store.PublishedAtKey}); got != "Older,Newer" {
		t.Fatalf("newest published first: %s", got)
	}
	if got := list(store.ListOptions{Sort: store.FirstPublishedAtKey, Draft: true, Filters: []store.Filter{
		{Path: store.FirstPublishedAtKey, Op: "null", Values: []string{"false"}},
	}}); got != "Older,Newer" {
		t.Fatalf("working copies sort by it too: %s", got)
	}
	if got := list(store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "gte", Values: []string{middle}}}}); got != "Newer" {
		t.Fatalf("filter gte: %s", got)
	}
	if got := list(store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "lt", Values: []string{middle}}}}); got != "Older" {
		t.Fatalf("filter lt: %s", got)
	}
	if got := list(store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Values: []string{middle}}}}); got != "Newer" {
		t.Fatalf("filter eq: %s", got)
	}
	if got := list(store.ListOptions{Draft: true, Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "null", Values: []string{"true"}}}}); got != "Never" {
		t.Fatalf("never published: %s", got)
	}

	// Through a relation to a collection with drafts.
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	mustPublish(t, ctx, s, "authors", ada)
	if _, err := s.Update(ctx, editor, "articles", newer, map[string]any{"author": ada, "_publish": true}); err != nil {
		t.Fatal(err)
	}
	if got := list(store.ListOptions{Filters: []store.Filter{{Path: "author." + store.FirstPublishedAtKey, Op: "gte", Values: []string{middle}}}}); got != "Newer" {
		t.Fatalf("filter through a relation: %s", got)
	}

	// Mistakes.
	_, err := s.List(ctx, editor, "articles", store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "contains", Values: []string{"2026"}}}})
	assertInvalid(t, err, "filter[_first_published_at][contains]", "The contains operator cannot be used on _first_published_at, a system field. Use one of: eq, ne, lt, lte, gt, gte, null.")
	_, err = s.List(ctx, editor, "articles", store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "gt", Values: []string{"yesterday"}}}})
	assertInvalid(t, err, "filter[_first_published_at][gt]", "The value must be a date and time with a UTC offset, such as 2026-03-01T09:30:00Z.")
	_, err = s.List(ctx, editor, "tags", store.ListOptions{Sort: store.FirstPublishedAtKey})
	assertInvalid(t, err, "sort", "Records cannot be sorted by _first_published_at.")
	_, err = s.List(ctx, editor, "tags", store.ListOptions{Filters: []store.Filter{{Path: store.FirstPublishedAtKey, Op: "null", Values: []string{"true"}}}})
	assertInvalid(t, err, "filter[_first_published_at][null]", "Tags have no drafts, so they cannot be filtered by when they were first published.")
}

// A database made before _first_published_at gets it from history when it
// is migrated: the first publish version (or the publish itself, when it is
// the latest), or the record's creation for one published when drafts were
// turned on, which writes no version.
func TestFirstPublishedAtIsFilledInFromHistory(t *testing.T) {
	cs := draftCollections()
	cs[2].Drafts = false
	ctx, s := setupWith(t, cs, nil)
	live := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Live before drafts"})

	on := draftCollections()
	if err := mustPlan(t, ctx, on...).Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	s = newStore(t, on...)
	if got := draft(t, ctx, s, "articles", live["id"].(string))[store.FirstPublishedAtKey]; got != live[schema.CreatedAtKey] {
		t.Fatalf("turning drafts on: first published %v, created %v", got, live[schema.CreatedAtKey])
	}
	republished := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Republished"})["id"].(string)
	mustPublish(t, ctx, s, "articles", republished)
	mustPublish(t, ctx, s, "articles", republished) // nothing to publish: no version
	if _, err := s.Update(ctx, editor, "articles", republished, map[string]any{"title": "Republished again", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	unpublished := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Unpublished"})["id"].(string)
	mustPublish(t, ctx, s, "articles", unpublished)
	if _, err := s.Unpublish(ctx, editor, "articles", unpublished); err != nil {
		t.Fatal(err)
	}
	never := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Never"})["id"].(string)
	once := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Once"})["id"].(string)
	onceAt := mustPublish(t, ctx, s, "articles", once)[store.PublishedAtKey]

	firstPublish := func(id string) string {
		t.Helper()
		history, err := s.History(ctx, admin, "articles", id)
		if err != nil {
			t.Fatal(err)
		}
		var first string
		for _, v := range history {
			if v.Op == version.Published {
				first = v.CreatedAt.UTC().Format(time.RFC3339Nano)
			}
		}
		return first
	}
	want := map[string]any{
		live["id"].(string): live[schema.CreatedAtKey],
		republished:         firstPublish(republished),
		unpublished:         firstPublish(unpublished),
		never:               nil,
		// Published once: when that publish says, a moment before its
		// version, as a publish sets it now.
		once: onceAt,
	}

	// The database as it was before the column existed.
	err := lschema.WithoutForeignKeyConstraints(ctx, func(ctx context.Context) error {
		for _, table := range []string{"articles", "articles__published", "authors", "authors__published", "settings", "settings__published"} {
			if err := lschema.Alter(ctx, table, func(t *lschema.Blueprint) { t.DropColumn(store.FirstPublishedAtKey) }); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	plan := mustPlan(t, ctx, on...)
	for _, line := range []string{
		"[safe] Add column articles._first_published_at (when each record was first published), filled in from history for 4 record(s)",
		"[safe] Add column articles__published._first_published_at (when each record was first published), filled in from history for 3 record(s)",
		"[safe] Add column authors._first_published_at (when each record was first published), filled in from history for 0 record(s)",
	} {
		if !strings.Contains(plan.String(), line) {
			t.Errorf("plan is missing %q:\n%s", line, plan)
		}
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if again := mustPlan(t, ctx, on...); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}

	s = newStore(t, on...)
	for id, first := range want {
		w := draft(t, ctx, s, "articles", id)
		if got := w[store.FirstPublishedAtKey]; (got == nil) != (first == nil) || (got != nil && !timeOf(t, got).Equal(timeOf(t, first))) {
			t.Errorf("%s: working copy first published %v, want %v", w["title"], got, first)
		}
		if w[store.PublishedVersionKey] == nil {
			continue
		}
		p, err := s.Get(ctx, viewer, "articles", id)
		if err != nil {
			t.Fatal(err)
		}
		if got := p[store.FirstPublishedAtKey]; got == nil || !timeOf(t, got).Equal(timeOf(t, first)) {
			t.Errorf("%s: published copy first published %v, want %v", p["title"], got, first)
		}
	}
	// Publishing again keeps what history said.
	if _, err := s.Update(ctx, editor, "articles", unpublished, map[string]any{"_publish": true}); err != nil {
		t.Fatal(err)
	}
	if got := draft(t, ctx, s, "articles", unpublished)[store.FirstPublishedAtKey]; !timeOf(t, got).Equal(timeOf(t, want[unpublished])) {
		t.Fatalf("republished after the migration: %v, want %v", got, want[unpublished])
	}
}
