package tests

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Content localisation over HTTP and through the local API (ADR 0029).

func withLocales(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "fr", Label: "Français"},
		{Code: "de", Label: "Deutsch"},
	}
	cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "pages", Singular: "Page", Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Localized),
		schema.Slug("slug", "title", schema.Unique, schema.Localized),
		schema.Group("sections", []*schema.Field{schema.Text("heading")}, schema.Localized),
		schema.Integer("rank"),
	}})
}

func TestAPILocales(t *testing.T) {
	client, cms := newApp(t, withLocales, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	id := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "rank": 1}).
		AssertCreated().
		AssertJSONPath("_locale", "en").
		AssertJSONPath("_locales", []any{"en"}).
		JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/pages/"+id+"?locale=de", map[string]any{"title": "Hallo"}).
		AssertOK().
		AssertJSONPath("title", "Hallo").
		AssertJSONPath("slug", "hallo").
		AssertJSONPath("_locale", "de").
		AssertJSONPath("_locales", []any{"en", "de"})
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr").AssertOK().
		AssertJSONPath("title", "Hello").
		AssertJSONPath("_fallback.title", "en")
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr&fallback=false").AssertOK().AssertJSONPath("title", nil)
	all := api.GetJSON("/api/v1/pages/" + id + "?locale=*").AssertOK()
	all.AssertJSONPath("title.de", "Hallo").AssertJSONPath("title.fr", nil)
	if body := all.Body; !strings.Contains(body, `"title":{"en":"Hello","fr":null,"de":"Hallo"}`) {
		t.Fatalf("locales in configured order: %s", body)
	}
	api.GetJSON("/api/v1/pages/"+id+"?locale=xx").AssertUnprocessable().
		AssertJSONPath("errors.locale.0", `There is no locale "xx". Use one of: en, fr, de, or * for every locale.`)
	api.GetJSON("/api/v1/pages?filter[_locales][any]=de,fr").AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/pages?filter[_locales][none]=de").AssertOK().AssertJSONCount("data", 0)
	api.GetJSON("/api/v1/pages?locale=de&filter[slug]=hallo").AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/pages?locale=fr&filter[slug]=hallo").AssertOK().AssertJSONCount("data", 0)

	api.PatchJSON("/api/v1/pages/"+id+"?locale=*", map[string]any{"title": map[string]any{"en": "", "fr": "Bonjour"}}).
		AssertUnprocessable().
		AssertInvalidMessage("title.en", "The title field is required.")
	api.PatchJSON("/api/v1/pages/"+id+"?locale=*", map[string]any{"title": map[string]any{"fr": "Bonjour"}, "slug": map[string]any{"fr": "geia"}}).AssertOK()
	api.GetJSON("/api/v1/pages/"+id+"/versions").AssertOK().AssertJSONPath("data.0.changed", []any{"slug.fr", "title.fr"})

	api.DeleteJSON("/api/v1/pages/"+id+"/locales/de").AssertOK().AssertJSONPath("title", "Hello").AssertJSONPath("_locales", []any{"en", "fr"})
	// The version says which translation went (ADR 0052).
	api.GetJSON("/api/v1/pages/"+id+"/versions").AssertOK().AssertJSONPath("data.0.cause.removed_locale", "de")
	api.DeleteJSON("/api/v1/pages/" + id + "/locales/de").AssertNotFound()

	// A role limited to German.
	client.Command("pannier:role translator --label Translator --allow *=read,create,update --locales de").AssertSuccessful()
	translator := client.WithToken(testkit.Token(t, client, "tom@example.com", "translator"))
	translator.PatchJSON("/api/v1/pages/"+id+"?locale=de", map[string]any{"title": "Hallo"}).AssertOK()
	translator.PatchJSON("/api/v1/pages/"+id, map[string]any{"title": "Hi"}).
		AssertForbidden().
		AssertJSONPath("message", "The Translator role may not edit English.")
	translator.PatchJSON("/api/v1/pages/"+id+"?locale=fr", map[string]any{"title": "Bonjour à toi"}).AssertForbidden()
	// Collections without localized fields are not limited.
	translator.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated()

	// The local API.
	ctx := client.Context()
	pages := cms.System("test").Collection("pages")
	r, err := pages.Locale("de").Get(ctx, id)
	if err != nil || r["title"] != "Hallo" {
		t.Fatalf("in German = %v, %v", r, err)
	}
	r, err = pages.Locale("fr").Fallback(false).Where("_locales", pannier.Any, "fr").First(ctx)
	if err != nil || r["title"] != "Bonjour" || r["sections"] == nil {
		t.Fatalf("in French = %v, %v", r, err)
	}
	r, err = pages.Locale("*").Update(ctx, id, map[string]any{"title": map[string]any{"de": "Servus"}})
	if err != nil || r["title"].(store.ByLocale)["de"] != "Servus" {
		t.Fatalf("written in every locale = %v, %v", r, err)
	}
	if _, err := pages.DeleteLocale(ctx, id, "de"); err != nil {
		t.Fatal(err)
	}
}
