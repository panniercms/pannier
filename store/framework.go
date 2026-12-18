package store

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	pannierschema "github.com/panniercms/pannier/schema"
)

// FrameworkTable is one of Laravel Go's tables on the application's own
// database (ADR 0050, section 6): the database cache's, every database
// queue's, the failed jobs', the job batches' and the workflows', as
// Laravel Go's configuration names them. Pannier's migrations create
// these tables, and only these (FrameworkTablesOf), so what they create
// and what Pannier reserves cannot disagree. A table that the
// configuration puts on another database connection (DB_QUEUE_CONNECTION,
// DB_CACHE_CONNECTION and the like) is neither: the application creates
// it there itself, and a collection may have its name.
//
// A collection keeps its records in a table of its name and its other
// tables in tables named "<collection>__…", so a framework table named
// like one of those would be shared with the collection, and the migration
// planner could offer to drop it. Pannier reserves them: a collection
// whose tables would take one is refused, at start-up
// (CheckFrameworkTables), in the plan (PlanMigration), which never
// considers a framework table for a step, and in the migration that would
// find another table in the framework table's place (CheckFrameworkTable).
//
// Names are compared as the database compares them where it is the least
// strict: without regard to case, as SQLite does. The workflows' tables
// are reserved even for an application without workflows, which may add
// one later. Laravel Go lets the application rename the cache's and the
// queue's tables; a new name applies to the next migration that creates
// the table, and neither moves an existing table nor runs a completed
// migration again.
type FrameworkTable struct {
	Name string
	// Kind is which of Laravel Go's tables it is, one of the Table
	// constants, which says what a migration creates.
	Kind string
	// Use says what keeps the table, as a phrase: "the queue's jobs".
	Use string
	// Setting is how the application gives the table another name, or ""
	// when it has a fixed name.
	Setting string
	// Columns and Keys are what Laravel Go's table has, which a table in
	// its place must have too: its columns, and its unique keys (its
	// primary key included), each by its columns.
	Columns []string
	Keys    [][]string
}

// The kinds of FrameworkTable.
const (
	TableCache      = "cache"
	TableCacheLocks = "cache_locks"
	TableJobs       = "jobs"
	TableFailed     = "failed_jobs"
	TableBatches    = "job_batches"
	TableBatchJobs  = "job_batch_jobs"
	TableWorkflow   = "workflow"
)

// The framework tables' columns and keys, as Laravel Go's cache.CreateTables,
// queue.CreateTables and workflow.CreateTables make them.
var (
	cacheShape = tableShape{[]string{"key", "value", "expiration"}, [][]string{{"key"}}}
	locksShape = tableShape{[]string{"key", "owner", "expiration"}, [][]string{{"key"}}}
	jobsShape  = tableShape{[]string{"id", "queue", "payload", "attempts", "reserved_at", "available_at", "created_at"},
		[][]string{{"id"}}}
	failedShape = tableShape{[]string{"id", "job_id", "connection", "queue", "payload", "error", "failed_at"},
		[][]string{{"id"}, {"job_id"}}}
	batchesShape = tableShape{[]string{"id", "name", "total_jobs", "pending_jobs", "failed_jobs", "options", "created_at",
		"cancelled_at", "finished_at"}, [][]string{{"id"}}}
	batchJobsShape = tableShape{[]string{"batch_id", "job_id", "status"}, [][]string{{"batch_id", "job_id"}}}
	workflowShapes = []struct {
		name string
		tableShape
	}{
		{"workflow_runs", tableShape{[]string{"id", "workflow", "input", "context", "connection", "queue", "status", "output",
			"error", "wake_at", "leased_until", "lease_token", "created_at", "finished_at", "unique_key", "purge_data"},
			[][]string{{"id"}, {"unique_key"}}}},
		{"workflow_steps", tableShape{[]string{"id", "run_id", "kind", "name", "status", "tries", "output", "error", "wake_at",
			"started_at", "finished_at"}, [][]string{{"id"}, {"run_id", "kind", "name"}}}},
		{"workflow_waits", tableShape{[]string{"token", "run_id", "number", "resumed_at"}, [][]string{{"token"}}}},
		{"workflow_resumes", tableShape{[]string{"run_id", "token", "number", "value", "created_at"},
			[][]string{{"run_id", "token", "number"}}}},
		{"workflow_attributes", tableShape{[]string{"run_id", "name", "value"}, [][]string{{"run_id", "name"}}}},
	}
)

