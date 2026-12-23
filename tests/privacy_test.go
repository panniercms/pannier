package tests

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// Privacy and confirmations (ADR 0034, phase 2): Find a person with its
// export and erasure, sensitive fields, confirmations to the sender and
// the Submissions tool.

// newsletterFields are a second form's questions: one email field.
func newsletterFields() []any {
	return []any{
		map[string]any{"_type": "form_email", "_key": "k-addr", "name": "address", "label": "Your email", "required": true},
	}
}

func TestFindExportAndEraseAPerson(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	contact := publishContact(t, api, nil)
	news := api.PostJSON("/api/v1/forms", map[string]any{"title": "Newsletter", "fields": newsletterFields(), "_publish": true}).
		AssertCreated().JSON[map[string]any]()["id"].(string)

	mine := client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"].(string)
	signup := client.PostJSON("/api/v1/forms/newsletter/submissions", map[string]any{"address": "Ada@Example.com"}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	// Someone else who mentions the address: found apart, never chosen
	// for them.
	other := validAnswers()
	other["name"], other["email"], other["message"] = "Bob", "bob@example.com", "Please write to ada@example.com too"
	mention := client.WithIP("203.0.113.5").PostJSON("/api/v1/forms/contact/submissions", other).AssertCreated().JSON[map[string]any]()["id"].(string)

	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	admin := client.From("/admin/submissions")
	client.Get("/admin/submissions").AssertOK()
	admin.PostJSON("/admin/submissions/person", map[string]any{"email": "not an address"}).AssertUnprocessable()

	found := admin.PostJSON("/admin/submissions/person", map[string]any{"email": " ADA@example.com "}).AssertOK().JSON[map[string]any]()
	ids := func(key string) []string {
		var out []string
		for _, m := range found[key].([]any) {
			out = append(out, m.(map[string]any)["id"].(string))
		}
		return out
	}
	if exact := ids("exact"); len(exact) != 2 || !contains(exact, mine) || !contains(exact, signup) {
		t.Fatalf("exact matches %v, want %s and %s", exact, mine, signup)
	}
	if text := ids("text"); len(text) != 1 || text[0] != mention {
		t.Fatalf("text matches %v, want %s", text, mention)
	}
	if found["email"] != "ada@example.com" {
		t.Fatalf("searched for %v", found["email"])
	}

	// Export: a subject access request's JSON, recorded without the address.
	res := admin.PostJSON("/admin/submissions/person/export", map[string]any{"email": "ada@example.com", "ids": []string{mine, signup}}).AssertOK()
	var export struct {
		Email       string           `json:"email"`
		Submissions []map[string]any `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(res.Body), &export); err != nil {
		t.Fatalf("the export is not JSON: %v\n%s", err, res.Body)
	}
	if export.Email != "ada@example.com" || len(export.Submissions) != 2 || export.Submissions[0]["form_title"] == "" {
		t.Fatalf("export %+v", export)
	}
	res.AssertHeaderContains("Content-Disposition", "person-export-")

	// Erasing needs a note.
	admin.PostJSON("/admin/submissions/person/erase", map[string]any{"email": "ada@example.com", "ids": []string{mine, signup}}).
		AssertUnprocessable().AssertJSONPath("errors.note.0", "Say why, such as a ticket number or “request by email of 2026-12-09”.")
	admin.PostJSON("/admin/submissions/person/erase", map[string]any{"email": "ada@example.com", "ids": []string{mine, signup}, "note": "Ticket 42"}).
		AssertOK().AssertJSONPath("submissions", float64(2))
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
	client.AssertDatabaseMissing(store.SubmissionEmailsTable, db.Values{"email": "ada@example.com"})
	client.AssertDatabaseCount(store.SubmissionMailTable, 1) // Bob's notification

	// The audit log keeps who, when, why and which, never the address.
	erased := events(t, client, store.AuditSubmissionErased)
	if len(erased) != 1 || erased[0].Data["note"] != "Ticket 42" || erased[0].Data["count"] != float64(2) {
		t.Fatalf("erased events %+v", erased)
	}
	for _, e := range append(erased, events(t, client, store.AuditSubmissionExported)...) {
		if b, _ := json.Marshal(e); strings.Contains(strings.ToLower(string(b)), "ada@example.com") {
			t.Fatalf("an audit event holds the address: %s", b)
		}
	}
	forms := erased[0].Data["forms"].(map[string]any)
	if forms[contact] != float64(1) || forms[news] != float64(1) {
		t.Fatalf("erased per form %v", forms)
	}
}

func TestFindAPersonSearchesOnlyTheFormsOneMayRead(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	contact := publishContact(t, api, nil)
	api.PostJSON("/api/v1/forms", map[string]any{"title": "Newsletter", "fields": newsletterFields(), "_publish": true}).AssertCreated()
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	client.PostJSON("/api/v1/forms/newsletter/submissions", map[string]any{"address": "ada@example.com"}).AssertCreated()

	client.Command("pannier:role sales --label Sales --allow @submissions/" + contact + "=read").AssertSuccessful()
	client.Command("pannier:user sam@example.com --name Sam --role sales --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "sam@example.com", "long-enough-password").AssertRedirect("/admin/")
	sam := client.From("/admin/submissions")
	found := sam.PostJSON("/admin/submissions/person", map[string]any{"email": "ada@example.com"}).AssertOK().
		AssertJSONPath("exact.0.form", contact).
		AssertJSONPath("exact.0.canErase", false).JSON[map[string]any]()
	if n := len(found["exact"].([]any)); n != 1 {
		t.Fatalf("Sam found %d submissions, want the one of the form Sam may read", n)
	}
	// Reading is not deleting.
	var rows []struct {
		ID string `db:"id"`
	}
	if err := db.Table(store.SubmissionsTable).Select("id").GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	all := []string{rows[0].ID, rows[1].ID}
	sam.PostJSON("/admin/submissions/person/erase", map[string]any{"email": "ada@example.com", "ids": all, "note": "x"}).AssertForbidden()
	client.AssertDatabaseCount(store.SubmissionsTable, 2)
	// Nor may Sam export the other form's submission by naming it.
	sam.PostJSON("/admin/submissions/person/export", map[string]any{"email": "ada@example.com", "ids": all}).AssertForbidden()
}

func TestFormsCommandsFindExportAndErase(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	publishContact(t, api, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()

	client.Command("pannier:forms find --email ada@example.com").AssertSuccessful().AssertOutputContains("1 submission with this address")
	out := client.Command("pannier:forms export --email ada@example.com").AssertSuccessful()
	if !strings.Contains(out.Stdout, `"email": "ada@example.com"`) || !strings.Contains(out.Stdout, `"form_title": "Contact"`) {
		t.Fatalf("export:\n%s", out.Stdout)
	}
	client.Command("pannier:forms erase --email ada@example.com").AssertExitCode(2)
	client.Command(`pannier:forms erase --yes --email ada@example.com --note "request of 2026-12-10"`).AssertSuccessful().
		AssertErrorOutputContains("Erased 1 submission")
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
	if e := events(t, client, store.AuditSubmissionErased); len(e) != 1 || e[0].Data["note"] != "request of 2026-12-10" {
		t.Fatalf("erased %+v", e)
	}
}

func TestSensitiveFieldsAreMaskedAndNeverMailed(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port)
	vars["MAIL_MAILER"], vars["PANNIER_MAIL_PRIVATE_HOSTS"] = "pannier", "allow"
	client, _ := testkit.NewAppWith(t, formSite(false), laravel.Options{}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	fields := contactFields()
	fields = append(fields, map[string]any{"_type": "form_text", "_key": "k-id", "name": "id_number", "label": "ID number", "sensitive": true})
	id := publishContact(t, api, map[string]any{"fields": fields,
		"notifications": []any{map[string]any{"to": "team@example.com", "subject": "{form}: {id_number}"}}})

	answers := validAnswers()
	answers["id_number"] = "AB-123456"
	client.PostJSON("/api/v1/forms/contact/submissions", answers).AssertCreated()

	// Never in an email, neither in the answers nor through a placeholder.
	msgs := fake.Messages()
	if len(msgs) != 1 || strings.Contains(msgs[0].Data, "AB-123456") || strings.Contains(htmlPart(t, msgs[0].Data), "ID number") {
		t.Fatalf("the notification holds the sensitive answer:\n%s", msgs[0].Data)
	}
	// Left out of exports unless chosen.
	csv := client.Get("/admin/forms/" + id + "/submissions/export?format=csv").AssertOK().Body
	if strings.Contains(csv, "AB-123456") || strings.Contains(csv, "ID number") {
		t.Fatalf("the export holds the sensitive answer:\n%s", csv)
	}
	json1 := client.Get("/admin/forms/" + id + "/submissions/export?format=json").AssertOK().Body
	if strings.Contains(json1, "AB-123456") {
		t.Fatalf("the JSON export holds the sensitive answer:\n%s", json1)
	}
	chosen := client.Get("/admin/forms/" + id + "/submissions/export?format=csv&sensitive=1").AssertOK().Body
	if !strings.Contains(chosen, "AB-123456") {
		t.Fatalf("the export with sensitive answers lacks it:\n%s", chosen)
	}
	// Masked in the table; the page never receives the value.
	page := client.Get("/admin/forms/" + id + "/submissions").AssertOK().Body
	if strings.Contains(page, "AB-123456") {
		t.Fatal("the submissions table holds the sensitive answer")
	}
}

func TestConfirmationsToTheSenderAndTheirLimits(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port)
	vars["MAIL_MAILER"], vars["PANNIER_MAIL_PRIVATE_HOSTS"] = "pannier", "allow"
	client, _ := testkit.NewAppWith(t, formSite(false), laravel.Options{}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))

	// A confirmation must go to an email field of the form.
	api.PostJSON("/api/v1/forms", map[string]any{"title": "Bad", "fields": contactFields(), "send_confirmation": true, "confirmation_to": "name"}).
		AssertUnprocessable().AssertJSONPath("errors.confirmation_to.0", "The form has no email field called name.")

	publishContact(t, api, map[string]any{
		"notifications": []any{}, "send_confirmation": true,
		"confirmation_subject": "Thanks, {name}", "confirmation_body": doc("Hello {name}, we got: {message}"),
	})
	hostile := validAnswers()
	hostile["name"] = "<b>Eve</b>\r\nBcc: x@example.com"
	hostile["message"] = "<script>alert(1)</script>"
	client.PostJSON("/api/v1/forms/contact/submissions", hostile).AssertCreated()
	msgs := fake.Messages()
	if len(msgs) != 1 || len(msgs[0].To) != 1 || msgs[0].To[0] != "ada@example.com" {
		t.Fatalf("sent %d emails: %+v", len(msgs), msgs)
	}
	html := htmlPart(t, msgs[0].Data)
	if strings.Contains(html, "<script>") || strings.Contains(html, "<b>Eve") || !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("the confirmation's HTML is not escaped:\n%s", html)
	}
	for _, line := range strings.Split(msgs[0].Data, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("the confirmation has a Bcc header:\n%s", msgs[0].Data)
		}
	}
	// The answers are not included unless the form asks.
	if strings.Contains(html, "Your name") {
		t.Fatalf("the confirmation includes the answers:\n%s", html)
	}

	// At most 3 an hour to one address; the fourth is kept as not sent.
	for range 3 {
		client.WithIP("203.0.113.7").PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	}
	if n := len(fake.Messages()); n != 3 {
		t.Fatalf("%d confirmations sent, want 3", n)
	}
	client.AssertDatabaseHas(store.SubmissionMailTable, db.Values{"kind": store.MailConfirm, "status": store.MailSkipped})

	// None for spam.
	client.Travel(2 * time.Hour)
	def, _ := client.GetJSON("/api/v1/forms/contact/definition").AssertOK().JSON[map[string]any]()["honeypot"].(string)
	bot := validAnswers()
	bot["email"] = "victim@example.com"
	bot[def] = "x"
	client.WithIP("203.0.113.8").PostJSON("/api/v1/forms/contact/submissions", bot).AssertCreated()
	if n := len(fake.Messages()); n != 3 {
		t.Fatalf("spam sent a confirmation: %d emails", n)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestFormsIPsKeepsAsMuchOfTheAddressAsAsked(t *testing.T) {
	for mode, want := range map[audit.IPMode]string{audit.IPFull: "203.0.113.77", audit.IPTruncated: "203.0.113.0", audit.IPOff: ""} {
		t.Run(string(mode), func(t *testing.T) {
			client, _ := newApp(t, func(cfg *pannier.Config) {
				formSite(false)(cfg)
				cfg.Forms.IPs = mode
			}, nil)
			publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
			id := client.WithIP("203.0.113.77").PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"].(string)
			sub, err := cmsStore(t, client).FindSubmission(client.Context(), id)
			if err != nil || sub.IP != want {
				t.Fatalf("stored IP %q (%v), want %q", sub.IP, err, want)
			}
		})
	}
}
