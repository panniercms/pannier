package tests

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	hooklog "github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// Webhooks declared in code and the REST API (ADR 0045, phase 4).

func TestDeclaredWebhookDeliversAndIsReadOnly(t *testing.T) {
	rec := testkit.NewReceiver(t)
	secret := receiver.NewSecret()
	client, cms, api := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		cfg.Webhooks.Declared = []webhooks.Declared{{
			Name: "CDN", URL: rec.Srv.URL, Events: []string{"record.published"}, Collections: []string{"pages"},
			SecretEnv: "CDN_SECRET", HeaderEnv: map[string]string{"Authorization": "CDN_AUTH"},
		}}
	}, "CDN_SECRET", secret, "CDN_AUTH", "Bearer t0k")
	client.Command("pannier:role public --allow pages=read").AssertSuccessful()

	// A write before anything read the webhooks still reaches the declared
	// one: the outbox knows it from the code.
	page := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/pages/"+page+"/publish", map[string]any{}).AssertOK()
	testkit.Deliver(t, client, cms)
	got := rec.Requests()
	if len(got) != 1 || got[0].Payload(t).Type != "record.published" {
		t.Fatalf("the declared webhook got %d requests", len(got))
	}
	if err := receiver.Verify(secret, got[0].Header, got[0].Body, client.Now()); err != nil {
		t.Fatalf("not signed with the secret from the environment: %v", err)
	}
	if h := got[0].Header.Get("Authorization"); h != "Bearer t0k" {
		t.Fatalf("Authorization %q, want the header from the environment", h)
	}

	sys := cms.System("Tests").Webhooks()
	list, err := sys.List(client.Context())
	if err != nil || len(list) != 1 || !list[0].Declared || list[0].Name != "CDN" {
		t.Fatalf("list %+v %v", list, err)
	}
	w := list[0]

	// Nobody edits, deletes or rotates it; pausing and resuming are fine.
	in := webhooks.Input{Name: "Other", URL: rec.Srv.URL, Events: []string{"record.*"}}
	var conflict *store.ConflictError
	if _, err := sys.Update(client.Context(), w.ID, in); !errors.As(err, &conflict) {
		t.Fatalf("update of a declared webhook: %v", err)
	}
	if err := sys.Delete(client.Context(), w.ID); !errors.As(err, &conflict) {
		t.Fatalf("delete of a declared webhook: %v", err)
	}
	if _, err := sys.RotateSecret(client.Context(), w.ID, 0); !errors.As(err, &conflict) {
		t.Fatalf("rotate of a declared webhook: %v", err)
	}
	if _, err := sys.Pause(client.Context(), w.ID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if _, err := sys.Resume(client.Context(), w.ID, false); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// Its versions name the code, and never hold the secret.
	versions, err := version.List(client.Context(), access.Webhooks, w.ID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions %v %v", versions, err)
	}
	first := versions[len(versions)-1]
	if first.Op != version.Created || first.ActorKind != access.System || first.ActorName != "Code" {
		t.Fatalf("first version %+v", first)
	}
	for _, v := range versions {
		raw, _ := json.Marshal(v.Snapshot)
		if strings.Contains(string(raw), "whsec_") || strings.Contains(string(raw), "t0k") {
			t.Fatalf("a version holds a secret: %s", raw)
		}
	}
}

