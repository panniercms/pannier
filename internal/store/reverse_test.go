package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/db"
	dbschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover reverse fields (ADR 0041 phase 4): schema.Reverse,
// computed on read from a relation, a many-to-many field or a link.

func reverseCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Singular: "Author", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
			schema.Reverse("articles", "articles", "author", schema.ReverseSort("-rank"), schema.ReverseLimit(2)),
			schema.Reverse("promoted_by", "articles", "cta", schema.Label("Promoted by")),
		}},
		{Name: "tags", Singular: "Tag", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
			schema.Reverse("articles", "articles", "tags", schema.ReverseSort("title")),
		}},
		{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Integer("rank"),
			schema.Relation("author", "authors"),
			schema.Relations("tags", "tags"),
			schema.Link("cta", schema.Targets("authors")),
			schema.Text("note", schema.Private),
		}},
	}
}

type reverseSite struct {
	ctx      context.Context
	s        *store.Store
	queries  []string
	counting atomic.Bool
}

func setupReverse(t *testing.T) *reverseSite {
	t.Helper()
	reg, err := schema.NewRegistry(reverseCollections()...)
	if err != nil {
		t.Fatal(err)
	}
	rs := &reverseSite{}
	ctx := testdb.OpenListening(t, func(_ context.Context, q db.ExecutedQuery) {
		if rs.counting.Load() {
			rs.queries = append(rs.queries, q.SQL)
		}
	}, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"authors": {access.Read}, "tags": {access.Read}, "articles": {access.Read}}
	rs.ctx = ctx
	rs.s = store.New(reg, store.WithAuthorizer(access.NewPolicy(append(access.DefaultRoles(), public)...)))
	return rs
}

