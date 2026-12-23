package tests

import (
	"net/http"
	"net/url"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// Pannier's routes take no files but the media uploads, and refuse one
// before Laravel Go copies it to the temporary directory (v0.5.1). The
// temporary directory is read-only here, so a file written is a 500 and a
// file refused first is a 413.

func TestPannierRoutesRefuseFilesBeforeWritingThem(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	token := testkit.Token(t, client, "ada@example.com", "admin")
	publishContact(t, client.WithToken(token), nil)
	testkit.ReadOnlyTempDir(t)

	// The probe works: the media upload takes files, so it tries to write
	// this one and cannot.
	if res := client.WithToken(token).Do(testkit.MultipartWithFile(t, http.MethodPost, "/api/v1/media")); res.Status < 500 {
		t.Fatalf("the media upload answered %d with a read-only temporary directory: the probe proves nothing", res.Status)
	}

	// Without Sec-Fetch-Site: same-origin, the CSRF check reads the body
	// before the route's own middleware runs.
	cross := client.WithHeader("Sec-Fetch-Site", "cross-site")
	for _, c := range []struct {
		name         string
		client       *laraveltest.Client
		method, path string
	}{
		{"the API's form submit", client, http.MethodPost, "/api/v1/forms/contact/submissions"},
		{"the API's form submit with a token", client.WithToken(token), http.MethodPost, "/api/v1/forms/contact/submissions"},
		{"the API's form definition", client, http.MethodGet, "/api/v1/forms/contact/definition"},
		{"the API's create", client.WithToken(token), http.MethodPost, "/api/v1/articles"},
		{"the site's form submit", client.From("/contact"), http.MethodPost, "/forms/contact"},
		{"the site's form submit from another site", cross, http.MethodPost, "/forms/contact"},
		{"the sign-in page", client, http.MethodGet, "/admin/login"},
		{"the sign-in", cross, http.MethodPost, "/admin/login"},
		{"the forgotten password", cross, http.MethodPost, "/admin/forgot-password"},
		{"the passkey sign-in", cross, http.MethodPost, "/admin/passkeys/sign-in"},
		{"an admin route behind sign-in", cross, http.MethodPost, "/admin/collections/articles"},
		{"the captcha script, a bare route", client, http.MethodGet, "/forms/captcha/v1.js"},
	} {
		res := c.client.Do(testkit.MultipartWithFile(t, c.method, c.path))
		if res.Status != http.StatusRequestEntityTooLarge {
			t.Errorf("%s (%s %s) answered a file with %d, want 413", c.name, c.method, c.path, res.Status)
		}
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
}

func TestFormsStillTakeJSONAndMultipartWithoutFiles(t *testing.T) {
	client, cms := newApp(t, formSite(false), nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
	def, err := cms.Forms().Definition(client.Context(), "contact", "")
	if err != nil {
		t.Fatal(err)
	}
	testkit.ReadOnlyTempDir(t)

	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()

	// A browser posts a form with enctype="multipart/form-data" and an
	// empty file input as a part without a file name: no file, no write.
	client.From("/contact").Upload("/forms/contact", url.Values{
		"name": {"Grace"}, "email": {"grace@example.com"}, "topic": {"support"}, "message": {"Hi"},
		"privacy": {"1"}, "_idempotency": {"multipart"}, def.Honeypot: {""},
	}, webtest.File{Field: "attachment"}).AssertRedirect("/contact").AssertSessionHas("pannier_form_sent", "contact")
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"idempotency_key": "multipart", "status": "new"})
	client.AssertDatabaseCount(store.SubmissionsTable, 2)

	// The two media uploads keep taking files.
	client.Command("route:list").
		AssertOutputContains("pannier.admin.media.store").
		AssertOutputContains("pannier.api.media.upload")
}

func TestCSPReportsRefuseFilesBeforeWritingThem(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"PANNIER_CSP_REPORT_URL": "log"})
	testkit.ReadOnlyTempDir(t)
	res := client.WithHeader("Sec-Fetch-Site", "cross-site").Do(testkit.MultipartWithFile(t, http.MethodPost, "/admin/csp-reports"))
	if res.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("the CSP reports answered a file with %d, want 413", res.Status)
	}
}
