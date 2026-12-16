package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
	"github.com/panniercms/pannier/webhook"
)

// Webhooks (ADR 0045, phase 1): the outbox in the write's transaction, the
// fan-out through the webhook's role, Standard Webhooks signatures, retries,
// Retry-After, 410, disabling, Send test, Redeliver, rotation, the size
// cap, the restore and address pauses, and the prune. Every receiver is an
// httptest server on loopback, which PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow
// lets the tests call; nothing reaches the internet.

func messages(t *testing.T, client *laraveltest.Client, webhookID string) []webhooks.Message {
	t.Helper()
	page, err := webhooks.Messages(client.Context(), webhooks.Query{WebhookID: webhookID})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func TestWebhookDeliversASignedEventThroughTheRole(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	client.Command("pannier:role public --allow articles=read --allow authors=read").AssertSuccessful()
	rec := testkit.NewReceiver(t)
	w, secret := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{
		Name: "Rebuild", URL: rec.Srv.URL + "/hook", Events: []string{"record.*"}, IncludeRecord: true,
	})
	if !strings.HasPrefix(secret, "whsec_") || w.ReadsAs != "public" || w.Status != webhooks.Enabled {
		t.Fatalf("created %+v with %q", w, secret)
	}

	author := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada", "email": "ada@example.com"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	// Nothing is sent inside the request: the delivery pass sends it.
	if len(rec.Requests()) != 0 {
		t.Fatal("a webhook was sent before the delivery pass")
	}
	testkit.Deliver(t, client, cms)
	got := rec.Requests()
	if len(got) != 1 {
		t.Fatalf("%d requests, want 1", len(got))
	}
	at := client.Now()
	if err := webhook.Verify(secret, got[0].Header, got[0].Body, at); err != nil {
		t.Fatalf("the receiver cannot verify: %v", err)
	}
	p := got[0].Payload(t)
	if p.Format != 1 || p.Type != "record.created" || p.Site != testkit.SiteURL || p.Actor["kind"] != "token" || p.Changeset == nil {
		t.Fatalf("envelope %+v", p)
	}
	if !strings.HasPrefix(string(got[0].Body), `{"format":1,"id":`) {
		t.Fatalf("keys out of order: %s", got[0].Body)
	}
	record, _ := p.Data["record"].(map[string]any)
	if p.Data["collection"] != "authors" || p.Data["id"] != author || record["name"] != "Ada" {
		t.Fatalf("data %+v", p.Data)
	}
	// The Public role never sees a private field: not in the record, not
	// in changed_fields.
	if _, ok := record["email"]; ok {
		t.Fatalf("a private field reached the receiver: %v", record)
	}
	for _, f := range p.Data["changed_fields"].([]any) {
		if f == "email" {
			t.Fatalf("changed_fields names a private field: %v", p.Data["changed_fields"])
		}
	}
	if h := got[0].Header; h.Get("Pannier-Event") != "record.created" || h.Get("Pannier-Webhook") != w.ID || h.Get("Pannier-Attempt") != "1" ||
		!strings.HasPrefix(h.Get("webhook-id"), "msg_") {
		t.Fatalf("headers %v", h)
	}

	// An update of the private field alone sends nothing: nothing the role
	// may see changed.
	api.PatchJSON("/api/v1/authors/"+author, map[string]any{"email": "lovelace@example.com"}).AssertOK()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 1 {
		t.Fatalf("%d requests after a private change, want still 1", n)
	}

	// A collection the role may not read sends nothing at all.
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	api.PatchJSON("/api/v1/authors/"+author, map[string]any{"name": "Ada Lovelace"}).AssertOK()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 1 {
		t.Fatalf("%d requests about an unreadable collection, want still 1", n)
	}
	if rows := messages(t, client, w.ID); len(rows) != 1 || rows[0].Status != webhooks.Delivered {
		t.Fatalf("log %+v", rows)
	}
	// The outbox is empty in steady state.
	client.AssertDatabaseCount(webhooks.EventsTable, 0)
}

