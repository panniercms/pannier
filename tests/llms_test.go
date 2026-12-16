package tests

import (
	"fmt"
	"strings"
	"testing"

	laravel "go.laravel.com"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// llms.txt (ADR 0033, note of 2026-12-16).

// withLLMs is withSitemaps with the site's name and description in a
// settings collection, and a routed collection with no records.
func withLLMs(cfg *pannier.Config) {
	withSitemaps(cfg)
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Name: "site_name"}, Fields: []*schema.Field{
			schema.Text("site_name", schema.Localized),
		}},
		&schema.Collection{Name: "pages", Singular: "Page", Fields: []*schema.Field{
			schema.Text("title"), schema.Slug("slug", "title"),
		}},
	)
	cfg.Site.Routes["pages"] = pannier.Route{Path: "/{slug}"}
}

// newLLMsSite is newSitemapSite's records on withLLMs, with the site's
// name and description and a description on hello in two locales.
func newLLMsSite(t *testing.T, configure func(*pannier.Config)) sitemapSite {
	t.Helper()
	site := newSitemapSiteWith(t, configure)
	ctx := site.client.Context()
	sys := pannier.From(ctx).System("test")
	if _, err := sys.Collection("settings").Create(ctx, map[string]any{"site_name": "Harbour  Notes", "seo_description": "Stories\nfrom the coast."}); err != nil {
		t.Fatal(err)
	}
	posts := sys.Collection("posts")
	if _, err := posts.Update(ctx, site.ids["hello"], map[string]any{"seo_description": "A first post.", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := posts.Locale("de").Update(ctx, site.ids["hello"], map[string]any{"seo_description": "Ein erster Beitrag.", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	return site
}

const wantLLMs = `# Harbour Notes

> Stories from the coast.

## Notes

- [A note](https://example.com/notes/a-note)

## Posts

- [Hello](https://example.com/posts/hello): A first post.
- [Lonely](https://example.com/posts/lonely)
- [Last](https://example.com/posts/last)

## Posts (Deutsch)

- [Hallo](https://example.de/posts/hallo): Ein erster Beitrag.
`

func TestLLMsTxt(t *testing.T) {
	site := newLLMsSite(t, withLLMs)
	client := site.client

	// The site's name and description, then what the sitemap lists, a
	// section per collection and locale: no draft, no page hidden from
	// search engines or canonical elsewhere, no collection left out of
	// the sitemap, and no section for a collection with nothing in it.
	res := client.Get("/llms.txt").AssertOK().
		AssertHeader("Content-Type", "text/plain; charset=utf-8").
		AssertHeader("Cache-Control", "public, max-age=3600")
	if res.Body != wantLLMs {
		t.Fatalf("llms.txt =\n%s\nwant\n%s", res.Body, wantLLMs)
	}

	// An ETag, kept until what it lists changes.
	etag := res.Header.Get("ETag")
	client.WithHeader("If-None-Match", etag).Get("/llms.txt").AssertNotModified()
	ctx := client.Context()
	notes := pannier.From(ctx).System("test").Collection("notes")
	if _, err := notes.Create(ctx, map[string]any{"title": "[Draft] notes (v2)\nsecond line"}); err != nil {
		t.Fatal(err)
	}
	changed := client.WithHeader("If-None-Match", etag).Get("/llms.txt").AssertOK()
	// A title cannot end the link early, nor a URL its destination.
	if !strings.Contains(changed.Body, `- [\[Draft\] notes (v2) second line](https://example.com/notes/draft-notes-v2-second-line)`) {
		t.Errorf("after a new note, llms.txt =\n%s", changed.Body)
	}

	// robots.txt does not name it: it is not a robots directive.
	client.Get("/robots.txt").AssertOK().AssertDontSee("llms")
}

func TestLLMsTxtOverTheAPI(t *testing.T) {
	site := newLLMsSite(t, withLLMs)
	client := site.client
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	// The same document, read as the caller.
	if a, b := client.Get("/llms.txt").AssertOK().Body, admin.Get("/api/v1/seo/llms.txt").AssertOK().Body; a != b {
		t.Errorf("the API's llms.txt differs:\n%s\n%s", a, b)
	}
	res := admin.Get("/api/v1/seo/llms.txt").AssertHeader("X-Robots-Tag", "noindex, nofollow")
	if cc := res.Header.Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("a token's llms.txt is cached publicly: %s", cc)
	}

	// A guest sees the collections the Public role may read.
	client.Command("pannier:role public --allow notes=read").AssertSuccessful()
	body := client.Get("/api/v1/seo/llms.txt").AssertOK().AssertHeader("Cache-Control", "public, max-age=3600").Body
	if !strings.Contains(body, "## Notes") || strings.Contains(body, "## Posts") {
		t.Errorf("a guest's llms.txt =\n%s", body)
	}
}

// notIndexedLLMs is withLLMs leaving Site.Index to APP_ENV.
func notIndexedLLMs(cfg *pannier.Config) {
	withLLMs(cfg)
	cfg.Site.Index = nil
}

func TestLLMsTxtNotServedOutsideProduction(t *testing.T) {
	// Outside production, a site is not indexed and has no llms.txt.
	client, _ := testkit.NewAppWith(t, notIndexedLLMs, laravel.Options{}, nil)
	client.Get("/llms.txt").AssertNotFound()
	client.Get("/api/v1/seo/llms.txt").AssertNotFound()
}

func TestLLMsTxtServedInProduction(t *testing.T) {
	prod, _ := testkit.NewAppWith(t, notIndexedLLMs, laravel.Options{}, map[string]string{"APP_ENV": "production", "APP_URL": "http://example.com"})
	prod.Get("/llms.txt").AssertOK().AssertHeader("Content-Type", "text/plain; charset=utf-8")
}

func TestLLMsTxtTurnedOff(t *testing.T) {
	off, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		withLLMs(cfg)
		cfg.Site.NoLLMsTxt = true
	}, laravel.Options{}, nil)
	off.Get("/llms.txt").AssertNotFound()
	off.Get("/api/v1/seo/llms.txt").AssertNotFound()
	off.Get("/sitemap.xml").AssertOK()
}

func TestLLMsTxtWithoutSiteSettings(t *testing.T) {
	// Without a site name, APP_NAME names it; without a description,
	// there is no quote.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "notes", Fields: []*schema.Field{
			schema.Text("title"), schema.Slug("slug", "title"),
		}})
		cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true), Routes: map[string]pannier.Route{"notes": {Path: "/notes/{slug}"}}}
	}, nil)
	ctx := client.Context()
	if _, err := cms.System("test").Collection("notes").Create(ctx, map[string]any{"title": "One"}); err != nil {
		t.Fatal(err)
	}
	body := client.Get("/llms.txt").AssertOK().Body
	if !strings.HasPrefix(body, "# ") || strings.Contains(body, "\n> ") || !strings.HasSuffix(body, "\n## Notes\n\n- [One](https://example.com/notes/one)\n") {
		t.Errorf("llms.txt =\n%s", body)
	}
}

func TestLLMsTxtListsSomePagesOfALargeCollection(t *testing.T) {
	// A collection's section lists about 500 pages and points to the
	// sitemap for the rest.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "notes", Fields: []*schema.Field{
			schema.Text("title"), schema.Slug("slug", "title"),
		}})
		cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true), Routes: map[string]pannier.Route{"notes": {Path: "/notes/{slug}"}}}
	}, nil)
	ctx := client.Context()
	notes := cms.System("test").Collection("notes")
	for i := range 501 {
		if _, err := notes.Create(ctx, map[string]any{"title": fmt.Sprintf("Note %03d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	body := client.Get("/llms.txt").AssertOK().Body
	if n := strings.Count(body, "\n- ["); n != 500 {
		t.Errorf("%d pages listed, want 500", n)
	}
	if !strings.Contains(body, "[the sitemap](https://example.com/sitemap.xml) lists every one.") || strings.Contains(body, "Note 500") {
		t.Errorf("llms.txt =\n%s", body[:min(len(body), 400)])
	}
}
