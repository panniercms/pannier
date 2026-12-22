package tests

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/lang"
	"go.laravel.com/laraveltest"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/view"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Routes in a second language (ADR 0055, section 3): LocalizedRoutes,
// RouteName and the localroute view function.

// routesSite runs a site in English, Greek and German, with site, whose
// pages are registered with LocalizedRoutes as a site's routes/web.go
// registers them, beside a route of its own. Every page writes its locale,
// links to its home page and a room in its language, and the plain route.
func routesSite(t *testing.T, site pannier.Site) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	cms := pannier.MustNew(pannier.Config{
		Locales: []schema.Locale{{Code: "en", Label: "English"}, {Code: "el", Label: "Ελληνικά"}, {Code: "de", Label: "Deutsch"}},
		Site:    site,
	})
	page := func(r *web.Request) *web.Response {
		return web.View("page", map[string]any{"locale": pannier.LocaleOf(r), "slug": r.PathValue("slug")})
	}
	client := testkit.NewAppFor(t, cms, laravel.Options{
		Views: fstest.MapFS{"page.html": {Data: []byte(`{{.locale}}|{{.slug}}|{{localroute "home"}}|{{localroute "room" "slug" "oak"}}|{{route "contact"}}`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			cms.LocalizedRoutes(route, func(route *routing.Router) {
				route.Get("/", page).Name("home")
				route.Get("/rooms/{slug}", page).Name("room")
				route.Get("/book/stay/{reference}", page).Name("book.stay").Middleware(middleware.ValidateSignature{})
			})
			route.Get("/contact", page).Name("contact")
		}},
	}, nil)
	return client, cms
}

