package handlers

import (
	"slices"

	"go.laravel.com/config"
	"go.laravel.com/view"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/studio/content"
)

// developing reports whether the site runs locally or in tests, where
// ?theme= and ?scheme= show a page in another look, for screenshots.
func developing(r *web.Request) bool {
	env := config.From(r).App.Env
	return env == config.Local || env == config.Testing
}

// theme returns the look a page wears: the theme Site settings choose, or
// the first of content.Themes. While developing ?theme=bold shows another
// one; it is not kept in links, and a live site ignores it.
func theme(r *web.Request, settings store.Record) string {
	if developing(r) {
		if t := r.URL.Query().Get("theme"); slices.Contains(content.Themes, t) {
			return t
		}
	}
	if t, _ := settings["theme"].(string); slices.Contains(content.Themes, t) {
		return t
	}
	return content.Themes[0]
}

// darkThemes are the themes whose own scheme is dark whatever the
// visitor's device prefers.
var darkThemes = []string{"bold"}

// scheme returns the page's colour scheme: "light", "dark", or "auto" to
// follow the visitor's device. Site settings may fix it; "theme" (the
// default) keeps the theme's own. While developing ?scheme=light shows
// another.
func scheme(r *web.Request, settings store.Record, theme string) string {
	s, _ := settings["scheme"].(string)
	if developing(r) {
		if q := r.URL.Query().Get("scheme"); slices.Contains(content.Schemes, q) {
			s = q
		}
	}
	switch s {
	case "auto", "light", "dark":
		return s
	}
	if slices.Contains(darkThemes, theme) {
		return "dark"
	}
	return "auto"
}

// ColorScheme is the page's <meta name="color-scheme">: what the browser
// may draw its own parts in.
func (l Layout) ColorScheme() string {
	if l.Scheme == "auto" {
		return "light dark"
	}
	return l.Scheme
}

// themed returns a view of the page's theme, such as home.bold, when the
// theme has one of its own, else the shared view: themes change templates
// only where their layout differs (docs/starters.md).
func themed(r *web.Request, name, theme string) string {
	if v := name + "." + theme; view.Exists(r, v) {
		return v
	}
	return name
}

// Fonts are the font files a theme's stylesheet uses, in public/fonts: the
// layout preloads Main. Calm uses the system's serif and sans, so it loads
// no font.
type Fonts struct{ Main string }

var themeFonts = map[string]Fonts{
	"warm": {Main: "fonts/inter-latin.woff2"},
	"bold": {Main: "fonts/manrope-var.woff2"},
}

// Preload lists the font files the page's text needs first.
func (l Layout) Preload() []string {
	f := themeFonts[l.Theme]
	if f.Main == "" {
		return nil
	}
	return []string{f.Main}
}
