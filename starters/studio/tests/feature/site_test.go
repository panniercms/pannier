package feature_test

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/studio/content"
	"github.com/panniercms/pannier/starters/studio/tests"
)

// heroes are what each theme's hero shows of the home page, beside what
// every theme's does.
var heroes = map[string][]string{
	"warm": {`class="block hero hero--warm"`, `class="chip chip-0"`, "projects since 2014</p>"},
	"bold": {`class="block hero hero--bold"`, `<ul class="figures" aria-label="In numbers">`, "<b>6</b> <span>people, one room</span>"},
	"calm": {`class="block hero hero--calm"`, `<p class="note"><b>Open Monday to Friday</b> 9:00 to 18:00, Harbourside, Saltmere</p>`},
}

// useTheme sets the theme in Site settings, as an editor does.
func useTheme(t *testing.T, client *laraveltest.Client, theme string) {
	t.Helper()
	setSettings(t, client, map[string]any{"theme": theme})
}

func setSettings(t *testing.T, client *laraveltest.Client, values map[string]any) {
	t.Helper()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	record, err := sys.Single("settings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("settings").Update(ctx, record["id"].(string), values); err != nil {
		t.Fatal(err)
	}
}

// Every page of the site answers, from the demo content, in every theme.
func TestEveryPageAnswers(t *testing.T) {
	client := tests.Seeded(t)
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		t.Run(theme, func(t *testing.T) { everyPage(t, client, theme) })
	}
}

func everyPage(t *testing.T, client *laraveltest.Client, theme string) {
	pages := []struct {
		path string
		want []string
	}{
		{"/", append([]string{"Tidewell Studio", `alt="A designer arranges a blue wave print on red paper beside an ink roller."`, "Brands and websites people <em>remember.</em>", "Trusted by", "NORTHPIER",
			"Everything a small brand needs.", `<a href="http://example.com/services/brand-identity">Brand identity`, `class="svc is-featured"`,
			"Bakehouse · identity and website", "They understood our bakery in one afternoon.", `aria-label="Rated 5 out of 5"`,
			"Nora Pike", `<span class="ph" aria-hidden="true">NP</span>`, "Have a project in mind?",
			`href="/themes/` + theme + `.css?v=`, `<a class="btn btn--primary btn--sm hide-sm" href="http://example.com/contact">Book a call`,
			"Monday to Friday", "hello@tidewell.example", `href="tel:&#43;441632960123"`}, heroes[theme]...)},
		{"/services", []string{"<h1>Services for small brands with <em>big plans.</em></h1>", "Pick one, or all five.", "Workshops",
			"Questions we hear often", "<summary><span>How much does a project cost?</span>", "A name, a label and a shop in four weeks"}},
		{"/services/websites", []string{"<h1>Websites</h1>", "Fast, accessible sites you can edit yourself", "From £4,800", "Six to eight weeks",
			"What is included", "Two languages, or more", "<h2>What you get</h2>", "What clients say", "Patients find us",
			"Other services", "Thinking about Websites?", `"@type":"Service"`, `"@type":"BreadcrumbList"`,
			`<link rel="canonical" href="http://example.com/services/websites">`}},
		{"/services/brand-identity", []string{"<h1>Brand identity</h1>", `alt="An olive branch beside a dark bottle with a single green oval on its label."`, "Olive&amp;Co"}},
		{"/about", []string{"Six people, <em>one room</em> by the harbour.", "Small on purpose.", "Four promises we keep.", "Plain words",
			"Sophie Lane", `alt="Long desks and red lamps`}},
		{"/work", []string{"Work for <em>independent</em> businesses.", "Olive&amp;Co · name, label and shop", "Northpier · photography"}},
		{"/how-we-work", []string{"<h1>How we work</h1>", "Four steps, no surprises.", "You see the work as it grows."}},
		{"/contact", []string{"<h1>Contact</h1>", "Tell us about your project", `class="pannier-form"`, "Send", "4 Ropewalk Lane", "Open in a map", "Can I visit the studio?"}},
		{"/privacy", []string{"<h1>Privacy</h1>", "<h2>What we keep</h2>", "no tracking cookies"}},
	}
	for _, p := range pages {
		t.Run(p.path, func(t *testing.T) {
			res := client.Get(p.path).AssertOK()
			for _, want := range p.want {
				res.AssertSee(want)
			}
			res.AssertSee(`<body class="theme-` + theme + `"`).AssertSee(`<html lang="en"`)
			if n := strings.Count(res.Body, "<h1"); n != 1 {
				t.Errorf("%s has %d h1 headings", p.path, n)
			}
		})
	}
}

