package pannier

import (
	"context"

	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// The redirects' names before they moved to package pannier/redirects
// (ADR 0054, step 2). They go in the next release. go fix -inline ./...
// rewrites a site's uses of them. See docs/upgrading.md.

// RedirectsCollection is the name of the collection Redirects returns.
//
// Deprecated: use redirects.Name.
//
//go:fix inline
const RedirectsCollection = redirects.Name

// DefaultMaxRegexRedirects is how many redirects may match by regular
// expression unless Site.MaxRegexRedirects says otherwise.
//
// Deprecated: use redirects.DefaultMaxRegex.
//
//go:fix inline
const DefaultMaxRegexRedirects = redirects.DefaultMaxRegex

// Redirects returns the redirects collection.
//
// Deprecated: use redirects.Collection.
//
//go:fix inline
func Redirects() *schema.Collection {
	return redirects.Collection()
}

// WithoutAutoRedirects returns a context whose publishes add no automatic
// redirect.
//
// Deprecated: use redirects.WithoutAuto.
//
//go:fix inline
func WithoutAutoRedirects(ctx context.Context) context.Context {
	return redirects.WithoutAuto(ctx)
}
