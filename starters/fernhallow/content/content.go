// Package content defines Fernhallow House's collections and installs Pannier
// with them: the rooms and their bookings, the home page, pages, site
// settings and the site's own words, in English. Change them to suit your
// guesthouse, then run `go run . pannier:migrate` and `make types`.
//
// Rooms are content: each has a page, drafts and search details. Bookings
// are data (ADR 0050, docs/applications.md in Pannier's repository): no
// drafts or publishing, a history that records who changed which fields and
// when but not the guests' details, a reference from a sequence, and rules
// checked in each write's transaction (bookings.go).
package content

import (
	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/lang"
	"github.com/panniercms/pannier/starters/fernhallow/seed"
)

// Settings is a single collection: the guesthouse's name, where it is, how
// to reach it and the notes the booking pages show, edited in one record.
// SiteSEO makes it hold the site's defaults for search engines too, in a
// card Pannier adds.
var Settings = &schema.Collection{
	Name:   "settings",
	Icon:   "sliders-horizontal",
	Label:  "Site settings",
	Single: true,
	Fields: []*schema.Field{
		schema.Text("site_name", schema.Required, schema.Max(120)),
		schema.Text("place", schema.Max(80), schema.Help("Under the name in the header, in small capitals, such as “Combe Ashley · Devon”.")),
		schema.Text("tagline", schema.Max(200), schema.Help("What the house is, in a line: in search results and the footer.")),
		schema.LongText("footer", schema.Max(300), schema.Help("A sentence at the foot of every page.")),
		schema.Email("email", schema.Section("Contact"), schema.Help("Shown in the footer and in the confirmation email, for guests' questions.")),
		schema.Text("phone", schema.Max(40), schema.Section("Contact")),
		schema.LongText("address", schema.Max(300), schema.Section("Contact"), schema.Help("The street address, on two or three lines.")),
		schema.Text("check_in_from", schema.Max(40), schema.Label("Check-in from"), schema.Section("Stays"), schema.Help("Such as “3pm”, in the booking summary and the confirmation email.")),
		schema.Text("check_out_by", schema.Max(40), schema.Label("Check-out by"), schema.Section("Stays")),
		schema.LongText("cancellation", schema.Label("Cancellation note"), schema.Max(300), schema.Section("Stays"),
			schema.Help("Under the summary of a stay while booking, and in the confirmation email.")),
		schema.Text("breakfast", schema.Label("Breakfast note"), schema.Max(80), schema.Section("Stays"),
			schema.Help("A line in the summary of a stay, such as “Breakfast included”.")),
	},
	SiteSEO: &schema.SiteSEO{Name: "site_name"},
}

// Home is the home page: a single record with drafts, so an editor can
// rework it and publish when it is ready.
var Home = &schema.Collection{
	Name:   "home",
	Icon:   "layout-template",
	Label:  "Home page",
	Single: true,
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Help("The page's name in the admin, and in search results when the search title is empty.")),
		schema.Text("kicker", schema.Label("Note above"), schema.Max(80), schema.Section("Welcome"), schema.Help("A short line above the heading, in small capitals.")),
		schema.Text("heading", schema.Required, schema.Max(120), schema.Section("Welcome")),
		schema.Text("emphasis", schema.Max(60), schema.Section("Welcome"), schema.Help("Words of the heading to set in italics, such as “river Ashe”.")),
		schema.LongText("text", schema.Max(400), schema.Section("Welcome")),
		schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("House"), schema.Section("Welcome"), schema.Help("The house, beside the heading.")),
		schema.Text("rooms_heading", schema.Max(120), schema.Section("Rooms"), schema.Help("Above the rooms on the home page.")),
		schema.LongText("rooms_text", schema.Max(300), schema.Section("Rooms")),
		schema.Text("around_heading", schema.Max(120), schema.Section("Around the house"), schema.Help("Above the cards below.")),
		schema.Group("around", []*schema.Field{
			schema.Text("title", schema.Required, schema.Max(80)),
			schema.LongText("text", schema.Max(200)),
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("House")),
			schema.Link("link"),
		}, schema.Label("Cards"), schema.Section("Around the house"), schema.MaxItems(3), schema.Help("Three cards with a photograph each, at the foot of the home page and of the booking pages.")),
	},
	SEO: &schema.SEO{Description: "text", Image: "image", Type: seo.TypeWebPage},
}

