package pannier

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/event"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/store"
)

// The email log (ADR 0035, section 5): one row per email the pannier
// mailer, or a transport wrapped with mailer.Logged, handles, with its
// status through retries, kept Config.Mail.LogRetention (30 days); the
// site's sending cap; pannier.MailSent and pannier.MailFailed; and the log's
// part in Find a person (ADR 0034, section 7).

// MailConfig sets the email log and the sending cap (ADR 0035, section 7).
// The zero value is ready for production.
type MailConfig struct {
	// LogRetention is how long the email log keeps a row. It defaults to
	// 30 days.
	LogRetention time.Duration
	// MaxPerHour caps the emails the site sends an hour, counted in the
	// rate-limit store for every server together: over it, an email waits
	// in the queue for the next hour. It defaults to 500; a negative value
	// turns the cap off.
	MaxPerHour int
	// Offer lists the application's own mailers (Options.Mailers) that the
	// admin's Mail tool may choose as the connection, by name, such as
	// "postal". Do not wrap them with mailer.Logged: the pannier mailer
	// logs what goes through them already.
	Offer []string
}

func (c MailConfig) withDefaults() MailConfig {
	if c.LogRetention <= 0 {
		c.LogRetention = maillog.DefaultRetention
	}
	switch {
	case c.MaxPerHour == 0:
		c.MaxPerHour = maillog.DefaultMaxPerHour
	case c.MaxPerHour < 0:
		c.MaxPerHour = 0
	}
	return c
}

// MailSent is dispatched when the pannier mailer, or a transport wrapped
// with mailer.Logged, has handed an email over. It carries IDs, never an
// address or a subject: a listener that needs them reads the log's row.
type MailSent struct {
	// ID is the email log's row.
	ID string
	// Mailable is the email's type, such as pannier.SubmissionNotification.
	Mailable string
	// Connection is the role and kind it went through, such as
	// primary:smtp.
	Connection string
	// ProviderID is the provider's message ID, when it gave one.
	ProviderID string
}

// MailFailed is dispatched when an email could not be sent: after each
// failed try, with Final when no try is left.
type MailFailed struct {
	ID         string
	Mailable   string
	Connection string
	// Err says why, as a code (not_set_up, sign_in_refused, refused,
	// unreachable, certificate, rejected, cap or other), never the
	// server's reply, which may quote an address.
	Err error
	// Final says no try is left.
	Final bool
}

// MailError is MailFailed's Err: why an email was not sent, as a code.
type MailError struct{ Reason string }

func (e *MailError) Error() string { return "mail: not sent: " + e.Reason }

// mailLogger is the service mailer.Logged finds the email log through.
type mailLogger struct{ g *Pannier }

func (m mailLogger) LogSend(ctx context.Context, connection string, email *mail.Email, send func(ctx context.Context) error) error {
	if m.g.mailLog == nil {
		return send(ctx)
	}
	return maillog.Send(ctx, connection, email, send)
}

func init() {
	maillog.Resolve = func(ctx context.Context) (l *maillog.Log) {
		defer func() {
			if recover() != nil {
				l = nil
			}
		}()
		if g := From(ctx); g != nil {
			return g.mailLog
		}
		return nil
	}
}

// newMailLog makes the email log with its events.
func (g *Pannier) newMailLog() *maillog.Log {
	cfg := g.cfg.Mail.withDefaults()
	return maillog.New(maillog.Config{
		Retention:  cfg.LogRetention,
		MaxPerHour: cfg.MaxPerHour,
		Reason:     mailsettings.FailureReason,
		Sent: func(ctx context.Context, e maillog.Entry) {
			id := ""
			if e.ProviderID != nil {
				id = *e.ProviderID
			}
			dispatchMailEvent(ctx, MailSent{ID: e.ID, Mailable: e.Mailable, Connection: e.Connection, ProviderID: id})
			g.mailAlertSent(ctx, e)
		},
		Failed: func(ctx context.Context, e maillog.Entry, reason string, final bool) {
			dispatchMailEvent(ctx, MailFailed{ID: e.ID, Mailable: e.Mailable, Connection: e.Connection, Err: &MailError{Reason: reason}, Final: final})
			if err := g.hooks.OutboxMailFailed(ctx, e.ID, e.Mailable, reason, final); err != nil {
				laravel.Report(ctx, err)
			}
			g.mailAlertFailed(ctx, e, reason, final)
		},
	})
}

// dispatchMailEvent dispatches a mail event; a listener's error is
// reported, never returned to the sender.
func dispatchMailEvent(ctx context.Context, e any) {
	defer func() {
		if p := recover(); p != nil {
			slog.WarnContext(ctx, "pannier: a mail event could not be dispatched", "panic", p)
		}
	}()
	if err := event.Dispatch(ctx, e); err != nil {
		laravel.Report(ctx, err)
	}
}

// submissionMailSource is the email log's source of a submission's email.
func submissionMailSource(id string) string { return "submission_mail:" + id }

// MailPruneTask names the scheduled task that applies the email log's
// retention, and the command that does the same by hand.
const MailPruneTask = brand.Slug + ":mail prune"

// PruneMailLog deletes the email log's rows past their retention and
// records mail.log_pruned with the count. The scheduler runs it daily at
// 03:40.
func (g *Pannier) PruneMailLog(ctx context.Context) error {
	if !maillog.Ready(ctx) {
		return nil
	}
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	n, err := maillog.Prune(ctx, clock.Now(ctx), access.SystemPrincipal("Retention"))
	if n > 0 {
		slog.InfoContext(ctx, "pannier: pruned the email log", "count", n)
	}
	return err
}

