package tests

import (
	"bytes"
	"html/template"
	"image"
	pngenc "image/png"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

func pngData(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := pngenc.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pannierReadIn(locale string) store.ReadOptions { return store.ReadOptions{Locale: locale} }

func mediaQueryIn(locale string) store.MediaQuery { return store.MediaQuery{Locale: locale} }

// Alt text and captions per language (ADR 0055, section 6): the media API
// takes ?locale= as records do, the admin's file dialog edits the language
// on view, and every read that shows a file's alt text follows the read's
// locale.

// photoRoomsInLanguages is Fernhallow's rooms in English, German and
// Spanish, with a cover and rich text that may hold images.
func photoRoomsInLanguages(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "de", Label: "Deutsch"},
		{Code: "es", Label: "Español"},
	}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "rooms", Singular: "Room", SEO: &schema.SEO{Image: "cover"}, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.Media("cover", schema.Accept("image/*")),
			schema.RichText("body", schema.Localized, schema.AllowImages),
		}},
	)
	cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true),
		Routes: map[string]pannier.Route{"rooms": {Path: "/rooms/{slug}"}}}
}

func TestMediaAPITakesLocale(t *testing.T) {
	client, _ := newApp(t, photoRoomsInLanguages, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	// An upload in German writes German alt text and answers in German.
	up := api.Upload("/api/v1/media?locale=de", url.Values{"alt": {"Das Eichenzimmer"}, "caption": {"Eiche"}},
		webtest.File{Field: "file", Name: "oak.png", Content: pngData(t, 8, 6)}).AssertCreated()
	item := up.JSON[map[string]any]()
	id := item["id"].(string)
	if item["alt"] != "Das Eichenzimmer" || item["caption"] != "Eiche" {
		t.Fatalf("uploaded in de: %v", item)
	}
	// English has none of its own; Spanish falls back to English.
	api.GetJSON("/api/v1/media/"+id).AssertOK().AssertJSONPath("alt", nil).AssertJSONPath("caption", nil)
	api.PatchJSON("/api/v1/media/"+id, map[string]any{"alt": "The oak room"}).AssertOK().AssertJSONPath("alt", "The oak room")
	api.GetJSON("/api/v1/media/"+id+"?locale=es").AssertOK().AssertJSONPath("alt", "The oak room")
	api.GetJSON("/api/v1/media/"+id+"?locale=es&fallback=false").AssertOK().AssertJSONPath("alt", nil)
	api.GetJSON("/api/v1/media/"+id+"?locale=de").AssertOK().AssertJSONPath("alt", "Das Eichenzimmer").AssertJSONPath("caption", "Eiche")

	// Every locale at once, read and written.
	api.GetJSON("/api/v1/media/"+id+"?locale=*").AssertOK().
		AssertJSONPath("alt.en", "The oak room").AssertJSONPath("alt.de", "Das Eichenzimmer").AssertJSONPath("alt.es", nil)
	api.PatchJSON("/api/v1/media/"+id+"?locale=*", map[string]any{"alt": map[string]any{"es": "La habitación del roble", "de": nil}}).AssertOK().
		AssertJSONPath("alt.es", "La habitación del roble").AssertJSONPath("alt.de", nil)
	api.PatchJSON("/api/v1/media/"+id+"?locale=de", map[string]any{"caption": "Das Eichenzimmer am Morgen"}).AssertOK().
		AssertJSONPath("alt", "The oak room").AssertJSONPath("caption", "Das Eichenzimmer am Morgen")
	api.GetJSON("/api/v1/media?locale=es&search=roble").AssertOK().
		AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.alt", "La habitación del roble")

	// Mistakes.
	api.GetJSON("/api/v1/media/" + id + "?locale=xx").AssertUnprocessable()
	api.PatchJSON("/api/v1/media/"+id+"?locale=xx", map[string]any{"alt": "?"}).AssertUnprocessable()
	bad := api.PatchJSON("/api/v1/media/"+id+"?locale=*", map[string]any{"alt": map[string]any{"xx": "?"}}).AssertUnprocessable()
	if errs := bad.JSON[map[string]any]()["errors"].(map[string]any); errs["alt.xx"] == nil {
		t.Errorf("errors = %v", errs)
	}

	// The history names each language's change.
	versions := api.GetJSON("/api/v1/media/" + id + "/versions").AssertOK().JSON[map[string]any]()["data"].([]any)
	changed := versions[0].(map[string]any)["changed"].([]any)
	if len(changed) != 1 || changed[0] != "caption.de" {
		t.Errorf("last change = %v", changed)
	}

	// OpenAPI documents the parameter and the shapes.
	doc := api.GetJSON("/api/v1/openapi.json").AssertOK().JSON[map[string]any]()
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, name := range []string{"MediaAllLocales", "MediaAllLocalesInput", "MediaTexts"} {
		if schemas[name] == nil {
			t.Errorf("no %s in OpenAPI", name)
		}
	}
}

func TestMediaTextsFollowTheReadsLocale(t *testing.T) {
	client, cms := newApp(t, photoRoomsInLanguages, nil)
	ctx := client.Context()
	sys := cms.System("test")
	photo, err := sys.Upload(ctx, pngFile(t, "oak.png", 1200, 630), map[string]any{
		"alt":     map[string]any{"en": "The oak room", "de": "Das Eichenzimmer"},
		"caption": map[string]any{"en": "Oak, by the garden"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := photo["id"].(string)
	body := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "image", "attrs": map[string]any{"media": id}},
		map[string]any{"type": "image", "attrs": map[string]any{"media": id, "decorative": true}},
	}}
	rooms := sys.Collection("rooms")
	room, err := rooms.Create(ctx, map[string]any{"title": "Oak", "cover": id, "body": body})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Locale("de").Update(ctx, room["id"].(string), map[string]any{"title": "Eiche", "body": body}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ locale, alt, caption string }{
		{"en", "The oak room", "Oak, by the garden"},
		{"de", "Das Eichenzimmer", "Oak, by the garden"},
		{"es", "The oak room", "Oak, by the garden"},
	} {
		r, err := rooms.Locale(c.locale).Expand("cover").Get(ctx, room["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		// Media.Alt and Media.Caption, as views use them.
		m, ok := pannier.MediaOf(r["cover"])
		if !ok || m.Alt != c.alt || m.Caption != c.caption {
			t.Errorf("%s: cover %+v", c.locale, m)
		}
		// The share image's alt text.
		if img := r[pannier.SEOKey].(*seo.Meta).Image; img == nil || img.Alt != c.alt {
			t.Errorf("%s: share image %+v", c.locale, img)
		}
		// An image in rich text without alt text of its own shows its
		// file's; a decorative image stays decorative.
		doc, ok := r["body"].(*richtext.Node)
		if !ok {
			t.Fatalf("%s: body %T", c.locale, r["body"])
		}
		html := string(richtext.HTML(doc))
		if !strings.Contains(html, `alt="`+template.HTMLEscapeString(c.alt)+`"`) || !strings.Contains(html, `alt=""`) {
			t.Errorf("%s: rendered %s", c.locale, html)
		}
	}

	// A read of every language gives the file's texts by language where it
	// is expanded; in rich text, which is one language's, each document's
	// images have that language's, as a string.
	r, err := rooms.Locale(schema.AllLocales).Expand("cover").Get(ctx, room["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if alt, _ := r["cover"].(store.Record)["alt"].(store.ByLocale); alt["de"] != "Das Eichenzimmer" || alt["en"] != "The oak room" {
		t.Errorf("every language: cover alt = %v", alt)
	}
	for code, alt := range map[string]string{"en": "The oak room", "de": "Das Eichenzimmer"} {
		doc, _ := r["body"].(store.ByLocale)[code].(*richtext.Node)
		if html := string(richtext.HTML(doc)); !strings.Contains(html, `alt="`+alt+`"`) {
			t.Errorf("every language: %s renders %s", code, html)
		}
	}

	// The admin's file dialog: the language on view's own texts, every
	// language's, and where a missing one falls back to.
	b := browser(t, client, "edith@example.com", "admin")
	b.Get("/admin/media/" + id + "?locale=de").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.item.alt", "Das Eichenzimmer").
			Equals("selected.texts.alt.en", "The oak room").Equals("selected.texts.alt.es", nil).
			Equals("selected.fallback.caption.locale", "en").Equals("selected.fallback.caption.value", "Oak, by the garden").
			Missing("selected.fallback.alt").Etc()
	})
	// Saving in German writes German only; an empty text clears German's,
	// so it falls back again rather than being saved as a translation.
	b.From("/admin/media/"+id+"?locale=de").PatchJSON("/admin/media/"+id+"?locale=de", map[string]any{"alt": "", "caption": "Eiche am Garten"}).
		AssertRedirect("/admin/media/" + id + "?locale=de")
	got, err := engine.Store(cms).GetMedia(ctx, cms.System("test").Principal(), id, pannierReadIn("*"))
	if err != nil {
		t.Fatal(err)
	}
	alt, caption := got["alt"].(store.ByLocale), got["caption"].(store.ByLocale)
	if alt["en"] != "The oak room" || alt["de"] != nil || caption["de"] != "Eiche am Garten" || caption["en"] != "Oak, by the garden" {
		t.Errorf("after the admin's save: alt %v, caption %v", alt, caption)
	}
}

// Seeds give alt and caption as one text or an object by locale, still in
// format 1.
func TestSeedMediaTextsPerLocale(t *testing.T) {
	files := fstest.MapFS{
		"seed/seed.json": seedFile(`{"format": 1, "name": "fernhallow", "order": []}`),
		"seed/media/media.json": seedFile(`[
  {"file": "oak.png", "alt": {"en": "The oak room", "de": "Das Eichenzimmer"}, "caption": {"en": "Oak", "de": "Eiche"}, "licence": "CC0-1.0", "source": "https://example.com", "author": "Fernhallow"},
  {"file": "ash.png", "alt": "The ash room", "caption": "Ash", "licence": "CC0-1.0", "source": "https://example.com", "author": "Fernhallow"}
]`),
		"seed/media/oak.png": &fstest.MapFile{Data: pngData(t, 4, 3)},
		"seed/media/ash.png": &fstest.MapFile{Data: pngData(t, 5, 3)},
	}
	// Each app in a subtest: an app holds its database until its test
	// ends, so two in one test wait for each other on PostgreSQL.
	t.Run("loads", func(t *testing.T) {
		client, cms := newApp(t, func(cfg *pannier.Config) {
			photoRoomsInLanguages(cfg)
			cfg.Seeds = []pannier.Seed{{Name: "fernhallow", Files: files}}
		}, nil)
		client.Command("pannier:seed").AssertSuccessful()
		ctx := client.Context()
		page, err := engine.Store(cms).ListMedia(ctx, cms.System("test").Principal(), mediaQueryIn("de"))
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]map[string]any{}
		for _, item := range page.Items {
			byName[item["filename"].(string)] = item
		}
		if oak := byName["oak.png"]; oak["alt"] != "Das Eichenzimmer" || oak["caption"] != "Eiche" {
			t.Errorf("oak in German: %v", oak)
		}
		if ash := byName["ash.png"]; ash["alt"] != "The ash room" || ash["caption"] != "Ash" {
			t.Errorf("ash in German falls back: %v", ash)
		}
		// A second run changes nothing.
		client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputContains("unchanged")
	})

	// An object names only the site's locales, and needs the default's.
	for _, c := range []struct{ name, alt, want string }{
		{"another locale", `{"fr": "Le salon"}`, `names the locale "fr"`},
		{"no default", `{"de": "Das Eichenzimmer"}`, "needs alt text in en"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bad := fstest.MapFS{}
			for k, v := range files {
				bad[k] = v
			}
			bad["seed/media/media.json"] = seedFile(`[{"file": "oak.png", "alt": ` + c.alt + `, "licence": "CC0-1.0", "source": "https://example.com", "author": "F"},
  {"file": "ash.png", "alt": "Ash", "licence": "CC0-1.0", "source": "https://example.com", "author": "F"}]`)
			client, _ := newApp(t, func(cfg *pannier.Config) {
				photoRoomsInLanguages(cfg)
				cfg.Seeds = []pannier.Seed{{Name: "fernhallow", Files: bad}}
			}, nil)
			client.Command("pannier:seed").AssertFailed().AssertErrorOutputContains(c.want)
		})
	}
}

