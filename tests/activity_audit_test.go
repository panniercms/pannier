package tests

import (
	"slices"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/webhooks"
)

// These tests cover what an audit of every action against Activity found
// (2026-12-16): events missing from it, changes told twice or vaguely,
// and the scopes of the events added.

// activity returns the log as p sees it, newest first.
func activity(t *testing.T, client *laraveltest.Client, p access.Principal, q store.LogQuery) []store.LogEntry {
	t.Helper()
	q.Limit = 500
	page, err := cmsStore(t, client).Log(client.Context(), p, q)
	if err != nil {
		t.Fatal(err)
	}
	return page.Data
}

// person makes a user with role and returns them as a principal.
func person(t *testing.T, client *laraveltest.Client, email, role string) access.Principal {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password long-enough-password").AssertSuccessful()
	return principalOf(t, client, email)
}

func named(entries []store.LogEntry, event string) []store.LogEntry {
	var out []store.LogEntry
	for _, e := range entries {
		if e.Event == event {
			out = append(out, e)
		}
	}
	return out
}

func TestAScheduleCarriedOutOrFailedSaysSo(t *testing.T) {
	client := newDraftsClient(t)
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	system := access.SystemPrincipal("Tests")
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Launch"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertSuccessful()

	// The schedule's version says it was carried out, on the same line as
	// the publish it made, which heads it.
	log := activity(t, client, system, store.LogQuery{SubjectID: id})
	if len(log) < 2 || log[0].Event != "record.published" || log[1].Event != "schedule.deleted" {
		t.Fatalf("log %+v", log)
	}
	if log[1].Data[store.CarriedOutKey] != "publish" || log[1].ChangesetID != log[0].ChangesetID {
		t.Fatalf("the schedule's entry %+v, the publish's changeset %s", log[1], log[0].ChangesetID)
	}

	// A schedule that fails is found by "Failed only".
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Launch, edited"}).AssertOK()
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()
	client.Command("pannier:role editor --allow *=read,create,update,delete,preview").AssertSuccessful()
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertFailed()
	failed := activity(t, client, system, store.LogQuery{FailedOnly: true})
	if len(failed) != 1 || failed[0].Event != "schedule.updated" || failed[0].SubjectID != id {
		t.Fatalf("failed only: %+v", failed)
	}
	if sc, _ := failed[0].Data["publish"].(map[string]any); sc["error"] == nil {
		t.Fatalf("the failure's data %+v", failed[0].Data)
	}
	// The schedule set again, without a failure, is not one.
	if n := len(activity(t, client, system, store.LogQuery{FailedOnly: true, Events: []string{"record.*"}})); n != 0 {
		t.Fatalf("failed only, records: %d entries", n)
	}
}

func TestAWebhookChangeShowsOnceAndItsEventsToTheAuditLog(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, nil)
	rec := testkit.NewReceiver(t)
	hooks := cms.System("Tests").Webhooks()
	w, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "CDN", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	if _, err := hooks.RotateSecret(client.Context(), w.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	// Ending the previous secret early, in the admin.
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.From("/admin/webhooks/" + w.ID).Delete("/admin/webhooks/" + w.ID + "/previous-secret").AssertRedirect("/admin/webhooks/" + w.ID)
	if _, err := hooks.Test(client.Context(), w.ID); err != nil {
		t.Fatal(err)
	}

	// Who reads the webhooks and the audit log: each change once, as its
	// version; the test, which changes nothing, as its event.
	everything := activity(t, client, access.SystemPrincipal("Tests"), store.LogQuery{Subject: access.Webhooks})
	if n := len(named(everything, audit.WebhookSecretRotated)); n != 0 {
		t.Fatalf("%d webhook.secret_rotated events beside their versions", n)
	}
	var changed [][]string
	for _, e := range named(everything, "webhook.updated") {
		changed = append(changed, e.Changed)
	}
	if len(changed) != 2 || !slices.Equal(changed[0], []string{"previous_secret"}) || !slices.Equal(changed[1], []string{"secret"}) {
		t.Fatalf("webhook versions changed %v", changed)
	}
	if tests := named(everything, audit.WebhookTestSent); len(tests) != 1 || tests[0].Title != "CDN" {
		t.Fatalf("webhook.test_sent %+v", tests)
	}

	// Who reads the audit log but not the webhooks: the events.
	client.Command("pannier:role auditor --label Auditor --allow @audit=read").AssertSuccessful()
	auditor := person(t, client, "audrey@example.com", "auditor")
	seen := activity(t, client, auditor, store.LogQuery{Subject: access.Webhooks})
	if n := len(named(seen, audit.WebhookSecretRotated)); n != 2 {
		t.Fatalf("the auditor sees %d rotations, want 2: %+v", n, seen)
	}
	if n := len(named(seen, "webhook.updated")); n != 0 {
		t.Fatalf("the auditor sees %d webhook versions", n)
	}
}

