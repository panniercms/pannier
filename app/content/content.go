// Package content defines the application's collections and installs
// Pannier with them. Replace the sample blog with your own collections.
package content

import (
	"slices"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/agents"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/sitestrings"
	"github.com/panniercms/pannier/store"

	"app/lang"
)

// Authors write articles.
var Authors = &schema.Collection{
	Name:     "authors",
	Icon:     "users-round",
	Singular: "Author",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(120)),
		schema.Email("email", schema.Unique, schema.Private, schema.Half),
		schema.URL("website", schema.Half),
		schema.LongText("bio", schema.Label("Biography")),
		schema.Date("born"),
		// A multi-select (ADR 0041) with many options: a combobox with
		// chips in the admin. Its options are values; their labels are
		// translated in lang/<tag>.json ("authors.expertise.option.go").
		schema.Select("expertise", []string{
			"go", "typescript", "databases", "security", "accessibility",
			"design", "writing", "translation", "photography", "video",
		}, schema.Many, schema.MaxItems(5), schema.Help("What they write about most, up to five.")),
		// A reverse field (ADR 0041): the articles whose author is this
		// one, newest first. Read-only and never stored; the editor shows
		// it as a card with "See all" and "New article with this author".
		schema.Reverse("articles", "articles", "author", schema.ReverseSort("-date")),
	},
}

// Tags group articles.
var Tags = &schema.Collection{
	Name:     "tags",
	Icon:     "tags",
	Singular: "Tag",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Unique, schema.Max(60)),
		schema.Color("colour"),
		// The articles tagged with this tag, in the locale read (the tags
		// field is localized), newest first (ADR 0041).
		schema.Reverse("articles", "articles", "tags", schema.ReverseSort("-date")),
	},
}

// Articles are the sample collection: a title, a slug made from it, a rich
// text body, a publication date, an author, a list of tags and who they
// are for (a multi-select). They have
// drafts: saves stay off the site until an editor publishes them. The
// title, slug, body and tags are localized: each holds a value per locale,
// and the other fields are shared. A tag is a word in one language, so the
// French article links to French tags, which list French articles; one
// not tagged in French shows its English tags.
//
// SEO makes them pages for search engines (ADR 0033, docs/seo.md): Pannier
// adds the seo_* fields this collection does not declare, and works out
// each article's _seo when it is read, with the start of the body as the
// description and the cover as the share image when none is written. The
// search title and description were written by hand before SEO existed;
// Pannier keeps them as declared.
//
// Section, Sidebar, Collapsed and Tab lay out the admin's editor only: the
// text in the Content tab, the image in a Media tab, the date, author and
// tags beside the tabs, and the search engine fields in a tab of their own
// (ADR 0041) as "+" buttons until someone fills them in.
var Articles = &schema.Collection{
	Name:     "articles",
	Icon:     "newspaper",
	Singular: "Article",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized),
		schema.Slug("slug", "title", schema.Unique, schema.Localized,
			schema.Help("Used in the article's URL. Leave empty to make one from the title.")),
		schema.Media("cover", schema.Accept("image/*"), schema.UploadFolder("Covers"), schema.Tab("Media"), schema.Section("Cover"), schema.Label("Image"),
			schema.Help("Shown at the top of the article and when it is shared.")),
		schema.RichText("body", schema.AllowImages, schema.Localized),
		// Shown, and kept, only while the audience includes beginners.
		schema.LongText("before_you_start", schema.Max(300), schema.Localized,
			schema.When(schema.Eq("audience", "beginners")),
			schema.Help("What a beginner should know or install first.")),
		// Each language has its own list of callouts (ADR 0029): filling a
		// translation from English copies them with their keys.
		schema.Blocks("callouts", []*schema.Block{Callout}, schema.Localized, schema.Collapsed, schema.MaxItems(5),
			schema.Help("Short notes set apart from the text, such as a tip or a warning.")),
		schema.DateTime("date", schema.RenamedFrom("published_at"), schema.Label("Date"), schema.Sidebar,
			schema.Help("Shown on the article; leave empty to use when it was first published.")),
		schema.Relation("author", "authors", schema.Sidebar),
		schema.Relations("tags", "tags", schema.Localized, schema.Sidebar),
		// A multi-select (ADR 0041) with a few options: checkboxes.
		schema.Select("audience", []string{"beginners", "developers", "designers", "editors"}, schema.Many, schema.Sidebar,
			schema.Help("Who the article is written for.")),
		schema.Text("seo_title", schema.Label("Search title"), schema.Max(70), schema.Section("Search engines"), schema.Collapsed,
			schema.Help("Shown as the link in search results. Leave empty to use the title.")),
		schema.LongText("seo_description", schema.Label("Search description"), schema.Max(160), schema.Section("Search engines"), schema.Collapsed,
			schema.Help("A sentence or two shown under the link in search results.")),
	},
	// Type describes each article to search engines as an Article
	// (structured data, JSON-LD), dated by its date and written by its
	// author.
	SEO: &schema.SEO{Description: "body", Image: "cover", Type: seo.TypeArticle, Published: "date", Author: "author"},
}

