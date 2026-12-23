package commands

import (
	"context"
	"errors"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
)

// accountsCommand prunes old account links.
type accountsCommand struct{ inst *Install }

func (*accountsCommand) Name() string { return brand.Slug + ":accounts" }
func (*accountsCommand) Description() string {
	return "Delete invite and password reset links spent, revoked or expired more than 30 days ago (the scheduler prunes daily)"
}
func (*accountsCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "prune", Required: true}}
}

func (ac *accountsCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 || c.Args[0] != "prune" {
		return console.Usagef("give an action: %s:accounts prune", brand.Slug)
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	n, err := accounts.PruneLinks(ctx, clock.Now(ctx).Add(-accounts.LinkRetention))
	if err != nil {
		return err
	}
	c.Successf("Deleted %s spent, revoked or expired more than 30 days ago.", cli.Counted(int(n), "link", "links"))
	return nil
}

// invite creates an invite from pannier:user --invite, and prints its link,
// or emails it with --mail when mail is set up.
func (u *userCommand) inviteUser(ctx context.Context, c *console.Console, email string) error {
	inst := u.inst
	actor := cli.SystemActor(cli.CommandLine)
	delivery := accounts.DeliveryShown
	if u.mail {
		if !inst.Admin.MailReady(ctx) {
			c.Error("Mail is not set up, so the invitation cannot be emailed. Run the command without --mail to print the link.")
			return console.Exit(1)
		}
		delivery = accounts.DeliveryMail
	}
	link, secret, err := accounts.CreateInvite(ctx, actor, accounts.Invite{
		Email: email, Role: access.Role(u.role), Name: u.name, Delivery: delivery,
	})
	var taken *accounts.TakenError
	if errors.As(err, &taken) {
		if !taken.User.Active() {
			c.Errorf("%s (%s) already has this address, and is deactivated. Reactivate them with --reactivate instead.", taken.User.Email, taken.User.Name)
		} else {
			c.Errorf("%s (%s) already has this address.", taken.User.Email, taken.User.Name)
		}
		return console.Exit(1)
	}
	if err != nil {
		return cli.Explain(c, err)
	}
	if delivery == accounts.DeliveryMail {
		if err := inst.Admin.QueueInvitation(ctx, link, secret, ""); err != nil {
			return err
		}
		c.Successf("Emailed an invitation to %s with the %s role. It works for 7 days.", link.Email, link.InvitedRole())
		return nil
	}
	c.Successf("Invited %s with the %s role. Send them this link; it works once, for 7 days, and anyone with it can create this account:", link.Email, link.InvitedRole())
	c.Line(inst.Admin.LinkURL(ctx, accounts.PurposeInvite, secret))
	warnAppURL(ctx, c)
	return nil
}

// resetLink prints a 24-hour reset link from pannier:user --reset.
func (u *userCommand) resetLink(ctx context.Context, c *console.Console, user accounts.User) error {
	if !user.Active() {
		c.Errorf("%s is deactivated, so no reset link is made. Reactivate them first with --reactivate.", user.Email)
		return console.Exit(1)
	}
	_, secret, err := accounts.CreateResetLink(ctx, cli.SystemActor(cli.CommandLine), user, accounts.DeliveryShown)
	if err != nil {
		return err
	}
	c.Successf("A reset link for %s (%s). Send it to them; it works once, for 24 hours:", user.Email, user.Name)
	c.Line(u.inst.Admin.LinkURL(ctx, accounts.PurposeReset, secret))
	warnAppURL(ctx, c)
	return nil
}

// warnAppURL says when a printed link may not lead anywhere: links are built
// from APP_URL.
func warnAppURL(ctx context.Context, c *console.Console) {
	cfg := config.From(ctx)
	if cfg.App.URL == "" || strings.Contains(cfg.App.URL, "localhost") && cfg.App.Env == config.Production {
		c.Warn("Links are built from APP_URL; set it to the admin's public address.")
	}
}
