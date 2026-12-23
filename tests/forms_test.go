package tests

import (
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Forms and submissions (ADR 0034, phase 1) through the API, the admin,
// the web route, the mail job and the prune.

// formSite adds the forms collection, localized in English and Greek when
// localized is true.
func formSite(localized bool) func(cfg *pannier.Config) {
	return func(cfg *pannier.Config) {
		var options []forms.CollectionOption
		if localized {
			cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "el", Label: "Ελληνικά"}}
			options = append(options, forms.Localized)
		}
		cfg.Collections = append(cfg.Collections, forms.Collection(options...))
	}
}

func doc(text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}},
	}}
}

// contactFields are a contact form's questions.
func contactFields() []any {
	return []any{
		map[string]any{"_type": "form_text", "_key": "k-name", "name": "name", "label": "Your name", "required": true, "autocomplete": "name"},
		map[string]any{"_type": "form_email", "_key": "k-email", "name": "email", "label": "Email", "required": true},
		map[string]any{"_type": "form_select", "_key": "k-topic", "name": "topic", "label": "Topic", "display": "radio",
			"options": []any{map[string]any{"value": "sales", "label": "Sales"}, map[string]any{"value": "support", "label": "Support"}}},
		map[string]any{"_type": "form_textarea", "_key": "k-message", "name": "message", "label": "Message", "required": true},
		map[string]any{"_type": "form_consent", "_key": "k-privacy", "name": "privacy", "label": "I agree", "required": true, "text": doc("I agree to the privacy policy.")},
	}
}

// publishContact makes and publishes the contact form, and returns its ID.
func publishContact(t *testing.T, api *laraveltest.Client, extra map[string]any) string {
	t.Helper()
	values := map[string]any{
		"title": "Contact", "fields": contactFields(), "confirmation_message": doc("Thank you, we will write back."),
		"notifications": []any{map[string]any{"to": "team@example.com", "subject": "{form}: {name}"}},
	}
	for k, v := range extra {
		values[k] = v
	}
	values["_publish"] = true
	res := api.PostJSON("/api/v1/forms", values).AssertCreated()
	return res.JSON[map[string]any]()["id"].(string)
}

func validAnswers() map[string]any {
	return map[string]any{"name": "Ada", "email": "ada@example.com", "topic": "sales", "message": "Hello", "privacy": true}
}

func TestFormDefinitionIsPublicAndLeavesPrivateFieldsOut(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	// A draft is a 404 for everyone.
	draft := api.PostJSON("/api/v1/forms", map[string]any{"title": "Draft", "fields": contactFields()}).AssertCreated()
	draftID := draft.JSON[map[string]any]()["id"].(string)
	client.GetJSON("/api/v1/forms/" + draftID + "/definition").AssertNotFound()
	client.PostJSON("/api/v1/forms/"+draftID+"/submissions", validAnswers()).AssertNotFound()

	id := publishContact(t, api, nil)
	res := client.GetJSON("/api/v1/forms/contact/definition").AssertOK().
		AssertJSONPath("id", id).
		AssertJSONPath("slug", "contact").
		AssertJSONPath("status", "open").
		AssertJSONPath("fields.0.name", "name").
		AssertJSONPath("fields.0.autocomplete", "name").
		AssertJSONPath("fields.2.options.1.value", "support").
		AssertJSONPath("fields.4.text.html", "<p>I agree to the privacy policy.</p>").
		AssertHeaderContains("Cache-Control", "max-age=60").
		AssertHeaderPresent("ETag")
	body := string(mustJSON(t, res.JSON[map[string]any]()))
	for _, private := range []string{"team@example.com", "notifications", "retention", "error_message"} {
		if strings.Contains(body, private) {
			t.Fatalf("the definition holds %q: %s", private, body)
		}
	}
	if !strings.Contains(body, `"honeypot":"`) || !strings.Contains(body, `"submit_url":"`) {
		t.Fatalf("the definition lacks its honeypot or submit URL: %s", body)
	}

	// The Public role reading forms never sees the recipients either.
	client.Command("pannier:role public --allow forms=read").AssertSuccessful()
	list := string(mustJSON(t, client.GetJSON("/api/v1/forms").AssertOK().JSON[map[string]any]()))
	if strings.Contains(list, "team@example.com") || strings.Contains(list, "retention_days") {
		t.Fatalf("the Public read holds private fields: %s", list)
	}
}

