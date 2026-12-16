package webhooks

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
)

// The statuses of a message.
const (
	Pending   = "pending"
	Delivered = "delivered"
	// FailedStatus is a message whose attempts are used up, or that was
	// not retried (a test, a 410, a refused address): the log row is the
	// dead letter, and Redeliver sends it again.
	FailedStatus = "failed"
)

// Statuses lists them in the order the log offers them.
var Statuses = []string{Pending, Delivered, FailedStatus}

// MaxAttempts is how many attempts a message gets: at once, then after
// each of RetryDelays.
const MaxAttempts = 9

// RetryDelays are the waits after each failed attempt, before jitter:
// about three days in all (ADR 0045, section 5).
var RetryDelays = []time.Duration{
	time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour,
	12 * time.Hour, 24 * time.Hour, 24 * time.Hour,
}

// MaxRetryAfter caps a receiver's Retry-After.
const MaxRetryAfter = 6 * time.Hour

// FailingFor is how long a webhook may go without a successful delivery
// before a message failing for good disables it.
const FailingFor = 72 * time.Hour

// DefaultRetention is how long the delivery log keeps a message.
const DefaultRetention = 30 * 24 * time.Hour

// Message is a row of the delivery log.
type Message struct {
	ID        string `json:"id" db:"id"`
	WebhookID string `json:"webhook_id" db:"webhook_id"`
	EventID   string `json:"event_id" db:"event_id"`
	Type      string `json:"type" db:"type"`
	Subject   string `json:"subject" db:"subject"`
	SubjectID string `json:"subject_id" db:"subject_id"`
	// Body is the exact bytes sent, or nil once dropped.
	Body     *string `json:"-" db:"body"`
	Personal bool    `json:"personal" db:"personal"`
	// ReadsAs is the role the body was rendered as: only a person whose
	// role covers it may see the body or send it again.
	ReadsAs string `json:"reads_as" db:"reads_as"`
	// Withheld says the body was left out because the reader's role does
	// not cover ReadsAs. It is not a column.
	Withheld      bool       `json:"withheld,omitempty" db:"-"`
	Test          bool       `json:"test" db:"test"`
	Status        string     `json:"status" db:"status"`
	Attempts      int        `json:"attempts" db:"attempts"`
	RetryBase     int        `json:"-" db:"retry_base"`
	NextAttemptAt *time.Time `json:"next_attempt_at" db:"next_attempt_at"`
	LastError     string     `json:"last_error" db:"last_error"`
	LastStatus    *int       `json:"last_status" db:"last_status"`
	CreatedAt     time.Time  `json:"created_at" db:"created_at"`
	DeliveredAt   *time.Time `json:"delivered_at" db:"delivered_at"`
	UpdatedAt     time.Time  `json:"updated_at" db:"updated_at"`
	DeleteAfter   time.Time  `json:"-" db:"delete_after"`
}

var messageColumns = []string{"id", "webhook_id", "event_id", "type", "subject", "subject_id", "body", "personal", "reads_as", "test", "status",
	"attempts", "retry_base", "next_attempt_at", "last_error", "last_status", "created_at", "delivered_at", "updated_at", "delete_after"}

func (m *Message) normalize() {
	m.CreatedAt, m.UpdatedAt, m.DeleteAfter = m.CreatedAt.UTC(), m.UpdatedAt.UTC(), m.DeleteAfter.UTC()
	m.NextAttemptAt, m.DeliveredAt = utcPtr(m.NextAttemptAt), utcPtr(m.DeliveredAt)
}

// NewMessage is a message to insert.
type NewMessage struct {
	ID        string
	WebhookID string
	EventID   string
	Type      string
	Subject   string
	SubjectID string
	Body      []byte
	Personal  bool
	// ReadsAs is the role the body was rendered as.
	ReadsAs   string
	Test      bool
	CreatedAt time.Time
	Retention time.Duration
}

// MessageID returns a new message ID: "msg_" and a UUIDv7.
func MessageID() string { return "msg_" + uuid.Must(uuid.NewV7()).String() }

