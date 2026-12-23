package store_test

import (
	"slices"
	"testing"

	"github.com/panniercms/pannier/internal/store"
)

func referrers(u store.UsedBy) []string {
	var out []string
	for _, r := range u.Records {
		out = append(out, r.Collection+":"+r.ID)
	}
	slices.Sort(out)
	return out
}

func TestUsedByFindsRelationsAndReferencesInsideItems(t *testing.T) {
	ctx, s, _ := setupLists(t, false)
	ada := createAs(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	grace := createAs(t, ctx, s, "authors", map[string]any{"name": "Grace"})["id"].(string)
	article := createAs(t, ctx, s, "articles", map[string]any{"title": "Engines", "author": ada})["id"].(string)
	createAs(t, ctx, s, "articles", map[string]any{"title": "Compilers", "author": grace})
	// Held twice inside one page's blocks, and once in another's.
	home := createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "featured", "author": ada},
		map[string]any{"_type": "featured", "author": ada, "articles": []any{article}},
	}})["id"].(string)
	about := createAs(t, ctx, s, "pages", map[string]any{"title": "About", "sections": []any{
		map[string]any{"_type": "featured", "author": grace, "articles": []any{article}},
	}})["id"].(string)

	used, err := s.UsedBy(ctx, admin, "authors", ada, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"articles:" + article, "pages:" + home}
	slices.Sort(want)
	if got := referrers(used); used.Total != 2 || !slices.Equal(got, want) {
		t.Fatalf("authors used by %v (total %d), want %v", got, used.Total, want)
	}
	for _, r := range used.Records {
		if r.Collection == "articles" && r.Title != "Engines" || r.Collection == "pages" && r.Title != "Home" {
			t.Errorf("title of %s = %v", r.Collection, r.Title)
		}
	}

	// A many-to-many field inside items.
	used, err = s.UsedBy(ctx, admin, "articles", article, 10)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"pages:" + about, "pages:" + home}
	slices.Sort(want)
	if got := referrers(used); used.Total != 2 || !slices.Equal(got, want) {
		t.Fatalf("article used by %v (total %d), want %v", got, used.Total, want)
	}

	// The limit caps the records, not the total.
	used, err = s.UsedBy(ctx, admin, "authors", ada, 1)
	if err != nil || used.Total != 2 || len(used.Records) != 1 {
		t.Fatalf("limited: %+v %v", used, err)
	}

	// Nothing points at a page.
	used, err = s.UsedBy(ctx, admin, "pages", home, 10)
	if err != nil || used.Total != 0 || used.Records == nil || len(used.Records) != 0 {
		t.Fatalf("pages: %+v %v", used, err)
	}
}

func TestUsedByFindsLinkTablesAndRespectsDrafts(t *testing.T) {
	ctx, s := setupDrafts(t)
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	// The same article holds Ada twice, as author and coauthor: one record.
	both := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Engines", "author": ada, "coauthors": []any{ada}})["id"].(string)
	linked := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Notes", "coauthors": []any{ada}})["id"].(string)
	mustPublish(t, ctx, s, "authors", ada)
	mustPublish(t, ctx, s, "articles", linked)

	used, err := s.UsedBy(ctx, editor, "authors", ada, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"articles:" + both, "articles:" + linked}
	slices.Sort(want)
	if got := referrers(used); used.Total != 2 || !slices.Equal(got, want) {
		t.Fatalf("editor: %v (total %d), want %v", got, used.Total, want)
	}

	// Someone who may not read drafts sees the published copies only.
	used, err = s.UsedBy(ctx, writer, "authors", ada, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := referrers(used); used.Total != 1 || !slices.Equal(got, []string{"articles:" + linked}) {
		t.Fatalf("writer: %v (total %d)", got, used.Total)
	}
}
