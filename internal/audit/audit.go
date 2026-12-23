package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/brand"
)

// Table holds the audit events, and ChangesetTable a row per changeset.
var (
	Table          = brand.Table("audit")
	ChangesetTable = brand.Table("changesets")
)

// The events Pannier records. Names are public API, like the event names
// of ADR 0030: new ones may be added, none is renamed.
const (
	SignedIn     = "auth.signed_in"
	SignInFailed = "auth.sign_in_failed"
	SignedOut    = "auth.signed_out"
	// SignedOutEverywhere is recorded when a user is signed out of every
	// session, by themselves (except_current) or by an administrator (ADR
	// 0038).
	SignedOutEverywhere = "auth.signed_out_everywhere"
	TokenUsed           = "token.used"
	// TokenExpiredUsed is recorded when an expired token is presented, at
	// most once per token an hour (ADR 0031, phase 2).
	TokenExpiredUsed = "token.expired_used"
	SchemaApplied    = "schema.applied"
	BackupCreated    = "backup.created"
	BackupRestored   = "backup.restored"
	MediaPruned      = "media.pruned"
	AccessDenied     = "access.denied"
	Exported         = "audit.exported"
	Pruned           = "audit.pruned"
	// MailTestSent is a test email from the Mail tool or pannier:mail test
	// (ADR 0035), with its outcome, the connection's kind and host and the
	// reply code; never the recipient.
	MailTestSent = "mail.test_sent"

	// Invites and password resets (ADR 0038). None holds a link, a
	// password or, for an unknown address, the address typed.
	InviteSent             = "invite.sent"
	InviteResent           = "invite.resent"
	InviteRevoked          = "invite.revoked"
	InviteAccepted         = "invite.accepted"
	InviteRefused          = "invite.refused"
	PasswordResetRequested = "password.reset_requested"
	PasswordResetLink      = "password.reset_link_created"
	PasswordReset          = "password.reset"
	PasswordResetRefused   = "password.reset_refused"
	LinksPruned            = "accounts.links_pruned"

	// AgentRefused is a tool call refused to an agent (ADR 0039): the
	// tool, the collection and the reason, at most once per token and
	// reason an hour. A burst of refusals is how a confused or injected
	// agent shows itself.
	AgentRefused = "agent.refused"

	// NotificationsPruned is the daily prune of the admin's notifications
	// (ADR 0042), with how many it deleted.
	NotificationsPruned = "notifications.pruned"

	// The webhooks' events (ADR 0045). Changes to webhooks are versions
	// under access.Webhooks; these record what is not a change.
	WebhookSecretRotated = "webhook.secret_rotated"
	WebhookTestSent      = "webhook.test_sent"
	WebhookRedelivered   = "webhook.redelivered"
	WebhookDisabled      = "webhook.disabled"
	WebhookEnabled       = "webhook.enabled"
	WebhooksPruned       = "webhooks.pruned"

	// RecordsTransferred is a transfer of every record a user owns to
	// another user or to nobody (ADR 0043): the subject is the user who
	// owned them; data has the new owner ("" for nobody), how many moved
	// and how many were left, by collection. Each record also gets a
	// version of its own.
	RecordsTransferred = "records.transferred"

	// AccessSimulated is a full-access administrator starting to view the
	// admin as another user, read-only (ADR 0043, "View as"): the subject
	// is the user; data has their name (title) and role.
	AccessSimulated = "access.simulated"

	// DashboardDefaultSaved and DashboardDefaultReset are changes to the
	// site's default dashboard (ADR 0047): data has the widgets of the
	// saved layout. A person's own layout is a preference and is not
	// recorded.
	DashboardDefaultSaved = "dashboard.default_saved"
	DashboardDefaultReset = "dashboard.default_reset"

	// ActionRun is a record action run on a record (ADR 0050, section 3):
	// the subject is the collection and the record; data has the action
	// ("action", its ID, and "label"), the record's title, the message it
	// answered with, and for one that failed or was refused, the reason.
	// The changeset of its writes is the event's changeset.
	ActionRun = "action.run"

	// The submissions' events (ADR 0034, section 12). Submissions are not
	// versioned; what editors do to them is recorded here, with IDs and
	// counts, never an answer or an address. The subject is the form's
	// submissions (access.SubmissionsOf), or access.Submissions for an
	// erasure or an export by person, which span forms.
	SubmissionListed   = "submission.listed"
	SubmissionViewed   = "submission.viewed"
	SubmissionExported = "submission.exported"
	SubmissionUpdated  = "submission.updated"
	SubmissionDeleted  = "submission.deleted"
	SubmissionErased   = "submission.erased"
	SubmissionPruned   = "submission.pruned"
	// SubmissionMailResent is Send again on an email of a submission:
	// data has the form, the submission and the email's kind.
	SubmissionMailResent = "submission.mail_resent"
	// SubmissionFileDownloaded is a file a visitor sent downloaded (ADR
	// 0034, phase 4), once for each download that starts at its first
	// byte: data has the form, the submission, the file's ID and its
	// size, never its name.
	SubmissionFileDownloaded = "submission.file_downloaded"

	// The email log's events (ADR 0035, section 5): its prune, rows
	// deleted by hand (count and IDs) and Send again on a row (its ID and
	// what it was, never an address).
	MailLogPruned  = "mail.log_pruned"
	MailLogDeleted = "mail.log_deleted"
	MailResent     = "mail.resent"

	// MissingPagesRemoved is rows of the log of missing pages removed by
	// hand (ADR 0033): data has the count, never the paths. The subject is
	// the redirects collection.
	MissingPagesRemoved = "missing_pages.removed"

	// StringsConfirmed is a translator confirming that translations of
	// site strings are still current after their source changed (ADR
	// 0046): the subject is the strings' collection and record; data has
	// the locale and the names.
	StringsConfirmed = "strings.confirmed"

	// AI in the editor (ADR 0053). AISettingsChanged names the settings
	// that changed, never the key. AIRefused is a request refused for a
	// limit or a permission: the task and the reason, at most once per
	// person and reason an hour.
	AISettingsChanged = "ai.settings_changed"
	AIRefused         = "ai.refused"

	// The Jobs tool's events (ADR 0050, section 6), under access.Jobs: a
	// failed job pushed back onto its queue, a failed job whose retry did
	// not confirm dismissed, with its retry's claim, once an administrator
	// checked it, a queued job deleted before
	// it ran, a failed workflow run continued, an unfinished one stopped.
	// The subject ID is the job's ID or the run's; data has its name
	// ("name"), the name the admin shows ("title"), and for a job its
	// connection and queue. Never the job's payload or the run's input,
	// which may hold personal data.
	JobRetried           = "job.retried"
	JobDismissed         = "job.dismissed"
	JobCancelled         = "job.cancelled"
	WorkflowRunRetried   = "workflow_run.retried"
	WorkflowRunCancelled = "workflow_run.cancelled"
)

