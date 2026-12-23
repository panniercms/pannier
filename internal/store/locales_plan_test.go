package store_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

func planWith(t *testing.T, ctx context.Context, locales schema.LocaleSettings, cs ...*schema.Collection) store.Plan {
	t.Helper()
	reg, err := schema.NewRegistryWith(locales, cs...)
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newStoreFor(t *testing.T, locales schema.LocaleSettings, cs []*schema.Collection) *store.Store {
	t.Helper()
	reg, err := schema.NewRegistryWith(locales, cs...)
	if err != nil {
		t.Fatal(err)
	}
	return store.New(reg)
}

func notesWith(title, body *schema.Field) []*schema.Collection {
	return []*schema.Collection{{Name: "notes", Fields: []*schema.Field{title, body}}}
}

func TestPlanLocalizesFields(t *testing.T) {
	ctx, s := setupLocales(t, notesWith(schema.Text("title"), schema.Text("body")))
	n := mustCreate(t, ctx, s, "notes", map[string]any{"title": "One", "body": "Body"})
	id := n["id"].(string)
	apply := func(p store.Plan) {
		t.Helper()
		if err := p.Apply(ctx, true); err != nil {
			t.Fatal(err)
		}
		forgetStatements(ctx)
	}

	// Localizing a field is safe; its values are the default locale's.
	cs := notesWith(schema.Text("title", schema.Localized), schema.Text("body"))
	p := planWith(t, ctx, localeSettings(), cs...)
	wantPlan(t, p,
		"[safe] Create table notes__locales for the values of title in other locales than the default",
		"[safe] Record the shapes of notes.title, for the next plan to compare with",
	)
	apply(p)
	if again := planWith(t, ctx, localeSettings(), cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s = newStoreFor(t, localeSettings(), cs)
	mustUpdateIn(t, ctx, s, "notes", id, "de", map[string]any{"title": "Eins"})
	mustUpdateIn(t, ctx, s, "notes", id, "es", map[string]any{"title": "Uno"})

	// A second field localized adds a column.
	cs = notesWith(schema.Text("title", schema.Localized), schema.LongText("body", schema.Localized))
	p = planWith(t, ctx, localeSettings(), cs...)
	wantPlan(t, p,
		"[safe] Change notes.body from text (255 characters) to longtext: every stored value stays valid",
		"[safe] Add column notes__locales.body (longtext): notes.body is localized; its existing values are the default locale's",
		"[safe] Record the shapes of notes.body, for the next plan to compare with",
	)
	apply(p)
	s = newStoreFor(t, localeSettings(), cs)
	mustUpdateIn(t, ctx, s, "notes", id, "de", map[string]any{"body": "Text"})

	// A locale removed.
	fewer := localeSettings()
	fewer.Locales = slices.DeleteFunc(slices.Clone(fewer.Locales), func(l schema.Locale) bool { return l.Code == "es" })
	p = planWith(t, ctx, fewer, cs...)
	wantPlan(t, p, "[destructive] Delete the 1 row(s) of notes__locales in locale es, which is no longer one of the locales")
	if !p.Destructive() {
		t.Fatal("removing a locale is destructive")
	}
	apply(p)

	// A localized field's kind changes in both tables.
	cs = notesWith(schema.Text("title", schema.Localized, schema.Max(20)), schema.LongText("body", schema.Localized))
	p = planWith(t, ctx, fewer, cs...)
	wantPlan(t, p,
		"[risky] Change notes.title from text (255 characters) to text (20 characters): all 1 stored value(s) convert",
		"[risky] Change notes__locales.title from text (255 characters) to text (20 characters): all 1 stored value(s) convert",
		"[safe] Record the shapes of notes.title, for the next plan to compare with",
	)
	apply(p)

	// The default changed.
	swapped := fewer
	swapped.Default = "de"
	p = planWith(t, ctx, swapped, cs...)
	wantPlan(t, p,
		"[risky] Change the default locale of notes from en to de: swap the values of 1 record(s) that have values in de between notes and notes__locales; the others keep their en values as the default",
		"[safe] Record the default locale (de), for the next plan to compare with",
	)
	apply(p)
	s = newStoreFor(t, swapped, cs)
	all := readIn(t, ctx, s, "notes", id, store.ReadOptions{Locale: "*"})
	if !reflect.DeepEqual(all["title"], store.ByLocale{"en": "One", "de": "Eins", "de-AT": nil, "fr": nil}) ||
		!reflect.DeepEqual(all["body"], store.ByLocale{"en": "Body", "de": "Text", "de-AT": nil, "fr": nil}) {
		t.Fatalf("after the swap = %v", all)
	}
	if r := readIn(t, ctx, s, "notes", id, store.ReadOptions{}); r["title"] != "Eins" || r[store.LocaleKey] != "de" {
		t.Fatalf("the default is German: %v", r)
	}

	// Not localized any more.
	cs = notesWith(schema.Text("title", schema.Localized, schema.Max(20)), schema.LongText("body"))
	p = planWith(t, ctx, swapped, cs...)
	wantPlan(t, p,
		"[destructive] Drop column notes__locales.body: the field is no longer localized, so its values in other locales than the default are lost (en: 1); the default locale's stay",
		"[safe] Record the shapes of notes.body, for the next plan to compare with",
	)
	apply(p)
	cs = notesWith(schema.Text("title", schema.Max(20)), schema.LongText("body"))
	p = planWith(t, ctx, swapped, cs...)
	wantPlan(t, p,
		"[destructive] Drop table notes__locales: no field is localized any more, so the values in other locales than the default are lost (rows per locale: en: 1); the default locale's stay",
		"[safe] Record the shapes of notes.title, for the next plan to compare with",
	)
	apply(p)
	if again := planWith(t, ctx, swapped, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s = newStoreFor(t, swapped, cs)
	if r := readIn(t, ctx, s, "notes", id, store.ReadOptions{}); r["title"] != "Eins" || r["body"] != "Text" {
		t.Fatalf("the default locale's values stay: %v", r)
	}
}
