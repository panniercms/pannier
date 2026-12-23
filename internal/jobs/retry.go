package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// Retry hands a failed job back to its queue, and keeps the failure until
// the hand-off is confirmed (ADR 0050, section 6). A failure is the only
// copy of a job, so it is never deleted before the job is queued again;
// and a retry whose outcome is not known is never offered again, so the
// admin does not run a job twice. When Pannier cannot be sure, it says so
// and offers nothing but Dismiss.
//
// It goes:
//
//  1. Claim. In one transaction on the database of the failed jobs, Retry
//     adds a row to ClaimsTable, keyed by the failure's row and job ID,
//     with a random token, and then reads the failure. The key makes it
//     the only claim; reading after it, in the transaction, sees a retry
//     that settled meanwhile. Both run on the database's writer, never a
//     read replica.
//  2. Dispatch, with Laravel Go's queue.Retry, under a context the request's
//     end does not cancel.
//  3. Settle, by the token:
//     - no error: in one transaction, the claim and the failure are deleted.
//     - any error: the claim is marked uncertain. Laravel Go's errors do
//       not say when they came: a queue server's after it took the job, a
//       sync job's after it did its work, or from the next job of its
//       chain. Its words are not taken as proof that nothing ran.
//
// A process that stops between 1 and 3 leaves its claim, shown as uncertain
// once ClaimPatience has passed. An uncertain failure is offered one action,
// Dismiss, which deletes the failure and its claim together, for the token
// the page showed. The command line's queue:retry stays for an
// administrator who has checked the job.
//
// Retry needs the failed jobs on the application's own database, where the
// claims are, so the claim and the failure change in one transaction; and,
// on SQLite, a failed jobs table that never numbers a new failure as a
// removed one (AUTOINCREMENT), since Laravel Go deletes a job's failure
// before it records the next one.
//
// The command line's queue:retry and queue:forget read the failed jobs
// table themselves and know nothing of claims: a retry from both at once
// can run a job twice, as two queue:retry commands can. Use one or the
// other for a given failure.

// ClaimsTable is where Retry keeps its claims: Pannier's own table, on the
// default connection.
const ClaimsTable = "pannier_job_claims"

// ClaimPatience is how long a retry's claim is taken to be in progress.
// Past it, a claim that was never settled is a retry whose process stopped,
// shown as uncertain.
const ClaimPatience = 15 * time.Minute

// ClaimsMigration creates ClaimsTable. (An earlier, unreleased build kept
// its claims in pannier_job_retries; it is left alone, never dropped: a
// table of that name may be one the application configured.)
var ClaimsMigration = db.Migration{
	Name: "2026_12_18_000200_create_pannier_job_claims",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, ClaimsTable, func(table *lschema.Blueprint) {
			// The failure's row in the failed jobs table, and its job ID: the
			// failure, which has one claim at most.
			table.BigInteger("failed_id")
			table.String("job_id").Length(36)
			// token is the claim's own: every write that settles or dismisses
			// it names it.
			table.String("token").Length(32).Unique()
			table.String("outcome").Length(16)
			table.Timestamp("claimed_at")
			table.String("error_kind").Length(16).Nullable()
			table.String("error_ref").Length(16).Nullable()
			table.Primary("failed_id", "job_id")
		})
	},
}

// The outcomes a claim records.
const (
	// claimed: a retry has begun, and has not settled.
	outcomeClaimed = "claimed"
	// uncertain: the dispatch returned an error, so the job may have been
	// queued or run.
	outcomeUncertain = "uncertain"
)

// The states of a Claim, as the page shows it.
const (
	// ClaimPending is a retry in progress: nothing is offered.
	ClaimPending = "pending"
	// ClaimUncertain is a retry whose outcome is not known: the job may have
	// run or been queued again. Dismiss is offered.
	ClaimUncertain = "uncertain"
)

// Claim is a retry of a failed job that has not settled.
type Claim struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
	// Token names the claim, which Dismiss takes, so a page that showed
	// another claim dismisses nothing.
	Token string `json:"token"`
	// Problem is the dispatch's error, when there was one.
	Problem *Problem `json:"problem"`
}

