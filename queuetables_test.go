package pannier_test

import (
	"context"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// A table of something else in the queue table's place, such as a
// collection's, is refused by the migration that would take it for the
// queue's (ADR 0050, section 6), saying how to give the queue's table
// another name.
func TestTheQueueMigrationRefusesAnotherTable(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"DB_QUEUE_TABLE": "openings_test"})
	ctx := client.Context()
	if err := schema.DropIfExists(ctx, "openings_test"); err != nil {
		t.Fatal(err)
	}
	if err := schema.Create(ctx, "openings_test", func(t *schema.Blueprint) {
		t.ID()
		t.String("title")
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = schema.DropIfExists(context.WithoutCancel(ctx), "openings_test") })
	if err := pannier.QueueTablesMigration.Run(ctx); err == nil || !strings.Contains(err.Error(), "DB_QUEUE_TABLE") {
		t.Fatalf("the migration with a content table in the queue's place: %v", err)
	}
	// Laravel Go's own table passes, and is left alone.
	if err := schema.Drop(ctx, "openings_test"); err != nil {
		t.Fatal(err)
	}
	if err := pannier.QueueTablesMigration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pannier.QueueTablesMigration.Run(ctx); err != nil {
		t.Fatalf("again: %v", err)
	}
}

// A table in a framework table's place must have its columns and
// unique keys, not one of its columns.
func TestTheQueueMigrationChecksTheWholeTable(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"DB_QUEUE_TABLE": "partial_jobs", "DB_QUEUE_FAILED_TABLE": "keyless_failed"})
	ctx := client.Context()
	for _, name := range []string{"partial_jobs", "keyless_failed"} {
		if err := schema.DropIfExists(ctx, name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = schema.DropIfExists(context.WithoutCancel(ctx), name) })
	}
	// A table with the column the first check looked for, and little else.
	if err := schema.Create(ctx, "partial_jobs", func(t *schema.Blueprint) {
		t.ID()
		t.Timestamp("available_at")
	}); err != nil {
		t.Fatal(err)
	}
	if err := pannier.QueueTablesMigration.Run(ctx); err == nil || !strings.Contains(err.Error(), "payload") {
		t.Fatalf("a partial queue table: %v; want it refused, naming a missing column", err)
	}
	if err := schema.Drop(ctx, "partial_jobs"); err != nil {
		t.Fatal(err)
	}
	// Every column of the failed jobs' table, without its unique job ID.
	if err := schema.Create(ctx, "keyless_failed", func(t *schema.Blueprint) {
		t.ID()
		t.String("job_id")
		t.String("connection")
		t.String("queue")
		t.LongText("payload")
		t.LongText("error")
		t.Timestamp("failed_at")
	}); err != nil {
		t.Fatal(err)
	}
	if err := pannier.QueueTablesMigration.Run(ctx); err == nil || !strings.Contains(err.Error(), "unique key on job_id") {
		t.Fatalf("a failed jobs table without its key: %v; want it refused", err)
	}
}

// The queue migration creates exactly the tables Pannier reserves
// (store.FrameworkTablesOf): every database queue's on the site's own
// database, none on another connection (ADR 0050, section 6; the Jobs
// tool's third review, medium 7).
func TestTheQueueMigrationCreatesTheReservedTables(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Configure: func(cfg *config.Config, _ *config.Env) {
		main := cfg.Database.Connection
		cfg.Database.Connections = map[string]config.Connection{"main": main, "elsewhere": main}
		cfg.Database.Default = "main"
		cfg.Queue.Connections["reports"] = config.QueueConnection{Driver: "database", Table: "reports_jobs", Queue: "default"}
		cfg.Queue.Connections["remote"] = config.QueueConnection{Driver: "database", Connection: "elsewhere", Table: "remote_jobs", Queue: "default"}
	}}, nil)
	ctx := client.Context()
	for _, name := range []string{"reports_jobs", "remote_jobs"} {
		t.Cleanup(func() { _ = schema.DropIfExists(context.WithoutCancel(ctx), name) })
	}
	if err := pannier.QueueTablesMigration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	reserved := map[string]bool{}
	for _, tbl := range store.FrameworkTablesOf(ctx) {
		reserved[tbl.Name] = true
		if tbl.Kind == store.TableWorkflow || tbl.Kind == store.TableCache || tbl.Kind == store.TableCacheLocks {
			continue
		}
		if ok, err := schema.HasTable(ctx, tbl.Name); err != nil || !ok {
			t.Errorf("the reserved table %s was not created (%v)", tbl.Name, err)
		}
	}
	if !reserved["reports_jobs"] || reserved["remote_jobs"] {
		t.Errorf("reserved %v; want reports_jobs, not remote_jobs", reserved)
	}
	if ok, _ := schema.HasTable(ctx, "remote_jobs"); ok {
		t.Error("the migration created another database's queue table on the site's")
	}
}
