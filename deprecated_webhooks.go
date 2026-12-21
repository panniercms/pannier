package pannier

import "github.com/panniercms/pannier/webhooks"

// The webhooks' names before they moved to package pannier/webhooks (ADR
// 0054, step 5). They go in the next release. go fix -inline ./...
// rewrites a site's uses of them, but WebhookEvents, WebhookFamilies and
// RotationOverlaps, variables, which it leaves alone: write
// webhooks.Events, webhooks.Families and webhooks.RotationOverlaps
// instead. WebhookService, DeliverWebhooks, SyncDeclaredWebhooks,
// PruneWebhooks, Content.Webhooks and Pannier.Webhooks keep their names.
// See docs/upgrading.md.

// WebhooksConfig sets the delivery of webhooks.
//
// Deprecated: use webhooks.Config.
//
//go:fix inline
type WebhooksConfig = webhooks.Config

// DeclaredWebhook is a webhook kept in the application's code.
//
// Deprecated: use webhooks.Declared.
//
//go:fix inline
type DeclaredWebhook = webhooks.Declared

// DeclaredSync says what SyncDeclaredWebhooks changed.
//
// Deprecated: use webhooks.DeclaredSync.
//
//go:fix inline
type DeclaredSync = webhooks.DeclaredSync

// Webhook is a webhook, without its secret.
//
// Deprecated: use webhooks.Webhook.
//
//go:fix inline
type Webhook = webhooks.Webhook

// WebhookAttempt is one attempt at delivering a message.
//
// Deprecated: use webhooks.Attempt.
//
//go:fix inline
type WebhookAttempt = webhooks.Attempt

// WebhookMessage is a row of a webhook's delivery log.
//
// Deprecated: use webhooks.Message.
//
//go:fix inline
type WebhookMessage = webhooks.Message

// WebhookMessageQuery selects a webhook's messages.
//
// Deprecated: use webhooks.MessageQuery.
//
//go:fix inline
type WebhookMessageQuery = webhooks.MessageQuery

// WebhookInput is a webhook's settings.
//
// Deprecated: use webhooks.Input.
//
//go:fix inline
type WebhookInput = webhooks.Input

// WebhookHeader is a custom header.
//
// Deprecated: use webhooks.Header.
//
//go:fix inline
type WebhookHeader = webhooks.Header

// WebhookTestResult is how a Send test went.
//
// Deprecated: use webhooks.TestResult.
//
//go:fix inline
type WebhookTestResult = webhooks.TestResult

// PassResult says what a delivery pass did.
//
// Deprecated: use webhooks.PassResult.
//
//go:fix inline
type PassResult = webhooks.PassResult

// WebhookFailed is dispatched after a failed attempt to deliver a
// webhook's message. It is the same type, so the same event, as
// webhooks.Failed: a listener registered under either name receives it.
//
// Deprecated: use webhooks.Failed.
//
//go:fix inline
type WebhookFailed = webhooks.Failed

// WebhookDisabled is dispatched when a webhook is turned off. It is the
// same type, so the same event, as webhooks.Disabled.
//
// Deprecated: use webhooks.Disabled.
//
//go:fix inline
type WebhookDisabled = webhooks.Disabled

// WebhookEvents lists the events a webhook may subscribe to.
//
// Deprecated: use webhooks.Events. go fix does not rewrite a variable.
var WebhookEvents = webhooks.Events

// WebhookFamilies are the families a webhook may subscribe to as a whole.
//
// Deprecated: use webhooks.Families. go fix does not rewrite a variable.
var WebhookFamilies = webhooks.Families

// RotationOverlaps are how long an old secret may keep signing after a
// rotation.
//
// Deprecated: use webhooks.RotationOverlaps. go fix does not rewrite a
// variable.
var RotationOverlaps = webhooks.RotationOverlaps

// The scheduled tasks that deliver webhooks and prune their log; their
// names do not change.
const (
	// Deprecated: use webhooks.DeliverTask.
	//
	//go:fix inline
	WebhooksDeliverTask = webhooks.DeliverTask
	// Deprecated: use webhooks.PruneTask.
	//
	//go:fix inline
	WebhooksPruneTask = webhooks.PruneTask
)

// Limits of a webhook.
const (
	// Deprecated: use webhooks.MaxHeaders.
	//
	//go:fix inline
	MaxWebhookHeaders = webhooks.MaxHeaders
	// Deprecated: use webhooks.MaxConcurrency.
	//
	//go:fix inline
	MaxWebhookConcurrency = webhooks.MaxConcurrency
	// Deprecated: use webhooks.DefaultRotationOverlap.
	//
	//go:fix inline
	DefaultRotationOverlap = webhooks.DefaultRotationOverlap
)
