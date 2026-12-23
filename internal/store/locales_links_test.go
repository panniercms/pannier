package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// These tests cover localized many-to-many fields (ADR 0029, the note of
// 2026-12-09): links per locale in <collection>__locales__<field>.

func linkedCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "tags", Singular: "Tag", Drafts: true, Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Relations("tags", "tags", schema.Localized),
		}},
	}
}

// tagIDs creates and publishes a tag for each name, and returns their IDs
// by name.
func tagIDs(t *testing.T, ctx context.Context, s *store.Store, names ...string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, name := range names {
		tag := mustCreate(t, ctx, s, "tags", map[string]any{"name": name})
		ids[name] = tag["id"].(string)
		mustPublish(t, ctx, s, "tags", ids[name])
	}
	return ids
}

func ids(v any) []string {
	switch v := v.(type) {
	case []string:
		return v
	case []any:
		out := []string{}
		for _, id := range v {
			out = append(out, id.(string))
		}
		return out
	}
	return nil
}

func TestLocalizedLinksReadWithFallback(t *testing.T) {
	ctx, s := setupLocales(t, linkedCollections())
	tag := tagIDs(t, ctx, s, "go", "design", "diseño", "entwurf")
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "tags": []any{tag["go"], tag["design"]}})
	id := a["id"].(string)
	read := func(opts store.ReadOptions) store.Record {
		t.Helper()
		opts.Draft = true
		return readIn(t, ctx, s, "articles", id, opts)
	}

	// Untranslated, a locale falls back to the default's links.
	es := read(store.ReadOptions{Locale: "es"})
	if !slices.Equal(ids(es["tags"]), []string{tag["go"], tag["design"]}) || es[store.FallbackKey].(map[string]string)["tags"] != "en" {
		t.Fatalf("es before = %v", es)
	}
	// Its own list, in its own order.
	w := mustUpdateIn(t, ctx, s, "articles", id, "es", map[string]any{"tags": []any{tag["diseño"], tag["go"]}})
	if !slices.Equal(ids(w["tags"]), []string{tag["diseño"], tag["go"]}) {
		t.Fatalf("written in es = %v", w["tags"])
	}
	es = read(store.ReadOptions{Locale: "es"})
	if !slices.Equal(ids(es["tags"]), []string{tag["diseño"], tag["go"]}) || !reflect.DeepEqual(es[store.LocalesKey], []string{"en", "es"}) {
		t.Fatalf("es = %v", es)
	}
	if _, ok := es[store.FallbackKey].(map[string]string)["tags"]; ok {
		t.Fatalf("es has its own tags: %v", es[store.FallbackKey])
	}
	if en := read(store.ReadOptions{}); !slices.Equal(ids(en["tags"]), []string{tag["go"], tag["design"]}) {
		t.Fatalf("the default's links stay: %v", en["tags"])
	}
	// de-AT falls back through de, which has a list.
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"tags": []any{tag["entwurf"]}})
	at := read(store.ReadOptions{Locale: "de-AT"})
	if !slices.Equal(ids(at["tags"]), []string{tag["entwurf"]}) || at[store.FallbackKey].(map[string]string)["tags"] != "de" {
		t.Fatalf("de-AT = %v", at)
	}
	// Without fallback, an untranslated list is empty.
	if strict := read(store.ReadOptions{Locale: "de-AT", NoFallback: true}); !reflect.DeepEqual(strict["tags"], []string{}) {
		t.Fatalf("de-AT without fallback = %#v", strict["tags"])
	}
	if fr := read(store.ReadOptions{Locale: "fr"}); !reflect.DeepEqual(fr["tags"], []string{}) {
		t.Fatalf("fr has no fallback = %#v", fr["tags"])
	}
	// Every locale.
	all := read(store.ReadOptions{Locale: "*"})
	want := store.ByLocale{"en": []string{tag["go"], tag["design"]}, "es": []string{tag["diseño"], tag["go"]}, "de": []string{tag["entwurf"]}, "de-AT": nil, "fr": nil}
	if !reflect.DeepEqual(all["tags"], want) {
		t.Fatalf("every locale = %#v", all["tags"])
	}

	// An empty list is a value: no fallback.
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"tags": []any{}})
	if de := read(store.ReadOptions{Locale: "de"}); !reflect.DeepEqual(de["tags"], []string{}) || de[store.FallbackKey].(map[string]string)["tags"] != "" {
		t.Fatalf("de with an empty list = %v", de)
	}
	if all := read(store.ReadOptions{Locale: "*"}); !reflect.DeepEqual(all["tags"].(store.ByLocale)["de"], []string{}) {
		t.Fatalf("an empty list in de = %#v", all["tags"])
	}
	// Null removes the translation: the row goes too, as it has no values.
	mustUpdateIn(t, ctx, s, "articles", id, "de", map[string]any{"tags": nil})
	de := read(store.ReadOptions{Locale: "de"})
	if !slices.Equal(ids(de["tags"]), []string{tag["go"], tag["design"]}) || slices.Contains(de[store.LocalesKey].([]string), "de") {
		t.Fatalf("de removed = %v", de)
	}
	if n, err := db.Table("articles__locales__tags").WhereEq("locale", "de").Count(ctx); err != nil || n != 0 {
		t.Fatalf("German links left: %d, %v", n, err)
	}

	// A target that does not exist is refused, keyed by path with *.
	_, err := s.UpdateIn(ctx, editor, "articles", id, "*", map[string]any{"tags": map[string]any{"es": []any{"0193b6c0-0000-7000-8000-000000000000"}}})
	assertInvalid(t, err, "tags.es", "Some of the chosen tags no longer exist in tags.")
	// Writes with every locale, a locale left out kept.
	mustUpdateIn(t, ctx, s, "articles", id, "*", map[string]any{"tags": map[string]any{"en": []any{tag["design"]}, "de": []any{tag["entwurf"]}}})
	all = read(store.ReadOptions{Locale: "*"})
	want = store.ByLocale{"en": []string{tag["design"]}, "es": []string{tag["diseño"], tag["go"]}, "de": []string{tag["entwurf"]}, "de-AT": nil, "fr": nil}
	if !reflect.DeepEqual(all["tags"], want) {
		t.Fatalf("after a write of every locale = %#v", all["tags"])
	}
	history, err := s.History(ctx, editor, "articles", id)
	if err != nil {
		t.Fatal(err)
	}
	if got := history[0].Changed; !reflect.DeepEqual(got, []string{"tags.de", "tags.en"}) {
		t.Fatalf("changed = %v", got)
	}
}

