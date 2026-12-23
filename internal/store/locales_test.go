package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover content localisation (ADR 0029).

func localeSettings() schema.LocaleSettings {
	return schema.LocaleSettings{Locales: []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "es", Label: "Español"},
		{Code: "de", Label: "Deutsch"},
		{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "de"},
		{Code: "fr", Label: "Français", Fallback: schema.NoFallback},
	}}
}

func localizedCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.LongText("body", schema.Localized),
			schema.Integer("rank"),
			schema.Relation("author", "authors"),
			schema.Group("sections", []*schema.Field{schema.Text("heading")}, schema.Localized),
		}},
		{Name: "pages", Singular: "Page", Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique),
			schema.Text("summary", schema.Localized),
			schema.Text("note"),
		}},
	}
}

// translators may write German only.
var translator = access.Principal{Kind: access.User, ID: "u9", Name: "Tom", Role: "translators"}

func setupLocales(t *testing.T, cs []*schema.Collection, options ...store.Option) (context.Context, *store.Store) {
	t.Helper()
	if cs == nil {
		cs = localizedCollections()
	}
	reg, err := schema.NewRegistryWith(localeSettings(), cs...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	roles := append(access.DefaultRoles(), access.RoleDef{Name: "translators", Label: "German translators",
		Permissions: map[string][]access.Action{access.AllCollections: {access.Read, access.Create, access.Update, access.Delete, access.Preview, access.Publish}},
		Locales:     []string{"de"}})
	return ctx, store.New(reg, append([]store.Option{store.WithAuthorizer(access.NewPolicy(roles...))}, options...)...)
}

func mustUpdateIn(t *testing.T, ctx context.Context, s *store.Store, collection, id, locale string, input map[string]any) store.Record {
	t.Helper()
	r, err := s.UpdateIn(ctx, editor, collection, id, locale, input)
	if err != nil {
		t.Fatalf("update %s in %s: %v", collection, locale, err)
	}
	return r
}

func readIn(t *testing.T, ctx context.Context, s *store.Store, collection, id string, opts store.ReadOptions) store.Record {
	t.Helper()
	r, err := s.Get(ctx, editor, collection, id, opts)
	if err != nil {
		t.Fatalf("read %s in %q: %v", collection, opts.Locale, err)
	}
	return r
}

func TestLocalizedReadsFallBackAlongTheChain(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "body": "English body", "rank": 1})
	id := a["id"].(string)
	if a[store.LocaleKey] != "en" || !reflect.DeepEqual(a[store.LocalesKey], []string{"en"}) || a["slug"] != "hello" {
		t.Fatalf("created = %v", a)
	}
	de := mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"title": "Hallo Welt"})
	if de["title"] != "Hallo Welt" || de["slug"] != "hallo-welt" || de["body"] != "English body" || de[store.LocaleKey] != "de" {
		t.Fatalf("written in de = %v", de)
	}
	if got := de[store.FallbackKey]; !reflect.DeepEqual(got, map[string]string{"body": "en", "sections": "en"}) && !reflect.DeepEqual(got, map[string]string{"body": "en"}) {
		t.Fatalf("_fallback = %v", got)
	}

	en := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true})
	if en["title"] != "Hello" || en["slug"] != "hello" || !reflect.DeepEqual(en[store.LocalesKey], []string{"en", "de"}) {
		t.Fatalf("default = %v", en)
	}
	at := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true, Locale: "de-AT"})
	if at["title"] != "Hallo Welt" || at[store.FallbackKey].(map[string]string)["title"] != "de" || at[store.FallbackKey].(map[string]string)["body"] != "en" {
		t.Fatalf("de-AT = %v", at)
	}
	strict := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true, Locale: "de-AT", NoFallback: true})
	if strict["title"] != nil || strict["body"] != nil || strict["rank"] != int64(1) {
		t.Fatalf("de-AT without fallback = %v", strict)
	}
	fr := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true, Locale: "fr"})
	if fr["title"] != nil {
		t.Fatalf("fr has no fallback: %v", fr)
	}
	all := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true, Locale: "*"})
	want := store.ByLocale{"en": "Hello", "es": nil, "de": "Hallo Welt", "de-AT": nil, "fr": nil}
	if !reflect.DeepEqual(all["title"], want) {
		t.Fatalf("every locale = %#v", all["title"])
	}
	if _, ok := all[store.FallbackKey]; ok {
		t.Fatal("every locale has no _fallback")
	}
	if _, err := s.Get(ctx, editor, "articles", id, store.ReadOptions{Draft: true, Locale: "xx"}); err == nil {
		t.Fatal("an unknown locale is refused")
	} else {
		assertInvalid(t, err, "locale", `There is no locale "xx". Use one of: en, es, de, de-AT, fr, or * for every locale.`)
	}
	// Shared fields are shared: changed in German, changed for all.
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"rank": 2})
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Draft: true}); r["rank"] != int64(2) {
		t.Fatalf("shared rank = %v", r["rank"])
	}
	// A collection without localized fields has none of the keys.
	au := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	got := readIn(t, ctx, s, "authors", au["id"].(string), store.ReadOptions{Locale: "de"})
	if _, ok := got[store.LocaleKey]; ok {
		t.Fatalf("authors are not localized: %v", got)
	}
}

