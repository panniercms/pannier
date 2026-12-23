// Package handlers renders Fernhallow House's pages. They read content
// through Pannier's local API (pannier.From(r).Site()), in this process, and
// render it with the views in resources/views. The booking pages write a
// booking the same way (booking.go).
package handlers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// Layout is what the layout reads, and every page's data embeds it.
type Layout struct {
	// SEO is the page's metadata, which {{seo .SEO}} writes into the head:
	// a record's _seo, or what SEOPage gives a page that is not a record.
	SEO *seo.Meta
	// Settings are Site settings.
	Settings store.Record
	// Preview says the page shows working copies.
	Preview bool
	// Now is the time of the request, for the year in the footer.
	Now time.Time
	// Section names the part of the site the page is in, for the header's
	// links: "rooms", "book" or "".
	Section string
	// Locale is the page's language, and Languages the page in each, for
	// the switcher; none on a page that is in one language only.
	Locale    string
	Languages []Language
	prefix    string
	// pagePath gives a path the site's form (Content.PagePath).
	pagePath func(string) string
}

// Language is an entry of the language switcher.
type Language struct {
	Code, Label, URL string
	Current          bool
}

// newLayout reads what the layout shows: the published settings, in the
// page's language, and the page's address in the others.
func newLayout(r *web.Request, meta *seo.Meta, preview bool) (Layout, error) {
	cms := pannier.From(r)
	locale := pannier.LocaleOf(r)
	settings, err := cms.Site().Single(content.Settings.Name).Locale(locale).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Layout{}, err
	}
	l := Layout{SEO: meta, Settings: settings, Preview: preview, Now: date.Now(r), Locale: locale, prefix: prefixOf(r, locale), pagePath: cms.Site().PagePath}
	// A page's hreflang links are its address in each language it exists in.
	// The booking's steps are the same in each, with the stay so far.
	alternates := map[string]string{}
	if meta != nil {
		for _, a := range meta.Alternates {
			alternates[a.HrefLang] = pathOf(a.URL)
		}
	}
	bare := strings.TrimPrefix(r.URL.Path, l.prefix)
	step := bare == "/book" || bare == "/book/rooms" || bare == "/book/details"
	if strings.HasPrefix(bare, "/book/stay/") {
		return l, nil // a signed address, in the booking's own language
	}
	for _, lang := range content.Languages {
		to := alternates[lang.Code]
		if step {
			to = l.pagePath(prefixOf(r, lang.Code) + bare)
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
		}
		if to == "" {
			to = l.pagePath(cmp.Or(prefixOf(r, lang.Code), "/"))
		}
		l.Languages = append(l.Languages, Language{Code: lang.Code, Label: lang.Label, Current: lang.Code == locale, URL: to})
	}
	return l, nil
}

// prefixOf is what a language's addresses start with: "" for the site's
// first, "/fr" for French.
func prefixOf(r *web.Request, locale string) string {
	if locale == pannier.From(r).Registry().DefaultLocale() {
		return ""
	}
	return "/" + locale
}

// pathOf is the path of an address, so links stay on the host the visitor is
// on.
func pathOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Path == "" {
		return "/"
	}
	return u.Path
}

// sitePath is a path of the site in the page's language: /fr/book on a French
// page.
func sitePath(r *web.Request, path string) string {
	prefix := prefixOf(r, pannier.LocaleOf(r))
	if path == "/" && prefix != "" {
		path = ""
	}
	return pannier.From(r).Site().PagePath(prefix + path)
}

// Path is a path of the site in the page's language, with or without a
// trailing slash (Site.TrailingSlash), for a link written in a template.
func (l Layout) Path(path string) string {
	if path == "/" && l.prefix != "" {
		path = ""
	}
	return l.pagePath(l.prefix + path)
}

// SiteName is the guesthouse's name, from Site settings.
func (l Layout) SiteName() string {
	if s, _ := l.Settings["site_name"].(string); s != "" {
		return s
	}
	return "Fernhallow House"
}

// seoPage is the metadata of a page that is not a record, such as a
// booking step.
func seoPage(r *web.Request, title, path string, noIndex bool) (*seo.Meta, error) {
	return pannier.From(r).Site().SEOPage(r, seo.Page{Title: title, Path: path, Locale: pannier.LocaleOf(r), NoIndex: noIndex})
}

