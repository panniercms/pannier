package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover page trees (ADR 0040, section 2).

func treeCollections(drafts bool) []*schema.Collection {
	return []*schema.Collection{
		{Name: "pages", Singular: "Page", Drafts: drafts, Tree: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Localized),
		}},
	}
}

// setupTree returns a store of a tree collection, with locales en, fr and
// de (which falls back to en), and the paths table.
func setupTree(t *testing.T, cs []*schema.Collection, options ...store.Option) (context.Context, *store.Store) {
	t.Helper()
	if cs == nil {
		cs = treeCollections(true)
	}
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{
		{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}, {Code: "de", Label: "Deutsch"},
	}}, cs...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration,
		store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	return ctx, store.New(reg, options...)
}

// page creates a page under parent ("" for the top) and returns its ID.
func page(t *testing.T, ctx context.Context, s *store.Store, title, parent string, publish bool) string {
	t.Helper()
	in := map[string]any{"title": title}
	if parent != "" {
		in["parent"] = parent
	}
	if publish {
		in["_publish"] = true
	}
	r, err := s.Create(ctx, admin, "pages", in)
	if err != nil {
		t.Fatalf("creating %s: %v", title, err)
	}
	return r["id"].(string)
}

// pathOf reads a page's _path.
func pathOf(t *testing.T, ctx context.Context, s *store.Store, id string, opts store.ReadOptions) any {
	t.Helper()
	r, err := s.Get(ctx, admin, "pages", id, opts)
	if errors.Is(err, store.ErrNotFound) {
		return "not found"
	}
	if err != nil {
		t.Fatal(err)
	}
	return r[schema.PathKey]
}

func TestTreeSchema(t *testing.T) {
	c := treeCollections(false)[0]
	if _, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr"}}}, c); err != nil {
		t.Fatal(err)
	}
	parent := c.Field(schema.ParentField)
	if parent == nil || parent.Kind != schema.KindRelation || parent.Target != "pages" || !parent.Sidebar || !parent.Builtin() || parent.Label != "Parent" {
		t.Fatalf("parent = %+v", parent)
	}
	if c.Depth() != schema.DefaultTreeDepth {
		t.Fatalf("depth = %d", c.Depth())
	}
	refused := map[string]*schema.Collection{
		"remove Unique":               {Name: "pages", Tree: true, Fields: []*schema.Field{schema.Text("title"), schema.Slug("slug", "title", schema.Unique)}},
		"declare exactly one":         {Name: "pages", Tree: true, Fields: []*schema.Field{schema.Text("title")}},
		"give 1 to 10":                {Name: "pages", Tree: true, TreeDepth: 11, Fields: []*schema.Field{schema.Text("title"), schema.Slug("slug", "title")}},
		"cannot be localized":         {Name: "pages", Tree: true, Fields: []*schema.Field{schema.Text("title"), schema.Slug("slug", "title"), schema.Relation("parent", "pages", schema.Localized)}},
		"relation to the parent page": {Name: "pages", Tree: true, Fields: []*schema.Field{schema.Text("title"), schema.Slug("slug", "title"), schema.Text("parent")}},
		"TreeDepth needs Tree":        {Name: "pages", TreeDepth: 3, Fields: []*schema.Field{schema.Text("title")}},
	}
	for want, c := range refused {
		_, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr"}}}, c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestTreePathsPerLocaleWithFallback(t *testing.T) {
	ctx, s := setupTree(t, nil)
	about := page(t, ctx, s, "About", "", true)
	team := page(t, ctx, s, "Team", about, true)
	// French slugs of their own; German falls back to English.
	for id, slug := range map[string]string{about: "qui-sommes-nous", team: "equipe"} {
		if _, err := s.UpdateIn(ctx, admin, "pages", id, "fr", map[string]any{"title": "À propos", "slug": slug, "_publish": true}); err != nil {
			t.Fatal(err)
		}
	}
	for locale, want := range map[string]string{"": "/about/team", "en": "/about/team", "fr": "/qui-sommes-nous/equipe", "de": "/about/team"} {
		if got := pathOf(t, ctx, s, team, store.ReadOptions{Locale: locale}); got != want {
			t.Errorf("%q: _path = %v, want %s", locale, got, want)
		}
	}
	all := pathOf(t, ctx, s, team, store.ReadOptions{Locale: schema.AllLocales})
	if want := map[string]any{"en": "/about/team", "fr": "/qui-sommes-nous/equipe", "de": "/about/team"}; !reflect.DeepEqual(all, want) {
		t.Errorf("locale=*: %v", all)
	}
	// Lookups and filters use the table.
	r, err := s.AtPath(ctx, admin, "pages", "/qui-sommes-nous/equipe/", store.ReadOptions{Locale: "fr"})
	if err != nil || r["id"] != team {
		t.Fatalf("AtPath = %v %v", r, err)
	}
	if _, err := s.AtPath(ctx, admin, "pages", "/qui-sommes-nous/equipe"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a French path in English: %v", err)
	}
	page1, err := s.List(ctx, admin, "pages", store.ListOptions{Filters: []store.Filter{{Path: "_path", Op: "starts", Values: []string{"/about/"}}}})
	if err != nil || page1.Total != 1 || page1.Items[0]["id"] != team {
		t.Fatalf("starts = %+v %v", page1, err)
	}
	page2, err := s.List(ctx, admin, "pages", store.ListOptions{Filters: []store.Filter{{Path: "_path", Values: []string{"/about"}}}, Fields: []string{"title", "_path"}})
	if err != nil || page2.Total != 1 || page2.Items[0]["_path"] != "/about" {
		t.Fatalf("eq = %+v %v", page2, err)
	}
}

