package tests

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Sitemaps and robots.txt (ADR 0033, phase 2).

const (
	sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	xhtmlNS   = "http://www.w3.org/1999/xhtml"
	imageNS   = "http://www.google.com/schemas/sitemap-image/1.1"
)

// withSitemaps is a site in three locales with localized posts (drafts,
// a share image), notes in one language without drafts, and a routed
// collection left out of the sitemap. Files hold two records.
func withSitemaps(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}, {Code: "de", Label: "Deutsch"}}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "posts", Singular: "Post", Drafts: true, SEO: &schema.SEO{Image: "cover"}, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.Media("cover", schema.Accept("image/*")),
		}},
		&schema.Collection{Name: "notes", Singular: "Note", Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Slug("slug", "title"),
		}},
		&schema.Collection{Name: "hidden", Singular: "Hidden", Fields: []*schema.Field{schema.Text("title")}},
	)
	cfg.Site = pannier.Site{
		URL:     "https://example.com",
		Locales: map[string]string{"de": "https://example.de"},
		Routes: map[string]pannier.Route{
			"posts":  {Path: "/posts/{slug}"},
			"notes":  {Path: "/notes/{slug}"},
			"hidden": {Path: "/hidden/{id}", NoSitemap: true},
		},
		SitemapSize: 2,
		Index:       new(true),
		Robots:      []string{"Disallow: /search", "", "User-agent: GPTBot", "Disallow: /"},
	}
}

// sitemapSite holds the records withSitemaps' tests make.
type sitemapSite struct {
	client *laraveltest.Client
	ids    map[string]string
}

func newSitemapSite(t *testing.T) sitemapSite {
	t.Helper()
	return newSitemapSiteWith(t, withSitemaps)
}

