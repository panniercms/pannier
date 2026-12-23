// Package tasks holds the names of the tasks Pannier schedules, as
// `schedule:list` shows them. They are Pannier's own (ADR 0056): a site
// neither starts nor reschedules them.
package tasks

import "github.com/panniercms/pannier/internal/brand"

const (
	PublishDue         = brand.Slug + ":publish-due"
	AuditPrune         = brand.Slug + ":audit prune"
	AccountsPrune      = brand.Slug + ":accounts prune"
	NotificationsPrune = brand.Slug + ":notifications prune"
	TokenExpiry        = brand.Slug + ":tokens notify"
	FormsPrune         = brand.Slug + ":forms prune"
	MailPrune          = brand.Slug + ":mail prune"
	WebhooksDeliver    = brand.Slug + ":webhooks deliver"
	WebhooksPrune      = brand.Slug + ":webhooks prune"
	IdempotencyPrune   = brand.Slug + ":idempotency prune"
	MissingPagesPrune  = brand.Slug + ":missing-pages prune"
	CalendarsFetch     = brand.Slug + ":calendars fetch"
)
