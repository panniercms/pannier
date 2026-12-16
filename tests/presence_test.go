package tests

import (
	"net/url"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/presence"
)

// Presence (ADR 0028): open editors send heartbeats and learn who else has
// the document open, and its newest version.

// browser signs a user in from a browser of their own.
func browser(t *testing.T, client *laraveltest.Client, email, role string) *laraveltest.Client {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password long-enough-password").AssertSuccessful()
	b := client.NewBrowser()
	b.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"})
	b.Get("/admin/").AssertOK()
	return b
}

// newArticle creates an article from b and returns its ID.
func newArticle(t *testing.T, b *laraveltest.Client, title string) string {
	t.Helper()
	b.PostJSON("/admin/collections/articles", map[string]any{"title": title}).
		AssertRedirectContains("/admin/collections/articles/")
	var id string
	b.Get("/admin/collections/articles?sort=-_updated_at").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { id = v; return v != "" }).Etc()
	})
	return id
}

func beat(b *laraveltest.Client, id, session string, editing bool, base int) *webtest.Response {
	return b.PostJSON("/admin/collections/articles/"+id+"/presence", map[string]any{
		"session": session, "editing": editing, "base": base,
	})
}

func TestPresenceHeartbeats(t *testing.T) {
	client := newClient(t)
	ana := browser(t, client, "ana@example.com", "editor")
	ben := browser(t, client, "ben@example.com", "editor")
	id := newArticle(t, ana, "Hello")
	page := "/admin/collections/articles/" + id

	// Alone: nobody else, and the newest version.
	beat(ana, id, "ana-tab-1", false, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 0).Equals("latest", float64(1)).Equals("saved", float64(1)).Has("list").Etc()
	})

	// Ben opens it and starts typing; each sees the other, and not
	// themselves.
	beat(ben, id, "ben-tab-1", true, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 1).Equals("people.0.name", "ana").Equals("people.0.editing", false).
			Equals("people.0.self", false).Has("people.0.since").Missing("people.0.email").Etc()
	})
	beat(ana, id, "ana-tab-1", false, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 1).Equals("people.0.name", "ben").Equals("people.0.editing", true).
			Equals("list."+id+".0.name", "ben").Etc()
	})

	// Ben saves: Ana's next heartbeat reports the newer version.
	ben.From(page).PatchJSON(page, map[string]any{"title": "Hello again", "_version": 1}).AssertRedirect(page)
	beat(ana, id, "ana-tab-1", false, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Equals("latest", float64(2)).Equals("saved", float64(2)).Etc()
	})

	// Ana opens it in a second tab: her first tab lists that one last, as
	// herself, and Ben sees Ana once.
	beat(ana, id, "ana-tab-2", true, 2).AssertOK()
	beat(ana, id, "ana-tab-1", false, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 2).Equals("people.0.name", "ben").
			Equals("people.1.name", "ana").Equals("people.1.self", true).Equals("people.1.editing", true).Etc()
	})
	beat(ben, id, "ben-tab-1", false, 2).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 1).Equals("people.0.name", "ana").Equals("people.0.editing", true).Etc()
	})

	// The document list shows who has which record open, without the user.
	ana.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.presence."+id, 1).Equals("list.presence."+id+".0.name", "ben").Etc()
	})

	// Leaving removes a tab at once.
	ana.Post("/admin/presence/leave", url.Values{"session": {"ana-tab-2"}}).AssertNoContent()
	beat(ben, id, "ben-tab-1", false, 2).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 1).Equals("people.0.editing", false).Etc()
	})

	// A tab that stops beating drops out after 45 seconds.
	client.Travel(46 * time.Second)
	beat(ana, id, "ana-tab-1", false, 2).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 0).Etc()
	})
	ana.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("list.presence." + id).Etc()
	})
	// Pruning deletes Ben's stale row and keeps Ana's fresh one.
	now := date.Now(client.Context())
	if err := presence.Prune(client.Context(), now); err != nil {
		t.Fatal(err)
	}
	if rows, err := presence.On(client.Context(), "articles", nil, now.Add(time.Hour)); err != nil || len(rows) != 0 {
		t.Fatalf("an hour later, rows are %v (%v)", rows, err)
	}
	if rows, err := presence.On(client.Context(), "articles", nil, now.Add(-time.Minute)); err != nil || len(rows) != 1 || rows[0].Session != "ana-tab-1" {
		t.Fatalf("after pruning, rows are %v (%v), want Ana's tab only", rows, err)
	}

	// Bad sessions and unknown records are refused.
	beat(ana, id, "x", false, 2).AssertBadRequest()
	beat(ana, "0193c0de-0000-7000-8000-000000000000", "ana-tab-1", false, 2).AssertNotFound()
}

// Only people who may read a collection see who is on its documents; in a
// collection with drafts, someone who sees published copies only is told
// the published version and gets no list of other records.
func TestPresencePermissions(t *testing.T) {
	client := newDraftsClient(t)
	ana := browser(t, client, "ana@example.com", "editor")
	client.Command("pannier:role authors-only --allow authors=read").AssertSuccessful()
	olga := browser(t, client, "olga@example.com", "authors-only")
	client.Command("pannier:role reader --allow articles=read").AssertSuccessful()
	rhea := browser(t, client, "rhea@example.com", "reader")

	id := newArticle(t, ana, "Hello")
	beat(ana, id, "ana-tab-1", true, 1).AssertOK()

	// Olga may not read articles: no presence, and no row written.
	beat(olga, id, "olga-tab-1", false, 1).AssertForbidden()
	beat(ana, id, "ana-tab-1", true, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Count("people", 0).Etc()
	})

	// Rhea reads published copies only: a draft is not found.
	beat(rhea, id, "rhea-tab-1", false, 1).AssertNotFound()

	page := "/admin/collections/articles/" + id
	ana.From(page).PostJSON(page+"/publish", map[string]any{"_version": 1}).AssertRedirect(page)
	ana.From(page).PatchJSON(page, map[string]any{"title": "Draft change", "_version": 1}).AssertRedirect(page)

	// v1 was published (as v2), then edited (v3). Rhea is told the
	// published copy's v1 and sees Ana, without the list of other records;
	// Ana sees Rhea and the working copy's v3.
	beat(rhea, id, "rhea-tab-1", false, 1).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Equals("latest", float64(1)).Equals("saved", float64(1)).
			Count("people", 1).Equals("people.0.name", "ana").Missing("list").Etc()
	})
	beat(ana, id, "ana-tab-1", true, 3).AssertOK().AssertJSONMatches(func(j *webtest.JSON) {
		j.Equals("latest", float64(3)).Equals("saved", float64(3)).
			Count("people", 1).Equals("people.0.name", "rhea").Has("list").Etc()
	})
}

// A restore clears the rows that came with the backup.
func TestPresenceClear(t *testing.T) {
	client := newClient(t)
	ana := browser(t, client, "ana@example.com", "editor")
	id := newArticle(t, ana, "Hello")
	beat(ana, id, "ana-tab-1", false, 1).AssertOK()
	if err := presence.Clear(client.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := presence.On(client.Context(), "articles", nil, time.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("after Clear, rows are %v (%v)", rows, err)
	}
}
