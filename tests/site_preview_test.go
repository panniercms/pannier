package tests

import (
	"html"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Live preview on a site the application renders itself (ADR 0032): the
// edit bar and the draft view.

// newSiteClient runs Pannier with articles (drafts) at /articles/{slug} and
// a page that renders one, reading as pannier.Reader says.
func newSiteClient(t *testing.T, configure ...func(*pannier.Config)) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	cfg := pannier.Config{
		Collections: []*schema.Collection{
			{Name: "authors", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
			{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Slug("slug", "title", schema.Unique),
				schema.Relation("author", "authors"),
			}},
		},
		Site: pannier.Site{Routes: map[string]pannier.Route{"articles": {Path: "/articles/{slug}"}}},
	}
	for _, c := range configure {
		c(&cfg)
	}
	cms := pannier.MustNew(cfg)
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	testkit.OnlySite(t)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{cms},
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/articles/{slug}", func(r *web.Request) *web.Response {
				c, draft := pannier.From(r).Reader(r)
				a, err := c.Collection("articles").Where("slug", pannier.Eq, r.PathValue("slug")).
					Expand("author").Draft(draft).First(r)
				if err != nil {
					return web.Fail(err)
				}
				name := ""
				if au, ok := a["author"].(store.Record); ok {
					name, _ = au["name"].(string)
				}
				return web.HTML("<!doctype html><html><body><h1>" + html.EscapeString(a["title"].(string)) + "</h1><p>by " + html.EscapeString(name) + "</p></body></html>")
			})
			// The same page with click-to-edit marks (ADR 0032, phase 2).
			route.Get("/marked/{slug}", func(r *web.Request) *web.Response {
				g := pannier.From(r)
				c, draft := g.Reader(r)
				a, err := c.Collection("articles").Where("slug", pannier.Eq, r.PathValue("slug")).Draft(draft).First(r)
				if err != nil {
					return web.Fail(err)
				}
				field := r.URL.Query().Get("field")
				if field == "" {
					field = "title"
				}
				title, err := g.Editable(r, a, strings.Split(field, ".")...)
				if err != nil {
					return web.Fail(err)
				}
				author, err := g.Editable(r, "authors:x1", "name")
				if err != nil {
					return web.Fail(err)
				}
				return web.HTML("<!doctype html><html><body><h1" + string(title) + ">" + html.EscapeString(a["title"].(string)) + "</h1><p" + string(author) + ">Ann</p></body></html>")
			})
			route.Get("/about", func(r *web.Request) *web.Response {
				return web.HTML("<html><body>About</body></html>")
			})
		}},
	},
		laraveltest.Env(map[string]string{
			"APP_ENV": "testing", "APP_URL": "http://site.test",
			"APP_KEY":       "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_CIPHER":    "aes-256-gcm",
			"BCRYPT_ROUNDS": "4", "DATABASE_URL": url,
			"SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync", "OTEL_SDK_DISABLED": "true",
		}),
		laraveltest.RefreshDatabase,
	)
	plan, err := store.PlanMigration(client.Context(), cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client, cms
}

var draftLink = regexp.MustCompile(`href="(/pannier/preview\?token=pannier_pv1_[^"]+)"`)