func insertMessage(ctx context.Context, m NewMessage) error {
	now := utc(m.CreatedAt)
	retention := m.Retention
	if retention <= 0 {
		retention = DefaultRetention
	}
	return db.Table(MessagesTable).Insert(ctx, db.Values{
		"id": m.ID, "webhook_id": m.WebhookID, "event_id": m.EventID, "type": m.Type, "subject": m.Subject, "subject_id": m.SubjectID,
		"body": string(m.Body), "personal": m.Personal, "reads_as": m.ReadsAs, "test": m.Test, "status": Pending, "attempts": 0, "retry_base": 0,
		"next_attempt_at": now, "last_error": "", "created_at": now, "updated_at": now, "delete_after": now.Add(retention),
	})
}

// InsertMessage adds one message, outside a fan-out: a test.
func InsertMessage(ctx context.Context, m NewMessage) error { return insertMessage(ctx, m) }

// FindMessage returns one message.
func FindMessage(ctx context.Context, id string) (Message, error) {
	var rows []Message
	if err := db.Table(MessagesTable).Select(messageColumns...).WhereEq("id", id).Limit(1).GetInto(ctx, &rows); err != nil {
		return Message{}, err
	}
	if len(rows) == 0 {
		return Message{}, ErrNotFound
	}
	rows[0].normalize()
	return rows[0], nil
}

// DueWebhooks lists the enabled webhooks with a message due at now.
func DueWebhooks(ctx context.Context, now time.Time) ([]string, error) {
	var rows []struct {
		ID string `db:"webhook_id"`
	}
	if err := db.Table(MessagesTable).Distinct().Select("webhook_id").WhereEq("status", Pending).WhereLe("next_attempt_at", utc(now)).
		WhereIn("webhook_id", db.Table(Table).Select("id").WhereEq("status", Enabled)).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	slices.Sort(out)
	return out, nil
}

// DueMessages returns up to limit of a webhook's messages due at now,
// oldest first.
func DueMessages(ctx context.Context, webhookID string, now time.Time, limit int) ([]Message, error) {
	var rows []Message
	if err := db.Table(MessagesTable).Select(messageColumns...).WhereEq("webhook_id", webhookID).WhereEq("status", Pending).
		WhereLe("next_attempt_at", utc(now)).WhereGroup(func(q *db.Query) *db.Query {
		return q.WhereNull("locked_until").OrWhereLe("locked_until", utc(now))
	}).OrderBy("created_at").OrderBy("id").Limit(limit).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].normalize()
	}
	return rows, nil
}

// Claim takes a message for one attempt, until now+d, and reports whether
// it got it: two runners never send the same attempt.
func Claim(ctx context.Context, id string, now time.Time, d time.Duration) (bool, error) {
	n, err := db.Table(MessagesTable).WhereEq("id", id).WhereGroup(func(q *db.Query) *db.Query {
		return q.WhereNull("locked_until").OrWhereLe("locked_until", utc(now))
	}).Update(ctx, db.Values{"locked_until": utc(now.Add(d))})
	return n == 1, err
}

// Attempt is one try at a message.
type Attempt struct {
	ID         string    `json:"id" db:"id"`
	MessageID  string    `json:"message_id" db:"message_id"`
	Number     int       `json:"number" db:"number"`
	StartedAt  time.Time `json:"started_at" db:"started_at"`
	DurationMS int       `json:"duration_ms" db:"duration_ms"`
	StatusCode *int      `json:"status_code" db:"status_code"`
	// Error is the failure's code, empty for a success.
	Error string `json:"error" db:"error"`
	// Detail adds to the code: a redirect's Location, Retry-After.
	Detail string `json:"detail" db:"detail"`
	// Response is the first 1 KB of the response's body, as text.
	Response *string `json:"response" db:"response"`
}

// Outcome is what an attempt ended in, and what follows.
type Outcome struct {
	// Final says the message will not be tried again.
	Final bool
	// Delivered says it got a 2xx.
	Delivered bool
	// Gone says the receiver answered 410: disable the webhook.
	Gone bool
	// Next is when the next attempt is due, when not Final.
	Next time.Time
}

