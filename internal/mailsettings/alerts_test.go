package mailsettings

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/panniercms/pannier/internal/netguard"
)

// The alert webhook's guard (ADR 0035, section 8): HTTPS only, public
// addresses only (checked when saved and again when connecting), no
// redirects. Every server here is an httptest server on loopback.

func tlsPool(srv *httptest.Server) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return pool
}

func TestWebhookPostsText(t *testing.T) {
	var got map[string]string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type %q", r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	w := &Webhook{AllowPrivate: true, RootCAs: tlsPool(srv)}
	if err := w.Post(context.Background(), srv.URL+"/hook/T0K3N", "Email failed"); err != nil {
		t.Fatal(err)
	}
	if got["text"] != "Email failed" || len(got) != 1 {
		t.Fatalf("the webhook received %v", got)
	}
}

func TestWebhookRefusesPrivateAddressesAtDialTime(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	w := &Webhook{RootCAs: tlsPool(srv)}
	// "localhost." passes the check of the URL (it is a name, not an
	// address) and is refused when it resolves to loopback.
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	err := w.Post(context.Background(), "https://localhost."+port+"/hook", "x")
	var guard *netguard.Error
	if !errors.As(err, &guard) || guard.Reason != netguard.Private {
		t.Fatalf("a name resolving to loopback gave %v, want refused", err)
	}
	// Typed as an address, it is refused before any connection.
	if err := w.Post(context.Background(), srv.URL+"/hook", "x"); err == nil {
		t.Fatal("a loopback address was accepted")
	}
	if hits.Load() != 0 {
		t.Fatalf("the private server was reached %d times", hits.Load())
	}
}

func TestWebhookDoesNotFollowRedirects(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer target.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/internal", http.StatusFound)
	}))
	defer srv.Close()
	pool := tlsPool(srv)
	pool.AddCert(target.Certificate())
	w := &Webhook{AllowPrivate: true, RootCAs: pool}
	if err := w.Post(context.Background(), srv.URL+"/hook", "x"); !errors.Is(err, ErrWebhookRedirect) {
		t.Fatalf("a redirect gave %v", err)
	}
	if reached.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestWebhookErrorsHideTheURL(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	w := &Webhook{AllowPrivate: true, RootCAs: tlsPool(srv)}
	err := w.Post(context.Background(), srv.URL+"/services/SECRET-TOKEN", "x")
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("got %v", err)
	}
}

func TestWebhookURLChecks(t *testing.T) {
	cases := []struct {
		url          string
		allowPrivate bool
		ok           bool
	}{
		{"https://hooks.slack.com/services/T/B/X", false, true},
		{"http://hooks.slack.com/services/T/B/X", false, false},
		{"https://user:pass@hooks.example.com/x", false, false},
		{"https://10.0.0.5/hook", false, false},
		{"https://10.0.0.5/hook", true, true},
		{"https://localhost/hook", false, false},
		{"https://169.254.169.254/latest", true, false},
		{"https://[fd00:ec2::254]/latest", true, false},
		{"https://[::1]/hook", false, false},
		{"hooks.example.com/x", false, false},
		{"https://hooks.example.com/a b", false, false},
	}
	for _, c := range cases {
		if _, ok := checkWebhookURL(c.url, c.allowPrivate); ok != c.ok {
			t.Errorf("checkWebhookURL(%q, %v) = %v, want %v", c.url, c.allowPrivate, ok, c.ok)
		}
	}
}

func TestFailoverErrorIsPermanentOnlyWhenBothAre(t *testing.T) {
	perm := &NotSetUpError{}
	temp := errors.New("connection refused")
	if !(&FailoverError{Primary: perm, Backup: perm}).Permanent() {
		t.Error("two permanent errors are not permanent")
	}
	if (&FailoverError{Primary: perm, Backup: temp}).Permanent() || (&FailoverError{Primary: temp, Backup: perm}).Permanent() {
		t.Error("a temporary error made the pair permanent")
	}
	if (&FailoverError{Primary: perm, Backup: temp}).NotSetUp() {
		t.Error("a backup that failed is not 'not set up'")
	}
	if FailureReason(&FailoverError{Primary: perm, Backup: temp}) != FailedOther {
		t.Error("the reason is not the backup's")
	}
}
