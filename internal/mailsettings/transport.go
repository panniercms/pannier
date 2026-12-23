package mailsettings

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/mail"
	"go.laravel.com/mail/resend"
	"go.laravel.com/mail/ses"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/maillog"
)

// NotSetUpError is the pannier mailer's answer when it has no connection,
// or cannot read the saved secret. It is permanent: sending again cannot
// help until someone sets mail up, and Pannier's jobs record it as not
// sent.
type NotSetUpError struct {
	// Unreadable is a saved secret that no key can decrypt.
	Unreadable bool
}

func (e *NotSetUpError) Error() string {
	if e.Unreadable {
		return "mail is not set up: " + ErrSecretUnreadable.Error()
	}
	return "mail is not set up: choose a connection in the admin's Mail tool, or set PANNIER_MAIL_CONNECTION"
}

// Permanent is true: the queue fails the job at once.
func (e *NotSetUpError) Permanent() bool { return true }

// NotSetUp is true: the email log records the email as not sent.
func (e *NotSetUpError) NotSetUp() bool { return true }

// Transport is the pannier mailer. It reads the settings on each send (one
// small read; every server sees a change at once), forces the sender, and
// passes the email to the connection's transport.
type Transport struct {
	Env    *Env
	Logger *slog.Logger
	// Alerts is told when the backup connection sent an email the primary
	// could not (ADR 0035, section 6); nil tells nobody.
	Alerts *Alerts

	caOnce sync.Once
	ca     *x509.CertPool
	caErr  error
}

// Send delivers email through the connection in the settings, and through
// the backup connection when the primary fails (ADR 0035, section 4): on
// any error unless the context is done, with a warning in the log naming
// the connection, returning both errors when both fail. With no connection
// it writes the email to the log in a local environment, and anywhere else
// sends nothing and returns a NotSetUpError.
//
// Every email it handles goes into the email log (ADR 0035, section 5),
// and over Config.Mail.MaxPerHour it sends nothing and the job waits.
func (t *Transport) Send(ctx context.Context, email *mail.Email) error {
	s, err := Load(ctx, t.Env)
	if err != nil {
		return err
	}
	primaryOK, backupOK := s.SetUp(ctx), s.BackupSetUp(ctx)
	if !primaryOK && !backupOK {
		if t.Env.Local && s.Connection == nil {
			return maillog.Send(ctx, maillog.LogConnection, email, func(ctx context.Context) error {
				return mail.LogTransport{Logger: t.Logger}.Send(ctx, email)
			})
		}
		notSetUp := &NotSetUpError{Unreadable: s.Connection != nil && s.Connection.SecretState(ctx) == SecretUnreadable}
		return maillog.Send(ctx, "none", email, func(context.Context) error { return notSetUp })
	}
	sender := s.Sender(email, t.Env.DefaultFrom)
	return maillog.Send(ctx, Primary+":"+s.Connection.Kind, sender, func(ctx context.Context) error {
		var primaryErr error
		if primaryOK {
			primaryErr = t.through(ctx, s.Connection, Primary, sender)
			if primaryErr == nil || !backupOK || ctx.Err() != nil {
				return primaryErr
			}
		} else {
			primaryErr = &NotSetUpError{Unreadable: s.Connection.SecretState(ctx) == SecretUnreadable}
		}
		t.logger().WarnContext(ctx, "pannier: the primary mail connection failed; trying the backup connection",
			"primary", s.Connection.Kind, "backup", s.Backup.Kind, "reason", FailureReason(primaryErr))
		maillog.Route(ctx, Backup+":"+s.Backup.Kind)
		if err := t.through(ctx, s.Backup, Backup, sender); err != nil {
			return &FailoverError{Primary: primaryErr, Backup: err}
		}
		if t.Alerts != nil {
			t.Alerts.FailedOver(ctx, primaryErr)
		}
		return nil
	})
}

// through sends email through one connection.
func (t *Transport) through(ctx context.Context, c *Connection, role string, email *mail.Email) error {
	transport, err := t.connect(ctx, c, role, false, 0)
	if err != nil {
		return err
	}
	return transport.Send(ctx, email)
}

func (t *Transport) logger() *slog.Logger {
	if t.Logger != nil {
		return t.Logger
	}
	return slog.Default()
}

// FailoverError is the pannier mailer's error when the primary and the
// backup connection both failed. Like Laravel Go's failover mailer, it is
// permanent only when both errors are, so the queue tries again unless
// both refused for good.
type FailoverError struct {
	Primary, Backup error
}

func (e *FailoverError) Error() string {
	return "the primary connection failed: " + e.Primary.Error() + "; the backup connection failed: " + e.Backup.Error()
}

// Unwrap returns both errors.
func (e *FailoverError) Unwrap() []error { return []error{e.Primary, e.Backup} }

// Permanent is true when both errors are permanent.
func (e *FailoverError) Permanent() bool { return permanent(e.Primary) && permanent(e.Backup) }