// errorsOf reads a 422's errors by field.
func errorsOf(t *testing.T, res *webtest.Response) map[string][]string {
	t.Helper()
	var body struct {
		Errors map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal(mustJSON(t, res.JSON[map[string]any]()), &body); err != nil {
		t.Fatal(err)
	}
	return body.Errors
}

// htmlPart decodes the HTML part of a raw email.
func htmlPart(t *testing.T, data string) string {
	t.Helper()
	i := strings.Index(data, "Content-Type: text/html")
	if i < 0 {
		t.Fatalf("no HTML part:\n%s", data)
	}
	part := data[i:]
	part = part[strings.Index(part, "\r\n\r\n")+4:]
	if end := strings.Index(part, "\r\n--"); end >= 0 {
		part = part[:end]
	}
	b, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(part)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSubmitValidatesAgainstThePublishedForm(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)

	client.PostJSON("/api/v1/forms/contact/submissions", map[string]any{"email": "nope", "topic": "other", "colour": "red"}).
		AssertUnprocessable().
		AssertJSONPath("errors.name.0", "This field is required.").
		AssertJSONPath("errors.email.0", "Enter an email address, such as ada@example.com.").
		AssertJSONPath("errors.topic.0", "Choose one of the options.").
		AssertJSONPath("errors.privacy.0", "You need to agree to continue.").
		AssertJSONPath("errors.colour.0", "This form has no field named colour.").
		AssertJSONPath("message", "This field is required. (and 5 more errors)")
	client.AssertDatabaseCount(store.SubmissionsTable, 0)

	// In Greek, from the catalogue.
	client.PostJSON("/api/v1/forms/contact/submissions?locale=el", map[string]any{}).AssertUnprocessable()

	res := client.PostJSON("/api/v1/forms/"+id+"/submissions", validAnswers()).AssertCreated().
		AssertJSONPath("_form", id).
		AssertJSONPath("_form_version", float64(1)).
		AssertJSONPath("confirmation.type", "message").
		AssertJSONPath("confirmation.html", "<p>Thank you, we will write back.</p>")
	subID := res.JSON[map[string]any]()["id"].(string)

	sub, err := cmsStore(t, client).GetSubmission(client.Context(), access.SystemPrincipal("Test"), subID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Status != store.SubmissionNew || sub.Data["name"] != "Ada" || sub.IP != "192.0.2.0" {
		t.Fatalf("stored %+v", sub)
	}
	consent, _ := sub.Data["privacy"].(map[string]any)
	if consent["given"] != true || consent["text"] != "I agree to the privacy policy." || consent["at"] == nil {
		t.Fatalf("consent record %v", sub.Data["privacy"])
	}
	if sub.DeleteAfter == nil || sub.DeleteAfter.Sub(sub.CreatedAt) != 180*24*time.Hour {
		t.Fatalf("delete_after %v", sub.DeleteAfter)
	}
	client.AssertDatabaseHas(store.SubmissionEmailsTable, db.Values{"submission_id": subID, "email": "ada@example.com"})
	// Making a submission records nothing in the audit log, and no version.
	client.AssertDatabaseMissing(audit.Table, db.Values{"subject_id": subID})
}

func cmsStore(t *testing.T, client *laraveltest.Client) *store.Store {
	t.Helper()
	return engine.Store(pannier.From(client.Context()))
}

func TestSpamIsAnsweredLikeSuccess(t *testing.T) {
	client, cms := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)
	def, err := cms.Forms().Definition(client.Context(), id, "")
	if err != nil {
		t.Fatal(err)
	}

	real := client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()
	bot := validAnswers()
	bot[def.Honeypot] = "http://spam.example"
	spam := client.PostJSON("/api/v1/forms/contact/submissions", bot).AssertCreated().JSON[map[string]any]()
	for _, key := range []string{"_form", "_form_version", "confirmation"} {
		if string(mustJSON(t, real[key])) != string(mustJSON(t, spam[key])) {
			t.Fatalf("%s differs: %v and %v", key, real[key], spam[key])
		}
	}
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": spam["id"], "status": "spam", "spam_reason": "honeypot"})
	// Spam sends nothing: one mail row, the real one's.
	client.AssertDatabaseCount(store.SubmissionMailTable, 1)
}

func TestSubmitLimitsRepeatsAndSize(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	publishContact(t, api, nil)

	// The same idempotency key returns the first submission.
	keyed := client.WithHeader("Idempotency-Key", "abc-123")
	first := keyed.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"]
	again := keyed.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"]
	if first != again {
		t.Fatalf("a repeat made %v after %v", again, first)
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)

	// Five a minute from one address; the sixth is a 429 in the visitor's
	// words, with Retry-After.
	for range 3 {
		client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	}
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).
		AssertTooManyRequests().
		AssertHeaderPresent("Retry-After").
		AssertJSONPath("message", "Too many submissions. Try again in 1 minute.")
	// Another address is not limited.
	client.WithIP("203.0.113.9").PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	// A token that may create submissions is not limited by the forms'
	// limits.
	client.Command("pannier:role importer --label Importer --allow @submissions=read,create").AssertSuccessful()
	importer := client.WithToken(testkit.Token(t, client, "imp@example.com", "importer"))
	importer.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()

	// A body over 64 KiB is refused before it is read.
	big := validAnswers()
	big["message"] = strings.Repeat("x", 70<<10)
	client.WithIP("203.0.113.10").PostJSON("/api/v1/forms/contact/submissions", big).AssertStatus(413)
}

