package adminui

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The Mail tool (ADR 0035): the connection and sender of the pannier
// mailer, with fields the environment sets shown as locked, and a test
// email. Secrets never reach the page: it gets whether one is saved, when
// and by whom, and the last four characters of an API key.

// mailTestLimit is how many test emails one user may send an hour.
var mailTestLimit = rate.PerHour(10)

func (h *Handlers) mailPage(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Mail); err != nil {
		return h.fail(r, err)
	}
	env := h.Mail.Transport.Env
	s, err := mailsettings.Load(r, env)
	if err != nil {
		return h.fail(r, err)
	}
	settings, secret := connectionProps(r, s.Connection)
	settings["from_address"], settings["from_name"] = s.FromAddress, s.FromName
	settings["force_from"], settings["reply_to"] = s.ForceFrom, s.ReplyTo
	kinds := slices.Clone(mailsettings.Kinds)
	if len(env.Offer) > 0 {
		kinds = append(kinds, mailsettings.KindApp)
	}
	var lastSent any
	failures := 0
	if maillog.Ready(r) {
		if t, err := maillog.LastSent(r); err == nil && !t.IsZero() {
			lastSent = t
		}
		failures, _ = maillog.Failures(r, time.Now().Add(-24*time.Hour))
	}
	u := principal(r)
	email := ""
	if current := accounts.Current(r); current != nil {
		email = current.Email
	}
	return inertia.Render("Mail", inertia.Props{
		"mail": map[string]any{
			"mailer": env.Mailer, "managed": env.Managed(), "local": env.Local, "setUp": s.SetUp(r),
			"settings": settings, "secret": secret, "locked": s.Locked,
			"kinds": kinds, "offer": nonNil(env.Offer), "ports": mailsettings.AdminPorts,
			"lastSent": lastSent, "recentFailures": failures,
			"privateHosts": env.AllowsPrivateHosts(), "helo": env.HELO,
			"updatedAt": s.UpdatedAt, "updatedBy": s.UpdatedBy,
			"backup": s.Backup != nil, "backupSetUp": s.BackupSetUp(r),
		},
		"openAlerts": openMailAlerts(r),
		"me":         email,
		"can":        map[string]any{"update": h.decision(r, h.Store.Can(r, u, access.Update, access.Mail))},
	})
}

// MailLog is what the Log tab needs of the pannier package: Send again,
// which rebuilds Pannier's own emails.
type MailLog interface {
	Resend(ctx context.Context, p access.Principal, id string) error
}

// mailLogPerPage is how many rows the Log tab shows.
const mailLogPerPage = 50

// mailLogPage is the Mail tool's Log tab (ADR 0035, section 5): the email
// log with filters kept in the URL, each row's attempts and error, Send
// again and Delete. No body is stored, so none is shown.
func (h *Handlers) mailLogPage(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Mail); err != nil {
		return h.fail(r, err)
	}
	q := r.URL.Query()
	query := maillog.Query{Recipient: strings.TrimSpace(q.Get("recipient")), Mailable: q.Get("mailable"), Limit: mailLogPerPage}
	filters := map[string]any{"status": "", "since": "", "until": "", "recipient": query.Recipient, "mailable": query.Mailable}
	if s := q.Get("status"); slices.Contains(maillog.Statuses, s) {
		query.Status = []string{s}
		filters["status"] = s
	}
	if t, err := time.Parse(time.DateOnly, q.Get("since")); err == nil {
		query.Since = t
		filters["since"] = q.Get("since")
	}
	if t, err := time.Parse(time.DateOnly, q.Get("until")); err == nil {
		query.Until = t.AddDate(0, 0, 1)
		filters["until"] = q.Get("until")
	}
	page := max(1, atoi(q.Get("page")))
	query.Offset = (page - 1) * mailLogPerPage
	result := maillog.Page{Items: []maillog.Entry{}}
	var mailables []string
	if maillog.Ready(r) {
		var err error
		if result, err = maillog.List(r, query); err != nil {
			return h.fail(r, err)
		}
		if mailables, err = maillog.Mailables(r); err != nil {
			return h.fail(r, err)
		}
	}
	rows := make([]map[string]any, 0, len(result.Items))
	for _, e := range result.Items {
		source := ""
		if e.Source != nil {
			source = *e.Source
		}
		rows = append(rows, map[string]any{
			"id": e.ID, "mailable": e.Mailable, "connection": e.Connection, "from": e.FromAddress, "recipients": e.Recipients,
			"subject": e.Subject, "status": e.Status, "attempts": e.Attempts, "error": e.Error, "providerId": e.ProviderID,
			"createdAt": e.CreatedAt, "sentAt": e.SentAt, "updatedAt": e.UpdatedAt,
			"resendable": strings.HasPrefix(source, "submission_mail:") || strings.HasPrefix(source, "test:"),
		})
	}
	p := principal(r)
	return inertia.Render("MailLog", inertia.Props{
		"rows": rows, "total": result.Total, "page": page, "perPage": mailLogPerPage, "openAlerts": openMailAlerts(r),
		"filters": filters, "statuses": maillog.Statuses, "mailables": nonNil(mailables),
		"can": map[string]bool{
			"update": h.Store.Can(r, p, access.Update, access.Mail).Allowed,
			"delete": h.Store.Can(r, p, access.Delete, access.Mail).Allowed,
		},
	})
}

