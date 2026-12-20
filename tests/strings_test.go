package tests

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// Site strings (ADR 0040, phase 4) through the REST API, the local API and
// the str view function.

// stringsSite has English, French and German, German falling back to
// French, and the site's strings.
func stringsSite(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}, {Code: "de", Label: "Deutsch", Fallback: "fr"}}
	cfg.Collections = append(cfg.Collections, sitestrings.Collection(
		sitestrings.String("read_more", "Read more"),
		sitestrings.String("by_author", "By {author}"),
		sitestrings.String("footer", "Made with care.\nAll rights reserved.", sitestrings.Long),
	))
	// French pages under /fr, German under /de.
	cfg.Site = pannier.Site{URL: "https://example.com"}
}

func TestAStringReadsItsDefaultInEveryLocale(t *testing.T) {
	client, cms := newApp(t, stringsSite, nil)
	ctx := context.WithoutCancel(client.Context())
	// Before anyone saves the strings there is no record, and every
	// string reads its default.
	for _, code := range []string{"en", "fr", "de"} {
		got, err := cms.Site().StringIn(ctx, "read_more", code)
		if err != nil || got != "Read more" {
			t.Fatalf("%s: got %q, %v; want the default", code, got, err)
		}
	}
	// Once saved, a string nobody has written still reads its default, in
	// every locale, and _fallback says so.
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.PostJSON("/api/v1/strings", map[string]any{"by_author": "Written by {author}"}).AssertCreated()
	for _, code := range []string{"en", "fr", "de"} {
		res := api.GetJSON("/api/v1/strings?locale=" + code).AssertOK()
		res.AssertJSONPath("data.0.read_more", "Read more").
			AssertJSONPath("data.0.footer", "Made with care.\nAll rights reserved.").
			AssertJSONPath("data.0._fallback.read_more", "default").
			AssertJSONPath("data.0.by_author", "Written by {author}")
	}
	// With fallback off, or for every locale, a read shows what is written.
	api.GetJSON("/api/v1/strings?locale=fr&fallback=false").AssertOK().AssertJSONPath("data.0.read_more", nil)
	api.GetJSON("/api/v1/strings?locale=*").AssertOK().AssertJSONPath("data.0.read_more.en", nil)
	// The OpenAPI document says so.
	doc := api.GetJSON("/api/v1/openapi.json").AssertOK().JSON[map[string]any]()
	props := doc["components"].(map[string]any)["schemas"].(map[string]any)["SiteStrings"].(map[string]any)["properties"].(map[string]any)
	if d := props["read_more"].(map[string]any)["default"]; d != "Read more" {
		t.Errorf("read_more's default in OpenAPI = %v", d)
	}
	// The strings are a single with no title field, localized fields of
	// text and long text, without a route.
	c := cms.Registry().Collection("strings")
	if !c.Single || c.TitleField != "" || !c.Field("read_more").Localized || c.Field("footer").Kind != schema.KindLongText {
		t.Fatalf("strings collection: %+v", c)
	}
}

