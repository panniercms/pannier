// Package webhooks holds the names a site uses to send webhooks (ADR 0045;
// moved from the root package by ADR 0054, step 5): the delivery's
// settings (Config, which Config.Webhooks takes), webhooks declared in
// code, a webhook's settings and delivery log as the local API returns
// them, the events dispatched when a delivery fails, and the lists and
// limits of a webhook.
//
// The root package delivers them: pannier.From(r).Webhooks() is the local
// API, and pannier.DeliverWebhooks the queued job. A site that receives
// webhooks checks their signatures with package
// github.com/panniercms/pannier/webhook instead.
package webhooks

import (
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/brand"
	hooklog "github.com/panniercms/pannier/internal/webhooks"
)

// Config sets the delivery of webhooks (ADR 0045, section 7). The zero
// value suits production. The webhooks themselves are data, edited in the
// admin's Webhooks tool.
type Config struct {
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
	// (ADR 0045, phase 4); see Declared. Their secrets come from the
	// environment.
	Declared []Declared
}

// Failed is dispatched after a failed attempt to deliver a webhook's
// message, with Final when no attempt is left. It carries IDs and a
// failure code, never the body or the response.
type Failed struct {
	Webhook string
	Message string
	// Reason is the failure's code: timeout, refused, dns, tls, redirect,
	// status_4xx, status_5xx, too_large, blocked_address or other.
	Reason string
	Final  bool
}

// Disabled is dispatched when a webhook is turned off for failing (72
// hours without a successful delivery) or gone (a 410 from the receiver).
type Disabled struct {
	Webhook string
	Reason  string
}

// Events lists the events a webhook may subscribe to, by name; a webhook
// may also take a whole family from Families. webhook.test is sent by Send
// test only. Names are public API: new ones may be added in a minor
// release, none is ever renamed.
var Events = []string{
	"record.created", "record.updated", "record.deleted", "record.published", "record.unpublished",
	"record.scheduled", "record.unscheduled", "schedule.failed",
	"media.created", "media.updated", "media.deleted",
	"submission.created", "submission.updated", "submission.deleted",
	"review.requested", "review.approved", "review.changes_requested",
	"comment.created", "comment.resolved", "comment.reopened",
	"mail.failed", "schema.applied", "release.published",
}

// Families are the families a webhook may subscribe to as a whole. "*"
// alone is never offered, so a family added later never flows to a
// receiver that did not ask for it.
var Families = []string{"record.*", "media.*", "schedule.*", "submission.*", "review.*", "comment.*", "mail.*", "schema.*", "release.*"}

// DeliverTask names the scheduled task that delivers webhooks every
// minute, and PruneTask the one that applies the delivery log's
// retention.
const (
	DeliverTask = brand.Slug + ":webhooks deliver"
	PruneTask   = brand.Slug + ":webhooks prune"
)

// Webhook is a webhook, without its secret.
type Webhook = hooklog.Webhook

// Message is a row of a webhook's delivery log, and Attempt one attempt at
// it.
type (
	Message = hooklog.Message
	Attempt = hooklog.Attempt
)

// Input is a webhook's settings, as the admin's form, the command and the
// local API send them.
type Input struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Events are names from Events and families from Families, at least
	// one.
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
	Headers []Header `json:"headers"`
}

// Header is a custom header.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Limits of a webhook.
const (
	MaxHeaders     = 10
	MaxConcurrency = 8
)

// RotationOverlaps are how long an old secret may keep signing after a
// rotation: not at all, an hour, a day (the default) or a week.
var RotationOverlaps = []time.Duration{0, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// DefaultRotationOverlap is the overlap a rotation keeps by default.
const DefaultRotationOverlap = 24 * time.Hour

// TestResult is how a Send test went.
type TestResult struct {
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

// MessageQuery selects a webhook's messages.
type MessageQuery struct {
	// Status is pending, delivered or failed; empty for every one.
	Status string
	// Type is an event's name, such as record.published.
	Type         string
	Since, Until time.Time
	Limit        int
	Offset       int
}

// Declared is a webhook kept in the application's code, in
// Config.Webhooks.Declared:
//
//	Declared: []webhooks.Declared{{
//		Name:      "CDN purge",
//		URL:       "https://cdn.example.com/hooks/purge",
//		Events:    []string{"record.published", "record.unpublished", "record.deleted"},
//		SecretEnv: "CDN_WEBHOOK_SECRET",
//	}}
//
// The admin shows it read-only, marked as declared in code, with its log,
// Send test, Redeliver, Pause and Resume.
type Declared struct {
	// Name identifies the webhook: renaming it in code makes a new webhook
	// and deletes the old one with its delivery log. It must be unique
	// among the declared webhooks.
	Name string
	// URL is where messages go. When the URL carries a token in its path
	// or query, leave it empty and name the environment variable that
	// holds it in URLEnv instead.
	URL    string
	URLEnv string
	// Events are names from Events and families from Families, at least
	// one.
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

// DeclaredSync says what pannier.SyncDeclaredWebhooks changed.
type DeclaredSync struct {
	Added, Updated, Rotated, Removed int
}

// PassResult says what a delivery pass did.
type PassResult struct {
	Events    int
	Messages  int
	Delivered int
	Failed    int
}
