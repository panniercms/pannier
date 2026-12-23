// Package maillog keeps the email log (ADR 0035, section 5): one row per
// email the pannier mailer, or a transport wrapped with mailer.Logged,
// handles, updated on each attempt, with its recipients in a side table
// for Find a person. It stores no body: form notifications carry answers
// that ADR 0034 keeps only in the submissions, under retention and
// erasure. Rows go after Config.Retention (30 days by default).
//
// Transports wrapped with mailer.Logged reach it through mailer.Logger,
// which the pannier package registers as a service.
package maillog

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/mailer"
)

// The tables.
var (
	Table           = brand.Table("mail_log")
	RecipientsTable = brand.Table("mail_log_recipients")
)

// Migration creates the email log and its recipients.
var Migration = db.Migration{
	Name: "2026_12_10_000100_create_pannier_mail_log_tables",
	Run: func(ctx context.Context) error {
		if err := lschema.Create(ctx, Table, func(t *lschema.Blueprint) {
			t.String("id").Length(64).Primary()
			t.String("mailable").Length(200).Default("")
			t.String("source").Length(200).Nullable().Index()
			t.String("connection").Length(80).Default("")
			t.String("from_address").Length(254).Default("")
			t.JSON("recipients")
			t.String("subject").Length(200).Default("")
			t.String("status").Length(10)
			t.Integer("attempts").Default(0)
			t.String("error").Length(1000).Nullable()
			t.String("provider_id").Length(255).Nullable()
			t.String("job_id").Length(100).Nullable().Index()
			t.Timestamp("created_at").Index()
			t.Timestamp("sent_at").Nullable()
			t.Timestamp("updated_at")
			t.Timestamp("delete_after").Nullable().Index()
			t.Index("status", "created_at")
		}); err != nil {
			return err
		}
		return lschema.Create(ctx, RecipientsTable, func(t *lschema.Blueprint) {
			t.String("log_id").Length(64)
			t.Foreign("log_id").References(Table, "id").CascadeOnDelete()
			t.String("email").Length(254).Index()
			t.Primary("log_id", "email")
		})
	},
}

// The statuses of a row.
const (
	Sent     = "sent"
	Retrying = "retrying"
	Failed   = "failed"
	NotSent  = "not_sent"
	// Logged is an email written to the server's log rather than sent:
	// through the log mailer, or the pannier mailer with no connection in
	// a local environment. Nobody received it.
	Logged = "logged"
)

// Statuses lists them in the order the Log tab offers them.
var Statuses = []string{Sent, Logged, Retrying, Failed, NotSent}

// LogConnection is the connection of an email written to the server's log
// instead of being sent.
const LogConnection = "log"

// The audit events of the log (ADR 0035, section 5), named in the audit
// package: a prune, rows deleted by hand.
const (
	AuditPruned  = audit.MailLogPruned
	AuditDeleted = audit.MailLogDeleted
)

// Defaults of Config.
const (
	DefaultRetention  = 30 * 24 * time.Hour
	DefaultMaxPerHour = 500
)

// Config sets the log and the sending cap.
type Config struct {
	// Retention is how long rows stay.
	Retention time.Duration
	// MaxPerHour caps the site's emails an hour, counted in the rate-limit
	// store; 0 turns the cap off.
	MaxPerHour int
	// Sent and Failed are told about each email after its row is written,
	// to dispatch pannier.MailSent and pannier.MailFailed. Final says no try
	// is left.
	Sent   func(ctx context.Context, e Entry)
	Failed func(ctx context.Context, e Entry, reason string, final bool)
	// Reason classifies an error as a code, never the server's reply.
	Reason func(err error) string
}

// Log is a site's email log.
type Log struct {
	cfg   Config
	ready sync.Map // database name -> bool, once the table exists
}

// New returns a log with cfg.
func New(cfg Config) *Log {
	if cfg.Retention <= 0 {
		cfg.Retention = DefaultRetention
	}
	if cfg.Reason == nil {
		cfg.Reason = func(error) string { return "other" }
	}
	return &Log{cfg: cfg}
}

