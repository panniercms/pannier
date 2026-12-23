package pannier

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/brand"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
)

// Editors' notifications of a submission (ADR 0034, section 5). The submit
// writes a row per rule in pannier_submission_mail and queues a
// SendSubmissionMail job with the row's ID only, which waits for the
// commit. The job loads the submission when it runs, so a submission
// deleted meanwhile sends nothing, and the jobs table never holds a value.
// It has ADR 0035's five tries over about 2.5 hours; when the last fails,
// or the one attempt on the sync connection, Failed marks the row failed
// and tells whoever may change the mail settings (mail.failed, ADR 0042).

// SendSubmissionMail is the job that sends one email of a submission.
type SendSubmissionMail struct {
	ID string `json:"id"`
}

func init() {
	// Cancelled in the Jobs tool, the email would stay marked as queued
	// in pannier_submission_mail, so the tool refuses (ADR 0050, section
	// 6). Laravel Go names the job by its type's package path and name.
	t := reflect.TypeFor[SendSubmissionMail]()
	jobs.Protect(t.PkgPath()+"."+t.Name(), i18n.M("server.jobs.keptSubmissionMail"))
}

// JobOptions are Pannier's mail jobs' five tries.
func (SendSubmissionMail) JobOptions() queue.Options { return mailsettings.JobOptions }

// Handle sends the email now.
func (j SendSubmissionMail) Handle(ctx context.Context) error {
	g := From(ctx)
	if g == nil {
		return queue.Fail(errors.New("pannier: the submission email found no Pannier in the application"))
	}
	ctx = maillog.WithOrigin(ctx, maillog.Origin{Mailable: "pannier.SubmissionNotification", Source: submissionMailSource(j.ID)})
	err := g.sendSubmissionMail(ctx, j.ID)
	if err != nil {
		_ = g.store.MailResult(ctx, j.ID, err, false)
	}
	return mailsettings.Settle(err)
}

// Failed marks the email failed for good and notifies (mail.failed).
// Laravel Go calls it after the last try on a worker, and after the one
// attempt on the sync connection, which dispatches no queue.JobFailed.
func (j SendSubmissionMail) Failed(ctx context.Context, err error) error {
	g := From(ctx)
	if g == nil {
		return nil
	}
	if rerr := g.store.MailResult(ctx, j.ID, err, true); rerr != nil {
		laravel.Report(ctx, rerr)
	}
	g.failedMailSource(ctx, submissionMailSource(j.ID), err)
	g.mailFailed(ctx, err)
	return nil
}

// queueSubmissionMail queues the jobs of a submission's emails, from the
// submit's transaction: Laravel Go dispatches them once it commits.
func (g *Pannier) queueSubmissionMail(ctx context.Context, _ store.Submission, ids []string) error {
	for _, id := range ids {
		if _, err := queue.Dispatch(ctx, SendSubmissionMail{ID: id}); err != nil {
			return err
		}
	}
	return nil
}

// sendSubmissionMail sends the email of row id: to each recipient group,
// in its language.
func (g *Pannier) sendSubmissionMail(ctx context.Context, id string) error {
	row, err := g.store.FindSubmissionMail(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil // Its submission was deleted: nothing to send.
	} else if err != nil {
		return err
	}
	if row.Status == store.MailSent || row.Status == store.MailSkipped {
		return nil
	}
	if ok, err := g.store.MailAttempt(ctx, id); err != nil || !ok {
		return err
	}
	sub, err := g.store.FindSubmission(ctx, row.SubmissionID)
	if errors.Is(err, store.ErrNotFound) || err == nil && sub.Status == store.SubmissionSpam {
		return nil
	} else if err != nil {
		return err
	}
	if row.Kind == store.MailConfirm {
		ctx = maillog.WithOrigin(ctx, maillog.Origin{Mailable: "pannier.ConfirmationEmail", Source: submissionMailSource(id)})
		return g.sendConfirmation(ctx, id, row, sub)
	}
	def := g.Registry().DefaultLocale()
	rec, err := g.store.GetVersion(ctx, access.SystemPrincipal("Forms"), internalforms.Name, sub.FormID, sub.FormVersion, store.ReadOptions{Locale: def})
	if err != nil {
		return err
	}
	d := internalforms.Parse(rec)
	var rule *internalforms.Notification
	for i := range d.Notifications {
		if row.Rule != nil && d.Notifications[i].Key == *row.Rule {
			rule = &d.Notifications[i]
		}
	}
	if rule == nil {
		// The rule is gone from the form's settings: send to the row's
		// recipients with the defaults.
		rule = &internalforms.Notification{To: internalforms.Addresses(row.Recipient), ReplyToSubmitter: true, IncludeValues: true}
	}
	groups, err := g.recipientLanguages(ctx, internalforms.Addresses(row.Recipient))
	if err != nil {
		return err
	}
	var replyTo []mail.Address
	if rule.ReplyToSubmitter {
		if name := d.FirstEmail(); name != "" {
			if addr, ok := sub.Data[name].(string); ok && addr != "" {
				replyTo = []mail.Address{mail.Addr(addr)}
			}
		}
	}
	for _, grp := range groups {
		email := g.submissionEmail(ctx, &d, rule, sub, grp.lang)
		recipients := make([]mail.Recipient, 0, len(grp.to))
		for _, addr := range grp.to {
			recipients = append(recipients, mail.Addr(addr))
		}
		m := email.Build(ctx)
		m.ReplyTo = replyTo
		if err := mail.To(recipients...).Send(ctx, builtMessage{m}); err != nil {
			return err
		}
	}
	return g.store.MailResult(ctx, id, nil, true)
}