// Pages are the house's other pages, such as Breakfast, The village and
// Privacy, each at /<slug>, which the fallback route finds (routes/web.go).
var Pages = &schema.Collection{
	Name:     "pages",
	Icon:     "file-text",
	Singular: "Page",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.Slug("slug", "title", schema.Unique, schema.Sidebar, schema.Help("The page's address after the site's, such as “breakfast”. Leave empty to make one from the title.")),
		schema.LongText("intro", schema.Max(300), schema.Help("A sentence or two under the title, and in search results.")),
		schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("Pages"), schema.Help("Shown beside the introduction.")),
		schema.RichText("body", schema.AllowImages, schema.UploadFolder("Pages")),
	},
	Columns: []string{"slug"},
	SEO:     &schema.SEO{Description: "intro", Image: "image", Type: seo.TypeWebPage},
}

// site is the sidebar group of the collections that make up the site
// around the content, as in the other starters.
const site = "Site"

// bookingsGroup is the sidebar group of the rooms and their bookings.
const bookingsGroup = "Bookings"

// Pannier is installed in bootstrap.Options as a Laravel Go package.
var Pannier = pannier.MustNew(pannier.Config{
	// menus.Collection() is the navigation (ADR 0040): the header shows the
	// menu with the key "main", the footer the one with the key "footer".
	// redirects.Collection() keeps old addresses working (ADR 0033). Strings
	// are the templates' own words (strings.go).
	Collections: []*schema.Collection{
		Home, Pages,
		Rooms.InGroup(bookingsGroup),
		Bookings.InGroup(bookingsGroup),
		menus.Collection().InGroup(site),
		redirects.Collection().InGroup(site),
		Settings.InGroup(site),
		Strings.InGroup(site),
	},
	// The site is in English only.
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
	},
	// The admin's labels for the bookings' statuses, such as "Checked in"
	// (lang/en.json).
	AdminTranslations: lang.Files,
	// Hooks fill in a booking's total from the room's rate (bookings.go).
	Hooks: Hooks,
	// Check in, Check out, Cancel booking, Resend confirmation and Refund
	// deposit, the bookings' record actions (actions.go).
	Actions: Actions,
	// Held bookings and their deposit, through the pretend payment
	// provider (holds.go): Pannier creates the payments' tables and the
	// workflow tables, registers each hold's process, which Settings →
	// Jobs shows, its scheduled tasks and the provider's webhook.
	Payments: Payments,
	// Image sizes for the site. small, thumb, card and wide share one
	// shape (3:2), so a srcset of them lets the browser pick by width; on
	// phones partials/picture.html offers only small and thumb, which
	// keeps dense screens within the 300 KB page budget. square is a room's
	// thumbnail in the summary of a stay.
	ImagePresets: []store.ImagePreset{
		{Name: "small", Width: 360, Height: 240, Quality: 66},
		{Name: "thumb", Width: 540, Height: 360, Quality: 60},
		{Name: "card", Width: 800, Height: 533, Quality: 62},
		{Name: "wide", Width: 1280, Height: 853, Quality: 60},
		{Name: "square", Width: 160, Height: 160, Quality: 66},
		{Name: "content", Width: 1200, Fit: store.FitWithin, Quality: 66},
	},
	// Where each record is on the site (ADR 0033): its _url, canonical
	// link and the sitemap. Bookings have no page.
	Site: pannier.Site{
		Routes: map[string]pannier.Route{
			"home":  {Path: "/"},
			"rooms": {Path: "/rooms/{slug}"},
			"pages": {Path: "/{slug}"},
		},
	},
	// The demo content that `go run . pannier:seed` loads, from seed/.
	// Delete seed/ and this line once your own content is in.
	Seeds: []pannier.Seed{{Name: "fernhallow", Files: seed.Files}},
})
