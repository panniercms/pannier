package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Expanding through blocks whose types do not all have a path's fields, and
// three relations deep (ADR 0055, section 6).

func expandPathCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "photos", Fields: []*schema.Field{schema.Text("title"), schema.Media("image")}},
		{Name: "rooms", Fields: []*schema.Field{
			schema.Text("name"),
			schema.Relation("photo", "photos"),
			schema.Relation("next", "rooms"),
		}},
		{Name: "bookings", Fields: []*schema.Field{schema.Text("guest"), schema.Relation("room", "rooms")}},
		{Name: "pages", Fields: []*schema.Field{
			schema.Text("title"),
			// The first block type's items have no image, so a path that
			// follows the first one only finds none.
			schema.Blocks("sections", []*schema.Block{
				{Name: "quotes", Fields: []*schema.Field{schema.Group("items", []*schema.Field{schema.Text("quote")})}},
				{Name: "gallery", Fields: []*schema.Field{schema.Group("items", []*schema.Field{schema.Media("image"), schema.Text("caption")})}},
			}),
		}},
		{Name: "posts", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Blocks("sections", []*schema.Block{
				{Name: "pictures", Fields: []*schema.Field{schema.Group("items", []*schema.Field{schema.Media("image")})}},
				{Name: "suites", Fields: []*schema.Field{schema.Group("items", []*schema.Field{schema.Relation("image", "rooms")})}},
			}),
		}},
	}
}

func expandErrors(t *testing.T, err error) []string {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want an InvalidError", err)
	}
	return invalid.Errors.Messages("expand")
}

func TestExpandFollowsEveryBlockType(t *testing.T) {
	ctx, s := setupWith(t, expandPathCollections(), []store.Option{
		store.WithMedia(store.MediaOptions{Disk: &memoryDisk{files: map[string][]byte{}}, DiskName: "memory", MaxSize: 1 << 20}),
	})
	image := upload(t, ctx, s, "sea.png", "image/png", "png")
	page := createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "quotes", "items": []any{map[string]any{"quote": "Blue."}}},
		map[string]any{"_type": "gallery", "items": []any{map[string]any{"image": image, "caption": "Sea"}}},
	}})

	got, err := s.Get(ctx, admin, "pages", page["id"].(string), store.ReadOptions{Expand: []string{"sections.items.image"}})
	if err != nil {
		t.Fatal(err)
	}
	sections := items(t, got["sections"])
	if quote := items(t, sections[0]["items"])[0]; quote["quote"] != "Blue." || quote["image"] != nil {
		t.Fatalf("an item without an image expands nothing: %v", quote)
	}
	if img, ok := items(t, sections[1]["items"])[0]["image"].(store.Record); !ok || img["id"] != image {
		t.Fatalf("gallery image = %v", sections[1]["items"])
	}

	// A path no block type has is refused.
	_, err = s.Get(ctx, admin, "pages", page["id"].(string), store.ReadOptions{Expand: []string{"sections.items.nothing"}})
	if want := "There is no field nothing in the items of sections.items."; !slices.Contains(expandErrors(t, err), want) {
		t.Fatalf("expand errors %v lack %q", expandErrors(t, err), want)
	}

	// Block types whose fields of that name point at different things.
	post := createAs(t, ctx, s, "posts", map[string]any{"title": "Post"})
	_, err = s.Get(ctx, admin, "posts", post["id"].(string), store.ReadOptions{Expand: []string{"sections.items.image"}})
	if want := "sections.items.image means different things in different block types, so it cannot be expanded. Rename one of them."; !slices.Contains(expandErrors(t, err), want) {
		t.Fatalf("expand errors %v lack %q", expandErrors(t, err), want)
	}
}

func TestExpandThreeDeep(t *testing.T) {
	ctx, s := setupWith(t, expandPathCollections(), []store.Option{
		store.WithMedia(store.MediaOptions{Disk: &memoryDisk{files: map[string][]byte{}}, DiskName: "memory", MaxSize: 1 << 20}),
	})
	image := upload(t, ctx, s, "sea.png", "image/png", "png")
	photo := createAs(t, ctx, s, "photos", map[string]any{"title": "Sea view", "image": image})
	room := createAs(t, ctx, s, "rooms", map[string]any{"name": "Sea", "photo": photo["id"]})
	booking := createAs(t, ctx, s, "bookings", map[string]any{"guest": "Ada", "room": room["id"]})

	got, err := s.Get(ctx, admin, "bookings", booking["id"].(string), store.ReadOptions{Expand: []string{"room.photo.image"}})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := got["room"].(store.Record)
	p, _ := r["photo"].(store.Record)
	if img, ok := p["image"].(store.Record); !ok || img["id"] != image {
		t.Fatalf("room.photo.image = %v", got["room"])
	}

	_, err = s.Get(ctx, admin, "bookings", booking["id"].(string), store.ReadOptions{Expand: []string{"room.next.photo.image"}})
	if want := "room.next.photo.image goes too deep: expand follows at most 3 fields, such as author.avatar."; !slices.Contains(expandErrors(t, err), want) {
		t.Fatalf("expand errors %v lack %q", expandErrors(t, err), want)
	}
}