// Finish records an attempt and moves the message on: delivered, retried
// later, or failed for good. It returns what happens next.
func Finish(ctx context.Context, m Message, r Result, started time.Time, now time.Time) (Outcome, error) {
	number := m.Attempts + 1
	var code *int
	if r.Status != 0 {
		c := r.Status
		code = &c
	}
	var response *string
	if r.Response != "" {
		resp := r.Response
		response = &resp
	}
	out := Outcome{Delivered: r.OK()}
	values := db.Values{"attempts": number, "updated_at": utc(now), "locked_until": nil, "last_error": r.Error, "last_status": code}
	switch {
	case out.Delivered:
		out.Final = true
		values["status"], values["delivered_at"], values["next_attempt_at"] = Delivered, utc(now), nil
		if m.Personal {
			// A visitor's values leave the log once delivered (ADR 0045).
			values["body"] = nil
		}
	default:
		out.Gone = r.Status == 410
		used := number - m.RetryBase
		out.Final = m.Test || out.Gone || r.Error == ErrBlocked || r.Error == ErrTooLarge || used >= MaxAttempts
		if out.Final {
			values["status"], values["next_attempt_at"] = FailedStatus, nil
		} else {
			wait := r.RetryAfter
			if wait <= 0 {
				wait = jitter(RetryDelays[min(used-1, len(RetryDelays)-1)])
			}
			out.Next = utc(now.Add(wait))
			values["next_attempt_at"] = out.Next
		}
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := db.Table(AttemptsTable).Insert(ctx, db.Values{
			"id": uuid.Must(uuid.NewV7()).String(), "message_id": m.ID, "number": number, "started_at": utc(started),
			"duration_ms": int(r.Duration / time.Millisecond), "status_code": code, "error": r.Error, "detail": clip(r.Detail, 500),
			"response": response,
		}); err != nil {
			return err
		}
		_, err := db.Table(MessagesTable).WhereEq("id", m.ID).Update(ctx, values)
		return err
	})
	return out, err
}

// jitter spreads d by up to 10% either way.
func jitter(d time.Duration) time.Duration {
	f := 0.9 + rand.Float64()*0.2 //nolint:gosec // jitter, not a secret
	return time.Duration(float64(d) * f)
}

// Unlock frees a claimed message without an attempt, as when the webhook
// was paused meanwhile.
func Unlock(ctx context.Context, id string) error {
	_, err := db.Table(MessagesTable).WhereEq("id", id).Update(ctx, db.Values{"locked_until": nil})
	return err
}

// Requeue makes a delivered or failed message pending again, due now,
// with the retry schedule started again: Redeliver.
func Requeue(ctx context.Context, id string, now time.Time) (bool, error) {
	var rows []Message
	if err := db.Table(MessagesTable).Select(messageColumns...).WhereEq("id", id).Limit(1).GetInto(ctx, &rows); err != nil || len(rows) == 0 {
		return false, err
	}
	m := rows[0]
	if m.Status == Pending || m.Body == nil {
		return false, nil
	}
	n, err := db.Table(MessagesTable).WhereEq("id", id).WhereNe("status", Pending).Update(ctx, db.Values{
		"status": Pending, "retry_base": m.Attempts, "next_attempt_at": utc(now), "locked_until": nil, "updated_at": utc(now),
	})
	return n == 1, err
}

// FailedBetween lists a webhook's failed messages created in [since,
// until), oldest first, for Redeliver failed since… Only messages rendered
// as one of roles are listed; nil lists every one.
func FailedBetween(ctx context.Context, webhookID string, since, until time.Time, roles []string) ([]string, error) {
	q := db.Table(MessagesTable).Select("id").WhereEq("webhook_id", webhookID).WhereEq("status", FailedStatus).WhereNotNull("body")
	if roles != nil {
		q = q.WhereIn("reads_as", roles)
	}
	if !since.IsZero() {
		q = q.WhereGe("created_at", utc(since))
	}
	if !until.IsZero() {
		q = q.WhereLt("created_at", utc(until))
	}
	var rows []struct {
		ID string `db:"id"`
	}
	if err := q.OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out, nil
}

