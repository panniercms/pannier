package feature_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/starters/journal/content"
	"github.com/panniercms/pannier/starters/journal/tests"
	"github.com/panniercms/pannier/store"
)

// homes are what each theme's home page shows of the demo content, beside
// what every theme's does.
var homes = map[string][]string{
	"bureau": {"<h1 id=\"hero-title\">Notes on the Analytical Engine</h1>", "Pictures from the public archives of", "New York Public Library",
		`<span class="stat-n">10</span>`, `<span class="stat-n">1804–1969</span>`, "6 ways into the story", "History you can finish on a coffee break",
		"From the loom to the Moon", `<span class="tl-year">1804</span>`, `<span class="tl-year">1969</span>`, "The Analytical Engine has no pretensions whatever", `class="nl-strip" id="newsletter"`, `class="cta-banner" id="newsletter-2"`},
	"studio": {"The history of computing, one short story at a time", "Start here", "What we learned from a moth", `class="sidebar"`, "3 writers, one question", `class="nl-strip" id="newsletter"`, `class="nl-pre" id="newsletter-2"`},
	"signal": {"The history of computing, one short story at a time", "Stories worth your five minutes", `class="bento"`, "Browse by topic", "Every story, newest first", "From our authors", `class="nl-card"`},
}

// useTheme sets the theme in Site settings, as an editor does.
func useTheme(t *testing.T, client *laraveltest.Client, theme string) {
	t.Helper()
	ctx := client.Context()
	settings := pannier.From(ctx).System("Feature test").Collection("settings")
	record, err := pannier.From(ctx).System("Feature test").Single("settings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Update(ctx, record["id"].(string), map[string]any{"theme": theme}); err != nil {
		t.Fatal(err)
	}
}

// Every page of the site answers, from the demo content, in every theme.
func TestEveryPageAnswers(t *testing.T) {
	client := tests.Seeded(t)
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		t.Run(theme, func(t *testing.T) {
			everyPage(t, client, theme)
		})
	}
}

func everyPage(t *testing.T, client *laraveltest.Client, theme string) {
	pages := []struct {
		path string
		want []string
	}{
		{"/", append([]string{"Loom &amp; Lever", "Notes on the Analytical Engine", "Latest", "Editor’s pick", "One short story a week", `name="email"`,
			`href="/themes/` + theme + `.css?v=`}, homes[theme]...)},
		{"/articles", []string{"The loom that read cards", "Building the Difference Engine", "Showing 1–9 of 10", `aria-label="Page 2"`, `rel="next"`}},
		{"/articles?page=2", []string{"Showing 10–10 of 10", `rel="prev"`}},
		{"/articles/notes-on-the-analytical-engine", []string{
			"<h1>Notes on the Analytical Engine</h1>", "By Ada Lovelace", "min read", "About the author",
			"Related articles", `rel="next"`, "Daderot (photograph) · CC0",
			`<link rel="canonical" href="http://example.com/articles/notes-on-the-analytical-engine">`,
		}},
		{"/tags/machines", []string{"<title>Articles about Machines · Loom &amp; Lever</title>", "<h1>Machines</h1>", "The loom that read cards", `href="/tags/machines/feed.xml"`}},
		{"/tags", []string{"<h1>Topics</h1>", "6 articles", "1 article<"}},
		{"/authors", []string{"<h1>Authors</h1>", "Ada Lovelace", "Grace Hopper", "Charles Babbage"}},
		{"/authors/ada-lovelace", []string{"<h1>Ada Lovelace</h1>", "Notes on the Analytical Engine", "Writes about", `href="/authors/ada-lovelace/feed.xml"`}},
		{"/archive", []string{"<h1>Archive</h1>", "<h2>2026</h2>", "December", "Notes on the Analytical Engine"}},
		{"/search", []string{"<h1>Search</h1>", `name="q"`, `<meta name="robots" content="noindex`}},
		{"/search?q=engine", []string{"Results for “engine”", "Building the Difference Engine", "Notes on the Analytical Engine"}},
		{"/search?q=Babbage", []string{"The loom that read cards"}}, // in its standfirst only
		{"/search?q=zzzz", []string{"Nothing matches “zzzz”"}},
		{"/pages/about", []string{"Small pieces of a long story", "Start here", "The six women who programmed ENIAC"}},
		{"/pages/contact", []string{"<h1>Contact</h1>", "Write to us", `class="pannier-form"`, "Send message"}},
		{"/pages/newsletter", []string{"<h1>Newsletter</h1>", "Every Friday", "Subscribe"}},
		{"/pages/about/privacy", []string{"<h1>Privacy</h1>", `<nav aria-label="Breadcrumb"><ol><li><a href="http://example.com/pages/about">About</a></li><li><a href="http://example.com/pages/about/privacy" aria-current="page">Privacy</a></li></ol></nav>`}},
		{"/pages/about/image-credits", []string{"<h1>Image credits</h1>", "Alfred Edward Chalon"}},
	}
	for _, p := range pages {
		t.Run(p.path, func(t *testing.T) {
			res := client.Get(p.path).AssertOK()
			for _, want := range p.want {
				res.AssertSee(want)
			}
			res.AssertSee(`<body class="theme-` + theme + `"`).AssertSee(`<html lang="en">`)
		})
	}
}

