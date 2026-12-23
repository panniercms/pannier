package tests

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	tasknames "github.com/panniercms/pannier/internal/tasks"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// Drafts, publishing and scheduled publishing over the API (ADR 0024).

func newDraftsClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return newClientWith(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
	})
}

func TestAPIDraftsAndPublishing(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()

	// A draft may leave out required fields, and is not on the site.
	created := api.PostJSON("/api/v1/articles", map[string]any{"status": "draft"}).AssertCreated().
		AssertJSONPath("_status", "draft").
		AssertJSONPath("_published_version", nil)
	id := created.JSON[map[string]any]()["id"].(string)
	api.GetJSON("/api/v1/articles/" + id).AssertNotFound()
	client.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(0))
	api.GetJSON("/api/v1/articles?draft=true").AssertOK().AssertJSONPath("total", float64(1)).AssertJSONPath("data.0._status", "draft")
	api.GetJSON("/api/v1/articles?draft=maybe").AssertUnprocessable().AssertJSONPath("errors.draft.0", "The draft parameter must be true or false.")

	// Publishing checks Required.
	api.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertUnprocessable().AssertJSONPath("errors.title.0", "The title field is required.")
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Hello"}).AssertOK().AssertJSONPath("_version", float64(2))
	api.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"_version": 1}).AssertConflict()
	api.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"_version": 2}).AssertOK().
		AssertJSONPath("title", "Hello").
		AssertJSONPath("_version", float64(2))
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello")

	// Edits stay off the site; the editor's copy is not stale after a publish.
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Hello again", "_version": 2}).AssertOK().
		AssertJSONPath("_status", "changed").
		AssertJSONPath("_published_version", float64(2))
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello")
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().AssertJSONPath("title", "Hello again")
	// Even an editor's token reads the published copy without draft=true.
	api.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello")

	// Save and publish in one request.
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"_publish": true}).AssertOK().AssertJSONPath("_status", "published")
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello again")

	versions := api.GetJSON("/api/v1/articles/" + id + "/versions").AssertOK().JSON[map[string]any]()["data"].([]any)
	var ops []string
	for _, v := range versions {
		ops = append(ops, v.(map[string]any)["op"].(string))
	}
	if strings.Join(ops, ",") != "publish,update,publish,update,create" {
		t.Fatalf("ops = %v", ops)
	}

	api.PostJSON("/api/v1/articles/"+id+"/unpublish", nil).AssertOK().AssertJSONPath("_status", "draft")
	client.GetJSON("/api/v1/articles/" + id).AssertNotFound()

	// An earlier version can be published; the working copy stays.
	api.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"title": "Nope"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "Publishing takes _version, version and _bypass_reason only.")
	api.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"version": 3}).AssertUnprocessable().
		AssertJSONPath("errors.version.0", "Version 3 records a publish, not a save. Choose a version that was saved.")
	api.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"version": 2}).AssertOK().AssertJSONPath("title", "Hello")
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello")
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().
		AssertJSONPath("title", "Hello again").
		AssertJSONPath("_status", "changed")
	api.PostJSON("/api/v1/articles/"+id+"/unpublish", nil).AssertOK()

	// Guests never see drafts.
	client.GetJSON("/api/v1/articles?draft=true").AssertUnauthorized().
		AssertJSONPath("message", "Drafts need a token. Visitors without one see only published records.")
	client.GetJSON("/api/v1/articles/" + id + "?draft=true").AssertUnauthorized()

	// A collection without drafts has nothing to publish.
	author := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/authors/"+author+"/publish", nil).AssertNotFound()
}