// resendLogged is Send again on a row of the log.
func (h *Handlers) resendLogged(r *web.Request) *web.Response {
	if h.Mail == nil || h.MailLog == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.MailLog.Resend(r, principal(r), r.PathValue("id")); err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) || errors.Is(err, store.ErrNotFound) {
			return h.fail(r, err)
		}
		h.flashError(r, h.text(r, i18n.M("server.mail.resendFailed")))
		return web.Back()
	}
	h.flash(r, i18n.M("server.mail.resent"))
	return web.Back()
}

// destroyLogged deletes the rows chosen, for @mail delete.
func (h *Handlers) destroyLogged(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[struct {
		IDs []string `json:"ids"`
	}](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Delete, access.Mail); err != nil {
		return h.fail(r, err)
	}
	n, err := maillog.Remove(r, principal(r), in.IDs)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mail.logDeleted", "count", n))
	return web.Back()
}

// mailFailures is what the home page says about emails that failed in the
// last 24 hours, to people who may read the Mail tool.
func (h *Handlers) mailFailures(r *web.Request) any {
	if h.Mail == nil || !maillog.Ready(r) || !h.Store.Can(r, principal(r), access.Read, access.Mail).Allowed {
		return nil
	}
	n, err := maillog.Failures(r, time.Now().Add(-24*time.Hour))
	if err != nil || n == 0 {
		return nil
	}
	return map[string]any{"count": n, "href": h.Path + "/mail/log?status=failed"}
}

func (h *Handlers) updateMail(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[mailsettings.Input](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Mail); err != nil {
		return h.fail(r, err)
	}
	if _, err := mailsettings.Save(r, access.AuthorizerFunc(h.Store.Can), principal(r), h.Mail.Transport.Env, in); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mail.saved"))
	return web.Back()
}

// mailTestInput is the test form: where to send, and the form's values,
// saved or not (nil tests the saved settings).
type mailTestInput struct {
	To       string              `json:"to"`
	Settings *mailsettings.Input `json:"settings"`
	// Backup tests the backup connection.
	Backup bool `json:"backup"`
}

// testMail sends a test email and answers with its steps as JSON.
func (h *Handlers) testMail(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[mailTestInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Mail); err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			return web.Abortf(http.StatusForbidden, "%s", h.reason(r, denied.Decision))
		}
		return web.Fail(err)
	}
	key := "pannier-mail-test:" + principal(r).ID
	// Taken before the test is sent, atomically, so parallel requests
	// cannot send more than the limit.
	if _, err := rate.Attempt(r, key, mailTestLimit); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			minutes := max(int(math.Ceil(tooMany.RetryAfter.Minutes())), 1)
			res := web.JSON(map[string]any{"message": h.text(r, i18n.M("server.mail.testThrottled", "count", minutes))}).WithStatus(http.StatusTooManyRequests)
			for k, v := range tooMany.Header() {
				res.Header[k] = v
			}
			return res
		}
		return web.Fail(err)
	}
	test := h.Mail.Test
	if in.Backup {
		test = h.Mail.TestBackup
	}
	res, err := test(r, in.Settings, in.To)
	if err != nil {
		return h.fail(r, err)
	}
	mailsettings.RecordTest(r, principal(r), res)
	return web.JSON(res)
}

// mailWarning is what the home page says about mail to people who may read
// the Mail tool: nil when mail is set up.
func (h *Handlers) mailWarning(r *web.Request) any {
	if h.Mail == nil || !h.Store.Can(r, principal(r), access.Read, access.Mail).Allowed {
		return nil
	}
	env := h.Mail.Transport.Env
	if !env.Managed() {
		if env.Mailer == "log" && !env.Local {
			return map[string]any{"reason": "log"}
		}
		return nil
	}
	s, err := mailsettings.Load(r, env)
	if err != nil || s.SetUp(r) {
		return nil
	}
	reason := "none"
	if s.Connection != nil && s.Connection.SecretState(r) == mailsettings.SecretUnreadable {
		reason = "unreadable"
	} else if s.Connection != nil {
		reason = "incomplete"
	}
	return map[string]any{"reason": reason, "local": env.Local}
}
