package tests

import (
	"bytes"
	"image"
	pngenc "image/png"
	"slices"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Groups and blocks through the API and the admin (ADR 0025).

func newListsClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	hero := &schema.Block{Name: "hero", Preview: "previews/hero.svg", Fields: []*schema.Field{
		schema.Text("heading", schema.Required),
		schema.Media("image", schema.Accept("image/*")),
	}}
	featured := &schema.Block{Name: "featured", Label: "Featured articles", Fields: []*schema.Field{
		schema.Relations("articles", "articles"),
	}}
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "pages", Singular: "Page", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Blocks("sections", []*schema.Block{hero, featured}, schema.MaxItems(10)),
			schema.Group("faq", []*schema.Field{schema.Text("question", schema.Required), schema.RichText("answer")}, schema.Label("FAQ")),
		}})
	})
	return client
}

func TestAPIGroupsAndBlocks(t *testing.T) {
	c := newListsClient(t)
	api := c.WithToken(testkit.Token(t, c, "ada@example.com", "admin"))

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	imageID := api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "dot.png", Content: png.Bytes()}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	articleID := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)

	// Problems inside items are keyed by their path.
	res := api.PostJSON("/api/v1/pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero"},
		map[string]any{"_type": "nope"},
	}}).AssertUnprocessable()
	errs := res.JSON[map[string]any]()["errors"].(map[string]any)
	if first(errs["sections.0.heading"]) != "The heading field is required." ||
		first(errs["sections.1._type"]) != "Each item of the sections field needs a _type: one of hero, featured." {
		t.Fatalf("errors = %v", errs)
	}

	page := api.PostJSON("/api/v1/pages", map[string]any{"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Spring menu", "image": imageID},
			map[string]any{"_type": "featured", "articles": []any{articleID}},
		},
		"faq": []any{map[string]any{"question": "Open?", "answer": "Daily."}},
	}).AssertCreated().JSON[map[string]any]()
	id := page["id"].(string)
	sections := page["sections"].([]any)
	hero := sections[0].(map[string]any)
	key, _ := hero["_key"].(string)
	if key == "" || hero["_type"] != "hero" || hero["image"] != imageID {
		t.Fatalf("hero = %v", hero)
	}
	if answer := page["faq"].([]any)[0].(map[string]any)["answer"].(map[string]any); answer["type"] != "doc" {
		t.Fatalf("answer = %v", answer)
	}

	// A save keeps the keys it is sent.
	hero["heading"] = "Summer menu"
	updated := api.PatchJSON("/api/v1/pages/"+id, map[string]any{"sections": sections, "_version": 1}).AssertOK().JSON[map[string]any]()
	if got := updated["sections"].([]any)[0].(map[string]any); got["_key"] != key || got["heading"] != "Summer menu" {
		t.Fatalf("updated = %v", got)
	}
	versions := api.GetJSON("/api/v1/pages/" + id + "/versions").AssertOK().JSON[map[string]any]()
	if latest := versions["data"].([]any)[0].(map[string]any); !slices.Equal(anyStrings(latest["changed"]), []string{"sections"}) {
		t.Fatalf("latest version = %v", latest)
	}

	// Expanding goes through items without counting them as a hop.
	expanded := api.GetJSON("/api/v1/pages/" + id + "?expand=sections.image,sections.articles&fields=title,sections").AssertOK().JSON[map[string]any]()
	items := expanded["sections"].([]any)
	if img := items[0].(map[string]any)["image"].(map[string]any); img["id"] != imageID || img["url"] == nil {
		t.Fatalf("image = %v", img)
	}
	if arts := items[1].(map[string]any)["articles"].([]any); arts[0].(map[string]any)["title"] != "Hello" {
		t.Fatalf("articles = %v", arts)
	}
	if _, ok := expanded["faq"]; ok {
		t.Fatalf("fields kept faq: %v", expanded)
	}

	// Lists are filtered only by whether they have items.
	api.GetJSON("/api/v1/pages?filter[faq][null]=false").AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/pages?filter[faq][null]=true").AssertOK().AssertJSONCount("data", 0)
	res = api.GetJSON("/api/v1/pages?filter[faq.question]=Open%3F").AssertUnprocessable()
	if first(res.JSON[map[string]any]()["errors"].(map[string]any)["filter[faq.question]"]) == "" {
		t.Fatalf("a filter inside items should be refused")
	}

	// A file used inside a block is in use; so is an article.
	api.DeleteJSON("/api/v1/media/"+imageID).AssertConflict().
		AssertJSONPath("message", "This file is still used by 1 record in Pages. Change or delete those first.")
	api.DeleteJSON("/api/v1/articles/"+articleID).AssertConflict().
		AssertJSONPath("message", "This article is still used by 1 record in Pages. Change or delete those first.")

	// The index can be rebuilt from the records.
	c.Command("pannier:references --rebuild").AssertSuccessful().AssertErrorOutputContains("2 references")

	// The OpenAPI document describes each block once.
	doc := api.GetJSON("/api/v1/openapi.json").AssertOK().JSON[map[string]any]()
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, name := range []string{"HeroBlock", "HeroBlockInput", "FeaturedBlock", "FeaturedBlockInput"} {
		if schemas[name] == nil {
			t.Errorf("no %s schema", name)
		}
	}
}

