package pannier

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/schema"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier/internal/background"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/missingpages"
	"github.com/panniercms/pannier/internal/store"
)

// Background work (ADR 0050, section 6) is Laravel Go's: its queue, its
// scheduler and its workflows. Pannier adds no job system. It adds what
// makes them fit: the audit origin of a job and a workflow step, which
// History and Activity show; Laravel Go's queue tables, and its workflow
// tables when the application lists workflows, in Pannier's migrations;
// and the Jobs tool (internal/jobs).

func init() {
	background.Of = backgroundRun
	background.WorkflowName = workflowName
}

// advanceJob is the job that moves a workflow run on (jobs.AdvanceJob),
// whose attempt a step runs in on a worker.
const advanceJob = jobs.AdvanceJob

// backgroundRun returns the job or workflow step ctx runs in, from what
// Laravel Go puts in their ctx: a job's attempt (queue.AttemptOf) and a
// step's attempt metadata (workflow.CurrentStep). A step runs inside the
// job that advances its run, whose attempt it shares, or with none when
// the run is advanced directly (workflowtest, or Workflows.Advance), when
// the run stands for the attempt. A job that a step dispatches on the sync
// connection keeps the step's metadata in its ctx but has an attempt of
// its own: what it writes is the job's.
func backgroundRun(ctx context.Context) (background.Run, bool) {
	a := jobAttempt(ctx)
	if run, ok := stepRun(ctx); ok && (a == nil || a.Name() == advanceJob) {
		var attempt any = "workflow:" + run
		if a != nil {
			attempt = a
		}
		return background.Run{Workflow: true, ID: run, Attempt: attempt}, true
	}
	if a == nil {
		return background.Run{}, false
	}
	return background.Run{Name: a.Name(), ID: string(a.ID()), Attempt: a}, true
}

// workflowNames remembers the workflow of each run seen, which never
// changes, so a step that writes many records reads it once. It is
// emptied when full.
var workflowNames struct {
	sync.Mutex
	m map[string]string
}

// workflowName returns the name of run's workflow (background.WorkflowName),
// or "" when it cannot be read, as the run ID then stands for it.
//
// With the database store it reads the run's row through ctx, on the
// workflow's database connection (DB_WORKFLOW_CONNECTION, or the default):
// inside a write's transaction on the same connection, as when
// DB_WORKFLOW_CONNECTION names the default one, it reads on the
// transaction, in a savepoint so a failed read leaves the write alone.
// Asking the store would take a second connection from the pool while the
// transaction holds one, and wait for good on SQLite, whose pool has one,
// or on a PostgreSQL pool of one. The memory store holds no connection.
// Another store, the application's own, is not asked: it might.
func workflowName(ctx context.Context, run string) (name string) {
	workflowNames.Lock()
	name, ok := workflowNames.m[run]
	workflowNames.Unlock()
	if ok {
		return name
	}
	defer func() {
		if recover() != nil {
			name = ""
		}
	}()
	switch store := workflow.From(ctx).Store().(type) {
	case *workflow.DatabaseStore:
		wctx := ctx
		if connection := config.From(ctx).Workflow.Connection; connection != "" {
			// The named connection, on ctx's transaction when that is the
			// same connection's.
			wctx = db.Connection(ctx, connection)
		}
		read := func(ctx context.Context) error {
			var err error
			name, err = db.Table("workflow_runs").WhereEq("id", run).Value[string](ctx, "workflow")
			return err
		}
		var err error
		if db.InTransaction(wctx) {
			err = db.Transaction(wctx, read)
		} else {
			err = read(wctx)
		}
		if err != nil {
			return ""
		}
	case *workflow.MemoryStore:
		rec, found, err := store.Find(ctx, workflow.RunID(run))
		if err != nil || !found {
			return ""
		}
		name = rec.Workflow
	default:
		return ""
	}
	if name == "" {
		return ""
	}
	workflowNames.Lock()
	if workflowNames.m == nil || len(workflowNames.m) >= 1000 {
		workflowNames.m = map[string]string{}
	}
	workflowNames.m[run] = name
	workflowNames.Unlock()
	return name
}

// jobAttempt returns the job attempt ctx runs in, or nil: queue.AttemptOf
// panics outside one.
func jobAttempt(ctx context.Context) (a *queue.Attempt) {
	defer func() {
		if recover() != nil {
			a = nil
		}
	}()
	return queue.AttemptOf(ctx)
}

// stepRun returns the run of the workflow step ctx belongs to, from the
// step's key "<run>:<step>": workflow.CurrentStep panics outside a step.
func stepRun(ctx context.Context) (run string, ok bool) {
	defer func() {
		if recover() != nil {
			run, ok = "", false
		}
	}()
	run, _, ok = strings.Cut(workflow.CurrentStep(ctx).Key, ":")
	return run, ok && run != ""
}

