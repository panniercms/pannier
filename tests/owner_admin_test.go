package tests

import (
	"slices"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Own records in the admin (ADR 0043, the follow-ups to phase 2): a
// related record the user cannot open has no way to open it, reverse cards
// and "Used by" list only records the user reaches, and the page tree
// shows a placeholder for a parent the user cannot open.

// ownSite has authors (with a reverse field of the articles that name
// them), articles that relate to authors and link to pages, and a tree of
// pages. The Contributor role reads and changes only its own authors,
// articles and pages.
func ownSite(t *testing.T) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	client, g := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{
			{Name: "authors", Singular: "Author", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
				schema.Reverse("articles", "articles", "author"),
			}},
			{Name: "articles", Singular: "Article", Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Relation("author", "authors"),
				schema.Relations("reviewers", "authors"),
				schema.Link("cta", schema.Targets("pages")),
			}},
			{Name: "pages", Singular: "Page", Tree: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Slug("slug", "title"),
			}},
		}
	}, laravel.Options{}, nil)
	own := []access.Action{access.Own(access.Read), access.Create, access.Own(access.Update)}
	makeRole(t, client, "contributor", "Contributor", map[string][]access.Action{
		"authors": own, "articles": own, "pages": own,
	})
	return client, g
}

func TestUnreachableRelationsInTheAdmin(t *testing.T) {
	client, g := ownSite(t)
	ctx := client.Context()
	mary := makeUser(t, client, "mary@example.com", "Mary", "contributor")
	grace := makeUser(t, client, "grace@example.com", "Grace", "editor")
	s := engine.Store(g)
	create := func(p access.Principal, collection string, in map[string]any) string {
		t.Helper()
		r, err := s.Create(ctx, p, collection, in)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	maryAuthor := create(mary.Principal(), "authors", map[string]any{"name": "Mary Shelley"})
	graceAuthor := create(grace.Principal(), "authors", map[string]any{"name": "Grace Hopper"})
	gracePage := create(grace.Principal(), "pages", map[string]any{"title": "About"})
	article := create(mary.Principal(), "articles", map[string]any{
		"title": "Mine", "author": graceAuthor, "reviewers": []any{maryAuthor, graceAuthor},
		"cta": map[string]any{"type": "record", "collection": "pages", "id": gracePage},
	})
	create(mary.Principal(), "articles", map[string]any{"title": "Mine too", "author": maryAuthor})
	create(grace.Principal(), "articles", map[string]any{"title": "Grace's", "author": maryAuthor})

	testkit.SignIn(client, "mary@example.com", testkit.Password)
	// The article names Grace's author and page: their IDs stay, titled "A
	// record you cannot open", and are listed as unreachable, so the editor
	// offers no Open button for them. Mary's own author is not.
	client.Get("/admin/collections/articles/" + article).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.author", graceAuthor).
			Equals("document.titles.author."+graceAuthor, "A record you cannot open").
			Equals("document.titles.reviewers."+maryAuthor, "Mary Shelley").
			Equals("document.titles.reviewers."+graceAuthor, "A record you cannot open").
			Equals("document.titles.cta.pages:"+gracePage, "A record you cannot open").
			Equals("document.unreachable", []any{graceAuthor, "pages:" + gracePage}).Etc()
	})
	client.Get("/admin/collections/authors/" + graceAuthor).AssertNotFound()

	// Mary's author: the reverse card and "Used by" list her own articles
	// only, never Grace's, which she could not open.
	var usedBy []string
	client.Get("/admin/collections/authors/" + maryAuthor).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.reverse.articles.total", float64(1)).
			Equals("document.reverse.articles.items.0.title", "Mine too").
			Equals("document.usedBy.total", float64(2)).
			Where("document.usedBy.records", func(records []any) bool {
				for _, r := range records {
					usedBy = append(usedBy, r.(map[string]any)["title"].(string))
				}
				return true
			}).
			Equals("document.unreachable", []any{}).Etc()
	})
	slices.Sort(usedBy)
	if !slices.Equal(usedBy, []string{"Mine", "Mine too"}) {
		t.Fatalf("Used by = %v, want Mary's two articles", usedBy)
	}
}

