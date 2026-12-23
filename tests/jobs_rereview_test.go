package tests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	lschema "go.laravel.com/schema"
	"go.laravel.com/workflow"
	"go.laravel.com/workflowtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes of the Jobs tool's second review (ADR 0050, phase 4 part 1;
// ~/.t3/scratch/pannier/jobs-rereview.md): each test fails without its fix.

// claimOf returns the outcome of the claim of the failure in row, or "".
func claimOf(t *testing.T, client *laraveltest.Client, row int64) string {
	t.Helper()
	var rows []struct {
		Outcome string `db:"outcome"`
	}
	if err := db.Table(jobs.ClaimsTable).Select("outcome").WhereEq("failed_id", row).GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return ""
	}
	return rows[0].Outcome
}

// listedFailure returns the failure of the job id as the Jobs tool lists it.
func listedFailure(t *testing.T, client *laraveltest.Client, id string) jobs.Failed {
	t.Helper()
	o, err := jobs.Read(client.Context(), jobs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range o.Failed {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("no failure of %s in %+v", id, o.Failed)
	return jobs.Failed{}
}

// High 1. A process that stops after it claimed a failure, before the
// hand-off settled, leaves the failure in the list, marked: never retried
// as if nothing happened, and resolved by Dismiss once checked.
func TestARetryClaimSurvivesAStoppedProcess(t *testing.T) {
	client, p := probeApp(t, nil)
	ctx := client.Context()
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ac1"
	failJob(t, client, id, "tests.import-article", "probe")
	row := failedRow(t, client, id)
	claim := func(at time.Time) {
		if _, err := db.Table(jobs.ClaimsTable).WhereEq("failed_id", row).Delete(ctx); err != nil {
			t.Fatal(err)
		}
		if err := db.Table(jobs.ClaimsTable).Insert(ctx, db.Values{"failed_id": row, "job_id": id, "token": "stopped",
			"outcome": "claimed", "claimed_at": at}); err != nil {
			t.Fatal(err)
		}
	}

	// A claim a moment old is a retry in progress: nothing is offered.
	claim(time.Now().UTC())
	f := listedFailure(t, client, id)
	if f.Retryable || f.Dismissable || f.Claim == nil || f.Claim.State != jobs.ClaimPending {
		t.Fatalf("failure %+v; want a retry in progress", f)
	}
	if _, err := jobs.Retry(ctx, ada, row, id); err == nil {
		t.Fatal("retried during a retry in progress")
	}
	if _, err := jobs.Dismiss(ctx, ada, row, id, "stopped"); err == nil {
		t.Fatal("dismissed during a retry in progress")
	}

	// Past the patience, it is a process that stopped: uncertain, offered
	// for Dismiss only.
	claim(time.Now().UTC().Add(-2 * jobs.ClaimPatience))
	f = listedFailure(t, client, id)
	if f.Retryable || !f.Dismissable || f.Claim.State != jobs.ClaimUncertain || f.Claim.Token != "stopped" {
		t.Fatalf("failure %+v; want an uncertain retry, offered for Dismiss only", f)
	}
	_, err := jobs.Retry(ctx, ada, row, id)
	if refused, ok := jobs.IsRefused(err); !ok || !strings.Contains(refused.Error(), "check before acting") {
		t.Fatalf("a retry of an uncertain one: %v; want it refused", err)
	}
	if p.count() != 0 {
		t.Fatal("queued during an uncertain claim")
	}

	// Dismiss, after an administrator checked the job.
	user := browser(t, client, "ada@example.com", "admin")
	user.From("/admin/jobs?tab=failed").Delete(fmt.Sprintf("/admin/jobs/failed/%d?id=%s&token=stopped", row, id)).
		AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.status", "tests.import-article was dismissed from the list of failed jobs.")
	if _, ok := failureOf(t, client, id); ok || claimOf(t, client, row) != "" {
		t.Fatal("Dismiss left the failure or its claim")
	}
	dismissed := events(t, client, audit.JobDismissed)
	if len(dismissed) != 1 || dismissed[0].SubjectID != id || dismissed[0].Data["name"] != "tests.import-article" {
		t.Fatalf("job.dismissed %+v", dismissed)
	}
	// A failure without a claim is retried, not dismissed.
	failJob(t, client, id, "tests.import-article", "probe")
	if _, err := jobs.Dismiss(ctx, ada, failedRow(t, client, id), id, "stopped"); err == nil {
		t.Fatal("dismissed a failure no retry claimed")
	}
	if p.count() != 0 {
		t.Fatal("Dismiss queued the job")
	}
}

// High 1. The request's end does not stop a retry half way: the hand-off
// and its settling run on, and a failed one keeps its claim.
func TestARetryOutlivesItsRequest(t *testing.T) {
	client, p := probeApp(t, nil)
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ac2"
	failJob(t, client, id, "tests.import-article", "probe")
	row := failedRow(t, client, id)

	ctx, cancel := context.WithCancel(client.Context())
	p.next = func(context.Context, []byte) error {
		cancel() // the visitor closes the tab while the queue takes the job
		return nil
	}
	if _, err := jobs.Retry(ctx, ada, row, id); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, ok := failureOf(t, client, id); ok || claimOf(t, client, row) != "" {
		t.Fatal("a cancelled request left the failure or its claim after the job was queued")
	}
	if got := events(t, client, audit.JobRetried); len(got) != 1 || got[0].Outcome != audit.OK {
		t.Fatalf("job.retried %+v", got)
	}

	failJob(t, client, id, "tests.import-article", "probe")
	row = failedRow(t, client, id)
	ctx, cancel = context.WithCancel(client.Context())
	p.next = func(context.Context, []byte) error {
		cancel()
		return errors.New("redis: i/o timeout")
	}
	_, err := jobs.Retry(ctx, ada, row, id)
	if _, ok := errors.AsType[*jobs.RetryError](err); !ok {
		t.Fatalf("retry: %v; want an uncertain hand-off", err)
	}
	if _, ok := failureOf(t, client, id); !ok || claimOf(t, client, row) != "uncertain" {
		t.Fatalf("the failure and its claim (%q) after an uncertain hand-off in a cancelled request", claimOf(t, client, row))
	}
}

// alwaysFails is a job that fails every time, once.
type alwaysFails struct{}

func (alwaysFails) JobName() string { return "tests.always-fails" }

func (alwaysFails) Handle(context.Context) error { return errors.New("the mail server is away") }

// High 2. Two pages showed one failure; the first Retry queues the job, a
// real worker fails it again under a new row, and the second page's
// Retry, for the row it showed, queues nothing.
func TestAStaleRetryAfterAWorkerFailedTheJobAgain(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Jobs: []any{alwaysFails{}}},
		map[string]string{"QUEUE_CONNECTION": "database"})
	ctx := client.Context()
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ac3"
	failJob(t, client, id, "tests.always-fails", "database")
	shown := retryURL(t, client, id) // both pages show this row
	ada := browser(t, client, "ada@example.com", "admin")
	ada.From("/admin/jobs?tab=failed").Post(shown, nil).AssertRedirect("/admin/jobs?tab=failed")
	if rowCount(t, client, "jobs") != 1 {
		t.Fatal("the first retry did not queue the job")
	}
	w, err := queue.From(ctx).Worker("database")
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := w.Reserve(ctx, []string{"default"})
	if err != nil || reserved == nil {
		t.Fatalf("reserve: %v %v", reserved, err)
	}
	if _, err := w.Process(ctx, reserved); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, client, "failed_jobs") != 1 || rowCount(t, client, "jobs") != 0 {
		t.Fatal("the worker did not fail the job again")
	}
	ada.From("/admin/jobs?tab=failed").Post(shown, nil).AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.error", "This failed job is no longer in the list: it was retried or dismissed meanwhile, or failed again.")
	if rowCount(t, client, "jobs") != 0 || rowCount(t, client, "failed_jobs") != 1 {
		t.Fatal("the stale retry queued the job again, or took its new failure")
	}
	// The new failure, from a fresh page, is retried.
	ada.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed")
	if rowCount(t, client, "jobs") != 1 {
		t.Fatal("the new failure was not retried")
	}
}

