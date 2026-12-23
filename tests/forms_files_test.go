package tests

import (
	"bytes"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	pannier "github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/forms/samples"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// File uploads in forms (ADR 0034, phase 4), through the API and the
// site's own route.

func fileSite(change func(*forms.Config)) func(cfg *pannier.Config) {
	return fileSiteIn(false, change)
}

// fileSiteIn is fileSite with English and Greek, when localized.
func fileSiteIn(localized bool, change func(*forms.Config)) func(cfg *pannier.Config) {
	return func(cfg *pannier.Config) {
		formSite(localized)(cfg)
		if change != nil {
			change(&cfg.Forms)
		}
	}
}

// jobFields are a job application: a name, a required CV (PDF or DOCX, at
// most 1 MB) and up to two photos.
func jobFields() []any {
	return []any{
		map[string]any{"_type": "form_text", "_key": "k-name", "name": "name", "label": "Name", "required": true},
		map[string]any{"_type": "form_file", "_key": "k-cv", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf", "docx"}, "max_size_mb": 1},
		map[string]any{"_type": "form_file", "_key": "k-photos", "name": "photos", "label": "Photos", "accept": []any{"jpeg", "png"}, "max_files": 2},
	}
}

func publishJobs(t *testing.T, api *laraveltest.Client) string {
	t.Helper()
	res := api.PostJSON("/api/v1/forms", map[string]any{
		"title": "Jobs", "slug": "jobs", "fields": jobFields(), "honeypot": false, "_publish": true,
	}).AssertCreated()
	return res.JSON[map[string]any]()["id"].(string)
}

// diskFiles lists every file on the forms disk.
func diskFiles(t *testing.T, client *laraveltest.Client) []string {
	t.Helper()
	var out []string
	for p, err := range storage.Use("local").AllFiles(client.Context(), "") {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func cvFile(name string, data []byte) webtest.File {
	return webtest.File{Field: "cv", Name: name, Content: data}
}

func submitFiles(client *laraveltest.Client, files ...webtest.File) *webtest.Response {
	return client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}}, files...)
}

func TestFormFilesAreStoredOnThePrivateDisk(t *testing.T) {
	client, cms := newApp(t, fileSite(nil), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	formID := publishJobs(t, api)
	client.GetJSON("/api/v1/forms/jobs/definition").AssertOK().
		AssertJSONPath("fields.1.type", "file").
		AssertJSONPath("fields.1.accept.1", "docx").
		AssertJSONPath("fields.1.accept_types", "application/pdf,.pdf,application/vnd.openxmlformats-officedocument.wordprocessingml.document,.docx").
		AssertJSONPath("fields.1.max_size", float64(1<<20)).
		AssertJSONPath("fields.2.max_files", float64(2))

	// Risk: a path in a file name. The file is at submissions/<form>/<uuid>,
	// its name is x.pdf, and nothing is outside that directory.
	res := submitFiles(client, cvFile("../../x.pdf", samples.PDF()), webtest.File{Field: "photos[0]", Name: `..\..\a.jpg`, Content: samples.JPEG()},
		webtest.File{Field: "photos[1]", Name: "/etc/b.png", Content: samples.PNG()}).AssertCreated()
	subID := res.JSON[map[string]any]()["id"].(string)
	sub := api.GetJSON("/api/v1/submissions/" + subID).AssertOK().JSON[map[string]any]()
	files, _ := sub["files"].([]any)
	if len(files) != 3 {
		t.Fatalf("files: %v", sub)
	}
	names := []string{}
	for _, f := range files {
		names = append(names, f.(map[string]any)["name"].(string))
	}
	if !slices.Equal(names, []string{"x.pdf", "a.jpg", "b.png"}) {
		t.Fatalf("names: %v", names)
	}
	onDisk := diskFiles(t, client)
	if len(onDisk) != 3 {
		t.Fatalf("on the disk: %v", onDisk)
	}
	for _, p := range onDisk {
		if !strings.HasPrefix(p, "submissions/"+formID+"/") || strings.Contains(strings.TrimPrefix(p, "submissions/"+formID+"/"), ".") {
			t.Errorf("a file at %s", p)
		}
	}
	data := sub["data"].(map[string]any)
	if cv, _ := data["cv"].([]any); len(cv) != 1 || cv[0] != files[0].(map[string]any)["id"] {
		t.Fatalf("data: %v", data)
	}

	// The web route takes the same files.
	client.From("/careers").Upload("/forms/jobs", url.Values{"name": {"Grace"}, "_idempotency": {"web"}}, cvFile("cv.docx", samples.DOCX())).
		AssertRedirect("/careers").AssertSessionHas("pannier_form_sent", "jobs")
	client.AssertDatabaseCount(store.SubmissionFilesTable, 4)

	// Code reads a stored file with Forms().OpenFile.
	rc, err := cms.Forms().OpenFile(client.Context(), subID, files[0].(map[string]any)["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_, _ = b.ReadFrom(rc)
	_ = rc.Close()
	if !bytes.Equal(b.Bytes(), samples.PDF()) {
		t.Fatalf("OpenFile read %q", b.String())
	}
}

// Risk: a renamed executable.
func TestRenamedExecutablesAreRefusedOnBothRoutes(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	publishJobs(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")))
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"cv.pdf", samples.EXE()},
		{"cv.pdf", samples.ELF()},
		{"cv.exe", samples.PDF()},
		{"cv\u202Efdp.exe", samples.PDF()},
		{"cv.docx", samples.DOCXWithPrefix()},
	} {
		res := submitFiles(client.WithIP("203.0.113."+string(rune('1'+len(c.name)%8))), cvFile(c.name, c.data))
		res.AssertUnprocessable()
		if msg := res.JSON[map[string]any]()["errors"].(map[string]any)["cv"].([]any)[0].(string); msg == "" {
			t.Errorf("%q: no message on the field", c.name)
		}
		client.From("/careers").WithIP("198.51.100.7").Upload("/forms/jobs", url.Values{"name": {"Ada"}}, cvFile(c.name, c.data)).
			AssertRedirect("/careers").AssertSessionMissing("pannier_form_sent")
	}
	if files := diskFiles(t, client); len(files) > 0 {
		t.Fatalf("refused files reached the disk: %v", files)
	}
	client.AssertDatabaseCount(store.SubmissionFilesTable, 0)
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
}

func TestFileLimitsPerFieldSubmissionAndDay(t *testing.T) {
	pdf := samples.PDF()
	client, _ := newApp(t, fileSiteIn(true, func(c *forms.Config) {
		c.MaxFileSize, c.MaxUpload = 1<<20, 1<<20
		c.RateLimits.FileBytesPerFormDay = int64(len(pdf)) * 2
		c.RateLimits.PerAddressMinute = 100
	}), nil)
	publishJobs(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")))

	// One byte over the field's megabyte, max_files + 1, a JSON body to a required
	// file field.
	submitFiles(client, cvFile("cv.pdf", append(bytes.Clone(pdf), bytes.Repeat([]byte(" "), 1<<20+1-len(pdf))...))).
		AssertUnprocessable().AssertJSONPath("errors.cv.0", "Choose a file of at most 1 MB.")
	jpeg := func(name string) webtest.File {
		return webtest.File{Field: "photos", Name: name, Content: samples.JPEG()}
	}
	submitFiles(client, jpeg("a.jpg"), jpeg("b.jpg"), jpeg("c.jpg")).
		AssertUnprocessable().AssertJSONPath("errors.photos.0", "Choose at most 2 files.")
	// More files than the form's fields take together never reach the
	// handler.
	submitFiles(client, cvFile("cv.pdf", pdf), jpeg("a.jpg"), jpeg("b.jpg"), jpeg("c.jpg")).
		AssertStatus(http.StatusRequestEntityTooLarge)
	client.PostJSON("/api/v1/forms/jobs/submissions", map[string]any{"name": "Ada", "cv": "cv.pdf"}).
		AssertUnprocessable().AssertJSONPath("errors.cv.0", "Choose a file.")
	client.PostJSON("/api/v1/forms/jobs/submissions", map[string]any{"name": "Ada"}).
		AssertUnprocessable().AssertJSONPath("errors.cv.0", "Choose a file.")

	// Over MaxUpload: a 413 in the visitor's language, on both routes.
	big := webtest.File{Field: "photos", Name: "a.jpg", Content: append(samples.JPEG(), bytes.Repeat([]byte{0}, 1<<20-200)...)}
	client.Upload("/api/v1/forms/jobs/submissions?locale=el", url.Values{"name": {"Ada"}}, cvFile("cv.pdf", pdf), big, big).
		AssertStatus(http.StatusRequestEntityTooLarge).
		AssertJSONPath("message", "Τα αρχεία είναι πολύ μεγάλα: έως 1 MB συνολικά.")
	// Within the framing's slack, the same limit is the field's 422.
	small := webtest.File{Field: "photos", Name: "a.jpg", Content: append(samples.JPEG(), bytes.Repeat([]byte{0}, 520<<10)...)}
	submitFiles(client, cvFile("cv.pdf", pdf), small, small).AssertUnprocessable().
		AssertJSONPath("errors.cv.0", "The files are too large: at most 1 MB in all.")
	client.From("/careers").Upload("/forms/jobs", url.Values{"name": {"Ada"}}, cvFile("cv.pdf", pdf), big, big).
		AssertRedirect("/careers").AssertSessionMissing("pannier_form_sent")

	// The day's budget: two fit, the third is refused on its field.
	for range 2 {
		submitFiles(client, cvFile("cv.pdf", pdf)).AssertCreated()
	}
	submitFiles(client, cvFile("cv.pdf", pdf)).AssertUnprocessable().
		AssertJSONPath("errors.cv.0", "This form is not taking files just now. Try again later.")
	if files := diskFiles(t, client); len(files) != 2 {
		t.Fatalf("on the disk: %v", files)
	}
	// A day later the budget is free again.
	client.Travel(25 * time.Hour)
	submitFiles(client, cvFile("cv.pdf", pdf)).AssertCreated()
}

func TestFormsWithoutAFileFieldStillRefuseFiles(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
	testkit.ReadOnlyTempDir(t)
	file := webtest.File{Field: "message", Name: "note.txt", Content: bytes.Repeat([]byte("x"), 100<<10)}
	client.Upload("/api/v1/forms/contact/submissions", url.Values{"name": {"Ada"}}, file).AssertStatus(http.StatusRequestEntityTooLarge)
	client.WithHeader("Sec-Fetch-Site", "cross-site").Upload("/forms/contact", url.Values{"name": {"Ada"}}, file).AssertStatus(http.StatusRequestEntityTooLarge)
}

// Risk: the rate limits. Over the per-address limit, a multipart request is
// answered before the body is read: the temporary directory is read-only,
// so a file written would be a 500.
func TestRateLimitedUploadsNeverReachTheTemporaryDirectory(t *testing.T) {
	client, _ := newApp(t, fileSite(func(c *forms.Config) { c.RateLimits.PerAddressMinute = 1 }), nil)
	publishJobs(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")))
	pdf := cvFile("cv.pdf", samples.PDF())
	submitFiles(client, pdf).AssertCreated()
	client.From("/careers").WithIP("198.51.100.20").Upload("/forms/jobs", url.Values{"name": {"Ada"}}, pdf).AssertSessionHas("pannier_form_sent", "jobs")

	testkit.ReadOnlyTempDir(t)
	submitFiles(client, pdf).AssertTooManyRequests().AssertHeaderPresent("Retry-After").
		AssertJSONPath("message", "Too many submissions. Try again in 1 minute.")
	client.From("/careers").WithIP("198.51.100.20").WithoutRedirects().Upload("/forms/jobs", url.Values{"name": {"Ada"}}, pdf).
		AssertRedirect("/careers")
	// Without Sec-Fetch-Site, Laravel Go's CSRF check reads the body
	// before Pannier's middleware: a limited address may send no file.
	res := client.WithIP("198.51.100.20").WithHeader("Sec-Fetch-Site", "cross-site").Upload("/forms/jobs", url.Values{"name": {"Ada"}}, pdf)
	if res.Status >= 500 {
		t.Fatalf("a limited address's file reached the temporary directory: %d", res.Status)
	}
	// A refused type never reaches the forms disk, and is read only into
	// the temporary directory, which is read-only here: so a 500, not a
	// 422, proves this probe works.
	if res := submitFiles(client.WithIP("203.0.113.40"), cvFile("cv.pdf", samples.EXE())); res.Status < 500 {
		t.Fatalf("an upload within the limits answered %d with a read-only temporary directory: the probe proves nothing", res.Status)
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 2)
}

// Risk: a polyglot, and the download headers.
func TestDownloadsAreAttachmentsWithTheCheckedType(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	formID := publishJobs(t, api)
	res := submitFiles(client, cvFile("cv.pdf", samples.PDFWithHTML()),
		webtest.File{Field: "photos", Name: "photo.jpg", Content: samples.JPEGWithZip()}).AssertCreated()
	subID := res.JSON[map[string]any]()["id"].(string)
	sub := api.GetJSON("/api/v1/submissions/" + subID).AssertOK().JSON[map[string]any]()
	files := sub["files"].([]any)
	cv, photo := files[0].(map[string]any), files[1].(map[string]any)
	if cv["type"] != "application/pdf" || photo["type"] != "image/jpeg" {
		t.Fatalf("types: %v %v", cv["type"], photo["type"])
	}
	for _, c := range []struct {
		file       map[string]any
		mime, name string
	}{{cv, "application/pdf", "cv.pdf"}, {photo, "image/jpeg", "photo.jpg"}} {
		api.Get("/api/v1/submissions/"+subID+"/files/"+c.file["id"].(string)).AssertOK().
			AssertHeader("Content-Type", c.mime).
			AssertHeaderContains("Content-Disposition", "attachment").
			AssertHeaderContains("Content-Disposition", c.name).
			AssertHeader("X-Content-Type-Options", "nosniff").
			AssertHeaderContains("Content-Security-Policy", "sandbox").
			AssertHeader("Cache-Control", "private, no-store").
			AssertHeader("Cross-Origin-Resource-Policy", "same-origin")
	}
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionFileDownloaded, "subject_id": subID})

	// A file missing from the disk, as after a restore without the forms'
	// files, is a 404 that says so.
	if err := storage.Use("local").Delete(client.Context(), "submissions/"+formID+"/"+cv["id"].(string)); err != nil {
		t.Fatal(err)
	}
	api.Get("/api/v1/submissions/"+subID+"/files/"+cv["id"].(string)).AssertNotFound().
		AssertJSONPath("message", "This file is not kept: the spam trap caught its submission, or a restore left it out.")
}

// Risk: a download without read on @submissions.
func TestDownloadsNeedReadOnTheFormsSubmissions(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	formID := publishJobs(t, admin)
	otherID := publishContact(t, admin, nil)
	res := submitFiles(client, cvFile("cv.pdf", samples.PDF())).AssertCreated()
	subID := res.JSON[map[string]any]()["id"].(string)
	other := submitFiles(client.WithIP("203.0.113.50"), cvFile("other.pdf", samples.PDF())).AssertCreated().JSON[map[string]any]()["id"].(string)
	sub := admin.GetJSON("/api/v1/submissions/" + subID).AssertOK().JSON[map[string]any]()
	fileID := sub["files"].([]any)[0].(map[string]any)["id"].(string)
	otherFile := admin.GetJSON("/api/v1/submissions/" + other).AssertOK().JSON[map[string]any]()["files"].([]any)[0].(map[string]any)["id"].(string)
	path := "/api/v1/submissions/" + subID + "/files/" + fileID
	downloads := func() int {
		n, err := db.Table(audit.Table).WhereEq("event", store.AuditSubmissionFileDownloaded).Count(client.Context())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	client.Command("pannier:role star --label Star --allow *=read,create,update,delete").AssertSuccessful()
	client.Command("pannier:role sales --label Sales --allow @submissions/" + otherID + "=read").AssertSuccessful()
	client.Command("pannier:role hr --label HR --allow @submissions/" + formID + "=read").AssertSuccessful()
	for _, role := range []string{"editor", "star", "sales"} {
		client.WithToken(testkit.Token(t, client, role+"@example.com", role)).Get(path).AssertForbidden()
	}
	client.Get(path).AssertUnauthorized()
	// The admin route checks the same, for a signed-in editor.
	testkit.Token(t, client, "ed@example.com", "editor")
	editor := client.WithIP("192.0.2.5")
	testkit.SignIn(editor, "ed@example.com", "long-enough-password")
	editor.Get("/admin/submissions/" + subID + "/files/" + fileID).AssertForbidden()
	if n := downloads(); n != 0 {
		t.Fatalf("a refusal recorded %d downloads", n)
	}

	hr := client.WithToken(testkit.Token(t, client, "hr@example.com", "hr"))
	// Another submission's file is a 404, as a missing one is.
	hr.Get("/api/v1/submissions/" + subID + "/files/" + otherFile).AssertNotFound()
	hr.Get("/api/v1/submissions/" + subID + "/files/not-a-uuid").AssertNotFound()
	hr.Get(path).AssertOK()
	if n := downloads(); n != 1 {
		t.Fatalf("one download recorded %d events", n)
	}
	// A part of a file is never sent, whatever range is asked for: each
	// answer is the whole file, and recorded. Else the parts, or all but
	// the first byte, could be taken with no record of a download.
	whole := hr.Get(path).AssertOK().Body
	for i, rng := range []string{"bytes=0-9", "bytes=10-", "bytes=1-", "bytes=-1000000", "bytes=1-,0-0", "items=0-1"} {
		if res := hr.WithHeader("Range", rng).Get(path).AssertOK(); res.Body != whole || len(whole) < 20 {
			t.Errorf("Range: %s gave %d of %d bytes", rng, len(res.Body), len(whole))
		}
		if n := downloads(); n != i+3 {
			t.Fatalf("after Range: %s: %d events, want %d", rng, n, i+3)
		}
	}
	var rows []struct {
		Data string `db:"data"`
	}
	if err := db.Table(audit.Table).WhereEq("event", store.AuditSubmissionFileDownloaded).Select("data").GetInto(client.Context(), &rows); err != nil || len(rows) == 0 {
		t.Fatalf("the events: %v", err)
	}
	if strings.Contains(rows[0].Data, "cv.pdf") || !strings.Contains(rows[0].Data, fileID) {
		t.Fatalf("the event's data: %s", rows[0].Data)
	}

	// A signed-in admin downloads through the admin route.
	client.From("/admin/").Post("/admin/logout", url.Values{})
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.Get("/admin/submissions/"+subID+"/files/"+fileID).AssertOK().AssertHeaderContains("Content-Disposition", "attachment")
}

// Risk: personal data leaking through files. Each deletion path removes
// the files after the commit.
func TestDeletingSubmissionsDeletesTheirFiles(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	formID := publishJobs(t, admin)
	send := func(ip string) string {
		return client.WithIP(ip).Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}, "email": {}},
			cvFile("cv.pdf", samples.PDF())).AssertCreated().JSON[map[string]any]()["id"].(string)
	}
	// By hand, through the API.
	first := send("203.0.113.61")
	admin.Delete("/api/v1/submissions/" + first).AssertNoContent()
	if files := diskFiles(t, client); len(files) != 0 {
		t.Fatalf("after a delete: %v", files)
	}
	client.AssertDatabaseHas(audit.Table, db.Values{"event": store.AuditSubmissionDeleted, "subject_id": formID})

	// With the form.
	send("203.0.113.62")
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.From("/admin/collections/forms/" + formID).Delete("/admin/collections/forms/" + formID + "?with_submissions=1").
		AssertRedirect("/admin/collections/forms")
	if files := diskFiles(t, client); len(files) != 0 {
		t.Fatalf("after deleting the form: %v", files)
	}
	client.AssertDatabaseCount(store.SubmissionFilesTable, 0)
}

// The sweep runs at the end of pannier:forms prune and logs a count.
func TestFormsPruneSweepsFilesNoSubmissionNames(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	publishJobs(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")))
	submitFiles(client, cvFile("cv.pdf", samples.PDF())).AssertCreated()
	disk := storage.Use("local")
	orphan := "submissions/0193f2a0-0000-7000-8000-000000000001/0193f2a0-0000-7000-8000-0000000000ab"
	if err := disk.Put(client.Context(), orphan, []byte("left by a crash")); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:forms prune").AssertSuccessful()
	if ok, _ := disk.Exists(client.Context(), orphan); !ok {
		t.Fatal("a file less than a day old was swept")
	}
	client.Travel(25 * time.Hour)
	out := client.Command("pannier:forms prune").AssertSuccessful().Stdout
	if ok, _ := disk.Exists(client.Context(), orphan); ok {
		t.Fatalf("the orphan stayed: %s", out)
	}
	if !strings.Contains(out, "Removed 1 file") || strings.Contains(out, "0193f2a0-0000-7000-8000-0000000000ab") {
		t.Fatalf("the prune said: %s", out)
	}
	if files := diskFiles(t, client); len(files) != 1 {
		t.Fatalf("the sweep removed a stored file: %v", files)
	}
}

// An erasure (Find a person) deletes the person's files with their
// submissions, and counts them in submission.erased.
func TestErasureDeletesTheFiles(t *testing.T) {
	client, _ := newApp(t, fileSite(nil), nil)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	fields := append(jobFields(), map[string]any{"_type": "form_email", "_key": "k-email", "name": "email", "label": "Email"})
	admin.PostJSON("/api/v1/forms", map[string]any{"title": "Jobs", "slug": "jobs", "fields": fields, "honeypot": false, "_publish": true}).AssertCreated()
	client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Grace"}, "email": {"grace@example.com"}}, cvFile("cv.pdf", samples.PDF())).AssertCreated()
	client.WithIP("203.0.113.70").Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}, "email": {"ada@example.com"}}, cvFile("cv.pdf", samples.PDF())).AssertCreated()
	client.Command("pannier:forms erase --email grace@example.com --note ticket-42 --yes").AssertSuccessful()
	if files := diskFiles(t, client); len(files) != 1 {
		t.Fatalf("after the erasure: %v", files)
	}
	client.AssertDatabaseCount(store.SubmissionFilesTable, 1)
	var rows []struct {
		Data string `db:"data"`
	}
	if err := db.Table(audit.Table).WhereEq("event", store.AuditSubmissionErased).Select("data").GetInto(client.Context(), &rows); err != nil || len(rows) != 1 || !strings.Contains(rows[0].Data, `"files":1`) {
		t.Fatalf("the event: %+v %v", rows, err)
	}
}
