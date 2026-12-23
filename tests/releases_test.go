package tests

import (
	"slices"
	"testing"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
)

// These tests cover ADR 0031's releases through the REST API, the site's
// reader, webhooks and notifications. The store's own tests cover the
// rules (internal/store/releases_test.go).

func withDraftArticles(cfg *pannier.Config) {
	for _, c := range cfg.Collections {
		if c.Name == "articles" {
			c.Drafts = true
		}
	}
}

func TestReleaseAPI(t *testing.T) {
	client := newClientWith(t, withDraftArticles)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := admin.PostJSON("/api/v1/articles", map[string]any{"title": "Launch"}).AssertCreated().JSON[map[string]any]()["id"].(string)

	// Only roles with @releases; editors have none by default.
	editor.GetJSON("/api/v1/releases").AssertForbidden()
	rel := admin.PostJSON("/api/v1/releases", map[string]any{"title": "Spring"}).AssertCreated().
		AssertJSONPath("data.status", "open").JSON[map[string]any]()["data"].(map[string]any)
	rid := rel["id"].(string)
	admin.PostJSON("/api/v1/releases", map[string]any{"title": "x", "nope": 1}).AssertUnprocessable()
	admin.PostJSON("/api/v1/releases/"+rid+"/items", map[string]any{"collection": "articles", "id": id, "_version": 1}).
		AssertOK().AssertJSONPath("data.items.0.version", float64(1)).AssertJSONPath("data.items.0.action", "publish")

	// The site through the release: the article is there before it is
	// published, and not without the release.
	admin.GetJSON("/api/v1/articles/" + id).AssertNotFound()
	admin.GetJSON("/api/v1/articles/"+id+"?release="+rid).AssertOK().AssertJSONPath("title", "Launch")
	admin.GetJSON("/api/v1/articles?release="+rid).AssertOK().AssertJSONPath("total", float64(1))
	editor.GetJSON("/api/v1/articles?release=" + rid).AssertForbidden()

	// A conflict refuses with every reason.
	admin.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertOK()
	admin.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Launch, later"}).AssertOK()
	detail := admin.GetJSON("/api/v1/releases/" + rid).AssertOK().JSON[map[string]any]()["data"].(map[string]any)
	revision := detail["revision"]
	admin.PostJSON("/api/v1/releases/"+rid+"/publish", map[string]any{"_revision": revision}).
		AssertStatus(409).AssertJSONPath("problems.0.code", "conflict")
	admin.PatchJSON("/api/v1/releases/"+rid+"/items/articles/"+id, map[string]any{"resolve": "latest"}).
		AssertOK().AssertJSONPath("data.items.0.conflict", false).AssertJSONPath("data.items.0.version", float64(3))
	admin.PostJSON("/api/v1/releases/"+rid+"/publish", map[string]any{"_revision": revision}).AssertStatus(409)
	detail = admin.PostJSON("/api/v1/releases/"+rid+"/publish", nil).AssertOK().
		AssertJSONPath("data.status", "published").JSON[map[string]any]()["data"].(map[string]any)
	admin.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Launch, later")

	// Revert, then schedule it again.
	admin.PostJSON("/api/v1/releases/"+rid+"/revert", map[string]any{"_revision": detail["revision"]}).
		AssertOK().AssertJSONPath("data.status", "reverted")
	admin.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Launch")
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	admin.PostJSON("/api/v1/releases/"+rid+"/schedule", map[string]any{"publish_at": "tomorrow"}).AssertUnprocessable()
	admin.PostJSON("/api/v1/releases/"+rid+"/schedule", map[string]any{"publish_at": at}).
		AssertOK().AssertJSONPath("data.status", "scheduled")
	admin.DeleteJSON("/api/v1/releases/"+rid+"/schedule").AssertOK().AssertJSONPath("data.status", "open")
	admin.GetJSON("/api/v1/releases?status=open").AssertOK().AssertJSONPath("data.0.id", rid)
	admin.GetJSON("/api/v1/releases?status=nope").AssertUnprocessable()
	admin.DeleteJSON("/api/v1/releases/"+rid+"/items/articles/"+id).AssertOK().AssertJSONPath("data.items", []any{})
	admin.DeleteJSON("/api/v1/releases/" + rid).AssertNoContent()
	admin.GetJSON("/api/v1/releases/" + rid).AssertNotFound()
}

