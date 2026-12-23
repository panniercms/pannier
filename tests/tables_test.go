package tests

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The collection page's table: its view in the query string (sort,
// filters, status, page size), the props it shows, and bulk actions.

func newTableClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections,
			&schema.Collection{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Text("summary", schema.Required),
				schema.Select("kind", []string{"news", "review", "guide"}),
				schema.Boolean("featured"),
				schema.Integer("rank"),
				schema.Date("day"),
				schema.Relation("author", "authors"),
				schema.Relations("reviewers", "authors"),
				schema.Media("cover"),
			}},
			&schema.Collection{Name: "notes", Columns: []string{"pinned", "body"}, Fields: []*schema.Field{
				schema.Text("title"), schema.LongText("body"), schema.Boolean("pinned"), schema.Integer("rank"),
			}},
		)
		// Locked posts may not be published, a post called Keep may not be
		// deleted, and Broken breaks the hook itself.
		cfg.Hooks = append(cfg.Hooks, pannier.Hook{
			Name: "rules", Collection: "posts", Ops: []version.Op{version.Published, version.Deleted},
			BeforeWrite: func(_ context.Context, e *store.Event) error {
				title := e.Previous["title"]
				if e.Values != nil {
					title = e.Values["title"]
				}
				switch {
				case e.Op == version.Published && title == "Locked":
					return store.Deny("Locked posts stay unpublished.")
				case e.Op == version.Deleted && title == "Keep":
					return store.Conflict("This post is kept for the archive.")
				case title == "Broken":
					return fmt.Errorf("the archive is down")
				}
				return nil
			},
		})
	})
}

// post creates a post through the API and returns its ID.
func post(t *testing.T, api *laraveltest.Client, values map[string]any) string {
	t.Helper()
	return api.PostJSON("/api/v1/posts", values).AssertCreated().JSON[map[string]any]()["id"].(string)
}

// total asserts how many records the table at url lists.
func total(t *testing.T, b *laraveltest.Client, url string, want int) {
	t.Helper()
	var got float64
	var problems []any
	b.Get(url).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.total", func(n float64) bool { got = n; return true }).
			Where("list.problems", func(p []any) bool { problems = p; return true }).Etc()
	})
	if int(got) != want || len(problems) > 0 {
		t.Errorf("%s: %v records, want %d; problems %v", url, got, want, problems)
	}
}

func TestTableColumns(t *testing.T) {
	client := newTableClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	// The default: up to three short fields in declaration order.
	ada.Get("/admin/collections/posts").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.columns", []any{"kind", "featured", "rank"}).Etc()
	})
	// The collection's own choice.
	ada.Get("/admin/collections/notes").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.columns", []any{"pinned", "body"}).Etc()
	})
	// Not in the API's description of the collection.
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	if body := api.Get("/api/v1/openapi.json").AssertOK().Body; strings.Contains(body, "columns") {
		t.Error("the OpenAPI document mentions columns")
	}
}

func TestTableFollowsTheQuery(t *testing.T) {
	client := newTableClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	for i := range 30 {
		kind := []string{"news", "review", "guide"}[i%3]
		post(t, api, map[string]any{"title": fmt.Sprintf("Post %02d", i), "kind": kind, "rank": i})
	}

	ada.Get("/admin/collections/posts?limit=25&sort=-rank&filter[kind]=news").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.total", float64(10)).
			Equals("list.page.limit", float64(25)).
			Equals("list.sort", "-rank").
			Equals("list.page.data.0.title", "Post 27").
			Equals("list.filters", []any{map[string]any{"path": "kind", "op": "eq", "values": []any{"news"}}}).
			Equals("list.status", []any{}).
			Where("list.savers", func(savers map[string]any) bool {
				for _, s := range savers {
					if s.(map[string]any)["name"] == "" {
						return false
					}
				}
				return len(savers) == 10
			}).
			Equals("list.can.publish.allowed", true).Etc()
	})
	// Only the sizes offered; others fall back to 50.
	ada.Get("/admin/collections/posts?limit=7").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.limit", float64(50)).Etc()
	})
	ada.Get("/admin/collections/posts?limit=100&offset=25").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.limit", float64(100)).Equals("list.page.offset", float64(25)).Etc()
	})
	// A filter the store refuses is left out and said so; the rest apply.
	ada.Get("/admin/collections/posts?filter[nope]=1&filter[kind]=guide&sort=body").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.total", float64(10)).
			Equals("list.sort", "").
			Where("list.problems", func(p []any) bool {
				return len(p) == 2 && strings.Contains(fmt.Sprint(p), "There is no field nope in posts.") &&
					strings.Contains(fmt.Sprint(p), "Records cannot be sorted by body.")
			}).Etc()
	})
	// The status filter.
	total(t, ada, "/admin/collections/posts?status=draft", 30)
	total(t, ada, "/admin/collections/posts?status=published", 0)
}