func TestTreeSlugsUniqueAmongSiblings(t *testing.T) {
	ctx, s := setupTree(t, nil)
	about := page(t, ctx, s, "About", "", false)
	careers := page(t, ctx, s, "Careers", "", false)
	page(t, ctx, s, "Team", about, false)
	// The same slug under another parent is fine.
	page(t, ctx, s, "Team", careers, false)
	// Under the same parent it is not.
	_, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Team", "parent": about})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || !strings.Contains(first(invalid, "slug"), "/about/team is already taken by Team") {
		t.Fatalf("err = %v", err)
	}
	// Nor at the top, against another top-level page.
	if _, err := s.Create(ctx, admin, "pages", map[string]any{"title": "About"}); !errors.As(err, &invalid) {
		t.Fatalf("a second /about: %v", err)
	}
}

func TestTreeCycleAndDepthRefused(t *testing.T) {
	ctx, s := setupTree(t, nil)
	ids := []string{page(t, ctx, s, "One", "", false)}
	for _, title := range []string{"Two", "Three", "Four", "Five"} {
		ids = append(ids, page(t, ctx, s, title, ids[len(ids)-1], false))
	}
	var invalid *store.InvalidError
	_, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Six", "parent": ids[4]})
	if !errors.As(err, &invalid) || first(invalid, "parent") != "Pages go at most 5 levels deep." {
		t.Fatalf("a sixth level: %v", err)
	}
	_, err = s.Update(ctx, admin, "pages", ids[0], map[string]any{"parent": ids[2]})
	if !errors.As(err, &invalid) || first(invalid, "parent") != "One cannot be inside Three, because Three is inside One." {
		t.Fatalf("a cycle: %v", err)
	}
	_, err = s.Update(ctx, admin, "pages", ids[0], map[string]any{"parent": ids[0]})
	if !errors.As(err, &invalid) || first(invalid, "parent") != "A page cannot be inside itself." {
		t.Fatalf("itself: %v", err)
	}
	// Moving a subtree of three levels under the second level would make
	// six.
	other := page(t, ctx, s, "Other", "", false)
	child := page(t, ctx, s, "Child", other, false)
	page(t, ctx, s, "Grandchild", child, false)
	if _, err := s.Update(ctx, admin, "pages", other, map[string]any{"parent": ids[2]}); !errors.As(err, &invalid) {
		t.Fatalf("a deep subtree: %v", err)
	}
	if _, err := s.Update(ctx, admin, "pages", other, map[string]any{"parent": ids[1]}); err != nil {
		t.Fatalf("five levels: %v", err)
	}
}

