// Package site holds what every page of the sample site shares: who it
// reads content as, the layout's data and the views' own functions.
//
// The pages read content through Pannier's local API (ADR 0030), in the
// application's own process, and render it with Laravel Go views. The same
// content is served to other front ends by the REST API under /api/v1.
package site

import (
	"context"
	"errors"
	"html/template"
	"strings"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// Reader returns who a page reads content as (pannier.Reader). Visitors get
// the site's own reader, which sees what is published whatever the Public
// role allows. The draft view an editor opens from the edit bar or the
// admin's preview column reads the working copy of that one record, with
// their unsaved changes. With ?preview, the person signed in to Pannier's
// admin sees every working copy, if their role may read drafts; anyone
// else gets a 403.
func Reader(r *web.Request) (reader *pannier.Content, preview bool) {
	return pannier.From(r).Reader(r)
}

// Locale returns the locale of the page's address: the default locale's
// pages are at /articles/…, the others' under their code, such as
// /el/articles/…, which is where Pannier's _url puts them.
func Locale(r *web.Request) string {
	reg := pannier.From(r).Registry()
	for _, code := range reg.LocaleCodes() {
		if code != reg.DefaultLocale() && strings.HasPrefix(r.URL.Path, "/"+code+"/") {
			return code
		}
	}
	return reg.DefaultLocale()
}

// Locales returns every locale's code, for pages that exist in all of
// them.
func Locales(r *web.Request) []string {
	return pannier.From(r).Registry().LocaleCodes()
}

// Layout is the data the layout reads: the site settings and the page's
// search engine metadata. The navigation is the menu with the key "main",
// which the layout reads itself with Pannier's menu view function.
type Layout struct {
	// SEO is the page's metadata, which {{seo .SEO}} writes into the
	// head: a record's _seo, or what Site().SEOPage gives.
	SEO      *seo.Meta
	Settings store.Record
	// Preview says the page shows working copies.
	Preview bool
	// ArticlesRoute names the route of the articles list in the page's locale,
	// such as articles.index.fr, for links to it: an article's tags are
	// localized, so a French tag lists French articles.
	ArticlesRoute string
}

// Lang is the page's language, for <html lang>.
func (l Layout) Lang() string {
	if l.SEO != nil && l.SEO.Locale != "" {
		return l.SEO.Locale
	}
	return "en"
}

// NewLayout reads what the layout shows. The settings are always the
// published ones, as are the pages in the navigation.
func NewLayout(r *web.Request, meta *seo.Meta, preview bool) (Layout, error) {
	reader := pannier.From(r).Site()
	settings, err := reader.Single("settings").Fields("site_name", "tagline", "brand_colour", "announcement", "announcement_link").Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Layout{}, err
	}
	articles := "articles.index"
	if code := Locale(r); code != pannier.From(r).Registry().DefaultLocale() {
		articles += "." + code
	}
	return Layout{SEO: meta, Settings: settings, Preview: preview, ArticlesRoute: articles}, nil
}

// ViewFuncs are the sample site's own view functions, beside Laravel Go's
// and Pannier's (richtext, variant, srcset, focal, seo and editable).
func ViewFuncs(context.Context) template.FuncMap {
	return template.FuncMap{
		// moment reads a date-time field, which a record holds as RFC 3339
		// text, for Laravel Go's date function: {{date "2 January 2006" (moment .date)}}.
		"moment": func(v any) time.Time {
			s, _ := v.(string)
			t, _ := time.Parse(time.RFC3339, s)
			return t
		},
		// section hands a page's section to its template with the page, so
		// the template can mark its fields for click-to-edit:
		// {{template "hero" (section $.Page .)}}, then {{editable .Page "sections" .Item._key "heading"}}.
		"section": func(page, item any) map[string]any {
			return map[string]any{"Page": page, "Item": item}
		},
	}
}