type claimRow struct {
	FailedID  int64     `db:"failed_id"`
	JobID     string    `db:"job_id"`
	Token     string    `db:"token"`
	Outcome   string    `db:"outcome"`
	ClaimedAt time.Time `db:"claimed_at"`
	ErrorKind *string   `db:"error_kind"`
	ErrorRef  *string   `db:"error_ref"`
}

var claimColumns = []string{"failed_id", "job_id", "token", "outcome", "claimed_at", "error_kind", "error_ref"}

// claim returns the claim as the page shows it, at now.
func (c claimRow) claim(now time.Time) *Claim {
	out := &Claim{State: ClaimUncertain, At: c.ClaimedAt.UTC(), Token: c.Token}
	if c.Outcome == outcomeClaimed && now.Sub(c.ClaimedAt) < ClaimPatience {
		out.State = ClaimPending
	}
	if c.ErrorKind != nil && c.ErrorRef != nil {
		out.Problem = &Problem{Kind: *c.ErrorKind, Ref: *c.ErrorRef}
	}
	return out
}

// claimKey is a failure's key in ClaimsTable.
type claimKey struct {
	row int64
	id  string
}

// claimsOf returns the claims of the failures in rows. Before the
// migrations have run there are none.
func claimsOf(ctx context.Context, rows []failedRow) (map[claimKey]claimRow, error) {
	out := map[claimKey]claimRow{}
	if len(rows) == 0 {
		return out, nil
	}
	ok, err := hasTable(ctx, "", ClaimsTable)
	if err != nil || !ok {
		return out, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.Row
	}
	var claims []claimRow
	if err := db.Table(ClaimsTable).Select(claimColumns...).WhereIn("failed_id", ids).GetInto(ctx, &claims); err != nil {
		return nil, err
	}
	for _, c := range claims {
		out[claimKey{c.FailedID, c.JobID}] = c
	}
	return out, nil
}

// findClaim reads the claim of the failure in row whose job ID is id.
func findClaim(ctx context.Context, row int64, id string) (claimRow, bool, error) {
	var claims []claimRow
	if err := db.Table(ClaimsTable).Select(claimColumns...).WhereEq("failed_id", row).WhereEq("job_id", id).
		Limit(1).GetInto(ctx, &claims); err != nil {
		return claimRow{}, false, err
	}
	if len(claims) == 0 {
		return claimRow{}, false, nil
	}
	return claims[0], true, nil
}

// newToken returns a claim's token.
func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// destination is what a queue connection does with a job handed to it, as
// Laravel Go's queue has it after the application's and the packages' own
// connections (laravel.Options.QueueConnections) replaced the configured
// ones.
type destination int

const (
	// destStores keeps the job for a worker: a driver that can count the
	// jobs it keeps (queue.Sizer), as the database, Redis and SQS do.
	destStores destination = iota
	// destRuns runs the job at once: the sync driver.
	destRuns
	// destMissing is no connection of the queue's.
	destMissing
	// destUnavailable is a connection the queue cannot use, as a Redis one
	// whose Redis connection is not configured.
	destUnavailable
	// destDiscards throws jobs away, or may: the discard driver, or a
	// driver Pannier cannot tell from it.
	destDiscards
)

// destinationOf returns what the connection name does with a job. The
// configuration alone cannot say: an application can replace a configured
// connection with a driver of its own, such as queue.DiscardDriver. So it
// asks the queue, which has the drivers: a driver that counts its jobs
// keeps them. It asks under a cancelled context, so the count itself never
// reaches the queue's server: only whether the driver can count matters.
func destinationOf(ctx context.Context, q *queue.Queue, name string) destination {
	if _, ok := q.QueueOf(name); !ok {
		return destMissing
	}
	if q.CheckConnection(name) != nil {
		return destUnavailable
	}
	probe, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cancel()
	if _, counted, err := q.Sizes(probe, name, ""); counted || err != nil {
		return destStores
	}
	// Delays says whether the driver is the sync one. Under APP_ENV=testing
	// it asks about the default connection instead, to which Laravel Go
	// sends every dispatch, but not a retry: queue.Retry uses the named
	// connection's own driver. So another connection that cannot count its
	// jobs cannot be told from a discarding one there.
	if config.From(ctx).App.Env == config.Testing && name != q.DefaultConnection() {
		return destDiscards
	}
	if !q.Delays(name) {
		return destRuns
	}
	return destDiscards
}

