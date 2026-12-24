package pannier

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed" // sitemapCSS
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Sitemaps and robots.txt (ADR 0033, phase 2). /sitemap.xml is always an
// index of files per routed collection; each file lists the published,
// indexable records after an ID, one entry per locale a record has, with
// every alternate and its share image. A site rendered by the application
// gets /sitemap.xml, /sitemaps/{collection}.xml and /robots.txt; a front
// end elsewhere proxies the same documents from /api/v1/seo/, or reads the
// entries as JSON.

const (
	sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	xhtmlNS   = "http://www.w3.org/1999/xhtml"
	imageNS   = "http://www.google.com/schemas/sitemap-image/1.1"

	// sitemapRecords is the most records a file holds, and sitemapEntries
	// about how many entries: a record is one entry per locale, and each
	// entry repeats every alternate, so a file of ten locales holds 2,000
	// records. Both keep a file well under 50,000 URLs and 50 MB.
	sitemapRecords = 10_000
	sitemapEntries = 20_000
	// sitemapChunk is how many records a file reads at a time.
	sitemapChunk = 100
	// sitemapImagesPerURL is the most images an entry lists.
	sitemapImagesPerURL = 1000
	// sitemapCacheLimit is the largest file kept in the cache store; a
	// larger one is streamed every time.
	sitemapCacheLimit = 4 << 20
	// sitemapMaxAge is how long caches may keep the files by default.
	sitemapMaxAge = time.Hour
)

//go:embed assets/sitemap.css
var sitemapCSS string

// sitemapStylePath is where the sitemaps' stylesheet is, beside the files.
const sitemapStylePath = "/sitemaps/style.css"

// sitemapStyle is the processing instruction that makes a sitemap readable to
// a person who opens it. path is the stylesheet as the document at hand links
// to it: relative, so the API's copies work wherever a front end serves them.
// ?v= names this version of it, which browsers may keep for good.
func sitemapStyle(path string) string {
	return `<?xml-stylesheet type="text/css" href="` + path + "?v=" + sitemapCSSVersion + `"?>` + "\n"
}

var sitemapCSSVersion = func() string {
	sum := sha256.Sum256([]byte(sitemapCSS))
	return hex.EncodeToString(sum[:6])
}()

// serveSitemapStyle answers with the sitemaps' stylesheet.
func serveSitemapStyle(*web.Request) *web.Response {
	return web.Text(sitemapCSS).
		WithHeader("Content-Type", "text/css; charset=utf-8").
		WithHeader("Cache-Control", "public, max-age=31536000, immutable")
}

// sitemapEntry is one page in a sitemap: a record in one locale.
type sitemapEntry struct {
	Loc        string          `json:"loc"`
	LastMod    string          `json:"lastmod"`
	Alternates []seo.Alternate `json:"alternates"`
	Images     []string        `json:"images"`

	// locale is the locale the entry is in, and record the record as read
	// there, with the fields sitemapRead asked for (llms.go).
	locale string
	record store.Record
}

// sitemapRead says what sitemapEntries reads of each record besides what
// a sitemap needs: more fields, and whether to read its images.
type sitemapRead struct {
	fields   []string
	noImages bool
}

// sitemapPage is the JSON form of a sitemap file.
type sitemapPage struct {
	Data []sitemapEntry `json:"data"`
	Next *string        `json:"next"`
}

// sitemapSize returns how many records a file of c holds.
func (g *Pannier) sitemapSize(c *schema.Collection) int {
	locales := 1
	if c.IsLocalized() {
		locales = max(1, len(g.Registry().Locales()))
	}
	n := max(1, min(sitemapRecords, sitemapEntries/locales))
	if s := g.cfg.Site.SitemapSize; s > 0 && s < n {
		n = s
	}
	return n
}

// sitemapBase returns the address the sitemap's own links are on: the
// site's, in its default locale.
func (g *Pannier) sitemapBase() string { return g.localeBase(g.defaultLocale()) }

// sitemapRoute returns the route of the collection a sitemap file is
// named after, or nil when it has none.
func (g *Pannier) sitemapRoute(name string) *route {
	if rt := g.routes[name]; rt != nil && !rt.noSitemap {
		return rt
	}
	return nil
}