// Events lists the names of the events in pannier_audit.
var Events = []string{
	SignedIn, SignInFailed, SignedOut, SignedOutEverywhere, TokenUsed, TokenExpiredUsed, SchemaApplied,
	BackupCreated, BackupRestored, MediaPruned, AccessDenied, Exported, Pruned, MailTestSent,
	InviteSent, InviteResent, InviteRevoked, InviteAccepted, InviteRefused,
	PasswordResetRequested, PasswordResetLink, PasswordReset, PasswordResetRefused, LinksPruned,
	NotificationsPruned, AgentRefused, RecordsTransferred, AccessSimulated,
	DashboardDefaultSaved, DashboardDefaultReset, ActionRun,
	WebhookSecretRotated, WebhookTestSent, WebhookRedelivered, WebhookDisabled, WebhookEnabled, WebhooksPruned,
	SubmissionListed, SubmissionViewed, SubmissionExported, SubmissionUpdated, SubmissionDeleted, SubmissionErased,
	SubmissionPruned, SubmissionMailResent, SubmissionFileDownloaded,
	MailLogPruned, MailLogDeleted, MailResent, MissingPagesRemoved, StringsConfirmed,
	AISettingsChanged, AIRefused,
	JobRetried, JobDismissed, JobCancelled, WorkflowRunRetried, WorkflowRunCancelled,
}

// Outcome says how an event ended.
type Outcome string

// The outcomes.
const (
	OK     Outcome = "ok"
	Failed Outcome = "failed"
	Denied Outcome = "denied"
)

