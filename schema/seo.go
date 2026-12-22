package schema

import (
	"fmt"
	"slices"
	"strings"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/seo"
)

// Search engines (ADR 0033). A collection opts in with SEO, which adds
// ordinary fields named seo_*: a title, a description, a share image, a
// canonical URL and two robots flags. A field the collection declares itself
// with one of these names and the same kind is kept as declared, with its
// label, help, length limit and Localized; one of another kind is refused.
// Pannier works out the rest when a record is read, into _seo.

// SEO makes a collection's records pages that search engines index. Name the
// fields whose values are the fallbacks for a description and a share image:
//
//	SEO: &schema.SEO{Description: "body", Image: "cover"}
type SEO struct {
	// Description names a text, long text or rich text field whose start is
	// the description when seo_description is empty.
	Description string
	// Image names a media field whose image is shared when seo_image is
	// empty. It may be a path of one relation field and a media field of
	// the relation's target, such as "photo.image": the image of the
	// record the relation points to, read as the site reads it, so a
	// target that is not published, or has no image, gives none.
	Image string
	// Social adds a title and a description for shared links
	// (seo_social_title, seo_social_description), for when a link on a
	// social network should read differently from a search result.
	Social bool
	// Type makes _seo.jsonld describe each record as structured data
	// (JSON-LD): one of seo.Types, "Article", "BlogPosting", "NewsArticle"
	// or "WebPage". Empty leaves _seo.jsonld null, except on the site's
	// home page.
	Type string
	// Published names a date or date-time field whose value is the
	// record's datePublished. Without one, or while it is empty, it is
	// when the record was first published.
	Published string
	// Author names a relation or relations field to the records of the
	// people who wrote it, described as Person by their title field and
	// their address.
	Author string
}

// SiteSEO makes a single collection, such as the site settings, hold the
// site's defaults for search engines: the fields named here, which the
// collection already has, and a "Search engines" card that Pannier adds with
// the title template, a description, a default share image, a social handle
// and verification tags.
//
//	SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo", SameAs: []string{"mastodon", "github"}}
type SiteSEO struct {
	// Name names the text field with the site's name, used in titles and
	// og:site_name.
	Name string
	// Logo names a media field with the site's logo.
	Logo string
	// SameAs names URL fields with the site's profiles elsewhere.
	SameAs []string
}

// The fields SEO adds to a collection.
const (
	SEOTitle       = "seo_title"
	SEODescription = "seo_description"
	SEOImage       = "seo_image"
	SEOCanonical   = "seo_canonical"
	SEONoIndex     = "seo_noindex"
	SEONoFollow    = "seo_nofollow"
	// With SEO.Social: the title and description of a shared link.
	SEOSocialTitle       = "seo_social_title"
	SEOSocialDescription = "seo_social_description"
)

// The fields SiteSEO adds to a single collection, besides SEODescription and
// SEOImage.
const (
	SEOTitleTemplate = "seo_title_template"
	SEOSocialHandle  = "seo_social_handle"
	SEOVerification  = "seo_verification"
)

// DefaultTitleTemplate is the site's title template until an editor writes
// another: {title} is the record's title and {site} the site's name.
const DefaultTitleTemplate = "{title} · {site}"

// SEOSection is the card the SEO fields are in. The admin titles it in the
// editor's own language.
const SEOSection = "Search engines"

// SEOName is the name the search engine endpoints are served under in the
// API (/api/v1/seo), which no collection may use.
const SEOName = "seo"

// seoFields returns the fields SEO adds, as Pannier declares them. Text
// values are localized in a localized collection.
func seoFields(localized, social bool) []*Field {
	loc := func(f *Field) {
		if localized {
			f.Localized = true
		}
	}
	fields := []*Field{
		Text(SEOTitle, Max(200), loc, builtinText("server.seo.field.title")),
		LongText(SEODescription, Max(500), loc, builtinText("server.seo.field.description")),
		Media(SEOImage, Accept("image/*"), builtinText("server.seo.field.image")),
	}
	if social {
		fields = append(fields,
			Text(SEOSocialTitle, Max(200), loc, builtinText("server.seo.field.socialTitle")),
			LongText(SEOSocialDescription, Max(500), loc, builtinText("server.seo.field.socialDescription")),
		)
	}
	return append(fields,
		URL(SEOCanonical, loc, builtinText("server.seo.field.canonical")),
		Boolean(SEONoIndex, builtinText("server.seo.field.noindex")),
		Boolean(SEONoFollow, builtinText("server.seo.field.nofollow")),
	)
}

