package pannier

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/store"
)

// pruneSubmissions deletes the submissions past their form's retention,
// and spam past forms.Config.SpamRetention, with their emails and files,
// and records one submission.pruned per form in the audit log (ADR 0034,
// section 7). Then it sweeps the forms disk for files no submission names
// that are more than a day old (phase 4). The scheduler runs it daily at
// 03:30.
func (g *Pannier) pruneSubmissions(ctx context.Context) error {
	if !g.hasForms || !g.submissionsReady(ctx) {
		return nil
	}
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	pruned, err := g.store.PruneSubmissions(ctx, clock.Now(ctx))
	for form, n := range pruned {
		slog.InfoContext(ctx, "pannier: pruned submissions", "form", form, "count", n)
	}
	if err != nil {
		return err
	}
	_, err = g.sweepSubmissionFiles(ctx)
	return err
}

// sweepSubmissionFiles removes the files on the forms disk that no
// submission names and that are more than a day old, and logs how many,
// never a name.
func (g *Pannier) sweepSubmissionFiles(ctx context.Context) (int, error) {
	if !audit.Ready(ctx, store.SubmissionFilesTable) {
		return 0, nil
	}
	n, err := g.store.SweepSubmissionFiles(ctx, clock.Now(ctx))
	if n > 0 {
		slog.InfoContext(ctx, "pannier: removed files of forms that no submission names", "count", n)
	}
	return n, err
}

// formsCommand is pannier:forms: prune, and Find a person's find, export
// and erase for operators (ADR 0034, section 7).
type formsCommand struct {
	g     *Pannier
	email string
	note  string
	yes   bool
}

func (*formsCommand) Name() string { return brand.Slug + ":forms" }
func (*formsCommand) Description() string {
	return "Delete submissions past their retention (prune), or find, export or erase a person's submissions by email address"
}

func (*formsCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "prune, find, export or erase", Required: true}}
}

func (fc *formsCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&fc.email, "email", "", "find, export, erase: the person's email `address`")
	flags.StringVar(&fc.note, "note", "", "erase: why, such as a ticket number (required)")
	flags.BoolVar(&fc.yes, "yes", false, "erase: without asking for confirmation")
}

func (fc *formsCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 {
		return console.Usagef("give an action: %s:forms prune, find, export or erase", brand.Slug)
	}
	action := c.Args[0]
	switch action {
	case "prune", "find", "export", "erase":
	default:
		return console.Usagef("unknown action %q: use prune, find, export or erase", action)
	}
	if !fc.g.hasForms {
		c.Info("The application has no forms (forms.Collection() is not in Config.Collections).")
		return nil
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if action == "prune" {
		pruned, err := fc.g.store.PruneSubmissions(ctx, clock.Now(ctx))
		if err != nil {
			return err
		}
		total := 0
		for _, n := range pruned {
			total += n
		}
		c.Successf("Deleted %s past their retention, from %s.", cli.Counted(total, "submission", "submissions"), cli.Counted(len(pruned), "form", "forms"))
		swept, err := fc.g.sweepSubmissionFiles(ctx)
		if err != nil {
			return err
		}
		if swept > 0 {
			c.Linef("Removed %s that no submission names, left more than a day ago.", cli.Counted(swept, "file", "files"))
		}
		return nil
	}
	if fc.email == "" {
		return console.Usagef("give the person's address: %s:forms %s --email ada@example.com", brand.Slug, action)
	}
	actor := cli.SystemActor(cli.CommandLine)
	found, err := fc.g.findPerson(ctx, actor, fc.email)
	if err != nil {
		return cli.Explain(c, err)
	}
	ids := make([]string, 0, len(found.Result.Exact))
	for _, m := range found.Result.Exact {
		ids = append(ids, m.ID)
	}
	switch action {
	case "find":
		fc.printPerson(c, found)
		return nil
	case "export":
		// Only the submissions with the address in an email field: text
		// matches may be someone else's, so the admin chooses them one by one.
		out, err := fc.g.exportPerson(ctx, actor, fc.email, ids)
		if err != nil {
			return cli.Explain(c, err)
		}
		enc := json.NewEncoder(c.Stdout())
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	if strings.TrimSpace(fc.note) == "" {
		return console.Usagef("say why with --note, such as a ticket number: %s:forms erase --email %s --note \"request of 2026-12-09\"", brand.Slug, fc.email)
	}
	if len(ids) == 0 && found.MailLog == 0 {
		c.Info("Nothing to erase: no submission has this address in an email field, and the email log does not name it.")
		return nil
	}
	fc.printPerson(c, found)
	if !fc.yes {
		ok, err := c.Confirm(ctx, fmt.Sprintf("Erase %s and %s?", cli.Counted(len(ids), "submission", "submissions"), cli.Counted(found.MailLog, "email log row", "email log rows")), false)
		if err != nil {
			return err
		}
		if !ok {
			c.Info("Nothing was erased.")
			return nil
		}
	}
	erased, err := fc.g.erasePerson(ctx, actor, fc.email, ids, fc.note)
	if err != nil {
		return cli.Explain(c, err)
	}
	c.Successf("Erased %s and %s.", cli.Counted(erased.Submissions, "submission", "submissions"), cli.Counted(erased.Other, "email log row", "email log rows"))
	c.Line("Emails already sent cannot be erased from their recipients' mailboxes.")
	return nil
}

// printPerson lists what Find a person found.
func (fc *formsCommand) printPerson(c *console.Console, found adminui.Person) {
	rows := func(ms []store.PersonMatch) [][]string {
		out := make([][]string, 0, len(ms))
		for _, m := range ms {
			out = append(out, []string{m.ID, found.Forms[m.FormID].Title, m.Status, m.CreatedAt.Format("2006-01-02 15:04 UTC")})
		}
		return out
	}
	if len(found.Result.Exact) == 0 {
		c.Info("No submission has this address in an email field.")
	} else {
		c.Linef("%s with this address in an email field:", cli.Counted(len(found.Result.Exact), "submission", "submissions"))
		c.Table([]string{"ID", "Form", "Status", "Sent"}, rows(found.Result.Exact))
	}
	if len(found.Result.Text) > 0 {
		c.Linef("%s with the address elsewhere in the answers; they may be someone else's, and export and erase leave them out here (choose them in the admin's Submissions tool):", cli.Counted(len(found.Result.Text), "other submission", "other submissions"))
		c.Table([]string{"ID", "Form", "Status", "Sent"}, rows(found.Result.Text))
	}
	if found.MailLog > 0 {
		c.Linef("The email log names the address in %s.", cli.Counted(found.MailLog, "row", "rows"))
	}
}