// NotSetUp is true when neither connection could be used at all.
func (e *FailoverError) NotSetUp() bool { return IsNotSetUp(e.Primary) && IsNotSetUp(e.Backup) }

func permanent(err error) bool {
	var p interface{ Permanent() bool }
	return errors.As(err, &p) && p.Permanent()
}

// connect builds the transport for a connection. Hosts the admin typed may
// not be private addresses unless the environment allows it.
func (t *Transport) connect(ctx context.Context, c *Connection, role string, test bool, timeout time.Duration) (mail.Transport, error) {
	secret, err := c.reveal(ctx)
	if err != nil {
		return nil, &NotSetUpError{Unreadable: true}
	}
	switch c.Kind {
	case KindResend:
		return &resend.Transport{Key: secret.Reveal()}, nil
	case KindSES:
		cfg := t.Env.SES
		if c.Region != "" {
			cfg.Region = c.Region
		}
		if c.Username != "" {
			cfg.Credentials = config.AWSCredentials{AccessKeyID: c.Username, SecretAccessKey: secret.Reveal()}
		}
		if c.Host != "" {
			cfg.ConfigurationSet = c.Host
		}
		return ses.New(cfg), nil
	case KindPostmark:
		return &mailer.Postmark{Token: secret, MessageStream: c.Host}, nil
	case KindMailgun:
		return &mailer.Mailgun{Key: secret, Domain: c.Host, Region: c.Region}, nil
	case KindApp:
		if !slices.Contains(t.Env.Offer, c.Host) {
			return nil, &NotSetUpError{}
		}
		return appMailer(c.Host), nil
	case KindSMTP:
		pool, err := t.rootCAs()
		if err != nil {
			return nil, err
		}
		helo := c.HELO
		if helo == "" {
			helo = t.Env.HELO
		}
		s := &mailer.SMTP{
			Host: c.Host, Port: c.Port, Encryption: c.Encryption, Auth: c.Auth,
			Username: c.Username, Password: secret, HELO: helo, RootCAs: pool,
			PublicOnly: !t.Env.AllowsPrivateHosts(),
		}
		if role == Backup {
			s.PublicOnly = !t.Env.PrivateHosts
		}
		if test {
			s.Timeout = timeout
		}
		return s, nil
	}
	return nil, &NotSetUpError{}
}

// appMailer sends through an application's own mailer that
// Config.Mail.Offer lists (ADR 0035, section 7).
type appMailer string

func (a appMailer) Send(ctx context.Context, email *mail.Email) error {
	return mail.Use(string(a)).SendEmail(ctx, email)
}

// rootCAs reads MAIL_CA_FILE once.
func (t *Transport) rootCAs() (*x509.CertPool, error) {
	if t.Env.CAFile == "" {
		return nil, nil
	}
	t.caOnce.Do(func() { t.ca, t.caErr = mailer.LoadCAFile(t.Env.CAFile) })
	return t.ca, t.caErr
}

// Sender returns email with the sender the settings ask for. With
// ForceFrom, every email is sent from the settings' address and name,
// because a mailbox provider that sees a From domain the server may not
// send for fails SPF and DMARC. Without it, only an email from Laravel
// Go's configured default is changed. The email's own Reply-To is kept;
// the settings' Reply-To fills in one that is missing.
func (s Settings) Sender(email *mail.Email, laravelDefault mail.Address) *mail.Email {
	out := *email
	if s.FromAddress != "" && (s.ForceFrom || strings.EqualFold(email.From.Email, laravelDefault.Email)) {
		out.From = mail.Address{Name: s.FromName, Email: s.FromAddress}
	}
	if len(out.ReplyTo) == 0 && s.ReplyTo != "" {
		out.ReplyTo = []mail.Address{{Email: s.ReplyTo}}
	}
	return &out
}

// SMTPFromEnv is Pannier's smtp mailer: SMTP set up by the environment
// only, for MAIL_MAILER=smtp. The host may be private, since an operator
// typed it.
func SMTPFromEnv(env *Env) (*mailer.SMTP, error) {
	s := &mailer.SMTP{}
	_, s.Host, _ = env.Lookup(FieldHost)
	_, s.Username, _ = env.Lookup(FieldUsername)
	_, helo, _ := env.Lookup(FieldHELO)
	s.HELO = helo
	if s.HELO == "" {
		s.HELO = env.HELO
	}
	if _, v, ok := env.Lookup(FieldPassword); ok {
		s.Password = mailer.NewSecret(v)
	}
	if _, v, ok := env.Lookup(FieldEncryption); ok {
		s.Encryption = mailer.Encryption(strings.ToLower(v))
		if !s.Encryption.Valid() {
			return nil, fmt.Errorf("pannier: MAIL_ENCRYPTION is %q; use starttls, tls or none", v)
		}
	}
	if _, v, ok := env.Lookup(FieldPort); ok {
		if _, err := fmt.Sscanf(v, "%d", &s.Port); err != nil || s.Port < 1 || s.Port > 65535 {
			return nil, fmt.Errorf("pannier: MAIL_PORT is %q; use a port between 1 and 65535", v)
		}
	}
	if env.CAFile != "" {
		pool, err := mailer.LoadCAFile(env.CAFile)
		if err != nil {
			return nil, err
		}
		s.RootCAs = pool
	}
	return s, nil
}