// A move rewrites a subtree of 200 pages in one transaction, with one
// version: the moved page's.
func TestTreeMoveRewritesSubtree(t *testing.T) {
	// Shared fields: one path per page, under the locale "".
	ctx, s := setupTree(t, []*schema.Collection{{Name: "pages", Singular: "Page", Tree: true, Fields: []*schema.Field{
		schema.Text("title", schema.Required), schema.Slug("slug", "title"),
	}}})
	docs := page(t, ctx, s, "Docs", "", false)
	guides := page(t, ctx, s, "Guides", "", false)
	var below []string
	for i := range 20 {
		section := page(t, ctx, s, fmt.Sprintf("Section %d", i), docs, false)
		below = append(below, section)
		for j := range 9 {
			below = append(below, page(t, ctx, s, fmt.Sprintf("Page %d %d", i, j), section, false))
		}
	}
	if len(below) != 200 {
		t.Fatal(len(below))
	}
	versions := func() int {
		n, err := db.Table(version.Table).WhereEq("subject", "pages").Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := versions()
	var moves []store.PathMove
	s2 := store.New(s.Registry(), store.WithHooks("pages", store.Hooks{BeforeCommit: func(_ context.Context, e store.Event) error {
		moves = e.Moves
		return nil
	}}))
	start := time.Now()
	if _, err := s2.Update(ctx, admin, "pages", docs, map[string]any{"parent": guides}); err != nil {
		t.Fatal(err)
	}
	t.Logf("moving 201 pages took %s", time.Since(start))
	if got := versions(); got != before+1 {
		t.Fatalf("versions: %d, want %d", got, before+1)
	}
	if len(moves) != 201 {
		t.Fatalf("%d moves", len(moves))
	}
	if got := pathOf(t, ctx, s, below[199], store.ReadOptions{}); got != "/guides/docs/section-19/page-19-8" {
		t.Fatalf("_path = %v", got)
	}
	for _, m := range moves {
		if !strings.HasPrefix(m.Before[""], "/docs") || m.After[""] != "/guides"+m.Before[""] {
			t.Fatalf("move %+v", m)
		}
	}
	assertRebuildSame(t, ctx, s)
}

// A clash refuses the whole move: the page and its descendants stay where
// they were, and no version is written.
func TestTreeClashRefusesMove(t *testing.T) {
	ctx, s := setupTree(t, nil)
	a := page(t, ctx, s, "A", "", false)
	taken, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Taken", "slug": "other", "parent": a})
	if err != nil {
		t.Fatal(err)
	}
	other := page(t, ctx, s, "Other", "", false)
	deep := page(t, ctx, s, "Deep", other, false)
	var invalid *store.InvalidError
	_, err = s.Update(ctx, admin, "pages", other, map[string]any{"parent": a})
	if !errors.As(err, &invalid) || first(invalid, "slug") != "The address /a/other is already taken by Taken in Deutsch. Change the slug, or choose another parent." {
		t.Fatalf("err = %v %v", err, invalid)
	}
	if got := pathOf(t, ctx, s, deep, store.ReadOptions{Draft: true}); got != "/other/deep" {
		t.Fatalf("Deep moved anyway: %v", got)
	}
	if r, _ := s.Get(ctx, admin, "pages", other, store.ReadOptions{Draft: true}); r["parent"] != nil || r["_version"] != int64(1) {
		t.Fatalf("Other = %v", r)
	}
	// In French the slug is its own, so there is no clash there; the move is
	// still refused as a whole, in every locale.
	if _, err := s.UpdateIn(ctx, admin, "pages", taken["id"].(string), "fr", map[string]any{"slug": "allo"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, admin, "pages", other, map[string]any{"parent": a})
	if !errors.As(err, &invalid) || !strings.Contains(first(invalid, "slug"), "taken by Taken in") {
		t.Fatalf("err = %v %v", err, invalid.Errors)
	}
	assertRebuildSame(t, ctx, s)
}

func TestTreeDrafts(t *testing.T) {
	ctx, s := setupTree(t, nil)
	about := page(t, ctx, s, "About", "", false)
	team := page(t, ctx, s, "Team", about, true)
	// Team is published, About is not: Team has no published path.
	if got := pathOf(t, ctx, s, team, store.ReadOptions{}); got != nil {
		t.Fatalf("published _path = %v", got)
	}
	if got := pathOf(t, ctx, s, team, store.ReadOptions{Draft: true}); got != "/about/team" {
		t.Fatalf("working _path = %v", got)
	}
	var moves []store.PathMove
	s2 := store.New(s.Registry(), store.WithHooks("pages", store.Hooks{BeforeCommit: func(_ context.Context, e store.Event) error {
		moves = append(moves, e.Moves...)
		return nil
	}}))
	if _, err := s2.Publish(ctx, admin, "pages", about, store.PublishOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, ctx, s, team, store.ReadOptions{}); got != "/about/team" {
		t.Fatalf("after publishing About: %v", got)
	}
	if len(moves) != 2 || len(moves[1].Before) != 0 || moves[1].After["en"] != "/about/team" {
		t.Fatalf("moves = %+v", moves)
	}
	place, err := s.Place(ctx, admin, "pages", about, "")
	if err != nil || place.PublishedBelow != 1 || !slices.Equal(place.Descendants, []string{team}) {
		t.Fatalf("place = %+v %v", place, err)
	}
	// A move of the working copy does not move the published one.
	if _, err := s.Update(ctx, admin, "pages", about, map[string]any{"slug": "about-us"}); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, ctx, s, team, store.ReadOptions{}); got != "/about/team" {
		t.Fatalf("published after a save: %v", got)
	}
	moves = nil
	if _, err := s2.Publish(ctx, admin, "pages", about, store.PublishOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, ctx, s, team, store.ReadOptions{}); got != "/about-us/team" || len(moves) != 2 {
		t.Fatalf("after publishing the rename: %v %+v", got, moves)
	}
	// Unpublishing About takes Team off the site too.
	moves = nil
	if _, err := s2.Unpublish(ctx, admin, "pages", about); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, ctx, s, team, store.ReadOptions{}); got != nil {
		t.Fatalf("after unpublishing About: %v", got)
	}
	if len(moves) != 2 || len(moves[1].After) != 0 {
		t.Fatalf("moves = %+v", moves)
	}
	place, err = s.Place(ctx, admin, "pages", team, "")
	if err != nil || len(place.Ancestors) != 1 || place.Ancestors[0].Published || place.Ancestors[0].Title != "About" {
		t.Fatalf("place = %+v %v", place, err)
	}
	// Deleting a page with children is refused by the relation check.
	var conflict *store.ConflictError
	if err := s.Delete(ctx, admin, "pages", about); !errors.As(err, &conflict) {
		t.Fatalf("delete = %v", err)
	}
	assertRebuildSame(t, ctx, s)
}

