package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Submissions (ADR 0034): what visitors send through the forms of
// pannier.Forms. They are Pannier's own tables, not a collection, and they
// append no version: the values are a stranger's personal data, deleted on
// a schedule, where versions are history kept for ever. This is the second
// exception to "every write appends a version", after pannier_audit. They
// follow the rest of the write path: permission (the form is published and
// open), validation against the published version, the BeforeWrite hooks
// of access.Submissions, database checks (the idempotency key) and the
// write, in one transaction, then the BeforeCommit hooks and the dispatch.
// What editors do to submissions is recorded in the audit log, by ID and
// count, never with values.

// The tables of the submissions.
var (
	SubmissionsTable      = brand.Table("submissions")
	SubmissionEmailsTable = brand.Table("submission_emails")
	SubmissionMailTable   = brand.Table("submission_mail")
)

// SubmissionsMigration creates the submissions, the index of their email
// addresses (for erasure by person, ADR 0034 phase 2) and their mail rows.
// form_id has no foreign key: the forms table is a collection the planner
// makes after Pannier's migrations, in applications that have it.
var SubmissionsMigration = db.Migration{
	Name: "2026_12_09_000500_create_pannier_submissions_tables",
	Run: func(ctx context.Context) error {
		if err := lschema.Create(ctx, SubmissionsTable, func(table *lschema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("form_id")
			table.Integer("form_version")
			table.String("locale").Length(35)
			table.String("status").Length(10)
			table.String("spam_reason").Length(100).Nullable()
			table.JSON("data")
			table.String("page").Length(2000).Nullable()
			table.String("ip").Length(45).Nullable()
			table.String("user_agent").Length(255).Nullable()
			table.String("idempotency_key").Length(100).Nullable()
			table.Timestamp("delete_after").Nullable().Index()
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
			table.String("updated_by").Length(100).Nullable()
			table.Index("form_id", "created_at")
			table.Index("form_id", "status", "created_at")
			table.Unique("form_id", "idempotency_key")
		}); err != nil {
			return err
		}
		if err := lschema.Create(ctx, SubmissionEmailsTable, func(table *lschema.Blueprint) {
			table.UUID("submission_id")
			table.Foreign("submission_id").References(SubmissionsTable, "id").CascadeOnDelete()
			table.String("email").Length(254).Index()
			table.Primary("submission_id", "email")
		}); err != nil {
			return err
		}
		return lschema.Create(ctx, SubmissionMailTable, func(table *lschema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("submission_id").Index()
			table.Foreign("submission_id").References(SubmissionsTable, "id").CascadeOnDelete()
			table.String("kind").Length(10)
			table.String("rule").Length(100).Nullable()
			table.String("recipient").Length(2000)
			table.String("status").Length(10)
			table.Integer("attempts").Default(0)
			table.String("error").Length(500).Nullable()
			table.Timestamp("sent_at").Nullable()
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
			table.Index("status", "created_at")
		})
	},
}

// The statuses of a submission.
const (
	SubmissionNew  = "new"
	SubmissionRead = "read"
	SubmissionDone = "done"
	SubmissionSpam = "spam"
)

// SubmissionStatuses lists the statuses in the order the admin offers them.
var SubmissionStatuses = []string{SubmissionNew, SubmissionRead, SubmissionDone, SubmissionSpam}

// The kinds and statuses of a submission's email.
const (
	MailNotify = "notify"
	// MailConfirm is the confirmation to the person who sent the form.
	MailConfirm = "confirm"

	MailQueued = "queued"
	MailSent   = "sent"
	MailFailed = "failed"
	// MailSkipped is a confirmation not sent because its address or form
	// reached its hourly limit (ADR 0034, section 5).
	MailSkipped = "skipped"
)

// The audit events of submissions (ADR 0034, section 12), named in the
// audit package with Pannier's other events. Like them they are public
// API. None carries a value.
const (
	AuditSubmissionListed     = audit.SubmissionListed
	AuditSubmissionViewed     = audit.SubmissionViewed
	AuditSubmissionExported   = audit.SubmissionExported
	AuditSubmissionUpdated    = audit.SubmissionUpdated
	AuditSubmissionDeleted    = audit.SubmissionDeleted
	AuditSubmissionErased     = audit.SubmissionErased
	AuditSubmissionPruned     = audit.SubmissionPruned
	AuditSubmissionMailResent = audit.SubmissionMailResent
)

// SubmissionEvents lists the audit events of submissions.
var SubmissionEvents = []string{
	AuditSubmissionListed, AuditSubmissionViewed, AuditSubmissionExported,
	AuditSubmissionUpdated, AuditSubmissionDeleted, AuditSubmissionErased, AuditSubmissionPruned,
	AuditSubmissionMailResent, AuditSubmissionFileDownloaded,
}

// Submission is one form's submission.
type Submission struct {
	ID          string `json:"id"`
	FormID      string `json:"_form"`
	FormVersion int64  `json:"_form_version"`
	Locale      string `json:"_locale"`
	// Status is new, read, done or spam.
	Status     string `json:"status"`
	SpamReason string `json:"spam_reason,omitempty"`
	// Data holds the answers by field name.
	Data map[string]any `json:"data"`
	// Page is the address of the page the form was on, without its query
	// string; IP is the visitor's address as FormsConfig.IPs keeps it.
	Page        string     `json:"page,omitempty"`
	IP          string     `json:"ip,omitempty"`
	UserAgent   string     `json:"user_agent,omitempty"`
	DeleteAfter *time.Time `json:"delete_after"`
	CreatedAt   time.Time  `json:"_created_at"`
	UpdatedAt   time.Time  `json:"_updated_at"`
	UpdatedBy   string     `json:"_updated_by,omitempty"`
	// Files are the files sent with it, for its file fields (ADR 0034,
	// phase 4); Data holds their IDs under each field's name.
	Files []SubmissionFile `json:"files,omitempty"`
}

// Record returns the submission as a hook's Event carries it.
func (s Submission) Record() Record {
	r := Record{
		"id": s.ID, "_form": s.FormID, "_form_version": s.FormVersion, "_locale": s.Locale,
		"status": s.Status, "_created_at": s.CreatedAt, "_updated_at": s.UpdatedAt,
	}
	if s.SpamReason != "" {
		r["spam_reason"] = s.SpamReason
	}
	maps.Copy(r, s.Data)
	return r
}