// Callout is a short note beside an article's text, such as a tip.
var Callout = &schema.Block{
	Name: "callout",
	Help: "A short note set apart from the text.",
	Fields: []*schema.Field{
		schema.Text("heading", schema.Max(80)),
		schema.LongText("text", schema.Required, schema.Max(500)),
	},
}

// Settings is a single collection: the site's name, logo and links, kept in
// one record that the admin opens directly. SiteSEO makes it hold the
// site's defaults for search engines too, in a card Pannier adds.
//
// The announcement's text and link are only used while "Show an
// announcement" is ticked (schema.When, ADR 0041): the editor shows them
// then, the text is required then, and unticking it clears both on save,
// so the site shows the announcement whenever it has text.
var Settings = &schema.Collection{
	Name:   "settings",
	Icon:   "sliders-horizontal",
	Label:  "Site settings",
	Single: true,
	Fields: []*schema.Field{
		schema.Text("site_name", schema.Required, schema.Max(120)),
		schema.Text("tagline", schema.Max(200), schema.Help("A short line shown under the site name.")),
		schema.Media("logo", schema.Accept("image/*")),
		schema.Color("brand_colour", schema.Help("Used for links and buttons on the site.")),
		schema.Boolean("announcement_on", schema.Label("Show an announcement"), schema.Section("Announcement")),
		schema.Text("announcement", schema.Required, schema.Max(160), schema.Section("Announcement"),
			schema.When(schema.Eq("announcement_on", true)), schema.Help("One line shown at the top of every page.")),
		// A link (ADR 0040): a page or article, which follows it when its
		// slug changes and disappears while it is not published, or an
		// address. It was a URL field; pannier:migrate converted the stored
		// addresses.
		schema.Link("announcement_link", schema.Label("Link"), schema.Section("Announcement"),
			schema.When(schema.Eq("announcement_on", true)), schema.Help("Where the announcement leads, if anywhere.")),
		schema.URL("mastodon", schema.Label("Mastodon profile"), schema.Half),
		schema.URL("github", schema.Label("GitHub profile"), schema.Half),
	},
	SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo", SameAs: []string{"mastodon", "github"}},
}

// The block types a page is built from. A block is declared once and could
// be used in other blocks fields too.
var (
	Hero = &schema.Block{
		Name: "hero",
		// Previews are files in the app's public/ directory, which Laravel Go
		// serves from the site root.
		Preview: "/previews/hero.svg",
		Help:    "A large heading with a short text and an image, for the top of a page.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text"),
			schema.Media("image", schema.Accept("image/*")),
			// A button under the text: its link is required once it has a
			// label (ADR 0041). The link (ADR 0040) points at a page, an
			// article, an address or a file; it was a URL field, whose
			// addresses pannier:migrate converted.
			schema.Text("button_label", schema.Max(40), schema.Half),
			schema.Link("button_link", schema.RequiredWhen(schema.NotNull("button_label"))),
		},
	}
	TextSection = &schema.Block{
		Name:    "text",
		Preview: "/previews/text.svg",
		Help:    "Paragraphs, headings and lists.",
		Fields:  []*schema.Field{schema.RichText("body", schema.Required)},
	}
	Gallery = &schema.Block{
		Name:    "gallery",
		Preview: "/previews/gallery.svg",
		Help:    "A row of images with captions.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.Group("images", []*schema.Field{
				schema.Media("image", schema.Required, schema.Accept("image/*")),
				schema.Text("caption", schema.Max(200)),
			}, schema.MinItems(2), schema.MaxItems(12)),
		},
	}
	Featured = &schema.Block{
		Name:    "featured",
		Label:   "Featured articles",
		Preview: "/previews/featured.svg",
		Help:    "A few articles, picked by hand.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.Relations("articles", "articles", schema.Required),
		},
	}
)

