// Package routes holds the site's routes. Pannier adds its admin, API,
// sitemaps and robots.txt itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"github.com/panniercms/pannier/starters/journal/content"
	"github.com/panniercms/pannier/starters/journal/handlers"
)

// Web registers the site's pages. Each exists in every language:
// LocalizedRoutes registers them once per locale, English at /articles and
// any other under its code, such as /de/articles, named de.articles, which
// is where content.Pannier's Site puts records' _url, so canonical and
// hreflang links lead here. A handler reads the page's language with
// pannier.LocaleOf(r).
func Web(route *routing.Router, cfg *config.Config) {
	content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
		route.Get("/", handlers.Home).Name("home")
		route.Get("/articles", handlers.Articles).Name("articles")
		route.Get("/articles/{slug}", handlers.Article).Name("article")
		route.Get("/tags", handlers.Topics).Name("tags")
		route.Get("/tags/{slug}", handlers.Tag).Name("tag")
		route.Get("/tags/{slug}/feed.xml", handlers.TagFeed).Name("tag.feed")
		route.Get("/authors", handlers.Authors).Name("authors")
		route.Get("/authors/{slug}", handlers.Author).Name("author")
		route.Get("/authors/{slug}/feed.xml", handlers.AuthorFeed).Name("author.feed")
		route.Get("/archive", handlers.Archive).Name("archive")
		route.Get("/search", handlers.Search).Name("search")
		// Pages form a tree: /pages/about, /pages/about/privacy.
		route.Get("/pages/{path...}", handlers.Page).Name("page")
		route.Get("/feed.xml", handlers.Feed).Name("feed")
	})
	// Every other path gets the site's own 404 page, in the language of
	// the address. Files in public/ are served before it.
	route.Fallback(handlers.NotFound)
}
