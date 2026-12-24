package pannier

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Site says where the site that shows the content lives, and where each
// record is on it (ADR 0033). Pannier reads it to give records of a routed
// collection their _url, and pages their canonical and alternate URLs.
//
//	Site: pannier.Site{
//		URL: "https://example.com",
//		Routes: map[string]pannier.Route{
//			"articles": {Path: "/articles/{slug}"},
//			"docs":     {Func: content.DocPath},
//		},
//	}
//
// See docs/seo.md.
type Site struct {
	// URL is the site's address, such as https://example.com, without a
	// path. It defaults to the application's APP_URL, which suits a site
	// rendered by the application itself; a front end on another host sets
	// it. Records have no _url without one.
	URL string
	// Locales gives the address of each locale's site, by locale code, such
	// as {"el": "https://example.gr"}. A locale not listed lives at URL for
	// the default locale and at URL + "/" + code for the others.
	Locales map[string]string
	// XDefault is where a visitor whose language has no version goes (the
	// hreflang x-default): a locale code, or an absolute URL such as a
	// language picker. It defaults to the default locale.
	XDefault string
	// Routes gives the collections whose records are pages, by collection
	// name, and the path of each record.
	Routes map[string]Route
	// Pages lists the site's pages that are not records, such as /articles or
	// a guide read from a file, for the sitemap and llms.txt. A page is
	// what its handler gives Content.SEOPage: its Path is required, and one
	// with NoIndex is left out. With Locales and no Locale it is listed in
	// each of them; to give each language a title of its own, list it once per
	// Locale. It runs each time one of those files is asked for, with the
	// request as ctx. See docs/seo.md#pages-that-are-not-records.
	Pages func(ctx context.Context) ([]seo.Page, error)
	// VisitorSessions gives every visitor a session cookie and XSRF-TOKEN
	// with every page, as Laravel Go does by itself. Without it, a page of
	// the site sends them only when it uses the session: it has a form
	// with the session's token, or something was put in the session. Set it
	// when a script of the site's reads the XSRF-TOKEN cookie to post from
	// a page that has no form. See docs/application.md#cookies.
	VisitorSessions bool
	// TrailingSlash ends every page's path with a slash, /our-story/, as
	// WordPress does. Without it, paths have none, /our-story. Either way,
	// a request for a page in the other form is sent to this one with a
	// 301. A path whose last segment has a dot, such as /feed.xml, is a
	// file and is left as it is. See docs/seo.md#trailing-slashes.
	TrailingSlash bool

	// Index says whether search engines may index the site. It defaults
	// to true only when APP_ENV is production, so a staging site stays
	// out of search results: robots.txt then disallows everything, every
	// page's robots are "noindex, nofollow", and the pages the
	// application renders send X-Robots-Tag: noindex. Set it to new(true)
	// or new(false) to decide yourself.
	Index *bool
	// Robots are lines robots.txt adds after its own rules and before the
	// Sitemap line, such as "Disallow: /search" for the default group, or
	// "User-agent: GPTBot" and "Disallow: /" for a group of their own.
	Robots []string
	// SitemapSize lowers the number of records a sitemap file holds.
	// Pannier picks it from the number of locales, at most 10,000, so a
	// file stays under 50,000 URLs and 50 MB.
	SitemapSize int
	// SitemapImages adds the images of a record's media and rich text
	// fields to its sitemap entry, besides its share image.
	SitemapImages bool
	// SitemapMaxAge is how long a browser or CDN may keep a sitemap or
	// robots.txt (Cache-Control: max-age). It defaults to an hour.
	SitemapMaxAge time.Duration
	// NoLLMsTxt turns /llms.txt off (docs/seo.md#llmstxt). Pannier
	// serves it while the site is indexed: the site's name and
	// description, then the pages the sitemap lists, for AI tools.
	NoLLMsTxt bool

	// AutoRedirects says whether publishing a record at a new address adds
	// a redirect from the old one (ADR 0033), when the application has
	// redirects.Collection() among its collections. It defaults to true; set
	// it to new(false) to add redirects only by hand. See docs/seo.md.
	AutoRedirects *bool
	// MaxRegexRedirects is how many redirects may match by regular
	// expression. Each is tried on every request that would be a 404, so
	// it defaults to 200.
	MaxRegexRedirects int
	// NoMissingPages turns off the log of missing pages: the paths that
	// answered 404, shown beside the redirects with Create redirect. Pannier
	// keeps it while the site is indexed and has redirects.Collection(),
	// with no query string, address or user agent. See
	// docs/seo.md#missing-pages.
	NoMissingPages bool

	// Checks turns the editor's search engine checks off by name: set a
	// name to false, such as {"duplicate_description": false}. Every check
	// is on by default; the names are the Check* constants. See
	// docs/seo.md.
	Checks map[string]bool
}

