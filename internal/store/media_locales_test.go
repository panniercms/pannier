package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Alt text and captions per language (ADR 0055, section 6; ADR 0029,
// phase 3): the default locale's in the media table, the others in
// pannier_media_locales, read along each locale's chain.

// mediaTranslator may change the library's texts in German only.
var mediaTranslator = access.Principal{Kind: access.User, ID: "u8", Name: "Tom", Role: "media-translators"}

func roomsWithPhotos(localized bool) []*schema.Collection {
	loc := func(*schema.Field) {}
	if localized {
		loc = schema.Localized
	}
	return []*schema.Collection{{Name: "rooms", Fields: []*schema.Field{
		schema.Text("title", schema.Required, loc),
		schema.Media("cover", schema.Accept("image/*")),
		schema.RichText("body", loc, schema.AllowImages),
	}}}
}

func setupMediaLocales(t *testing.T, settings schema.LocaleSettings) (context.Context, *store.Store) {
	t.Helper()
	reg, err := schema.NewRegistryWith(settings, roomsWithPhotos(len(settings.Locales) > 0)...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	return ctx, mediaLocalesStore(reg)
}

func mediaLocalesStore(reg *schema.Registry) *store.Store {
	roles := append(access.DefaultRoles(), access.RoleDef{Name: "media-translators", Label: "German translators",
		Permissions: map[string][]access.Action{access.Media: {access.Read, access.Create, access.Update}},
		Locales:     []string{"de"}})
	return store.New(reg, store.WithAuthorizer(access.NewPolicy(roles...)),
		store.WithMedia(store.MediaOptions{Disk: &memoryDisk{files: map[string][]byte{}}, DiskName: "memory", MaxSize: 1 << 20}))
}

func textsOf(t *testing.T, ctx context.Context, s *store.Store, id string, opts store.ReadOptions) (any, any) {
	t.Helper()
	item, err := s.GetMedia(ctx, editor, id, opts)
	if err != nil {
		t.Fatalf("read in %q: %v", opts.Locale, err)
	}
	return item["alt"], item["caption"]
}

func TestMediaTextsPerLocale(t *testing.T) {
	ctx, s := setupMediaLocales(t, localeSettings())
	item, err := s.UploadMedia(ctx, editor, file("oak.png", "image/png", "png", pngBytes(t, 8, 6)), map[string]any{
		"alt":     map[string]any{"en": "The oak room", "de": " Das Eichenzimmer "},
		"caption": "Oak, with a view of the garden",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := item["id"].(string)
	// A write returns the default locale's texts.
	if item["alt"] != "The oak room" || item["caption"] != "Oak, with a view of the garden" {
		t.Fatalf("uploaded = %v", item)
	}

	for _, c := range []struct {
		opts         store.ReadOptions
		alt, caption any
	}{
		{store.ReadOptions{}, "The oak room", "Oak, with a view of the garden"},
		{store.ReadOptions{Locale: "en"}, "The oak room", "Oak, with a view of the garden"},
		// German has its own alt text; the caption falls back to English.
		{store.ReadOptions{Locale: "de"}, "Das Eichenzimmer", "Oak, with a view of the garden"},
		// de-AT falls back to de, then en.
		{store.ReadOptions{Locale: "de-AT"}, "Das Eichenzimmer", "Oak, with a view of the garden"},
		{store.ReadOptions{Locale: "es"}, "The oak room", "Oak, with a view of the garden"},
		// Without fallback, and in a locale that has none.
		{store.ReadOptions{Locale: "es", NoFallback: true}, nil, nil},
		{store.ReadOptions{Locale: "fr"}, nil, nil},
		{store.ReadOptions{Locale: "de", NoFallback: true}, "Das Eichenzimmer", nil},
	} {
		alt, caption := textsOf(t, ctx, s, id, c.opts)
		if alt != c.alt || caption != c.caption {
			t.Errorf("%+v: alt %v, caption %v; want %v, %v", c.opts, alt, caption, c.alt, c.caption)
		}
	}
	alt, _ := textsOf(t, ctx, s, id, store.ReadOptions{Locale: schema.AllLocales})
	if want := (store.ByLocale{"en": "The oak room", "es": nil, "de": "Das Eichenzimmer", "de-AT": nil, "fr": nil}); !reflect.DeepEqual(alt, want) {
		t.Errorf("* alt = %#v", alt)
	}
	if _, err := s.GetMedia(ctx, editor, id, store.ReadOptions{Locale: "xx"}); invalidAt(t, err)["locale"] == "" {
		t.Error("an unknown locale is refused")
	}

	// The version names what changed in each locale and holds every
	// locale's texts.
	history, err := s.MediaHistory(ctx, editor, id)
	if err != nil {
		t.Fatal(err)
	}
	if got := history[0].Changed; !reflect.DeepEqual(got, []string{"alt.de", "alt.en", "caption.en", "filename"}) {
		t.Errorf("created: changed %v", got)
	}

	// Clearing German brings the fallback back; a version per write.
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": map[string]any{"de": nil, "es": "La habitación del roble"}}); err != nil {
		t.Fatal(err)
	}
	if alt, _ := textsOf(t, ctx, s, id, store.ReadOptions{Locale: "de"}); alt != "The oak room" {
		t.Errorf("de after clearing = %v", alt)
	}
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "Oak room", "caption": map[string]any{"es": "Roble"}}); err != nil {
		t.Fatal(err)
	}
	history, _ = s.MediaHistory(ctx, editor, id)
	if got := history[0].Changed; !reflect.DeepEqual(got, []string{"alt.en", "caption.es"}) {
		t.Errorf("third write: changed %v", got)
	}
	if got := history[1].Changed; !reflect.DeepEqual(got, []string{"alt.de", "alt.es"}) {
		t.Errorf("second write: changed %v", got)
	}
	snapshot, _ := history[0].Snapshot["alt"].(map[string]any)
	if snapshot["en"] != "Oak room" || snapshot["es"] != "La habitación del roble" || snapshot["de"] != nil {
		t.Errorf("snapshot alt = %v", history[0].Snapshot["alt"])
	}
	// Writing the same text again changes nothing.
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": map[string]any{"es": "La habitación del roble"}}); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.MediaHistory(ctx, editor, id); len(again) != len(history) {
		t.Error("an unchanged text made a version")
	}

	// Mistakes are named by locale.
	_, err = s.UpdateMedia(ctx, editor, id, map[string]any{"alt": map[string]any{"xx": "?"}, "caption": map[string]any{"de": 3}})
	if got := invalidAt(t, err); got["alt.xx"] == "" || got["caption.de"] == "" {
		t.Errorf("errors = %v", got)
	}

	// The search finds a text in any locale.
	page, err := s.ListMedia(ctx, editor, store.MediaQuery{Search: "roble", Locale: "es"})
	if err != nil || len(page.Items) != 1 || page.Items[0]["alt"] != "La habitación del roble" {
		t.Errorf("search: %v %v", page.Items, err)
	}

	// A translator limited to German changes German, and nothing else.
	if _, err := s.UpdateMedia(ctx, mediaTranslator, id, map[string]any{"alt": map[string]any{"de": "Eichenzimmer"}}); err != nil {
		t.Errorf("a German translator writes German: %v", err)
	}
	var denied *store.DeniedError
	if _, err := s.UpdateMedia(ctx, mediaTranslator, id, map[string]any{"alt": "Oak"}); !errors.As(err, &denied) {
		t.Errorf("a German translator writes English: %v", err)
	}
	if _, err := s.UpdateMedia(ctx, mediaTranslator, id, map[string]any{"filename": "eiche.png"}); err != nil {
		t.Errorf("the file name is shared, as today: %v", err)
	}

	// Deleting the item deletes its rows.
	if err := s.DeleteMedia(ctx, editor, id); err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table(store.MediaLocalesTable).WhereEq("media_id", id).Count(ctx); err != nil || n != 0 {
		t.Errorf("%d rows left after deleting (%v)", n, err)
	}
}

