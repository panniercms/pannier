package content

import (
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Home is the home page: a welcome over a photograph, with the dates to
// book, then the sections an editor arranges. A single record with drafts,
// so it can be reworked and published when it is ready.
var Home = &schema.Collection{
	Name:   "home",
	Icon:   "layout-template",
	Label:  "Home page",
	Single: true,
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized, schema.Help("The page's name in the admin, and in search results when the search title is empty.")),
		schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("House"), schema.Section("Welcome"), schema.Help("Across the whole screen, behind the words: a wide photograph, 1600 pixels or more, with a quiet left side.")),
		schema.Text("kicker", schema.Label("Note above"), schema.Max(80), schema.Localized, schema.Section("Welcome"), schema.Help("A short line above the heading, such as what guests rate the house.")),
		schema.Text("heading", schema.Required, schema.Max(80), schema.Localized, schema.Section("Welcome")),
		schema.LongText("text", schema.Max(240), schema.Localized, schema.Section("Welcome")),
		sections(),
	},
	SEO: &schema.SEO{Description: "text", Image: "image", Type: seo.TypeWebPage},
}

// RoomsHome is the list of rooms at /rooms: a single record too, so its
// words, and what comes before and after the rooms, are an editor's.
var RoomsHome = &schema.Collection{
	Name:   "rooms_page",
	Icon:   "library-big",
	Label:  "Rooms page",
	Single: true,
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(120), schema.Localized),
		schema.LongText("intro", schema.Max(300), schema.Localized, schema.Help("A sentence or two under the title, and in search results.")),
		sections(),
	},
	SEO: &schema.SEO{Description: "intro", Type: seo.TypeWebPage},
}

// Pages are the house's other pages, such as Breakfast, The village and
// Privacy, each at its slug in the page's language: /breakfast,
// /fr/petit-dejeuner, /de/fruehstueck (the fallback route, routes/web.go).
var Pages = &schema.Collection{
	Name:     "pages",
	Icon:     "file-text",
	Singular: "Page",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized),
		schema.Slug("slug", "title", schema.Unique, schema.Localized, schema.Sidebar, schema.Help("The page's address after the site's, such as “breakfast”. Leave empty to make one from the title.")),
		schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("Pages"), schema.Section("Top"), schema.Help("Across the screen, behind the title. Without one the title stands alone.")),
		schema.LongText("intro", schema.Max(300), schema.Localized, schema.Section("Top"), schema.Help("A sentence or two under the title, and in search results.")),
		sections(),
	},
	Columns: []string{"slug"},
	SEO:     &schema.SEO{Description: "intro", Image: "image", Type: seo.TypeWebPage},
}
