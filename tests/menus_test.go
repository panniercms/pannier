package tests

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
)

// Menus (ADR 0040, phase 3) through the REST API, the local API and the
// menu view function.

// menuSite has pages in English and French, with drafts, at /pages/{slug},
// and the menus collection, localized when localized is true.
func menuSite(localized bool) func(cfg *pannier.Config) {
	return func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
		var options []menus.Option
		if localized {
			options = append(options, menus.Localized)
		}
		cfg.Collections = append(cfg.Collections,
			&schema.Collection{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Localized),
				schema.Slug("slug", "title", schema.Unique, schema.Localized),
			}},
			menus.Collection(options...),
		)
		cfg.Site = pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{"pages": {Path: "/pages/{slug}"}}}
	}
}

// pageLink is a menu entry's link to a page, with a label if one is given.
func pageLink(id string, label ...string) map[string]any {
	link := map[string]any{"type": "record", "collection": "pages", "id": id}
	if len(label) > 0 {
		link["label"] = label[0]
	}
	return link
}

func TestMenusDropUnresolvedEntriesWithTheirChildren(t *testing.T) {
	client, cms := newApp(t, menuSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	client.Command("pannier:role public --allow menus=read --allow pages=read").AssertSuccessful()
	page := func(title, french string, publish bool) string {
		id := api.PostJSON("/api/v1/pages", map[string]any{"title": title, "_publish": publish}).AssertCreated().JSON[map[string]any]()["id"].(string)
		if french != "" {
			api.PatchJSON("/api/v1/pages/"+id+"?locale=fr", map[string]any{"title": french, "slug": strings.ToLower(title) + "-fr", "_publish": publish}).AssertOK()
		}
		return id
	}
	about, team, soon := page("About", "À propos", true), page("Team", "Équipe", true), page("Soon", "", false)

	menu := api.PostJSON("/api/v1/menus", map[string]any{"title": "Main menu", "items": []any{
		map[string]any{"link": pageLink(about), "children": []any{
			map[string]any{"link": pageLink(team)},
			map[string]any{"link": pageLink(soon, "Soon")},
		}},
		// Unpublished: dropped with its children for a visitor.
		map[string]any{"link": pageLink(soon, "Coming"), "children": []any{
			map[string]any{"link": pageLink(team)},
		}},
		map[string]any{"link": map[string]any{"type": "url", "url": "/search", "new_tab": true, "label": "Search"}},
		map[string]any{"link": map[string]any{"type": "url", "url": "mailto:hello@example.com"}},
	}}).AssertCreated().
		AssertJSONPath("key", "main-menu").
		JSON[map[string]any]()
	id := menu["id"].(string)
	api.PatchJSON("/api/v1/menus/"+id, map[string]any{"key": "main"}).AssertOK()

	// A child entry without its link is refused, as a top-level one.
	api.PostJSON("/api/v1/menus", map[string]any{"title": "Broken", "items": []any{
		map[string]any{"children": []any{}},
	}}).AssertUnprocessable()

	// A visitor: unpublished pages are left out, with the entries under
	// them; labels come from the pages' titles.
	q := url.Values{"filter[key][eq]": {"main"}, "fields": {"_menu"}}
	guest := client.GetJSON("/api/v1/menus?"+q.Encode()).AssertOK().
		AssertJSONPath("data.0._menu.0.label", "About").
		AssertJSONPath("data.0._menu.0.url", "https://example.com/pages/about").
		AssertJSONPath("data.0._menu.0.new_tab", false).
		AssertJSONPath("data.0._menu.0.children.0.label", "Team").
		AssertJSONPath("data.0._menu.1.label", "Search").
		AssertJSONPath("data.0._menu.1.url", "https://example.com/search").
		AssertJSONPath("data.0._menu.1.new_tab", true).
		AssertJSONPath("data.0._menu.2.label", "mailto:hello@example.com").
		AssertJSONMissing("data.0.items").
		JSON[map[string]any]()
	entries := guest["data"].([]any)[0].(map[string]any)["_menu"].([]any)
	if len(entries) != 3 || len(entries[0].(map[string]any)["children"].([]any)) != 1 {
		t.Fatalf("guest menu = %v", entries)
	}
	if _, ok := entries[1].(map[string]any)["children"]; ok {
		t.Fatalf("an entry without children should leave children out: %v", entries[1])
	}

	// The stored entries stay as they are, so editors see the dropped
	// ones; a read of drafts shows an editor the unpublished pages too.
	api.GetJSON("/api/v1/menus/"+id).AssertOK().
		AssertJSONPath("items.1.link.label", "Coming").
		AssertJSONPath("items.1.link._url", nil).
		AssertJSONPath("items.1.link._state", "draft").
		AssertJSONPath("_menu.1.label", "Search")
	editor := api.GetJSON("/api/v1/menus/"+id+"?draft=true").AssertOK().
		AssertJSONPath("_menu.0.children.1.label", "Soon").
		AssertJSONPath("_menu.1.label", "Coming").
		AssertJSONPath("_menu.1.url", "https://example.com/pages/soon").
		AssertJSONPath("_menu.1.children.0.label", "Team").
		JSON[map[string]any]()
	if n := len(editor["_menu"].([]any)); n != 4 {
		t.Fatalf("editor's menu has %d entries, want 4", n)
	}
	// A guest cannot read drafts, so the same request gives them less.
	client.GetJSON("/api/v1/menus/" + id + "?draft=true").AssertUnauthorized()

	// Labels come from the titles in the language read.
	client.GetJSON("/api/v1/menus?"+q.Encode()+"&locale=fr").AssertOK().
		AssertJSONPath("data.0._menu.0.label", "À propos").
		AssertJSONPath("data.0._menu.0.url", "https://example.com/fr/pages/about-fr").
		AssertJSONPath("data.0._menu.0.children.0.label", "Équipe").
		AssertJSONPath("data.0._menu.1.label", "Search")

	// The local API, in a language, and as the site reads it.
	ctx := context.WithoutCancel(client.Context())
	items, err := cms.Site().MenuIn(ctx, "main", "fr")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Label != "À propos" || items[0].Children[0].Label != "Équipe" || !items[1].NewTab {
		t.Fatalf("Site().MenuIn = %+v", items)
	}
	items, err = cms.Site().Menu(ctx, "main")
	if err != nil || len(items) != 3 || items[0].Label != "About" {
		t.Fatalf("Site().Menu = %+v, %v", items, err)
	}
	// A key no menu has: no entries and no error.
	if items, err := cms.Site().Menu(ctx, "footer"); err != nil || items != nil {
		t.Fatalf("missing menu = %+v, %v", items, err)
	}

	// Publishing the page brings it into the menu; the linked page cannot
	// be deleted while the menu links to it.
	api.PostJSON("/api/v1/pages/"+soon+"/publish", nil).AssertOK()
	if items, _ := cms.Site().Menu(ctx, "main"); len(items) != 4 || items[1].Label != "Coming" {
		t.Fatalf("after publishing = %+v", items)
	}
	api.Delete("/api/v1/pages/" + team).AssertStatus(409)
}

func TestLocalizedMenusHaveAListPerLanguage(t *testing.T) {
	client, cms := newApp(t, menuSite(true), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	about := api.PostJSON("/api/v1/pages", map[string]any{"title": "About", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+about+"?locale=fr", map[string]any{"title": "À propos", "slug": "qui-sommes-nous", "_publish": true}).AssertOK()

	id := api.PostJSON("/api/v1/menus", map[string]any{"title": "Main", "key": "main", "items": []any{
		map[string]any{"link": map[string]any{"type": "url", "url": "/articles", "label": "Articles"}},
		map[string]any{"link": pageLink(about)},
	}}).AssertCreated().JSON[map[string]any]()["id"].(string)

	ctx := context.WithoutCancel(client.Context())
	// French has no list yet, so it reads the English one, with the page's
	// French title.
	items, err := cms.Site().MenuIn(ctx, "main", "fr")
	if err != nil || len(items) != 2 || items[0].Label != "Articles" || items[1].Label != "À propos" {
		t.Fatalf("French before its own list = %+v, %v", items, err)
	}

	api.PatchJSON("/api/v1/menus/"+id+"?locale=fr", map[string]any{"items": []any{
		map[string]any{"link": pageLink(about, "Qui sommes-nous")},
		map[string]any{"link": map[string]any{"type": "url", "url": "/fr/articles", "label": "Les articles"}},
	}}).AssertOK()
	items, err = cms.Site().MenuIn(ctx, "main", "fr")
	if err != nil || len(items) != 2 || items[0].Label != "Qui sommes-nous" || items[1].URL != "https://example.com/fr/articles" {
		t.Fatalf("French = %+v, %v", items, err)
	}
	items, err = cms.Site().MenuIn(ctx, "main", "en")
	if err != nil || len(items) != 2 || items[0].Label != "Articles" || items[1].Label != "About" {
		t.Fatalf("English = %+v, %v", items, err)
	}
}

func TestMenuItemActive(t *testing.T) {
	about := menus.Item{Label: "About", URL: "https://example.com/pages/about", Children: []menus.Item{
		{Label: "Team", URL: "https://example.com/pages/team#people"},
		{Label: "Mail", URL: "mailto:hello@example.com"},
	}}
	elsewhere := menus.Item{Label: "GitHub", URL: "https://github.com/pages/about"}
	home := menus.Item{Label: "Home", URL: "/"}
	for _, tc := range []struct {
		target          string
		item            menus.Item
		current, active bool
	}{
		{"https://example.com/pages/about", about, true, true},
		{"https://example.com/pages/about/?x=1", about, true, true},
		// A child's page makes its parent active, not current.
		{"https://example.com/pages/team", about, false, true},
		{"https://example.com/pages/team", about.Children[0], true, true},
		// No ancestry from paths alone: a page under it is not in the menu.
		{"https://example.com/pages/about/history", about, false, false},
		{"https://example.com/pages/about", elsewhere, false, false},
		{"https://example.com/", home, true, true},
		{"https://example.com/pages/about", home, false, false},
		// A local address the site is served on while developing.
		{"http://localhost:8000/", home, true, true},
	} {
		r := httptest.NewRequest("GET", tc.target, nil)
		if got := tc.item.Current(r); got != tc.current {
			t.Errorf("%s at %s: Current = %v, want %v", tc.item.Label, tc.target, got, tc.current)
		}
		if got := tc.item.Active(r); got != tc.active {
			t.Errorf("%s at %s: Active = %v, want %v", tc.item.Label, tc.target, got, tc.active)
		}
	}
}

func TestMenuViewFunction(t *testing.T) {
	views := fstest.MapFS{"nav.html": {Data: []byte(`<nav aria-label="Main">{{range menu "main"}}` +
		`<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}{{if .Active}} class="active"{{end}}>{{.Label}}</a>` +
		`{{range .Children}}<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a>{{end}}` +
		`{{end}}</nav>|{{range menu "main" "en"}}{{.Label}}{{end}}|{{range menu "none"}}x{{end}}`)}}
	nav := func(r *web.Request) *web.Response { return web.View("nav", nil) }
	client, _ := testkit.NewAppWith(t, menuSite(false), laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/guides/{slug}", nav)
			route.Get("/pages/{slug}", nav)
			route.Get("/fr/pages/{slug}", nav)
		}},
	}, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	about := api.PostJSON("/api/v1/pages", map[string]any{"title": "About", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+about+"?locale=fr", map[string]any{"title": "À propos", "slug": "qui-sommes-nous", "_publish": true}).AssertOK()
	team := api.PostJSON("/api/v1/pages", map[string]any{"title": "Team", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/menus", map[string]any{"title": "Main", "key": "main", "items": []any{
		map[string]any{"link": pageLink(about), "children": []any{map[string]any{"link": pageLink(team)}}},
		map[string]any{"link": map[string]any{"type": "url", "url": "/guides", "label": "Guides"}},
		map[string]any{"link": map[string]any{"type": "url", "url": "/fr", "label": "Accueil"}},
	}}).AssertCreated()

	client.Get("/pages/team").AssertOK().
		AssertSee(`<nav aria-label="Main"><a href="https://example.com/pages/about" class="active">About</a><a href="https://example.com/pages/team" aria-current="page">Team</a><a href="/guides">Guides</a><a href="/fr">Accueil</a></nav>|AboutGuidesAccueil|`)
	// A page under an address an editor wrote is in its section.
	client.Get("/guides/forms").AssertOK().AssertSee(`<a href="/guides" class="active">Guides</a><a href="/fr">Accueil</a>`)
	// The page's language comes from its address.
	client.Get("/fr/pages/qui-sommes-nous").AssertOK().
		AssertSee(`<a href="https://example.com/fr/pages/qui-sommes-nous" aria-current="page" class="active">À propos</a>`).
		// The home page of a language is no section.
		AssertSee(`<a href="/fr">Accueil</a></nav>|AboutGuidesAccueil|`)
}
