package commands

import (
	"bufio"
	"context"
	"flag"
	"net/url"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
)

// PruneAudit deletes the audit events older than retention, clears the
// IP addresses and user agents of older changesets, and records that it
// did as audit.pruned. A negative retention keeps everything.
func PruneAudit(ctx context.Context, retention time.Duration) (int64, time.Time, error) {
	if retention < 0 {
		return 0, time.Time{}, nil
	}
	before := clock.Now(ctx).UTC().Add(-retention)
	n, err := audit.Prune(ctx, before)
	if err != nil {
		return 0, before, err
	}
	_, err = audit.Record(ctx, audit.Event{Event: audit.Pruned, Data: map[string]any{
		"before": before.Format(time.RFC3339), "deleted": n, "retention_days": int(retention.Hours() / 24),
	}}.Actor(access.SystemPrincipal("Audit retention")))
	return n, before, err
}

// auditCommand prunes and exports the audit log.
type auditCommand struct {
	inst                                      *Install
	since, until, format, event, group, actor string
	subject, subjectID                        string
	failed                                    bool
}

func (*auditCommand) Name() string { return brand.Slug + ":audit" }
func (*auditCommand) Description() string {
	return "Export the activity log, or delete audit events older than the retention period (the scheduler prunes daily)"
}
func (*auditCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "export or prune", Required: true}}
}

func (ac *auditCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&ac.format, "format", "jsonl", "export: `jsonl` or csv")
	flags.StringVar(&ac.since, "since", "", "export: from this `date` or time, such as 2026-12-01")
	flags.StringVar(&ac.until, "until", "", "export: up to the end of this `date`, or up to this time")
	flags.StringVar(&ac.event, "event", "", "export: event names or `patterns`, comma-separated, such as auth.*")
	flags.StringVar(&ac.group, "group", "", "export: content, publishing, media, people, auth or schema")
	flags.StringVar(&ac.actor, "actor", "", "export: user:<id>, token:<id>, user, token or system")
	flags.StringVar(&ac.subject, "subject", "", "export: a collection, @media, or one of Pannier's tables such as pannier_users")
	flags.StringVar(&ac.subjectID, "subject-id", "", "export: one record, user or token")
	flags.BoolVar(&ac.failed, "failed", false, "export: failed and denied events only")
}

func (ac *auditCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 {
		return console.Usagef("give an action: %s:audit export or %s:audit prune", brand.Slug, brand.Slug)
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	switch c.Args[0] {
	case "prune":
		if ac.inst.AuditRetention < 0 {
			c.Info("AuditRetention is negative, so the audit log keeps everything.")
			return nil
		}
		n, before, err := PruneAudit(ctx, ac.inst.AuditRetention)
		if err != nil {
			return err
		}
		c.Successf("Deleted %s from before %s. Versions are kept.", cli.Counted(n, "audit event", "audit events"), before.Format("2006-01-02 15:04 UTC"))
		return nil
	case "export":
		values := url.Values{}
		for key, v := range map[string]string{
			"since": ac.since, "until": ac.until, "event": ac.event, "group": ac.group,
			"actor": ac.actor, "subject": ac.subject, "subject_id": ac.subjectID,
		} {
			if v != "" {
				values.Set(key, v)
			}
		}
		if ac.failed {
			values.Set("failed", "true")
		}
		q, errs := api.ParseLogQuery(values)
		for field, messages := range errs.All() {
			for _, m := range messages {
				c.Errorf("%s: %s", field, m)
			}
		}
		if len(errs) > 0 {
			return console.Exit(1)
		}
		out := bufio.NewWriterSize(c.Stdout(), 1<<16)
		lw, err := api.NewLogWriter(out, ac.format)
		if err != nil {
			return console.Usagef("%s", err.Error())
		}
		system := access.SystemPrincipal(cli.CommandLine)
		n, err := ac.inst.Store.EachLog(ctx, system, q, lw.Write)
		if err != nil {
			return err
		}
		if err := lw.Flush(); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
		if err := api.RecordExport(ctx, system, q, ac.format, n); err != nil {
			return err
		}
		c.Infof("Exported %d entr(ies).", n)
		return nil
	}
	return console.Usagef("%q is not an action; use export or prune", c.Args[0])
}
