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

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/internal/webhooksvc"
	"github.com/panniercms/pannier/schema"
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

// WebhooksConfig sets the delivery of webhooks (ADR 0045, section 7). The
// zero value suits production. The webhooks themselves are data, edited
// in the admin's Webhooks tool.
type WebhooksConfig struct {
	// Concurrency is how many requests the site sends at once, across
	// every webhook. It defaults to 16.
	Concurrency int
	// LogRetention is how long the delivery log keeps a message. It
	// defaults to 30 days.
	LogRetention time.Duration
	// Timeout is how long one request may take. It defaults to 10
	// seconds, and may be at most 30.
	Timeout time.Duration
	// MaxBodySize is the largest body sent with the record, in bytes;
	// above it the record is left out (record_omitted: too_large). It
	// defaults to 256 KB.
	MaxBodySize int
	// Declared are webhooks kept in code rather than made in the admin
	// (ADR 0045, phase 4); see DeclaredWebhook. Their secrets come from
	// the environment.
	Declared []DeclaredWebhook
}

// WebhookFailed is dispatched after a failed attempt to deliver a
// webhook's message, with Final when no attempt is left. It carries IDs
// and a failure code, never the body or the response.
type WebhookFailed struct {
	Webhook string
	Message string
	// Reason is the failure's code: timeout, refused, dns, tls, redirect,
	// status_4xx, status_5xx, too_large, blocked_address or other.
	Reason string
	Final  bool
}

// WebhookDisabled is dispatched when a webhook is turned off for failing
// (72 hours without a successful delivery) or gone (a 410 from the
// receiver).
type WebhookDisabled struct {
	Webhook string
	Reason  string
}

// WebhookEvents lists the events a webhook may subscribe to, by name; a
// webhook may also take a whole family from WebhookFamilies. webhook.test
// is sent by Send test only. Names are public API: new ones may be added
// in a minor release, none is ever renamed.
var WebhookEvents = []string{
	"record.created", "record.updated", "record.deleted", "record.published", "record.unpublished",
	"record.scheduled", "record.unscheduled", "schedule.failed",
	"media.created", "media.updated", "media.deleted",
	"submission.created", "submission.updated", "submission.deleted",
	"review.requested", "review.approved", "review.changes_requested",
	"comment.created", "comment.resolved", "comment.reopened",
	"mail.failed", "schema.applied", "release.published",
}

// WebhookFamilies are the families a webhook may subscribe to as a whole.
// "*" alone is never offered, so a family added later never flows to a
// receiver that did not ask for it.
var WebhookFamilies = []string{"record.*", "media.*", "schedule.*", "submission.*", "review.*", "comment.*", "mail.*", "schema.*", "release.*"}

// WebhooksDeliverTask names the scheduled task that delivers webhooks
// every minute, and WebhooksPruneTask the one that applies the delivery
// log's retention.
const (
	WebhooksDeliverTask = brand.Slug + ":webhooks deliver"
	WebhooksPruneTask   = brand.Slug + ":webhooks prune"
)

// Webhook is a webhook, without its secret.
type Webhook = webhooks.Webhook

// WebhookMessage is a row of a webhook's delivery log, and WebhookAttempt
// one attempt at it.
type (
	WebhookMessage = webhooks.Message
	WebhookAttempt = webhooks.Attempt
)

