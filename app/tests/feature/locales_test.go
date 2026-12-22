package feature_test

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/urls"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"app/content"
	"app/tests"
)

// Articles are written in English, French, German and Spanish (ADR 0029).
func TestArticlesAreLocalized(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_ENV": "local"}))
	plan, err := store.PlanMigration(client.Context(), content.Pannier.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	client.Command("db:seed").AssertSuccessful()

	ctx := client.Context()
	articles := pannier.From(ctx).Site().Collection("articles")
	for _, want := range []struct{ locale, slug, title string }{
		{"fr", "notes-sur-la-machine-analytique", "Notes sur la machine analytique"},
		{"de", "anmerkungen-zur-analytischen-maschine", "Anmerkungen zur Analytischen Maschine"},
		{"es", "notas-sobre-la-maquina-analitica", "Notas sobre la máquina analítica"},
	} {
		got, err := articles.Locale(want.locale).Where("slug", pannier.Eq, want.slug).First(ctx)
		if err != nil {
			t.Fatal(want.locale, err)
		}
		if got["title"] != want.title || got["author"] == nil {
			t.Fatalf("the %s article = %v", want.locale, got)
		}
	}
	// An article without French reads the English values in French.
	other, err := articles.Locale("fr").Where("_locales", pannier.None, "fr").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if other["_fallback"].(map[string]string)["title"] != "en" {
		t.Fatalf("an English-only article in French = %v", other)
	}
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPath("components.schemas.Locale.enum", []any{"en", "fr", "de", "es"})

	// The templates' own words are site strings (ADR 0040): the seeded
	// translations on French, German and Spanish pages, the defaults from
	// Go on English ones.
	client.Get("/fr/articles/notes-sur-la-machine-analytique").AssertOK().
		AssertSee("Tous les articles").AssertSee("Écrit, versionné et publié avec Pannier.")
	client.Get("/de/articles/anmerkungen-zur-analytischen-maschine").AssertOK().
		AssertSee("Alle Artikel").AssertSee("Von Ada Lovelace")
	client.Get("/es/articles/notas-sobre-la-maquina-analitica").AssertOK().
		AssertSee("Todos los artículos").AssertSee("Por Ada Lovelace")
	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertSee("By Ada Lovelace").AssertSee("All articles")

	// Each locale's page says where the others are (ADR 0033).
	en := "http://example.com/articles/notes-on-the-analytical-engine"
	fr := "http://example.com/fr/articles/notes-sur-la-machine-analytique"
	de := "http://example.com/de/articles/anmerkungen-zur-analytischen-maschine"
	es := "http://example.com/es/articles/notas-sobre-la-maquina-analitica"
	alternates := `<link rel="alternate" hreflang="en" href="` + en + `">
<link rel="alternate" hreflang="fr" href="` + fr + `">
<link rel="alternate" hreflang="de" href="` + de + `">
<link rel="alternate" hreflang="es" href="` + es + `">
<link rel="alternate" hreflang="x-default" href="` + en + `">`
	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertSee(`<html lang="en">`).
		AssertSee("<title>Notes on the Analytical Engine · The Pannier Gazette</title>").
		AssertSee(`<link rel="canonical" href="` + en + `">`).
		AssertSee(alternates).
		AssertSee(`<meta property="og:locale" content="en_US">`)
	client.Get("/fr/articles/notes-sur-la-machine-analytique").AssertOK().
		AssertSee(`<html lang="fr">`).
		AssertSee("<title>Notes sur la machine analytique · The Pannier Gazette</title>").
		AssertSee(`<meta name="description" content="La machine tisse des motifs algébriques`).
		AssertSee(`<link rel="canonical" href="` + fr + `">`).
		AssertSee(alternates).
		AssertSee(`<meta property="og:locale" content="fr_FR">`)
	client.Get("/de/articles/anmerkungen-zur-analytischen-maschine").AssertOK().
		AssertSee(`<html lang="de">`).
		AssertSee(`<link rel="canonical" href="` + de + `">`).
		AssertSee(`<meta property="og:locale" content="de_DE">`)
	client.Get("/es/articles/notas-sobre-la-maquina-analitica").AssertOK().
		AssertSee(`<html lang="es">`).
		AssertSee(`<link rel="canonical" href="` + es + `">`).
		AssertSee(`<meta property="og:locale" content="es_ES">`)

	// An article not written in French is shown at its French address in
	// English, and names its English page as the one to index.
	slug := other["slug"].(string)
	client.Get("/fr/articles/" + slug).AssertOK().
		AssertSee(`<link rel="canonical" href="http://example.com/articles/` + slug + `">`).
		AssertDontSee(`hreflang=`)
	list, err := articles.Locale("fr").Fields("title", "_url").Where("_locales", pannier.Any, "fr").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0]["_url"] != fr {
		t.Fatalf("the French articles' addresses = %v", list.Items)
	}
	client.Get("/fr/articles").AssertOK().
		AssertSee(`<link rel="canonical" href="http://example.com/fr/articles">`).
		AssertSee(`href="` + fr + `"`)

	// Tags are localized: each translation has a tag in its language, which
	// lists the articles in it, and the English one keeps its English tag.
	// An article not tagged in French shows its English tags in French.
	client.Get("/fr/articles/notes-sur-la-machine-analytique").AssertOK().
		AssertSee(`href="http://example.com/fr/articles?tag=Histoire">Histoire</a>`).AssertDontSee(">History</a>")
	client.Get("/de/articles/anmerkungen-zur-analytischen-maschine").AssertOK().
		AssertSee(`href="http://example.com/de/articles?tag=Geschichte">Geschichte</a>`)
	client.Get("/es/articles/notas-sobre-la-maquina-analitica").AssertOK().
		AssertSee(`href="http://example.com/es/articles?tag=Historia">Historia</a>`)
	client.Get("/articles/notes-on-the-analytical-engine").AssertOK().
		AssertSee(`href="http://example.com/articles?tag=History">History</a>`).AssertDontSee("Histoire")
	client.Get("/fr/articles?tag=Histoire").AssertOK().
		AssertSee(`href="` + fr + `"`).AssertDontSee(`/fr/articles/` + slug + `"`)
	client.Get("/fr/articles/" + slug).AssertOK().
		AssertSee(`href="http://example.com/fr/articles?tag=History">History</a>`)

	// The main menu (ADR 0040) is one list for every language: an entry
	// without a label shows its page's title in the page's language, and
	// the page's own entry says so.
	client.Get("/fr/articles/notes-sur-la-machine-analytique").AssertOK().
		AssertSee(`<a href="` + fr + `" aria-current="page">Notes sur la machine analytique</a>`).
		AssertSee(`>Source code</a>`)
	client.Get("/articles").AssertOK().
		AssertSee(`<a href="` + en + `">Notes on the Analytical Engine</a>`).
		// The draft article's entry is not on the site.
		AssertDontSee("What we learned from a moth")
}

