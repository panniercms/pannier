// Package handlers renders the Journal's pages. They read content through
// Pannier's local API (pannier.From(r).Site()), in this process, and render it
// with the views in resources/views.
//
// Every page exists in each language: the default (English) at /, any
// other under its code, such as /de/articles. That is where Pannier's _url puts records (see
// Site in content/content.go), so canonical and hreflang links lead here.
package handlers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// Locale returns the language of the page's address: the default
// language's pages are at /articles/…, the others' under their code.
func Locale(r *web.Request) string {
	reg := pannier.From(r).Registry()
	for _, code := range reg.LocaleCodes() {
		if code != reg.DefaultLocale() && (r.URL.Path == "/"+code || strings.HasPrefix(r.URL.Path, "/"+code+"/")) {
			return code
		}
	}
	return reg.DefaultLocale()
}

// reader returns who a page reads content as (pannier.Reader). Visitors get
// the site's own reader, which sees what is published. The draft view an
// editor opens from the edit bar or the admin's preview reads the working
// copy of that one record, with their unsaved changes; with ?preview,
// someone signed in to the admin whose role may read drafts sees every
// working copy, and anyone else gets a 403.
func reader(r *web.Request) (c *pannier.Content, preview bool) {
	return pannier.From(r).Reader(r)
}

// Language is a link in the language switcher.
type Language struct {
	Code, Label, URL string
	Current          bool
}

// Layout is what the layout reads, and every page's data embeds it.
type Layout struct {
	// SEO is the page's metadata, which {{seo .SEO}} writes into the head:
	// a record's _seo, or what SEOPage gives a page that is not a record.
	SEO *seo.Meta
	// Locale is the page's language.
	Locale   string
	Settings store.Record
	// Languages lists the page in each language, for the switcher.
	Languages []Language
	// Preview says the page shows working copies.
	Preview bool
	// Topics are every topic, for the footer.
	Topics []Topic
	// Feed is the page's own feed beside the site's, such as a topic's or
	// an author's; empty on other pages.
	Feed FeedLink
	// Now is the time of the request, for the date in the masthead and
	// the year in the footer.
	Now time.Time
	// IsHome says the page is the home page.
	IsHome bool
	// Theme is the site's look (content.Themes): the layout loads
	// public/themes/base.css and public/themes/<theme>.css, and pages whose
	// layout differs by theme pick their part with it.
	Theme string
	// Newsletter says the page ends with the newsletter box. Pages that
	// show a form of their own, such as Contact, leave it out, and so do
	// home pages that show it under their hero instead.
	Newsletter bool
	// Subscribe says the page has the newsletter box somewhere, at
	// #newsletter, for the header's Subscribe button.
	Subscribe bool
	prefix    string
	// pagePath gives a path the site's form (Content.PagePath).
	pagePath func(string) string
}

// FeedLink is a feed a page links to.
type FeedLink struct{ URL, Title string }

// newLayout reads what the layout shows: the settings in the page's
// language, always the published ones.
func newLayout(r *web.Request, meta *seo.Meta, preview bool) (Layout, error) {
	cms := pannier.From(r)
	reg := cms.Registry()
	locale := Locale(r)
	settings, err := cms.Site().Single("settings").Locale(locale).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Layout{}, err
	}
	l := Layout{SEO: meta, Locale: locale, Settings: settings, Preview: preview, Now: date.Now(r), Newsletter: true, Subscribe: true, pagePath: cms.Site().PagePath}
	l.Theme = theme(r, settings)
	if l.Topics, err = topics(r, false); err != nil {
		return Layout{}, err
	}
	if locale != reg.DefaultLocale() {
		l.prefix = "/" + locale
	}
	l.IsHome = r.URL.Path == cmp.Or(l.prefix, "/")
	// The page's address in each language comes from its hreflang links,
	// which name only the languages the page exists in. A language it is
	// missing in links to that language's home page.
	alternates := map[string]string{}
	if meta != nil {
		for _, a := range meta.Alternates {
			alternates[a.HrefLang] = pathOf(a.URL)
		}
	}
	// A site in one language has no switcher.
	codes := reg.LocaleCodes()
	if len(codes) < 2 {
		return l, nil
	}
	for _, code := range codes {
		lang := Language{Code: code, Label: reg.LocaleLabel(code), Current: code == locale, URL: alternates[code]}
		if lang.URL == "" {
			lang.URL = "/"
			if code != reg.DefaultLocale() {
				lang.URL = l.pagePath("/" + code)
			}
		}
		l.Languages = append(l.Languages, lang)
	}
	return l, nil
}

// pathOf returns the path of an absolute URL, so links stay on the host
// the visitor is on (localhost while developing).
func pathOf(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			return rest[j:]
		}
		return "/"
	}
	return u
}