// WebhookInput is a webhook's settings, as the admin's form, the command
// and the local API send them.
type WebhookInput struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Events are names from WebhookEvents and families from
	// WebhookFamilies, at least one.
	Events []string `json:"events"`
	// Collections limit the webhook to these collections; empty means
	// every collection its role may read.
	Collections []string `json:"collections"`
	// Locales limit it to changes that touch these content locales; empty
	// means every locale.
	Locales []string `json:"locales"`
	// ReadsAs is the role the webhook reads as, "public" by default: it
	// receives only what that role may read through the API. A person may
	// choose only a role their own role covers.
	ReadsAs string `json:"reads_as"`
	// IncludeRecord adds the record, as the role reads it, to each
	// message.
	IncludeRecord bool `json:"include_record"`
	// IncludeDrafts sends the saves of working copies (record.created and
	// record.updated in a collection with drafts), when the role may
	// preview them.
	IncludeDrafts bool `json:"include_drafts"`
	// IncludeValues adds a visitor's answers to submission.created, when
	// the role may read the form's submissions and the URL is https://;
	// sensitive answers are never sent (ADR 0034, section 6).
	IncludeValues bool `json:"include_values"`
	// Concurrency is how many requests the webhook may have in flight, 1
	// (the default) to 8.
	Concurrency int `json:"concurrency"`
	// Headers are custom headers, such as Authorization, stored encrypted.
	// A header whose Value is empty keeps the value saved; a header left
	// out is removed. Nil keeps every header as it is.
	Headers []WebhookHeader `json:"headers"`
}

// WebhookHeader is a custom header.
type WebhookHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Limits of a webhook.
const (
	MaxWebhookHeaders     = 10
	MaxWebhookConcurrency = 8
	maxWebhookName        = 80
	maxWebhookURL         = 2000
	maxHeaderValue        = 2000
)

