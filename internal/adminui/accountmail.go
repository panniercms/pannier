package adminui

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
)

// Account emails (ADR 0038, section 6). Each is a mailable with a view
// under the pannier namespace, which an application may override with
// vendor:publish. They are written in the recipient's language: their own,
// else the site's default (Config.AdminLanguage), else English; an
// invitation in the language chosen on the invite. A view cannot translate,
// so the mailable carries its sentences already written.
//
// Emails that carry a link (invitation, reset) are queued with
// mail.To(…).Queue(…): rendered at once and encrypted with APP_KEY in the
// queue, because the link's secret is stored only as a hash and must not
// sit in a plain job. The notices without a secret (password changed, email
// changed, deactivated) are Pannier mail jobs (Notice) with ADR 0035's
// retries, which load the user when they run.

// AccountEmail is what every account email's view shows.
type AccountEmail struct {
	Subject string
	Heading string
	// Before and After are the paragraphs above and below the button.
	Before, After []string
	// Button and URL are the button's label and link; no URL, no button.
	Button, URL string
	// LinkHint introduces the link written out under the button.
	LinkHint string
	Footer   string
}

func (e AccountEmail) message(view string) mail.Message {
	return mail.Message{Subject: e.Subject, View: brand.Slug + "::mails." + view, Data: e}
}

// InvitationEmail invites someone to create an account.
type InvitationEmail struct{ AccountEmail }

// Build renders mails/invitation.
func (m InvitationEmail) Build(ctx context.Context) mail.Message { return m.message("invitation") }

// ResetPasswordEmail carries a link to choose a new password.
type ResetPasswordEmail struct{ AccountEmail }

// Build renders mails/reset-password.
func (m ResetPasswordEmail) Build(ctx context.Context) mail.Message {
	return m.message("reset-password")
}

// PasswordChangedEmail tells someone their password was changed.
type PasswordChangedEmail struct{ AccountEmail }

// Build renders mails/password-changed.
func (m PasswordChangedEmail) Build(ctx context.Context) mail.Message {
	return m.message("password-changed")
}

// EmailChangedEmail tells the old address that the account's address was
// changed.
type EmailChangedEmail struct{ AccountEmail }

// Build renders mails/email-changed.
func (m EmailChangedEmail) Build(ctx context.Context) mail.Message { return m.message("email-changed") }

// DeactivatedEmail tells someone their account was deactivated.
type DeactivatedEmail struct{ AccountEmail }

// Build renders mails/deactivated.
func (m DeactivatedEmail) Build(ctx context.Context) mail.Message { return m.message("deactivated") }

// MailReady reports whether Pannier can email people (ADR 0038, section 6):
// the default mailer is not log, and when it is the pannier mailer, a
// connection is set up and its secret can be read. In a local environment
// with no connection the pannier mailer writes to the log, which counts as
// not set up: links are shown to copy, which is easier than finding them in
// the log.
func (h *Handlers) MailReady(ctx context.Context) bool {
	if h.Mail == nil || h.Mail.Transport == nil || h.Mail.Transport.Env == nil {
		return false
	}
	env := h.Mail.Transport.Env
	if !env.Managed() {
		return env.Mailer != "" && env.Mailer != "log"
	}
	s, err := mailsettings.Load(ctx, env)
	return err == nil && s.CanSend(ctx)
}

// LinkURL is the address of a link, built from APP_URL and the admin path,
// never from the request's Host, so a command can make one and a forged
// header cannot point one elsewhere.
func (h *Handlers) LinkURL(ctx context.Context, purpose, secret string) string {
	return appURL(ctx) + h.Path + "/" + purpose + "/" + secret
}

func appURL(ctx context.Context) (u string) {
	defer func() {
		if recover() != nil {
			u = ""
		}
	}()
	return strings.TrimRight(config.From(ctx).App.URL, "/")
}

func siteName(ctx context.Context) (name string) {
	defer func() {
		if recover() != nil {
			name = brand.Name
		}
	}()
	return cmp.Or(config.From(ctx).App.Name, brand.Name)
}

// emailLanguage is the language of an email to someone who chose tag, or
// Automatic ("").
func (h *Handlers) emailLanguage(tag string) string {
	return h.Languages.Resolve(tag, "", "").Tag
}

