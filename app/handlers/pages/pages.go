// Package pages renders the sample site's pages, each built from the
// sections an editor arranges in the admin (a blocks field) and an FAQ.
package pages

import (
	"errors"
	"net/http"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"app/handlers/site"
)

// ShowPage is the data of the pages.show view.
type ShowPage struct {
	site.Layout
	Page store.Record
}

// Show renders a page at its path in the tree (/pages/about/team): a
// page under a page that is not published is not on the site. Media and
// articles inside its sections are expanded in the same read, so the view
// needs no further queries. With ?preview a signed-in editor sees the
// working copy.
func Show(r *web.Request) *web.Response {
	reader, preview := site.Reader(r)
	page, err := reader.Collection("pages").
		Expand("sections.image", "sections.images.image", "sections.articles", "sections.articles.cover").
		Draft(preview).
		AtPath(r, r.PathValue("path"))
	if errors.Is(err, store.ErrNotFound) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	// The page's _seo, resolved by the read, gives the head tags.
	meta, _ := page[pannier.SEOKey].(*seo.Meta)
	layout, err := site.NewLayout(r, meta, preview)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("pages.show", ShowPage{Layout: layout, Page: page})
}
