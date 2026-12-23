// Package content defines Studio's collections and installs Pannier with
// them: site settings, the home page, pages, services, the team and
// testimonials, in English. Change them to suit your business,
// then run `go run . pannier:migrate` and `make types`.
package content

import (
	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/studio/seed"
)

// Themes are the looks the site can wear (docs/starters.md): each is a
// stylesheet in public/themes over the same templates. The first is the
// default.
var Themes = []string{"warm", "bold", "calm"}

// Schemes are the colour schemes Site settings may fix. "theme" keeps the
// theme's own: Warm and Calm follow the visitor's device, Bold is dark.
var Schemes = []string{"theme", "auto", "light", "dark"}

// Icons are the small drawings a service or a feature may show
// (resources/views/partials/icon.html).
var Icons = []string{"spark", "window", "camera", "pen", "people", "compass", "leaf", "clock", "chat", "check"}

// Settings is a single collection: the business's name, contact details,
// opening hours, look and links, edited in one record. The navigation is a
// menu (Menus below). SiteSEO makes it hold the site's defaults for search
// engines too, in a card Pannier adds.
var Settings = &schema.Collection{
	Name:   "settings",
	Icon:   "sliders-horizontal",
	Label:  "Site settings",
	Single: true,
	Fields: []*schema.Field{
		schema.Text("site_name", schema.Required, schema.Max(120)),
		schema.Text("tagline", schema.Max(200), schema.Localized, schema.Help("What the business does, in a line: under the name in the footer, and in search results.")),
		schema.LongText("footer", schema.Max(500), schema.Localized, schema.Help("A sentence or two at the foot of every page.")),
		schema.Select("theme", Themes, schema.Default("warm"), schema.Section("Look"),
			schema.Help("The site's look. Warm is cream and terracotta, with rounded cards; Bold is dark, with oversized type and a lime accent; Calm is quiet, with serif headings and sage green.")),
		schema.Select("scheme", Schemes, schema.Default("theme"), schema.Label("Colour scheme"), schema.Section("Look"),
			schema.Help("Light or dark. The theme's own: Warm and Calm follow the visitor's device, and Bold is dark. Follow the device, or always light, or always dark.")),
		schema.Media("logo", schema.Accept("image/*"), schema.UploadFolder("Site"), schema.Section("Look"), schema.Help("Shown beside the name. Leave empty for the theme's own mark.")),
		schema.Color("brand_colour", schema.Section("Look"),
			schema.Help("Leave empty to use the theme's colour. In the light scheme buttons and bands take it, with black or white text on it, whichever reads better.")),
		schema.Link("header_link", schema.Label("Header button"), schema.Localized, schema.Section("Look"),
			schema.Help("The button at the right of the header, such as “Book a call” to the Contact page. Its label is the link's label.")),
		schema.Email("email", schema.Section("Contact"), schema.Help("Shown in the footer and on the Contact page.")),
		schema.Text("phone", schema.Max(40), schema.Section("Contact")),
		schema.LongText("address", schema.Max(300), schema.Localized, schema.Section("Contact"), schema.Help("The street address, on two or three lines.")),
		schema.Text("area", schema.Max(80), schema.Localized, schema.Section("Contact"), schema.Help("The neighbourhood and city, such as “Harbourside, Saltmere”, beside the opening hours.")),
		schema.URL("map", schema.Label("Map link"), schema.Section("Contact"), schema.Help("A link to the address on a map, from the Contact page.")),
		schema.Group("hours", []*schema.Field{
			schema.Text("days", schema.Required, schema.Max(60), schema.Help("Such as “Monday to Friday”.")),
			schema.Text("times", schema.Required, schema.Max(60), schema.Help("Such as “9:00 to 18:00”, or “Closed”.")),
		}, schema.Label("Opening hours"), schema.Localized, schema.Section("Opening hours"), schema.MaxItems(7),
			schema.Help("The first line is shown on Calm's home page; every line on the Contact page and in the footer.")),
		schema.URL("instagram", schema.Label("Instagram profile"), schema.Section("Links")),
		schema.URL("linkedin", schema.Label("LinkedIn page"), schema.Section("Links")),
	},
	SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo", SameAs: []string{"instagram", "linkedin"}},
}

