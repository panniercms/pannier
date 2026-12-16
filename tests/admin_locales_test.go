package tests

import (
	"net/url"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Content localisation in the admin (ADR 0029, phase 2).

// withAdminLocales is withLocales and a collection with drafts whose
// records point at each other, for titles that exist in one locale only.
func withAdminLocales(cfg *pannier.Config) {
	withLocales(cfg)
	cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{
		schema.Text("title", schema.Localized),
		schema.Relation("related", "posts"),
	}})
}

// A collection without localized fields, on a site with several locales,
// has no locale props: the editor read an empty object as a localized
// record and showed a blank page.
func TestAdminLocalesUnlocalizedCollection(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")

	id := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	ada.Get("/admin/collections/authors/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.name", "Ada").Missing("document.locale").Etc()
	})
}

func TestAdminLocalesEditor(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")

	id := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "rank": 1}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+id+"?locale=de", map[string]any{"title": "Hallo"}).AssertOK()
	// English changes after the German translation: German is out of date.
	api.PatchJSON("/api/v1/pages/"+id, map[string]any{"title": "Hello again"}).AssertOK()
	page := "/admin/collections/pages/" + id

	ada.Get(page + "?locale=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.locales.0.code", "en").
			Equals("pannier.locales.0.default", true).
			Equals("pannier.locales.1.label", "Français").
			Equals("collection.fields.0.localized", true).
			Equals("collection.fields.3.localized", false).
			Equals("document.record.title", "Hallo").
			Equals("document.record._locale", "de").
			Equals("document.locale.current", "de").
			Equals("document.locale.values.title.en", "Hello again").
			Equals("document.locale.values.title.de", "Hallo").
			Equals("document.locale.values.title.fr", nil).
			Equals("document.locale.locales.en.missing", false).
			Equals("document.locale.locales.fr.missing", true).
			Equals("document.locale.locales.de.missing", false).
			Equals("document.locale.locales.de.outdated", []any{"title"}).
			Equals("document.locale.locales.en.outdated", []any{}).
			Equals("document.locale.locales.de.canEdit", true).Etc()
	})
	// French has no values: the title falls back to English.
	ada.Get(page + "?locale=fr").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Hello again").
			Equals("document.record._fallback.title", "en").
			Equals("document.locale.current", "fr").Etc()
	})
	// A code that is not a locale shows the default one.
	ada.Get(page + "?locale=xx").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.locale.current", "en").Equals("document.record.title", "Hello again").Etc()
	})

	// Saving in a locale writes that locale; the way back keeps it.
	ada.From(page+"?locale=fr").PatchJSON(page+"?locale=fr", map[string]any{"title": "Bonjour", "_version": 3}).
		AssertRedirect(page + "?locale=fr")
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr").AssertOK().AssertJSONPath("title", "Bonjour").AssertJSONPath("rank", float64(1))
	api.GetJSON("/api/v1/pages/"+id).AssertOK().AssertJSONPath("title", "Hello again")
	// Clearing a translation sends null, so the fallback comes back.
	ada.From(page+"?locale=fr").PatchJSON(page+"?locale=fr", map[string]any{"title": nil}).AssertRedirect(page + "?locale=fr")
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr").AssertOK().AssertJSONPath("title", "Hello again").AssertJSONPath("_fallback.title", "en")

	// Copying a list from English keeps the items' keys.
	api.PatchJSON("/api/v1/pages/"+id, map[string]any{"sections": []any{map[string]any{"heading": "One"}}}).AssertOK()
	sections := api.GetJSON("/api/v1/pages/" + id).AssertOK().JSON[map[string]any]()["sections"].([]any)
	key := sections[0].(map[string]any)["_key"].(string)
	ada.From(page+"?locale=de").PatchJSON(page+"?locale=de", map[string]any{"sections": sections}).AssertRedirect(page + "?locale=de")
	api.GetJSON("/api/v1/pages/"+id+"?locale=de&fallback=false").AssertOK().AssertJSONPath("sections.0._key", key)

	// A new German save brings German up to date.
	ada.From(page+"?locale=de").PatchJSON(page+"?locale=de", map[string]any{"title": "Hallo wieder"}).AssertRedirect(page + "?locale=de")
	ada.Get(page + "?locale=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.locale.locales.de.outdated", []any{}).Etc()
	})
	// Old versions show their own locale state.
	ada.Get(page + "/versions/1?locale=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.locale.locales.de.missing", true).
			Equals("document.locale.values.title.en", "Hello").
			Equals("document.record.title", "Hello").Etc()
	})
}

