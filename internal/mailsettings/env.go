// Package mailsettings keeps the site's mail settings (ADR 0035): the
// sender and the connection, in Pannier's own tables, with the password or
// API key encrypted with APP_KEY; the environment variables that lock
// fields; the pannier mailer, which reads the settings on each send; and
// the test email.
//
// The settings are not a collection: a collection would put the secret
// in the REST API's reach, in generated types and in every version's
// snapshot, and its values could not be locked by the environment.
package mailsettings

import (
	"net/url"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/internal/mailer"
)

// The connection kinds Pannier can send through from its settings (ADR
// 0035, sections 1 and 7): SMTP, Resend, Amazon SES, Postmark, Mailgun, and
// an application's own mailer that Config.Mail.Offer lists.
const (
	KindSMTP     = "smtp"
	KindResend   = "resend"
	KindSES      = "ses"
	KindPostmark = "postmark"
	KindMailgun  = "mailgun"
	KindApp      = "app"
)

// Kinds lists the connection kinds Pannier ships, without KindApp, which
// the admin offers only when the application lists mailers.
var Kinds = []string{KindSMTP, KindResend, KindSES, KindPostmark, KindMailgun}

// The mailers that decide who sets mail up.
const (
	// Mailer is the pannier mailer: the admin decides, with fields locked
	// by the environment.
	Mailer = "pannier"
	// SMTPMailer is Pannier's smtp mailer, set up by the environment only.
	SMTPMailer = "smtp"
)

// The fields of the settings, by the names the admin, the locks and the
// versions use.
const (
	FieldKind        = "kind"
	FieldHost        = "host"
	FieldPort        = "port"
	FieldEncryption  = "encryption"
	FieldAuth        = "auth"
	FieldUsername    = "username"
	FieldPassword    = "smtp_password"
	FieldHELO        = "helo"
	FieldResendKey   = "resend_key"
	FieldFromAddress = "from_address"
	FieldFromName    = "from_name"
	FieldForceFrom   = "force_from"
	FieldReplyTo     = "reply_to"
	// Amazon SES: the region, the access key's ID and secret, and an
	// optional configuration set.
	FieldRegion           = "region"
	FieldKeyID            = "access_key_id"
	FieldSESSecret        = "ses_secret"
	FieldConfigurationSet = "configuration_set"
	// Postmark: the server token and an optional message stream.
	FieldPostmarkToken = "postmark_token"
	FieldStream        = "message_stream"
	// Mailgun: the API key, the sending domain and the region (us or eu).
	FieldMailgunKey = "mailgun_key"
	FieldDomain     = "domain"
	// An application's mailer, by name (Config.Mail.Offer).
	FieldAppMailer = "mailer"
)

// Variables names the environment variable that locks each field.
var Variables = map[string]string{
	FieldKind:        "PANNIER_MAIL_CONNECTION",
	FieldHost:        "MAIL_HOST",
	FieldPort:        "MAIL_PORT",
	FieldEncryption:  "MAIL_ENCRYPTION",
	FieldUsername:    "MAIL_USERNAME",
	FieldPassword:    "MAIL_PASSWORD",
	FieldHELO:        "MAIL_EHLO_DOMAIN",
	FieldResendKey:   "RESEND_API_KEY",
	FieldFromAddress: "MAIL_FROM_ADDRESS",
	FieldFromName:    "MAIL_FROM_NAME",
	FieldForceFrom:   "PANNIER_MAIL_FORCE_FROM",
}

