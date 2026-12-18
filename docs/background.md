# Background work

Some work should not happen while a visitor waits: the confirmation email of a booking, a
nightly report, a held booking that waits thirty minutes for its payment. A Pannier
application does it with Laravel Go's own tools, and Pannier adds no job system of its own
([ADR 0050](adr/0050-applications.md), section 6):

| Tool | For | Laravel Go's guide |
| --- | --- | --- |
| **Jobs** | One-off work, retried when it fails: an email, a call to another service | Queues (`docs/queues.md`) |
| **Schedules** | Work on the clock: a report every morning, a prune every night | Scheduling (`docs/scheduling.md`) |
| **Workflows** | Processes over hours or days that wait for a time or a signal and survive deploys | Workflows (`docs/workflows.md`) |

Laravel Go's guides are in its module's `docs/` folder
(`go list -m -f '{{.Dir}}' go.laravel.com`) and on [go.laravel.com](https://go.laravel.com).

What Pannier adds is what makes them fit: [where a change came
from](#where-a-change-came-from) says which job or workflow made it, Pannier's migrations
create [the tables](#tables) they need, and [Settings → Jobs](#the-jobs-tool) shows the
site's background work to the people who run it, with **Retry** and **Cancel**.

## Running the worker and the scheduler

The starters' `.env.example` sets `QUEUE_CONNECTION=sync`: each job runs at once, in the
request that queued it, so nothing else needs to run on your computer. A job that fails
there is not retried or kept: its error goes back to the code that queued it, and to the
log.

For a real site, queue jobs in the database and run a worker and the scheduler beside the
server:

```shell
QUEUE_CONNECTION=database   # in .env

go run . serve              # the site and the admin
go run . queue:work         # runs queued jobs, and moves workflows on
go run . schedule:work      # runs the schedule: Pannier's own tasks and yours
```

In production, run the same binary three times under a process supervisor such as systemd,
with `serve`, `queue:work` (or `queue:work --concurrency=4`) and `schedule:work` (or
`schedule:run` from cron every minute). Restart the workers on every deploy with
`queue:restart`. Laravel Go's deployment guide (`docs/deployment.md`) has the unit files.

Pannier's own tasks need the scheduler: scheduled publishing, webhook deliveries, the
retention of the audit log, the email log and the delivery log, and token expiry warnings.
Its emails (form notifications, invites, password resets) are queued jobs, so they need a
worker unless the connection is `sync`.

## Jobs

A job is a struct with a `Handle(ctx) error` method, listed in `laravel.Options.Jobs`. To
run work after a change to content, listen to [`pannier.Changed`](hooks.md#events) with a
queued listener; Fernhallow's confirmation email is one (`starters/fernhallow/content/mail.go`):

```go
var Listeners = []laravel.Listener{laravel.ListenQueued(ConfirmBooking)}

func ConfirmBooking(e pannier.Changed) SendConfirmation {
	if e.Collection != "bookings" || e.Op != version.Created {
		return SendConfirmation{} // ShouldQueue leaves it out
	}
	return SendConfirmation{BookingID: e.ID}
}
```

Give a job the record's ID, not the record: the queue stores what a job carries until it
runs, and Pannier never shows it. A job reads and writes content through the local API, as
the system under a name of its choosing:

```go
func (j ReleaseHolds) Handle(ctx context.Context) error {
	bookings := pannier.From(ctx).System("Release unpaid holds").Collection("bookings")
	// ...
}
```

## Schedules

Pannier registers its tasks with the scheduler itself. Add your own in the function your
application passes as `laravel.Options.Schedule`:

```go
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Call("arrivals report", SendArrivalsReport).DailyAt("06:00").OnOneRunner()
	// With workflows: wake stranded runs, and delete finished ones after a day.
	s.Command("workflow:recover").EveryFiveMinutes()
	s.Command("workflow:prune").Daily()
}
```

## Workflows

A workflow is a struct whose `Handle(run *workflow.Run)` runs steps, sleeps and waits; Laravel
Go runs each step once and carries the run across restarts. List your workflows in
**`pannier.Config.Workflows`**, rather than `laravel.Options.Workflows`: Pannier registers
them with Laravel Go and creates their tables.

```go
var Pannier = pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	Workflows:   []any{workflows.HoldBooking{}},
})
```

A workflow's next step is a delayed job, so workflows need a queue that can delay jobs
(`database`, `redis` or `sqs`) and a worker: not `sync`.

## Tables

`pannier:migrate` (and `migrate`) create the tables Laravel Go needs, on the default
database connection, unless they exist already:

- the queue's: `jobs`, `failed_jobs`, `job_batches` and `job_batch_jobs` (named by
  `DB_QUEUE_TABLE` and `DB_QUEUE_FAILED_TABLE`), on every install, so switching to
  `QUEUE_CONNECTION=database` needs no migration of your own, and the table of any other
  database queue you configure on the default connection;
- the workflows': `workflow_runs`, `workflow_steps`, `workflow_waits`, `workflow_resumes`
  and `workflow_attributes`, only for an application that lists workflows in
  `Config.Workflows`. Adding your first workflow creates them at the next migrate;
- the Jobs tool's own `pannier_job_claims`, which keeps a retry that has not settled
  ([Retry](#the-jobs-tool)).

An application that keeps them on another connection (`DB_QUEUE_CONNECTION`,
`DB_QUEUE_FAILED_CONNECTION`, `DB_WORKFLOW_CONNECTION`, a queue's or the batches'
`Connection`, `DB_CACHE_CONNECTION`) creates them there itself, with `queue.CreateTables`,
`workflow.CreateTables` and `cache.CreateTables`. A connection counts as another one when its
name is not the default connection's, even if it points at the same database.

A collection keeps its records in a table of its name and its other tables (links, published
copies, locales) in tables named `<collection>__…`, so **no collection's tables may take one
of these tables**, nor the database cache's (`cache`, `cache_locks`): the two would share
the table, Laravel Go would read a careers site's `jobs` as its
queue, and the migration planner could offer to drop `DB_QUEUE_TABLE=articles__jobs` as an
`articles` link table it no longer needs. Names are compared as SQLite compares them,
without regard to case (`Jobs` is `jobs`). The workflows' tables are reserved even when the
application lists no workflows, as it may add one later. Pannier refuses such a collection
when the application starts and in `pannier:migrate`'s plan, which never proposes a step for
one of these tables; and `pannier:migrate` refuses a table of something else where Laravel
Go's should be: one without all its columns and unique keys. What is reserved is exactly what
the migrations create, from one list: a table on another connection is neither created nor
reserved, so a reporting database's queue table may have a collection's name. Rename the collection, or give
Laravel Go's table another name in `.env`, such as `DB_QUEUE_TABLE=laravel_jobs` (also
`DB_QUEUE_FAILED_TABLE`, `DB_CACHE_TABLE`, `DB_CACHE_LOCK_TABLE`; the batch tables in
`config.Queue.Batches`). The workflows' tables have fixed names. Pannier cannot choose other
names itself: Laravel Go lets only the application set them. Two of these tables given one
name, such as `DB_QUEUE_TABLE=failed_jobs`, stop the application at start-up too, naming
both settings, since one of them would be left without its table; several queues may share
one jobs table. A setting may not name a table `pannier_…`, Pannier's own.

The workflows' five tables are one set: the migration creates them together, and finding
some but not all of them it stops, naming the missing ones, rather than record itself done.

A new name applies to the migration that creates the table. It does not move a table that
exists, nor run a migration again that has run: on a site that has migrated, rename the
table in the database yourself, or create the new one with `queue.CreateTables` or
`cache.CreateTables`, before you change the setting.

## Where a change came from

Every change records where it came from ([audit.md](audit.md#where-a-change-came-from)). A
change made in a queued job is `job`, and one made in a workflow's step is `workflow`, with
the job's or the workflow's name, its ID or run, and the machine that ran it. Nothing has to
opt in: Laravel Go tells every job and every step which they are, and Pannier reads it.

So History shows the name the job wrote under, marked: **Release unpaid holds (job)**,
**Release unpaid holds (process)**. Activity shows **Background job** or **Process** beside
the time, and the job's name in the details.

A job dispatched on the `sync` connection runs inside the request that dispatched it, and
is still the job's: the change says `job`, not the admin, and goes in a changeset of its own
rather than the request's, so neither is recorded as the other. A job that a workflow step
dispatches on the `sync` connection is the job's too; the step's own changes before and
after it are the workflow's. A job that sets an origin of its own (with
`audit.WithOrigin`), as a record action run from a job does, keeps it, and so does a
changeset the job starts itself.

## The Jobs tool

**Settings → Jobs** shows the site's background work as Laravel Go keeps it. It needs the
**Jobs** permission (`@jobs`): read opens it, update retries and cancels. Full access has
it; a role with every collection (`*`) does not, and Public never can.

| Tab | Shows |
| --- | --- |
| **Queued** | The jobs on the default connection's database queue, oldest first (a worker takes the due jobs of each queue it serves in this order): waiting for a worker, waiting until a time, running now, or stopped (its worker stopped, and the next one runs it again), with their tries and the end of their ID, which tells two jobs of one name apart. A job's dialog has the rest. **Cancel** deletes one before a worker takes it, after asking. |
| **Failed** | The jobs that failed for good on a worker, newest first, whatever their connection, with the kind of error (returned an error, ran too long, used up its tries…) and a reference. **Retry** puts one back on its queue with its tries counted afresh, as `queue:retry` does; a job of a connection that is `sync` now runs at once. A retry that did not confirm is marked, with **Dismiss** only. |
| **Processes** | The runs of the application's workflows, newest first, with the end of their run ID: starting, running, waiting (for what, and until when), finished, failed or cancelled. **Retry** carries a failed run on from the step that failed; **Cancel** stops an unfinished one after asking, naming it by the end of its ID and when it started, and records who did. Shown only when the application lists workflows. |

The admin calls workflow runs **processes**, so they are not taken for the review workflows
of Settings → Workflows.

**Cancel** is refused, with a sentence saying why, for a job whose state elsewhere a delete
would leave wrong: a job a worker holds or held, a process's next step (cancel the process),
a unique job (its lock would stay), a job of a batch (the batch would never finish), a
debounced job, a form submission's email (it would stay marked as queued), and a job whose
payload Pannier cannot read, including one of a payload format it does not know. Only the
jobs the tab lists can be cancelled, and only while their row still holds the job the page
showed.

**Retry** never loses a failure, and never runs a job twice on its own account. A failed
job is the only copy of its work, so the failure stays in the list until the job is safely
back on its queue; and when Pannier cannot be sure what happened, it says so and offers
nothing but **Dismiss**.

1. Retry first **claims** the failure, in Pannier's `pannier_job_claims`, beside the failed
   jobs: the row the page showed and its job's ID, with a random token. Only a failure
   without a claim can be claimed, and the claim and the failure are read in one transaction
   on the database's writer, never a read replica. Pressing Retry twice, two people at once,
   or a page that still shows a failure the job has since replaced (a worker failed it again,
   under a new row) queue the job once: the others are told it is no longer in the list, or
   that a retry is in progress.
2. It hands the job to its queue with Laravel Go's `queue.Retry`. The request's end, such as
   a closed tab, does not stop it half way.
3. Then it **settles**, by the token. No error: the failure and the claim leave the list
   together. **Any error** leaves the failure marked **Retry not confirmed**, with the
   error's reference: a queue server's error can come after it took the job, a `sync` job's
   after it did its work (or from the next job of its chain), and Laravel Go deletes the
   failure itself after the hand-off, which can fail too. Pannier does not read an error's
   words as proof that nothing ran.

A retry not confirmed says: *This job may have run or been queued again; check before
acting.* It offers one action, **Dismiss**, after asking: it deletes the failure and its
claim together, for the claim the page showed, so a stale page or a second administrator is
refused rather than dismissing something else. To run the job again once you have checked
that it did not run, use `queue:retry` on the command line. A retry whose process stopped
between the claim and the settling (a crash, a deploy) is shown as **Retrying** for fifteen
minutes, then as not confirmed.

Retry is refused, with a sentence saying why, when the claims cannot be kept safely: when the
failed jobs are on another connection than the site's own (`DB_QUEUE_FAILED_CONNECTION`), so
the claim and the failure cannot change in one transaction, and, on SQLite, when the failed
jobs table was created without `AUTOINCREMENT`, as it could then give a new failure the
number of a removed one. Pannier's migration and `queue.CreateTables` create it with
`AUTOINCREMENT`.

Retry asks Laravel Go's queue what a connection does, after the application's own
connections (`laravel.Options.QueueConnections`) and its packages' have replaced the
configured ones: a connection whose driver throws jobs away (`discard`), or that cannot say
it keeps them (a driver that cannot count its jobs), is not retried onto, nor is a
connection the application no longer has. Under `APP_ENV=testing`, where Laravel Go sends
every dispatch to the default connection but a retry to the named one, another connection
that cannot count its jobs is not retried onto either, as it cannot be told from one that
throws them away. A failed process whose queue connection throws
jobs away is not retried either: Laravel Go would mark it as moving on and queue nothing.

The command line's `queue:retry` and `queue:forget` read the failed jobs themselves and
know nothing of the tool's claims. Retrying one failure from the admin and from
`queue:retry` at once can run it twice, as two `queue:retry` commands can: use one or the
other for a given failure.

What the tool does not show, and why:

- **What a job carries.** Its payload can hold personal data, so the tool shows its name,
  queue, tries and times, never its data. A process shows its name, status and what it
  waits for, never its input.
- **An error's text.** A mail server's reply can quote a recipient, an HTTP error a signed
  address. The tool shows the kind of error and a reference: the end of the job's ID, or of
  the process's run ID, which the worker's log lines carry (`job_id`, `workflow_run`) with the
  whole message, or a reference Pannier logs with the error of a retry that failed.
  `queue:failed` and `workflow:show` print the text in a terminal.
- **Jobs that finished.** Laravel Go keeps no record of a job that succeeded; the worker's
  log has it.
- **Jobs on `sync`, `redis`, `sqs` or a queue of your own.** On `sync` no job ever waits, and
  the tab says so. Pannier lists the database queue only; the failed jobs of every
  connection's workers are listed.

Retry, Dismiss and Cancel are recorded in the audit log as `job.retried`, `job.dismissed`,
`job.cancelled`, `workflow_run.retried` and `workflow_run.cancelled` under `@jobs`, with the
job's name and never its data ([audit.md](audit.md)). One that failed has `error_kind` and
`error_ref`, never the error's text. The commands do the same from a terminal:
`queue:failed`, `queue:retry`, `queue:forget`, `workflow:list`, `workflow:show`,
`workflow:retry` and `workflow:cancel`.