func (rs *reverseSite) create(t *testing.T, collection string, input map[string]any, publish bool) string {
	t.Helper()
	r, err := rs.s.Create(rs.ctx, admin, collection, input)
	if err != nil {
		t.Fatalf("create %s: %v", collection, err)
	}
	id := r["id"].(string)
	if publish {
		if _, err := rs.s.Publish(rs.ctx, admin, collection, id, store.PublishOptions{}); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	return id
}

// reverseOf returns a record's reverse field: its total, its items as IDs
// (or the titles of expanded records) and more.
func reverseOf(t *testing.T, r store.Record, name string) (int, []string, string) {
	t.Helper()
	v, ok := r[name].(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v, want a reverse value", name, r[name])
	}
	var items []string
	for _, item := range v["items"].([]any) {
		switch item := item.(type) {
		case string:
			items = append(items, item)
		case store.Record:
			items = append(items, item["title"].(string))
		}
	}
	return v["total"].(int), items, v["more"].(string)
}

func TestReverseFromARelationIsSortedLimitedAndLinksToTheList(t *testing.T) {
	rs := setupReverse(t)
	ada := rs.create(t, "authors", map[string]any{"name": "Ada"}, false)
	grace := rs.create(t, "authors", map[string]any{"name": "Grace"}, false)
	low := rs.create(t, "articles", map[string]any{"title": "Low", "rank": 1, "author": ada}, true)
	high := rs.create(t, "articles", map[string]any{"title": "High", "rank": 9, "author": ada}, true)
	mid := rs.create(t, "articles", map[string]any{"title": "Mid", "rank": 5, "author": ada}, true)
	rs.create(t, "articles", map[string]any{"title": "Other", "rank": 7, "author": grace}, true)
	_ = low

	r, err := rs.s.Get(rs.ctx, admin, "authors", ada)
	if err != nil {
		t.Fatal(err)
	}
	total, items, more := reverseOf(t, r, "articles")
	if total != 3 || !slices.Equal(items, []string{high, mid}) {
		t.Fatalf("articles = %d %v, want 3 [High Mid]", total, items)
	}
	if want := "/api/v1/articles?filter[author]=" + ada + "&sort=-rank"; more != want {
		t.Errorf("more = %s, want %s", more, want)
	}
	// The list more names gives the same records.
	page, err := rs.s.List(rs.ctx, admin, "articles", store.ListOptions{Filters: []store.Filter{{Path: "author", Values: []string{ada}}}, Sort: "-rank"})
	if err != nil || page.Total != 3 || page.Items[0]["id"] != high {
		t.Fatalf("the list more names: %v %v", page, err)
	}

	// A record nothing points at has an empty list.
	none := rs.create(t, "authors", map[string]any{"name": "Nobody"}, false)
	r, _ = rs.s.Get(rs.ctx, admin, "authors", none)
	if total, items, _ := reverseOf(t, r, "articles"); total != 0 || len(items) != 0 {
		t.Errorf("nobody's articles = %d %v", total, items)
	}

	// Fields that leave it out leave it uncomputed.
	r, _ = rs.s.Get(rs.ctx, admin, "authors", ada, store.ReadOptions{Fields: []string{"name"}})
	if _, ok := r["articles"]; ok {
		t.Error("fields=name computed the reverse field")
	}
}

func TestReverseFromManyToManyAndLinks(t *testing.T) {
	rs := setupReverse(t)
	ada := rs.create(t, "authors", map[string]any{"name": "Ada"}, false)
	goTag := rs.create(t, "tags", map[string]any{"name": "Go"}, false)
	b := rs.create(t, "articles", map[string]any{"title": "Beta", "tags": []any{goTag}}, true)
	a := rs.create(t, "articles", map[string]any{"title": "Alpha", "tags": []any{goTag}, "cta": map[string]any{"type": "record", "collection": "authors", "id": ada}}, true)
	rs.create(t, "articles", map[string]any{"title": "Gamma"}, true)

	r, err := rs.s.Get(rs.ctx, admin, "tags", goTag)
	if err != nil {
		t.Fatal(err)
	}
	total, items, more := reverseOf(t, r, "articles")
	if total != 2 || !slices.Equal(items, []string{a, b}) {
		t.Fatalf("tag's articles = %d %v", total, items)
	}
	if want := "/api/v1/articles?filter[tags]=" + goTag + "&sort=title"; more != want {
		t.Errorf("more = %s, want %s", more, want)
	}

	r, err = rs.s.Get(rs.ctx, admin, "authors", ada)
	if err != nil {
		t.Fatal(err)
	}
	total, items, more = reverseOf(t, r, "promoted_by")
	if total != 1 || !slices.Equal(items, []string{a}) {
		t.Fatalf("promoted by = %d %v", total, items)
	}
	if want := "/api/v1/articles?filter[cta]=authors:" + ada + "&sort=-_created_at"; more != want {
		t.Errorf("more = %s, want %s", more, want)
	}
	page, err := rs.s.List(rs.ctx, admin, "articles", store.ListOptions{Filters: []store.Filter{store.ReverseFilter(rs.s.Registry().Collection("authors"), rs.s.Registry().Collection("articles").Field("cta"), ada)}})
	if err != nil || page.Total != 1 {
		t.Fatalf("the link's list: %v %v", page.Total, err)
	}
}

func TestReverseFollowsPermissionsAndDrafts(t *testing.T) {
	rs := setupReverse(t)
	ada := rs.create(t, "authors", map[string]any{"name": "Ada"}, false)
	rs.create(t, "articles", map[string]any{"title": "Published", "rank": 2, "author": ada}, true)
	rs.create(t, "articles", map[string]any{"title": "Draft", "rank": 1, "author": ada}, false)

	// A read of published copies counts the published articles; one of
	// drafts, by a reader who may preview, the working copies too.
	r, err := rs.s.Get(rs.ctx, access.GuestPrincipal(), "authors", ada)
	if err != nil {
		t.Fatal(err)
	}
	if total, _, more := reverseOf(t, r, "articles"); total != 1 || strings.Contains(more, "draft") {
		t.Errorf("guest's articles = %d, more %s", total, more)
	}
	r, err = rs.s.Get(rs.ctx, editor, "authors", ada, store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if total, _, more := reverseOf(t, r, "articles"); total != 2 || !strings.HasSuffix(more, "&sort=-rank&draft=true") {
		t.Errorf("editor's draft articles = %d, more %s", total, more)
	}

	// A reader who may not read articles does not get the field, and is
	// refused when asking for it, as when expanding.
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"authors": {access.Read}}
	authorsOnly := access.RoleDef{Name: "authors_only", Label: "Authors only", Permissions: map[string][]access.Action{"authors": {access.Read}}}
	narrow := store.New(rs.s.Registry(), store.WithAuthorizer(access.NewPolicy(append(access.DefaultRoles(), public, authorsOnly)...)))
	reader := access.Principal{Kind: access.Token, ID: "t5", Name: "Authors", Role: "authors_only"}
	r, err = narrow.Get(rs.ctx, reader, "authors", ada)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r["articles"]; ok {
		t.Error("a reader of authors only got their articles")
	}
	var denied *store.DeniedError
	if _, err := narrow.Get(rs.ctx, reader, "authors", ada, store.ReadOptions{Fields: []string{"articles"}}); !errors.As(err, &denied) {
		t.Errorf("asking for articles without reading them: %v", err)
	}
	if _, err := narrow.List(rs.ctx, reader, "authors", store.ListOptions{Expand: []string{"articles"}}); !errors.As(err, &denied) {
		t.Errorf("expanding articles without reading them: %v", err)
	}

	// Private fields of the listed records follow the reader's permissions.
	rs.create(t, "articles", map[string]any{"title": "Secret", "rank": 3, "author": ada, "note": "hidden"}, true)
	r, err = rs.s.Get(rs.ctx, access.GuestPrincipal(), "authors", ada, store.ReadOptions{Expand: []string{"articles"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range r["articles"].(map[string]any)["items"].([]any) {
		if _, ok := item.(store.Record)["note"]; ok {
			t.Errorf("a guest read a private field: %v", item)
		}
	}
}

func TestReverseInAListIsOneQueryPerPage(t *testing.T) {
	rs := setupReverse(t)
	for _, name := range []string{"Ada", "Grace", "Edsger", "Barbara", "Ken"} {
		id := rs.create(t, "authors", map[string]any{"name": name}, false)
		for i := range 3 {
			rs.create(t, "articles", map[string]any{"title": name + " " + string(rune('A'+i)), "rank": i, "author": id}, true)
		}
	}

	// Not asked for: not computed.
	page, err := rs.s.List(rs.ctx, admin, "authors", store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := page.Items[0]["articles"]; ok {
		t.Error("a list computed a reverse field nobody asked for")
	}

	rs.queries = nil
	rs.counting.Store(true)
	page, err = rs.s.List(rs.ctx, admin, "authors", store.ListOptions{Fields: []string{"name", "articles"}, Expand: []string{"articles"}})
	rs.counting.Store(false)
	if err != nil {
		t.Fatal(err)
	}
	reverse, reads := 0, 0
	for _, q := range rs.queries {
		if strings.Contains(q, "_reverse") {
			reverse++
		}
		if strings.Contains(q, `"articles__published"`) {
			reads++
		}
	}
	if reverse != 1 {
		t.Errorf("%d grouped queries for a page of %d authors, want 1:\n%s", reverse, len(page.Items), strings.Join(rs.queries, "\n"))
	}
	// The grouped query, and one read of the expanded records for the page.
	if reads != 2 {
		t.Errorf("%d queries on articles, want 2:\n%s", reads, strings.Join(rs.queries, "\n"))
	}
	for _, item := range page.Items {
		total, items, _ := reverseOf(t, item, "articles")
		name := item["name"].(string)
		if total != 3 || !slices.Equal(items, []string{name + " C", name + " B"}) {
			t.Errorf("%s's articles = %d %v", name, total, items)
		}
	}

	// fields=articles.title narrows the expanded records.
	page, err = rs.s.List(rs.ctx, admin, "authors", store.ListOptions{Fields: []string{"articles.title"}, Expand: []string{"articles"}})
	if err != nil {
		t.Fatal(err)
	}
	first := page.Items[0]["articles"].(map[string]any)["items"].([]any)[0].(store.Record)
	if _, ok := first["rank"]; ok || first["title"] == nil {
		t.Errorf("narrowed article = %v", first)
	}
	if _, err := rs.s.List(rs.ctx, admin, "authors", store.ListOptions{Fields: []string{"articles.title"}}); err == nil {
		t.Error("articles.title without expanding articles was accepted")
	}
}

func TestReverseFieldsRefuseInput(t *testing.T) {
	rs := setupReverse(t)
	_, err := rs.s.Create(rs.ctx, admin, "authors", map[string]any{"name": "Ada", "articles": []any{}})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("writing a reverse field: %v", err)
	}
	got := invalid.Errors.Messages("articles")
	if len(got) != 1 || !strings.Contains(got[0], "Set the author on each article") {
		t.Errorf("message = %v", got)
	}
	ada := rs.create(t, "authors", map[string]any{"name": "Ada"}, false)
	if _, err := rs.s.Update(rs.ctx, admin, "authors", ada, map[string]any{"articles": nil}); !errors.As(err, &invalid) {
		t.Errorf("updating a reverse field: %v", err)
	}
	// Nothing is stored: no column.
	if has, err := dbschema.HasColumn(rs.ctx, "authors", "articles"); err != nil || has {
		t.Error("authors has an articles column")
	}
}

func TestReverseRegistryChecks(t *testing.T) {
	base := func(rev *schema.Field, via ...*schema.Field) []*schema.Collection {
		fields := []*schema.Field{schema.Text("title"), schema.Relation("author", "authors"), schema.Select("kind", []string{"a"})}
		fields = append(fields, via...)
		return []*schema.Collection{
			{Name: "authors", Fields: []*schema.Field{schema.Text("name"), rev}},
			{Name: "articles", Fields: fields},
		}
	}
	for _, tc := range []struct {
		name string
		cs   []*schema.Collection
		want string
	}{
		{"unknown collection", base(schema.Reverse("posts", "posts", "author")), `collection "posts" does not exist`},
		{"unknown field", base(schema.Reverse("articles", "articles", "writer")), `has no field "writer"`},
		{"not a reference", base(schema.Reverse("articles", "articles", "kind")), "follows a relation, many-to-many or link field"},
		{"points elsewhere", base(schema.Reverse("articles", "articles", "editor"), schema.Relation("editor", "articles")), `points at "articles", not at "authors"`},
		{"item path", base(schema.Reverse("articles", "articles", "sections.author")), "filters do not reach inside items"},
		{"valid", base(schema.Reverse("articles", "articles", "author")), ""},
		{"bad sort", base(schema.Reverse("articles", "articles", "author", schema.ReverseSort("-nope"))), "is not a field"},
		{"limit", base(schema.Reverse("articles", "articles", "author", schema.ReverseLimit(51))), "ReverseLimit must be 1 to 50"},
		{"required", base(schema.Reverse("articles", "articles", "author", schema.Required)), "is read-only and stores nothing"},
		{"twice", base(schema.Reverse("name", "articles", "author")), `field "name" is defined twice`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := schema.NewRegistry(tc.cs...)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}

}

func TestReverseFollowsALocalizedFieldInTheReadsLocale(t *testing.T) {
	cs := []*schema.Collection{
		{Name: "tags", Singular: "Tag", Fields: []*schema.Field{schema.Text("name"), schema.Reverse("articles", "articles", "tags", schema.ReverseSort("title"))}},
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{
			schema.Text("title", schema.Localized), schema.Relations("tags", "tags", schema.Localized),
		}},
	}
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr", Fallback: "en"}}}, cs...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	s := store.New(reg)
	create := func(collection string, input map[string]any) string {
		r, err := s.Create(ctx, admin, collection, input)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	design := create("tags", map[string]any{"name": "design"})
	dessin := create("tags", map[string]any{"name": "dessin"})
	// Tagged in both languages; tagged in English only, which French
	// falls back to; and tagged in French only.
	both := create("articles", map[string]any{"title": "Both", "tags": []any{design}})
	if _, err := s.UpdateIn(ctx, admin, "articles", both, "fr", map[string]any{"tags": []any{dessin}}); err != nil {
		t.Fatal(err)
	}
	english := create("articles", map[string]any{"title": "English", "tags": []any{design}})
	french := create("articles", map[string]any{"title": "French"})
	if _, err := s.UpdateIn(ctx, admin, "articles", french, "fr", map[string]any{"tags": []any{dessin}}); err != nil {
		t.Fatal(err)
	}

	read := func(id, locale string) (int, []string, string) {
		t.Helper()
		r, err := s.Get(ctx, admin, "tags", id, store.ReadOptions{Locale: locale})
		if err != nil {
			t.Fatal(err)
		}
		return reverseOf(t, r, "articles")
	}
	if total, items, more := read(design, ""); total != 2 || !slices.Equal(items, []string{both, english}) || strings.Contains(more, "locale") {
		t.Errorf("design in English = %d %v %s", total, items, more)
	}
	if total, items, _ := read(dessin, ""); total != 0 || len(items) != 0 {
		t.Errorf("dessin in English = %d %v", total, items)
	}
	// In French: the French lists, and the English list of an article
	// without a French one.
	if total, items, _ := read(design, "fr"); total != 1 || !slices.Equal(items, []string{english}) {
		t.Errorf("design in French = %d %v", total, items)
	}
	total, items, more := read(dessin, "fr")
	if total != 2 || !slices.Equal(items, []string{both, french}) || !strings.HasSuffix(more, "&locale=fr") {
		t.Errorf("dessin in French = %d %v %s", total, items, more)
	}
	// The list more names agrees.
	page, err := s.List(ctx, admin, "articles", store.ListOptions{Locale: "fr", Filters: []store.Filter{{Path: "tags", Values: []string{dessin}}}})
	if err != nil || page.Total != 2 {
		t.Errorf("the French list = %d, %v", page.Total, err)
	}
}