// _first_published_at over the API: set by the first publish, kept by
// later ones and by an unpublish, filtered and sorted by, and never input.
func TestAPIFirstPublishedAt(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()

	api.PostJSON("/api/v1/articles", map[string]any{"title": "Nope", "_first_published_at": "2020-01-01T00:00:00Z"}).
		AssertUnprocessable().AssertJSONPath("errors._first_published_at.0", "The _first_published_at field does not exist in articles.")
	older := api.PostJSON("/api/v1/articles", map[string]any{"title": "Older", "_publish": true}).AssertCreated()
	first := older.JSON[map[string]any]()["_first_published_at"]
	olderID := older.JSON[map[string]any]()["id"].(string)
	if first == nil || first != older.JSON[map[string]any]()["_published_at"] {
		t.Fatalf("a first publish sets it: %s", older.Body)
	}
	newer := api.PostJSON("/api/v1/articles", map[string]any{"title": "Newer", "_publish": true}).AssertCreated().JSON[map[string]any]()
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Draft"}).AssertCreated().AssertJSONPath("_first_published_at", nil)

	// Publish the older one again, then unpublish and publish it.
	api.PatchJSON("/api/v1/articles/"+olderID, map[string]any{"title": "Older, fixed", "_publish": true}).AssertOK().
		AssertJSONPath("_first_published_at", first)
	api.PostJSON("/api/v1/articles/"+olderID+"/unpublish", nil).AssertOK().
		AssertJSONPath("_first_published_at", first).AssertJSONPath("_published_at", nil)
	api.PostJSON("/api/v1/articles/"+olderID+"/publish", nil).AssertOK().AssertJSONPath("_first_published_at", first)

	// Published copies, as a guest reads them, in order of first publish.
	client.GetJSON("/api/v1/articles?sort=-_first_published_at").AssertOK().
		AssertJSONPath("total", float64(2)).
		AssertJSONPath("data.0.title", "Newer").
		AssertJSONPath("data.1.title", "Older, fixed").
		AssertJSONPath("data.1._first_published_at", first)
	client.GetJSON("/api/v1/articles?sort=-_published_at").AssertOK().AssertJSONPath("data.0.title", "Older, fixed")
	client.GetJSON("/api/v1/articles?filter[_first_published_at][gt]="+first.(string)).AssertOK().
		AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.id", newer["id"])
	api.GetJSON("/api/v1/articles?draft=true&filter[_first_published_at][null]=true").AssertOK().
		AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.title", "Draft")
	client.GetJSON("/api/v1/articles?filter[_first_published_at][starts]=2026").AssertUnprocessable().
		AssertJSONPath("message",
			"The starts operator cannot be used on _first_published_at, a system field. Use one of: eq, ne, lt, lte, gt, gte, null.")

	// It follows _published_at in a record, published or working copy.
	keysOf := func(body string) []string {
		var keys []string
		dec := json.NewDecoder(strings.NewReader(body))
		_, _ = dec.Token()
		for dec.More() {
			key, _ := dec.Token()
			keys = append(keys, key.(string))
			var skip json.RawMessage
			_ = dec.Decode(&skip)
		}
		return keys
	}
	for _, path := range []string{"/api/v1/articles/" + olderID, "/api/v1/articles/" + olderID + "?draft=true"} {
		keys := keysOf(api.GetJSON(path).AssertOK().Body)
		at := slices.Index(keys, "_published_at")
		if at < 0 || at+1 >= len(keys) || keys[at+1] != "_first_published_at" {
			t.Errorf("%s: keys %v", path, keys)
		}
	}
}

