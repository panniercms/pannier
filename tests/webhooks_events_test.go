package tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	hooklog "github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/webhooks"
)

// Webhooks' phase 3 events (ADR 0045): submission.* with values opt-in,
// sensitive answers never sent and erasure reaching undelivered messages
// (ADR 0034, phase 5); review.*, comment.*, mail.failed and
// schema.applied, each only to webhooks whose role may read what it is
// about. Receivers are httptest servers on loopback.

// tlsReceiver is an https:// receiver on loopback whose certificate the
// sender does not trust: every attempt fails with tls and the message
// stays pending, its body in the log, so a test can read what would have
// been sent to an https:// URL without reaching the internet.
func tlsReceiver(t *testing.T) string {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(srv.Close)
	return srv.URL
}

func bodyOf(t *testing.T, m hooklog.Message) map[string]any {
	t.Helper()
	if m.Body == nil {
		t.Fatalf("message %s has no body", m.ID)
	}
	var p testkit.Payload
	if err := json.Unmarshal([]byte(*m.Body), &p); err != nil {
		t.Fatal(err)
	}
	return p.Data
}

func TestWebhookSubmissionEvents(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, formSite(false))
	fields := contactFields()
	fields = append(fields, map[string]any{"_type": "form_text", "_key": "k-id", "name": "id_number", "label": "ID number", "sensitive": true})
	form := publishContact(t, api, map[string]any{"fields": fields})
	def, err := cms.Forms().Definition(client.Context(), form, "")
	if err != nil {
		t.Fatal(err)
	}

	crm, public := testkit.NewReceiver(t), testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "CRM", URL: crm.Srv.URL, Events: []string{"submission.*"}, ReadsAs: "admin", IncludeValues: true})
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Public", URL: public.Srv.URL, Events: []string{"submission.*"}})
	secure, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Leads", URL: tlsReceiver(t), Events: []string{"submission.created"}, ReadsAs: "admin", IncludeValues: true})
	thin, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Thin", URL: tlsReceiver(t), Events: []string{"submission.created"}, ReadsAs: "admin"})

	answers := validAnswers()
	answers["id_number"] = "AB-123456"
	sub := client.PostJSON("/api/v1/forms/contact/submissions", answers).AssertCreated().JSON[map[string]any]()["id"].(string)
	bot := validAnswers()
	bot[def.Honeypot] = "x"
	spam := client.WithIP("203.0.113.2").PostJSON("/api/v1/forms/contact/submissions", bot).AssertCreated().JSON[map[string]any]()["id"].(string)
	testkit.Deliver(t, client, cms)

	// Public may not read submissions: nothing, ever.
	if n := len(public.Requests()); n != 0 {
		t.Fatalf("the Public webhook got %d submission events", n)
	}
	// Spam sends nothing; the real one is thin over http://, without values.
	got := crm.Requests()
	if len(got) != 1 {
		t.Fatalf("CRM got %v, want one submission.created", testkit.EventTypes(t, crm))
	}
	p := got[0].Payload(t)
	if p.Type != "submission.created" || p.Actor["kind"] != "visitor" || p.Actor["id"] != nil || p.Changeset != nil {
		t.Fatalf("envelope %+v", p)
	}
	if p.Data["form_id"] != form || p.Data["form_slug"] != "contact" || p.Data["id"] != sub || p.Data["status"] != "new" || p.Data["form_version"] == nil {
		t.Fatalf("data %+v", p.Data)
	}
	if _, ok := p.Data["values"]; ok {
		t.Fatalf("values went to an http:// URL: %s", got[0].Body)
	}

	// To https://, with the opt-in: the values, never the sensitive one,
	// marked personal so the body goes once delivered.
	rows := messages(t, client, secure.ID)
	if len(rows) != 1 || !rows[0].Personal || rows[0].Status != hooklog.Pending {
		t.Fatalf("the https webhook's log %+v", rows)
	}
	values, _ := bodyOf(t, rows[0])["values"].(map[string]any)
	consent, _ := values["privacy"].(map[string]any)
	if values["name"] != "Ada" || values["email"] != "ada@example.com" || consent["given"] != true {
		t.Fatalf("values %+v", values)
	}
	if _, ok := values["id_number"]; ok || strings.Contains(*rows[0].Body, "AB-123456") {
		t.Fatalf("a sensitive answer was in a webhook's body: %s", *rows[0].Body)
	}
	// Without the opt-in, no values even over https://.
	if rows := messages(t, client, thin.ID); len(rows) != 1 || rows[0].Personal || bodyOf(t, rows[0])["values"] != nil {
		t.Fatalf("the thin webhook's log %+v", rows)
	}

	// An editor's change of status is submission.updated; releasing one
	// from spam is submission.created, since no receiver heard of it.
	s, editor := engine.Store(cms), principalOf(t, client, "api@example.com")
	ctx := client.Context()
	if _, err := s.SetSubmissionStatus(ctx, editor, store.SubmissionChange{Form: form, IDs: []string{sub}, Status: store.SubmissionRead}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSubmissionStatus(ctx, editor, store.SubmissionChange{Form: form, IDs: []string{spam}, Status: store.SubmissionNew}); err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)
	got = crm.Requests()
	if len(got) != 3 {
		t.Fatalf("CRM got %v", testkit.EventTypes(t, crm))
	}
	byID := map[string]testkit.Payload{}
	for _, r := range got[1:] {
		p := r.Payload(t)
		byID[p.Data["id"].(string)] = p
	}
	if u := byID[sub]; u.Type != "submission.updated" || u.Data["status"] != "read" || u.Data["previous_status"] != "new" || u.Actor["kind"] != "user" {
		t.Fatalf("status change %+v", u)
	}
	if r := byID[spam]; r.Type != "submission.created" || r.Data["previous_status"] != "spam" || r.Data["status"] != "new" {
		t.Fatalf("release from spam %+v", r)
	}

	// Erasing the person deletes the undelivered messages that carry their
	// values, and sends submission.deleted with the reason.
	if _, err := s.ErasePerson(ctx, editor, store.Erasure{IDs: []string{sub}, Note: "Ticket 42"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range messages(t, client, secure.ID) {
		if m.SubjectID == sub {
			t.Fatalf("an undelivered message about an erased submission is left: %+v", m)
		}
	}
	if _, err := s.DeleteSubmissions(ctx, editor, store.SubmissionChange{Form: form, IDs: []string{spam}}); err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)
	got = crm.Requests()
	if len(got) != 5 {
		t.Fatalf("CRM got %v", testkit.EventTypes(t, crm))
	}
	reasons := map[string]string{}
	for _, r := range got[3:] {
		p := r.Payload(t)
		if p.Type != "submission.deleted" {
			t.Fatalf("got %s", p.Type)
		}
		if _, ok := p.Data["values"]; ok {
			t.Fatal("a delete carried values")
		}
		reasons[p.Data["id"].(string)] = p.Data["reason"].(string)
	}
	if reasons[sub] != "erasure" || reasons[spam] != "manual" {
		t.Fatalf("reasons %v", reasons)
	}
}

