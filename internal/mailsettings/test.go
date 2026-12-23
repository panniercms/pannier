package mailsettings

import (
	"context"
	"errors"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/store"
)

// TestTimeout is how long the admin's test may take in all.
const TestTimeout = 15 * time.Second

// TestEmail is the short email the Mail tool and pannier:mail test send.
type TestEmail struct {
	Site string
}

// Build returns the message, rendered with Laravel Go's mail layout.
func (m TestEmail) Build(ctx context.Context) mail.Message {
	return mail.Message{
		Subject: brand.Name + " test email from " + m.Site,
		View:    brand.Slug + "::mails.test",
		Data:    m,
	}
}

// TestResult is what a test email did, step by step, for the page and the
// command. It holds no secret.
type TestResult struct {
	OK bool `json:"ok"`
	// Mailer is the mailer the test went through; Kind and Host the
	// connection's, for the pannier mailer.
	Mailer string `json:"mailer"`
	Kind   string `json:"kind,omitempty"`
	Host   string `json:"host,omitempty"`
	Port   int    `json:"port,omitempty"`
	// Steps of an SMTP send, and the conversation.
	Steps        []TestStep `json:"steps"`
	Conversation []TestLine `json:"conversation"`
	// Status and Message of a provider's API answer.
	Status  int    `json:"status,omitempty"`
	Message string `json:"message,omitempty"`
	// Code is the SMTP reply code that ended it, if any.
	Code int `json:"code,omitempty"`
	// Advice names what the failure most likely means, for the page to
	// say in plain words: unreachable, timeout, certificate, handshake,
	// no_starttls, not_smtp, address, plain_text, no_mechanism, auth,
	// auth_required, sender_refused, relay_refused, too_large, api_key,
	// api_sender, not_set_up, unreadable or other.
	Advice string `json:"advice,omitempty"`
	// Error is the error's text, secrets removed.
	Error string `json:"error,omitempty"`
}

// TestStep is one step of a test.
type TestStep struct {
	Stage       string     `json:"stage"`
	OK          bool       `json:"ok"`
	Host        string     `json:"host,omitempty"`
	Address     string     `json:"address,omitempty"`
	TLSVersion  string     `json:"tlsVersion,omitempty"`
	CertExpires *time.Time `json:"certExpires,omitempty"`
	Mechanism   string     `json:"mechanism,omitempty"`
	Username    string     `json:"username,omitempty"`
	Accepted    []string   `json:"accepted,omitempty"`
	Refused     []string   `json:"refused,omitempty"`
	Size        int        `json:"size,omitempty"`
	Code        int        `json:"code,omitempty"`
	Enhanced    string     `json:"enhanced,omitempty"`
	Reply       string     `json:"reply,omitempty"`
	Kind        string     `json:"kind,omitempty"`
}

// TestLine is a line of the conversation.
type TestLine struct {
	Client bool   `json:"client"`
	Text   string `json:"text"`
}

// Tester sends test emails.
type Tester struct {
	Transport *Transport
	// Site names the site in the subject.
	Site string
	// Resolver reads DNS for the Domain check; nil is the server's.
	Resolver Resolver
}

// Test sends a test email to to. With the pannier mailer it uses in (the
// form's values, saved or not; an empty secret means the saved one), or
// the saved settings when in is nil, and records each step. With any other
// mailer it sends through that mailer.
func (t *Tester) Test(ctx context.Context, in *Input, to string) (TestResult, error) {
	return t.test(ctx, Primary, in, to)
}

// TestBackup sends a test email through the backup connection: in's
// connection fields, saved or not, or the saved backup when in is nil.
// The sender is the saved one.
func (t *Tester) TestBackup(ctx context.Context, in *Input, to string) (TestResult, error) {
	return t.test(ctx, Backup, in, to)
}