// FormSection shows a form of forms.Collection() on a page, such as a contact
// form (ADR 0034). The page's view renders it with pannier::form.
var FormSection = &schema.Block{
	Name:  "form",
	Label: "Form",
	Help:  "A form visitors fill in, such as a contact form. Build forms under Forms.",
	Fields: []*schema.Field{
		schema.Relation("form", "forms", schema.Required),
	},
}

// Pages are built from sections, each one of the block types above, and
// end with an optional FAQ: a repeatable group of questions and answers.
// They are a tree (ADR 0040): a page may sit under another, its address
// made of its parents' slugs and its own (/pages/about/team), and slugs
// need only differ among pages with the same parent.
var Pages = &schema.Collection{
	Name:     "pages",
	Icon:     "file-text",
	Singular: "Page",
	Drafts:   true,
	Tree:     true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.Slug("slug", "title", schema.Sidebar, schema.Help("Used in the page's URL, after its parent's. Leave empty to make one from the title.")),
		schema.Blocks("sections", []*schema.Block{Hero, TextSection, Gallery, Featured, FormSection}, schema.PageLayout, schema.MaxItems(30)),
		schema.Group("faq", []*schema.Field{
			schema.Text("question", schema.Required, schema.Max(200)),
			schema.RichText("answer", schema.Required),
		}, schema.Label("FAQ"), schema.MaxItems(20)),
	},
	SEO: &schema.SEO{},
}

// Strings are what the templates themselves say (ADR 0040), with the
// English the site shows until an editor writes them in the admin, under
// Site strings; the sample content gives them in French, German and
// Spanish. A template shows
// one with {{str "all_articles"}}, and fills in a placeholder with
// {{str "by_author" "author" .Name}}; Go code calls
// pannier.From(r).Site().String(r, "articles").
var Strings = sitestrings.Collection(
	sitestrings.String("articles", "Articles", schema.Help("The articles page's title, and its link in the menu.")),
	sitestrings.String("tagged", "Articles tagged {tag}", schema.Label("Tag page title"), schema.Help("{tag} is the tag's name.")),
	sitestrings.String("all_articles", "All articles"),
	sitestrings.String("by_author", "By {author}", schema.Label("Byline"), schema.Help("{author} is the author's name.")),
	sitestrings.String("not_dated", "Not dated yet", schema.Help("Shown, in a preview, for an article that has neither a date nor a publication.")),
	sitestrings.String("no_articles", "No articles yet.", schema.Label("Empty list")),
	sitestrings.String("no_tagged_articles", "No articles with this tag yet.", schema.Label("Empty tag")),
	sitestrings.String("newer", "Newer articles"),
	sitestrings.String("older", "Older articles"),
	sitestrings.String("page_of", "Page {page} of {pages}", schema.Label("Page number"), schema.Help("{page} is the page shown, {pages} how many there are.")),
	sitestrings.String("pages", "Pages", schema.Help("The name screen readers give the links to newer and older pages.")),
	sitestrings.String("site_menu", "Site", schema.Label("Menu name"), schema.Help("The name screen readers give the main menu.")),
	sitestrings.String("questions", "Questions", schema.Help("The heading of a page's FAQ.")),
	sitestrings.String("preview_notice", "Preview: this page shows the working copy, which may not be published yet.", sitestrings.Long),
	sitestrings.String("credit", "Written, versioned and published with Pannier.", schema.Help("The line at the foot of every page.")),
)

// Announcements are short notices, such as a closure or an event, which
// go through a review before they are published (ADR 0031, phase 3b). The
// workflow is data, not code: set it up in the admin's Workflows tool, or
// with pannier:workflows set --file. The admin's browser tests set one up.
var Announcements = &schema.Collection{
	Name:     "announcements",
	Icon:     "megaphone",
	Singular: "Announcement",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.LongText("message", schema.Max(2000)),
	},
}