// under returns the path of a file under a page, such as its feed: the
// page's path, with or without a trailing slash (Site.TrailingSlash), then
// name.
func under(pageURL, name string) string {
	return strings.TrimSuffix(pathOf(pageURL), "/") + "/" + name
}

// Path returns a path of the site in the page's language: /articles, or
// /de/articles on a German page, in the site's form (Site.TrailingSlash).
func (l Layout) Path(path string) string {
	if path == "/" && l.prefix != "" {
		path = ""
	}
	return l.pagePath(l.prefix + path)
}

// Date writes a date-time as "9 December 2026", with the month in the
// page's language. It takes a field's value or a time.
func (l Layout) Date(v any) string {
	t, ok := asTime(v)
	if !ok {
		return ""
	}
	return formatDate(t, l.Locale)
}

// ISODate writes a date-time for a <time datetime> attribute.
func (l Layout) ISODate(v any) string {
	t, ok := asTime(v)
	if !ok {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Accent sets the brand colour of Site settings, when there is one, in
// place of the theme's for buttons and bands, with the colour of text on
// it: black or white, whichever reads better, so no colour an editor picks
// makes a button unreadable. Links keep the theme's colour, which is
// checked against the page's background; the dark scheme keeps the theme's
// colours too (public/themes/base.css).
func (l Layout) Accent() template.CSS {
	colour, _ := l.Settings["brand_colour"].(string)
	if !hexColour(colour) {
		return ""
	}
	return template.CSS("--brand: " + colour + "; --on-brand: " + contrast(colour))
}

// Card is what partials/card.html reads: an article in a list, and the
// layout, which writes its date in the page's language.
type Card struct {
	Layout
	Article store.Record
	// Size is "lead" for a large card, "post" for an article in a feed
	// (partials/post.html) and "" for a card in a grid.
	Size string
	// Avatar shows the author's picture in the byline.
	Avatar bool
	// Sizes is the image's sizes attribute; each layout gives its own.
	Sizes string
	// Compact sets the card as a row with a small square picture on
	// phones, which keeps a list within the page budget: only the first
	// card of a list is shown large there.
	Compact bool
	// First is the first card of a page, whose image loads at once.
	First bool
	// Heading is the level of the card's title: "h2", or "h3" in a
	// section with a heading of its own.
	Heading string
}

// cardSizes is how wide a card's picture is in a grid of three, in a
// feed's lead post and in a feed's rows, for the sizes attribute.
const (
	gridSizes = "(min-width: 76rem) 23rem, (min-width: 40rem) 46vw, 92vw"
	feedSizes = "(min-width: 76rem) 46rem, (min-width: 64rem) 60vw, 92vw"
	rowSizes  = "(min-width: 48rem) 16rem, 92vw"
)

// Card returns an article's card on this page:
// {{template "partials.card" ($.Card . "h3" "first")}}. Its options are a
// size ("lead", "post"), a heading level ("h3"), "first" for the first
// image of the page, which loads at once, "avatar" for the author's picture
// in the byline, "row" for a post in a compact feed, and "compact" for a
// card shown as a row with a small picture on phones.
func (l Layout) Card(article store.Record, options ...string) Card {
	c := Card{Layout: l, Article: article, Heading: "h2", Sizes: gridSizes}
	for _, o := range options {
		switch o {
		case "lead":
			c.Size = o
		case "post":
			c.Size, c.Sizes = o, feedSizes
		case "row":
			c.Size, c.Sizes = "post", rowSizes
		case "h3":
			c.Heading = o
		case "first":
			c.First = true
		case "avatar":
			c.Avatar = true
		case "compact":
			c.Compact = true
		}
	}
	return c
}

// Lang returns the language of a field read on this page, for a lang
// attribute: the default language when the record has no text in the
// page's language yet and the read fell back to it, else "".
func Lang(record any, field string) string {
	rec, _ := record.(store.Record)
	fallback, _ := rec[store.FallbackKey].(map[string]string)
	return fallback[field]
}

func asTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, !x.IsZero()
	case *time.Time:
		if x == nil {
			return time.Time{}, false
		}
		return *x, true
	case string:
		t, err := time.Parse(time.RFC3339Nano, x)
		return t, err == nil
	}
	return time.Time{}, false
}

// failed answers a read that failed: the 404 page for a record that does
// not exist or is not published, or for a slug that cannot be one; the
// error otherwise (a 403 for ?preview without the right to read drafts).
func failed(r *web.Request, err error) *web.Response {
	var invalid *store.InvalidError
	if errors.Is(err, store.ErrNotFound) || errors.As(err, &invalid) {
		return NotFound(r)
	}
	return web.Fail(err)
}

// NotFoundPage is the data of the 404 page: a search box, the topics and
// the latest articles, to lead the visitor on.
type NotFoundPage struct {
	Layout
	Latest []store.Record
}