// The blocks pages are built from. Their pictures are in public/previews.
var (
	Hero = &schema.Block{
		Name: "hero", Preview: "/previews/hero.svg",
		Help: "A large heading for the top of a page, with buttons and a picture. Without a picture, the theme draws its own.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(80), schema.Help("A short line above the heading, such as “Taking two new projects for spring”.")),
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.Text("emphasis", schema.Max(60), schema.Help("A word or words of the heading to set apart: in colour (Warm), outlined (Bold) or in italics (Calm). Written as in the heading; if they are not in it, nothing is set apart.")),
			schema.LongText("text", schema.Max(400)),
			schema.Link("primary", schema.Label("Main button")),
			schema.Link("secondary", schema.Label("Second button")),
			schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("Pages"), schema.Help("Leave empty for the theme's drawing.")),
			schema.Group("figures", []*schema.Field{
				schema.Text("value", schema.Required, schema.Max(12), schema.Help("Such as “120+” or “4.9★”.")),
				schema.Text("label", schema.Required, schema.Max(60)),
			}, schema.MaxItems(4), schema.Help("Warm shows the first two on the picture, Bold all of them in a strip under the heading. Calm shows the opening hours instead.")),
		},
	}
	Text = &schema.Block{
		Name: "text", Preview: "/previews/text.svg",
		Help: "Paragraphs, headings, lists and images.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.RichText("body", schema.Required, schema.AllowImages, schema.UploadFolder("Pages")),
		},
	}
	Features = &schema.Block{
		Name: "features", Preview: "/previews/features.svg",
		Help: "A few points, each with an icon, a title and a line or two.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Max(120)),
			schema.LongText("intro", schema.Max(300)),
			schema.Group("items", []*schema.Field{
				schema.Select("icon", Icons, schema.Default("spark")),
				schema.Text("title", schema.Required, schema.Max(80)),
				schema.LongText("text", schema.Max(300)),
			}, schema.MinItems(2), schema.MaxItems(8)),
		},
	}
	ServiceList = &schema.Block{
		Name: "services", Preview: "/previews/services.svg",
		Help: "The services, each linking to its page: a grid of cards (Warm), a numbered list (Bold) or two columns (Calm).",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Max(120)),
			schema.LongText("intro", schema.Max(300)),
			schema.Relations("services", "services", schema.Help("Leave empty to show every service, in their order.")),
			schema.Link("link", schema.Label("Button"), schema.Help("Such as “All services”, to the Services page.")),
		},
	}
	Split = &schema.Block{
		Name: "split", Label: "Picture and text", Preview: "/previews/split.svg",
		Help: "A picture beside a heading and text.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.RichText("body", schema.Required),
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Pages")),
			schema.Select("side", []string{"left", "right"}, schema.Default("right"), schema.Label("Picture side"), schema.Help("Where the picture is on wide screens.")),
			schema.Link("link", schema.Label("Button")),
		},
	}
	Quotes = &schema.Block{
		Name: "testimonials", Preview: "/previews/testimonials.svg",
		Help: "What clients say: the first is set large, the others below it.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120), schema.Help("For screen readers and search engines; Warm and Calm show the quotation alone.")),
			schema.Relations("testimonials", "testimonials", schema.Help("Leave empty for the first three, in their order.")),
		},
	}
	Gallery = &schema.Block{
		Name: "gallery", Preview: "/previews/gallery.svg",
		Help: "Pictures with captions, such as recent work.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Max(120)),
			schema.Group("images", []*schema.Field{
				schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Work")),
				schema.Text("caption", schema.Max(160)),
			}, schema.MinItems(2), schema.MaxItems(12)),
		},
	}
	FAQ = &schema.Block{
		Name: "faq", Label: "Questions", Preview: "/previews/faq.svg",
		Help: "Questions and answers, each opening on a click.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Max(120)),
			schema.Group("items", []*schema.Field{
				schema.Text("question", schema.Required, schema.Max(200)),
				schema.LongText("answer", schema.Required, schema.Max(1200)),
			}, schema.MinItems(1), schema.MaxItems(20)),
		},
	}
	CTA = &schema.Block{
		Name: "cta", Label: "Call to action", Preview: "/previews/cta.svg",
		Help: "A band in the theme's colour with a heading and a button.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text", schema.Max(300)),
			schema.Link("link", schema.Label("Button"), schema.Required),
		},
	}
	Contact = &schema.Block{
		Name: "contact", Preview: "/previews/contact.svg",
		Help: "A form beside the address, phone, email and opening hours of Site settings. Build forms under Forms.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.LongText("text", schema.Max(400)),
			schema.Relation("form", "forms", schema.Required),
		},
	}
	Clients = &schema.Block{
		Name: "clients", Label: "Clients", Preview: "/previews/clients.svg",
		Help: "A row of client names, such as “Trusted by”.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(60), schema.Help("Before the names, such as “Trusted by”.")),
			schema.LongText("names", schema.Required, schema.Max(600), schema.Help("One name per line.")),
		},
	}
	People = &schema.Block{
		Name: "team", Preview: "/previews/team.svg",
		Help: "The people, with their portraits or initials and their roles.",
		Fields: []*schema.Field{
			schema.Text("eyebrow", schema.Label("Note above"), schema.Max(60)),
			schema.Text("heading", schema.Max(120)),
			schema.LongText("intro", schema.Max(300)),
			schema.Relations("members", "team", schema.Help("Leave empty for everyone, in their order.")),
		},
	}
)