// Env is what the environment says about mail, read once at start. A field
// is locked only when its variable is set (env.Lookup), so Laravel Go's
// default sender, hello@example.com, does not lock the From field.
type Env struct {
	// Mailer is the default mailer (MAIL_MAILER).
	Mailer string
	// Local is APP_ENV=local, where the pannier mailer with no connection
	// writes emails to the log.
	Local bool
	// Production is APP_ENV=production.
	Production bool
	// DefaultFrom is Laravel Go's configured sender, which the pannier
	// mailer replaces when the settings name another.
	DefaultFrom mail.Address
	// HELO is the host of APP_URL, the name given in EHLO by default.
	HELO string
	// CAFile is MAIL_CA_FILE, a private certificate authority.
	CAFile string
	// PrivateHosts is PANNIER_MAIL_PRIVATE_HOSTS=allow.
	PrivateHosts bool
	// QueueConnection is the default queue connection.
	QueueConnection string
	// SES is Laravel Go's SES configuration (AWS_DEFAULT_REGION and the AWS
	// keys), used for a field the admin leaves empty.
	SES config.SES
	// Offer lists the application's mailers the admin may choose as a
	// connection (Config.Mail.Offer).
	Offer []string

	vars map[string]string
}

// ReadEnv reads the mail variables.
func ReadEnv(env *config.Env, cfg *config.Config) *Env {
	e := &Env{
		Mailer:          cfg.Mail.Mailer,
		Local:           cfg.App.Env == config.Local,
		Production:      cfg.App.Env == config.Production,
		DefaultFrom:     mail.Address{Name: cfg.Mail.FromName, Email: cfg.Mail.FromAddress},
		HELO:            hostOf(cfg.App.URL),
		QueueConnection: cfg.Queue.Default,
		SES:             cfg.Mail.SES,
		vars:            map[string]string{},
	}
	for _, name := range Variables {
		if v, ok := env.Lookup(name); ok {
			e.vars[name] = strings.TrimSpace(v)
		}
	}
	if _, ok := e.vars["MAIL_ENCRYPTION"]; !ok {
		// MAIL_SCHEME from Laravel configurations: smtp is STARTTLS,
		// smtps TLS from the first byte.
		if scheme, ok := env.Lookup("MAIL_SCHEME"); ok {
			switch strings.ToLower(strings.TrimSpace(scheme)) {
			case "smtps":
				e.vars["MAIL_ENCRYPTION"] = string(mailer.TLS)
			case "smtp":
				e.vars["MAIL_ENCRYPTION"] = string(mailer.StartTLS)
			}
		}
	}
	e.CAFile, _ = env.Lookup("MAIL_CA_FILE")
	if v, ok := env.Lookup("PANNIER_MAIL_PRIVATE_HOSTS"); ok {
		e.PrivateHosts = strings.EqualFold(strings.TrimSpace(v), "allow")
	}
	return e
}

// TestEnv returns an Env with the given variables, for tests.
func TestEnv(mailerName string, vars map[string]string) *Env {
	e := &Env{Mailer: mailerName, vars: map[string]string{}}
	for k, v := range vars {
		e.vars[k] = v
	}
	return e
}

// Lookup returns a field's variable and value when the environment sets
// it.
func (e *Env) Lookup(field string) (variable, value string, ok bool) {
	variable = Variables[field]
	if e == nil || variable == "" {
		return "", "", false
	}
	value, ok = e.vars[variable]
	return variable, value, ok
}

// Locked returns the fields the environment sets, with their variables.
func (e *Env) Locked() map[string]string {
	out := map[string]string{}
	for field, variable := range Variables {
		if _, ok := e.vars[variable]; ok {
			out[field] = variable
		}
	}
	return out
}

// Managed reports whether the admin decides mail: the default mailer is
// pannier. With any other mailer the Mail tool is read-only.
func (e *Env) Managed() bool { return e.Mailer == Mailer }

// AllowsPrivateHosts reports whether the SMTP host may be a private or
// local address: when MAIL_HOST is set in the environment, or
// PANNIER_MAIL_PRIVATE_HOSTS=allow.
func (e *Env) AllowsPrivateHosts() bool {
	_, _, fromEnv := e.Lookup(FieldHost)
	return fromEnv || e.PrivateHosts
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return u.Hostname()
}

// ForBackup returns the environment as the backup connection sees it: no
// variable sets any of its fields, and its host may be private only with
// PANNIER_MAIL_PRIVATE_HOSTS=allow (MAIL_HOST is the primary's).
func (e *Env) ForBackup() *Env {
	if e == nil {
		return &Env{vars: map[string]string{}}
	}
	b := *e
	b.vars = map[string]string{}
	return &b
}
