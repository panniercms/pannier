package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
	"go.laravel.com/workflowtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes of the Jobs tool's review (ADR 0050, phase 4 part 1): each
// test fails without its fix.

// probe is a queue driver that counts what it is given, and on the next
// push does what the test asks first: another request's Retry, a worker
// that fails the job at once, or a server that refuses it.
type probe struct {
	mu     sync.Mutex
	pushes int
	next   func(ctx context.Context, payload []byte) error
}

func (p *probe) Push(ctx context.Context, _ string, payload []byte, _ time.Duration) error {
	p.mu.Lock()
	p.pushes++
	next := p.next
	p.next = nil
	p.mu.Unlock()
	if next != nil {
		return next(ctx, payload)
	}
	return nil
}

func (p *probe) Reserve(context.Context, []string) (queue.Reserved, error) { return nil, nil }
func (p *probe) Clear(context.Context, string) (int64, error)              { return 0, nil }

// Sizes makes the probe a driver that keeps jobs (queue.Sizer), which the
// Jobs tool retries onto.
func (p *probe) Sizes(context.Context, string) (queue.Sizes, error) { return queue.Sizes{}, nil }

func (p *probe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pushes
}

func probeApp(t *testing.T, env map[string]string) (*laraveltest.Client, *probe) {
	t.Helper()
	p := &probe{}
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.BackgroundWorkflows = []any{holdBooking{}, inTransaction{}, stepWithChild{}}
	}, laravel.Options{
		Jobs:             []any{importArticle{}, ownOriginArticle{}},
		QueueConnections: map[string]queue.Connection{"probe": {Driver: p, Queue: "default"}},
	}, env)
	return client, p
}

var ada = access.Principal{Kind: access.User, ID: "ada", Name: "ada@example.com"}

func failureOf(t *testing.T, client *laraveltest.Client, id string) (string, bool) {
	t.Helper()
	var rows []struct {
		Error string `db:"error"`
	}
	if err := db.Table("failed_jobs").Select("error").WhereEq("job_id", id).GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return "", false
	}
	return rows[0].Error, true
}

// 1. A second Retry that arrives while the first dispatches finds the
// failure claimed, so the job is queued once; and a failure the job's next
// attempt records at once is kept.
func TestRetryClaimsTheFailureOnce(t *testing.T) {
	client, p := probeApp(t, nil)
	ctx := client.Context()
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ab1"
	failJob(t, client, id, "tests.import-article", "probe")
	var second error
	row := failedRow(t, client, id)
	p.next = func(ctx context.Context, _ []byte) error {
		_, second = jobs.Retry(ctx, ada, row, id)
		return nil
	}
	if _, err := jobs.Retry(ctx, ada, row, id); err != nil {
		t.Fatal(err)
	}
	if p.count() != 1 {
		t.Fatalf("the job was queued %d times, want once", p.count())
	}
	if _, ok := jobs.IsRefused(second); !ok {
		t.Fatalf("the second retry: %v; want it refused, the failure claimed", second)
	}

	// A worker that fails the job again before Retry returns, which
	// records its failure as Laravel Go's does (queue/failed.go): it
	// replaces the failure of the same job ID with its own, which stays.
	failJob(t, client, id, "tests.import-article", "probe")
	p.next = func(ctx context.Context, payload []byte) error {
		if _, err := db.Table("failed_jobs").WhereEq("job_id", id).Delete(ctx); err != nil {
			return err
		}
		return db.Table("failed_jobs").Insert(ctx, db.Values{"job_id": id, "connection": "probe", "queue": "default",
			"payload": string(payload), "error": "failed again", "failed_at": time.Now().UTC()})
	}
	if _, err := jobs.Retry(ctx, ada, failedRow(t, client, id), id); err != nil {
		t.Fatal(err)
	}
	if e, ok := failureOf(t, client, id); !ok || e != "failed again" {
		t.Fatalf("the new failure: %q %v; want it kept", e, ok)
	}
}