// blocks are the blocks of the home page and of every page.
var blocks = []*schema.Block{Hero, Text, Features, ServiceList, Split, Quotes, Gallery, FAQ, CTA, Contact, Clients, People}

// Home is the home page: a single record built from blocks, at /. Drafts
// let an editor rework it and publish when it is ready.
var Home = &schema.Collection{
	Name:   "home",
	Icon:   "house",
	Label:  "Home page",
	Single: true,
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized,
			schema.Help("The page's name in the admin, and in search results when the search title is empty.")),
		schema.Blocks("sections", blocks, schema.PageLayout, schema.Localized, schema.MaxItems(30)),
	},
	SEO: &schema.SEO{Type: seo.TypeWebPage},
}

// Pages, such as About and Contact, are built from blocks an editor
// arranges. They form a tree (docs/trees.md): a page may sit under
// another and shows its breadcrumbs. Each is at its path from the root,
// such as /about, which a fallback route finds (routes/web.go).
var Pages = &schema.Collection{
	Name:     "pages",
	Icon:     "file-text",
	Singular: "Page",
	Drafts:   true,
	Tree:     true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized),
		schema.Slug("slug", "title", schema.Localized, schema.Sidebar,
			schema.Help("Used in the page's address, after the addresses of the pages above it. Leave empty to make one from the title.")),
		schema.Blocks("sections", blocks, schema.PageLayout, schema.Localized, schema.MaxItems(30)),
	},
	SEO: &schema.SEO{Type: seo.TypeWebPage},
}

// Services are what the business sells. Each has a page at
// /services/{slug}, and the services block lists them in their order.
var Services = &schema.Collection{
	Name:     "services",
	Icon:     "briefcase",
	Singular: "Service",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(120), schema.Localized, schema.Section("Content")),
		schema.Slug("slug", "title", schema.Unique, schema.Localized, schema.Section("Content"),
			schema.Help("Used in the service's address. Leave empty to make one from the title.")),
		schema.LongText("summary", schema.Required, schema.Max(240), schema.Localized, schema.Section("Content"),
			schema.Help("A sentence, in lists of services and in search results.")),
		schema.RichText("body", schema.AllowImages, schema.UploadFolder("Services"), schema.Localized, schema.Section("Content")),
		schema.LongText("includes", schema.Label("What is included"), schema.Max(800), schema.Localized, schema.Section("Content"),
			schema.Help("One item per line, listed beside the text.")),
		schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("Services"), schema.Section("Content"),
			schema.Help("Shown at the top of the service's page and when it is shared. Leave empty for the theme's drawing of its icon.")),
		schema.Select("icon", Icons, schema.Default("spark"), schema.Sidebar),
		schema.Text("price", schema.Max(60), schema.Localized, schema.Sidebar, schema.Help("Such as “From £2,400”. Leave empty to leave it out.")),
		schema.Text("duration", schema.Max(60), schema.Localized, schema.Sidebar, schema.Help("Such as “Four weeks”.")),
		schema.Integer("position", schema.Sidebar, schema.Help("Lists show services from the lowest number up.")),
		schema.Boolean("featured", schema.Sidebar, schema.Label("Set large"), schema.Help("Warm's grid of services shows it as the large card.")),
	},
	Columns: []string{"position", "price", "featured"},
	SEO:     &schema.SEO{Description: "summary", Image: "image", Type: seo.TypeWebPage},
}