// sitemapMaxAge returns how long caches may keep sitemaps and robots.txt.
func (g *Pannier) sitemapMaxAge() time.Duration {
	if g.cfg.Site.SitemapMaxAge > 0 {
		return g.cfg.Site.SitemapMaxAge
	}
	return sitemapMaxAge
}

// robotsTxt returns the site's robots.txt.
func (g *Pannier) robotsTxt() string {
	if !g.indexed {
		return "User-agent: *\nDisallow: /\n"
	}
	var b strings.Builder
	b.WriteString("User-agent: *\nDisallow:\n")
	for _, line := range g.cfg.Site.Robots {
		b.WriteString(line + "\n")
	}
	if base := g.sitemapBase(); base != "" {
		b.WriteString("\nSitemap: " + base + "/sitemap.xml\n")
	}
	return b.String()
}

// sitemapIndex returns the sitemap index: the files of every routed
// collection p may read, each with when its records last changed, then those
// of the pages that are not records (Site.Pages), which anyone may read.
func (g *Pannier) sitemapIndex(ctx context.Context, p access.Principal) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(sitemapStyle("sitemaps/style.css"))
	b.WriteString(`<sitemapindex xmlns="` + sitemapNS + `">` + "\n")
	base := g.sitemapBase()
	file := func(name, after string, lastmod time.Time) {
		loc := base + "/sitemaps/" + url.PathEscape(name) + ".xml"
		if after != "" {
			loc += "?after=" + url.QueryEscape(after)
		}
		b.WriteString("<sitemap><loc>")
		escapeXML(&b, loc)
		b.WriteString("</loc>")
		if !lastmod.IsZero() {
			b.WriteString("<lastmod>" + w3cTime(lastmod) + "</lastmod>")
		}
		b.WriteString("</sitemap>\n")
	}
	for _, name := range g.routed() {
		rt := g.sitemapRoute(name)
		if base == "" || rt == nil || !g.store.Can(ctx, p, access.Read, name).Allowed {
			continue
		}
		files, err := g.store.SitemapFiles(ctx, p, name, g.sitemapSize(rt.collection))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			file(name, f.After, f.LastMod)
		}
	}
	pages, err := g.sitePages(ctx)
	if err != nil {
		return nil, err
	}
	for after, more := "", base != "" && len(pages) > 0; more; more = after != "" {
		in, next, err := g.sitePagesFile(pages, after)
		if err != nil {
			return nil, err
		}
		var lastmod time.Time
		for _, p := range in {
			if p.updated.After(lastmod) {
				lastmod = p.updated
			}
		}
		file(sitePagesName, after, lastmod)
		after = next
	}
	b.WriteString("</sitemapindex>\n")
	return b.Bytes(), nil
}

// writeSitemapFile writes the file of c's records after the ID after.
func (g *Pannier) writeSitemapFile(ctx context.Context, w io.Writer, p access.Principal, c *schema.Collection, after string) error {
	out := newSitemapWriter(w)
	if _, err := g.sitemapEntries(ctx, p, c, after, g.sitemapSize(c), sitemapRead{}, out.entry); err != nil {
		return err
	}
	return out.close()
}

// sitemapWriter writes a sitemap file, an entry at a time.
type sitemapWriter struct{ *bufio.Writer }

// newSitemapWriter starts a file on w.
func newSitemapWriter(w io.Writer) sitemapWriter {
	out := sitemapWriter{bufio.NewWriterSize(w, 32<<10)}
	out.put(xml.Header)
	out.put(sitemapStyle("style.css"))
	out.put(`<urlset xmlns="` + sitemapNS + `" xmlns:xhtml="` + xhtmlNS + `" xmlns:image="` + imageNS + `">` + "\n")
	return out
}

// put writes s. A bufio.Writer keeps its first error, so entry and close
// check for all of theirs.
func (w sitemapWriter) put(s string) { _, _ = w.WriteString(s) }

