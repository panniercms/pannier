package testkit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
)

// EventTypes are the types of the events rec received, in order.
func EventTypes(t *testing.T, rec *Receiver) []string {
	t.Helper()
	var out []string
	for _, r := range rec.Requests() {
		out = append(out, r.Payload(t).Type)
	}
	return out
}

// HookStrings is a JSON list of strings from a payload as []string.
func HookStrings(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// Received is a request a Receiver received.
type Received struct {
	Header http.Header
	Body   []byte
}

// Receiver answers webhooks with the status answer gives for the nth
// request (from 1), and keeps what it received.
type Receiver struct {
	t      *testing.T
	mu     sync.Mutex
	got    []Received
	answer func(n int, w http.ResponseWriter)
	// Srv is the receiver's server; its URL is the webhook's.
	Srv *httptest.Server
}

// NewReceiver starts a Receiver that answers 204 until told otherwise.
func NewReceiver(t *testing.T) *Receiver {
	r := &Receiver{t: t}
	r.Srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.got = append(r.got, Received{Header: req.Header.Clone(), Body: body})
		n, answer := len(r.got), r.answer
		r.mu.Unlock()
		if answer != nil {
			answer(n, w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(r.Srv.Close)
	return r
}

// Requests are the requests received so far.
func (r *Receiver) Requests() []Received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Received(nil), r.got...)
}

// AnswerWith makes f answer the requests from now on.
func (r *Receiver) AnswerWith(f func(n int, w http.ResponseWriter)) {
	r.mu.Lock()
	r.answer = f
	r.mu.Unlock()
}

// Payload is the body of a request, decoded.
type Payload struct {
	Format     int            `json:"format"`
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	OccurredAt string         `json:"occurred_at"`
	Site       string         `json:"site"`
	Actor      map[string]any `json:"actor"`
	Changeset  *string        `json:"changeset_id"`
	Data       map[string]any `json:"data"`
}

// Payload decodes the request's body.
func (r Received) Payload(t *testing.T) Payload {
	t.Helper()
	var p Payload
	if err := json.Unmarshal(r.Body, &p); err != nil {
		t.Fatalf("body %s: %v", r.Body, err)
	}
	return p
}

// SiteURL is the APP_URL of a WebhookApp.
const SiteURL = "https://site.example"

// WebhookApp is an application that may call loopback receivers, with an
// admin token.
func WebhookApp(t *testing.T, configure func(*pannier.Config), env ...string) (*laraveltest.Client, *pannier.Pannier, *laraveltest.Client) {
	t.Helper()
	vars := map[string]string{"PANNIER_WEBHOOKS_PRIVATE_HOSTS": "allow", "APP_URL": SiteURL}
	for i := 0; i+1 < len(env); i += 2 {
		vars[env[i]] = env[i+1]
	}
	client, cms := NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Text("notes", schema.Private),
		}})
		if configure != nil {
			configure(cfg)
		}
	}, laravel.Options{}, vars)
	return client, cms, client.WithToken(Token(t, client, "api@example.com", "admin"))
}

// CreateWebhook creates a webhook as the system and returns it with its secret.
func CreateWebhook(t *testing.T, client *laraveltest.Client, cms *pannier.Pannier, in webhooks.Input) (webhooks.Webhook, string) {
	t.Helper()
	w, secret, err := cms.System("Tests").Webhooks().Create(client.Context(), in)
	if err != nil {
		t.Fatalf("create webhook: %v", err)
	}
	return w, secret
}

// Deliver runs one delivery of the webhooks' outbox.
func Deliver(t *testing.T, client *laraveltest.Client, cms *pannier.Pannier) {
	t.Helper()
	if err := engine.Of(cms).DeliverWebhooks(client.Context()); err != nil {
		t.Fatalf("deliver: %v", err)
	}
}