func TestWebhookSubmissionValuesNeedTheRole(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, formSite(false))
	form := publishContact(t, api, nil)
	// A role that reads every collection but no submissions.
	client.Command("pannier:role editor --label Editor --allow articles=read").AssertSuccessful()
	rec := testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Editors", URL: rec.Srv.URL, Events: []string{"submission.*"}, ReadsAs: "editor", IncludeValues: true})
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 0 {
		t.Fatalf("a role without the form's submissions heard of one (%d)", n)
	}
	// Given read on this form's submissions, it hears of the next one.
	client.Command("pannier:role editor --allow articles=read --allow " + access.SubmissionsOf(form) + "=read").AssertSuccessful()
	client.WithIP("203.0.113.9").PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	testkit.Deliver(t, client, cms)
	if got := testkit.EventTypes(t, rec); len(got) != 1 || got[0] != "submission.created" {
		t.Fatalf("got %v", got)
	}
}

func TestWebhookReviewAndCommentEvents(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
	})
	makeRole(t, client, "author", "Author", map[string][]access.Action{
		access.AllCollections: {access.Read, access.Create, access.Update, access.Publish, access.Preview},
	})
	makeRole(t, client, "reviewer", "Reviewer", map[string][]access.Action{
		access.AllCollections: {access.Read, access.Update, access.Publish, access.Preview, access.Approve},
	})
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	ada, grace := makeUser(t, client, "ada@example.com", "Ada", "author"), makeUser(t, client, "grace@example.com", "Grace", "reviewer")
	author, reviewer := ada.Principal(), grace.Principal()
	s, ctx := engine.Store(cms), client.Context()
	if _, err := s.CreateWorkflow(ctx, system, editorial("articles")); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, author, "articles", map[string]any{"title": "Launch plan"})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)

	full, thin, public := testkit.NewReceiver(t), testkit.NewReceiver(t), testkit.NewReceiver(t)
	events := []string{"review.*", "comment.*"}
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Team chat", URL: full.Srv.URL, Events: events, ReadsAs: "reviewer", IncludeRecord: true})
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Thin", URL: thin.Srv.URL, Events: events, ReadsAs: "reviewer"})
	testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Public", URL: public.Srv.URL, Events: events})

	if _, err := s.MoveStage(ctx, author, "articles", id, store.MoveInput{Stage: "in_review"}); err != nil {
		t.Fatal(err)
	}
	thread, err := s.StartThread(ctx, author, "articles", id, store.CommentInput{Body: "Is the date right?", Path: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveThread(ctx, reviewer, "articles", id, thread.ID); err != nil {
		t.Fatal(err)
	}
	// A reply to a resolved thread opens it again.
	if _, err := s.Reply(ctx, author, "articles", id, thread.ID, store.CommentInput{Body: "One more thing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Review(ctx, reviewer, "articles", id, store.ReviewInput{Verdict: store.Approve}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, author, "articles", id, map[string]any{"title": "Launch plan, v2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Review(ctx, reviewer, "articles", id, store.ReviewInput{Verdict: store.RequestChanges, Body: "Check the figures"}); err != nil {
		t.Fatal(err)
	}
	testkit.Deliver(t, client, cms)

	// Public may not read reviews or comments, though it reads articles.
	if n := len(public.Requests()); n != 0 {
		t.Fatalf("the Public webhook got %v", testkit.EventTypes(t, public))
	}
	want := []string{"review.requested", "comment.created", "comment.resolved", "comment.reopened", "comment.created", "review.approved", "review.changes_requested"}
	if got := testkit.EventTypes(t, full); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	byType := map[string][]map[string]any{}
	for _, r := range full.Requests() {
		p := r.Payload(t)
		byType[p.Type] = append(byType[p.Type], p.Data)
	}
	if r := byType["review.requested"][0]; r["collection"] != "articles" || r["id"] != id || r["workflow"] != "editorial" || r["stage"] != "in_review" ||
		r["verdict"] != nil || r["review_id"] != nil || r["version"] != float64(1) {
		t.Fatalf("review.requested %+v", r)
	}
	if r := byType["review.approved"][0]; r["verdict"] != "approve" || r["approved"] != true || r["stage"] != "approved" {
		t.Fatalf("review.approved %+v", r)
	}
	if r := byType["review.changes_requested"][0]; r["verdict"] != "request_changes" || r["stage"] != "draft" || r["body"] != "Check the figures" || r["version"] != float64(2) {
		t.Fatalf("review.changes_requested %+v", r)
	}
	if c := byType["comment.created"][0]; c["thread_id"] != thread.ID || c["comment_id"] != thread.ID || c["path"] != "title" || c["body"] != "Is the date right?" {
		t.Fatalf("comment.created %+v", c)
	}
	if c := byType["comment.resolved"][0]; c["thread_id"] != thread.ID || c["body"] != nil {
		t.Fatalf("comment.resolved %+v", c)
	}
	// Without Include the record, no text of a comment or review.
	for _, r := range thin.Requests() {
		if data := r.Payload(t).Data; data["body"] != nil {
			t.Fatalf("a thin webhook got a body: %s", r.Body)
		}
	}
	if n := len(thin.Requests()); n != len(want) {
		t.Fatalf("thin got %d", n)
	}
}

func TestWebhookPhase3EventsAreOffered(t *testing.T) {
	for _, name := range []string{"submission.*", "review.*", "comment.*", "mail.*", "schema.*"} {
		if !slices.Contains(webhooks.Families, name) {
			t.Fatalf("%s is not offered", name)
		}
	}
	for _, name := range []string{"submission.created", "review.changes_requested", "comment.reopened", "mail.failed", "schema.applied"} {
		if !slices.Contains(webhooks.Events, name) || !slices.Contains(pannier.EventNames, name) {
			t.Fatalf("%s is not listed", name)
		}
	}
}
