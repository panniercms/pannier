package handlers

import (
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.laravel.com/config"
	"go.laravel.com/view"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/journal/content"
)

// theme returns the look a page wears: the theme Site settings choose, or
// the first of content.Themes. While developing (APP_ENV local or testing)
// ?theme=studio shows another one, for screenshots; it is not kept in links.
func theme(r *web.Request, settings store.Record) string {
	if env := config.From(r).App.Env; env == config.Local || env == config.Testing {
		if t := r.URL.Query().Get("theme"); slices.Contains(content.Themes, t) {
			return t
		}
	}
	if t, _ := settings["theme"].(string); slices.Contains(content.Themes, t) {
		return t
	}
	return content.Themes[0]
}

// themed returns a view of the page's theme, such as home.studio, when the
// theme has one of its own, else the shared view, else the default
// theme's: themes change templates only where their layout differs
// (docs/starters.md).
func themed(r *web.Request, name, theme string) string {
	if v := name + "." + theme; view.Exists(r, v) {
		return v
	}
	if view.Exists(r, name) {
		return name
	}
	return name + "." + content.Themes[0]
}

// Fonts are the font files a theme's stylesheet uses, in public/fonts: the
// layout preloads Main.
type Fonts struct{ Main string }

var themeFonts = map[string]Fonts{
	"bureau": {Main: "fonts/manrope-var.woff2"},
	"studio": {Main: "fonts/geologica-var.woff2"},
	"signal": {Main: "fonts/inter-latin.woff2"},
}

// Preload lists the font files the page's text needs first.
func (l Layout) Preload() []string {
	f := themeFonts[l.Theme]
	if f.Main == "" {
		return nil
	}
	return []string{f.Main}
}

// Sidebar is what partials/sidebar.html reads: the topics with how many
// articles each has, the newest articles and the authors.
type Sidebar struct {
	Layout
	// About shows the box about the magazine, with the authors' pictures.
	About   bool
	Topics  []Topic
	Newest  []store.Record
	Authors []AuthorCard
	// Search is the search box's id, unique on the page.
	Search string
}

// sidebar reads what the sidebar shows. The layout is filled in later by
// Layout.Side, as the page's layout is made last.
func sidebar(r *web.Request, about bool) (*Sidebar, error) {
	s := &Sidebar{About: about, Search: "q-side"}
	var err error
	if s.Topics, err = topics(r, true); err != nil {
		return nil, err
	}
	newest, err := pannier.From(r).Site().Collection("articles").Locale(pannier.LocaleOf(r)).
		Expand("cover").Fields("title", "_url", "date", "cover").Sort("-date").Limit(3).List(r)
	if err != nil {
		return nil, err
	}
	s.Newest = newest.Items
	if about {
		if s.Authors, err = authorCards(r); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Side returns the sidebar with the page's layout, for
// {{template "partials.sidebar" ($.Side .Sidebar)}}.
func (l Layout) Side(s *Sidebar) Sidebar {
	if s == nil {
		return Sidebar{Layout: l}
	}
	c := *s
	c.Layout = l
	return c
}

// Heading is a heading of an article, for its "On this page" links.
type Heading struct{ ID, Text string }

// headings returns the second-level headings of a text, with an id each
// made from its words, unique in the text.
func headings(doc *richtext.Node) []Heading {
	var out []Heading
	seen := map[string]int{}
	if doc == nil {
		return nil
	}
	for _, n := range doc.Content {
		if n.Type != "heading" {
			continue
		}
		if fmt.Sprint(n.Attrs["level"]) != "2" {
			continue
		}
		text := richtext.Text(&richtext.Node{Type: "doc", Content: []*richtext.Node{n}})
		id := slug(text)
		if id == "" || strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII }) {
			id = fmt.Sprintf("section-%d", len(out)+1)
		}
		seen[id]++
		if seen[id] > 1 {
			id = fmt.Sprintf("%s-%d", id, seen[id])
		}
		out = append(out, Heading{ID: id, Text: strings.TrimSpace(text)})
	}
	return out
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// slug makes an anchor from a heading's Latin letters and digits: lower
// case, with hyphens between words. A heading in another script gets "section-2" instead (headings), so its link stays readable.
func slug(s string) string {
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

var h2 = regexp.MustCompile(`<h2>`)

// anchored gives the text's second-level headings the ids of hs, in order,
// so the "On this page" links lead to them. Rich text writes its headings
// without attributes, so each <h2> is one of them.
func anchored(body template.HTML, hs []Heading) template.HTML {
	i := 0
	// #nosec G203 -- the ids are made of letters, digits and hyphens.
	return template.HTML(h2.ReplaceAllStringFunc(string(body), func(m string) string {
		if i >= len(hs) {
			return m
		}
		i++
		return `<h2 id="` + hs[i-1].ID + `">`
	}))
}

// lines splits a site string written one item per line, such as the home
// page's list of reasons, leaving out empty lines.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
