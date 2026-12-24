package seo

import (
	"encoding/json"
	"time"
)

// Search engine metadata (ADR 0033). Pannier stores what editors write in
// the seo_* fields and works out the rest when a record is read, into _seo,
// so an empty search title always follows the title. The types below are
// what it works out; the root package fills them.

// Meta is a page's metadata for search engines and shared links: a record's
// _seo, or what pannier's Content.SEOPage gives a page that is not a record.
// Render it in a view's <head> with {{seo .}}.
type Meta struct {
	// Title is the page's <title>: seo_title as written, or the title
	// through the site's title template.
	Title string `json:"title"`
	// Description is seo_description, or the start of the field that
	// SEO.Description names. It is empty when there is neither.
	Description string `json:"description"`
	// Image is the share image, or nil.
	Image *Image `json:"image"`
	// Canonical is the page's preferred URL, or empty without a site URL.
	Canonical string `json:"canonical"`
	// Robots is "index, follow" unless the page asks otherwise.
	Robots string `json:"robots"`
	// Locale is the locale of the page, or empty without locales.
	Locale string `json:"locale,omitempty"`
	// Alternates are the page's versions in other locales, with
	// x-default, when it has more than one.
	Alternates []Alternate `json:"alternates"`
	// OG and Twitter are for shared links.
	OG      OpenGraph `json:"og"`
	Twitter Twitter   `json:"twitter"`
	// JSONLD is the page's structured data, a JSON-LD document to print in
	// a <script type="application/ld+json">: the type the collection's
	// SEO.Type names, and on the site's home page its WebSite and
	// Organization. It is nil when there is none.
	JSONLD json.RawMessage `json:"jsonld"`
}

// Image is a share image: the share variant of a library image, 1200 by
// 630 pixels cropped round its focal point, or the image itself when it is
// smaller or cannot be resized.
type Image struct {
	URL    string `json:"url"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	Alt    string `json:"alt"`
}

// Alternate is a page's version in a locale (hreflang).
type Alternate struct {
	HrefLang string `json:"hreflang"`
	URL      string `json:"url"`
}

// OpenGraph is what Open Graph tags say about a page.
type OpenGraph struct {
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

// Twitter is what the twitter: tags say about a page.
type Twitter struct {
	// Card is summary_large_image with an image, else summary.
	Card string `json:"card"`
	// Site is the site's handle, such as @example.
	Site string `json:"site,omitempty"`
}

// MarshalJSON writes an empty description and canonical as null, and no
// alternates as [], keeping the fields in their order.
func (s Meta) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Title       string          `json:"title"`
		Description *string         `json:"description"`
		Image       *Image          `json:"image"`
		Canonical   *string         `json:"canonical"`
		Robots      string          `json:"robots"`
		Locale      string          `json:"locale,omitempty"`
		Alternates  []Alternate     `json:"alternates"`
		OG          OpenGraph       `json:"og"`
		Twitter     Twitter         `json:"twitter"`
		JSONLD      json.RawMessage `json:"jsonld"`
	}{s.Title, nullable(s.Description), s.Image, nullable(s.Canonical), s.Robots, s.Locale, orNone(s.Alternates), s.OG, s.Twitter, jsonOrNull(s.JSONLD)})
}

// SiteMeta is the site's own metadata, for pages that are not records: the
// values of the collection with schema.SiteSEO, resolved, and the site's
// addresses. GET /api/v1/seo/site returns it, and so does pannier's
// Pannier.SiteSEO.
type SiteMeta struct {
	// URL is the site's address in Locale, or empty without one.
	URL string `json:"url"`
	// Locale is the locale the values are in, or empty without locales.
	Locale string `json:"locale,omitempty"`
	// Locales gives each locale's address.
	Locales []Alternate `json:"locales"`
	// Name is the site's name.
	Name string `json:"name"`
	// TitleTemplate makes a title from a page's: {title} and {site}.
	TitleTemplate string `json:"title_template"`
	Description   string `json:"description"`
	// Image is the default share image, and Logo the site's logo.
	Image *Image `json:"image"`
	Logo  *Image `json:"logo"`
	// SameAs are the site's profiles elsewhere.
	SameAs       []string `json:"same_as"`
	SocialHandle string   `json:"social_handle"`
	// Verification are the meta tags search consoles ask for on every
	// page.
	Verification []MetaTag `json:"verification"`
	// JSONLD is the home page's structured data: the WebSite and the
	// Organization behind it, or nil without a site name.
	JSONLD json.RawMessage `json:"jsonld"`
}

// MetaTag is a <meta name content> tag.
type MetaTag struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// MarshalJSON writes empty strings as null and nil lists as [], keeping the
// fields in their order.
func (s SiteMeta) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		URL           *string         `json:"url"`
		Locale        string          `json:"locale,omitempty"`
		Locales       []Alternate     `json:"locales"`
		Name          string          `json:"name"`
		TitleTemplate string          `json:"title_template"`
		Description   *string         `json:"description"`
		Image         *Image          `json:"image"`
		Logo          *Image          `json:"logo"`
		SameAs        []string        `json:"same_as"`
		SocialHandle  *string         `json:"social_handle"`
		Verification  []MetaTag       `json:"verification"`
		JSONLD        json.RawMessage `json:"jsonld"`
	}{nullable(s.URL), s.Locale, orNone(s.Locales), s.Name, s.TitleTemplate, nullable(s.Description), s.Image, s.Logo,
		orNone(s.SameAs), nullable(s.SocialHandle), orNone(s.Verification), jsonOrNull(s.JSONLD)})
}

// Page describes a page that is not a record, such as a list or a search
// page, for pannier's Content.SEOPage.
type Page struct {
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
	// this package, such as a Person on an author's page. The home page
	// (Path "/") also gets the site's WebSite and Organization.
	JSONLD []any

	// Section and Updated are for a page Site.Pages lists: the heading it is
	// under in llms.txt, which defaults to Pages, and when it last changed,
	// for the sitemap.
	Section string
	Updated time.Time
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