func TestAdminDescribesGroupsAndBlocks(t *testing.T) {
	client := newListsClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	client.Get("/admin/collections/pages/new").AssertOK().AssertInertia("Document").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.1.name", "sections").
			Equals("collection.fields.1.kind", "blocks").
			Equals("collection.fields.1.maxItems", float64(10)).
			Equals("collection.fields.1.blocks.0.name", "hero").
			Equals("collection.fields.1.blocks.0.label", "Hero").
			Equals("collection.fields.1.blocks.0.preview", "/previews/hero.svg").
			Equals("collection.fields.1.blocks.1.preview", "").
			Equals("collection.fields.1.blocks.0.fields.0.name", "heading").
			Equals("collection.fields.1.blocks.0.fields.0.required", true).
			Equals("collection.fields.1.blocks.0.fields.1.accept.0", "image/*").
			Equals("collection.fields.1.blocks.1.label", "Featured articles").
			Equals("collection.fields.2.kind", "group").
			Equals("collection.fields.2.label", "FAQ").
			Equals("collection.fields.2.maxItems", float64(100)).
			Equals("collection.fields.2.fields.1.kind", "richtext").
			// Relation pickers inside items are keyed by path.
			Where("document.options", func(v map[string]any) bool { return v["sections.articles"] != nil }).
			// The media library is offered for media inside items.
			Where("document.library", func(v map[string]any) bool { return v != nil }).Etc()
	})

	// A save from the admin reports problems inside items by path.
	res := client.PostJSON("/admin/collections/pages", map[string]any{"title": "Home", "sections": []any{map[string]any{"_type": "hero"}}}).
		AssertUnprocessable()
	if first(res.JSON[map[string]any]()["errors"].(map[string]any)["sections.0.heading"]) == "" {
		t.Fatalf("the admin should report sections.0.heading")
	}
}

// The admin's editor gives new items their _key itself, so it can follow
// them before the first save; the save keeps those keys, a reorder keeps
// them too, and an old version shows the items as they were.
func TestAdminKeepsItemKeysTheEditorMakes(t *testing.T) {
	client := newListsClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	client.PostJSON("/admin/collections/pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_key": "heroKey1", "_type": "hero", "heading": "Welcome", "image": nil},
		map[string]any{"_key": "featKey1", "_type": "featured", "articles": nil},
	}, "faq": []any{}}).AssertRedirectContains("/admin/collections/pages/")
	var id string
	client.Get("/admin/collections/pages").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { id = v; return v != "" }).Etc()
	})
	page := "/admin/collections/pages/" + id
	client.Get(page).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.sections.0._key", "heroKey1").
			Equals("document.record.sections.1._key", "featKey1").
			Equals("document.record.sections.1._type", "featured").
			Where("document.record.faq", func(v []any) bool { return len(v) == 0 }).Etc()
	})

	client.PatchJSON(page, map[string]any{"_version": 1, "title": "Home", "sections": []any{
		map[string]any{"_key": "featKey1", "_type": "featured", "articles": nil},
		map[string]any{"_key": "heroKey1", "_type": "hero", "heading": "Welcome back", "image": nil},
	}}).AssertRedirect(page)
	client.Get(page).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.sections.0._key", "featKey1").
			Equals("document.record.sections.1.heading", "Welcome back").
			Equals("document.history.0.changed.0", "sections").Etc()
	})
	client.Get(page + "/versions/1").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.viewing", float64(1)).
			Equals("document.record.sections.0._key", "heroKey1").
			Equals("document.record.sections.0.heading", "Welcome").Etc()
	})
}

func first(v any) string {
	if list, ok := v.([]any); ok && len(list) > 0 {
		s, _ := list[0].(string)
		return s
	}
	return ""
}

func anyStrings(v any) []string {
	var out []string
	for _, item := range v.([]any) {
		out = append(out, item.(string))
	}
	return out
}
