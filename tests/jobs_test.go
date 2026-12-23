package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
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
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/testkit"
)

// Background work (ADR 0050, section 6): a queued job's and a workflow
// step's writes are recorded as theirs, Laravel Go's queue and workflow
// tables come with Pannier's migrations, and the Jobs tool lists, retries
// and cancels under @jobs, which "*" does not cover.

// importArticle is a job that writes an article as the system.
type importArticle struct {
	Title string `json:"title"`
}

func (importArticle) JobName() string { return "tests.import-article" }

func (j importArticle) Handle(ctx context.Context) error {
	_, err := pannier.From(ctx).System("Nightly import").Collection("articles").Create(ctx, map[string]any{"title": j.Title})
	return err
}

// ownOriginArticle is a job that sets an origin of its own before it
// writes, as a record action run from a job does.
type ownOriginArticle struct{}

func (ownOriginArticle) JobName() string { return "tests.own-origin" }

func (ownOriginArticle) Handle(ctx context.Context) error {
	ctx = audit.WithOrigin(ctx, audit.Origin{Via: audit.CLI, Note: "set by the job"})
	_, err := pannier.From(ctx).System("Own origin").Collection("articles").Create(ctx, map[string]any{"title": "Own"})
	return err
}

// holdBooking is a workflow whose step writes an article as the system,
// then sleeps an hour.
type holdBooking struct {
	Title string `json:"title"`
}

func (holdBooking) WorkflowName() string { return "tests.hold-booking" }

func (w holdBooking) Handle(run *workflow.Run) error {
	if err := run.Do("write", func(ctx context.Context) error {
		_, err := pannier.From(ctx).System("Release unpaid holds").Collection("articles").Create(ctx, map[string]any{"title": w.Title})
		return err
	}); err != nil {
		return err
	}
	return run.Sleep(time.Hour)
}

// changesetBy returns the changeset whose actor is name.
func changesetBy(t *testing.T, client *laraveltest.Client, name string) audit.Changeset {
	t.Helper()
	list, err := audit.ChangesetsSince(client.Context(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.ActorName == name {
			return c
		}
	}
	t.Fatalf("no changeset by %s in %+v", name, list)
	return audit.Changeset{}
}

func backgroundApp(t *testing.T, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.BackgroundWorkflows = []any{holdBooking{}}
	}, laravel.Options{Jobs: []any{importArticle{}, ownOriginArticle{}}}, env)
}

func TestAJobsWritesAreRecordedAsTheJobs(t *testing.T) {
	client, _ := backgroundApp(t, nil)
	client.Attempt(importArticle{Title: "From a job"}).AssertSucceeded()
	c := changesetBy(t, client, "Nightly import")
	if c.Via != audit.Job || c.Job != "tests.import-article" || c.JobID == "" || c.Host == "" {
		t.Fatalf("changeset %+v; want via job, the job's name and ID, the machine", c)
	}

	// Dispatched on the sync connection from a request's context, the job
	// still made the change.
	ctx := audit.WithOrigin(client.Context(), audit.Origin{Via: audit.Admin, IP: "203.0.113.9"})
	if err := queue.DispatchSync(ctx, importArticle{Title: "From a request"}); err != nil {
		t.Fatal(err)
	}
	list, _ := audit.ChangesetsSince(client.Context(), time.Now().Add(-time.Hour))
	jobs := 0
	for _, c := range list {
		if c.ActorName == "Nightly import" {
			if c.Via != audit.Job || c.IP != "" {
				t.Fatalf("a sync job's changeset %+v; want via job without the request's address", c)
			}
			jobs++
		}
	}
	if jobs != 2 {
		t.Fatalf("%d changesets by the job, want 2", jobs)
	}

	// An origin the job sets itself is kept.
	client.Attempt(ownOriginArticle{}).AssertSucceeded()
	if c := changesetBy(t, client, "Own origin"); c.Via != audit.CLI || c.Note != "set by the job" || c.Job != "" {
		t.Fatalf("own origin %+v; want the job's own", c)
	}
}

