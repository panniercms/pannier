package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

func singleCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "settings", Label: "Site settings", Single: true, Fields: []*schema.Field{
			schema.Text("site_name", schema.Required),
			schema.Text("tagline"),
		}},
		{Name: "pages", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Relation("settings", "settings"),
		}},
	}
}

func assertSecondRefused(t *testing.T, err error) {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want a validation error", err)
	}
	if got := invalid.Errors.Messages(schema.CollectionKey); len(got) != 1 || got[0] != "Site settings already exists. Change it instead." {
		t.Fatalf("got errors %v", invalid.Errors)
	}
}

func TestSingleCollectionHoldsOneRecord(t *testing.T) {
	ctx, s := setup(t, singleCollections()...)
	first, err := s.Create(ctx, admin, "settings", map[string]any{"site_name": "Pannier"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(ctx, admin, "settings", map[string]any{"site_name": "Another"})
	assertSecondRefused(t, err)

	page, err := s.List(ctx, admin, "settings", store.ListOptions{})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0]["id"] != first["id"] {
		t.Fatalf("got %+v, %v", page, err)
	}
	// It is changed like any record, and relations may point at it.
	id := first["id"].(string)
	if _, err := s.Update(ctx, editor, "settings", id, map[string]any{"tagline": "Content, versioned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Home", "settings": id}); err != nil {
		t.Fatal(err)
	}
}

// Deleting is a hard delete with the history kept, so a new record may be
// created afterwards; the deleted one then cannot be restored beside it.
func TestSingleCollectionAfterDelete(t *testing.T) {
	ctx, s := setup(t, singleCollections()...)
	old, _ := s.Create(ctx, admin, "settings", map[string]any{"site_name": "Old"})
	oldID := old["id"].(string)
	if err := s.Delete(ctx, admin, "settings", oldID); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Create(ctx, admin, "settings", map[string]any{"site_name": "New"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.Restore(ctx, admin, "settings", oldID, 1)
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || conflict.Message != "Site settings already exists and holds only one record. Change it instead, or delete it before restoring this one." {
		t.Fatalf("got %v", err)
	}

	if err := s.Delete(ctx, admin, "settings", fresh["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, admin, "settings", oldID, 1); err != nil {
		t.Fatal(err)
	}
	page, _ := s.List(ctx, admin, "settings", store.ListOptions{})
	if page.Total != 1 || page.Items[0]["id"] != oldID {
		t.Fatalf("got %+v", page)
	}
}

// Creates that overlap must not both find the collection empty. A hook
// holds each write open for a moment, so without a lock every create would
// pass the check before any of them inserts.
func TestSingleCollectionRefusesConcurrentCreates(t *testing.T) {
	slow := store.WithHooks("settings", store.Hooks{BeforeWrite: func(ctx context.Context, e *store.Event) error {
		time.Sleep(20 * time.Millisecond)
		return nil
	}})
	ctx, s := setupWith(t, singleCollections(), []store.Option{slow})

	const n = 5
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, errs[i] = s.Create(ctx, admin, "settings", map[string]any{"site_name": "Pannier"})
		})
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
		} else {
			assertSecondRefused(t, err)
		}
	}
	page, _ := s.List(ctx, admin, "settings", store.ListOptions{})
	if created != 1 || page.Total != 1 {
		t.Fatalf("created %d, total %d", created, page.Total)
	}
}
