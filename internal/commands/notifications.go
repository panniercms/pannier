package commands

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/notifications"
)

func PruneNotifications(ctx context.Context) (int64, error) {
	n, err := notifications.Prune(ctx, clock.Now(ctx))
	if err != nil {
		return 0, err
	}
	_, err = audit.Record(ctx, audit.Event{Event: audit.NotificationsPruned, Data: map[string]any{
		"deleted":     n,
		"read_days":   int(notifications.ReadFor / (24 * time.Hour)),
		"unread_days": int(notifications.UnreadFor / (24 * time.Hour)),
		"per_user":    notifications.PerUser,
	}}.Actor(access.SystemPrincipal("Notification retention")))
	return n, err
}

// notificationsCommand prunes the notifications by hand.
type notificationsCommand struct{ inst *Install }

func (*notificationsCommand) Name() string { return brand.Slug + ":notifications" }
func (*notificationsCommand) Description() string {
	return "Delete old notifications (the scheduler prunes daily)"
}
func (*notificationsCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "prune", Required: true}}
}

func (nc *notificationsCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 || c.Args[0] != "prune" {
		return console.Usagef("give an action: %s:notifications prune", brand.Slug)
	}
	n, err := PruneNotifications(audit.WithOrigin(ctx, audit.CommandOrigin()))
	if err != nil {
		return err
	}
	c.Successf("Deleted %s.", cli.Counted(n, "notification", "notifications"))
	return nil
}