// newSitemapSiteWith makes newSitemapSite's records on a site configured
// like withSitemaps, or with more.
func newSitemapSiteWith(t *testing.T, configure func(*pannier.Config)) sitemapSite {
	t.Helper()
	client, cms := newApp(t, configure, nil)
	ctx := client.Context()
	sys := cms.System("test")
	posts := sys.Collection("posts")
	ids := map[string]string{}
	create := func(name string, q *pannier.Query, values map[string]any) string {
		t.Helper()
		r, err := q.Create(ctx, values)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ids[name] = r["id"].(string)
		return ids[name]
	}
	cover, err := sys.Upload(ctx, pngFile(t, "cover.png", 40, 30), map[string]any{"alt": "A cover"})
	if err != nil {
		t.Fatal(err)
	}
	ids["cover"] = cover["id"].(string)

	// Translated into German, with a cover.
	hello := create("hello", posts, map[string]any{"title": "Hello", "cover": ids["cover"], "_publish": true})
	if _, err := posts.Locale("de").Update(ctx, hello, map[string]any{"title": "Hallo", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	// In English only.
	create("lonely", posts, map[string]any{"title": "Lonely", "_publish": true})
	// Never published.
	create("draft", posts, map[string]any{"title": "Draft"})
	// Hidden from search engines.
	create("noindex", posts, map[string]any{"title": "Noindex", "seo_noindex": true, "_publish": true})
	// Canonical elsewhere in English.
	create("moved", posts, map[string]any{"title": "Moved", "seo_canonical": "https://elsewhere.example/moved", "_publish": true})
	create("last", posts, map[string]any{"title": "Last", "_publish": true})

	create("note", sys.Collection("notes"), map[string]any{"title": "A note"})
	create("secret", sys.Collection("hidden"), map[string]any{"title": "Not in the sitemap"})
	return sitemapSite{client: client, ids: ids}
}

// sitemapURL is one <url> of a sitemap file, as read back.
type sitemapURL struct {
	Loc     string `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 loc"`
	LastMod string `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 lastmod"`
	Links   []struct {
		Rel      string `xml:"rel,attr"`
		HrefLang string `xml:"hreflang,attr"`
		Href     string `xml:"href,attr"`
	} `xml:"http://www.w3.org/1999/xhtml link"`
	Images []struct {
		Loc string `xml:"http://www.google.com/schemas/sitemap-image/1.1 loc"`
	} `xml:"http://www.google.com/schemas/sitemap-image/1.1 image"`
}

type sitemapIndexDoc struct {
	Sitemaps []struct {
		Loc     string `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 loc"`
		LastMod string `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 lastmod"`
	} `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 sitemap"`
}

type urlsetDoc struct {
	URLs []sitemapURL `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 url"`
}

// checkSitemapXML checks a sitemap document against the rules of the
// sitemaps.org schema (sitemap.xsd and siteindex.xsd): the root element in
// the sitemap namespace, each entry with one absolute <loc> of at most
// 2,048 characters first, an optional W3C <lastmod> next, then only
// elements of other namespaces (hreflang links and images), and at most
// 50,000 entries.
func checkSitemapXML(t *testing.T, body, root string) {
	t.Helper()
	entry := map[string]string{"urlset": "url", "sitemapindex": "sitemap"}[root]
	dec := xml.NewDecoder(strings.NewReader(body))
	var path []xml.Name
	var text strings.Builder
	entries, seen := 0, []string{}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, body)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			switch len(path) {
			case 0:
				if tok.Name.Space != sitemapNS || tok.Name.Local != root {
					t.Fatalf("root element = %v, want %s in %s", tok.Name, root, sitemapNS)
				}
			case 1:
				if tok.Name.Space != sitemapNS || tok.Name.Local != entry {
					t.Fatalf("%s holds %v", root, tok.Name)
				}
				entries++
				seen = seen[:0]
			case 2:
				name := tok.Name.Local
				if tok.Name.Space != sitemapNS {
					name = "other"
				} else if name != "loc" && name != "lastmod" {
					t.Fatalf("%s holds %v", entry, tok.Name)
				}
				seen = append(seen, name)
			}
			path = append(path, tok.Name)
			text.Reset()
		case xml.CharData:
			text.Write(tok)
		case xml.EndElement:
			if len(path) == 3 && path[2].Space == sitemapNS {
				value := strings.TrimSpace(text.String())
				switch path[2].Local {
				case "loc":
					u, err := url.Parse(value)
					if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(value) > 2048 {
						t.Errorf("loc %q is not an absolute URL of at most 2,048 characters", value)
					}
				case "lastmod":
					if _, err := time.Parse(time.RFC3339, value); err != nil {
						t.Errorf("lastmod %q is not a W3C datetime", value)
					}
				}
			}
			if len(path) == 2 {
				order := strings.Join(seen, ",")
				if !strings.HasPrefix(order, "loc") || strings.Count(order, "loc") != 1 || strings.Count(order, "lastmod") > 1 ||
					strings.Contains(order, "other,lastmod") || strings.Contains(order, "other,loc") {
					t.Errorf("%s holds %s; want loc, an optional lastmod, then other namespaces", entry, order)
				}
			}
			path = path[:len(path)-1]
		}
	}
	if entries > 50_000 {
		t.Errorf("%d entries, more than 50,000", entries)
	}
}

// readSitemap fetches every file the index at path lists, following the
// links on the site's own host to the client's paths under prefix.
func readSitemap(t *testing.T, client *laraveltest.Client, prefix string) (index sitemapIndexDoc, urls []sitemapURL) {
	t.Helper()
	body := client.Get(prefix+"/sitemap.xml").AssertOK().
		AssertHeader("Content-Type", "application/xml; charset=utf-8").Body
	checkSitemapXML(t, body, "sitemapindex")
	if err := xml.Unmarshal([]byte(body), &index); err != nil {
		t.Fatal(err)
	}
	for _, s := range index.Sitemaps {
		path, ok := strings.CutPrefix(s.Loc, "https://example.com")
		if !ok {
			t.Fatalf("a file at %s, not on the site", s.Loc)
		}
		file := client.Get(prefix + path).AssertOK().Body
		checkSitemapXML(t, file, "urlset")
		var doc urlsetDoc
		if err := xml.Unmarshal([]byte(file), &doc); err != nil {
			t.Fatal(err)
		}
		urls = append(urls, doc.URLs...)
	}
	return index, urls
}