// siteSEOFields returns the fields SiteSEO adds.
func siteSEOFields(localized bool) []*Field {
	loc := func(f *Field) {
		if localized {
			f.Localized = true
		}
	}
	return []*Field{
		Text(SEOTitleTemplate, Max(200), loc, Default(DefaultTitleTemplate), builtinText("server.seo.site.titleTemplate")),
		LongText(SEODescription, Max(500), loc, builtinText("server.seo.site.description")),
		Media(SEOImage, Accept("image/*"), builtinText("server.seo.site.image")),
		Text(SEOSocialHandle, Max(100), builtinText("server.seo.site.socialHandle")),
		Group(SEOVerification, []*Field{
			Text("name", Required, Max(100), builtinText("server.seo.site.verificationName")),
			Text("content", Required, Max(500), builtinText("server.seo.site.verificationContent")),
		}, builtinText("server.seo.site.verification"), MaxItems(20)),
	}
}

// builtinText gives a field Pannier declares its label, and its help when
// the table has one, from Pannier's messages (package i18n), which the
// admin translates (ADR 0036, section 4a).
func builtinText(key string) Option {
	return func(f *Field) {
		f.builtinKey = key
		f.Label = i18n.English(i18n.M(key))
		if i18n.Has(key + "Help") {
			f.Help = i18n.English(i18n.M(key + "Help"))
		}
	}
}

// addSEOFields adds the fields SEO and SiteSEO bring that c does not
// declare, and checks those it does. It may run again on the same
// collection: the fields it added are then the collection's own.
func (c *Collection) addSEOFields() error {
	if c.SEO == nil && c.SiteSEO == nil {
		return nil
	}
	if c.SiteSEO != nil && !c.Single {
		return fmt.Errorf("collection %q: SiteSEO holds the site's defaults, so it needs a single collection", c.Name)
	}
	localized := c.IsLocalized()
	var want []*Field
	if c.SEO != nil {
		want = append(want, seoFields(localized, c.SEO.Social)...)
	}
	if c.SiteSEO != nil {
		for _, f := range siteSEOFields(localized) {
			if !slices.ContainsFunc(want, func(w *Field) bool { return w.Name == f.Name }) {
				want = append(want, f)
			}
		}
	}
	for _, w := range want {
		if have := c.Field(w.Name); have != nil {
			if have.Kind != w.Kind {
				return fmt.Errorf("collection %q, field %q: with SEO this name is the %s field that search engines read; declare it as a %s field or call it something else", c.Name, have.Name, w.Kind, w.Kind)
			}
			continue
		}
		w.Section, w.Collapsed, w.builtin = SEOSection, true, true
		c.Fields = append(c.Fields, w)
	}
	return nil
}