func (w sitemapWriter) entry(e sitemapEntry) error {
	w.put("<url><loc>")
	escapeXML(w, e.Loc)
	w.put("</loc>")
	if e.LastMod != "" {
		w.put("<lastmod>" + e.LastMod + "</lastmod>")
	}
	for _, a := range e.Alternates {
		w.put("\n  <xhtml:link rel=\"alternate\" hreflang=\"")
		escapeXML(w, a.HrefLang)
		w.put("\" href=\"")
		escapeXML(w, a.URL)
		w.put("\"/>")
	}
	for _, img := range e.Images {
		w.put("\n  <image:image><image:loc>")
		escapeXML(w, img)
		w.put("</image:loc></image:image>")
	}
	_, err := w.WriteString("</url>\n")
	return err
}

// close ends the file.
func (w sitemapWriter) close() error {
	w.put("</urlset>\n")
	return w.Flush()
}

// sitemapJSON returns the file of collection's records after the ID after
// as JSON, with where the next file starts.
func (g *Pannier) sitemapJSON(ctx context.Context, p access.Principal, collection, after string) (sitemapPage, error) {
	page := sitemapPage{Data: []sitemapEntry{}}
	if collection == sitePagesName && g.cfg.Site.Pages != nil {
		pages, err := g.sitePages(ctx)
		if err != nil {
			return page, err
		}
		file, next, err := g.sitePagesFile(pages, after)
		for _, p := range file {
			page.Data = append(page.Data, p.sitemapEntry)
		}
		if next != "" {
			page.Next = &next
		}
		return page, err
	}
	rt := g.sitemapRoute(collection)
	if rt == nil {
		return page, store.ErrUnknownCollection
	}
	size := g.sitemapSize(rt.collection)
	last, err := g.sitemapEntries(ctx, p, rt.collection, after, size, sitemapRead{}, func(e sitemapEntry) error {
		page.Data = append(page.Data, e)
		return nil
	})
	if err != nil || last == "" {
		return page, err
	}
	more, err := g.store.SitemapItems(ctx, p, collection, last, 1)
	if err == nil && len(more) > 0 {
		page.Next = &last
	}
	return page, err
}

// sitemapEntries calls yield with the entries of up to size records of c
// after the ID after, read sitemapChunk at a time, and returns the ID of
// the last record it read, or "" when it read none. The records are the
// ones p may list; they are read as the site reads them, with what also
// says.
func (g *Pannier) sitemapEntries(ctx context.Context, p access.Principal, c *schema.Collection, after string, size int, also sitemapRead, yield func(sitemapEntry) error) (string, error) {
	cursor := after
	for read := 0; read < size; {
		want := min(sitemapChunk, size-read)
		items, err := g.store.SitemapItems(ctx, p, c.Name, cursor, want)
		if err != nil {
			return cursor, err
		}
		if len(items) == 0 {
			break
		}
		entries, err := g.sitemapChunk(ctx, c, items, also)
		if err != nil {
			return cursor, err
		}
		for _, e := range entries {
			if err := yield(e); err != nil {
				return cursor, err
			}
		}
		cursor = items[len(items)-1].ID
		read += len(items)
		if len(items) < want {
			break
		}
	}
	if cursor == after {
		return "", nil
	}
	return cursor, nil
}