func TestSitemapListsPublishedIndexableRecords(t *testing.T) {
	site := newSitemapSite(t)
	client, ids := site.client, site.ids
	index, urls := readSitemap(t, client, "")

	// Files of two records each, in ID order, starting after an ID; the
	// collection without a sitemap is left out.
	var files []string
	for _, s := range index.Sitemaps {
		files = append(files, s.Loc)
		if s.LastMod == "" {
			t.Errorf("%s has no lastmod", s.Loc)
		}
	}
	// Eligible in SQL: hello, lonely, moved, last (draft and noindex are
	// left out), so two files of posts; one of notes.
	want := []string{
		"https://example.com/sitemaps/notes.xml",
		"https://example.com/sitemaps/posts.xml",
		"https://example.com/sitemaps/posts.xml?after=" + ids["lonely"],
	}
	if !slices.Equal(files, want) {
		t.Fatalf("index files =\n%v\nwant\n%v", strings.Join(files, "\n"), strings.Join(want, "\n"))
	}

	byLoc := map[string]sitemapURL{}
	var locs []string
	for _, u := range urls {
		if _, dup := byLoc[u.Loc]; dup {
			t.Errorf("%s is listed twice", u.Loc)
		}
		byLoc[u.Loc] = u
		locs = append(locs, u.Loc)
	}
	wantLocs := []string{
		"https://example.com/notes/a-note",
		"https://example.com/posts/hello", "https://example.de/posts/hallo",
		"https://example.com/posts/lonely",
		"https://example.com/posts/last",
	}
	if !slices.Equal(locs, wantLocs) {
		t.Fatalf("entries =\n%s\nwant\n%s", strings.Join(locs, "\n"), strings.Join(wantLocs, "\n"))
	}

	// Every version lists itself and every other, then x-default, as the
	// head tags do; an untranslated record lists no locale it falls back
	// for.
	for _, loc := range []string{"https://example.com/posts/hello", "https://example.de/posts/hallo"} {
		var got []string
		for _, l := range byLoc[loc].Links {
			got = append(got, l.Rel+" "+l.HrefLang+" "+l.Href)
		}
		want := []string{
			"alternate en https://example.com/posts/hello",
			"alternate de https://example.de/posts/hallo",
			"alternate x-default https://example.com/posts/hello",
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s alternates = %v", loc, got)
		}
	}
	if links := byLoc["https://example.com/posts/lonely"].Links; len(links) != 0 {
		t.Errorf("an untranslated record lists %v", links)
	}

	// The share image, from the cover.
	hello := byLoc["https://example.com/posts/hello"]
	if len(hello.Images) != 1 || !strings.Contains(hello.Images[0].Loc, "/api/v1/media/"+ids["cover"]+"/variants/share/") {
		t.Errorf("hello's images = %+v", hello.Images)
	}
	if len(byLoc["https://example.com/posts/lonely"].Images) != 0 {
		t.Error("lonely has no image")
	}

	// lastmod is when what visitors see last changed: when a post was
	// published, when a note was saved.
	ctx := client.Context()
	reader := pannier.From(ctx).Site()
	post, err := reader.Collection("posts").Get(ctx, ids["lonely"])
	if err != nil {
		t.Fatal(err)
	}
	note, err := reader.Collection("notes").Get(ctx, ids["note"])
	if err != nil {
		t.Fatal(err)
	}
	for loc, at := range map[string]any{"https://example.com/posts/lonely": post["_published_at"], "https://example.com/notes/a-note": note["_updated_at"]} {
		want, err := time.Parse(time.RFC3339Nano, at.(string))
		if err != nil {
			t.Fatalf("%s: %v", loc, err)
		}
		if got := byLoc[loc].LastMod; got != want.UTC().Format(time.RFC3339) {
			t.Errorf("%s lastmod = %s, want %s", loc, got, want.UTC().Format(time.RFC3339))
		}
	}

	// A file of a collection without a sitemap is not there.
	client.Get("/sitemaps/hidden.xml").AssertNotFound()
	client.Get("/sitemaps/posts.xml?after=nope").AssertNotFound()
}

