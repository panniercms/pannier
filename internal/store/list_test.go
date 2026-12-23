package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Groups and blocks (ADR 0025).

var (
	heroBlock = &schema.Block{Name: "hero", Fields: []*schema.Field{
		schema.Text("heading", schema.Required),
		schema.Media("image", schema.Accept("image/*")),
	}}
	galleryBlock = &schema.Block{Name: "gallery", Fields: []*schema.Field{
		schema.Group("images", []*schema.Field{schema.Media("image", schema.Required), schema.Text("caption")}),
	}}
	featuredBlock = &schema.Block{Name: "featured", Fields: []*schema.Field{
		schema.Relations("articles", "articles"),
		schema.Relation("author", "authors"),
	}}
)

// listCollections returns authors, articles and pages built from blocks
// with an FAQ. drafts turns on drafts for authors and pages.
func listCollections(drafts bool) []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Singular: "Author", Drafts: drafts, Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title", schema.Required), schema.Relation("author", "authors")}},
		{Name: "pages", Singular: "Page", Drafts: drafts, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Blocks("sections", []*schema.Block{heroBlock, galleryBlock, featuredBlock}),
			schema.Group("faq", []*schema.Field{
				schema.Text("question", schema.Required),
				schema.RichText("answer"),
				schema.Integer("position"),
				schema.Decimal("price", 2),
			}),
		}},
	}
}

func setupLists(t *testing.T, drafts bool) (context.Context, *store.Store, *memoryDisk) {
	t.Helper()
	disk := &memoryDisk{files: map[string][]byte{}}
	ctx, s := setupWith(t, listCollections(drafts), []store.Option{
		store.WithMedia(store.MediaOptions{Disk: disk, DiskName: "memory", MaxSize: 1 << 20}),
	})
	return ctx, s, disk
}

func createAs(t *testing.T, ctx context.Context, s *store.Store, collection string, input map[string]any) store.Record {
	t.Helper()
	r, err := s.Create(ctx, admin, collection, input)
	if err != nil {
		t.Fatalf("create %s: %v", collection, err)
	}
	return r
}

func upload(t *testing.T, ctx context.Context, s *store.Store, name, contentType, ext string) string {
	t.Helper()
	data := []byte("%PDF-1.4")
	if contentType == "image/png" {
		data = pngBytes(t, 4, 3)
	}
	item, err := s.UploadMedia(ctx, admin, file(name, contentType, ext, data), nil)
	if err != nil {
		t.Fatal(err)
	}
	return item["id"].(string)
}

func items(t *testing.T, v any) []map[string]any {
	t.Helper()
	list, ok := v.([]map[string]any)
	if !ok {
		t.Fatalf("got %T %v, want a list of items", v, v)
	}
	return list
}

func invalidAt(t *testing.T, err error) map[string]string {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want a validation error", err)
	}
	out := map[string]string{}
	for path, messages := range invalid.Errors.All() {
		out[path] = messages[0]
	}
	return out
}

