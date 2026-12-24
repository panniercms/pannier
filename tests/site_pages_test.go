package tests

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
)

// Pages that are not records, in the sitemap and llms.txt (ADR 0058,
// section 2).

func withSitePages(cfg *pannier.Config) {
	withLLMs(cfg)
	cfg.Site.Pages = func(ctx context.Context) ([]seo.Page, error) {
		if pannier.From(ctx) == nil {
			return nil, errors.New("no Pannier in ctx")
		}
		return []seo.Page{
			{Path: "/posts", Title: "All posts", Section: "Posts", Locales: []string{"en", "de"}},
			{Path: "/guides/forms", Title: "Forms", Description: "Ask, and be [answered].", Section: "Guides", Updated: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
			{Path: "/search", NoIndex: true},
			{Path: "/impressum", Locale: "de", Title: "Impressum"},
			{Path: "/guides/forms", Title: "Listed twice"},
		}, nil
	}
}

func TestSitePagesAreInTheSitemap(t *testing.T) {
	client := newSitemapSiteWith(t, withSitePages).client
	index, urls := readSitemap(t, client, "")
	var files, locs []string
	for _, f := range index.Sitemaps {
		if strings.Contains(f.Loc, "site-pages") {
			files = append(files, f.Loc+" "+f.LastMod)
		}
	}
	// Files of two entries, as SitemapSize says.
	if want := []string{"https://example.com/sitemaps/site-pages.xml ", "https://example.com/sitemaps/site-pages.xml?after=2 2026-12-01T09:00:00Z"}; !slices.Equal(files, want) {
		t.Errorf("files = %q", files)
	}
	for _, u := range urls[len(urls)-4:] {
		locs = append(locs, u.Loc)
	}
	if want := []string{"https://example.com/posts", "https://example.de/posts", "https://example.com/guides/forms", "https://example.de/impressum"}; !slices.Equal(locs, want) {
		t.Errorf("pages = %q", locs)
	}
	if links := urls[len(urls)-4].Links; len(links) != 3 || links[1].Href != "https://example.de/posts" || links[2].HrefLang != "x-default" {
		t.Errorf("/posts' versions = %+v", links)
	}
	for _, after := range []string{"1", "4", "-2", "x"} {
		client.Get("/sitemaps/site-pages.xml?after=" + after).AssertNotFound()
	}

	// The API has the same, for a guest too, and as JSON a file at a time.
	if a, b := client.Get("/sitemaps/site-pages.xml").AssertOK().Body, client.Get("/api/v1/seo/sitemaps/site-pages.xml").AssertOK().Body; a != b {
		t.Errorf("the API's file differs:\n%s\n%s", a, b)
	}
	client.GetJSON("/api/v1/seo/sitemap?collection=site-pages").AssertOK().
		AssertJSONPath("data.1.loc", "https://example.de/posts").AssertJSONPath("next", "2")
	client.GetJSON("/api/v1/seo/sitemap?collection=site-pages&after=2").AssertOK().
		AssertJSONPath("data.0.lastmod", "2026-12-01T09:00:00Z").AssertJSONPath("next", nil)
}

// The API's own description has the file, and the name for the JSON form.
func TestSitePagesAreInOpenAPI(t *testing.T) {
	client, _ := newApp(t, withSitePages, nil)
	doc := client.GetJSON("/api/v1/openapi.json").AssertOK().JSON[map[string]any]()
	paths := doc["paths"].(map[string]any)
	if paths["/api/v1/seo/sitemaps/site-pages.xml"] == nil {
		t.Error("the file is not described")
	}
	params := paths["/api/v1/seo/sitemap"].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
	names := params[0].(map[string]any)["schema"].(map[string]any)["enum"].([]any)
	if !slices.Contains(names, any("site-pages")) {
		t.Errorf("collections = %v", names)
	}
}

func TestSitePagesAreInLLMsTxt(t *testing.T) {
	body := newLLMsSite(t, withSitePages).client.Get("/llms.txt").AssertOK().Body
	for _, want := range []string{
		// Under its collection's heading, after its records.
		"\n- [All posts](https://example.com/posts)\n",
		"\n- [All posts](https://example.de/posts)\n",
		"\n## Guides\n\n- [Forms](https://example.com/guides/forms): Ask, and be [answered].\n",
		"\n## Pages (Deutsch)\n\n- [Impressum](https://example.de/impressum)\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("llms.txt lacks %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "## Posts\n"); n != 1 || strings.Contains(body, "/search") {
		t.Errorf("%d sections of posts:\n%s", n, body)
	}
}

// A site may have no routed collections at all.
func TestASiteOfPagesAlone(t *testing.T) {
	client, _ := newApp(t, func(cfg *pannier.Config) {
		cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true), Pages: func(context.Context) ([]seo.Page, error) {
			return []seo.Page{{Path: "/", Title: "Home"}}, nil
		}}
	}, nil)
	_, urls := readSitemap(t, client, "")
	if len(urls) != 1 || urls[0].Loc != "https://example.com/" {
		t.Errorf("pages = %+v", urls)
	}
	client.Get("/llms.txt").AssertOK().AssertSee("- [Home](https://example.com/)")
	client.Command("pannier:doctor").AssertOutputContains("/sitemap.xml         served by Pannier")
}

func TestSitePagesAreChecked(t *testing.T) {
	var page seo.Page
	client, _ := newApp(t, func(cfg *pannier.Config) {
		withSitemaps(cfg)
		cfg.Site.Pages = func(context.Context) ([]seo.Page, error) { return []seo.Page{page}, nil }
	}, nil)
	for _, page = range []seo.Page{{Path: "articles"}, {Path: "//elsewhere.example"}, {Path: "/x", Locale: "xx"}, {Path: "/x", Locales: []string{"en", "xx"}}} {
		if status := client.Get("/sitemap.xml").Status; status != 500 {
			t.Errorf("%+v: the sitemap answers %d", page, status)
		}
	}
}