func TestAWrittenTranslationWins(t *testing.T) {
	client, cms := newApp(t, stringsSite, nil)
	ctx := context.WithoutCancel(client.Context())
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := api.PostJSON("/api/v1/strings", map[string]any{"read_more": "Continue reading"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	read := func(code, name string, args ...any) string {
		t.Helper()
		got, err := cms.Site().StringIn(ctx, name, code, args...)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// English is written: French and German fall back to it, not to Go.
	if got := read("fr", "read_more"); got != "Continue reading" {
		t.Fatalf("fr before = %q", got)
	}
	api.GetJSON("/api/v1/strings?locale=fr").AssertJSONPath("data.0._fallback.read_more", "en")
	api.PatchJSON("/api/v1/strings/"+id+"?locale=fr", map[string]any{"read_more": "La suite", "by_author": "Par {author}"}).AssertOK()
	if got := read("fr", "read_more"); got != "La suite" {
		t.Fatalf("fr = %q", got)
	}
	// German falls back to French first.
	if got := read("de", "read_more"); got != "La suite" {
		t.Fatalf("de = %q", got)
	}
	if got := read("en", "read_more"); got != "Continue reading" {
		t.Fatalf("en = %q", got)
	}
	// Placeholders are filled by name; English has no by_author, so it
	// reads the default.
	if got := read("fr", "by_author", "author", "Ada"); got != "Par Ada" {
		t.Fatalf("fr by_author = %q", got)
	}
	if got := read("en", "by_author", "author", "Ada"); got != "By Ada" {
		t.Fatalf("en by_author = %q", got)
	}
	// Clearing a translation brings the default back.
	api.PatchJSON("/api/v1/strings/"+id, map[string]any{"read_more": nil}).AssertOK()
	if got := read("en", "read_more"); got != "Read more" {
		t.Fatalf("en after clearing = %q", got)
	}
	// Mistakes are errors, so they show up in tests.
	if _, err := cms.Site().StringIn(ctx, "nope", "en"); err == nil || !strings.Contains(err.Error(), `no site string "nope"`) {
		t.Errorf("unknown string: %v", err)
	}
	if _, err := cms.Site().StringIn(ctx, "by_author", "en", "author"); err == nil {
		t.Error("an odd number of arguments was accepted")
	}
}

func TestStringsAreReadOncePerRequest(t *testing.T) {
	views := fstest.MapFS{"page.html": {Data: []byte(`{{str "read_more"}}|{{str "by_author" "author" "Ada"}}|{{str "read_more"}}`)}}
	var id string
	page := func(r *web.Request) *web.Response {
		cms := pannier.From(r)
		first, err := cms.Site().String(r, "read_more")
		if err != nil {
			return web.Fail(err)
		}
		// A change during the request is not seen until the next one: the
		// page read the strings once.
		if _, err := cms.System("Test").Collection("strings").Locale(pannier.From(r).Registry().DefaultLocale()).
			Update(r, id, map[string]any{"read_more": first + "!"}); err != nil {
			return web.Fail(err)
		}
		return web.View("page", nil)
	}
	client, _ := testkit.NewAppWith(t, stringsSite, laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/page", page)
			route.Get("/fr/page", page)
		}},
	}, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id = api.PostJSON("/api/v1/strings", map[string]any{"read_more": "More"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/strings/"+id+"?locale=fr", map[string]any{"by_author": "Par {author}"}).AssertOK()

	client.Get("/page").AssertOK().AssertSee("More|By Ada|More")
	client.Get("/page").AssertOK().AssertSee("More!|By Ada|More!")
	// The page's language comes from its address.
	client.Get("/fr/page").AssertOK().AssertSee("More!!|Par Ada|More!!")
}

func TestStringsConfiguration(t *testing.T) {
	// Without locales, strings are plain text fields with defaults.
	cms := pannier.MustNew(pannier.Config{Collections: []*schema.Collection{sitestrings.Collection(sitestrings.String("search", "Search"))}})
	c := cms.Registry().Collection("strings")
	if c.Field("search").Localized || c.Field("search").ReadDefault != "Search" {
		t.Fatalf("search: %+v", c.Field("search"))
	}
	if _, err := pannier.New(pannier.Config{Collections: []*schema.Collection{sitestrings.Collection(sitestrings.String("a", "A")), sitestrings.Collection(sitestrings.String("b", "B"))}}); err == nil {
		t.Error("two strings collections were accepted")
	}
	if _, err := pannier.New(pannier.Config{
		Collections: []*schema.Collection{sitestrings.Collection(sitestrings.String("a", "A"))},
		Site:        pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{"strings": {Path: "/strings"}}},
	}); err == nil || !strings.Contains(err.Error(), "strings are not pages") {
		t.Errorf("a route for the strings: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a required string was accepted")
		}
	}()
	sitestrings.String("x", "X", schema.Required)
}