func TestListsAreStoredAndVersionedWhole(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	image := upload(t, ctx, s, "spring.png", "image/png", "png")
	page := createAs(t, ctx, s, "pages", map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Spring menu", "image": image},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": image, "caption": "Asparagus"}}},
		},
		"faq": []any{map[string]any{"question": "Open?", "answer": "Daily.", "position": 2, "price": "4.5"}},
	})
	id := page["id"].(string)

	sections := items(t, page["sections"])
	if len(sections) != 2 || sections[0]["_type"] != "hero" || sections[0]["heading"] != "Spring menu" || sections[0]["image"] != image {
		t.Fatalf("sections = %v", sections)
	}
	images := items(t, sections[1]["images"])
	if len(images) != 1 || images[0]["caption"] != "Asparagus" || images[0]["_key"] == nil {
		t.Fatalf("images = %v", images)
	}
	faq := items(t, page["faq"])
	if faq[0]["position"] != int64(2) || faq[0]["price"] != "4.50" {
		t.Fatalf("faq = %v", faq)
	}
	if _, ok := faq[0]["answer"].(*richtext.Node); !ok {
		t.Fatalf("answer = %T", faq[0]["answer"])
	}

	// Saving the list as it was read changes nothing.
	same, err := s.Update(ctx, admin, "pages", id, map[string]any{"sections": page["sections"], "faq": page["faq"]})
	if err != nil || same["_version"] != int64(1) {
		t.Fatalf("a no-op save wrote version %v: %v", same["_version"], err)
	}

	// Moving an item is a change of the whole list; keys stay with items.
	key0, key1 := sections[0]["_key"], sections[1]["_key"]
	moved, err := s.Update(ctx, admin, "pages", id, map[string]any{"sections": []any{sections[1], sections[0]}})
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, moved["sections"]); got[0]["_key"] != key1 || got[1]["_key"] != key0 {
		t.Fatalf("moved = %v", got)
	}
	history, _ := s.History(ctx, admin, "pages", id)
	if len(history) != 2 || strings.Join(history[0].Changed, ",") != "sections" {
		t.Fatalf("history = %+v", history)
	}

	// An old version reads as the record did, items decoded.
	v1, err := s.GetVersion(ctx, admin, "pages", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, v1["sections"]); got[0]["_key"] != key0 {
		t.Fatalf("version 1 = %v", got)
	}
	if got := items(t, v1["faq"]); got[0]["position"] != int64(2) {
		t.Fatalf("version 1 faq = %v", got)
	}

	// Restore brings the whole list back.
	restored, err := s.Restore(ctx, admin, "pages", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, restored["sections"]); got[0]["_key"] != key0 || got[1]["_key"] != key1 {
		t.Fatalf("restored = %v", got)
	}

	// Emptying a list stores no value and reads as an empty list.
	empty, err := s.Update(ctx, admin, "pages", id, map[string]any{"faq": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, empty["faq"]); len(got) != 0 {
		t.Fatalf("faq = %v", got)
	}
	n, err := db.Table("pages").WhereNull("faq").Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("stored empty list: %d %v", n, err)
	}
}

func TestListsCheckReferencesInsideItems(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	pdf := upload(t, ctx, s, "menu.pdf", "application/pdf", "pdf")
	author := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	missing := "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"

	_, err := s.Create(ctx, admin, "pages", map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Menu", "image": pdf},
			map[string]any{"_type": "featured", "articles": []any{missing}, "author": author["id"]},
			map[string]any{"_type": "featured", "author": missing},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": missing}}},
		},
	})
	got := invalidAt(t, err)
	want := map[string]string{
		"sections.0.image":          "The image field takes images, not application/pdf.",
		"sections.1.articles":       "Some of the chosen articles no longer exist in articles.",
		"sections.2.author":         "The selected author does not exist in authors.",
		"sections.3.images.0.image": "The selected image is not in the media library.",
	}
	for path, message := range want {
		if got[path] != message {
			t.Errorf("%s: got %q, want %q", path, got[path], message)
		}
	}
	if len(got) != len(want) {
		t.Errorf("errors = %v", got)
	}

	// Problems found by validation and by the database come together.
	_, err = s.Create(ctx, admin, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero"},
		map[string]any{"_type": "featured", "author": missing},
	}})
	got = invalidAt(t, err)
	if got["sections.0.heading"] == "" || got["sections.1.author"] == "" {
		t.Fatalf("errors = %v", got)
	}
}

func TestDeleteRefusedWhileUsedInsideItems(t *testing.T) {
	ctx, s, disk := setupLists(t, false)
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	author := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	authorID := author["id"].(string)
	var pages []string
	for range 2 {
		p := createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
			map[string]any{"_type": "featured", "author": authorID},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": image}, map[string]any{"image": image}}},
		}})
		pages = append(pages, p["id"].(string))
	}

	var conflict *store.ConflictError
	err := s.DeleteMedia(ctx, admin, image)
	if !errors.As(err, &conflict) || conflict.Message != "This file is still used by 2 records in Pages. Change or delete those first." {
		t.Fatalf("delete media: %v", err)
	}
	err = s.Delete(ctx, admin, "authors", authorID)
	if !errors.As(err, &conflict) || conflict.Message != "This author is still used by 2 records in Pages. Change or delete those first." {
		t.Fatalf("delete author: %v", err)
	}

	// Taking the references out of one page and deleting the other frees them.
	if _, err := s.Update(ctx, admin, "pages", pages[0], map[string]any{"sections": nil}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, admin, "pages", pages[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, admin, "authors", authorID); err != nil {
		t.Fatalf("delete author: %v", err)
	}
	if err := s.DeleteMedia(ctx, admin, image); err != nil || disk.count() != 0 {
		t.Fatalf("delete media: %v, %d files left", err, disk.count())
	}

	// Restoring the deleted page indexes its references again; the author
	// is gone, so the restore is refused.
	_, err = s.Restore(ctx, admin, "pages", pages[1], 1)
	if got := invalidAt(t, err); got["sections.0.author"] == "" {
		t.Fatalf("restore: %v", got)
	}
}