// Team are the people of the business, shown by the team block.
var Team = &schema.Collection{
	Name:     "team",
	Icon:     "users-round",
	Label:    "Team",
	Singular: "Team member",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(120)),
		schema.Text("role", schema.Max(120), schema.Localized, schema.Help("Such as “Founder, design”.")),
		schema.LongText("bio", schema.Label("Biography"), schema.Max(600), schema.Localized),
		schema.Media("portrait", schema.Accept("image/*"), schema.UploadFolder("Team"), schema.Help("Leave empty to show the initials of the name.")),
		schema.Integer("position", schema.Sidebar, schema.Help("The team block shows people from the lowest number up.")),
	},
	Columns: []string{"role", "position"},
}

// Testimonials are what clients say, shown by the testimonials block.
var Testimonials = &schema.Collection{
	Name:     "testimonials",
	Icon:     "quote",
	Singular: "Testimonial",
	Fields: []*schema.Field{
		schema.LongText("quote", schema.Required, schema.Max(600), schema.Localized),
		schema.Text("name", schema.Required, schema.Max(120), schema.Help("Who said it.")),
		schema.Text("organisation", schema.Max(120), schema.Localized, schema.Help("Their role and business, such as “owner of Bakehouse”.")),
		schema.Integer("rating", schema.Sidebar, schema.Help("Stars out of five; leave empty to show none.")),
		schema.Relation("service", "services", schema.Sidebar, schema.Help("The service it is about; its page shows it.")),
		schema.Integer("position", schema.Sidebar, schema.Help("Lists show testimonials from the lowest number up.")),
	},
	Columns: []string{"organisation", "rating", "position"},
}

// site is the sidebar group of the collections that make up the site
// around the content.
const site = "Site"

// Pannier is installed in bootstrap.Options as a Laravel Go package.
var Pannier = pannier.MustNew(pannier.Config{
	// forms.Collection() lets editors build forms, such as the contact form
	// (ADR 0034), with a notification by email for each answer.
	// menus.Collection() is the navigation (ADR 0040): the header shows the
	// menu with the key "main", the footer the one with the key "footer".
	// redirects.Collection() keeps old addresses working (ADR 0033). Strings
	// are the templates' own words (strings.go).
	Collections: []*schema.Collection{
		Home, Pages, Services, Team, Testimonials,
		forms.Collection(forms.Localized).InGroup(site),
		menus.Collection(menus.Localized).InGroup(site),
		redirects.Collection().InGroup(site),
		Settings.InGroup(site),
		Strings.InGroup(site),
	},
	// The site is in English. To add a language, list it here: its pages
	// live under its code, such as /de/services/websites (routes/web.go),
	// the layout shows a language switcher and hreflang links, and a field
	// without a value in it reads the English one (docs/localisation.md).
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
	},
	// To show the labels above in the admin's other languages (ADR 0036),
	// run `go run . pannier:translations --lang de`, which writes
	// lang/de.json, embed lang/ and pass it as AdminTranslations.
	// Image sizes for the site. small, thumb, card and wide share one
	// shape (3:2), so a srcset of them lets the browser pick by width; on
	// phones partials/picture.html offers only small and thumb, which keeps
	// dense screens within the 300 KB page budget. square and square_2x are
	// team portraits; avatar is the logo.
	ImagePresets: []store.ImagePreset{
		{Name: "small", Width: 360, Height: 240, Quality: 70},
		{Name: "thumb", Width: 540, Height: 360, Quality: 60},
		{Name: "card", Width: 800, Height: 533, Quality: 66},
		{Name: "wide", Width: 1600, Height: 1067, Quality: 66},
		{Name: "avatar", Width: 120, Height: 120, Quality: 70},
		{Name: "square", Width: 200, Height: 200, Quality: 66},
		{Name: "square_2x", Width: 400, Height: 400, Quality: 60},
		{Name: "content", Width: 1200, Fit: store.FitWithin, Quality: 70},
	},
	// Where each record is on the site (ADR 0033): its _url, canonical and
	// hreflang links, and the sitemap.
	Site: pannier.Site{
		Routes: map[string]pannier.Route{
			"home":     {Path: "/", Description: PageDescription, Image: PageImage},
			"services": {Path: "/services/{slug}"},
			// A page suggests its description and share image from its
			// first blocks (seo.go).
			"pages": {Path: "{_path}", Description: PageDescription, Image: PageImage},
		},
	},
	// The demo content that `go run . pannier:seed` loads, from seed/.
	// Delete seed/ and this line once your own content is in.
	Seeds: []pannier.Seed{{Name: "studio", Files: seed.Files}},
	// Studio's own Home dashboard widget (widgets.go, ADR 0047).
	Widgets: Widgets,
})