// retryKept returns why Retry refuses a job that failed on connection, or
// nil. table is why it refuses every failed job (tableKept), or nil.
func retryKept(ctx context.Context, q *queue.Queue, connection string, table *i18n.Message) *i18n.Message {
	if table != nil {
		return table
	}
	var m i18n.Message
	switch destinationOf(ctx, q, connection) {
	case destMissing, destUnavailable:
		m = i18n.M("server.jobs.noConnection", "connection", connection)
	case destDiscards:
		if config.From(ctx).Queue.Connections[connection].Driver == "discard" {
			// Laravel Go would forget the failure and run nothing.
			m = i18n.M("server.jobs.discards", "connection", connection)
		} else {
			m = i18n.M("server.jobs.unverified", "connection", connection)
		}
	default:
		return nil
	}
	return &m
}

// tableKept returns why Retry refuses every failed job, or nil: the failed
// jobs are on another database than the claims, or on SQLite in a table
// that can number a new failure as a removed one. ctx is on the failed
// jobs' connection.
func tableKept(ctx context.Context, cfg *config.Config) (*i18n.Message, error) {
	if !store.OnOwnDatabase(cfg, cfg.Queue.Failed.Connection) {
		m := i18n.M("server.jobs.failedElsewhere", "connection", cfg.Queue.Failed.Connection)
		return &m, nil
	}
	if db.From(ctx).Dialect() != db.SQLite {
		return nil, nil
	}
	sql, err := db.Table("sqlite_master").WhereEq("type", "table").WhereEq("name", failedTable(cfg.Queue)).
		Pluck[string](ctx, "sql")
	if err != nil {
		return nil, err
	}
	if len(sql) == 1 && !strings.Contains(strings.ToUpper(sql[0]), "AUTOINCREMENT") {
		m := i18n.M("server.jobs.idsReused", "table", failedTable(cfg.Queue))
		return &m, nil
	}
	return nil, nil
}

// RetryError is a Retry whose dispatch returned an error: the job may have
// been queued again, or run. Its failure is kept, marked uncertain.
type RetryError struct {
	Problem Problem
	Err     error
}

func (e *RetryError) Error() string { return "jobs: retry: " + e.Err.Error() }
func (e *RetryError) Unwrap() error { return e.Err }

// Retried is a failed job Retry handed back to its queue.
type Retried struct {
	Failed
	// Sync says its connection runs jobs at once: a Retry without error ran
	// it, and it returned no error.
	Sync bool
	// Unsettled says the job was handed to its queue, but its failure could
	// not be taken off the list: it stays, marked uncertain.
	Unsettled bool
}

// settleTimeout bounds the writes that settle a claim after the dispatch,
// which the request's end does not cancel.
const settleTimeout = 15 * time.Second

