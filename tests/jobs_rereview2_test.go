package tests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// The fixes of the Jobs tool's third review (ADR 0050, phase 4 part 1;
// ~/.t3/scratch/pannier/jobs-rereview-2.md), which made Retry simpler: a
// failure is retried while no claim exists for it, and any outcome that is
// not certain leaves an uncertain claim, which only Dismiss resolves. Each
// test fails without its fix.

// claimUncertain marks the failure in row, of the job id, as a retry that
// did not confirm, with token.
func claimUncertain(t *testing.T, client *laraveltest.Client, row int64, id, token string) {
	t.Helper()
	ctx := client.Context()
	if _, err := db.Table(jobs.ClaimsTable).WhereEq("failed_id", row).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(jobs.ClaimsTable).Insert(ctx, db.Values{"failed_id": row, "job_id": id, "token": token,
		"outcome": "uncertain", "claimed_at": time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

// High 1 and 2. Dismiss deletes the failure and its claim only for the
// claim the page showed: a stale page, a second administrator, or a page
// that showed an earlier claim dismisses nothing.
func TestDismissNeedsTheClaimThePageShowed(t *testing.T) {
	client, p := probeApp(t, nil)
	ctx := client.Context()
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad1"
	failJob(t, client, id, "tests.import-article", "probe")
	row := failedRow(t, client, id)

	// The page showed an earlier claim; a later one holds the failure now.
	claimUncertain(t, client, row, id, "earlier")
	shown := listedFailure(t, client, id).Claim.Token
	claimUncertain(t, client, row, id, "later")
	_, err := jobs.Dismiss(ctx, ada, row, id, shown)
	if refused, ok := jobs.IsRefused(err); !ok || !strings.Contains(refused.Error(), "changed since the page was loaded") {
		t.Fatalf("dismiss with an earlier claim's token: %v; want it refused", err)
	}
	if _, ok := failureOf(t, client, id); !ok || claimOf(t, client, row) != "uncertain" {
		t.Fatal("a stale Dismiss changed the failure or its claim")
	}

	// Two administrators confirm the same claim: the first dismisses it,
	// the second is told it is gone.
	first := browser(t, client, "ada@example.com", "admin")
	second := browser(t, client, "bob@example.com", "admin")
	url := fmt.Sprintf("/admin/jobs/failed/%d?id=%s&token=later", row, id)
	first.From("/admin/jobs?tab=failed").Delete(url).AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.status", "tests.import-article was dismissed from the list of failed jobs.")
	second.From("/admin/jobs?tab=failed").Delete(url).AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.error", "This failed job is no longer in the list: it was retried or dismissed meanwhile, or failed again.")
	if got := events(t, client, audit.JobDismissed); len(got) != 1 {
		t.Fatalf("%d job.dismissed events, want 1", len(got))
	}
	if p.count() != 0 {
		t.Fatal("Dismiss queued the job")
	}
	// Without a token, nothing is dismissed.
	failJob(t, client, id, "tests.import-article", "probe")
	claimUncertain(t, client, failedRow(t, client, id), id, "again")
	first.From("/admin/jobs?tab=failed").Delete(fmt.Sprintf("/admin/jobs/failed/%d?id=%s", failedRow(t, client, id), id)).
		AssertStatus(404)
	if _, ok := failureOf(t, client, id); !ok {
		t.Fatal("dismissed without a token")
	}
}

// High 2. A retry slower than ClaimPatience is shown as uncertain and can be
// dismissed while it runs; when it then settles, it finds its claim gone
// and changes nothing, whichever way the hand-off went.
func TestASlowRetryDismissedMeanwhileSettlesNothing(t *testing.T) {
	for _, pushErr := range []error{nil, errors.New("redis: i/o timeout")} {
		t.Run(fmt.Sprint(pushErr), func(t *testing.T) {
			client, p := probeApp(t, nil)
			ctx := client.Context()
			const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad2"
			failJob(t, client, id, "tests.import-article", "probe")
			row := failedRow(t, client, id)
			var dismissErr error
			p.next = func(ctx context.Context, _ []byte) error {
				// The push takes longer than the patience: another page shows
				// the claim as uncertain, and an administrator dismisses it.
				if _, err := db.Table(jobs.ClaimsTable).WhereEq("failed_id", row).
					Update(ctx, db.Values{"claimed_at": time.Now().UTC().Add(-2 * jobs.ClaimPatience)}); err != nil {
					return err
				}
				f := listedFailure(t, client, id)
				if !f.Dismissable {
					t.Errorf("a stale claim %+v; want it offered for Dismiss", f)
				}
				_, dismissErr = jobs.Dismiss(ctx, ada, row, id, f.Claim.Token)
				return pushErr
			}
			_, err := jobs.Retry(ctx, ada, row, id)
			if dismissErr != nil {
				t.Fatalf("dismiss: %v", dismissErr)
			}
			if (pushErr == nil) != (err == nil) {
				t.Fatalf("retry: %v", err)
			}
			if _, ok := failureOf(t, client, id); ok || claimOf(t, client, row) != "" || rowCount(t, client, jobs.ClaimsTable) != 0 {
				t.Fatal("the retry's settling brought back a failure or a claim Dismiss took")
			}
			if p.count() != 1 || len(events(t, client, audit.JobDismissed)) != 1 {
				t.Fatalf("%d pushes, %d dismissals; want one of each", p.count(), len(events(t, client, audit.JobDismissed)))
			}
		})
	}
}

// High 4. On SQLite, a failed jobs table without AUTOINCREMENT can number a
// new failure as the removed one, which a settling retry would then delete:
// Retry refuses such a table.
func TestRetryRefusesAFailedTableThatReusesIDs(t *testing.T) {
	client, p := probeApp(t, map[string]string{"DB_QUEUE_FAILED_TABLE": "plain_failed"})
	ctx := client.Context()
	if db.From(ctx).Dialect() != db.SQLite {
		t.Skip("PostgreSQL never numbers a row as a removed one")
	}
	if err := lschema.DropIfExists(ctx, "plain_failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Unprepared(ctx, `CREATE TABLE plain_failed (id INTEGER PRIMARY KEY, job_id VARCHAR(36) NOT NULL UNIQUE,
		connection VARCHAR(255) NOT NULL, queue VARCHAR(255) NOT NULL, payload TEXT NOT NULL, error TEXT NOT NULL, failed_at DATETIME NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad3"
	if err := db.Table("plain_failed").Insert(ctx, db.Values{"job_id": id, "connection": "probe", "queue": "default",
		"payload": `{"version":1,"id":"` + id + `","job":"tests.import-article","data":{}}`, "error": "boom", "failed_at": time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	f := listedFailure(t, client, id)
	if f.Retryable || f.Kept == nil || !strings.Contains(i18n.English(*f.Kept), "AUTOINCREMENT") {
		t.Fatalf("failure %+v; want not retryable, saying why", f)
	}
	if _, err := jobs.Retry(ctx, ada, f.Row, id); err == nil {
		t.Fatal("retried from a table that reuses row numbers")
	}
	if p.count() != 0 || rowCount(t, client, jobs.ClaimsTable) != 0 {
		t.Fatal("queued the job, or left a claim")
	}
}

// The claims live beside the failures, so they change in one transaction:
// failed jobs on another database connection are not retried here, while
// the default connection named by its name is the site's own.
func TestRetryNeedsTheFailedJobsOnTheSitesDatabase(t *testing.T) {
	for _, c := range []struct {
		failed  string
		refused bool
	}{{"reports", true}, {"main", false}} {
		t.Run(c.failed, func(t *testing.T) {
			p := &probe{}
			client, _ := testkit.NewAppWith(t, nil, laravel.Options{
				Jobs:             []any{importArticle{}},
				QueueConnections: map[string]queue.Connection{"probe": {Driver: p, Queue: "default"}},
				Configure: func(cfg *config.Config, _ *config.Env) {
					main := cfg.Database.Connection
					main.MaxConnections = 1
					cfg.Database.Connections = map[string]config.Connection{"main": main, "reports": main}
					cfg.Database.Default = "main"
					cfg.Queue.Failed.Connection = c.failed
				},
			}, nil)
			ctx := client.Context()
			const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad4"
			row := int64(1)
			if !c.refused {
				failJob(t, client, id, "tests.import-article", "probe")
				row = failedRow(t, client, id)
			}
			_, err := jobs.Retry(ctx, ada, row, id)
			refused, ok := jobs.IsRefused(err)
			if c.refused {
				if !ok || !strings.Contains(refused.Error(), "apart from the site's own") {
					t.Fatalf("retry of failed jobs on another connection: %v; want it refused", err)
				}
				return
			}
			if err != nil || p.count() != 1 {
				t.Fatalf("retry on the named default connection: %v, %d pushes", err, p.count())
			}
			if _, ok := failureOf(t, client, id); ok {
				t.Fatal("the failure stayed after a retry that settled")
			}
		})
	}
}

// sendsThenFails is a job that does its work, then returns an error from
// the next job of its chain, which this application does not know.
type sendsThenFails struct{}

var sent atomic.Int32

func (sendsThenFails) JobName() string { return "tests.sends-then-fails" }

func (sendsThenFails) Handle(context.Context) error {
	sent.Add(1)
	return fmt.Errorf("the next job of the chain: %w", &queue.UnknownJobError{Job: "tests.renamed"})
}

// High 5 and medium 8. A sync job that did its work and then returned an
// error, even one that names an unknown job, is uncertain: never offered
// Retry again, and the page never says it ran.
func TestASyncJobThatDidItsWorkIsNotOfferedAgain(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Jobs: []any{sendsThenFails{}}}, nil)
	sent.Store(0)
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad5"
	failJob(t, client, id, "tests.sends-then-fails", "sync")
	user := browser(t, client, "ada@example.com", "admin")
	res := user.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed")
	got := events(t, client, audit.JobRetried)
	if len(got) != 1 || got[0].Outcome != audit.Failed {
		t.Fatalf("job.retried %+v", got)
	}
	res.AssertSessionHas("pannier.error", fmt.Sprintf("Retrying tests.sends-then-fails finished with an error, so it may have run or been queued again. It stays in the list, marked: check the job before acting. Reference %s: the server log has why.", got[0].Data["error_ref"]))
	f := listedFailure(t, client, id)
	if f.Retryable || !f.Dismissable || f.Claim == nil || f.Claim.State != jobs.ClaimUncertain {
		t.Fatalf("failure %+v; want it uncertain, offered for Dismiss only", f)
	}
	user.From("/admin/jobs?tab=failed").Post(retryURL(t, client, id), nil).AssertRedirect("/admin/jobs?tab=failed").
		AssertSessionHas("pannier.error", "This job may have run or been queued again; check before acting. Once you have, dismiss it here, or retry it with the queue:retry command.")
	if sent.Load() != 1 {
		t.Fatalf("the job did its work %d times, want once", sent.Load())
	}
}

// Medium 6. Under APP_ENV=testing, a connection other than the default that
// cannot count its jobs cannot be told from a discarding one, as Laravel Go
// sends a retry to its own driver: here, the sync connection replaced with
// a discarding driver.
func TestRetryRefusesAnOverriddenSyncConnectionInTesting(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{
		Jobs:             []any{importArticle{}},
		QueueConnections: map[string]queue.Connection{"sync": {Driver: queue.DiscardDriver, Queue: "default"}},
	}, map[string]string{"QUEUE_CONNECTION": "database"})
	const id = "01a1cd68-56b9-7d71-b378-e1ee2d238ad6"
	failJob(t, client, id, "tests.import-article", "sync")
	f := listedFailure(t, client, id)
	if f.Retryable || f.Kept == nil || !strings.Contains(i18n.English(*f.Kept), "cannot say whether it keeps jobs") {
		t.Fatalf("failure %+v; want not retryable, saying why", f)
	}
	if _, err := jobs.Retry(client.Context(), ada, failedRow(t, client, id), id); err == nil {
		t.Fatal("retried onto a connection that may discard")
	}
	if _, ok := failureOf(t, client, id); !ok {
		t.Fatal("the failure was forgotten")
	}
}

// Medium 7. Pannier reserves the framework tables its migrations create:
// those on the site's own database, as the configuration names them.
func TestReservedTablesAreOnTheSitesDatabase(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	base := func(queues map[string]config.QueueConnection) *config.Config {
		return &config.Config{Database: config.Database{Default: "main"}, Queue: config.Queue{Connections: queues}}
	}
	// A queue on a reporting database may have a collection's name.
	if err := store.CheckFrameworkTables(reg, base(map[string]config.QueueConnection{
		"reports": {Driver: "database", Connection: "reporting", Table: "articles"}})); err != nil {
		t.Errorf("a queue table on another database: %v; want the collection accepted", err)
	}
	// One on the site's own database may not, named by the default's name
	// or by none.
	for _, connection := range []string{"", "main"} {
		if err := store.CheckFrameworkTables(reg, base(map[string]config.QueueConnection{
			"reports": {Driver: "database", Connection: connection, Table: "articles"}})); err == nil {
			t.Errorf("a queue table on %q: want the collection refused", connection)
		}
	}
	// The database connection keeps its table whatever its driver now, as
	// the migration creates it.
	names := map[string]bool{}
	for _, tbl := range store.FrameworkTables(base(map[string]config.QueueConnection{"database": {Driver: "redis", Table: "custom_jobs"}})) {
		names[tbl.Name] = true
	}
	if !names["custom_jobs"] || names["jobs"] {
		t.Errorf("reserved %v; want custom_jobs, not jobs", names)
	}
	// Failed jobs on another database are not the site's.
	cfg := base(nil)
	cfg.Queue.Failed.Connection = "reporting"
	for _, tbl := range store.FrameworkTables(cfg) {
		if tbl.Kind == store.TableFailed {
			t.Errorf("reserved %s on another database", tbl.Name)
		}
	}
}

// The release review: a Laravel Go table renamed into Pannier's own names
// (pannier_…) is refused at start-up, so no Pannier migration can create,
// change or drop a table the application keeps its jobs in.
func TestAFrameworkTableMayNotTakePanniersNames(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Database: config.Database{Default: "main"}}
	cfg.Queue.Failed.Table = "pannier_job_retries"
	if err := store.CheckFrameworkTables(reg, cfg); err == nil || !strings.Contains(err.Error(), "pannier_job_retries") {
		t.Fatalf("a failed jobs table named pannier_job_retries: %v; want refused", err)
	}
	cfg.Queue.Failed.Table = "app_failed_jobs"
	if err := store.CheckFrameworkTables(reg, cfg); err != nil {
		t.Fatalf("a failed jobs table of the application's own name: %v", err)
	}
}