// SubmissionMail is one email of a submission and how its delivery went.
type SubmissionMail struct {
	ID           string     `json:"id" db:"id"`
	SubmissionID string     `json:"submission_id" db:"submission_id"`
	Kind         string     `json:"kind" db:"kind"`
	Rule         *string    `json:"rule" db:"rule"`
	Recipient    string     `json:"recipient" db:"recipient"`
	Status       string     `json:"status" db:"status"`
	Attempts     int        `json:"attempts" db:"attempts"`
	Error        *string    `json:"error" db:"error"`
	SentAt       *time.Time `json:"sent_at" db:"sent_at"`
	CreatedAt    time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at" db:"updated_at"`
}

// FormRef names the form a submission answered, on the Event of a write
// to access.Submissions.
type FormRef struct {
	ID      string
	Slug    string
	Version int64
	// Locale is the language the visitor sent the form in, for a create:
	// a hook's message to the visitor can be in it.
	Locale string
}

// MarkSpam returns an error that a BeforeWrite hook of access.Submissions
// returns to keep the submission as spam, for reason: it is stored with
// status spam, sends no email and dispatches no pannier.Submitted, and the
// visitor is answered as if it succeeded, so a bot learns nothing.
func MarkSpam(reason string) error { return &spamMark{reason: reason} }

type spamMark struct{ reason string }

func (e *spamMark) Error() string { return "store: marked as spam: " + e.reason }

// FormError is a submission refused for the visitor: its Message and
// Errors are in the visitor's language, from the forms' message
// catalogue. Status is 409 for a closed form and 422 for answers that
// are not valid.
type FormError struct {
	Status  int
	Message string
	// Errors are the messages by field name, in the form's order.
	Errors forms.Errors
}

func (e *FormError) Error() string { return e.Message }

// StatusCode returns Status.
func (e *FormError) StatusCode() int { return e.Status }

// SubmitInput is a visitor's submission.
type SubmitInput struct {
	// Form is the published form, read in the visitor's locale.
	Form *forms.Definition
	// Answers are the answers only: the caller takes out the keys Pannier
	// knows (_locale, _idempotency, _token, _form, the honeypot).
	Answers map[string]any
	Locale  string
	// Page, IP and UserAgent are stored as given; the caller cleans them.
	Page, IP, UserAgent string
	// IdempotencyKey makes a repeat return the first submission.
	IdempotencyKey string
	// Spam is why the caller found the submission to be spam, such as
	// "honeypot", or "".
	Spam string
	// Check writes the visitor's messages and says the time.
	Check forms.Check
	// Confirm says whether a confirmation may go to address now, within
	// its limits per address and per form; nil allows it. It runs in the
	// transaction, only for a form that sends confirmations and a
	// submission that is not spam.
	Confirm func(ctx context.Context, address string) bool
	// Written runs in the transaction once the submission and its mail
	// rows are written and the BeforeCommit hooks ran, with the IDs of the
	// mail rows, to queue their jobs (which wait for the commit). An error
	// rolls the submission back.
	Written func(ctx context.Context, sub Submission, mail []string) error
	// Files are the files sent, for the form's file fields (ADR 0034,
	// phase 4): checked with the answers, written to the forms disk
	// (WithSubmissionFiles) only once they pass, and not at all for a
	// submission the honeypot caught.
	Files []forms.Upload
	// FileLimits are the site's limits on files (forms.Config).
	FileLimits forms.FileLimits
	// FileBytesPerDay is the most bytes of files the form stores in a day
	// (forms.RateLimits.FileBytesPerFormDay); 0 or less has no limit.
	FileBytesPerDay int64
}

// SpamHoneypot is the spam reason of a submission whose honeypot was
// filled: a bot's, whose files are never written.
const SpamHoneypot = "honeypot"

// SubmitResult is a stored submission.
type SubmitResult struct {
	Submission Submission
	// Repeat says the idempotency key named an earlier submission, which is
	// returned and nothing is stored.
	Repeat bool
}

// Spam reports whether the submission was kept as spam.
func (r SubmitResult) Spam() bool { return r.Submission.Status == SubmissionSpam }

