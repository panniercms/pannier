// Package jobs reads and acts on Laravel Go's background work for the
// admin's Jobs tool (ADR 0050, section 6; docs/ideas.md #34): the jobs
// waiting on its database queue, the jobs that failed for good, and its
// workflow runs. It shows what Laravel Go stores: the jobs table of the
// default queue connection when it is a database queue, the failed jobs
// table (which the workers of every connection fill; a job that fails on
// the sync connection returns its error to the code that dispatched it
// instead) and the workflow tables. Of its own it keeps only the claims of
// retries that have not settled (ClaimsTable). A job that finished leaves
// no row behind; the worker's log has it.
//
// What a job carries (its payload) and what a run was started with may
// hold personal data, so nothing here reads more of them than the job's
// name, its ID and how it was queued. Nor is an error's text shown: a mail
// server's reply can quote a recipient, and an HTTP error a signed
// address. The tool shows the error's kind (Problem) and a reference that
// the server log carries with the whole message.
//
// Retry, Dismiss and Cancel record the audit events audit.JobRetried,
// audit.JobDismissed, audit.JobCancelled, audit.WorkflowRunRetried and
// audit.WorkflowRunCancelled under access.Jobs. The caller checks the
// permission (update on access.Jobs) first.
package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	lschema "go.laravel.com/schema"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// Limit is how many rows of each list the tool shows: the oldest queued
// jobs, the newest failures and runs.
const Limit = 50

// AdvanceJob is the name of the job that moves a workflow run on, which
// Laravel Go queues for every step and wake-up. It is the run's to cancel.
const AdvanceJob = "laravel.workflow.advance"

// The states of a queued job.
const (
	// Ready waits for a worker.
	Ready = "ready"
	// Delayed waits until AvailableAt.
	Delayed = "delayed"
	// Running is taken by a worker now: its reservation is younger than
	// queue.Lease, which a worker renews while the job runs.
	Running = "running"
	// Stalled was taken by a worker that stopped without finishing it:
	// its reservation lapsed, and the next worker takes it again.
	Stalled = "stalled"
)

