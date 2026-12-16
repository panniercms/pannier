package tests

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// The editor's layout options, previous and next, and Duplicate.

func newEditorClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections,
			&schema.Collection{Name: "products", Singular: "Product", Fields: []*schema.Field{
				schema.Text("name", schema.Required, schema.Max(20), schema.Section("Content")),
				schema.Text("code", schema.Unique, schema.Section("Content")),
				schema.Decimal("price", 2, schema.Section("Pricing")),
				schema.Decimal("compare_at", 2, schema.Section("Pricing"), schema.Collapsed),
				schema.Text("vendor", schema.Sidebar),
				schema.Integer("rank"),
			}},
			&schema.Collection{Name: "events", FirstTab: "Event", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
				schema.Date("starts", schema.Half),
				schema.Date("ends", schema.Half),
				schema.Text("venue", schema.Tab("Place"), schema.Section("Venue")),
				schema.Group("speakers", []*schema.Field{schema.Text("name", schema.Half)}),
			}},
			&schema.Collection{Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("site_name")}},
		)
	})
}

func TestEditorPropsCarryLayout(t *testing.T) {
	client := newEditorClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/collections/products/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.0.section", "Content").
			Equals("collection.fields.0.sidebar", false).
			Equals("collection.fields.3.section", "Pricing").
			Equals("collection.fields.3.collapsed", true).
			Equals("collection.fields.4.sidebar", true).
			Equals("collection.fields.4.section", "").
			Equals("collection.fields.5.collapsed", false).
			Equals("collection.fields.0.tab", "").
			Equals("collection.fields.0.half", false).
			Missing("collection.tabs").Etc()
	})
	// Tabs and half widths (ADR 0041) are layout too.
	ada.Get("/admin/collections/events/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.tabs.first", "Event").
			Equals("collection.fields.1.half", true).
			Equals("collection.fields.3.tab", "Place").
			Equals("collection.fields.3.section", "Venue").
			Equals("collection.fields.4.fields.0.half", true).Etc()
	})
}

func TestEditorNeighboursFollowTheList(t *testing.T) {
	client := newEditorClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ids := map[string]string{}
	// 55 products match "item", more than a page of 50; others do not.
	for i := range 55 {
		name := fmt.Sprintf("item %02d", i)
		ids[name] = api.PostJSON("/api/v1/products", map[string]any{"name": name}).AssertCreated().JSON[map[string]any]()["id"].(string)
	}
	for _, name := range []string{"other a", "other b"} {
		api.PostJSON("/api/v1/products", map[string]any{"name": name}).AssertCreated()
	}

	neighbours := func(url, previous, next string, previousOffset, nextOffset float64) {
		t.Helper()
		ada.Get(url).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
			if previous == "" {
				props.Equals("list.neighbours.previous", nil)
			} else {
				props.Equals("list.neighbours.previous.id", ids[previous]).
					Equals("list.neighbours.previous.title", previous).
					Equals("list.neighbours.previous.offset", previousOffset)
			}
			if next == "" {
				props.Equals("list.neighbours.next", nil)
			} else {
				props.Equals("list.neighbours.next.id", ids[next]).
					Equals("list.neighbours.next.title", next).
					Equals("list.neighbours.next.offset", nextOffset)
			}
			props.Etc()
		})
	}
	page := func(name, query string) string { return "/admin/collections/products/" + ids[name] + query }

	// By name, searching for "item": the first has no previous, and the
	// others are left out.
	neighbours(page("item 00", "?search=item&sort=name"), "", "item 01", 0, 0)
	neighbours(page("item 10", "?search=item&sort=name"), "item 09", "item 11", 0, 0)
	// The last on the page: the next is on the next page, which it opens.
	neighbours(page("item 49", "?search=item&sort=name"), "item 48", "item 50", 0, 50)
	// The first on the second page: the previous is on the first page.
	neighbours(page("item 50", "?search=item&sort=name&offset=50"), "item 49", "item 51", 0, 50)
	neighbours(page("item 54", "?search=item&sort=name&offset=50"), "item 53", "", 50, 0)
	// Name descending turns them round.
	neighbours(page("item 10", "?search=item&sort=-name"), "item 11", "item 09", 0, 0)
	// A document the list does not show has none.
	neighbours(page("item 10", "?search=other"), "", "", 0, 0)
	// A new document has none at all.
	ada.Get("/admin/collections/products/new").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("list.neighbours").Etc()
	})
}

