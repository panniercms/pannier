package store_test

import (
	"errors"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// MinItems and MaxItems on a many-to-many field (ADR 0055, section 5):
// counted without duplicates, with the messages lists use.
func TestRelationsItemLimits(t *testing.T) {
	ctx, s := setup(t,
		&schema.Collection{Name: "rooms", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		&schema.Collection{Name: "pages", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Relations("featured", "rooms", schema.MaxItems(2)),
			schema.Relations("pair", "rooms", schema.MinItems(2)),
			schema.Relations("any", "rooms"),
		}},
	)
	var rooms []string
	for _, name := range []string{"Sea", "Garden", "Loft"} {
		r, err := s.Create(ctx, admin, "rooms", map[string]any{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		rooms = append(rooms, r["id"].(string))
	}

	refused := func(values map[string]any, field, message string) {
		t.Helper()
		_, err := s.Create(ctx, admin, "pages", values)
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || invalid.StatusCode() != 422 {
			t.Fatalf("%v: err = %v", values, err)
		}
		if got := invalid.Errors.Messages(field); len(got) != 1 || got[0] != message {
			t.Fatalf("%s: %v", field, invalid.Errors)
		}
	}
	refused(map[string]any{"title": "Over", "featured": rooms}, "featured", "The featured field may hold at most 2 items.")
	refused(map[string]any{"title": "Under", "pair": rooms[:1]}, "pair", "The pair field needs at least 2 items.")

	// Duplicates count once; an empty list is not under MinItems; no
	// limit without one.
	p, err := s.Create(ctx, admin, "pages", map[string]any{
		"title": "Fine", "featured": []any{rooms[0], rooms[1], rooms[0]}, "pair": []any{}, "any": rooms,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := values(p["featured"]); len(got) != 2 {
		t.Fatalf("featured = %v", got)
	}
	// An update is checked too.
	_, err = s.Update(ctx, admin, "pages", p["id"].(string), map[string]any{"featured": rooms})
	if invalid := new(store.InvalidError); !errors.As(err, &invalid) || invalid.Errors.Messages("featured") == nil {
		t.Fatalf("update over the limit: %v", err)
	}
}

func TestRelationsItemLimitsAreChecked(t *testing.T) {
	for _, f := range []*schema.Field{
		schema.Relations("featured", "rooms", schema.MaxItems(-1)),
		schema.Relations("featured", "rooms", schema.MinItems(3), schema.MaxItems(2)),
	} {
		_, err := schema.NewRegistry(
			&schema.Collection{Name: "rooms", Fields: []*schema.Field{schema.Text("name")}},
			&schema.Collection{Name: "pages", Fields: []*schema.Field{f}},
		)
		if err == nil {
			t.Fatalf("%d to %d was accepted", f.MinItems, f.MaxItems)
		}
	}
}