func TestDeclaredWebhookFollowsTheCode(t *testing.T) {
	rec := testkit.NewReceiver(t)
	secret := receiver.NewSecret()
	client, cms, _ := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		cfg.Webhooks.Declared = []webhooks.Declared{{
			Name: "CDN", URL: rec.Srv.URL, Events: []string{"record.published"}, SecretEnv: "CDN_SECRET",
		}}
	}, "CDN_SECRET", secret)
	ctx := client.Context()
	list, err := cms.System("Tests").Webhooks().List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list %v %v", list, err)
	}
	w := list[0]
	// An admin-made webhook is left alone by the sync.
	mine, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Mine", URL: rec.Srv.URL, Events: []string{"media.*"}})

	// Someone changed the row behind the code's back, the secret is not
	// the environment's, and a webhook declared before is no longer.
	if err := hooklog.Update(ctx, w.ID, hooklog.Values{Name: "CDN", Events: []string{"record.*"}, ReadsAs: "public", Concurrency: 1, SiteURL: w.SiteURL}, client.Now()); err != nil {
		t.Fatal(err)
	}
	other := receiver.NewSecret()
	if err := hooklog.Rotate(ctx, w, other, nil, client.Now()); err != nil {
		t.Fatal(err)
	}
	old, err := hooklog.Insert(ctx, "0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44", hooklog.Values{
		Name: "Old", URL: rec.Srv.URL, Events: []string{"record.published"}, ReadsAs: "public", DeclaredKey: "Old",
	}, receiver.NewSecret(), client.Now())
	if err != nil {
		t.Fatal(err)
	}

	result, err := engine.Of(cms).SyncDeclaredWebhooks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result != (webhooks.DeclaredSync{Updated: 1, Rotated: 1, Removed: 1}) {
		t.Fatalf("sync %+v", result)
	}
	after, err := hooklog.Find(ctx, w.ID)
	if err != nil || !slices.Equal(after.Events, []string{"record.published"}) {
		t.Fatalf("after the sync %+v %v", after, err)
	}
	// The environment's secret signs again, the one it replaced beside it
	// for a day.
	secrets, err := after.Secrets(ctx, client.Now())
	if err != nil || len(secrets) != 2 || secrets[0] != secret || secrets[1] != other {
		t.Fatalf("secrets after the sync: %d %v", len(secrets), err)
	}
	if _, err := hooklog.Find(ctx, old.ID); !errors.Is(err, hooklog.ErrNotFound) {
		t.Fatalf("a webhook no longer declared is still there: %v", err)
	}
	if _, err := hooklog.Find(ctx, mine.ID); err != nil {
		t.Fatalf("the sync touched a webhook made in the admin: %v", err)
	}
	// Nothing changes on a second run.
	if again, err := engine.Of(cms).SyncDeclaredWebhooks(ctx); err != nil || again != (webhooks.DeclaredSync{}) {
		t.Fatalf("second sync %+v %v", again, err)
	}
}

