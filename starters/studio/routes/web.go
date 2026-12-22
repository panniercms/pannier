// Package routes holds the site's routes. Pannier adds its admin, API,
// sitemaps and robots.txt itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"github.com/panniercms/pannier/starters/studio/content"
	"github.com/panniercms/pannier/starters/studio/handlers"
)

// Web registers the site's pages. Each exists in every language:
// LocalizedRoutes registers them once per locale, English at
// /services/websites and any other under its code, such as
// /de/services/websites, named de.service, which is where content.Pannier's
// Site puts records' _url, so canonical and hreflang links lead here. A
// handler reads the page's language with pannier.LocaleOf(r).
func Web(route *routing.Router, cfg *config.Config) {
	content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
		route.Get("/", handlers.Home).Name("home")
		route.Get("/services/{slug}", handlers.Service).Name("service")
	})
	// Pages are at their path from the root, such as /about, so they
	// are the fallback: a route like /{path...} would hide the files in
	// public/, which are served before the fallback. An address that is not
	// a page gets the site's 404 page, in the language of the address.
	route.Fallback(handlers.Page)
}
