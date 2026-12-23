package pannier

import (
	"context"
	"io"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/webhooks"
)

// inside is what Pannier's own packages and tests reach in a Pannier, and
// sites do not (package engine).
type inside struct{ g *Pannier }

func init() { engine.Of = func(g any) engine.Engine { return inside{g.(*Pannier)} } }

func (in inside) Store() *store.Store                       { return in.g.store }
func (in inside) PublishDue(ctx context.Context) error      { return in.g.publishDueTask(ctx) }
func (in inside) FetchCalendars(ctx context.Context) error  { return in.g.fetchCalendars(ctx) }
func (in inside) DeliverWebhooks(ctx context.Context) error { return in.g.deliverWebhooks(ctx) }
func (in inside) SyncDeclaredWebhooks(ctx context.Context) (webhooks.DeclaredSync, error) {
	return in.g.syncDeclaredWebhooks(ctx)
}
func (in inside) ServeStdio(ctx context.Context, plain string, r io.ReadCloser, w io.WriteCloser) error {
	return in.g.serveStdio(ctx, plain, r, w)
}
func (in inside) CheckPreview(ctx context.Context, token string) (access.Principal, preview.Claims, error) {
	return in.g.checkPreview(ctx, token)
}
func (in inside) SavePreviewValues(ctx context.Context, p access.Principal, token string, values map[string]any) ([]string, error) {
	return in.g.savePreviewValues(ctx, p, token, values)
}