// Config returns the log's settings.
func (l *Log) Config() Config { return l.cfg }

// Resolve finds the site's log from a context: the pannier package sets it
// to read its Pannier. A context without one logs nothing.
var Resolve = func(ctx context.Context) *Log { return nil }

// Recipient is one address of an email.
type Recipient struct {
	Type  string `json:"type"`
	Email string `json:"email"`
}

// Entry is a row of the log.
type Entry struct {
	ID          string      `json:"id" db:"id"`
	Mailable    string      `json:"mailable" db:"mailable"`
	Source      *string     `json:"source" db:"source"`
	Connection  string      `json:"connection" db:"connection"`
	FromAddress string      `json:"from_address" db:"from_address"`
	Recipients  []Recipient `json:"recipients" db:"-"`
	RawRecips   string      `json:"-" db:"recipients"`
	Subject     string      `json:"subject" db:"subject"`
	Status      string      `json:"status" db:"status"`
	Attempts    int         `json:"attempts" db:"attempts"`
	Error       *string     `json:"error" db:"error"`
	ProviderID  *string     `json:"provider_id" db:"provider_id"`
	JobID       *string     `json:"job_id" db:"job_id"`
	CreatedAt   time.Time   `json:"created_at" db:"created_at"`
	SentAt      *time.Time  `json:"sent_at" db:"sent_at"`
	UpdatedAt   time.Time   `json:"updated_at" db:"updated_at"`
	DeleteAfter *time.Time  `json:"delete_after" db:"delete_after"`
}

func (e *Entry) decode() {
	_ = json.Unmarshal([]byte(e.RawRecips), &e.Recipients)
	if e.Recipients == nil {
		e.Recipients = []Recipient{}
	}
	e.CreatedAt, e.UpdatedAt = e.CreatedAt.UTC(), e.UpdatedAt.UTC()
}

var columns = []string{"id", "mailable", "source", "connection", "from_address", "recipients", "subject", "status", "attempts",
	"error", "provider_id", "job_id", "created_at", "sent_at", "updated_at", "delete_after"}

// --- What the sender says -----------------------------------------------------

type sourceKey struct{}

// Origin is what a Pannier mail job tells the log about the email it sends:
// its mailable's name, and a source that can rebuild it for Send again,
// such as "submission_mail:0193…" or "test".
type Origin struct {
	Mailable string
	Source   string
}

// WithOrigin returns ctx for sending an email with o.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, sourceKey{}, o)
}

func originOf(ctx context.Context) Origin {
	o, _ := ctx.Value(sourceKey{}).(Origin)
	return o
}

// --- Sending ------------------------------------------------------------------

type routeKey struct{}

// route is the connection an email went through, which a transport that
// fails over changes while it sends.
type route struct{ connection string }

// Route records that the email being sent in ctx goes through connection
// now, such as "backup:smtp" after the primary failed (ADR 0035, section
// 4). Outside Send it does nothing.
func Route(ctx context.Context, connection string) {
	if r, ok := ctx.Value(routeKey{}).(*route); ok {
		r.connection = connection
	}
}

// notSetUp is the pannier mailer's error when mail is not set up.
type notSetUp interface{ NotSetUp() bool }

// Send runs send for email and logs it as the connection, such as
// "primary:smtp" or "mailer:postal": a new row, or the row of an earlier
// attempt at the same email (the same email ID, or the same source and
// recipients). Over the sending cap it sends nothing and returns Laravel
// Go's rate-limit error, which releases a queued job until the cap allows
// it.
func Send(ctx context.Context, connection string, email *mail.Email, send func(ctx context.Context) error) error {
	l := Resolve(ctx)
	if l == nil || !l.isReady(ctx) {
		return send(ctx)
	}
	return l.Send(ctx, connection, email, send)
}

