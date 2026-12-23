package pannier_test

import (
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	hooklog "github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/webhooks"
)

// The webhook tests that need the hooks in export_test.go: what
// pannier:restore does to webhooks, and the mail.failed and schema.applied
// events that the email log and pannier:migrate raise. The other webhook
// tests are in tests/.

func TestWebhookMailFailedAndSchemaApplied(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, nil)
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	admin, public := testkit.NewReceiver(t), testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Ops", URL: admin.Srv.URL, Events: []string{"mail.*", "schema.*"}, ReadsAs: "admin"})
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Site", URL: public.Srv.URL, Events: []string{"mail.failed", "schema.applied"}})
	ctx := client.Context()

	// A try that will be retried, and the test email, send nothing.
	for _, c := range []struct {
		mailable string
		final    bool
	}{{"pannier.SubmissionNotification", false}, {"pannier.TestEmail", true}, {"pannier.SubmissionNotification", true}} {
		if err := cms.OutboxMailFailed(ctx, "0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44", c.mailable, "refused", c.final); err != nil {
			t.Fatal(err)
		}
	}
	if err := cms.RecordSchemaApplied(ctx, store.PlanCollections{Added: []string{"articles"}, Changed: []string{"pages"}, Removed: []string{"old_notes"}}); err != nil {
		t.Fatal(err)
	}
	// A run that changed only collections Public may not read.
	if err := cms.RecordSchemaApplied(ctx, store.PlanCollections{Changed: []string{"pages"}}); err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)

	if got := testkit.EventTypes(t, admin); !slices.Equal(got, []string{"mail.failed", "schema.applied", "schema.applied"}) {
		t.Fatalf("admin got %v", got)
	}
	mail := admin.Requests()[0].Payload(t)
	if mail.Data["mailable"] != "pannier.SubmissionNotification" || mail.Data["reason"] != "refused" || mail.Data["id"] == nil || mail.Actor["kind"] != "system" {
		t.Fatalf("mail.failed %+v", mail)
	}
	if body := string(admin.Requests()[0].Body); len(mail.Data) != 3 {
		t.Fatalf("mail.failed holds more than its ID, mailable and reason: %s", body)
	}
	schemaAll := admin.Requests()[1].Payload(t).Data
	if !slices.Equal(testkit.HookStrings(schemaAll["added"]), []string{"articles"}) || !slices.Equal(testkit.HookStrings(schemaAll["removed"]), []string{"old_notes"}) {
		t.Fatalf("schema.applied for admin %+v", schemaAll)
	}
	// Public reads articles only: no mail, and only what it may read of the
	// schema; nothing at all for a run it may not read.
	if got := testkit.EventTypes(t, public); !slices.Equal(got, []string{"schema.applied"}) {
		t.Fatalf("Public got %v", got)
	}
	d := public.Requests()[0].Payload(t).Data
	if !slices.Equal(testkit.HookStrings(d["added"]), []string{"articles"}) || len(testkit.HookStrings(d["changed"])) != 0 || len(testkit.HookStrings(d["removed"])) != 0 {
		t.Fatalf("schema.applied for Public %+v", d)
	}
}

func TestWebhookSizeCapAndAddressPause(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, func(cfg *pannier.Config) { cfg.Webhooks.MaxBodySize = 900 })
	rec := testkit.NewReceiver(t)
	w, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Big", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin", IncludeRecord: true})
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Big", "meta": map[string]any{"text": strings.Repeat("long ", 300)}}).AssertCreated()
	testkit.Deliver(t, client, cms)
	got := rec.Requests()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	p := got[0].Payload(t)
	if p.Data["record"] != nil || p.Data["record_omitted"] != "too_large" {
		t.Fatalf("data %+v", p.Data)
	}

	// The database moved to another address: the webhook pauses instead of
	// calling the old site's receiver.
	if _, err := db.Table(hooklog.Table).WhereEq("id", w.ID).Update(client.Context(), db.Values{"site_url": "https://production.example"}); err != nil {
		t.Fatal(err)
	}
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Two"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 1 {
		t.Fatalf("a moved site called the receiver (%d)", n)
	}
	after, _ := hooklog.Find(client.Context(), w.ID)
	if after.Status != hooklog.Paused || after.Reason != hooklog.ReasonAddressChanged || after.ReasonData["old"] != "https://production.example" {
		t.Fatalf("after the move %+v", after)
	}

	// After a restore every webhook is paused and the log is empty.
	if _, err := cms.System("Tests").Webhooks().Resume(client.Context(), w.ID, false); err != nil {
		t.Fatal(err)
	}
	paused, err := pannier.PauseWebhooksAfterRestore(client.Context())
	if err != nil || paused != 1 {
		t.Fatalf("paused %d %v", paused, err)
	}
	client.AssertDatabaseCount(hooklog.MessagesTable, 0)
	if after, _ = hooklog.Find(client.Context(), w.ID); after.Reason != hooklog.ReasonRestored {
		t.Fatalf("after a restore %+v", after)
	}
}
