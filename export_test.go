package pannier

import (
	"context"
	"crypto/x509"

	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/webhooksvc"
	"github.com/panniercms/pannier/store"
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