func TestClosedFormsRefuseSubmissions(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, map[string]any{"status": "closed", "closed_message": doc("We are on holiday.")})
	client.GetJSON("/api/v1/forms/contact/definition").AssertOK().
		AssertJSONPath("status", "closed").
		AssertJSONPath("closed_message.html", "<p>We are on holiday.</p>")
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertConflict().
		AssertJSONPath("message", "This form is closed.")

	// Open again, closing at a time that then passes.
	at := client.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	api.PatchJSON("/api/v1/forms/"+id, map[string]any{"status": "open", "closes_at": at, "_publish": true}).AssertOK()
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	client.Travel(2 * time.Hour)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertConflict()
	client.GetJSON("/api/v1/forms/contact/definition").AssertOK().AssertJSONPath("status", "closed")
}

func TestFormChecks(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	fields := contactFields()
	fields = append(fields,
		map[string]any{"_type": "form_text", "name": "name", "label": "Again"},
		map[string]any{"_type": "form_number", "name": "Bad Name", "label": "Age", "min": "10", "max": "5"},
	)
	errs := errorsOf(t, api.PostJSON("/api/v1/forms", map[string]any{"title": "Broken", "fields": fields, "retention_days": 5,
		"notifications": []any{map[string]any{"to": "nobody"}}}).AssertUnprocessable())
	for key, want := range map[string]string{
		"fields.5.name":      "Field 1 is already called name. Each field needs its own name.",
		"fields.6.name":      "Use lower-case letters, digits and underscores, starting with a letter, such as email or company_name.",
		"fields.6.max":       "The largest value is below the smallest.",
		"retention_days":     "Keep submissions for 30 to 3650 days, or leave it empty to keep them until someone deletes them.",
		"notifications.0.to": "nobody is not an email address.",
	} {
		if got := errs[key]; len(got) == 0 || got[0] != want {
			t.Errorf("%s: %v, want %q", key, got, want)
		}
	}

	// Once there are submissions, a field's name cannot change.
	id := publishContact(t, api, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	renamed := contactFields()
	renamed[0].(map[string]any)["name"] = "full_name"
	errs = errorsOf(t, api.PatchJSON("/api/v1/forms/"+id, map[string]any{"fields": renamed}).AssertUnprocessable())
	if got := errs["fields.0.name"]; len(got) == 0 || !strings.HasPrefix(got[0], "This field was called name when the form had submissions") {
		t.Fatalf("a rename: %v", errs)
	}
	// A label may change.
	relabelled := contactFields()
	relabelled[0].(map[string]any)["label"] = "Full name"
	api.PatchJSON("/api/v1/forms/"+id, map[string]any{"fields": relabelled, "_publish": true}).AssertOK()
}

func TestLocalizedFormsKeepTheirStructureInStep(t *testing.T) {
	client, _ := newApp(t, formSite(true), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)
	greek := contactFields()[:4]
	api.PatchJSON("/api/v1/forms/"+id+"?locale=el", map[string]any{"title": "Επικοινωνία", "fields": greek}).
		AssertUnprocessable().
		AssertJSONPath("errors.fields.0", "The Ελληνικά fields must match the English ones: privacy is missing.")
	greek = contactFields()
	greek[0].(map[string]any)["label"] = "Το όνομά σας"
	api.PatchJSON("/api/v1/forms/"+id+"?locale=el", map[string]any{"title": "Επικοινωνία", "fields": greek, "_publish": true}).AssertOK()
	client.GetJSON("/api/v1/forms/contact/definition?locale=el").AssertOK().
		AssertJSONPath("title", "Επικοινωνία").
		AssertJSONPath("fields.0.label", "Το όνομά σας").
		AssertJSONPath("_locale", "el")
	client.PostJSON("/api/v1/forms/contact/submissions?locale=el", map[string]any{}).AssertUnprocessable().
		AssertJSONPath("errors.name.0", "Αυτό το πεδίο είναι υποχρεωτικό.")
	client.PostJSON("/api/v1/forms/contact/submissions?locale=el", validAnswers()).AssertCreated()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"locale": "el"})
}

