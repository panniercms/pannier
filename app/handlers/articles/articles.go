// Package articles renders the sample site's articles: a list, newest
// first and optionally by tag, and each article on its own page.
package articles

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"app/content"
	"app/handlers/site"
)

// IndexPage is the data of the articles.index view.
type IndexPage struct {
	site.Layout
	Articles *pagination.Paginator[store.Record]
	Tag      string
}

// Index lists published articles, newest first, ten to a page, optionally
// by tag, in the locale of its address (/articles or /el/articles). Each
// shows its date, or else when it was first published (_first_published_at,
// which every published copy has and a later publish does not move), and
// the list is in the order of that date.
func Index(r *web.Request) *web.Response {
	page := r.Page(10)
	tag := r.URL.Query().Get("tag")
	locale := pannier.LocaleOf(r)
	// In the page's locale, so a tag is matched by its name in that language.
	q := pannier.From(r).Site().Collection("articles").Locale(locale)
	if tag != "" {
		q = q.Where("tags.name", pannier.Eq, tag)
	}
	ids, err := newestFirst(r, q)
	if err != nil {
		return web.Fail(err) // a tag that is too long is a 422, a database error a 500
	}
	// This page's articles, read in full and put in that order.
	var items []store.Record
	if shown := ids[min(page.Offset(), len(ids)):min(page.Offset()+page.Size, len(ids))]; len(shown) > 0 {
		list, err := q.Where("id", pannier.In, shown).
			Expand("cover", "author", "tags").
			Fields("title", "_url", "date", "cover", "author.name", "tags.name").
			Limit(page.Size).
			List(r)
		if err != nil {
			return web.Fail(err)
		}
		items = list.Items
		slices.SortFunc(items, func(a, b store.Record) int {
			return slices.Index(shown, a["id"].(string)) - slices.Index(shown, b["id"].(string))
		})
	}
	// The page's title is a site string, in the page's language.
	title, err := pannier.From(r).Site().StringIn(r, "articles", locale)
	if tag != "" {
		title, err = pannier.From(r).Site().StringIn(r, "tagged", locale, "tag", tag)
	}
	if err != nil {
		return web.Fail(err)
	}
	// A page that is not a record gets its metadata from the site's
	// defaults. Its path within the locale, ?page=2 included, makes its
	// canonical URL, and it exists in every locale.
	path := r.URL.RequestURI()
	if locale != pannier.From(r).Registry().DefaultLocale() {
		path = strings.TrimPrefix(path, "/"+locale)
	}
	meta, err := pannier.From(r).Site().SEOPage(r, seo.Page{
		Title: title, Path: path, Locale: locale, Locales: site.Locales(r),
	})
	if err != nil {
		return web.Fail(err)
	}
	layout, err := site.NewLayout(r, meta, false)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("articles.index", IndexPage{
		Layout:   layout,
		Articles: pagination.New(items, len(ids), page).Appends(url.Values{"tag": {tag}}),
		Tag:      tag,
	})
}

// newestFirst returns the IDs of the articles q reads, newest first by the
// date each shows: its date, or else when it was first published. Articles
// with the same date are in the order of their IDs, newest created first.
//
// The API sorts by one field, and this date is one of two, so the list is
// ordered here, from only the IDs and the two dates of every article. That
// suits a site of a few thousand articles; a larger one would fill in the
// date when an article is first published and sort by it.
func newestFirst(ctx context.Context, q *pannier.Query) ([]string, error) {
	type dated struct {
		id   string
		date string
	}
	var all []dated
	for r, err := range q.Fields("date").Sort("-_first_published_at").All(ctx) {
		if err != nil {
			return nil, err
		}
		date, _ := r["date"].(string)
		if date == "" {
			date, _ = r[store.FirstPublishedAtKey].(string)
		}
		all = append(all, dated{id: r["id"].(string), date: date})
	}
	slices.SortStableFunc(all, func(a, b dated) int {
		return cmp.Or(compareTimes(b.date, a.date), strings.Compare(b.id, a.id))
	})
	ids := make([]string, len(all))
	for i, a := range all {
		ids[i] = a.id
	}
	return ids, nil
}

// compareTimes compares two RFC 3339 times, which may differ in how many
// digits of a second they have.
func compareTimes(a, b string) int {
	ta, _ := time.Parse(time.RFC3339Nano, a)
	tb, _ := time.Parse(time.RFC3339Nano, b)
	return ta.Compare(tb)
}

// ShowPage is the data of the articles.show view.
type ShowPage struct {
	site.Layout
	Article content.Article
}

// Show renders one article. An editor signed in to the admin may add
// ?preview to see the working copy; everyone else gets the published one.
//
// It reads the article into content.Article, the type pannier:generate --go
// wrote (content/types_gen.go), so the view reads {{.Title}} and
// {{.Author.Value.Name}}, checked by the compiler here. The other pages read
// maps, which need no generation step; both are first-class.
func Show(r *web.Request) *web.Response {
	reader, preview := site.Reader(r)
	locale := pannier.LocaleOf(r)
	article, err := pannier.Of[content.Article](reader).
		Locale(locale).
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover", "tags").
		Draft(preview).
		First(r)
	var invalid *store.InvalidError
	if errors.As(err, &invalid) {
		// Not a slug at all, such as one with capitals: no such page.
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err) // 404 for an unknown or unpublished slug, 403 without "Read drafts"
	}
	// The head tags come from the article's _seo, which the read resolved:
	// the search title or the title through the site's template, the
	// description or the start of the body, canonical and hreflang links.
	layout, err := site.NewLayout(r, article.SEO, preview)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("articles.show", ShowPage{Layout: layout, Article: article})
}
