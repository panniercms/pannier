// Package engine is the door to a *pannier.Pannier that Pannier's own
// packages and tests use and sites cannot (ADR 0056): the store, and the
// work the scheduler and the admin do. The root package fills Of in, as it
// alone sees inside a Pannier.
package engine

import (
	"context"
	"io"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/webhooks"
)

// Engine is a Pannier's inside.
type Engine interface {
	Store() *store.Store
	PublishDue(ctx context.Context) error
	FetchCalendars(ctx context.Context) error
	DeliverWebhooks(ctx context.Context) error
	SyncDeclaredWebhooks(ctx context.Context) (webhooks.DeclaredSync, error)
	ServeStdio(ctx context.Context, plain string, in io.ReadCloser, out io.WriteCloser) error
	CheckPreview(ctx context.Context, token string) (access.Principal, preview.Claims, error)
	SavePreviewValues(ctx context.Context, p access.Principal, token string, values map[string]any) ([]string, error)
}

// Of returns the inside of a *pannier.Pannier.
var Of func(pannier any) Engine

// Store returns the store of a *pannier.Pannier.
func Store(pannier any) *store.Store { return Of(pannier).Store() }