// Send is the package's Send on this log.
func (l *Log) Send(ctx context.Context, connection string, email *mail.Email, send func(ctx context.Context) error) error {
	o := originOf(ctx)
	if o.Mailable == "" {
		o.Mailable = email.MailableName
	}
	row, err := l.begin(ctx, connection, o, email)
	if err != nil {
		// The log never stops an email.
		reportError(ctx, err)
		return send(ctx)
	}
	if l.cfg.MaxPerHour > 0 {
		if _, err := rate.Attempt(ctx, "pannier-mail:hour", rate.PerHour(l.cfg.MaxPerHour)); err != nil {
			var tooMany *rate.TooManyAttemptsError
			if errors.As(err, &tooMany) {
				l.finish(ctx, row, err, "cap")
				return err
			}
			return err
		}
	}
	rc := &mailer.Receipt{}
	via := &route{connection: connection}
	sendErr := send(context.WithValue(mailer.WithReceipt(ctx, rc), routeKey{}, via))
	if sendErr == nil && rc.ProviderID != "" {
		id := clip(rc.ProviderID, 255)
		row.ProviderID = &id
	}
	row.Connection = clip(via.connection, 80)
	l.finish(ctx, row, sendErr, "")
	return sendErr
}

func (l *Log) begin(ctx context.Context, connection string, o Origin, email *mail.Email) (*Entry, error) {
	now := date.Now(ctx).UTC().Truncate(time.Microsecond)
	recips := recipientsOf(email)
	raw, _ := json.Marshal(recips)
	var existing []Entry
	q := db.Table(Table).Select(columns...)
	if o.Source != "" {
		q = q.WhereEq("source", o.Source).WhereNe("status", Sent).OrderByDesc("created_at").Limit(20)
	} else {
		q = q.WhereEq("id", email.ID).Limit(1)
	}
	if err := q.GetInto(ctx, &existing); err != nil {
		return nil, err
	}
	for _, e := range existing {
		if o.Source == "" || e.RawRecips == string(raw) || sameRecipients(e.RawRecips, recips) {
			e.decode()
			e.Attempts++
			e.Connection, e.UpdatedAt = clip(connection, 80), now
			if job := jobID(ctx); job != "" {
				e.JobID = &job
			}
			if _, err := db.Table(Table).WhereEq("id", e.ID).Update(ctx, db.Values{
				"attempts": e.Attempts, "connection": e.Connection, "updated_at": now, "job_id": e.JobID,
			}); err != nil {
				return nil, err
			}
			return &e, nil
		}
	}
	e := Entry{
		ID: email.ID, Mailable: clip(o.Mailable, 200), Connection: clip(connection, 80), FromAddress: clip(strings.ToLower(email.From.Email), 254),
		Recipients: recips, RawRecips: string(raw), Subject: clipRunes(email.Subject, 200), Status: Retrying, Attempts: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	if e.ID == "" || o.Source != "" {
		// Each attempt of a Pannier job renders the email again with a new
		// ID; the source ties them to one row.
		e.ID = uuid.Must(uuid.NewV7()).String()
	}
	if o.Source != "" {
		s := clip(o.Source, 200)
		e.Source = &s
	}
	if job := jobID(ctx); job != "" {
		e.JobID = &job
	}
	del := now.Add(l.cfg.Retention)
	e.DeleteAfter = &del
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := db.Table(Table).Insert(ctx, db.Values{
			"id": e.ID, "mailable": e.Mailable, "source": e.Source, "connection": e.Connection, "from_address": e.FromAddress,
			"recipients": db.NewJSON(json.RawMessage(raw)), "subject": e.Subject, "status": e.Status, "attempts": e.Attempts,
			"job_id": e.JobID, "created_at": now, "updated_at": now, "delete_after": del,
		}); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, r := range recips {
			if seen[r.Email] {
				continue
			}
			seen[r.Email] = true
			if err := db.Table(RecipientsTable).Insert(ctx, db.Values{"log_id": e.ID, "email": r.Email}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// finish records how an attempt went, and tells Config.Sent or
// Config.Failed.
func (l *Log) finish(ctx context.Context, e *Entry, sendErr error, why string) {
	now := date.Now(ctx).UTC().Truncate(time.Microsecond)
	values := db.Values{"updated_at": now, "connection": e.Connection}
	final := false
	reason := ""
	switch {
	case sendErr == nil && e.Connection == LogConnection:
		// Written to the log: no one received it, so it is neither sent
		// nor a MailSent.
		e.Status, e.SentAt, e.Error = Logged, nil, nil
		values["sent_at"] = nil
	case sendErr == nil:
		e.Status, e.SentAt, e.Error = Sent, &now, nil
		values["sent_at"], values["provider_id"] = now, e.ProviderID
	case why == "cap":
		e.Status = Retrying
		if !InJob(ctx) {
			e.Status, final = Failed, true
		}
		msg := "The site's sending cap was reached; the email waits for the next hour."
		e.Error = &msg
		reason = "cap"
	case isNotSetUp(sendErr):
		e.Status, final = NotSent, true
		msg := clip(sendErr.Error(), 1000)
		e.Error = &msg
		reason = l.cfg.Reason(sendErr)
	default:
		final = !InJob(ctx) || permanent(sendErr) || onSync(ctx)
		e.Status = Retrying
		if final {
			e.Status = Failed
		}
		msg := clipRunes(sendErr.Error(), 1000)
		e.Error = &msg
		reason = l.cfg.Reason(sendErr)
	}
	values["status"], values["error"] = e.Status, e.Error
	e.UpdatedAt = now
	if _, err := db.Table(Table).WhereEq("id", e.ID).Update(ctx, values); err != nil {
		reportError(ctx, err)
		return
	}
	if sendErr == nil {
		if l.cfg.Sent != nil && e.Status == Sent {
			l.cfg.Sent(ctx, *e)
		}
		return
	}
	if l.cfg.Failed != nil {
		l.cfg.Failed(ctx, *e, reason, final)
	}
}

// FailJob turns the rows of the job id that were waiting for another try
// into failed: the queue.JobFailed listener calls it when a job fails for
// good on a worker.
func (l *Log) FailJob(ctx context.Context, id, reason string) error {
	return l.failWhere(ctx, db.Table(Table).WhereEq("job_id", id), reason)
}

// FailSource turns the rows of source that were waiting for another try
// into failed: a Pannier mail job's Failed method calls it, which runs on
// the sync connection too, where no queue.JobFailed is dispatched.
func (l *Log) FailSource(ctx context.Context, source, reason string) error {
	return l.failWhere(ctx, db.Table(Table).WhereEq("source", source), reason)
}

func (l *Log) failWhere(ctx context.Context, q *db.Query, reason string) error {
	if !l.isReady(ctx) {
		return nil
	}
	var rows []Entry
	if err := q.WhereEq("status", Retrying).Select(columns...).GetInto(ctx, &rows); err != nil {
		return err
	}
	now := date.Now(ctx).UTC()
	for _, e := range rows {
		e.decode()
		e.Status, e.UpdatedAt = Failed, now
		if _, err := db.Table(Table).WhereEq("id", e.ID).Update(ctx, db.Values{"status": Failed, "updated_at": now}); err != nil {
			return err
		}
		if l.cfg.Failed != nil {
			l.cfg.Failed(ctx, e, reason, true)
		}
	}
	return nil
}

// --- Reading ------------------------------------------------------------------

// Query selects rows of the log.
type Query struct {
	Status       []string
	Since, Until time.Time
	// Recipient selects rows with this address, case apart.
	Recipient string
	Mailable  string
	IDs       []string
	Limit     int
	Offset    int
}

func (q Query) build() *db.Query {
	t := db.Table(Table)
	if len(q.Status) > 0 {
		t = t.WhereIn("status", q.Status)
	}
	if !q.Since.IsZero() {
		t = t.WhereGe("created_at", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		t = t.WhereLt("created_at", q.Until.UTC())
	}
	if r := strings.ToLower(strings.TrimSpace(q.Recipient)); r != "" {
		t = t.WhereIn("id", db.Table(RecipientsTable).Select("log_id").WhereEq("email", r))
	}
	if q.Mailable != "" {
		t = t.WhereEq("mailable", q.Mailable)
	}
	if len(q.IDs) > 0 {
		t = t.WhereIn("id", q.IDs)
	}
	return t
}

// Page is a page of rows and how many the query selects.
type Page struct {
	Items []Entry `json:"data"`
	Total int     `json:"total"`
}

// List reads rows, newest first.
func List(ctx context.Context, q Query) (Page, error) {
	total, err := q.build().Count(ctx)
	if err != nil {
		return Page{}, err
	}
	t := q.build().Select(columns...).OrderByDesc("created_at").OrderByDesc("id")
	if q.Limit > 0 {
		t = t.Limit(q.Limit).Offset(q.Offset)
	}
	var rows []Entry
	if err := t.GetInto(ctx, &rows); err != nil {
		return Page{}, err
	}
	for i := range rows {
		rows[i].decode()
	}
	if rows == nil {
		rows = []Entry{}
	}
	return Page{Items: rows, Total: total}, nil
}

// Find returns one row, or db's not found error.
func Find(ctx context.Context, id string) (Entry, error) {
	page, err := List(ctx, Query{IDs: []string{id}, Limit: 1})
	if err != nil {
		return Entry{}, err
	}
	if len(page.Items) == 0 {
		return Entry{}, ErrNotFound
	}
	return page.Items[0], nil
}

// ErrNotFound is a row that does not exist.
var ErrNotFound = errors.New("maillog: no such row")

// Mailables lists the mailables the log holds, for the Log tab's filter.
func Mailables(ctx context.Context) ([]string, error) {
	var rows []struct {
		M string `db:"mailable"`
	}
	if err := db.Table(Table).Distinct().Select("mailable").OrderBy("mailable").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.M != "" {
			out = append(out, r.M)
		}
	}
	return out, nil
}

// Failures counts the rows that failed or were not sent since t.
func Failures(ctx context.Context, since time.Time) (int, error) {
	return db.Table(Table).WhereIn("status", []string{Failed, NotSent}).WhereGe("updated_at", since.UTC()).Count(ctx)
}

// LastSent is when the newest email was sent, or zero.
func LastSent(ctx context.Context) (time.Time, error) {
	var rows []struct {
		At *time.Time `db:"sent_at"`
	}
	if err := db.Table(Table).WhereNotNull("sent_at").Select("sent_at").OrderByDesc("sent_at").Limit(1).GetInto(ctx, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) == 0 || rows[0].At == nil {
		return time.Time{}, nil
	}
	return rows[0].At.UTC(), nil
}

// --- Deleting -----------------------------------------------------------------

// Delete deletes rows by ID and returns how many went.
func Delete(ctx context.Context, ids []string) (int, error) {
	n := 0
	for chunk := range slices.Chunk(ids, 500) {
		if _, err := db.Table(RecipientsTable).WhereIn("log_id", chunk).Delete(ctx); err != nil {
			return n, err
		}
		m, err := db.Table(Table).WhereIn("id", chunk).Delete(ctx)
		if err != nil {
			return n, err
		}
		n += int(m)
	}
	return n, nil
}

// Remove deletes the rows with these IDs for p, as Delete on the Log tab
// does, and records mail.log_deleted with how many went and their IDs,
// in one transaction. The caller checks that p may delete from the log.
func Remove(ctx context.Context, p access.Principal, ids []string) (int, error) {
	var n int
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var found []string
		for chunk := range slices.Chunk(ids, 500) {
			var rows []struct {
				ID string `db:"id"`
			}
			if err := db.Table(Table).WhereIn("id", chunk).Select("id").GetInto(ctx, &rows); err != nil {
				return err
			}
			for _, r := range rows {
				found = append(found, r.ID)
			}
		}
		if len(found) == 0 {
			return nil
		}
		var err error
		if n, err = Delete(ctx, found); err != nil {
			return err
		}
		slices.Sort(found)
		_, err = audit.Record(ctx, audit.Event{Event: AuditDeleted, Subject: access.Mail,
			Data: map[string]any{"count": n, "ids": found}}.Actor(p))
		return err
	})
	return n, err
}

// IDsFor lists the rows that name email, or come from the sources.
func IDsFor(ctx context.Context, email string, sources []string) ([]string, error) {
	var ids []string
	if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
		var rows []struct {
			ID string `db:"log_id"`
		}
		if err := db.Table(RecipientsTable).WhereEq("email", email).Distinct().Select("log_id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}
	for chunk := range slices.Chunk(sources, 500) {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(Table).WhereIn("source", chunk).Select("id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(ids))), nil
}

// Prune deletes the rows past their delete_after and records
// mail.log_pruned with the count.
func Prune(ctx context.Context, now time.Time, actor access.Principal) (int, error) {
	total := 0
	for {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(Table).WhereNotNull("delete_after").WhereLe("delete_after", now.UTC()).Select("id").Limit(500).GetInto(ctx, &rows); err != nil {
			return total, err
		}
		if len(rows) == 0 {
			break
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		n, err := Delete(ctx, ids)
		total += n
		if err != nil {
			return total, err
		}
		if len(rows) < 500 {
			break
		}
	}
	if total > 0 {
		if _, err := audit.Record(ctx, audit.Event{Event: AuditPruned, Subject: access.Mail, Data: map[string]any{"count": total}}.Actor(actor)); err != nil {
			return total, err
		}
	}
	return total, nil
}

// --- Helpers ------------------------------------------------------------------

// isReady reports whether the log's table exists, once per database.
func (l *Log) isReady(ctx context.Context) bool {
	key := ""
	func() {
		defer func() { _ = recover() }()
		key = config.From(ctx).Database.Default
	}()
	if v, ok := l.ready.Load(key); ok && v.(bool) {
		return true
	}
	ok := audit.Ready(ctx, Table)
	if ok {
		l.ready.Store(key, true)
	}
	return ok
}

// Ready reports whether the log's table exists.
func Ready(ctx context.Context) bool { return audit.Ready(ctx, Table) }

// InJob reports whether ctx is a queue job's attempt.
func InJob(ctx context.Context) (in bool) {
	defer func() {
		if recover() != nil {
			in = false
		}
	}()
	return queue.AttemptOf(ctx) != nil
}

func jobID(ctx context.Context) (id string) {
	defer func() {
		if recover() != nil {
			id = ""
		}
	}()
	if a := queue.AttemptOf(ctx); a != nil {
		return string(a.ID())
	}
	return ""
}

// onSync reports whether ctx's job runs on the sync connection, which
// tries once and dispatches no queue.JobFailed.
func onSync(ctx context.Context) (sync bool) {
	defer func() {
		if recover() != nil {
			sync = false
		}
	}()
	a := queue.AttemptOf(ctx)
	if a == nil {
		return false
	}
	cfg := config.From(ctx)
	return cfg.Queue.Connections[a.Connection()].Driver == "sync"
}

func permanent(err error) bool {
	var p interface{ Permanent() bool }
	return errors.As(err, &p) && p.Permanent()
}

func isNotSetUp(err error) bool {
	var n notSetUp
	return errors.As(err, &n) && n.NotSetUp()
}

func recipientsOf(email *mail.Email) []Recipient {
	var out []Recipient
	add := func(kind string, list []mail.Address) {
		for _, a := range list {
			out = append(out, Recipient{Type: kind, Email: strings.ToLower(strings.TrimSpace(a.Email))})
		}
	}
	add("to", email.To)
	add("cc", email.CC)
	add("bcc", email.BCC)
	if out == nil {
		out = []Recipient{}
	}
	return out
}

func sameRecipients(raw string, recips []Recipient) bool {
	var got []Recipient
	if json.Unmarshal([]byte(raw), &got) != nil || len(got) != len(recips) {
		return false
	}
	for i := range got {
		if got[i] != recips[i] {
			return false
		}
	}
	return true
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// reportError reports an error of the log's own: the log never stops an
// email, it only says why it could not write.
func reportError(ctx context.Context, err error) {
	defer func() { _ = recover() }()
	laravel.Report(ctx, err)
}