// routeTable is those of names the application has a route of, sorted.
func routeTable(ctx context.Context, names ...string) []string {
	var out []string
	for _, name := range names {
		if !urls.Has(ctx, name) {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func TestLocalizedRoutesUnderPaths(t *testing.T) {
	client, _ := routesSite(t, pannier.Site{URL: "https://example.com"})
	ctx := context.WithoutCancel(client.Context())
	// Each locale's routes, named with its code; the default's as written.
	all := []string{"home", "room", "book.stay", "el.home", "el.room", "el.book.stay", "de.home", "de.room", "de.book.stay", "contact", "en.room", "el.contact"}
	if got := strings.Join(routeTable(ctx, all...), " "); got != "book.stay contact de.book.stay de.home de.room el.book.stay el.home el.room home room" {
		t.Fatalf("routes: %s", got)
	}
	for name, want := range map[string]string{"room": "/rooms/oak", "el.room": "/el/rooms/oak", "de.room": "/de/rooms/oak"} {
		if got, err := urls.Route(ctx, name, "slug", "oak"); err != nil || !strings.HasSuffix(got, want) {
			t.Errorf("%s = %q, %v; want …%s", name, got, err, want)
		}
	}
	if got, err := urls.Route(ctx, "el.home"); err != nil || !strings.HasSuffix(got, "/el") {
		t.Errorf("el.home = %q, %v", got, err)
	}
	// Each address answers in its language; the home page of a locale
	// under a path is at /el, with or without the slash.
	client.Get("/rooms/oak").AssertOK().AssertSee("en|oak|http://example.com|http://example.com/rooms/oak|http://example.com/contact")
	client.Get("/el/rooms/oak").AssertOK().AssertSee("el|oak|http://example.com/el|http://example.com/el/rooms/oak|http://example.com/contact")
	client.Get("/de").AssertOK().AssertSee("de||http://example.com/de|http://example.com/de/rooms/oak|")
	client.Get("/el/").AssertOK().AssertSee("el||")
	client.Get("/el/contact").AssertNotFound()

	// RouteName: a localized route in a language, any other as it is.
	for _, c := range []struct{ locale, name, want string }{
		{"el", "room", "el.room"}, {"en", "room", "room"}, {"EL", "book.stay", "el.book.stay"},
		{"el", "contact", "contact"}, {"fr", "room", "room"}, {"de-AT", "room", "de.room"},
	} {
		if got := pannier.RouteName(ctx, c.locale, c.name); got != c.want {
			t.Errorf("RouteName(%q, %q) = %q; want %q", c.locale, c.name, got, c.want)
		}
	}
	// "" is the current language: in a job dispatched in Greek, Greek.
	greek := lang.WithLocale(ctx, "el")
	if got := pannier.RouteName(greek, "", "room"); got != "el.room" {
		t.Errorf("RouteName in Greek = %q", got)
	}
	got, err := view.Render(greek, "page", map[string]any{"locale": pannier.LocaleOf(greek)})
	// (Outside a request, addresses start with APP_URL.)
	if err != nil || string(got) != "el||http://localhost/el|http://localhost/el/rooms/oak|http://localhost/contact" {
		t.Errorf("localroute in a job in Greek: %q, %v", got, err)
	}

	// A guest's signed link in their language, with a route parameter.
	link, err := urls.SignedRoute(ctx, pannier.RouteName(ctx, "de", "book.stay"), "reference", "AB-12")
	if err != nil || !strings.Contains(link, "/de/book/stay/AB-12?signature=") {
		t.Fatalf("signed link = %q, %v", link, err)
	}
	client.Get(link).AssertOK().AssertSee("de|")
	client.Get(strings.Replace(link, "AB-12", "AB-13", 1)).AssertForbidden()
}

func TestLocalizedRoutesOnAHostOfTheirOwn(t *testing.T) {
	client, _ := routesSite(t, pannier.Site{URL: "https://example.com", Locales: map[string]string{"el": "https://example.gr"}})
	ctx := context.WithoutCancel(client.Context())
	if got := strings.Join(routeTable(ctx, "room", "el.room", "de.room", "el.home"), " "); got != "de.room el.home el.room room" {
		t.Fatalf("routes: %s", got)
	}
	// Greek is on its own host, at the same paths; German under /de.
	if got, err := urls.Route(ctx, "el.room", "slug", "oak"); err != nil || !strings.HasSuffix(got, "://example.gr/rooms/oak") {
		t.Errorf("el.room = %q, %v", got, err)
	}
	client.Get("https://example.gr/rooms/oak").AssertOK().AssertSee("el|oak|https://example.gr|https://example.gr/rooms/oak|https://example.gr/contact")
	client.Get("https://example.gr/").AssertOK().AssertSee("el||")
	client.Get("https://example.com/rooms/oak").AssertOK().AssertSee("en|oak|https://example.com|https://example.com/rooms/oak|")
	client.Get("https://example.com/de/rooms/oak").AssertOK().AssertSee("de|oak|https://example.com/de|https://example.com/de/rooms/oak|")
}

func TestLocalizedRoutesWithTrailingSlashes(t *testing.T) {
	client, _ := routesSite(t, pannier.Site{URL: "https://example.com", TrailingSlash: true})
	// Requests with the slash reach the routes; localroute writes it, as
	// route does.
	client.Get("/el/rooms/oak/").AssertOK().AssertSee("el|oak|http://example.com/el/|http://example.com/el/rooms/oak/|http://example.com/contact/")
	client.Get("/el/").AssertOK().AssertSee("el||http://example.com/el/|")
	client.Get("/rooms/oak/").AssertOK().AssertSee("en|oak|http://example.com|http://example.com/rooms/oak/|")
}

func TestLocalizedRoutesWithoutLocales(t *testing.T) {
	cms := pannier.MustNew(pannier.Config{Site: pannier.Site{URL: "https://example.com"}})
	page := func(r *web.Request) *web.Response { return web.View("page", nil) }
	client := testkit.NewAppFor(t, cms, laravel.Options{
		Views: fstest.MapFS{"page.html": {Data: []byte(`{{localroute "room" "slug" "oak"}}`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			cms.LocalizedRoutes(route, func(route *routing.Router) {
				route.Get("/rooms/{slug}", page).Name("room")
			})
		}},
	}, nil)
	client.Get("/rooms/oak").AssertOK().AssertSee("http://example.com/rooms/oak")
	if got := pannier.RouteName(client.Context(), "el", "room"); got != "room" {
		t.Errorf("RouteName without locales = %q", got)
	}
}
