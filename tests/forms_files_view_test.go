package tests

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	pannier "github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/forms/samples"
	"github.com/panniercms/pannier/internal/testkit"
)

// pannier::form with a file field (ADR 0034, phase 4): multipart, the
// file input with its limits and help, Pannier's files script, and the
// field asking for the file again after an error.

// careersPage is a page that shows the job application form, in English
// at /careers and in Greek at /el/careers.
func careersPage(t *testing.T, change func(*forms.Config)) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	views := fstest.MapFS{"careers.html": {Data: []byte(`<main>{{with form "jobs" .locale}}{{template "pannier::form" .}}{{end}}</main>`)}}
	client, cms := testkit.NewAppWith(t, fileSiteIn(true, change), laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/careers", func(r *web.Request) *web.Response { return web.View("careers", map[string]any{"locale": "en"}) })
			route.Get("/el/careers", func(r *web.Request) *web.Response { return web.View("careers", map[string]any{"locale": "el"}) })
		}},
	}, nil)
	publishJobs(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")))
	return client, cms
}

func TestTheFormViewDrawsAFileInput(t *testing.T) {
	client, _ := careersPage(t, nil)
	html := client.Get("/careers").AssertOK().Body
	for _, want := range []string{
		`action="/forms/jobs" enctype="multipart/form-data" data-pannier-files data-max-upload="11534336"`,
		`data-too-large="The files are too large: at most 11 MB in all."`,
		`<input type="file" id="pannier-form-jobs-cv" name="cv" accept="application/pdf,.pdf,application/vnd.openxmlformats-officedocument.wordprocessingml.document,.docx" data-max-size="1048576" data-max-files="1" data-too-large="Choose a file of at most 1 MB." data-too-many="Choose at most 1 file." required aria-describedby="pannier-form-jobs-cv-help">`,
		`<p class="pannier-help" id="pannier-form-jobs-cv-help">PDF, DOCX, at most 1 MB.</p>`,
		`name="photos" accept="image/png,.png,image/jpeg,.jpg,.jpeg" multiple data-max-size="5242880" data-max-files="2"`,
		`Up to 2 files: PNG, JPEG, at most 5 MB each.`,
		`<p class="pannier-files-status" role="status"></p>`,
		`<script src="/forms/files/v1.js" defer></script>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the form lacks %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "Choose the file again") {
		t.Errorf("a new form asks for a file again:\n%s", html)
	}
	// The script is a bare route: JavaScript, no session.
	res := client.Get("/forms/files/v1.js").AssertOK().AssertHeader("Content-Type", "text/javascript; charset=utf-8").
		AssertHeader("X-Content-Type-Options", "nosniff")
	if !strings.Contains(res.Body, "data-pannier-files") || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("the files script: %q, cookie %q", res.Body[:min(80, len(res.Body))], res.Header.Get("Set-Cookie"))
	}
}

// The site's MaxFileSize caps a field's own limit, and MaxUpload the
// form's total.
func TestTheFormViewFollowsTheSitesFileLimits(t *testing.T) {
	small, _ := careersPage(t, func(c *forms.Config) { c.MaxFileSize, c.MaxUpload = 1<<20, 2<<20 })
	if html := small.Get("/careers").AssertOK().Body; !strings.Contains(html, `name="photos" accept="image/png,.png,image/jpeg,.jpg,.jpeg" multiple data-max-size="1048576"`) ||
		!strings.Contains(html, "at most 1 MB each.") || !strings.Contains(html, `data-max-upload="2097152"`) {
		t.Errorf("the site's limits are not the form's:\n%s", html)
	}
}

// After a submit with errors, the old input holds the text but not the
// files: the field that held a file asks for it again, and the others do
// not.
func TestAFileFieldAsksForTheFileAgainAfterAnError(t *testing.T) {
	client, _ := careersPage(t, nil)
	page := client.From("/careers")
	// The client follows the redirect, so the response is the page shown
	// again.
	html := page.Upload("/forms/jobs", url.Values{"_form": {"pannier-form-jobs"}, "name": {""}}, cvFile("cv.pdf", samples.PDF())).
		AssertRedirect("/careers").Body
	want := `<p class="pannier-error pannier-again" id="pannier-form-jobs-cv-again">Choose the file again.</p>`
	if !strings.Contains(html, want) || !strings.Contains(html, `aria-describedby="pannier-form-jobs-cv-help pannier-form-jobs-cv-again"`) {
		t.Errorf("the CV does not ask again:\n%s", html)
	}
	if strings.Contains(html, "pannier-form-jobs-photos-again") {
		t.Errorf("the photos, never chosen, ask again:\n%s", html)
	}
	// The next page view is a new form.
	if html := page.Get("/careers").AssertOK().Body; strings.Contains(html, "Choose the file again") {
		t.Errorf("the request after the error still asks again:\n%s", html)
	}

	// A file refused on its own field gives its reason, not a second
	// message.
	html = page.Upload("/forms/jobs", url.Values{"_form": {"pannier-form-jobs"}, "name": {"Ada"}}, cvFile("cv.exe", samples.PDF())).
		AssertRedirect("/careers").Body
	if !strings.Contains(html, `id="pannier-form-jobs-cv-error">The file’s name ends in .exe`) && !strings.Contains(html, `id="pannier-form-jobs-cv-error">The file&#39;s name ends in .exe`) {
		t.Errorf("the refused CV does not say why:\n%s", html)
	}
	if strings.Contains(html, "pannier-form-jobs-cv-again") {
		t.Errorf("the refused CV also asks again:\n%s", html)
	}
}

// The web route's 413, given before the body is read, is in the
// visitor's language: the form's address carries it.
func TestTheWebRoutesTooLargeIsInTheVisitorsLanguage(t *testing.T) {
	client, _ := careersPage(t, func(c *forms.Config) { c.MaxFileSize, c.MaxUpload = 1<<20, 1<<20 })
	html := client.Get("/el/careers").AssertOK().Body
	if !strings.Contains(html, `action="/forms/jobs?locale=el"`) || !strings.Contains(html, `name="_locale" value="el"`) {
		t.Fatalf("the Greek form's action:\n%s", html)
	}
	if html := client.Get("/careers").AssertOK().Body; !strings.Contains(html, `action="/forms/jobs" enctype`) {
		t.Errorf("the default language's action changed:\n%s", html)
	}
	big := webtest.File{Field: "photos", Name: "a.jpg", Content: append(samples.JPEG(), bytes.Repeat([]byte{0}, 1<<20-200)...)}
	page := client.From("/el/careers")
	res := page.Upload("/forms/jobs?locale=el", url.Values{"_form": {"pannier-form-jobs"}, "_locale": {"el"}, "name": {"Ada"}}, cvFile("cv.pdf", samples.PDF()), big, big).
		AssertRedirect("/el/careers")
	if html := res.Body; !strings.Contains(html, "Τα αρχεία είναι πολύ μεγάλα: έως 1 MB συνολικά.") {
		t.Errorf("the 413 is not in Greek:\n%s", html)
	}
}