// A sitemap opened in a browser links to a stylesheet, by a path that works
// on the site and through the API; Pannier's own is there.
func TestSitemapsHaveAStylesheet(t *testing.T) {
	site := newSitemapSite(t)
	admin := site.client.WithToken(testkit.Token(t, site.client, "ada@example.com", "admin"))
	style := regexp.MustCompile(`<\?xml-stylesheet type="text/css" href="([^"]+)"\?>\n<(?:sitemapindex|urlset) `)
	for _, path := range []string{"/sitemap.xml", "/sitemaps/posts.xml", "/api/v1/seo/sitemap.xml", "/api/v1/seo/sitemaps/posts.xml"} {
		found := style.FindStringSubmatch(admin.Get(path).AssertOK().Body)
		if found == nil {
			t.Errorf("%s has no stylesheet", path)
			continue
		}
		base, _ := url.Parse(path)
		href, err := base.Parse(found[1])
		if err != nil {
			t.Fatal(err)
		}
		admin.Get(href.String()).AssertOK().
			AssertHeader("Content-Type", "text/css; charset=utf-8").
			AssertSee("sitemapindex, urlset {")
	}
	site.client.Get("/sitemaps/style.css").AssertHeader("Cache-Control", "public, max-age=31536000, immutable")
}

func TestSitemapOverTheAPI(t *testing.T) {
	site := newSitemapSite(t)
	client := site.client
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	// The same documents, with the site's URLs in them.
	if a, b := client.Get("/sitemap.xml").AssertOK().Body, admin.Get("/api/v1/seo/sitemap.xml").AssertOK().Body; a != b {
		t.Errorf("the API's index differs:\n%s\n%s", a, b)
	}
	if a, b := client.Get("/sitemaps/posts.xml").AssertOK().Body, admin.Get("/api/v1/seo/sitemaps/posts.xml").AssertOK().Body; a != b {
		t.Errorf("the API's file differs:\n%s\n%s", a, b)
	}
	admin.Get("/api/v1/seo/sitemap.xml").AssertHeader("X-Robots-Tag", "noindex, nofollow")
	// A token's answer is its own: it may see more than a guest.
	if cc := admin.Get("/api/v1/seo/sitemap.xml").Header.Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("a token's sitemap is cached publicly: %s", cc)
	}

	// The entries as JSON, a file at a time.
	_, xmlURLs := readSitemap(t, client, "")
	var fromXML, fromJSON []string
	for _, u := range xmlURLs {
		if strings.Contains(u.Loc, "/posts/") {
			fromXML = append(fromXML, u.Loc)
		}
	}
	after, pages := "", 0
	for {
		page := admin.GetJSON("/api/v1/seo/sitemap?collection=posts&after=" + after).AssertOK().JSON[map[string]any]()
		pages++
		for _, e := range page["data"].([]any) {
			entry := e.(map[string]any)
			fromJSON = append(fromJSON, entry["loc"].(string))
			if _, ok := entry["lastmod"].(string); !ok {
				t.Errorf("entry without lastmod: %v", entry)
			}
		}
		next, _ := page["next"].(string)
		if next == "" {
			break
		}
		after = next
	}
	if !slices.Equal(fromJSON, fromXML) || pages != 2 {
		t.Errorf("JSON entries (%d pages) = %v, want %v", pages, fromJSON, fromXML)
	}
	admin.GetJSON("/api/v1/seo/sitemap?collection=posts").AssertOK().
		AssertJSONPath("data.0.alternates.2.hreflang", "x-default").
		AssertJSONPath("data.1.loc", "https://example.de/posts/hallo")
	admin.GetJSON("/api/v1/seo/sitemap").AssertUnprocessable()
	admin.GetJSON("/api/v1/seo/sitemap?collection=hidden").AssertNotFound()

	// A guest sees the collections the Public role may read.
	client.Command("pannier:role public --allow notes=read").AssertSuccessful()
	var guest sitemapIndexDoc
	body := client.Get("/api/v1/seo/sitemap.xml").AssertOK().AssertHeader("Cache-Control", "public, max-age=3600").Body
	if err := xml.Unmarshal([]byte(body), &guest); err != nil {
		t.Fatal(err)
	}
	if len(guest.Sitemaps) != 1 || guest.Sitemaps[0].Loc != "https://example.com/sitemaps/notes.xml" {
		t.Errorf("a guest's index = %+v", guest.Sitemaps)
	}
	client.Get("/api/v1/seo/sitemaps/notes.xml").AssertOK()
	if status := client.Get("/api/v1/seo/sitemaps/posts.xml").Status; status != 401 && status != 403 {
		t.Errorf("a guest reads the posts' file: %d", status)
	}
	client.Get("/api/v1/seo/robots.txt").AssertOK().AssertSee("Sitemap: https://example.com/sitemap.xml")
}