func TestSubmissionEventsFollowTheFormsPermissions(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	contact := publishContact(t, api, nil)
	other := api.PostJSON("/api/v1/forms", map[string]any{
		"title": "Jobs", "fields": contactFields(), "confirmation_message": doc("Thanks."), "_publish": true,
	}).AssertCreated().JSON[map[string]any]()["id"].(string)
	s := cmsStore(t, client)
	admin := principalOf(t, client, "ada@example.com")
	for _, form := range []string{contact, other} {
		if err := s.RecordSubmissionRead(client.Context(), admin, store.AuditSubmissionListed, form, ""); err != nil {
			t.Fatal(err)
		}
	}

	// Full access sees both, named by their forms.
	all := named(activity(t, client, admin, store.LogQuery{Groups: []string{"submissions"}}), audit.SubmissionListed)
	if len(all) != 2 || all[0].Title != "Jobs" || all[1].Title != "Contact" {
		t.Fatalf("full access sees %+v", all)
	}

	// The audit log alone does not show anyone's submissions' events.
	client.Command("pannier:role auditor --label Auditor --allow @audit=read").AssertSuccessful()
	auditor := person(t, client, "audrey@example.com", "auditor")
	if seen := named(activity(t, client, auditor, store.LogQuery{}), audit.SubmissionListed); len(seen) != 0 {
		t.Fatalf("the audit log alone shows %+v", seen)
	}
	// With one form's submissions, that form's.
	client.Command("pannier:role auditor --label Auditor --allow @audit=read --allow " + access.SubmissionsOf(contact) + "=read").AssertSuccessful()
	seen := named(activity(t, client, auditor, store.LogQuery{}), audit.SubmissionListed)
	if len(seen) != 1 || seen[0].SubjectID != contact {
		t.Fatalf("with one form's submissions: %+v", seen)
	}
	// The submissions alone, without the audit log, show none.
	client.Command("pannier:role reader --label Reader --allow @submissions=read").AssertSuccessful()
	reader := person(t, client, "rex@example.com", "reader")
	if s.LogScope(client.Context(), reader).SeesSubmissions() {
		t.Fatal("submissions without the audit log see their events")
	}
}

func TestTokenRotationsAreFoundByTheirEventName(t *testing.T) {
	client := newClient(t)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	ada, err := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := accounts.CreateToken(client.Context(), ada.Principal(), ada, accounts.TokenInput{Name: "Deploy", Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.RotateToken(client.Context(), ada.Principal(), token.ID, accounts.Rotation{}); err != nil {
		t.Fatal(err)
	}
	got := admin.GetJSON("/api/v1/audit?event=token.updated").AssertOK().JSON[map[string]any]()["data"].([]any)
	if len(got) != 1 || got[0].(map[string]any)["subject_id"] != token.ID {
		t.Fatalf("event=token.updated returns %v", got)
	}
}
