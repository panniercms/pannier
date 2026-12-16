package notifications

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
)

// Webhooks (ADR 0045, section 7): a webhook turned off after three days of
// failed deliveries, or a message to one failing for good, told to every
// active user who may update the webhooks. The webhook's name and a
// failure code, never its URL's secrets or a response.

// WebhookDisabled tells that the webhook id, named name, was turned off,
// for reason ("failing" or "gone").
func (n *Notifier) WebhookDisabled(ctx context.Context, id, name, reason string) error {
	return n.webhook(ctx, Occurrence{
		Kind: WebhookDisabled, Subject: access.Webhooks, SubjectID: id, Actor: access.SystemPrincipal("Webhooks"),
		Data: map[string]any{"name": name, "reason": reason},
	})
}

// WebhookFailing tells that count messages to the webhook id failed for
// good since its last success, the latest for reason, a failure code.
func (n *Notifier) WebhookFailing(ctx context.Context, id, name string, count int, reason string) error {
	return n.webhook(ctx, Occurrence{
		Kind: WebhookFailing, Subject: access.Webhooks, SubjectID: id, Actor: access.SystemPrincipal("Webhooks"),
		Data: map[string]any{"name": name, "count": count, "reason": reason},
	})
}

func (n *Notifier) webhook(ctx context.Context, o Occurrence) error {
	recipients, err := n.candidates(ctx, func(u accounts.User) bool {
		return n.Store.Can(ctx, u.Principal(), access.Update, access.Webhooks).Allowed
	})
	if err != nil || len(recipients) == 0 {
		return err
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

// webhookReasons are the failure codes a notification names; any other
// reads as "other".
var webhookReasons = []string{"timeout", "refused", "dns", "tls", "redirect", "status_4xx", "status_5xx", "too_large", "blocked_address", "secret_unreadable", "gone", "failing"}

func webhookText(it Item) (i18n.Message, bool) {
	data := it.Values()
	name, _ := data["name"].(string)
	code, _ := data["reason"].(string)
	known := false
	for _, r := range webhookReasons {
		known = known || r == code
	}
	if !known {
		code = "other"
	}
	switch it.Kind {
	case WebhookDisabled:
		if code == "gone" {
			return i18n.M("server.notification.webhookGone", "name", name), true
		}
		return i18n.M("server.notification.webhookDisabled", "name", name), true
	case WebhookFailing:
		count := 1
		switch c := data["count"].(type) {
		case float64:
			count = int(c)
		case int:
			count = c
		}
		return i18n.M("server.notification.webhookFailing", "count", count, "name", name,
			"reason", i18n.M("server.webhooks.reason."+code)), true
	}
	return i18n.Message{}, false
}
