package pannier

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/date"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/backup"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/commands"
	"github.com/panniercms/pannier/internal/store"
)

// The scheduled tasks that keep the data in check: each has a name, which
// the scheduler in Register and the command that does the same by hand
// share, and a method the scheduler calls. The commands are in
// internal/commands.

// The audit log (ADR 0031): retention and export from the command line.
// The log itself is written by the audit package, version.Append and the
// places that sign people in, check tokens and run commands.

// DefaultAuditRetention is how long the audit log keeps events by default.
const DefaultAuditRetention = 365 * 24 * time.Hour

// pruneAudit deletes the audit events older than Config.AuditRetention,
// clears the IP addresses and user agents of older changesets, and records
// that it did as audit.pruned. Versions are never pruned. The scheduler
// runs it daily.
func (g *Pannier) pruneAudit(ctx context.Context) error {
	_, _, err := commands.PruneAudit(audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()}), g.cfg.AuditRetention)
	return err
}

// Token expiry notifications (ADR 0042 phase 2, with ADR 0031's token
// expiry): once a day, the owner of each token that expires within seven
// days is told once, and told again once it has expired. A service
// account's tokens are told to the people who manage it.

// notifyTokenExpiry notifies the owners of tokens that expire within seven
// days or have expired, once each. The scheduler runs it daily at 03:30.
func (g *Pannier) notifyTokenExpiry(ctx context.Context) error {
	_, err := g.notifier().TokenExpiry(audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()}))
	return err
}

// Applications (ADR 0050, docs/applications.md): data collections, rules,
// sequences and creates made safe to repeat. Most of it lives in packages
// schema and store; this file has the daily prune of idempotency keys.

// pruneIdempotency deletes the idempotency keys of creates older than
// store.IdempotencyRetention. The scheduler runs it daily.
func (g *Pannier) pruneIdempotency(ctx context.Context) error {
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	n, err := store.PruneIdempotency(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "pannier: forgot old idempotency keys", "count", n)
	}
	return nil
}

// publishDueTask carries out every schedule that is due (see
// store.Store.PublishDue), logs what it did, and dispatches ScheduleFailed
// for each schedule that failed. Laravel Go's scheduler runs it every
// minute; a schedule missed while the scheduler was not running runs on the
// next pass.
func (g *Pannier) publishDueTask(ctx context.Context) error {
	result, err := g.publishDue(ctx)
	for _, sc := range result.Done {
		slog.InfoContext(ctx, "pannier: carried out a schedule", "collection", sc.Collection, "id", sc.RecordID, "action", sc.Action, "set_by", sc.ActorName)
	}
	for _, sc := range result.Failed {
		slog.WarnContext(ctx, "pannier: a schedule failed", "collection", sc.Collection, "id", sc.RecordID, "action", sc.Action, "set_by", sc.ActorName, "reason", sc.Error)
	}
	return err
}

// publishDue carries out the schedules that are due and dispatches
// ScheduleFailed for the ones that failed. The scheduled task and the
// command both use it.
func (g *Pannier) publishDue(ctx context.Context) (store.DueResult, error) {
	// The scheduler's changesets say so; the command by hand is a command.
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	backup.BeatSchedule(ctx)
	result, err := g.store.PublishDue(ctx, date.Now(ctx))
	dispatchFailures(ctx, result.Failed)
	return result, err
}

// pruneNotifications deletes read notifications 30 days after they were
// read, unread ones 90 days after their latest occurrence, and beyond a
// user's newest 500 the oldest, and records notifications.pruned in the
// audit log. The scheduler runs it daily at 03:25.
func (g *Pannier) pruneNotifications(ctx context.Context) error {
	_, err := commands.PruneNotifications(audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()}))
	return err
}

// pruneAccountLinks deletes the invite and reset links spent, revoked or
// expired more than 30 days ago (ADR 0038, section 1). The audit log keeps
// their history. The scheduler runs it daily.
func (g *Pannier) pruneAccountLinks(ctx context.Context) error {
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	_, err := accounts.PruneLinks(ctx, clock.Now(ctx).Add(-accounts.LinkRetention))
	return err
}
