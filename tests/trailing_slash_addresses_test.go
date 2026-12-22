package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/seo"
)

// The addresses Pannier writes with Site.TrailingSlash (ADR 0033, note of
// 2026-12-20, section 1). Without it, the tests of each feature check
// the form without the slash.

func withSlash(configure func(*pannier.Config)) func(*pannier.Config) {
	return func(cfg *pannier.Config) {
		configure(cfg)
		cfg.Site.TrailingSlash = true
	}
}

// linkEnd is a Markdown link's address in llms.txt.
var linkEnd = regexp.MustCompile(`\]\((https://[^)]+)\)`)

func TestTrailingSlashInEveryAddress(t *testing.T) {
	site := newLLMsSite(t, withSlash(withLLMs))
	client := site.client
	ctx := client.Context()
	cms := pannier.From(ctx)

	// llms.txt lists the pages with the slash.
	want := linkEnd.ReplaceAllString(wantLLMs, "]($1/)")
	if body := client.Get("/llms.txt").AssertOK().Body; body != want {
		t.Errorf("llms.txt =\n%s\nwant\n%s", body, want)
	}

	// So does the sitemap, every <loc> and hreflang link; the sitemap
	// files keep their own addresses.
	index, urls := readSitemap(t, client, "")
	for _, s := range index.Sitemaps {
		if !strings.Contains(s.Loc, ".xml") {
			t.Errorf("a sitemap file at %s", s.Loc)
		}
	}
	if len(urls) == 0 {
		t.Fatal("no sitemap entries")
	}
	for _, u := range urls {
		if !strings.HasSuffix(u.Loc, "/") {
			t.Errorf("sitemap entry %s has no slash", u.Loc)
		}
		for _, l := range u.Links {
			if !strings.HasSuffix(l.Href, "/") {
				t.Errorf("%s: link %s %s has no slash", u.Loc, l.HrefLang, l.Href)
			}
		}
	}

	// _url and _seo, in REST and the local API.
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	hello := site.ids["hello"]
	api.GetJSON("/api/v1/posts/"+hello).AssertOK().
		AssertJSONPath("_url", "https://example.com/posts/hello/").
		AssertJSONPath("_seo.canonical", "https://example.com/posts/hello/").
		AssertJSONPath("_seo.alternates.0.url", "https://example.com/posts/hello/").
		AssertJSONPath("_seo.alternates.1.url", "https://example.de/posts/hallo/")
	rec, err := cms.Site().Collection("posts").Locale("de").Get(ctx, hello)
	if err != nil || rec[pannier.URLKey] != "https://example.de/posts/hallo/" {
		t.Errorf("_url in German = %v, %v", rec[pannier.URLKey], err)
	}

	// The site's home in each locale: the root of a host keeps its one
	// slash, and a locale's home under a path gets one.
	homes := map[string]string{"en": "https://example.com/", "fr": "https://example.com/fr/", "de": "https://example.de/"}
	for locale, home := range homes {
		page, err := cms.Site().SEOPage(ctx, seo.Page{Path: "/", Locale: locale, Locales: []string{"en", "fr", "de"}})
		if err != nil {
			t.Fatal(err)
		}
		if page.Canonical != home {
			t.Errorf("%s: the home page = %s, want %s", locale, page.Canonical, home)
		}
		for _, a := range page.Alternates {
			if a.HrefLang != "x-default" && a.URL != homes[a.HrefLang] {
				t.Errorf("%s: alternate %s = %s", locale, a.HrefLang, a.URL)
			}
		}
		client.GetJSON("/api/v1/seo/site?locale="+locale).AssertOK().AssertJSONPath("url", home)
	}
	// A page that is not a record, as a view passes it (the kernel has
	// trimmed the slash): the slash goes before the query.
	for path, want := range map[string]string{
		"/articles":          "https://example.com/articles/",
		"/articles?page=2":   "https://example.com/articles/?page=2",
		"/articles/?page=2":  "https://example.com/articles/?page=2",
		"/?page=2":           "https://example.com/?page=2",
		"/feed.xml":          "https://example.com/feed.xml",
		"/files/menu.pdf":    "https://example.com/files/menu.pdf",
		"/articles#comments": "https://example.com/articles/#comments",
	} {
		page, err := cms.Site().SEOPage(ctx, seo.Page{Title: "Articles", Path: path})
		if err != nil {
			t.Fatal(err)
		}
		if page.Canonical != want {
			t.Errorf("SEOPage(%s) = %s, want %s", path, page.Canonical, want)
		}
	}
	paged, err := cms.Site().SEOPage(ctx, seo.Page{Path: "/?page=2", Locale: "fr"})
	if err != nil || paged.Canonical != "https://example.com/fr/?page=2" {
		t.Fatalf("the second page in French = %v, %v", paged, err)
	}
	// The home page's structured data names the site at its home.
	if ld := string(paged.JSONLD); !strings.Contains(ld, `"https://example.com/fr/"`) || strings.Contains(ld, `"https://example.com/fr"`) {
		t.Errorf("the home page's JSON-LD = %s", ld)
	}
}