func TestEditBarIsForSignedInEditorsOnly(t *testing.T) {
	client, cms := newSiteClient(t)
	sys := cms.System("Test")
	a, err := sys.Collection("articles").Create(client.Context(), map[string]any{"title": "Engines", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)

	// A visitor gets the page as the application wrote it.
	visitor := client.Get("/articles/engines").AssertOK().AssertSee("Engines").AssertDontSee("pannier-edit-bar")
	if cc := visitor.Header.Get("Cache-Control"); strings.Contains(cc, "no-store") {
		t.Errorf("a visitor's page is %q", cc)
	}

	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	page := client.Get("/articles/engines").AssertOK().
		AssertHeader("Cache-Control", "private, no-store").
		AssertSee("<pannier-edit-bar").
		AssertSee(`shadowrootmode="open"`).
		AssertSee(`href="/admin/collections/articles/` + id + `"`).
		AssertSee("Published").
		AssertDontSee("View draft")
	// The bar is the page's last thing, inside <body>.
	if i, j := strings.Index(page.Body, "<pannier-edit-bar"), strings.Index(page.Body, "</body>"); i < 0 || j < i {
		t.Errorf("the bar is not before </body>:\n%s", page.Body)
	}
	// A page that shows no record gets no bar, but is still private.
	client.Get("/about").AssertOK().AssertDontSee("pannier-edit-bar").AssertHeader("Cache-Control", "private, no-store")
	// The admin's preview column frames the page and has its own tools.
	client.WithHeader("Sec-Fetch-Dest", "iframe").Get("/articles/engines").AssertOK().AssertDontSee("pannier-edit-bar").AssertDontSee("preview/v1.js")

	// A visitor in another browser still gets nothing.
	client.NewBrowser().Get("/articles/engines").AssertOK().AssertDontSee("pannier-edit-bar")

}

// The bar turns off with Preview.EditBar; pages stay private. (A test of
// its own: two applications in one test would share one PostgreSQL
// database, each waiting for the other's transaction.)
func TestEditBarTurnsOff(t *testing.T) {
	off, cms2 := newSiteClient(t, func(c *pannier.Config) { c.Preview.EditBar = new(false) })
	if _, err := cms2.System("Test").Collection("articles").Create(off.Context(), map[string]any{"title": "Engines", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	off.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	off.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	off.Get("/articles/engines").AssertOK().AssertDontSee("pannier-edit-bar").AssertHeader("Cache-Control", "private, no-store")
}

func TestEditBarOpensTheDraftView(t *testing.T) {
	client, cms := newSiteClient(t)
	ctx := client.Context()
	sys := cms.System("Test")
	ann, _ := sys.Collection("authors").Create(ctx, map[string]any{"name": "Ann"})
	a, err := sys.Collection("articles").Create(ctx, map[string]any{"title": "Engines", "author": ann["id"], "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	// A saved change that is not published.
	if _, err := sys.Collection("articles").Update(ctx, id, map[string]any{"title": "Engines, revised"}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	page := client.Get("/articles/engines").AssertOK().AssertSee("<h1>Engines</h1>").
		AssertSee("Published, with unpublished changes").AssertSee("View draft")
	m := draftLink.FindStringSubmatch(page.Body)
	if m == nil {
		t.Fatalf("no draft link in\n%s", page.Body)
	}
	enter := html.UnescapeString(m[1])

	// Entering keeps the token in a cookie and drops it from the address.
	draft := client.Get(enter).AssertOK().
		AssertSee("<h1>Engines, revised</h1>").
		AssertSee("Viewing the draft").
		AssertSee("View published").
		AssertHeader("Cache-Control", "private, no-store")
	if first := draft.Redirects[0]; !strings.HasPrefix(first.Header.Get("Location"), "/articles/engines") || strings.Contains(first.Header.Get("Location"), "token") {
		t.Errorf("redirected to %q", first.Header.Get("Location"))
	}

	// The editor's unsaved values are laid over the draft.
	token := regexp.MustCompile(`pannier_pv1_[A-Za-z0-9_.-]+`).FindString(enter)
	p, _, err := engine.Of(cms).CheckPreview(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	skipped, err := engine.Of(cms).SavePreviewValues(ctx, p, token, map[string]any{"title": "Engines, as typed", "author": 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 1 || skipped[0] != "author" {
		t.Errorf("skipped %v", skipped)
	}
	client.Get("/articles/engines").AssertOK().AssertSee("<h1>Engines, as typed</h1>").AssertSee("by Ann")
	// Someone else cannot change what the preview shows.
	other := access.Principal{Kind: access.User, ID: "someone-else", Role: "admin"}
	if _, err := engine.Of(cms).SavePreviewValues(ctx, other, token, map[string]any{"title": "Hacked"}); err == nil {
		t.Error("another user saved values for the preview")
	}

	// Framed by the admin's preview column, the draft view gets the helper
	// instead of the bar.
	client.WithHeader("Sec-Fetch-Dest", "iframe").Get("/articles/engines").AssertOK().
		AssertDontSee("pannier-edit-bar").AssertSee(`<script src="/admin/preview/v1.js?v=` + preview.Hash + `" data-pannier-admin="/" data-pannier-mode="server" defer></script>`)

	// Leaving forgets the token.
	client.Get("/pannier/preview/exit?path=/articles/engines").AssertOK().AssertSee("<h1>Engines</h1>").AssertDontSee("Viewing the draft")

	// A visitor with the token's cookie sees the draft only while the
	// editor may: taking Read drafts away ends it.
	visitor := client.NewBrowser()
	visitor.Get(enter).AssertOK().AssertSee("Engines, as typed").AssertDontSee("pannier-edit-bar").AssertHeader("Cache-Control", "private, no-store")
	client.Command("pannier:role editor --allow *=read,create,update,delete,publish").AssertSuccessful()
	visitor.Get("/articles/engines").AssertOK().AssertSee("<h1>Engines</h1>")
}

func TestPreviewRouteRefusesBadTokens(t *testing.T) {
	client, _ := newSiteClient(t)
	client.Get("/pannier/preview?token=pannier_pv1_nope.nope&path=/articles/x").AssertForbidden()
	client.Get("/pannier/preview?path=/").AssertForbidden()
}

func TestPreviewConfigIsChecked(t *testing.T) {
	cols := func() []*schema.Collection {
		return []*schema.Collection{{Name: "articles", Fields: []*schema.Field{
			schema.Text("title"), schema.Slug("slug", "title"), schema.RichText("body"),
		}}}
	}
	for _, tc := range []struct {
		name string
		p    pannier.Preview
		site pannier.Site
		want string
	}{
		{"no token", pannier.Preview{URLs: map[string]string{"articles": "https://example.com/p?id={id}"}}, pannier.Site{}, "no {token}"},
		{"unknown field", pannier.Preview{URLs: map[string]string{"articles": "https://example.com/{nope}?t={token}"}}, pannier.Site{}, "{nope} is not a field"},
		{"rich text", pannier.Preview{URLs: map[string]string{"articles": "https://example.com/{body}?t={token}"}}, pannier.Site{}, "{body} is a richtext field"},
		{"path unrouted", pannier.Preview{URLs: map[string]string{"articles": "https://example.com{path}?t={token}"}}, pannier.Site{}, "{path} needs the collection in Site.Routes"},
		{"not a URL", pannier.Preview{URLs: map[string]string{"articles": "example.com/?t={token}"}}, pannier.Site{}, "absolute http or https URL"},
		{"unknown collection", pannier.Preview{URLs: map[string]string{"pages": "https://example.com/?t={token}"}}, pannier.Site{}, `names "pages"`},
		{"breakpoint", pannier.Preview{Breakpoints: []pannier.Breakpoint{{Name: "watch", Width: 100}}}, pannier.Site{}, "Breakpoints[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pannier.New(pannier.Config{Collections: cols(), Preview: tc.p, Site: tc.site})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	ok := pannier.Config{Collections: cols(), Preview: pannier.Preview{URLs: map[string]string{
		"articles": "https://example.com/blog/{slug}?preview={token}&id={id}",
	}}}
	if _, err := pannier.New(ok); err != nil {
		t.Fatal(err)
	}
}

func TestAdminOpensPreviewsAndTheAPIReadsThem(t *testing.T) {
	client, cms := newSiteClient(t)
	ctx := client.Context()
	sys := cms.System("Test")
	ann, _ := sys.Collection("authors").Create(ctx, map[string]any{"name": "Ann"})
	bo, _ := sys.Collection("authors").Create(ctx, map[string]any{"name": "Bo"})
	a, err := sys.Collection("articles").Create(ctx, map[string]any{"title": "Engines", "author": ann["id"]})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	other, _ := sys.Collection("articles").Create(ctx, map[string]any{"title": "Looms"})

	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	// The document page says the collection has a preview, and the admin
	// frames only itself and the site.
	client.Get("/admin/collections/articles/"+id).AssertOK().
		AssertHeaderContains("Content-Security-Policy", "; frame-src 'self';").AssertHeader("Referrer-Policy", "same-origin")

	opened := client.PostJSON("/admin/collections/articles/"+id+"/preview", map[string]any{}).AssertOK().
		AssertHeader("Cache-Control", "no-store")
	link := opened.JSON[map[string]any]()
	token, _ := link["token"].(string)
	if !strings.HasPrefix(token, "pannier_pv1_") {
		t.Fatalf("opened %v", link)
	}
	// The application renders the site: the preview is on the admin's own
	// origin, whatever host name the editor used.
	if link["url"] != "/pannier/preview?token="+token+"&path=%2Farticles%2Fengines" || link["origin"] != "" {
		t.Errorf("url %v origin %v", link["url"], link["origin"])
	}
	client.PostJSON("/admin/collections/articles/not-an-id/preview", map[string]any{}).AssertNotFound()

	// The site reads the one record with the token: the working copy.
	site := client.NewBrowser().WithToken(token)
	site.GetJSON("/api/v1/articles/"+id+"?expand=author").AssertOK().
		AssertJSONPath("title", "Engines").AssertJSONPath("author.name", "Ann").
		AssertHeader("Cache-Control", "private, no-store")
	// Nothing else.
	site.GetJSON("/api/v1/articles/"+other["id"].(string)).AssertForbidden().AssertJSONPath("message", "A preview token reads one record only.")
	site.GetJSON("/api/v1/articles").AssertForbidden().AssertJSONPath("message", "A preview token reads one record only.")
	site.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "x"}).AssertForbidden()
	site.GetJSON("/api/v1/articles/" + id + "?version=1").AssertForbidden()
	client.NewBrowser().WithToken(token + "x").GetJSON("/api/v1/articles/" + id).AssertForbidden()

	// The column sends the form's values; the site reads them laid over.
	saved := client.PutJSON("/admin/preview", map[string]any{
		"token": token, "values": map[string]any{"title": "Engines, typed", "author": bo["id"]},
		"record": true, "expand": []string{"author"},
	}).AssertOK().JSON[map[string]any]()
	if rec, _ := saved["record"].(map[string]any); rec == nil || rec["title"] != "Engines, typed" {
		t.Errorf("client mode record %v", saved)
	}
	site.GetJSON("/api/v1/articles/"+id+"?expand=author").AssertOK().
		AssertJSONPath("title", "Engines, typed").AssertJSONPath("author.name", "Bo")
	// Another editor cannot send values for Edith's preview.
	client.Command("pannier:user fred@example.com --name Fred --role editor --password long-enough-password").AssertSuccessful()
	fred := client.NewBrowser()
	fred.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "fred@example.com", "password": "long-enough-password"})
	fred.PutJSON("/admin/preview", map[string]any{"token": token, "values": map[string]any{"title": "Fred's"}}).AssertForbidden()

	// The helper is public, from the binary.
	js := client.NewBrowser().Get("/admin/preview/v1.js").AssertOK().AssertHeaderContains("Content-Type", "javascript")
	if !strings.Contains(js.Body, "PannierPreview") || !strings.Contains(js.Body, `pannier: "preview"`) {
		t.Errorf("helper %.200s", js.Body)
	}
	client.NewBrowser().Get("/admin/preview/v1.mjs").AssertOK().AssertSee("export { connect")
	// It is never run from a stale cache: the tag Pannier writes names this
	// copy (?v=), which may be kept for good; any other request checks its
	// ETag each time, so an upgrade reaches a browser that cached an older
	// helper (one from before click-to-edit said "ready" but ignored edit
	// mode).
	etag := `"` + preview.Hash + `"`
	client.NewBrowser().Get("/admin/preview/v1.js").AssertHeader("Cache-Control", "public, no-cache").AssertHeader("ETag", etag)
	client.NewBrowser().Get("/admin/preview/v1.js?v="+preview.Hash).AssertHeader("Cache-Control", "public, max-age=31536000, immutable")
	client.NewBrowser().Get("/admin/preview/v1.js?v=older").AssertHeader("Cache-Control", "public, no-cache")
	client.NewBrowser().WithHeader("If-None-Match", etag).Get("/admin/preview/v1.js").AssertStatus(http.StatusNotModified)
	client.NewBrowser().WithHeader("If-None-Match", `"0123456789ab"`).Get("/admin/preview/v1.js").AssertOK().AssertSee("PannierPreview")
}

func TestHeadlessPreviewFramesTheSitesOrigin(t *testing.T) {
	client, cms := newSiteClient(t, func(c *pannier.Config) {
		c.Site.URL = "https://www.example.com"
		c.Preview.URLs = map[string]string{"authors": "https://people.example.com/preview/{id}?t={token}"}
	})
	ctx := client.Context()
	a, err := cms.System("Test").Collection("articles").Create(ctx, map[string]any{"title": "Engines"})
	if err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	// With a site of its own the application gets no default template:
	// articles have none, authors have theirs.
	client.Get("/admin/collections/articles/"+a["id"].(string)).AssertOK().
		AssertHeaderContains("Content-Security-Policy", "; frame-src 'self' https://people.example.com;")
	client.PostJSON("/admin/collections/articles/"+a["id"].(string)+"/preview", map[string]any{}).AssertNotFound()
	au, _ := cms.System("Test").Collection("authors").Create(ctx, map[string]any{"name": "Ann"})
	link := client.PostJSON("/admin/collections/authors/"+au["id"].(string)+"/preview", map[string]any{}).AssertOK().JSON[map[string]any]()
	if u, _ := link["url"].(string); !strings.HasPrefix(u, "https://people.example.com/preview/"+au["id"].(string)+"?t=pannier_pv1_") || link["origin"] != "https://people.example.com" {
		t.Errorf("link %v", link)
	}
}

func TestEditableMarksOnlyTheFramedDraftView(t *testing.T) {
	client, cms := newSiteClient(t)
	ctx := client.Context()
	a, err := cms.System("Test").Collection("articles").Create(ctx, map[string]any{"title": "Engines", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	mark := `data-pannier="articles:` + id + `#title"`

	// Visitors, framed or not, never get marks.
	client.Get("/marked/engines").AssertOK().AssertSee("<h1>Engines</h1>").AssertDontSee("data-pannier=")
	client.WithHeader("Sec-Fetch-Dest", "iframe").Get("/marked/engines").AssertOK().AssertDontSee("data-pannier=")

	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	// A signed-in editor outside the preview column: no marks.
	client.Get("/marked/engines").AssertOK().AssertDontSee("data-pannier=")
	// A path the collection does not have fails, so a typo shows in tests.
	client.Get("/marked/engines?field=titel").AssertStatus(500)
	client.Get("/marked/engines?field=title.k1").AssertStatus(500)

	token, _ := client.PostJSON("/admin/collections/articles/"+id+"/preview", map[string]any{}).AssertOK().JSON[map[string]any]()["token"].(string)
	client.Get("/pannier/preview?token=" + token + "&path=/marked/engines").AssertOK()
	// The draft view outside the frame (the edit bar's View draft): no marks.
	client.Get("/marked/engines").AssertOK().AssertDontSee("data-pannier=")
	// Framed by the preview column: the marks, the other record's too.
	client.WithHeader("Sec-Fetch-Dest", "iframe").Get("/marked/engines").AssertOK().
		AssertSee("<h1 " + mark + ">Engines</h1>").
		AssertSee(`<p data-pannier="authors:x1#name">Ann</p>`)
	// A visitor with no cookie, framed, still gets none.
	client.NewBrowser().WithHeader("Sec-Fetch-Dest", "iframe").Get("/marked/engines").AssertOK().AssertDontSee("data-pannier=")
}