func TestAWorkflowStepsWritesAreRecordedAsTheWorkflows(t *testing.T) {
	client, _ := backgroundApp(t, nil)
	run := workflowtest.Start(client, holdBooking{Title: "Held"}).AssertSleeping()
	c := changesetBy(t, client, "Release unpaid holds")
	if c.Via != audit.Workflow || c.Job != "tests.hold-booking" || c.JobID != string(run.ID()) {
		t.Fatalf("changeset %+v; want via workflow, the workflow's name and run %s", c, run.ID())
	}

	// History marks the version "(process)"; Activity names the workflow.
	ada := browser(t, client, "ada@example.com", "admin")
	var found []struct {
		ID string `db:"id"`
	}
	if err := db.Table("articles").Select("id").WhereEq("title", "Held").Limit(1).GetInto(client.Context(), &found); err != nil || len(found) != 1 {
		t.Fatalf("article %v %v", found, err)
	}
	id := found[0].ID
	props, _ := inertiaProps(t, ada, "/admin/collections/articles/"+id)
	history := props["document"].(map[string]any)["history"].([]any)
	if v := history[0].(map[string]any); v["via"] != "workflow" || v["actor"] != "Release unpaid holds" {
		t.Fatalf("history %+v; want the version by the workflow", v)
	}
	props, _ = inertiaProps(t, ada, "/admin/activity")
	named := false
	for _, g := range props["groups"].([]any) {
		if m := g.(map[string]any); m["via"] == "workflow" && m["job"] == "tests.hold-booking" {
			named = true
		}
	}
	if !named {
		t.Fatalf("activity groups %+v; want one by the workflow", props["groups"])
	}
}

func hasTable(t *testing.T, client *laraveltest.Client, table string) bool {
	t.Helper()
	ok, err := lschema.HasTable(client.Context(), table)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestPannierCreatesTheQueueTables(t *testing.T) {
	plain := newClient(t)
	for _, table := range []string{"jobs", "failed_jobs", "job_batches", "job_batch_jobs"} {
		if !hasTable(t, plain, table) {
			t.Errorf("no %s table", table)
		}
	}
	// A fresh database shows that an application without workflows gets
	// none of their tables; on PostgreSQL the tests share one database,
	// migrated once with every test's migrations.
	if os.Getenv("PANNIER_TEST_DATABASE_URL") == "" && hasTable(t, plain, "workflow_runs") {
		t.Error("workflow tables for an application that lists no workflows")
	}
}

func TestPannierCreatesTheWorkflowTablesWhenListed(t *testing.T) {
	client, _ := backgroundApp(t, nil)
	// On PostgreSQL the tests share one database, migrated once by the
	// first test's application: the application's migrations include them.
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" {
		cms := pannier.MustNew(pannier.Config{BackgroundWorkflows: []any{holdBooking{}}})
		list, err := laravel.Migrations(laravel.Options{Packages: []laravel.Package{cms}, Env: config.NewEnv(map[string]string{"APP_ENV": "testing"})})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(list, func(m db.Migration) bool { return strings.HasSuffix(m.Name, "_create_workflow_tables") }) {
			t.Fatal("no workflow tables' migration for an application with workflows")
		}
		return
	}
	for _, table := range []string{"jobs", "failed_jobs", "workflow_runs", "workflow_steps", "workflow_waits", "workflow_resumes", "workflow_attributes"} {
		if !hasTable(t, client, table) {
			t.Errorf("no %s table for an application with workflows", table)
		}
	}
}

// failedJobError is a failed job's error that quotes what the admin must
// never show: a recipient and a signed address.
const failedJobError = "smtp: 550 mailbox ada.secret@example.com unavailable; GET https://pay.example.com/r?signature=SECRET-SIG-123 timed out"