// A redirect's target is in the site's form, so a visitor gets one hop,
// for exact, prefix and to_record rules, from either form of the old path.
func TestTrailingSlashRedirectTargets(t *testing.T) {
	for _, on := range []bool{true, false} {
		name := map[bool]string{true: "on", false: "off"}[on]
		t.Run(name, func(t *testing.T) {
			s, following, _ := newSlashSite(t, on)
			about := s.create("pages", map[string]any{"title": "About"})
			s.create("redirects", map[string]any{"from": "/old", "to": "/pages/about"})
			s.create("redirects", map[string]any{"from": "/blog", "match": "prefix", "to": "/pages"})
			s.create("redirects", map[string]any{"from": "/legacy", "to_record": "pages:" + about})
			s.create("redirects", map[string]any{"from": "/section", "match": "prefix", "to_record": "pages:" + about})
			s.create("redirects", map[string]any{"from": `/items/(\d+)`, "match": "regex", "to": "/pages/item-$1"})
			slash := map[bool]string{true: "/", false: ""}[on]
			for _, from := range []string{"", "/"} {
				for _, c := range []slashCase{
					{"GET", "/old" + from, 301, "/pages/about" + slash},
					{"GET", "/old" + from + "?ref=mail", 301, "/pages/about" + slash + "?ref=mail"},
					{"GET", "/blog/about" + from, 301, "/pages/about" + slash},
					{"GET", "/legacy" + from, 301, "https://example.com/pages/about" + slash},
					{"GET", "/section/team" + from, 301, "https://example.com/pages/about/team" + slash},
					{"GET", "/items/7" + from, 301, "/pages/item-7" + slash},
				} {
					c.check(t, s.client)
				}
			}
			for _, p := range []string{"/old", "/old/", "/blog/about/", "/legacy"} {
				if res := following.Get(p); res.Status != 200 || len(res.Redirects) != 1 {
					t.Errorf("following %s = %d after %d redirects", p, res.Status, len(res.Redirects))
				}
			}
			// The API gives a front end the same target.
			api := s.client.WithToken(testkit.Token(t, following, "ada@example.com", "admin"))
			api.GetJSON("/api/v1/seo/redirect?path=/old/").AssertOK().
				AssertJSONPath("to", "https://example.com/pages/about"+slash)
			// The list keeps the stored form, without the slash.
			api.GetJSON("/api/v1/seo/redirects").AssertOK().AssertJSONPath("data.0.from", "/blog")
		})
	}
}

// Turning the option on writes nothing, and a later publish does not take
// the slash for a move: an automatic redirect is added only when the path
// itself changes, stored without the slash, and served in one hop.
func TestTrailingSlashAddsNoRedirectForTheForm(t *testing.T) {
	s, following, _ := newSlashSite(t, true)
	about := s.create("pages", map[string]any{"title": "About"})
	if rules := s.rules(); len(rules) != 0 {
		t.Fatalf("after the first publish: %v", rules)
	}
	s.update("pages", about, map[string]any{"title": "About us"})
	if rules := s.rules(); len(rules) != 0 {
		t.Fatalf("after a publish at the same path: %v", rules)
	}
	s.update("pages", about, map[string]any{"slug": "about-us"})
	rules := s.rules()
	if len(rules) != 1 || !strings.HasPrefix(rules[0], "/pages/about → pages:") {
		t.Fatalf("after a move: %v", rules)
	}
	slashCase{"GET", "/pages/about/", 301, "https://example.com/pages/about-us/"}.check(t, s.client)
	if res := following.Get("/pages/about"); res.Status != 200 || len(res.Redirects) != 1 {
		t.Errorf("following the old path = %d after %d redirects", res.Status, len(res.Redirects))
	}
}