// The agents' tools read and write a locale's texts.
func TestAgentMediaTextsPerLocale(t *testing.T) {
	client, cms := agentApp(t, func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "de", Label: "Deutsch"}}
	})
	photo, err := cms.System("test").Upload(client.Context(), pngFile(t, "oak.png", 4, 3), map[string]any{"alt": "The oak room"})
	if err != nil {
		t.Fatal(err)
	}
	id := photo["id"].(string)
	token := testkit.AgentToken(t, client, "ada@example.com", "editor", "--name Alt-writer")
	s := testkit.Connect(t, client, token, "")
	missing := testkit.MustCall(t, s, "list_media", map[string]any{"missing_alt": true, "locale": "de"})["data"].([]any)
	if len(missing) != 1 {
		t.Fatalf("missing in German: %v", missing)
	}
	testkit.MustCall(t, s, "update_media", map[string]any{"id": id, "locale": "de", "alt": "Das Eichenzimmer", "caption": "Eiche"})
	de := testkit.MustCall(t, s, "get_media", map[string]any{"id": id, "locale": "de"})["data"].(map[string]any)
	en := testkit.MustCall(t, s, "get_media", map[string]any{"id": id})["data"].(map[string]any)
	if de["alt"] != "Das Eichenzimmer" || de["caption"] != "Eiche" || en["alt"] != "The oak room" || en["caption"] != nil {
		t.Errorf("de %v, en %v", de, en)
	}
}