func TestRebuildReferences(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	ada := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero", "heading": "Hi", "image": image},
		map[string]any{"_type": "featured", "author": ada["id"]},
	}})
	// An index emptied behind Pannier's back (a program that wrote the
	// tables directly) misses the uses until it is rebuilt.
	if _, err := db.Table(store.ReferencesTable).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := store.RebuildReferences(ctx, s.Registry())
	if err != nil || n != 2 {
		t.Fatalf("rebuilt %d references: %v", n, err)
	}
	var conflict *store.ConflictError
	if err := s.DeleteMedia(ctx, admin, image); !errors.As(err, &conflict) {
		t.Fatalf("after rebuilding, the file is in use: %v", err)
	}
	if err := s.Delete(ctx, admin, "authors", ada["id"].(string)); !errors.As(err, &conflict) {
		t.Fatalf("after rebuilding, the author is in use: %v", err)
	}
}

func TestExpandThroughItems(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	ada := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	hello := createAs(t, ctx, s, "articles", map[string]any{"title": "Hello", "author": ada["id"]})
	page := createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero", "heading": "Hi", "image": image},
		map[string]any{"_type": "featured", "articles": []any{hello["id"]}, "author": ada["id"]},
		map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": image}}},
		map[string]any{"_type": "hero", "heading": "No image"},
	}})
	id := page["id"].(string)

	got, err := s.Get(ctx, viewer, "pages", id, store.ReadOptions{
		Expand: []string{"sections.image", "sections.articles.author", "sections.images.image"},
		Fields: []string{"title", "sections"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sections := items(t, got["sections"])
	if img, ok := sections[0]["image"].(store.Record); !ok || img["url"] != "https://cdn.test/media/"+image+".png" {
		t.Fatalf("hero image = %v", sections[0]["image"])
	}
	articles, ok := sections[1]["articles"].([]store.Record)
	if !ok || len(articles) != 1 || articles[0]["title"] != "Hello" {
		t.Fatalf("articles = %v", sections[1]["articles"])
	}
	if author, ok := articles[0]["author"].(store.Record); !ok || author["name"] != "Ada" {
		t.Fatalf("article author = %v", articles[0]["author"])
	}
	if sections[1]["author"] != ada["id"] {
		t.Fatalf("an author not asked for stays an ID: %v", sections[1]["author"])
	}
	if img, ok := items(t, sections[2]["images"])[0]["image"].(store.Record); !ok || img["id"] != image {
		t.Fatalf("gallery image = %v", sections[2]["images"])
	}
	if sections[3]["image"] != nil {
		t.Fatalf("an empty image expands to nil: %v", sections[3]["image"])
	}
	if _, ok := got["faq"]; ok {
		t.Fatalf("fields left faq in: %v", got)
	}

	// The list is not a hop, so these go too deep or name nothing.
	_, err = s.Get(ctx, viewer, "pages", id, store.ReadOptions{Expand: []string{"sections", "sections.heading", "sections.nothing", "sections.articles.author.name.x"}})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	for _, want := range []string{
		"sections is a list of items. Name a field inside them, such as sections.image.",
		"sections.heading is a text field. Only relation, many-to-many, media and link fields can be expanded.",
		"There is no field nothing in the items of sections.",
		"sections.articles.author.name.x goes too deep: expand follows at most 3 fields, such as author.avatar.",
	} {
		if !slices.Contains(invalid.Errors.Messages("expand"), want) {
			t.Errorf("expand errors %v lack %q", invalid.Errors.Messages("expand"), want)
		}
	}
	_, err = s.Get(ctx, viewer, "pages", id, store.ReadOptions{Expand: []string{"sections.image"}, Fields: []string{"sections.image.url"}})
	if !errors.As(err, &invalid) || !strings.Contains(strings.Join(invalid.Errors.Messages("fields"), " "), "fields chooses the whole list") {
		t.Fatalf("fields inside items: %v", err)
	}
}

func TestFilterListsOnlyByNull(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	createAs(t, ctx, s, "pages", map[string]any{"title": "Empty"})
	createAs(t, ctx, s, "pages", map[string]any{"title": "Full", "faq": []any{map[string]any{"question": "Q"}}})

	for value, want := range map[string]string{"true": "Empty", "false": "Full"} {
		page, err := s.List(ctx, viewer, "pages", store.ListOptions{Filters: []store.Filter{{Path: "faq", Op: "null", Values: []string{value}}}})
		if err != nil || len(page.Items) != 1 || page.Items[0]["title"] != want {
			t.Fatalf("null=%s: %v %v", value, page.Items, err)
		}
	}
	_, err := s.List(ctx, viewer, "pages", store.ListOptions{
		Filters: []store.Filter{{Path: "faq", Values: []string{"x"}}, {Path: "faq.question", Values: []string{"Q"}}},
		Sort:    "faq",
	})
	got := invalidAt(t, err)
	for path, want := range map[string]string{
		"filter[faq]":          "The eq operator cannot be used on faq, a group field. Use one of: null.",
		"filter[faq.question]": "Records cannot be filtered by what is inside the items of faq; only filter[faq][null] works on a list.",
		"sort":                 "Records cannot be sorted by faq.",
	} {
		if got[path] != want {
			t.Errorf("%s: got %q, want %q", path, got[path], want)
		}
	}
}

func TestListsWithDrafts(t *testing.T) {
	ctx, s, _ := setupLists(t, true)
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	ada := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	adaID := ada["id"].(string)

	// A draft may hold half-written items; publishing checks them.
	page := createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero", "image": image},
		map[string]any{"_type": "featured", "author": adaID},
	}})
	id := page["id"].(string)
	_, err := s.Publish(ctx, admin, "pages", id, store.PublishOptions{})
	if got := invalidAt(t, err); got["sections.0.heading"] != "The heading field is required." {
		t.Fatalf("publish: %v", got)
	}

	// The author inside the items is not published, so it is offered.
	links, err := s.UnpublishedLinks(ctx, admin, "pages", id)
	if err != nil || len(links) != 1 || links[0].Field != "sections.author" || links[0].ID != adaID || links[0].Title != "Ada" {
		t.Fatalf("unpublished links = %+v, %v", links, err)
	}

	sections := items(t, page["sections"])
	sections[0]["heading"] = "Spring"
	if _, err := s.Update(ctx, admin, "pages", id, map[string]any{"sections": sections, "_publish": true}); err != nil {
		t.Fatal(err)
	}

	// The published copy holds the list; the unpublished author reads as
	// empty there, also when expanded.
	pub, err := s.Get(ctx, viewer, "pages", id)
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, pub["sections"]); got[0]["heading"] != "Spring" || got[1]["author"] != nil {
		t.Fatalf("published sections = %v", got)
	}
	pub, err = s.Get(ctx, viewer, "pages", id, store.ReadOptions{Expand: []string{"sections.author"}})
	if err != nil || items(t, pub["sections"])[1]["author"] != nil {
		t.Fatalf("expanded: %v %v", pub, err)
	}
	draft, err := s.Get(ctx, admin, "pages", id, store.ReadOptions{Draft: true})
	if err != nil || items(t, draft["sections"])[1]["author"] != adaID {
		t.Fatalf("a draft read shows the link: %v %v", draft, err)
	}
	if _, err := s.Publish(ctx, admin, "authors", adaID, store.PublishOptions{}); err != nil {
		t.Fatal(err)
	}
	pub, _ = s.Get(ctx, viewer, "pages", id, store.ReadOptions{Expand: []string{"sections.author"}})
	if author, ok := items(t, pub["sections"])[1]["author"].(store.Record); !ok || author["name"] != "Ada" {
		t.Fatalf("published author = %v", items(t, pub["sections"])[1]["author"])
	}

	// The published copy keeps the file in use after the draft drops it.
	if _, err := s.Update(ctx, admin, "pages", id, map[string]any{"sections": nil}); err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if err := s.DeleteMedia(ctx, admin, image); !errors.As(err, &conflict) || !strings.Contains(conflict.Message, "1 published record in Pages") {
		t.Fatalf("delete media: %v", err)
	}
	if _, err := s.Unpublish(ctx, admin, "pages", id); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMedia(ctx, admin, image); err != nil {
		t.Fatalf("delete media after unpublishing: %v", err)
	}
}