// Pannier's route and url view functions replace Laravel Go's while the
// option is on; menus link to pages with the slash and mark the current
// one in either form.
func TestTrailingSlashViewFunctions(t *testing.T) {
	views := fstest.MapFS{"nav.html": {Data: []byte(`{{range menu "main"}}` +
		`<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a>{{end}}` +
		`|{{route "page.show" "team"}}|{{route "page.show" "slug" "team" "page" 2}}|{{route "pannier.preview.exit"}}` +
		`|{{url "/pages/team"}}|{{url "pages/team?x=1"}}|{{url "/feed.xml"}}|{{url "/"}}|{{url "https://elsewhere.example/a"}}|{{url "/api/v1/pages"}}|`)}}
	nav := func(r *web.Request) *web.Response { return web.View("nav", nil) }
	client, _ := testkit.NewAppWith(t, withSlash(menuSite(false)), laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/pages/{slug}", nav).Name("page.show")
		}},
	}, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	about := api.PostJSON("/api/v1/pages", map[string]any{"title": "About", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	team := api.PostJSON("/api/v1/pages", map[string]any{"title": "Team", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/menus", map[string]any{"title": "Main", "key": "main", "items": []any{
		map[string]any{"link": pageLink(about)}, map[string]any{"link": pageLink(team)},
	}}).AssertCreated()

	client.Get("/pages/team/").AssertOK().
		AssertSee(`<a href="https://example.com/pages/about/">About</a><a href="https://example.com/pages/team/" aria-current="page">Team</a>`).
		AssertSee(`|http://example.com/pages/team/|http://example.com/pages/team/?page=2|http://example.com/pannier/preview/exit|`).
		AssertSee(`|http://example.com/pages/team/|http://example.com/pages/team/?x=1|http://example.com/feed.xml|http://example.com/|https://elsewhere.example/a|http://example.com/api/v1/pages|`)
}