func TestAPIDraftPermissions(t *testing.T) {
	client := newDraftsClient(t)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	client.Command("pannier:role writer --label Writer --allow articles=read,create,update").AssertSuccessful()
	writer := client.WithToken(testkit.Token(t, client, "wren@example.com", "writer"))

	id := writer.PostJSON("/api/v1/articles", map[string]any{"title": "Mine"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	writer.GetJSON("/api/v1/articles?draft=true").AssertForbidden().AssertJSONPath("message", "The Writer role may not preview articles.")
	writer.GetJSON("/api/v1/articles/" + id + "/versions").AssertForbidden()
	writer.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertForbidden().AssertJSONPath("message", "The Writer role may not publish articles.")
	writer.PostJSON("/api/v1/articles", map[string]any{"title": "Live", "_publish": true}).AssertForbidden()
	editor.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertOK()
	writer.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Mine")

	// The Public role can never read drafts.
	client.Command("pannier:role public --allow articles=read,preview").AssertFailed().
		AssertErrorOutputContains("The Public role never reads drafts.")
}

func TestAPISchedules(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Christmas"}).AssertCreated().JSON[map[string]any]()["id"].(string)

	client.FreezeSecond()
	publishAt := client.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": "tomorrow"}).AssertUnprocessable().
		AssertJSONPath("errors.publish_at.0", "The time must be a date and time with a UTC offset, such as 2026-12-24T08:00:00Z.")
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(-time.Hour).Format(time.RFC3339)}).
		AssertUnprocessable().AssertJSONPath("errors.publish_at.0", "The time to publish must be in the future.")
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": publishAt, "_version": 1}).AssertOK().
		AssertJSONPath("data.0.action", "publish").
		AssertJSONPath("data.0.version", float64(1)).
		AssertJSONPath("data.0.actor_name", "API token")
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().
		AssertJSONPath("_schedule.publish_at", publishAt).
		AssertJSONPath("_schedule.version", float64(1))

	// A later edit does not go live with it.
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Christmas, edited"}).AssertOK()

	client.Command("pannier:publish-due").AssertSuccessful().AssertErrorOutputContains("Nothing is due.")
	client.GetJSON("/api/v1/articles/" + id).AssertNotFound()
	client.Travel(61 * time.Minute)
	client.Command("pannier:publish-due").AssertSuccessful()
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Christmas")
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().
		AssertJSONPath("_status", "changed").
		AssertJSONPath("_schedule", nil)
	api.GetJSON("/api/v1/articles/"+id+"/versions").AssertOK().
		AssertJSONPath("data.0.op", "publish").
		AssertJSONPath("data.0.actor_name", "Schedule set by API token")

	// Cancelling.
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"unpublish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()
	api.DeleteJSON("/api/v1/articles/" + id + "/schedule").AssertNoContent()
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().AssertJSONPath("_schedule", nil)
}

func TestAScheduleChecksItsAuthorWhenItRuns(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Launch"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()

	// The token's role loses publish before the schedule is due.
	client.Command("pannier:role editor --allow *=read,create,update,delete,preview").AssertSuccessful()
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertFailed().AssertErrorOutputContains("API token may no longer publish. The Editor role may not publish articles.")
	api.GetJSON("/api/v1/articles/"+id+"?draft=true").AssertOK().
		AssertJSONPath("_status", "draft").
		AssertJSONPath("_schedule.error", "API token may no longer publish. The Editor role may not publish articles.")
}

func TestThePublishDueTaskIsScheduled(t *testing.T) {
	client := newDraftsClient(t)
	out := client.Command("schedule:list --json").AssertSuccessful().Stdout
	var tasks []map[string]any
	if err := json.Unmarshal([]byte(out), &tasks); err != nil {
		t.Fatalf("schedule:list: %v\n%s", err, out)
	}
	found := slices.ContainsFunc(tasks, func(task map[string]any) bool {
		return task["command"] == tasknames.PublishDue && task["expression"] == "* * * * *" && task["on_one_server"] == true
	})
	if !found {
		t.Fatalf("pannier:publish-due is not scheduled: %s", out)
	}
}