// Retry pushes the failure row, whose job ID is id, back onto its
// connection and queue with its attempts counted afresh, as queue:retry
// does, or runs it at once on the sync connection. A workflow's advance job
// is retried the same way. Only a failure without a claim is retried.
func Retry(ctx context.Context, p access.Principal, row int64, id string) (Retried, error) {
	q := queue.From(ctx)
	if q.Failed() == nil || id == "" {
		return Retried{}, ErrNotFound
	}
	cfg := config.From(ctx)
	fctx := on(ctx, cfg.Queue.Failed.Connection)
	table := failedTable(cfg.Queue)
	now := date.Now(ctx).UTC()
	token := newToken()
	var out Retried
	var r failedRow

	// 1. The claim, then the failure, in one transaction on the writer.
	err := db.Transaction(fctx, func(tx context.Context) error {
		blocked, err := tableKept(tx, cfg)
		if err != nil {
			return err
		}
		if blocked != nil {
			// No claim can be kept beside these failures.
			return &Refused{Message: *blocked}
		}
		n, err := db.Table(ClaimsTable).InsertOrIgnore(tx, db.Values{"failed_id": row, "job_id": id, "token": token,
			"outcome": outcomeClaimed, "claimed_at": now})
		if err != nil {
			return err
		}
		if n == 0 {
			if c, found, err := findClaim(tx, row, id); err != nil {
				return err
			} else if found && c.claim(now).State == ClaimPending {
				return &Refused{Message: i18n.M("server.jobs.retryTaken")}
			}
			return &Refused{Message: i18n.M("server.jobs.retryClaimed")}
		}
		found := false
		if r, found, err = findFailure(tx, table, row, id); err != nil {
			return err
		}
		if !found {
			// Retried or dismissed meanwhile, or the job failed again under a
			// new row: the page showed another failure than the one there is
			// now. The claim goes with the transaction.
			return &Refused{Message: i18n.M("server.jobs.retryGone")}
		}
		out.Failed = r.failed(tx, q, nil, nil, now)
		if out.Kept != nil {
			return &Refused{Message: *out.Kept}
		}
		out.Sync = destinationOf(tx, q, r.Connection) == destRuns
		return nil
	})
	if err != nil {
		return out, err
	}

	// 2. The dispatch. Laravel Go's Retry deletes the failure by the ID it
	// is given once it has dispatched the job: an ID no row has leaves the
	// failure to the settling below, and a failure the job's next attempt
	// records meanwhile, under the job's own ID and a new row, to the
	// worker.
	dctx := context.WithoutCancel(ctx)
	retryErr := q.Retry(dctx, queue.FailedJob{ID: queue.JobID("pannier-claimed-" + newRef()), Connection: r.Connection,
		Queue: r.Queue, Payload: []byte(r.Payload), Error: r.Error, FailedAt: r.FailedAt})

	// 3. Settling, by the token.
	sctx, cancel := context.WithTimeout(dctx, settleTimeout)
	defer cancel()
	sfctx := on(sctx, cfg.Queue.Failed.Connection)
	claim := func() *db.Query {
		return db.Table(ClaimsTable).WhereEq("failed_id", row).WhereEq("job_id", id).WhereEq("token", token)
	}
	data := map[string]any{"name": out.Name, "title": out.Title, "connection": out.Connection, "queue": out.Queue}
	if retryErr != nil {
		kind := KindDispatch
		if out.Sync {
			kind = kindOf(retryErr)
		}
		problem := report(sctx, "a retried job returned an error", retryErr, kind, newRef(), "job_id", r.JobID, "job", out.Name)
		if _, err := claim().Update(sfctx, db.Values{"outcome": outcomeUncertain, "error_kind": problem.Kind,
			"error_ref": problem.Ref}); err != nil {
			// The claim stays as it was taken, which the page shows as
			// uncertain once ClaimPatience has passed.
			report(sctx, "a retry's claim could not be settled", err, KindError, newRef(), "job_id", r.JobID)
		}
		if err := record(sctx, p, audit.JobRetried, r.JobID, data, &problem); err != nil {
			report(sctx, "the audit log could not record a retry", err, KindError, newRef(), "job_id", r.JobID)
		}
		return out, &RetryError{Problem: problem, Err: retryErr}
	}
	// Handed off. The claim and the failure go together; a claim taken
	// meanwhile by Dismiss (past ClaimPatience) leaves nothing to do. A
	// failure no longer there is one the job's next attempt replaced under
	// a new row, which stays.
	settle := db.Transaction(sfctx, func(tx context.Context) error {
		n, err := claim().Delete(tx)
		if err != nil || n == 0 {
			return err
		}
		_, err = db.Table(table).WhereEq("id", row).WhereEq("job_id", id).Delete(tx)
		return err
	})
	if settle != nil {
		report(sctx, "a retried job's failure could not be deleted", settle, KindError, newRef(), "job_id", r.JobID)
		if _, err := claim().Update(sfctx, db.Values{"outcome": outcomeUncertain}); err != nil {
			report(sctx, "a retry's claim could not be settled", err, KindError, newRef(), "job_id", r.JobID)
		}
		out.Unsettled = true
		data["settled"] = false
	}
	if err := record(sctx, p, audit.JobRetried, r.JobID, data, nil); err != nil {
		report(sctx, "the audit log could not record a retry", err, KindError, newRef(), "job_id", r.JobID)
		if !out.Unsettled {
			return out, &UnrecordedError{Err: err}
		}
	}
	return out, nil
}

