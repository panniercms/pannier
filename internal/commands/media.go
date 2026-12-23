package commands

import (
	"context"
	"flag"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/store"
)

// mediaCommand looks after the media library's files: variants and files
// left without an item.
type mediaCommand struct {
	inst   *Install
	dryRun bool
	preset string
}

func (*mediaCommand) Name() string { return brand.Slug + ":media" }
func (*mediaCommand) Description() string {
	return "Look after the media library's files: prune unused files, warm image variants, or refresh image sizes"
}
func (*mediaCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "prune, warm or refresh", Required: true}}
}

func (mc *mediaCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&mc.dryRun, "dry-run", false, "prune: show what would be deleted without deleting it")
	flags.StringVar(&mc.preset, "preset", "", "warm: make only this `preset`'s variants")
}

func (mc *mediaCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 {
		return console.Usagef("give an action: %s:media prune, warm or refresh", brand.Slug)
	}
	s := mc.inst.Store
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	switch c.Args[0] {
	case "prune":
		result, err := s.PruneMedia(ctx, mc.dryRun)
		if err != nil {
			return err
		}
		if !mc.dryRun && len(result.Variants)+len(result.Orphans) > 0 {
			if _, err := audit.Record(ctx, audit.Event{Event: audit.MediaPruned, Subject: access.Media, Data: map[string]any{
				"variants": len(result.Variants), "orphans": len(result.Orphans),
			}}.Actor(cli.SystemActor(cli.CommandLine))); err != nil {
				return err
			}
		}
		verb := "Deleted"
		if mc.dryRun {
			verb = "Would delete"
		}
		for _, f := range result.Variants {
			c.Linef("%s variant %s", verb, f)
		}
		for _, f := range result.Orphans {
			c.Linef("%s file %s (no item points at it)", verb, f)
		}
		if len(result.Variants)+len(result.Orphans) == 0 {
			c.Info("Nothing to prune.")
			return nil
		}
		c.Successf("%s %s and %s without an item.", verb, cli.Counted(len(result.Variants), "variant", "variants"), cli.Counted(len(result.Orphans), "file", "files"))
	case "warm":
		made, failed := 0, 0
		err := s.WarmVariants(ctx, mc.preset, func(p store.WarmProgress) {
			if p.Err != nil {
				failed++
				c.Warnf("Could not make %s of %s: %v", p.Preset, p.ID, p.Err)
				return
			}
			made++
		})
		if err != nil {
			return err
		}
		c.Successf("Made %s; the others existed already.", cli.Counted(made, "variant", "variants"))
		if failed > 0 {
			c.Warnf("%s could not be made.", cli.Counted(failed, "variant", "variants"))
		}
	case "refresh":
		n := 0
		err := s.RefreshMedia(ctx, func(p store.RefreshProgress) {
			n++
			c.Linef("Corrected %s of %s (%s)", strings.Join(p.Changed, ", "), p.Filename, p.ID)
		})
		if err != nil {
			return err
		}
		if n == 0 {
			c.Success("Every image's details were right already.")
			return nil
		}
		c.Successf("Corrected %s.", cli.Counted(n, "item", "items"))
	default:
		return console.Usagef("%q is not an action; use prune, warm or refresh", c.Args[0])
	}
	return nil
}