// No collection may be called releases: the API serves them there.
func TestReleasesNameIsReserved(t *testing.T) {
	_, err := pannier.New(pannier.Config{Collections: []*schema.Collection{{Name: "releases", Fields: []*schema.Field{schema.Text("title")}}}})
	if err == nil {
		t.Fatal("a collection called releases was accepted")
	}
}

// @releases is new in the roles: only full access holds it until someone
// gives it, and it takes read, create, update and delete only.
func TestReleasesSubject(t *testing.T) {
	for _, r := range access.DefaultRoles() {
		if !r.Super && r.Allows(access.Read, access.Releases) {
			t.Fatalf("%s holds @releases", r.Name)
		}
	}
	every := access.RoleDef{Name: "x", Permissions: map[string][]access.Action{access.AllCollections: access.Actions}}
	if every.Allows(access.Read, access.Releases) {
		t.Fatal("* covers @releases")
	}
	r := access.RoleDef{Name: "x", Permissions: map[string][]access.Action{access.Releases: access.Actions}}.Normalize()
	if got := r.Permissions[access.Releases]; !slices.Equal(got, access.ReleaseActions) {
		t.Fatalf("normalized to %v", got)
	}
	if access.PublicAllows(access.Read, access.Releases) == "" {
		t.Fatal("the Public role may read releases")
	}
}

func TestReleaseWebhooksAndNotifications(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, withDraftArticles)
	makeRole(t, client, "planner", "Planner", map[string][]access.Action{
		access.AllCollections: {access.Read, access.Create, access.Update, access.Publish, access.Preview},
		access.Releases:       {access.Read, access.Create, access.Update, access.Delete},
	})
	pia := makeUser(t, client, "pia@example.com", "Pia", "planner")
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	s, ctx := engine.Store(cms), client.Context()
	a, err := s.Create(ctx, pia.Principal(), "articles", map[string]any{"title": "Big news"})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	rel, err := s.CreateRelease(ctx, pia.Principal(), store.ReleaseInput{Title: "Launch day"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToRelease(ctx, pia.Principal(), rel.ID, store.ReleaseItemInput{Collection: "articles", ID: id}); err != nil {
		t.Fatal(err)
	}
	all, records := testkit.NewReceiver(t), testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Releases", URL: all.Srv.URL, Events: []string{"release.*"}, ReadsAs: "planner"})
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Records", URL: records.Srv.URL, Events: []string{"record.published"}, ReadsAs: "planner"})

	// Someone else publishes Pia's release: she hears of it.
	d, err := s.PublishRelease(ctx, ada.Principal(), rel.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)
	if got := testkit.EventTypes(t, all); !slices.Equal(got, []string{"release.published"}) {
		t.Fatalf("release webhook got %v", got)
	}
	p := all.Requests()[0].Payload(t)
	items, _ := p.Data["items"].([]any)
	if p.Data["id"] != rel.ID || p.Data["title"] != "Launch day" || len(items) != 1 || p.Changeset == nil || *p.Changeset != d.PublishedChangeset {
		t.Fatalf("release.published %+v", p)
	}
	if r := records.Requests(); len(r) != 1 || r[0].Payload(t).Data["release_id"] != rel.ID {
		t.Fatalf("record.published does not name the release: %v", testkit.EventTypes(t, records))
	}
	if got := rows(t, client, pia.ID); len(got) != 1 || got[0].Kind != notifications.ReleasePublished {
		t.Fatalf("Pia's notifications: %+v", got)
	}

	// A scheduled release that fails tells whoever may update releases.
	b, err := s.Create(ctx, pia.Principal(), "articles", map[string]any{"title": "Second"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateRelease(ctx, pia.Principal(), store.ReleaseInput{Title: "Later"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToRelease(ctx, pia.Principal(), second.ID, store.ReleaseItemInput{Collection: "articles", ID: b["id"].(string)}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Hour)
	if _, err := s.ScheduleRelease(ctx, pia.Principal(), second.ID, at, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, ada.Principal(), "articles", b["id"].(string), store.PublishOptions{}); err != nil {
		t.Fatal(err)
	}
	res, err := s.PublishDue(ctx, at.Add(time.Minute))
	if err != nil || len(res.Failed) != 1 {
		t.Fatalf("due: %v %+v", err, res)
	}
	got := rows(t, client, pia.ID)
	if len(got) != 2 || got[0].Kind != notifications.ReleaseFailed {
		t.Fatalf("Pia's notifications after the failure: %+v", got)
	}
}
