package store_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/panniercms/pannier/internal/store"
)

// These tests cover the reads of a live preview (ADR 0032): a working copy
// with an editor's unsaved values laid over it.

func TestGetPreviewWithoutValuesIsTheDraft(t *testing.T) {
	ctx, s := setupDrafts(t)
	ann := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ann"})
	tag := mustCreate(t, ctx, s, "tags", map[string]any{"name": "News"})
	a := mustCreate(t, ctx, s, "articles", map[string]any{
		"title": "Hello", "body": "Text", "author": ann["id"], "tags": []any{tag["id"]},
	})
	opts := store.ReadOptions{Draft: true, Expand: []string{"author", "tags"}}
	want, err := s.Get(ctx, editor, "articles", a["id"].(string), opts)
	if err != nil {
		t.Fatal(err)
	}
	got, skipped, err := s.GetPreview(ctx, editor, "articles", a["id"].(string), nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) > 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("preview without values\n got %#v\nwant %#v", got, want)
	}
	// The values as saved give the same record too: the overlay's shape
	// is a read's.
	same, _, err := s.GetPreview(ctx, editor, "articles", a["id"].(string), map[string]any{
		"title": "Hello", "body": "Text", "author": ann["id"], "tags": []any{tag["id"]},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(same, want) {
		t.Fatalf("preview with the saved values\n got %#v\nwant %#v", same, want)
	}
}

func TestGetPreviewLaysValuesOver(t *testing.T) {
	ctx, s := setupDrafts(t)
	ann := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ann"})
	bo := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Bo"})
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "body": "Text", "author": ann["id"]})
	id := a["id"].(string)
	opts := store.ReadOptions{Draft: true, Expand: []string{"author", "coauthors"}}

	got, skipped, err := s.GetPreview(ctx, editor, "articles", id, map[string]any{
		"title":     "  Hello again  ",
		"author":    bo["id"],
		"coauthors": []any{ann["id"], bo["id"]},
		"tags":      42,            // Not a list of IDs: keeps its saved value.
		"_status":   "published",   // System keys are ignored.
		"nope":      "not a field", // So are unknown keys.
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got["title"] != "Hello again" {
		t.Errorf("title %v, want it trimmed as a write would", got["title"])
	}
	if author, _ := got["author"].(store.Record); author == nil || author["name"] != "Bo" {
		t.Errorf("author %#v, want Bo expanded", got["author"])
	}
	if co, _ := got["coauthors"].([]store.Record); len(co) != 2 || co[1]["name"] != "Bo" {
		t.Errorf("coauthors %#v", got["coauthors"])
	}
	if !slices.Equal(skipped, []string{"tags"}) {
		t.Errorf("skipped %v, want [tags]", skipped)
	}
	if got["_status"] != store.StatusDraft {
		t.Errorf("status %v", got["_status"])
	}
	// Fields narrow the overlaid record as they narrow a read.
	narrow, _, err := s.GetPreview(ctx, editor, "articles", id, map[string]any{"title": "New", "body": "Changed"}, store.ReadOptions{Draft: true, Fields: []string{"title"}})
	if err != nil {
		t.Fatal(err)
	}
	if narrow["title"] != "New" || narrow["body"] != nil {
		t.Errorf("narrowed %#v", narrow)
	}
	// Nothing was written.
	if d := draft(t, ctx, s, "articles", id); d["title"] != "Hello" || d["author"] != ann["id"] {
		t.Errorf("the draft changed: %#v", d)
	}
	// A preview reads working copies only with the right to.
	if _, _, err := s.GetPreview(ctx, writer, "articles", id, nil, store.ReadOptions{Draft: true}); err == nil {
		t.Error("a writer without Read drafts previewed")
	}
	if _, _, err := s.GetPreview(ctx, editor, "articles", "not-an-id", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
}

// The page layout (ADR 0032, phase 3) reorders and adds blocks, which the
// preview shows before a save: a list is laid over like any other field,
// and the saved items give the draft read.
func TestGetPreviewLaysListsOver(t *testing.T) {
	ctx, s, _ := setupLists(t, true)
	page := createAs(t, ctx, s, "pages", map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "One"},
			map[string]any{"_type": "hero", "heading": "Two"},
		},
	})
	id := page["id"].(string)
	opts := store.ReadOptions{Draft: true}
	want, err := s.Get(ctx, admin, "pages", id, opts)
	if err != nil {
		t.Fatal(err)
	}
	saved := items(t, want["sections"])
	asInput := func(list []map[string]any) []any {
		out := make([]any, len(list))
		for i, it := range list {
			out[i] = it
		}
		return out
	}

	same, skipped, err := s.GetPreview(ctx, admin, "pages", id, map[string]any{"sections": asInput(saved)}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) > 0 || !reflect.DeepEqual(same, want) {
		t.Fatalf("preview with the saved items\n got %#v\nwant %#v", same, want)
	}

	moved := []any{
		saved[1],
		map[string]any{"_key": "newOne01", "_type": "hero", "heading": "Added"},
		saved[0],
	}
	got, skipped, err := s.GetPreview(ctx, admin, "pages", id, map[string]any{"sections": moved}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) > 0 {
		t.Fatalf("skipped %v", skipped)
	}
	var headings []any
	for _, it := range items(t, got["sections"]) {
		headings = append(headings, it["heading"])
	}
	if !reflect.DeepEqual(headings, []any{"Two", "Added", "One"}) {
		t.Errorf("headings %v, want Two, Added, One", headings)
	}

	// A list that does not normalise keeps its saved items.
	_, skipped, err = s.GetPreview(ctx, admin, "pages", id, map[string]any{
		"sections": []any{map[string]any{"_type": "quote"}},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(skipped, []string{"sections"}) {
		t.Errorf("skipped %v, want [sections]", skipped)
	}
}
