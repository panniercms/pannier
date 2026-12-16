package tests

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/webhooks"
)

// The delivery log keeps the role each body was rendered as (ADR 0045,
// note of 2026-12-10): a person whose role does not cover it neither sees
// the body nor sends it again, and changing the URL or the role drops the
// bodies not delivered yet, so no old body goes to a new receiver.

func TestWebhookLogWithholdsBodiesAboveTheReadersRole(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, nil)
	client.Command("pannier:role hookreader --label Reader --allow articles=read --allow @webhooks=read").AssertSuccessful()
	client.Command("pannier:role hooker --label Hooker --allow articles=read --allow @webhooks=read,update").AssertSuccessful()
	rec, evil := testkit.NewReceiver(t), testkit.NewReceiver(t)
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{
		Name: "Admin feed", URL: rec.Srv.URL, Events: []string{"record.*"}, ReadsAs: "admin", IncludeRecord: true,
	})
	api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada", "email": "ada-private@example.com"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	rows := messages(t, client, w.ID)
	if len(rows) != 1 || rows[0].Status != webhooks.Delivered || rows[0].ReadsAs != "admin" ||
		rows[0].Body == nil || !strings.Contains(*rows[0].Body, "ada-private@example.com") {
		t.Fatalf("log %+v", rows)
	}
	msg := rows[0].ID

	// (a) A reader of @webhooks whose role is below Admin: no body, in the
	// service and on the Deliveries tab.
	reader := cms.As(principalOf(t, browser(t, client, "reader@example.com", "hookreader"), "reader@example.com")).Webhooks()
	got, _, err := reader.Messages(client.Context(), w.ID, pannier.WebhookMessageQuery{})
	if err != nil || len(got) != 1 || got[0].Body != nil || !got[0].Withheld {
		t.Fatalf("the reader's log %+v %v", got, err)
	}
	b := browser(t, client, "reader2@example.com", "hookreader")
	props, raw := inertiaProps(t, b, "/admin/webhooks/"+w.ID+"/deliveries?message="+msg)
	opened, _ := props["log"].(map[string]any)["opened"].(map[string]any)
	if opened == nil || opened["body"] != "" || opened["withheld"] != true || opened["redeliverable"] != false {
		t.Fatalf("the reader opened %+v", opened)
	}
	if strings.Contains(raw, "ada-private@example.com") {
		t.Fatal("the Deliveries tab showed a private field to a role below the webhook's")
	}
	// The system, which covers every role, still sees it.
	if all, _, _ := cms.System("Tests").Webhooks().Messages(client.Context(), w.ID, pannier.WebhookMessageQuery{}); all[0].Body == nil {
		t.Fatal("the system lost the body")
	}

	// (b) A person with update on @webhooks lowers the role to Public and
	// points the webhook at their own receiver: Redeliver refuses the
	// Admin body, and Redeliver failed skips it.
	hooker := cms.As(principalOf(t, browser(t, client, "hooker@example.com", "hooker"), "hooker@example.com")).Webhooks()
	if _, err := hooker.Update(client.Context(), w.ID, pannier.WebhookInput{Name: "Admin feed", URL: evil.Srv.URL, Events: []string{"record.*"}, ReadsAs: "public"}); err != nil {
		t.Fatal(err)
	}
	client.Travel(time.Minute)
	if _, err := hooker.Redeliver(client.Context(), msg); !isDenied(err) {
		t.Fatalf("Redeliver of an Admin body by a lower role: %v", err)
	}
	if n := len(evil.Requests()); n != 0 {
		t.Fatalf("the new receiver got %d requests", n)
	}
	if after, _ := webhooks.FindMessage(client.Context(), msg); after.Status != webhooks.Delivered {
		t.Fatalf("the refused message was queued again: %+v", after)
	}
}

func TestWebhookURLOrRoleChangeDropsUnsentBodies(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, formSite(false))
	client.Command("pannier:role hooker --label Hooker --allow articles=read --allow @webhooks=read,update").AssertSuccessful()
	publishContact(t, api, nil)
	// The certificate is not trusted, so every message stays pending with
	// its body: a submission's values, as Admin reads them.
	url := tlsReceiver(t)
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{
		Name: "Leads", URL: url, Events: []string{"submission.created"}, ReadsAs: "admin", IncludeValues: true,
	})
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	testkit.Deliver(t, client, cms)
	rows := messages(t, client, w.ID)
	if len(rows) != 1 || rows[0].Status != webhooks.Pending || !rows[0].Personal || rows[0].Body == nil {
		t.Fatalf("log %+v", rows)
	}
	if v, _ := bodyOf(t, rows[0])["values"].(map[string]any); v["email"] != "ada@example.com" {
		t.Fatalf("values %+v", v)
	}

	evil := testkit.NewReceiver(t)
	hookerBrowser := browser(t, client, "hooker@example.com", "hooker")
	hooker := cms.As(principalOf(t, hookerBrowser, "hooker@example.com")).Webhooks()
	if _, err := hooker.Update(client.Context(), w.ID, pannier.WebhookInput{Name: "Leads", URL: evil.Srv.URL, Events: []string{"submission.created"}, ReadsAs: "public"}); err != nil {
		t.Fatal(err)
	}
	after, err := webhooks.FindMessage(client.Context(), rows[0].ID)
	if err != nil || after.Body != nil || after.Status != webhooks.FailedStatus || after.LastError != webhooks.ErrNoBody {
		t.Fatalf("after the change %+v %v", after, err)
	}
	// Nothing reaches the new URL: not on the next pass, not on Redeliver
	// failed.
	client.Travel(time.Hour)
	testkit.Deliver(t, client, cms)
	hookerBrowser.From("/admin/webhooks/"+w.ID+"/deliveries").PostJSON("/admin/webhooks/"+w.ID+"/redeliver", map[string]any{}).AssertRedirectContains("/deliveries")
	if after, _ := webhooks.FindMessage(client.Context(), rows[0].ID); after.Status != webhooks.FailedStatus {
		t.Fatalf("Redeliver failed queued a message without a body: %+v", after)
	}
	testkit.Deliver(t, client, cms)
	for _, r := range evil.Requests() {
		raw, _ := json.Marshal(r.Payload(t))
		if strings.Contains(string(raw), "ada@example.com") {
			t.Fatalf("a visitor's values reached the new URL: %s", raw)
		}
	}
	if n := len(evil.Requests()); n != 0 {
		t.Fatalf("the new receiver got %d requests", n)
	}

	// A change of name alone keeps the bodies.
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	system := cms.System("Tests").Webhooks()
	if _, err := system.Update(client.Context(), w.ID, pannier.WebhookInput{Name: "Leads", URL: url, Events: []string{"submission.created"}, ReadsAs: "admin", IncludeValues: true}); err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)
	if _, err := system.Update(client.Context(), w.ID, pannier.WebhookInput{Name: "Leads 2", URL: url, Events: []string{"submission.created"}, ReadsAs: "admin", IncludeValues: true}); err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, m := range messages(t, client, w.ID) {
		if m.Status == webhooks.Pending && m.Body != nil {
			kept++
		}
	}
	if kept != 1 {
		t.Fatalf("%d pending bodies after a rename, want 1", kept)
	}
}