// Route is where a collection's records live on the site: a Path pattern or
// a Func, not both.
type Route struct {
	// Path is a pattern such as "/articles/{slug}". A placeholder names id
	// or a top-level text, slug, select, integer or date field; its value
	// is escaped as a path segment. A record whose placeholder is empty has
	// no URL. A tree collection (ADR 0040) may use {_path}, the page's
	// whole path ("/about/team"), as the only placeholder: "{_path}" or
	// "/docs{_path}".
	Path string
	// Func returns a record's path, for what a pattern cannot say, such as
	// a parent's slug. Returning "" means the record is not a page. Keep it
	// cheap: a list calls it once per record.
	Func func(ctx context.Context, in RouteInput) (string, error)
	// NoSitemap leaves the collection out of the sitemap.
	NoSitemap bool

	// Title, Description and Image suggest a record's search title, its
	// description and its share image (a media library item's ID) when the
	// editor leaves the field empty, as _seo resolves it and as the admin's
	// "Use suggestion" copies it into the field. Returning "" falls back to
	// what Pannier does without one: the title through the site's title
	// template, the start of SEO.Description, the SEO.Image field. They
	// get the RouteInput a Func gets; they run once per record of a list
	// that asks for _seo, so they should not query. A Title is used as
	// written, without the site's title template.
	Title       func(ctx context.Context, in RouteInput) string
	Description func(ctx context.Context, in RouteInput) string
	Image       func(ctx context.Context, in RouteInput) string
}

// RouteInput is what a route function works from.
type RouteInput struct {
	// Collection is the record's collection.
	Collection string
	// Locale is the locale the path is for, or empty without locales.
	Locale string
	// Record is the record as read in Locale, or the editor's unsaved
	// values when the admin asks.
	Record store.Record
	// Content reads other records as the site does (Pannier.Site).
	Content *Content
}

// URLKey and SEOKey are the computed system keys of ADR 0033: a routed
// record's absolute URL, and a record's resolved search engine metadata.
const (
	URLKey = schema.URLKey
	SEOKey = schema.SEOKey
)

// route is a checked Route.
type route struct {
	collection *schema.Collection
	// noSitemap leaves the collection out of the sitemap.
	noSitemap bool
	// parts alternate literal text and placeholders: a part is a
	// placeholder when it is in names.
	parts []string
	names []string
	fn    func(ctx context.Context, in RouteInput) (string, error)
	// The generators of Route.Title, Description and Image, or nil.
	title, description, image func(ctx context.Context, in RouteInput) string
}

// generates reports whether the route suggests any search engine value
// itself, which then reads any field of the record.
func (rt *route) generates() bool {
	return rt != nil && (rt.title != nil || rt.description != nil || rt.image != nil)
}

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

