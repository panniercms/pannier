package pannier

import (
	"context"
	"net/url"
	"strings"

	"go.laravel.com/routing"
	"go.laravel.com/urls"
)

// Routes in a second language (ADR 0055, section 3): a group of the site's
// routes registered once per locale, where Site puts that locale's pages,
// and the names to link to them in a language.

// LocalizedRoutes registers the routes register adds once for each of the
// site's locales, at the address Site gives that locale's pages:
//
//	content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
//		route.Get("/", handlers.Home).Name("home")
//		route.Get("/rooms/{slug}", handlers.Room).Name("room")
//	})
//
// Where each locale's routes go:
//
//   - The default locale's are as register writes them: /rooms/{slug},
//     named room.
//   - A locale under a path (Site.Locales leaves it out, or gives it a URL
//     with a path on the site's host) gets that path before them and its
//     code before their names: /el/rooms/{slug}, named el.room, and /el for
//     the home page.
//   - A locale on a host of its own ("el": "https://example.gr") gets that
//     host (routing.Router.Domain) and the same paths, named el.room.
//
// A site without locales registers them once, as written. A handler reads
// the page's locale with LocaleOf(r), and links to a route in a language
// with RouteName or the localroute view function. With Site.TrailingSlash a
// request with the slash reaches the same route, and the addresses
// localroute writes have it, as Pannier's own do.
func (g *Pannier) LocalizedRoutes(route *routing.Router, register func(route *routing.Router)) {
	def := g.defaultLocale()
	if def == "" {
		register(route)
		return
	}
	before := routeNames(route)
	register(g.localeRouter(route, def))
	g.routeMu.Lock()
	if g.localized == nil {
		g.localized = map[string]bool{}
	}
	for name := range routeNames(route) {
		if !before[name] {
			g.localized[name] = true
		}
	}
	g.routeMu.Unlock()
	for _, code := range g.Registry().LocaleCodes() {
		if code != def {
			register(g.localeRouter(route, code).Name(code + "."))
		}
	}
}

// localeRouter is route for a locale's pages: on its host, under its path.
func (g *Pannier) localeRouter(route *routing.Router, locale string) *routing.Router {
	domain, prefix := g.localeAddress(locale)
	if domain != "" {
		route = route.Domain(domain)
	}
	if prefix != "" {
		route = route.Prefix(prefix)
	}
	return route
}

// localeAddress is the host, when it is not the default locale's, and the
// path of a locale's pages, as Site puts them (localeBase): /el for a
// locale under a path, example.gr for one on a host of its own. Without a
// site address, the default locale's pages are at the root and the others
// under their code.
func (g *Pannier) localeAddress(locale string) (domain, prefix string) {
	def := g.defaultLocale()
	base := g.localeBase(locale)
	if base == "" {
		if locale == def {
			return "", ""
		}
		return "", "/" + locale
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", ""
	}
	prefix = strings.TrimRight(u.Path, "/")
	if locale != def {
		if home, err := url.Parse(g.localeBase(def)); err == nil && !strings.EqualFold(home.Hostname(), u.Hostname()) {
			domain = u.Hostname()
		}
	}
	return domain, prefix
}

// routeNames are the names of route's application's routes.
func routeNames(route *routing.Router) map[string]bool {
	out := map[string]bool{}
	for _, r := range route.Routes() {
		if r.Name != "" {
			out[r.Name] = true
		}
	}
	return out
}

// RouteName returns the name of the route name in a locale: el.room for a
// route LocalizedRoutes registered and a locale other than the default, and
// name for the default locale and for any other route. "" is the current
// language (LocaleOf). Pass it to Laravel Go's URL functions:
//
//	link, err := urls.SignedRoute(ctx, pannier.RouteName(ctx, booking.Locale, "book.stay"), "reference", ref)
//
// The locale is matched as LocaleOf matches the current language (pt_br is
// pt-BR); one that is none of the site's gives the default's name.
func RouteName(ctx context.Context, locale, name string) string {
	return From(ctx).routeName(ctx, locale, name)
}

func (g *Pannier) routeName(ctx context.Context, locale, name string) string {
	code := g.localeOf(ctx)
	if locale != "" {
		code, _ = g.siteLocale(locale)
	}
	if code == "" || code == g.defaultLocale() {
		return name
	}
	g.routeMu.Lock()
	localized := g.localized[name]
	g.routeMu.Unlock()
	if !localized {
		return name
	}
	return code + "." + name
}

// localrouteFunc is the localroute view function: Laravel Go's route in
// the view's language, {{localroute "room" "slug" .slug}} giving
// /el/rooms/oak on a Greek page and in a job under lang.WithLocale("el").
// With Site.TrailingSlash its addresses are in the site's form, as route's
// are.
func (g *Pannier) localrouteFunc(ctx context.Context) func(name string, params ...any) (string, error) {
	return func(name string, params ...any) (string, error) {
		address, err := urls.Route(ctx, g.routeName(ctx, "", name), params...)
		if err != nil || !g.cfg.Site.TrailingSlash || strings.HasPrefix(name, pannierRoutes) {
			return address, err
		}
		return g.pageAddress(address), nil
	}
}
