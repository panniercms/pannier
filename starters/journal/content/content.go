// Package content defines the Journal's collections and installs Pannier
// with them: site settings, authors, tags, articles and pages, in
// English. Change them to suit your site, then run
// `go run . pannier:migrate` and `go run . pannier:generate --go content/types_gen.go`.
package content

import (
	"context"
	"time"

	"go.laravel.com/date"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/sitestrings"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"

	"github.com/panniercms/pannier/starters/journal/seed"
)

// Themes are the looks the site can wear (docs/starters.md): each is a
// stylesheet in public/themes over the same templates, with its own font.
// The first is the default.
var Themes = []string{"bureau", "studio", "signal"}

// Settings is a single collection: the site's name, tagline, theme and
// links, edited in one record, and the pictures and links of the home
// page; the home page's words are site strings (Strings below). The
// navigation is a menu (Menus below). SiteSEO makes it hold the site's
// defaults for search engines too, in a card Pannier adds.
var Settings = &schema.Collection{
	Name:   "settings",
	Icon:   "sliders-horizontal",
	Label:  "Site settings",
	Single: true,
	Fields: []*schema.Field{
		schema.Text("site_name", schema.Required, schema.Max(120)),
		schema.Text("tagline", schema.Max(200), schema.Localized, schema.Help("A short line shown under the site name.")),
		schema.LongText("footer", schema.Max(500), schema.Localized, schema.Help("A sentence or two at the foot of every page.")),
		schema.Select("theme", Themes, schema.Default("bureau"), schema.Section("Look"),
			schema.Help("The site's look. Bureau has a split front page with numbers, topics and a timeline; Studio leads with a large photograph and a feed beside a sidebar; Signal is quiet and bright, with a grid of stories. Each has its own typeface, which the site serves itself.")),
		schema.Media("logo", schema.Accept("image/*"), schema.UploadFolder("Site"), schema.Section("Look"), schema.Help("Shown beside the site's name. Leave empty for the theme's own mark.")),
		schema.Color("brand_colour", schema.Section("Look"),
			schema.Help("Leave empty to use the theme's colour. In the light scheme buttons and bands take it, with black or white text on it, whichever reads better; links keep the theme's colour, which is checked for contrast.")),
		schema.URL("mastodon", schema.Label("Mastodon profile"), schema.Section("Links")),
		schema.URL("github", schema.Label("GitHub profile"), schema.Section("Links")),
		schema.Relations("home_picks", "articles", schema.Label("Start here"), schema.Section("Home page"),
			schema.Help("Four articles for new readers, shown large on Studio's home page. Leave empty to show the newest.")),
		schema.Media("home_why_image", schema.Label("Picture beside “why”"), schema.Accept("image/*"), schema.UploadFolder("Site"), schema.Section("Home page"),
			schema.Help("Bureau's home page shows it beside the list of reasons to read (the strings under Home page).")),
		schema.Link("home_why_link", schema.Label("Link under “why”"), schema.Section("Home page"),
			schema.Help("Where the button under the reasons leads, such as the About page.")),
		schema.Media("home_quote_image", schema.Label("Picture beside the quotation"), schema.Accept("image/*"), schema.UploadFolder("Site"), schema.Section("Home page"),
			schema.Help("A portrait of who said it. The quotation's words are site strings, under Home page.")),
		schema.Link("home_quote_link", schema.Label("Link under the quotation"), schema.Section("Home page"),
			schema.Help("The story behind the quotation.")),
	},
	SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo", SameAs: []string{"mastodon", "github"}},
}

// Authors write articles. Each has a page listing their articles.
var Authors = &schema.Collection{
	Name:     "authors",
	Icon:     "pen-line",
	Singular: "Author",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(120)),
		schema.Slug("slug", "name", schema.Unique, schema.Help("Used in the author's URL.")),
		schema.Media("photo", schema.Accept("image/*"), schema.UploadFolder("Authors")),
		schema.LongText("bio", schema.Label("Biography"), schema.Max(1000), schema.Localized),
		schema.URL("website"),
	},
}