func TestWebhookDraftsNeedTheOptInAndPreview(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	client.Command("pannier:role public --allow pages=read").AssertSuccessful()
	client.Command("pannier:role previewer --label Previewer --allow pages=read,preview").AssertSuccessful()
	public, editors := testkit.NewReceiver(t), testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Site", URL: public.Srv.URL, Events: []string{"record.*"}, IncludeRecord: true})
	testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Drafts", URL: editors.Srv.URL, Events: []string{"record.*"}, ReadsAs: "previewer", IncludeDrafts: true, IncludeRecord: true})

	page := api.PostJSON("/api/v1/pages", map[string]any{"title": "Secret plan", "notes": "internal"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	testkit.Deliver(t, client, cms)
	if n := len(public.Requests()); n != 0 {
		t.Fatalf("the Public webhook heard of a draft (%d requests)", n)
	}
	if got := editors.Requests(); len(got) != 1 || got[0].Payload(t).Type != "record.created" {
		t.Fatalf("the drafts webhook got %d requests", len(got))
	}

	api.PostJSON("/api/v1/pages/"+page+"/publish", map[string]any{}).AssertOK()
	testkit.Deliver(t, client, cms)
	got := public.Requests()
	if len(got) != 1 {
		t.Fatalf("publish: %d requests", len(got))
	}
	p := got[0].Payload(t)
	record := p.Data["record"].(map[string]any)
	if p.Type != "record.published" || record["title"] != "Secret plan" {
		t.Fatalf("publish payload %+v", p)
	}
	if _, ok := record["notes"]; ok {
		t.Fatal("the published copy for Public holds a private field")
	}
	// A role that may read only its own records reaches nothing: a webhook
	// owns nothing. (Public may not read articles here.)
	client.Command("pannier:role own --label Own --allow articles=read:own").AssertSuccessful()
	own := testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Own", URL: own.Srv.URL, Events: []string{"record.*"}, ReadsAs: "own"})
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Mine"}).AssertCreated()
	api.PostJSON("/api/v1/pages/"+page+"/unpublish", map[string]any{}).AssertOK()
	testkit.Deliver(t, client, cms)
	if n := len(own.Requests()); n != 1 {
		t.Fatalf("the own-records role got %d requests, want only the page's unpublish, which Public may read", n)
	}
	if p := own.Requests()[0].Payload(t); p.Type != "record.unpublished" {
		t.Fatalf("the own-records role heard of %s", p.Type)
	}
	if n := len(public.Requests()); n != 2 {
		t.Fatalf("unpublish: Public got %d requests, want 2", n)
	}
}

func TestWebhookOutboxFollowsTheTransaction(t *testing.T) {
	refuse := false
	client, cms, api := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		cfg.Hooks = []pannier.Hook{{Collection: "articles", BeforeCommit: func(context.Context, store.Event) error {
			if refuse {
				return errors.New("refused after the write")
			}
			return nil
		}}}
	})
	rec := testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "All", URL: rec.Srv.URL, Events: []string{"record.*"}, ReadsAs: "admin"})
	refuse = true
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Rolled back"}).AssertStatus(http.StatusInternalServerError)
	client.AssertDatabaseCount(webhooks.EventsTable, 0)

	// Muted writes (seeders, imports) write no outbox row either.
	refuse = false
	if _, err := cms.System("Seeder").Collection("articles").Create(event.Muted(client.Context()), map[string]any{"title": "Seeded"}); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseCount(webhooks.EventsTable, 0)
	// An unmuted one does.
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Kept"}).AssertCreated()
	client.AssertDatabaseCount(webhooks.EventsTable, 1)
}

func TestWebhookRetriesAndDisables(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	rec := testkit.NewReceiver(t)
	rec.AnswerWith(func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) })
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Down", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	client.Command("pannier:user manager@example.com --role admin --password long-enough-password").AssertSuccessful()
	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	rows := messages(t, client, w.ID)
	if len(rows) != 1 || rows[0].Status != webhooks.Pending || rows[0].Attempts != 1 || rows[0].LastError != webhooks.Err5xx || rows[0].NextAttemptAt == nil {
		t.Fatalf("after the first attempt %+v", rows)
	}
	// Nothing is due before the next attempt's time.
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 1 {
		t.Fatalf("%d requests before the retry was due", n)
	}
	// Every retry keeps the webhook-id; after nine attempts it fails for
	// good, and the first such failure tells the managers.
	for i := 0; i < 12 && messages(t, client, w.ID)[0].Status == webhooks.Pending; i++ {
		client.Travel(25 * time.Hour)
		testkit.Deliver(t, client, cms)
	}
	got := rec.Requests()
	if len(got) != webhooks.MaxAttempts {
		t.Fatalf("%d attempts, want %d", len(got), webhooks.MaxAttempts)
	}
	for _, r := range got {
		if r.Header.Get("webhook-id") != got[0].Header.Get("webhook-id") {
			t.Fatal("a retry changed the webhook-id")
		}
	}
	if got[8].Header.Get("Pannier-Attempt") != "9" {
		t.Fatalf("last attempt header %q", got[8].Header.Get("Pannier-Attempt"))
	}
	if rows = messages(t, client, w.ID); rows[0].Status != webhooks.FailedStatus {
		t.Fatalf("after nine attempts %+v", rows[0])
	}
	attempts, _ := webhooks.Attempts(client.Context(), rows[0].ID)
	if len(attempts) != webhooks.MaxAttempts || attempts[0].StatusCode == nil || *attempts[0].StatusCode != 500 {
		t.Fatalf("attempts %+v", attempts)
	}
	// Over 72 hours without a success, the webhook is off, with a
	// notification.
	after, _ := cms.System("Tests").Webhooks().Get(client.Context(), w.ID)
	if after.Status != webhooks.Disabled || after.Reason != webhooks.ReasonFailing {
		t.Fatalf("status %s (%s), want disabled for failing", after.Status, after.Reason)
	}
	client.AssertDatabaseHas(notifications.Table, db.Values{"kind": notifications.WebhookDisabled})
	client.AssertDatabaseHas("pannier_audit", db.Values{"event": "webhook.disabled"})

	// A disabled webhook hears nothing new; resuming with Discard drops
	// what waited.
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Two"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != webhooks.MaxAttempts {
		t.Fatalf("a disabled webhook was called (%d)", n)
	}
	if _, err := cms.System("Tests").Webhooks().Resume(client.Context(), w.ID, true); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas("pannier_audit", db.Values{"event": "webhook.enabled"})
}