// The navigation is the menu with the key "main" (ADR 0040): its entries
// are pages without labels, so each shows the page's title, and the page
// being shown is marked for assistive technology.
func TestTheMenu(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/about").AssertOK().
		AssertSee(`<nav class="primary" aria-label="Menu">`).
		AssertSee(`<a href="http://example.com/services">Services</a>`).
		AssertSee(`<a href="http://example.com/about" aria-current="page">About</a>`).
		AssertSee(`<a href="http://example.com/how-we-work">How we work</a>`)
}

// The site is in one language: no language switcher, no hreflang links,
// and nothing under a language's code.
func TestTheSiteIsInOneLanguage(t *testing.T) {
	client := tests.Seeded(t)
	for _, path := range []string{"/", "/services/websites", "/about"} {
		res := client.Get(path).AssertOK().AssertSee(`<html lang="en"`).
			AssertDontSee("hreflang").AssertDontSee(`class="langs-top`).AssertDontSee(`class="f-langs"`).AssertDontSee(`class="lang-code"`)
		if m := regexp.MustCompile(`"inLanguage":"([^"]*)"`).FindAllStringSubmatch(res.Body, -1); len(m) == 0 {
			t.Errorf("%s: no inLanguage in the structured data", path)
		} else {
			for _, l := range m {
				if l[1] != "en" {
					t.Errorf("%s: inLanguage %q, want en", path, l[1])
				}
			}
		}
	}
	for _, path := range []string{"/el", "/el/services/websites", "/en/services/websites"} {
		client.Get(path).AssertNotFound()
	}
	client.Get("/sitemaps/services.xml").AssertOK().AssertSee("http://example.com/services/websites").AssertDontSee("hreflang")
}

// What the templates say are site strings (ADR 0040): English from Go
// until an editor writes it, and a change in the admin shows on the next
// page.
func TestTheSiteStringsAreEditable(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/services/websites").AssertOK().AssertSee("What is included")
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	strs, err := sys.Single("strings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("strings").Update(ctx, strs["id"].(string), map[string]any{"includes": "In the box"}); err != nil {
		t.Fatal(err)
	}
	client.Get("/services/websites").AssertOK().AssertSee("In the box").AssertDontSee("What is included")
}

// Drafts and unknown addresses get the site's 404 page, with the services to lead the visitor on.
func TestWhatIsNotPublishedIsNotFound(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	services := pannier.From(ctx).System("Feature test").Collection("services")
	websites, err := services.Where("slug", pannier.Eq, "websites").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := services.Unpublish(ctx, websites["id"].(string)); err != nil {
		t.Fatal(err)
	}
	client.Get("/services/websites").AssertNotFound().AssertSee("Page not found").AssertSee("Brand identity")
	client.Get("/").AssertOK().AssertDontSee(`/services/websites"`)
	client.Get("/nowhere").AssertNotFound().AssertSee("Page not found").AssertSee(`<meta name="robots" content="noindex`)
	client.Get("/about/nowhere").AssertNotFound()
}

// The contact form is a form of forms.Collection() (ADR 0034): a visitor
// writes from the Contact page, without JavaScript,
// and comes back to it with the thanks. The seed sends each answer to
// the studio's own address, the one Site settings gives.
func TestWritingThroughTheContactForm(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/contact").AssertOK().AssertSee(`action="/forms/contact"`)
	for _, c := range []struct{ page, problem, thanks string }{
		{"/contact", "There is a problem", "One of us will write back within two working days."},
	} {
		browser := client.From(c.page).WithoutRedirects()
		browser.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact"}, "email": {"nope"}}).AssertRedirect(c.page)
		browser.Get(c.page).AssertOK().AssertSee(c.problem)
		browser.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact"}, "name": {"Ada"}, "email": {"ada@example.com"},
			"service": {"website"}, "message": {"A site for our bakery."}, "privacy": {"1"}}).AssertRedirect(c.page)
		browser.Get(c.page).AssertOK().AssertSee(c.thanks)
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
	ctx := client.Context()
	form, err := pannier.From(ctx).System("Feature test").Collection("forms").Where("slug", pannier.Eq, "contact").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := pannier.From(ctx).System("Feature test").Single("settings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	email, _ := settings["email"].(string)
	if b, _ := json.Marshal(form["notifications"]); email == "" || !strings.Contains(string(b), `"`+email+`"`) {
		t.Errorf("the contact form does not notify the settings' address %q: %s", email, b)
	}
}

