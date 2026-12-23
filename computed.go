package pannier

import (
	"context"
	"slices"

	"github.com/panniercms/pannier/access"
	internalmenus "github.com/panniercms/pannier/internal/menus"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// computed gives records their computed system keys, _url and _seo
// (ADR 0033), as the store reads them (store.Computer).
type computed struct{ g *Pannier }

// Keys returns _url for a routed collection, _seo for one with SEO and
// _menu for the menus; a list gets _seo and _menu only when its fields name
// them.
func (k computed) Keys(c *schema.Collection, single bool) (all, byDefault []string) {
	if c.Name == k.g.menusName && k.g.menusName != "" {
		all = append(all, menus.Key)
		if single {
			byDefault = append(byDefault, menus.Key)
		}
	}
	if k.g.routes[c.Name] != nil {
		all, byDefault = append(all, URLKey), append(byDefault, URLKey)
	}
	if c.SEO != nil {
		all = append(all, SEOKey)
		if single {
			byDefault = append(byDefault, SEOKey)
		}
	}
	if c.Tree {
		all, byDefault = append(all, BreadcrumbsKey), append(byDefault, BreadcrumbsKey)
	}
	return all, byDefault
}

// Needs returns the fields the route reads, and for _seo the fields its
// fallbacks read too.
func (k computed) Needs(c *schema.Collection, key string) ([]string, bool) {
	if key == menus.Key {
		// The items, whose links the store resolves for the reader first.
		return []string{internalmenus.FieldItems}, false
	}
	var fields []string
	if rt := k.g.routes[c.Name]; rt != nil {
		needs, all := rt.needs()
		if all || (key == SEOKey && rt.generates()) {
			// A function, or generators, may read any field.
			return nil, true
		}
		fields = needs
	}
	if key == BreadcrumbsKey && c.TitleField != "" {
		fields = append(fields, c.TitleField)
	}
	if key == SEOKey && c.SEO != nil {
		fields = append(fields, schema.SEOTitle, schema.SEODescription, schema.SEOImage, schema.SEOCanonical, schema.SEONoIndex, schema.SEONoFollow)
		if c.SEO.Social {
			fields = append(fields, schema.SEOSocialTitle, schema.SEOSocialDescription)
		}
		if c.SEO.Type != "" {
			// The structured data's dates.
			fields = append(fields, schema.UpdatedAtKey)
		}
		for _, name := range []string{c.TitleField, c.SEO.Description, seoImageField(c), c.SEO.Published, c.SEO.Author} {
			if name != "" {
				fields = append(fields, name)
			}
		}
	}
	return fields, false
}

// SiteURL makes a link to a path absolute (store.SiteLinker, ADR 0040).
func (k computed) SiteURL() string { return k.g.siteURL }

func (k computed) Compute(ctx context.Context, in store.ComputeInput, records []store.Record) error {
	if slices.Contains(in.Keys, menus.Key) {
		computeMenus(records, k.g.isTree)
	}
	return k.g.computeKeys(ctx, in.Principal, in.Collection, in.Locale, in.Draft, in.Keys, records)
}

// computeKeys sets keys (_url, _seo) on records of c read in locale for
// reader, who the read is for: _seo names only the authors it may read.
func (g *Pannier) computeKeys(ctx context.Context, reader access.Principal, c *schema.Collection, locale string, draft bool, keys []string, records []store.Record) error {
	wantURL, wantSEO := slices.Contains(keys, URLKey), slices.Contains(keys, SEOKey) && c.SEO != nil
	inputs := make([]seoInput, len(records))
	for i, r := range records {
		u, err := g.recordURL(ctx, c.Name, locale, r)
		if err != nil {
			return err
		}
		inputs[i] = seoInput{c: c, reader: reader, locale: locale, record: r, url: u, urls: map[string]string{}}
		if !c.IsLocalized() {
			inputs[i].urls[g.Registry().DefaultLocale()] = u
		}
	}
	if wantSEO && c.IsLocalized() {
		if err := g.localeURLs(ctx, c, locale, draft, inputs); err != nil {
			return err
		}
	}
	if wantURL {
		for i, r := range records {
			if inputs[i].url == "" {
				r[URLKey] = nil
			} else {
				r[URLKey] = inputs[i].url
			}
		}
	}
	if slices.Contains(keys, BreadcrumbsKey) && c.Tree {
		if err := g.breadcrumbs(ctx, c, locale, draft, inputs); err != nil {
			return err
		}
	}
	if wantSEO {
		seos, err := g.resolveSEO(ctx, inputs)
		if err != nil {
			return err
		}
		for i, r := range records {
			r[SEOKey] = seos[i]
		}
	}
	return nil
}

// localeURLs fills in each record's URL in every locale it has, for its
// alternates and canonical URL. It reads the records once per other locale,
// with only the fields the route needs.
func (g *Pannier) localeURLs(ctx context.Context, c *schema.Collection, locale string, draft bool, inputs []seoInput) error {
	rt := g.routes[c.Name]
	if rt == nil {
		return nil
	}
	byLocale := map[string][]string{}
	var codes []string
	for _, in := range inputs {
		for _, code := range recordLocales(c, in.record) {
			if code == locale {
				in.urls[code] = in.url
				continue
			}
			id, _ := in.record["id"].(string)
			if id == "" {
				continue
			}
			if !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
			byLocale[code] = append(byLocale[code], id)
		}
	}
	fields, all := rt.needs()
	if all {
		fields = nil
		for _, f := range c.Fields {
			fields = append(fields, f.Name)
		}
	}
	if len(fields) == 0 {
		fields = []string{"id"}
	}
	for _, code := range codes {
		urls := map[string]string{}
		for ids := range slices.Chunk(byLocale[code], 100) {
			page, err := g.store.List(ctx, siteReader, c.Name, store.ListOptions{
				Filters: []store.Filter{{Path: "id", Op: "in", Values: ids}},
				Locale:  code, Fields: fields, Draft: draft, Limit: 100,
			})
			if err != nil {
				return err
			}
			for _, r := range page.Items {
				u, err := g.recordURL(ctx, c.Name, code, r)
				if err != nil {
					return err
				}
				urls[r["id"].(string)] = u
			}
		}
		for _, in := range inputs {
			if id, _ := in.record["id"].(string); urls[id] != "" {
				in.urls[code] = urls[id]
			}
		}
	}
	return nil
}

// previewKeys returns _url and _seo for values an editor has not saved:
// record holds the saved working copy, if any, with the unsaved values on
// top. The admin's search-result preview shows them, so it shows what the
// site will get, with the authors p may read.
func (g *Pannier) previewKeys(ctx context.Context, p access.Principal, c *schema.Collection, locale string, record store.Record) (any, *seo.Meta, error) {
	if record == nil {
		record = store.Record{}
	}
	if c.IsLocalized() {
		has := recordLocales(c, record)
		if l := cmpOr(locale, g.Registry().DefaultLocale()); !slices.Contains(has, l) {
			// The editor writes this locale, so the preview has it.
			record[store.LocalesKey] = append(slices.Clone(has), l)
		}
	}
	if c.Tree {
		// Where the page will be once published: under its parent's
		// published path, with the slug as typed.
		path, err := g.pathFor(ctx, c, locale, !c.Drafts, record)
		if err != nil {
			return nil, nil, err
		}
		record[PathKey] = path
	}
	if err := g.computeKeys(ctx, p, c, locale, c.Drafts, []string{URLKey, SEOKey}, []store.Record{record}); err != nil {
		return nil, nil, err
	}
	meta, _ := record[SEOKey].(*seo.Meta)
	return record[URLKey], meta, nil
}