func TestWebhookGoneAndRetryAfter(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	busy := testkit.NewReceiver(t)
	busy.AnswerWith(func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	gone := testkit.NewReceiver(t)
	gone.AnswerWith(func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusGone) })
	wb, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Busy", URL: busy.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	wg, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Gone", URL: gone.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)

	if g, _ := cms.System("Tests").Webhooks().Get(client.Context(), wg.ID); g.Status != webhooks.Disabled || g.Reason != webhooks.ReasonGone {
		t.Fatalf("after a 410: %s (%s)", g.Status, g.Reason)
	}
	rows := messages(t, client, wb.ID)
	if rows[0].NextAttemptAt == nil || rows[0].NextAttemptAt.Sub(client.Now()) < 59*time.Minute {
		t.Fatalf("Retry-After was not honoured: next %v, now %v", rows[0].NextAttemptAt, client.Now())
	}
	client.Travel(30 * time.Minute)
	testkit.Deliver(t, client, cms)
	if n := len(busy.Requests()); n != 1 {
		t.Fatalf("retried before Retry-After (%d)", n)
	}
	client.Travel(31 * time.Minute)
	testkit.Deliver(t, client, cms)
	if rows = messages(t, client, wb.ID); rows[0].Status != webhooks.Delivered {
		t.Fatalf("after Retry-After %+v", rows[0])
	}
}