// IsNotSetUp reports whether err is the pannier mailer's NotSetUpError.
func IsNotSetUp(err error) bool {
	var e *NotSetUpError
	return errors.As(err, &e)
}

// JobOptions are the options of Pannier's own mail jobs (ADR 0035, section
// 4): five tries, 1 minute, 5 minutes, 30 minutes and 2 hours apart (about
// 2.5 hours in all), because a mail server down for maintenance is usually
// down for minutes. Laravel Go's own laravel.mail.deliver job, which
// mail.Queue uses, keeps its three tries over about 70 seconds; its
// options are not configurable.
var JobOptions = queue.Options{
	Tries:   5,
	Backoff: []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour},
}

// Settle ends a Pannier mail job's attempt: an error whose Permanent method
// reports true (a 5xx reply, a bad certificate, mail not set up) fails the
// job at once, and any other error is tried again. Pannier's mail jobs
// return Settle(mail.Send(…)).
func Settle(err error) error {
	var permanent interface{ Permanent() bool }
	if errors.As(err, &permanent) && permanent.Permanent() {
		return queue.Fail(err)
	}
	return err
}

// The reasons an email failed, as notifications name them (ADR 0042,
// section 5): codes, never the server's reply, which may contain an
// address.
const (
	FailedNotSetUp      = "not_set_up"
	FailedSignInRefused = "sign_in_refused"
	FailedRefused       = "refused"
	FailedUnreachable   = "unreachable"
	FailedCertificate   = "certificate"
	FailedRejected      = "rejected"
	FailedOther         = "other"
)

// FailureReasons lists the codes FailureReason returns.
var FailureReasons = []string{
	FailedNotSetUp, FailedSignInRefused, FailedRefused, FailedUnreachable, FailedCertificate, FailedRejected, FailedOther,
}

// FailureReason classifies why an email could not be sent, from the pannier
// mailer's NotSetUpError, the SMTP transport's SMTPError and an HTTP
// provider's mail.RejectedError, as the Mail tool's advice does.
func FailureReason(err error) string {
	var failover *FailoverError
	if errors.As(err, &failover) {
		// Both failed: the backup's is the latest reason.
		return FailureReason(failover.Backup)
	}
	if IsNotSetUp(err) {
		return FailedNotSetUp
	}
	var rejected *mail.RejectedError
	if errors.As(err, &rejected) {
		return FailedRejected
	}
	var e *mailer.SMTPError
	if !errors.As(err, &e) {
		return FailedOther
	}
	switch e.Kind {
	case mailer.KindUnreachable, mailer.KindUnknownHost, mailer.KindAddress, mailer.KindNotSMTP:
		return FailedUnreachable
	case mailer.KindTimeout:
		if e.Stage == mailer.StageConnect {
			return FailedUnreachable
		}
		return FailedOther
	case mailer.KindCertificate, mailer.KindHandshake, mailer.KindNoStartTLS:
		return FailedCertificate
	case mailer.KindPlainText, mailer.KindNoMechanism:
		return FailedSignInRefused
	case mailer.KindRecipients, mailer.KindTooLarge:
		return FailedRefused
	case mailer.KindReply:
		switch {
		case e.Stage == mailer.StageAuth:
			return FailedSignInRefused
		case e.Stage == mailer.StageFrom && (e.Code == 530 || e.Enhanced == "5.7.0"):
			return FailedSignInRefused
		case e.Stage == mailer.StageFrom, e.Stage == mailer.StageRcpt, e.Stage == mailer.StageData:
			return FailedRefused
		}
	}
	return FailedOther
}

// DeliveredOnSync reports whether mail.To(…).Queue(…) runs its
// laravel.mail.deliver job at once, in this process, on the sync
// connection: the mail's queue connection, or the default one, and in
// tests always the default, as Laravel Go routes them. There the job has
// one attempt, its error comes back from the dispatch, and Laravel Go
// dispatches no queue.JobFailed.
func DeliveredOnSync(ctx context.Context) (onSync bool) {
	defer func() {
		if recover() != nil {
			onSync = false
		}
	}()
	cfg := config.From(ctx)
	name := cmp.Or(cfg.Mail.QueueConnection, cfg.Queue.Default)
	if cfg.App.Env == config.Testing {
		name = cfg.Queue.Default
	}
	return cfg.Queue.Connections[name].Driver == "sync"
}
