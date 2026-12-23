package pannier

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/store"
)

// seedCommand loads the application's seeds (ADR 0037).
type seedCommand struct {
	g                                   *Pannier
	users, dryRun, fresh, forget, force bool
}

func (*seedCommand) Name() string { return brand.Slug + ":seed" }
func (*seedCommand) Description() string {
	return "Load the application's seeds, demo content or the site's own, or update them; records edited or deleted since are left as they are (-v lists each)"
}

func (*seedCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "seed", Description: "The seed to load; leave it out for every seed the application registers"}}
}

func (sc *seedCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&sc.users, "users", false, "Also create the seed's demo users and roles, with passwords printed once")
	flags.BoolVar(&sc.dryRun, "dry-run", false, "Check everything and show what would change, writing nothing")
	flags.BoolVar(&sc.fresh, "fresh", false, "Delete what the seed made, edited or not, then seed again; records the seed did not make are never touched")
	flags.BoolVar(&sc.forget, "forget", false, "Stop tracking what the seed made: its records stay, as your own")
	flags.BoolVar(&sc.force, "force", false, "Run in production, and with --fresh delete edited records, without asking")
}

func (sc *seedCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	g := sc.g
	if sc.fresh && sc.forget {
		return console.Usagef("use --fresh or --forget, not both")
	}
	seeds := g.cfg.Seeds
	if len(c.Args) > 0 {
		i := slices.IndexFunc(seeds, func(s Seed) bool { return s.Name == c.Args[0] })
		if i < 0 {
			names := make([]string, len(seeds))
			for i, s := range seeds {
				names[i] = s.Name
			}
			if len(names) == 0 {
				return fmt.Errorf("the application registers no seeds; add one to pannier.Config.Seeds")
			}
			return fmt.Errorf("no seed is named %q; the seeds are %s", c.Args[0], strings.Join(names, ", "))
		}
		seeds = seeds[i : i+1]
	}
	if len(seeds) == 0 {
		c.Info("The application registers no seeds; add one to pannier.Config.Seeds.")
		return nil
	}
	if config.From(ctx).App.Env == config.Production && !sc.force {
		if slices.ContainsFunc(seeds, func(s Seed) bool { return !s.Own }) {
			c.Warn("The application is in production: seeding adds demo content to the live site.")
		} else {
			c.Warn("The application is in production: seeding loads the site's own content into the live site.")
		}
		ok, err := c.Confirm(ctx, "Are you sure you want to run this command?", false)
		if err != nil {
			return err
		}
		if !ok {
			c.Info("Command cancelled.")
			return console.Exit(1)
		}
	}
	for _, s := range seeds {
		if sc.forget && sc.dryRun {
			n, removed, err := g.forgetSeed(ctx, s, true)
			if err != nil {
				return err
			}
			c.Infof("Dry run: --forget would remove %s of the %s seed and stop tracking %s, which would stay as your own. Nothing was changed.",
				cli.Counted(removed, "imported calendar", "imported calendars"), s.Name, cli.Counted(n, "record", "records"))
			continue
		}
		if sc.forget {
			n, removed, err := g.forgetSeed(ctx, s, false)
			if removed > 0 {
				c.Successf("Removed %s of the %s seed: kept, %s go on blocking dates after the demo is gone.",
					cli.Counted(removed, "imported calendar", "imported calendars"), s.Name, cli.Plural(removed, "it would", "they would"))
			}
			if err != nil {
				return err
			}
			c.Successf("Forgot %s of the %s seed. %s, as your own: pannier:seed no longer updates or removes %s.",
				cli.Counted(n, "record", "records"), s.Name, cli.Plural(n, "It stays", "They stay"), cli.Plural(n, "it", "them"))
			continue
		}
		if sc.fresh && !sc.force && !sc.dryRun {
			edited, err := g.seedEdited(ctx, s.Name)
			if err != nil {
				return err
			}
			if len(edited) > 0 {
				c.Warnf("--fresh deletes everything the %s seed made, these edited records too:", s.Name)
				for _, e := range edited {
					c.Linef("  %s", e)
				}
				ok, err := c.Confirm(ctx, "Delete them and seed again? Each delete can be restored from History.", false)
				if err != nil {
					return err
				}
				if !ok {
					c.Info("Command cancelled.")
					return console.Exit(1)
				}
			}
		}
		report, err := g.runSeed(ctx, s, seedOptions{users: sc.users, fresh: sc.fresh, dryRun: sc.dryRun})
		if err != nil {
			c.Errorf("The %s seed was not loaded, and nothing was written: %s", s.Name, describeSeedError(err))
			return console.Exit(1)
		}
		heading := "Seeded " + s.Name
		if sc.dryRun {
			heading = "Dry run of " + s.Name + ": nothing was written"
		}
		lines := report.summary()
		if len(lines) == 0 {
			lines = []string{"nothing to do"}
		}
		c.Successf("%s. %s.", heading, strings.Join(lines, "; "))
		for _, n := range report.lines(c.Verbosity >= console.Verbose) {
			c.Linef("  %s", n)
		}
		if len(report.passwords) > 0 {
			c.NewLine()
			c.Line("  Demo accounts. These passwords are shown only once:")
			for _, p := range report.passwords {
				c.Linef("    %-28s %s", p[0], p[1])
			}
			c.NewLine()
		}
	}
	return nil
}

// describeSeedError writes a failed write's field errors out in full.
func describeSeedError(err error) string {
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		return err.Error()
	}
	var parts []string
	for field, messages := range invalid.Errors.All() {
		for _, m := range messages {
			parts = append(parts, field+": "+m)
		}
	}
	slices.Sort(parts)
	where := strings.TrimSuffix(err.Error(), invalid.Error())
	return where + strings.Join(parts, "; ")
}