func TestSitemapCaching(t *testing.T) {
	site := newSitemapSite(t)
	client := site.client
	res := client.Get("/sitemaps/posts.xml").AssertOK().AssertHeader("Cache-Control", "public, max-age=3600")
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	// The file is kept under its ETag.
	if kept, err := cache.Has(client.Context(), "pannier:sitemap:"+strings.Trim(etag, `"`)); err != nil || !kept {
		t.Errorf("the file is not in the cache store (%v)", err)
	}
	if again := client.Get("/sitemaps/posts.xml").AssertOK(); again.Body != res.Body || again.Header.Get("ETag") != etag {
		t.Error("the cached copy differs")
	}
	client.WithHeader("If-None-Match", etag).Get("/sitemaps/posts.xml").AssertNotModified()
	client.WithHeader("If-None-Match", `W/`+etag).Get("/sitemaps/posts.xml").AssertNotModified()

	// Saving a draft changes nothing visitors see; publishing does.
	ctx := client.Context()
	posts := pannier.From(ctx).System("test").Collection("posts")
	if _, err := posts.Update(ctx, site.ids["hello"], map[string]any{"title": "Hello again", "slug": "hello-again"}); err != nil {
		t.Fatal(err)
	}
	client.WithHeader("If-None-Match", etag).Get("/sitemaps/posts.xml").AssertNotModified()
	client.Travel(2 * time.Second)
	if _, err := posts.Publish(ctx, site.ids["hello"]); err != nil {
		t.Fatal(err)
	}
	changed := client.WithHeader("If-None-Match", etag).Get("/sitemaps/posts.xml").AssertOK()
	if changed.Header.Get("ETag") == etag || !strings.Contains(changed.Body, "/posts/hello-again") {
		t.Errorf("after publishing, ETag %s and\n%s", changed.Header.Get("ETag"), changed.Body)
	}
	// The second file did not change.
	second := "/sitemaps/posts.xml?after=" + site.ids["lonely"]
	tag := client.Get(second).AssertOK().Header.Get("ETag")
	client.WithHeader("If-None-Match", tag).Get(second).AssertNotModified()

	// The index has an ETag of its own.
	index := client.Get("/sitemap.xml").AssertOK().Header.Get("ETag")
	client.WithHeader("If-None-Match", index).Get("/sitemap.xml").AssertNotModified()
}

func TestSitemapImages(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "albums", Singular: "Album", SEO: &schema.SEO{}, Fields: []*schema.Field{
			schema.Text("title"), schema.Slug("slug", "title"), schema.Media("photo"), schema.RichText("body", schema.AllowImages),
		}})
		cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true), SitemapImages: true,
			Routes: map[string]pannier.Route{"albums": {Path: "/albums/{slug}"}}}
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	upload := func(name string) string {
		r, err := sys.Upload(ctx, pngFile(t, name, 20, 10), nil)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	share, photo, inline := upload("share.png"), upload("photo.png"), upload("inline.png")
	_, err := sys.Collection("albums").Create(ctx, map[string]any{
		"title": "Summer", "seo_image": share, "photo": photo,
		"body": map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "image", "attrs": map[string]any{"media": inline}},
			map[string]any{"type": "image", "attrs": map[string]any{"media": photo}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc urlsetDoc
	if err := xml.Unmarshal([]byte(client.Get("/sitemaps/albums.xml").AssertOK().Body), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.URLs) != 1 {
		t.Fatalf("entries = %+v", doc.URLs)
	}
	var got []string
	for _, img := range doc.URLs[0].Images {
		got = append(got, img.Loc)
	}
	// The share image's share variant first, then each other image once.
	if len(got) != 3 || !strings.Contains(got[0], share+"/variants/share/") ||
		!strings.Contains(got[1], photo) || !strings.Contains(got[2], inline) {
		t.Errorf("images = %v", got)
	}
}

// withHostileURLs routes records by their title, as written.
func withHostileURLs(cfg *pannier.Config) {
	cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "odd", Singular: "Odd", Fields: []*schema.Field{schema.Text("title")}})
	cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true), Routes: map[string]pannier.Route{
		"odd": {Func: func(_ context.Context, in pannier.RouteInput) (string, error) {
			title, _ := in.Record["title"].(string)
			return "/odd/" + title, nil
		}},
	}}
}

