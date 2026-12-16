package pannier

import (
	"context"
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/webhooks"
)

// Webhooks through the local API (ADR 0045, section 7), for an
// application's own dashboard or setup code. Every call checks
// access.Webhooks as the admin does: read to list and read the log, update
// to change anything. There are no agent tools for webhooks: they send
// data off the site.

// WebhookService reads and changes the webhooks, as one principal.
type WebhookService struct {
	g *Pannier
	// p is who asks, or nil for the user signed in to the admin in the
	// context.
	p *access.Principal
}

// Webhooks returns the webhooks as the user signed in to the admin in
// each call's context (pass the request):
//
//	list, err := pannier.From(r).Webhooks().List(r)
func (g *Pannier) Webhooks() *WebhookService { return &WebhookService{g: g} }

// Webhooks returns the webhooks as the content's principal, such as
// g.System("Setup").Webhooks() in a seeder.
func (c *Content) Webhooks() *WebhookService {
	p := c.p
	return &WebhookService{g: c.g, p: &p}
}

func (s *WebhookService) principal(ctx context.Context) (access.Principal, error) {
	if s.p != nil {
		return *s.p, nil
	}
	return viewer(ctx)
}

// List returns every webhook, by name.
func (s *WebhookService) List(ctx context.Context) ([]Webhook, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return nil, err
	}
	return s.g.hooks.List(ctx, p)
}

// Get returns one webhook.
func (s *WebhookService) Get(ctx context.Context, id string) (Webhook, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return Webhook{}, err
	}
	return s.g.hooks.Get(ctx, p, id)
}

// Create adds a webhook, enabled, and returns it with its secret
// ("whsec_…"), which is never shown again: hand it to the receiver now.
func (s *WebhookService) Create(ctx context.Context, in WebhookInput) (Webhook, string, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return Webhook{}, "", err
	}
	return s.g.hooks.Create(s.origin(ctx), p, webhookInput(in))
}

// Update replaces a webhook's settings.
func (s *WebhookService) Update(ctx context.Context, id string, in WebhookInput) (Webhook, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return Webhook{}, err
	}
	return s.g.hooks.Update(s.origin(ctx), p, id, webhookInput(in))
}

// Delete deletes a webhook and its delivery log.
func (s *WebhookService) Delete(ctx context.Context, id string) error {
	p, err := s.principal(ctx)
	if err != nil {
		return err
	}
	return s.g.hooks.Delete(s.origin(ctx), p, id)
}

// Pause pauses a webhook: its messages wait.
func (s *WebhookService) Pause(ctx context.Context, id string) (Webhook, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return Webhook{}, err
	}
	return s.g.hooks.Pause(s.origin(ctx), p, id)
}

// Resume turns a paused or disabled webhook on again; discard deletes the
// messages that waited instead of sending them.
func (s *WebhookService) Resume(ctx context.Context, id string, discard bool) (Webhook, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return Webhook{}, err
	}
	w, _, err := s.g.hooks.Resume(s.origin(ctx), p, id, discard)
	return w, err
}

// RotateSecret makes a new secret and returns it, shown this once; the old
// one keeps signing for overlap, one of RotationOverlaps.
func (s *WebhookService) RotateSecret(ctx context.Context, id string, overlap time.Duration) (string, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return "", err
	}
	return s.g.hooks.RotateSecret(s.origin(ctx), p, id, overlap)
}

// Test sends a webhook.test event now and returns how it went.
func (s *WebhookService) Test(ctx context.Context, id string) (WebhookTestResult, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return WebhookTestResult{}, err
	}
	r, err := s.g.hooks.Test(s.origin(ctx), p, id)
	return WebhookTestResult(r), err
}

// Redeliver sends a delivered or failed message again, with the same
// webhook-id and a fresh signature.
func (s *WebhookService) Redeliver(ctx context.Context, messageID string) (WebhookTestResult, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return WebhookTestResult{}, err
	}
	r, err := s.g.hooks.Redeliver(s.origin(ctx), p, messageID)
	return WebhookTestResult(r), err
}

// WebhookMessageQuery selects a webhook's messages.
type WebhookMessageQuery struct {
	// Status is pending, delivered or failed; empty for every one.
	Status string
	// Type is an event's name, such as record.published.
	Type         string
	Since, Until time.Time
	Limit        int
	Offset       int
}

// Messages reads a webhook's delivery log, newest first, and how many
// messages the query selects.
func (s *WebhookService) Messages(ctx context.Context, webhookID string, q WebhookMessageQuery) ([]WebhookMessage, int, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return nil, 0, err
	}
	query := webhooks.Query{WebhookID: webhookID, Type: q.Type, Since: q.Since, Until: q.Until, Limit: q.Limit, Offset: q.Offset}
	if q.Status != "" {
		query.Status = []string{q.Status}
	}
	if query.Limit <= 0 {
		query.Limit = 50
	}
	page, err := s.g.hooks.Messages(ctx, p, query)
	return page.Items, page.Total, err
}

// Attempts returns a message's attempts, oldest first.
func (s *WebhookService) Attempts(ctx context.Context, messageID string) ([]WebhookAttempt, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return nil, err
	}
	_, attempts, err := s.g.hooks.Message(ctx, p, messageID)
	return attempts, err
}

// origin marks the changes as made through the local API, unless ctx
// says otherwise.
func (s *WebhookService) origin(ctx context.Context) context.Context {
	return (&Content{g: s.g}).origin(ctx)
}