// Tags group articles. Each has a page listing its articles.
var Tags = &schema.Collection{
	Name:     "tags",
	Icon:     "tags",
	Singular: "Tag",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(60), schema.Localized),
		schema.Slug("slug", "name", schema.Unique, schema.Help("Used in the tag's URL, the same in every language.")),
		schema.LongText("description", schema.Max(300), schema.Localized),
	},
}

// Articles have drafts: a save changes the working copy, and the site shows
// the published one. The text is written per language; the cover, date,
// author and tags are shared.
var Articles = &schema.Collection{
	Name:     "articles",
	Icon:     "newspaper",
	Singular: "Article",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized, schema.Section("Content")),
		schema.Slug("slug", "title", schema.Unique, schema.Localized, schema.Section("Content"),
			schema.Help("Used in the article's URL. Leave empty to make one from the title.")),
		schema.LongText("standfirst", schema.Max(300), schema.Localized, schema.Section("Content"),
			schema.Help("One or two sentences under the title, also used in lists and search results.")),
		schema.RichText("body", schema.AllowImages, schema.UploadFolder("Article images"), schema.Localized, schema.Section("Content")),
		schema.Media("cover", schema.Accept("image/*"), schema.UploadFolder("Covers"), schema.Section("Cover"), schema.Label("Image"),
			schema.Help("Shown at the top of the article, in lists and when it is shared. Set its focal point in the media library.")),
		schema.Text("cover_caption", schema.Label("Caption"), schema.Max(300), schema.Localized, schema.Section("Cover"),
			schema.Help("What the image shows, under it on the article.")),
		schema.Text("cover_credit", schema.Label("Credit"), schema.Max(200), schema.Section("Cover"),
			schema.Help("Who made the image, and its licence, such as \"NASA · Public domain\".")),
		schema.DateTime("date", schema.Indexed, schema.Sidebar, schema.Help("Shown on the article; leave empty to use when it was first published.")),
		schema.Relation("author", "authors", schema.Sidebar),
		schema.Relations("tags", "tags", schema.Sidebar),
		schema.Boolean("featured", schema.Sidebar, schema.Label("Lead article"),
			schema.Help("Shown large at the top of the home page. The newest lead article wins.")),
		schema.Integer("year", schema.Sidebar, schema.Label("Year of the story"),
			schema.Help("The year the story is about, such as 1843. Articles with one are placed on the home page's timeline, in Bureau.")),
	},
	Columns: []string{"author", "date", "featured"},
	// Social adds a title and description for shared links, for when a
	// post on a social network should read differently from a search
	// result. Type describes each article to search engines as a
	// BlogPosting (structured data, JSON-LD), dated by its date and
	// written by its author.
	SEO: &schema.SEO{Description: "standfirst", Image: "cover", Social: true,
		Type: seo.TypeBlogPosting, Published: "date", Author: "author"},
}

// The blocks a page is built from. Their pictures are in public/previews.
var (
	Hero = &schema.Block{
		Name: "hero", Preview: "/previews/hero.svg",
		Help: "A large heading with a short text and an image, for the top of a page.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text", schema.Max(400)),
			schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("Pages")),
		},
	}
	Text = &schema.Block{
		Name: "text", Preview: "/previews/text.svg",
		Help:   "Paragraphs, headings, lists and images.",
		Fields: []*schema.Field{schema.RichText("body", schema.Required, schema.AllowImages, schema.UploadFolder("Pages"))},
	}
	Image = &schema.Block{
		Name: "image", Preview: "/previews/image.svg",
		Help: "One image across the page, with a caption.",
		Fields: []*schema.Field{
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Pages")),
			schema.Text("caption", schema.Max(200)),
		},
	}
	Quote = &schema.Block{
		Name: "quote", Preview: "/previews/quote.svg",
		Help: "A quotation, set large, and who said it.",
		Fields: []*schema.Field{
			schema.LongText("text", schema.Required, schema.Max(600)),
			schema.Text("cite", schema.Label("Who said it"), schema.Max(120)),
		},
	}
	Gallery = &schema.Block{
		Name: "gallery", Preview: "/previews/gallery.svg",
		Help: "A grid of images with captions.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.Group("images", []*schema.Field{
				schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Gallery")),
				schema.Text("caption", schema.Max(200)),
			}, schema.MinItems(2), schema.MaxItems(12)),
		},
	}
	Featured = &schema.Block{
		Name: "featured", Label: "Featured articles", Preview: "/previews/featured.svg",
		Help: "A few articles, picked by hand.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.Relations("articles", "articles", schema.Required),
		},
	}
)