// sitemapChunk returns the entries of a few records: each record in every
// locale it has, unless it has no URL there, is hidden from search
// engines, or names another page as canonical.
func (g *Pannier) sitemapChunk(ctx context.Context, c *schema.Collection, items []store.SitemapItem, also sitemapRead) ([]sitemapEntry, error) {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	fields := g.sitemapFields(c)
	for _, f := range also.fields {
		if !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	read := func(locale string, ids []string) (map[string]store.Record, error) {
		out := map[string]store.Record{}
		if len(ids) == 0 {
			return out, nil
		}
		page, err := g.store.List(ctx, siteReader, c.Name, store.ListOptions{
			Filters: []store.Filter{{Path: "id", Op: "in", Values: ids}},
			Locale:  locale, Fields: fields, Limit: sitemapChunk,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range page.Items {
			out[r["id"].(string)] = r
		}
		return out, nil
	}

	// Every record in the default locale, which tells the locales each
	// has; then each other locale for the records that have it.
	def := g.defaultLocale()
	byLocale := map[string]map[string]store.Record{}
	base, err := read(def, ids)
	if err != nil {
		return nil, err
	}
	byLocale[def] = base
	codes := []string{def}
	if c.IsLocalized() {
		for _, code := range g.Registry().LocaleCodes() {
			if code == def {
				continue
			}
			var with []string
			for _, id := range ids {
				if r := base[id]; r != nil && slices.Contains(recordLocales(c, r), code) {
					with = append(with, id)
				}
			}
			if byLocale[code], err = read(code, with); err != nil {
				return nil, err
			}
			codes = append(codes, code)
		}
	}

	images := func(string, store.Record) []string { return nil }
	if !also.noImages {
		if images, err = g.sitemapImages(ctx, c, byLocale); err != nil {
			return nil, err
		}
	}
	var out []sitemapEntry
	for _, it := range items {
		r := base[it.ID]
		if r == nil {
			continue // unpublished since
		}
		has := recordLocales(c, r)
		urls := map[string]string{}
		for _, code := range codes {
			if lr := byLocale[code][it.ID]; lr != nil {
				urls[code] = seoText(lr[URLKey])
			}
		}
		alternates := orNone(g.alternates(has, urls))
		for _, code := range codes {
			lr := byLocale[code][it.ID]
			loc := urls[code]
			if lr == nil || loc == "" || (c.IsLocalized() && !slices.Contains(has, code)) {
				continue
			}
			if noindex, _ := lr[schema.SEONoIndex].(bool); noindex {
				continue
			}
			if canonical := seoText(lr[schema.SEOCanonical]); canonical != "" && canonical != loc {
				continue
			}
			out = append(out, sitemapEntry{Loc: loc, LastMod: w3cTime(it.LastMod), Alternates: alternates, Images: orNone(images(code, lr)), locale: code, record: lr})
		}
	}
	return out, nil
}

// sitemapFields returns the fields a sitemap reads of c's records: _url
// (which reads what the route needs), the search engine flags and the
// image fields; nil reads every field.
func (g *Pannier) sitemapFields(c *schema.Collection) []string {
	fields := []string{"id", URLKey}
	if c.SEO != nil {
		fields = append(fields, schema.SEONoIndex, schema.SEOCanonical, schema.SEOImage)
		if f := seoImageField(c); f != "" {
			fields = append(fields, f)
		}
	}
	if g.cfg.Site.SitemapImages {
		for _, f := range c.Fields {
			if (f.Kind == schema.KindMedia || f.Kind == schema.KindRichText || f.IsList()) && !slices.Contains(fields, f.Name) {
				fields = append(fields, f.Name)
			}
		}
	}
	return fields
}

// sitemapImages reads the images every record of a chunk lists, in one
// query each for share images and for the others, and returns the images
// of a record as read in a locale: its share image (seo_image, else the
// field SEO.Image names, or the image of the record its path points to,
// read in one more query), then, with Site.SitemapImages, the images of
// its media and rich text fields.
func (g *Pannier) sitemapImages(ctx context.Context, c *schema.Collection, byLocale map[string]map[string]store.Record) (func(locale string, r store.Record) []string, error) {
	relation, _ := seoImagePath(c)
	var paths map[string]map[string]string
	if relation != "" {
		var targets, codes []string
		for code, records := range byLocale {
			codes = append(codes, code)
			for _, r := range records {
				if id := mediaID(r[relation]); id != "" {
					targets = append(targets, id)
				}
			}
		}
		slices.Sort(targets)
		slices.Sort(codes)
		var err error
		if paths, err = g.pathImages(ctx, c, slices.Compact(targets), codes); err != nil {
			return nil, err
		}
	}
	shareOf := func(locale string, r store.Record) string {
		if c.SEO == nil {
			return ""
		}
		if id := mediaID(r[schema.SEOImage]); id != "" {
			return id
		}
		if relation != "" {
			return paths[locale][mediaID(r[relation])]
		}
		if c.SEO.Image != "" {
			return mediaID(r[c.SEO.Image])
		}
		return ""
	}
	othersOf := func(r store.Record) []string {
		if !g.cfg.Site.SitemapImages {
			return nil
		}
		var ids []string
		add := func(f *schema.Field, v any) {
			switch f.Kind {
			case schema.KindMedia:
				if id := mediaID(v); id != "" {
					ids = append(ids, id)
				}
			case schema.KindRichText:
				if doc, err := richtext.Decode(v); err == nil {
					for _, img := range richtext.Images(doc) {
						if id := img.Media(); id != "" {
							ids = append(ids, id)
						}
					}
				}
			}
		}
		for _, f := range c.Fields {
			if f.IsList() {
				schema.WalkItems(f, r[f.Name], f.Name, func(sf *schema.Field, item map[string]any, _, _ string) {
					add(sf, item[sf.Name])
				})
				continue
			}
			add(f, r[f.Name])
		}
		return ids
	}

	var shareIDs, otherIDs []string
	for code, records := range byLocale {
		for _, r := range records {
			if id := shareOf(code, r); id != "" {
				shareIDs = append(shareIDs, id)
			}
			otherIDs = append(otherIDs, othersOf(r)...)
		}
	}
	slices.Sort(shareIDs)
	// Only their addresses are listed, which no locale changes.
	shares, err := g.shareImages(ctx, slices.Compact(shareIDs), "")
	if err != nil {
		return nil, err
	}
	others := map[string]string{}
	if len(otherIDs) > 0 {
		slices.Sort(otherIDs)
		items, err := g.store.GetMediaItems(ctx, siteReader, slices.Compact(otherIDs))
		if err != nil && !errors.Is(err, store.ErrNoMedia) {
			return nil, err
		}
		for id, item := range items {
			if u := seoText(item["url"]); u != "" && strings.HasPrefix(seoText(item["mime_type"]), "image/") {
				others[id] = u
			}
		}
	}
	return func(locale string, r store.Record) []string {
		var out []string
		share := shareOf(locale, r)
		if img := shares[share]; img != nil {
			out = append(out, img.URL)
		}
		for _, id := range othersOf(r) {
			// The share image is listed once, as its share variant.
			if u := others[id]; u != "" && id != share && !slices.Contains(out, u) && len(out) < sitemapImagesPerURL {
				out = append(out, u)
			}
		}
		return out
	}, nil
}

// escapeXML writes s escaped as XML text or an attribute value. Characters
// XML does not allow become U+FFFD.
func escapeXML(w io.Writer, s string) {
	_ = xml.EscapeText(w, []byte(s))
}

// w3cTime formats a time as sitemaps write it, or "" for none.
func w3cTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// sitemapTag returns an ETag made of parts and the site's configuration,
// which changes every URL when it changes.
func (g *Pannier) sitemapTag(parts ...string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%v\x00%d\x00%v\x00%s\x00%s\x00", sitemapCSSVersion, g.siteURL, g.indexed, g.cfg.Site.SitemapSize, g.cfg.Site.SitemapImages, g.cfg.Site.XDefault, strings.Join(g.Registry().LocaleCodes(), ","))
	if g.cfg.Site.TrailingSlash {
		// Every URL ends with a slash. Written only when on, so the tags
		// of a site without it stay as they were.
		h.Write([]byte("trailing-slash\x00"))
	}
	for _, code := range g.Registry().LocaleCodes() {
		_, _ = fmt.Fprintf(h, "%s=%s\x00", code, g.localeBase(code))
	}
	for _, name := range g.routed() {
		rt := g.routes[name]
		_, _ = fmt.Fprintf(h, "%s:%q:%v:%v\x00", name, rt.parts, rt.fn != nil, rt.noSitemap)
	}
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// The HTTP side. The monolith's routes read as the site does and may be
// cached by anyone; the API's read as the caller and are public only for
// guests, since a token may see collections a guest does not.

const (
	xmlType  = "application/xml; charset=utf-8"
	textType = "text/plain; charset=utf-8"
)

// serveDocument answers with a small document built in memory, with an
// ETag of its content.
func (g *Pannier) serveDocument(r *web.Request, public bool, contentType string, body []byte) *web.Response {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	if res := g.notModified(r, public, etag); res != nil {
		return res
	}
	res := web.Text(string(body)).WithHeader("Content-Type", contentType)
	return g.withCacheHeaders(res, public, etag)
}

// serveSitemapFile answers with the file of a collection's records after
// ?after=: a 304 when its ETag matches, the copy kept in the cache store
// under its ETag, or the file streamed and kept.
func (g *Pannier) serveSitemapFile(r *web.Request, p access.Principal, public bool, name string) *web.Response {
	if name == sitePagesName {
		return g.serveSitePages(r, public)
	}
	rt := g.sitemapRoute(name)
	if rt == nil {
		return web.Abort(http.StatusNotFound)
	}
	after := r.URL.Query().Get("after")
	count, lastmod, err := g.store.SitemapRange(r, p, name, after, g.sitemapSize(rt.collection))
	if err != nil {
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			return web.Abort(http.StatusNotFound)
		}
		return web.Fail(err)
	}
	etag := g.sitemapTag("file", name, after, strconv.Itoa(count), lastmod.Format(time.RFC3339Nano))
	if res := g.notModified(r, public, etag); res != nil {
		return res
	}
	key := "pannier:sitemap:" + strings.Trim(etag, `"`)
	if body, found, err := cache.Get[string](r, key); err == nil && found {
		return g.withCacheHeaders(web.Text(body).WithHeader("Content-Type", xmlType), public, etag)
	}
	res := web.Stream(func(w io.Writer) error {
		kept := &cappedBuffer{limit: sitemapCacheLimit}
		if err := g.writeSitemapFile(r, io.MultiWriter(w, kept), p, rt.collection, after); err != nil {
			return err
		}
		if !kept.over {
			_ = cache.Put(r, key, kept.String(), g.sitemapMaxAge())
		}
		return nil
	}).WithHeader("Content-Type", xmlType)
	return g.withCacheHeaders(res, public, etag)
}

// notModified returns a 304 when the request's If-None-Match holds etag.
func (g *Pannier) notModified(r *web.Request, public bool, etag string) *web.Response {
	if !etagMatches(r.Header.Get("If-None-Match"), etag) {
		return nil
	}
	return g.withCacheHeaders(web.NoContent().WithStatus(http.StatusNotModified), public, etag)
}

// withCacheHeaders adds the ETag, and Cache-Control for a document anyone
// may cache.
func (g *Pannier) withCacheHeaders(res *web.Response, public bool, etag string) *web.Response {
	res.Header.Set("ETag", etag)
	if public {
		res.Header.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(g.sitemapMaxAge().Seconds())))
	}
	return res
}

// etagMatches reports whether an If-None-Match header names etag, weakly.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for tag := range strings.SplitSeq(header, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == "*" || tag == etag {
			return true
		}
	}
	return false
}