// A publish holds a localized form's questions by language, and checks
// them as a save does.
func TestALocalizedFormIsCheckedWhenPublished(t *testing.T) {
	client, _ := newApp(t, formSite(true), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, map[string]any{"send_confirmation": true, "confirmation_to": "email"})
	greek := contactFields()
	greek[0].(map[string]any)["label"] = "Το όνομά σας"
	api.PatchJSON("/api/v1/forms/"+id+"?locale=el", map[string]any{"title": "Επικοινωνία", "fields": greek, "_publish": true}).AssertOK()
	client.PostJSON("/api/v1/forms/contact/submissions?locale=el", validAnswers()).AssertCreated()
	// The confirmation still needs an email question of the form.
	noEmail := []any{contactFields()[0]}
	api.PatchJSON("/api/v1/forms/"+id, map[string]any{"fields": noEmail}).AssertUnprocessable()
	// English loses a question that Greek keeps: a save may, a publish not.
	api.PatchJSON("/api/v1/forms/"+id, map[string]any{"fields": contactFields()[:4]}).AssertOK()
	api.PostJSON("/api/v1/forms/"+id+"/publish", nil).AssertUnprocessable().
		AssertJSONPath("errors.fields.0", "The Ελληνικά fields must match the English ones: privacy is not in English.")
}

