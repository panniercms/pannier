package feature_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/store"

	"app/content"
	"app/tests"
)

// The sample site's pages read content through Pannier's local API and
// render it with Laravel Go views (ADR 0030).

// newSite returns a client with the collections' tables made.
func newSite(t *testing.T) *laraveltest.Client {
	t.Helper()
	client := tests.New(t, laraveltest.FakeDisk("public"))
	// pannier:migrate needs a connection of its own; tests run in a
	// transaction, so apply the plan in it.
	plan, err := store.PlanMigration(client.Context(), content.Pannier.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client
}

// sample adds settings, an author, a tag, a published article, a draft and
// an About page built from sections, as the system.
func sample(t *testing.T, client *laraveltest.Client) (draftSlug string) {
	t.Helper()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	create := func(collection string, values map[string]any) store.Record {
		t.Helper()
		rec, err := sys.Collection(collection).Create(ctx, values)
		if err != nil {
			t.Fatalf("create %s: %v", collection, err)
		}
		return rec
	}
	create("settings", map[string]any{"site_name": "The Test Gazette", "tagline": "Notes, versioned.", "brand_colour": "#3b5bdb"})
	ada := create("authors", map[string]any{"name": "Ada Lovelace", "email": "ada@example.com"})
	news := create("tags", map[string]any{"name": "News"})
	cover, err := sys.Upload(ctx, pngFile(t, 1600, 1000), map[string]any{"alt": "The engine"})
	if err != nil {
		t.Fatal(err)
	}
	// The focal point is set after the upload, as an editor does.
	focal := map[string]any{"focal_point": map[string]any{"x": 0.25, "y": 0.5}}
	if _, err := content.Pannier.Store().UpdateMedia(ctx, sys.Principal(), cover["id"].(string), focal); err != nil {
		t.Fatal(err)
	}
	engines := create("articles", map[string]any{
		"title": "Notes on the Analytical Engine", "author": ada["id"], "tags": []any{news["id"]}, "cover": cover["id"],
		"date": "2026-03-01T09:30:00Z", "body": "The engine weaves algebraic patterns.", "_publish": true,
		"seo_description": "Ada Lovelace on the Analytical Engine.",
	})
	create("articles", map[string]any{"title": "Compilers", "seo_title": "A short history of compilers", "date": "2026-02-01T09:30:00Z", "_publish": true})
	draft := create("articles", map[string]any{"title": "What we learned from a moth", "body": "Draft: a bug."})
	about := create("pages", map[string]any{
		"title": "About", "_publish": true,
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "A small kitchen for content", "text": "Written with Pannier."},
			map[string]any{"_type": "text", "body": "We write about the history of computing."},
			map[string]any{"_type": "featured", "heading": "Start here", "articles": []any{engines["id"]}},
		},
		"faq": []any{map[string]any{"question": "Who writes the Gazette?", "answer": "Ada, mostly."}},
	})
	// The navigation: About, with the first article under it, and the
	// draft, which stays off the site until it is published.
	link := func(collection string, rec store.Record) map[string]any {
		return map[string]any{"type": "record", "collection": collection, "id": rec["id"]}
	}
	create(menus.Name, map[string]any{"title": "Main menu", "key": "main", "items": []any{
		map[string]any{"link": link("pages", about), "children": []any{
			map[string]any{"link": link("articles", engines)},
		}},
		map[string]any{"link": map[string]any{"type": "record", "collection": "articles", "id": draft["id"], "label": "Moths"}},
	}})
	return draft["slug"].(string)
}

// pngFile is a blank PNG image of w×h pixels, as an upload.
func pngFile(t *testing.T, w, h int) store.MediaFile {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	return store.MediaFile{
		Name: "engine.png", ContentType: "image/png", Extension: "png", Size: int64(len(data)),
		Open: func() (io.ReadSeekCloser, error) { return readSeekCloser{bytes.NewReader(data)}, nil },
	}
}

type readSeekCloser struct{ *bytes.Reader }

func (readSeekCloser) Close() error { return nil }

func TestTheArticlesPageListsPublishedArticles(t *testing.T) {
	client := newSite(t)
	sample(t, client)

	client.Get("/articles").AssertOK().
		AssertViewIs("articles.index").
		AssertSee("The Test Gazette").
		AssertSee("Notes, versioned.").
		AssertSee("Notes on the Analytical Engine").
		AssertSee("Ada Lovelace").
		AssertSee("1 March 2026").
		AssertSee("Compilers").
		AssertDontSee("What we learned from a moth").
		AssertDontSee("ada@example.com").
		AssertSee(`/pages/about"`).
		// The cover, as the card preset's variant, with a srcset and its
		// focal point.
		AssertSee(`/variants/card/`).
		AssertSee(` 800w, `).
		AssertSee(` 1600w"`).
		AssertSee(`style="object-position: 25% 50%"`).
		AssertSee(`alt="The engine"`)

	// By tag, through the many-to-many field.
	client.Get("/articles?tag=News").AssertOK().
		AssertSee("Notes on the Analytical Engine").
		AssertDontSee("Compilers")
	client.Get("/articles?tag=Nothing").AssertOK().AssertSee("No articles with this tag yet.")
}