func TestAdminLocalesForALimitedRole(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	id := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "rank": 1}).AssertCreated().JSON[map[string]any]()["id"].(string)
	client.Command("pannier:role translator --label Translator --allow *=read,create,update --locales de").AssertSuccessful()
	tom := browser(t, client, "tom@example.com", "translator")
	page := "/admin/collections/pages/" + id

	tom.Get(page + "?locale=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.locale.locales.de.canEdit", true).
			Equals("document.locale.locales.fr.canEdit", false).
			Equals("document.locale.locales.fr.reason", "The Translator role may not edit Français.").
			// Shared fields count as the default locale, so they are
			// read-only for this role, with the reason.
			Equals("document.locale.locales.en.canEdit", false).
			Equals("document.locale.locales.en.reason", "The Translator role may not edit English.").Etc()
	})
	tom.From(page+"?locale=de").PatchJSON(page+"?locale=de", map[string]any{"title": "Hallo"}).AssertRedirect(page + "?locale=de")
	api.GetJSON("/api/v1/pages/"+id+"?locale=de").AssertOK().AssertJSONPath("title", "Hallo")
	// A shared field, even sent from the German editor, is English's.
	tom.From(page+"?locale=de").PatchJSON(page+"?locale=de", map[string]any{"rank": 5}).AssertRedirect(page + "?locale=de").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "The Translator role may not edit English.").Etc()
		})
	api.GetJSON("/api/v1/pages/"+id).AssertOK().AssertJSONPath("rank", float64(1))
}

func TestAdminLocalesTable(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	translated := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "rank": 1}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+translated+"?locale=de", map[string]any{"title": "Hallo"}).AssertOK()
	api.PostJSON("/api/v1/pages", map[string]any{"title": "World", "rank": 2}).AssertCreated()

	// The table shows the locale's values, after fallback.
	ada.Get("/admin/collections/pages?locale=de&sort=rank").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.data.0.title", "Hallo").
			Equals("list.page.data.1.title", "World").
			Equals("list.page.data.1._fallback.title", "en").Etc()
	})
	// Missing in German.
	ada.Get("/admin/collections/pages?locale=de&filter[_locales][none]=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.total", float64(1)).
			Equals("list.page.data.0.title", "World").
			Equals("list.filters.0.path", "_locales").
			Equals("list.filters.0.op", "none").Etc()
	})
	// The document keeps the table's locale in its links.
	ada.Get("/admin/collections/pages/" + translated + "?locale=de&sort=rank").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.neighbours.next.title", "World").Etc()
	})
	ada.From("/admin/collections/pages/" + translated + "?locale=de&sort=rank").
		Delete("/admin/collections/pages/" + translated + "?locale=de&sort=rank").
		AssertRedirect("/admin/collections/pages?" + url.Values{"locale": {"de"}, "sort": {"rank"}}.Encode())
}

func TestAdminLocalesTitlesFallBack(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	english := api.PostJSON("/api/v1/posts", map[string]any{"title": "English"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	// A draft with a title in French only, pointing at the English one.
	french := api.PostJSON("/api/v1/posts?locale=*", map[string]any{"title": map[string]any{"fr": "Seulement en français"}, "related": english}).
		AssertCreated().JSON[map[string]any]()["id"].(string)

	// Home's recent activity and the Activity page.
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.recent.data.activity.0.id", french).Equals("widgets.recent.data.activity.0.title", "Seulement en français").Etc()
	})
	ada.Get("/admin/activity").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("groups.0.entries.0.subject_id", french).Equals("groups.0.entries.0.title", "Seulement en français").Etc()
	})
	// The table, in English, says where the title came from.
	ada.Get("/admin/collections/posts?sort=-_created_at").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.data.0.title", "Seulement en français").Equals("list.page.data.0._fallback.title", "fr").Etc()
	})
	// "Used by" on the English post, and the relation picker's options.
	ada.Get("/admin/collections/posts/" + english).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.usedBy.records.0.id", french).
			Equals("document.usedBy.records.0.title", "Seulement en français").
			Where("document.options.related", func(options []any) bool {
				for _, o := range options {
					if o.(map[string]any)["id"] == french {
						return o.(map[string]any)["title"] == "Seulement en français"
					}
				}
				return false
			}).Etc()
	})
	// The command palette and record pickers.
	// Sorted by the English title, which the French post has not: SQLite
	// puts it first, PostgreSQL last.
	results := ada.GetJSON("/admin/search?collection=posts&q=").AssertOK().AssertJSONCount("results", 2).
		JSON[map[string]any]()["results"].([]any)
	titles := map[any]any{}
	for _, r := range results {
		titles[r.(map[string]any)["id"]] = r.(map[string]any)["title"]
	}
	if titles[french] != "Seulement en français" || titles[english] != "English" {
		t.Errorf("picker titles = %v, want each post's title", titles)
	}
	ada.GetJSON("/admin/search?q="+url.QueryEscape("français")+"&locale=fr").AssertOK().AssertJSONPath("results.0.title", "Seulement en français")
	// Coming up on the dashboard.
	at := client.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	ada.From("/admin/collections/posts/"+french).PutJSON("/admin/collections/posts/"+french+"/schedule", map[string]any{"publish_at": at, "_version": 1}).
		AssertRedirect("/admin/collections/posts/" + french)
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.coming-up.data.upcoming.0.id", french).Equals("widgets.coming-up.data.upcoming.0.title", "Seulement en français").Etc()
	})
}

