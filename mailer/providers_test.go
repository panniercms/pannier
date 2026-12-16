package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
)

// The API transports against an HTTP fake (ADR 0035, phase 2): what each
// sends, and how each provider's errors are classified, permanent or to be
// tried again. No test calls a real provider.

// appContext is a Laravel Go application's context, which the HTTP client
// needs.
func appContext(t *testing.T) context.Context {
	t.Helper()
	client := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_KEY": "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=", "OTEL_SDK_DISABLED": "true",
	}))
	return client.Context()
}

func testEmail() *mail.Email {
	return &mail.Email{
		ID: "0193-test", From: mail.Address{Name: "Site", Email: "hello@example.com"},
		To: []mail.Address{{Email: "ada@example.com"}}, BCC: []mail.Address{{Email: "audit@example.com"}},
		ReplyTo: []mail.Address{{Email: "reply@example.com"}},
		Subject: "Hello", HTML: "<p>Hi</p>", Text: "Hi",
	}
}

// fake answers each request with status and body, and keeps the last.
type fake struct {
	status int
	body   string
	last   *http.Request
	sent   string
}

func (f *fake) start(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.last = r
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			_ = r.ParseMultipartForm(1 << 20)
			if file, _, err := r.FormFile("message"); err == nil {
				b, _ := io.ReadAll(file)
				f.sent = string(b)
			}
		} else {
			b, _ := io.ReadAll(r.Body)
			f.sent = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// queueOutcome says how an error goes in the queue: "sent", "permanent" or
// "retry".
func queueOutcome(err error) string {
	if err == nil {
		return "sent"
	}
	var p interface{ Permanent() bool }
	if errors.As(err, &p) && p.Permanent() {
		return "permanent"
	}
	return "retry"
}

func TestPostmarkSendsAndClassifiesErrors(t *testing.T) {
	ctx := appContext(t)
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{200, `{"ErrorCode":0,"Message":"OK","MessageID":"b7bc2f4a-e38e-4336-af7d-e6c392c2f817"}`, "sent"},
		{401, `{"ErrorCode":10,"Message":"Bad or missing API token"}`, "permanent"},
		{422, `{"ErrorCode":400,"Message":"The 'From' address you supplied is not a Sender Signature"}`, "permanent"},
		{200, `{"ErrorCode":406,"Message":"You tried to send to a recipient that has been marked as inactive."}`, "permanent"},
		{429, `{"ErrorCode":0,"Message":"Rate limit exceeded"}`, "retry"},
		{500, `{"ErrorCode":0,"Message":"Internal Server Error"}`, "retry"},
	} {
		f := &fake{status: tc.status, body: tc.body}
		p := &Postmark{Token: NewSecret("server-token-0001"), endpoint: f.start(t)}
		r := &Receipt{}
		err := p.Send(WithReceipt(ctx, r), testEmail())
		if got := queueOutcome(err); got != tc.want {
			t.Errorf("HTTP %d %s: %s (%v), want %s", tc.status, tc.body, got, err, tc.want)
		}
		if f.last.Header.Get("X-Postmark-Server-Token") != "server-token-0001" || f.last.URL.Path != "/email" {
			t.Fatalf("request %s %v", f.last.URL.Path, f.last.Header)
		}
		if err != nil && strings.Contains(err.Error(), "server-token-0001") {
			t.Fatalf("the error holds the token: %v", err)
		}
		if tc.want == "sent" {
			var m map[string]any
			if err := json.Unmarshal([]byte(f.sent), &m); err != nil {
				t.Fatal(err)
			}
			if m["To"] != "ada@example.com" || m["Bcc"] != "audit@example.com" || m["MessageStream"] != "outbound" || m["ReplyTo"] != "reply@example.com" {
				t.Fatalf("sent %v", m)
			}
			if r.ProviderID != "b7bc2f4a-e38e-4336-af7d-e6c392c2f817" {
				t.Fatalf("provider ID %q", r.ProviderID)
			}
		}
	}
	// A server that cannot be reached is tried again.
	p := &Postmark{Token: NewSecret("server-token-0001"), endpoint: "http://127.0.0.1:1"}
	if got := queueOutcome(p.Send(ctx, testEmail())); got != "retry" {
		t.Fatalf("unreachable: %s", got)
	}
	// Without a token nothing is sent, for good.
	if got := queueOutcome((&Postmark{}).Send(ctx, testEmail())); got != "permanent" {
		t.Fatalf("no token: %s", got)
	}
}

func TestMailgunSendsTheMessageAndClassifiesErrors(t *testing.T) {
	ctx := appContext(t)
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{200, `{"id":"<20261210.1@mg.example.com>","message":"Queued. Thank you."}`, "sent"},
		{401, `Forbidden`, "permanent"},
		{400, `{"message":"to parameter is not a valid address"}`, "permanent"},
		{404, `{"message":"Domain not found: mg.example.com"}`, "permanent"},
		{429, `{"message":"Too many requests"}`, "retry"},
		{502, `Bad gateway`, "retry"},
	} {
		f := &fake{status: tc.status, body: tc.body}
		m := &Mailgun{Key: NewSecret("key-0001"), Domain: "mg.example.com", endpoint: f.start(t)}
		r := &Receipt{}
		err := m.Send(WithReceipt(ctx, r), testEmail())
		if got := queueOutcome(err); got != tc.want {
			t.Errorf("HTTP %d %s: %s (%v), want %s", tc.status, tc.body, got, err, tc.want)
		}
		user, pass, ok := f.last.BasicAuth()
		if !ok || user != "api" || pass != "key-0001" || f.last.URL.Path != "/v3/mg.example.com/messages.mime" {
			t.Fatalf("request %s %v", f.last.URL.Path, f.last.Header)
		}
		if tc.want == "sent" {
			if got := f.last.MultipartForm.Value["to"]; len(got) != 2 || got[0] != "ada@example.com" || got[1] != "audit@example.com" {
				t.Fatalf("to %v", got)
			}
			if !strings.Contains(f.sent, "Subject: Hello") || strings.Contains(f.sent, "audit@example.com") {
				t.Fatalf("message (Bcc must not be a header):\n%s", f.sent)
			}
			if r.ProviderID != "20261210.1@mg.example.com" {
				t.Fatalf("provider ID %q", r.ProviderID)
			}
		}
	}
	if MailgunEndpoint(MailgunEU) != "https://api.eu.mailgun.net" || MailgunEndpoint("") != "https://api.mailgun.net" {
		t.Fatal("regions")
	}
}
