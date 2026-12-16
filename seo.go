package pannier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/validation"
	"golang.org/x/text/language"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// Search engine metadata (ADR 0033). Pannier stores what editors write in
// the seo_* fields and works out the rest when a record is read, into _seo,
// so an empty search title always follows the title.

// SEO is a page's metadata for search engines and shared links: a record's
// _seo, or what SEOPage gives a page that is not a record. Render it in a
// view's <head> with {{seo .}}.
type SEO struct {
	// Title is the page's <title>: seo_title as written, or the title
	// through the site's title template.
	Title string `json:"title"`
	// Description is seo_description, or the start of the field that
	// SEO.Description names. It is empty when there is neither.
	Description string `json:"description"`
	// Image is the share image, or nil.
	Image *SEOImage `json:"image"`
	// Canonical is the page's preferred URL, or empty without a site URL.
	Canonical string `json:"canonical"`
	// Robots is "index, follow" unless the page asks otherwise.
	Robots string `json:"robots"`
	// Locale is the locale of the page, or empty without locales.
	Locale string `json:"locale,omitempty"`
	// Alternates are the page's versions in other locales, with
	// x-default, when it has more than one.
	Alternates []SEOAlternate `json:"alternates"`
	// OG and Twitter are for shared links.
	OG      SEOOpenGraph `json:"og"`
	Twitter SEOTwitter   `json:"twitter"`
	// JSONLD is the page's structured data, a JSON-LD document to print in
	// a <script type="application/ld+json">: the type the collection's
	// SEO.Type names, and on the site's home page its WebSite and
	// Organization. It is nil when there is none.
	JSONLD json.RawMessage `json:"jsonld"`
}

