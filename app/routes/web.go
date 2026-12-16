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
// Articles are localized, so each locale but the default has them under
// its code, such as /el/articles: where pannier.Config.Site puts them, so
// their _url, canonical and hreflang links lead here. Pages are not
// localized and live at one address.
func Web(route *routing.Router, cfg *config.Config) {
	route.Redirect("/", "/admin/")
	route.Get("/articles", articles.Index).Name("articles.index")
	route.Get("/articles/{slug}", articles.Show).Name("articles.show")
	reg := content.Pannier.Registry()
	for _, code := range reg.LocaleCodes() {
		if code != reg.DefaultLocale() {
			route.Get("/"+code+"/articles", articles.Index).Name("articles.index." + code)
			route.Get("/"+code+"/articles/{slug}", articles.Show).Name("articles.show." + code)
		}
	}
	route.Get("/pages/{path...}", pages.Show).Name("pages.show")
}