func TestUpgradeGrantsPublishAndPreview(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	// Roles as they were before drafts.
	before := map[string]map[string][]access.Action{
		"editor": {"*": {access.Read, access.Create, access.Update, access.Delete}, access.Users: {access.Read, access.Update}},
		"viewer": {"*": {access.Read}},
		"public": {"articles": {access.Read}},
	}
	for name, perms := range before {
		data, _ := json.Marshal(perms)
		if _, err := db.Table("pannier_roles").WhereEq("name", name).Update(ctx, db.Values{"permissions": string(data)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range accounts.Migrations {
		if m.Name == "2026_12_08_000004_grant_publish_and_preview" {
			// Laravel Go runs every migration in a transaction.
			if err := db.Transaction(ctx, m.Run); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The migration records what it changed, as the system (ADR 0031).
	for name, changed := range map[string]bool{"editor": true, "viewer": true, "public": false} {
		role, err := accounts.FindRole(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		history, err := version.List(ctx, "pannier_roles", role.ID)
		if err != nil {
			t.Fatal(err)
		}
		recorded := history[0].Op == version.Updated && history[0].ActorName == "Pannier upgrade"
		if recorded != changed {
			t.Errorf("%s: latest version %+v; want a version only for a changed role", name, history[0])
		}
	}
	want := map[string]map[string][]access.Action{
		"editor": {"*": {access.Read, access.Create, access.Update, access.Delete, access.Publish, access.Preview}, access.Users: {access.Read, access.Update}},
		"viewer": {"*": {access.Read, access.Preview}},
		"public": {"articles": {access.Read}},
	}
	for name, perms := range want {
		role, err := accounts.FindRole(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(role.Def().Permissions)
		expected, _ := json.Marshal(perms)
		if string(got) != string(expected) {
			t.Errorf("%s: got %s, want %s", name, got, expected)
		}
	}
}

func TestAdminPublishesWithLinkedRecordsAndSchedules(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" || c.Name == "authors" {
				c.Drafts = true
			}
		}
	})
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	client.PostJSON("/admin/collections/authors", map[string]any{"name": "Ada"}).AssertRedirectContains("/admin/collections/authors/")
	var authorID, articleID string
	client.Get("/admin/collections/authors").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(id string) bool { authorID = id; return id != "" }).
			Equals("list.page.data.0._status", "draft").Etc()
	})
	client.PostJSON("/admin/collections/articles", map[string]any{"title": "Hello", "author": authorID}).
		AssertRedirectContains("/admin/collections/articles/")
	client.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(id string) bool { articleID = id; return id != "" }).Etc()
	})
	page := "/admin/collections/articles/" + articleID

	// The editor offers to publish the unpublished author with the article.
	client.Get(page).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.drafts", true).
			Equals("document.record._status", "draft").
			Equals("document.can.publish.allowed", true).
			Equals("document.publication.unpublishedLinks.0.id", authorID).
			Equals("document.publication.unpublishedLinks.0.title", "Ada").Etc()
	})
	client.From(page).PostJSON(page+"/publish", map[string]any{
		"_version": 1, "with": []map[string]any{{"collection": "authors", "id": authorID}},
	}).AssertRedirect(page)
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record._status", "published").
			Equals("document.history.0.op", "publish").
			Where("document.publication.unpublishedLinks", func(links []any) bool { return len(links) == 0 }).Etc()
	})

	// Scheduling, then cancelling.
	at := client.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	client.From(page).PutJSON(page+"/schedule", map[string]any{"unpublish_at": at, "_version": 2}).AssertRedirect(page)
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.publication.schedules.0.action", "unpublish").
			Equals("document.record._schedule.unpublish_at", at).Etc()
	})
	client.From(page).Delete(page + "/schedule?action=unpublish").AssertRedirect(page)
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("document.publication.schedules", func(list []any) bool { return len(list) == 0 }).Etc()
	})

	// A user who may read but not preview sees the published copy, without
	// history.
	client.From(page).PatchJSON(page, map[string]any{"title": "Hello again", "_version": 2}).AssertRedirect(page)
	client.Command("pannier:role reader --label Reader --allow *=read").AssertSuccessful()
	client.Command("pannier:user rhea@example.com --role reader --password long-enough-password").AssertSuccessful()
	client.Post("/admin/logout", nil)
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "rhea@example.com", "password": "long-enough-password"})
	client.Get(page).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Hello").
			Equals("document.can.preview.allowed", false).
			Where("document.history", func(list []any) bool { return len(list) == 0 }).Etc()
	})
	client.Post("/admin/logout", nil)
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	client.From(page).PostJSON(page+"/unpublish", nil).AssertRedirect(page)
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record._status", "draft").Etc()
	})
}