func TestDeclaredWebhookConfiguration(t *testing.T) {
	base := func() pannier.Config {
		return pannier.Config{Collections: []*schema.Collection{{Name: "pages", Singular: "Page", Fields: []*schema.Field{schema.Text("title")}}}}
	}
	cases := map[string]struct {
		d    webhooks.Declared
		want string
	}{
		"no name":         {webhooks.Declared{URL: "https://x.example", Events: []string{"record.*"}, SecretEnv: "S"}, "has no Name"},
		"no secret var":   {webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"record.*"}}, "needs SecretEnv"},
		"secret in code":  {webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"record.*"}, SecretEnv: "whsec_abc="}, "needs SecretEnv"},
		"url twice":       {webhooks.Declared{Name: "A", URL: "https://x.example", URLEnv: "U", Events: []string{"record.*"}, SecretEnv: "S"}, "a URL or a URLEnv"},
		"unknown event":   {webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"*"}, SecretEnv: "S"}, `event "*"`},
		"unknown collect": {webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"record.*"}, Collections: []string{"nope"}, SecretEnv: "S"}, `collection "nope"`},
		"reserved header": {webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"record.*"}, SecretEnv: "S", HeaderEnv: map[string]string{"webhook-id": "H"}}, `header "webhook-id"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := base()
			cfg.Webhooks.Declared = []webhooks.Declared{c.d}
			_, err := pannier.New(cfg)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("New: %v, want %q", err, c.want)
			}
		})
	}
	cfg := base()
	d := webhooks.Declared{Name: "A", URL: "https://x.example", Events: []string{"record.*"}, SecretEnv: "S"}
	cfg.Webhooks.Declared = []webhooks.Declared{d, d}
	if _, err := pannier.New(cfg); err == nil || !strings.Contains(err.Error(), "declared twice") {
		t.Fatalf("New with a name twice: %v", err)
	}
}

func TestWebhooksAPI(t *testing.T) {
	rec := testkit.NewReceiver(t)
	secret := receiver.NewSecret()
	client, _, admin := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		cfg.Webhooks.Declared = []webhooks.Declared{{Name: "CDN", URL: rec.Srv.URL, Events: []string{"record.published"}, SecretEnv: "CDN_SECRET"}}
	}, "CDN_SECRET", secret)
	in := map[string]any{"name": "Search", "url": rec.Srv.URL + "/search?token=abc", "events": []string{"record.published", "record.deleted"}}

	// A token without scopes, even an administrator's, does not manage
	// webhooks; nor does one whose scopes leave them out.
	admin.GetJSON("/api/v1/webhooks").AssertForbidden()
	admin.PostJSON("/api/v1/webhooks", in).AssertForbidden()
	content := client.WithToken(testkit.TokenWith(t, client, "ada@example.com", "admin", "--allow *=read"))
	content.GetJSON("/api/v1/webhooks").AssertForbidden()
	reader := client.WithToken(testkit.TokenWith(t, client, "ada@example.com", "admin", "--allow @webhooks=read"))
	reader.PostJSON("/api/v1/webhooks", in).AssertForbidden()
	ops := client.WithToken(testkit.TokenWith(t, client, "ada@example.com", "admin", "--allow @webhooks=read,update"))
	// A role without @webhooks gives nothing, whatever the scopes say.
	client.Command("pannier:role writer --label Writer --allow *=read,update").AssertSuccessful()
	weak := client.WithToken(testkit.TokenWith(t, client, "wes@example.com", "writer", "--allow *=read"))
	weak.GetJSON("/api/v1/webhooks").AssertForbidden()

	created := ops.PostJSON("/api/v1/webhooks", in).AssertCreated().JSON[map[string]any]()
	if s, _ := created["secret"].(string); receiver.CheckSecret(s) != nil {
		t.Fatalf("create returned the secret %q", s)
	}
	data := created["data"].(map[string]any)
	id := data["id"].(string)
	if data["declared"] != false || data["reads_as"] != "public" || data["url"] != rec.Srv.URL+"/search?token=abc" {
		t.Fatalf("created %+v", data)
	}
	ops.PostJSON("/api/v1/webhooks", map[string]any{"name": "Bad", "url": "ftp://x", "events": []string{}}).AssertUnprocessable()
	ops.PostJSON("/api/v1/webhooks", map[string]any{"name": "Bad", "secret": "whsec_x"}).AssertUnprocessable()

	list := ops.GetJSON("/api/v1/webhooks").AssertOK().JSON[map[string]any]()["data"].([]any)
	if len(list) != 2 {
		t.Fatalf("list %v", list)
	}
	for _, item := range list {
		if strings.Contains(string(mustJSON(t, item)), "whsec_") {
			t.Fatalf("the list shows a secret: %v", item)
		}
	}
	// A reader sees the URL masked.
	reader.GetJSON("/api/v1/webhooks/"+id).AssertOK().AssertJSONPath("data.url", hooklog.MaskURL(rec.Srv.URL+"/search?token=abc"))
	ops.GetJSON("/api/v1/webhooks/0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44").AssertNotFound()

	in["events"] = []string{"record.*"}
	ops.PatchJSON("/api/v1/webhooks/"+id, in).AssertOK().AssertJSONPath("data.events.0", "record.*")

	rotated := ops.PostJSON("/api/v1/webhooks/"+id+"/rotate", map[string]any{"overlap_hours": 0}).AssertOK().JSON[map[string]any]()
	if s, _ := rotated["secret"].(string); receiver.CheckSecret(s) != nil || s == created["secret"] {
		t.Fatalf("rotate returned %q", s)
	}
	ops.PostJSON("/api/v1/webhooks/"+id+"/rotate", map[string]any{"overlap_hours": 5}).AssertUnprocessable()

	page := ops.GetJSON("/api/v1/webhooks/" + id + "/messages?status=pending,failed&limit=10").AssertOK().JSON[map[string]any]()
	if _, ok := page["data"].([]any); !ok {
		t.Fatalf("messages %v", page)
	}

	// The declared one is read-only here too.
	var declared string
	for _, item := range list {
		if m := item.(map[string]any); m["declared"] == true {
			declared = m["id"].(string)
		}
	}
	if declared == "" {
		t.Fatal("the list does not mark the declared webhook")
	}
	ops.PatchJSON("/api/v1/webhooks/"+declared, in).AssertConflict()
	ops.DeleteJSON("/api/v1/webhooks/" + declared).AssertConflict()
	ops.PostJSON("/api/v1/webhooks/"+declared+"/rotate", map[string]any{}).AssertConflict()
	ops.GetJSON("/api/v1/webhooks/" + declared + "/messages").AssertOK()

	ops.DeleteJSON("/api/v1/webhooks/" + id).AssertNoContent()
	ops.GetJSON("/api/v1/webhooks/" + id).AssertNotFound()

	// Changes through the API are versions by the token.
	versions, err := version.List(client.Context(), access.Webhooks, id)
	if err != nil || len(versions) < 3 || versions[0].ActorKind != access.Token {
		t.Fatalf("versions %v %v", versions, err)
	}
}