// NotFound renders the 404 page in the language of the address. The
// routes send every path that matches nothing here too.
func NotFound(r *web.Request) *web.Response {
	locale := Locale(r)
	title, err := text(r, "not_found_title")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := pannier.From(r).Site().SEOPage(r, seo.Page{
		Title: title, Locale: locale, NoIndex: true,
	})
	if err != nil {
		return web.Fail(err)
	}
	data := NotFoundPage{}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	latest, err := listCards(r, cards(r).Limit(3))
	if err != nil {
		return web.Fail(err)
	}
	data.Latest = latest.Items
	return web.View("notfound", data).WithStatus(http.StatusNotFound)
}

// seoPage returns the metadata of a page that is not a record, such as a
// list, which exists in every language at the same path.
// things describe the page as structured data (package seo); the home page
// gets the site's WebSite and Organization without asking.
func seoPage(r *web.Request, title, description string, things ...any) (*seo.Meta, error) {
	cms := pannier.From(r)
	locale := Locale(r)
	path := r.URL.RequestURI()
	if locale != cms.Registry().DefaultLocale() {
		path = strings.TrimPrefix(path, "/"+locale)
		if path == "" || path[0] == '?' {
			path = "/" + path
		}
	}
	return cms.Site().SEOPage(r, seo.Page{
		Title: title, Description: description, Path: path,
		Locale: locale, Locales: cms.Registry().LocaleCodes(), JSONLD: things,
	})
}

// ViewFuncs are the Journal's own view functions, beside Laravel Go's and
// Pannier's (richtext, variant, srcset, focal, seo, menu and str).
func ViewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		// asset is a file in public/ with a version from its content, so
		// browsers may keep it for a long time and still get each change.
		"asset": func(name string) string { return assetURL(config.From(ctx).App.PublicPath(name), name) },
		// lang is the language a record's field was read in when it is
		// not the page's: {{with lang . "title"}} lang="{{.}}"{{end}}.
		"lang": Lang,
		// local drops the site's own address from the URLs in s, such as
		// a srcset of variants, so pages repeat less: "/api/v1/media/…".
		// URLs on another host, such as a CDN's, are kept as they are.
		"local": func(s string) string {
			root := strings.TrimSuffix(config.From(ctx).App.URL, "/")
			if root == "" {
				return s
			}
			return strings.ReplaceAll(s, root+"/", "/")
		},
		// records returns the expanded records of a relations field,
		// leaving out ids that were not expanded.
		"records": records,
		// lines splits a string written one item per line.
		"lines": lines,
		// anchored gives an article's headings their ids, for the "On
		// this page" links: {{anchored (richtext .Body "content") $.Headings}}.
		"anchored": anchored,
		// first returns the first of a list of expanded records, such as
		// an article's first topic, or nil.
		"first": func(v any) map[string]any {
			if list := records(v); len(list) > 0 {
				return list[0]
			}
			return nil
		},
	}
}

var assets sync.Map // file path → URL

func assetURL(path, name string) string {
	if u, ok := assets.Load(path); ok {
		return u.(string)
	}
	u := "/" + name
	if data, err := os.ReadFile(path); err == nil {
		sum := sha256.Sum256(data)
		u += "?v=" + hex.EncodeToString(sum[:5])
	}
	assets.Store(path, u)
	return u
}

func hexColour(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	_, err := strconv.ParseUint(s[1:], 16, 32)
	return err == nil
}

// contrast returns "#000" or "#fff" for text on the colour ("#rrggbb"),
// whichever has the higher WCAG contrast ratio.
func contrast(colour string) string {
	var lum float64
	for i, weight := range []float64{0.2126, 0.7152, 0.0722} {
		v, _ := strconv.ParseUint(colour[1+2*i:3+2*i], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		lum += weight * c
	}
	// The ratio with white is 1.05/(L+0.05), with black (L+0.05)/0.05.
	if 1.05/(lum+0.05) >= (lum+0.05)/0.05 {
		return "#fff"
	}
	return "#000"
}

// Chips is what partials/chips.html reads: links to the topics over a
// list, with the one shown marked.
type Chips struct {
	// All links to every article; empty to leave it out.
	All     string
	Topics  []Topic
	Current string
	Total   int
}

// Chips returns the topic links over a list: {{template "partials.chips"
// ($.Chips .Topics .Current .Articles.Total)}}. current is the slug of
// the topic shown, "" for every article; total is how many there are.
func (l Layout) Chips(topics []Topic, current string, total int) Chips {
	return Chips{All: l.Path("/articles"), Topics: topics, Current: current, Total: total}
}

// SearchBox is what partials/search.html reads.
type SearchBox struct{ Action, ID, Query string }

// SearchBox returns a search box with the given id, holding query.
func (l Layout) SearchBox(id, query string) SearchBox {
	return SearchBox{Action: l.Path("/search"), ID: id, Query: query}
}
