package tests

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
)

// No cookie for a visitor who needs none (ADR 0058, section 1).

// visitorSite is a site whose pages use the session in different ways.
func visitorSite(t *testing.T, configure func(*pannier.Config), env map[string]string) *laraveltest.Client {
	t.Helper()
	views := fstest.MapFS{
		"read.html": {Data: []byte(`<p>Words. {{session "note"}}</p>`)},
		"form.html": {Data: []byte(`<form method="post" action="/form">{{csrfField}}</form>`)},
	}
	client, _ := testkit.NewAppWith(t, configure, laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			view := func(name string) func(*web.Request) *web.Response {
				return func(*web.Request) *web.Response { return web.View(name, nil) }
			}
			route.Get("/read", view("read"))
			route.Get("/form", view("form"))
			route.Post("/form", func(*web.Request) *web.Response { return web.Redirect("/read").With("note", "Thanks.") })
			route.Get("/keep", func(r *web.Request) *web.Response {
				r.Session().Put("basket", []string{"a book"})
				return web.View("read", nil)
			})
			route.Get("/leave", func(*web.Request) *web.Response { return web.Redirect("/read").With("note", "Moved.") })
			route.Get("/stream", func(*web.Request) *web.Response {
				return web.Stream(func(io.Writer) error { return nil }).WithHeader("Content-Type", "text/html; charset=utf-8")
			})
			route.Get("/file", func(*web.Request) *web.Response { return web.Text("a,b") })
		}},
	}, env)
	return client
}

// cookies are the names of the cookies a response sets.
func cookies(h http.Header) string {
	var names []string
	for _, c := range h.Values("Set-Cookie") {
		name, _, _ := strings.Cut(c, "=")
		names = append(names, name)
	}
	return strings.Join(names, " ")
}

func routed(cfg *pannier.Config) {
	cfg.Site = pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{"articles": {Path: "/articles/{slug}"}}}
}

func TestVisitorsGetCookiesOnlyWhenAPageUsesTheSession(t *testing.T) {
	const both = "XSRF-TOKEN laravel_session"
	for _, driver := range []string{"cookie", "memory", "database"} {
		t.Run(driver, func(t *testing.T) {
			client := visitorSite(t, routed, map[string]string{"SESSION_DRIVER": driver, "SESSION_COOKIE": "laravel_session"})
			for path, want := range map[string]string{
				"/read": "", "/file": "", "/nothing-here": "",
				"/form": both, "/keep": both, "/leave": both, "/stream": both,
				"/admin/login": both,
			} {
				res := client.NewBrowser().WithoutRedirects().Get(path)
				if got := cookies(res.Header); got != want {
					t.Errorf("%s sets %q, want %q", path, got, want)
				}
			}
			if got := cookies(client.NewBrowser().Head("/read").Header); got != "" {
				t.Errorf("HEAD /read sets %q", got)
			}
			// The ones that were sent a cookie work as before.
			browser := client.NewBrowser()
			browser.Get("/leave").AssertOK().AssertSee("Words. Moved.")
			if got := cookies(browser.Get("/read").Header); got != both {
				t.Errorf("a browser with a session gets %q", got)
			}
		})
	}
}

// A form is still protected by its token, and its message arrives.
func TestVisitorsFormsKeepTheirSession(t *testing.T) {
	browser := visitorSite(t, routed, nil).NewBrowser().WithHeader("Sec-Fetch-Site", "cross-site")
	browser.Get("/read").AssertOK()
	page := browser.Get("/form").AssertOK().Body
	_, rest, _ := strings.Cut(page, `value="`)
	token, _, _ := strings.Cut(rest, `"`)
	browser.WithoutRedirects().Post("/form", url.Values{"_token": {"not it"}}).AssertForbidden()
	browser.Post("/form", url.Values{"_token": {token}}).AssertOK().AssertSee("Words. Thanks.")
}

// A page view without a cookie leaves no session behind.
func TestIdleVisitorsAreNotSaved(t *testing.T) {
	client := visitorSite(t, routed, map[string]string{"SESSION_DRIVER": "database"})
	count := func() int64 {
		n, err := db.Table("sessions").Count(client.Context())
		if err != nil {
			t.Fatal(err)
		}
		return int64(n)
	}
	before := count()
	for range 3 {
		client.NewBrowser().Get("/read").AssertOK()
	}
	if n := count(); n != before {
		t.Errorf("reading saved %d sessions", n-before)
	}
	client.NewBrowser().Get("/keep").AssertOK()
	if n := count(); n != before+1 {
		t.Errorf("a page that uses the session saved %d", n-before)
	}
}

func TestVisitorSessionsKeepsLaravelGosCookies(t *testing.T) {
	for name, configure := range map[string]func(*pannier.Config){
		"asked for": func(cfg *pannier.Config) { routed(cfg); cfg.Site.VisitorSessions = true },
		// An application that renders no site with Pannier is left alone.
		"no site": nil,
	} {
		// A test of its own each: on PostgreSQL two applications of one test
		// would wait for each other's tables.
		t.Run(name, func(t *testing.T) {
			client := visitorSite(t, configure, nil)
			if got := cookies(client.NewBrowser().Get("/read").Header); !strings.Contains(got, "XSRF-TOKEN") {
				t.Errorf("/read sets %q", got)
			}
		})
	}
}
