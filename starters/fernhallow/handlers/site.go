// Package handlers renders Fernhallow House's pages. They read content
// through Pannier's local API (pannier.From(r).Site()), in this process, and
// render it with the views in resources/views. The booking pages write a
// booking the same way (booking.go).
package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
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
	// pagePath gives a path the site's form (Content.PagePath).
	pagePath func(string) string
}

// newLayout reads what the layout shows: the published settings.
func newLayout(r *web.Request, meta *seo.Meta, preview bool) (Layout, error) {
	cms := pannier.From(r)
	settings, err := cms.Site().Single(content.Settings.Name).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Layout{}, err
	}
	return Layout{SEO: meta, Settings: settings, Preview: preview, Now: date.Now(r), pagePath: cms.Site().PagePath}, nil
}

// Path gives a path of the site its form, with or without a trailing slash
// (Site.TrailingSlash), for a link written in a template.
func (l Layout) Path(path string) string { return l.pagePath(path) }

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
	return pannier.From(r).Site().SEOPage(r, seo.Page{Title: title, Path: path, Locale: "en", NoIndex: noIndex})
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
		// lines splits a text written one item per line.
		"lines": lines,
		// oneline writes a text written one item per line on one line, the
		// items between commas: an address in a sentence.
		"oneline": func(s string) string { return strings.Join(lines(s), ", ") },
		// emph sets the words of a heading that "emphasis" names apart, in
		// an <em>: {{emph .heading .emphasis}}.
		"emph": emph,
		// gbp writes an amount in pounds: "£435", or "£92.50".
		"gbp": gbp,
		// day writes a date for a guest: "Fri 22 May".
		"day": func(t time.Time) string { return t.Format("Mon 2 Jan") },
		// longday writes a date in full: "Friday 22 May 2026".
		"longday": func(t time.Time) string { return t.Format("Monday 2 January 2006") },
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

// gbp writes a decimal amount in pounds, without pence when there are none.
func gbp(v any) string {
	s := content.Money(v)
	if s == "" {
		return ""
	}
	r, _ := new(big.Rat).SetString(s)
	if r.IsInt() {
		return "£" + thousands(r.Num().String())
	}
	whole, frac, _ := strings.Cut(r.FloatString(2), ".")
	return "£" + thousands(whole) + "." + frac
}

// thousands puts commas between groups of three digits: 1,450.
func thousands(s string) string {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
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
	return pannier.From(r).Site().StringIn(r, name, "en", args...)
}
