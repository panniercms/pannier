// Package routes holds the site's routes. Pannier adds its admin, API,
// sitemaps and robots.txt itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"github.com/panniercms/pannier/starters/studio/content"
	"github.com/panniercms/pannier/starters/studio/handlers"
)

// Web registers the site's pages. Each exists in every language: English
// at /services/websites, any other under its code, such as
// /de/services/websites, which is where content.Pannier's Site puts
// records' _url, so canonical and hreflang links lead here.
func Web(route *routing.Router, cfg *config.Config) {
	reg := content.Pannier.Registry()
	for _, code := range reg.LocaleCodes() {
		prefix, name := "", ""
		if code != reg.DefaultLocale() {
			prefix, name = "/"+code, "."+code
		}
		home := prefix
		if home == "" {
			home = "/"
		}
		route.Get(home, handlers.Home).Name("home" + name)
		route.Get(prefix+"/services/{slug}", handlers.Service).Name("service" + name)
	}
	// Pages are at their path from the root, such as /about, so they
	// are the fallback: a route like /{path...} would hide the files in
	// public/, which are served before the fallback. An address that is not
	// a page gets the site's 404 page, in the language of the address.
	route.Fallback(handlers.Page)
}
