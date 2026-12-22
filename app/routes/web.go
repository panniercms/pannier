// Package routes holds the application's own routes. Pannier adds its admin
// and API routes itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/content"
	"app/handlers/articles"
	"app/handlers/pages"
)

// Web registers the application's web routes: the sample site's pages,
// which read content through Pannier's local API.
//
// Articles are localized, so LocalizedRoutes registers them once per
// locale, where pannier.Config.Site puts them: /articles for English, and
// under its code for each other locale, such as /fr/articles, named
// fr.articles.index. So their _url, canonical and hreflang links lead here,
// and a handler reads the page's locale with pannier.LocaleOf(r). Pages are
// not localized and live at one address.
func Web(route *routing.Router, cfg *config.Config) {
	route.Redirect("/", "/admin/")
	content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
		route.Get("/articles", articles.Index).Name("articles.index")
		route.Get("/articles/{slug}", articles.Show).Name("articles.show")
	})
	route.Get("/pages/{path...}", pages.Show).Name("pages.show")
}