func TestSubmissionsNeedTheirOwnPermission(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, admin, nil)
	sub := client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"].(string)

	// "*" does not cover submissions: an editor may edit forms but not read
	// what visitors sent.
	editor := client.WithToken(testkit.Token(t, client, "edith@example.com", "editor"))
	editor.GetJSON("/api/v1/forms/contact/submissions").AssertForbidden()
	editor.GetJSON("/api/v1/submissions/" + sub).AssertForbidden()
	// Nor may the Public role ever hold them.
	client.Command("pannier:role public --allow @submissions=read").AssertFailed()

	// One form's subject is enough for that form.
	client.Command("pannier:role sales --label Sales --allow @submissions/" + id + "=read,update").AssertSuccessful()
	sales := client.WithToken(testkit.Token(t, client, "sam@example.com", "sales"))
	sales.GetJSON("/api/v1/forms/contact/submissions").AssertOK().AssertJSONPath("total", float64(1))
	// Text in any answer, case apart, on either database.
	sales.GetJSON("/api/v1/forms/contact/submissions?search=HELLO").AssertOK().AssertJSONPath("total", float64(1))
	sales.GetJSON("/api/v1/forms/contact/submissions?search=nothing-like-it").AssertOK().AssertJSONPath("total", float64(0))
	// A choice's answer, from the JSON column.
	page, err := cmsStore(t, client).Submissions(client.Context(), access.SystemPrincipal("Test"), store.SubmissionQuery{Form: id, Field: "topic", Value: "sales"})
	if err != nil || page.Total != 1 {
		t.Fatalf("by topic: %v, %v", page.Total, err)
	}
	page, err = cmsStore(t, client).Submissions(client.Context(), access.SystemPrincipal("Test"), store.SubmissionQuery{Form: id, Field: "topic", Value: "support"})
	if err != nil || page.Total != 0 {
		t.Fatalf("by another topic: %v, %v", page.Total, err)
	}
	sales.PatchJSON("/api/v1/submissions/"+sub, map[string]any{"status": "done"}).AssertOK().AssertJSONPath("status", "done")
	sales.DeleteJSON("/api/v1/submissions/" + sub).AssertForbidden()

	// Listing and opening are recorded, at most once an hour each.
	sales.GetJSON("/api/v1/forms/contact/submissions").AssertOK()
	sales.GetJSON("/api/v1/submissions/" + sub).AssertOK()
	sales.GetJSON("/api/v1/submissions/" + sub).AssertOK()
	events := auditEvents(t, client, store.AuditSubmissionListed, store.AuditSubmissionViewed, store.AuditSubmissionUpdated)
	if events[store.AuditSubmissionListed] != 1 || events[store.AuditSubmissionViewed] != 1 || events[store.AuditSubmissionUpdated] != 1 {
		t.Fatalf("audit events %v", events)
	}

	// Deleting a form with submissions is refused, with their count.
	admin.DeleteJSON("/api/v1/forms/"+id).AssertConflict().
		AssertJSONPath("message", "This form has 1 submission. Close the form instead, or delete it with its submissions.")
}

// The search of submissions ignores case in every script, with a final
// sigma, and keeps accents, on either database (see search_test.go).
func TestSubmissionSearchIgnoresCaseInEveryScript(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	publishContact(t, admin, nil)
	greek := validAnswers()
	greek["message"] = "Ένας ΛΌΓΟΣ για την École"
	client.PostJSON("/api/v1/forms/contact/submissions", greek).AssertCreated()
	for q, want := range map[string]float64{"λόγος": 1, "ΈΝΑΣ": 1, "éCOLE": 1, "λογος": 0, "ecole": 0} {
		admin.GetJSON("/api/v1/forms/contact/submissions?search="+url.QueryEscape(q)).AssertOK().AssertJSONPath("total", want)
	}
}

func auditEvents(t *testing.T, client *laraveltest.Client, names ...string) map[string]int {
	t.Helper()
	var rows []struct {
		Event string `db:"event"`
	}
	if err := db.Table(audit.Table).WhereIn("event", names).Select("event").GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, r := range rows {
		out[r.Event]++
	}
	return out
}

func TestDeletingAFormWithItsSubmissionsInTheAdmin(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, admin, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	client.Command("pannier:role sales --label Sales --allow @submissions/" + id + "=read").AssertSuccessful()

	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/collections/forms/" + id).Delete("/admin/collections/forms/" + id + "?with_submissions=1").
		AssertRedirect("/admin/collections/forms")
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionDeleted, "subject_id": id})
	// The form's subject left every role, as a role change.
	out := client.Command("pannier:role sales").AssertSuccessful().Stdout
	if strings.Contains(out, id) {
		t.Fatalf("the role still names the deleted form: %s", out)
	}
}