type tableShape struct {
	columns []string
	keys    [][]string
}

func frameworkOf(name, kind, use, setting string, s tableShape) FrameworkTable {
	return FrameworkTable{Name: name, Kind: kind, Use: use, Setting: setting, Columns: s.columns, Keys: s.keys}
}

// OnOwnDatabase reports whether the database connection name, as Laravel
// Go's configuration cfg gives one (DB_QUEUE_FAILED_CONNECTION and the
// like), is the application's own database: "" or the default
// connection's name. Another name counts as another database, even one
// with the same address.
func OnOwnDatabase(cfg *config.Config, name string) bool {
	return name == "" || cfg != nil && name == cfg.Database.Default
}

// frameworkTables returns Laravel Go's tables on the application's own
// database, as cfg names them, before two of one name are made one.
func frameworkTables(cfg *config.Config) []FrameworkTable {
	var c config.Config
	if cfg != nil {
		c = *cfg
	}
	var out []FrameworkTable
	add := func(connection string, t FrameworkTable) {
		if OnOwnDatabase(cfg, connection) {
			out = append(out, t)
		}
	}
	// The database connection's table, which every install has, so that
	// switching to the database queue needs no migration, whatever its
	// driver now; and every other database queue's.
	main := c.Queue.Connections["database"]
	add(main.Connection, frameworkOf(cmp.Or(main.Table, "jobs"), TableJobs, "the database queue's jobs", "DB_QUEUE_TABLE", jobsShape))
	for _, name := range slices.Sorted(maps.Keys(c.Queue.Connections)) {
		if q := c.Queue.Connections[name]; name != "database" && q.Driver == "database" {
			add(q.Connection, frameworkOf(cmp.Or(q.Table, "jobs"), TableJobs, fmt.Sprintf("the %s queue's jobs", name),
				fmt.Sprintf("config.Queue.Connections[%q].Table", name), jobsShape))
		}
	}
	add(c.Cache.Connection, frameworkOf(cmp.Or(c.Cache.Table, "cache"), TableCache, "the database cache", "DB_CACHE_TABLE", cacheShape))
	add(cmp.Or(c.Cache.LockConnection, c.Cache.Connection), frameworkOf(cmp.Or(c.Cache.LockTable, "cache_locks"), TableCacheLocks,
		"the database cache's locks", "DB_CACHE_LOCK_TABLE", locksShape))
	add(c.Queue.Failed.Connection, frameworkOf(cmp.Or(c.Queue.Failed.Table, "failed_jobs"), TableFailed, "the failed jobs",
		"DB_QUEUE_FAILED_TABLE", failedShape))
	add(c.Queue.Batches.Connection, frameworkOf(cmp.Or(c.Queue.Batches.Table, "job_batches"), TableBatches, "the job batches",
		"config.Queue.Batches.Table", batchesShape))
	add(c.Queue.Batches.Connection, frameworkOf(cmp.Or(c.Queue.Batches.JobsTable, "job_batch_jobs"), TableBatchJobs,
		"the job batches' jobs", "config.Queue.Batches.JobsTable", batchJobsShape))
	for _, w := range workflowShapes {
		add(c.Workflow.Connection, frameworkOf(w.name, TableWorkflow, "the workflows", "", w.tableShape))
	}
	return out
}

// FrameworkTables returns Laravel Go's tables on the application's own
// database, as cfg names them, or with Laravel Go's names when cfg is nil.
// Two queues of one table are one table. Two tables of different kinds
// given one name are an error of the configuration, which
// CheckFrameworkTables refuses at start-up; here the first is kept.
func FrameworkTables(cfg *config.Config) []FrameworkTable {
	seen := map[string]bool{}
	return slices.DeleteFunc(frameworkTables(cfg), func(t FrameworkTable) bool {
		key := strings.ToLower(t.Name)
		dup := seen[key]
		seen[key] = true
		return dup
	})
}