// High 3. Laravel Go deletes the failure after a push that succeeded; when
// that delete fails, the retry is uncertain and never offered again as if
// the job had not been queued.
func TestAPushWhoseForgetFailedIsNotOfferedAgain(t *testing.T) {
	client, p := probeApp(t, nil)
	ctx := client.Context()
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ac4"
	failJob(t, client, id, "tests.import-article", "probe")
	row := failedRow(t, client, id)
	p.next = func(ctx context.Context, _ []byte) error {
		// The job is queued; then the failed jobs' table goes away for a
		// moment, so queue.Retry's own delete fails.
		return lschema.Rename(ctx, "failed_jobs", "failed_jobs_away")
	}
	_, err := jobs.Retry(ctx, ada, row, id)
	if renameErr := lschema.Rename(ctx, "failed_jobs_away", "failed_jobs"); renameErr != nil {
		t.Fatal(renameErr)
	}
	if _, ok := errors.AsType[*jobs.RetryError](err); !ok {
		t.Fatalf("retry: %v; want an uncertain hand-off", err)
	}
	f := listedFailure(t, client, id)
	if f.Retryable || !f.Dismissable || f.Claim == nil || f.Claim.State != jobs.ClaimUncertain || f.Claim.Problem == nil {
		t.Fatalf("failure %+v; want it marked uncertain, with the error's reference", f)
	}
	if _, err := jobs.Retry(ctx, ada, row, id); err == nil || p.count() != 1 {
		t.Fatalf("a retry after an uncertain hand-off: %v, %d pushes; want refused, one push", err, p.count())
	}
}