// queueTablesMigration creates the tables of Laravel Go's database queues
// (QUEUE_CONNECTION=database, and any other database queue the
// configuration names) and of its failed jobs and job batches, with the
// columns of queue.CreateTables: DB_QUEUE_TABLE ("jobs"),
// DB_QUEUE_FAILED_TABLE ("failed_jobs"), "job_batches" and
// "job_batch_jobs". Every install gets them, whichever connection it uses,
// as the cache tables (cacheTablesMigration): a worker keeps the jobs that
// failed for good there, whatever its connection, for the Jobs tool, and
// switching to the database queue needs no migration. A table that exists
// already, as when the application created it with queue.CreateTables, is
// left alone.
//
// It creates the tables store.FrameworkTablesOf lists, which Pannier also
// reserves, so the two cannot disagree: those on the application's own
// database. A table the configuration puts on another connection
// (DB_QUEUE_CONNECTION, DB_QUEUE_FAILED_CONNECTION, a queue's or the
// batches' Connection) the application creates there itself.
var queueTablesMigration = db.Migration{
	Name: "2026_12_17_000200_create_queue_tables",
	Run: func(ctx context.Context) error {
		// Two of them given one name would leave one without its table.
		if err := store.CheckFrameworkTableNames(ctx); err != nil {
			return err
		}
		for _, t := range store.FrameworkTablesOf(ctx) {
			var define func(*schema.Blueprint)
			switch t.Kind {
			case store.TableJobs:
				define = func(table *schema.Blueprint) {
					table.ID()
					table.String("queue")
					table.LongText("payload")
					table.Integer("attempts").Default(0)
					table.Timestamp("reserved_at").Nullable()
					table.Timestamp("available_at")
					table.Timestamp("created_at")
					table.Index("queue", "id")
				}
			case store.TableFailed:
				define = func(table *schema.Blueprint) {
					// ID is AUTOINCREMENT on SQLite, so a new failure never
					// takes the number of a removed one (jobs.Retry).
					table.ID()
					table.String("job_id").Length(36).Unique()
					table.String("connection")
					table.String("queue")
					table.LongText("payload")
					table.LongText("error")
					table.Timestamp("failed_at")
					table.Index("connection", "queue", "failed_at")
				}
			case store.TableBatches:
				define = func(table *schema.Blueprint) {
					table.String("id").Length(36).Primary()
					table.String("name").Nullable()
					table.Integer("total_jobs")
					table.Integer("pending_jobs")
					table.Integer("failed_jobs")
					table.LongText("options")
					table.Timestamp("created_at")
					table.Timestamp("cancelled_at").Nullable()
					table.Timestamp("finished_at").Nullable()
				}
			case store.TableBatchJobs:
				define = func(table *schema.Blueprint) {
					table.String("batch_id").Length(36)
					table.String("job_id").Length(36)
					table.String("status").Length(16)
					table.Primary("batch_id", "job_id")
				}
			default:
				continue
			}
			if err := createMissing(ctx, t.Name, define); err != nil {
				return err
			}
		}
		return nil
	},
}

// workflowTablesMigration creates Laravel Go's workflow tables
// (workflow.CreateTables: workflow_runs, workflow_steps, workflow_waits,
// workflow_resumes and workflow_attributes) for an application that lists
// workflows in Config.BackgroundWorkflows: Pannier's migrations include it then
// only, so a site without workflows has none of the tables, and one that
// adds its first workflow gets them from its next migrate. Tables that
// exist already, as when the application created them itself, are left
// alone. As the queue's, they are created when store.FrameworkTablesOf
// lists them, on the application's own database; an application that sets
// DB_WORKFLOW_CONNECTION creates them on that connection itself.
//
// The five are one set, which workflow.CreateTables creates together: each
// that exists must have Laravel Go's columns and unique keys, and some
// without the others is an error naming the missing ones, never a
// migration recorded as done that leaves a worker querying a missing table.
var workflowTablesMigration = db.Migration{
	Name: "2026_12_17_000300_create_workflow_tables",
	Run: func(ctx context.Context) error {
		if err := store.CheckFrameworkTableNames(ctx); err != nil {
			return err
		}
		var have, missing []string
		for _, t := range store.FrameworkTablesOf(ctx) {
			if t.Kind != store.TableWorkflow {
				continue
			}
			// A table in the place of one of them is another's, such as a
			// collection's (store.CheckFrameworkTable).
			if err := store.CheckFrameworkTable(ctx, t.Name); err != nil {
				return err
			}
			exists, err := schema.HasTable(ctx, t.Name)
			if err != nil {
				return err
			}
			if exists {
				have = append(have, t.Name)
			} else {
				missing = append(missing, t.Name)
			}
		}
		switch {
		case len(missing) == 0:
			return nil
		case len(have) == 0:
			return workflow.CreateTables(ctx)
		}
		return fmt.Errorf("pannier: the workflow tables are incomplete: %s exist, %s do not. Laravel Go creates the five together (workflow.CreateTables), so Pannier will not create some of them. If the existing ones hold no workflow runs you need, drop them and migrate again; otherwise create the missing ones with Laravel Go's columns, then migrate again",
			strings.Join(have, ", "), strings.Join(missing, ", "))
	},
}

// migrations are Pannier's own migrations for this application: the
// system's, the workflow tables when it lists workflows or takes payments
// (whose hold is one), and the payments' ledger when it takes payments.
func (g *Pannier) migrations() []db.Migration {
	m := systemMigrations()
	if len(g.workflows()) > 0 {
		m = append(m, workflowTablesMigration)
	}
	if g.redirectsName != "" {
		// The log of missing pages beside the redirects (ADR 0033).
		m = append(m, missingpages.Migration)
	}
	return append(m, g.payments.Migrations...)
}