func TestSitemapEscapesHostileURLs(t *testing.T) {
	client, cms := newApp(t, withHostileURLs, nil)
	ctx := client.Context()
	hostile := `a&b<c>"d'</loc><script>alert(1)</script>` + "\x01"
	if _, err := cms.System("test").Collection("odd").Create(ctx, map[string]any{"title": hostile}); err != nil {
		t.Fatal(err)
	}
	body := client.Get("/sitemaps/odd.xml").AssertOK().Body
	if strings.Contains(body, "<script>") || strings.Contains(body, "</loc><script") {
		t.Fatalf("the URL is not escaped:\n%s", body)
	}
	checkSitemapXML(t, body, "urlset")
	var doc urlsetDoc
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	want := "https://example.com/odd/" + strings.ReplaceAll(hostile, "\x01", "�")
	if len(doc.URLs) != 1 || doc.URLs[0].Loc != want {
		t.Errorf("entries = %+v, want %q", doc.URLs, want)
	}
}

// helloRoute is an application's own page.
func helloRoute(route *routing.Router, _ *config.Config) {
	route.Get("/hello", func(*web.Request) *web.Response { return web.Text("Hello") })
}

// siteRoutes are an application's own page and robots.txt.
func siteRoutes(route *routing.Router, cfg *config.Config) {
	helloRoute(route, cfg)
	route.Get("/robots.txt", func(*web.Request) *web.Response { return web.Text("User-agent: *\nDisallow: /mine\n") })
}

func TestRobotsTxt(t *testing.T) {
	site := newSitemapSite(t)
	site.client.Get("/robots.txt").AssertOK().
		AssertHeader("Content-Type", "text/plain; charset=utf-8").
		AssertHeader("Cache-Control", "public, max-age=3600").
		AssertSee("User-agent: *\nDisallow:\nDisallow: /search\n\nUser-agent: GPTBot\nDisallow: /\n\nSitemap: https://example.com/sitemap.xml\n")
	if body := site.client.Get("/robots.txt").Body; strings.Count(body, "Sitemap:") != 1 {
		t.Errorf("robots.txt =\n%s", body)
	}
}

func TestAnApplicationRouteWins(t *testing.T) {
	// An application's own robots.txt wins; Pannier serves the rest.
	client, _ := testkit.NewAppWith(t, withSitemaps, laravel.Options{Routes: laravel.Routes{Web: siteRoutes}}, nil)
	client.Get("/robots.txt").AssertOK().AssertSee("Disallow: /mine")
	client.Get("/sitemap.xml").AssertOK().AssertSee("<sitemapindex")
	client.Get("/sitemaps/posts.xml").AssertOK().AssertSee("<urlset")
}

// A sitemap of the application's own beside Pannier's takes only its path; a
// pattern over them takes them all.
func TestAnApplicationsOwnSitemapFile(t *testing.T) {
	serve := func(path string) laravel.Options {
		return laravel.Options{Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get(path, func(*web.Request) *web.Response { return web.Text("mine") })
		}}}
	}
	t.Run("beside", func(t *testing.T) {
		client, _ := testkit.NewAppWith(t, withSitemaps, serve("/sitemaps/guides.xml"), nil)
		client.Get("/sitemaps/guides.xml").AssertOK().AssertSee("mine")
		client.Get("/sitemaps/posts.xml").AssertOK().AssertSee("<urlset")
	})
	t.Run("one of them", func(t *testing.T) {
		client, _ := testkit.NewAppWith(t, withSitemaps, serve("/sitemaps/posts.xml"), nil)
		client.Get("/sitemaps/posts.xml").AssertOK().AssertSee("mine")
		client.Get("/sitemaps/notes.xml").AssertOK().AssertSee("<urlset")
	})
	t.Run("all of them", func(t *testing.T) {
		client, _ := testkit.NewAppWith(t, withSitemaps, serve("/sitemaps/{name}"), nil)
		client.Get("/sitemaps/posts.xml").AssertOK().AssertSee("mine")
	})
}