// cappedBuffer keeps what is written to it up to a limit, and notes when
// more came. It never fails a write.
type cappedBuffer struct {
	bytes.Buffer
	limit int
	over  bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.over || b.Len()+len(p) > b.limit {
		b.over = true
		b.Reset()
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// seoFiles serves the API's copies of the sitemaps, robots.txt and
// llms.txt (api.SEOFiles), read as the caller.
type seoFiles struct{ g *Pannier }

func (s seoFiles) Robots(r *web.Request) *web.Response {
	return s.g.serveDocument(r, true, textType, []byte(s.g.robotsTxt()))
}

func (s seoFiles) SitemapIndex(r *web.Request, p access.Principal) *web.Response {
	body, err := s.g.sitemapIndex(r, p)
	if err != nil {
		return api.Fail(err)
	}
	return s.g.serveDocument(r, p.Kind == access.Guest, xmlType, body)
}

func (s seoFiles) SitemapStyle(r *web.Request) *web.Response { return serveSitemapStyle(r) }

func (s seoFiles) Sitemaps() []string { return s.g.sitemapFileNames() }

func (s seoFiles) LLMs(r *web.Request, p access.Principal) *web.Response {
	return s.g.serveLLMs(r, p, p.Kind == access.Guest)
}

func (s seoFiles) SitemapFile(r *web.Request, p access.Principal, collection string) *web.Response {
	return s.g.serveSitemapFile(r, p, p.Kind == access.Guest, collection)
}

func (s seoFiles) Sitemap(r *web.Request, p access.Principal, collection, after string) *web.Response {
	page, err := s.g.sitemapJSON(r, p, collection, after)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(page)
}

// siteFiles registers the monolith's /robots.txt, /sitemap.xml,
// /sitemaps/{collection}.xml and /llms.txt when the site has an address,
// each unless the application has a web route or a public file there, which
// wins. They are bare routes, so they come after the application's web routes
// and skip the web group's session and CSRF middleware. Laravel Go registers
// the application's own bare routes after a package's, so one of those at the
// same path is a conflict it refuses at startup (docs/seo.md).
func (g *Pannier) siteFiles(route *routing.Router, cfg *config.Config) {
	g.served = map[string]bool{}
	if g.siteURL == "" || !g.hasSite() {
		return
	}
	routes := route.Routes()
	owned := func(path string) bool {
		for _, rt := range routes {
			gets := len(rt.Methods) == 0 || slices.Contains(rt.Methods, http.MethodGet)
			if gets && rt.Domain == "" && (rt.URI == path || strings.HasPrefix(rt.URI, path+"/")) {
				return true
			}
		}
		if public := cfg.App.PublicPath(); public != "" {
			if _, err := os.Stat(filepath.Join(public, filepath.FromSlash(path))); err == nil {
				return true
			}
		}
		return false
	}
	if !owned("/robots.txt") {
		route.Get("/robots.txt", func(r *web.Request) *web.Response {
			return g.serveDocument(r, true, textType, []byte(g.robotsTxt()))
		}).Name("pannier.robots")
		g.served["/robots.txt"] = true
	}
	if !owned("/sitemap.xml") {
		route.Get("/sitemap.xml", func(r *web.Request) *web.Response {
			body, err := g.sitemapIndex(r, siteReader)
			if err != nil {
				return web.Fail(err)
			}
			return g.serveDocument(r, true, xmlType, body)
		}).Name("pannier.sitemap")
		g.served["/sitemap.xml"] = true
	}
	// One fixed path per file. A pattern of the application's under
	// /sitemaps, such as /sitemaps/{name}, takes them all over; a file of its
	// own beside them, such as /sitemaps/guides.xml, only that path.
	patterned := slices.ContainsFunc(routes, func(rt web.Route) bool {
		gets := len(rt.Methods) == 0 || slices.Contains(rt.Methods, http.MethodGet)
		return gets && rt.Domain == "" && strings.HasPrefix(rt.URI, "/sitemaps/") && strings.Contains(rt.URI, "{")
	})
	if !patterned {
		for _, name := range g.sitemapFileNames() {
			if owned("/sitemaps/" + name + ".xml") {
				continue
			}
			route.Get("/sitemaps/"+name+".xml", func(r *web.Request) *web.Response {
				return g.serveSitemapFile(r, siteReader, true, name)
			}).Name("pannier.sitemaps." + name)
		}
		if !owned(sitemapStylePath) {
			route.Get(sitemapStylePath, serveSitemapStyle).Name("pannier.sitemaps.style")
		}
		g.served["/sitemaps"] = true
	}
	// Registered even when the site has none, so it answers 404 rather
	// than reaching the application's pages.
	if !owned("/llms.txt") {
		route.Get("/llms.txt", func(r *web.Request) *web.Response {
			return g.serveLLMs(r, siteReader, true)
		}).Name("pannier.llms")
		g.served["/llms.txt"] = true
	}
}

// sitemapNames lists the collections with sitemap files, by name.
func (g *Pannier) sitemapNames() []string {
	var names []string
	for _, name := range g.routed() {
		if g.sitemapRoute(name) != nil {
			names = append(names, name)
		}
	}
	return names
}

// sitemapFileNames is sitemapNames and, when the site lists pages that are not
// records, the name of theirs.
func (g *Pannier) sitemapFileNames() []string {
	names := g.sitemapNames()
	if g.cfg.Site.Pages != nil {
		names = append(names, sitePagesName)
	}
	return names
}
