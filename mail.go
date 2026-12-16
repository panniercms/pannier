package pannier

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/mailsvc"
)

// Mail (ADR 0035). Pannier registers two mailers from Register:
//
//   - pannier, set up in the admin's Mail tool, with fields locked by the
//     environment. The reference app makes it the default mailer.
//   - smtp, Pannier's SMTP transport set up by the environment only
//     (MAIL_HOST, MAIL_PORT, …), the variables Laravel Go removed.
//
// An application's own mailer of the same name wins, as Laravel Go
// promises.

// registerMail adds the pannier and smtp mailers.
func (g *Pannier) registerMail(app *laravel.Registrar) error {
	env := mailsettings.ReadEnv(app.Env(), app.Config())
	env.Offer = g.cfg.Mail.Offer
	g.mail = &mailsettings.Transport{Env: env}
	g.mailAlerts = g.newMailAlerts(g.mail)
	g.mail.Alerts = g.mailAlerts
	g.mailLog = g.newMailLog()
	g.mailTester = &mailsettings.Tester{Transport: g.mail, Site: app.Config().App.Name}
	app.Mailer(mailsettings.Mailer, g.mail)
	smtp, err := mailsettings.SMTPFromEnv(env)
	if err != nil {
		return err
	}
	app.Mailer(mailsettings.SMTPMailer, smtp)
	// Laravel Go's log mailer, the default while nothing is set up,
	// writes emails to the server's log. Wrapped, each one is in the email
	// log too, as logged rather than sent, so the Log tab shows what the
	// site would have sent. An application's own "log" mailer wins.
	app.Mailer(maillog.LogConnection, logMailer{})
	return nil
}

// logMailer is the log mailer, recorded in the email log.
type logMailer struct{}

func (logMailer) Send(ctx context.Context, email *mail.Email) error {
	return maillog.Send(ctx, maillog.LogConnection, email, func(ctx context.Context) error {
		return mail.LogTransport{}.Send(ctx, email)
	})
}

// checkMail is pannier:doctor's look at mail (internal/mailsvc).
func (g *Pannier) checkMail(e *doctor.Env) []doctor.Result {
	return mailsvc.Doctor(e, g.mail, g.mailTester)
}