func TestLocalizedListsFilterSortAndSearchResolvedValues(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	one := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Apple"})
	two := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Banana"})
	mustCreate(t, ctx, s, "pages", map[string]any{"title": "Cherry"})
	mustUpdateIn(t, ctx, s, "pages", two["id"].(string), "de", map[string]any{"title": "Aardvark"})
	mustUpdateIn(t, ctx, s, "pages", one["id"].(string), "es", map[string]any{"title": "Manzana"})

	titles := func(opts store.ListOptions) []any {
		t.Helper()
		page, err := s.List(ctx, editor, "pages", opts)
		if err != nil {
			t.Fatal(err)
		}
		var out []any
		for _, r := range page.Items {
			out = append(out, r["title"])
		}
		return out
	}
	if got := titles(store.ListOptions{Sort: "title", Locale: "de"}); !reflect.DeepEqual(got, []any{"Aardvark", "Apple", "Cherry"}) {
		t.Fatalf("sorted in de = %v", got)
	}
	if got := titles(store.ListOptions{Locale: "de", Filters: []store.Filter{{Path: "title", Values: []string{"Apple"}}}}); !reflect.DeepEqual(got, []any{"Apple"}) {
		t.Fatalf("eq on a fallen-back value = %v", got)
	}
	if got := titles(store.ListOptions{Locale: "de", Filters: []store.Filter{{Path: "title", Values: []string{"Banana"}}}}); len(got) != 0 {
		t.Fatalf("the English title of a translated record does not match in de: %v", got)
	}
	if got := titles(store.ListOptions{Locale: "de", Filters: []store.Filter{{Path: "title", Op: "in", Values: []string{"Aardvark", "Cherry"}}}, Sort: "title"}); !reflect.DeepEqual(got, []any{"Aardvark", "Cherry"}) {
		t.Fatalf("in = %v", got)
	}
	if got := titles(store.ListOptions{Locale: "de", Search: "aard"}); !reflect.DeepEqual(got, []any{"Aardvark"}) {
		t.Fatalf("search in de = %v", got)
	}
	// Every locale searches the title in each of them: the Spanish title of
	// one record, the English of another.
	ids := func(opts store.ListOptions) []any {
		t.Helper()
		page, err := s.List(ctx, editor, "pages", opts)
		if err != nil {
			t.Fatal(err)
		}
		var out []any
		for _, r := range page.Items {
			out = append(out, r["id"])
		}
		return out
	}
	if got := ids(store.ListOptions{Locale: schema.AllLocales, Search: "Manz"}); !reflect.DeepEqual(got, []any{one["id"]}) {
		t.Fatalf("search in every locale for a Spanish title = %v", got)
	}
	if got := ids(store.ListOptions{Locale: schema.AllLocales, Search: "a", Sort: "title"}); !reflect.DeepEqual(got, []any{one["id"], two["id"]}) {
		t.Fatalf("search in every locale = %v, want Apple (and Manzana) and Banana (and Aardvark), once each", got)
	}
	if got := ids(store.ListOptions{Search: "Manz"}); len(got) != 0 {
		t.Fatalf("search in the default locale found a Spanish title: %v", got)
	}
	if got := titles(store.ListOptions{Locale: "de", Filters: []store.Filter{{Path: "title", Op: "starts", Values: []string{"a"}}}, Sort: "-title"}); !reflect.DeepEqual(got, []any{"Apple", "Aardvark"}) {
		t.Fatalf("starts in de = %v", got)
	}
	for _, c := range []struct {
		op     string
		values []string
		want   []any
	}{
		{"", []string{"de"}, []any{"Banana"}},
		{"any", []string{"de", "es"}, []any{"Apple", "Banana"}},
		{"all", []string{"de", "es"}, nil},
		{"none", []string{"de"}, []any{"Apple", "Cherry"}},
		{"any", []string{"en"}, []any{"Apple", "Banana", "Cherry"}},
		{"none", []string{"en"}, nil},
	} {
		got := titles(store.ListOptions{Sort: "title", Filters: []store.Filter{{Path: "_locales", Op: c.op, Values: c.values}}})
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("_locales %s %v = %v, want %v", c.op, c.values, got, c.want)
		}
	}
	if _, err := s.List(ctx, editor, "pages", store.ListOptions{Filters: []store.Filter{{Path: "_locales", Values: []string{"xx"}}}}); err == nil {
		t.Fatal("an unknown locale in _locales is refused")
	}
	if _, err := s.List(ctx, editor, "authors", store.ListOptions{Filters: []store.Filter{{Path: "_locales", Values: []string{"de"}}}}); err == nil {
		t.Fatal("a collection without localized fields has no _locales")
	}
}

