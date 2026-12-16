package backup

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/brand"
)

// Every running Pannier process writes a row to ProcessTable: the server and
// queue workers every BeatEvery, the scheduler each time it publishes what
// is due. A restore refuses while any row is younger than RunningWithin, on
// any host and with either database, which a lock file or a port probe
// could not see.

// ProcessTable holds one row per running process.
var ProcessTable = brand.Table("processes")

// ProcessMigration creates ProcessTable.
var ProcessMigration = db.Migration{
	Name: "2026_12_08_000050_create_pannier_processes_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, ProcessTable, func(table *schema.Blueprint) {
			table.String("id").Length(191).Primary()
			table.String("host")
			table.Integer("pid")
			table.String("kind").Length(100)
			table.Timestamp("started_at")
			table.Timestamp("seen_at").Index()
		})
	},
}

const (
	// BeatEvery is how often servers and workers write their row.
	BeatEvery = 30 * time.Second
	// RunningWithin is how recent a row must be for its process to count
	// as running: three beats, so one late beat does not hide a server.
	RunningWithin = 90 * time.Second
	// forgetAfter is when a row left by a process that did not shut down
	// cleanly is removed by the next beat of any process.
	forgetAfter = 24 * time.Hour
)

// The kinds of process. Other long-running commands record their name.
const (
	KindServe    = "serve"
	KindWorker   = "queue:work"
	KindSchedule = "schedule"
)

// Process is a row of ProcessTable.
type Process struct {
	ID        string    `db:"id"`
	Host      string    `db:"host"`
	PID       int       `db:"pid"`
	Kind      string    `db:"kind"`
	StartedAt time.Time `db:"started_at"`
	SeenAt    time.Time `db:"seen_at"`
}

var (
	startOnce sync.Once
	startedAt time.Time
)

func hostname() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "unknown"
	}
	return host
}

// processID names this process's row. The scheduler is often a new process
// each minute (cron running schedule:run), so it has one row per host.
func processID(kind string) string {
	if kind == KindSchedule {
		return hostname() + "/" + KindSchedule
	}
	return hostname() + "/" + strconv.Itoa(os.Getpid())
}

// Beat records that this process, of kind, is running at now. Before
// Pannier's migrations have created the table, it does nothing.
func Beat(ctx context.Context, kind string, now time.Time) error {
	now = now.UTC()
	startOnce.Do(func() { startedAt = now })
	_, err := db.Table(ProcessTable).Upsert(ctx, []db.Values{{
		"id": processID(kind), "host": hostname(), "pid": os.Getpid(), "kind": kind,
		"started_at": startedAt, "seen_at": now,
	}}, []string{"id"}, []string{"host", "pid", "kind", "seen_at"})
	if err != nil {
		if missing, _ := tableMissing(ctx); missing {
			return nil
		}
		return fmt.Errorf("backup: record the running process: %w", err)
	}
	_, err = db.Table(ProcessTable).Where("seen_at", "<", now.Add(-forgetAfter)).Delete(ctx)
	return err
}

// Forget removes this process's row, when it shuts down cleanly.
func Forget(ctx context.Context, kind string) error {
	_, err := db.Table(ProcessTable).WhereEq("id", processID(kind)).Delete(ctx)
	if err != nil {
		if missing, _ := tableMissing(ctx); missing {
			return nil
		}
	}
	return err
}

// Running returns the processes seen within RunningWithin of now, most
// recent first.
func Running(ctx context.Context, now time.Time) ([]Process, error) {
	if missing, err := tableMissing(ctx); missing || err != nil {
		return nil, err
	}
	var rows []Process
	err := db.Table(ProcessTable).Where("seen_at", ">=", now.UTC().Add(-RunningWithin)).
		OrderByDesc("seen_at").GetInto(ctx, &rows)
	return rows, err
}

// ClearProcesses deletes every row: after a restore, the rows that came
// with the backup describe processes that ran when it was made.
func ClearProcesses(ctx context.Context) error {
	if missing, err := tableMissing(ctx); missing || err != nil {
		return err
	}
	_, err := db.Table(ProcessTable).Delete(ctx)
	return err
}

func tableMissing(ctx context.Context) (bool, error) {
	has, err := schema.HasTable(ctx, ProcessTable)
	return !has, err
}