// failJob keeps a failed job in failed_jobs as Laravel Go does, with a
// payload that names the job and holds what it was given.
func failJob(t *testing.T, client *laraveltest.Client, id, name, connection string) {
	t.Helper()
	payload := fmt.Sprintf(`{"version":1,"id":%q,"job":%q,"data":{"title":"Guest: Ada Lovelace"},"dispatched_at":%d}`, id, name, time.Now().Unix())
	if err := db.Table("failed_jobs").Insert(client.Context(), db.Values{
		"job_id": id, "connection": connection, "queue": "default", "payload": payload,
		"error": failedJobError, "failed_at": time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
}

// failedRow returns the row of the failure of the job id.
func failedRow(t *testing.T, client *laraveltest.Client, id string) int64 {
	t.Helper()
	row, err := db.Table("failed_jobs").WhereEq("job_id", id).Value[int64](client.Context(), "id")
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// retryURL is the address Retry posts to for the failure of the job id.
func retryURL(t *testing.T, client *laraveltest.Client, id string) string {
	t.Helper()
	return fmt.Sprintf("/admin/jobs/failed/%d/retry?id=%s", failedRow(t, client, id), id)
}

func rowCount(t *testing.T, client *laraveltest.Client, table string) int {
	t.Helper()
	n, err := db.Table(table).Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheJobsTool(t *testing.T) {
	client, _ := backgroundApp(t, map[string]string{"QUEUE_CONNECTION": "database"})
	ctx := client.Context()
	if _, err := queue.Delay(time.Hour).Dispatch(ctx, importArticle{Title: "Later"}); err != nil {
		t.Fatal(err)
	}
	failJob(t, client, "01a1cd68-56b9-7d71-b378-e1ee2d238aa1", "tests.import-article", "database")
	run := workflowtest.Start(client, holdBooking{Title: "Held"}).AssertSleeping()

	ada := browser(t, client, "ada@example.com", "admin")
	props, body := inertiaProps(t, ada, "/admin/jobs")
	o := props["overview"].(map[string]any)
	if o["driver"] != "database" || o["listed"] != true || o["queuedTotal"] != float64(1) || o["failedTotal"] != float64(1) {
		t.Fatalf("overview %+v", o)
	}
	queued := o["queued"].([]any)[0].(map[string]any)
	if queued["name"] != "tests.import-article" || queued["state"] != "delayed" || queued["connection"] != "database" {
		t.Fatalf("queued %+v", queued)
	}
	failed := o["failed"].([]any)[0].(map[string]any)
	problem, _ := failed["problem"].(map[string]any)
	if failed["name"] != "tests.import-article" || failed["retryable"] != true || problem["kind"] != "error" || problem["ref"] != "2d238aa1" {
		t.Fatalf("failed %+v", failed)
	}
	// Never what a job carries, nor its error's text.
	for _, secret := range []string{"Ada Lovelace", "Later", "ada.secret@example.com", "SECRET-SIG-123", "mailbox"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the page shows %q: %s", secret, body)
		}
	}
	props, _ = inertiaProps(t, ada, "/admin/jobs?tab=processes")
	runs := props["overview"].(map[string]any)["runs"].([]any)
	if len(runs) != 1 || runs[0].(map[string]any)["status"] != "waiting" || runs[0].(map[string]any)["workflow"] != "tests.hold-booking" {
		t.Fatalf("runs %+v", runs)
	}

	// Neither an editor nor a role that may do everything on every
	// collection opens it.
	editor := browser(t, client, "eve@example.com", "editor")
	editor.Get("/admin/jobs").AssertStatus(http.StatusForbidden)
	client.Command("pannier:role allcollections --label Everything --allow *=read,create,update,delete,publish").AssertSuccessful()
	every := browser(t, client, "cole@example.com", "allcollections")
	every.Get("/admin/jobs").AssertStatus(http.StatusForbidden)
	retry := retryURL(t, client, "01a1cd68-56b9-7d71-b378-e1ee2d238aa1")
	every.From("/admin/jobs").Post(retry, nil)
	if rowCount(t, client, "failed_jobs") != 1 {
		t.Fatal("a role without @jobs retried a job")
	}
	// Read alone lists them, and changes nothing.
	client.Command("pannier:role jobreader --label Jobs --allow @jobs=read").AssertSuccessful()
	reader := browser(t, client, "joy@example.com", "jobreader")
	props, _ = inertiaProps(t, reader, "/admin/jobs")
	if props["can"].(map[string]any)["update"].(map[string]any)["allowed"] != false {
		t.Fatalf("can %+v", props["can"])
	}
	reader.From("/admin/jobs").Post(retry, nil)
	reader.From("/admin/jobs").Post("/admin/jobs/processes/"+string(run.ID())+"/cancel", nil)
	if rowCount(t, client, "failed_jobs") != 1 || runStatus(t, client, run.ID()) != workflow.Waiting {
		t.Fatal("read on @jobs retried or cancelled")
	}
	if len(events(t, client, audit.JobRetried)) != 0 {
		t.Fatal("an event for a refused retry")
	}

	// Retry puts the failed job back on its queue.
	ada.From("/admin/jobs?tab=failed").Post(retry, nil).AssertRedirect("/admin/jobs?tab=failed")
	if rowCount(t, client, "failed_jobs") != 0 || rowCount(t, client, "jobs") != 2 {
		t.Fatalf("after Retry: %d failed, %d queued", rowCount(t, client, "failed_jobs"), rowCount(t, client, "jobs"))
	}
	retried := events(t, client, audit.JobRetried)
	if len(retried) != 1 || retried[0].Subject != access.Jobs || retried[0].SubjectID != "01a1cd68-56b9-7d71-b378-e1ee2d238aa1" ||
		retried[0].Data["name"] != "tests.import-article" || retried[0].ActorName != "ada@example.com" && retried[0].ActorKind != access.User {
		t.Fatalf("job.retried %+v", retried)
	}
	// The page, shown before, offers it again: the failure is gone.
	ada.From("/admin/jobs").Post(retry, nil).AssertRedirect("/admin/jobs").
		AssertSessionHas("pannier.error", "This failed job is no longer in the list: it was retried or dismissed meanwhile, or failed again.")
	if rowCount(t, client, "jobs") != 2 || len(events(t, client, audit.JobRetried)) != 1 {
		t.Fatal("a stale retry queued the job again")
	}

	// Cancel deletes a queued job that no worker holds.
	var rows []struct {
		ID int64 `db:"id"`
	}
	if err := db.Table("jobs").Select("id").OrderBy("id").GetInto(ctx, &rows); err != nil || len(rows) != 2 {
		t.Fatalf("jobs %v %v", rows, err)
	}
	// One a worker holds is refused.
	if _, err := db.Table("jobs").WhereEq("id", rows[1].ID).Update(ctx, db.Values{"reserved_at": time.Now().UTC(), "attempts": 1}); err != nil {
		t.Fatal(err)
	}
	ada.From("/admin/jobs").Delete(fmt.Sprintf("/admin/jobs/queued/database/%d?id=%s", rows[1].ID, queuedJobID(t, client, rows[1].ID))).AssertRedirect("/admin/jobs")
	// The row must still hold the job the page showed.
	ada.From("/admin/jobs").Delete(fmt.Sprintf("/admin/jobs/queued/database/%d?id=%s", rows[0].ID, queuedJobID(t, client, rows[1].ID))).AssertStatus(http.StatusNotFound)
	ada.From("/admin/jobs").Delete(fmt.Sprintf("/admin/jobs/queued/database/%d?id=%s", rows[0].ID, queuedJobID(t, client, rows[0].ID))).AssertRedirect("/admin/jobs")
	if n := rowCount(t, client, "jobs"); n != 1 {
		t.Fatalf("%d queued after Cancel, want the running one", n)
	}
	cancelled := events(t, client, audit.JobCancelled)
	if len(cancelled) != 1 || cancelled[0].Subject != access.Jobs || cancelled[0].Data["queue"] != "default" {
		t.Fatalf("job.cancelled %+v", cancelled)
	}

	// Cancel stops a waiting workflow run.
	ada.From("/admin/jobs?tab=processes").Post("/admin/jobs/processes/"+string(run.ID())+"/cancel", nil).AssertRedirect("/admin/jobs?tab=processes")
	info, _, err := workflow.Find(ctx, run.ID())
	if err != nil || info.Status != workflow.Cancelled || !strings.Contains(info.Error, "ada") {
		t.Fatalf("the run %+v %v; want cancelled, saying who cancelled it", info, err)
	}
	stopped := events(t, client, audit.WorkflowRunCancelled)
	if len(stopped) != 1 || stopped[0].SubjectID != string(run.ID()) || stopped[0].Data["name"] != "tests.hold-booking" {
		t.Fatalf("workflow_run.cancelled %+v", stopped)
	}
	// An ended run cannot be cancelled again, nor retried.
	ada.From("/admin/jobs?tab=processes").Post("/admin/jobs/processes/"+string(run.ID())+"/retry", nil).AssertRedirect("/admin/jobs?tab=processes")
	if len(events(t, client, audit.WorkflowRunRetried)) != 0 {
		t.Fatal("retried a cancelled run")
	}
}

func TestTheJobsToolSaysTheSyncQueueKeepsNothingWaiting(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	props, _ := inertiaProps(t, ada, "/admin/jobs")
	o := props["overview"].(map[string]any)
	if o["driver"] != "sync" || o["listed"] != false || o["failedKept"] != true || props["hasWorkflows"] != false {
		t.Fatalf("overview %+v, hasWorkflows %v", o, props["hasWorkflows"])
	}
	// A failed job on the sync connection runs again at once.
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238aa2"
	failJob(t, client, id, "tests.unknown", "sync")
	ada.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed")
	got := events(t, client, audit.JobRetried)
	if len(got) != 1 || got[0].Outcome != audit.Failed || got[0].Data["error_kind"] != "unknown" || got[0].Data["error_ref"] == "" {
		t.Fatalf("job.retried %+v; want a failed retry of a job the application does not know", got)
	}
	// The audit log keeps the error's kind and reference, never its text.
	if _, ok := got[0].Data["reason"]; ok {
		t.Fatalf("job.retried data %+v; want no error text", got[0].Data)
	}
	// Even "no type of that name" is not taken as proof that nothing ran
	// (it can come from the next job of a chain): the failure is kept,
	// marked uncertain, and offered for Dismiss only.
	if f := listedFailure(t, client, id); rowCount(t, client, "failed_jobs") != 1 || f.Retryable || !f.Dismissable ||
		f.Claim == nil || f.Claim.State != jobs.ClaimUncertain {
		t.Fatalf("failure %+v; want it kept, uncertain, offered for Dismiss only", f)
	}
	// No workflows: the processes' actions are not there.
	ada.From("/admin/jobs").Post("/admin/jobs/processes/x/cancel", nil).AssertStatus(http.StatusNotFound)
}

func runStatus(t *testing.T, client *laraveltest.Client, id workflow.RunID) workflow.Status {
	t.Helper()
	info, _, err := workflow.Find(client.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return info.Status
}

// queuedJobID returns the ID in the payload of the queued job in row.
func queuedJobID(t *testing.T, client *laraveltest.Client, row int64) string {
	t.Helper()
	payload, err := db.Table("jobs").WhereEq("id", row).Value[string](client.Context(), "payload")
	if err != nil {
		t.Fatal(err)
	}
	var h struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(payload), &h); err != nil {
		t.Fatal(err)
	}
	return h.ID
}

// workflowTablesShared makes sure the workflow tables exist on PostgreSQL,
// where the tests share one database, migrated once by the first test's
// application, which may list no workflows: inside the test's
// transaction, which rolls them back. On SQLite each test's database is
// migrated with its own application already.
func workflowTablesShared(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" && !hasTable(t, client, "workflow_runs") {
		if err := workflow.CreateTables(client.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