func userTag(u accounts.User) string {
	if u.Language == nil {
		return ""
	}
	return *u.Language
}

// writer writes messages in one language.
type writer func(key string, params ...any) string

func (h *Handlers) writer(tag string) writer {
	return func(key string, params ...any) string { return h.Languages.Render(tag, i18n.M(key, params...)) }
}

// QueueInvitation emails an invitation with its link. inviter is the
// name of the person who made it, or "" when no person did (the command
// line).
func (h *Handlers) QueueInvitation(ctx context.Context, l accounts.Link, secret, inviter string) error {
	w := h.writer(h.emailLanguage(l.ChosenLanguage()))
	site := siteName(ctx)
	role := l.InvitedRole()
	if r, err := accounts.FindRole(ctx, role); err == nil {
		role = r.Label
	}
	// Without an inviter (made on the command line), the email names none.
	subject := w("server.email.invite.subjectNoInviter", "site", site)
	body := w("server.email.invite.bodyNoInviter", "site", site, "role", role)
	if inviter != "" {
		subject = w("server.email.invite.subject", "inviter", inviter, "site", site)
		body = w("server.email.invite.body", "inviter", inviter, "site", site, "role", role)
	}
	email := AccountEmail{
		Subject: subject,
		Heading: w("server.email.invite.heading", "site", site),
		Before:  []string{body},
		Button:  w("server.email.invite.button"), URL: h.LinkURL(ctx, accounts.PurposeInvite, secret),
		After: []string{
			w("server.email.invite.expires", "count", int(accounts.InviteLifetime/(24*time.Hour))),
			w("server.email.invite.ignore"),
		},
		LinkHint: w("server.email.linkHint"),
		Footer:   w("server.email.footer", "site", site, "email", l.Email),
	}
	return h.queueLinkEmail(ctx, mail.To(mail.Addr(l.Email)), InvitationEmail{email})
}

// QueueReset emails u a link to choose a new password.
func (h *Handlers) QueueReset(ctx context.Context, u accounts.User, secret string) error {
	w := h.writer(h.emailLanguage(userTag(u)))
	site := siteName(ctx)
	email := AccountEmail{
		Subject: w("server.email.reset.subject", "site", site),
		Heading: w("server.email.reset.heading"),
		Before:  []string{w("server.email.reset.body", "site", site, "email", u.Email)},
		Button:  w("server.email.reset.button"), URL: h.LinkURL(ctx, accounts.PurposeReset, secret),
		After: []string{
			w("server.email.reset.expires", "count", int(accounts.ResetLifetime/time.Minute)),
			w("server.email.reset.ignore"),
		},
		LinkHint: w("server.email.linkHint"),
		Footer:   w("server.email.footer", "site", site, "email", u.Email),
	}
	return h.queueLinkEmail(ctx, mail.To(mail.Addr(u.Email, u.Name)), ResetPasswordEmail{email})
}

// queueLinkEmail renders an email with a link now, so a mistake in it
// fails the change that made the link, and queues it once the change
// commits. On the sync queue connection the laravel.mail.deliver job runs
// right there, once, and its error comes back here rather than as a
// queue.JobFailed, so this tells MailFailed (ADR 0042); with a worker the
// pannier package's JobFailed listener does. The error is returned either
// way, and a transaction reports it rather than failing: the link exists
// and can be sent again.
func (h *Handlers) queueLinkEmail(ctx context.Context, m *mail.Mailer, mailable mail.Mailable) error {
	email, err := m.Render(ctx, mailable)
	if err != nil {
		return err
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		err := m.QueueEmail(ctx, email)
		if err != nil && h.MailFailed != nil && mailsettings.DeliveredOnSync(ctx) {
			h.MailFailed(ctx, err)
		}
		return err
	})
}

// The kinds of Notice.
const (
	NoticePasswordChanged = "password_changed"
	NoticeEmailChanged    = "email_changed"
	NoticeDeactivated     = "deactivated"
)