// checkSEO checks the fields SEO and SiteSEO name.
func (c *Collection) checkSEO() error {
	field := func(option, name string, kinds ...Kind) error {
		f := c.Field(name)
		if f == nil {
			return fmt.Errorf("collection %q: %s names %q, which is not a field of the collection", c.Name, option, name)
		}
		if !slices.Contains(kinds, f.Kind) {
			names := make([]string, len(kinds))
			for i, k := range kinds {
				names[i] = string(k)
			}
			return fmt.Errorf("collection %q: %s names %q, a %s field; it takes a %s field", c.Name, option, name, f.Kind, strings.Join(names, " or "))
		}
		if f.Private {
			return fmt.Errorf("collection %q: %s names %q, a private field; search engines would see its value", c.Name, option, name)
		}
		return nil
	}
	if s := c.SEO; s != nil {
		if s.Description != "" {
			if err := field("SEO.Description", s.Description, KindText, KindLongText, KindRichText); err != nil {
				return err
			}
		}
		if relation, _, ok := strings.Cut(s.Image, "."); ok {
			// A path: the relation here, its target's field when the
			// registry has every collection (Registry.checkSEOPath).
			if err := field("SEO.Image", relation, KindRelation); err != nil {
				if f := c.Field(relation); f != nil && f.Kind == KindRelations {
					return fmt.Errorf("collection %q: SEO.Image names %q, which goes through %q, a relations field; a path goes through a relation field, which points to one record", c.Name, s.Image, relation)
				}
				return err
			}
		} else if s.Image != "" {
			if err := field("SEO.Image", s.Image, KindMedia); err != nil {
				return err
			}
		}
		if s.Type != "" && !slices.Contains(seo.Types, s.Type) {
			return fmt.Errorf("collection %q: SEO.Type is %q; use one of %s", c.Name, s.Type, strings.Join(seo.Types, ", "))
		}
		if s.Published != "" {
			if err := field("SEO.Published", s.Published, KindDate, KindDateTime); err != nil {
				return err
			}
		}
		if s.Author != "" {
			if err := field("SEO.Author", s.Author, KindRelation, KindRelations); err != nil {
				return err
			}
		}
		if (s.Published != "" || s.Author != "") && s.Type == "" {
			return fmt.Errorf("collection %q: SEO.Published and SEO.Author fill the structured data of SEO.Type; set it too", c.Name)
		}
	}
	if s := c.SiteSEO; s != nil {
		if s.Name != "" {
			if err := field("SiteSEO.Name", s.Name, KindText); err != nil {
				return err
			}
		}
		if s.Logo != "" {
			if err := field("SiteSEO.Logo", s.Logo, KindMedia); err != nil {
				return err
			}
		}
		for _, name := range s.SameAs {
			if err := field("SiteSEO.SameAs", name, KindURL); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkSEOPath checks the target's side of a path in SEO.Image, such as
// "photo.image": one relation, then a media field of its target that is
// not private.
func (r *Registry) checkSEOPath(c *Collection) error {
	if c.SEO == nil {
		return nil
	}
	relation, name, ok := strings.Cut(c.SEO.Image, ".")
	if !ok {
		return nil
	}
	target := r.Collection(c.Field(relation).Target)
	if target == nil {
		return nil // reported with the relation's target
	}
	if strings.Contains(name, ".") {
		return fmt.Errorf("collection %q: SEO.Image names %q, a path through more than one relation; it may go through one, such as %s.image", c.Name, c.SEO.Image, relation)
	}
	f := target.Field(name)
	switch {
	case f == nil:
		return fmt.Errorf("collection %q: SEO.Image names %q, but %q has no field %q", c.Name, c.SEO.Image, target.Name, name)
	case f.Kind != KindMedia:
		return fmt.Errorf("collection %q: SEO.Image names %q, and %q of %q is a %s field; it takes a media field", c.Name, c.SEO.Image, name, target.Name, f.Kind)
	case f.Private:
		return fmt.Errorf("collection %q: SEO.Image names %q, and %q of %q is a private field; search engines would see its value", c.Name, c.SEO.Image, name, target.Name)
	}
	return nil
}

// Builtin reports whether Pannier added the field to the collection, as SEO
// and SiteSEO do, rather than the application declaring it. The admin shows
// such a field's label and help in the editor's own language.
func (f *Field) Builtin() bool { return f.builtin }

// SEOFields returns the names of the fields that SEO and SiteSEO give c, in
// the order of c's fields: the ones the admin's "Search engines" card holds.
func (c *Collection) SEOFields() []string {
	if c.SEO == nil && c.SiteSEO == nil {
		return nil
	}
	var names []string
	for _, f := range c.Fields {
		if isSEOField(c, f.Name) {
			names = append(names, f.Name)
		}
	}
	return names
}

func isSEOField(c *Collection, name string) bool {
	if c.SEO != nil && slices.Contains([]string{SEOTitle, SEODescription, SEOImage, SEOCanonical, SEONoIndex, SEONoFollow}, name) {
		return true
	}
	if c.SEO != nil && c.SEO.Social && (name == SEOSocialTitle || name == SEOSocialDescription) {
		return true
	}
	return c.SiteSEO != nil && slices.Contains([]string{SEOTitleTemplate, SEODescription, SEOImage, SEOSocialHandle, SEOVerification}, name)
}

// SiteSEO returns the single collection that holds the site's search
// engine defaults (Collection.SiteSEO), or nil.
func (r *Registry) SiteSEO() *Collection {
	for _, c := range r.collections {
		if c.SiteSEO != nil {
			return c
		}
	}
	return nil
}

// URLKey and SEOKey are the computed system keys of ADR 0033: a routed
// record's absolute URL on the site, and a record's search engine metadata,
// worked out when it is read.
const (
	URLKey = "_url"
	SEOKey = "_seo"
)
