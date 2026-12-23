package api

import (
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
)

// Webhooks serves /api/v1/webhooks (ADR 0045, phase 4), so infrastructure
// tools can manage the site's webhooks. The root package implements it with
// the same service as the admin. Each method is called only for a token
// whose scopes name @webhooks with the action (read, or update for a
// change), and that its role allows; an agent token never.
type Webhooks interface {
	// List answers GET /webhooks.
	List(r *web.Request, p access.Principal) *web.Response
	// Create answers POST /webhooks: the webhook and its secret, which is
	// shown this once.
	Create(r *web.Request, p access.Principal) *web.Response
	// Show answers GET /webhooks/{id}.
	Show(r *web.Request, p access.Principal, id string) *web.Response
	// Update answers PATCH /webhooks/{id}.
	Update(r *web.Request, p access.Principal, id string) *web.Response
	// Delete answers DELETE /webhooks/{id}.
	Delete(r *web.Request, p access.Principal, id string) *web.Response
	// Rotate answers POST /webhooks/{id}/rotate: the new secret, this once.
	Rotate(r *web.Request, p access.Principal, id string) *web.Response
	// Messages answers GET /webhooks/{id}/messages: the delivery log,
	// without bodies.
	Messages(r *web.Request, p access.Principal, id string) *web.Response
}

// webhookRoutes registers the webhooks' endpoints. No collection may be
// called "webhooks".
//
//	GET    /webhooks                  the webhooks, by name
//	POST   /webhooks                  {"name", "url", "events", …}: the webhook and its secret
//	GET    /webhooks/{id}
//	PATCH  /webhooks/{id}             every setting, as for create
//	DELETE /webhooks/{id}             with its delivery log
//	POST   /webhooks/{id}/rotate      {"overlap_hours": 24}: the new secret
//	GET    /webhooks/{id}/messages    ?status=&type=&since=&until=&limit=&offset=
func (h Handlers) webhookRoutes(authed *routing.Router) {
	if h.Webhooks == nil {
		return
	}
	w := h.Webhooks
	read := func(f func(r *web.Request, p access.Principal) *web.Response) web.Handler {
		return webhookScope(access.Read, f)
	}
	update := func(f func(r *web.Request, p access.Principal) *web.Response) web.Handler {
		return webhookScope(access.Update, f)
	}
	withID := func(f func(r *web.Request, p access.Principal, id string) *web.Response) func(r *web.Request, p access.Principal) *web.Response {
		return func(r *web.Request, p access.Principal) *web.Response { return f(r, p, r.PathValue("id")) }
	}
	authed.Get("/webhooks", read(w.List)).Name("webhooks")
	authed.Post("/webhooks", update(w.Create)).Name("webhooks.create")
	authed.Get("/webhooks/{id}", read(withID(w.Show))).Name("webhooks.show")
	authed.Patch("/webhooks/{id}", update(withID(w.Update))).Name("webhooks.update")
	authed.Delete("/webhooks/{id}", update(withID(w.Delete))).Name("webhooks.delete")
	authed.Post("/webhooks/{id}/rotate", update(withID(w.Rotate))).Name("webhooks.rotate")
	authed.Get("/webhooks/{id}/messages", read(withID(w.Messages))).Name("webhooks.messages")
}

// webhookScope lets through a token whose scopes name @webhooks with
// action. A token without scopes may do what its role allows everywhere
// else, but webhooks send the site's data elsewhere, so they need a token
// made for them (ADR 0045, section 7); and agents never manage webhooks.
// The service checks the role.
func webhookScope(action access.Action, f func(r *web.Request, p access.Principal) *web.Response) web.Handler {
	return func(r *web.Request) *web.Response {
		p := principal(r)
		if p.Kind != access.Token || p.Scopes == nil || p.Scopes.Agent || !scopeNames(p.Scopes, access.Webhooks, action) {
			text := i18n.M("server.webhooks.tokenScope", "action", access.ActionText(action))
			return Fail(&store.DeniedError{Decision: access.Decision{Reason: text.String(), Text: text}})
		}
		return f(r, p)
	}
}

// scopeNames reports whether the scopes name subject itself with action:
// "*" does not cover a system subject.
func scopeNames(s *access.Scopes, subject string, action access.Action) bool {
	for _, a := range s.Permissions[subject] {
		if a == action {
			return true
		}
	}
	return false
}
