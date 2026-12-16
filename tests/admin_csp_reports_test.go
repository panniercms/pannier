package tests

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	laravel "go.laravel.com"

	"github.com/panniercms/pannier/internal/testkit"
)

var anyNonce = regexp.MustCompile(`'nonce-[A-Za-z0-9]+'`)

// adminPolicy returns the sign-in page's policy with its nonce replaced,
// and its Reporting-Endpoints header.
func adminPolicy(t *testing.T, env map[string]string) (policy, endpoints string) {
	t.Helper()
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, env)
	res := client.Get("/admin/login").AssertOK()
	return anyNonce.ReplaceAllString(res.Header.Get("Content-Security-Policy"), "'nonce-N'"), res.Header.Get("Reporting-Endpoints")
}

// Without PANNIER_CSP_REPORT_URL the headers are as they were before
// reporting existed; with it, the policy only gains report-uri and
// report-to at the end, and Reporting-Endpoints names the address.
func TestCSPReportsAreOffByDefault(t *testing.T) {
	// Each app in its own subtest: RefreshDatabase holds a transaction
	// until its test ends, and on PostgreSQL a second app in the same test
	// would wait for the first one's locks.
	var off string
	t.Run("off", func(t *testing.T) {
		var endpoints string
		off, endpoints = adminPolicy(t, nil)
		if endpoints != "" || strings.Contains(off, "report-") {
			t.Fatalf("reports without PANNIER_CSP_REPORT_URL: %q, %s", endpoints, off)
		}
		want := "default-src 'self'; script-src 'self' 'nonce-N'; style-src 'self' 'nonce-N'; " +
			"img-src 'self' data: blob: http://example.com; media-src 'self' blob: http://example.com; font-src 'self'; connect-src 'self'; frame-src 'self'; " +
			"worker-src 'none'; manifest-src 'none'; form-action 'self'; frame-ancestors 'self'; object-src 'none'; base-uri 'self'"
		if off != want {
			t.Errorf("the policy changed\n got %s\nwant %s", off, want)
		}
	})

	t.Run("an address", func(t *testing.T) {
		on, endpoints := adminPolicy(t, map[string]string{"PANNIER_CSP_REPORT_URL": "https://csp.example.com/r?k=1"})
		if on != off+"; report-uri https://csp.example.com/r?k=1; report-to pannier-csp" {
			t.Errorf("with an address\n got %s\nwant %s plus the report directives", on, off)
		}
		if endpoints != `pannier-csp="https://csp.example.com/r?k=1"` {
			t.Errorf("Reporting-Endpoints %q", endpoints)
		}
	})

	// An address that fails the check sends nothing, and doctor says why.
	t.Run("a refused address", func(t *testing.T) {
		client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"PANNIER_CSP_REPORT_URL": "http://csp.example.com/r"})
		client.Get("/admin/login").AssertOK().AssertHeaderMissing("Reporting-Endpoints")
		client.Command("pannier:doctor").AssertOutputContains(`PANNIER_CSP_REPORT_URL is "http://csp.example.com/r", which is ignored: it uses http://, which is allowed on localhost only`)
	})
}

// PANNIER_CSP_REPORT_URL=log points the policy at Pannier's own receiver,
// which takes both formats, caps the body and is rate limited.
func TestCSPReportsBuiltInReceiver(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"PANNIER_CSP_REPORT_URL": "log"})
	res := client.Get("/admin/login").AssertOK()
	res.AssertHeader("Reporting-Endpoints", `pannier-csp="/admin/csp-reports"`)
	res.AssertHeaderContains("Content-Security-Policy", "; report-uri /admin/csp-reports; report-to pannier-csp")
	client.Command("pannier:doctor").AssertOutputContains("logged by Pannier at /admin/csp-reports")

	browser := client.NewBrowser()
	browser.PostBody("/admin/csp-reports", "application/csp-report",
		[]byte(`{"csp-report":{"document-uri":"http://localhost/admin","violated-directive":"script-src-elem","blocked-uri":"inline"}}`)).
		AssertNoContent().AssertHeaderMissing("Set-Cookie")
	browser.PostBody("/admin/csp-reports", "application/reports+json",
		[]byte(`[{"type":"csp-violation","body":{"documentURL":"http://localhost/admin","effectiveDirective":"img-src","blockedURL":"https://evil.example/x.png"}}]`)).
		AssertNoContent()
	browser.PostBody("/admin/csp-reports", "application/reports+json", []byte(`[`+strings.Repeat(`{"type":"x"},`, 2000)+`{}]`)).
		AssertStatus(http.StatusRequestEntityTooLarge)
	browser.Get("/admin/csp-reports").AssertStatus(http.StatusMethodNotAllowed)

	limited := false
	for range 40 {
		if browser.PostBody("/admin/csp-reports", "application/csp-report", []byte(`{}`)).Status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("the receiver is not rate limited")
	}

}

// Without "log" there is no receiver. (A test of its own: two apps in one
// test wait for each other's locks on PostgreSQL.)
func TestCSPReportsNoReceiverWithoutLog(t *testing.T) {
	other, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"PANNIER_CSP_REPORT_URL": "https://csp.example.com/r"})
	if got := other.PostBody("/admin/csp-reports", "application/csp-report", []byte(`{}`)).Status; got == http.StatusNoContent {
		t.Errorf("a receiver without log: %d", got)
	}
}