func TestNotificationsAreMailedWithHostileValuesEscaped(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port)
	vars["MAIL_MAILER"], vars["PANNIER_MAIL_PRIVATE_HOSTS"] = "pannier", "allow"
	client, _ := testkit.NewAppWith(t, formSite(false), laravel.Options{}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	publishContact(t, api, nil)

	hostile := validAnswers()
	hostile["name"] = "Eve\r\nBcc: victim@example.com <script>alert(1)</script> {email}"
	hostile["email"] = "eve@example.com"
	hostile["message"] = "<b>bold</b> & {email}"
	client.PostJSON("/api/v1/forms/contact/submissions", hostile).AssertCreated()

	msgs := fake.Messages()
	if len(msgs) != 1 {
		t.Fatalf("%d emails sent, want 1", len(msgs))
	}
	m := msgs[0]
	if len(m.To) != 1 || m.To[0] != "team@example.com" {
		t.Fatalf("sent to %v", m.To)
	}
	html := htmlPart(t, m.Data)
	if !strings.Contains(m.Data, "Reply-To: eve@example.com") {
		t.Fatalf("no Reply-To:\n%s", m.Data)
	}
	for _, want := range []string{"&lt;script&gt;", "&lt;b&gt;bold&lt;/b&gt; &amp; {email}"} {
		if !strings.Contains(html, want) {
			t.Fatalf("the HTML lacks %q:\n%s", want, html)
		}
	}
	// A line break in a value never makes a header: the subject's
	// placeholders are replaced once, on one line.
	for _, line := range strings.Split(m.Data, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("the email has a Bcc header:\n%s", m.Data)
		}
	}
	if len(m.To) != 1 {
		t.Fatalf("recipients %v", m.To)
	}
	if !strings.Contains(m.Data, "Subject: Contact: Eve Bcc: victim@example.com <script>alert(1)</script> {email}") && !strings.Contains(m.Data, "Subject: =?") {
		t.Fatalf("subject:\n%s", m.Data)
	}
	if strings.Contains(html, "<script>") || strings.Contains(html, "<b>") {
		t.Fatalf("the HTML holds markup from a value:\n%s", html)
	}
	client.AssertDatabaseHas(store.SubmissionMailTable, db.Values{"status": store.MailSent, "attempts": 1})
}

func TestASubmissionDeletedBeforeItsMailJobSendsNothing(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	var rows []struct {
		ID string `db:"id"`
	}
	if err := db.Table(store.SubmissionMailTable).Select("id").GetInto(client.Context(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("mail rows %v, %v", rows, err)
	}
	if _, err := cmsStore(t, client).DeleteFormSubmissions(client.Context(), access.SystemPrincipal("Test"), id, nil); err != nil {
		t.Fatal(err)
	}
	client.Attempt(pannier.SendSubmissionMail{ID: rows[0].ID}).AssertSucceeded()
	client.AssertDatabaseCount(store.SubmissionMailTable, 0)
}

func TestRetentionPrunesSubmissionsAndSpam(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, map[string]any{"retention_days": 60})
	def, _ := pannier.From(client.Context()).Forms().Definition(client.Context(), id, "")
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	bot := validAnswers()
	bot[def.Honeypot] = "x"
	client.WithIP("203.0.113.2").PostJSON("/api/v1/forms/contact/submissions", bot).AssertCreated()

	client.Travel(31 * 24 * time.Hour)
	client.Command("pannier:forms prune").AssertSuccessful()
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
	client.Travel(30 * 24 * time.Hour)
	client.Command("pannier:forms prune").AssertSuccessful()
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionPruned, "subject_id": id})
}

func TestTheAdminListsExportsAndChangesSubmissions(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)
	formula := validAnswers()
	formula["name"] = "=HYPERLINK(\"http://evil\")"
	sub := client.PostJSON("/api/v1/forms/contact/submissions", formula).AssertCreated().JSON[map[string]any]()["id"].(string)

	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/forms/" + id + "/submissions?open=" + sub).AssertOK()
	csv := client.Get("/admin/forms/" + id + "/submissions/export?format=csv").AssertOK().AssertDownload("contact-submissions-" + client.Now().UTC().Format("2006-01-02") + ".csv")
	_ = csv
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionExported, "subject_id": id})
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionViewed, "subject_id": sub})

	client.From("/admin/forms/"+id+"/submissions").PatchJSON("/admin/forms/"+id+"/submissions", map[string]any{"ids": []string{sub}, "status": "spam"}).AssertRedirect("/admin/forms/" + id + "/submissions")
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub, "status": "spam"})
	client.From("/admin/forms/"+id+"/submissions").DeleteJSON("/admin/forms/"+id+"/submissions", map[string]any{"ids": []string{sub}}).AssertRedirect("/admin/forms/" + id + "/submissions")
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
}