// checkSite checks the site's configuration against the collections and
// returns the routes by collection.
func checkSite(reg *schema.Registry, site Site) (map[string]*route, error) {
	if site.URL != "" {
		if err := absoluteURL(site.URL); err != nil {
			return nil, fmt.Errorf("pannier: Site.URL %q: %w", site.URL, err)
		}
	}
	for _, code := range slices.Sorted(maps.Keys(site.Locales)) {
		if _, ok := reg.Locale(code); !ok {
			return nil, fmt.Errorf("pannier: Site.Locales names %q, which is not a locale; use one of %s", code, strings.Join(reg.LocaleCodes(), ", "))
		}
		if err := absoluteURL(site.Locales[code]); err != nil {
			return nil, fmt.Errorf("pannier: Site.Locales[%q] %q: %w", code, site.Locales[code], err)
		}
	}
	if x := site.XDefault; x != "" {
		if _, ok := reg.Locale(x); !ok && absoluteURL(x) != nil {
			return nil, fmt.Errorf("pannier: Site.XDefault %q is neither a locale nor an absolute URL", x)
		}
	}
	if site.SitemapSize < 0 {
		return nil, fmt.Errorf("pannier: Site.SitemapSize is %d; give a number of records, or 0 for Pannier's choice", site.SitemapSize)
	}
	if site.SitemapMaxAge < 0 {
		return nil, fmt.Errorf("pannier: Site.SitemapMaxAge is %s; give a duration, or 0 for an hour", site.SitemapMaxAge)
	}
	if site.MaxRegexRedirects < 0 {
		return nil, fmt.Errorf("pannier: Site.MaxRegexRedirects is %d; give a number of rules, or 0 for 200", site.MaxRegexRedirects)
	}
	for _, line := range site.Robots {
		if strings.ContainsAny(line, "\r\n") {
			return nil, fmt.Errorf("pannier: Site.Robots has %q, which holds a line break; give one line per item", line)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(site.Checks)) {
		if !slices.Contains(seo.Checks, name) {
			return nil, fmt.Errorf("pannier: Site.Checks names %q, which is not a check; use one of %s", name, strings.Join(seo.Checks, ", "))
		}
	}
	routes := map[string]*route{}
	for _, name := range slices.Sorted(maps.Keys(site.Routes)) {
		r := site.Routes[name]
		c := reg.Collection(name)
		if c == nil {
			return nil, fmt.Errorf("pannier: Site.Routes names %q, which is not a collection", name)
		}
		where := fmt.Sprintf("pannier: the route of %s", name)
		switch {
		case r.Path != "" && r.Func != nil:
			return nil, fmt.Errorf("%s has a Path and a Func; give one", where)
		case (r.Title != nil || r.Description != nil || r.Image != nil) && c.SEO == nil:
			return nil, fmt.Errorf("%s suggests search engine values (Title, Description or Image), but %s has no SEO; set SEO on the collection", where, name)
		case r.Func != nil:
			routes[name] = &route{collection: c, fn: r.Func, noSitemap: r.NoSitemap, title: r.Title, description: r.Description, image: r.Image}
			continue
		case r.Path == "":
			return nil, fmt.Errorf("%s needs a Path or a Func", where)
		case !strings.HasPrefix(r.Path, "/") && !strings.HasPrefix(r.Path, "{"+schema.PathKey+"}"):
			return nil, fmt.Errorf("%s: the path %q must start with /", where, r.Path)
		case r.Path != "/" && strings.HasSuffix(r.Path, "/"):
			return nil, fmt.Errorf("%s: the path %q ends with a slash; give it without one and set Site.TrailingSlash instead", where, r.Path)
		}
		rt := &route{collection: c, noSitemap: r.NoSitemap, title: r.Title, description: r.Description, image: r.Image}
		rest := r.Path
		for _, m := range placeholder.FindAllStringSubmatchIndex(r.Path, -1) {
			literal := r.Path[len(r.Path)-len(rest) : m[0]]
			name := r.Path[m[2]:m[3]]
			if err := checkPlaceholder(c, name); err != nil {
				return nil, fmt.Errorf("%s: %w", where, err)
			}
			rt.parts = append(rt.parts, literal, "{"+name+"}")
			if !slices.Contains(rt.names, name) {
				rt.names = append(rt.names, name)
			}
			rest = r.Path[m[1]:]
		}
		rt.parts = append(rt.parts, rest)
		if slices.Contains(rt.names, schema.PathKey) && len(rt.names) > 1 {
			return nil, fmt.Errorf("%s: the path %q has {%s} and other placeholders; {%s} is the whole path, so give it alone, with text before it", where, r.Path, schema.PathKey, schema.PathKey)
		}
		for _, p := range rt.parts {
			if !strings.HasPrefix(p, "{") && strings.ContainsAny(p, "{}") {
				return nil, fmt.Errorf("%s: the path %q has an unmatched brace", where, r.Path)
			}
		}
		routes[name] = rt
	}
	return routes, nil
}

// checkPlaceholder checks a path placeholder: id, or a top-level text,
// slug, select, integer or date field that is not private.
func checkPlaceholder(c *schema.Collection, name string) error {
	if name == "id" {
		return nil
	}
	if name == schema.PathKey {
		if !c.Tree {
			return fmt.Errorf("the placeholder {%s} is a page's path in a tree, and %s is not a tree; set Tree on it, or use a field", name, c.Name)
		}
		return nil
	}
	f := c.Field(name)
	if f == nil {
		return fmt.Errorf("the placeholder {%s} names no field of %s; use {id} or a text, slug, select, integer or date field", name, c.Name)
	}
	switch f.Kind {
	case schema.KindText, schema.KindSlug, schema.KindSelect, schema.KindInteger, schema.KindDate:
	default:
		return fmt.Errorf("the placeholder {%s} is a %s field; use a text, slug, select, integer or date field", name, f.Kind)
	}
	if f.Private {
		return fmt.Errorf("the placeholder {%s} is a private field; a URL would show its value to everyone", name)
	}
	return nil
}

// absoluteURL checks that s is an http(s) URL with a host and no query.
func absoluteURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("give an absolute http or https URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("give the address without a query or fragment")
	}
	return nil
}

// describe says what the route is, for pannier:doctor: its pattern or "a
// function", and the values it suggests.
func (rt *route) describe() string {
	out := strings.Join(rt.parts, "")
	if rt.fn != nil {
		out = "a function"
	}
	var gens []string
	for _, g := range []struct {
		name string
		set  bool
	}{{"title", rt.title != nil}, {"description", rt.description != nil}, {"image", rt.image != nil}} {
		if g.set {
			gens = append(gens, g.name)
		}
	}
	if len(gens) > 0 {
		out += "; suggests the " + strings.Join(gens, ", ")
	}
	if rt.noSitemap {
		out += "; not in the sitemap"
	}
	return out
}