func (t *Tester) test(ctx context.Context, role string, in *Input, to string) (TestResult, error) {
	env := t.Transport.Env
	to = strings.TrimSpace(to)
	if !validAddress(to) {
		var errs i18n.Problems
		errs.Add("to", i18n.M("server.mail.testTo"))
		return TestResult{}, store.NewInvalidError(errs)
	}
	email := TestEmail{Site: t.Site}
	if !env.Managed() {
		res := TestResult{Mailer: env.Mailer, Steps: []TestStep{}, Conversation: []TestLine{}}
		if err := mail.To(mail.Addr(to)).Send(ctx, email); err != nil {
			res.Error, res.Advice = err.Error(), "other"
			return res, nil
		}
		res.OK = true
		return res, nil
	}

	saved, err := Load(ctx, env)
	if err != nil {
		return TestResult{}, err
	}
	s := saved
	if role == Backup {
		s.Connection = saved.Backup
	}
	if in != nil {
		var secret *string
		var errs i18n.Problems
		if role == Backup {
			s.Connection, secret, errs = applyConnection(saved.Backup, env.ForBackup(), *in)
		} else {
			s, secret, errs = apply(saved, env, *in)
		}
		if len(errs) > 0 {
			return TestResult{}, store.NewInvalidError(errs)
		}
		if s.Connection != nil && secret != nil && *secret != "" {
			s.Connection.envSecret, s.Connection.fromEnv = *secret, true
		}
	}
	res := TestResult{Mailer: Mailer, Steps: []TestStep{}, Conversation: []TestLine{}}
	if !ready(ctx, s.Connection) {
		res.Advice = "not_set_up"
		if s.Connection != nil && s.Connection.SecretState(ctx) == SecretUnreadable {
			res.Advice = "unreadable"
		}
		return res, nil
	}
	c := s.Connection
	res.Kind, res.Host, res.Port = c.Kind, c.Host, c.Port

	rendered, err := mail.To(mail.Addr(to)).Render(ctx, email)
	if err != nil {
		return TestResult{}, err
	}
	rendered = s.Sender(rendered, env.DefaultFrom)
	transport, err := t.Transport.connect(ctx, c, role, true, TestTimeout)
	if err != nil {
		res.Advice, res.Error = "unreadable", err.Error()
		if !IsNotSetUp(err) {
			res.Advice = "other"
		}
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, TestTimeout)
	defer cancel()
	// The email log keeps the test too (ADR 0035, section 5), so Send
	// again can repeat it.
	ctx = maillog.WithOrigin(ctx, maillog.Origin{Mailable: "pannier.TestEmail", Source: "test:" + rendered.ID})
	err = maillog.Send(ctx, role+":"+c.Kind, rendered, func(ctx context.Context) error {
		switch tr := transport.(type) {
		case *mailer.SMTP:
			trace := &mailer.Trace{}
			err := mailer.SendTrace(ctx, tr, rendered, trace)
			for _, step := range trace.Steps {
				res.Steps = append(res.Steps, testStep(step))
			}
			for _, l := range trace.Conversation {
				res.Conversation = append(res.Conversation, TestLine{Client: l.Client, Text: l.Text})
			}
			return err
		default:
			err := transport.Send(ctx, rendered)
			var rejected *mail.RejectedError
			if errors.As(err, &rejected) {
				res.Status = rejected.Status
				res.Message = providerMessage(rejected)
			}
			return err
		}
	})
	if err != nil {
		res.Error = err.Error()
		res.Advice = advice(err)
		var smtpErr *mailer.SMTPError
		if errors.As(err, &smtpErr) {
			res.Code = smtpErr.Code
		}
		return res, nil
	}
	res.OK = true
	return res, nil
}

func testStep(s mailer.Step) TestStep {
	out := TestStep{
		Stage: s.Stage, OK: s.OK, Host: s.Host, Address: s.Address, TLSVersion: s.TLSVersion,
		Mechanism: s.Mechanism, Username: s.Username, Accepted: s.Accepted, Refused: s.Refused, Size: s.Size,
	}
	if !s.CertExpires.IsZero() {
		at := s.CertExpires
		out.CertExpires = &at
	}
	if s.Err != nil {
		out.Code, out.Enhanced, out.Reply, out.Kind = s.Err.Code, s.Err.Enhanced, s.Err.Message, s.Err.Kind
		if len(s.Err.Refused) > 0 {
			out.Refused = s.Err.Refused
		}
	}
	return out
}

// providerMessage is the provider's own words from a refusal, without
// Laravel Go's prefix.
func providerMessage(e *mail.RejectedError) string {
	msg := e.Err.Error()
	if _, after, ok := strings.Cut(msg, ": "); ok {
		if _, rest, ok := strings.Cut(after, ": "); ok {
			return rest
		}
	}
	return msg
}

// advice names what a failed send most likely means (ADR 0035, section 3).
func advice(err error) string {
	var rejected *mail.RejectedError
	if errors.As(err, &rejected) {
		switch rejected.Status {
		case 401, 403:
			return "api_key"
		case 422:
			return "api_sender"
		}
		return "other"
	}
	var e *mailer.SMTPError
	if !errors.As(err, &e) {
		if IsNotSetUp(err) {
			return "not_set_up"
		}
		return "other"
	}
	switch e.Kind {
	case mailer.KindUnreachable:
		return "unreachable"
	case mailer.KindTimeout:
		if e.Stage == mailer.StageConnect {
			return "unreachable"
		}
		return "timeout"
	case mailer.KindUnknownHost,
		mailer.KindCertificate, mailer.KindHandshake, mailer.KindNoStartTLS, mailer.KindNotSMTP,
		mailer.KindAddress, mailer.KindPlainText, mailer.KindNoMechanism, mailer.KindTooLarge:
		return e.Kind
	case mailer.KindRecipients:
		return "relay_refused"
	}
	switch {
	case e.Stage == mailer.StageAuth && e.Code == 535:
		return "auth"
	case e.Stage == mailer.StageAuth:
		return "auth"
	case e.Stage == mailer.StageFrom && (e.Code == 530 || e.Enhanced == "5.7.0"):
		return "auth_required"
	case e.Stage == mailer.StageFrom && (e.Code == 550 || e.Code == 553):
		return "sender_refused"
	case e.Stage == mailer.StageRcpt && (e.Code == 554 || e.Code == 550 || e.Enhanced == "5.7.1"):
		return "relay_refused"
	}
	return "other"
}

// RecordTest records a test email in the audit log as mail.test_sent, with
// the outcome, the connection's kind and host and the reply code, never
// the recipient's address.
func RecordTest(ctx context.Context, actor access.Principal, res TestResult) {
	outcome := audit.OK
	if !res.OK {
		outcome = audit.Failed
	}
	data := map[string]any{"mailer": res.Mailer}
	for key, v := range map[string]any{"kind": res.Kind, "host": res.Host, "code": res.Code, "status": res.Status, "advice": res.Advice} {
		if v != "" && v != 0 {
			data[key] = v
		}
	}
	if _, err := audit.Record(ctx, audit.Event{Event: audit.MailTestSent, Outcome: outcome, Subject: access.Mail, Data: data}.Actor(actor)); err != nil {
		laravel.Report(ctx, err)
	}
}