func TestTheWebRouteWorksWithoutJavaScript(t *testing.T) {
	client, cms := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	publishContact(t, api, nil)
	page := client.From("/contact")
	page.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact"}, "email": {"nope"}}).
		AssertRedirect("/contact").
		AssertSessionHasInput("email", "nope")
	def, err := cms.Forms().Definition(client.Context(), "contact", "")
	if err != nil {
		t.Fatal(err)
	}
	// The honeypot is posted empty, as a browser sends it; Laravel Go makes
	// that nil, which is not spam.
	page.Post("/forms/contact", url.Values{
		"name": {"Ada"}, "email": {"ada@example.com"}, "topic": {"support"}, "message": {"Hi"},
		"privacy": {"0", "1"}, "_idempotency": {"k1"}, def.Honeypot: {""},
	}).AssertRedirect("/contact").AssertSessionHas("pannier_form_sent", "contact")
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"idempotency_key": "k1", "status": "new"})
}

// twoContactForms is a page that shows the contact form twice, as a page
// does with a form in its body and the same form in its footer.
func twoContactForms(t *testing.T) *laraveltest.Client {
	t.Helper()
	views := fstest.MapFS{"page.html": {Data: []byte(`<main>{{with form "contact"}}{{template "pannier::form" .}}{{end}}</main>` +
		`<footer>{{with form "contact"}}{{template "pannier::form" .}}{{end}}</footer>`)}}
	client, _ := testkit.NewAppWith(t, formSite(false), laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/page", func(r *web.Request) *web.Response { return web.View("page", nil) })
		}},
	}, nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
	return client
}

// copiesOf splits a page of twoContactForms into its two forms, and fails
// when an id is on the page twice.
func copiesOf(t *testing.T, html string) (first, second string) {
	t.Helper()
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`\sid="([^"]*)"`).FindAllStringSubmatch(html, -1) {
		if seen[m[1]] {
			t.Fatalf("the id %q is on the page twice:\n%s", m[1], html)
		}
		seen[m[1]] = true
	}
	first, second, ok := strings.Cut(html, "<footer>")
	if !ok {
		t.Fatalf("no second form:\n%s", html)
	}
	return first, second
}

