// Package fixture holds the collections that generator tests share.
package fixture

import (
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/menus"
	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/schema"
)

// The blocks a page's sections are built from. The gallery holds a group of
// images, the deepest nesting allowed.
var (
	hero = &schema.Block{Name: "hero", Fields: []*schema.Field{
		schema.Text("heading", schema.Required),
		schema.Media("image", schema.Accept("image/*")),
		schema.Link("button", schema.LinkKinds(schema.LinkRecord, schema.LinkURL)),
	}}
	gallery = &schema.Block{Name: "gallery", Help: "Images in a row.", Fields: []*schema.Field{
		schema.Group("images", []*schema.Field{
			schema.Media("image", schema.Required),
			schema.Text("caption"),
			schema.URL("link", schema.RequiredWhen(schema.NotNull("caption"))),
		}, schema.MaxItems(12)),
	}}
	featured = &schema.Block{Name: "featured", Label: "Featured articles", Fields: []*schema.Field{
		schema.Relations("articles", "articles", schema.Required),
		schema.Relation("author", "authors"),
	}}
)

// Registry returns a small blog: authors, articles that belong to them,
// pages built from blocks with an FAQ group, a handbook of pages under
// pages (a tree), and the site settings, a
// single collection, and bookings, a data collection (ADR 0050). Authors
// and the site settings have drafts. Articles
// are pages for search engines (SEO), whose defaults the settings hold
// (SiteSEO); Routed lists the routed collections to generate with. The
// site's redirects and menus are the collections redirects.Collection and
// menus.Collection give.
func Registry() *schema.Registry {
	reg, err := schema.NewRegistry(
		&schema.Collection{
			Name:     "authors",
			Singular: "Author",
			Drafts:   true,
			Fields: []*schema.Field{schema.Text("name", schema.Required), schema.Email("email", schema.Unique, schema.Private), schema.URL("website"),
				// A reverse field (ADR 0041): read-only, never stored.
				schema.Reverse("articles", "articles", "author", schema.ReverseSort("-published_at"), schema.ReverseLimit(5))},
		},
		&schema.Collection{
			Name:     "articles",
			Singular: "Article",
			Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Max(200)),
				schema.Slug("slug", "title", schema.Unique, schema.Help("Used in the article's URL.")),
				schema.LongText("body"),
				schema.RichText("summary"),
				schema.Select("status", []string{"draft", "published"}, schema.Default("draft"), schema.Required),
				schema.Boolean("featured"),
				schema.Text("featured_note", schema.Required, schema.When(schema.Eq("featured", true)),
					schema.Help("Shown with the article on the home page.")),
				schema.Integer("reading_minutes"),
				schema.Decimal("rating", 1, schema.Help("From 0 to 5.")),
				schema.Date("embargo_until"),
				schema.DateTime("published_at"),
				schema.Color("accent"),
				schema.JSON("metadata", schema.Help("Free-form data for other systems.")),
				schema.Relation("author", "authors"),
				schema.Relations("reviewers", "authors", schema.MaxItems(3)),
				schema.Media("cover", schema.Accept("image/*")),
				schema.Link("related", schema.Targets("articles", "pages"), schema.Help("Read next.")),
				schema.Select("topics", []string{"news", "events", "jobs"}, schema.Many, schema.MaxItems(2)),
			},
			SEO: &schema.SEO{Description: "summary", Image: "cover"},
		},
		&schema.Collection{
			Name:     "pages",
			Singular: "Page",
			Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Blocks("sections", []*schema.Block{hero, gallery, featured}, schema.MaxItems(50)),
				schema.Group("faq", []*schema.Field{
					schema.Text("question", schema.Required, schema.Max(200)),
					schema.RichText("answer", schema.AllowImages),
				}, schema.Label("FAQ"), schema.MaxItems(30)),
			},
		},
		// A page tree (ADR 0040): a parent, sibling-unique slugs, _path and
		// _breadcrumbs.
		&schema.Collection{
			Name:     "docs",
			Label:    "Handbook",
			Singular: "Handbook page",
			Drafts:   true,
			Tree:     true,
			Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Slug("slug", "title", schema.Required),
				schema.RichText("body"),
			},
		},
		&schema.Collection{
			Name:   "settings",
			Label:  "Site settings",
			Single: true,
			Drafts: true,
			Fields: []*schema.Field{
				schema.Text("site_name", schema.Required),
				schema.Media("logo", schema.Accept("image/*")),
				schema.Link("brochure", schema.LinkKinds(schema.LinkMedia), schema.Accept("application/pdf")),
			},
			SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo"},
		},
		// A data collection (ADR 0050): no drafts, a history of changes
		// only, a reference from a sequence and a rule against double
		// bookings of a room.
		&schema.Collection{
			Name:       "bookings",
			Singular:   "Booking",
			Kind:       schema.Data,
			Group:      "Bookings",
			TitleField: "reference",
			Fields: []*schema.Field{
				schema.Sequence("reference", "BK-{yyyy}-{n:4}"),
				schema.Select("room", []string{"garden", "attic"}, schema.Required),
				schema.Date("check_in", schema.Required, schema.Indexed),
				schema.Date("check_out", schema.Required, schema.Indexed),
				schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("held"), schema.Required),
				schema.Email("guest_email", schema.Required, schema.Private),
			},
			Rules: []schema.WriteRule{
				schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled"))),
			},
		},
		// What redirects.Collection() gives (ADR 0033); Redirects names it.
		redirects.Collection(),
		// What menus.Collection() gives (ADR 0040); Menus names it.
		menus.Collection(false),
		// What forms.Collection() gives (ADR 0034).
		forms.Collection(false),
	)
	if err != nil {
		panic(err)
	}
	return reg
}

// Routed names the fixture's collections with a route on the site, as
// pannier.Config.Site.Routes would give them.
var Routed = []string{"articles", "docs"}

// Redirects names the fixture's redirects collection, as redirects.Collection
// gives it.
const Redirects = redirects.Name

// Menus names the fixture's menus collection, as menus.Collection gives it.
const Menus = menus.Name

// LocalizedRegistry returns a small site in three locales: posts, with
// drafts, whose title, slug, body, sections and editors are localized, by
// authors, which are not.
func LocalizedRegistry() *schema.Registry {
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "fr", Label: "Français"},
		{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "fr"},
	}},
		&schema.Collection{
			Name:     "authors",
			Singular: "Author",
			Fields:   []*schema.Field{schema.Text("name", schema.Required)},
		},
		&schema.Collection{
			Name:     "posts",
			Singular: "Post",
			Drafts:   true,
			Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Localized),
				schema.Slug("slug", "title", schema.Unique, schema.Localized),
				schema.RichText("body", schema.Localized),
				schema.Group("sections", []*schema.Field{schema.Text("heading", schema.Required)}, schema.Localized),
				schema.Integer("rank"),
				schema.Relation("author", "authors"),
				schema.Relations("editors", "authors", schema.Localized),
				schema.Select("audience", []string{"students", "parents"}, schema.Many, schema.Localized, schema.Required),
			},
		},
	)
	if err != nil {
		panic(err)
	}
	return reg
}

// Actions are the record actions of the fixture's bookings (ADR 0050), as
// the OpenAPI document and the TypeScript types describe them.
var Actions = []openapi.Action{
	{ID: "blog.confirm", Collection: "bookings", Label: "Confirm"},
	{ID: "blog.cancel", Collection: "bookings", Label: "Cancel…", Confirm: "Cancel {reference}?",
		Fields: []*schema.Field{schema.Text("reason", schema.Required, schema.Max(200)), schema.Boolean("notify")}},
}