// notIndexed is withSitemaps leaving Site.Index to APP_ENV.
func notIndexed(cfg *pannier.Config) {
	withSitemaps(cfg)
	cfg.Site.Index = nil
}

func TestNotIndexedOutsideProduction(t *testing.T) {
	client, cms := testkit.NewAppWith(t, notIndexed, laravel.Options{Routes: laravel.Routes{Web: helloRoute}}, nil)
	ctx := client.Context()
	if body := client.Get("/robots.txt").AssertOK().Body; body != "User-agent: *\nDisallow: /\n" {
		t.Errorf("robots.txt outside production =\n%s", body)
	}
	posts := cms.System("test").Collection("posts")
	post, err := posts.Create(ctx, map[string]any{"title": "Hello", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := posts.Get(ctx, post["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if s := got[pannier.SEOKey].(*seo.Meta); s.Robots != "noindex, nofollow" {
		t.Errorf("_seo.robots = %q", s.Robots)
	}
	page, err := cms.Site().SEOPage(ctx, seo.Page{Title: "Articles", Path: "/articles"})
	if err != nil || page.Robots != "noindex, nofollow" {
		t.Errorf("SEOPage robots = %v, %v", page, err)
	}

	// The application's pages, the admin and the API.
	client.Get("/hello").AssertOK().AssertHeader("X-Robots-Tag", "noindex")
	client.Get("/admin/login").AssertHeader("X-Robots-Tag", "noindex, nofollow")
	client.GetJSON("/api/v1/notes").AssertHeader("X-Robots-Tag", "noindex, nofollow")
	// The editor's preview says the site is not indexed.
	b := browser(t, client, "eve@example.com", "admin")
	b.PostJSON("/admin/collections/posts/seo", map[string]any{"values": map[string]any{"title": "New"}}).AssertOK().
		AssertJSONPath("indexed", false).
		AssertJSONPath("seo.robots", "noindex, nofollow")
}

func TestIndexedInProduction(t *testing.T) {
	// In production the site is indexed, and its pages say nothing.
	prod, _ := testkit.NewAppWith(t, notIndexed, laravel.Options{Routes: laravel.Routes{Web: helloRoute}}, map[string]string{"APP_ENV": "production", "APP_URL": "http://example.com"})
	prod.Get("/hello").AssertOK().AssertHeaderMissing("X-Robots-Tag")
	prod.Get("/sitemap.xml").AssertOK()
	prod.Get("/robots.txt").AssertOK().AssertSee("Sitemap: https://example.com/sitemap.xml")
	prod.Get("/admin/login").AssertHeader("X-Robots-Tag", "noindex, nofollow")
}

func TestSitemapNeedsASiteAddress(t *testing.T) {
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		withSitemaps(cfg)
		cfg.Site.URL = ""
	}, laravel.Options{}, map[string]string{"APP_URL": ""})
	client.Get("/robots.txt").AssertNotFound()
	client.Get("/sitemap.xml").AssertNotFound()
}

func TestSitemapFilesStartAfterAnID(t *testing.T) {
	// The store splits a collection's records into files of the size
	// asked, each starting after the last ID of the one before.
	client, cms := newApp(t, withSitemaps, nil)
	ctx := client.Context()
	notes := cms.System("test").Collection("notes")
	var created []string
	for i := range 5 {
		r, err := notes.Create(ctx, map[string]any{"title": "Note " + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, r["id"].(string))
	}
	files, err := engine.Store(cms).SitemapFiles(ctx, access.SystemPrincipal("test"), "notes", 2)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(created)
	want := []store.SitemapFile{{Count: 2}, {After: created[1], Count: 2}, {After: created[3], Count: 1}}
	if len(files) != len(want) {
		t.Fatalf("files = %+v", files)
	}
	for i, f := range files {
		if f.After != want[i].After || f.Count != want[i].Count || f.LastMod.IsZero() {
			t.Errorf("file %d = %+v, want %+v", i, f, want[i])
		}
	}
}
