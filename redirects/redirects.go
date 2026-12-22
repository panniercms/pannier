// Package redirects is the site's redirects (ADR 0033, phase 3). The rules
// are records of a collection Pannier provides, so they have versions,
// history, the table, roles, REST, backups and the audit log like any
// other. A built-in hook checks each rule as it is saved; another adds a
// rule when a published record's address changes. See docs/seo.md.
//
// Add the collection to the site's configuration:
//
//	Collections: []*schema.Collection{Articles, Pages, Settings, redirects.Collection()},
//
// Pannier answers requests with the rules, and pannier's
// Pannier.RecordMoved adds one when an application moves a page itself.
package redirects

import (
	"context"

	"github.com/panniercms/pannier/internal/missingpages"
	internalredirects "github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/schema"
)

// Name is the name of the collection Collection returns, unless the
// application renames it.
const Name = "redirects"

// DefaultMaxRegex is how many redirects may match by regular expression
// unless Site.MaxRegexRedirects says otherwise.
const DefaultMaxRegex = 200

// The limits of the log of missing pages (ADR 0033), which Pannier keeps
// beside the redirects while the site is indexed, unless Site.NoMissingPages
// turns it off. See docs/seo.md#missing-pages.
const (
	// MissingPagesMaxRows is how many paths the log holds; past it, new
	// paths are dropped and pannier:doctor says the log is full.
	MissingPagesMaxRows = missingpages.MaxRows
	// MissingPagesRetention is how long a path is kept after it was last
	// asked for. The daily prune also deletes the paths asked for once and
	// not in the last week while the log holds more than 4,000, and the
	// paths a redirect now matches.
	MissingPagesRetention = missingpages.Retention
	// MissingPagesPerMinute is how many new paths the site logs a minute,
	// and MissingPagesPerAddress how many one client address may add.
	// Paths already in the log always count.
	MissingPagesPerMinute  = missingpages.NewPerMinute
	MissingPagesPerAddress = missingpages.NewPerAddress
)

// Collection returns the redirects collection (ADR 0033): add it to
// Config.Collections to give the site redirects that editors manage, and
// automatic ones when a published page's address changes.
//
//	Collections: []*schema.Collection{Articles, Pages, Settings, redirects.Collection()},
//
// Each record is a rule: from (a path, or a pattern), match (exact, prefix
// or regex), to (a path or address) or to_record (a page, "collection:id",
// which the redirect follows when it moves again), status (301, 302, 307,
// 308 or 410), source (manual or automatic), force and note. A site the
// application renders answers with them where it would answer 404; a front
// end elsewhere asks GET /api/v1/seo/redirect.
func Collection() *schema.Collection {
	c := internalredirects.Collection()
	c.Icon = "signpost"
	internalredirects.Provide(c)
	return c
}

// WithoutAuto returns a context whose publishes (and saves, in a
// collection without drafts) add no automatic redirect, as when an editor
// unticks "Add a redirect" in the publish dialog.
func WithoutAuto(ctx context.Context) context.Context {
	return internalredirects.SkipAuto(ctx)
}