// A page whose parent the user cannot open keeps its place under a
// placeholder: no title, path or status, children counted as the user
// sees them.
func TestTreePlaceholdersForUnreachableParents(t *testing.T) {
	client, g := ownSite(t)
	ctx := client.Context()
	mary := makeUser(t, client, "mary@example.com", "Mary", "contributor")
	grace := makeUser(t, client, "grace@example.com", "Grace", "editor")
	s := engine.Store(g)
	create := func(p access.Principal, in map[string]any) string {
		t.Helper()
		r, err := s.Create(ctx, p, "pages", in)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	about := create(grace.Principal(), map[string]any{"title": "About"})
	people := create(grace.Principal(), map[string]any{"title": "People", "parent": about})
	team := create(mary.Principal(), map[string]any{"title": "Team", "parent": people})
	create(grace.Principal(), map[string]any{"title": "History", "parent": about})
	create(grace.Principal(), map[string]any{"title": "Contact"})
	mine := create(mary.Principal(), map[string]any{"title": "Mine"})
	create(mary.Principal(), map[string]any{"title": "Mine inside", "parent": mine})
	create(grace.Principal(), map[string]any{"title": "Grace inside Mary's", "parent": mine})

	level := func(p access.Principal, parent string) ([]store.TreeNode, int) {
		t.Helper()
		nodes, total, err := s.TreeChildren(ctx, p, "pages", parent, "", 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		return nodes, total
	}
	nodes, total := level(mary.Principal(), "")
	if total != 2 || len(nodes) != 2 ||
		nodes[0].ID != about || !nodes[0].Unreachable || nodes[0].Title != nil || nodes[0].Path != nil || nodes[0].Children != 1 ||
		nodes[1].ID != mine || nodes[1].Unreachable || nodes[1].Children != 1 {
		t.Fatalf("Mary's top level = %+v (%d), want About as a placeholder with one inside, then Mine", nodes, total)
	}
	nodes, _ = level(mary.Principal(), about)
	if len(nodes) != 1 || nodes[0].ID != people || !nodes[0].Unreachable || nodes[0].Children != 1 {
		t.Fatalf("under About = %+v, want People as a placeholder", nodes)
	}
	nodes, _ = level(mary.Principal(), people)
	if len(nodes) != 1 || nodes[0].ID != team || nodes[0].Unreachable || nodes[0].Title != "Team" {
		t.Fatalf("under People = %+v, want Team", nodes)
	}
	// Pages: placeholders first, then hers, one at a time.
	first, total, _ := s.TreeChildren(ctx, mary.Principal(), "pages", "", "", 1, 0)
	second, _, _ := s.TreeChildren(ctx, mary.Principal(), "pages", "", "", 1, 1)
	if total != 2 || len(first) != 1 || first[0].ID != about || len(second) != 1 || second[0].ID != mine {
		t.Fatalf("paged = %+v then %+v (%d)", first, second, total)
	}
	// An editor sees every page, and no placeholders.
	nodes, total = level(grace.Principal(), "")
	if total != 3 || slices.ContainsFunc(nodes, func(n store.TreeNode) bool { return n.Unreachable }) {
		t.Fatalf("Grace's top level = %+v (%d)", nodes, total)
	}

	testkit.SignIn(client, "mary@example.com", testkit.Password)
	client.GetJSON("/admin/collections/pages/tree").AssertOK().
		AssertJSONPath("total", float64(2)).
		AssertJSONPath("nodes.0.unreachable", true).
		AssertJSONPath("nodes.0.title", nil).
		AssertJSONPath("nodes.1.title", "Mine")
	client.Get("/admin/collections/pages/" + about).AssertNotFound()
}

// A role that reads drafts of its own records only opens someone else's
// published record of a localized collection as its published copy, in
// every locale, not as a page that is not found.
func TestPreviewOwnOpensOthersLocalizedRecord(t *testing.T) {
	client, g := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
		cfg.Collections = []*schema.Collection{
			{Name: "authors", Singular: "Author", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
			{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Localized),
				schema.Slug("slug", "title"),
				schema.Relation("author", "authors"),
			}},
		}
	}, laravel.Options{}, nil)
	ctx := client.Context()
	makeRole(t, client, "writer", "Writer", map[string][]access.Action{
		"authors":  {access.Own(access.Read), access.Create, access.Own(access.Update)},
		"articles": {access.Read, access.Create, access.Own(access.Update), access.Own(access.Preview)},
	})
	makeUser(t, client, "wendy@example.com", "Wendy", "writer")
	a, err := engine.Store(g).Create(ctx, system, "authors", map[string]any{"name": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Store(g).Create(ctx, system, "articles", map[string]any{"title": "Notes", "author": a["id"], "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "wendy@example.com", testkit.Password)
	client.Get("/admin/collections/articles/" + r["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Notes").
			Equals("document.titles.author."+a["id"].(string), "A record you cannot open").
			Equals("document.unreachable", []any{a["id"]}).Etc()
	})
}