func TestTreeChildren(t *testing.T) {
	ctx, s := setupTree(t, nil)
	about := page(t, ctx, s, "About", "", false)
	page(t, ctx, s, "Team", about, false)
	page(t, ctx, s, "History", about, true)
	page(t, ctx, s, "Contact", "", false)
	top, total, err := s.TreeChildren(ctx, admin, "pages", "", "", 50, 0)
	if err != nil || total != 2 || top[0].Title != "About" || top[0].Children != 2 || top[1].Children != 0 || top[0].Path != "/about" {
		t.Fatalf("top = %+v %d %v", top, total, err)
	}
	under, _, err := s.TreeChildren(ctx, admin, "pages", about, "", 50, 0)
	if err != nil || len(under) != 2 || under[0].Title != "History" || under[0].Path != "/about/history" {
		t.Fatalf("under = %+v %v", under, err)
	}
}

// assertRebuildSame checks that rebuilding the paths table from the
// records gives what the writes kept up to date.
func assertRebuildSame(t *testing.T, ctx context.Context, s *store.Store) {
	t.Helper()
	read := func() []string {
		var rows []struct {
			RecordID  string  `db:"record_id"`
			Published bool    `db:"published"`
			Locale    string  `db:"locale"`
			ParentID  *string `db:"parent_id"`
			Depth     int64   `db:"depth"`
			Ancestors string  `db:"ancestors"`
			Path      string  `db:"path"`
		}
		if err := db.Table(store.PathsTable).OrderBy("published").OrderBy("locale").OrderBy("path").GetInto(ctx, &rows); err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(rows))
		for i, r := range rows {
			parent := ""
			if r.ParentID != nil {
				parent = strings.ToLower(*r.ParentID)
			}
			out[i] = fmt.Sprintf("%s %v %s %s %d %s %s", strings.ToLower(r.RecordID), r.Published, r.Locale, parent, r.Depth, r.Ancestors, r.Path)
		}
		return out
	}
	incremental := read()
	if _, err := store.RebuildPaths(ctx, s.Registry()); err != nil {
		t.Fatal(err)
	}
	if rebuilt := read(); !slices.Equal(incremental, rebuilt) {
		t.Fatalf("rebuilt paths differ:\nincremental %v\nrebuilt     %v", incremental, rebuilt)
	}
}

// first returns the first message of an InvalidError on field.
func first(e *store.InvalidError, field string) string {
	if m := e.Errors.Messages(field); len(m) > 0 {
		return m[0]
	}
	return ""
}
