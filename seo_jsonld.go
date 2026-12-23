package pannier

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Structured data (ADR 0033, section 9, phase 5). A record of a collection
// whose SEO names a Type is described as that type in _seo.jsonld: its
// headline, description, share image, dates and authors. The site's home
// page is described as a WebSite and the Organization behind it, from the
// site settings. {{seo}} prints it in a <script type="application/ld+json">.

// jsonldInput is what describing one record needs besides its _seo.
type jsonldInput struct {
	seoInput
	headline string
}

// siteNodes returns the WebSite and Organization nodes of the site in
// locale, or nothing when the site has no name or no address.
func (g *Pannier) siteNodes(ctx context.Context, site siteDefaults) ([]any, error) {
	if site.Name == "" || site.URL == "" {
		return nil, nil
	}
	org, err := g.organization(ctx, site)
	if err != nil || org == nil {
		return nil, err
	}
	web := seo.WebSite{
		ID: site.URL + "#website", Name: site.Name, URL: site.URL, Description: site.Description,
		InLanguage: site.Locale, Publisher: org.ID,
	}
	return []any{web, *org}, nil
}

// organization returns the Organization behind the site, with its logo at
// its own size, or nil without a site name.
func (g *Pannier) organization(ctx context.Context, site siteDefaults) (*seo.Organization, error) {
	if site.Name == "" {
		return nil, nil
	}
	home := g.absolute(g.defaultLocale(), "/")
	if home == "" {
		home = site.URL
	}
	org := &seo.Organization{Name: site.Name, URL: home, SameAs: site.SameAs}
	if home != "" {
		org.ID = home + "#organization"
	}
	if site.logo != "" {
		items, err := g.store.GetMediaItems(ctx, siteReader, []string{site.logo})
		if err != nil && !errors.Is(err, store.ErrNoMedia) {
			return nil, err
		}
		if item := items[site.logo]; item != nil {
			// A logo keeps its shape: the image itself, not the share crop.
			org.Logo = g.absoluteMedia(seoText(item["url"]))
		}
	}
	return org, nil
}

// structuredData sets _seo.jsonld on records of one collection read in one
// locale: the type SEO.Type names, and the WebSite and Organization on the
// site's home page. Authors are read in one query.
func (g *Pannier) structuredData(ctx context.Context, in []jsonldInput, out []*seo.Meta, site siteDefaults) error {
	if len(in) == 0 {
		return nil
	}
	c := in[0].c
	home := slices.ContainsFunc(in, func(s jsonldInput) bool { return s.url != "" && s.url == site.URL })
	if c.SEO.Type == "" && !home {
		return nil
	}
	var org *seo.Organization
	var err error
	if site.Name != "" {
		if org, err = g.organization(ctx, site); err != nil {
			return err
		}
	}
	authors, err := g.authorsOf(ctx, c, in[0].locale, in)
	if err != nil {
		return err
	}
	for i, s := range in {
		var nodes []any
		if c.SEO.Type != "" {
			nodes = append(nodes, g.article(s, out[i], authors, org))
		}
		if s.url != "" && s.url == site.URL {
			siteNodes, err := g.siteNodes(ctx, site)
			if err != nil {
				return err
			}
			nodes = append(nodes, siteNodes...)
		}
		if out[i].JSONLD, err = seo.Document(nodes...); err != nil {
			return err
		}
	}
	return nil
}

// article describes one record as the type its collection's SEO names.
func (g *Pannier) article(s jsonldInput, meta *seo.Meta, authors map[string]seo.Person, org *seo.Organization) seo.Article {
	c, r := s.c, s.record
	a := seo.Article{
		Type: c.SEO.Type, Headline: s.headline, Description: meta.Description, URL: meta.Canonical,
		DateModified: cmpTime(asTime(r[store.PublishedAtKey]), asTime(r[schema.UpdatedAtKey])),
		Publisher:    org, InLanguage: contentLocale(g, c, r, s.locale),
	}
	if a.URL == "" {
		a.URL = s.url
	}
	if meta.Image != nil {
		if u := g.absoluteMedia(meta.Image.URL); u != "" {
			a.Images = []string{u}
		}
	}
	if c.SEO.Published != "" {
		a.DatePublished = asTime(r[c.SEO.Published])
	}
	if a.DatePublished.IsZero() {
		a.DatePublished = asTime(r[store.FirstPublishedAtKey])
	}
	if c.SEO.Author != "" {
		for _, id := range relationIDs(r[c.SEO.Author]) {
			if p, ok := authors[id]; ok {
				a.Authors = append(a.Authors, p)
			}
		}
	}
	return a
}

