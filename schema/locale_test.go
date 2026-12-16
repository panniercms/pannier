package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

func locales(ls ...schema.Locale) schema.LocaleSettings { return schema.LocaleSettings{Locales: ls} }

func localeArticles(fields ...*schema.Field) *schema.Collection {
	return &schema.Collection{Name: "articles", Fields: fields}
}

func TestLocaleSettingsAreChecked(t *testing.T) {
	title := schema.Text("title", schema.Localized)
	for _, c := range []struct {
		settings schema.LocaleSettings
		want     string
	}{
		{locales(schema.Locale{Code: "english"}), `locale "english": the code must be a BCP 47 language tag`},
		{locales(schema.Locale{Code: "pt-br"}), `locale "pt-br": write the code as pt-BR`},
		{locales(schema.Locale{Code: "en"}, schema.Locale{Code: "en"}), `locale "en" is listed twice`},
		{schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}}, Default: "de"}, `default locale "de" is not one of the locales`},
		{locales(schema.Locale{Code: "en", Fallback: "fr"}, schema.Locale{Code: "fr"}), `locale "en" is the default locale, which falls back to nothing`},
		{locales(schema.Locale{Code: "en"}, schema.Locale{Code: "de", Fallback: "fr"}), `locale "de" falls back to "fr", which is not one of the locales`},
		{locales(schema.Locale{Code: "en"}, schema.Locale{Code: "de", Fallback: "de"}), `locale "de" falls back to itself`},
		{locales(schema.Locale{Code: "en"}, schema.Locale{Code: "de", Fallback: "fr"}, schema.Locale{Code: "fr", Fallback: "de"}),
			`its fallbacks go round in a circle`},
		{locales(schema.Locale{Code: "en"}, schema.Locale{Code: "es", Fallback: "fr"}, schema.Locale{Code: "fr", Fallback: "de"},
			schema.Locale{Code: "de", Fallback: "it"}, schema.Locale{Code: "it"}), `falls back through 4 locales`},
	} {
		_, err := schema.NewRegistryWith(c.settings, localeArticles(title))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.settings, err, c.want)
		}
	}
}