func TestTheSameFormTwiceOnOnePage(t *testing.T) {
	client := twoContactForms(t)
	first, second := copiesOf(t, client.Get("/page").AssertOK().Body)
	// The first copy keeps the ids a form alone on a page has; the second
	// has its own, labels and the honeypot included.
	for _, want := range []string{`id="pannier-form-contact"`, `name="_form" value="pannier-form-contact"`, `<label for="pannier-form-contact-email">`} {
		if !strings.Contains(first, want) {
			t.Errorf("the first copy lacks %s:\n%s", want, first)
		}
	}
	for _, want := range []string{`id="pannier-form-contact--2"`, `name="_form" value="pannier-form-contact--2"`, `<label for="pannier-form-contact--2-email">`, `id="pannier-form-contact--2-email"`} {
		if !strings.Contains(second, want) {
			t.Errorf("the second copy lacks %s:\n%s", want, second)
		}
	}

	// A submit with errors from the second copy: its errors and what the
	// visitor typed come back to it, and the first copy stays empty.
	page := client.From("/page")
	res := page.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact--2"}, "name": {"Grace"}, "email": {"nope"}}).
		AssertRedirect("/page")
	// The client follows the redirect, so res is the page shown again.
	first, second = copiesOf(t, res.Body)
	for _, want := range []string{`id="pannier-form-contact--2-errors"`, `href="#pannier-form-contact--2-email"`, `id="pannier-form-contact--2-email-error"`,
		`aria-describedby="pannier-form-contact--2-email-error"`, `value="nope"`, `value="Grace"`} {
		if !strings.Contains(second, want) {
			t.Errorf("the second copy lacks %s:\n%s", want, second)
		}
	}
	for _, unwanted := range []string{"pannier-form-errors", "aria-invalid", "pannier-error", `value="nope"`, `value="Grace"`, "autofocus"} {
		if strings.Contains(first, unwanted) {
			t.Errorf("the first copy shows the second's %s:\n%s", unwanted, first)
		}
	}

	// A submit with errors from the first copy goes to the first copy.
	res = page.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact"}, "email": {"nope"}}).AssertRedirect("/page")
	first, second = copiesOf(t, res.Body)
	if !strings.Contains(first, `id="pannier-form-contact-errors"`) || !strings.Contains(first, `value="nope"`) {
		t.Errorf("the first copy lacks its errors:\n%s", first)
	}
	if strings.Contains(second, "pannier-form-errors") || strings.Contains(second, `value="nope"`) {
		t.Errorf("the second copy shows the first's errors:\n%s", second)
	}

	// A _form that names no copy of this form counts as the first.
	res = page.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact--02"}, "email": {"nope"}}).AssertRedirect("/page")
	first, second = copiesOf(t, res.Body)
	if !strings.Contains(first, `id="pannier-form-contact-errors"`) || strings.Contains(second, "pannier-form-errors") {
		t.Errorf("a stray _form did not go to the first copy:\n%s\n%s", first, second)
	}

	// A sent form shows its confirmation in the copy that sent it only.
	res = page.Post("/forms/contact", url.Values{
		"_form": {"pannier-form-contact--2"}, "name": {"Ada"}, "email": {"ada@example.com"}, "message": {"Hi"},
		"privacy": {"0", "1"}, "_idempotency": {"k2"},
	}).AssertRedirect("/page").AssertSessionHas("pannier_form_sent", "contact--2")
	first, second = copiesOf(t, res.Body)
	if !strings.Contains(second, "pannier-form-confirmation") || strings.Contains(second, "<form") {
		t.Errorf("the second copy lacks its confirmation:\n%s", second)
	}
	if strings.Contains(first, "pannier-form-confirmation") || !strings.Contains(first, "<form") {
		t.Errorf("the first copy shows the second's confirmation:\n%s", first)
	}
}

// Package forms kept the names sites used before ADR 0054 (step 6) moved
// the rest of it into Pannier's internal code: a site's code from 0.5 that
// builds a forms.Definition and checks answers with forms.Check still
// compiles and behaves the same.
func TestFormsNamesFromBefore06StillWork(t *testing.T) {
	d := forms.Definition{
		Slug: "contact", Status: forms.StatusOpen, Confirmation: forms.Confirmation{Type: forms.ConfirmMessage},
		Fields: []forms.Field{
			{Type: forms.TypeEmail, Name: "email", Label: "Email", Required: true},
			{Type: forms.TypeSelect, Name: "topic", Label: "Topic", Display: forms.DisplayRadio, Options: []forms.Option{{Value: "sales", Label: "Sales"}}},
		},
	}
	check := forms.Check{Messages: forms.DefaultMessages, Chain: []string{"en"}}
	var errs forms.Errors
	_, errs = d.Validate(map[string]any{"email": "not an address", "topic": "sales"}, check)
	if got := errs.Map()["email"]; len(got) != 1 || got[0] != forms.DefaultMessages["en"][forms.MsgEmail] {
		t.Errorf("errors = %v", errs.Map())
	}
	values, errs := d.Validate(map[string]any{"email": "ada@example.com", "topic": "sales"}, check)
	if len(errs) != 0 || values["email"] != "ada@example.com" || values["topic"] != "sales" {
		t.Errorf("Validate = %v, %v", values, errs)
	}
	own := forms.Messages{"de": {forms.MsgRequired: "Pflichtfeld."}}
	if got := forms.DefaultMessages.With(own).Text([]string{"de"}, forms.MsgRequired); got != "Pflichtfeld." {
		t.Errorf("Text = %q", got)
	}
	if forms.Name != "forms" {
		t.Errorf("Name = %q", forms.Name)
	}
}
