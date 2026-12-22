package tests

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/forms/samples"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/webhooks"
)

// What people see of the files visitors send (ADR 0034, phase 4): the
// admin's table and pane, the exports, Find a person, and webhooks. Never
// a file's bytes or a preview: names, types, sizes and download links.

// jobFieldsWithEmail are jobFields with an email field, for Find a
// person, and a sensitive file field.
func jobFieldsWithEmail() []any {
	return append(jobFields(),
		map[string]any{"_type": "form_email", "_key": "k-email", "name": "email", "label": "Email"},
		map[string]any{"_type": "form_file", "_key": "k-id", "name": "passport", "label": "Passport", "sensitive": true, "accept": []any{"pdf"}},
	)
}

func publishJobsWith(t *testing.T, api interface {
	PostJSON(string, any) *webtest.Response
}, fields []any) string {
	t.Helper()
	res := api.PostJSON("/api/v1/forms", map[string]any{
		"title": "Jobs", "slug": "jobs", "fields": fields, "honeypot": false, "_publish": true,
	}).AssertCreated()
	return res.JSON[map[string]any]()["id"].(string)
}

func TestTheAdminShowsFilesAsNamesAndDownloadLinks(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	formID := publishJobsWith(t, api, jobFieldsWithEmail())
	sub := client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}, "email": {"ada@example.com"}},
		cvFile("=cmd.pdf", samples.PDF()),
		webtest.File{Field: "photos", Name: "a.jpg", Content: samples.JPEG()}, webtest.File{Field: "photos", Name: "b.png", Content: samples.PNG()},
		webtest.File{Field: "passport", Name: "passport.pdf", Content: samples.PDF()},
	).AssertCreated().JSON[map[string]any]()["id"].(string)
	files := api.GetJSON("/api/v1/submissions/" + sub).AssertOK().JSON[map[string]any]()["files"].([]any)
	cv := files[0].(map[string]any)

	ada := browser(t, client, "eve@example.com", "admin")
	base := "/admin/forms/" + formID + "/submissions"
	props, _ := inertiaProps(t, ada, base+"?open="+sub)

	// The table: the CV's name, "2 files" for the photos, and only how many
	// for the sensitive passport.
	row := props["rows"].([]any)[0].(map[string]any)
	cells := row["files"].(map[string]any)
	if c := cells["cv"].(map[string]any); c["name"] != "=cmd.pdf" || c["count"] != float64(1) {
		t.Errorf("the CV's cell: %v", c)
	}
	if c := cells["photos"].(map[string]any); c["name"] != nil || c["count"] != float64(2) {
		t.Errorf("the photos' cell: %v", c)
	}
	if c := cells["passport"].(map[string]any); c["name"] != nil || c["count"] != float64(1) {
		t.Errorf("the sensitive passport's cell names it: %v", c)
	}
	if values := row["values"].(map[string]any); values["cv"] != nil || values["passport"] != nil {
		t.Errorf("a file field has a text value: %v", values)
	}

	// The pane: each file under its question, with its download, which is
	// the attachment route and nothing that shows the file.
	answers := props["opened"].(map[string]any)["answers"].([]any)
	var cvFiles []any
	for _, a := range answers {
		if m := a.(map[string]any); m["name"] == "cv" {
			cvFiles, _ = m["files"].([]any)
		}
	}
	if len(cvFiles) != 1 {
		t.Fatalf("the pane's CV: %v", answers)
	}
	f := cvFiles[0].(map[string]any)
	href := fmt.Sprintf("/admin/submissions/%s/files/%s", sub, cv["id"])
	if f["name"] != "=cmd.pdf" || f["typeName"] != "PDF" || f["type"] != "application/pdf" || f["href"] != href || f["size"] != cv["size"] {
		t.Errorf("the pane's file: %v", f)
	}
	ada.Get(href).AssertOK().AssertHeader("Content-Disposition", `attachment; filename="=cmd.pdf"`)

	// CSV: names and sizes, the formula defused; the sensitive passport
	// left out unless chosen.
	csv := ada.Get(base + "/export?format=csv").AssertOK().Body
	if !strings.Contains(csv, `'=cmd.pdf (`) || !strings.Contains(csv, "a.jpg (") || !strings.Contains(csv, ", b.png (") {
		t.Errorf("the CSV's files:\n%s", csv)
	}
	if strings.Contains(csv, "passport.pdf") || strings.Contains(csv, cv["id"].(string)) {
		t.Errorf("the CSV holds the sensitive file or a file's ID:\n%s", csv)
	}
	if csv := ada.Get(base + "/export?format=csv&sensitive=1").AssertOK().Body; !strings.Contains(csv, "passport.pdf (") {
		t.Errorf("the CSV with sensitive answers lacks the passport:\n%s", csv)
	}

	// JSON: each file's metadata, the sensitive one's left out with its
	// answer.
	var rows []map[string]any
	if err := json.Unmarshal([]byte(ada.Get(base+"/export?format=json").AssertOK().Body), &rows); err != nil {
		t.Fatal(err)
	}
	exported, _ := rows[0]["files"].([]any)
	if len(exported) != 3 {
		t.Fatalf("the JSON export's files: %v", rows[0]["files"])
	}
	for _, e := range exported {
		if e.(map[string]any)["field"] == "passport" {
			t.Errorf("the JSON export holds the sensitive file: %v", e)
		}
	}

	// Find a person lists each submission's files with their downloads.
	found := ada.From("/admin/submissions").PostJSON("/admin/submissions/person", map[string]any{"email": "ada@example.com"}).AssertOK().JSON[map[string]any]()
	match := found["exact"].([]any)[0].(map[string]any)
	listed, _ := match["files"].([]any)
	if len(listed) != 4 || listed[0].(map[string]any)["href"] != href {
		t.Errorf("Find a person's files: %v", match["files"])
	}
	// And its export holds their metadata.
	export := ada.From("/admin/submissions").PostJSON("/admin/submissions/person/export", map[string]any{"email": "ada@example.com", "ids": []string{sub}}).AssertOK().Body
	if !strings.Contains(export, `"name": "passport.pdf"`) || !strings.Contains(export, `"sha256"`) {
		t.Errorf("the person's export lacks the files' metadata:\n%s", export)
	}
}