// Dismiss deletes the failure row, whose job ID is id, and its uncertain
// claim, whose token the page showed, together: an administrator checked
// what became of the job. A failure without that claim, or whose retry is
// still in progress, is refused, and so is one whose claim another page or
// administrator dismissed or another retry took.
func Dismiss(ctx context.Context, p access.Principal, row int64, id, token string) (Failed, error) {
	q := queue.From(ctx)
	if q.Failed() == nil || id == "" || token == "" {
		return Failed{}, ErrNotFound
	}
	cfg := config.From(ctx)
	fctx := on(ctx, cfg.Queue.Failed.Connection)
	table := failedTable(cfg.Queue)
	now := date.Now(ctx).UTC()
	// The audit log is on the default connection: with the failed jobs, it
	// is recorded in their transaction.
	inTx := cfg.Queue.Failed.Connection == ""
	var f Failed
	err := db.Transaction(fctx, func(tx context.Context) error {
		r, found, err := findFailure(tx, table, row, id)
		if err != nil {
			return err
		}
		if !found {
			return &Refused{Message: i18n.M("server.jobs.retryGone")}
		}
		c, claimed, err := findClaim(tx, row, id)
		if err != nil {
			return err
		}
		if claimed && c.claim(now).State == ClaimPending {
			return &Refused{Message: i18n.M("server.jobs.retryTaken")}
		}
		if !claimed || c.Token != token {
			return &Refused{Message: i18n.M("server.jobs.dismissStale")}
		}
		f = r.failed(tx, q, &c, nil, now)
		n, err := db.Table(ClaimsTable).WhereEq("failed_id", row).WhereEq("job_id", id).WhereEq("token", token).Delete(tx)
		if err != nil {
			return err
		}
		if n != 1 {
			return &Refused{Message: i18n.M("server.jobs.dismissStale")}
		}
		if n, err = db.Table(table).WhereEq("id", row).WhereEq("job_id", id).Delete(tx); err != nil {
			return err
		}
		if n != 1 {
			return &Refused{Message: i18n.M("server.jobs.retryGone")}
		}
		if inTx {
			return record(tx, p, audit.JobDismissed, id, dismissData(f), nil)
		}
		return nil
	})
	if err == nil && !inTx {
		if err = record(ctx, p, audit.JobDismissed, id, dismissData(f), nil); err != nil {
			report(ctx, "the audit log could not record a dismissal", err, KindError, newRef(), "job_id", id)
			err = &UnrecordedError{Err: err}
		}
	}
	return f, err
}

func dismissData(f Failed) map[string]any {
	return map[string]any{"name": f.Name, "title": f.Title, "connection": f.Connection, "queue": f.Queue}
}

// findFailure reads the failure in row of table when it still holds the
// job id.
func findFailure(ctx context.Context, table string, row int64, id string) (failedRow, bool, error) {
	if id == "" {
		return failedRow{}, false, nil
	}
	var rows []failedRow
	if err := db.Table(table).Select(failedColumns...).WhereEq("id", row).WhereEq("job_id", id).Limit(1).GetInto(ctx, &rows); err != nil {
		return failedRow{}, false, err
	}
	if len(rows) == 0 {
		return failedRow{}, false, nil
	}
	return rows[0], true, nil
}

// runKept returns why RetryRun refuses a run whose advance jobs go to
// connection, or nil: Laravel Go resets a failed run before it queues its
// next advance, so a connection that throws the job away would leave the
// run waiting for good, shown as moving on.
func runKept(ctx context.Context, connection string) *i18n.Message {
	q := queue.From(ctx)
	// Laravel Go sends a dispatch to the default connection when the run
	// names none, and every dispatch there under APP_ENV=testing.
	connection = cmp.Or(connection, q.DefaultConnection())
	if config.From(ctx).App.Env == config.Testing {
		connection = q.DefaultConnection()
	}
	switch destinationOf(ctx, q, connection) {
	case destStores, destRuns:
		return nil
	}
	m := i18n.M("server.jobs.runNoQueue", "connection", connection)
	return &m
}