// Pannier is installed in bootstrap.Options as a Laravel Go package.
var Pannier = pannier.MustNew(pannier.Config{
	// redirects.Collection() is the site's redirects (ADR 0033): editors add
	// them in the admin, and publishing an article or page at a new
	// address adds one from the old address. menus.Collection() is the site's
	// navigation (ADR 0040): the layout renders the menu with the key
	// "main", and an entry whose page is not published stays off the site.
	// Strings (above) are the templates' own words. forms.Collection() lets
	// editors build forms, such as a contact form, which a page shows with
	// a form section (ADR 0034).
	//
	// The admin's sidebar lists the writing under Content and the rest,
	// which makes up the site around it, under Site (Group, or InGroup for
	// a collection Pannier gives).
	Collections: []*schema.Collection{
		Authors, Tags, Articles, Pages, Announcements,
		// A guesthouse's rooms and reservations, a data collection
		// (guesthouse.go, ADR 0050), under their own heading.
		Rooms, Reservations,
		Settings.InGroup("Site"), redirects.Collection().InGroup("Site"), menus.Collection().InGroup("Site"),
		Strings.InGroup("Site"), forms.Collection().InGroup("Site"),
	},
	// The languages content is written in. English is the default, which
	// every record has; a French, German or Spanish field without a value
	// reads the English one.
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "fr", Label: "Français"},
		{Code: "de", Label: "Deutsch"},
		{Code: "es", Label: "Español"},
	},
	// The labels above in the admin's other languages (ADR 0036): French,
	// German and Spanish in lang/fr.json, de.json and es.json. An editor
	// whose admin is in French sees "Articles" and "Titre"; a label a file
	// lacks shows as written here.
	AdminTranslations: lang.Files,
	// Image sizes for the site: an article card, cropped round each image's
	// focal point, and twice that for high-density screens; and images in
	// an article's text, at most 1200 pixels wide.
	ImagePresets: []store.ImagePreset{
		{Name: "card", Width: 800, Height: 450},
		{Name: "card_2x", Width: 1600, Height: 900},
		{Name: "content", Width: 1200, Fit: store.FitWithin},
	},
	// Where each record is on the site (ADR 0033), which gives articles and
	// pages their _url, canonical and hreflang links. The site is this
	// application, at APP_URL; French, German and Spanish pages live under
	// /fr, /de and /es.
	Site: pannier.Site{
		Routes: map[string]pannier.Route{
			"articles": {Path: "/articles/{slug}"},
			// A page's whole path in the tree: /pages/about/team.
			"pages": {Path: "/pages{_path}"},
		},
	},
	// Forms may ask visitors to pass Cloudflare Turnstile (ADR 0034): the
	// keys come from TURNSTILE_SITE_KEY and TURNSTILE_SECRET, and without
	// them no form shows a captcha. A form asks for it with its Captcha box.
	Forms: forms.Config{Captcha: captcha()},
	// Tools for AI agents (ADR 0039): an MCP server at /mcp and
	// `go run . pannier:mcp` over stdio, for agent tokens made under
	// Account. Agents save drafts unless their token may publish. See
	// docs/agents.md.
	Agents: &agents.Config{},
	// The site's own rules on top of the roles (rules.go, ADR 0043): they
	// only ever restrict what the roles allow.
	Authorization: func(roles access.Authorizer) access.Authorizer { return SiteRules{roles} },
	// The application's own Home dashboard widgets (widgets.go, ADR 0047).
	Widgets: Widgets,
	// Record actions on reservations (bookings.go, ADR 0050), and the hooks
	// that fill in a reservation's nights and scan the files visitors send
	// with forms when CLAMD_ADDRESS names a ClamAV daemon (clamav.go).
	Actions: ReservationActions,
	Hooks:   append(slices.Clone(ReservationHooks), ClamAVHook),
	// A workflow (background.go, ADR 0050 section 6): Pannier creates
	// Laravel Go's workflow tables for it.
	BackgroundWorkflows: Workflows,
})