// FormSection shows a form on a page, such as the Contact page's (ADR
// 0034). Forms are built under Forms in the admin; the page view renders
// one with pannier::form, which works without JavaScript.
var FormSection = &schema.Block{
	Name: "form", Label: "Form",
	Help: "A form visitors fill in, such as a contact form. Build forms under Forms.",
	Fields: []*schema.Field{
		schema.Relation("form", "forms", schema.Required),
	},
}

// Pages, such as About, are built from blocks an editor arranges. They
// form a tree (docs/trees.md): a page may sit under another, as Privacy
// sits under About at /pages/about/privacy, and shows its breadcrumbs.
var Pages = &schema.Collection{
	Name:     "pages",
	Icon:     "file-text",
	Singular: "Page",
	Drafts:   true,
	Tree:     true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200), schema.Localized),
		schema.Slug("slug", "title", schema.Localized, schema.Sidebar,
			schema.Help("Used in the page's URL, after the addresses of the pages above it. Leave empty to make one from the title.")),
		schema.Blocks("sections", []*schema.Block{Hero, Text, Image, Quote, Gallery, Featured, FormSection}, schema.PageLayout,
			schema.Localized, schema.MaxItems(30)),
	},
	SEO: &schema.SEO{},
}

// Strings are what the templates themselves say, such as "Latest" or
// "Page 2 of 5" (ADR 0040): each is written here in English, which the
// site shows in every language until an editor writes it in the admin,
// under Site strings. A template shows one with {{str "latest"}}, filling in a placeholder with
// {{str "by_author" "author" .name}}; Go code with
// pannier.From(r).Site().String(r, "articles"). A string added here works
// at once, in every language; `go run . pannier:migrate` gives it its column.
var Strings = sitestrings.Collection(
	sitestrings.String("skip_to_content", "Skip to content", schema.Label("Skip link"), schema.Help("The first link on every page, for keyboard users."), schema.Section("Navigation")),
	sitestrings.String("menu", "Menu", schema.Section("Navigation"), schema.Help("The main menu's name for screen readers, and its button on phones.")),
	sitestrings.String("language", "Language", schema.Section("Navigation"), schema.Help("The name screen readers give the language switcher, and its heading in the footer.")),
	sitestrings.String("articles", "Articles", schema.Section("Navigation"), schema.Help("The title of the list of every article.")),
	sitestrings.String("topics", "Topics", schema.Section("Navigation"), schema.Help("The title of the list of topics (tags).")),
	sitestrings.String("authors", "Authors", schema.Section("Navigation"), schema.Help("The title of the list of authors.")),
	sitestrings.String("archive", "Archive", schema.Section("Navigation"), schema.Help("The title of the list of every article by month.")),
	sitestrings.String("search", "Search", schema.Section("Navigation"), schema.Help("The search page's title and its button.")),
	sitestrings.String("breadcrumb", "Breadcrumb", schema.Section("Navigation"), schema.Help("The name screen readers give the links to the pages above a page.")),
	sitestrings.String("latest", "Latest stories", schema.Section("Home page")),
	sitestrings.String("all_articles", "All articles", schema.Section("Home page")),
	sitestrings.String("lead_article", "Editor’s pick", schema.Section("Home page"), schema.Help("Above the lead article.")),
	sitestrings.String("browse_topics", "Browse by topic", schema.Section("Home page")),
	sitestrings.String("from_authors", "From our authors", schema.Section("Home page")),
	sitestrings.String("author_latest", "Latest:", schema.Section("Home page"), schema.Help("Before an author's newest article.")),
	sitestrings.String("hero_title", "The history of computing, one short story at a time", schema.Label("Heading at the top"), schema.Section("Home page"), schema.Help("The large heading at the top of the home page in Studio and Signal. Bureau shows the lead article there instead.")),
	sitestrings.String("hero_text", "Looms, engines, moths and Moon landings: short reads about the machines and the people behind them.", schema.Label("Text at the top"), schema.Section("Home page"), sitestrings.Long),
	sitestrings.String("start_reading", "Start reading", schema.Label("Start reading button"), schema.Section("Home page"), schema.Help("The button under the heading, to every article.")),
	sitestrings.String("read_story", "Read the story", schema.Label("Lead article button"), schema.Section("Home page"), schema.Help("The button to the lead article, in Bureau.")),
	sitestrings.String("sources_title", "Pictures from the public archives of", schema.Label("Above the archives"), schema.Section("Home page"), schema.Help("Above the names of the archives, in Bureau.")),
	sitestrings.String("sources", "NASA\nU.S. Navy\nNew York Public Library\nNational Archives\nWikimedia Commons", schema.Label("Archives"), schema.Section("Home page"), sitestrings.Long,
		schema.Help("The archives the pictures come from, one per line. The Image credits page lists each picture's source.")),
	sitestrings.String("stats_title", "In numbers", schema.Label("Numbers, for screen readers"), schema.Section("Home page"), schema.Help("The name screen readers give the band of numbers. The numbers are counted from the site's content.")),
	sitestrings.String("stat_articles", "stories", schema.Label("Articles, under the number"), schema.Section("Home page"), schema.Help("Under the number of articles.")),
	sitestrings.String("stat_articles_text", "{minutes} minutes of reading in all", schema.Label("Articles, below"), schema.Section("Home page"), schema.Help("{minutes} is how long they take to read, together.")),
	sitestrings.String("stat_topics", "topics", schema.Label("Topics, under the number"), schema.Section("Home page")),
	sitestrings.String("stat_topics_text", "from looms to lunar landings", schema.Label("Topics, below"), schema.Section("Home page")),
	sitestrings.String("stat_authors", "writers", schema.Label("Authors, under the number"), schema.Section("Home page")),
	sitestrings.String("stat_authors_text", "who were there", schema.Label("Authors, below"), schema.Section("Home page")),
	sitestrings.String("stat_years", "years covered", schema.Label("Years, under the number"), schema.Section("Home page"), schema.Help("Under the first and last of the articles' years.")),
	sitestrings.String("stat_years_text", "a century and a half of machines", schema.Label("Years, below"), schema.Section("Home page")),
	sitestrings.String("stat_languages", "languages", schema.Label("Languages, under the number"), schema.Section("Home page")),
	sitestrings.String("topics_eyebrow", "What we cover", schema.Label("Above the topics"), schema.Section("Home page")),
	sitestrings.String("topics_title", "{count} ways into the story", schema.Label("Topics heading"), schema.Section("Home page"), schema.Help("{count} is how many topics there are.")),
	sitestrings.String("topics_text", "Every story is filed under one or two topics. Start with the one you know least.", schema.Label("Topics text"), schema.Section("Home page"), sitestrings.Long),
	sitestrings.String("why_eyebrow", "Why short stories", schema.Label("Above “why”"), schema.Section("Home page")),
	sitestrings.String("why_title", "History you can finish on a coffee break", schema.Label("“Why” heading"), schema.Section("Home page")),
	sitestrings.String("why_text", "Each piece tells one story well: one machine, one person or one idea, with sources and pictures you can trust.", schema.Label("“Why” text"), schema.Section("Home page"), sitestrings.Long),
	sitestrings.String("why_points", "A few minutes each\nEvery picture credited and licensed\nFree to read\nNo ads and no tracking", schema.Label("Reasons"), schema.Section("Home page"), sitestrings.Long,
		schema.Help("The list of reasons, one per line.")),
	sitestrings.String("why_minutes", "minutes each", schema.Label("Reading times, on the picture"), schema.Section("Home page"), schema.Help("Under the shortest and longest reading times, on the picture.")),
	sitestrings.String("why_button", "About the journal", schema.Label("“Why” button"), schema.Section("Home page"), schema.Help("The button under the reasons; where it leads is in Site settings.")),
	sitestrings.String("latest_eyebrow", "Just published", schema.Label("Above the latest"), schema.Section("Home page")),
	sitestrings.String("latest_text", "New every Friday, newest first.", schema.Label("Latest text"), schema.Section("Home page")),
	sitestrings.String("timeline_eyebrow", "Timeline", schema.Label("Above the timeline"), schema.Section("Home page")),
	sitestrings.String("timeline_title", "From the loom to the Moon", schema.Label("Timeline heading"), schema.Section("Home page")),
	sitestrings.String("timeline_text", "The machines in our stories, in the order they arrived.", schema.Label("Timeline text"), schema.Section("Home page"), schema.Help("The timeline shows the articles that have a year.")),
	sitestrings.String("quote_eyebrow", "In her words", schema.Label("Above the quotation"), schema.Section("Home page")),
	sitestrings.String("quote_text", "The Analytical Engine has no pretensions whatever to originate anything. It can do whatever we know how to order it to perform.", schema.Label("Quotation"), schema.Section("Home page"), sitestrings.Long,
		schema.Help("A quotation, set large near the foot of Bureau's home page. Its picture and link are in Site settings.")),
	sitestrings.String("quote_who", "Ada Lovelace", schema.Label("Who said it"), schema.Section("Home page")),
	sitestrings.String("quote_source", "Notes on the Analytical Engine, 1843", schema.Label("Where it is from"), schema.Section("Home page")),
	sitestrings.String("quote_button", "Read the story behind the quote", schema.Label("Quotation link"), schema.Section("Home page")),
	sitestrings.String("picks_eyebrow", "New here?", schema.Label("Above “Start here”"), schema.Section("Home page"), schema.Help("Above the articles picked in Site settings, in Studio.")),
	sitestrings.String("picks_title", "Start here", schema.Label("“Start here” heading"), schema.Section("Home page")),
	sitestrings.String("picks_text", "Four stories to begin with.", schema.Label("“Start here” text"), schema.Section("Home page")),
	sitestrings.String("featured_eyebrow", "Featured", schema.Label("Above the grid"), schema.Section("Home page"), schema.Help("Above the grid of stories, in Signal.")),
	sitestrings.String("featured_title", "Stories worth your five minutes", schema.Label("Grid heading"), schema.Section("Home page")),
	sitestrings.String("log_title", "Every story, newest first", schema.Label("List heading"), schema.Section("Home page"), schema.Help("Above the list of older stories, in Signal.")),
	sitestrings.String("about_eyebrow", "About the journal", schema.Label("Above “about”"), schema.Section("Sidebar"), schema.Help("Studio's sidebar, beside the home page's feed.")),
	sitestrings.String("about_text", "{count} writers, one question: how did we teach machines to think with us?", schema.Label("About the magazine"), schema.Section("Sidebar"), sitestrings.Long, schema.Help("{count} is how many authors there are.")),
	sitestrings.String("about_link", "Meet the authors", schema.Label("Link to the authors"), schema.Section("Sidebar")),
	sitestrings.String("newest", "Newest", schema.Label("Newest"), schema.Section("Sidebar"), schema.Help("Above the newest articles, in the sidebar.")),
	sitestrings.String("weekly", "A new story every Friday", schema.Label("Top bar"), schema.Section("Navigation"), schema.Help("In the bar over the header, in Bureau and Studio.")),
	sitestrings.String("subscribe", "Subscribe", schema.Label("Subscribe button"), schema.Section("Newsletter"), schema.Help("The header's button to the newsletter box.")),
	sitestrings.String("newsletter_eyebrow", "The Friday letter", schema.Label("Above the newsletter"), schema.Section("Newsletter")),
	sitestrings.String("newsletter_title", "One short story a week", schema.Section("Newsletter"), schema.Help("The heading of the newsletter box on the home page and under articles.")),
	sitestrings.String("newsletter_text", "A new piece from the history of computing every Friday. No tracking; unsubscribe in one click.", schema.Section("Newsletter"), sitestrings.Long),
	sitestrings.String("on_this_page", "On this page", schema.Label("On this page"), schema.Section("Articles"), schema.Help("Above the links to an article's headings, in Bureau and Signal.")),
	sitestrings.String("by_author", "By {author}", schema.Label("Byline"), schema.Section("Articles"), schema.Help("{author} is the author's name.")),
	sitestrings.String("reading_time", "{minutes} min read", schema.Section("Articles"), schema.Help("{minutes} is about how long the article takes to read.")),
	sitestrings.String("tags", "Filed under", schema.Section("Articles"), schema.Help("The name screen readers give an article's topics.")),
	sitestrings.String("about_author", "About the author", schema.Section("Articles"), schema.Help("Above the author's box under an article.")),
	sitestrings.String("more_from", "More from {author}", schema.Section("Articles"), schema.Help("{author} is the author's name.")),
	sitestrings.String("related", "Related articles", schema.Section("Articles")),
	sitestrings.String("prev_next", "Previous and next articles", schema.Section("Articles"), schema.Help("The name screen readers give the links to the next and previous articles.")),
	sitestrings.String("untranslated_notice", "This article has not been translated yet, so it is shown in English.", schema.Label("Untranslated article"), schema.Section("Articles"), sitestrings.Long,
		schema.Help("Shown above an article that has no text in the page's language yet.")),
	sitestrings.String("draft", "Draft", schema.Section("Articles"), schema.Help("Marks an article that is not published, in a preview.")),
	sitestrings.String("preview_notice", "Preview: this page shows the working copy, which may not be published yet.", schema.Section("Articles"), sitestrings.Long),
	sitestrings.String("articles_intro", "Every piece we have published, newest first. Pick a topic to narrow the list.", schema.Section("Lists"), sitestrings.Long),
	sitestrings.String("all_topics", "All", schema.Section("Lists"), schema.Help("The first of the topic links over a list, for every article.")),
	sitestrings.String("topic", "Topic", schema.Section("Lists"), schema.Help("Above a topic's name, on its page.")),
	sitestrings.String("tag_title", "Articles about {tag}", schema.Label("Topic page title"), schema.Section("Lists"), schema.Help("The title search engines and tabs show for a topic's page. {tag} is the topic.")),
	sitestrings.String("topics_intro", "Every subject we write about.", schema.Section("Lists")),
	sitestrings.String("archive_intro", "Every article we have published, by month.", schema.Section("Lists")),
	sitestrings.String("article_count", "{count} articles", schema.Section("Lists"), schema.Help("How many articles a topic or an author has, when it is not one.")),
	sitestrings.String("article_count_one", "{count} article", schema.Section("Lists"), schema.Help("The same, when it is one.")),
	sitestrings.String("showing", "Showing {from}–{to} of {total}", schema.Section("Lists"), schema.Help("Over a list of articles.")),
	sitestrings.String("no_articles", "No articles here yet.", schema.Label("Empty list"), schema.Section("Lists")),
	sitestrings.String("newer", "Newer", schema.Section("Lists")),
	sitestrings.String("older", "Older", schema.Section("Lists")),
	sitestrings.String("pages", "Pages", schema.Section("Lists"), schema.Help("The name screen readers give the links to other pages of a list.")),
	sitestrings.String("page_n", "Page {page}", schema.Section("Lists"), schema.Help("The name screen readers give the link to a page of a list.")),
	sitestrings.String("page_of", "Page {page} of {pages}", schema.Label("Page number"), schema.Section("Lists"), schema.Help("{page} is the page shown, {pages} how many there are.")),
	sitestrings.String("author", "Author", schema.Section("Authors"), schema.Help("Above an author's name, on their page.")),
	sitestrings.String("authors_intro", "The people who write for {site}.", schema.Section("Authors"), schema.Help("{site} is the site's name.")),
	sitestrings.String("author_articles", "Articles by {author}", schema.Section("Authors")),
	sitestrings.String("writes_about", "Writes about", schema.Section("Authors")),
	sitestrings.String("author_feed", "{author}’s articles as a feed", schema.Section("Authors")),
	sitestrings.String("author_website", "Website", schema.Label("Author's website"), schema.Section("Authors"), schema.Help("The link to an author's website, on their page.")),
	sitestrings.String("search_label", "Search articles", schema.Section("Search"), schema.Help("The label of the search box.")),
	sitestrings.String("search_placeholder", "Search stories, people, machines…", schema.Label("Hint in the search box"), schema.Section("Search"), schema.Help("The hint inside the search box, before anything is typed.")),
	sitestrings.String("search_intro", "Search the titles and summaries of every article.", schema.Section("Search")),
	sitestrings.String("search_results", "Results for “{query}”", schema.Section("Search"), schema.Help("{query} is what the visitor searched for.")),
	sitestrings.String("search_none", "Nothing matches “{query}”. Try another word, or browse a topic.", schema.Section("Search"), sitestrings.Long),
	sitestrings.String("topic_feed", "{topic} as a feed", schema.Section("Lists"), schema.Help("The link to a topic's feed. {topic} is the topic.")),
	sitestrings.String("feed", "RSS feed", schema.Section("Footer")),
	sitestrings.String("feed_title", "{site}: articles", schema.Section("Footer"), schema.Help("The feed's title in feed readers. {site} is the site's name.")),
	sitestrings.String("read", "Read", schema.Section("Footer"), schema.Help("The heading of the footer's links to articles and topics.")),
	sitestrings.String("magazine", "The magazine", schema.Section("Footer"), schema.Help("The heading of the footer menu, and the footer's name for screen readers.")),
	sitestrings.String("follow", "Follow", schema.Section("Footer")),
	sitestrings.String("copyright", "© {year} {site}.", schema.Section("Footer"), schema.Help("{year} is this year, {site} the site's name.")),
	sitestrings.String("made_with", "Made with Pannier.", schema.Label("Credit"), schema.Section("Footer")),
	sitestrings.String("not_found_title", "Page not found", schema.Label("Title"), schema.Section("Page not found")),
	sitestrings.String("not_found_text", "There is nothing at this address. It may have moved, or it may not be published yet. Search the magazine or start from a topic.", schema.Label("Text"), schema.Section("Page not found"), sitestrings.Long),
	sitestrings.String("not_found_home", "Back to the front page", schema.Label("Link home"), schema.Section("Page not found")),
)

