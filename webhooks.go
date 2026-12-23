package pannier

import (
	"context"
	"errors"
	"log/slog"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/event"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/webhooksvc"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
)

// Webhooks (ADR 0045). A listener that runs inside each write's
// transaction (laravel.ListenAtDispatch) writes one outbox row when an
// enabled webhook could match, so the row commits or rolls back with the
// write and a crash after the commit loses nothing. After the commit a
// delivery pass fans each event out: it matches the webhooks, checks that
// each one's role may read what the event is about, renders the body from
// the version's snapshot through the role's view, and inserts one message
// per webhook; then it sends the messages due, signed with Standard
// Webhooks v1. With a queue worker the commit dispatches the
// pannier.webhooks.deliver job, which runs a pass at once; the scheduler
// runs one every minute, which also makes the retries, and is the only
// sender on the sync connection.

// deliverWebhooksJob is the job a commit dispatches when a queue worker
// runs: one delivery pass at once.
type deliverWebhooksJob struct{}

// JobName is "pannier.webhooks.deliver".
func (deliverWebhooksJob) JobName() string { return brand.Slug + ".webhooks.deliver" }

// JobOptions: one try; the every-minute task is the safety net.
func (deliverWebhooksJob) JobOptions() queue.Options { return queue.Options{Tries: 1} }

// Handle runs a delivery pass.
func (deliverWebhooksJob) Handle(ctx context.Context) error {
	g := From(ctx)
	if g == nil {
		return queue.Fail(errors.New("pannier: the webhooks job found no Pannier in the application"))
	}
	_, err := g.hooks.Pass(ctx, 20*time.Second)
	return err
}

// deliverWebhooks fans out the events not yet fanned out and sends every
// message due. The scheduler runs it every minute on one server; it is
// also pannier:webhooks deliver.
func (g *Pannier) deliverWebhooks(ctx context.Context) error {
	return g.hooks.Deliver(ctx)
}

// syncDeclaredWebhooks brings the webhooks declared in Config.Webhooks
// into the database: it adds the missing ones, updates those whose
// settings or secret changed, and deletes those no longer declared, each
// with a version. pannier:migrate runs it; each process also runs it once
// before it first reads or delivers webhooks. Webhooks made in the admin
// are left as they are.
func (g *Pannier) syncDeclaredWebhooks(ctx context.Context) (webhooks.DeclaredSync, error) {
	r, err := g.hooks.SyncDeclared(ctx)
	return webhooks.DeclaredSync(r), err
}

// pruneWebhooks deletes the delivery log's messages past their retention
// and records webhooks.pruned. The scheduler runs it daily at 03:45.
func (g *Pannier) pruneWebhooks(ctx context.Context) error {
	return g.hooks.Prune(ctx)
}

// --- The service, wired to this installation ----------------------------------

// webhookLimits are package webhooks' lists and limits, for the service.
func webhookLimits() webhooksvc.Limits {
	return webhooksvc.Limits{
		Events: webhooks.Events, Families: webhooks.Families,
		MaxHeaders: webhooks.MaxHeaders, MaxConcurrency: webhooks.MaxConcurrency,
		RotationOverlaps: webhooks.RotationOverlaps, DefaultRotationOverlap: webhooks.DefaultRotationOverlap,
	}
}

// checkDeclared checks what New can of the declared webhooks.
func checkDeclared(reg *schema.Registry, list []webhooks.Declared) error {
	return webhooksvc.CheckDeclared(reg, declaredWebhooks(list), webhookLimits())
}

func declaredWebhooks(list []webhooks.Declared) []webhooksvc.Declared {
	out := make([]webhooksvc.Declared, len(list))
	for i, d := range list {
		out[i] = webhooksvc.Declared(d)
	}
	return out
}

// registerWebhooks starts the webhooks' service: it reads the environment
// for private hosts and an egress proxy.
func (g *Pannier) registerWebhooks(env *config.Env) error {
	raw := g.cfg.Webhooks
	svc := &webhooksvc.Service{
		Limits: webhookLimits(), Store: g.store, HasForms: g.hasForms, Job: deliverWebhooksJob{},
		Config: webhooksvc.Config{
			Concurrency: raw.Concurrency, LogRetention: raw.LogRetention, Timeout: raw.Timeout, MaxBodySize: raw.MaxBodySize,
			Declared: declaredWebhooks(raw.Declared), TimeoutSet: raw.Timeout != 0, LogRetentionSet: raw.LogRetention != 0,
		}.WithDefaults(),
		Failed: func(ctx context.Context, f webhooksvc.Failure) {
			dispatchWebhookEvent(ctx, webhooks.Failed{Webhook: f.Webhook, Message: f.Message, Reason: f.Reason, Final: f.Final})
		},
		Disabled: func(ctx context.Context, id, reason string) {
			dispatchWebhookEvent(ctx, webhooks.Disabled{Webhook: id, Reason: reason})
		},
	}
	if err := svc.Start(env); err != nil {
		return err
	}
	g.hooks = svc
	return nil
}

// submissionsErased drops the undelivered messages about erased
// submissions; the store calls it, and the service exists only once
// Register has run.
func (g *Pannier) submissionsErased(ctx context.Context, ids []string) error {
	return g.hooks.SubmissionsErased(ctx, ids)
}

// webhookListeners write the outbox inside each write's transaction.
func (g *Pannier) webhookListeners() []laravel.Listener {
	return []laravel.Listener{
		laravel.ListenAtDispatch(func(ctx context.Context, e Changed) error {
			return g.hooks.OutboxChanged(ctx, e.EventName(), webhooksvc.Change(e))
		}),
		laravel.ListenAtDispatch(func(ctx context.Context, e MediaChanged) error {
			return g.hooks.OutboxMedia(ctx, e.EventName(), webhooksvc.MediaChange(e))
		}),
		laravel.ListenAtDispatch(func(ctx context.Context, e ScheduleFailed) error {
			return g.hooks.OutboxScheduleFailed(ctx, e.EventName(), webhooksvc.ScheduleFailure(e))
		}),
	}
}

// dispatchWebhookEvent dispatches an event for applications; a listener's
// error is reported, never returned to the sender.
func dispatchWebhookEvent(ctx context.Context, e any) {
	if !hasApp(ctx) {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			slog.WarnContext(ctx, "pannier: a webhook event could not be dispatched", "panic", p)
		}
	}()
	if err := event.Dispatch(ctx, e); err != nil {
		laravel.Report(ctx, err)
	}
}

// webhookInput is in as the service takes it.
func webhookInput(in webhooks.Input) webhooksvc.Input {
	out := webhooksvc.Input{
		Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales, ReadsAs: in.ReadsAs,
		IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues, Concurrency: in.Concurrency,
	}
	if in.Headers != nil {
		out.Headers = make([]webhooksvc.Header, len(in.Headers))
		for i, h := range in.Headers {
			out.Headers[i] = webhooksvc.Header(h)
		}
	}
	return out
}