// Event is one row of pannier_audit.
type Event struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Event     string    `json:"event"`
	Outcome   Outcome   `json:"outcome"`
	// Actor fields say who acted, as on versions. They are empty for a
	// failed sign-in with an email address that belongs to nobody.
	ActorKind access.PrincipalKind `json:"actor_kind"`
	ActorID   string               `json:"actor_id,omitempty"`
	ActorName string               `json:"actor_name"`
	// Subject and SubjectID name what the event is about: a user, a token,
	// a backup file.
	Subject     string `json:"subject,omitempty"`
	SubjectID   string `json:"subject_id,omitempty"`
	ChangesetID string `json:"changeset_id,omitempty"`
	IP          string `json:"ip,omitempty"`
	UserAgent   string `json:"user_agent,omitempty"`
	// Data is small and event-specific. It never holds a password, a
	// token's text or a record's snapshot.
	Data map[string]any `json:"data"`
}

// Actor sets the actor fields from p.
func (e Event) Actor(p access.Principal) Event {
	e.ActorKind, e.ActorID, e.ActorName = p.Kind, p.ID, p.Name
	return e
}

// Record writes e to pannier_audit and to the application log. It fills in
// the ID, the time, the outcome (ok) and, from the origin in ctx, the IP
// address, the user agent and, for a command, the operating-system user and
// host (as data "host"). Record does not need a transaction; called inside
// one, the event is kept only if it commits.
//
// The log line is written even when the table does not exist yet, as
// during the migration that creates it.
func Record(ctx context.Context, e Event) (Event, error) {
	o := originOrSystem(ctx)
	if e.ID == "" {
		e.ID = newID()
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	e.CreatedAt = e.CreatedAt.UTC().Truncate(time.Microsecond)
	if e.Outcome == "" {
		e.Outcome = OK
	}
	if e.IP == "" {
		e.IP = o.IP
	}
	if e.UserAgent == "" {
		e.UserAgent = o.UserAgent
	}
	e.UserAgent = truncate(e.UserAgent, 255)
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	// While an administrator views the admin as a user, what the requests
	// record is the administrator's doing (ADR 0043, phase 4).
	if v, ok := ViewingOf(ctx); ok && e.ActorKind == access.User && e.ActorID == v.ShownID {
		e = e.Actor(v.Real)
		e.Data["viewing_as"], e.Data["viewing_as_id"] = v.ShownName, v.ShownID
	}
	if o.Via != "" {
		if _, ok := e.Data["via"]; !ok {
			e.Data["via"] = string(o.Via)
		}
	}
	if o.Host != "" {
		if _, ok := e.Data["host"]; !ok {
			e.Data["host"] = o.Host
		}
	}
	// The job or workflow the event happened in (ADR 0050, section 6).
	if o.Job != "" {
		if _, ok := e.Data["job"]; !ok {
			e.Data["job"] = o.Job
		}
	}
	if o.JobID != "" {
		if _, ok := e.Data["job_id"]; !ok {
			e.Data["job_id"] = o.JobID
		}
	}
	logEvent(ctx, e)
	if !Ready(ctx, Table) {
		return e, nil
	}
	err := db.Table(Table).Insert(ctx, db.Values{
		"id":           e.ID,
		"created_at":   e.CreatedAt,
		"event":        truncate(e.Event, 60),
		"outcome":      string(e.Outcome),
		"actor_kind":   string(e.ActorKind),
		"actor_id":     nullable(e.ActorID),
		"actor_name":   e.ActorName,
		"subject":      nullable(e.Subject),
		"subject_id":   nullable(e.SubjectID),
		"changeset_id": nullable(e.ChangesetID),
		"ip":           nullable(truncate(e.IP, 45)),
		"user_agent":   nullable(e.UserAgent),
		"data":         db.NewJSON(e.Data),
	})
	if err != nil {
		return e, fmt.Errorf("audit: record %s: %w", e.Event, err)
	}
	return e, nil
}

// logListMax is the longest list a log line writes out.
const logListMax = 5

// logData is an event's data for its log line: a longer list, such as the
// steps of a first pannier:migrate, is its length there, which would else fill
// the terminal. The audit log keeps the whole list.
func logData(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for k, v := range data {
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.Len() > logListMax {
			out[k] = fmt.Sprintf("%d items", rv.Len())
			continue
		}
		out[k] = v
	}
	return out
}

// logEvent writes e to the application log as one structured line.
func logEvent(ctx context.Context, e Event) {
	level := slog.LevelInfo
	if e.Outcome != OK {
		level = slog.LevelWarn
	}
	attrs := []slog.Attr{
		slog.String("event", e.Event),
		slog.String("outcome", string(e.Outcome)),
		slog.String("audit_id", e.ID),
		slog.String("actor_kind", string(e.ActorKind)),
		slog.String("actor_id", e.ActorID),
		slog.String("actor_name", e.ActorName),
	}
	for _, kv := range [][2]string{
		{"subject", e.Subject}, {"subject_id", e.SubjectID}, {"changeset_id", e.ChangesetID},
		{"ip", e.IP}, {"user_agent", e.UserAgent},
	} {
		if kv[1] != "" {
			attrs = append(attrs, slog.String(kv[0], kv[1]))
		}
	}
	if len(e.Data) > 0 {
		attrs = append(attrs, slog.Any("data", logData(e.Data)))
	}
	slog.LogAttrs(ctx, level, "pannier: audit "+e.Event, attrs...)
}

// Query selects events. Zero fields select everything.
type Query struct {
	Since, Until time.Time
	// Events are names or patterns ending in ".*", such as "auth.*".
	Events []string
	// Scoped adds events kept only about some subjects, such as the
	// submission events of the forms a reader may read (ADR 0034).
	Scoped []Scoped
	// ActorKind and ActorID select who acted.
	ActorKind access.PrincipalKind
	ActorID   string
	Subject   string
	SubjectID string
	// FailedOnly keeps events whose outcome is not ok.
	FailedOnly bool
	// Before is the cursor of the last entry already seen.
	Before *Cursor
	// After keeps the entries newer than a cursor instead: the Limit of
	// them nearest to it, still newest first (a page back).
	After *Cursor
	// Limit is how many to return; 0 means 50.
	Limit int
}

// Scoped is a part of a Query: the events named, about these subjects
// only.
type Scoped struct {
	Events   []string
	Subjects []string
}

// List returns the events matching q, newest first.
func List(ctx context.Context, q Query) ([]Event, error) {
	if !Ready(ctx, Table) {
		return nil, nil
	}
	query := q.where(db.Table(Table))
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	var rows []eventRow
	var err error
	if q.After != nil {
		err = query.OrderBy("created_at").OrderBy("id").Limit(limit).GetInto(ctx, &rows)
		slices.Reverse(rows)
	} else {
		err = query.OrderByDesc("created_at").OrderByDesc("id").Limit(limit).GetInto(ctx, &rows)
	}
	if err != nil {
		return nil, fmt.Errorf("audit: list: %w", err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = r.event()
	}
	return out, nil
}

// Count returns how many events q selects, ignoring its Limit, and at
// most upTo when upTo is above zero: counting stops there, so a page of a
// long log is not held up by counting all of it.
func Count(ctx context.Context, q Query, upTo int) (int, error) {
	if !Ready(ctx, Table) {
		return 0, nil
	}
	query := q.where(db.Table(Table))
	if upTo > 0 {
		query = query.Select("id").Limit(upTo)
	}
	n, err := query.Count(ctx)
	if err != nil {
		return 0, fmt.Errorf("audit: count: %w", err)
	}
	return n, nil
}

// where narrows query to the events q selects.
func (q Query) where(query *db.Query) *db.Query {
	if !q.Since.IsZero() {
		query = query.WhereGe("created_at", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		query = query.WhereLt("created_at", q.Until.UTC())
	}
	var scoped []Scoped
	for _, sc := range q.Scoped {
		if len(sc.Events) > 0 && len(sc.Subjects) > 0 {
			scoped = append(scoped, sc)
		}
	}
	if len(q.Events) > 0 || len(scoped) > 0 {
		events := q.Events
		query = query.WhereGroup(func(g *db.Query) *db.Query {
			for _, pattern := range events {
				g = g.OrWhereGroup(func(g *db.Query) *db.Query { return whereEvent(g, pattern) })
			}
			for _, sc := range scoped {
				g = g.OrWhereGroup(func(g *db.Query) *db.Query {
					g = g.WhereGroup(func(g *db.Query) *db.Query {
						for _, pattern := range sc.Events {
							g = g.OrWhereGroup(func(g *db.Query) *db.Query { return whereEvent(g, pattern) })
						}
						return g
					})
					return g.WhereIn("subject", sc.Subjects)
				})
			}
			return g
		})
	}
	if q.ActorKind != "" {
		query = query.WhereEq("actor_kind", string(q.ActorKind))
	}
	if q.ActorID != "" {
		query = query.WhereEq("actor_id", q.ActorID)
	}
	if q.Subject != "" {
		query = query.WhereEq("subject", q.Subject)
	}
	if q.SubjectID != "" {
		query = query.WhereEq("subject_id", q.SubjectID)
	}
	if q.FailedOnly {
		query = query.WhereNe("outcome", string(OK))
	}
	if q.Before != nil {
		query = q.Before.Where(query)
	}
	if q.After != nil {
		query = q.After.WhereNewer(query)
	}
	return query
}

// whereEvent keeps the events named by pattern: a name, or a prefix
// ending in ".*".
func whereEvent(g *db.Query, pattern string) *db.Query {
	if prefix, ok := strings.CutSuffix(pattern, ".*"); ok {
		return g.WhereLike("event", prefix+".%", true)
	}
	return g.WhereEq("event", pattern)
}

// Since returns every event newer than t, oldest first, without a limit. A
// restore saves them before it replaces the database.
func Since(ctx context.Context, t time.Time) ([]Event, error) {
	if !Ready(ctx, Table) {
		return nil, nil
	}
	var rows []eventRow
	if err := db.Table(Table).WhereGe("created_at", t.UTC()).OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, fmt.Errorf("audit: since: %w", err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = r.event()
	}
	return out, nil
}

// Prune deletes the events older than before and clears the IP address
// and user agent of changesets older than before, keeping the changesets
// themselves: versions are never pruned, and still say where each change
// came from. It returns how many events it deleted.
func Prune(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	if Ready(ctx, Table) {
		deleted, err := db.Table(Table).WhereLt("created_at", before.UTC()).Delete(ctx)
		if err != nil {
			return 0, fmt.Errorf("audit: prune events: %w", err)
		}
		n = deleted
	}
	if Ready(ctx, ChangesetTable) {
		_, err := db.Table(ChangesetTable).WhereLt("created_at", before.UTC()).
			WhereGroup(func(g *db.Query) *db.Query {
				return g.WhereNotNull("ip").OrWhereGroup(func(g *db.Query) *db.Query { return g.WhereNotNull("user_agent") })
			}).
			Update(ctx, db.Values{"ip": nil, "user_agent": nil})
		if err != nil {
			return 0, fmt.Errorf("audit: prune changesets: %w", err)
		}
	}
	return n, nil
}

// LastTokenUse returns when token was last recorded as used from ip, or
// the zero time.
func LastTokenUse(ctx context.Context, tokenID, ip string) (time.Time, error) {
	return lastTokenEvent(ctx, tokenID, ip, OK)
}

// LastTokenDenial returns when token was last recorded as refused from ip,
// as when its user is deactivated (ADR 0038), or the zero time. Refusals
// are coalesced apart from successful uses, so a refusal is recorded even
// when the token worked within the hour.
func LastTokenDenial(ctx context.Context, tokenID, ip string) (time.Time, error) {
	return lastTokenEvent(ctx, tokenID, ip, Denied)
}

func lastTokenEvent(ctx context.Context, tokenID, ip string, outcome Outcome) (time.Time, error) {
	if !Ready(ctx, Table) {
		return time.Time{}, nil
	}
	q := db.Table(Table).WhereEq("event", TokenUsed).WhereEq("subject_id", tokenID).WhereEq("outcome", string(outcome))
	if ip == "" {
		q = q.WhereNull("ip")
	} else {
		q = q.WhereEq("ip", ip)
	}
	var rows []struct {
		CreatedAt time.Time `db:"created_at"`
	}
	if err := q.Select("created_at").OrderByDesc("created_at").Limit(1).GetInto(ctx, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) == 0 {
		return time.Time{}, nil
	}
	return rows[0].CreatedAt, nil
}

type eventRow struct {
	ID          string
	CreatedAt   time.Time
	Event       string
	Outcome     string
	ActorKind   string
	ActorID     *string
	ActorName   string
	Subject     *string
	SubjectID   *string
	ChangesetID *string
	IP          *string
	UserAgent   *string
	Data        db.JSON[map[string]any]
}

func (r eventRow) event() Event {
	e := Event{
		ID: r.ID, CreatedAt: r.CreatedAt.UTC(), Event: r.Event, Outcome: Outcome(r.Outcome),
		ActorKind: access.PrincipalKind(r.ActorKind), ActorName: r.ActorName,
		ActorID: deref(r.ActorID), Subject: deref(r.Subject), SubjectID: deref(r.SubjectID),
		ChangesetID: deref(r.ChangesetID), IP: deref(r.IP), UserAgent: deref(r.UserAgent),
		Data: r.Data.V,
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	if e.Subject == access.Jobs {
		// The first build of the Jobs tool kept a failed retry's error text
		// as "reason", which can quote a recipient or a signed address. It
		// never left a pre-release build, but an event it wrote is read
		// without it.
		delete(e.Data, "reason")
	}
	return e
}

// Cursor is a place in the merged feed of versions and events: the time
// and ID of the last entry seen. Entries are ordered by (created_at, id),
// newest first.
type Cursor struct {
	At time.Time
	ID string
}

// Where narrows q to the rows after c, newest first.
func (c Cursor) Where(q *db.Query) *db.Query {
	at := c.At.UTC()
	return q.WhereGroup(func(g *db.Query) *db.Query {
		return g.WhereLt("created_at", at).OrWhereGroup(func(g *db.Query) *db.Query {
			return g.WhereEq("created_at", at).WhereLt("id", c.ID)
		})
	})
}

// WhereNewer narrows q to the rows before c, newest first: the newer ones.
func (c Cursor) WhereNewer(q *db.Query) *db.Query {
	at := c.At.UTC()
	return q.WhereGroup(func(g *db.Query) *db.Query {
		return g.WhereGt("created_at", at).OrWhereGroup(func(g *db.Query) *db.Query {
			return g.WhereEq("created_at", at).WhereGt("id", c.ID)
		})
	})
}

// String encodes c for a URL.
func (c Cursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(c.At.UnixMicro(), 10) + "." + c.ID))
}

// After reports whether the entry at (at, id) comes after c, newest first:
// whether it is older.
func (c Cursor) After(at time.Time, id string) bool {
	return at.Before(c.At) || (at.Equal(c.At) && id < c.ID)
}

// ErrBadCursor is returned for a cursor Pannier did not write.
var ErrBadCursor = errors.New("audit: the cursor is not one Pannier returned")

// ParseCursor decodes a cursor written by Cursor.String.
func ParseCursor(s string) (Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, ErrBadCursor
	}
	micros, id, ok := strings.Cut(string(raw), ".")
	n, err := strconv.ParseInt(micros, 10, 64)
	if !ok || err != nil || id == "" {
		return Cursor{}, ErrBadCursor
	}
	if _, err := uuid.Parse(id); err != nil {
		return Cursor{}, ErrBadCursor
	}
	return Cursor{At: time.UnixMicro(n).UTC(), ID: id}, nil
}

// ready caches, per database connection, the tables known to exist, so a
// write checks the catalog only until its table has been created. Pannier's
// own migrations append versions before the migration that creates the
// changesets table has run, and tests of single packages create only the
// tables they need.
var ready sync.Map // *db.DB -> *sync.Map (table -> true)

// Ready reports whether table exists, asking the database until it does.
func Ready(ctx context.Context, table string) bool {
	conn := db.From(ctx)
	tables, _ := ready.LoadOrStore(conn, &sync.Map{})
	if _, ok := tables.(*sync.Map).Load(table); ok {
		return true
	}
	has, err := schema.HasTable(ctx, table)
	if err != nil || !has {
		return false
	}
	tables.(*sync.Map).Store(table, true)
	return true
}

// Forget clears what Ready knows about ctx's connection. A restore calls
// it after replacing the database, which may lack the tables.
func Forget(ctx context.Context) {
	ready.Delete(db.From(ctx))
}

func newID() string { return uuid.Must(uuid.NewV7()).String() }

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

// LastEvent returns when event was last recorded about subjectID, or the
// zero time. Token expiry uses it to record an expired token's use at most
// once an hour (ADR 0031).
func LastEvent(ctx context.Context, event, subjectID string) (time.Time, error) {
	if !Ready(ctx, Table) {
		return time.Time{}, nil
	}
	var rows []struct {
		CreatedAt time.Time `db:"created_at"`
	}
	q := db.Table(Table).WhereEq("event", event).WhereEq("subject_id", subjectID)
	if err := q.Select("created_at").OrderByDesc("created_at").Limit(1).GetInto(ctx, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) == 0 {
		return time.Time{}, nil
	}
	return rows[0].CreatedAt, nil
}
