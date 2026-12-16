// Package routes holds the site's routes. Pannier adds its admin, API,
// sitemaps and robots.txt itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"github.com/panniercms/pannier/starters/journal/content"
	"github.com/panniercms/pannier/starters/journal/handlers"
)

// Web registers the site's pages. Each exists in every language: English
// at /articles, any other under its code, such as /de/articles, which is
// where content.Pannier's Site puts records' _url, so canonical and hreflang
// links lead here.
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
		route.Get(prefix+"/articles", handlers.Articles).Name("articles" + name)
		route.Get(prefix+"/articles/{slug}", handlers.Article).Name("article" + name)
		route.Get(prefix+"/tags", handlers.Topics).Name("tags" + name)
		route.Get(prefix+"/tags/{slug}", handlers.Tag).Name("tag" + name)
		route.Get(prefix+"/tags/{slug}/feed.xml", handlers.TagFeed).Name("tag.feed" + name)
		route.Get(prefix+"/authors", handlers.Authors).Name("authors" + name)
		route.Get(prefix+"/authors/{slug}", handlers.Author).Name("author" + name)
		route.Get(prefix+"/authors/{slug}/feed.xml", handlers.AuthorFeed).Name("author.feed" + name)
		route.Get(prefix+"/archive", handlers.Archive).Name("archive" + name)
		route.Get(prefix+"/search", handlers.Search).Name("search" + name)
		// Pages form a tree: /pages/about, /pages/about/privacy.
		route.Get(prefix+"/pages/{path...}", handlers.Page).Name("page" + name)
		route.Get(prefix+"/feed.xml", handlers.Feed).Name("feed" + name)
	}
	// Every other path gets the site's own 404 page, in the language of
	// the address. Files in public/ are served before it.
	route.Fallback(handlers.NotFound)
}