// The command palette finds a localized title in any locale, shows the one
// that matched with its locale, and keeps statuses and permissions.
func TestAdminSearchFindsTitlesInEveryLocale(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	search := func(b *laraveltest.Client, q, locale string) *webtest.Response {
		t.Helper()
		path := "/admin/search?q=" + url.QueryEscape(q)
		if locale != "" {
			path += "&locale=" + locale
		}
		return b.GetJSON(path).AssertOK()
	}

	older := api.PostJSON("/api/v1/posts", map[string]any{"title": "Analytical notes"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	notes := api.PostJSON("/api/v1/posts?locale=*", map[string]any{
		"title": map[string]any{"en": "Notes", "fr": "La machine analytique de Babbage"},
	}).AssertCreated().JSON[map[string]any]()["id"].(string)

	// From the English admin, the French title finds it, shown in French.
	search(ada, "Analytique", "").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).
			Equals("results.0.id", notes).
			Equals("results.0.title", "La machine analytique de Babbage").
			Equals("results.0.locale", "fr").
			Equals("results.0.status", "draft").Etc()
	})
	// A title in the page's locale says so; the newest edit comes first.
	search(ada, "notes", "").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 2).
			Equals("results.0.id", notes).Equals("results.0.title", "Notes").Equals("results.0.locale", "en").
			Equals("results.1.id", older).Equals("results.1.title", "Analytical notes").Etc()
	})
	// From the French admin, a French title before an English one.
	search(ada, "Babbage", "fr").AssertJSONPath("results.0.locale", "fr")
	search(ada, "notes", "fr").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 2).Equals("results.0.title", "Notes").Equals("results.0.locale", "en").
			Equals("results.1.title", "Analytical notes").Equals("results.1.locale", "en").Etc()
	})

	// Published, then retitled in French on the working copy only: the
	// draft-only French title is found by those who may preview, and the
	// published one by everyone who may read.
	api.PostJSON("/api/v1/posts/"+notes+"/publish", nil).AssertOK()
	api.PatchJSON("/api/v1/posts/"+notes+"?locale=fr", map[string]any{"title": "Titre provisoire"}).AssertOK()
	search(ada, "Provisoire", "").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.id", notes).
			Equals("results.0.title", "Titre provisoire").
			Equals("results.0.locale", "fr").
			Equals("results.0.status", "changed").Etc()
	})
	search(ada, "Analytique", "").AssertJSONCount("results", 0)
	client.Command("pannier:role reader --label Reader --allow *=read").AssertSuccessful()
	rhea := browser(t, client, "rhea@example.com", "reader")
	search(rhea, "Provisoire", "").AssertJSONCount("results", 0)
	search(rhea, "Analytique", "").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.id", notes).
			Equals("results.0.title", "La machine analytique de Babbage").
			Missing("results.0.status").Etc()
	})

	// A role limited to German still reads, and finds, every locale.
	client.Command("pannier:role translator --label Translator --allow *=read,preview,update --locales de").AssertSuccessful()
	tom := browser(t, client, "tom@example.com", "translator")
	search(tom, "Provisoire", "de").AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.id", notes).Equals("results.0.locale", "fr").Etc()
	})
	// A record picker keeps searching the page's locale.
	ada.GetJSON("/admin/search?collection=posts&q="+url.QueryEscape("Provisoire")).AssertOK().AssertJSONCount("results", 0)
}

// What a version changed names a localized field with its locale
// ("slug.fr"); Home and Activity send the fields' labels to name it.
func TestAdminChangedFieldsHaveLabels(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	id := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "rank": 1}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+id+"?locale=fr", map[string]any{"slug": "geia"}).AssertOK()

	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.recent.data.activity.0.changed", []any{"slug.fr"}).
			Equals("widgets.recent.data.fieldNames.pages.fields.1.name", "slug").
			Equals("widgets.recent.data.fieldNames.pages.fields.1.label", "Slug").
			Equals("pannier.locales.1.code", "fr").
			Equals("pannier.locales.1.label", "Français").Etc()
	})
	ada.Get("/admin/activity").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("groups.0.entries.0.changed", []any{"slug.fr"}).
			Where("collections", func(collections []any) bool {
				for _, c := range collections {
					if c := c.(map[string]any); c["name"] == "pages" {
						field := c["fields"].([]any)[1].(map[string]any)
						return field["name"] == "slug" && field["label"] == "Slug"
					}
				}
				return false
			}).Etc()
	})
}

