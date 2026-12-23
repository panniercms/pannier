package adminui

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The Mail tool's tabs of ADR 0035, phase 3: the backup connection, the
// alerts and the Domain check. As on the settings tab, no secret reaches
// the page: the backup's password or key and the alert webhook's URL are
// shown as saved or not.

// connectionProps are a connection's fields and its secret's state as the
// page shows them, never the secret.
func connectionProps(r *web.Request, c *mailsettings.Connection) (map[string]any, map[string]any) {
	settings := map[string]any{
		"kind": "", "host": "", "port": 0, "encryption": string(mailer.StartTLS), "auth": string(mailer.AuthAuto),
		"username": "", "helo": "",
		"region": "", "access_key_id": "", "configuration_set": "", "message_stream": "", "domain": "", "mailer": "",
	}
	secret := map[string]any{"state": mailsettings.SecretNone, "hint": "", "setAt": nil, "setBy": ""}
	if c == nil {
		return settings, secret
	}
	settings["kind"] = c.Kind
	switch c.Kind {
	case mailsettings.KindSMTP:
		settings["host"], settings["port"], settings["username"], settings["helo"] = c.Host, c.Port, c.Username, c.HELO
		if c.Encryption != "" {
			settings["encryption"] = string(c.Encryption)
		}
		if c.Auth != "" {
			settings["auth"] = string(c.Auth)
		}
	case mailsettings.KindSES:
		settings["region"], settings["access_key_id"], settings["configuration_set"] = c.Region, c.Username, c.Host
	case mailsettings.KindPostmark:
		settings["message_stream"] = c.Host
	case mailsettings.KindMailgun:
		settings["region"], settings["domain"] = c.Region, c.Host
	case mailsettings.KindApp:
		settings["mailer"] = c.Host
	}
	secret = map[string]any{"state": c.SecretState(r), "hint": c.SecretHint, "setAt": c.SecretSetAt, "setBy": c.SecretSetBy}
	return settings, secret
}

// openMailAlerts counts the alerts that are open, for the Alerts tab's
// count.
func openMailAlerts(r *web.Request) int {
	if !audit.Ready(r, mailsettings.AlertsTable) {
		return 0
	}
	n, _ := mailsettings.OpenAlerts(r)
	return n
}

// mailBackupPage is the Backup connection tab: a second connection the
// pannier mailer tries when the primary fails (ADR 0035, section 4).
func (h *Handlers) mailBackupPage(r *web.Request) *web.Response {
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
	settings, secret := connectionProps(r, s.Backup)
	kinds := slices.Clone(mailsettings.Kinds)
	if len(env.Offer) > 0 {
		kinds = append(kinds, mailsettings.KindApp)
	}
	primary := ""
	if s.Connection != nil {
		primary = s.Connection.Kind
	}
	email := ""
	if current := accounts.Current(r); current != nil {
		email = current.Email
	}
	u := principal(r)
	return inertia.Render("MailBackup", inertia.Props{
		"backup": map[string]any{
			"managed": env.Managed(), "setUp": s.BackupSetUp(r), "primary": primary, "primarySetUp": s.SetUp(r),
			"settings": settings, "secret": secret, "locked": map[string]string{},
			"kinds": kinds, "offer": nonNil(env.Offer), "ports": mailsettings.AdminPorts,
			"privateHosts": env.PrivateHosts, "helo": env.HELO,
		},
		"openAlerts": openMailAlerts(r),
		"me":         email,
		"can":        map[string]any{"update": h.decision(r, h.Store.Can(r, u, access.Update, access.Mail))},
	})
}

func (h *Handlers) updateMailBackup(r *web.Request) *web.Response {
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
	if _, err := mailsettings.SaveBackup(r, access.AuthorizerFunc(h.Store.Can), principal(r), h.Mail.Transport.Env, in); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mail.backupSaved"))
	return web.Back()
}