// 1. Retries at once from several requests queue the job once.
func TestSimultaneousRetriesQueueOnce(t *testing.T) {
	client, p := probeApp(t, nil)
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ab2"
	failJob(t, client, id, "tests.import-article", "probe")
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	row := failedRow(t, client, id)
	for range 8 {
		wg.Go(func() {
			if _, err := jobs.Retry(client.Context(), ada, row, id); err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if won != 1 || p.count() != 1 {
		t.Fatalf("%d retries succeeded and %d pushes; want one of each", won, p.count())
	}
	if retried := events(t, client, audit.JobRetried); len(retried) != 1 {
		t.Fatalf("%d job.retried events, want 1", len(retried))
	}
}

// 2 and 9. A dispatch that fails keeps the failure as it was, says it was
// not queued, and keeps the error's text in the server log only.
func TestARetryThatCannotDispatchKeepsTheFailure(t *testing.T) {
	client, p := probeApp(t, nil)
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ab3"
	failJob(t, client, id, "tests.import-article", "probe")
	p.next = func(context.Context, []byte) error {
		return errors.New("redis: dial redis://:SECRET-PASS@cache.internal:6379: connection refused")
	}
	user := browser(t, client, "ada@example.com", "admin")
	res := user.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed")
	if e, ok := failureOf(t, client, id); !ok || e != failedJobError {
		t.Fatalf("the failure %q %v; want it kept as it was", e, ok)
	}
	got := events(t, client, audit.JobRetried)
	if len(got) != 1 || got[0].Outcome != audit.Failed || got[0].Data["error_kind"] != jobs.KindDispatch || got[0].Data["error_ref"] == "" {
		t.Fatalf("job.retried %+v", got)
	}
	// A queue server's error does not say whether it took the job: the
	// failure is kept, marked, and the reference finds the error in the
	// server log.
	res.AssertSessionHas("pannier.error", fmt.Sprintf("Retrying tests.import-article finished with an error, so it may have run or been queued again. It stays in the list, marked: check the job before acting. Reference %s: the server log has why.", got[0].Data["error_ref"]))
	data, _ := json.Marshal(got[0])
	if strings.Contains(string(data), "SECRET") {
		t.Fatalf("the audit event holds the error's text: %s", data)
	}
	// Nor does the audit API give it to a reader of the log.
	api := client.WithToken(testkit.Token(t, client, "aud@example.com", "admin")).GetJSON("/api/v1/audit?event=job.retried").AssertOK()
	if !strings.Contains(api.Body, "error_ref") || strings.Contains(api.Body, "SECRET") {
		t.Fatalf("the audit API: %s; want the reference, never the error's text", api.Body)
	}
}

// 9. A connection that throws jobs away is not retried onto.
func TestRetryRefusesADiscardingConnection(t *testing.T) {
	client, _ := probeApp(t, nil)
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ab4"
	failJob(t, client, id, "tests.import-article", "discard")
	_, err := jobs.Retry(client.Context(), ada, failedRow(t, client, id), id)
	if _, ok := jobs.IsRefused(err); !ok {
		t.Fatalf("retry onto discard: %v; want refused", err)
	}
	if _, ok := failureOf(t, client, id); !ok {
		t.Fatal("the failure was forgotten")
	}
	user := browser(t, client, "ada@example.com", "admin")
	props, _ := inertiaProps(t, user, "/admin/jobs?tab=failed")
	f := props["overview"].(map[string]any)["failed"].([]any)[0].(map[string]any)
	if f["retryable"] != false || !strings.Contains(f["why"].(string), "throws jobs away") {
		t.Fatalf("failed %+v; want not retryable, saying why", f)
	}
}

// queueRaw adds a job to the jobs table as Laravel Go's database queue
// does, with payload, and returns its row.
func queueRaw(t *testing.T, client *laraveltest.Client, payload string) int64 {
	t.Helper()
	now := time.Now().UTC()
	if err := db.Table("jobs").Insert(client.Context(), db.Values{"queue": "default", "payload": payload, "attempts": 0,
		"available_at": now, "created_at": now}); err != nil {
		t.Fatal(err)
	}
	row, err := db.Table("jobs").Max[int64](client.Context(), "id")
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// 3. Cancel refuses a job whose state elsewhere the delete would leave
// wrong, and one it cannot read.
func TestCancelRefusesJobsWithStateElsewhere(t *testing.T) {
	client, _ := probeApp(t, map[string]string{"QUEUE_CONNECTION": "database"})
	mail := "github.com/panniercms/pannier.SendSubmissionMail"
	for name, payload := range map[string]string{
		"unique":     `{"version":1,"id":"u-1","job":"tests.import-article","data":{},"unique":{"id":"x","ttl":1}}`,
		"batched":    `{"version":1,"id":"b-1","job":"tests.import-article","data":{},"batch":"01b"}`,
		"debounced":  `{"version":1,"id":"d-1","job":"tests.import-article","data":{},"debounce_id":"k"}`,
		"submission": `{"version":1,"id":"m-1","job":"` + mail + `","data":{"id":"x"}}`,
		"unreadable": `not json`,
	} {
		row := queueRaw(t, client, payload)
		id := ""
		var h struct {
			ID string `json:"id"`
		}
		if json.Unmarshal([]byte(payload), &h) == nil {
			id = h.ID
		}
		_, err := jobs.Cancel(client.Context(), ada, "database", row, id)
		if _, ok := jobs.IsRefused(err); !ok {
			t.Errorf("%s: %v; want refused", name, err)
		}
		if n, _ := db.Table("jobs").WhereEq("id", row).Count(client.Context()); n != 1 {
			t.Errorf("%s: cancelled", name)
		}
	}
	// The page says why, and offers no Cancel.
	user := browser(t, client, "ada@example.com", "admin")
	props, _ := inertiaProps(t, user, "/admin/jobs")
	for _, q := range props["overview"].(map[string]any)["queued"].([]any) {
		if m := q.(map[string]any); m["why"] == "" {
			t.Errorf("queued %+v; want why it cannot be cancelled", m)
		}
	}
}

// 8. Cancel reaches only the jobs the tool lists: the default
// connection's.
func TestCancelOnlyTheListedConnection(t *testing.T) {
	client, _ := probeApp(t, nil) // the sync connection is the default
	row := queueRaw(t, client, `{"version":1,"id":"j-1","job":"tests.import-article","data":{}}`)
	user := browser(t, client, "ada@example.com", "admin")
	user.From("/admin/jobs").Delete(fmt.Sprintf("/admin/jobs/queued/database/%d?id=j-1", row)).AssertStatus(http.StatusNotFound)
	if n, _ := db.Table("jobs").WhereEq("id", row).Count(client.Context()); n != 1 {
		t.Fatal("cancelled a job on a connection the tool does not list")
	}
}

// 12. A reservation older than the lease is a stopped worker's: shown as
// stalled, not running, and not cancelled.
func TestALapsedReservationIsStalled(t *testing.T) {
	client, _ := probeApp(t, map[string]string{"QUEUE_CONNECTION": "database"})
	row := queueRaw(t, client, `{"version":1,"id":"s-1","job":"tests.import-article","data":{}}`)
	if _, err := db.Table("jobs").WhereEq("id", row).Update(client.Context(), db.Values{
		"reserved_at": time.Now().UTC().Add(-2 * queue.Lease), "attempts": 1}); err != nil {
		t.Fatal(err)
	}
	o, err := jobs.Read(client.Context(), jobs.Options{})
	if err != nil || len(o.Queued) != 1 || o.Queued[0].State != jobs.Stalled {
		t.Fatalf("queued %+v %v; want stalled", o.Queued, err)
	}
	if _, err := jobs.Cancel(client.Context(), ada, "database", row, "s-1"); err == nil {
		t.Fatal("cancelled a stalled job")
	}
}

// 10. Unfinished lists a waiting run however many runs ended after it.
func TestUnfinishedOutlastsTheLimit(t *testing.T) {
	client, _ := probeApp(t, nil)
	waiting := workflowtest.Start(client, holdBooking{Title: "Waits"}).AssertSleeping()
	for i := range jobs.Limit + 2 {
		run := workflowtest.Start(client, holdBooking{Title: fmt.Sprintf("Ended %d", i)}).AssertSleeping()
		if _, err := workflow.Cancel(client.Context(), run.ID(), "test"); err != nil {
			t.Fatal(err)
		}
	}
	o, err := jobs.Read(client.Context(), jobs.Options{Workflows: true, Runs: jobs.Unfinished})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Runs) != 1 || o.Runs[0].ID != string(waiting.ID()) {
		t.Fatalf("unfinished runs %+v; want the waiting one", o.Runs)
	}
}

// inTransaction is a workflow whose step records an event inside a
// transaction, before anything else names the run's workflow.
type inTransaction struct{}

func (inTransaction) WorkflowName() string { return "tests.in-transaction" }

func (inTransaction) Handle(run *workflow.Run) error {
	return run.Do("record", func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return db.Transaction(ctx, func(tx context.Context) error {
			_, err := audit.Record(tx, audit.Event{Event: audit.JobRetried, Subject: access.Jobs, SubjectID: "x",
				Data: map[string]any{}}.Actor(access.SystemPrincipal("In a transaction")))
			return err
		})
	})
}

// 5. A step's event inside a transaction names its workflow, read through
// the transaction: SQLite's one connection is the transaction's, and a
// read from the pool would wait for it.
func TestAWorkflowsNameIsReadInsideTheTransaction(t *testing.T) {
	client, _ := probeApp(t, map[string]string{"WORKFLOW_STORE": "database"})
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

// stepWithChild is a workflow whose step writes, runs a job on the sync
// connection that writes, and writes again.
type stepWithChild struct{}

func (stepWithChild) WorkflowName() string { return "tests.step-with-child" }

func (stepWithChild) Handle(run *workflow.Run) error {
	return run.Do("write", func(ctx context.Context) error {
		if _, err := pannier.From(ctx).System("Step before").Collection("articles").Create(ctx, map[string]any{"title": "Before"}); err != nil {
			return err
		}
		if err := queue.DispatchSync(ctx, importArticle{Title: "Child"}); err != nil {
			return err
		}
		_, err := pannier.From(ctx).System("Step after").Collection("articles").Create(ctx, map[string]any{"title": "After"})
		return err
	})
}

// 7. A job a step runs on the sync connection writes as the job; the step
// before and after it as the workflow.
func TestAStepsSyncJobIsTheJobs(t *testing.T) {
	client, _ := probeApp(t, nil)
	workflowtest.Start(client, stepWithChild{}).AssertCompleted()
	for actor, want := range map[string]audit.Via{"Step before": audit.Workflow, "Nightly import": audit.Job, "Step after": audit.Workflow} {
		c := changesetBy(t, client, actor)
		if c.Via != want {
			t.Errorf("%s: %+v; want via %s", actor, c, want)
		}
	}
	if c := changesetBy(t, client, "Nightly import"); c.Job != "tests.import-article" {
		t.Errorf("the child's changeset %+v; want the job's name", c)
	}
}

// 6. A job run on the sync connection from a request's changeset writes
// in a changeset of its own, before or after the request's writes.
func TestASyncJobDoesNotJoinTheCallersChangeset(t *testing.T) {
	client, _ := probeApp(t, nil)
	ctx := version.WithChangeset(audit.WithOrigin(client.Context(), audit.Origin{Via: audit.Admin, IP: "203.0.113.9"}))
	write := func(actor, title string) {
		if _, err := pannier.From(ctx).System(actor).Collection("articles").Create(ctx, map[string]any{"title": title}); err != nil {
			t.Fatal(err)
		}
	}
	// The job first, then the request.
	if err := queue.DispatchSync(ctx, importArticle{Title: "Job first"}); err != nil {
		t.Fatal(err)
	}
	write("Caller", "Caller after")
	if c := changesetBy(t, client, "Nightly import"); c.Via != audit.Job || c.ID == version.ChangesetOf(ctx) {
		t.Fatalf("the job's changeset %+v; want its own, via job", c)
	}
	if c := changesetBy(t, client, "Caller"); c.Via != audit.Admin || c.ID != version.ChangesetOf(ctx) {
		t.Fatalf("the caller's changeset %+v; want the request's, via admin", c)
	}
}

// 4. A collection named like one of Laravel Go's tables is refused at
// start-up and by the plan, which never drops the table's columns; and the
// migration refuses a table of something else in the queue table's place.
func TestACollectionCannotTakeAFrameworkTable(t *testing.T) {
	jobsCollection := &schema.Collection{Name: "jobs", Singular: "Job", Fields: []*schema.Field{schema.Text("title")}}
	reg, err := schema.NewRegistry(jobsCollection)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CheckFrameworkTables(reg, nil); err == nil || !strings.Contains(err.Error(), "DB_QUEUE_TABLE") {
		t.Fatalf("start-up check: %v; want the collection refused, naming DB_QUEUE_TABLE", err)
	}
	cfg := &config.Config{Queue: config.Queue{Connections: map[string]config.QueueConnection{"database": {Driver: "database", Table: "queue_jobs"}}}}
	if err := store.CheckFrameworkTables(reg, cfg); err != nil {
		t.Fatalf("with DB_QUEUE_TABLE=queue_jobs: %v", err)
	}
	cms := pannier.MustNew(pannier.Config{Collections: []*schema.Collection{jobsCollection}})
	if _, err := laravel.Migrations(laravel.Options{Packages: []laravel.Package{cms}, Env: config.NewEnv(map[string]string{"APP_ENV": "testing"})}); err == nil ||
		!strings.Contains(err.Error(), `collection "jobs"`) {
		t.Fatalf("the application started with a collection called jobs: %v", err)
	}

	// The plan: the queue's jobs table exists, and a collection named like
	// it is refused whole, never a column dropped.
	client := newClient(t)
	plan, err := store.PlanMigration(client.Context(), reg)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Refused() || plan.Destructive() {
		t.Fatalf("plan %s; want refused, nothing dropped", plan)
	}

}
