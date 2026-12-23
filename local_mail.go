package pannier

import (
	"context"
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/mailsvc"
	"github.com/panniercms/pannier/internal/store"
)

// The mail part of the local API (ADR 0035, section 7), for an
// application's own dashboard: how mail is sent, a test email, and the
// email log with a query builder. Every call checks @mail as the admin
// does. There is no REST endpoint for mail settings: they are operator
// settings.

// MailService reads how the site sends email, as one principal.
type MailService struct {
	g *Pannier
	// p is who asks, or nil for the user signed in to the admin in the
	// context.
	p *access.Principal
}

// Mail returns the mail service as the user signed in to the admin in
// each call's context (pass the request), as the Mail tool does:
//
//	st, err := pannier.From(r).Mail().Status(r)
func (g *Pannier) Mail() *MailService { return &MailService{g: g} }

// Mail returns the mail service as the content's principal, such as
// g.System("Dashboard").Mail() in a job.
func (c *Content) Mail() *MailService {
	p := c.p
	return &MailService{g: c.g, p: &p}
}

func (m *MailService) principal(ctx context.Context) (access.Principal, error) {
	if m.p != nil {
		return *m.p, nil
	}
	return viewer(ctx)
}

func (m *MailService) allow(ctx context.Context, action access.Action) (access.Principal, error) {
	p, err := m.principal(ctx)
	if err != nil {
		return p, err
	}
	if d := m.g.store.Can(ctx, p, action, access.Mail); !d.Allowed {
		return p, &store.DeniedError{Decision: d}
	}
	return p, nil
}

// MailStatus says how the site sends email.
type MailStatus struct {
	// Mailer is the default mailer (MAIL_MAILER); Managed says it is
	// pannier, set up in the admin.
	Mailer  string `json:"mailer"`
	Managed bool   `json:"managed"`
	// SetUp says the pannier mailer has a connection it can send through.
	SetUp bool `json:"set_up"`
	// Connection is its kind (smtp, resend, ses, postmark, mailgun, app)
	// and Host the SMTP host, when there is one.
	Connection string `json:"connection,omitempty"`
	Host       string `json:"host,omitempty"`
	// Locked are the fields the environment sets, by variable.
	Locked map[string]string `json:"locked"`
	// LastSent is when the newest email was sent, or nil.
	LastSent *time.Time `json:"last_sent"`
	// RecentFailures counts the emails that failed or were not sent in
	// the last 24 hours.
	RecentFailures int `json:"recent_failures"`
}

// Status says which mailer and connection send the site's email, which
// fields the environment locks, when the last email went and how many
// failed lately. It needs @mail read.
func (m *MailService) Status(ctx context.Context) (MailStatus, error) {
	if _, err := m.allow(ctx, access.Read); err != nil {
		return MailStatus{}, err
	}
	st, err := mailsvc.ReadStatus(ctx, m.g.mail)
	if err != nil {
		return MailStatus{}, err
	}
	out := MailStatus{Mailer: st.Mailer, Managed: st.Managed, SetUp: st.SetUp, Locked: st.Settings.Locked}
	if c := st.Settings.Connection; c != nil {
		out.Connection = c.Kind
		if c.Kind == mailsettings.KindSMTP {
			out.Host = c.Host
		}
	}
	if maillog.Ready(ctx) {
		if t, err := maillog.LastSent(ctx); err == nil && !t.IsZero() {
			out.LastSent = &t
		}
		out.RecentFailures, _ = maillog.Failures(ctx, clock.Now(ctx).Add(-24*time.Hour))
	}
	return out, nil
}

// MailTestResult is a test email's steps, as the Mail tool shows them.
type MailTestResult = mailsettings.TestResult

// MailTestStep is a step of a test email, such as connecting or signing in.
type MailTestStep = mailsettings.TestStep

// MailTestLine is a line of a test's conversation with the mail server.
type MailTestLine = mailsettings.TestLine

// Test sends a test email to to through the saved settings and returns the
// same steps the admin shows. It needs @mail update and is recorded as
// mail.test_sent, without the address.
func (m *MailService) Test(ctx context.Context, to string) (MailTestResult, error) {
	p, err := m.allow(ctx, access.Update)
	if err != nil {
		return MailTestResult{}, err
	}
	res, err := m.g.mailTester.Test(ctx, nil, to)
	if err != nil {
		return res, err
	}
	mailsettings.RecordTest(ctx, p, res)
	return res, nil
}

// MailLogEntry is a row of the email log.
type MailLogEntry = maillog.Entry

// MailRecipient is a recipient of a row of the email log.
type MailRecipient = maillog.Recipient

// MailLogPage is a page of the email log and how many rows the query
// selects.
type MailLogPage = maillog.Page

// The statuses of the email log's rows.
const (
	MailLogSent     = maillog.Sent
	MailLogRetrying = maillog.Retrying
	MailLogFailed   = maillog.Failed
	MailLogNotSent  = maillog.NotSent
	// MailLogLogged is an email written to the server's log, not sent:
	// through the log mailer, or with no connection in a local
	// environment.
	MailLogLogged = maillog.Logged
)

// MailLogQuery reads the email log. Build it with Log, narrow it, and call
// Get.
type MailLogQuery struct {
	m *MailService
	q maillog.Query
}

// Log starts a query of the email log, newest first, 50 rows a page.
func (m *MailService) Log() *MailLogQuery {
	return &MailLogQuery{m: m, q: maillog.Query{Limit: 50}}
}

// Status selects these statuses.
func (q *MailLogQuery) Status(statuses ...string) *MailLogQuery {
	c := *q
	c.q.Status = statuses
	return &c
}

// Between selects emails made from since until until; a zero time leaves
// that end open.
func (q *MailLogQuery) Between(since, until time.Time) *MailLogQuery {
	c := *q
	c.q.Since, c.q.Until = since, until
	return &c
}

// Recipient selects emails to this address, case apart.
func (q *MailLogQuery) Recipient(email string) *MailLogQuery {
	c := *q
	c.q.Recipient = email
	return &c
}

// Mailable selects emails of this type, such as
// pannier.SubmissionNotification.
func (q *MailLogQuery) Mailable(name string) *MailLogQuery {
	c := *q
	c.q.Mailable = name
	return &c
}

// Limit and Offset page the rows; Limit is at most 500.
func (q *MailLogQuery) Limit(n int) *MailLogQuery {
	c := *q
	c.q.Limit = max(1, min(n, 500))
	return &c
}

// Offset skips n rows.
func (q *MailLogQuery) Offset(n int) *MailLogQuery {
	c := *q
	c.q.Offset = max(0, n)
	return &c
}

// Get reads the page. It needs @mail read.
func (q *MailLogQuery) Get(ctx context.Context) (MailLogPage, error) {
	if _, err := q.m.allow(ctx, access.Read); err != nil {
		return MailLogPage{}, err
	}
	if !maillog.Ready(ctx) {
		return MailLogPage{Items: []MailLogEntry{}}, nil
	}
	return maillog.List(ctx, q.q)
}