// Submit stores a visitor's submission to a published form. p is the
// visitor: a guest, or a token. The form takes submissions whatever the
// Public role says, while it is open.
func (s *Store) Submit(ctx context.Context, p access.Principal, in SubmitInput) (SubmitResult, error) {
	d, now := in.Form, s.clock(ctx)
	text := func(key string, params ...any) string { return in.Check.Messages.Text(in.Check.Chain, key, params...) }
	if !d.Open(now) {
		return SubmitResult{}, &FormError{Status: 409, Message: text(forms.MsgClosed)}
	}
	check := in.Check
	check.Now = now
	values, accepted, errs := forms.ValidateWithFiles(d, in.Answers, in.Files, check, in.FileLimits)
	if len(errs) > 0 {
		return SubmitResult{}, &FormError{Status: 422, Message: errs.Summary(check.Messages, check.Chain), Errors: errs}
	}
	if len(accepted) > 0 && s.files == nil {
		return SubmitResult{}, ErrNoSubmissionFiles
	}
	// The files that passed, each with its ID and path. A bot's, caught by
	// the honeypot, keep their details but never reach the disk.
	honeypot := in.Spam == SpamHoneypot
	pending := make([]*pendingFile, 0, len(accepted))
	ids := map[string][]string{}
	var fileBytes int64
	for _, a := range accepted {
		f := &pendingFile{Accepted: a, id: uuid.Must(uuid.NewV7()).String()}
		if !honeypot {
			f.path = filePath(d.ID, f.id)
			fileBytes += a.Size
		}
		pending = append(pending, f)
		ids[a.Field] = append(ids[a.Field], f.id)
	}
	writeFiles := func(ctx context.Context) error {
		for _, f := range pending {
			if f.path == "" || f.written {
				continue
			}
			if err := f.write(ctx, s.files.disk); err != nil {
				return err
			}
		}
		return nil
	}
	compiled := d.Compile()
	compiled.Name = access.Submissions
	form := &FormRef{ID: d.ID, Slug: d.Slug, Version: d.Version, Locale: in.Locale}
	event := Event{Op: version.Created, Collection: compiled, Principal: p, Values: maps.Clone(values), Form: form, Files: submittedFiles(pending)}
	if len(pending) > 0 && !s.hasBefore(&event) {
		// No hook looks at the files first, so they are written before the
		// transaction, which then stays short, as for media.
		if err := writeFiles(ctx); err != nil {
			s.removeWritten(ctx, pending)
			return SubmitResult{}, err
		}
	}
	var result SubmitResult
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if key := in.IdempotencyKey; key != "" {
			earlier, err := s.findSubmission(ctx, db.Table(SubmissionsTable).WhereEq("form_id", d.ID).WhereEq("idempotency_key", key))
			if err == nil {
				result = SubmitResult{Submission: earlier, Repeat: true}
				return nil
			} else if !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		spam := in.Spam
		if err := s.before(ctx, &event); err != nil {
			var mark *spamMark
			var invalid *InvalidError
			switch {
			case errors.As(err, &mark):
				spam = clip(mark.reason, 100)
				if spam == "" {
					spam = "hook"
				}
			case errors.As(err, &invalid):
				return hookFormError(d, invalid, check)
			default:
				return err
			}
		}
		if event.Values != nil && !sameValues(event.Values, values) {
			changed, err := revalidate(d, values, event.Values, check)
			if err != nil {
				return err
			}
			values = changed
		}
		// A file field's answer is its files' IDs, in the order sent; a
		// hook cannot change them.
		for _, f := range d.Questions() {
			if f.IsFile() {
				delete(values, f.Name)
				if list := ids[f.Name]; len(list) > 0 {
					values[f.Name] = list
				}
			}
		}
		if fileBytes > 0 && in.FileBytesPerDay > 0 {
			stored, err := fileBytesToday(ctx, d.ID, now)
			if err != nil {
				return err
			}
			if stored+fileBytes > in.FileBytesPerDay {
				var errs forms.Errors
				errs.Add(pending[0].Field, check.Messages.Text(check.Chain, forms.MsgFileBudget))
				return &FormError{Status: 422, Message: errs.Summary(check.Messages, check.Chain), Errors: errs}
			}
		}
		if err := writeFiles(ctx); err != nil {
			return err
		}
		data, err := d.Encode(values)
		if err != nil {
			return err
		}
		sub := Submission{
			ID: uuid.Must(uuid.NewV7()).String(), FormID: d.ID, FormVersion: d.Version, Locale: in.Locale,
			Status: SubmissionNew, Data: values, Page: clip(in.Page, 2000), IP: clip(in.IP, 45), UserAgent: clip(in.UserAgent, 255),
			CreatedAt: now.UTC().Truncate(time.Microsecond),
		}
		sub.UpdatedAt = sub.CreatedAt
		if spam != "" {
			sub.Status, sub.SpamReason = SubmissionSpam, spam
		}
		sub.DeleteAfter = deleteAfter(sub.CreatedAt, d.Retention, sub.Status == SubmissionSpam, cmp.Or(s.spamRetention, DefaultSpamRetention))
		if err := db.Table(SubmissionsTable).Insert(ctx, db.Values{
			"id": sub.ID, "form_id": sub.FormID, "form_version": sub.FormVersion, "locale": sub.Locale,
			"status": sub.Status, "spam_reason": nullable(sub.SpamReason), "data": db.NewJSON(json.RawMessage(data)),
			"page": nullable(sub.Page), "ip": nullable(sub.IP), "user_agent": nullable(sub.UserAgent),
			"idempotency_key": nullable(clip(in.IdempotencyKey, 100)), "delete_after": sub.DeleteAfter,
			"created_at": sub.CreatedAt, "updated_at": sub.UpdatedAt,
		}); err != nil {
			return err
		}
		if err := s.insertFiles(ctx, &sub, pending); err != nil {
			return err
		}
		for _, email := range d.Emails(values) {
			if err := db.Table(SubmissionEmailsTable).Insert(ctx, db.Values{"submission_id": sub.ID, "email": clip(email, 254)}); err != nil {
				return err
			}
		}
		var mail []string
		if sub.Status != SubmissionSpam {
			for _, rule := range d.Notifications {
				id, err := insertMail(ctx, sub.ID, MailNotify, rule.Key, strings.Join(rule.To, ", "), MailQueued, sub.CreatedAt)
				if err != nil {
					return err
				}
				mail = append(mail, id)
			}
			if addr := d.ConfirmationAddress(values); addr != "" {
				status := MailQueued
				if in.Confirm != nil && !in.Confirm(ctx, addr) {
					status = MailSkipped
				}
				id, err := insertMail(ctx, sub.ID, MailConfirm, "", addr, status, sub.CreatedAt)
				if err != nil {
					return err
				}
				if status == MailQueued {
					mail = append(mail, id)
				}
			}
		}
		event.ID, event.Record, event.Submission = sub.ID, sub.Record(), &sub
		for _, h := range s.hooks {
			if h.BeforeCommit != nil && h.matches(&event) {
				ev := event
				ev.Files = submittedFiles(pending)
				if err := runHook(ctx, h, "BeforeCommit", func(ctx context.Context) error { return h.BeforeCommit(ctx, ev) }); err != nil {
					return err
				}
			}
		}
		if in.Written != nil {
			if err := in.Written(ctx, sub, mail); err != nil {
				return err
			}
		}
		result = SubmitResult{Submission: sub}
		// AfterWrite hooks run once the temporary files may be gone.
		after := event
		after.Files = nil
		return s.dispatchSubmission(ctx, after)
	})
	if err != nil || result.Repeat {
		// Nothing names the files written: a refusal, a failure or a
		// repeat of an earlier submission.
		s.removeWritten(ctx, pending)
	}
	if err != nil && isUniqueViolation(err) && in.IdempotencyKey != "" {
		// Two requests with one key at once: the other one won.
		earlier, ferr := s.findSubmission(ctx, db.Table(SubmissionsTable).WhereEq("form_id", d.ID).WhereEq("idempotency_key", in.IdempotencyKey))
		if ferr == nil {
			return SubmitResult{Submission: earlier, Repeat: true}, nil
		}
	}
	return result, err
}

// dispatchSubmission hands a write to access.Submissions on, for the
// AfterWrite hooks and the events, as finish does for records.
func (s *Store) dispatchSubmission(ctx context.Context, e Event) error {
	if s.dispatch != nil {
		return s.dispatch(ctx, e)
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		s.RunAfterWrite(ctx, e)
		return nil
	})
}

// hookFormError turns a hook's Invalid into the visitor's 422.
func hookFormError(d *forms.Definition, invalid *InvalidError, check forms.Check) error {
	var errs forms.Errors
	for _, f := range invalid.Errors {
		for _, m := range f.Messages {
			errs.Add(f.Field, m)
		}
	}
	return &FormError{Status: 422, Message: errs.Summary(check.Messages, check.Chain), Errors: errs}
}

