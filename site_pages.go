package pannier

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/seo"
)

// Pages that are not records (ADR 0058, section 2): what Site.Pages lists,
// in the sitemap, in a file of their own, and in llms.txt.

// sitePagesName is their file in /sitemaps, and their name to the API. No
// collection's name has a hyphen.
const sitePagesName = "site-pages"

// llmsSection is the heading in llms.txt of a page that names none.
const llmsSection = "Pages"

// hasSite reports whether the application renders a site: it has routed
// collections, or pages of its own to list.
func (g *Pannier) hasSite() bool { return len(g.routes) > 0 || g.cfg.Site.Pages != nil }

// sitePage is a page of Site.Pages in one locale.
type sitePage struct {
	sitemapEntry
	section, title, note string
	updated              time.Time
}

// sitePages returns the pages Site.Pages lists that search engines may
// index, one per locale each is listed in, without repeats.
func (g *Pannier) sitePages(ctx context.Context) ([]sitePage, error) {
	if g.cfg.Site.Pages == nil {
		return nil, nil
	}
	listed, err := g.cfg.Site.Pages(ctx)
	if err != nil {
		return nil, fmt.Errorf("pannier: Site.Pages: %w", err)
	}
	var out []sitePage
	var images []string
	seen := map[string]bool{}
	for _, p := range listed {
		if err := g.checkSitePage(p); err != nil {
			return nil, err
		}
		if p.NoIndex {
			continue
		}
		urls := map[string]string{}
		for _, code := range p.Locales {
			urls[code] = g.absolute(code, p.Path)
		}
		alternates := orNone(g.alternates(p.Locales, urls))
		// A page with a Locale is that one version of it; one without is
		// every version there is.
		in := []string{p.Locale}
		if p.Locale == "" {
			in = p.Locales
			if len(in) == 0 {
				in = []string{g.defaultLocale()}
			}
		}
		for _, code := range in {
			loc := g.absolute(code, p.Path)
			if loc == "" || seen[loc] {
				continue
			}
			seen[loc] = true
			e := sitemapEntry{Loc: loc, LastMod: w3cTime(p.Updated), Alternates: alternates, Images: []string{}, locale: code}
			if p.Image != "" {
				e.Images = []string{p.Image}
				images = append(images, p.Image)
			}
			out = append(out, sitePage{sitemapEntry: e, section: cmpOr(p.Section, llmsSection), title: p.Title, note: p.Description, updated: p.Updated})
		}
	}
	slices.Sort(images)
	shares, err := g.shareImages(ctx, slices.Compact(images), "")
	if err != nil {
		return nil, err
	}
	for i := range out {
		if len(out[i].Images) == 0 {
			continue
		}
		if img := shares[out[i].Images[0]]; img != nil {
			out[i].Images = []string{img.URL}
		} else {
			out[i].Images = []string{}
		}
	}
	return out, nil
}

// checkSitePage says what is wrong with a page Site.Pages lists.
func (g *Pannier) checkSitePage(p seo.Page) error {
	if !strings.HasPrefix(p.Path, "/") || strings.HasPrefix(p.Path, "//") {
		return fmt.Errorf("pannier: Site.Pages lists the path %q; give a path on the site, such as /articles", p.Path)
	}
	for _, code := range append([]string{p.Locale}, p.Locales...) {
		if _, ok := g.Registry().Locale(code); code != "" && !ok {
			return fmt.Errorf("pannier: Site.Pages lists %s in %q, which is not a locale of the site", p.Path, code)
		}
	}
	return nil
}

// sitePagesSize is how many entries a file of theirs holds.
func (g *Pannier) sitePagesSize() int {
	if s := g.cfg.Site.SitemapSize; s > 0 && s < sitemapEntries {
		return s
	}
	return sitemapEntries
}

// sitePagesFile returns the entries of the file that starts after the first
// after of pages ("" for the first file), and where the next one starts, ""
// after the last.
func (g *Pannier) sitePagesFile(pages []sitePage, after string) ([]sitePage, string, error) {
	size, from := g.sitePagesSize(), 0
	if after != "" {
		n, err := strconv.Atoi(after)
		if err != nil || n <= 0 || n >= len(pages) || n%size != 0 {
			return nil, "", store.ErrNotFound
		}
		from = n
	}
	if to := from + size; to < len(pages) {
		return pages[from:to], strconv.Itoa(to), nil
	}
	return pages[from:], "", nil
}

// serveSitePages answers with a file of them, built on each request: where a
// page comes from, and so when it changed, is the application's to know.
func (g *Pannier) serveSitePages(r *web.Request, public bool) *web.Response {
	pages, err := g.sitePages(r)
	if err != nil {
		return web.Fail(err)
	}
	file, _, err := g.sitePagesFile(pages, r.URL.Query().Get("after"))
	if errors.Is(err, store.ErrNotFound) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	var b strings.Builder
	w := newSitemapWriter(&b)
	for _, p := range file {
		if err := w.entry(p.sitemapEntry); err != nil {
			return web.Fail(err)
		}
	}
	if err := w.close(); err != nil {
		return web.Fail(err)
	}
	return g.serveDocument(r, public, xmlType, []byte(b.String()))
}
