package tests

import (
	"context"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Search engines (ADR 0033): record URLs, _seo resolved on read, the
// site's defaults and the editor's preview.

func withSEO(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "es", Label: "Español"},
		{Code: "de", Label: "Deutsch"},
	}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "posts", Singular: "Post", SEO: &schema.SEO{Description: "body", Image: "cover"}, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.RichText("body", schema.Localized),
			schema.Media("cover", schema.Accept("image/*")),
		}},
		&schema.Collection{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Name: "site_name"}, Fields: []*schema.Field{
			schema.Text("site_name", schema.Localized),
		}},
	)
	cfg.Site = pannier.Site{
		URL:     "https://example.com",
		Locales: map[string]string{"de": "https://example.de"},
		Routes:  map[string]pannier.Route{"posts": {Path: "/posts/{slug}"}},
		// Tests run outside production, where a site is not indexed.
		Index: new(true),
	}
}

func TestSiteIsChecked(t *testing.T) {
	for _, c := range []struct {
		site pannier.Site
		want string
	}{
		{pannier.Site{URL: "example.com"}, "Site.URL"},
		{pannier.Site{Routes: map[string]pannier.Route{"nope": {Path: "/{id}"}}}, `"nope"`},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "articles/{slug}"}}}, "must start with /"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/articles/{nope}"}}}, "{nope}"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/articles/{body}"}}}, "{body}"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/articles/{contact}"}}}, "{contact}"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/articles/{slug"}}}, "brace"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {}}}, "needs a Path or a Func"},
		{pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/a", Func: func(context.Context, pannier.RouteInput) (string, error) { return "", nil }}}}, "has a Path and a Func"},
		{pannier.Site{Locales: map[string]string{"fr": "https://example.fr"}}, `"fr"`},
	} {
		cfg := pannier.Config{Collections: []*schema.Collection{
			{Name: "articles", Fields: []*schema.Field{
				schema.Text("title"), schema.Slug("slug", "title"), schema.RichText("body"), schema.Text("contact", schema.Private),
			}},
		}, Site: c.site}
		_, err := pannier.New(cfg)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: got %v, want %q", c.site, err, c.want)
		}
	}
}