// Each locale's article routes come from LocalizedRoutes (ADR 0055, section
// 3): a record's _url is the address its localized route builds, in each
// locale, and the handler reads the page's locale with pannier.LocaleOf.
func TestArticleRoutesInEveryLocale(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_ENV": "local"}))
	plan, err := store.PlanMigration(client.Context(), content.Pannier.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	client.Command("db:seed").AssertSuccessful()
	ctx := client.Context()
	for _, locale := range content.Pannier.Registry().LocaleCodes() {
		list, err := pannier.From(ctx).Site().Collection("articles").Locale(locale).Fields("slug", "_url").Where("_locales", pannier.Any, locale).List(ctx)
		if err != nil || len(list.Items) == 0 {
			t.Fatalf("%s: %v, %v", locale, list, err)
		}
		for _, a := range list.Items {
			built, err := urls.Route(ctx, pannier.RouteName(ctx, locale, "articles.show"), "slug", a["slug"])
			if err != nil || built != a["_url"] {
				t.Errorf("%s: the route builds %q, %v; _url is %q", locale, built, err, a["_url"])
			}
			client.Get(a["_url"].(string)).AssertOK().AssertSee(`<html lang="` + locale + `"`)
		}
	}
	// The default locale's names are as written; the others' start with
	// their code.
	for _, name := range []string{"articles.index", "articles.show", "fr.articles.index", "de.articles.show", "es.articles.show"} {
		if !urls.Has(ctx, name) {
			t.Errorf("no route %s", name)
		}
	}
	if urls.Has(ctx, "articles.index.fr") || urls.Has(ctx, "fr.pages.show") {
		t.Error("a route keeps its old name, or a route outside LocalizedRoutes was localized")
	}
}
