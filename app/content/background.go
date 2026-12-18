package content

import (
	"cmp"
	"context"
	"errors"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

// Background work (ADR 0050, section 6; docs/background.md) in the
// reference app: a job and a workflow, and a command that queues some of
// each, so the browser tests have queued and failed jobs and a waiting
// process to show in Settings → Jobs.

// ReminderEmail would remind a guest of their stay. Fail makes it fail at
// once, as a refused send would.
type ReminderEmail struct {
	ReservationID string `json:"reservation_id"`
	Fail          bool   `json:"fail"`
}

// JobOptions tries it once, on a queue of its own, so the browser tests'
// worker runs these and nothing else.
func (ReminderEmail) JobOptions() queue.Options { return queue.Options{Queue: "reference", Tries: 1} }

// Handle sends nothing: the reference app has no guests to remind.
func (j ReminderEmail) Handle(ctx context.Context) error {
	if j.Fail {
		return queue.Fail(errors.New("the mail server refused the connection (421 4.7.0 try again later)"))
	}
	return nil
}

// HoldReservation keeps a reservation held while its guest pays, then
// lets it go: a step, then a wait of thirty minutes.
type HoldReservation struct {
	ReservationID string `json:"reservation_id"`
}

// WorkflowOptions moves it on from the same queue as the reminders.
func (HoldReservation) WorkflowOptions() workflow.Options {
	return workflow.Options{Queue: "reference"}
}

// Handle holds, then waits.
func (h HoldReservation) Handle(run *workflow.Run) error {
	if err := run.Do("hold the room", func(context.Context) error { return nil }); err != nil {
		return err
	}
	return run.Sleep(30 * time.Minute)
}

// Workflows are the reference app's workflows, for pannier.Config.
var Workflows = []any{HoldReservation{}}

// Jobs are its jobs, for laravel.Options.Jobs.
var Jobs = []any{ReminderEmail{}}

// SampleJobs queues a reminder for tomorrow and one that fails, and
// starts a hold that waits: what the browser tests' Jobs page shows once
// `queue:work --queue=reference --stop-when-empty` has run the failing one.
type SampleJobs struct{}

func (SampleJobs) Name() string { return "reference:sample-jobs" }

func (SampleJobs) Description() string {
	return "Queue sample jobs and start a process, for the browser tests"
}

func (SampleJobs) Run(ctx context.Context, c *console.Console) error {
	q := queue.From(ctx)
	if _, err := q.Delay(24*time.Hour).Dispatch(ctx, ReminderEmail{ReservationID: "sample"}); err != nil {
		return err
	}
	if _, err := q.Dispatch(ctx, ReminderEmail{ReservationID: "sample", Fail: true}); err != nil {
		return err
	}
	id, err := workflow.Start(ctx, HoldReservation{ReservationID: "sample"})
	if err != nil {
		return err
	}
	c.Successf("Queued two reminders and started process %s.", id)
	return nil
}

// SyncFailure records a reminder that fails as a failed job of the sync
// connection, so that retrying it in Settings → Jobs runs it at once and
// fails again: a retry Pannier cannot confirm, which the browser tests
// then dismiss. The reminder is queued on the database queue first, on a
// queue of its own that no worker serves, so Laravel Go writes its
// payload, and then moved to the failed jobs, as a worker of the sync
// connection would have left it.
type SyncFailure struct{}

func (SyncFailure) Name() string { return "reference:sync-failure" }

func (SyncFailure) Description() string {
	return "Record a failed job of the sync connection that fails again, for the browser tests"
}

func (SyncFailure) Run(ctx context.Context, c *console.Console) error {
	const parked = "reference-sync"
	cfg := config.From(ctx).Queue
	jobs := cmp.Or(cfg.Connections["database"].Table, "jobs")
	id, err := queue.From(ctx).Connection("database").OnQueue(parked).Delay(24*time.Hour).
		Dispatch(ctx, ReminderEmail{ReservationID: "sync-sample", Fail: true})
	if err != nil {
		return err
	}
	payload, err := db.Table(jobs).WhereEq("queue", parked).OrderByDesc("id").Value[string](ctx, "payload")
	if err != nil {
		return err
	}
	if _, err := db.Table(jobs).WhereEq("queue", parked).Delete(ctx); err != nil {
		return err
	}
	if err := db.Table(cmp.Or(cfg.Failed.Table, "failed_jobs")).Insert(ctx, db.Values{"job_id": string(id),
		"connection": "sync", "queue": parked, "payload": payload,
		"error": "the mail server refused the connection (421 4.7.0 try again later)", "failed_at": time.Now().UTC()}); err != nil {
		return err
	}
	c.Successf("Recorded failed job %s of the sync connection.", id)
	return nil
}