// High 3. A job queued again whose failure cannot be taken off the list is
// marked uncertain: Dismiss is offered, never Retry.
func TestADispatchedRetryWhoseFailureStaysIsDismissedNotRetried(t *testing.T) {
	client, p := probeApp(t, nil)
	ctx := client.Context()
	if db.From(ctx).Dialect() != db.SQLite {
		t.Skip("the failing delete is a SQLite trigger")
	}
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ac5"
	failJob(t, client, id, "tests.import-article", "probe")
	row := failedRow(t, client, id)
	if _, err := db.Unprepared(ctx, `CREATE TRIGGER keep_failure BEFORE DELETE ON failed_jobs WHEN old.job_id = '`+id+`' BEGIN SELECT RAISE(ABORT, 'kept'); END`); err != nil {
		t.Fatal(err)
	}
	user := browser(t, client, "ada@example.com", "admin")
	user.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.error", "tests.import-article was handed to its queue, but it could not be taken off the list of failed jobs. It stays there, marked: check the job before acting.")
	f := listedFailure(t, client, id)
	if f.Retryable || !f.Dismissable || f.Claim == nil || f.Claim.State != jobs.ClaimUncertain {
		t.Fatalf("failure %+v; want it marked uncertain, offered for Dismiss only", f)
	}
	if _, err := jobs.Retry(ctx, ada, row, id); err == nil {
		t.Fatal("retried a job queued already")
	}
	if p.count() != 1 {
		t.Fatalf("queued %d times, want once", p.count())
	}
	// Dismiss whose delete fails changes nothing: the claim and its token
	// stay as the page showed them, and the failure stays uncertain.
	if _, err := jobs.Dismiss(ctx, ada, row, id, f.Claim.Token); err == nil {
		t.Fatal("dismissed, though the failure could not be deleted")
	}
	if again := listedFailure(t, client, id); again.Retryable || !again.Dismissable || again.Claim.Token != f.Claim.Token {
		t.Fatalf("after a failed Dismiss: %+v; want it as it was", again)
	}
	if _, err := db.Unprepared(ctx, `DROP TRIGGER keep_failure`); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Dismiss(ctx, ada, row, id, f.Claim.Token); err != nil {
		t.Fatal(err)
	}
	if _, ok := failureOf(t, client, id); ok || claimOf(t, client, row) != "" {
		t.Fatal("Dismiss left the failure or its claim")
	}
}

// keeps is a driver that cannot count its jobs (no queue.Sizer).
type keeps struct{}

func (keeps) Push(context.Context, string, []byte, time.Duration) error { return nil }
func (keeps) Reserve(context.Context, []string) (queue.Reserved, error) { return nil, nil }
func (keeps) Clear(context.Context, string) (int64, error)              { return 0, nil }

// failingStep is a workflow whose one step fails, once.
type failingStep struct{}

func (failingStep) WorkflowName() string { return "tests.failing-step" }

func (failingStep) Handle(run *workflow.Run) error {
	return run.Do("fail", func(context.Context) error { return errors.New("the payment provider is away") }, workflow.Tries(1))
}