func TestTheNavigationIsTheMainMenu(t *testing.T) {
	client := newSite(t)
	sample(t, client)

	// A nav landmark; the page's own entry has aria-current, and the entry
	// above it is open-able. The draft's entry is not on the site.
	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertSee(`<nav aria-label="Site">`).
		AssertSee(`<details class="submenu" data-active>`).
		AssertSee(`<summary>About</summary>`).
		AssertSee(`/articles/notes-on-the-analytical-engine" aria-current="page">Notes on the Analytical Engine</a>`).
		AssertDontSee("Moths")
	client.Get("/articles").AssertOK().
		AssertSee(`<details class="submenu">`).
		AssertDontSee(`aria-current="page">Notes`)

	// Publishing the draft brings its entry in.
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	moth, err := sys.Collection("articles").Draft(true).Where("title", pannier.Eq, "What we learned from a moth").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("articles").Publish(ctx, moth["id"].(string)); err != nil {
		t.Fatal(err)
	}
	client.Get("/articles").AssertOK().AssertSee(`">Moths</a>`)
}

func TestTheArticlesPageIsPaginated(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	articles := pannier.From(ctx).System("Feature test").Collection("articles")
	for i := range 12 {
		_, err := articles.Create(ctx, map[string]any{
			"title": fmt.Sprintf("Article %02d", i), "date": fmt.Sprintf("2026-01-%02dT09:00:00Z", i+1), "_publish": true,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	client.Get("/articles").AssertOK().
		AssertSee("Article 11").AssertDontSee("Article 01").
		AssertSee("Page 1 of 2").AssertSee("/articles?page=2")
	client.Get("/articles?page=2").AssertOK().
		AssertSee("Article 01").AssertDontSee("Article 11").
		AssertSee("Page 2 of 2")
}

// An article without a date shows when it was first published, in the
// list and on its page, and publishing it again does not change that.
func TestAnArticleWithoutADateShowsWhenItWasFirstPublished(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	articles := pannier.From(ctx).System("Feature test").Collection("articles")
	created, err := articles.Create(ctx, map[string]any{"title": "Undated", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	raw := created[store.FirstPublishedAtKey].(string)
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := articles.Update(ctx, created["id"].(string), map[string]any{"body": "A typo fixed.", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	if again[store.FirstPublishedAtKey] != raw || again[store.PublishedAtKey] == raw {
		t.Fatalf("republished: %v", again)
	}
	shown := fmt.Sprintf(`<time datetime="%s">%s</time>`, raw, at.Format("2 January 2006"))
	client.Get("/articles").AssertOK().AssertSee("Undated").AssertSee(shown).
		AssertDontSee(fmt.Sprintf(`<time datetime="%s">`, again[store.PublishedAtKey]))
	client.Get("/articles/undated").AssertOK().AssertDontSee("Not dated yet").
		AssertSee(fmt.Sprintf(`<time datetime="%s">%s</time>`, at.Format("2006-01-02T15:04:05Z07:00"), at.Format("2 January 2006")))
}

// The list is in the order of the dates the articles show, newest first,
// in every locale: an article's date, or else when it was first published.
// Articles with the same date are newest created first, on every page.
func TestArticlesAreInTheOrderOfTheirDates(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	articles := pannier.From(ctx).System("Feature test").Collection("articles")
	create := func(values map[string]any) string {
		t.Helper()
		values["_publish"] = true
		rec, err := articles.Create(ctx, values)
		if err != nil {
			t.Fatal(err)
		}
		return rec["id"].(string)
	}
	create(map[string]any{"title": "Dated long ago", "date": "2020-01-01T09:00:00Z"})
	first := create(map[string]any{"title": "Undated first"})
	create(map[string]any{"title": "Undated second"})
	create(map[string]any{"title": "Dated ahead", "date": "2099-01-01T09:00:00Z"})
	create(map[string]any{"title": "Twin one", "date": "2025-06-01T09:00:00Z"})
	create(map[string]any{"title": "Twin two", "date": "2025-06-01T09:00:00Z"})
	// Publishing the first undated one again does not move it.
	if _, err := articles.Update(ctx, first, map[string]any{"body": "A typo fixed.", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	// A draft is not listed.
	if _, err := articles.Create(ctx, map[string]any{"title": "Draft", "date": "2099-06-01T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}

	order := []string{"Dated ahead", "Undated second", "Undated first", "Twin two", "Twin one", "Dated long ago"}
	for _, path := range []string{"/articles", "/fr/articles"} {
		client.Get(path).AssertOK().AssertSeeInOrder(order...).AssertDontSee("Draft").
			AssertSee("1 January 2099").AssertSee("1 January 2020")
	}
	client.Get("/fr/articles").AssertOK().AssertSee(`href="http://example.com/fr/articles/dated-ahead"`)

	// Pages split the same order, ties included.
	for i := range 9 {
		create(map[string]any{"title": fmt.Sprintf("Filler %d", i), "date": "2010-01-01T09:00:00Z"})
	}
	client.Get("/articles").AssertOK().AssertSeeInOrder("Twin two", "Twin one", "Dated long ago", "Filler 8", "Filler 7", "Filler 6", "Filler 5").
		AssertDontSee("Filler 4").AssertSee("Page 1 of 2")
	client.Get("/fr/articles?page=2").AssertOK().AssertSeeInOrder("Filler 4", "Filler 3", "Filler 2", "Filler 1", "Filler 0").
		AssertDontSee("Twin one").AssertDontSee("Filler 5").AssertSee("Page 2 of 2")
}

func TestAnArticleHasItsOwnPage(t *testing.T) {
	client := newSite(t)
	draft := sample(t, client)

	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertViewIs("articles.show").
		AssertSee("<h1>Notes on the Analytical Engine</h1>").
		AssertSee("By Ada Lovelace").
		AssertSee("<p>The engine weaves algebraic patterns.</p>").
		AssertSee(`/articles?tag=News"`).
		AssertSee("<title>Notes on the Analytical Engine · The Test Gazette</title>").
		AssertSee(`<meta name="description" content="Ada Lovelace on the Analytical Engine.">`).
		AssertSee(`<time datetime="2026-03-01T09:30:00Z">1 March 2026</time>`).
		AssertSee(`alt="The engine"`).
		AssertSee("object-position: 25% 50%").
		// Structured data: an Article by its author, dated in RFC 3339,
		// with absolute addresses.
		AssertSee(`<script type="application/ld+json">{"@context":"https://schema.org","@type":"Article","headline":"Notes on the Analytical Engine","description":"Ada Lovelace on the Analytical Engine.","url":"http://example.com/articles/notes-on-the-analytical-engine","image":["http://example.com/`).
		AssertSee(`"datePublished":"2026-03-01T09:30:00Z"`).
		AssertSee(`"author":{"@type":"Person","name":"Ada Lovelace"}`)
	// The search title, when an editor set one, is the page's title as
	// written, without the site's name.
	client.Get("/articles/compilers").AssertOK().
		AssertSee("<title>A short history of compilers</title>").
		AssertSee(`<link rel="canonical" href="http://example.com/articles/compilers">`).
		AssertSee(`<meta property="og:title" content="A short history of compilers">`).
		AssertDontSee(`<meta name="description"`)

	// Unknown, unpublished and malformed slugs are not there.
	client.Get("/articles/no-such-article").AssertNotFound()
	client.Get("/articles/" + draft).AssertNotFound()
	client.Get("/articles/Not%20A%20Slug").AssertNotFound()
}

// Publishing an article at a new address adds a redirect from the old
// one (ADR 0033), which the site answers where it has no page.
func TestARenamedArticleRedirectsFromItsOldAddress(t *testing.T) {
	client := newSite(t)
	sample(t, client)
	ctx := client.Context()
	articles := pannier.From(ctx).System("Feature test").Collection("articles")
	engine, err := articles.Where("slug", pannier.Eq, "notes-on-the-analytical-engine").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := articles.Update(ctx, engine["id"].(string), map[string]any{"slug": "the-analytical-engine", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.WithoutRedirects().Get("/articles/notes-on-the-analytical-engine").
		AssertStatus(301).
		AssertHeader("Location", "http://example.com/articles/the-analytical-engine")
	client.Get("/articles/the-analytical-engine").AssertOK().AssertSee("<h1>Notes on the Analytical Engine</h1>")
	client.Get("/articles/no-such-article").AssertNotFound()
}

func TestEditorsPreviewDrafts(t *testing.T) {
	client := newSite(t)
	draft := sample(t, client)

	// A visitor may not preview.
	client.Get("/articles/" + draft + "?preview").AssertForbidden()

	// An editor signed in to the admin sees the working copy.
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	client.Get("/articles/" + draft + "?preview").AssertOK().
		AssertSee("What we learned from a moth").
		AssertSee("this page shows the working copy").
		AssertSee("draft")
	client.Get("/articles/" + draft).AssertNotFound()
}

func TestAPageIsBuiltFromItsSections(t *testing.T) {
	client := newSite(t)
	sample(t, client)

	client.Get("/pages/about").AssertOK().
		AssertViewIs("pages.show").
		AssertSee("<h1>A small kitchen for content</h1>").
		AssertSee("Written with Pannier.").
		AssertSee("<p>We write about the history of computing.</p>").
		AssertSee("Start here").
		AssertSee(`/articles/notes-on-the-analytical-engine"`).
		AssertSee("<summary>Who writes the Gazette?</summary>").
		AssertSee("<p>Ada, mostly.</p>")
	client.Get("/pages/nothing").AssertNotFound()
}

// Links (ADR 0040): a hero's button and the announcement follow the page
// they point at, and disappear while it is not published.
func TestLinksFollowTheirPages(t *testing.T) {
	client := newSite(t)
	sample(t, client)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	pages := sys.Collection("pages")
	contact, err := pages.Create(ctx, map[string]any{"title": "Contact us", "slug": "contact", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	soon, err := pages.Create(ctx, map[string]any{"title": "Coming soon", "slug": "soon"})
	if err != nil {
		t.Fatal(err)
	}
	link := func(page store.Record, extra map[string]any) map[string]any {
		out := map[string]any{"type": "record", "collection": "pages", "id": page["id"]}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	if _, err := pages.Create(ctx, map[string]any{"title": "Welcome", "slug": "welcome", "_publish": true, "sections": []any{
		map[string]any{"_type": "hero", "heading": "Hello", "button_label": "Write to us", "button_link": link(contact, map[string]any{"fragment": "form"})},
		map[string]any{"_type": "hero", "heading": "Soon", "button_label": "Have a look", "button_link": link(soon, nil)},
	}}); err != nil {
		t.Fatal(err)
	}
	settings, err := sys.Single("settings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("settings").Update(ctx, settings["id"].(string), map[string]any{
		"announcement_on": true, "announcement": "We moved", "_publish": true,
		"announcement_link": map[string]any{"type": "url", "url": "https://example.org/news", "new_tab": true},
	}); err != nil {
		t.Fatal(err)
	}

	client.Get("/pages/welcome").AssertOK().
		AssertSee(`/pages/contact#form"`).
		AssertSee("Write to us").
		AssertDontSee("Have a look").
		AssertSee(`<a href="https://example.org/news" target="_blank" rel="noopener">We moved</a>`)

	// A renamed page: the button follows it, with no redirect in between.
	if _, err := pages.Update(ctx, contact["id"].(string), map[string]any{"slug": "write-to-us", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.Get("/pages/welcome").AssertOK().AssertSee(`/pages/write-to-us#form"`)
}

// Pages are a tree (ADR 0040): a page under another lives at their paths
// together, shows the way to it, and moves with its parent, which leaves a
// redirect from each old address.
func TestPagesUnderPages(t *testing.T) {
	client := newSite(t)
	sample(t, client)
	ctx := client.Context()
	pages := pannier.From(ctx).System("Feature test").Collection("pages")
	about, err := pages.AtPath(ctx, "/about")
	if err != nil {
		t.Fatal(err)
	}
	team, err := pages.Create(ctx, map[string]any{"title": "Team", "parent": about["id"], "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	client.Get("/pages/about/team").AssertOK().
		AssertSee(`<nav aria-label="Breadcrumb"><ol><li><a href="http://example.com/pages/about">About</a></li><li><a href="http://example.com/pages/about/team" aria-current="page">Team</a></li></ol></nav>`)
	// A page without a parent shows no breadcrumbs.
	client.Get("/pages/about").AssertOK().AssertDontSee(`aria-label="Breadcrumb"`)

	// Moving About moves Team too, and both old addresses redirect.
	if _, err := pages.Update(ctx, about["id"].(string), map[string]any{"slug": "about-us", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	client.Get("/pages/about-us/team").AssertOK()
	client.WithoutRedirects().Get("/pages/about/team").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "http://example.com/pages/about-us/team")

	// A page under a page that is not published is not on the site.
	if _, err := pages.Unpublish(ctx, about["id"].(string)); err != nil {
		t.Fatal(err)
	}
	client.Get("/pages/about-us/team").AssertNotFound()
	if got, err := pages.Get(ctx, team["id"].(string)); err != nil || got[pannier.URLKey] != nil {
		t.Fatalf("Team = %v %v", got, err)
	}
}