func TestEditorDuplicates(t *testing.T) {
	client := newEditorClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	original := api.PostJSON("/api/v1/products", map[string]any{
		"name": "A very long name", "code": "AB-1", "price": "19.90", "vendor": "Acme", "rank": 3,
	}).AssertCreated().JSON[map[string]any]()["id"].(string)
	page := "/admin/collections/products/" + original

	// The copy opens, with the list as it was.
	res := ada.From(page).Post(page+"/duplicate?sort=name", nil).AssertRedirectContains("?sort=name")
	id := opened(t, res)
	if id == original {
		t.Fatal("the original opened")
	}
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.status", "Product duplicated. You are editing the copy.").
			Equals("document.history.0.op", "create").
			Equals("document.history.0.actor", "ada").Etc()
	})

	// The copy has the values, its name marked within the limit of 20
	// characters, and no code, which is unique; it has a version of its
	// own, written by the person who duplicated it.
	api.GetJSON("/api/v1/products/"+id).AssertOK().
		AssertJSONPath("name", "A very long (copy)").
		AssertJSONPath("code", nil).
		AssertJSONPath("price", "19.90").
		AssertJSONPath("vendor", "Acme").
		AssertJSONPath("rank", float64(3)).
		AssertJSONPath("_version", float64(1))
	// The original is as it was.
	api.GetJSON("/api/v1/products/"+original).AssertJSONPath("code", "AB-1").AssertJSONPath("_version", float64(1))

	// Someone who may not create is refused, and nothing is created.
	vera := browser(t, client, "vera@example.com", "viewer")
	vera.From(page).Post(page+"/duplicate", nil).AssertRedirect(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("flash.error", func(s string) bool { return strings.Contains(s, "may not create products") }).Etc()
	})
	api.GetJSON("/api/v1/products").AssertJSONPath("total", float64(2))

	// A single collection holds one record, so it has no copies.
	settings := api.PostJSON("/api/v1/settings", map[string]any{"site_name": "Pannier"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	settingsPage := "/admin/collections/settings/" + settings
	ada.From(settingsPage).Post(settingsPage+"/duplicate", nil).AssertRedirect(settingsPage).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.error", "Settings holds one record, so it cannot be duplicated.").Etc()
	})
}

// opened returns the ID of the document a redirect opened.
func opened(t *testing.T, res *webtest.Response) string {
	t.Helper()
	var id string
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("document.record.id", func(v string) bool { id = v; return v != "" }).Etc()
	})
	return id
}

func TestEditorDuplicatesADraft(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "posts", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title", schema.Unique),
			schema.DateTime("published_at"),
			schema.Relations("reviewers", "authors"),
		}})
	})
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	author := api.PostJSON("/api/v1/authors", map[string]any{"name": "Grace"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	original := api.PostJSON("/api/v1/posts", map[string]any{
		"title": "Hello", "published_at": "2026-03-01T09:30:00Z", "reviewers": []string{author}, "_publish": true,
	}).AssertCreated().JSON[map[string]any]()["id"].(string)
	page := "/admin/collections/posts/" + original

	id := opened(t, ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/posts/"))
	// The copy is a draft, with a slug made from its title, and the same
	// date and links.
	api.GetJSON("/api/v1/posts/"+id+"?draft=true").AssertOK().
		AssertJSONPath("title", "Hello (copy)").
		AssertJSONPath("slug", "hello-copy").
		AssertJSONPath("published_at", "2026-03-01T09:30:00Z").
		AssertJSONPath("reviewers.0", author).
		AssertJSONPath("_status", "draft")
	api.GetJSON("/api/v1/posts/" + id).AssertNotFound()
}