// Preview and the edit bar link to the page in the site's form, so opening
// a draft is not followed by a 301.
func TestTrailingSlashPreviewLinks(t *testing.T) {
	client, cms := newSiteClient(t, func(c *pannier.Config) { c.Site.TrailingSlash = true })
	sys := cms.System("Test")
	a, err := sys.Collection("articles").Create(client.Context(), map[string]any{"title": "Engines", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	if _, err := sys.Collection("articles").Update(client.Context(), id, map[string]any{"title": "Engines, revised"}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	link := client.PostJSON("/admin/collections/articles/"+id+"/preview", map[string]any{}).AssertOK().JSON[map[string]any]()
	if u, _ := link["url"].(string); !strings.HasSuffix(u, "&path=%2Farticles%2Fengines%2F") {
		t.Errorf("the preview link = %v", link["url"])
	}
	// The edit bar on the published page offers the draft at the page's
	// address in the site's form.
	page := client.Get("/articles/engines/").AssertOK().AssertSee("<pannier-edit-bar")
	if !strings.Contains(page.Body, "path=%2Farticles%2Fengines%2F") {
		t.Errorf("the edit bar's draft link has not the site's form:\n%s", page.Body)
	}
	// Opening the draft is one redirect, to the page itself.
	draft := client.WithoutRedirects().Get(link["url"].(string))
	if loc := draft.Header.Get("Location"); loc != "/articles/engines/" {
		t.Errorf("opening the draft goes to %q", loc)
	}
}

// Tree pages and their breadcrumbs end with the slash; moving a page adds
// redirects stored without it and served with it.
func TestTrailingSlashTreePages(t *testing.T) {
	client, cms := testkit.NewAppWith(t, withSlash(withTree), laravel.Options{Routes: laravel.Routes{Web: treeRoutes}}, nil)
	s := redirectSite{t: t, client: client.WithoutRedirects(), cms: cms, ctx: client.Context()}
	about := s.create("pages", map[string]any{"title": "About", "_publish": true})
	team := s.create("pages", map[string]any{"title": "Team", "parent": about, "_publish": true})
	rec, err := s.q("pages").Get(s.ctx, team)
	if err != nil {
		t.Fatal(err)
	}
	if rec[pannier.URLKey] != "https://example.com/about/team/" {
		t.Errorf("_url = %v", rec[pannier.URLKey])
	}
	data, _ := json.Marshal(rec[pannier.BreadcrumbsKey])
	if want := `[{"id":"` + about + `","title":"About","url":"https://example.com/about/"},{"id":"` + team + `","title":"Team","url":"https://example.com/about/team/"}]`; string(data) != want {
		t.Errorf("breadcrumbs =\n%s\nwant\n%s", data, want)
	}
	s.update("pages", about, map[string]any{"slug": "about-us"})
	s.publish("pages", about)
	s.wantRules("/about → pages:"+about+" (automatic, en)", "/about/team → pages:"+team+" (automatic, en)")
	s.client.Get("/about/team/").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/about-us/team/")
}

// The editor's "same address" check reads a page's placeholders back from
// an address that ends with the slash.
func TestTrailingSlashSameAddressCheck(t *testing.T) {
	client, cms := newApp(t, withSlash(withChecks), nil)
	ctx := client.Context()
	hello := publishPost(t, ctx, cms.System("test").Collection("posts"), "", map[string]any{"title": "Hello"})
	if _, err := cms.System("test").Collection("redirects").Create(ctx, map[string]any{"from": "/posts/old", "to": "/elsewhere"}); err != nil {
		t.Fatal(err)
	}
	b := browser(t, client, "ada@example.com", "admin")
	if a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{"title": "Other", "slug": "hello"}}); !hasCheck(a, seo.CheckSameURL, "Hello", "/posts/hello/") {
		t.Errorf("another page's address: %v", a["checks"])
	}
	if a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{"title": "Other", "slug": "old"}}); !hasCheck(a, seo.CheckSameURL, "/posts/old") {
		t.Errorf("a redirect's address: %v", a["checks"])
	}
	if a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{"title": "Other", "slug": "unique"}}); hasCheck(a, seo.CheckSameURL) {
		t.Errorf("a free address: %v", a["checks"])
	}
	// A move is told in the site's form, here and in the publish dialog.
	if a := seoAsk(t, b, "posts", map[string]any{"id": hello, "values": map[string]any{"slug": "moved"}}); !hasCheck(a, seo.CheckURLChange, "/posts/hello/", "/posts/moved/") {
		t.Errorf("a moved page: %v", a["checks"])
	}
}

// Content.PagePath gives a link written by hand the site's form, in either
// mode, and leaves alone what has one form.
func TestPagePathGivesTheSitesForm(t *testing.T) {
	for _, slash := range []bool{false, true} {
		t.Run(fmt.Sprint(slash), func(t *testing.T) {
			_, cms := newApp(t, func(cfg *pannier.Config) { cfg.Site.TrailingSlash = slash }, nil)
			end := ""
			if slash {
				end = "/"
			}
			for path, want := range map[string]string{
				"/articles":                 "/articles" + end,
				"/articles/":                "/articles" + end,
				"/book/rooms?guests=2#top":  "/book/rooms" + end + "?guests=2#top",
				"/de":                       "/de" + end,
				"https://example.com/rooms": "https://example.com/rooms" + end,
				"https://example.com":       "https://example.com",
				"/":                         "/",
				"/?page=2":                  "/?page=2",
				"/feed.xml":                 "/feed.xml",
				"/api/v1/articles":          "/api/v1/articles",
				"/admin/media":              "/admin/media",
				"#top":                      "#top",
				"":                          "",
			} {
				if got := cms.Site().PagePath(path); got != want {
					t.Errorf("TrailingSlash %v: PagePath(%q) = %q, want %q", slash, path, got, want)
				}
			}
		})
	}
}