// builtMessage is a mail.Message that is already built.
type builtMessage struct{ m mail.Message }

func (b builtMessage) Build(ctx context.Context) mail.Message { return b.m }

type languageGroup struct {
	lang string
	to   []string
}

// recipientLanguages groups addresses by language: a Pannier user's admin
// language, else the site's (ADR 0036, question 10).
func (g *Pannier) recipientLanguages(ctx context.Context, to []string) ([]languageGroup, error) {
	var groups []languageGroup
	add := func(lang, addr string) {
		for i := range groups {
			if groups[i].lang == lang {
				groups[i].to = append(groups[i].to, addr)
				return
			}
		}
		groups = append(groups, languageGroup{lang: lang, to: []string{addr}})
	}
	for _, addr := range to {
		tag := ""
		users, err := model.Query[accounts.User]().WhereEq("email", strings.ToLower(addr)).Limit(1).Get(ctx)
		if err != nil {
			return nil, err
		}
		if len(users) == 1 && users[0].Language != nil {
			tag = *users[0].Language
		}
		add(g.admin.Languages.Resolve(tag, "", "").Tag, addr)
	}
	return groups, nil
}

// submissionEmail writes the email of a rule in lang.
func (g *Pannier) submissionEmail(ctx context.Context, d *internalforms.Definition, rule *internalforms.Notification, sub store.Submission, lang string) forms.SubmissionEmail {
	w := func(key string, params ...any) string { return g.admin.Languages.Render(lang, i18n.M(key, params...)) }
	site := appName(ctx)
	when := sub.CreatedAt.UTC().Format("2006-01-02 15:04 UTC")
	values := map[string]string{"form": d.Title, "site": site, "date": sub.CreatedAt.UTC().Format(time.DateOnly)}
	yes, no := w("server.email.submission.yes"), w("server.email.submission.no")
	for _, f := range d.Questions() {
		if f.Sensitive {
			values[f.Name] = "" // Sensitive answers are never emailed.
			continue
		}
		values[f.Name] = internalforms.Line(submissionAnswer(f, sub, yes, no, w))
	}
	subject := w("server.email.submission.subject", "form", d.Title)
	if rule.Subject != "" {
		subject = internalforms.Placeholders(rule.Subject, values)
	}
	e := forms.SubmissionEmail{
		Subject: internalforms.Line(subject),
		Heading: w("server.email.submission.heading", "form", d.Title),
		Intro:   w("server.email.submission.intro", "form", d.Title, "site", site, "when", when),
		Button:  w("server.email.submission.button"),
		URL:     appURLOf(ctx) + g.cfg.AdminPath + "/forms/" + d.ID + "/submissions?open=" + sub.ID,
		Footer:  w("server.email.submission.footer", "site", site, "email", strings.Join(rule.To, ", ")),
	}
	if sub.Page != "" {
		e.Page = w("server.email.submission.page", "page", sub.Page)
	}
	if !rule.IncludeValues {
		e.NoValues = w("server.email.submission.noValues")
		return e
	}
	e.Answers = emailAnswers(d, sub, w)
	return e
}

// emailAnswers are a submission's answers for an email, each under its
// label; sensitive answers are never included (ADR 0034, section 7).
func emailAnswers(d *internalforms.Definition, sub store.Submission, w func(string, ...any) string) []forms.Answer {
	yes, no, empty := w("server.email.submission.yes"), w("server.email.submission.no"), w("server.email.submission.empty")
	var out []forms.Answer
	for _, f := range d.Questions() {
		if f.Sensitive {
			continue
		}
		v := submissionAnswer(f, sub, yes, no, w)
		out = append(out, forms.Answer{Label: cmp.Or(f.Label, f.Name), Value: cmp.Or(v, empty)})
	}
	return out
}