func TestLocalizedExpandAndRelationFilters(t *testing.T) {
	cs := append(localizedCollections(), &schema.Collection{Name: "menus", Fields: []*schema.Field{
		schema.Text("name"), schema.Relation("page", "pages"),
	}})
	ctx, s := setupLocales(t, cs)
	p := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Home"})
	mustUpdateIn(t, ctx, s, "pages", p["id"].(string), "de", map[string]any{"title": "Startseite"})
	m := mustCreate(t, ctx, s, "menus", map[string]any{"name": "Main", "page": p["id"]})

	r := readIn(t, ctx, s, "menus", m["id"].(string), store.ReadOptions{Locale: "de", Expand: []string{"page"}})
	page := r["page"].(store.Record)
	if page["title"] != "Startseite" || page[store.LocaleKey] != "de" {
		t.Fatalf("expanded in German = %v", page)
	}
	if _, ok := r[store.LocaleKey]; ok {
		t.Fatalf("menus are not localized: %v", r)
	}
	list, err := s.List(ctx, editor, "menus", store.ListOptions{Locale: "de", Filters: []store.Filter{{Path: "page.title", Values: []string{"Startseite"}}}})
	if err != nil || list.Total != 1 {
		t.Fatalf("filter through a relation in German = %v, %v", list.Total, err)
	}
	list, err = s.List(ctx, editor, "menus", store.ListOptions{Filters: []store.Filter{{Path: "page.title", Values: []string{"Startseite"}}}})
	if err != nil || list.Total != 0 {
		t.Fatalf("in English = %v, %v", list.Total, err)
	}
	// With every locale, localized fields cannot be expanded; shared ones can.
	r = readIn(t, ctx, s, "menus", m["id"].(string), store.ReadOptions{Locale: "*", Expand: []string{"page"}})
	if !reflect.DeepEqual(r["page"].(store.Record)["title"], store.ByLocale{"en": "Home", "es": nil, "de": "Startseite", "de-AT": nil, "fr": nil}) {
		t.Fatalf("expanded in every locale = %v", r["page"])
	}
}

