package tests

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// Trailing slashes as a site option (ADR 0033, note of 2026-12-20,
// section 1): one form for every page, and a 301 from the other.

// slashSite is a site with pages at /pages/{slug} and the redirects
// collection, with the trailing slash option on or off.
func slashSite(on bool) func(cfg *pannier.Config) {
	return func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections,
			&schema.Collection{Name: "pages", Singular: "Page", Fields: []*schema.Field{
				schema.Text("title", schema.Required), schema.Slug("slug", "title", schema.Unique),
			}},
			redirects.Collection(),
		)
		cfg.Site = pannier.Site{
			URL:           "https://example.com",
			Routes:        map[string]pannier.Route{"pages": {Path: "/pages/{slug}"}},
			TrailingSlash: on,
		}
	}
}

// slashRoutes are the application's routes: a page, the home page, and
// answers that are not pages (JSON, a feed, a stream, a redirect, a signed
// page). produced counts the times the stream's body was made.
func slashRoutes(produced *atomic.Int32) func(route *routing.Router, _ *config.Config) {
	return func(route *routing.Router, _ *config.Config) {
		page := func(r *web.Request) *web.Response {
			rec, err := pannier.From(r).Site().Collection("pages").Where("slug", pannier.Eq, r.PathValue("slug")).First(r)
			if err != nil {
				return web.Fail(err)
			}
			note, _ := r.Session().Get("note").(string)
			return web.HTML("<!doctype html><title>" + html.EscapeString(rec["title"].(string)) + "</title><a href=\"" + html.EscapeString(rec[pannier.URLKey].(string)) + "\">here</a><p>" + html.EscapeString(note) + "</p>")
		}
		route.Get("/", func(*web.Request) *web.Response { return web.HTML("<!doctype html><title>Home</title>") })
		route.Get("/pages/{slug}", page)
		route.Get("/data", func(*web.Request) *web.Response { return web.JSON(map[string]string{"ok": "yes"}) })
		route.Get("/feed.xml", func(*web.Request) *web.Response {
			return web.Text("<feed/>").WithHeader("Content-Type", "application/atom+xml")
		})
		route.Get("/stream", func(*web.Request) *web.Response {
			return web.Stream(func(w io.Writer) error {
				produced.Add(1)
				_, err := io.WriteString(w, "<!doctype html><p>streamed</p>")
				return err
			}).WithHeader("Content-Type", "text/html; charset=utf-8")
		})
		route.Get("/moved", func(*web.Request) *web.Response { return web.Redirect("/pages/about") })
		route.Middleware(middleware.CacheHeaders{Public: true, ETag: true}).
			Get("/cached", func(*web.Request) *web.Response { return web.HTML("<!doctype html><p>cached</p>") })
		// A form post that flashes a message and goes back to the page in
		// the form the application wrote by hand.
		route.Post("/note", func(r *web.Request) *web.Response {
			r.Session().Flash("note", "Thanks, noted.")
			return web.Redirect(r.FormValue("back")).WithStatus(http.StatusSeeOther)
		})
		route.Middleware(middleware.ValidateSignature{}).
			Get("/signed/{id}", func(r *web.Request) *web.Response {
				return web.HTML("<!doctype html><p>signed " + html.EscapeString(r.PathValue("id")) + "</p>")
			}).
			Name("signed.page")
		route.Fallback(func(*web.Request) *web.Response { return web.Abort(http.StatusNotFound) })
	}
}

// newSlashSite returns the site, with a client that does not follow
// redirects, a client that does, and the stream's count.
func newSlashSite(t *testing.T, on bool) (redirectSite, *laraveltest.Client, *atomic.Int32) {
	t.Helper()
	produced := &atomic.Int32{}
	client, cms := testkit.NewAppWith(t, slashSite(on), laravel.Options{Routes: laravel.Routes{Web: slashRoutes(produced)}}, nil)
	return redirectSite{t: t, client: client.WithoutRedirects(), cms: cms, ctx: client.Context()}, client, produced
}

type slashCase struct {
	method, path string
	status       int
	location     string
}

func (c slashCase) check(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	req := httptest.NewRequest(c.method, c.path, nil)
	res := client.Do(req)
	if res.Status != c.status || res.Header.Get("Location") != c.location {
		t.Errorf("%s %s = %d %q, want %d %q", c.method, c.path, res.Status, res.Header.Get("Location"), c.status, c.location)
	}
	if c.status == http.StatusMovedPermanently && res.Header.Get("Cache-Control") != "public, max-age=86400" {
		t.Errorf("%s %s: Cache-Control = %q, want a permanent redirect's", c.method, c.path, res.Header.Get("Cache-Control"))
	}
}