func TestLocalizedLinksFilterAndExpand(t *testing.T) {
	ctx, s := setupLocales(t, linkedCollections())
	tag := tagIDs(t, ctx, s, "go", "design", "diseño")
	own := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Own", "tags": []any{tag["go"]}})["id"].(string)
	mustUpdateIn(t, ctx, s, "articles", own, "es", map[string]any{"tags": []any{tag["diseño"]}})
	shared := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Shared", "tags": []any{tag["go"], tag["design"]}})["id"].(string)
	none := mustCreate(t, ctx, s, "articles", map[string]any{"title": "None"})["id"].(string)
	emptied := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Emptied", "tags": []any{tag["design"]}})["id"].(string)
	mustUpdateIn(t, ctx, s, "articles", emptied, "es", map[string]any{"tags": []any{}})

	list := func(locale string, noFallback bool, filters ...store.Filter) []string {
		t.Helper()
		page, err := s.List(ctx, editor, "articles", store.ListOptions{Draft: true, Locale: locale, NoFallback: noFallback, Filters: filters, Sort: "title"})
		if err != nil {
			t.Fatalf("list %s %v: %v", locale, filters, err)
		}
		var out []string
		for _, r := range page.Items {
			out = append(out, r["id"].(string))
		}
		slices.Sort(out)
		return out
	}
	sorted := func(ids ...string) []string {
		slices.Sort(ids)
		return ids
	}
	f := func(path, op string, values ...string) store.Filter {
		return store.Filter{Path: path, Op: op, Values: values}
	}
	for _, c := range []struct {
		locale     string
		noFallback bool
		filter     store.Filter
		want       []string
	}{
		{"", false, f("tags", "any", tag["go"]), sorted(own, shared)},
		{"es", false, f("tags", "any", tag["go"]), sorted(shared)},
		{"es", false, f("tags", "eq", tag["diseño"]), sorted(own)},
		{"es", false, f("tags", "any", tag["design"]), sorted(shared)}, // emptied has none in Spanish
		{"es", false, f("tags", "none", tag["go"]), sorted(own, none, emptied)},
		{"es", false, f("tags", "all", tag["go"], tag["design"]), sorted(shared)},
		{"es", false, f("tags", "null", "true"), sorted(none, emptied)},
		{"es", false, f("tags", "null", "false"), sorted(own, shared)},
		{"es", false, f("tags.name", "eq", "diseño"), sorted(own)},
		{"es", true, f("tags", "any", tag["go"]), nil},
		{"es", true, f("tags", "null", "true"), sorted(shared, none, emptied)},
		{"es", true, f("tags", "none", tag["go"]), sorted(own, shared, none, emptied)},
		{"de-AT", false, f("tags", "any", tag["go"]), sorted(own, shared)},
		{"*", false, f("tags", "any", tag["design"]), sorted(shared, emptied)},
	} {
		if got := list(c.locale, c.noFallback, c.filter); !slices.Equal(got, c.want) {
			t.Errorf("%s (fallback %v) %v = %v, want %v", c.locale, !c.noFallback, c.filter, got, c.want)
		}
	}

	// Expanding reads the list of the locale asked for.
	r, err := s.Get(ctx, editor, "articles", own, store.ReadOptions{Draft: true, Locale: "es", Expand: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	expanded := r["tags"].([]store.Record)
	if len(expanded) != 1 || expanded[0]["name"] != "diseño" {
		t.Fatalf("expanded in es = %v", r["tags"])
	}
	if _, err := s.Get(ctx, editor, "articles", own, store.ReadOptions{Draft: true, Locale: "*", Expand: []string{"tags"}}); err == nil {
		t.Fatal("a localized field cannot be expanded with every locale")
	}
	// Fields narrows it like any field.
	r, err = s.Get(ctx, editor, "articles", own, store.ReadOptions{Draft: true, Locale: "es", Fields: []string{"title"}})
	if err != nil || r["tags"] != nil {
		t.Fatalf("fields = %v, %v", r, err)
	}
}

func TestLocalizedLinksKeepTargetsInUse(t *testing.T) {
	ctx, s := setupLocales(t, linkedCollections())
	tag := tagIDs(t, ctx, s, "go", "diseño")
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "tags": []any{tag["go"]}})
	id := a["id"].(string)
	mustUpdateIn(t, ctx, s, "articles", id, "es", map[string]any{"title": "Hola", "tags": []any{tag["diseño"]}})

	// Used by the Spanish list only.
	used, err := s.UsedByIn(ctx, editor, "tags", tag["diseño"], "es", 10)
	if err != nil || used.Total != 1 || used.Records[0].ID != id || used.Records[0].Title != "Hola" {
		t.Fatalf("used by = %+v, %v", used, err)
	}
	var conflict *store.ConflictError
	if err := s.Delete(ctx, editor, "tags", tag["diseño"]); !errors.As(err, &conflict) {
		t.Fatalf("deleting a tag used in Spanish = %v", err)
	}
	// Once the Spanish list no longer has it, it can go.
	mustUpdateIn(t, ctx, s, "articles", id, "es", map[string]any{"tags": []any{tag["go"]}})
	if err := s.Delete(ctx, editor, "tags", tag["diseño"]); err != nil {
		t.Fatal(err)
	}
	// Deleting the article deletes its links in every locale.
	if err := s.Delete(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table("articles__locales__tags").Count(ctx); err != nil || n != 0 {
		t.Fatalf("links left: %d, %v", n, err)
	}
}

func TestLocalizedLinksPublishAndRestore(t *testing.T) {
	ctx, s := setupLocales(t, linkedCollections())
	tag := tagIDs(t, ctx, s, "go", "diseño")
	draftTag := mustCreate(t, ctx, s, "tags", map[string]any{"name": "borrador"})["id"].(string)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "tags": []any{tag["go"]}})
	id := a["id"].(string)
	mustUpdateIn(t, ctx, s, "articles", id, "es", map[string]any{"tags": []any{tag["diseño"], draftTag}})

	// The unpublished Spanish tag is offered for publishing with the article.
	links, err := s.UnpublishedLinks(ctx, editor, "articles", id)
	if err != nil || len(links) != 1 || links[0].ID != draftTag {
		t.Fatalf("unpublished links = %v, %v", links, err)
	}
	mustPublish(t, ctx, s, "articles", id)
	// The published copy has the Spanish list, without the unpublished tag.
	pub := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "es"})
	if !slices.Equal(ids(pub["tags"]), []string{tag["diseño"]}) {
		t.Fatalf("published in es = %v", pub["tags"])
	}
	all := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "*"})
	if !reflect.DeepEqual(all["tags"].(store.ByLocale)["es"], []string{tag["diseño"]}) {
		t.Fatalf("published every locale = %#v", all["tags"])
	}
	page, err := s.List(ctx, editor, "articles", store.ListOptions{Locale: "es", Filters: []store.Filter{{Path: "tags", Op: "any", Values: []string{draftTag}}}})
	if err != nil || page.Total != 0 {
		t.Fatalf("a filter on an unpublished tag in es = %v, %v", page.Total, err)
	}
	// A working change is not published until it is.
	mustUpdateIn(t, ctx, s, "articles", id, "es", map[string]any{"tags": []any{tag["go"]}})
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "es"}); !slices.Equal(ids(r["tags"]), []string{tag["diseño"]}) {
		t.Fatalf("published in es after a save = %v", r["tags"])
	}

	// Versions hold every locale's list; restoring brings them back.
	history, err := s.History(ctx, editor, "articles", id)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(history[2].Snapshot["tags"])
	if string(data) != `{"de":null,"de-AT":null,"en":["`+tag["go"]+`"],"es":["`+tag["diseño"]+`","`+draftTag+`"],"fr":null}` {
		t.Fatalf("snapshot tags = %s", data)
	}
	v2, err := s.GetVersion(ctx, editor, "articles", id, 2, store.ReadOptions{Locale: "es"})
	if err != nil || !slices.Equal(ids(v2["tags"]), []string{tag["diseño"], draftTag}) {
		t.Fatalf("version 2 in es = %v, %v", v2, err)
	}
	if v1, err := s.GetVersion(ctx, editor, "articles", id, 1, store.ReadOptions{Locale: "es"}); err != nil || !slices.Equal(ids(v1["tags"]), []string{tag["go"]}) {
		t.Fatalf("version 1 in es falls back = %v, %v", v1, err)
	}
	if _, err := s.Restore(ctx, editor, "articles", id, 2); err != nil {
		t.Fatal(err)
	}
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "es", Draft: true}); !slices.Equal(ids(r["tags"]), []string{tag["diseño"], draftTag}) {
		t.Fatalf("restored in es = %v", r["tags"])
	}
	if _, err := s.Restore(ctx, editor, "articles", id, 1); err != nil {
		t.Fatal(err)
	}
	if r := readIn(t, ctx, s, "articles", id, store.ReadOptions{Locale: "es", Draft: true}); r[store.FallbackKey].(map[string]string)["tags"] != "en" {
		t.Fatalf("restored to before Spanish = %v", r)
	}
	// Unpublishing and deleting remove the published links.
	if _, err := s.Unpublish(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table("articles__published__locales__tags").Count(ctx); err != nil || n != 0 {
		t.Fatalf("published links left: %d, %v", n, err)
	}
}