// The navigation is the menu with the key "main" (ADR 0040): the About
// entry has no label, so it shows the page's title, and follows the page
// when its address changes. The page being
// shown is marked for assistive technology, and on an article, its section.
func TestTheMenu(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/pages/about").AssertOK().
		AssertSee(`<nav class="primary" aria-label="Menu">`).
		AssertSee(`<a href="/articles">Articles</a>`).
		AssertSee(`<a href="http://example.com/pages/about" aria-current="page">About</a>`)
	client.Get("/articles/the-harvard-mark-i-a-calculator-fifty-one-feet-long").AssertOK().
		AssertSee(`<a href="/articles" class="active">Articles</a>`)

	ctx := client.Context()
	pages := pannier.From(ctx).System("Feature test").Collection("pages")
	about, err := pages.Where("slug", pannier.Eq, "about").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pages.Update(ctx, about["id"].(string), map[string]any{"slug": "who-we-are", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertSee(`<a href="http://example.com/pages/who-we-are">About</a>`)
	// Unpublished, the page leaves the menu until it is back.
	if _, err := pages.Unpublish(ctx, about["id"].(string)); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertSee(">Articles</a>").AssertDontSee(">About</a>")
}

// What the templates say are site strings (ADR 0040): English from Go
// until an editor writes it, and a change in the admin shows on the next
// page.
func TestTheSiteStringsAreEditable(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/").AssertOK().AssertSee(`<a class="skip" href="#main">Skip to content</a>`).AssertSee("Made with Pannier.")

	ctx := client.Context()
	system := pannier.From(ctx).System("Feature test")
	record, err := system.Single("strings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	strs := system.Collection("strings")
	if _, err := strs.Update(ctx, record["id"].(string), map[string]any{"latest": "Newest"}); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertSee(">Newest</h2>")
}

// The site is in one language: no language switcher, no hreflang links,
// and nothing under a language's code.
func TestTheSiteIsInOneLanguage(t *testing.T) {
	client := tests.Seeded(t)
	for _, path := range []string{"/", "/articles/notes-on-the-analytical-engine", "/pages/about"} {
		client.Get(path).AssertOK().AssertSee(`<html lang="en">`).
			AssertDontSee("hreflang").AssertDontSee(`class="langs"`).AssertDontSee(`class="lang lang--pill`)
	}
	for _, path := range []string{"/el", "/el/articles", "/en/articles"} {
		client.Get(path).AssertStatus(http.StatusNotFound)
	}
}

// Drafts, scheduled articles and unknown addresses get the site's 404
// page.
func TestWhatIsNotPublishedIsNotFound(t *testing.T) {
	client := tests.Seeded(t)
	for _, path := range []string{
		"/articles/a-short-history-of-the-compiler",                  // a draft
		"/articles/gears-from-a-shipwreck-the-antikythera-mechanism", // scheduled
		"/articles/no-such-article",
		"/articles/Not-A-Slug",
		"/nowhere",
	} {
		client.Get(path).AssertStatus(http.StatusNotFound).AssertSee("Page not found")
	}
	client.Get("/articles").AssertDontSee("A short history of the compiler")
}

// A page published at a new address redirects from the old one (ADR
// 0033), and a page marked gone shows the 404 page with
// the status 410.
func TestRedirects(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	pages := pannier.From(ctx).System("Feature test").Collection("pages")
	about, err := pages.Where("slug", pannier.Eq, "about").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pages.Update(ctx, about["id"].(string), map[string]any{"slug": "who-we-are", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.WithoutRedirects().Get("/pages/about").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "http://example.com/pages/who-we-are")
	client.Get("/pages/who-we-are").AssertOK().AssertSee("Small pieces of a long story")

	if _, err := pannier.From(ctx).System("Feature test").Collection("redirects").Create(ctx, map[string]any{"from": "/old-shop", "status": "410"}); err != nil {
		t.Fatal(err)
	}
	client.Get("/old-shop").AssertStatus(http.StatusGone).AssertSee("Page not found")
}

// The feeds, the sitemap and robots.txt are served.
func TestFeedsAndSitemaps(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/feed.xml").AssertOK().AssertHeader("Content-Type", "application/atom+xml; charset=utf-8").
		AssertSee("<title>Notes on the Analytical Engine</title>")
	client.Get("/robots.txt").AssertOK().AssertSee("User-agent: *")
	client.Get("/sitemap.xml").AssertOK().AssertSee("http://example.com/sitemaps/articles.xml")
	client.Get("/sitemaps/articles.xml").AssertOK().AssertSee("http://example.com/articles/notes-on-the-analytical-engine").
		AssertDontSee("hreflang")
	// So are the pages that are not records (content/pages.go).
	client.Get("/sitemaps/site-pages.xml").AssertOK().AssertSee("<loc>http://example.com/</loc>").
		AssertSee("<loc>http://example.com/articles</loc>").AssertSee("<loc>http://example.com/archive</loc>").
		AssertDontSee("/search")
	// A topic's and an author's own feeds.
	client.Get("/tags/space/feed.xml").AssertOK().AssertSee("<title>Loom &amp; Lever: Space</title>").
		AssertSee("<title>The computer that flew to the Moon</title>").AssertDontSee("<title>The loom that read cards</title>")
	client.Get("/authors/charles-babbage/feed.xml").AssertOK().AssertSee("<title>Building the Difference Engine</title>").
		AssertDontSee("<title>Notes on the Analytical Engine</title>")
	client.Get("/tags/nothing/feed.xml").AssertStatus(http.StatusNotFound)
}

// Each theme's stylesheets are in public/themes, served before the 404
// route: the rules every theme shares and the theme's own (ADR 0037's note
// on the three themes accepts more than its 15 KB for them). A page loads
// those two and preloads the theme's font, served from public/fonts with
// its licence, and nothing from another site.
func TestEachThemeLoadsItsOwnStylesheetAndFont(t *testing.T) {
	client := tests.Seeded(t)
	fonts := map[string][]string{
		"bureau": {"manrope-var.woff2"},
		"studio": {"geologica-var.woff2"},
		"signal": {"inter-latin.woff2"},
	}
	licences := map[string]string{"bureau": "manrope-OFL.txt", "studio": "geologica-OFL.txt", "signal": "inter-OFL.txt"}
	base := client.Get("/themes/base.css").AssertOK().Body
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		css := client.Get("/themes/" + theme + ".css").AssertOK().Body
		if n := len(base) + len(css); n > 48_000 {
			t.Errorf("%s: base.css and %s.css are %d bytes; keep them under 48 KB", theme, theme, n)
		}
		for _, sheet := range []string{base, css} {
			if strings.Contains(sheet, "@import") || regexp.MustCompile(`url\((https?:)?//`).MatchString(sheet) {
				t.Errorf("%s: a stylesheet loads files from another site", theme)
			}
		}
		for _, f := range fonts[theme] {
			if !strings.Contains(css, "url(../fonts/"+f+")") {
				t.Errorf("%s.css does not use %s", theme, f)
			}
			if n := len(client.Get("/fonts/" + f).AssertOK().Body); n > 70_000 {
				t.Errorf("%s is %d bytes; keep a theme's font under 70 KB", f, n)
			}
		}
		client.Get("/fonts/" + licences[theme]).AssertOK().AssertSee("SIL Open Font License, Version 1.1")
		home := client.Get("/").AssertOK().
			AssertSee(`<link rel="stylesheet" href="/themes/base.css?v=`).
			AssertSee(`<link rel="stylesheet" href="/themes/` + theme + `.css?v=`).
			AssertSee(`<link rel="preload" href="/fonts/` + fonts[theme][0] + `" as="font" type="font/woff2" crossorigin>`)
		for other, files := range fonts {
			if other != theme {
				home.AssertDontSee(`/themes/` + other + `.css`).AssertDontSee(files[0])
			}
		}
	}
	// A theme Site settings do not know falls back to the default.
	client.Get("/?theme=nope").AssertSee(`<body class="theme-signal"`)
}

// While developing, ?theme= shows a page in another theme, for
// screenshots; it is not kept in links, and a site that is live ignores it.
func TestThemePreviewParameter(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/?theme=studio").AssertOK().AssertSee(`<body class="theme-studio"`)
}

// A live site ignores ?theme=. (A test of its own: each test has one
// database transaction.)
func TestThemePreviewParameterIsIgnoredWhenLive(t *testing.T) {
	client := tests.Seeded(t, laraveltest.Env(map[string]string{"APP_ENV": "staging"}))
	client.Get("/?theme=studio").AssertOK().AssertSee(`<body class="theme-bureau"`)
}

// The home page's numbers are counted from the content, its words are
// site strings and its pictures and links Site settings, so an editor
// changes them in the admin.
func TestTheHomePageIsDrivenByContent(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	system := pannier.From(ctx).System("Feature test")
	client.Get("/").AssertOK().
		AssertSee(`<span class="stat-n">10</span><span class="stat-l">stories</span>`).
		AssertSee(`<span class="stat-n">6</span><span class="stat-l">topics</span>`).
		AssertSee(`<span class="stat-n">3</span><span class="stat-l">writers</span>`).
		AssertSee("Read the story behind the quote").
		AssertSee(`href="http://example.com/pages/about">About the journal</a>`).
		AssertDontSee("40 countries")
	record, err := system.Single("strings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := system.Collection("strings").Update(ctx, record["id"].(string), map[string]any{
		"quote_text": "Science is organized knowledge.", "why_points": "One\n\nTwo", "sources": "NASA",
	}); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertSee("“Science is organized knowledge.”").
		AssertSee(">One</li>").AssertSee(">Two</li>").AssertSee("<ul><li>NASA</li></ul>")
	// An article's year places it on the timeline.
	articles := system.Collection("articles")
	moth, err := articles.Where("slug", pannier.Eq, "what-we-learned-from-a-moth").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := articles.Update(ctx, moth["id"].(string), map[string]any{"year": 1970, "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertSee(`<span class="stat-n">1804–1970</span>`).AssertSee(`<span class="tl-year">1970</span>`)
}

// An article's headings get ids, which its "On this page" links lead to.
func TestArticlesLinkToTheirHeadings(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertSee(`<h2 id="note-g">Note G</h2>`).AssertSee(`<a href="#note-g">Note G</a>`).AssertSee("On this page")
}

// The Image credits page names every demo image's author and source, as
// seed/media/media.json gives them.
func TestTheCreditsPageNamesEveryImage(t *testing.T) {
	client := tests.Seeded(t)
	data, err := os.ReadFile("../../seed/media/media.json")
	if err != nil {
		t.Fatal(err)
	}
	var media []struct{ File, Source, Author string }
	if err := json.Unmarshal(data, &media); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/pages/about/image-credits"} {
		body := html.UnescapeString(client.Get(path).AssertOK().Body)
		// Markdown links take brackets in an address percent-encoded.
		body = strings.NewReplacer("%28", "(", "%29", ")").Replace(body)
		for _, m := range media {
			if !strings.Contains(body, m.Author) || !strings.Contains(body, m.Source) {
				t.Errorf("%s does not credit %s (%s, %s)", path, m.File, m.Author, m.Source)
			}
		}
	}
}

// The newsletter is a form of forms.Collection(): a visitor signs up from the
// home page, without JavaScript, and comes back to it with the thanks.
func TestSigningUpForTheNewsletter(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/").AssertOK().AssertSee(`action="/forms/newsletter"`)
	browser := client.From("/").WithoutRedirects()
	browser.Post("/forms/newsletter", url.Values{"_form": {"pannier-form-newsletter"}, "email": {"nope"}}).AssertRedirect("/")
	browser.Get("/").AssertOK().AssertSee("There is a problem")
	browser.Post("/forms/newsletter", url.Values{"_form": {"pannier-form-newsletter"}, "email": {"reader@example.com"}}).AssertRedirect("/")
	browser.Get("/").AssertOK().AssertSee("The next story arrives on Friday.")
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
}

// Studio's home page shows the newsletter twice, under the hero and at
// the foot, as Bureau's does: each box has its own ids, and its own errors
// and thanks.
func TestTwoNewsletterBoxesOnOnePage(t *testing.T) {
	client := tests.Seeded(t)
	useTheme(t, client, "studio")
	boxes := func(html string) (top, foot string) {
		t.Helper()
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(`\sid="([^"]*)"`).FindAllStringSubmatch(html, -1) {
			if seen[m[1]] {
				t.Fatalf("the id %q is on the page twice", m[1])
			}
			seen[m[1]] = true
		}
		top, foot, ok := strings.Cut(html, `id="newsletter-2"`)
		if !ok || !strings.Contains(top, `id="newsletter"`) {
			t.Fatalf("the home page lacks its two newsletter boxes:\n%s", html)
		}
		return top, foot
	}
	top, foot := boxes(client.Get("/").AssertOK().Body)
	if !strings.Contains(top, `value="pannier-form-newsletter"`) || !strings.Contains(foot, `value="pannier-form-newsletter--2"`) {
		t.Fatalf("the boxes do not name their own forms")
	}

	browser := client.From("/").WithoutRedirects()
	browser.Post("/forms/newsletter", url.Values{"_form": {"pannier-form-newsletter--2"}, "email": {"nope"}}).AssertRedirect("/")
	top, foot = boxes(browser.Get("/").AssertOK().Body)
	if strings.Contains(top, "There is a problem") || strings.Contains(top, `value="nope"`) {
		t.Error("the box under the hero shows the foot's errors")
	}
	if !strings.Contains(foot, "There is a problem") || !strings.Contains(foot, `value="nope"`) {
		t.Error("the box at the foot lacks its errors")
	}

	browser.Post("/forms/newsletter", url.Values{"_form": {"pannier-form-newsletter--2"}, "email": {"reader@example.com"}}).AssertRedirect("/")
	top, foot = boxes(browser.Get("/").AssertOK().Body)
	if strings.Contains(top, "The next story arrives on Friday.") || !strings.Contains(foot, "The next story arrives on Friday.") {
		t.Error("the thanks is not in the box at the foot alone")
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
}

// Seeding again changes nothing: the second run writes no versions.
func TestSeedingAgainWritesNothing(t *testing.T) {
	client := tests.Seeded(t)
	before, err := db.Table("pannier_versions").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:seed journal").AssertSuccessful()
	after, err := db.Table("pannier_versions").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("seeding again wrote %d versions", after-before)
	}
	// --fresh deletes everything the seed made, pages under pages too, and
	// loads it again.
	client.Command("pannier:seed journal --fresh --force").AssertSuccessful().AssertOutputMissing("is kept")
	client.Get("/pages/about/privacy").AssertOK()
}

// The Go types in content/types_gen.go match the collections. After
// changing a collection, run `go run . pannier:generate --go content/types_gen.go`.
func TestTheGoTypesAreUpToDate(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:generate --go ../../content/types_gen.go --check").AssertSuccessful()
}

// The site has one form, with or without a trailing slash
// (Site.TrailingSlash), and every link and canonical address is in it, so
// no link costs a visitor a 301. The form is read from a page's _url, so
// the test holds in either mode. The home page is at /, as the routes
// have it; files (a path whose last segment has a dot) have one form.
func TestHomeLinksMatchTheRoutes(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	article, err := pannier.From(ctx).Site().Collection("articles").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	address, _ := article["_url"].(string)
	slash := strings.HasSuffix(address, "/")
	for _, path := range []string{"/", "/articles", "/nowhere"} {
		res := client.Get(path)
		for _, m := range regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(res.Body, -1) {
			p, ok := internal(m[1])
			bare := strings.Split(p, "?")[0]
			last := bare[strings.LastIndex(bare, "/")+1:]
			if !ok || bare == "/" || strings.Contains(last, ".") || strings.HasPrefix(bare, "/storage/") || strings.HasPrefix(bare, "/api/") {
				continue
			}
			if strings.HasSuffix(bare, "/") != slash {
				t.Errorf("%s links to %s, which is not in the site's form (%s)", path, m[1], address)
			}
		}
	}
	client.Get("/").AssertSee(`<link rel="canonical" href="http://example.com/">`)
}

// In the admin's preview column, the article and page views mark their
// fields for click-to-edit (ADR 0032, phase 2); visitors get no marks.
func TestClickToEditMarksInThePreviewFrame(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	page, err := sys.Collection("pages").Where("slug", pannier.Eq, "about").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	article, err := sys.Collection("articles").Where("slug", pannier.Eq, "notes-on-the-analytical-engine").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pageURL, _ := page["_url"].(string)
	pagePath := pageURL
	if u, err := url.Parse(pageURL); err == nil {
		pagePath = u.Path
	}
	client.Get(pagePath).AssertOK().AssertDontSee("data-pannier=")

	client.Command("pannier:user mark@example.com --name Mark --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "mark@example.com", "password": "long-enough-password"})
	for _, c := range []struct {
		collection, id, path string
		want                 []string
	}{
		{"pages", page["id"].(string), pagePath, []string{`data-pannier="pages:` + page["id"].(string) + `#sections.`}},
		{"articles", article["id"].(string), "/articles/notes-on-the-analytical-engine", []string{
			`<h1 data-pannier="articles:` + article["id"].(string) + `#title">`,
			`data-pannier="articles:` + article["id"].(string) + `#body"`,
			`data-pannier="authors:`,
		}},
	} {
		token, _ := client.PostJSON("/admin/collections/"+c.collection+"/"+c.id+"/preview", map[string]any{}).AssertOK().JSON[map[string]any]()["token"].(string)
		client.Get("/pannier/preview?token=" + url.QueryEscape(token) + "&path=" + url.QueryEscape(c.path)).AssertOK()
		framed := client.WithHeader("Sec-Fetch-Dest", "iframe").Get(c.path).AssertOK()
		for _, w := range c.want {
			framed.AssertSee(w)
		}
		// The same draft view in a tab has no marks.
		client.Get(c.path).AssertOK().AssertDontSee("data-pannier=")
	}
}

// A page has no one field to fall back to, so its route suggests its
// description and share image from its first blocks (content/seo.go): the
// About page's search description and share image are its hero's.
func TestPagesSuggestTheirDescriptionAndImage(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/pages/about").AssertOK().
		AssertSee(`<meta name="description" content="Loom &amp; Lever tells the history of computing one machine, one person and one idea at a time.">`).
		AssertSee(`<meta property="og:image" content="`)
}

// Search engines read what each page is from its structured data
// (JSON-LD, ADR 0033): an article is a BlogPosting by its author, an
// author's page a ProfilePage about a Person, and the home page the
// WebSite and the Organization behind it. Every address in it is absolute.
func TestPagesDescribeThemselvesAsStructuredData(t *testing.T) {
	client := tests.Seeded(t)
	ld := func(path string) map[string]any {
		t.Helper()
		body := client.Get(path).AssertOK().Body
		m := regexp.MustCompile(`<script type="application/ld\+json">(.*?)</script>`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s has no structured data", path)
		}
		// JSON, not HTML: no entities, and typographic quotes written as
		// they are.
		if regexp.MustCompile(`&(?:amp|lt|gt|quot|#[0-9]+|#x[0-9a-fA-F]+);|\\u20[0-9a-f]{2}`).MatchString(m[1]) {
			t.Errorf("%s: text escaped for HTML or twice in %s", path, m[1])
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(m[1]), &doc); err != nil {
			t.Fatalf("%s: %v in %s", path, err, m[1])
		}
		if doc["@context"] != "https://schema.org" {
			t.Fatalf("%s: %v", path, doc)
		}
		for _, u := range regexp.MustCompile(`"(?:url|image|logo|@id|item)":\s*"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
			if !strings.HasPrefix(u[1], "http://") && !strings.HasPrefix(u[1], "https://") {
				t.Errorf("%s: %q is not absolute", path, u[1])
			}
		}
		return doc
	}

	article := ld("/articles/notes-on-the-analytical-engine")
	author, _ := article["author"].(map[string]any)
	if article["@type"] != "BlogPosting" || article["headline"] != "Notes on the Analytical Engine" ||
		article["url"] != "http://example.com/articles/notes-on-the-analytical-engine" || article["inLanguage"] != "en" ||
		author["name"] != "Ada Lovelace" || author["url"] != "http://example.com/authors/ada-lovelace" || article["image"] == nil {
		t.Errorf("article: %v", article)
	}
	for _, key := range []string{"datePublished", "dateModified"} {
		if _, err := time.Parse(time.RFC3339, fmt.Sprint(article[key])); err != nil {
			t.Errorf("article %s: %v", key, err)
		}
	}

	profile := ld("/authors/ada-lovelace")
	person, _ := profile["mainEntity"].(map[string]any)
	if profile["@type"] != "ProfilePage" || person["@type"] != "Person" || person["name"] != "Ada Lovelace" || person["image"] == nil ||
		profile["inLanguage"] != "en" || person["url"] != "http://example.com/authors/ada-lovelace" {
		t.Errorf("author: %v", profile)
	}
	for _, key := range []string{"dateCreated", "dateModified"} {
		if _, err := time.Parse(time.RFC3339, fmt.Sprint(profile[key])); err != nil {
			t.Errorf("author %s: %v", key, err)
		}
	}
	{
		path := "/"
		home := ld(path)
		graph, _ := home["@graph"].([]any)
		if len(graph) != 2 {
			t.Fatalf("%s: %v", path, home)
		}
		site, org := graph[0].(map[string]any), graph[1].(map[string]any)
		if site["@type"] != "WebSite" || site["name"] != "Loom & Lever" || org["@type"] != "Organization" || org["url"] != "http://example.com/" {
			t.Errorf("%s: %v", path, home)
		}
		// The site points at the organisation on the same page.
		if publisher, _ := site["publisher"].(map[string]any); publisher["@id"] == nil || publisher["@id"] != org["@id"] {
			t.Errorf("%s: the publisher %v is not the Organization %v", path, site["publisher"], org["@id"])
		}
		if site["inLanguage"] != "en" {
			t.Errorf("%s: inLanguage %v, want en", path, site["inLanguage"])
		}
	}
	// A list is not described.
	if strings.Contains(client.Get("/articles").Body, "application/ld+json") {
		t.Error("the article list has structured data")
	}
}
