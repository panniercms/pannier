package pannier

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// llms.txt (ADR 0033, note of 2026-12-16; llmstxt.org): the site's name and
// description, then the sitemap's pages, a section per routed collection
// and per section of Site.Pages, each page a link with its title and description. It lists what the
// sitemap lists, read the same way (sitemapEntries), and is served only
// while the site is indexed.

const (
	// llmsEntries is about the most pages a collection's section lists, so
	// the file stays small enough for a model to read whole; with locales
	// it is fewer records. The sitemap lists the rest.
	llmsEntries = 500
	// llmsTitleLength and llmsNoteLength are the most characters a page's
	// title and description take.
	llmsTitleLength = 200
	llmsNoteLength  = 300
)

// llmsSize returns how many records of c llms.txt lists.
func (g *Pannier) llmsSize(c *schema.Collection) int {
	locales := 1
	if c.IsLocalized() {
		locales = max(1, len(g.Registry().Locales()))
	}
	return max(1, llmsEntries/locales)
}

// llmsServed reports whether the site has an llms.txt at all: it is
// indexed and has not turned it off.
func (g *Pannier) llmsServed() bool { return g.indexed && !g.cfg.Site.NoLLMsTxt }

// llmsCollection is a collection llms.txt lists, with its share of the
// records and when they last changed.
type llmsCollection struct {
	rt      *route
	count   int
	lastmod time.Time
}

// llmsCollections returns the routed collections in the sitemap that p
// may read, each with the range of records llms.txt lists.
func (g *Pannier) llmsCollections(ctx context.Context, p access.Principal) ([]llmsCollection, error) {
	var out []llmsCollection
	for _, name := range g.sitemapNames() {
		rt := g.sitemapRoute(name)
		if !g.store.Can(ctx, p, access.Read, name).Allowed {
			continue
		}
		count, lastmod, err := g.store.SitemapRange(ctx, p, name, "", g.llmsSize(rt.collection))
		if err != nil {
			return nil, err
		}
		out = append(out, llmsCollection{rt: rt, count: count, lastmod: lastmod})
	}
	return out, nil
}

// llmsTxt writes the document: the site's name (its SiteSEO name, else
// APP_NAME, else its host) and description, then a section per collection
// with pages, in the default locale first and then a section per other
// locale, as the sitemap lists them, then the pages that are not records,
// under the headings they name: a collection's section when it is one's.
func (g *Pannier) llmsTxt(ctx context.Context, p access.Principal, site siteDefaults, collections []llmsCollection, pages []sitePage) ([]byte, error) {
	var b strings.Builder
	name := site.Name
	if name == "" {
		name = config.From(ctx).App.Name
	}
	if name == "" {
		if u, err := url.Parse(g.sitemapBase()); err == nil {
			name = u.Host
		}
	}
	b.WriteString("# " + llmsText(name, llmsTitleLength) + "\n")
	if d := llmsText(site.Description, 0); d != "" {
		b.WriteString("\n> " + d + "\n")
	}

	labels := map[string]string{}
	for _, l := range g.Registry().Locales() {
		labels[l.Code] = l.Label
	}
	def := g.defaultLocale()
	var sections []*llmsPart
	section := func(label, code string) *llmsPart {
		heading := label
		if code != def {
			heading += " (" + cmpOr(labels[code], code) + ")"
		}
		heading = llmsText(heading, 0)
		for _, s := range sections {
			if s.heading == heading {
				return s
			}
		}
		s := &llmsPart{heading: heading}
		sections = append(sections, s)
		return s
	}
	for _, lc := range collections {
		if lc.count == 0 {
			continue
		}
		c := lc.rt.collection
		size := g.llmsSize(c)
		lines := map[string][]string{}
		last, err := g.sitemapEntries(ctx, p, c, "", size, sitemapRead{fields: llmsFields(c), noImages: true}, func(e sitemapEntry) error {
			lines[e.locale] = append(lines[e.locale], llmsLine(c, e))
			return nil
		})
		if err != nil {
			return nil, err
		}
		more := false
		if last != "" && lc.count >= size {
			items, err := g.store.SitemapItems(ctx, p, c.Name, last, 1)
			if err != nil {
				return nil, err
			}
			more = len(items) > 0
		}
		label := cmpOr(c.Label, c.Name)
		codes := []string{def}
		if c.IsLocalized() {
			for _, code := range g.Registry().LocaleCodes() {
				if code != def {
					codes = append(codes, code)
				}
			}
		}
		for _, code := range codes {
			if len(lines[code]) == 0 {
				continue
			}
			s := section(label, code)
			s.lines = append(s.lines, lines[code]...)
			s.more = s.more || more
		}
	}
	listed := map[*llmsPart]int{}
	for _, page := range pages {
		s := section(page.section, page.locale)
		if listed[s]++; listed[s] > llmsEntries {
			s.more = true
			continue
		}
		s.lines = append(s.lines, llmsItem(page.title, page.note, page.Loc))
	}
	for _, s := range sections {
		b.WriteString("\n## " + s.heading + "\n\n")
		if s.more {
			b.WriteString("Only some of these pages are listed here; [the sitemap](" + llmsURL(g.sitemapBase()+"/sitemap.xml") + ") lists every one.\n\n")
		}
		for _, line := range s.lines {
			b.WriteString(line + "\n")
		}
	}
	return []byte(b.String()), nil
}