func TestLocalizedSlugsAreUniquePerLocaleAsResolved(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	mustCreate(t, ctx, s, "pages", map[string]any{"title": "Alpha"})
	// The page slug is shared and unique: a second Alpha is refused.
	if _, err := s.Create(ctx, editor, "pages", map[string]any{"title": "Other", "slug": "alpha"}); err == nil {
		t.Fatal("a shared unique value is unique")
	}

	ctx, s = setupLocales(t, nil)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Alpha"})
	b := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Beta"})
	// Alpha has no German slug, so in German it reads "alpha"; Beta may not
	// take it.
	_, err := s.UpdateIn(ctx, editor, "articles", b["id"].(string), "de", map[string]any{"title": "Alpha"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	mustUpdateIn(t, ctx, s, "articles", a["id"].(string), "de", map[string]any{"title": "Erste"})
	mustUpdateIn(t, ctx, s, "articles", b["id"].(string), "de", map[string]any{"title": "Alpha"})
	// Now German "alpha" is Beta's, so Alpha may not lose its German slug.
	_, err = s.UpdateIn(ctx, editor, "articles", a["id"].(string), "de", map[string]any{"slug": nil, "title": nil})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	// Same locale, same value.
	_, err = s.UpdateIn(ctx, editor, "articles", a["id"].(string), "de", map[string]any{"slug": "alpha"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	// A default-locale change that would clash in another locale.
	c := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Gamma"})
	_, err = s.Update(ctx, editor, "articles", c["id"].(string), map[string]any{"slug": "alpha"})
	assertInvalid(t, err, "slug", "The slug has already been taken in Deutsch.")
	// With every locale, the error is at the locale's path.
	_, err = s.UpdateIn(ctx, editor, "articles", c["id"].(string), "*", map[string]any{"slug": map[string]any{"de": "erste"}})
	assertInvalid(t, err, "slug.de", "The slug has already been taken.")
	// Published copies count too.
	mustPublish(t, ctx, s, "articles", b["id"].(string))
	mustUpdateIn(t, ctx, s, "articles", b["id"].(string), "de", map[string]any{"slug": "beta-neu"})
	_, err = s.UpdateIn(ctx, editor, "articles", c["id"].(string), "de", map[string]any{"slug": "alpha"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")

	// A chain of two steps: de-AT reads de, then en. Epsilon reads
	// "epsilon-de" in de-AT, from de, so its English "epsilon" is free
	// there.
	e := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Epsilon"})
	mustUpdateIn(t, ctx, s, "articles", e["id"].(string), "de", map[string]any{"slug": "epsilon-de"})
	d := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Delta"})
	mustUpdateIn(t, ctx, s, "articles", d["id"].(string), "de-AT", map[string]any{"slug": "epsilon"})
	_, err = s.UpdateIn(ctx, editor, "articles", c["id"].(string), "de-AT", map[string]any{"slug": "epsilon-de"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	_, err = s.UpdateIn(ctx, editor, "articles", c["id"].(string), "de-AT", map[string]any{"slug": "epsilon"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
}

// Equality on a localized field matches exactly the records whose value,
// as a read in the same locale resolves it, is the one asked for: along
// fallback chains of one and two steps, without fallback, where an empty
// string is a value of its own (unlike NULL, it does not fall back), and
// in every locale.
func TestLocalizedEqualityMatchesResolvedValues(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	type values map[string]any // summary by locale; "" sets an empty string
	records := []values{
		{"en": "x"},
		{"en": "x", "de": "y"},
		{"en": "y", "de-AT": "x"},
		{"en": "x", "de": ""},
		{"es": "x"},
		{"de": "x", "de-AT": "y"},
		{"en": "y", "fr": "x"},
		{"en": "x", "de": "z", "de-AT": ""},
		{"en": "z", "es": nil}, // a Spanish row without a summary
		{"en": "z", "de": "x", "de-AT": "x"},
	}
	var ids []string
	for i, r := range records {
		input := map[string]any{"title": fmt.Sprintf("Page %d", i)}
		if v, ok := r["en"]; ok {
			input["summary"] = v
		}
		id := mustCreate(t, ctx, s, "pages", input)["id"].(string)
		ids = append(ids, id)
		for _, code := range []string{"es", "de", "de-AT", "fr"} {
			v, ok := r[code]
			if !ok {
				continue
			}
			in := map[string]any{"title": fmt.Sprintf("Page %d (%s)", i, code)}
			if v != nil && v != "" {
				in["summary"] = v
			}
			mustUpdateIn(t, ctx, s, "pages", id, code, in)
			if v == "" {
				// Written directly: an empty string in the table is a
				// value, not a missing translation, however a write
				// would store it.
				if _, err := db.Table("pages__locales").WhereEq("record_id", id).WhereEq("locale", code).Update(ctx, db.Values{"summary": ""}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	matching := func(locale string, fallback bool, op string, want ...string) []string {
		t.Helper()
		page, err := s.List(ctx, editor, "pages", store.ListOptions{Locale: locale, NoFallback: !fallback,
			Filters: []store.Filter{{Path: "summary", Op: op, Values: want}}})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range page.Items {
			out = append(out, r["id"].(string))
		}
		slices.Sort(out)
		return out
	}
	resolved := func(locale string, fallback bool, want ...string) []string {
		t.Helper()
		var out []string
		for _, id := range ids {
			r := readIn(t, ctx, s, "pages", id, store.ReadOptions{Locale: locale, NoFallback: !fallback})
			if v, ok := r["summary"].(string); ok && slices.Contains(want, v) {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}
	some := func(i ...int) []string {
		var out []string
		for _, n := range i {
			out = append(out, ids[n])
		}
		slices.Sort(out)
		return out
	}
	for _, locale := range []string{"", "en", "es", "de", "de-AT", "fr"} {
		for _, fallback := range []bool{true, false} {
			for _, want := range [][]string{{"x"}, {"y"}, {"z"}, {"x", "y"}} {
				op := "eq"
				if len(want) > 1 {
					op = "in"
				}
				got, expected := matching(locale, fallback, op, want...), resolved(locale, fallback, want...)
				if !reflect.DeepEqual(got, expected) {
					t.Errorf("%s %v in %q (fallback %v) = %v, want %v", op, want, locale, fallback, got, expected)
				}
			}
		}
	}
	// A few by hand, so the comparison with reads is not the only check.
	if got := matching("de-AT", true, "eq", "x"); !reflect.DeepEqual(got, some(0, 2, 9)) {
		t.Errorf("x in de-AT = %v: from de-AT, from English, and from both de-AT and de", got)
	}
	if got := matching("de", true, "eq", "x"); !reflect.DeepEqual(got, some(0, 5, 9)) {
		t.Errorf("x in de = %v: an empty German summary does not fall back", got)
	}
	if got := matching("es", true, "eq", "z"); !reflect.DeepEqual(got, some(8, 9)) {
		t.Errorf("z in es = %v: a Spanish row without a summary falls back", got)
	}
	if got := matching("fr", true, "eq", "x"); !reflect.DeepEqual(got, some(6)) {
		t.Errorf("x in fr = %v: French has no fallback", got)
	}
	// Every locale compares the default locale's values.
	if got := matching(schema.AllLocales, true, "eq", "x"); !reflect.DeepEqual(got, some(0, 1, 3, 7)) {
		t.Errorf("x in every locale = %v", got)
	}
}

func TestLocalizedWritesWithEveryLocale(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	_, err := s.CreateIn(ctx, editor, "pages", "*", map[string]any{"title": map[string]any{"de": "Nur Deutsch"}})
	assertInvalid(t, err, "title.en", "The title field is required.")
	_, err = s.CreateIn(ctx, editor, "pages", "*", map[string]any{"title": "Plain"})
	assertInvalid(t, err, "title", `With locale=*, the title field takes an object keyed by locale, such as {"en": …}.`)
	_, err = s.CreateIn(ctx, editor, "pages", "*", map[string]any{"title": map[string]any{"en": "Hi", "xx": "?"}})
	assertInvalid(t, err, "title.xx", `There is no locale "xx". Use one of: en, es, de, de-AT, fr, or * for every locale.`)
	p, err := s.CreateIn(ctx, editor, "pages", "*", map[string]any{"title": map[string]any{"en": "Hi", "es": "Hola"}, "note": "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p["title"], store.ByLocale{"en": "Hi", "es": "Hola", "de": nil, "de-AT": nil, "fr": nil}) || p["note"] != "shared" {
		t.Fatalf("created with every locale = %v", p)
	}
	// A locale left out keeps its values; null removes a translation.
	id := p["id"].(string)
	p = mustUpdateIn(t, ctx, s, "pages", id, "*", map[string]any{"title": map[string]any{"de": "Hallo"}})
	if p["title"].(store.ByLocale)["es"] != "Hola" || p["title"].(store.ByLocale)["de"] != "Hallo" {
		t.Fatalf("partial update = %v", p)
	}
	p = mustUpdateIn(t, ctx, s, "pages", id, "es", map[string]any{"title": nil})
	if p["title"] != "Hi" || !reflect.DeepEqual(p[store.LocalesKey], []string{"en", "de"}) {
		t.Fatalf("removed Spanish = %v", p)
	}
	// A locale without fallback requires its required fields once it has
	// any value.
	_, err = s.UpdateIn(ctx, editor, "articles", mustCreate(t, ctx, s, "articles", map[string]any{"title": "x"})["id"].(string), "fr", map[string]any{"body": "Texte"})
	if err != nil {
		t.Fatalf("a draft does not check Required: %v", err)
	}
	_, err = s.UpdateIn(ctx, editor, "pages", id, "fr", map[string]any{"title": nil})
	if err != nil {
		t.Fatalf("an empty locale without fallback is fine: %v", err)
	}
	_, err = s.UpdateIn(ctx, editor, "pages", id, "fr", map[string]any{"summary": "Résumé"})
	assertInvalid(t, err, "title", "The title field is required.")
	_, err = s.UpdateIn(ctx, editor, "pages", id, "*", map[string]any{"summary": map[string]any{"fr": "Résumé"}})
	assertInvalid(t, err, "title.fr", "The title field is required.")
	// A locale with a fallback falls back instead.
	mustUpdateIn(t, ctx, s, "pages", id, "de-AT", map[string]any{"summary": "Zusammenfassung"})
	mustUpdateIn(t, ctx, s, "pages", id, "fr", map[string]any{"summary": "Résumé", "title": "Bonjour"})
	_, err = s.UpdateIn(ctx, editor, "pages", id, "fr", map[string]any{"title": nil})
	assertInvalid(t, err, "title", "The title field is required.")
	// The default locale always requires it.
	_, err = s.Update(ctx, editor, "pages", id, map[string]any{"title": nil})
	assertInvalid(t, err, "title", "The title field is required.")
	_, err = s.UpdateIn(ctx, editor, "pages", id, "de", map[string]any{"note": nil, "summary": "x", "title": ""})
	if err != nil {
		t.Fatalf("an empty German title falls back: %v", err)
	}
	// Shared fields in a locale write change for every locale.
	mustUpdateIn(t, ctx, s, "pages", id, "de", map[string]any{"note": "changed"})
	if r := readIn(t, ctx, s, "pages", id, store.ReadOptions{}); r["note"] != "changed" || r["title"] != "Hi" {
		t.Fatalf("shared change = %v", r)
	}
}

func TestLocalizedVersionsHoldEveryLocale(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	p := mustCreate(t, ctx, s, "pages", map[string]any{"title": "One"})
	id := p["id"].(string)
	mustUpdateIn(t, ctx, s, "pages", id, "de", map[string]any{"title": "Eins"})
	mustUpdateIn(t, ctx, s, "pages", id, "*", map[string]any{"title": map[string]any{"en": "One!", "es": "Uno"}, "note": "n"})

	history, err := s.History(ctx, editor, "pages", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("one write is one version: %d", len(history))
	}
	if got := history[0].Changed; !reflect.DeepEqual(got, []string{"note", "title.en", "title.es"}) {
		t.Fatalf("changed = %v", got)
	}
	if got := history[1].Changed; !reflect.DeepEqual(got, []string{"title.de"}) {
		t.Fatalf("changed = %v", got)
	}
	data, _ := json.Marshal(history[1].Snapshot["title"])
	if string(data) != `{"de":"Eins","de-AT":null,"en":"One","es":null,"fr":null}` {
		t.Fatalf("snapshot title = %s", data)
	}
	v2, err := s.GetVersion(ctx, editor, "pages", id, 2, store.ReadOptions{Locale: "de"})
	if err != nil || v2["title"] != "Eins" || v2[store.LocaleKey] != "de" {
		t.Fatalf("version 2 in de = %v, %v", v2, err)
	}
	r, err := s.Restore(ctx, editor, "pages", id, 2)
	if err != nil {
		t.Fatal(err)
	}
	all := readIn(t, ctx, s, "pages", id, store.ReadOptions{Locale: "*"})
	if !reflect.DeepEqual(all["title"], store.ByLocale{"en": "One", "es": nil, "de": "Eins", "de-AT": nil, "fr": nil}) || r["note"] != nil {
		t.Fatalf("restored = %v, %v", all, r)
	}
	// Deleting keeps every locale in the last version; restoring the
	// deleted record brings them back.
	if err := s.Delete(ctx, editor, "pages", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, editor, "pages", id, 4); err != nil {
		t.Fatal(err)
	}
	if r := readIn(t, ctx, s, "pages", id, store.ReadOptions{Locale: "de"}); r["title"] != "Eins" {
		t.Fatalf("recreated in de = %v", r)
	}
}

func TestLocalizedDraftsPublishEveryLocale(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "sections": []any{map[string]any{"heading": "One"}}})
	id := a["id"].(string)
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"title": "Hallo", "sections": []any{}})
	mustPublish(t, ctx, s, "articles", id)
	pub := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "de"})
	if pub["title"] != "Hallo" || pub["slug"] != "hallo" || len(pub["sections"].([]map[string]any)) != 0 {
		t.Fatalf("published in de = %v", pub)
	}
	// An empty list is a value in German: no fallback to the English one.
	if _, ok := pub[store.FallbackKey].(map[string]string)["sections"]; ok {
		t.Fatalf("an empty list is German: %v", pub[store.FallbackKey])
	}
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"title": "Hallo neu"})
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "de"}); r["title"] != "Hallo" {
		t.Fatalf("a working change is not published: %v", r)
	}
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "de", Draft: true}); r["title"] != "Hallo neu" || r[store.StatusKey] != store.StatusChanged {
		t.Fatalf("working copy = %v", r)
	}
	history, _ := s.History(ctx, editor, "articles", id)
	mustPublish(t, ctx, s, "articles", id)
	after, _ := s.History(ctx, editor, "articles", id)
	if len(after) != len(history)+1 || !reflect.DeepEqual(after[0].Changed, []string{"title.de"}) {
		t.Fatalf("publish version changed = %v", after[0].Changed)
	}
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "de"}); r["title"] != "Hallo neu" {
		t.Fatalf("published = %v", r)
	}
	// Removing the German translation and publishing removes it from the
	// published copy too.
	if _, err := s.DeleteLocale(ctx, editor, "articles", id, "de"); err != nil {
		t.Fatal(err)
	}
	mustPublish(t, ctx, s, "articles", id)
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "de"}); r["title"] != "Hello" || !reflect.DeepEqual(r[store.LocalesKey], []string{"en"}) {
		t.Fatalf("published without German = %v", r)
	}
	// Unpublishing and deleting remove the published locales.
	if _, err := s.Unpublish(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteLocale(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	p := mustCreate(t, ctx, s, "pages", map[string]any{"title": "One"})
	id := p["id"].(string)
	if _, err := s.DeleteLocale(ctx, editor, "pages", id, "de"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no German to remove: %v", err)
	}
	mustUpdateIn(t, ctx, s, "pages", id, "de", map[string]any{"title": "Eins"})
	r, err := s.DeleteLocale(ctx, editor, "pages", id, "de")
	if err != nil || r["title"] != "One" || r[store.LocaleKey] != "de" {
		t.Fatalf("removed = %v, %v", r, err)
	}
	history, _ := s.History(ctx, editor, "pages", id)
	if !reflect.DeepEqual(history[0].Changed, []string{"title.de"}) {
		t.Fatalf("changed = %v", history[0].Changed)
	}
	_, err = s.DeleteLocale(ctx, editor, "pages", id, "en")
	assertInvalid(t, err, "locale", "English is the default locale, which every record has. Delete the record instead.")
}

func TestRolesLimitedToLocales(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	p := mustCreate(t, ctx, s, "pages", map[string]any{"title": "One"})
	id := p["id"].(string)
	if _, err := s.UpdateIn(ctx, translator, "pages", id, "de", map[string]any{"title": "Eins"}); err != nil {
		t.Fatalf("a German translator writes German: %v", err)
	}
	denied := func(err error, reason string) {
		t.Helper()
		var d *store.DeniedError
		if !errors.As(err, &d) || d.Decision.Reason != reason {
			t.Fatalf("got %v, want a denial: %s", err, reason)
		}
	}
	_, err := s.Update(ctx, translator, "pages", id, map[string]any{"title": "Uno"})
	denied(err, "The German translators role may not edit English.")
	_, err = s.UpdateIn(ctx, translator, "pages", id, "de", map[string]any{"note": "shared"})
	denied(err, "The German translators role may not edit English.")
	_, err = s.UpdateIn(ctx, translator, "pages", id, "es", map[string]any{"title": "Uno"})
	denied(err, "The German translators role may not edit Español.")
	_, err = s.CreateIn(ctx, translator, "pages", "de", map[string]any{"title": "Neu"})
	denied(err, "The German translators role may not edit English.")
	denied(s.Delete(ctx, translator, "pages", id), "The German translators role may not edit English.")
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})
	_, err = s.Publish(ctx, translator, "articles", a["id"].(string), store.PublishOptions{})
	denied(err, "The German translators role may not edit English.")
	// Reads are not limited.
	if _, err := s.Get(ctx, translator, "pages", id, store.ReadOptions{Locale: "es"}); err != nil {
		t.Fatal(err)
	}
	// Collections without localized fields are not limited either.
	if _, err := s.Create(ctx, translator, "authors", map[string]any{"name": "Ada"}); err != nil {
		t.Fatal(err)
	}
}

func TestLocalizedHooksSeeTheLocale(t *testing.T) {
	var seen []string
	ctx, s := setupLocales(t, nil, store.WithHooks("pages", store.Hooks{
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			if e.Op == version.Updated && e.Locale == "de" {
				e.Values["title"] = strings.ToUpper(e.Values["title"].(string))
			}
			return nil
		},
		BeforeCommit: func(ctx context.Context, e store.Event) error {
			seen = append(seen, string(e.Op)+" "+e.Locale+" "+strings.Join(e.Changed, ","))
			return nil
		},
	}))
	p := mustCreate(t, ctx, s, "pages", map[string]any{"title": "One"})
	r := mustUpdateIn(t, ctx, s, "pages", p["id"].(string), "de", map[string]any{"title": "eins"})
	if r["title"] != "EINS" {
		t.Fatalf("a hook changes the German value: %v", r)
	}
	mustUpdateIn(t, ctx, s, "pages", p["id"].(string), "*", map[string]any{"title": map[string]any{"es": "uno"}})
	want := []string{"create en slug,title.en", "update de title.de", "update  title.es"}
	if !slices.Equal(seen, want) {
		t.Fatalf("events = %q", seen)
	}
}