func TestMediaTextsInRecordReads(t *testing.T) {
	ctx, s := setupMediaLocales(t, localeSettings())
	item, err := s.UploadMedia(ctx, editor, file("oak.png", "image/png", "png", pngBytes(t, 8, 6)), map[string]any{
		"alt": map[string]any{"en": "The oak room", "de": "Das Eichenzimmer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	photo := item["id"].(string)
	body := func(alt any) map[string]any {
		return map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "image", "attrs": map[string]any{"media": photo, "alt": alt}},
			map[string]any{"type": "image", "attrs": map[string]any{"media": photo, "decorative": true}},
		}}
	}
	room := mustCreate(t, ctx, s, "rooms", map[string]any{"title": "Oak", "cover": photo, "body": body(nil)})
	id := room["id"].(string)
	if _, err := s.UpdateIn(ctx, editor, "rooms", id, "de", map[string]any{"title": "Eiche", "body": body(nil)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ locale, alt string }{{"en", "The oak room"}, {"de", "Das Eichenzimmer"}, {"es", "The oak room"}} {
		r := readIn(t, ctx, s, "rooms", id, store.ReadOptions{Locale: c.locale, Expand: []string{"cover"}})
		if got := r["cover"].(store.Record)["alt"]; got != c.alt {
			t.Errorf("%s: expanded cover's alt = %v, want %s", c.locale, got, c.alt)
		}
		doc, ok := r["body"].(*richtext.Node)
		if !ok {
			t.Fatalf("%s: body = %T", c.locale, r["body"])
		}
		images := richtext.Images(doc)
		if len(images) != 2 {
			t.Fatalf("%s: %d images", c.locale, len(images))
		}
		// An image without alt text of its own shows its file's, in the
		// read's locale; a decorative one stays decorative.
		if _, own := images[0].Alt(); own {
			t.Errorf("%s: the first image has alt text of its own", c.locale)
		}
		if got := images[0].Node.Attrs["file"].(store.Record)["alt"]; got != c.alt {
			t.Errorf("%s: the image's file alt = %v, want %s", c.locale, got, c.alt)
		}
		if alt, ok := images[1].Alt(); !ok || alt != "" {
			t.Errorf("%s: decorative image alt = %q, %v", c.locale, alt, ok)
		}
	}
}

func TestMediaTextsPlan(t *testing.T) {
	ctx, s := setupMediaLocales(t, localeSettings())
	item, err := s.UploadMedia(ctx, editor, file("oak.png", "image/png", "png", pngBytes(t, 8, 6)), map[string]any{
		"alt":     map[string]any{"en": "The oak room", "de": "Das Eichenzimmer", "fr": "Le salon du chêne"},
		"caption": map[string]any{"en": "Oak"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := item["id"].(string)

	// Removing French deletes its rows; German becoming the default swaps
	// German and English, the caption keeping English as German has none.
	settings := schema.LocaleSettings{Locales: []schema.Locale{
		{Code: "en", Label: "English"}, {Code: "de", Label: "Deutsch"},
	}, Default: "de"}
	reg, err := schema.NewRegistryWith(settings, roomsWithPhotos(true)...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, st := range plan.Steps {
		summaries = append(summaries, st.Risk.String()+" "+st.Summary)
	}
	want := []string{
		"destructive Delete the alt text and captions of 1 media item(s) in locale fr, which is no longer one of the locales",
		"risky Change the default locale of the media library's alt text and captions from en to de: swap the texts of 1 item(s) that have texts in de; the others keep their en texts as the default",
	}
	for _, w := range want {
		found := false
		for _, s := range summaries {
			found = found || s == w
		}
		if !found {
			t.Errorf("no step %q in %q", w, summaries)
		}
	}
	if err := plan.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	s = mediaLocalesStore(reg)
	for _, c := range []struct {
		locale       string
		alt, caption any
	}{
		{"de", "Das Eichenzimmer", "Oak"},
		{"en", "The oak room", "Oak"},
	} {
		alt, caption := textsOf(t, ctx, s, id, store.ReadOptions{Locale: c.locale})
		if alt != c.alt || caption != c.caption {
			t.Errorf("%s: alt %v, caption %v", c.locale, alt, caption)
		}
	}
	if n, _ := db.Table(store.MediaLocalesTable).WhereEq("locale", "fr").Count(ctx); n != 0 {
		t.Errorf("%d French rows left", n)
	}
}

// A site without locales sees no change but the caption: one text each,
// and versions that name "alt" and "caption".
func TestMediaTextsWithoutLocales(t *testing.T) {
	ctx, s := setupMediaLocales(t, schema.LocaleSettings{})
	item, err := s.UploadMedia(ctx, editor, file("oak.png", "image/png", "png", pngBytes(t, 8, 6)), map[string]any{"alt": "Oak", "caption": "The oak room"})
	if err != nil {
		t.Fatal(err)
	}
	id := item["id"].(string)
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"caption": "  "}); err != nil {
		t.Fatal(err)
	}
	history, _ := s.MediaHistory(ctx, editor, id)
	if got := history[0].Changed; !reflect.DeepEqual(got, []string{"caption"}) || history[0].Snapshot["alt"] != "Oak" || history[0].Snapshot["caption"] != nil {
		t.Errorf("changed %v, snapshot %v", got, history[0].Snapshot)
	}
	_, err = s.UpdateMedia(ctx, editor, id, map[string]any{"alt": map[string]any{"en": "Oak"}})
	if got := invalidAt(t, err); got["alt"] == "" {
		t.Errorf("an object without locales: %v", got)
	}
	if alt, caption := textsOf(t, ctx, s, id, store.ReadOptions{Locale: "de"}); alt != "Oak" || caption != nil {
		t.Errorf("a locale is ignored without locales: %v %v", alt, caption)
	}
}