// High 5. The application's own connections replace the configured ones:
// Retry asks the queue what a connection does, so a configured database
// connection the application made a discarding one is not retried onto,
// nor a driver that cannot say it keeps jobs; and a process whose queue
// throws jobs away is not retried either.
func TestRetryAsksTheQueueWhatAConnectionDoes(t *testing.T) {
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.BackgroundWorkflows = []any{failingStep{}}
	}, laravel.Options{
		Jobs: []any{importArticle{}},
		QueueConnections: map[string]queue.Connection{
			"database": {Driver: queue.DiscardDriver, Queue: "default"},
			"keeps":    {Driver: keeps{}, Queue: "default"},
		},
	}, map[string]string{"QUEUE_CONNECTION": "database"})
	ctx := client.Context()
	for _, c := range []struct{ id, connection, why string }{
		{"01a1cd68-56b9-7d71-b378-e1ee2d238ac6", "database", "The queue connection database cannot say whether it keeps jobs"},
		{"01a1cd68-56b9-7d71-b378-e1ee2d238ac7", "keeps", "The queue connection keeps cannot say whether it keeps jobs"},
	} {
		failJob(t, client, c.id, "tests.import-article", c.connection)
		f := listedFailure(t, client, c.id)
		if f.Retryable || f.Kept == nil || !strings.Contains(i18n.English(*f.Kept), c.why) {
			t.Errorf("%s: %+v; want not retryable, saying why", c.connection, f)
		}
		_, err := jobs.Retry(ctx, ada, failedRow(t, client, c.id), c.id)
		if _, ok := jobs.IsRefused(err); !ok {
			t.Errorf("%s: retry %v; want refused", c.connection, err)
		}
		if _, ok := failureOf(t, client, c.id); !ok {
			t.Errorf("%s: the failure was forgotten", c.connection)
		}
	}

	// The process's queue is the default connection, which discards.
	run := workflowtest.Start(client, failingStep{}).AssertFailed()
	_, err := jobs.RetryRun(ctx, ada, string(run.ID()))
	if _, ok := jobs.IsRefused(err); !ok {
		t.Fatalf("process retry onto a discarding queue: %v; want refused", err)
	}
	if info, _, _ := workflow.Find(ctx, run.ID()); info.Status != workflow.Failed {
		t.Fatalf("the run is %s; want it left failed", info.Status)
	}
}

// Medium 6. A framework table's configured name is compared as the
// database compares names, and with every table a collection has: the
// collection's own and its "<collection>__…" tables.
func TestAFrameworkTableNamedLikeACollectionsTable(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []*config.Config{
		{Queue: config.Queue{Connections: map[string]config.QueueConnection{"database": {Driver: "database", Table: "articles__jobs"}}}},
		{Queue: config.Queue{Connections: map[string]config.QueueConnection{"database": {Driver: "database", Table: "Articles"}}}},
		{Cache: config.Cache{Table: "ARTICLES"}},
		{Queue: config.Queue{Failed: config.FailedJobs{Table: "articles__failed"}}},
	} {
		if err := store.CheckFrameworkTables(reg, cfg); err == nil {
			t.Errorf("start-up check with %+v: want the collection refused", cfg)
		}
	}
	// The workflows' tables are reserved even without workflows.
	wf, err := schema.NewRegistry(&schema.Collection{Name: "workflow_runs", Singular: "Run", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CheckFrameworkTables(wf, nil); err == nil {
		t.Error("a collection named workflow_runs was accepted")
	}
}

// Medium 7. With DB_WORKFLOW_CONNECTION naming the default connection, a
// step's event inside a transaction names its workflow through the
// transaction, never from a second connection of the one-connection pool.
func TestAWorkflowsNameIsReadOnTheNamedDefaultConnection(t *testing.T) {
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.BackgroundWorkflows = []any{inTransaction{}}
	}, laravel.Options{Configure: func(cfg *config.Config, _ *config.Env) {
		main := cfg.Database.Connection
		main.MaxConnections = 1
		cfg.Database.Connections = map[string]config.Connection{"main": main}
		cfg.Database.Default = "main"
		cfg.Workflow.Connection = "main"
		cfg.Workflow.Store = "database"
	}}, nil)
	workflowTablesShared(t, client)
	if _, ok := workflow.From(client.Context()).Store().(*workflow.DatabaseStore); !ok {
		t.Skip("the database workflow store is not in use")
	}
	workflowtest.Start(client, inTransaction{}).AssertCompleted()
	got := events(t, client, audit.JobRetried)
	if len(got) != 1 || got[0].Data["job"] != "tests.in-transaction" {
		t.Fatalf("event %+v; want it to name the workflow", got)
	}
}

// directWrites is a job that writes straight to the store, twice, in a
// changeset it starts with InChangeset.
type directWrites struct{}

func (directWrites) JobName() string { return "tests.direct-writes" }

