package webhooks

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/webhooks/receiver"
)

// The sender talks only to httptest servers on loopback, which these
// tests allow as private hosts; nothing reaches the internet.

func request(url string, secrets ...string) Request {
	if len(secrets) == 0 {
		secrets = []string{receiver.NewSecret()}
	}
	return Request{URL: url, MessageID: "msg_1", Event: "record.published", WebhookID: "w1", Attempt: 1,
		Body: []byte(`{"format":1}`), Secrets: secrets, Headers: map[string]string{"Authorization": "Bearer abc", "Webhook-Id": "forged"}}
}

func TestSenderSignsAndSends(t *testing.T) {
	secret := receiver.NewSecret()
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	s := &Sender{AllowPrivate: true, UserAgent: "Pannier/test"}
	at := time.Now()
	r := s.Send(context.Background(), request(srv.URL, secret), at)
	if !r.OK() || r.Status != http.StatusNoContent {
		t.Fatalf("result %+v", r)
	}
	if err := receiver.Verify(secret, got.Header, body, at); err != nil {
		t.Fatalf("the receiver could not verify: %v", err)
	}
	if got.Header.Get("webhook-id") != "msg_1" || got.Header.Get("Pannier-Event") != "record.published" ||
		got.Header.Get("Pannier-Webhook") != "w1" || got.Header.Get("Pannier-Attempt") != "1" ||
		got.Header.Get("User-Agent") != "Pannier/test" || got.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", got.Header)
	}
	// A custom header is sent; one that would replace Pannier's is not.
	if got.Header.Get("Authorization") != "Bearer abc" {
		t.Fatalf("custom header %v", got.Header)
	}
}

func TestSenderFailures(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/new", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusGone) })
	mux.HandleFunc("/busy", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/long", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "bad\x1b[31m"+strings.Repeat("x", 200<<10))
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := &Sender{AllowPrivate: true, Timeout: 500 * time.Millisecond}
	now := time.Now()

	r := s.Send(context.Background(), request(srv.URL+"/moved"), now)
	if r.Error != ErrRedirect || r.Status != http.StatusMovedPermanently || r.Detail != "https://example.com/new" {
		t.Fatalf("redirect: %+v", r)
	}
	if r = s.Send(context.Background(), request(srv.URL+"/gone"), now); r.Error != Err4xx || r.Status != http.StatusGone {
		t.Fatalf("gone: %+v", r)
	}
	if r = s.Send(context.Background(), request(srv.URL+"/busy"), now); r.Error != Err5xx || r.RetryAfter != 2*time.Minute {
		t.Fatalf("busy: %+v", r)
	}
	r = s.Send(context.Background(), request(srv.URL+"/long"), now)
	if r.Error != Err4xx || len(r.Response) > ResponseKept || strings.Contains(r.Response, "\x1b") || !strings.HasPrefix(r.Response, "bad[31m") {
		t.Fatalf("long: %q", r.Response[:min(20, len(r.Response))])
	}
	if r = s.Send(context.Background(), request(srv.URL+"/slow"), now); r.Error != ErrTimeout {
		t.Fatalf("slow: %+v", r)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "http://" + ln.Addr().String()
	_ = ln.Close()
	if r = s.Send(context.Background(), request(closed), now); r.Error != ErrRefused {
		t.Fatalf("closed port: %+v", r)
	}
}

// Without private hosts, a loopback address is refused before any
// request: written as an address, and resolved from a name at dial time.
func TestSenderRefusesPrivateAddresses(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	s := &Sender{}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	for _, url := range []string{
		srv.URL,                           // http:// at all
		"https://127.0.0.1:" + port,       // a loopback address
		"https://localhost:" + port,       // localhost
		"https://169.254.169.254/latest/", // the metadata service
		"https://localhost.:" + port,      // a name that resolves to loopback
	} {
		if r := s.Send(context.Background(), request(url), time.Now()); r.Error != ErrBlocked {
			t.Errorf("%s: %+v, want blocked_address", url, r)
		}
	}
	if hit {
		t.Fatal("a refused address was reached")
	}
	// Even with private hosts allowed, the metadata service is refused.
	allow := &Sender{AllowPrivate: true}
	if r := allow.Send(context.Background(), request("http://169.254.169.254/latest/"), time.Now()); r.Error != ErrBlocked {
		t.Fatalf("metadata with private hosts: %+v", r)
	}
}

func TestCheckURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com/hook":       "",
		"http://example.com/hook":        "scheme",
		"ftp://example.com":              "scheme",
		"https://user:pass@example.com/": "credentials",
		"https://":                       "host",
		"https://example.com/#frag":      "fragment",
		"https://10.0.0.1/":              "address",
		"https://[::1]/":                 "address",
	}
	for url, want := range cases {
		if got := CheckURL(url, false); got != want {
			t.Errorf("CheckURL(%q) = %q, want %q", url, got, want)
		}
	}
	if got := CheckURL("http://localhost:3000/api/revalidate", true); got != "" {
		t.Errorf("with private hosts, http://localhost: %q", got)
	}
}

func TestReservedHeaders(t *testing.T) {
	for _, name := range []string{"webhook-signature", "Webhook-Id", "Pannier-Event", "Host", "Content-Type", "content-length", "User-Agent"} {
		if !IsReserved(name) {
			t.Errorf("%s is not reserved", name)
		}
	}
	for _, name := range []string{"Authorization", "X-Api-Key", "Webhookish"} {
		if IsReserved(name) {
			t.Errorf("%s is reserved", name)
		}
	}
}

func TestMatchesEvent(t *testing.T) {
	events := []string{"record.*", "media.deleted"}
	for name, want := range map[string]bool{
		"record.published": true, "record.created": true, "media.deleted": true, "media.created": false,
		"schedule.failed": false, "webhook.test": false, "recordx.created": false,
	} {
		if MatchesEvent(events, name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
	if MatchesEvent([]string{"*"}, "record.created") {
		t.Error("a bare * matched")
	}
}
