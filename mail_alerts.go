package pannier

import (
	"context"

	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/notifications"
)

// Mail alerts (ADR 0035, section 6): the pannier mailer's backup connection
// and the email log tell mailsettings.Alerts what happens, and it decides
// when an alert is due and sends it in the admin, by email through the
// other connection, and to the alert webhook.

// newMailAlerts makes the alerts of the pannier mailer t.
func (g *Pannier) newMailAlerts(t *mailsettings.Transport) *mailsettings.Alerts {
	return &mailsettings.Alerts{
		Transport:  t,
		Recipients: g.mailAlertRecipients,
		Write:      g.writeIn,
		Notify:     g.mailAlertNotify,
		Webhook:    &mailsettings.Webhook{AllowPrivate: t.Env.PrivateHosts},
		Limit:      g.cfg.Mail.withDefaults().MaxPerHour,
		URL: func(ctx context.Context) string {
			return appURLOf(ctx) + g.cfg.AdminPath + "/mail/alerts"
		},
		Site: appName,
	}
}

// mailAlertRecipients are the active people who may update the mail
// settings, in their own language.
func (g *Pannier) mailAlertRecipients(ctx context.Context) ([]mailsettings.AlertRecipient, error) {
	users, err := model.Query[accounts.User]().WhereNull("deactivated_at").Where("kind", "<>", accounts.KindService).OrderBy("created_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	var out []mailsettings.AlertRecipient
	for _, u := range users {
		if !g.store.Can(ctx, u.Principal(), access.Update, access.Mail).Allowed {
			continue
		}
		language := ""
		if u.Language != nil {
			language = *u.Language
		}
		out = append(out, mailsettings.AlertRecipient{Email: u.Email, Name: u.Name, Language: language})
	}
	return out, nil
}

// writeIn renders m in the language tag chose ("" is the site's default).
func (g *Pannier) writeIn(tag string, m i18n.Message) string {
	if g.admin == nil || g.admin.Languages == nil {
		return i18n.English(m)
	}
	l := g.admin.Languages
	return l.Render(l.Resolve(tag, "", "").Tag, m)
}

// mailAlertNotify is the admin's half of an alert. An email that failed
// for good is mail.failed (ADR 0042), told where the failure is seen; mail
// not set up and an unreadable secret are the home page's warning. The
// backup sending for a failing primary, and the cap, are mail.alert.
func (g *Pannier) mailAlertNotify(ctx context.Context, a mailsettings.Alert) {
	if a.Cause != mailsettings.CauseFailover && a.Cause != mailsettings.CauseCap {
		return
	}
	_ = notifications.Safely(ctx, notifications.MailAlert, func() error {
		return g.notifier().MailAlert(ctx, a.Cause, a.Reason, a.Limit)
	})
}

// mailAlertSent and mailAlertFailed tell the alerts what the email log
// saw, except about alert emails themselves, which never raise an alert.
func (g *Pannier) mailAlertSent(ctx context.Context, e maillog.Entry) {
	if g.mailAlerts == nil || e.Mailable == mailsettings.AlertMailable {
		return
	}
	g.mailAlerts.Sent(ctx, e.Connection)
}

func (g *Pannier) mailAlertFailed(ctx context.Context, e maillog.Entry, reason string, final bool) {
	if g.mailAlerts == nil || e.Mailable == mailsettings.AlertMailable {
		return
	}
	switch {
	case reason == "cap":
		g.mailAlerts.Cap(ctx)
	case final:
		g.mailAlerts.Failed(ctx, e.Connection, reason)
	}
}