// Each theme's stylesheets are in public/themes, served before the
// fallback route: the rules every theme shares and the theme's own. Warm
// and Bold preload their font, served from public/fonts with its licence;
// Calm uses the system's fonts. Nothing comes from another site.
func TestEachThemeLoadsItsOwnStylesheetAndFont(t *testing.T) {
	client := tests.Seeded(t)
	fonts := map[string][]string{"warm": {"inter-latin.woff2"}, "bold": {"manrope-var.woff2"}}
	base := client.Get("/themes/base.css").AssertOK().Body
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		css := client.Get("/themes/" + theme + ".css").AssertOK().Body
		if n := len(base) + len(css); n > 40_000 {
			t.Errorf("%s: base.css and %s.css are %d bytes; keep them under 40 KB", theme, theme, n)
		}
		for _, sheet := range []string{base, css} {
			if strings.Contains(sheet, "@import") || regexp.MustCompile(`url\((https?:)?//`).MatchString(sheet) {
				t.Errorf("%s: a stylesheet loads files from another site", theme)
			}
		}
		home := client.Get("/").AssertOK().AssertSee(`<link rel="stylesheet" href="/themes/` + theme + `.css?v=`)
		for _, f := range fonts[theme] {
			if !strings.Contains(css, "url(../fonts/"+f+")") {
				t.Errorf("%s.css does not use %s", theme, f)
			}
			client.Get("/fonts/" + f).AssertOK()
		}
		if f := fonts[theme]; len(f) > 0 {
			home.AssertSee(`<link rel="preload" href="/fonts/` + f[0] + `"`)
		} else {
			home.AssertDontSee(`rel="preload"`)
		}
	}
	client.Get("/fonts/inter-OFL.txt").AssertOK().AssertSee("SIL Open Font License, Version 1.1")
	client.Get("/fonts/manrope-OFL.txt").AssertOK().AssertSee("SIL Open Font License, Version 1.1")
}

// The colour scheme: Warm and Calm follow the visitor's device, Bold is
// dark, and Site settings may fix either. While developing ?theme= and
// ?scheme= show another look, for screenshots.
func TestColourSchemes(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/").AssertSee(`<html lang="en" data-scheme="auto">`).AssertSee(`<meta name="color-scheme" content="light dark">`)
	client.Get("/?theme=bold").AssertSee(`data-scheme="dark"`).AssertSee(`<meta name="color-scheme" content="dark">`).AssertSee(`<body class="theme-bold"`)
	client.Get("/?theme=bold&scheme=light").AssertSee(`data-scheme="light"`)
	setSettings(t, client, map[string]any{"theme": "bold", "scheme": "light"})
	client.Get("/").AssertSee(`data-scheme="light"`)
	setSettings(t, client, map[string]any{"theme": "calm", "scheme": "dark"})
	client.Get("/").AssertSee(`data-scheme="dark"`).AssertSee(`<body class="theme-calm"`)
}

// A live site ignores ?theme= and ?scheme=. (A test of its own: each test
// has one database transaction.)
func TestPreviewParametersAreIgnoredWhenLive(t *testing.T) {
	client := tests.Seeded(t, laraveltest.Env(map[string]string{"APP_ENV": "staging"}))
	client.Get("/?theme=bold&scheme=light").AssertOK().AssertSee(`<body class="theme-warm"`).AssertSee(`data-scheme="auto"`)
}

// The brand colour of Site settings replaces the theme's on buttons and
// bands, with black or white text on it, whichever reads better.
func TestTheBrandColour(t *testing.T) {
	client := tests.Seeded(t)
	setSettings(t, client, map[string]any{"brand_colour": "#ffd400"})
	client.Get("/").AssertSee(`<body class="theme-warm" style="--brand: #ffd400; --on-brand: #000">`)
	setSettings(t, client, map[string]any{"brand_colour": "#123456"})
	client.Get("/").AssertSee(`--on-brand: #fff`)
}

// The home page is a single built from blocks, with drafts: an editor's
// unpublished change stays off the site until it is published.
func TestTheHomePageHasDrafts(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	home := pannier.From(ctx).System("Feature test").Collection("home")
	record, err := pannier.From(ctx).System("Feature test").Single("home").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := home.Update(ctx, record["id"].(string), map[string]any{"title": "Home, reworked"}); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertSee("Brands and websites people").AssertDontSee("Home, reworked")
}