// mailAlertsPage is the Alerts tab (ADR 0035, section 6): who gets alert
// emails, the webhook, and the state of each cause.
func (h *Handlers) mailAlertsPage(r *web.Request) *web.Response {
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
	states := []mailsettings.AlertState{}
	if audit.Ready(r, mailsettings.AlertsTable) {
		if states, err = mailsettings.AlertStates(r); err != nil {
			return h.fail(r, err)
		}
	}
	u := principal(r)
	return inertia.Render("MailAlerts", inertia.Props{
		"alerts": map[string]any{
			"managed": env.Managed(), "to": strings.Join(s.AlertTo, "\n"), "alertsOn": s.AlertsOn,
			"webhook": s.WebhookState(r), "states": states, "causes": mailsettings.Causes,
			"primarySetUp": s.SetUp(r), "backupSetUp": s.BackupSetUp(r), "max": mailsettings.MaxAlertAddresses,
		},
		"openAlerts": openMailAlerts(r),
		"can":        map[string]any{"update": h.decision(r, h.Store.Can(r, u, access.Update, access.Mail))},
	})
}

func (h *Handlers) updateMailAlerts(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[mailsettings.AlertInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Mail); err != nil {
		return h.fail(r, err)
	}
	if _, err := mailsettings.SaveAlerts(r, access.AuthorizerFunc(h.Store.Can), principal(r), h.Mail.Transport.Env, in); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mail.alertsSaved"))
	return web.Back()
}

// mailDomainPage is the Domain check tab. The check itself runs when the
// page asks (checkMailDomain), so the page opens at once.
func (h *Handlers) mailDomainPage(r *web.Request) *web.Response {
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
	kind := ""
	if s.Connection != nil {
		kind = s.Connection.Kind
	}
	u := principal(r)
	return inertia.Render("MailDomain", inertia.Props{
		"domain": map[string]any{
			"domain": s.Domain(env), "kind": kind, "selector": s.DKIMSelector,
			"providerSelector": mailsettings.ProviderSelector(kind), "managed": env.Managed(),
		},
		"openAlerts": openMailAlerts(r),
		"can":        map[string]any{"update": h.decision(r, h.Store.Can(r, u, access.Update, access.Mail))},
	})
}

// mailDomainLimit is how many Domain checks one user may run a minute.
var mailDomainLimit = rate.PerMinute(20)

// checkMailDomain runs the Domain check and answers with its results as
// JSON, each with its sentence in the reader's language.
func (h *Handlers) checkMailDomain(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Mail); err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			return web.Abortf(http.StatusForbidden, "%s", h.reason(r, denied.Decision))
		}
		return web.Fail(err)
	}
	if _, err := rate.Attempt(r, "pannier-mail-domain:"+principal(r).ID, mailDomainLimit); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			return web.JSON(map[string]any{"message": h.text(r, i18n.M("server.mail.domainThrottled"))}).WithStatus(http.StatusTooManyRequests)
		}
		return web.Fail(err)
	}
	rep, err := h.Mail.CheckDomain(r)
	if err != nil {
		return web.Fail(err)
	}
	checks := make([]map[string]any, 0, len(rep.Checks))
	for _, c := range rep.Checks {
		checks = append(checks, map[string]any{
			"check": c.Check, "status": c.Status, "code": c.Code, "name": c.Name, "records": c.Records,
			"lookups": c.Lookups, "text": h.text(r, c.Message),
		})
	}
	return web.JSON(map[string]any{"domain": rep.Domain, "kind": rep.Kind, "selector": rep.Selector, "checks": checks}).
		WithHeader("Cache-Control", "no-store")
}

// updateMailDomain saves the DKIM selector the Domain check reads.
func (h *Handlers) updateMailDomain(r *web.Request) *web.Response {
	if h.Mail == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[struct {
		Selector string `json:"dkim_selector"`
	}](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Mail); err != nil {
		return h.fail(r, err)
	}
	if _, err := mailsettings.SaveSelector(r, access.AuthorizerFunc(h.Store.Can), principal(r), h.Mail.Transport.Env, in.Selector); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mail.selectorSaved"))
	return web.Back()
}
