package webhooksvc

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// Command is pannier:webhooks (ADR 0045, section 7): list the
// webhooks, send a test, run a delivery pass, redeliver a message, rotate
// a secret, pause, resume and prune. People set webhooks up in the admin.
type Command struct {
	svc     *Service
	overlap time.Duration
	discard bool
}

func (*Command) Name() string { return brand.Slug + ":webhooks" }
func (*Command) Description() string {
	return "List, test, deliver, redeliver, rotate, pause, resume or prune the webhooks, or print a new secret"
}

func (*Command) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "action", Description: "list, test, deliver, redeliver, rotate, pause, resume, prune or secret", Required: true},
		{Name: "id", Description: "The webhook's ID (test, rotate, pause, resume) or the message's (redeliver)"},
	}
}

func (wc *Command) Flags(flags *flag.FlagSet) {
	flags.DurationVar(&wc.overlap, "overlap", wc.svc.DefaultRotationOverlap, "rotate: how long the old secret keeps signing: 0, 1h, 24h or 168h")
	flags.BoolVar(&wc.discard, "discard", false, "resume: delete the messages that waited instead of sending them")
}

func (wc *Command) Run(ctx context.Context, c *console.Console) error {
	usage := "give an action: %s:webhooks list, test <id>, deliver, redeliver <message>, rotate <id>, pause <id>, resume <id>, prune or secret"
	if len(c.Args) == 0 {
		return console.Usagef(usage, brand.Slug)
	}
	if c.Args[0] == "secret" {
		// A secret for a webhook declared in code (ADR 0045, phase 4), to
		// put in the variable its SecretEnv names and give the receiver.
		c.Line(receiver.NewSecret())
		return nil
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	p := cli.SystemActor(cli.CommandLine)
	if !webhooks.Ready(ctx) {
		c.Warnf("The webhooks' tables do not exist yet: run `%s:migrate`.", brand.Slug)
		return nil
	}
	id := ""
	if len(c.Args) > 1 {
		id = c.Args[1]
	}
	needID := func(what string) error {
		if id == "" {
			return console.Usagef("give the %s's ID: %s:webhooks %s <id>", what, brand.Slug, c.Args[0])
		}
		return nil
	}
	switch c.Args[0] {
	case "list":
		list, err := wc.svc.List(ctx, p)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			c.Line("No webhooks. Set them up in the admin: Settings → Webhooks.")
			return nil
		}
		rows := make([][]string, 0, len(list))
		for _, w := range list {
			status := w.Status
			if w.Reason != "" {
				status += " (" + w.Reason + ")"
			}
			if w.Declared {
				status += ", in code"
			}
			rows = append(rows, []string{w.ID, w.Name, status, w.URL, strings.Join(w.Events, ", "), w.ReadsAs})
		}
		c.Table([]string{"ID", "Name", "Status", "URL", "Events", "Reads as"}, rows)
		return nil
	case "test":
		if err := needID("webhook"); err != nil {
			return err
		}
		r, err := wc.svc.Test(ctx, p, id)
		if err != nil {
			return explainWebhook(c, err)
		}
		if r.Delivered {
			c.Successf("Delivered the test (%d, %d ms).", r.Status, r.DurationMS)
			return nil
		}
		c.Errorf("The test was not delivered: %s.", describeAttempt(r))
		return nil
	case "deliver":
		res, err := wc.svc.Pass(ctx, 50*time.Second)
		if err != nil {
			return err
		}
		c.Successf("Fanned out %s into %s; delivered %d, %d failed for good.",
			cli.Counted(res.Events, "event", "events"), cli.Counted(res.Messages, "message", "messages"), res.Delivered, res.Failed)
		return nil
	case "redeliver":
		if err := needID("message"); err != nil {
			return err
		}
		r, err := wc.svc.Redeliver(ctx, p, id)
		if err != nil {
			return explainWebhook(c, err)
		}
		switch {
		case r.Delivered:
			c.Successf("Delivered the message again (%d).", r.Status)
		case r.Status == 0 && r.Error == "":
			c.Successf("Queued the message: its webhook is not on, so it waits.")
		default:
			c.Warnf("Sent again, not delivered: %s. It will be retried.", describeAttempt(r))
		}
		return nil
	case "rotate":
		if err := needID("webhook"); err != nil {
			return err
		}
		secret, err := wc.svc.RotateSecret(ctx, p, id, wc.overlap)
		if err != nil {
			return explainWebhook(c, err)
		}
		c.Successf("Rotated the secret. It is shown only now:")
		c.Line("  " + secret)
		if wc.overlap > 0 {
			c.Linef("The old secret keeps signing for %s.", wc.overlap)
		}
		return nil
	case "pause":
		if err := needID("webhook"); err != nil {
			return err
		}
		if _, err := wc.svc.Pause(ctx, p, id); err != nil {
			return explainWebhook(c, err)
		}
		c.Successf("Paused the webhook. Its messages wait until it is resumed.")
		return nil
	case "resume":
		if err := needID("webhook"); err != nil {
			return err
		}
		_, n, err := wc.svc.Resume(ctx, p, id, wc.discard)
		if err != nil {
			return explainWebhook(c, err)
		}
		if wc.discard {
			c.Successf("Resumed the webhook and discarded %s.", cli.Counted(n, "waiting message", "waiting messages"))
		} else {
			c.Successf("Resumed the webhook. The waiting messages go out with the next delivery pass.")
		}
		return nil
	case "prune":
		n, err := wc.svc.pruneWebhooks(ctx, p)
		if err != nil {
			return err
		}
		c.Successf("Deleted %s past the log's retention.", cli.Counted(n, "message", "messages"))
		return nil
	}
	return console.Usagef("unknown action %q: "+strings.TrimPrefix(usage, "give an action: "), c.Args[0], brand.Slug)
}

func explainWebhook(c *console.Console, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return console.Usagef("there is no such webhook or message")
	}
	return cli.Explain(c, err)
}

// describeAttempt says how an attempt failed, in English.
func describeAttempt(r TestResult) string {
	s := webhooks.Describe(r.Error, r.Status)
	if r.Detail != "" {
		s += fmt.Sprintf(" (%s)", r.Detail)
	}
	return s
}

// Command returns pannier:webhooks.
func (svc *Service) Command() *Command { return &Command{svc: svc} }