// checksOff lists the editor's checks Site.Checks turns off.
func (g *Pannier) checksOff() []string {
	var off []string
	for _, name := range seo.Checks {
		if !g.checkOn(name) {
			off = append(off, name)
		}
	}
	return off
}

// usesPath reports whether the route is made of a tree's paths.
func (rt *route) usesPath() bool { return slices.Contains(rt.names, schema.PathKey) }

// treeAddress returns the absolute URL of a tree page whose path in locale
// (as the paths table has it, "" for every locale) is path, or "".
func (g *Pannier) treeAddress(rt *route, locale, path string) string {
	if path == "" {
		return ""
	}
	if !rt.collection.IsLocalized() || locale == "" {
		locale = g.defaultLocale()
	}
	var b strings.Builder
	for _, part := range rt.parts {
		if part == "{"+schema.PathKey+"}" {
			b.WriteString(path)
		} else {
			b.WriteString(part)
		}
	}
	return g.absolute(locale, b.String())
}

// needs returns the fields the route's path reads; all for a function.
func (rt *route) needs() (fields []string, all bool) {
	if rt.fn != nil {
		return nil, true
	}
	for _, name := range rt.names {
		if name != "id" {
			fields = append(fields, name)
		}
	}
	return fields, false
}

// path returns the path of record in locale, or "" when it has none.
func (g *Pannier) routePath(ctx context.Context, rt *route, locale string, record store.Record) (string, error) {
	if rt.fn != nil {
		return rt.fn(ctx, RouteInput{Collection: rt.collection.Name, Locale: locale, Record: record, Content: g.Site()})
	}
	var b strings.Builder
	for _, part := range rt.parts {
		name, ok := strings.CutPrefix(part, "{")
		if !ok {
			b.WriteString(part)
			continue
		}
		key := strings.TrimSuffix(name, "}")
		value := pathValue(record[key])
		if value == "" {
			return "", nil
		}
		if key == schema.PathKey {
			// A path, its segments escaped already.
			b.WriteString(value)
			continue
		}
		b.WriteString(url.PathEscape(value))
	}
	return b.String(), nil
}

// pathValue returns a placeholder's value as text.
func pathValue(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case fmt.Stringer:
		return v.String()
	}
	return fmt.Sprint(v)
}

// localeBase returns where the site of locale lives, without a trailing
// slash, or "" without a site URL. An empty locale is the default.
func (g *Pannier) localeBase(locale string) string {
	reg := g.Registry()
	if base, ok := g.cfg.Site.Locales[locale]; ok {
		return strings.TrimRight(base, "/")
	}
	if g.siteURL == "" {
		return ""
	}
	base := strings.TrimRight(g.siteURL, "/")
	if locale == "" || locale == reg.DefaultLocale() {
		return base
	}
	return base + "/" + locale
}

// absolute returns path on the site of locale, or "" when either is
// missing. A path that is already absolute is kept.
//
// The path is given the site's form (pagePath): without Site.TrailingSlash
// it has no trailing slash, except the root of a host, so the home page of
// a locale under a path, such as /el, is https://example.com/el, as the
// site's routes have it, and https://example.gr/ on a host of its own.
// With it, every page's path ends with one: https://example.com/el/.
func (g *Pannier) absolute(locale, path string) string {
	if path == "" {
		return ""
	}
	if absoluteURL(path) == nil {
		return path
	}
	base := g.localeBase(locale)
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	path = g.pagePath(path)
	if home := path == "/" || strings.HasPrefix(path, "/?") || strings.HasPrefix(path, "/#"); home && hasPath(base) && !g.cfg.Site.TrailingSlash {
		return base + path[1:]
	}
	return base + path
}

// hasPath reports whether an absolute URL without a trailing slash has a
// path after its host, such as https://example.com/el.
func hasPath(base string) bool {
	_, rest, _ := strings.Cut(base, "://")
	return strings.Contains(rest, "/")
}

// recordURL returns the absolute URL of record, a record of collection read
// in locale (empty for the default), as _url gives it: "" when the
// collection has no route, the site no URL, or the record no path.
func (g *Pannier) recordURL(ctx context.Context, collection, locale string, record store.Record) (string, error) {
	rt := g.routes[collection]
	if rt == nil {
		return "", nil
	}
	if !rt.collection.IsLocalized() {
		// A collection without localized fields is the same in every
		// locale, so it lives at the default locale's address.
		locale = g.defaultLocale()
	}
	path, err := g.routePath(ctx, rt, locale, record)
	if err != nil {
		return "", err
	}
	return g.absolute(locale, path), nil
}

// defaultLocale returns the default locale's code, or "" without locales.
func (g *Pannier) defaultLocale() string {
	if len(g.Registry().Locales()) == 0 {
		return ""
	}
	return g.Registry().DefaultLocale()
}