func TestSEOFallsBackPerLocale(t *testing.T) {
	client, cms := newApp(t, withSEO, nil)
	ctx := client.Context()
	sys := cms.System("test")
	client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")).PostJSON("/api/v1/settings?locale=*", map[string]any{
		"site_name": map[string]any{"en": "Gazette", "es": "La Gaceta"}, "seo_social_handle": "@gazette",
	}).AssertCreated()
	posts := sys.Collection("posts")
	long := strings.Repeat("word ", 40)
	hello, err := posts.Create(ctx, map[string]any{"title": "Hello", "body": long})
	if err != nil {
		t.Fatal(err)
	}
	id := hello["id"].(string)
	if _, err := posts.Locale("de").Update(ctx, id, map[string]any{"title": "Hallo", "body": "Ein kurzer Text."}); err != nil {
		t.Fatal(err)
	}
	en, de, es := "https://example.com/posts/hello", "https://example.de/posts/hallo", "https://example.com/es/posts/hello"
	alternates := []pannier.SEOAlternate{{HrefLang: "en", URL: en}, {HrefLang: "de", URL: de}, {HrefLang: "x-default", URL: en}}
	for _, c := range []struct {
		locale, url, title, ogTitle, description, canonical, ogLocale string
	}{
		{"en", en, "Hello · Gazette", "Hello", strings.TrimSpace(long[:155]) + "…", en, "en_US"},
		{"de", de, "Hallo · Gazette", "Hallo", "Ein kurzer Text.", de, "de_DE"},
		// Not written in Spanish: the English values at the Spanish address,
		// with the English page as the one to index.
		{"es", es, "Hello · La Gaceta", "Hello", strings.TrimSpace(long[:155]) + "…", en, "es_ES"},
	} {
		r, err := posts.Locale(c.locale).Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if r[pannier.URLKey] != c.url {
			t.Errorf("%s: _url = %v, want %s", c.locale, r[pannier.URLKey], c.url)
		}
		s, _ := r[pannier.SEOKey].(*pannier.SEO)
		if s == nil {
			t.Fatalf("%s: no _seo in %v", c.locale, r)
		}
		if s.Title != c.title || s.OG.Title != c.ogTitle || s.Description != c.description || s.Canonical != c.canonical ||
			s.Robots != "index, follow" || s.OG.Locale != c.ogLocale || s.OG.Type != "article" || s.Twitter.Card != "summary" ||
			s.Twitter.Site != "@gazette" || len(s.Alternates) != 3 || s.Alternates[0] != alternates[0] ||
			s.Alternates[1] != alternates[1] || s.Alternates[2] != alternates[2] {
			t.Errorf("%s: _seo = %+v", c.locale, s)
		}
	}

	// What an editor writes wins, and noindex reaches robots.
	r, err := posts.Locale("de").Update(ctx, id, map[string]any{
		"seo_title": "Hallo, Welt", "seo_description": "Kurz.", "seo_canonical": "https://elsewhere.example/hallo", "seo_noindex": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r[pannier.SEOKey]; ok {
		t.Fatal("a write does not compute _seo")
	}
	r, err = posts.Locale("de").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s := r[pannier.SEOKey].(*pannier.SEO)
	if s.Title != "Hallo, Welt" || s.OG.Title != "Hallo, Welt" || s.Description != "Kurz." ||
		s.Canonical != "https://elsewhere.example/hallo" || s.Robots != "noindex, follow" {
		t.Fatalf("written values = %+v", s)
	}
	// English keeps its own: the written values are German.
	r, err = posts.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if s := r[pannier.SEOKey].(*pannier.SEO); s.Title != "Hello · Gazette" || s.Robots != "noindex, follow" {
		t.Fatalf("English after the German values = %+v", s)
	}

	// The cover is the share image, as its share variant.
	cover, err := sys.Upload(ctx, pngFile(t, "engine.png", 1600, 1000), map[string]any{"alt": "The engine"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := posts.Update(ctx, id, map[string]any{"cover": cover["id"]}); err != nil {
		t.Fatal(err)
	}
	r, err = posts.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if s := r[pannier.SEOKey].(*pannier.SEO); s.Image == nil || s.Image.Width != 1200 || s.Image.Height != 630 ||
		s.Image.Alt != "The engine" || !strings.Contains(s.Image.URL, "/variants/share/") ||
		s.Twitter.Card != "summary_large_image" {
		t.Fatalf("the share image = %+v", s.Image)
	}

	// Lists give _url, and _seo when fields names it.
	list, err := posts.Locale("de").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Items[0]; got[pannier.URLKey] != de || got[pannier.SEOKey] != nil {
		t.Fatalf("a list = %v", got)
	}
	list, err = posts.Locale("de").Fields("_seo").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Items[0]; got[pannier.SEOKey] == nil || got["title"] != nil || got[pannier.URLKey] != nil {
		t.Fatalf("a list with fields=_seo = %v", got)
	}
}

func TestSEOOverHTTP(t *testing.T) {
	client, cms := newApp(t, withSEO, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.PostJSON("/api/v1/settings?locale=*", map[string]any{
		"site_name": map[string]any{"en": "Gazette", "es": "La Gaceta"}, "seo_description": map[string]any{"en": "News."},
		"seo_verification": []any{map[string]any{"name": "google-site-verification", "content": "abc"}},
	}).AssertCreated()
	id := api.PostJSON("/api/v1/posts", map[string]any{"title": "Hello", "body": "Text."}).AssertCreated().
		JSON[map[string]any]()["id"].(string)

	api.GetJSON("/api/v1/posts/"+id).AssertOK().
		AssertJSONPath("_url", "https://example.com/posts/hello").
		AssertJSONPath("_seo.title", "Hello · Gazette").
		AssertJSONPath("_seo.description", "Text.").
		AssertJSONPath("_seo.image", nil).
		AssertJSONPath("_seo.alternates", []any{}).
		AssertJSONPath("_seo.og.type", "article")
	api.GetJSON("/api/v1/posts?fields=title,_url").AssertOK().
		AssertJSONPath("data.0._url", "https://example.com/posts/hello").
		AssertJSONMissing("data.0._seo")
	api.GetJSON("/api/v1/posts/" + id + "?fields=title").AssertOK().
		AssertJSONMissing("_seo").
		AssertJSONMissing("_url")

	// The site's defaults, for a front end's pages that are not records.
	client.GetJSON("/api/v1/seo/site?locale=es").AssertOK().
		AssertJSONPath("url", "https://example.com/es").
		AssertJSONPath("name", "La Gaceta").
		AssertJSONPath("title_template", "{title} · {site}").
		AssertJSONPath("description", "News.").
		AssertJSONPath("verification.0.name", "google-site-verification")
	client.GetJSON("/api/v1/seo/site?locale=xx").AssertUnprocessable()

	// The editor's preview runs the same resolver on unsaved values.
	ada := browser(t, client, "eve@example.com", "admin")
	ada.PostJSON("/admin/collections/posts/seo", map[string]any{
		"id": id, "locale": "es", "values": map[string]any{"title": "Hola", "slug": ""},
	}).AssertOK().
		AssertJSONPath("url", "https://example.com/es/posts/hola").
		AssertJSONPath("seo.title", "Hola · La Gaceta").
		AssertJSONPath("seo.description", "Text.").
		AssertJSONPath("seo.canonical", "https://example.com/es/posts/hola")
	ada.PostJSON("/admin/collections/posts/seo", map[string]any{
		"values": map[string]any{"title": "New", "seo_title": "</title><script>"},
	}).AssertOK().
		AssertJSONPath("url", "https://example.com/posts/new").
		AssertJSONPath("seo.title", "</title><script>")
	ada.PostJSON("/admin/collections/settings/seo", map[string]any{"values": map[string]any{}}).AssertNotFound()
	// "Open on site" goes to the published page in the locale edited.
	ada.Get("/admin/collections/posts/" + id + "?locale=es").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.siteURL", "https://example.com/es/posts/hello").
			Equals("collection.seo.preview", true).
			Equals("collection.seo.fields.0", "seo_title").Etc()
	})
	// Nothing was saved.
	r, err := cms.System("test").Collection("posts").Locale("es").Get(client.Context(), id)
	if err != nil || r["title"] != "Hello" {
		t.Fatalf("after the preview = %v, %v", r, err)
	}
}

// Expanded records carry _url like the records a list returns, in the
// read's locale, and fields narrow it the same way.
func TestExpandedRecordsHaveURL(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withSEO(cfg)
		for _, c := range cfg.Collections {
			switch c.Name {
			case "authors":
				c.Fields = append(c.Fields, schema.Slug("slug", "name"))
			case "posts":
				c.Fields = append(c.Fields, schema.Relation("author", "authors"), schema.Relations("related", "posts"))
			}
		}
		cfg.Site.Routes["authors"] = pannier.Route{Path: "/authors/{slug}"}
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	ada, err := sys.Collection("authors").Create(ctx, map[string]any{"name": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	posts := sys.Collection("posts")
	first, err := posts.Create(ctx, map[string]any{"title": "First", "author": ada["id"]})
	if err != nil {
		t.Fatal(err)
	}
	second, err := posts.Create(ctx, map[string]any{"title": "Second", "author": ada["id"], "related": []any{first["id"]}})
	if err != nil {
		t.Fatal(err)
	}
	id := second["id"].(string)

	r, err := posts.Locale("es").Expand("author", "related").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	author, _ := r["author"].(map[string]any)
	related, _ := r["related"].([]map[string]any)
	// Authors have no localized fields, so they live at the default
	// locale's address; posts are read in Spanish.
	if author[pannier.URLKey] != "https://example.com/authors/ada" || author[pannier.SEOKey] != nil {
		t.Errorf("expanded author = %v", author)
	}
	if len(related) != 1 || related[0][pannier.URLKey] != "https://example.com/es/posts/first" || related[0][pannier.SEOKey] != nil {
		t.Errorf("expanded related = %v", related)
	}

	list, err := posts.Expand("author").Fields("title", "author.name").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Items {
		if a, _ := p["author"].(map[string]any); a["name"] != "Ada" || a[pannier.URLKey] != nil || a["slug"] != nil {
			t.Errorf("fields=author.name gives %v", a)
		}
	}
	list, err = posts.Expand("author").Fields("title", "author._url").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Items {
		if a, _ := p["author"].(map[string]any); a[pannier.URLKey] != "https://example.com/authors/ada" || a["name"] != nil || a["slug"] != nil {
			t.Errorf("fields=author._url gives %v", a)
		}
	}

	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.GetJSON("/api/v1/posts/"+id+"?expand=author,related&locale=es").AssertOK().
		AssertJSONPath("author._url", "https://example.com/authors/ada").
		AssertJSONPath("related.0._url", "https://example.com/es/posts/first").
		AssertJSONMissing("author._seo")
	api.GetJSON("/api/v1/posts/" + id + "?expand=author&fields=title,author._seo").AssertUnprocessable()
}

// A locale's home page has no trailing slash under a path (/es), as the
// site's routes have it, and the root's slash on a host of its own.
func TestHomeURLsInEveryLocale(t *testing.T) {
	client, cms := newApp(t, withSEO, nil)
	ctx := client.Context()
	homes := map[string]string{"en": "https://example.com/", "es": "https://example.com/es", "de": "https://example.de/"}
	for locale, want := range homes {
		page, err := cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/", Locale: locale, Locales: []string{"en", "es", "de"}})
		if err != nil {
			t.Fatal(err)
		}
		if page.Canonical != want {
			t.Errorf("%s: the home page's canonical = %s, want %s", locale, page.Canonical, want)
		}
		for _, a := range page.Alternates {
			if code := a.HrefLang; code != "x-default" && a.URL != homes[code] {
				t.Errorf("%s: the home page's %s alternate = %s, want %s", locale, code, a.URL, homes[code])
			}
		}
		paged, err := cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/?page=2", Locale: locale})
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]string{"en": "https://example.com/?page=2", "es": "https://example.com/es?page=2", "de": "https://example.de/?page=2"}[locale]; paged.Canonical != want {
			t.Errorf("%s: the second page's canonical = %s, want %s", locale, paged.Canonical, want)
		}
		client.GetJSON("/api/v1/seo/site?locale="+locale).AssertOK().
			AssertJSONPath("url", want).
			AssertJSONPath("locales", []any{
				map[string]any{"hreflang": "en", "url": homes["en"]},
				map[string]any{"hreflang": "es", "url": homes["es"]},
				map[string]any{"hreflang": "de", "url": homes["de"]},
			})
	}
	// Other paths are unchanged.
	page, err := cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/articles", Locale: "es"})
	if err != nil || page.Canonical != "https://example.com/es/articles" {
		t.Errorf("/articles in Spanish = %v, %v", page, err)
	}
}

// A rich text link to a page (the admin's link picker): the picker of a
// routed collection sends each record's address, and the editor of a
// collection with rich text names the collections a link may point at.
func TestRichTextLinkTargets(t *testing.T) {
	client, _ := newApp(t, withSEO, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := api.PostJSON("/api/v1/posts", map[string]any{"title": "Hello", "body": "Text."}).AssertCreated().
		JSON[map[string]any]()["id"].(string)

	ada := browser(t, client, "eve@example.com", "admin")
	ada.GetJSON("/admin/search?collection=posts").AssertOK().
		AssertJSONPath("results.0.id", id).
		AssertJSONPath("results.0.url", "https://example.com/posts/hello")
	// The palette, which opens the editor, has no use for it.
	ada.GetJSON("/admin/search?q=Hello").AssertOK().AssertJSONMissing("results.0.url")
	ada.Get("/admin/collections/posts/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.linkTargets.0.name", "posts").
			Missing("document.linkTargets.1").Etc()
	})
}