// sharedNames returns an error when two of tables, before they are
// deduplicated, have one name (compared without regard to case) but are
// not both queues' jobs tables, which share one shape: as with
// DB_QUEUE_TABLE=failed_jobs, which would leave the failed jobs without
// their table's columns. It names both settings.
func sharedNames(tables []FrameworkTable) error {
	first := map[string]FrameworkTable{}
	for _, t := range tables {
		key := strings.ToLower(t.Name)
		f, ok := first[key]
		if !ok {
			first[key] = t
			continue
		}
		if f.Kind == t.Kind && t.Kind == TableJobs {
			continue
		}
		switch {
		case f.Setting != "" && t.Setting != "":
			return fmt.Errorf("pannier: %s and %s both name the table %s, but Laravel Go keeps %s and %s in tables of different columns: give one of them another name",
				f.Setting, t.Setting, t.Name, f.Use, t.Use)
		case f.Setting == "" && t.Setting == "":
			return fmt.Errorf("pannier: %s and %s both have the table %s", f.Use, t.Use, t.Name)
		default:
			fixed, set := f, t
			if f.Setting != "" {
				fixed, set = t, f
			}
			return fmt.Errorf("pannier: %s is set to %q, the fixed name of the table of %s: give %s another name with %s",
				set.Setting, set.Name, fixed.Use, set.Use, set.Setting)
		}
	}
	return nil
}

// CheckFrameworkTableNames returns an error when the configuration of the
// application ctx carries gives two of Laravel Go's tables of different
// columns one name (sharedNames), as Pannier's migrations check before
// creating them. Laravel Go's own names never collide.
func CheckFrameworkTableNames(ctx context.Context) (err error) {
	defer func() {
		if recover() != nil {
			err = nil
		}
	}()
	return sharedNames(frameworkTables(config.From(ctx)))
}

// FrameworkTablesOf returns FrameworkTables for the application ctx
// carries, or Laravel Go's names when it carries none, as when a test
// migrates a bare connection. Pannier's migrations create these tables.
func FrameworkTablesOf(ctx context.Context) (out []FrameworkTable) {
	defer func() {
		if recover() != nil {
			out = FrameworkTables(nil)
		}
	}()
	return FrameworkTables(config.From(ctx))
}

