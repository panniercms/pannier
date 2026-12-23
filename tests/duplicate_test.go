package tests

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
)

// Duplicating (docs/duplicating.md).

// A page of a tree keeps its parent, so a copy that kept its slug would
// have the original's path among the same siblings. The copy gets a free
// sibling slug instead, in every locale, and a second copy the next one.
func TestDuplicateTreePageGetsAFreeSiblingSlug(t *testing.T) {
	client, cms := newApp(t, withTree, nil)
	ctx := client.Context()
	pages := cms.System("test").Collection("pages")
	about, err := pages.Locale(schema.AllLocales).Create(ctx, map[string]any{
		"title": map[string]any{"en": "About", "fr": "À propos"}, "slug": map[string]any{"en": "about", "fr": "qui-sommes-nous"},
	})
	if err != nil {
		t.Fatal(err)
	}
	team, err := pages.Create(ctx, map[string]any{"title": "Team", "parent": about["id"]})
	if err != nil {
		t.Fatal(err)
	}
	ada := browser(t, client, "ada@example.com", "admin")
	page := "/admin/collections/pages/" + team["id"].(string)

	for _, want := range []string{"/about/team-copy", "/about/team-copy-2"} {
		id := opened(t, ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/pages/"))
		copied, err := pages.Draft(true).Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if copied[pannier.PathKey] != want || copied["parent"] != about["id"] || copied["_status"] != "draft" {
			t.Fatalf("copy = %v, want a draft at %s under About", copied, want)
		}
	}

	// A localized slug is made free in each locale.
	page = "/admin/collections/pages/" + about["id"].(string)
	id := opened(t, ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/pages/"))
	copied, err := pages.Draft(true).Locale(schema.AllLocales).Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	slug := copied["slug"].(store.ByLocale)
	if slug["en"] != "about-copy" || slug["fr"] != "qui-sommes-nous-copy" {
		t.Fatalf("slug = %v, want about-copy and qui-sommes-nous-copy", slug)
	}
	path := copied[pannier.PathKey].(map[string]any)
	if path["en"] != "/about-copy" || path["fr"] != "/qui-sommes-nous-copy" {
		t.Fatalf("path = %v", path)
	}
}

// browserIn signs a user in from a browser that asks for the admin in lang.
func browserIn(t *testing.T, client *laraveltest.Client, email, role, lang string) *laraveltest.Client {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password long-enough-password").AssertSuccessful()
	b := client.NewBrowser().WithHeader("Accept-Language", lang)
	b.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"})
	b.Get("/admin/").AssertOK()
	return b
}

// A copy's title is marked in the language of each locale, and a title
// that is not localized in the language of the person duplicating.
func TestDuplicateMarksTitlesInTheirLanguage(t *testing.T) {
	// Greek, whose admin catalogue has the word for a copy, which the
	// French one does not have yet.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withTree(cfg)
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "el", Label: "Ελληνικά"}}
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	about, err := sys.Collection("pages").Locale(schema.AllLocales).Create(ctx, map[string]any{
		"title": map[string]any{"en": "About", "el": "Σχετικά"}, "slug": map[string]any{"en": "about", "el": "sxetika"},
	})
	if err != nil {
		t.Fatal(err)
	}
	promo, err := sys.Collection("promos").Create(ctx, map[string]any{"title": "Summer"})
	if err != nil {
		t.Fatal(err)
	}
	// Eleni works in Greek.
	eleni := browserIn(t, client, "eleni@example.com", "admin", "el")
	page := "/admin/collections/pages/" + about["id"].(string)
	id := opened(t, eleni.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/pages/"))
	copied, err := sys.Collection("pages").Draft(true).Locale(schema.AllLocales).Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if title := copied["title"].(store.ByLocale); title["en"] != "About (copy)" || title["el"] != "Σχετικά (αντίγραφο)" {
		t.Fatalf("title = %v, want each locale's word", title)
	}
	page = "/admin/collections/promos/" + promo["id"].(string)
	id = opened(t, eleni.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/promos/"))
	if got, err := sys.Collection("promos").Get(ctx, id); err != nil || got["title"] != "Summer (αντίγραφο)" {
		t.Fatalf("promo copy = %v, %v; want Eleni's word", got, err)
	}
	// The local API writes the site's admin language, English here.
	copies, err := sys.Collection("promos").Duplicate(ctx, promo["id"].(string))
	if err != nil || len(copies) != 1 || copies[0]["title"] != "Summer (copy)" {
		t.Fatalf("local copies = %v, %v", copies, err)
	}
}

// Duplicate with subpages copies a page and every page under it, keeping
// the structure under the new copy: drafts, a version each, in one
// changeset. The pages under it keep their titles and slugs.
func TestDuplicateWithSubpages(t *testing.T) {
	client, cms := newApp(t, withTree, nil)
	ctx := client.Context()
	pages := cms.System("test").Collection("pages")
	create := func(values map[string]any) string {
		t.Helper()
		r, err := pages.Create(ctx, values)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	about := create(map[string]any{"title": "About", "_publish": true})
	team := create(map[string]any{"title": "Team", "parent": about, "_publish": true})
	create(map[string]any{"title": "Ada", "parent": team})
	create(map[string]any{"title": "Contact", "parent": about, "_publish": true})
	ada := browser(t, client, "ada@example.com", "admin")
	page := "/admin/collections/pages/" + about
	res := ada.From(page).Post(page+"/duplicate?with=subpages", nil).AssertRedirectContains("/admin/collections/pages/")
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.status", "Page duplicated with 3 pages under it. You are editing the copy.").Etc()
	})
	id := opened(t, res)

	list, err := pages.Draft(true).Where("_path", pannier.Starts, "/about-copy").List(ctx)
	if err != nil {
		var invalid *store.InvalidError
		errors.As(err, &invalid)
		t.Fatalf("%v: %v", err, invalid.Errors)
	}
	var got []string
	for _, r := range list.Items {
		got = append(got, fmt.Sprintf("%s %s %s v%v", r[pannier.PathKey], r["title"], r["_status"], r["_version"]))
	}
	want := []string{
		"/about-copy About (copy) draft v1",
		"/about-copy/contact Contact draft v1",
		"/about-copy/team Team draft v1",
		"/about-copy/team/ada Ada draft v1",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("copies =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if copied, err := pages.Draft(true).Get(ctx, id); err != nil || copied[pannier.PathKey] != "/about-copy" {
		t.Fatalf("opened %v, %v; want the copy of About", copied, err)
	}
	// The originals are as they were.
	if n, err := pages.Draft(true).Where("_path", pannier.Starts, "/about/").List(ctx); err != nil || n.Total != 3 {
		t.Fatalf("pages under About: %v, %v", n.Total, err)
	}

	// Without ?with=subpages, the page alone.
	ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/pages/")
	if n, err := pages.Draft(true).Where("_path", pannier.Starts, "/about-copy-2/").List(ctx); err != nil || n.Total != 0 {
		t.Fatalf("pages under the second copy: %v, %v", n.Total, err)
	}

	// The API: ?with=subpages answers every copy, the page's first.
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	api.PostJSON("/api/v1/pages/"+about+"/duplicate?with=subpages", nil).AssertCreated().
		AssertJSONPath("data.0.title", "About (copy)").
		AssertJSONPath("data.0._path", "/about-copy-3").
		AssertJSONPath("data.0._status", "draft").
		AssertJSONPath("data.3._path", "/about-copy-3/team/ada")
	api.PostJSON("/api/v1/pages/"+about+"/duplicate?with=everything", nil).AssertInvalid("with")
	promo := api.PostJSON("/api/v1/promos", map[string]any{"title": "Summer"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/promos/"+promo+"/duplicate?with=subpages", nil).AssertInvalid("with")
	api.PostJSON("/api/v1/promos/"+promo+"/duplicate", nil).AssertCreated().
		AssertJSONPath("data.0.title", "Summer (copy)").AssertJSONCount("data", 1)
}

// A copy of a menu gets a free key; a redirect cannot be copied, since
// its From address can have one redirect only; a single has no copies.
func TestDuplicateKeysRedirectsAndSingles(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withTree(cfg)
		cfg.Collections = append(cfg.Collections, menus.Collection(),
			&schema.Collection{Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("site_name")}},
			&schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name", schema.Required, schema.Unique, schema.Max(12))}})
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	menu, err := sys.Collection("menus").Create(ctx, map[string]any{"title": "Main", "key": "main"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main-copy", "main-copy-2"} {
		copies, err := sys.Collection("menus").Duplicate(ctx, menu["id"].(string))
		if err != nil || copies[0]["key"] != want || copies[0]["title"] != "Main (copy)" {
			t.Fatalf("menu copy = %v, %v; want key %s", copies, err, want)
		}
	}

	// A unique title gets a number when the marked one is taken, within
	// the field's limit.
	tag, err := sys.Collection("tags").Create(ctx, map[string]any{"name": "Golang"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Golan (copy)", "Gol (copy) 2", "Gol (copy) 3"} {
		copies, err := sys.Collection("tags").Duplicate(ctx, tag["id"].(string))
		if err != nil || copies[0]["name"] != want {
			t.Fatalf("tag copy = %v, %v; want %s", copies, err, want)
		}
	}

	rule, err := sys.Collection("redirects").Create(ctx, map[string]any{"from": "/old", "to": "/new"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sys.Collection("redirects").Duplicate(ctx, rule["id"].(string))
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || !strings.Contains(fmt.Sprint(invalid.Errors), "cannot be duplicated") {
		t.Fatalf("redirect copy: %v, want refused", err)
	}

	settings, err := sys.Collection("settings").Create(ctx, map[string]any{"site_name": "Pannier"})
	if err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if _, err := sys.Collection("settings").Duplicate(ctx, settings["id"].(string)); !errors.As(err, &conflict) {
		t.Fatalf("single copy: %v, want a conflict", err)
	}
	// A reader may not duplicate; the Site reader may not write at all.
	if _, err := cms.Site().Collection("menus").Duplicate(ctx, menu["id"].(string)); err == nil {
		t.Fatal("the Site reader duplicated a menu")
	}
}

// The table duplicates the selected records, each through the same
// create, and says what it could not copy.
func TestBulkDuplicate(t *testing.T) {
	client, cms := newApp(t, withTree, nil)
	ctx := client.Context()
	sys := cms.System("test")
	var ids []string
	for _, title := range []string{"Summer", "Winter"} {
		r, err := sys.Collection("promos").Create(ctx, map[string]any{"title": title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r["id"].(string))
	}
	ada := browser(t, client, "ada@example.com", "admin")
	ada.From("/admin/collections/promos").PostJSON("/admin/collections/promos/bulk", map[string]any{"action": "duplicate", "ids": ids}).
		AssertOK().AssertJSONPath("action", "duplicate").AssertJSONPath("done", float64(2)).AssertJSONPath("refused", []any{})
	list, err := sys.Collection("promos").Sort("title").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range list.Items {
		titles = append(titles, r["title"].(string))
	}
	if want := []string{"Summer", "Summer (copy)", "Winter", "Winter (copy)"}; !slices.Equal(titles, want) {
		t.Fatalf("titles = %v, want %v", titles, want)
	}

	// Someone who may not create gets each record refused, with why.
	vera := browser(t, client, "vera@example.com", "viewer")
	vera.From("/admin/collections/promos").PostJSON("/admin/collections/promos/bulk", map[string]any{"action": "duplicate", "ids": ids[:1]}).
		AssertOK().AssertJSONPath("done", float64(0)).
		AssertJSONPath("refused.0.title", "Summer")
	// A redirect is refused with the reason.
	rule, err := sys.Collection("redirects").Create(ctx, map[string]any{"from": "/old", "to": "/new"})
	if err != nil {
		t.Fatal(err)
	}
	ada.From("/admin/collections/redirects").PostJSON("/admin/collections/redirects/bulk", map[string]any{"action": "duplicate", "ids": []string{rule["id"].(string)}}).
		AssertOK().AssertJSONPath("done", float64(0)).
		AssertJSONPath("refused.0.reason", "A redirect cannot be duplicated: each address can have one redirect only. Add a new redirect instead.")
}

// Duplicating a role makes an ordinary new role with the same permissions,
// through the same checks, with a version.
func TestDuplicateRole(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.From("/admin/roles").PostJSON("/admin/roles", map[string]any{
		"name": "writer", "label": "Writer", "description": "Writes articles.",
		"permissions": map[string]any{"articles": []string{"read", "create", "update"}},
	}).AssertRedirect("/admin/roles/writer")
	ada.From("/admin/roles/writer").Post("/admin/roles/writer/duplicate", nil).AssertRedirect("/admin/roles/writer-copy")
	ada.From("/admin/roles/writer").Post("/admin/roles/writer/duplicate", nil).AssertRedirect("/admin/roles/writer-copy-2")
	role, err := accounts.FindRole(client.Context(), "writer-copy")
	if err != nil {
		t.Fatal(err)
	}
	if role.Label != "Writer (copy)" || role.Description != "Writes articles." || !slices.Equal(role.Permissions.V["articles"], []access.Action{access.Read, access.Create, access.Update}) {
		t.Fatalf("copy = %+v", role)
	}
	if history, err := version.List(client.Context(), role.TableName(), role.ID); err != nil || len(history) != 1 || history[0].Op != version.Created {
		t.Fatalf("history = %v, %v", history, err)
	}

	// An editor may not create roles; nor copy one their role does not
	// cover, even with permission to create roles.
	vera := browser(t, client, "vera@example.com", "editor")
	vera.From("/admin/roles").Post("/admin/roles/writer/duplicate", nil).AssertRedirect("/admin/roles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.error", func(s string) bool { return strings.Contains(s, "may not create roles") }).Etc()
	})
	ada.From("/admin/roles").PostJSON("/admin/roles", map[string]any{
		"name": "roler", "label": "Role keeper", "permissions": map[string]any{access.Roles: []string{"read", "create"}},
	}).AssertRedirect("/admin/roles/roler")
	roler := browser(t, client, "rob@example.com", "roler")
	roler.From("/admin/roles").Post("/admin/roles/writer/duplicate", nil).AssertRedirect("/admin/roles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.error", func(s string) bool { return strings.Contains(s, "Writer") }).Etc()
	})
	if _, err := accounts.FindRole(client.Context(), "writer-copy-3"); err == nil {
		t.Fatal("a role was copied by someone whose role does not cover it")
	}
}