func TestTableFiltersEachKind(t *testing.T) {
	client := newTableClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	grace := api.PostJSON("/api/v1/authors", map[string]any{"name": "Grace"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	alan := api.PostJSON("/api/v1/authors", map[string]any{"name": "Alan"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	post(t, api, map[string]any{"title": "Alpha", "kind": "news", "featured": true, "rank": 1, "day": "2026-03-02", "author": grace, "reviewers": []string{alan}})
	post(t, api, map[string]any{"title": "Beta", "kind": "review", "featured": false, "rank": 4, "day": "2026-03-20", "author": alan, "reviewers": []string{grace, alan}})
	post(t, api, map[string]any{"title": "Gamma", "kind": "guide", "rank": 9, "day": "2026-04-01"})

	q := func(params ...string) string {
		v := url.Values{}
		for i := 0; i < len(params); i += 2 {
			v.Add(params[i], params[i+1])
		}
		return "/admin/collections/posts?" + v.Encode()
	}
	// Select: one of several options, or not.
	total(t, ada, q("filter[kind][in]", "news", "filter[kind][in]", "review"), 2)
	total(t, ada, q("filter[kind][nin]", "news"), 2)
	// Boolean.
	total(t, ada, q("filter[featured]", "true"), 1)
	total(t, ada, q("filter[featured]", "false"), 2)
	// Number range.
	total(t, ada, q("filter[rank][gte]", "2", "filter[rank][lte]", "9"), 2)
	total(t, ada, q("filter[rank][gt]", "4"), 1)
	// Date range.
	total(t, ada, q("filter[day][gte]", "2026-03-01", "filter[day][lte]", "2026-03-31"), 2)
	// Relation, with the related title for the filter's chip.
	ada.Get(q("filter[author]", grace)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.page.total", float64(1)).
			Equals("list.filterTitles.author."+grace, "Grace").Etc()
	})
	total(t, ada, q("filter[author][null]", "true"), 1)
	// Many-to-many: any, all and none of.
	total(t, ada, q("filter[reviewers][any]", grace), 1)
	total(t, ada, q("filter[reviewers][all]", grace, "filter[reviewers][all]", alan), 1)
	total(t, ada, q("filter[reviewers][none]", grace), 2)
	// Text, media and the time of the last edit.
	total(t, ada, q("filter[title][contains]", "a", "search", "et"), 1)
	total(t, ada, q("filter[cover][null]", "false"), 0)
	total(t, ada, q("filter[_updated_at][gte]", "2000-01-01T00:00:00Z"), 3)
}

// bulk runs a bulk action from the table and returns its answer.
func bulk(t *testing.T, b *laraveltest.Client, collection, query string, input map[string]any) *webtest.Response {
	t.Helper()
	return b.PostJSON("/admin/collections/"+collection+"/bulk"+query, input)
}

func TestBulkActions(t *testing.T) {
	client := newTableClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ids := map[string]string{}
	for _, title := range []string{"One", "Two", "Locked", "Keep"} {
		ids[title] = post(t, api, map[string]any{"title": title, "summary": "Ready", "kind": "news"})
	}
	// Without a summary, it cannot be published.
	ids["Empty"] = post(t, api, map[string]any{"title": "Empty", "kind": "guide"})
	all := []string{ids["One"], ids["Two"], ids["Locked"], ids["Empty"], ids["Keep"]}

	// Publishing goes on past a refusal and says why each was refused.
	res := bulk(t, ada, "posts", "", map[string]any{"action": "publish", "ids": all}).AssertOK()
	res.AssertJSONPath("done", float64(3)).
		AssertJSONPath("unchanged", float64(0)).
		AssertJSONPath("refused.0.id", ids["Locked"]).
		AssertJSONPath("refused.0.title", "Locked").
		AssertJSONPath("refused.0.reason", "Locked posts stay unpublished.").
		AssertJSONPath("refused.1.title", "Empty").
		AssertJSONPath("refused.1.reason", "The summary field is required.")
	total(t, ada, "/admin/collections/posts?status=published", 3)

	// The versions it wrote share one changeset.
	changeset := func(id string) string {
		t.Helper()
		v := api.GetJSON("/api/v1/posts/" + id + "/versions").AssertOK().JSON[map[string]any]()["data"].([]any)[0].(map[string]any)
		if v["op"] != "publish" {
			t.Fatalf("latest version of %s is a %v", id, v["op"])
		}
		return v["changeset_id"].(string)
	}
	if one, two, keep := changeset(ids["One"]), changeset(ids["Two"]), changeset(ids["Keep"]); one != two || two != keep {
		t.Errorf("changesets %s, %s and %s; want one", one, two, keep)
	}

	// Publishing what is published changes nothing.
	bulk(t, ada, "posts", "", map[string]any{"action": "publish", "ids": []string{ids["One"], ids["Two"]}}).
		AssertOK().AssertJSONPath("done", float64(0)).AssertJSONPath("unchanged", float64(2))

	// Someone who may not publish has every record refused, with the reason.
	vera := browser(t, client, "vera@example.com", "viewer")
	bulk(t, vera, "posts", "", map[string]any{"action": "unpublish", "ids": all}).AssertOK().
		AssertJSONPath("done", float64(0)).
		AssertJSONPath("unchanged", float64(2)).
		AssertJSONPath("refused.0.reason", "The Viewer role may not publish posts.").
		AssertJSONPath("refused.2.reason", "The Viewer role may not publish posts.")

	// Every record that matches the view: the published ones.
	bulk(t, ada, "posts", "?status=published&sort=title", map[string]any{"action": "unpublish", "all": true}).AssertOK().
		AssertJSONPath("done", float64(3)).AssertJSONPath("refused", []any{})
	total(t, ada, "/admin/collections/posts?status=published", 0)

	// Deleting: a role without delete is refused; the hook keeps one; a
	// record that is gone is reported.
	client.Command("pannier:role publisher --allow '*=read,preview,publish'").AssertSuccessful()
	pia := browser(t, client, "pia@example.com", "publisher")
	bulk(t, pia, "posts", "", map[string]any{"action": "delete", "ids": all}).AssertOK().
		AssertJSONPath("done", float64(0)).
		AssertJSONPath("refused.4.reason", "The publisher role may not delete posts.")
	gone := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	bulk(t, ada, "posts", "", map[string]any{"action": "delete", "ids": []string{ids["Keep"], ids["Empty"], gone, "not-an-id"}}).AssertOK().
		AssertJSONPath("done", float64(1)).
		AssertJSONPath("refused.0.id", gone).
		AssertJSONPath("refused.0.reason", "It no longer exists, or you may not see it.").
		AssertJSONPath("refused.1.id", "not-an-id").
		AssertJSONPath("refused.2.title", "Keep").
		AssertJSONPath("refused.2.reason", "This post is kept for the archive.")
	total(t, ada, "/admin/collections/posts", 4)

	// A hook that breaks is not an editor's refusal: they are told it was
	// not saved.
	broken := post(t, api, map[string]any{"title": "Broken", "summary": "Ready"})
	bulk(t, ada, "posts", "", map[string]any{"action": "publish", "ids": []string{broken}}).AssertOK().
		AssertJSONPath("refused.0.reason", "The change was not saved: something went wrong on the server.")

	// Every record that matches a filter (One, Two, Locked and Keep), and
	// nothing else.
	bulk(t, ada, "posts", "?filter[kind]=news", map[string]any{"action": "delete", "all": true}).AssertOK().
		AssertJSONPath("done", float64(3)).
		AssertJSONPath("refused.0.title", "Keep")
	total(t, ada, "/admin/collections/posts", 2)

	// What cannot be done at all is refused as a whole.
	bulk(t, ada, "notes", "", map[string]any{"action": "publish", "ids": all}).AssertUnprocessable().
		AssertJSONPath("message", "Notes have no drafts, so there is nothing to publish.")
	bulk(t, ada, "posts", "", map[string]any{"action": "archive", "ids": all}).AssertUnprocessable()
	bulk(t, ada, "posts", "", map[string]any{"action": "delete", "ids": []string{}}).AssertUnprocessable().
		AssertJSONPath("message", "Choose at least one record.")
}

func TestNeighboursFollowTheTablesFilters(t *testing.T) {
	client := newTableClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ids := map[int]string{}
	for i := range 60 {
		kind := "news"
		if i%2 == 1 {
			kind = "guide"
		}
		ids[i] = post(t, api, map[string]any{"title": fmt.Sprintf("Post %02d", i), "kind": kind, "rank": i})
	}
	view := "?filter[kind]=news&sort=rank&limit=25"
	page := func(i int, query string) string { return "/admin/collections/posts/" + ids[i] + query }

	// Odd ranks are guides, which the filter leaves out.
	ada.Get(page(10, view)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.neighbours.previous.id", ids[8]).
			Equals("list.neighbours.next.id", ids[12]).Etc()
	})
	// The last of the first page of 25: the next is on the second.
	ada.Get(page(48, view)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.neighbours.previous.id", ids[46]).
			Equals("list.neighbours.next.id", ids[50]).
			Equals("list.neighbours.next.offset", float64(25)).Etc()
	})
	// With a status that leaves it out, it has none.
	ada.Get(page(10, view+"&status=published")).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.neighbours.previous", nil).Equals("list.neighbours.next", nil).Etc()
	})

	// Deleting from the editor returns to the table with its view.
	ada.From(page(10, view)).Delete(page(10, view)).AssertRedirectContains("/admin/collections/posts?").
		AssertRedirectContains("filter%5Bkind%5D=news").AssertRedirectContains("limit=25")
}