func TestTrailingSlashSendsPagesToTheSiteForm(t *testing.T) {
	for _, on := range []bool{true, false} {
		name := map[bool]string{true: "on", false: "off"}[on]
		t.Run(name, func(t *testing.T) {
			s, following, produced := newSlashSite(t, on)
			s.create("pages", map[string]any{"title": "About"})
			// The site's form, and the other one.
			form, other := "/pages/about/", "/pages/about"
			if !on {
				form, other = other, form
			}
			for _, c := range []slashCase{
				{"GET", form, 200, ""},
				{"GET", other, 301, form},
				{"HEAD", form, 200, ""},
				{"HEAD", other, 301, form},
				// The query is kept as it was sent.
				{"GET", other + "?page=2&q=a%20b", 301, form + "?page=2&q=a%20b"},
				{"GET", form + "?page=2", 200, ""},
				// More than one slash is the other form too.
				{"GET", "/pages/about//", 301, form},
				// The root has one form.
				{"GET", "/", 200, ""},
				// What is not a page is left alone, in either form.
				{"GET", "/data", 200, ""},
				{"GET", "/data/", 200, ""},
				{"GET", "/feed.xml", 200, ""},
				{"GET", "/feed.xml/", 200, ""},
				{"GET", "/moved", 302, "/pages/about"},
				{"GET", "/moved/", 302, "/pages/about"},
				{"GET", "/missing", 404, ""},
				{"GET", "/missing/", 404, ""},
				{"GET", "/admin/login", 200, ""},
				{"GET", "/admin/login/", 200, ""},
				{"GET", "/storage/media/x", 404, ""},
				{"GET", "/storage/media/x/", 404, ""},
			} {
				c.check(t, s.client)
			}
			// The API is never redirected.
			for _, p := range []string{"/api/v1/pages", "/api/v1/pages/"} {
				if res := s.client.GetJSON(p); res.Status == http.StatusMovedPermanently {
					t.Errorf("GET %s = 301 to %s", p, res.Header.Get("Location"))
				}
			}
			// A form post is not redirected: the kernel routes it as before.
			if res := s.client.Post(other, nil); res.Status == http.StatusMovedPermanently {
				t.Errorf("POST %s = 301", other)
			}

			// A stream is passed on as it is in the site's form, and in the
			// other form is replaced by the 301 without being made.
			streamForm, streamOther := "/stream/", "/stream"
			if !on {
				streamForm, streamOther = streamOther, streamForm
			}
			slashCase{"GET", streamOther, 301, streamForm}.check(t, s.client)
			if n := produced.Load(); n != 0 {
				t.Errorf("the stream was made %d times for a 301", n)
			}
			res := s.client.Get(streamForm)
			if res.Status != 200 || !strings.Contains(res.Body, "streamed") || produced.Load() != 1 {
				t.Errorf("GET %s = %d %q, made %d times", streamForm, res.Status, res.Body, produced.Load())
			}

			// Flash data survives the 301: the page in the other form is
			// rendered and thrown away, and the next one shows it.
			res = following.From(form).Post("/note", url.Values{"back": {other}})
			if res.Status != 200 || !strings.Contains(res.Body, "Thanks, noted.") || len(res.Redirects) != 2 {
				t.Errorf("after a post back to %s = %d after %d redirects, flash shown: %v", other, res.Status, len(res.Redirects), strings.Contains(res.Body, "Thanks, noted."))
			}
			if res := following.Get(form); strings.Contains(res.Body, "Thanks, noted.") {
				t.Error("the flash data was kept for one more page")
			}

			// A 304 says nothing of its type, so it is left alone: only a
			// 200 HTML page is moved.
			cachedForm, cachedOther := "/cached/", "/cached"
			if !on {
				cachedForm, cachedOther = cachedOther, cachedForm
			}
			etag := s.client.Get(cachedForm).AssertOK().Header.Get("ETag")
			if etag == "" {
				t.Fatal("no ETag")
			}
			if res := s.client.WithHeader("If-None-Match", etag).Get(cachedForm); res.Status != http.StatusNotModified {
				t.Errorf("a fresh copy in the site's form = %d", res.Status)
			}
			if res := s.client.WithHeader("If-None-Match", etag).Get(cachedOther); res.Status != http.StatusNotModified {
				t.Errorf("a fresh copy in the other form = %d %q", res.Status, res.Header.Get("Location"))
			}
			slashCase{"GET", cachedOther, 301, cachedForm}.check(t, s.client)

			// A visitor gets one hop, and never a loop.
			followed := following.Get(other)
			if followed.Status != 200 || len(followed.Redirects) != 1 {
				t.Errorf("following %s = %d after %d redirects", other, followed.Status, len(followed.Redirects))
			}
		})
	}
}