func (directWrites) Handle(ctx context.Context) error {
	ctx = version.InChangeset(ctx)
	for _, name := range []string{"Direct A", "Direct B"} {
		if _, err := engine.Store(pannier.From(ctx)).Create(ctx, access.SystemPrincipal(name), "articles", map[string]any{"title": name}); err != nil {
			return err
		}
	}
	return nil
}

// changesetOfActor returns the changeset of the version whose actor is name.
func changesetOfActor(t *testing.T, client *laraveltest.Client, name string) string {
	t.Helper()
	id, err := db.Table(version.Table).WhereEq("actor_name", name).Value[string](client.Context(), "changeset_id")
	if err != nil {
		t.Fatalf("the version by %s: %v", name, err)
	}
	return id
}

// Medium 8. A job's writes straight to the store, and InChangeset inside
// it, keep apart from the changeset of the request that ran it on the sync
// connection, whichever writes first; a changeset the job starts groups
// its own writes.
func TestAJobsDirectWritesKeepOutOfTheCallersChangeset(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Jobs: []any{directWrites{}}}, nil)
	ctx := version.WithChangeset(audit.WithOrigin(client.Context(), audit.Origin{Via: audit.Admin, IP: "203.0.113.9"}))
	write := func(actor string) {
		if _, err := engine.Store(pannier.From(ctx)).Create(ctx, access.SystemPrincipal(actor), "articles", map[string]any{"title": actor}); err != nil {
			t.Fatal(err)
		}
	}
	write("Caller before")
	if err := queue.DispatchSync(ctx, directWrites{}); err != nil {
		t.Fatal(err)
	}
	write("Caller after")
	caller := version.ChangesetOf(ctx)
	if got := changesetOfActor(t, client, "Caller before"); got != caller {
		t.Fatalf("the caller's first write is in %s, want %s", got, caller)
	}
	if got := changesetOfActor(t, client, "Caller after"); got != caller {
		t.Fatalf("the caller's write after the job is in %s, want %s", got, caller)
	}
	a, b := changesetOfActor(t, client, "Direct A"), changesetOfActor(t, client, "Direct B")
	if a == caller || a != b {
		t.Fatalf("the job's writes are in %s and %s, the caller's in %s; want one changeset of the job's own", a, b, caller)
	}
}

// Medium 9. Cancel refuses a payload of a format it does not know, which
// may keep a lock or a batch where it does not look.
func TestCancelRefusesAnUnknownPayloadFormat(t *testing.T) {
	client, _ := probeApp(t, map[string]string{"QUEUE_CONNECTION": "database"})
	for name, payload := range map[string]string{
		"version 2": `{"version":2,"id":"v-2","job":"tests.import-article","data":{}}`,
		"new key":   `{"version":1,"id":"k-1","job":"tests.import-article","data":{},"locks":{"unique":"x"}}`,
	} {
		row := queueRaw(t, client, payload)
		id := map[string]string{"version 2": "v-2", "new key": "k-1"}[name]
		if _, err := jobs.Cancel(client.Context(), ada, "database", row, id); err == nil {
			t.Errorf("%s: cancelled", name)
		}
		if n, _ := db.Table("jobs").WhereEq("id", row).Count(client.Context()); n != 1 {
			t.Errorf("%s: the job was deleted", name)
		}
	}
}

// Redaction. An event the first build of the Jobs tool wrote with the
// error's text is read without it, in the audit API and Activity.
func TestAnOldJobEventsErrorTextIsNotRead(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	if _, err := audit.Record(ctx, audit.Event{Event: audit.JobRetried, Subject: access.Jobs, SubjectID: "j-1", Outcome: audit.Failed,
		Data: map[string]any{"name": "tests.import-article", "reason": "550 mailbox ada.secret@example.com unavailable"}}.Actor(ada)); err != nil {
		t.Fatal(err)
	}
	list, err := audit.List(ctx, audit.Query{Events: []string{audit.JobRetried}})
	if err != nil || len(list) != 1 {
		t.Fatalf("events %+v %v", list, err)
	}
	if _, ok := list[0].Data["reason"]; ok || list[0].Data["name"] != "tests.import-article" {
		t.Fatalf("event data %+v; want no reason", list[0].Data)
	}
	api := client.WithToken(testkit.Token(t, client, "aud@example.com", "admin")).GetJSON("/api/v1/audit?event=job.retried").AssertOK()
	if strings.Contains(api.Body, "ada.secret") {
		t.Fatalf("the audit API: %s", api.Body)
	}
}
