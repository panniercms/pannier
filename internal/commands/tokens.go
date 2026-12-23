package commands

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
)

// tokensCommand is what pannier:token --notify-expiring was until 0.7; it
// goes in 0.8.
type tokensCommand struct{ inst *Install }

func (*tokensCommand) Name() string { return brand.Slug + ":tokens" }
func (*tokensCommand) Description() string {
	return "Renamed: use " + brand.Slug + ":token --notify-expiring"
}
func (*tokensCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "notify", Required: true}}
}

func (tc *tokensCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 || c.Args[0] != "notify" {
		return console.Usagef("give an action: %s:tokens notify", brand.Slug)
	}
	return notifyExpiring(audit.WithOrigin(ctx, audit.CommandOrigin()), c, tc.inst)
}

// notifyExpiring notifies the owners of tokens that expire soon.
func notifyExpiring(ctx context.Context, c *console.Console, inst *Install) error {
	n, err := inst.Notifier.TokenExpiry(ctx)
	if err != nil {
		return err
	}
	c.Successf("Notified about %s.", cli.Counted(n, "token", "tokens"))
	return nil
}