// RotationOverlaps are how long an old secret may keep signing after a
// rotation: not at all, an hour, a day (the default) or a week.
var RotationOverlaps = []time.Duration{0, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// DefaultRotationOverlap is the overlap a rotation keeps by default.
const DefaultRotationOverlap = 24 * time.Hour

// WebhookTestResult is how a Send test went.
type WebhookTestResult struct {
	MessageID string `json:"message_id"`
	// Delivered says the receiver answered 2xx.
	Delivered bool `json:"delivered"`
	// Status is the response's code, 0 without a response.
	Status int `json:"status"`
	// Error is the failure's code, "" when delivered, and Detail adds a
	// few words (a redirect's Location).
	Error      string `json:"error"`
	Detail     string `json:"detail"`
	DurationMS int    `json:"duration_ms"`
	// Response is the first 1 KB of the response's body.
	Response string `json:"response"`
}

// DeclaredWebhook is a webhook kept in the application's code, in
// Config.Webhooks.Declared:
//
//	Declared: []pannier.DeclaredWebhook{{
//		Name:      "CDN purge",
//		URL:       "https://cdn.example.com/hooks/purge",
//		Events:    []string{"record.published", "record.unpublished", "record.deleted"},
//		SecretEnv: "CDN_WEBHOOK_SECRET",
//	}}
//
// The admin shows it read-only, marked as declared in code, with its log,
// Send test, Redeliver, Pause and Resume.
type DeclaredWebhook struct {
	// Name identifies the webhook: renaming it in code makes a new webhook
	// and deletes the old one with its delivery log. It must be unique
	// among the declared webhooks.
	Name string
	// URL is where messages go. When the URL carries a token in its path
	// or query, leave it empty and name the environment variable that
	// holds it in URLEnv instead.
	URL    string
	URLEnv string
	// Events are names from WebhookEvents and families from
	// WebhookFamilies, at least one.
	Events []string
	// Collections and Locales limit the webhook as in the admin; empty
	// means every collection its role may read, and every locale.
	Collections []string
	Locales     []string
	// ReadsAs is the role the webhook reads as; Public when empty.
	ReadsAs access.Role
	// IncludeRecord, IncludeDrafts and IncludeValues are the admin's
	// Include checkboxes.
	IncludeRecord bool
	IncludeDrafts bool
	IncludeValues bool
	// Concurrency is how many requests it may have in flight, 1 (the
	// default) to 8.
	Concurrency int
	// SecretEnv names the environment variable holding the signing secret,
	// "whsec_" and the base64 of 24 to 64 random bytes (pannier:webhooks
	// secret prints one). It is required. Changing the variable's value
	// rotates the secret: the old one keeps signing beside the new one for
	// 24 hours.
	SecretEnv string
	// HeaderEnv adds custom headers, by name, each with the environment
	// variable holding its value, such as {"Authorization":
	// "CDN_WEBHOOK_AUTH"}.
	HeaderEnv map[string]string
}

// DeliverWebhooks is the job a commit dispatches when a queue worker
// runs: one delivery pass at once.
type DeliverWebhooks struct{}

// JobName is "pannier.webhooks.deliver".
func (DeliverWebhooks) JobName() string { return brand.Slug + ".webhooks.deliver" }

// JobOptions: one try; the every-minute task is the safety net.
func (DeliverWebhooks) JobOptions() queue.Options { return queue.Options{Tries: 1} }

// Handle runs a delivery pass.
func (DeliverWebhooks) Handle(ctx context.Context) error {
	g := From(ctx)
	if g == nil {
		return queue.Fail(errors.New("pannier: the webhooks job found no Pannier in the application"))
	}
	_, err := g.hooks.Pass(ctx, 20*time.Second)
	return err
}

// DeliverWebhooks fans out the events not yet fanned out and sends every
// message due. The scheduler runs it every minute on one server; it is
// also pannier:webhooks deliver.
func (g *Pannier) DeliverWebhooks(ctx context.Context) error {
	return g.hooks.Deliver(ctx)
}

// PassResult says what a delivery pass did.
type PassResult struct {
	Events    int
	Messages  int
	Delivered int
	Failed    int
}

// DeclaredSync says what SyncDeclaredWebhooks changed.
type DeclaredSync struct {
	Added, Updated, Rotated, Removed int
}

// SyncDeclaredWebhooks brings the webhooks declared in Config.Webhooks
// into the database: it adds the missing ones, updates those whose
// settings or secret changed, and deletes those no longer declared, each
// with a version. pannier:migrate runs it; each process also runs it once
// before it first reads or delivers webhooks. Webhooks made in the admin
// are left as they are.
func (g *Pannier) SyncDeclaredWebhooks(ctx context.Context) (DeclaredSync, error) {

	r, err := g.hooks.SyncDeclared(ctx)
	return DeclaredSync(r), err
}

// PruneWebhooks deletes the delivery log's messages past their retention
// and records webhooks.pruned. The scheduler runs it daily at 03:45.
func (g *Pannier) PruneWebhooks(ctx context.Context) error {

	return g.hooks.Prune(ctx)
}

// --- The service, wired to this installation ----------------------------------

// webhookLimits are the lists and limits above, for the service.
func webhookLimits() webhooksvc.Limits {
	return webhooksvc.Limits{
		Events: WebhookEvents, Families: WebhookFamilies,
		MaxHeaders: MaxWebhookHeaders, MaxConcurrency: MaxWebhookConcurrency,
		RotationOverlaps: RotationOverlaps, DefaultRotationOverlap: DefaultRotationOverlap,
	}
}

// checkDeclared checks what New can of the declared webhooks.
func checkDeclared(reg *schema.Registry, list []DeclaredWebhook) error {
	return webhooksvc.CheckDeclared(reg, declaredWebhooks(list), webhookLimits())
}

func declaredWebhooks(list []DeclaredWebhook) []webhooksvc.Declared {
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
		Limits: webhookLimits(), Store: g.store, HasForms: g.hasForms, Job: DeliverWebhooks{},
		Config: webhooksvc.Config{
			Concurrency: raw.Concurrency, LogRetention: raw.LogRetention, Timeout: raw.Timeout, MaxBodySize: raw.MaxBodySize,
			Declared: declaredWebhooks(raw.Declared), TimeoutSet: raw.Timeout != 0, LogRetentionSet: raw.LogRetention != 0,
		}.WithDefaults(),
		Failed: func(ctx context.Context, f webhooksvc.Failure) {
			dispatchWebhookEvent(ctx, WebhookFailed{Webhook: f.Webhook, Message: f.Message, Reason: f.Reason, Final: f.Final})
		},
		Disabled: func(ctx context.Context, id, reason string) {
			dispatchWebhookEvent(ctx, WebhookDisabled{Webhook: id, Reason: reason})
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
func webhookInput(in WebhookInput) webhooksvc.Input {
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