// DropUnsent drops the bodies of a webhook's messages that were not
// delivered (pending or failed), when its URL or role changes: a body
// rendered for the old receiver, as the old role, never goes to the new
// one. The pending ones fail with no_body and the log keeps the rows. It
// returns how many bodies it dropped.
func DropUnsent(ctx context.Context, webhookID string, now time.Time) (int, error) {
	n, err := db.Table(MessagesTable).WhereEq("webhook_id", webhookID).WhereIn("status", []string{Pending, FailedStatus}).
		WhereNotNull("body").Update(ctx, db.Values{
		"body": nil, "status": FailedStatus, "next_attempt_at": nil, "locked_until": nil,
		"last_error": ErrNoBody, "updated_at": utc(now),
	})
	return int(n), err
}

// DiscardPending deletes a webhook's pending messages, when it is enabled
// again with Discard them, and returns how many went.
func DiscardPending(ctx context.Context, webhookID string) (int, error) {
	ids := db.Table(MessagesTable).Select("id").WhereEq("webhook_id", webhookID).WhereEq("status", Pending)
	if _, err := db.Table(AttemptsTable).WhereIn("message_id", ids).Delete(ctx); err != nil {
		return 0, err
	}
	n, err := db.Table(MessagesTable).WhereEq("webhook_id", webhookID).WhereEq("status", Pending).Delete(ctx)
	return int(n), err
}

// Erase deletes the pending messages about these subjects' items (a
// submission's ID, with subject access.Submissions), with their attempts,
// and drops the bodies of the others that carry personal values: Find a
// person's erasure (ADR 0034, section 7). It runs in the erasure's
// transaction and returns how many messages it deleted.
func Erase(ctx context.Context, subject string, ids []string) (int, error) {
	total := 0
	for chunk := range slices.Chunk(ids, 500) {
		pending := db.Table(MessagesTable).Select("id").WhereEq("subject", subject).WhereIn("subject_id", chunk).WhereEq("status", Pending)
		if _, err := db.Table(AttemptsTable).WhereIn("message_id", pending).Delete(ctx); err != nil {
			return total, err
		}
		n, err := db.Table(MessagesTable).WhereEq("subject", subject).WhereIn("subject_id", chunk).WhereEq("status", Pending).Delete(ctx)
		if err != nil {
			return total, err
		}
		total += int(n)
		if _, err := db.Table(MessagesTable).WhereEq("subject", subject).WhereIn("subject_id", chunk).WhereEq("personal", true).
			WhereNotNull("body").Update(ctx, db.Values{"body": nil}); err != nil {
			return total, err
		}
	}
	return total, nil
}

// --- The log ------------------------------------------------------------------

// Query selects messages of the log.
type Query struct {
	WebhookID    string
	Status       []string
	Type         string
	Since, Until time.Time
	Limit        int
	Offset       int
}

func (q Query) build() *db.Query {
	t := db.Table(MessagesTable)
	if q.WebhookID != "" {
		t = t.WhereEq("webhook_id", q.WebhookID)
	}
	if len(q.Status) > 0 {
		t = t.WhereIn("status", q.Status)
	}
	if q.Type != "" {
		t = t.WhereEq("type", q.Type)
	}
	if !q.Since.IsZero() {
		t = t.WhereGe("created_at", utc(q.Since))
	}
	if !q.Until.IsZero() {
		t = t.WhereLt("created_at", utc(q.Until))
	}
	return t
}

// Page is a page of the log and how many messages the query selects.
type Page struct {
	Items []Message `json:"data"`
	Total int       `json:"total"`
}

// Messages reads the log, newest first.
func Messages(ctx context.Context, q Query) (Page, error) {
	total, err := q.build().Count(ctx)
	if err != nil {
		return Page{}, err
	}
	t := q.build().Select(messageColumns...).OrderByDesc("created_at").OrderByDesc("id")
	if q.Limit > 0 {
		t = t.Limit(q.Limit).Offset(q.Offset)
	}
	var rows []Message
	if err := t.GetInto(ctx, &rows); err != nil {
		return Page{}, err
	}
	for i := range rows {
		rows[i].normalize()
	}
	if rows == nil {
		rows = []Message{}
	}
	return Page{Items: rows, Total: total}, nil
}

