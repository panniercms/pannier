package pannier

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/validation"
	"golang.org/x/text/language"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Search engine metadata (ADR 0033). Pannier stores what editors write in
// the seo_* fields and works out the rest when a record is read, into _seo,
// so an empty search title always follows the title. The types it fills,
// seo.Meta and seo.SiteMeta, are in package seo (ADR 0054, step 4).

// orNone gives an empty list for nil, which JSON writes as [].
func orNone[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// The robots values.
const (
	robotsDefault = "index, follow"
	// robotsNone is every page's robots when the site is not indexed
	// (Site.Index).
	robotsNone = "noindex, nofollow"
)

// descriptionLength is the longest description a fallback gives, in
// characters, the "…" included.
const descriptionLength = 155

// siteDefaults is the site's metadata as seo.SiteMeta gives it, with the
// media IDs of its share image and logo, which SiteSEO and the JSON-LD
// resolve.
type siteDefaults struct {
	seo.SiteMeta
	// image is the default share image's media ID, resolved into Image,
	// and logo the logo's.
	image, logo string
}

// siteReader is the principal Pannier reads site settings, media and other
// locales with while resolving metadata: the site's own reader.
var siteReader = access.SystemPrincipal(siteActor)

// siteSEO reads the site's defaults in locale from the published record of
// the collection with schema.SiteSEO. The share image stays a media ID
// (image) until resolved.
func (g *Pannier) siteSEO(ctx context.Context, locale string) (siteDefaults, error) {
	out := siteDefaults{SiteMeta: seo.SiteMeta{Locale: locale, TitleTemplate: schema.DefaultTitleTemplate, URL: g.absolute(locale, "/")}}
	for _, code := range g.Registry().LocaleCodes() {
		if home := g.absolute(code, "/"); home != "" {
			out.Locales = append(out.Locales, seo.Alternate{HrefLang: code, URL: home})
		}
	}
	c := g.Registry().SiteSEO()
	if c == nil {
		return out, nil
	}
	page, err := g.store.List(ctx, siteReader, c.Name, store.ListOptions{Limit: 1, Locale: locale})
	if err != nil {
		return out, err
	}
	if len(page.Items) == 0 {
		return out, nil
	}
	r := page.Items[0]
	s := c.SiteSEO
	out.Name = seoText(r[s.Name])
	if t := seoText(r[schema.SEOTitleTemplate]); t != "" {
		out.TitleTemplate = t
	}
	out.Description = seoText(r[schema.SEODescription])
	out.image = mediaID(r[schema.SEOImage])
	out.SocialHandle = seoText(r[schema.SEOSocialHandle])
	for _, name := range s.SameAs {
		if u := seoText(r[name]); u != "" {
			out.SameAs = append(out.SameAs, u)
		}
	}
	items, _ := r[schema.SEOVerification].([]map[string]any)
	for _, item := range items {
		if name, content := seoText(item["name"]), seoText(item["content"]); name != "" && content != "" {
			out.Verification = append(out.Verification, seo.MetaTag{Name: name, Content: content})
		}
	}
	if s.Logo != "" {
		if id := mediaID(r[s.Logo]); id != "" {
			out.logo = id
			images, err := g.shareImages(ctx, []string{id}, locale)
			if err != nil {
				return out, err
			}
			out.Logo = images[id]
		}
	}
	return out, nil
}

// SiteSEO returns the site's own metadata in locale (empty for the
// default), resolved: what GET /api/v1/seo/site returns.
func (g *Pannier) SiteSEO(ctx context.Context, locale string) (seo.SiteMeta, error) {
	if locale == "" {
		locale = g.defaultLocale()
	} else if _, ok := g.Registry().Locale(locale); !ok && len(g.Registry().Locales()) > 0 {
		var errs validation.Errors
		errs.Add("locale", fmt.Sprintf("There is no locale %q. Use one of: %s.", locale, strings.Join(g.Registry().LocaleCodes(), ", ")))
		return seo.SiteMeta{}, &store.InvalidError{Errors: errs}
	}
	site, err := g.siteSEO(ctx, locale)
	if err != nil {
		return site.SiteMeta, err
	}
	if site.image != "" {
		images, err := g.shareImages(ctx, []string{site.image}, locale)
		if err != nil {
			return site.SiteMeta, err
		}
		site.Image = images[site.image]
	}
	nodes, err := g.siteNodes(ctx, site)
	if err != nil {
		return site.SiteMeta, err
	}
	site.JSONLD, err = seo.Document(nodes...)
	return site.SiteMeta, err
}

// shareImages reads library items by ID and returns each as a share image,
// with its alt text in locale ("" for the default).
func (g *Pannier) shareImages(ctx context.Context, ids []string, locale string) (map[string]*seo.Image, error) {
	out := map[string]*seo.Image{}
	if len(ids) == 0 {
		return out, nil
	}
	items, err := g.store.GetMediaItems(ctx, siteReader, ids, store.ReadOptions{Locale: locale})
	if errors.Is(err, store.ErrNoMedia) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for id, item := range items {
		img := &seo.Image{URL: seoText(item["url"]), Width: int64(number(item["width"])), Height: int64(number(item["height"])), Alt: seoText(item["alt"])}
		if variants, ok := item["variants"].(map[string]any); ok {
			if v, ok := variants[sharePreset].(map[string]any); ok {
				img.URL, img.Width, img.Height = seoText(v["url"]), int64(number(v["width"])), int64(number(v["height"]))
			}
		}
		if img.URL != "" {
			out[id] = img
		}
	}
	return out, nil
}

// sharePreset is the image preset of share images, which Pannier adds when a
// collection has SEO unless the application defines its own.
const sharePreset = "share"

// seoInput is one record to resolve _seo for.
type seoInput struct {
	c *schema.Collection
	// reader is who the record is read for; its _seo.jsonld names only
	// the authors reader may read.
	reader access.Principal
	locale string
	record store.Record
	// url is the record's _url in locale, and urls its URL in each locale
	// it has.
	url  string
	urls map[string]string
	// pathImage is the media ID of the image SEO.Image names through a
	// relation, such as "photo.image", which pathImages reads for a
	// whole list.
	pathImage string
}

// resolveSEO works out _seo for records of one collection read in one
// locale, with the site's defaults read once and every image in one query.
func (g *Pannier) resolveSEO(ctx context.Context, in []seoInput) ([]*seo.Meta, error) {
	if len(in) == 0 {
		return nil, nil
	}
	site, err := g.siteSEO(ctx, in[0].locale)
	if err != nil {
		return nil, err
	}
	if err := g.fillPathImages(ctx, in); err != nil {
		return nil, err
	}
	fallbacks := make([]seoFallback, len(in))
	var ids []string
	for i, s := range in {
		fallbacks[i] = g.fallbackOf(ctx, s, site)
		if id := shareImageOf(s, fallbacks[i]); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	images, err := g.shareImages(ctx, ids, in[0].locale)
	if err != nil {
		return nil, err
	}
	out := make([]*seo.Meta, len(in))
	described := make([]jsonldInput, len(in))
	for i, s := range in {
		out[i] = g.seoOf(s, site, images[shareImageOf(s, fallbacks[i])], fallbacks[i])
		// The headline is the title without the site's template.
		described[i] = jsonldInput{seoInput: s, headline: cmpOr(seoText(s.record[schema.SEOTitle]), fallbacks[i].ogTitle)}
	}
	if err := g.structuredData(ctx, described, out, site); err != nil {
		return nil, err
	}
	return out, nil
}

// Where a fallback comes from, for the editor's hint under an empty field.
const (
	fromGenerator = "generator" // the route's Title, Description or Image
	fromTitle     = "title"     // the record's title through the title template
	fromField     = "field"     // SEO.Description or SEO.Image, a path included
	fromSite      = "site"      // the site's default share image
)

// seoFallback is what a record's metadata is while the editor leaves its
// seo_* fields empty: what _seo then gives, what an empty field shows
// greyed in the admin, and what "Use suggestion" copies into it.
type seoFallback struct {
	// title is the search title, and ogTitle the same without the site's
	// title template.
	title, ogTitle, titleFrom    string
	description, descriptionFrom string
	// image is a media library item's ID.
	image, imageFrom string
}

// fallbackOf works out a record's fallbacks, running the route's
// generators once each.
func (g *Pannier) fallbackOf(ctx context.Context, s seoInput, site siteDefaults) seoFallback {
	c, r := s.c, s.record
	var fb seoFallback
	rt := g.routes[c.Name]
	in := RouteInput{Collection: c.Name, Locale: s.locale, Record: r, Content: g.Site()}
	if rt != nil && rt.title != nil {
		if t := strings.TrimSpace(rt.title(ctx, in)); t != "" {
			fb.title, fb.ogTitle, fb.titleFrom = t, t, fromGenerator
		}
	}
	if fb.titleFrom == "" {
		plain := seoText(r[c.TitleField])
		fb.title, fb.ogTitle = applyTemplate(site.TitleTemplate, plain, site.Name), plain
		if plain != "" {
			fb.titleFrom = fromTitle
		}
	}
	if rt != nil && rt.description != nil {
		if d := strings.TrimSpace(rt.description(ctx, in)); d != "" {
			fb.description, fb.descriptionFrom = d, fromGenerator
		}
	}
	if fb.descriptionFrom == "" && c.SEO.Description != "" {
		if d := summary(c.Field(c.SEO.Description), r[c.SEO.Description]); d != "" {
			fb.description, fb.descriptionFrom = d, fromField
		}
	}
	if rt != nil && rt.image != nil {
		if id := strings.TrimSpace(rt.image(ctx, in)); id != "" {
			fb.image, fb.imageFrom = id, fromGenerator
		}
	}
	if fb.imageFrom == "" && c.SEO.Image != "" {
		id := s.pathImage
		if relation, _ := seoImagePath(c); relation == "" {
			id = mediaID(r[c.SEO.Image])
		}
		if id != "" {
			fb.image, fb.imageFrom = id, fromField
		}
	}
	if fb.imageFrom == "" && site.image != "" {
		fb.image, fb.imageFrom = site.image, fromSite
	}
	return fb
}

// seoImagePath returns the relation and its target's media field when
// SEO.Image is a path, such as "photo.image", and "" otherwise.
func seoImagePath(c *schema.Collection) (relation, field string) {
	if c.SEO == nil {
		return "", ""
	}
	relation, field, ok := strings.Cut(c.SEO.Image, ".")
	if !ok {
		return "", ""
	}
	return relation, field
}

// seoImageField returns the field of c that SEO.Image reads: the media
// field, or a path's relation.
func seoImageField(c *schema.Collection) string {
	if relation, _ := seoImagePath(c); relation != "" {
		return relation
	}
	if c.SEO == nil {
		return ""
	}
	return c.SEO.Image
}

// fillPathImages sets the pathImage of records whose SEO.Image is a path,
// in one read of the relation's targets for the whole list.
func (g *Pannier) fillPathImages(ctx context.Context, in []seoInput) error {
	if len(in) == 0 {
		return nil
	}
	relation, _ := seoImagePath(in[0].c)
	if relation == "" {
		return nil
	}
	var targets []string
	for _, s := range in {
		if id := mediaID(s.record[relation]); id != "" && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	images, err := g.pathImages(ctx, in[0].c, targets, []string{in[0].locale})
	if err != nil {
		return err
	}
	for i := range in {
		in[i].pathImage = images[in[0].locale][mediaID(in[i].record[relation])]
	}
	return nil
}

// pathImages reads the media field that c's SEO.Image names through a
// relation on the records with the IDs targets, as the site reads them:
// published copies, so a target that is not published, is gone or has no
// image gives none, without an error. It returns, per locale of locales,
// each target's media ID. It reads the targets once, in every locale at
// once when it needs more than one, and in more reads only for more than
// a page of targets.
func (g *Pannier) pathImages(ctx context.Context, c *schema.Collection, targets, locales []string) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	for _, code := range locales {
		out[code] = map[string]string{}
	}
	relation, name := seoImagePath(c)
	if relation == "" || len(targets) == 0 {
		return out, nil
	}
	target := g.Registry().Collection(c.Field(relation).Target)
	f := target.Field(name)
	all := f.Localized && len(locales) > 1
	locale := ""
	if len(g.Registry().Locales()) > 0 {
		locale = cmpOr(locales[0], g.defaultLocale())
		if all {
			locale = schema.AllLocales
		}
	}
	for chunk := range slices.Chunk(targets, sitemapChunk) {
		page, err := g.store.List(ctx, siteReader, target.Name, store.ListOptions{
			Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}},
			Fields:  []string{"id", name}, Locale: locale, Limit: sitemapChunk,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range page.Items {
			id, _ := r["id"].(string)
			for _, code := range locales {
				v := r[name]
				if byLocale, ok := v.(store.ByLocale); ok {
					v = nil
					for _, in := range g.Registry().Chain(code, true) {
						if byLocale[in] != nil {
							v = byLocale[in]
							break
						}
					}
				}
				if media := mediaID(v); media != "" {
					out[code][id] = media
				}
			}
		}
	}
	return out, nil
}

// shareImageOf returns the media ID of a record's share image: seo_image,
// else its fallback.
func shareImageOf(s seoInput, fb seoFallback) string {
	if id := mediaID(s.record[schema.SEOImage]); id != "" {
		return id
	}
	return fb.image
}

// seoOf resolves one record's _seo, following the table in ADR 0033.
func (g *Pannier) seoOf(s seoInput, site siteDefaults, image *seo.Image, fb seoFallback) *seo.Meta {
	c, r := s.c, s.record
	out := &seo.Meta{Locale: s.locale, Image: image, Robots: g.robots(r)}
	if t := seoText(r[schema.SEOTitle]); t != "" {
		// A title an editor writes is used as written.
		out.Title, out.OG.Title = t, t
	} else {
		out.Title, out.OG.Title = fb.title, fb.ogTitle
	}
	out.Description = seoText(r[schema.SEODescription])
	if out.Description == "" {
		out.Description = fb.description
	}

	// A record read in a locale it does not have shows another locale's
	// values, so that locale's page is the canonical one.
	has := recordLocales(c, r)
	out.Canonical = s.url
	if len(has) > 0 && !slices.Contains(has, s.locale) {
		for _, code := range g.Registry().Chain(s.locale, true) {
			if slices.Contains(has, code) {
				out.Canonical = s.urls[code]
				break
			}
		}
	}
	if written := seoText(r[schema.SEOCanonical]); written != "" {
		out.Canonical = written
	}
	out.Alternates = g.alternates(has, s.urls)

	out.OG.Type = "article"
	if c.Single {
		out.OG.Type = "website"
	}
	out.OG.Description, out.OG.SiteName, out.OG.Locale = out.Description, site.Name, ogLocale(s.locale)
	if c.SEO.Social {
		// A shared link may read differently from a search result.
		if t := seoText(r[schema.SEOSocialTitle]); t != "" {
			out.OG.Title = t
		}
		if d := seoText(r[schema.SEOSocialDescription]); d != "" {
			out.OG.Description = d
		}
	}
	out.Twitter = twitterOf(image, site)
	return out
}

func twitterOf(image *seo.Image, site siteDefaults) seo.Twitter {
	t := seo.Twitter{Card: "summary", Site: site.SocialHandle}
	if image != nil {
		t.Card = "summary_large_image"
	}
	return t
}

// alternates lists a record's URL in each locale it has, in the
// configured order, then x-default; nothing when it has one locale.
func (g *Pannier) alternates(has []string, urls map[string]string) []seo.Alternate {
	var out []seo.Alternate
	for _, code := range g.Registry().LocaleCodes() {
		if slices.Contains(has, code) && urls[code] != "" {
			out = append(out, seo.Alternate{HrefLang: code, URL: urls[code]})
		}
	}
	if len(out) < 2 {
		return nil
	}
	x := urls[g.Registry().DefaultLocale()]
	switch xd := g.cfg.Site.XDefault; {
	case xd == "":
	case urls[xd] != "" && slices.Contains(has, xd):
		x = urls[xd]
	case absoluteURL(xd) == nil:
		x = xd
	}
	if x != "" {
		out = append(out, seo.Alternate{HrefLang: "x-default", URL: x})
	}
	return out
}

// recordLocales returns the locales a record of a localized collection
// has, or nil.
func recordLocales(c *schema.Collection, r store.Record) []string {
	if !c.IsLocalized() {
		return nil
	}
	has, _ := r[store.LocalesKey].([]string)
	return has
}

// robots returns the robots directives of a record's flags, or none at
// all when the site is not indexed.
func (g *Pannier) robots(r store.Record) string {
	if !g.indexed {
		return robotsNone
	}
	index, follow := "index", "follow"
	if v, _ := r[schema.SEONoIndex].(bool); v {
		index = "noindex"
	}
	if v, _ := r[schema.SEONoFollow].(bool); v {
		follow = "nofollow"
	}
	return index + ", " + follow
}

// applyTemplate fills the site's title template. Without a site name the
// title stands alone.
func applyTemplate(template, title, site string) string {
	if site == "" {
		return title
	}
	if title == "" {
		return site
	}
	return strings.NewReplacer("{title}", title, "{site}", site).Replace(template)
}

// summary returns a field's value as plain text, cut at a word to at most
// descriptionLength characters.
func summary(f *schema.Field, v any) string {
	if f == nil || v == nil {
		return ""
	}
	var s string
	if f.Kind == schema.KindRichText {
		doc, err := richtext.Decode(v)
		if err != nil {
			return ""
		}
		s = richtext.Text(doc)
	} else {
		s = seoText(v)
	}
	return cut(strings.Join(strings.Fields(s), " "), descriptionLength)
}

// cut shortens s to at most n characters at a word boundary, ending with
// "…".
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)[:n]
	end := n - 1 // room for the ellipsis
	if runes[end] != ' ' {
		if i := strings.LastIndexFunc(string(runes[:end]), unicode.IsSpace); i > 0 {
			end = utf8.RuneCountInString(string(runes[:end])[:i])
		}
	}
	return strings.TrimRightFunc(string(runes[:end]), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) }) + "…"
}