// A user who may read and update but not preview sees the published copy in
// the admin. Saving it would overwrite the draft with values they never saw,
// so the admin refuses; a new draft takes them back to the list.
func TestAdminRefusesSavesFromUsersWhoSeeThePublishedCopy(t *testing.T) {
	client := newDraftsClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role writer --label Writer --allow articles=read,create,update").AssertSuccessful()
	client.Command("pannier:user wren@example.com --role writer --password long-enough-password").AssertSuccessful()
	signIn := func(email string) {
		client.Post("/admin/logout", nil)
		client.From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"})
	}

	signIn("edith@example.com")
	client.PostJSON("/admin/collections/articles", map[string]any{"title": "Live", "_publish": true}).
		AssertRedirectContains("/admin/collections/articles/").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Article created and published.").Etc()
		})
	var id string
	client.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { id = v; return v != "" }).
			Equals("list.page.data.0._status", "published").Etc()
	})
	page := "/admin/collections/articles/" + id
	client.From(page).PatchJSON(page, map[string]any{"title": "Draft only", "_version": 2}).AssertRedirect(page)

	signIn("wren@example.com")
	client.Get(page).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Live").
			Equals("document.can.update.allowed", true).
			Equals("document.can.preview.allowed", false).Etc()
	})
	client.From(page).PatchJSON(page, map[string]any{"title": "Live", "_version": 2}).AssertRedirect(page).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "You are seeing the published version of this article. Ask for Read drafts to edit it.").Etc()
		})
	client.From("/admin/collections/articles/new").
		PostJSON("/admin/collections/articles", map[string]any{"title": "Mine"}).
		AssertRedirect("/admin/collections/articles").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Article created as a draft. You need Read drafts to open it.").Etc()
		})

	// The draft survived.
	signIn("edith@example.com")
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Draft only").Equals("document.record._status", "changed").Etc()
	})
}

// The editor publishes an earlier version, and restores and publishes one
// in a single changeset.
func TestAdminPublishesEarlierVersions(t *testing.T) {
	client := newDraftsClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	client.PostJSON("/admin/collections/articles", map[string]any{"title": "First"}).
		AssertRedirectContains("/admin/collections/articles/")
	var id string
	client.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { id = v; return v != "" }).Etc()
	})
	page := "/admin/collections/articles/" + id
	client.From(page).PatchJSON(page, map[string]any{"title": "Second", "_version": 1}).AssertRedirect(page)

	// Publishing v1 leaves the working copy at v2.
	client.From(page).PostJSON(page+"/publish", map[string]any{"_version": 2, "version": 1}).AssertRedirect(page).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Version 1 published. The draft stays as it is.").
				Equals("document.record.title", "Second").
				Equals("document.record._status", "changed").
				Equals("document.record._published_version", float64(1)).Etc()
		})

	// Restoring v1 and publishing it brings both copies back to "First".
	client.From(page+"/versions/1").PostJSON(page+"/versions/1/restore?publish=1", nil).AssertRedirect(page).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Restored version 1 as version 4 and published it.").
				Equals("document.record.title", "First").
				Equals("document.record._status", "published").
				Equals("document.history.0.op", "publish").
				Equals("document.history.1.op", "update").Etc()
		})

	// The roles page says which subjects have drafts.
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.Post("/admin/logout", nil)
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"})
	client.Get("/admin/roles").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("subjects.0.name", "*").Equals("subjects.0.drafts", true).
			Equals("subjects.1.name", "authors").Equals("subjects.1.drafts", false).
			Equals("subjects.2.name", "articles").Equals("subjects.2.drafts", true).
			Equals("subjects.3.name", "@media").Equals("subjects.3.drafts", false).Etc()
	})
}