// frameworkTable returns the framework table named name, compared without
// regard to case, and whether there is one.
func frameworkTable(tables []FrameworkTable, name string) (FrameworkTable, bool) {
	for _, t := range tables {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	return FrameworkTable{}, false
}

// takes reports whether the collection's tables would take the table
// name: it is the collection's own, or named like its other tables,
// compared without regard to case.
func takes(collection, name string) bool {
	c, n := strings.ToLower(collection), strings.ToLower(name)
	return n == c || strings.HasPrefix(n, c+"__")
}

// FrameworkTableError is a collection whose tables would take one of
// Laravel Go's.
type FrameworkTableError struct {
	Collection string
	Table      FrameworkTable
}

func (e *FrameworkTableError) Error() string {
	what := fmt.Sprintf("the collection %q has the name of the table of %s", e.Collection, e.Table.Use)
	if !strings.EqualFold(e.Collection, e.Table.Name) {
		what = fmt.Sprintf("the table of %s, %s, is named like a table of the collection %q (%s__…)",
			e.Table.Use, e.Table.Name, e.Collection, e.Collection)
	}
	if e.Table.Setting == "" {
		return fmt.Sprintf("pannier: %s, which Laravel Go keeps there: rename the collection", what)
	}
	return fmt.Sprintf("pannier: %s, which Laravel Go keeps there: rename the collection, or give that table another name with %s, such as laravel_%s",
		what, e.Table.Setting, strings.ToLower(e.Table.Name))
}

// collisions returns an error for each collection of reg whose tables
// would take one of tables.
func collisions(reg *pannierschema.Registry, tables []FrameworkTable) []*FrameworkTableError {
	var out []*FrameworkTableError
	for _, c := range reg.Collections() {
		for _, t := range tables {
			if takes(c.Name, t.Name) {
				out = append(out, &FrameworkTableError{Collection: c.Name, Table: t})
				break
			}
		}
	}
	return out
}

// CheckFrameworkTables returns an error for the first collection of reg
// whose tables would take one of Laravel Go's, as cfg names them.
// It also refuses a table the application renamed into Pannier's own
// names (pannier_…), which Pannier's migrations create and may change.
//
// Before either, it refuses two of Laravel Go's tables of different
// columns given one name, such as DB_QUEUE_TABLE=failed_jobs, naming both
// settings: one of them would be left without its table.
func CheckFrameworkTables(reg *pannierschema.Registry, cfg *config.Config) error {
	if err := sharedNames(frameworkTables(cfg)); err != nil {
		return err
	}
	tables := FrameworkTables(cfg)
	for _, t := range tables {
		if t.Setting != "" && strings.HasPrefix(strings.ToLower(t.Name), "pannier_") {
			return fmt.Errorf("pannier: %s is set to %q, a name Pannier keeps for its own tables; choose another name for %s", t.Setting, t.Name, t.Use)
		}
	}
	if errs := collisions(reg, tables); len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// withoutFrameworkTables returns tables without Laravel Go's, so the
// planner never proposes a step for one, such as dropping it as a
// collection's forgotten link table.
func withoutFrameworkTables(ctx context.Context, tables []db.TableInfo) []db.TableInfo {
	framework := FrameworkTablesOf(ctx)
	return slices.DeleteFunc(tables, func(t db.TableInfo) bool {
		_, ok := frameworkTable(framework, t.Name)
		return ok
	})
}

// CheckFrameworkTable returns an error when the framework table name
// exists without the columns and unique keys Laravel Go's table has: a
// table of something else, such as a collection's, that Laravel Go would
// take for its own. A table that does not exist, or has them, passes.
func CheckFrameworkTable(ctx context.Context, name string) error {
	exists, err := schema.HasTable(ctx, name)
	if err != nil || !exists {
		return err
	}
	t, found := frameworkTable(FrameworkTablesOf(ctx), name)
	if !found {
		return nil
	}
	missing, err := missingShape(ctx, t)
	if err != nil || missing == "" {
		return err
	}
	if t.Setting == "" {
		return fmt.Errorf("pannier: the table %s exists, but is not the table of %s that Laravel Go expects (%s), so Pannier will not use it. If a collection has this name, rename the collection",
			name, t.Use, missing)
	}
	return fmt.Errorf("pannier: the table %s exists, but is not the table of %s that Laravel Go expects (%s), so Pannier will not use it. If a collection has this name, give Laravel Go's table another name with %s, such as laravel_%s, and migrate again",
		name, t.Use, missing, t.Setting, strings.ToLower(name))
}

// missingShape says what the existing table t lacks of Laravel Go's, or
// "".
func missingShape(ctx context.Context, t FrameworkTable) (string, error) {
	columns, err := schema.Columns(ctx, t.Name)
	if err != nil {
		return "", err
	}
	have := map[string]bool{}
	for _, c := range columns {
		have[strings.ToLower(c.Name)] = true
	}
	var lacks []string
	for _, c := range t.Columns {
		if !have[c] {
			lacks = append(lacks, c)
		}
	}
	if len(lacks) > 0 {
		return fmt.Sprintf("it has no %s column", strings.Join(lacks, ", ")), nil
	}
	indexes, err := schema.Indexes(ctx, t.Name)
	if err != nil {
		return "", err
	}
	for _, key := range t.Keys {
		if !slices.ContainsFunc(indexes, func(ix db.IndexInfo) bool {
			return (ix.Unique || ix.Primary) && slices.EqualFunc(ix.Columns, key, strings.EqualFold)
		}) {
			return fmt.Sprintf("it has no unique key on %s", strings.Join(key, ", ")), nil
		}
	}
	return "", nil
}