// authorsOf reads the records SEO.Author points to, in locale, and
// describes each as a Person: its title and its address. They are read as
// the record's reader, with its field rules: an author it may not read,
// or whose title it may not see, is left out.
func (g *Pannier) authorsOf(ctx context.Context, c *schema.Collection, locale string, in []jsonldInput) (map[string]seo.Person, error) {
	out := map[string]seo.Person{}
	if c.SEO.Type == "" || c.SEO.Author == "" {
		return out, nil
	}
	target := g.Registry().Collection(c.Field(c.SEO.Author).Target)
	if target == nil {
		return out, nil
	}
	var ids []string
	for _, s := range in {
		for _, id := range relationIDs(s.record[c.SEO.Author]) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	var fields []string
	all := false
	if rt := g.routes[target.Name]; rt != nil {
		fields, all = rt.needs()
	}
	if target.TitleField != "" {
		fields = append(fields, target.TitleField)
	}
	if all {
		fields = nil
	} else {
		fields = append(fields, "id")
	}
	for chunk := range slices.Chunk(ids, 100) {
		list := func(fields []string) (store.Page, error) {
			return g.store.List(ctx, in[0].reader, target.Name, store.ListOptions{
				Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}},
				Locale:  locale, Fields: fields, Limit: 100,
			})
		}
		page, err := list(fields)
		var invalid *store.InvalidError
		if errors.As(err, &invalid) && target.TitleField != "" {
			// A field the address needs is hidden from the reader: the
			// names without it.
			page, err = list([]string{"id", target.TitleField})
		}
		var denied *store.DeniedError
		if errors.As(err, &denied) || errors.As(err, &invalid) {
			return out, nil // the reader may not read the authors
		}
		if err != nil {
			return nil, err
		}
		for _, r := range page.Items {
			id, _ := r["id"].(string)
			u, err := g.recordURL(ctx, target.Name, locale, r)
			if err != nil {
				return nil, err
			}
			p := seo.Person{Name: seoText(r[target.TitleField]), URL: u}
			if p.Name != "" {
				out[id] = p
			}
		}
	}
	return out, nil
}

// contentLocale returns the locale a record's values were read in: locale,
// or for a record that does not have it, the locale it falls back to.
func contentLocale(g *Pannier, c *schema.Collection, r store.Record, locale string) string {
	has := recordLocales(c, r)
	if len(has) == 0 || slices.Contains(has, locale) {
		return locale
	}
	for _, code := range g.Registry().Chain(locale, true) {
		if slices.Contains(has, code) {
			return code
		}
	}
	return locale
}

// relationIDs returns the IDs a relation or relations field holds, however
// the read gave them: an ID, a list of IDs, or expanded records.
func relationIDs(v any) []string {
	switch v := v.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case map[string]any:
		if id := mediaID(v); id != "" {
			return []string{id}
		}
	case []string:
		return v
	case []map[string]any:
		var out []string
		for _, m := range v {
			if id := mediaID(m); id != "" {
				out = append(out, id)
			}
		}
		return out
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, relationIDs(item)...)
		}
		return out
	}
	return nil
}

// asTime reads a date or time as a record holds it: a time, or text in RFC
// 3339 or as a date.
func asTime(v any) time.Time {
	switch v := v.(type) {
	case time.Time:
		return v
	case *time.Time:
		if v != nil {
			return *v
		}
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", time.DateOnly} {
			if t, err := time.Parse(layout, strings.TrimSpace(v)); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// absoluteMedia makes a media URL that is a path absolute on the site's
// host, since structured data takes absolute URLs; it gives "" for one
// that cannot be.
func (g *Pannier) absoluteMedia(u string) string {
	if p, err := url.Parse(u); u == "" || (err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "") {
		return u
	}
	if !strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//") {
		return ""
	}
	site, err := url.Parse(g.siteURL)
	if err != nil || site.Host == "" {
		return ""
	}
	return site.Scheme + "://" + site.Host + u
}

func cmpTime(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t
}

// jsonldFunc is the jsonld view function: {{jsonld .Person}} renders any
// of package seo's types, or several, in a <script type="application/ld+json">.
func jsonldFunc(things ...any) (template.HTML, error) {
	doc, err := seo.Document(things...)
	if err != nil {
		return "", err
	}
	return seo.Script(doc), nil
}

// pageNodes returns the structured data of a page that is not a record:
// the WebSite and Organization on the home page, then the page's own.
func (g *Pannier) pageNodes(ctx context.Context, site siteDefaults, canonical string, own []any) (json.RawMessage, error) {
	var nodes []any
	if canonical != "" && canonical == site.URL {
		siteNodes, err := g.siteNodes(ctx, site)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, siteNodes...)
	}
	return seo.Document(append(nodes, own...)...)
}