// dateArticles gives a new article the current time as its date when it has
// none, so lists can sort by date. Editors may change it.
var dateArticles = pannier.Hook{
	Name: "date new articles", Collection: "articles", Ops: []version.Op{version.Created},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		if e.Values["date"] == nil {
			e.Values["date"] = date.Now(ctx).UTC().Format(time.RFC3339)
		}
		return nil
	},
}

// site is the sidebar group of the collections that make up the site
// around the writing.
const site = "Site"

// Pannier is installed in bootstrap.Options as a Laravel Go package.
var Pannier = pannier.MustNew(pannier.Config{
	// redirects.Collection() is the site's redirects (ADR 0033): editors add
	// them in the admin, and publishing a page at a new address adds one
	// from the old address, so links and search results keep working.
	// menus.Collection() is the site's navigation (ADR 0040): the layout shows
	// the menu with the key "main". It is localized, so a language added
	// to Locales gets its own list of entries; an entry for a page without
	// a label shows the page's title, and leaves the menu while the page is
	// unpublished. Strings (above) are the templates' own words.
	// forms.Collection() lets editors build forms, such as the Contact page's
	// (ADR 0034); each language has its own labels, and publishing checks
	// that they ask the same questions.
	//
	// The admin's sidebar lists them in this order, in two groups: the
	// writing under Content, and what makes up the site around it under
	// Site (Group, or InGroup for a collection Pannier gives).
	Collections: []*schema.Collection{
		// Each group in alphabetical order of its English labels.
		Articles, Authors, Pages, Tags,
		forms.Collection(forms.Localized).InGroup(site),
		menus.Collection(menus.Localized).InGroup(site),
		redirects.Collection().InGroup(site),
		Settings.InGroup(site),
		Strings.InGroup(site),
	},
	// The site is in English. To add a language, list it here: its pages
	// live under its code, such as /de/articles (routes/web.go), the
	// layout shows a language switcher and hreflang links, and a field
	// without a value in it reads the English one (docs/localisation.md).
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
	},
	// To show the labels above in the admin's other languages (ADR 0036),
	// run `go run . pannier:translations --lang de`, which writes
	// lang/de.json, embed lang/ and pass it as AdminTranslations.
	// Image sizes for the site, cropped round each image's focal point
	// where both sides are given. small, thumb, card and wide share one
	// shape (3:2), so a srcset of them lets the browser pick by screen
	// width; on phones partials/picture.html offers only small and thumb,
	// which keeps 2× and 3× screens within the 300 KB page budget. avatar is
	// for small portraits and thumbnails; square and square_2x for the
	// author's page. portrait and portrait_lg (3:4) are for tall pictures:
	// Bureau's lead and quotation, Studio's picks; backdrop is Studio's
	// hero on phones, under a dark scrim, so it can be rougher. A lower
	// JPEG quality for the larger sizes keeps them light: they are seen on
	// dense screens, where artefacts are tiny.
	ImagePresets: []store.ImagePreset{
		{Name: "small", Width: 360, Height: 240, Quality: 70},
		{Name: "thumb", Width: 540, Height: 360, Quality: 52},
		{Name: "card", Width: 800, Height: 533, Quality: 66},
		{Name: "wide", Width: 1600, Height: 1067, Quality: 66},
		{Name: "avatar", Width: 120, Height: 120, Quality: 70},
		{Name: "square", Width: 200, Height: 200, Quality: 62},
		{Name: "square_2x", Width: 330, Height: 330, Quality: 60},
		{Name: "content", Width: 1200, Fit: store.FitWithin, Quality: 70},
		{Name: "portrait", Width: 360, Height: 480, Quality: 62},
		{Name: "portrait_lg", Width: 480, Height: 640, Quality: 40},
		{Name: "backdrop", Width: 360, Height: 540, Quality: 40},
	},
	// Where each record is on the site (ADR 0033): its _url, canonical and
	// hreflang links, and the sitemap. The site is this application, at
	// APP_URL.
	Site: pannier.Site{
		Routes: map[string]pannier.Route{
			"articles": {Path: "/articles/{slug}"},
			"tags":     {Path: "/tags/{slug}"},
			"authors":  {Path: "/authors/{slug}"},
			// A page suggests its description and share image from its
			// first blocks (seo.go), shown under the empty fields in the
			// admin's Search engines card with "Use suggestion".
			"pages": {Path: "/pages{_path}", Description: PageDescription, Image: PageImage},
		},
		Pages: SitePages, // the home page and the lists (pages.go)
	},
	Hooks: []pannier.Hook{dateArticles},
	// The demo content that `go run . pannier:seed` loads, from seed/.
	// Delete seed/ and this line once your own content is in.
	Seeds: []pannier.Seed{{Name: "journal", Files: seed.Files}},
	// The Journal's own Home dashboard widget (widgets.go, ADR 0047).
	Widgets: Widgets,
})