// --- Find a person (ADR 0034, section 7) --------------------------------------

// mayReadMailLog reports whether p may read the email log: @mail read.
func (g *Pannier) mayReadMailLog(ctx context.Context, p access.Principal) bool {
	return g.mailLog != nil && maillog.Ready(ctx) && g.store.Can(ctx, p, access.Read, access.Mail).Allowed
}

// personMailLog counts the log's rows that name email, for p, who needs
// @mail read; 0 otherwise.
func (g *Pannier) personMailLog(ctx context.Context, p access.Principal, email string) (int, error) {
	if email == "" || !g.mayReadMailLog(ctx, p) {
		return 0, nil
	}
	ids, err := maillog.IDsFor(ctx, email, nil)
	return len(ids), err
}

// personMailLogRows reads the log's rows that name email, for an export.
func (g *Pannier) personMailLogRows(ctx context.Context, p access.Principal, email string) ([]any, error) {
	if email == "" || !g.mayReadMailLog(ctx, p) {
		return nil, nil
	}
	ids, err := maillog.IDsFor(ctx, email, nil)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	page, err := maillog.List(ctx, maillog.Query{IDs: ids})
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(page.Items))
	for _, e := range page.Items {
		out = append(out, e)
	}
	return out, nil
}

// eraseMailLog returns the part of an erasure that deletes the log's rows
// that name email (when p may delete log rows), and the rows of the
// erased submissions' emails (always: they go with the submission).
func (g *Pannier) eraseMailLog(p access.Principal, email string) func(ctx context.Context, mailIDs []string) (int, error) {
	if g.mailLog == nil {
		return nil
	}
	return func(ctx context.Context, mailIDs []string) (int, error) {
		if !maillog.Ready(ctx) {
			return 0, nil
		}
		sources := make([]string, 0, len(mailIDs))
		for _, id := range mailIDs {
			sources = append(sources, submissionMailSource(id))
		}
		byAddress := ""
		if email != "" && g.store.Can(ctx, p, access.Delete, access.Mail).Allowed {
			byAddress = email
		}
		ids, err := maillog.IDsFor(ctx, byAddress, sources)
		if err != nil || len(ids) == 0 {
			return 0, err
		}
		return maillog.Delete(ctx, ids)
	}
}

// failedMailSource marks the log's rows of a Pannier mail job's email
// failed, from the job's Failed method.
func (g *Pannier) failedMailSource(ctx context.Context, source string, err error) {
	if g.mailLog == nil {
		return
	}
	if ferr := g.mailLog.FailSource(ctx, source, mailsettings.FailureReason(err)); ferr != nil {
		laravel.Report(ctx, ferr)
	}
}

// failedMailJob marks the log's rows of a job that failed for good on a
// worker failed (queue.JobFailed).
func (g *Pannier) failedMailJob(ctx context.Context, jobID string, err error) {
	if g.mailLog == nil || jobID == "" {
		return
	}
	if ferr := g.mailLog.FailJob(ctx, jobID, mailsettings.FailureReason(err)); ferr != nil {
		laravel.Report(ctx, ferr)
	}
}

var errUnknownSource = errors.New("pannier: this email cannot be sent again: only Pannier's own emails can be rebuilt")

// resendLogged sends again the email of a log row, which only Pannier's
// own emails allow: a submission's email (through its delivery row) and a
// test email. p needs @mail update.
func (g *Pannier) resendLogged(ctx context.Context, p access.Principal, id string) error {
	if d := g.store.Can(ctx, p, access.Update, access.Mail); !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	e, err := maillog.Find(ctx, id)
	if errors.Is(err, maillog.ErrNotFound) {
		return store.ErrNotFound
	} else if err != nil {
		return err
	}
	source := ""
	if e.Source != nil {
		source = *e.Source
	}
	kind := ""
	switch {
	case strings.HasPrefix(source, "submission_mail:"):
		kind = "submission"
		err = g.resendSubmissionMail(ctx, access.SystemPrincipal("Mail"), strings.TrimPrefix(source, "submission_mail:"), true)
	case strings.HasPrefix(source, "test:"):
		if len(e.Recipients) == 0 {
			return errUnknownSource
		}
		kind = "test"
		_, err = g.mailTester.Test(ctx, nil, e.Recipients[0].Email)
	default:
		return errUnknownSource
	}
	var denied *store.DeniedError
	var conflict *store.ConflictError
	if errors.As(err, &denied) || errors.As(err, &conflict) || errors.Is(err, store.ErrNotFound) {
		return err
	}
	// Who sent it again, and which email: never an address. A send that
	// failed was still tried.
	outcome := audit.OK
	if err != nil {
		outcome = audit.Failed
	}
	if _, rerr := audit.Record(ctx, audit.Event{Event: audit.MailResent, Outcome: outcome, Subject: access.Mail, SubjectID: e.ID,
		Data: map[string]any{"mailable": e.Mailable, "source": kind}}.Actor(p)); rerr != nil && err == nil {
		err = rerr
	}
	return err
}

// adminMailLog is the Log tab's Send again.
type adminMailLog struct{ g *Pannier }

func (a adminMailLog) Resend(ctx context.Context, p access.Principal, id string) error {
	return a.g.resendLogged(ctx, p, id)
}
