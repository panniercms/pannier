package pannier

import (
	"context"
	"crypto/x509"
	"net/http"

	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/webhooksvc"
)

// CacheTablesMigration is cacheTablesMigration, for the external tests,
// which run it again under their own DB_CACHE_TABLE.
var CacheTablesMigration = cacheTablesMigration

// PauseWebhooksAfterRestore is what pannier:restore does to webhooks, at
// the application's time.
func PauseWebhooksAfterRestore(ctx context.Context) (int, error) {
	return webhooksvc.PauseAfterRestore(ctx, clock.Now(ctx))
}

// OutboxMailFailed is what the email log does when an email fails.
func (g *Pannier) OutboxMailFailed(ctx context.Context, id, mailable, reason string, final bool) error {
	return g.hooks.OutboxMailFailed(ctx, id, mailable, reason, final)
}

// RecordSchemaApplied is what pannier:migrate records after a run.
func (g *Pannier) RecordSchemaApplied(ctx context.Context, changes store.PlanCollections) error {
	return g.commands().RecordSchemaApplied(ctx, 0, nil, changes, false)
}

// SetMailAlertRoots makes the mail alert webhook trust pool, for an
// httptest TLS server.
func (g *Pannier) SetMailAlertRoots(pool *x509.CertPool) { g.mailAlerts.Webhook.RootCAs = pool }

// SetMailResolver makes the Domain check read DNS from r.
func (g *Pannier) SetMailResolver(r mailsettings.Resolver) { g.mailTester.Resolver = r }

// CheckAI is pannier:doctor's look at AI (ADR 0053).
func (g *Pannier) CheckAI(e *doctor.Env) []doctor.Result { return g.checkAI(e) }

// SetAIEnv replaces the environment AI reads (ADR 0053), for a test of
// its locks and checks.
func (g *Pannier) SetAIEnv(env *ai.Env) { g.ai.Env = env }

// SetCalendarClient makes calendar sync fetch with c, a client that
// reaches an httptest server (testkit.CalendarClient), in place of the
// guarded one.
func (g *Pannier) SetCalendarClient(c *http.Client) { g.calendars.Fetcher.Client = c }

// CalendarService is calendar sync's service, for tests that call it
// directly: a fetch held while the calendar is removed, a seed's import.
func (g *Pannier) CalendarService() *calendar.Service { return g.calendars }

// CheckCalendars runs pannier:doctor's look at calendar sync.
func (g *Pannier) CheckCalendars(e *doctor.Env) []doctor.Result { return g.checkCalendars(e) }

// QueueTablesMigration and WorkflowTablesMigration are the migrations of
// Laravel Go's queue and workflow tables, for the external tests.
var (
	QueueTablesMigration    = queueTablesMigration
	WorkflowTablesMigration = workflowTablesMigration
)
