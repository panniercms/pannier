package pannier_test

import (
	"context"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// The 0.3 final review, high 1: two of Laravel Go's tables of different
// columns given one name, such as DB_QUEUE_TABLE=failed_jobs, stop the
// application at start-up, naming both settings, rather than one of them
// silently losing its table. Queues sharing one jobs table still pass.
func TestTwoFrameworkTablesOfOneNameAreRefused(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	queues := func(table string) *config.Config {
		return &config.Config{Database: config.Database{Default: "main"}, Queue: config.Queue{Connections: map[string]config.QueueConnection{
			"database": {Driver: "database", Table: table}}}}
	}
	err = store.CheckFrameworkTables(reg, queues("failed_jobs"))
	if err == nil || !strings.Contains(err.Error(), "DB_QUEUE_TABLE") || !strings.Contains(err.Error(), "DB_QUEUE_FAILED_TABLE") {
		t.Errorf("DB_QUEUE_TABLE=failed_jobs: %v; want refused, naming both settings", err)
	}
	// Compared without regard to case, as SQLite compares them.
	if err := store.CheckFrameworkTables(reg, queues("Cache")); err == nil || !strings.Contains(err.Error(), "DB_CACHE_TABLE") {
		t.Errorf("DB_QUEUE_TABLE=Cache: %v; want refused, naming DB_CACHE_TABLE", err)
	}
	// A fixed name: the setting is the one to change.
	if err := store.CheckFrameworkTables(reg, queues("workflow_runs")); err == nil ||
		!strings.Contains(err.Error(), "DB_QUEUE_TABLE") || !strings.Contains(err.Error(), "workflows") {
		t.Errorf("DB_QUEUE_TABLE=workflow_runs: %v; want refused, naming the setting and the workflows", err)
	}
	// Two queues of one jobs table are one table.
	shared := queues("site_jobs")
	shared.Queue.Connections["reports"] = config.QueueConnection{Driver: "database", Table: "site_jobs"}
	if err := store.CheckFrameworkTables(reg, shared); err != nil {
		t.Errorf("two queues sharing site_jobs: %v; want accepted", err)
	}
	// Failed jobs on another database have a table of their own there.
	elsewhere := queues("failed_jobs")
	elsewhere.Queue.Failed.Connection = "reporting"
	if err := store.CheckFrameworkTables(reg, elsewhere); err != nil {
		t.Errorf("failed jobs on another database: %v; want accepted", err)
	}

	// The application does not start, so no migration runs; and the
	// refusal is the only error, not also the pannier mailer that
	// MAIL_MAILER names (the review's finding 5).
	cms := pannier.MustNew(pannier.Config{Collections: []*schema.Collection{
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{schema.Text("title")}}}})
	_, err = laravel.New(laravel.Options{Packages: []laravel.Package{cms}, Env: config.NewEnv(map[string]string{
		"APP_ENV": "testing", "QUEUE_CONNECTION": "database", "DB_QUEUE_TABLE": "failed_jobs", "MAIL_MAILER": "pannier"})})
	if err == nil || !strings.Contains(err.Error(), "DB_QUEUE_FAILED_TABLE") {
		t.Fatalf("the application started with DB_QUEUE_TABLE=failed_jobs: %v", err)
	}
	if strings.Contains(err.Error(), "MAIL_MAILER") {
		t.Errorf("the refusal came with a mailer error: %v", err)
	}
}

// The 0.3 final review, medium 3: the workflow tables are one set. Some
// without the others is an error naming the missing ones, not a migration
// recorded as done; none are created together; all pass.
func TestTheWorkflowMigrationNeedsTheWholeSet(t *testing.T) {
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, nil)
	ctx := client.Context()
	tables := []string{"workflow_runs", "workflow_steps", "workflow_waits", "workflow_resumes", "workflow_attributes"}
	dropAll := func() {
		for _, name := range tables {
			if err := lschema.DropIfExists(context.WithoutCancel(ctx), name); err != nil {
				t.Fatal(err)
			}
		}
	}
	dropAll()
	t.Cleanup(dropAll)
	// Laravel Go's workflow_runs, alone.
	if err := lschema.Create(ctx, "workflow_runs", func(table *lschema.Blueprint) {
		table.String("id").Length(36).Primary()
		table.String("workflow")
		table.LongText("input")
		table.LongText("context")
		table.String("connection")
		table.String("queue")
		table.String("status").Length(16)
		table.LongText("output").Nullable()
		table.Text("error").Nullable()
		table.Timestamp("wake_at").Nullable()
		table.Timestamp("leased_until").Nullable()
		table.String("lease_token").Length(36).Nullable()
		table.Timestamp("created_at")
		table.Timestamp("finished_at").Nullable()
		table.String("unique_key").Nullable().Unique()
		table.Boolean("purge_data").Default(false)
	}); err != nil {
		t.Fatal(err)
	}
	err := pannier.WorkflowTablesMigration.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "workflow_attributes") || !strings.Contains(err.Error(), "workflow_steps") {
		t.Fatalf("only workflow_runs: %v; want an error naming the missing tables", err)
	}
	if ok, _ := lschema.HasTable(ctx, "workflow_attributes"); ok {
		t.Fatal("the migration created part of the set")
	}
	// None: all five are created, and a second run passes.
	dropAll()
	if err := pannier.WorkflowTablesMigration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	for _, name := range tables {
		if ok, err := lschema.HasTable(ctx, name); err != nil || !ok {
			t.Errorf("%s was not created (%v)", name, err)
		}
	}
	if err := pannier.WorkflowTablesMigration.Run(ctx); err != nil {
		t.Fatalf("again: %v", err)
	}
	// A table of the set without its columns is another's.
	if err := lschema.Drop(ctx, "workflow_attributes"); err != nil {
		t.Fatal(err)
	}
	if err := lschema.Create(ctx, "workflow_attributes", func(table *lschema.Blueprint) {
		table.ID()
		table.String("title")
	}); err != nil {
		t.Fatal(err)
	}
	if err := pannier.WorkflowTablesMigration.Run(ctx); err == nil || !strings.Contains(err.Error(), "workflow_attributes") {
		t.Fatalf("a workflow_attributes table of something else: %v; want refused", err)
	}
}
