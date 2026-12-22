// Package handlers renders Studio's pages. They read content through
// Pannier's local API (pannier.From(r).Site()), in this process, and render it
// with the views in resources/views.
//
// Every page exists in each language: the default (English) at /, any
// other under its code, such as /de/services/websites. That is where Pannier's _url puts
// records (see Site in content/content.go), so canonical and hreflang links
// lead here.
package handlers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// Locale returns the language of the page's address: the default
// language's pages are at /services/…, the others' under their code.
func Locale(r *web.Request) string {
	reg := pannier.From(r).Registry()
	for _, code := range reg.LocaleCodes() {
		if code != reg.DefaultLocale() && (r.URL.Path == "/"+code || strings.HasPrefix(r.URL.Path, "/"+code+"/")) {
			return code
		}
	}
	return reg.DefaultLocale()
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
	// Locale is the page's language, DefaultLocale the site's first.
	Locale, DefaultLocale string
	// Settings are Site settings in the page's language, the logo and the
	// header button's link read.
	Settings store.Record
	// Languages lists the page in each language, for the switcher.
	Languages []Language
	// Preview says the page shows working copies.
	Preview bool
	// Now is the time of the request, for the year in the footer.
	Now time.Time
	// IsHome says the page is the home page.
	IsHome bool
	// Theme is the site's look (content.Themes): the layout loads
	// public/themes/base.css and public/themes/<theme>.css.
	Theme string
	// Scheme is "light", "dark" or "auto" (the visitor's device), from
	// the theme and Site settings (scheme in theme.go).
	Scheme string
	prefix string
	// pagePath gives a path the site's form (Content.PagePath).
	pagePath func(string) string
}

// newLayout reads what the layout shows: the settings in the page's
// language, always the published ones.
func newLayout(r *web.Request, meta *seo.Meta, preview bool) (Layout, error) {
	cms := pannier.From(r)
	reg := cms.Registry()
	locale := Locale(r)
	settings, err := cms.Site().Single("settings").Locale(locale).Expand("logo").Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Layout{}, err
	}
	l := Layout{SEO: meta, Locale: locale, DefaultLocale: reg.DefaultLocale(), Settings: settings, Preview: preview, Now: date.Now(r), pagePath: cms.Site().PagePath}
	l.Theme = theme(r, settings)
	l.Scheme = scheme(r, settings, l.Theme)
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

// Path returns a path of the site in the page's language: /services, or
// /de/services on a German page, in the site's form (Site.TrailingSlash).
func (l Layout) Path(path string) string {
	if path == "/" && l.prefix != "" {
		path = ""
	}
	return l.pagePath(l.prefix + path)
}

// Accent sets the brand colour of Site settings, when there is one, in
// place of the theme's for buttons and bands in the light scheme, with the
// colour of text on it: black or white, whichever reads better, so no
// colour an editor picks makes a button unreadable
// (public/themes/base.css).
func (l Layout) Accent() template.CSS {
	colour, _ := l.Settings["brand_colour"].(string)
	if !hexColour(colour) {
		return ""
	}
	return template.CSS("--brand: " + colour + "; --on-brand: " + contrast(colour))
}

// Lang returns the language of a field read on this page, for a lang
// attribute: the default language when the record has no text in the
// page's language yet and the read fell back to it, else "".
func Lang(record any, field string) string {
	rec, _ := record.(store.Record)
	fallback, _ := rec[store.FallbackKey].(map[string]string)
	return fallback[field]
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

// NotFoundPage is the data of the 404 page: the services, to lead the
// visitor on.
type NotFoundPage struct {
	Layout
	Services []store.Record
}

// NotFound renders the 404 page in the language of the address. The
// fallback route sends every path that is not a page here too.
func NotFound(r *web.Request) *web.Response {
	locale := Locale(r)
	title, err := text(r, "not_found_title")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := pannier.From(r).Site().SEOPage(r, seo.Page{Title: title, Locale: locale, NoIndex: true})
	if err != nil {
		return web.Fail(err)
	}
	data := NotFoundPage{}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	if data.Services, err = allServices(r); err != nil {
		return web.Fail(err)
	}
	return web.View("notfound", data).WithStatus(http.StatusNotFound)
}

// ViewFuncs are Studio's own view functions, beside Laravel Go's and
// Pannier's (richtext, variant, srcset, focal, seo, jsonld, menu, str, form
// and editable).
func ViewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		// asset is a file in public/ with a version from its content, so
		// browsers may keep it for a long time and still get each change.
		"asset": func(name string) string { return assetURL(config.From(ctx).App.PublicPath(name), name) },
		// lang is the language a record's field was read in when it is
		// not the page's: {{with lang . "title"}} lang="{{.}}"{{end}}.
		"lang": Lang,
		// local drops the site's own address from the URLs in s, such as
		// a srcset of variants, so pages repeat less.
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
		// lines splits a text written one item per line.
		"lines": lines,
		// emph sets the words of a heading that a hero's "emphasis"
		// names apart, in an <em>: {{emph .heading .emphasis}}.
		"emph": emph,
		// initials are a person's initials, for a portrait they lack.
		"initials": initials,
		// stars writes a rating out of five as stars: ★★★★★.
		"stars": stars,
		// two writes a number with two digits: 01, 02.
		"two": func(i int) string { return fmt.Sprintf("%02d", i) },
		// tel turns a phone number into a tel: address: "+44 1632 960 123"
		// is "tel:+441632960123".
		"tel": func(phone string) template.URL {
			// #nosec G203 -- only digits and a leading plus are kept.
			return template.URL("tel:" + strings.Map(func(r rune) rune {
				if unicode.IsDigit(r) || r == '+' {
					return r
				}
				return -1
			}, phone))
		},
		// add adds two numbers, for numbering from one.
		"add": func(a, b int) int { return a + b },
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

// records returns the records an expanded relations field holds.
func records(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		var out []map[string]any
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// lines splits a text written one item per line, leaving out empty lines.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// emph returns heading as HTML, with the first place it holds words in an
// <em>; heading alone, escaped, when words is empty or not in it.
func emph(heading, words string) template.HTML {
	esc := template.HTMLEscapeString
	words = strings.TrimSpace(words)
	i := strings.Index(heading, words)
	if words == "" || i < 0 {
		return template.HTML(esc(heading)) // #nosec G203 -- escaped
	}
	// #nosec G203 -- every part is escaped.
	return template.HTML(esc(heading[:i]) + "<em>" + esc(words) + "</em>" + esc(heading[i+len(words):]))
}

// initials returns the first letter of a name's first and last words, in
// capitals: "Nora Pike" is "NP".
func initials(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) })
	if len(words) == 0 {
		return ""
	}
	first, _ := utf8.DecodeRuneInString(words[0])
	if len(words) == 1 {
		return strings.ToUpper(string(first))
	}
	last, _ := utf8.DecodeRuneInString(words[len(words)-1])
	return strings.ToUpper(string(first) + string(last))
}

// stars returns n stars, from none to five.
func stars(v any) string {
	return strings.Repeat("★", min(5, max(0, number(v))))
}

// number reads an integer field, which the store gives as a number of one
// type or another.
func number(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case *int64:
		if x != nil {
			return int(*x)
		}
	}
	return 0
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

// text returns a site string in the page's language (content/strings.go):
// what an editor wrote in the admin, or else its English default. args
// fill its placeholders, a name and a value each. Templates use
// {{str "name"}} instead.
func text(r *web.Request, name string, args ...any) (string, error) {
	return pannier.From(r).Site().StringIn(r, name, Locale(r), args...)
}
