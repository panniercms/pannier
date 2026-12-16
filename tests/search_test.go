package tests

import (
	"net/url"

	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// The command palette's search across collections, and the collections
// every admin page is sent (ADR 0022).

func TestSearchLeavesOutCollectionsTheUserMayNotRead(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada Lovelace"}).AssertCreated()
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Ada and the engine"}).AssertCreated()

	ada := browser(t, client, "ada@example.com", "admin")
	ada.GetJSON("/admin/search?q=ada").AssertOK().AssertJSONCount("results", 2)

	client.Command("pannier:role writer --label Writer --allow articles=read,create").AssertSuccessful()
	writer := browser(t, client, "wes@example.com", "writer")
	writer.GetJSON("/admin/search?q=ada").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).
			Equals("results.0.collection", "articles").
			Equals("results.0.title", "Ada and the engine").Etc()
	})
	// A picker for a collection they may not read finds nothing either.
	writer.GetJSON("/admin/search?collection=authors").AssertOK().AssertJSONCount("results", 0)

	// Every page is sent the collections they may read, with whether they
	// may create in each.
	writer.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("pannier.collections", 1).
			Equals("pannier.collections.0.name", "articles").
			Equals("pannier.collections.0.canCreate", true).Etc()
	})
	ada.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("pannier.collections", 2).Equals("pannier.collections.0.canCreate", true).Etc()
	})
	client.Command("pannier:role reader --label Reader --allow *=read").AssertSuccessful()
	reader := browser(t, client, "rhea@example.com", "reader")
	reader.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("pannier.collections", 2).Equals("pannier.collections.0.canCreate", false).Etc()
	})
}

func TestSearchFindsDraftsOnlyForThoseWhoMayPreview(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Launch notes"}).AssertCreated().
		JSON[map[string]any]()["id"].(string)

	editor := browser(t, client, "edith@example.com", "editor")
	client.Command("pannier:role reader --label Reader --allow *=read").AssertSuccessful()
	reader := browser(t, client, "rhea@example.com", "reader")

	// Never published: the editor finds the draft, with its status; the
	// reader finds nothing.
	editor.GetJSON("/admin/search?q=launch").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.id", id).Equals("results.0.status", "draft").Etc()
	})
	reader.GetJSON("/admin/search?q=launch").AssertOK().AssertJSONCount("results", 0)

	// Published, then renamed: the reader finds the published title only,
	// with no status, and the editor the working copy.
	api.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertOK()
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Release notes"}).AssertOK()
	reader.GetJSON("/admin/search?q=launch").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.title", "Launch notes").Missing("results.0.status").Etc()
	})
	reader.GetJSON("/admin/search?q=release").AssertOK().AssertJSONCount("results", 0)
	editor.GetJSON("/admin/search?q=release").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.title", "Release notes").Equals("results.0.status", "changed").Etc()
	})
	editor.GetJSON("/admin/search?q=launch").AssertOK().AssertJSONCount("results", 0)
}

func TestSearchKeepsPrivateFieldsHidden(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections,
			// The title itself is private.
			&schema.Collection{Name: "contacts", Singular: "Contact", Fields: []*schema.Field{
				schema.Text("name", schema.Private), schema.Text("city"),
			}},
			// No title field: nothing to search.
			&schema.Collection{Name: "counters", Singular: "Counter", Fields: []*schema.Field{schema.Integer("n")}},
		)
	})
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	api.PostJSON("/api/v1/contacts", map[string]any{"name": "Grace Hopper", "city": "Arlington"}).AssertCreated()
	api.PostJSON("/api/v1/authors", map[string]any{"name": "Grace", "email": "grace@secret.example"}).AssertCreated()
	api.PostJSON("/api/v1/counters", map[string]any{"n": 1}).AssertCreated()

	// An admin sees private fields, so finds the contact by its name; only
	// titles are sent, never other fields such as an author's email.
	ada := browser(t, client, "ada@example.com", "admin")
	ada.GetJSON("/admin/search?q=grace").AssertOK().
		AssertJSONCount("results", 2).
		AssertDontSee("grace@secret.example").
		AssertDontSee("Arlington")

	// Someone whose read comes from the Public role only does not see
	// private fields, so the contacts' private titles are not searched.
	client.Command("pannier:role public --allow contacts=read --allow authors=read").AssertSuccessful()
	client.Command("pannier:role nobody --label Nobody").AssertSuccessful()
	guest := browser(t, client, "nora@example.com", "nobody")
	guest.GetJSON("/admin/search?q=grace").AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("results", 1).Equals("results.0.collection", "authors").Etc()
	})
	guest.GetJSON("/admin/search?q=grace").AssertDontSee("Grace Hopper").AssertDontSee("grace@secret.example")
	guest.GetJSON("/admin/search?q=1").AssertOK().AssertJSONCount("results", 0)
}

// Search ignores case in every script, not only ASCII, and gives the same
// results on SQLite and PostgreSQL: Greek, with a final sigma, and accented
// Latin. Accents themselves still count.
func TestSearchIgnoresCaseInEveryScript(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	for _, name := range []string{"Μηχανή", "ΛΌΓΟΣ ΚΑΙ ΠΡΆΞΗ", "École normale", "Zoë"} {
		api.PostJSON("/api/v1/authors", map[string]any{"name": name}).AssertCreated()
	}
	ada := browser(t, client, "ada@example.com", "admin")

	for q, want := range map[string]int{
		"μηχανή":  1, // lower case finds a capital
		"ΜΗΧΑΝΉ":  1, // and the other way round
		"λόγος":   1, // a final sigma finds Σ
		"ΛΌΓΟΣ Κ": 1,
		"λόγοσ":   1,
		"πράξη":   1,
		"éCOLE":   1,
		"ÉCOLE":   1,
		"ZOË":     1,
		"μηχανη":  0, // accents count: η is not ή
		"ecole":   0,
		"zoe":     0,
	} {
		// The admin's search, as the palette and the record picker use it.
		ada.GetJSON("/admin/search?collection=authors&q="+url.QueryEscape(q)).AssertOK().AssertJSONCount("results", want)
		// The delivery API's search and text filters.
		api.GetJSON("/api/v1/authors?search="+url.QueryEscape(q)).AssertOK().AssertJSONCount("data", want)
		api.GetJSON("/api/v1/authors?filter[name][contains]="+url.QueryEscape(q)).AssertOK().AssertJSONCount("data", want)
	}
	api.GetJSON("/api/v1/authors?filter[name][starts]="+url.QueryEscape("λόγος")).AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/authors?filter[name][starts]="+url.QueryEscape("όγος")).AssertOK().AssertJSONCount("data", 0)
}