// Notice is an account email without a secret, sent by a Pannier mail job
// that loads the user when it runs (ADR 0035, section 4).
type Notice struct {
	Kind   string    `json:"kind"`
	UserID string    `json:"user_id"`
	At     time.Time `json:"at"`
	// To is the address to write to: the old one for an email change.
	To string `json:"to"`
	// NewEmail is the new address, partly hidden, for an email change.
	NewEmail string `json:"new_email,omitempty"`
	// IP and Browser say where a password change came from, as the IP
	// setting keeps it.
	IP      string `json:"ip,omitempty"`
	Browser string `json:"browser,omitempty"`
	// Actor names who deactivated the account.
	Actor string `json:"actor,omitempty"`
}

// NewNotice describes a notice to u about a change made now, from the
// origin in ctx.
func NewNotice(ctx context.Context, kind string, u accounts.User) Notice {
	n := Notice{Kind: kind, UserID: u.ID, At: time.Now().UTC(), To: u.Email}
	if o, ok := audit.OriginOf(ctx); ok {
		n.IP, n.Browser = o.IP, Browser(o.UserAgent)
	}
	return n
}

// SendNotice sends a notice now. A notice whose user was deleted meanwhile
// is dropped.
func (h *Handlers) SendNotice(ctx context.Context, n Notice) error {
	u, err := accounts.FindUser(ctx, n.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	w := h.writer(h.emailLanguage(userTag(u)))
	site := siteName(ctx)
	when := n.At.UTC().Format("2006-01-02 15:04 UTC")
	to := cmp.Or(n.To, u.Email)
	email := AccountEmail{Footer: w("server.email.footer", "site", site, "email", to)}
	advice := func() {
		email.After = append(email.After, w("server.email.advice"))
		email.Button, email.URL = w("server.email.advice.button"), appURL(ctx)+h.Path+"/forgot-password"
	}
	var m mail.Mailable
	switch n.Kind {
	case NoticePasswordChanged:
		email.Subject = w("server.email.password.subject", "site", site)
		email.Heading = w("server.email.password.heading")
		email.Before = []string{w("server.email.password.body", "site", site, "email", u.Email, "when", when)}
		switch {
		case n.IP != "" && n.Browser != "":
			email.Before = append(email.Before, w("server.email.password.from", "ip", n.IP, "browser", n.Browser))
		case n.IP != "":
			email.Before = append(email.Before, w("server.email.password.fromIP", "ip", n.IP))
		}
		email.Before = append(email.Before, w("server.email.password.tokens"))
		advice()
		m = PasswordChangedEmail{email}
	case NoticeEmailChanged:
		email.Subject = w("server.email.address.subject", "site", site)
		email.Heading = w("server.email.address.heading")
		email.Before = []string{w("server.email.address.body", "site", site, "email", n.NewEmail, "when", when)}
		advice()
		m = EmailChangedEmail{email}
	case NoticeDeactivated:
		email.Subject = w("server.email.deactivated.subject", "site", site)
		email.Heading = w("server.email.deactivated.heading")
		email.Before = []string{
			w("server.email.deactivated.body", "actor", n.Actor, "site", site),
			w("server.email.deactivated.contact", "actor", n.Actor),
		}
		m = DeactivatedEmail{email}
	default:
		return nil
	}
	return mail.To(mail.Addr(to, u.Name)).Send(ctx, m)
}

// notify queues a notice through the job the pannier package registers, when
// mail is set up. A failure to queue it is reported, not returned: the
// change it is about has been made.
func (h *Handlers) notify(ctx context.Context, n Notice) {
	if h.Notify == nil || !h.MailReady(ctx) {
		return
	}
	if err := h.Notify(ctx, n); err != nil {
		reportErr(ctx, err)
	}
}

// MaskEmail hides most of an address's local part: a***@example.org.
func MaskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "***"
	}
	r := []rune(local)
	return string(r[0]) + "***@" + domain
}

// Browser names the browser and system of a User-Agent header in a few
// words, such as "Firefox on Windows", or "" when it cannot tell.
func Browser(ua string) string {
	if ua == "" {
		return ""
	}
	name := ""
	for _, b := range []struct{ token, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, b.token) {
			name = b.name
			break
		}
	}
	system := ""
	for _, s := range []struct{ token, name string }{
		{"iPhone", "iOS"}, {"iPad", "iPadOS"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Mac OS X", "macOS"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, s.token) {
			system = s.name
			break
		}
	}
	switch {
	case name != "" && system != "":
		return name + " (" + system + ")"
	case name != "":
		return name
	}
	return system
}
