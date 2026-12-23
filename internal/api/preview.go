package api

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
)

// Preview tokens on the API (ADR 0032). A site checks a token, and reads
// the record it names, with Authorization: Bearer pannier_pv1_…. The token
// reads that one record, as GET /{collection}/{id} with expand and fields:
// the working copy with the editor's unsaved values. Any other route
// answers 403.

// PreviewReader checks preview tokens and reads with them; Pannier gives
// it, and without one a preview token is refused like any wrong token.
type PreviewReader interface {
	CheckPreview(ctx context.Context, token string) (access.Principal, preview.Claims, error)
	ReadPreview(ctx context.Context, p access.Principal, claims preview.Claims, opts store.ReadOptions) (store.Record, error)
}

// oneRecord is the answer to a preview token on any other route.
const oneRecord = "A preview token reads one record only."

type previewKey struct{}

// previewing is the token a request reads with.
type previewing struct {
	p      access.Principal
	claims preview.Claims
}

// previewOf returns the preview token a request reads with, if any.
func previewOf(r *web.Request) (previewing, bool) {
	pv, ok := r.Context().Value(previewKey{}).(previewing)
	return pv, ok
}

// previewGate lets a preview token through to the read of its one record,
// and refuses it everywhere else. A request without one passes.
type previewGate struct{ h Handlers }

func (m previewGate) Handle(r *web.Request, next web.Next) *web.Response {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !preview.IsToken(token) {
		return next(r)
	}
	if m.h.Preview == nil {
		return message(http.StatusUnauthorized, "Preview tokens are not accepted here.")
	}
	if r.Method != http.MethodGet || !r.RouteIs("pannier.api.show") {
		return message(http.StatusForbidden, oneRecord)
	}
	p, claims, err := m.h.Preview.CheckPreview(r, token)
	if err != nil {
		return Fail(err)
	}
	if r.PathValue("collection") != claims.Collection || r.PathValue("id") != claims.Record {
		return message(http.StatusForbidden, oneRecord)
	}
	return next(r.WithContext(contextWithPreview(r, previewing{p: p, claims: claims})))
}

func contextWithPreview(r *web.Request, pv previewing) context.Context {
	return context.WithValue(r.Context(), previewKey{}, pv)
}

// showPreview answers the read of a preview token's record.
func (h Handlers) showPreview(r *web.Request, pv previewing) *web.Response {
	q := r.URL.Query()
	if q.Has("version") || q.Has("at") {
		return message(http.StatusForbidden, oneRecord)
	}
	opts, errs := ParseRead(q)
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	record, err := h.Preview.ReadPreview(r, pv.p, pv.claims, opts)
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}