// llmsPart is a section of llms.txt as it is put together.
type llmsPart struct {
	heading string
	lines   []string
	// more says the sitemap lists pages of it that llms.txt does not.
	more bool
}

// llmsFields returns the fields llms.txt reads of c's records besides the
// sitemap's: the title and the description.
func llmsFields(c *schema.Collection) []string {
	var fields []string
	if c.TitleField != "" {
		fields = append(fields, c.TitleField)
	}
	if c.SEO != nil {
		fields = append(fields, schema.SEOTitle, schema.SEODescription)
		if c.SEO.Description != "" {
			fields = append(fields, c.SEO.Description)
		}
	}
	return fields
}

// llmsLine returns a page's list item: a link titled with its title field
// (else its search title, else its URL), then its search description, else
// the start of the field SEO.Description names.
func llmsLine(c *schema.Collection, e sitemapEntry) string {
	r := e.record
	title := ""
	if c.TitleField != "" {
		title = summary(c.Field(c.TitleField), r[c.TitleField])
	}
	var note string
	if c.SEO != nil {
		title = cmpOr(title, seoText(r[schema.SEOTitle]))
		note = seoText(r[schema.SEODescription])
		if note == "" && c.SEO.Description != "" {
			note = summary(c.Field(c.SEO.Description), r[c.SEO.Description])
		}
	}
	return llmsItem(title, note, e.Loc)
}

// llmsItem returns a list item: a link to loc titled title, else loc, then
// note.
func llmsItem(title, note, loc string) string {
	title = llmsText(title, llmsTitleLength)
	if title == "" {
		title = llmsText(loc, 0)
	}
	line := "- [" + llmsEscape(title) + "](" + llmsURL(loc) + ")"
	if note = llmsText(note, llmsNoteLength); note != "" {
		line += ": " + note
	}
	return line
}

// llmsText returns s on one line, its runs of white space made one space,
// cut to n characters when n is above 0.
func llmsText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if n > 0 {
		s = cut(s, n)
	}
	return s
}

// llmsEscape escapes what would end a Markdown link's text early.
var llmsEscape = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace

// llmsURL escapes what would end a Markdown link's destination early.
var llmsURL = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E").Replace

// serveLLMs answers with llms.txt as p reads it: a 404 when the site has
// none, a 304 when its ETag matches, else the document, kept in the cache
// store under its ETag when anyone may cache it.
func (g *Pannier) serveLLMs(r *web.Request, p access.Principal, public bool) *web.Response {
	if !g.llmsServed() {
		return web.Abort(http.StatusNotFound)
	}
	site, err := g.siteSEO(r, g.defaultLocale())
	if err != nil {
		return web.Fail(err)
	}
	collections, err := g.llmsCollections(r, p)
	if err != nil {
		return web.Fail(err)
	}
	pages, err := g.sitePages(r)
	if err != nil {
		return web.Fail(err)
	}
	parts := []string{"llms", string(p.Kind), site.Name, site.Description}
	for _, page := range pages {
		parts = append(parts, page.Loc, page.section, page.title, page.note)
	}
	for _, lc := range collections {
		parts = append(parts, lc.rt.collection.Name, strconv.Itoa(lc.count), lc.lastmod.Format(time.RFC3339Nano))
	}
	etag := g.sitemapTag(parts...)
	if res := g.notModified(r, public, etag); res != nil {
		return res
	}
	key := "pannier:llms:" + strings.Trim(etag, `"`)
	if public {
		if body, found, err := cache.Get[string](r, key); err == nil && found {
			return g.withCacheHeaders(web.Text(body).WithHeader("Content-Type", textType), public, etag)
		}
	}
	body, err := g.llmsTxt(r, p, site, collections, pages)
	if err != nil {
		return web.Fail(err)
	}
	if public && len(body) <= sitemapCacheLimit {
		_ = cache.Put(r, key, string(body), g.sitemapMaxAge())
	}
	return g.withCacheHeaders(web.Text(string(body)).WithHeader("Content-Type", textType), public, etag)
}