func TestPlanLocalizesManyToManyFields(t *testing.T) {
	tags := &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
	notesWithTags := func(f *schema.Field) []*schema.Collection {
		return []*schema.Collection{tags, {Name: "notes", Drafts: true, Fields: []*schema.Field{schema.Text("title", schema.Localized), f}}}
	}
	ctx, s := setupLocales(t, notesWithTags(schema.Relations("tags", "tags")))
	tagA := mustCreate(t, ctx, s, "tags", map[string]any{"name": "a"})["id"].(string)
	tagB := mustCreate(t, ctx, s, "tags", map[string]any{"name": "b"})["id"].(string)
	n := mustCreate(t, ctx, s, "notes", map[string]any{"title": "One", "tags": []any{tagA, tagB}})
	id := n["id"].(string)
	mustPublish(t, ctx, s, "notes", id)
	apply := func(p store.Plan) {
		t.Helper()
		if err := p.Apply(ctx, true); err != nil {
			t.Fatal(err)
		}
		forgetStatements(ctx)
	}

	// Localizing it is safe: its links are the default locale's.
	cs := notesWithTags(schema.Relations("tags", "tags", schema.Localized))
	p := planWith(t, ctx, localeSettings(), cs...)
	wantPlan(t, p,
		"[safe] Add column notes__locales.tags (marks the locales with their own tags): notes.tags is localized; its existing links are the default locale's",
		"[safe] Add column notes__published__locales.tags (marks the locales with their own tags): notes.tags is localized; its existing links are the default locale's",
		"[safe] Create link table notes__locales__tags for notes.tags in other locales than the default (relations to tags)",
		"[safe] Create link table notes__published__locales__tags for notes__published.tags in other locales than the default (relations to tags)",
		"[safe] Record the shapes of notes.tags, for the next plan to compare with",
	)
	if p.Destructive() {
		t.Fatal("localizing is safe")
	}
	apply(p)
	if again := planWith(t, ctx, localeSettings(), cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s = newStoreFor(t, localeSettings(), cs)
	if r := readIn(t, ctx, s, "notes", id, store.ReadOptions{Locale: "es"}); !slices.Equal(ids(r["tags"]), []string{tagA, tagB}) || r[store.FallbackKey].(map[string]string)["tags"] != "en" {
		t.Fatalf("existing links in es = %v", r)
	}
	mustUpdateIn(t, ctx, s, "notes", id, "es", map[string]any{"tags": []any{tagB}})
	mustUpdateIn(t, ctx, s, "notes", id, "de", map[string]any{"tags": []any{tagA}})
	mustUpdateIn(t, ctx, s, "notes", id, "fr", map[string]any{"title": "Un"})
	mustPublish(t, ctx, s, "notes", id)

	// A locale removed: its links go with its rows.
	fewer := localeSettings()
	fewer.Locales = slices.DeleteFunc(slices.Clone(fewer.Locales), func(l schema.Locale) bool { return l.Code == "es" })
	p = planWith(t, ctx, fewer, cs...)
	wantPlan(t, p,
		"[destructive] Delete the 1 row(s) of notes__locales in locale es, which is no longer one of the locales, and its 1 link(s) in notes__locales__tags",
		"[destructive] Delete the 1 row(s) of notes__published__locales in locale es, which is no longer one of the locales, and its 1 link(s) in notes__published__locales__tags",
	)
	apply(p)

	// The default changed: the links swap like values.
	swapped := fewer
	swapped.Default = "de"
	p = planWith(t, ctx, swapped, cs...)
	wantPlan(t, p,
		"[risky] Change the default locale of notes from en to de: swap the values of 1 record(s) that have values in de between notes and notes__locales; the others keep their en values as the default",
		"[risky] Change the default locale of notes__published from en to de: swap the values of 1 record(s) that have values in de between notes__published and notes__published__locales; the others keep their en values as the default",
		"[safe] Record the default locale (de), for the next plan to compare with",
	)
	apply(p)
	s = newStoreFor(t, swapped, cs)
	for _, draft := range []bool{true, false} {
		all := readIn(t, ctx, s, "notes", id, store.ReadOptions{Locale: "*", Draft: draft})
		want := store.ByLocale{"en": []string{tagA, tagB}, "de": []string{tagA}, "de-AT": nil, "fr": nil}
		if !reflect.DeepEqual(all["tags"], want) {
			t.Fatalf("after the swap (draft %v) = %#v", draft, all["tags"])
		}
		// fr had a title only: its row keeps no list.
		if all["title"].(store.ByLocale)["fr"] != "Un" {
			t.Fatalf("fr title = %v", all["title"])
		}
	}

	// Not localized any more: one destructive step that counts the links.
	cs = notesWithTags(schema.Relations("tags", "tags"))
	p = planWith(t, ctx, swapped, cs...)
	wantPlan(t, p,
		"[destructive] Drop link table notes__locales__tags and column notes__locales.tags: the field is no longer localized, so its links in other locales than the default are lost (en: 2); the default locale's stay",
		"[destructive] Drop link table notes__published__locales__tags and column notes__published__locales.tags: the field is no longer localized, so its links in other locales than the default are lost (en: 2); the default locale's stay",
		"[safe] Record the shapes of notes.tags, for the next plan to compare with",
	)
	apply(p)
	if again := planWith(t, ctx, swapped, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s = newStoreFor(t, swapped, cs)
	if r := readIn(t, ctx, s, "notes", id, store.ReadOptions{}); !slices.Equal(ids(r["tags"]), []string{tagA}) {
		t.Fatalf("the default locale's links stay: %v", r["tags"])
	}
}

func TestPlanLocalizesManyToManyInACollectionWithoutOtherLocalizedFields(t *testing.T) {
	tags := &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
	notesWith := func(f *schema.Field) []*schema.Collection {
		return []*schema.Collection{tags, {Name: "notes", Fields: []*schema.Field{schema.Text("title"), f}}}
	}
	ctx, s := setupLocales(t, notesWith(schema.Relation("tag", "tags", schema.Localized)))
	tagA := mustCreate(t, ctx, s, "tags", map[string]any{"name": "a"})["id"].(string)
	tagB := mustCreate(t, ctx, s, "tags", map[string]any{"name": "b"})["id"].(string)
	id := mustCreate(t, ctx, s, "notes", map[string]any{"title": "One", "tag": tagA})["id"].(string)
	mustUpdateIn(t, ctx, s, "notes", id, "es", map[string]any{"tag": tagB})

	// A localized relation becomes a localized many-to-many field: each
	// locale's ID moves to its links.
	cs := notesWith(schema.Relations("tag", "tags", schema.Localized))
	p := planWith(t, ctx, localeSettings(), cs...)
	wantPlan(t, p,
		"[safe] Create link table notes__tag for notes.tag (relations to tags)",
		"[safe] Create link table notes__locales__tag for notes.tag in other locales than the default (relations to tags)",
		"[risky] Change notes.tag from relation to relations: move its IDs to link table notes__tag and drop the column; all 1 link(s) are kept",
		"[risky] Change notes__locales.tag from relation to relations: move its IDs to link table notes__locales__tag, keeping the column to mark the locales with a list; all 1 link(s) are kept",
		"[safe] Record the shapes of notes.tag, for the next plan to compare with",
	)
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	forgetStatements(ctx)
	if again := planWith(t, ctx, localeSettings(), cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s = newStoreFor(t, localeSettings(), cs)
	all := readIn(t, ctx, s, "notes", id, store.ReadOptions{Locale: "*"})
	if !reflect.DeepEqual(all["tag"], store.ByLocale{"en": []string{tagA}, "es": []string{tagB}, "de": nil, "de-AT": nil, "fr": nil}) {
		t.Fatalf("after the change = %#v", all["tag"])
	}

	// The collection stops being localized: its locales tables go.
	cs = notesWith(schema.Relations("tag", "tags"))
	p = planWith(t, ctx, localeSettings(), cs...)
	wantPlan(t, p,
		"[destructive] Drop table notes__locales and notes__locales__tag: no field is localized any more, so the values in other locales than the default are lost (rows per locale: es: 1); the default locale's stay",
		"[safe] Record the shapes of notes.tag, for the next plan to compare with",
	)
	apply := p.Apply(ctx, true)
	if apply != nil {
		t.Fatal(apply)
	}
	if again := planWith(t, ctx, localeSettings(), cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
}