// failed answers a read that failed: the 404 page for a record that does
// not exist or is not published, or for a slug that cannot be one; the
// error otherwise.
func failed(r *web.Request, err error) *web.Response {
	var invalid *store.InvalidError
	if errors.Is(err, store.ErrNotFound) || errors.As(err, &invalid) {
		return NotFound(r)
	}
	return web.Fail(err)
}

// NotFoundPage is the data of the 404 page: the rooms, to lead the
// visitor on.
type NotFoundPage struct {
	Layout
	Rooms []store.Record
}

// NotFound renders the 404 page. The fallback route sends every path that
// is not a page here too.
func NotFound(r *web.Request) *web.Response {
	title, err := text(r, "not_found_title")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := seoPage(r, title, "", true)
	if err != nil {
		return web.Fail(err)
	}
	data := NotFoundPage{}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	if data.Rooms, err = allRooms(r); err != nil {
		return web.Fail(err)
	}
	return web.View("notfound", data).WithStatus(http.StatusNotFound)
}

// ViewFuncs are Fernhallow's own view functions, beside Laravel Go's and
// Pannier's (richtext, variant, srcset, focal, seo, jsonld, menu, str and
// editable).
func ViewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		// asset is a file in public/ with a version from its content, so
		// browsers may keep it for a long time and still get each change.
		"asset": func(name string) string { return assetURL(config.From(ctx).App.PublicPath(name), name) },
		// local drops the site's own address from the URLs in s, such as
		// a srcset of variants, so pages repeat less.
		"local": func(s string) string {
			root := strings.TrimSuffix(config.From(ctx).App.URL, "/")
			if root == "" {
				return s
			}
			return strings.ReplaceAll(s, root+"/", "/")
		},
		// paragraphs splits a text at its empty lines.
		"paragraphs": func(s string) []string {
			return lines(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n\n", "\n"))
		},
		// fragment reports whether a link leads to a part of a page.
		"fragment": func(address string) bool { return strings.Contains(address, "#") },
		// colour is a room's colour as a style, or nothing: {{colour .colour}}.
		"colour": colour,
		// quoted puts a guest's words in the page's language's quotation marks.
		"quoted": func(s string) string { return content.Quoted(pannier.LocaleOf(ctx), s) },
		// lines splits a text written one item per line.
		"lines": lines,
		// oneline writes a text written one item per line on one line, the
		// items between commas: an address in a sentence.
		"oneline": func(s string) string { return strings.Join(lines(s), ", ") },
		// emph sets the words of a heading that "emphasis" names apart, in
		// an <em>: {{emph .heading .emphasis}}.
		"emph": emph,
		// gbp writes an amount in pounds in the page's language: "£435", or
		// "435 £" in French.
		"gbp": func(v any) string { return content.Pounds(pannier.LocaleOf(ctx), content.Money(v)) },
		// day writes a date for a guest: "Fri 22 May".
		"day": func(t time.Time) string { return content.Date(pannier.LocaleOf(ctx), t, i18n.DateDay) },
		// longday writes a date in full: "Friday, 22 May 2026".
		"longday": func(t time.Time) string { return content.Date(pannier.LocaleOf(ctx), t, i18n.DateFull) },
		// first is the first of a list of media, or nil.
		"first": first,
		// seq counts from 1 to n, for a list of choices.
		"seq": func(n int) []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i + 1
			}
			return out
		},
		// add adds two numbers, for numbering from one.
		"add": func(a, b int) int { return a + b },
	}
}

// hexColour is a colour as schema.Color stores it.
var hexColour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// colour sets --room to a room's colour, for the stylesheet.
func colour(v any) template.HTMLAttr {
	s, _ := v.(string)
	if !hexColour.MatchString(s) {
		return ""
	}
	return template.HTMLAttr(` style="--room: ` + s + `"`) // #nosec G203 -- matched above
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

// first returns the first item of a list of media, or the value itself
// when it is one item.
func first(v any) any {
	switch x := v.(type) {
	case []any:
		if len(x) > 0 {
			return x[0]
		}
		return nil
	case []map[string]any:
		if len(x) > 0 {
			return x[0]
		}
		return nil
	}
	return v
}

// text returns a site string (content/strings.go): what an editor wrote in
// the admin, or else its default. args fill its placeholders, a name and a
// value each. Templates use {{str "name"}} instead.
func text(r *web.Request, name string, args ...any) (string, error) {
	return pannier.From(r).Site().StringIn(r, name, pannier.LocaleOf(r), args...)
}