// SEOImage is a share image: the share variant of a library image, 1200 by
// 630 pixels cropped round its focal point, or the image itself when it is
// smaller or cannot be resized.
type SEOImage struct {
	URL    string `json:"url"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	Alt    string `json:"alt"`
}

// SEOAlternate is a page's version in a locale (hreflang).
type SEOAlternate struct {
	HrefLang string `json:"hreflang"`
	URL      string `json:"url"`
}

// SEOOpenGraph is what Open Graph tags say about a page.
type SEOOpenGraph struct {
	// Type is "article", or "website" for a single collection's record
	// and for pages that are not records.
	Type string `json:"type"`
	// Title is the title without the site's template.
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	SiteName    string `json:"site_name,omitempty"`
	// Locale is the page's locale as language_TERRITORY, such as el_GR.
	Locale string `json:"locale,omitempty"`
}

// SEOTwitter is what the twitter: tags say about a page.
type SEOTwitter struct {
	// Card is summary_large_image with an image, else summary.
	Card string `json:"card"`
	// Site is the site's handle, such as @example.
	Site string `json:"site,omitempty"`
}

// MarshalJSON writes an empty description and canonical as null, and no
// alternates as [], keeping the fields in their order.
func (s SEO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Title       string          `json:"title"`
		Description *string         `json:"description"`
		Image       *SEOImage       `json:"image"`
		Canonical   *string         `json:"canonical"`
		Robots      string          `json:"robots"`
		Locale      string          `json:"locale,omitempty"`
		Alternates  []SEOAlternate  `json:"alternates"`
		OG          SEOOpenGraph    `json:"og"`
		Twitter     SEOTwitter      `json:"twitter"`
		JSONLD      json.RawMessage `json:"jsonld"`
	}{s.Title, nullable(s.Description), s.Image, nullable(s.Canonical), s.Robots, s.Locale, orNone(s.Alternates), s.OG, s.Twitter, jsonOrNull(s.JSONLD)})
}

// jsonOrNull writes no document as null.
func jsonOrNull(doc json.RawMessage) json.RawMessage {
	if len(doc) == 0 {
		return json.RawMessage("null")
	}
	return doc
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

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

// SiteSEO is the site's own metadata, for pages that are not records: the
// values of the collection with schema.SiteSEO, resolved, and the site's
// addresses. GET /api/v1/seo/site returns it.
type SiteSEO struct {
	// URL is the site's address in Locale, or empty without one.
	URL string `json:"url"`
	// Locale is the locale the values are in, or empty without locales.
	Locale string `json:"locale,omitempty"`
	// Locales gives each locale's address.
	Locales []SEOAlternate `json:"locales"`
	// Name is the site's name.
	Name string `json:"name"`
	// TitleTemplate makes a title from a page's: {title} and {site}.
	TitleTemplate string `json:"title_template"`
	Description   string `json:"description"`
	// Image is the default share image, and Logo the site's logo.
	Image *SEOImage `json:"image"`
	Logo  *SEOImage `json:"logo"`
	// SameAs are the site's profiles elsewhere.
	SameAs       []string `json:"same_as"`
	SocialHandle string   `json:"social_handle"`
	// Verification are the meta tags search consoles ask for on every
	// page.
	Verification []SEOMeta `json:"verification"`
	// JSONLD is the home page's structured data: the WebSite and the
	// Organization behind it, or nil without a site name.
	JSONLD json.RawMessage `json:"jsonld"`

	// image is the default share image's media ID, resolved into Image,
	// and logo the logo's.
	image, logo string
}

// SEOMeta is a <meta name content> tag.
type SEOMeta struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// MarshalJSON writes empty strings as null and nil lists as [], keeping the
// fields in their order.
func (s SiteSEO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		URL           *string         `json:"url"`
		Locale        string          `json:"locale,omitempty"`
		Locales       []SEOAlternate  `json:"locales"`
		Name          string          `json:"name"`
		TitleTemplate string          `json:"title_template"`
		Description   *string         `json:"description"`
		Image         *SEOImage       `json:"image"`
		Logo          *SEOImage       `json:"logo"`
		SameAs        []string        `json:"same_as"`
		SocialHandle  *string         `json:"social_handle"`
		Verification  []SEOMeta       `json:"verification"`
		JSONLD        json.RawMessage `json:"jsonld"`
	}{nullable(s.URL), s.Locale, orNone(s.Locales), s.Name, s.TitleTemplate, nullable(s.Description), s.Image, s.Logo,
		orNone(s.SameAs), nullable(s.SocialHandle), orNone(s.Verification), jsonOrNull(s.JSONLD)})
}

// siteReader is the principal Pannier reads site settings, media and other
// locales with while resolving metadata: the site's own reader.
var siteReader = access.SystemPrincipal(siteActor)

// siteSEO reads the site's defaults in locale from the published record of
// the collection with schema.SiteSEO. The share image stays a media ID
// (image) until resolved.
func (g *Pannier) siteSEO(ctx context.Context, locale string) (SiteSEO, error) {
	out := SiteSEO{Locale: locale, TitleTemplate: schema.DefaultTitleTemplate, URL: g.absolute(locale, "/")}
	for _, code := range g.Registry().LocaleCodes() {
		if home := g.absolute(code, "/"); home != "" {
			out.Locales = append(out.Locales, SEOAlternate{HrefLang: code, URL: home})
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
			out.Verification = append(out.Verification, SEOMeta{Name: name, Content: content})
		}
	}
	if s.Logo != "" {
		if id := mediaID(r[s.Logo]); id != "" {
			out.logo = id
			images, err := g.shareImages(ctx, []string{id})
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
func (g *Pannier) SiteSEO(ctx context.Context, locale string) (SiteSEO, error) {
	if locale == "" {
		locale = g.defaultLocale()
	} else if _, ok := g.Registry().Locale(locale); !ok && len(g.Registry().Locales()) > 0 {
		var errs validation.Errors
		errs.Add("locale", fmt.Sprintf("There is no locale %q. Use one of: %s.", locale, strings.Join(g.Registry().LocaleCodes(), ", ")))
		return SiteSEO{}, &store.InvalidError{Errors: errs}
	}
	site, err := g.siteSEO(ctx, locale)
	if err != nil {
		return site, err
	}
	if site.image != "" {
		images, err := g.shareImages(ctx, []string{site.image})
		if err != nil {
			return site, err
		}
		site.Image = images[site.image]
	}
	nodes, err := g.siteNodes(ctx, site)
	if err != nil {
		return site, err
	}
	site.JSONLD, err = seo.Document(nodes...)
	return site, err
}

// shareImages reads library items by ID and returns each as a share image.
func (g *Pannier) shareImages(ctx context.Context, ids []string) (map[string]*SEOImage, error) {
	out := map[string]*SEOImage{}
	if len(ids) == 0 {
		return out, nil
	}
	items, err := g.store.GetMediaItems(ctx, siteReader, ids)
	if errors.Is(err, store.ErrNoMedia) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for id, item := range items {
		img := &SEOImage{URL: seoText(item["url"]), Width: int64(number(item["width"])), Height: int64(number(item["height"])), Alt: seoText(item["alt"])}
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
}

// resolveSEO works out _seo for records of one collection read in one
// locale, with the site's defaults read once and every image in one query.
func (g *Pannier) resolveSEO(ctx context.Context, in []seoInput) ([]*SEO, error) {
	if len(in) == 0 {
		return nil, nil
	}
	site, err := g.siteSEO(ctx, in[0].locale)
	if err != nil {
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
	images, err := g.shareImages(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*SEO, len(in))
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
	fromField     = "field"     // SEO.Description or SEO.Image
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
func (g *Pannier) fallbackOf(ctx context.Context, s seoInput, site SiteSEO) seoFallback {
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
		if id := mediaID(r[c.SEO.Image]); id != "" {
			fb.image, fb.imageFrom = id, fromField
		}
	}
	if fb.imageFrom == "" && site.image != "" {
		fb.image, fb.imageFrom = site.image, fromSite
	}
	return fb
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
func (g *Pannier) seoOf(s seoInput, site SiteSEO, image *SEOImage, fb seoFallback) *SEO {
	c, r := s.c, s.record
	out := &SEO{Locale: s.locale, Image: image, Robots: g.robots(r)}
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

func twitterOf(image *SEOImage, site SiteSEO) SEOTwitter {
	t := SEOTwitter{Card: "summary", Site: site.SocialHandle}
	if image != nil {
		t.Card = "summary_large_image"
	}
	return t
}

// alternates lists a record's URL in each locale it has, in the
// configured order, then x-default; nothing when it has one locale.
func (g *Pannier) alternates(has []string, urls map[string]string) []SEOAlternate {
	var out []SEOAlternate
	for _, code := range g.Registry().LocaleCodes() {
		if slices.Contains(has, code) && urls[code] != "" {
			out = append(out, SEOAlternate{HrefLang: code, URL: urls[code]})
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
		out = append(out, SEOAlternate{HrefLang: "x-default", URL: x})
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

// SEOPage describes a page that is not a record, such as a list or a
// search page, for Content.SEOPage.
type SEOPage struct {
	// Title is the page's title, which the site's title template is
	// applied to.
	Title string
	// Description is the page's description. It defaults to the site's.
	Description string
	// Path is the page's path, such as r.URL.RequestURI(), which makes
	// its canonical URL; a ?page=2 keeps its own.
	Path string
	// Locale is the page's locale, empty for the default.
	Locale string
	// Locales lists the locales the page exists in at the same path, for
	// hreflang. Empty means only Locale.
	Locales []string
	// Image is a library item to share instead of the site's default
	// image.
	Image string
	// NoIndex asks search engines to leave the page out.
	NoIndex bool
	// JSONLD describes the page as structured data, with the types of
	// package seo, such as a seo.Person on an author's page. The home
	// page (Path "/") also gets the site's WebSite and Organization.
	JSONLD []any
}

// SEOPage returns the metadata of a page that is not a record, from the
// site's defaults, to render with {{seo}}:
//
//	layout.SEO, err = pannier.From(r).Site().SEOPage(r, pannier.SEOPage{
//		Title: "Articles", Path: r.URL.RequestURI(),
//	})
func (c *Content) SEOPage(ctx context.Context, p SEOPage) (*SEO, error) {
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
	images, err := g.shareImages(ctx, []string{image})
	if err != nil {
		return nil, err
	}
	out := &SEO{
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
	out.OG = SEOOpenGraph{Type: "website", Title: cmpOr(p.Title, site.Name), Description: out.Description, SiteName: site.Name, Locale: ogLocale(locale)}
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