// ogLocale returns a locale code as Open Graph writes it: language and
// territory, such as el_GR, the territory guessed when the code has none.
func ogLocale(code string) string {
	if code == "" {
		return ""
	}
	tag, err := language.Parse(code)
	if err != nil {
		return ""
	}
	base, _ := tag.Base()
	region, _ := tag.Region()
	if region.String() == "ZZ" {
		return base.String()
	}
	return base.String() + "_" + region.String()
}

// seoText returns a value as trimmed text, or "".
func seoText(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case nil:
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// mediaID returns the library item a media field holds: its ID, or the ID
// of the item it was expanded to.
func mediaID(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		id, _ := v["id"].(string)
		return id
	}
	return ""
}

// SEOPage returns the metadata of a page that is not a record, from the
// site's defaults, to render with {{seo}}:
//
//	layout.SEO, err = pannier.From(r).Site().SEOPage(r, seo.Page{
//		Title: "Articles", Path: r.URL.RequestURI(),
//	})
func (c *Content) SEOPage(ctx context.Context, p seo.Page) (*seo.Meta, error) {
	if c.err != nil {
		return nil, c.err
	}
	g := c.g
	locale := p.Locale
	if locale == "" {
		locale = g.defaultLocale()
	}
	site, err := g.siteSEO(ctx, locale)
	if err != nil {
		return nil, err
	}
	image := cmpOr(p.Image, site.image)
	images, err := g.shareImages(ctx, []string{image}, locale)
	if err != nil {
		return nil, err
	}
	out := &seo.Meta{
		Title:       applyTemplate(site.TitleTemplate, p.Title, site.Name),
		Description: cmpOr(p.Description, site.Description),
		Image:       images[image],
		Canonical:   g.absolute(locale, p.Path),
		Robots:      robotsDefault,
		Locale:      locale,
	}
	if p.Title == "" {
		out.Title = site.Name
	}
	if p.NoIndex {
		out.Robots = "noindex, follow"
	}
	if !g.indexed {
		out.Robots = robotsNone
	}
	if len(p.Locales) > 1 {
		urls := map[string]string{}
		for _, code := range p.Locales {
			urls[code] = g.absolute(code, p.Path)
		}
		out.Alternates = g.alternates(p.Locales, urls)
	}
	out.OG = seo.OpenGraph{Type: "website", Title: cmpOr(p.Title, site.Name), Description: out.Description, SiteName: site.Name, Locale: ogLocale(locale)}
	out.Twitter = twitterOf(out.Image, site)
	path, _, _ := strings.Cut(p.Path, "?")
	if out.JSONLD, err = g.pageNodes(ctx, site, g.absolute(locale, path), p.JSONLD); err != nil {
		return nil, err
	}
	return out, nil
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// SharePreset is the image preset of share images, 1200 by 630 pixels
// cropped round the focal point, which Pannier adds when a collection has
// SEO or SiteSEO. An application may list its own preset with this name.
var SharePreset = store.ImagePreset{Name: sharePreset, Width: 1200, Height: 630}

// withSharePreset adds SharePreset to presets when the collections need it
// and the application has none of its own.
func withSharePreset(reg *schema.Registry, presets []store.ImagePreset) []store.ImagePreset {
	uses := slices.ContainsFunc(reg.Collections(), func(c *schema.Collection) bool { return c.SEO != nil || c.SiteSEO != nil })
	if !uses || slices.ContainsFunc(presets, func(p store.ImagePreset) bool { return p.Name == sharePreset }) {
		return presets
	}
	return append(slices.Clone(presets), SharePreset)
}