// Attempts returns a message's attempts, oldest first.
func Attempts(ctx context.Context, messageID string) ([]Attempt, error) {
	var rows []Attempt
	if err := db.Table(AttemptsTable).WhereEq("message_id", messageID).OrderBy("number").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].StartedAt = rows[i].StartedAt.UTC()
	}
	if rows == nil {
		rows = []Attempt{}
	}
	return rows, nil
}

// Types lists the event types a webhook's log holds, for the filter.
func Types(ctx context.Context, webhookID string) ([]string, error) {
	var rows []struct {
		T string `db:"type"`
	}
	if err := db.Table(MessagesTable).Distinct().Select("type").WhereEq("webhook_id", webhookID).OrderBy("type").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.T)
	}
	return out, nil
}

// Counts are a webhook's messages by status.
type Counts struct {
	Pending int `json:"pending"`
	// Failed counts the messages that failed for good in the last day.
	Failed int `json:"failed"`
}

// CountsOf counts each webhook's pending messages and those failed since.
func CountsOf(ctx context.Context, since time.Time) (map[string]Counts, error) {
	out := map[string]Counts{}
	var rows []struct {
		ID     string `db:"webhook_id"`
		Status string `db:"status"`
		N      int    `db:"n"`
	}
	if err := db.Table(MessagesTable).Select("webhook_id", "status").SelectRaw("count(*) as n").
		WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereEq("status", Pending).OrWhereGroup(func(q *db.Query) *db.Query {
				return q.WhereEq("status", FailedStatus).WhereGe("updated_at", utc(since))
			})
		}).GroupBy("webhook_id", "status").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		c := out[r.ID]
		if r.Status == Pending {
			c.Pending = r.N
		} else {
			c.Failed = r.N
		}
		out[r.ID] = c
	}
	return out, nil
}

// FailedSince counts a webhook's messages that failed for good since t.
func FailedSince(ctx context.Context, webhookID string, t time.Time) (int, error) {
	return db.Table(MessagesTable).WhereEq("webhook_id", webhookID).WhereEq("status", FailedStatus).WhereEq("test", false).
		WhereGe("updated_at", utc(t)).Count(ctx)
}

// Backlog is the pending messages of every webhook: how many, and the
// oldest's creation.
func Backlog(ctx context.Context) (int, time.Time, error) {
	n, err := db.Table(MessagesTable).WhereEq("status", Pending).
		WhereIn("webhook_id", db.Table(Table).Select("id").WhereEq("status", Enabled)).Count(ctx)
	if err != nil || n == 0 {
		return n, time.Time{}, err
	}
	var rows []struct {
		At time.Time `db:"created_at"`
	}
	if err := db.Table(MessagesTable).Select("created_at").WhereEq("status", Pending).
		WhereIn("webhook_id", db.Table(Table).Select("id").WhereEq("status", Enabled)).
		OrderBy("created_at").Limit(1).GetInto(ctx, &rows); err != nil || len(rows) == 0 {
		return n, time.Time{}, err
	}
	return n, rows[0].At.UTC(), nil
}

// Prune deletes the messages past their retention, with their attempts,
// and returns how many went.
func Prune(ctx context.Context, now time.Time) (int, error) {
	total := 0
	for {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(MessagesTable).Select("id").WhereLe("delete_after", utc(now)).Limit(500).GetInto(ctx, &rows); err != nil {
			return total, err
		}
		if len(rows) == 0 {
			return total, nil
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if _, err := db.Table(AttemptsTable).WhereIn("message_id", ids).Delete(ctx); err != nil {
			return total, err
		}
		n, err := db.Table(MessagesTable).WhereIn("id", ids).Delete(ctx)
		total += int(n)
		if err != nil || len(rows) < 500 {
			return total, err
		}
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	for len(string(r)) > n {
		r = r[:len(r)-1]
	}
	return string(r)
}