// Problem is what the tool shows of an error: its kind, and a reference
// the server log carries with the whole message. A failed job's reference
// is the end of its ID, which every line the worker logged about it
// carries ("job_id"); a run's the end of the run's ID ("workflow_run").
type Problem struct {
	// Kind is one of the Kind constants.
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// The kinds of Problem.
const (
	// KindError is an error the job or step returned.
	KindError = "error"
	// KindTimeout is a job that ran longer than its timeout.
	KindTimeout = "timeout"
	// KindPanic is a job that panicked.
	KindPanic = "panic"
	// KindTries is a job that used up its tries or its time to retry.
	KindTries = "tries"
	// KindUnknown is a job the application cannot read: renamed,
	// removed, or queued by a newer release.
	KindUnknown = "unknown"
	// KindLock is a unique job another dispatch of which holds its lock.
	KindLock = "lock"
	// KindDispatch is a job that could not be queued again: its queue's
	// server did not take it.
	KindDispatch = "dispatch"
	// KindStep is a process whose step failed.
	KindStep = "step"
)

// Queued is a job on the default connection's database queue.
type Queued struct {
	// Row is the job's row in the connection's table, which Cancel takes
	// with ID.
	Row int64 `json:"row"`
	// ID is the job's ID, as the failed jobs and the audit log name it,
	// and Ref its end, which tells two jobs of one name apart.
	ID         string `json:"id"`
	Ref        string `json:"ref"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Connection string `json:"connection"`
	Queue      string `json:"queue"`
	// Attempts is how many times a worker has taken it.
	Attempts    int        `json:"attempts"`
	State       string     `json:"state"`
	AvailableAt time.Time  `json:"availableAt"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReservedAt  *time.Time `json:"reservedAt"`
	// Workflow marks the job that moves a workflow run on.
	Workflow bool `json:"workflow"`
	// Kept, when set, is why Cancel refuses the job; Why says it in the
	// admin's language, which the admin fills in.
	Kept *i18n.Message `json:"-"`
	Why  string        `json:"why"`
}

// Failed is a job that failed for good.
type Failed struct {
	// Row is the failure's row in the failed jobs table, which Retry and
	// Dismiss take with ID: a job that fails again is a new row.
	Row        int64     `json:"row"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Title      string    `json:"title"`
	Connection string    `json:"connection"`
	Queue      string    `json:"queue"`
	Problem    Problem   `json:"problem"`
	FailedAt   time.Time `json:"failedAt"`
	// Retryable says Retry may push it back: no retry of it has begun, its
	// connection is still one of the application's and keeps or runs jobs,
	// and its table can keep a claim (tableKept). Otherwise Kept says why
	// (Why in the admin's language), or Claim says how its retry went.
	Retryable bool          `json:"retryable"`
	Kept      *i18n.Message `json:"-"`
	Why       string        `json:"why"`
	// Claim is a retry of it that has not settled (Retry), or nil.
	// Dismissable says Dismiss may take it off the list: its retry is
	// uncertain.
	Claim       *Claim `json:"claim"`
	Dismissable bool   `json:"dismissable"`
	// Workflow marks the job that moved a workflow run on.
	Workflow bool `json:"workflow"`
}

// Run is a workflow run.
type Run struct {
	ID string `json:"id"`
	// Ref is the end of ID, which tells two runs of one workflow apart.
	Ref      string `json:"ref"`
	Workflow string `json:"workflow"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	// Problem is a failed run's.
	Problem    *Problem   `json:"problem"`
	WakeAt     *time.Time `json:"wakeAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	// Waits are the signals the run waits for, by their tokens.
	Waits []string `json:"waits"`
}

// Overview is what the Jobs tool shows.
type Overview struct {
	// Connection is the default queue connection, and Driver its driver:
	// database, redis, sqs, cloud, sync, discard, or one of the
	// application's own.
	Connection string `json:"connection"`
	Driver     string `json:"driver"`
	// Listed says the default connection's jobs are listed: it is a
	// database queue whose table exists. Only its jobs are listed, and
	// only they can be cancelled.
	Listed      bool     `json:"listed"`
	Queued      []Queued `json:"queued"`
	QueuedTotal int      `json:"queuedTotal"`
	// FailedKept says failed jobs are kept in a table, which exists.
	FailedKept  bool     `json:"failedKept"`
	Failed      []Failed `json:"failed"`
	FailedTotal int      `json:"failedTotal"`
	// Workflows says the application lists workflows and their tables
	// exist.
	Workflows bool  `json:"workflows"`
	Runs      []Run `json:"runs"`
}

// Options are what the overview reads.
type Options struct {
	// Workflows says the application lists workflows.
	Workflows bool
	// Runs selects the runs by status: "" for every run, "unfinished" for
	// pending, running and waiting ones, or a status.
	Runs string
}

// ErrNotFound is a job or run that is not there any more.
var ErrNotFound = store.ErrNotFound

// Refused is an action the job or run is not in a state for, with why.
type Refused struct{ Message i18n.Message }

func (e *Refused) Error() string { return i18n.English(e.Message) }

// protected are the jobs Cancel refuses by name, with why.
var protected = map[string]i18n.Message{}

// Protect makes Cancel refuse the job name, saying why: a job whose state
// elsewhere a cancel would leave wrong, such as a submission's email that
// would stay marked as queued. Call it when the program starts, before
// the tool is used.
func Protect(name string, why i18n.Message) { protected[name] = why }

// Read returns the overview.
func Read(ctx context.Context, o Options) (Overview, error) {
	cfg := config.From(ctx).Queue
	out := Overview{Connection: cfg.Default, Driver: cfg.Connections[cfg.Default].Driver,
		Queued: []Queued{}, Failed: []Failed{}, Runs: []Run{}}
	if c, ok := listedConnection(cfg, cfg.Default); ok {
		ok, err := hasTable(ctx, c.Connection, queueTable(c))
		if err != nil {
			return out, err
		}
		if ok {
			out.Listed = true
			if out.Queued, out.QueuedTotal, err = queued(ctx, cfg.Default, c); err != nil {
				return out, err
			}
		}
	}
	if !cfg.Failed.Discard {
		ok, err := hasTable(ctx, cfg.Failed.Connection, failedTable(cfg))
		if err != nil {
			return out, err
		}
		if ok {
			out.FailedKept = true
			if out.Failed, out.FailedTotal, err = failed(ctx, cfg); err != nil {
				return out, err
			}
		}
	}
	if o.Workflows {
		// The database store needs its tables; another store (memory in
		// tests, or the application's own) keeps runs itself.
		ok := true
		if _, database := workflow.From(ctx).Store().(*workflow.DatabaseStore); database {
			var err error
			if ok, err = hasTable(ctx, config.From(ctx).Workflow.Connection, "workflow_runs"); err != nil {
				return out, err
			}
		}
		if ok {
			out.Workflows = true
			var err error
			if out.Runs, err = runs(ctx, o.Runs); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// listedConnection returns the queue connection name when the tool lists
// and cancels its jobs: the default connection, when it is a database
// queue. Listing and Cancel use it both, so Cancel never reaches a job the
// tool does not show.
func listedConnection(cfg config.Queue, name string) (config.QueueConnection, bool) {
	c, ok := cfg.Connections[name]
	return c, ok && name == cfg.Default && c.Driver == "database"
}

// Title is a job's or a workflow's name as the admin shows it: without
// its package path, as Laravel Go's worker prints it, such as
// "content.SendConfirmation" for ".../starters/fernhallow/content.SendConfirmation".
func Title(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		return name[i+1:]
	}
	return name
}

// Ref is the reference the admin shows for the job or run id: its last
// eight letters and digits, the random end of Laravel Go's IDs, which a
// search of the server log finds.
func Ref(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

func queueTable(c config.QueueConnection) string { return cmp.Or(c.Table, "jobs") }

func failedTable(cfg config.Queue) string { return cmp.Or(cfg.Failed.Table, "failed_jobs") }

// on returns ctx on the named database connection, "" for the default.
func on(ctx context.Context, connection string) context.Context {
	if connection == "" {
		return ctx
	}
	return db.Connection(ctx, connection)
}

func hasTable(ctx context.Context, connection, table string) (ok bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			ok, err = false, fmt.Errorf("jobs: the database connection %q: %v", connection, p)
		}
	}()
	return lschema.HasTable(on(ctx, connection), table)
}

// payloadHead is what the tool reads of a job's payload: its name and ID,
// and how it was queued, never its data.
type payloadHead struct {
	ID     string          `json:"id"`
	Job    string          `json:"job"`
	Unique json.RawMessage `json:"unique"`
	Batch  string          `json:"batch"`
	// Debounce is set while a later dispatch may still replace the job.
	Debounce string `json:"debounce_id"`
}

// payloadVersion is the version of Laravel Go's payload format the tool
// reads (queue/payload.go).
const payloadVersion = 1

// payloadKeys are the keys of that format. A payload with another key is
// of a format the tool does not know, which may keep a lock or a batch
// where it does not look: Cancel refuses it, as Laravel Go's worker
// refuses a version it cannot read.
var payloadKeys = map[string]bool{"version": true, "id": true, "job": true, "data": true, "dispatched_at": true,
	"debounce_id": true, "unique": true, "chain": true, "batch": true, "group": true, "deduplication_id": true,
	"trace": true, "context": true, "hidden_context": true}

// head reads the head of payload, and false when it cannot be read: it is
// not JSON, lacks the job's name or ID, or is of a format the tool does not
// know.
func head(payload string) (payloadHead, bool) {
	var h payloadHead
	if err := json.Unmarshal([]byte(payload), &h); err != nil {
		return payloadHead{}, false
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &keys); err != nil {
		return h, false
	}
	var version int
	if err := json.Unmarshal(keys["version"], &version); err != nil || version != payloadVersion {
		return h, false
	}
	for k := range keys {
		if !payloadKeys[k] {
			return h, false
		}
	}
	return h, h.ID != "" && h.Job != ""
}

// kept returns why Cancel refuses the job, or nil. Each of these leaves
// state elsewhere that the delete would not settle: a unique job's lock
// (held for as long as a hundred years), a batch that would never finish,
// a debounce a later dispatch counts on, a process that would lose its
// step, or what a job the application protects stands for.
func kept(h payloadHead, readable bool) *i18n.Message {
	var m i18n.Message
	switch _, isProtected := protected[h.Job]; {
	case !readable:
		m = i18n.M("server.jobs.keptUnreadable")
	case h.Job == AdvanceJob:
		m = i18n.M("server.jobs.cancelAdvance")
	case isProtected:
		m = protected[h.Job]
	case len(h.Unique) > 0 && string(h.Unique) != "null":
		m = i18n.M("server.jobs.keptUnique")
	case h.Batch != "":
		m = i18n.M("server.jobs.keptBatch")
	case h.Debounce != "":
		m = i18n.M("server.jobs.keptDebounce")
	default:
		return nil
	}
	return &m
}

type queuedRow struct {
	ID          int64      `db:"id"`
	Queue       string     `db:"queue"`
	Payload     string     `db:"payload"`
	Attempts    int        `db:"attempts"`
	ReservedAt  *time.Time `db:"reserved_at"`
	AvailableAt time.Time  `db:"available_at"`
	CreatedAt   time.Time  `db:"created_at"`
}

var queuedColumns = []string{"id", "queue", "payload", "attempts", "reserved_at", "available_at", "created_at"}

// job returns the row as the tool shows it, at now.
func (r queuedRow) job(connection string, now time.Time) Queued {
	h, readable := head(r.Payload)
	q := Queued{Row: r.ID, ID: h.ID, Ref: Ref(h.ID), Name: h.Job, Title: Title(h.Job), Connection: connection, Queue: r.Queue,
		Attempts: r.Attempts, State: Ready, AvailableAt: r.AvailableAt.UTC(), CreatedAt: r.CreatedAt.UTC(),
		Workflow: h.Job == AdvanceJob, Kept: kept(h, readable)}
	switch {
	case r.ReservedAt != nil:
		at := r.ReservedAt.UTC()
		q.ReservedAt = &at
		// As Laravel Go's database queue: a reservation older than the
		// lease is a worker's that stopped, and is taken again.
		q.State = Running
		if !at.After(now.Add(-queue.Lease)) {
			q.State = Stalled
		}
	case r.AvailableAt.After(now):
		q.State = Delayed
	}
	return q
}

// queued reads the connection's oldest jobs, in the order they were
// queued: a worker takes the due ones of each queue it serves in this
// order, the queues in the order it was given them.
func queued(ctx context.Context, name string, c config.QueueConnection) ([]Queued, int, error) {
	ctx = on(ctx, c.Connection)
	table := queueTable(c)
	total, err := db.Table(table).Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	var rows []queuedRow
	if err := db.Table(table).Select(queuedColumns...).OrderBy("id").Limit(Limit).GetInto(ctx, &rows); err != nil {
		return nil, 0, err
	}
	now := date.Now(ctx)
	out := make([]Queued, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.job(name, now))
	}
	return out, total, nil
}

type failedRow struct {
	Row        int64     `db:"id"`
	JobID      string    `db:"job_id"`
	Connection string    `db:"connection"`
	Queue      string    `db:"queue"`
	Payload    string    `db:"payload"`
	Error      string    `db:"error"`
	FailedAt   time.Time `db:"failed_at"`
}

var failedColumns = []string{"id", "job_id", "connection", "queue", "payload", "error", "failed_at"}

// failed returns the row as the tool shows it, with its claim c (or nil),
// at now. table is why Retry refuses every failure (tableKept), or nil.
func (r failedRow) failed(ctx context.Context, q *queue.Queue, c *claimRow, table *i18n.Message, now time.Time) Failed {
	h, _ := head(r.Payload)
	f := Failed{Row: r.Row, ID: r.JobID, Name: h.Job, Title: Title(h.Job), Connection: r.Connection, Queue: r.Queue,
		Problem: Problem{Kind: storedKind(r.Error), Ref: Ref(r.JobID)}, FailedAt: r.FailedAt.UTC(), Workflow: h.Job == AdvanceJob}
	if c != nil && c.FailedID == r.Row && c.JobID == r.JobID {
		f.Claim = c.claim(now)
		f.Dismissable = f.Claim.State == ClaimUncertain
		return f
	}
	f.Kept = retryKept(ctx, q, r.Connection, table)
	f.Retryable = f.Kept == nil
	return f
}

// failed reads the newest failed jobs, with their retries' claims.
func failed(ctx context.Context, cfg config.Queue) ([]Failed, int, error) {
	fctx := on(ctx, cfg.Failed.Connection)
	table := failedTable(cfg)
	total, err := db.Table(table).Count(fctx)
	if err != nil {
		return nil, 0, err
	}
	var rows []failedRow
	if err := db.Table(table).Select(failedColumns...).OrderByDesc("id").Limit(Limit).GetInto(fctx, &rows); err != nil {
		return nil, 0, err
	}
	claims, err := claimsOf(ctx, rows)
	if err != nil {
		return nil, 0, err
	}
	blocked, err := tableKept(fctx, config.From(ctx))
	if err != nil {
		return nil, 0, err
	}
	out := make([]Failed, 0, len(rows))
	q := queue.From(ctx)
	now := date.Now(ctx).UTC()
	for _, r := range rows {
		var c *claimRow
		if claim, ok := claims[claimKey{r.Row, r.JobID}]; ok {
			c = &claim
		}
		out = append(out, r.failed(ctx, q, c, blocked, now))
	}
	return out, total, nil
}

// storedKind classifies the text of a stored error by the words of Laravel
// Go's own errors; anything else is the job's own error.
func storedKind(text string) string {
	switch {
	case strings.Contains(text, "ran longer than its"):
		return KindTimeout
	case strings.Contains(text, "the job panicked"):
		return KindPanic
	case strings.Contains(text, "attempted more than its"), strings.Contains(text, "run past its RetryFor"),
		strings.Contains(text, "MaxErrors"):
		return KindTries
	case strings.HasPrefix(text, "queue: no job type is named"), strings.Contains(text, "queued job couldn't be read"),
		strings.Contains(text, "which this application can't read"):
		return KindUnknown
	}
	return KindError
}

// kindOf classifies err, an error Retry received: by its type, as far as
// Laravel Go exports it, else by its stored kind.
func kindOf(err error) string {
	if _, ok := errors.AsType[*queue.TimeoutError](err); ok {
		return KindTimeout
	}
	if _, ok := errors.AsType[*queue.PanicError](err); ok {
		return KindPanic
	}
	if _, ok := errors.AsType[*queue.UnknownJobError](err); ok {
		return KindUnknown
	}
	if strings.Contains(err.Error(), "holds its unique lock") {
		return KindLock
	}
	return storedKind(err.Error())
}

// Unfinished selects the runs that have not ended.
const Unfinished = "unfinished"

// unfinished are the statuses of a run that has not ended.
var unfinished = []workflow.Status{workflow.Pending, workflow.Running, workflow.Waiting}

// newestRuns returns the newest Limit runs of list, newest first, as the
// store lists them, each once: a run that moved from one unfinished status
// to the next between the reads of each is in both, and the later read,
// later in list, has its newer status.
func newestRuns(list []workflow.RunSummary) []workflow.RunSummary {
	seen := map[workflow.RunID]bool{}
	var once []workflow.RunSummary
	for _, r := range slices.Backward(list) {
		if !seen[r.ID] {
			seen[r.ID] = true
			once = append(once, r)
		}
	}
	list = once
	slices.SortStableFunc(list, func(a, b workflow.RunSummary) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(string(b.ID), string(a.ID))
	})
	return list[:min(len(list), Limit)]
}

// runs reads the newest workflow runs, with the problem of each failed one
// and what each waiting one waits for. Unfinished reads the newest of each
// unfinished status, so a run that waits for weeks is listed however many
// runs ended since.
func runs(ctx context.Context, status string) ([]Run, error) {
	var list []workflow.RunSummary
	switch status {
	case "":
		var err error
		if list, err = workflow.Runs(ctx, workflow.Filter{Limit: Limit}); err != nil {
			return nil, err
		}
	case Unfinished:
		for _, s := range unfinished {
			some, err := workflow.Runs(ctx, workflow.Filter{Status: s, Limit: Limit})
			if err != nil {
				return nil, err
			}
			list = append(list, some...)
		}
		list = newestRuns(list)
	default:
		s, err := workflow.ParseStatus(status)
		if err != nil {
			return nil, &Refused{Message: i18n.M("server.jobs.unknownStatus")}
		}
		if list, err = workflow.Runs(ctx, workflow.Filter{Status: s, Limit: Limit}); err != nil {
			return nil, err
		}
	}
	out := make([]Run, 0, len(list))
	for _, r := range list {
		run := Run{ID: string(r.ID), Ref: Ref(string(r.ID)), Workflow: r.Workflow, Title: Title(r.Workflow), Status: string(r.Status),
			CreatedAt: r.CreatedAt.UTC(), Waits: []string{}}
		if !r.WakeAt.IsZero() {
			at := r.WakeAt.UTC()
			run.WakeAt = &at
		}
		if !r.FinishedAt.IsZero() {
			at := r.FinishedAt.UTC()
			run.FinishedAt = &at
		}
		if r.Status == workflow.Failed {
			run.Problem = &Problem{Kind: KindStep, Ref: Ref(string(r.ID))}
		}
		if r.Status == workflow.Waiting {
			info, found, err := workflow.Find(ctx, r.ID)
			if err != nil {
				return nil, err
			}
			if found {
				run.Waits = append(run.Waits, info.WaitingFor()...)
			}
		}
		out = append(out, run)
	}
	return out, nil
}

// --- Acting ---------------------------------------------------------------

// record writes one of the tool's events. A failure is recorded by its
// Problem, never its text.
func record(ctx context.Context, p access.Principal, event, id string, data map[string]any, problem *Problem) error {
	e := audit.Event{Event: event, Subject: access.Jobs, SubjectID: id, Data: data}.Actor(p)
	if problem != nil {
		e.Outcome = audit.Failed
		e.Data["error_kind"] = problem.Kind
		e.Data["error_ref"] = problem.Ref
	}
	_, err := audit.Record(ctx, e)
	return err
}

// report logs err in full with ref, the reference the admin shows, and
// returns the Problem the admin and the audit log get instead.
func report(ctx context.Context, msg string, err error, kind, ref string, attrs ...any) Problem {
	attrs = append([]any{"ref", ref, "error", err.Error()}, attrs...)
	slog.ErrorContext(ctx, "pannier: "+msg, attrs...)
	return Problem{Kind: kind, Ref: ref}
}

// newRef returns a reference for an error that has no ID of its own.
func newRef() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// UnrecordedError is an action that was done, which the audit log could
// not record. The server log has why.
type UnrecordedError struct{ Err error }

func (e *UnrecordedError) Error() string { return "jobs: the audit log: " + e.Err.Error() }
func (e *UnrecordedError) Unwrap() error { return e.Err }

// Cancel deletes the queued job id, in row of the database connection,
// before a worker takes it. Only the default connection's jobs, which the
// tool lists, can be cancelled, and only while row still holds the job id.
// A job a worker holds (or held, and stopped) is refused, and so is a job
// whose state elsewhere the delete would leave wrong (kept): a workflow's
// advance job, which its run's Cancel stops, a unique, batched or
// debounced job, one the application protects, and one whose payload
// cannot be read.
func Cancel(ctx context.Context, p access.Principal, connection string, row int64, id string) (Queued, error) {
	cfg := config.From(ctx).Queue
	c, ok := listedConnection(cfg, connection)
	if !ok {
		return Queued{}, ErrNotFound
	}
	table := queueTable(c)
	var job Queued
	err := db.Transaction(on(ctx, c.Connection), func(tx context.Context) error {
		var rows []queuedRow
		if err := db.Table(table).Select(queuedColumns...).WhereEq("id", row).Limit(1).GetInto(tx, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrNotFound
		}
		r := rows[0]
		job = r.job(connection, date.Now(tx))
		if job.ID != id {
			// The row holds another job than the one asked about, or one
			// whose ID cannot be read.
			return ErrNotFound
		}
		if job.Kept != nil {
			return &Refused{Message: *job.Kept}
		}
		// Only while no worker holds it: the attempts and the reservation
		// are those just read.
		n, err := db.Table(table).WhereEq("id", row).WhereNull("reserved_at").WhereEq("attempts", r.Attempts).Delete(tx)
		if err != nil {
			return err
		}
		if n == 0 {
			if job.State == Stalled {
				return &Refused{Message: i18n.M("server.jobs.stalled")}
			}
			job.State = Running
			return &Refused{Message: i18n.M("server.jobs.running")}
		}
		if c.Connection != "" {
			return nil // recorded below, on the default connection
		}
		return record(tx, p, audit.JobCancelled, job.ID, cancelData(job), nil)
	})
	if err == nil && c.Connection != "" {
		// The queue is on another database (DB_QUEUE_CONNECTION): the audit
		// log is not, so the event follows the delete's commit.
		if err = record(ctx, p, audit.JobCancelled, job.ID, cancelData(job), nil); err != nil {
			report(ctx, "the audit log could not record a cancel", err, KindError, newRef(), "job_id", job.ID)
			err = &UnrecordedError{Err: err}
		}
	}
	return job, err
}

func cancelData(job Queued) map[string]any {
	return map[string]any{"name": job.Name, "title": job.Title, "connection": job.Connection, "queue": job.Queue}
}

// RetryRun continues the failed run id from the step that failed, as
// workflow:retry does. A run whose data was deleted when it ended cannot
// be retried.
func RetryRun(ctx context.Context, p access.Principal, id string) (Run, error) {
	run, err := findRun(ctx, id)
	if err != nil {
		return run, err
	}
	if run.Status != string(workflow.Failed) {
		return run, &Refused{Message: i18n.M("server.jobs.runNotFailed")}
	}
	rec, found, err := workflow.From(ctx).Store().Find(ctx, workflow.RunID(id))
	if err != nil {
		return run, err
	}
	if !found {
		return run, ErrNotFound
	}
	if kept := runKept(ctx, rec.Connection); kept != nil {
		return run, &Refused{Message: *kept}
	}
	ok, err := workflow.Retry(ctx, workflow.RunID(id))
	if err == nil && !ok {
		return run, &Refused{Message: i18n.M("server.jobs.runPurged")}
	}
	return run, recordRun(ctx, p, audit.WorkflowRunRetried, run, err)
}

// CancelRun stops the unfinished run id, as workflow:cancel does: a step
// running now finishes, and none starts after it. The reason names who
// cancelled it.
func CancelRun(ctx context.Context, p access.Principal, id, reason string) (Run, error) {
	run, err := findRun(ctx, id)
	if err != nil {
		return run, err
	}
	if workflow.Status(run.Status).Ended() {
		return run, &Refused{Message: i18n.M("server.jobs.runEnded")}
	}
	ok, err := workflow.Cancel(ctx, workflow.RunID(id), reason)
	if err == nil && !ok {
		return run, &Refused{Message: i18n.M("server.jobs.runEnded")}
	}
	return run, recordRun(ctx, p, audit.WorkflowRunCancelled, run, err)
}

// recordRun records event for run, which failed with err when it is set,
// and returns err.
func recordRun(ctx context.Context, p access.Principal, event string, run Run, err error) error {
	var problem *Problem
	if err != nil {
		pr := report(ctx, "a process could not be changed", err, KindError, newRef(), "workflow_run", run.ID, "event", event)
		problem = &pr
	}
	data := map[string]any{"name": run.Workflow, "title": run.Title}
	if recErr := record(ctx, p, event, run.ID, data, problem); recErr != nil {
		report(ctx, "the audit log could not record a process change", recErr, KindError, newRef(), "workflow_run", run.ID)
		if err == nil {
			return &UnrecordedError{Err: recErr}
		}
	}
	return err
}

func findRun(ctx context.Context, id string) (Run, error) {
	info, found, err := workflow.Find(ctx, workflow.RunID(id))
	if err != nil {
		return Run{}, err
	}
	if !found {
		return Run{}, ErrNotFound
	}
	return Run{ID: id, Ref: Ref(id), Workflow: info.Workflow, Title: Title(info.Workflow), Status: string(info.Status),
		CreatedAt: info.CreatedAt.UTC(), Waits: slices.Clone(info.WaitingFor())}, nil
}

// IsRefused reports whether err is a Refused, and returns it.
func IsRefused(err error) (*Refused, bool) {
	var r *Refused
	ok := errors.As(err, &r)
	return r, ok
}