// submissionAnswer writes a submission's answer to f as text: a file
// field's files by name and size (ADR 0034, phase 4), never the files
// themselves, which the admin's link in the email reaches; any other
// field as answerText does.
func submissionAnswer(f internalforms.Field, sub store.Submission, yes, no string, w func(string, ...any) string) string {
	if f.IsFile() {
		return store.FilesText(sub.FilesOf(f.Name))
	}
	return answerText(f, sub.Data[f.Name], yes, no, w)
}

// answerText writes a stored answer as text: an option's label, yes or
// no, a consent with what was agreed to.
func answerText(f internalforms.Field, v any, yes, no string, w func(string, ...any) string) string {
	switch f.Type {
	case internalforms.TypeSelect:
		label := func(value string) string {
			for _, o := range f.Options {
				if o.Value == value {
					return cmp.Or(o.Label, value)
				}
			}
			return value
		}
		switch t := v.(type) {
		case string:
			return label(t)
		case []any:
			parts := make([]string, 0, len(t))
			for _, it := range t {
				parts = append(parts, label(fmt.Sprint(it)))
			}
			return strings.Join(parts, ", ")
		}
	case internalforms.TypeConsent:
		if m, ok := v.(map[string]any); ok {
			if given, _ := m["given"].(bool); given {
				text, _ := m["text"].(string)
				return w("server.email.submission.consent", "text", text)
			}
			return no
		}
	}
	return internalforms.Display(v, yes, no)
}

// appName is APP_NAME, or the product's name.
func appName(ctx context.Context) (name string) {
	defer func() {
		if recover() != nil {
			name = brand.Name
		}
	}()
	return cmp.Or(config.From(ctx).App.Name, brand.Name)
}

// appURLOf is APP_URL without a trailing slash.
func appURLOf(ctx context.Context) (u string) {
	defer func() {
		if recover() != nil {
			u = ""
		}
	}()
	return strings.TrimRight(config.From(ctx).App.URL, "/")
}

// releaseSubmissions writes and queues the notifications of submissions
// taken out of spam (ADR 0034, section 11), in the status change's
// transaction.
func (g *Pannier) releaseSubmissions(ctx context.Context, subs []store.Submission) error {
	def := g.Registry().DefaultLocale()
	for _, sub := range subs {
		rec, err := g.store.GetVersion(ctx, access.SystemPrincipal("Forms"), internalforms.Name, sub.FormID, sub.FormVersion, store.ReadOptions{Locale: def})
		if errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		d := internalforms.Parse(rec)
		var ids []string
		for _, rule := range d.Notifications {
			id, err := g.store.AddSubmissionMail(ctx, sub.ID, rule.Key, strings.Join(rule.To, ", "))
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if err := g.queueSubmissionMail(ctx, sub, ids); err != nil {
			return err
		}
	}
	return nil
}

// resendSubmissionMail queues an email again (Send again). fromLog says
// the Mail tool's log asked (store.RequeueMail).
func (g *Pannier) resendSubmissionMail(ctx context.Context, p access.Principal, id string, fromLog bool) error {
	m, err := g.store.RequeueMail(ctx, p, id, fromLog)
	if err != nil {
		return err
	}
	_, err = queue.Dispatch(ctx, SendSubmissionMail{ID: m.ID})
	if err != nil && mailsettings.DeliveredOnSync(ctx) {
		// On sync the job ran here and its Failed already recorded it.
		return nil
	}
	return err
}

// adminForms is what the admin needs of the forms, or nil without them.
func (g *Pannier) adminForms() adminui.Forms {
	if !g.hasForms {
		return nil
	}
	return adminForms{g}
}

type adminForms struct{ g *Pannier }

func (a adminForms) Resend(ctx context.Context, p access.Principal, mailID string) error {
	return a.g.resendSubmissionMail(ctx, p, mailID, false)
}

func (a adminForms) MailReady(ctx context.Context) bool { return a.g.admin.MailReady(ctx) }

func (a adminForms) DownloadFile(r *web.Request, p access.Principal, submissionID, fileID string) (*web.Response, error) {
	return a.g.downloadSubmissionFile(r, p, submissionID, fileID)
}

func (a adminForms) Captcha() string {
	if a.g.captcha == nil {
		return ""
	}
	return captchaName(a.g.captcha.Provider())
}