// The demo's editor (seed.json's site-editor role) may change the content
// but not Site settings.
func TestTheEditorMayNotChangeSettings(t *testing.T) {
	client := tests.Seeded(t)
	client.Command("pannier:seed studio --users").AssertSuccessful()
	client.Command("pannier:user writer@example.com --name Writer --role site-editor --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:token writer@example.com").AssertSuccessful()
	token := regexp.MustCompile(`pannier_1_[A-Za-z0-9_-]{43}`).FindString(out.Stdout)
	if token == "" {
		t.Fatalf("no token in output: %s", out.Stdout)
	}
	api := client.WithToken(token)
	settings, err := pannier.From(client.Context()).System("Feature test").Single("settings").Get(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	api.Get("/api/v1/settings").AssertOK()
	api.PatchJSON("/api/v1/settings/"+settings["id"].(string), map[string]any{"tagline": "Changed"}).AssertForbidden()
	about := api.Get("/api/v1/pages?filter[slug]=about").AssertOK().JSON[map[string]any]()
	items, _ := about["data"].([]any)
	if len(items) != 1 {
		t.Fatalf("pages: %v", about)
	}
	id := items[0].(map[string]any)["id"].(string)
	api.PatchJSON("/api/v1/pages/"+id, map[string]any{"title": "About us"}).AssertOK()
}

// Seeding again changes nothing: the second run writes no versions.
func TestSeedingAgainWritesNothing(t *testing.T) {
	client := tests.Seeded(t)
	before, err := db.Table("pannier_versions").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:seed studio").AssertSuccessful()
	after, err := db.Table("pannier_versions").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("seeding again wrote %d versions", after-before)
	}
	client.Command("pannier:seed studio --fresh --force").AssertSuccessful().AssertOutputMissing("is kept")
	client.Get("/privacy").AssertOK()
}

// The Go types in content/types_gen.go match the collections. After
// changing a collection, run `make types`.
func TestTheGoTypesAreUpToDate(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:generate --go ../../content/types_gen.go --check").AssertSuccessful()
}

// In the admin's preview column, the home, page and service views mark
// their fields for click-to-edit (ADR 0032, phase 2); visitors get no
// marks.
func TestClickToEditMarksInThePreviewFrame(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	about, err := sys.Collection("pages").Where("slug", pannier.Eq, "about").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	service, err := sys.Collection("services").Where("slug", pannier.Eq, "websites").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := sys.Single("home").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client.Get("/about").AssertOK().AssertDontSee("data-pannier=")

	client.Command("pannier:user mark@example.com --name Mark --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "mark@example.com", "password": "long-enough-password"})
	for _, c := range []struct {
		collection, id, path string
		want                 []string
	}{
		{"pages", about["id"].(string), "/about", []string{`data-pannier="pages:` + about["id"].(string) + `#sections.`}},
		{"home", home["id"].(string), "/", []string{`data-pannier="home:` + home["id"].(string) + `#sections.`}},
		{"services", service["id"].(string), "/services/websites", []string{
			`<h1 data-pannier="services:` + service["id"].(string) + `#title">`,
			`data-pannier="services:` + service["id"].(string) + `#body"`,
		}},
	} {
		token, _ := client.PostJSON("/admin/collections/"+c.collection+"/"+c.id+"/preview", map[string]any{}).AssertOK().JSON[map[string]any]()["token"].(string)
		client.Get("/pannier/preview?token=" + url.QueryEscape(token) + "&path=" + url.QueryEscape(c.path)).AssertOK()
		framed := client.WithHeader("Sec-Fetch-Dest", "iframe").Get(c.path).AssertOK()
		for _, w := range c.want {
			framed.AssertSee(w)
		}
		client.Get(c.path).AssertOK().AssertDontSee("data-pannier=")
	}
}

// A page has no one field to fall back to, so its route suggests its
// description and share image from its first blocks (content/seo.go).
func TestPagesSuggestTheirDescriptionAndImage(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/about").AssertOK().
		AssertSee(`<meta name="description" content="We are named after the old tide well`).
		AssertSee(`<meta property="og:image" content="`)
	client.Get("/").AssertOK().AssertSee(`<meta name="description" content="A small design studio by the harbour.`)
}