// A path a browser would read as another host never becomes a Location,
// plain or percent-encoded: the 301 is left out and the answer stays.
func TestTrailingSlashNeverRedirectsOffTheSite(t *testing.T) {
	for _, on := range []bool{true, false} {
		// A subtest each, so one application's database is let go before
		// the next starts (on PostgreSQL the second would wait for it).
		t.Run(map[bool]string{true: "on", false: "off"}[on], func(t *testing.T) { neverOffTheSite(t, on) })
	}
}

func neverOffTheSite(t *testing.T, on bool) {
	client, _ := testkit.NewAppWith(t, slashSite(on), laravel.Options{Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		// Every path is a page.
		route.Fallback(func(*web.Request) *web.Response { return web.HTML("<!doctype html><p>any</p>") })
	}}}, nil)
	client = client.WithoutRedirects()
	for _, p := range []string{
		"//evil.example", "//evil.example/", "//evil.example//",
		`/\evil.example`, `/\evil.example/`,
		"/%2F%2Fevil.example", "/%2F%2Fevil.example/", "/%2fevil.example/",
		"/%5Cevil.example", "/%5Cevil.example/", "/%5cevil.example/",
		"/%09/evil.example/", "/x/..//evil.example/",
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		u, err := url.ParseRequestURI(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		req.URL, req.RequestURI = u, p
		res := client.Do(req)
		loc := res.Header.Get("Location")
		if loc == "" {
			continue
		}
		decoded, _ := url.PathUnescape(loc)
		if !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, `/\`) ||
			strings.HasPrefix(decoded, "//") || strings.HasPrefix(decoded, `/\`) || strings.ContainsAny(decoded, "\t\r\n\\") {
			t.Errorf("on=%v: GET %s = %d to %q, which leaves the site", on, p, res.Status, loc)
		}
	}
}

// A signed link (urls.SignedRoute) is left as it was sent, so it costs no
// hop and no shared cache keeps a 301 of its signature; it verifies in
// either form, since the kernel trims the slash before the check.
func TestTrailingSlashLeavesSignedLinksAlone(t *testing.T) {
	s, _, _ := newSlashSite(t, true)
	link, err := urls.SignedRoute(s.ctx, "signed.page", "id", "7")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(u.Path, "/") {
		t.Fatalf("Laravel Go's signed link %s has a slash", link)
	}
	// Sent to the host the link names, which its signature covers.
	slashed := *u
	slashed.Path += "/"
	for _, p := range []string{link, slashed.String()} {
		res := s.client.Get(p)
		if res.Status != 200 || !strings.Contains(res.Body, "signed 7") {
			t.Errorf("GET %s = %d %q, want the signed page", p, res.Status, res.Header.Get("Location"))
		}
	}
	// A bad signature is still refused.
	u.RawQuery = "signature=00"
	if res := s.client.Get(u.String()); res.Status != http.StatusForbidden {
		t.Errorf("a bad signature = %d", res.Status)
	}
}

// The 301 depends on Laravel Go's kernel keeping r.RequestURI as it was
// sent while it trims the slash from r.URL (web.Kernel.trimTrailingSlashes).
// If an upgrade changes that, this test fails before the redirects do.
func TestKernelKeepsTheRequestURIAsSent(t *testing.T) {
	var seen struct{ uri, path string }
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/probe", func(r *web.Request) *web.Response {
			seen.uri, seen.path = r.RequestURI, r.URL.Path
			return web.Text("ok")
		})
	}}}, nil)
	client.Get("/probe/?a=1").AssertOK()
	if seen.uri != "/probe/?a=1" || seen.path != "/probe" {
		t.Fatalf("the kernel gave RequestURI %q and URL.Path %q; Pannier's trailing slash redirect reads the slash from RequestURI (trailing_slash.go)", seen.uri, seen.path)
	}
}

func TestRoutePathEndingWithASlashIsRefused(t *testing.T) {
	for _, on := range []bool{true, false} {
		cfg := pannier.Config{
			Collections: []*schema.Collection{{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.Slug("slug", "title")}}},
			Site:        pannier.Site{URL: "https://example.com", TrailingSlash: on, Routes: map[string]pannier.Route{"pages": {Path: "/pages/{slug}/"}}},
		}
		_, err := pannier.New(cfg)
		if err == nil || !strings.Contains(err.Error(), "ends with a slash") || !strings.Contains(err.Error(), "Site.TrailingSlash") {
			t.Errorf("on=%v: a path ending with / = %v", on, err)
		}
	}
	// The root of a site is a path of its own.
	cfg := pannier.Config{
		Collections: []*schema.Collection{{Name: "home", Single: true, Fields: []*schema.Field{schema.Text("title")}}},
		Site:        pannier.Site{URL: "https://example.com", TrailingSlash: true, Routes: map[string]pannier.Route{"home": {Path: "/"}}},
	}
	if _, err := pannier.New(cfg); err != nil {
		t.Errorf("the root as a route: %v", err)
	}
}