func TestWebhookTestRedeliverAndRotate(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	rec := testkit.NewReceiver(t)
	hooks := cms.System("Tests").Webhooks()
	w, secret := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "CDN", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	result, err := hooks.Test(client.Context(), w.ID)
	if err != nil || !result.Delivered || result.Status != http.StatusNoContent {
		t.Fatalf("test %+v %v", result, err)
	}
	got := rec.Requests()
	if p := got[0].Payload(t); p.Type != "webhook.test" || webhook.Verify(secret, got[0].Header, got[0].Body, client.Now()) != nil {
		t.Fatalf("test payload %+v", p)
	}
	client.AssertDatabaseHas("pannier_audit", db.Values{"event": "webhook.test_sent"})

	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	var delivered webhooks.Message
	for _, m := range messages(t, client, w.ID) {
		if m.Type == "record.created" {
			delivered = m
		}
	}
	if delivered.Status != webhooks.Delivered {
		t.Fatalf("message %+v", delivered)
	}
	// Redeliver: the same id and body, signed afresh.
	client.Travel(time.Hour)
	if r, err := hooks.Redeliver(client.Context(), delivered.ID); err != nil || !r.Delivered {
		t.Fatalf("redeliver %+v %v", r, err)
	}
	got = rec.Requests()
	last, first := got[len(got)-1], got[1]
	if last.Header.Get("webhook-id") != delivered.ID || string(last.Body) != string(first.Body) ||
		last.Header.Get("webhook-timestamp") == first.Header.Get("webhook-timestamp") {
		t.Fatal("Redeliver did not send the same message signed afresh")
	}

	// Rotation: both secrets sign during the overlap, then only the new.
	fresh, err := hooks.RotateSecret(client.Context(), w.ID, time.Hour)
	if err != nil || fresh == secret {
		t.Fatalf("rotate %v", err)
	}
	if _, err := hooks.Test(client.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	got = rec.Requests()
	last = got[len(got)-1]
	if len(strings.Fields(last.Header.Get("webhook-signature"))) != 2 ||
		webhook.Verify(secret, last.Header, last.Body, client.Now()) != nil || webhook.Verify(fresh, last.Header, last.Body, client.Now()) != nil {
		t.Fatalf("during the overlap: %q", last.Header.Get("webhook-signature"))
	}
	client.Travel(2 * time.Hour)
	if _, err := hooks.Test(client.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	got = rec.Requests()
	last = got[len(got)-1]
	if webhook.Verify(secret, last.Header, last.Body, client.Now()) == nil || webhook.Verify(fresh, last.Header, last.Body, client.Now()) != nil {
		t.Fatal("the old secret still signs after the overlap")
	}
	// Versions never hold a secret.
	versions, err := version.List(client.Context(), access.Webhooks, w.ID)
	if err != nil || len(versions) < 2 {
		t.Fatalf("versions %v %v", versions, err)
	}
	for _, v := range versions {
		raw, _ := json.Marshal(v.Snapshot)
		if strings.Contains(string(raw), "whsec_") || !strings.Contains(string(raw), `"secret":{"set":true}`) {
			t.Fatalf("a version holds %s", raw)
		}
	}
}

func TestWebhookPermissionsAndValidation(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, nil)
	client.Command("pannier:role hooks --label Hooks --allow *=read,create,update --allow @webhooks=read,update").AssertSuccessful()
	client.Command("pannier:user hooks@example.com --role hooks --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user editor@example.com --role editor --password long-enough-password").AssertSuccessful()
	u, err := cms.System("Tests").Webhooks().List(client.Context())
	if err != nil || len(u) != 0 {
		t.Fatalf("list %v %v", u, err)
	}
	editor := principalOf(t, client, "editor@example.com")
	// * does not cover @webhooks.
	if _, _, err := cms.As(editor).Webhooks().Create(client.Context(), pannier.WebhookInput{Name: "X", URL: "https://example.com", Events: []string{"record.*"}}); !isDenied(err) {
		t.Fatalf("an editor created a webhook: %v", err)
	}
	hooks := cms.As(principalOf(t, client, "hooks@example.com")).Webhooks()
	// The role ceiling: no role stronger than one's own.
	_, _, err = hooks.Create(client.Context(), pannier.WebhookInput{Name: "X", URL: "https://example.com", Events: []string{"record.*"}, ReadsAs: "admin"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || len(invalid.Errors.Messages("reads_as")) == 0 {
		t.Fatalf("an admin role was chosen: %v", err)
	}
	for name, in := range map[string]pannier.WebhookInput{
		"*":           {Name: "X", URL: "https://example.com", Events: []string{"*"}},
		"no events":   {Name: "X", URL: "https://example.com"},
		"credentials": {Name: "X", URL: "https://user:pw@example.com", Events: []string{"record.*"}},
		"reserved":    {Name: "X", URL: "https://example.com", Events: []string{"record.*"}, Headers: []pannier.WebhookHeader{{Name: "webhook-signature", Value: "x"}}},
		"concurrency": {Name: "X", URL: "https://example.com", Events: []string{"record.*"}, Concurrency: 9},
		"metadata":    {Name: "X", URL: "http://169.254.169.254/", Events: []string{"record.*"}},
	} {
		if _, _, err := hooks.Create(client.Context(), in); !errors.As(err, &invalid) {
			t.Errorf("%s: %v, want a validation error", name, err)
		}
	}
	w, _, err := hooks.Create(client.Context(), pannier.WebhookInput{Name: "Ok", URL: "https://example.com/h", Events: []string{"record.published", "media.*"},
		Headers: []pannier.WebhookHeader{{Name: "Authorization", Value: "Bearer token"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Headers) != 1 || w.Headers[0] != "Authorization" {
		t.Fatalf("headers %v", w.Headers)
	}
	// An empty value keeps the saved one.
	w, err = hooks.Update(client.Context(), w.ID, pannier.WebhookInput{Name: "Ok", URL: "https://example.com/h", Events: []string{"record.published"},
		Headers: []pannier.WebhookHeader{{Name: "Authorization"}}})
	if err != nil {
		t.Fatal(err)
	}
	full, _ := webhooks.Find(client.Context(), w.ID)
	if values, _ := full.HeaderValues(client.Context()); values["Authorization"] != "Bearer token" {
		t.Fatalf("header values %v", values)
	}
}

func TestWebhookLogPrune(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	rec := testkit.NewReceiver(t)
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Log", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	client.Travel(31 * 24 * time.Hour)
	client.Command("pannier:webhooks prune").AssertSuccessful()
	if rows := messages(t, client, w.ID); len(rows) != 0 {
		t.Fatalf("%d messages after the prune", len(rows))
	}
	client.AssertDatabaseHas("pannier_audit", db.Values{"event": "webhooks.pruned"})
}

// principalOf is the principal of the user with this email.
func principalOf(t *testing.T, client *laraveltest.Client, email string) access.Principal {
	t.Helper()
	u, err := accounts.FindUserByEmail(client.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return u.Principal()
}