// revalidate checks the values a BeforeWrite hook changed: answers to the
// form's text, number, choice and date fields with the compiled schema, a
// required field emptied as required. Keys the form does not have are
// kept as the hook wrote them, after the form's own (forms.Encode).
func revalidate(d *forms.Definition, before, after map[string]any, check forms.Check) (map[string]any, error) {
	compiled := d.Compile()
	plain := map[string]any{}
	for key, v := range after {
		if old, ok := before[key]; ok && sameValue(old, v) {
			continue
		}
		f := d.Field(key)
		if f == nil || f.Multiple() || f.IsFile() || f.Type == forms.TypeConsent || f.Type == forms.TypeCheckbox {
			continue
		}
		plain[key] = v
	}
	out := maps.Clone(after)
	if len(plain) == 0 {
		return out, nil
	}
	values, problems := compiled.Validate(plain, schema.Update, nil)
	if len(problems) > 0 {
		var errs forms.Errors
		for _, p := range problems {
			errs.Add(p.Field, check.Messages.Text(check.Chain, forms.MsgInvalid))
		}
		return nil, &FormError{Status: 422, Message: errs.Summary(check.Messages, check.Chain), Errors: errs}
	}
	maps.Copy(out, values)
	return out, nil
}

// deleteAfter is when a submission made at created goes: after the form's
// retention in days (none when 0), or after spamRetention for spam.
func deleteAfter(created time.Time, days int, spam bool, spamRetention time.Duration) *time.Time {
	if spam {
		t := created.Add(spamRetention)
		return &t
	}
	if days <= 0 {
		return nil
	}
	t := created.AddDate(0, 0, days)
	return &t
}

func insertMail(ctx context.Context, submission, kind, rule, recipient, status string, now time.Time) (string, error) {
	id := uuid.Must(uuid.NewV7()).String()
	values := db.Values{
		"id": id, "submission_id": submission, "kind": kind, "rule": nullable(rule), "recipient": clip(recipient, 2000),
		"status": status, "attempts": 0, "created_at": now, "updated_at": now,
	}
	if status == MailSkipped {
		values["error"] = "limit"
	}
	return id, db.Table(SubmissionMailTable).Insert(ctx, values)
}

// --- Reading -----------------------------------------------------------------