// Webhook values give a file field as its files' metadata, never the
// bytes or a link, and leave a sensitive file field out.
func TestWebhookValuesGiveFilesAsMetadata(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, fileSite(nil))
	publishJobsWith(t, api, jobFieldsWithEmail())
	secure, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Leads", URL: tlsReceiver(t), Events: []string{"submission.created"}, ReadsAs: "admin", IncludeValues: true})
	client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}},
		cvFile("cv.pdf", samples.PDF()), webtest.File{Field: "passport", Name: "passport.pdf", Content: samples.PDF()}).AssertCreated()
	testkit.Deliver(t, client, cms)
	rows := messages(t, client, secure.ID)
	if len(rows) != 1 {
		t.Fatalf("messages: %v", rows)
	}
	values := bodyOf(t, rows[0])["values"].(map[string]any)
	list, _ := values["cv"].([]any)
	if len(list) != 1 {
		t.Fatalf("values: %v", values)
	}
	f := list[0].(map[string]any)
	if f["name"] != "cv.pdf" || f["type"] != "application/pdf" || f["size"] != float64(len(samples.PDF())) || len(f["sha256"].(string)) != 64 || f["id"] == "" || len(f) != 5 {
		t.Errorf("the CV in the values: %v", f)
	}
	if _, ok := values["passport"]; ok || strings.Contains(*rows[0].Body, "passport.pdf") {
		t.Errorf("a sensitive file field went in the values: %s", *rows[0].Body)
	}
	if strings.Contains(*rows[0].Body, "/files/") || strings.Contains(*rows[0].Body, "%PDF") {
		t.Errorf("the body holds a link or a file's bytes: %s", *rows[0].Body)
	}
}