func TestLocalizedFieldsAreChecked(t *testing.T) {
	two := locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"})
	for _, c := range []struct {
		settings schema.LocaleSettings
		cs       []*schema.Collection
		want     string
	}{
		{schema.LocaleSettings{}, []*schema.Collection{localeArticles(schema.Text("title", schema.Localized))}, "schema.Localized needs content locales"},
		{two, []*schema.Collection{localeArticles(schema.Text("title", schema.Localized), schema.Text("locales"))}, "articles__locales is the locales table"},
		{two, []*schema.Collection{localeArticles(schema.Group("faq", []*schema.Field{schema.Text("q", schema.Localized)}))}, "cannot be localized on its own"},
		{two, []*schema.Collection{localeArticles(schema.Text("title"), schema.Slug("slug", "title", schema.Localized))}, "a localized slug needs a localized source"},
		// Localized many-to-many fields.
		{schema.LocaleSettings{}, []*schema.Collection{localeArticles(schema.Relations("tags", "tags", schema.Localized)), tagsCollection()},
			"schema.Localized needs content locales"},
		{two, []*schema.Collection{localeArticles(schema.Text("title", schema.Localized), schema.Relations("locales__tags", "tags")), tagsCollection()},
			"articles__locales__tags is the name of a locales link table"},
		{two, []*schema.Collection{localeArticles(schema.Relations("tags_chosen_by_the_editors_for_this_article_x", "tags", schema.Localized)), tagsCollection()},
			"its locales link table \"articles__locales__tags_chosen_by_the_editors_for_this_article_x\" would be longer than 63 characters"},
		{two, []*schema.Collection{{Name: "articles", Drafts: true, Fields: []*schema.Field{schema.Relations("tags_chosen_by_the_editors_for_this_a", "tags", schema.Localized)}}, tagsCollection()},
			"its published locales link table \"articles__published__locales__tags_chosen_by_the_editors_for_this_a\" would be longer than 63 characters"},
	} {
		_, err := schema.NewRegistryWith(c.settings, c.cs...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

func tagsCollection() *schema.Collection {
	return &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
}

func TestLocalizedManyToManyFields(t *testing.T) {
	tags := schema.Relations("tags", "tags", schema.Localized)
	articles := &schema.Collection{Name: "articles", Drafts: true, Fields: []*schema.Field{schema.Text("title"), tags}}
	if _, err := schema.NewRegistryWith(locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"}), articles, tagsCollection()); err != nil {
		t.Fatal(err)
	}
	if got := schema.LocalesLinkTable(articles, tags); got != "articles__locales__tags" {
		t.Errorf("locales link table = %s", got)
	}
	if got := schema.LocalesLinkTableOf(schema.PublishedTable(articles), tags); got != "articles__published__locales__tags" {
		t.Errorf("published locales link table = %s", got)
	}
	// In a collection without localized fields, the name is free.
	plain := &schema.Collection{Name: "notes", Fields: []*schema.Field{schema.Text("title"), schema.Relations("locales__tags", "tags")}}
	if _, err := schema.NewRegistryWith(locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"}), plain, tagsCollection()); err != nil {
		t.Fatal(err)
	}
	// In another locale an empty list is a value, and null falls back.
	values, errs := articles.ValidateLocale(map[string]any{"tags": []any{}}, nil, false)
	if len(errs) > 0 || values["tags"] == nil || len(values["tags"].([]string)) != 0 {
		t.Fatalf("empty list = %#v, %v", values, errs)
	}
	values, _ = articles.ValidateLocale(map[string]any{"tags": nil}, nil, false)
	if v, ok := values["tags"]; !ok || v != nil {
		t.Fatalf("null = %#v", values)
	}
	required := &schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Relations("tags", "tags", schema.Required, schema.Localized)}}
	if _, errs := required.ValidateLocale(map[string]any{"tags": []any{}}, nil, true); len(errs.Messages("tags")) == 0 {
		t.Fatal("an empty list leaves a required field empty in a locale without fallback")
	}
}

func TestLocaleChains(t *testing.T) {
	reg, err := schema.NewRegistryWith(locales(
		schema.Locale{Code: "en", Label: "English"},
		schema.Locale{Code: "de", Label: "Deutsch"},
		schema.Locale{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "de"},
		schema.Locale{Code: "fr", Label: "Français", Fallback: schema.NoFallback},
	), localeArticles(schema.Text("title", schema.Localized), schema.Slug("slug", "title", schema.Localized), schema.Text("note")))
	if err != nil {
		t.Fatal(err)
	}
	if reg.DefaultLocale() != "en" {
		t.Fatalf("the default is the first locale: %s", reg.DefaultLocale())
	}
	for code, want := range map[string][]string{"de-AT": {"de-AT", "de", "en"}, "de": {"de", "en"}, "fr": {"fr"}, "en": {"en"}} {
		if got := reg.Chain(code, true); !slices.Equal(got, want) {
			t.Errorf("chain of %s = %v, want %v", code, got, want)
		}
	}
	if got := reg.Chain("de-AT", false); !slices.Equal(got, []string{"de-AT"}) {
		t.Errorf("without fallback = %v", got)
	}
	c := reg.Collection("articles")
	if !c.IsLocalized() || len(c.LocalizedFields()) != 2 || schema.LocalesTable(c) != "articles__locales" {
		t.Fatalf("articles = %v %v", c.IsLocalized(), c.LocalizedFields())
	}
	// Without locales, nothing changes.
	plain, err := schema.NewRegistry(localeArticles(schema.Text("title")))
	if err != nil || plain.DefaultLocale() != "" || plain.Collection("articles").IsLocalized() {
		t.Fatalf("no locales: %v %q", err, plain.DefaultLocale())
	}
}

func TestValidateLocale(t *testing.T) {
	c := localeArticles(schema.Text("title", schema.Required, schema.Localized), schema.Slug("slug", "title", schema.Localized),
		schema.Text("note"), schema.Group("faq", []*schema.Field{schema.Text("q")}, schema.Localized))
	if _, err := schema.NewRegistryWith(locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"}), c); err != nil {
		t.Fatal(err)
	}
	values, errs := c.ValidateLocale(map[string]any{"title": "Hallo Welt", "faq": []any{}}, nil, false)
	if len(errs) > 0 || values["slug"] != "hallo-welt" || values["faq"] == nil {
		t.Fatalf("values = %v, errors = %v", values, errs)
	}
	_, errs = c.ValidateLocale(map[string]any{"note": "x"}, nil, false)
	if got := errs.Messages("note"); len(got) != 1 || !strings.Contains(got[0], "is the same in every locale") {
		t.Fatalf("a shared field in a locale write: %v", errs)
	}
	// Required applies only when asked, and only to a locale with values.
	if _, errs := c.ValidateLocale(map[string]any{"faq": []any{map[string]any{"q": "?"}}}, nil, true); len(errs.Messages("title")) != 1 {
		t.Fatalf("required: %v", errs)
	}
	if _, errs := c.ValidateLocale(map[string]any{"title": nil}, nil, true); len(errs) > 0 {
		t.Fatalf("an empty locale is not required: %v", errs)
	}
	// Removing the source removes a generated slug too.
	values, _ = c.ValidateLocale(map[string]any{"title": nil, "slug": nil}, schema.Values{"title": "Hallo", "slug": "hallo"}, false)
	if values["slug"] != nil {
		t.Fatalf("slug = %v", values["slug"])
	}
}