type submissionRow struct {
	ID          string     `db:"id"`
	FormID      string     `db:"form_id"`
	FormVersion int64      `db:"form_version"`
	Locale      string     `db:"locale"`
	Status      string     `db:"status"`
	SpamReason  *string    `db:"spam_reason"`
	Data        string     `db:"data"`
	Page        *string    `db:"page"`
	IP          *string    `db:"ip"`
	UserAgent   *string    `db:"user_agent"`
	DeleteAfter *time.Time `db:"delete_after"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
	UpdatedBy   *string    `db:"updated_by"`
}

var submissionColumns = []string{"id", "form_id", "form_version", "locale", "status", "spam_reason", "data", "page", "ip", "user_agent", "delete_after", "created_at", "updated_at", "updated_by"}

func (r submissionRow) submission() Submission {
	s := Submission{
		ID: r.ID, FormID: r.FormID, FormVersion: r.FormVersion, Locale: r.Locale, Status: r.Status,
		SpamReason: deref(r.SpamReason), Page: deref(r.Page), IP: deref(r.IP), UserAgent: deref(r.UserAgent),
		DeleteAfter: r.DeleteAfter, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(), UpdatedBy: deref(r.UpdatedBy),
	}
	if s.DeleteAfter != nil {
		t := s.DeleteAfter.UTC()
		s.DeleteAfter = &t
	}
	_ = json.Unmarshal([]byte(r.Data), &s.Data)
	if s.Data == nil {
		s.Data = map[string]any{}
	}
	return s
}

func (s *Store) findSubmission(ctx context.Context, q *db.Query) (Submission, error) {
	var rows []submissionRow
	if err := q.Select(submissionColumns...).Limit(1).GetInto(ctx, &rows); err != nil {
		return Submission{}, err
	}
	if len(rows) == 0 {
		return Submission{}, ErrNotFound
	}
	subs := []Submission{rows[0].submission()}
	if err := withFiles(ctx, subs); err != nil {
		return Submission{}, err
	}
	return subs[0], nil
}

// AllowSubmissions returns nil when p may take action on the submissions
// of the form formID, or why not.
func (s *Store) AllowSubmissions(ctx context.Context, p access.Principal, action access.Action, formID string) error {
	if p.Kind == access.Guest {
		return &DeniedError{Decision: access.Deny(i18n.M("server.access.publicSubmissions"))}
	}
	if d := s.auth.Decide(ctx, p, action, access.SubmissionsOf(formID)); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	return nil
}

// SubmissionForms returns which of the forms formIDs p may take action on
// the submissions of.
func (s *Store) SubmissionForms(ctx context.Context, p access.Principal, action access.Action, formIDs []string) []string {
	var out []string
	for _, id := range formIDs {
		if s.AllowSubmissions(ctx, p, action, id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// SubmissionQuery selects a form's submissions.
type SubmissionQuery struct {
	Form string
	// Status selects these statuses; empty selects every status but spam.
	Status []string
	// Since and Until bound the time of the submission.
	Since, Until time.Time
	// Field and Value select submissions whose answer to a choice field is
	// Value (or, for checkboxes, includes it).
	Field, Value string
	// Multiple says Field is a choice of several values.
	Multiple bool
	// Search selects submissions with this text in any answer.
	Search string
	// Oldest sorts the oldest first; the newest come first by default.
	Oldest        bool
	Limit, Offset int
	// IDs selects these submissions only.
	IDs []string
}

// SubmissionPage is a page of submissions and how many the query selects.
type SubmissionPage struct {
	Items []Submission `json:"data"`
	Total int          `json:"total"`
}

func (q SubmissionQuery) build() *db.Query {
	t := db.Table(SubmissionsTable).WhereEq("form_id", q.Form)
	if len(q.Status) > 0 {
		t = t.WhereIn("status", q.Status)
	} else {
		t = t.WhereNe("status", SubmissionSpam)
	}
	if !q.Since.IsZero() {
		t = t.WhereGe("created_at", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		t = t.WhereLt("created_at", q.Until.UTC())
	}
	if q.Field != "" && q.Value != "" && forms.ValidName(q.Field) {
		if q.Multiple {
			t = t.WhereJSONContains("data->"+q.Field, q.Value)
		} else {
			t = t.WhereEq("data->"+q.Field, q.Value)
		}
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		pattern := "%" + escapeLike(search) + "%"
		t = t.WhereGroupOn(func(conn *db.DB, w *db.Query) *db.Query {
			return w.WhereRaw(foldedLike(conn.Dialect(), "CAST(data AS TEXT)"), pattern)
		})
	}
	if len(q.IDs) > 0 {
		t = t.WhereIn("id", q.IDs)
	}
	return t
}

// Submissions lists a form's submissions for p, who needs read on them.
func (s *Store) Submissions(ctx context.Context, p access.Principal, q SubmissionQuery) (SubmissionPage, error) {
	if err := s.AllowSubmissions(ctx, p, access.Read, q.Form); err != nil {
		return SubmissionPage{}, err
	}
	total, err := q.build().Count(ctx)
	if err != nil {
		return SubmissionPage{}, err
	}
	t := q.build().Select(submissionColumns...)
	if q.Oldest {
		t = t.OrderBy("created_at").OrderBy("id")
	} else {
		t = t.OrderByDesc("created_at").OrderByDesc("id")
	}
	if q.Limit > 0 {
		t = t.Limit(q.Limit).Offset(q.Offset)
	}
	var rows []submissionRow
	if err := t.GetInto(ctx, &rows); err != nil {
		return SubmissionPage{}, err
	}
	page := SubmissionPage{Items: make([]Submission, 0, len(rows)), Total: total}
	for _, r := range rows {
		page.Items = append(page.Items, r.submission())
	}
	if err := withFiles(ctx, page.Items); err != nil {
		return SubmissionPage{}, err
	}
	return page, nil
}

// EachSubmission calls fn with each submission q selects, oldest first by
// default order reversed, in batches, for an export.
func (s *Store) EachSubmission(ctx context.Context, p access.Principal, q SubmissionQuery, fn func(Submission) error) (int, error) {
	if err := s.AllowSubmissions(ctx, p, access.Read, q.Form); err != nil {
		return 0, err
	}
	const batch = 500
	n := 0
	for offset := 0; ; offset += batch {
		page := q
		page.Limit, page.Offset = batch, offset
		t := page.build().Select(submissionColumns...)
		if q.Oldest {
			t = t.OrderBy("created_at").OrderBy("id")
		} else {
			t = t.OrderByDesc("created_at").OrderByDesc("id")
		}
		var rows []submissionRow
		if err := t.Limit(batch).Offset(offset).GetInto(ctx, &rows); err != nil {
			return n, err
		}
		subs := make([]Submission, 0, len(rows))
		for _, r := range rows {
			subs = append(subs, r.submission())
		}
		if err := withFiles(ctx, subs); err != nil {
			return n, err
		}
		for _, sub := range subs {
			if err := fn(sub); err != nil {
				return n, err
			}
			n++
		}
		if len(rows) < batch {
			return n, nil
		}
	}
}

// GetSubmission returns one submission for p, who needs read on its
// form's submissions.
func (s *Store) GetSubmission(ctx context.Context, p access.Principal, id string) (Submission, error) {
	sub, err := s.findSubmission(ctx, db.Table(SubmissionsTable).WhereEq("id", id))
	if err != nil {
		return Submission{}, err
	}
	if err := s.AllowSubmissions(ctx, p, access.Read, sub.FormID); err != nil {
		return Submission{}, err
	}
	return sub, nil
}

// FindSubmission returns a submission without a permission check, for
// Pannier's own mail jobs.
func (s *Store) FindSubmission(ctx context.Context, id string) (Submission, error) {
	return s.findSubmission(ctx, db.Table(SubmissionsTable).WhereEq("id", id))
}

// SubmissionVersions lists the form versions a form's submissions
// answered, oldest first.
func (s *Store) SubmissionVersions(ctx context.Context, formID string) ([]int64, error) {
	var rows []struct {
		V int64 `db:"form_version"`
	}
	if err := db.Table(SubmissionsTable).WhereEq("form_id", formID).Distinct().Select("form_version").
		OrderBy("form_version").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.V)
	}
	return out, nil
}

// SubmissionCount is how many submissions a form has, and how many are new.
type SubmissionCount struct {
	Total int `json:"total"`
	New   int `json:"new"`
	Spam  int `json:"spam"`
}

// CountSubmissions counts the submissions of the forms formIDs, spam
// apart, without a permission check: the caller lists only forms the
// reader may read.
func (s *Store) CountSubmissions(ctx context.Context, formIDs []string) (map[string]SubmissionCount, error) {
	out := map[string]SubmissionCount{}
	if len(formIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		FormID string `db:"form_id"`
		Status string `db:"status"`
		N      int    `db:"n"`
	}
	err := db.Table(SubmissionsTable).WhereIn("form_id", formIDs).
		SelectRaw("form_id, status, COUNT(*) AS n").GroupBy("form_id", "status").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		c := out[r.FormID]
		switch r.Status {
		case SubmissionSpam:
			c.Spam += r.N
			continue
		case SubmissionNew:
			c.New += r.N
		}
		c.Total += r.N
		out[r.FormID] = c
	}
	return out, nil
}

// SubmissionMails returns a submission's emails, oldest first.
func (s *Store) SubmissionMails(ctx context.Context, submissionID string) ([]SubmissionMail, error) {
	var rows []SubmissionMail
	err := db.Table(SubmissionMailTable).WhereEq("submission_id", submissionID).OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows)
	return rows, err
}

// FindSubmissionMail returns one email row.
func (s *Store) FindSubmissionMail(ctx context.Context, id string) (SubmissionMail, error) {
	var rows []SubmissionMail
	if err := db.Table(SubmissionMailTable).WhereEq("id", id).Limit(1).GetInto(ctx, &rows); err != nil {
		return SubmissionMail{}, err
	}
	if len(rows) == 0 {
		return SubmissionMail{}, ErrNotFound
	}
	return rows[0], nil
}

// FailedMail is a notification that could not be sent, for the home page.
type FailedMail struct {
	SubmissionMail
	FormID string `json:"form_id" db:"form_id"`
}

// FailedSubmissionMails returns the newest failed emails of the forms
// formIDs, at most limit, and how many there are.
func (s *Store) FailedSubmissionMails(ctx context.Context, formIDs []string, limit int) ([]FailedMail, int, error) {
	if len(formIDs) == 0 {
		return nil, 0, nil
	}
	q := func() *db.Query {
		return db.Table(SubmissionMailTable+" as m").Join(SubmissionsTable+" as s", "s.id", "=", "m.submission_id").
			WhereEq("m.status", MailFailed).WhereIn("s.form_id", formIDs)
	}
	total, err := q().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	var rows []FailedMail
	err = q().Select("m.id", "m.submission_id", "m.kind", "m.rule", "m.recipient", "m.status", "m.attempts", "m.error", "m.sent_at", "m.created_at", "m.updated_at", "s.form_id").
		OrderByDesc("m.updated_at").Limit(limit).GetInto(ctx, &rows)
	return rows, total, err
}

// --- Mail delivery ----------------------------------------------------------

// MailAttempt records that a job is trying to send an email: one more
// attempt. It returns false when the row is gone (the submission was
// deleted) or the email went already.
func (s *Store) MailAttempt(ctx context.Context, id string) (bool, error) {
	n, err := db.Table(SubmissionMailTable).WhereEq("id", id).WhereNe("status", MailSent).
		Update(ctx, db.Values{"attempts": db.Raw("attempts + 1"), "updated_at": s.clock(ctx).UTC()})
	return n > 0, err
}

// MailResult records how an email went: sent, or the error of its last
// attempt, with failed when no attempt is left.
func (s *Store) MailResult(ctx context.Context, id string, sendErr error, final bool) error {
	now := s.clock(ctx).UTC()
	values := db.Values{"updated_at": now}
	switch {
	case sendErr == nil:
		values["status"], values["sent_at"], values["error"] = MailSent, now, nil
	case final:
		values["status"], values["error"] = MailFailed, clip(sendErr.Error(), 500)
	default:
		values["error"] = clip(sendErr.Error(), 500)
	}
	_, err := db.Table(SubmissionMailTable).WhereEq("id", id).Update(ctx, values)
	return err
}

// RequeueMail sets an email back to queued for Send again, for p, who
// needs update on its form's submissions, and records
// submission.mail_resent. fromLog says the Mail tool's log asked, which
// records mail.resent itself, so the email is not told of twice.
func (s *Store) RequeueMail(ctx context.Context, p access.Principal, id string, fromLog bool) (SubmissionMail, error) {
	m, err := s.FindSubmissionMail(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return SubmissionMail{}, NewConflictError(i18n.M("server.forms.mailGone"))
	} else if err != nil {
		return SubmissionMail{}, err
	}
	sub, err := s.FindSubmission(ctx, m.SubmissionID)
	if err != nil {
		return SubmissionMail{}, err
	}
	if err := s.AllowSubmissions(ctx, p, access.Update, sub.FormID); err != nil {
		return SubmissionMail{}, err
	}
	if sub.Status == SubmissionSpam {
		return SubmissionMail{}, NewConflictError(i18n.M("server.forms.mailSpam"))
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Table(SubmissionMailTable).WhereEq("id", id).
			Update(ctx, db.Values{"status": MailQueued, "attempts": 0, "error": nil, "updated_at": s.clock(ctx).UTC()}); err != nil {
			return err
		}
		if fromLog {
			return nil
		}
		_, err := audit.Record(ctx, audit.Event{
			Event: AuditSubmissionMailResent, Subject: access.SubmissionsOf(sub.FormID), SubjectID: sub.FormID,
			Data: map[string]any{"form": sub.FormID, "title": s.formTitle(ctx, sub.FormID), "submission": sub.ID, "mail": m.ID, "kind": m.Kind},
		}.Actor(p))
		return err
	})
	m.Status = MailQueued
	return m, err
}

// AddSubmissionMail writes a queued email of a submission, for a rule of
// its form, and returns its ID: releasing a submission from spam sends
// its notifications then.
func (s *Store) AddSubmissionMail(ctx context.Context, submissionID, rule, recipient string) (string, error) {
	return insertMail(ctx, submissionID, MailNotify, rule, recipient, MailQueued, s.clock(ctx).UTC())
}

// --- Editors' changes ---------------------------------------------------------

// SubmissionChange is what an editor did to submissions: the form, the
// submissions and, for a status change, the new status.
type SubmissionChange struct {
	Form string
	IDs  []string
	// Status is the new status, for SetSubmissionStatus.
	Status string
}

// WithReleased runs released in the transaction of a status change with
// the submissions it takes out of spam, so their notifications can be
// written and queued (ADR 0034, section 11: releasing from spam sends the
// notifications then).
func WithReleased(released func(ctx context.Context, subs []Submission) error) Option {
	return func(s *Store) { s.released = released }
}

// SetSubmissionStatus changes the status of a form's submissions, for p,
// who needs update on them, and records one submission.updated event with
// the counts from each status.
func (s *Store) SetSubmissionStatus(ctx context.Context, p access.Principal, c SubmissionChange) (int, error) {
	if !slices.Contains(SubmissionStatuses, c.Status) {
		return 0, invalidField("status", i18n.M("server.forms.status"))
	}
	if len(c.IDs) == 0 {
		return 0, invalidField("ids", i18n.M("server.forms.noneChosen"))
	}
	if err := s.AllowSubmissions(ctx, p, access.Update, c.Form); err != nil {
		return 0, err
	}
	var changed int
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var rows []submissionRow
		if err := db.Table(SubmissionsTable).WhereEq("form_id", c.Form).WhereIn("id", c.IDs).WhereNe("status", c.Status).
			Select(submissionColumns...).GetInto(ctx, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		from := map[string]int{}
		ids := make([]string, 0, len(rows))
		var released []Submission
		for _, r := range rows {
			from[r.Status]++
			ids = append(ids, r.ID)
			if r.Status == SubmissionSpam {
				released = append(released, r.submission())
			}
		}
		now := s.clock(ctx).UTC()
		values := db.Values{"status": c.Status, "updated_at": now, "updated_by": nullable(p.ID)}
		if c.Status != SubmissionSpam {
			values["spam_reason"] = nil
		}
		if _, err := db.Table(SubmissionsTable).WhereIn("id", ids).Update(ctx, values); err != nil {
			return err
		}
		if len(released) > 0 && c.Status != SubmissionSpam && s.released != nil {
			if err := s.released(ctx, released); err != nil {
				return err
			}
		}
		for _, r := range rows {
			sub := r.submission()
			before := sub.Status
			sub.Status, sub.UpdatedAt, sub.UpdatedBy = c.Status, now.Truncate(time.Microsecond), p.ID
			if c.Status != SubmissionSpam {
				sub.SpamReason = ""
			}
			e := Event{
				Op: version.Updated, Collection: submissionsCollection(), Principal: p, ID: sub.ID,
				Form: &FormRef{ID: c.Form, Version: sub.FormVersion}, Submission: &sub,
				Previous: Record{"status": before}, Changed: []string{"status"},
			}
			if err := s.dispatchSubmission(ctx, e); err != nil {
				return err
			}
		}
		changed = len(ids)
		_, err := audit.Record(ctx, audit.Event{
			Event: AuditSubmissionUpdated, Subject: access.SubmissionsOf(c.Form), SubjectID: c.Form,
			Data: map[string]any{"form": c.Form, "title": s.formTitle(ctx, c.Form), "count": len(ids), "ids": ids, "from": from, "to": c.Status},
		}.Actor(p))
		return err
	})
	return changed, err
}

// DeleteSubmissions deletes a form's submissions, for p, who needs delete
// on them, with their emails and email index, and records one
// submission.deleted event with the reason ("manual").
func (s *Store) DeleteSubmissions(ctx context.Context, p access.Principal, c SubmissionChange) (int, error) {
	if len(c.IDs) == 0 {
		return 0, invalidField("ids", i18n.M("server.forms.noneChosen"))
	}
	if err := s.AllowSubmissions(ctx, p, access.Delete, c.Form); err != nil {
		return 0, err
	}
	var n int
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		n, err = s.deleteSubmissions(ctx, p, db.Table(SubmissionsTable).WhereEq("form_id", c.Form).WhereIn("id", c.IDs), c.Form, "manual")
		return err
	})
	return n, err
}

// DeleteFormSubmissions deletes every submission of a form, as deleting
// the form with its submissions does, in the caller's transaction, and
// records submission.deleted with the reason "form deleted".
// The form's record, as it was before (previous), names it in the event.
func (s *Store) DeleteFormSubmissions(ctx context.Context, p access.Principal, formID string, previous Record) (int, error) {
	if err := s.AllowSubmissions(ctx, p, access.Delete, formID); err != nil {
		return 0, err
	}
	value, _ := s.ValueIn(previous[forms.FieldTitle], "")
	title, _ := value.(string)
	ctx = context.WithValue(ctx, formTitleKey{}, formTitleNote{formID, title})
	n, err := s.deleteSubmissions(ctx, p, db.Table(SubmissionsTable).WhereEq("form_id", formID), formID, "form deleted")
	if err != nil {
		return n, err
	}
	// The form's directory goes too, with anything a crash left in it.
	return n, s.removeFormFiles(ctx, formID)
}

type formTitleKey struct{}

// formTitleNote is the title of a form being deleted, which formTitle
// can no longer read.
type formTitleNote struct{ id, title string }

// FormSubmissionCount is how many submissions a form has, spam included.
func (s *Store) FormSubmissionCount(ctx context.Context, formID string) (int, error) {
	n, err := db.Table(SubmissionsTable).WhereEq("form_id", formID).Count(ctx)
	return n, err
}

func (s *Store) deleteSubmissions(ctx context.Context, p access.Principal, q *db.Query, formID, reason string) (int, error) {
	var rows []stubRow
	if err := q.Select(stubColumns...).GetInto(ctx, &rows); err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	files, err := s.removeSubmissions(ctx, ids)
	if err != nil {
		return 0, err
	}
	if err := s.dispatchDeleted(ctx, p, rows, reason); err != nil {
		return 0, err
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: AuditSubmissionDeleted, Subject: access.SubmissionsOf(formID), SubjectID: formID,
		Data: map[string]any{"form": formID, "title": s.formTitle(ctx, formID), "count": len(ids), "ids": ids, "reason": reason, "files": files},
	}.Actor(p))
	return len(ids), err
}

// formTitle is a form's title now, for the submissions' events: Activity
// names the form as it was called when they happened, also once it is
// deleted. It is "" for a form not found.
func (s *Store) formTitle(ctx context.Context, formID string) string {
	if n, ok := ctx.Value(formTitleKey{}).(formTitleNote); ok && n.id == formID {
		return n.title
	}
	c := s.reg.Collection(forms.Name)
	if c == nil {
		return ""
	}
	return s.CurrentTitle(ctx, c, formID)
}

// submissionsCollection is the collection value of the Events of an
// editor's change to submissions, which hold no answers to validate.
func submissionsCollection() *schema.Collection {
	return &schema.Collection{Name: access.Submissions, Label: "Submissions", Singular: "Submission"}
}

// stubRow is a submission without its answers, for the Event of a delete.
type stubRow struct {
	ID          string    `db:"id"`
	FormID      string    `db:"form_id"`
	FormVersion int64     `db:"form_version"`
	Locale      string    `db:"locale"`
	Status      string    `db:"status"`
	CreatedAt   time.Time `db:"created_at"`
}

var stubColumns = []string{"id", "form_id", "form_version", "locale", "status", "created_at"}

// submissionStubs reads the submissions ids that exist, without answers.
func submissionStubs(ctx context.Context, ids []string) ([]stubRow, error) {
	var out []stubRow
	for chunk := range slices.Chunk(ids, 500) {
		var rows []stubRow
		if err := db.Table(SubmissionsTable).WhereIn("id", chunk).Select(stubColumns...).OrderBy("id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// dispatchDeleted hands the deletes of rows on, for the AfterWrite hooks
// and the events, each with the submission as it was, without answers.
func (s *Store) dispatchDeleted(ctx context.Context, p access.Principal, rows []stubRow, reason string) error {
	compiled := submissionsCollection()
	for _, r := range rows {
		sub := Submission{
			ID: r.ID, FormID: r.FormID, FormVersion: r.FormVersion, Locale: r.Locale, Status: r.Status,
			Data: map[string]any{}, CreatedAt: r.CreatedAt.UTC(),
		}
		e := Event{
			Op: version.Deleted, Collection: compiled, Principal: p, ID: r.ID,
			Form: &FormRef{ID: r.FormID, Version: r.FormVersion}, Submission: &sub, Reason: reason,
		}
		if err := s.dispatchSubmission(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// WithSubmissionsErased runs erased in the transaction of an erasure (Find
// a person) with the IDs of the submissions erased, so what Pannier keeps
// elsewhere about them goes too: the webhooks' undelivered messages
// (ADR 0045, section 5).
func WithSubmissionsErased(erased func(ctx context.Context, ids []string) error) Option {
	return func(s *Store) { s.erased = erased }
}

// removeSubmissions deletes rows and their side tables, in batches, and
// their files once the transaction commits (ADR 0034, phase 4). Every
// deletion goes through it: by hand, with the form, retention and spam,
// erasure, and deletions re-applied after a restore. It returns how many
// files the submissions had.
func (s *Store) removeSubmissions(ctx context.Context, ids []string) (int, error) {
	files := 0
	for chunk := range slices.Chunk(ids, 500) {
		n, err := s.removeFiles(ctx, chunk)
		if err != nil {
			return files, err
		}
		files += n
		for _, table := range []string{SubmissionEmailsTable, SubmissionMailTable} {
			if _, err := db.Table(table).WhereIn("submission_id", chunk).Delete(ctx); err != nil {
				return files, err
			}
		}
		if _, err := db.Table(SubmissionsTable).WhereIn("id", chunk).Delete(ctx); err != nil {
			return files, err
		}
	}
	return files, nil
}

// RetainSubmissions sets when a form's submissions go after its retention
// changed to days (0: keep until deleted), from each one's time. Spam
// keeps its own.
func (s *Store) RetainSubmissions(ctx context.Context, formID string, days int) error {
	var rows []struct {
		ID        string    `db:"id"`
		CreatedAt time.Time `db:"created_at"`
	}
	if err := db.Table(SubmissionsTable).WhereEq("form_id", formID).WhereNe("status", SubmissionSpam).
		Select("id", "created_at").GetInto(ctx, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := db.Table(SubmissionsTable).WhereEq("id", r.ID).
			Update(ctx, db.Values{"delete_after": deleteAfter(r.CreatedAt.UTC(), days, false, 0)}); err != nil {
			return err
		}
	}
	return nil
}

// PrunedSubmissions is what a prune deleted, by form.
type PrunedSubmissions map[string]int

// PruneSubmissions deletes the submissions past their delete_after (spam
// included, whose delete_after is FormsConfig.SpamRetention after it came),
// with their emails, and records one submission.pruned event per form.
func (s *Store) PruneSubmissions(ctx context.Context, now time.Time) (PrunedSubmissions, error) {
	out := PrunedSubmissions{}
	actor := access.SystemPrincipal("Retention")
	for {
		var rows []struct {
			ID     string `db:"id"`
			FormID string `db:"form_id"`
		}
		if err := db.Table(SubmissionsTable).WhereNotNull("delete_after").WhereLe("delete_after", now.UTC()).
			Select("id", "form_id").OrderBy("delete_after").Limit(500).GetInto(ctx, &rows); err != nil {
			return out, err
		}
		if len(rows) == 0 {
			return out, nil
		}
		byForm := map[string][]string{}
		for _, r := range rows {
			byForm[r.FormID] = append(byForm[r.FormID], r.ID)
		}
		err := db.Transaction(ctx, func(ctx context.Context) error {
			for _, form := range slices.Sorted(maps.Keys(byForm)) {
				ids := byForm[form]
				stubs, err := submissionStubs(ctx, ids)
				if err != nil {
					return err
				}
				files, err := s.removeSubmissions(ctx, ids)
				if err != nil {
					return err
				}
				if err := s.dispatchDeleted(ctx, actor, stubs, "retention"); err != nil {
					return err
				}
				out[form] += len(ids)
				if _, err := audit.Record(ctx, audit.Event{
					Event: AuditSubmissionPruned, Subject: access.SubmissionsOf(form), SubjectID: form,
					Data: map[string]any{"form": form, "title": s.formTitle(ctx, form), "count": len(ids), "ids": ids, "reason": "retention", "files": files},
				}.Actor(actor)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return out, err
		}
		if len(rows) < 500 {
			return out, nil
		}
	}
}

// RecordSubmissionRead records that p listed a form's submissions or
// opened one (submission.listed, submission.viewed), at most once per
// person, form or submission, and hour (ADR 0034, section 12).
func (s *Store) RecordSubmissionRead(ctx context.Context, p access.Principal, event, formID, submissionID string) error {
	if !audit.Ready(ctx, audit.Table) {
		return nil
	}
	subjectID := formID
	if event == AuditSubmissionViewed {
		subjectID = submissionID
	}
	since := s.clock(ctx).Add(-time.Hour).UTC()
	// While viewing as a user, the event is the administrator's.
	actor := audit.ActorFor(ctx, p)
	q := db.Table(audit.Table).WhereEq("event", event).WhereEq("subject_id", subjectID).WhereGe("created_at", since).
		WhereEq("actor_kind", string(actor.Kind))
	if actor.ID != "" {
		q = q.WhereEq("actor_id", actor.ID)
	}
	n, err := q.Count(ctx)
	if err != nil || n > 0 {
		return err
	}
	data := map[string]any{"form": formID, "title": s.formTitle(ctx, formID)}
	if submissionID != "" {
		data["submission"] = submissionID
	}
	_, err = audit.Record(ctx, audit.Event{Event: event, Subject: access.SubmissionsOf(formID), SubjectID: subjectID, Data: data}.Actor(p))
	return err
}

// RecordSubmissionExport records submission.exported, with the filters
// and the count.
func (s *Store) RecordSubmissionExport(ctx context.Context, p access.Principal, formID, format string, filters map[string]any, count int) error {
	_, err := audit.Record(ctx, audit.Event{
		Event: AuditSubmissionExported, Subject: access.SubmissionsOf(formID), SubjectID: formID,
		Data: map[string]any{"form": formID, "title": s.formTitle(ctx, formID), "format": format, "filters": filters, "count": count},
	}.Actor(p))
	return err
}

// WithSpamRetention sets how long submissions kept as spam stay before
// the prune deletes them (FormsConfig.SpamRetention). It defaults to 30
// days.
func WithSpamRetention(d time.Duration) Option {
	return func(s *Store) { s.spamRetention = d }
}

// DefaultSpamRetention is how long spam stays by default.
const DefaultSpamRetention = 30 * 24 * time.Hour

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// cut shortens s to at most n bytes, on a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !strings.HasSuffix(s, string([]rune(s)[len([]rune(s))-1])) {
		s = s[:len(s)-1]
	}
	return strings.ToValidUTF8(s, "")
}

// isUniqueViolation reports whether err is a unique constraint's refusal.
func isUniqueViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate key")
}

// formSubmissionsKey marks a delete of a form that takes its submissions
// with it.
type formSubmissionsKey struct{}

// WithFormSubmissions returns ctx for deleting a form with its
// submissions (ADR 0034, section 1): without it, deleting a form that has
// submissions is refused with their count. The author needs delete on the
// form's submissions too.
func WithFormSubmissions(ctx context.Context) context.Context {
	return context.WithValue(ctx, formSubmissionsKey{}, true)
}

// DeletesFormSubmissions reports whether ctx came from WithFormSubmissions.
func DeletesFormSubmissions(ctx context.Context) bool {
	v, _ := ctx.Value(formSubmissionsKey{}).(bool)
	return v
}
