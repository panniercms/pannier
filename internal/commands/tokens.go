package commands

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
)

// tokensCommand runs the token expiry notifications by hand.
type tokensCommand struct{ inst *Install }

func (*tokensCommand) Name() string { return brand.Slug + ":tokens" }
func (*tokensCommand) Description() string {
	return "Notify the owners of API tokens that expire soon or have expired (the scheduler runs it daily)"
}
func (*tokensCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "notify", Required: true}}
}

func (tc *tokensCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 || c.Args[0] != "notify" {
		return console.Usagef("give an action: %s:tokens notify", brand.Slug)
	}
	n, err := tc.inst.Notifier.TokenExpiry(audit.WithOrigin(ctx, audit.CommandOrigin()))
	if err != nil {
		return err
	}
	c.Successf("Notified about %s.", cli.Counted(n, "token", "tokens"))
	return nil
}