func TestAdminRoleLocales(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.PostJSON("/admin/roles", map[string]any{
		"name": "translators", "label": "Translators", "permissions": map[string]any{"*": []string{"read", "update"}},
		"locales": []string{"de", "fr"},
	}).AssertRedirect("/admin/roles/translators")
	ada.Get("/admin/roles/translators").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.role.locales", []any{"de", "fr"}).Etc()
	})
	// A form without locales keeps them; an empty list means every locale.
	ada.From("/admin/roles/translators").PatchJSON("/admin/roles/translators", map[string]any{
		"label": "Translators", "permissions": map[string]any{"*": []string{"read", "update"}},
	}).AssertRedirect("/admin/roles/translators")
	ada.Get("/admin/roles/translators").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.role.locales", []any{"de", "fr"}).Etc()
	})
	ada.From("/admin/roles/translators").PatchJSON("/admin/roles/translators", map[string]any{
		"label": "Translators", "permissions": map[string]any{"*": []string{"read", "update"}}, "locales": []string{},
	}).AssertRedirect("/admin/roles/translators")
	ada.Get("/admin/roles/translators").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.role.locales", []any{}).Etc()
	})
	ada.From("/admin/roles/translators").PatchJSON("/admin/roles/translators", map[string]any{
		"label": "Translators", "permissions": map[string]any{"*": []string{"read"}}, "locales": []string{"es"},
	}).AssertUnprocessable().AssertJSONPath("errors.locales.0", `There is no locale "es". Use one of: en, fr, de.`)
}

func TestAdminWithOneLocaleHasNoLocales(t *testing.T) {
	client := newClientWith(t, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/collections/articles/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.locales", []any{}).Missing("document.locale").Etc()
	})
}

func TestAdminDuplicateKeepsTranslations(t *testing.T) {
	client, _ := newApp(t, withAdminLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	id := api.PostJSON("/api/v1/pages?locale=*", map[string]any{
		"title": map[string]any{"en": "Hello", "de": "Hallo"}, "slug": map[string]any{"en": "hello", "de": "hallo"}, "rank": 1,
	}).AssertCreated().JSON[map[string]any]()["id"].(string)
	page := "/admin/collections/pages/" + id
	ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/pages/")
	copies := api.GetJSON("/api/v1/pages?locale=*&sort=-_created_at").AssertOK().JSON[map[string]any]()["data"].([]any)
	copied := copies[0].(map[string]any)
	if copied["id"] == id {
		t.Fatalf("the newest page is the original")
	}
	title := copied["title"].(map[string]any)
	// Each language's copy is marked in that language's admin catalogue.
	if title["en"] != "Hello (copy)" || title["de"] != "Hallo (Kopie)" || title["fr"] != nil {
		t.Errorf("copied title = %v, want each locale's with its own word for copy", title)
	}
	// Unique values are made again, in each locale.
	slug := copied["slug"].(map[string]any)
	if slug["en"] == "hello" || slug["de"] == "hallo" {
		t.Errorf("copied slug = %v, want new ones", slug)
	}
}

// The editor gets the media items of every locale, so the side-by-side
// compare (ADR 0029, note of 2026-12-10) shows the other language's image
// by its name: a localized media field, and one inside a localized group.
func TestAdminLocalesMediaOfEveryLocale(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withLocales(cfg)
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "posters", Singular: "Poster", Fields: []*schema.Field{
			schema.Text("title", schema.Localized),
			schema.Media("image", schema.Localized),
			schema.Group("slides", []*schema.Field{schema.Media("picture")}, schema.Localized),
		}})
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	upload := func(name string) string {
		t.Helper()
		r, err := sys.Upload(ctx, pngFile(t, name, 2, 2), nil)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	english, french, slide := upload("english.png"), upload("french.png"), upload("slide.png")
	poster, err := sys.Collection("posters").Create(ctx, map[string]any{"title": "Hello", "image": english})
	if err != nil {
		t.Fatal(err)
	}
	id := poster["id"].(string)
	if _, err := sys.Collection("posters").Locale("fr").Update(ctx, id, map[string]any{
		"title": "Bonjour", "image": french, "slides": []any{map[string]any{"picture": slide}},
	}); err != nil {
		t.Fatal(err)
	}

	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/collections/posters/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.media."+english+".filename", "english.png").
			Equals("document.media."+french+".filename", "french.png").
			Equals("document.media."+slide+".filename", "slide.png").Etc()
	})
}
