# Hooks and events

Hooks let an application add behaviour to Pannier's writes without forking it: fill in
a field, refuse a change, keep another record in step, purge a cache. Events tell the
rest of the application, and later webhooks, what changed. Both run for writes from the
admin, the REST API and Go code alike, because all of them go through the store.

The design, and why Pannier has three hook points rather than a WordPress-style filter
registry or Payload's twenty hook names, is in
[ADR 0030](adr/0030-local-api-and-hooks.md).

- [Where hooks run](#where-hooks-run)
- [The Hook value](#the-hook-value)
- [Which writes run hooks](#which-writes-run-hooks)
- [Transactions](#transactions)
- [Errors](#errors)
- [Nesting](#nesting)
- [Events](#events)
- [Examples](#examples)

## Where hooks run

Every write follows the same path, in one database transaction:

```
Authorization (Config.Authorization)          may refuse, before anything else
transaction {
    validate input
    BeforeWrite hooks        may change Values (validated again) or stop the write
    database checks          unique values, related records exist
    collection rules         Collection.Rules: NoOverlap and CheckFunc (applications.md)
    write the row, links, references
    version.Append           a snapshot, or only the changed fields' names (History)
    BeforeCommit hooks       the record has its ID and version; may write more, or stop
}                            rolled back on any error
events dispatched            after the outermost commit, dropped on rollback
AfterWrite hooks             run from that dispatch; cannot fail the write
```

| Hook point | Runs | May | Use it for |
| --- | --- | --- | --- |
| `BeforeWrite(ctx, *store.Event) error` | in the transaction, after validation | change `e.Values`; stop the write | filling and normalising values, refusing a change |
| `BeforeCommit(ctx, store.Event) error` | in the transaction, after the version is written | write other records with `ctx`; stop the write | counters, denormalised copies, search rows |
| `AfterWrite(ctx, store.Event)` | after the outermost commit | nothing it does can undo the write | cache purges, notifications, anything slow |

For slow work with retries, listen to [`pannier.Changed`](#events) with a queued
listener instead of using `AfterWrite`.

A rule that belongs to a collection, whoever writes to it, is better declared on the
collection than as a `BeforeWrite` hook: `Collection.Rules` run after the database
checks they can rely on, and `pannier:doctor` lists them ([applications.md](applications.md#rules)).
A new record's sequence fields are filled before the `BeforeWrite` hooks, so a hook sees
the reference.

A hook that refuses a write refuses that one write. To make a field read-only or hidden
for some people, or to keep some records out of their reach, implement
`access.FieldAuthorizer` or `access.RecordAuthorizer` on the authorizer
`Config.Authorization` returns instead: those rules also apply to reads, lists, filters,
history, the agents' tools and webhooks, and the admin shows their reasons
([permissions.md](permissions.md#rules-of-your-own-fieldauthorizer-and-recordauthorizer)).

## The Hook value

Hooks are listed in `pannier.Config.Hooks`:

```go
pannier.Hook{
	Name:       "purge-cdn",                                          // in logs, errors and pannier:doctor
	Collection: "articles",                                           // "" every collection; access.Media the media library
	Ops:        []version.Op{version.Published, version.Unpublished}, // empty: every operation
	BeforeWrite:  func(ctx context.Context, e *store.Event) error { … },
	BeforeCommit: func(ctx context.Context, e store.Event) error { … },
	AfterWrite:   func(ctx context.Context, e store.Event) { … },
}
```

- **Name** defaults to `hook N`, its place in the list from 1. Give every hook a name:
  it is how a failure in the log, an error naming a chain of nested hooks, and
  `pannier:doctor` tell you which hook it was.
- **Collection** `""` runs for every collection, single collections included. It does
  not run for the media library, which is not a collection; name `access.Media` for it.
  A name that is not a collection (or `access.Media`) is an error from `pannier.New`.
- **Ops** filters by `Event.Op`. There is no `beforeDelete` or `afterPublish`: a hook
  with `Ops: []version.Op{version.Deleted}` is one.
- **Order** is the order of `Config.Hooks`, global and per-collection hooks interleaved
  as listed. Each point runs every matching hook before the next point starts: all
  `BeforeWrite` hooks, then (after the write) all `BeforeCommit` hooks, then after the
  commit all `AfterWrite` hooks. There are no priority numbers.

`pannier:doctor` lists the hooks in the order they run, with their points, collection
and operations.

### The event

`store.Event` describes the write:

| Field | Holds |
| --- | --- |
| `Op` | `create`, `update`, `delete`, `publish`, `unpublish`, `schedule`, `unschedule` |
| `Collection` | the collection; for the media library, a value named `access.Media` with no fields |
| `Principal` | who made the change; a scheduled publish runs as the system, named "Schedule set by …" |
| `ID` | the record's ID; empty in `BeforeWrite` of a create |
| `Values` | the validated values about to be written; a `BeforeWrite` hook may change them. Nil for a delete, an unpublish and a schedule |
| `Previous` | the record before the change, keyed as REST shows it (`id`, `_version`, `_updated_at`, …, then the fields); nil for a create |
| `Record` | the record after the change (for a delete, as it was); set from `BeforeCommit` on |
| `Version`, `ChangesetID` | the record's version after the change and its changeset; set from `BeforeCommit` on |
| `Changed` | the fields whose values changed; for a schedule, its action |
| `RestoredFrom` | the version a restore brought back, or 0 |
| `Locale` | for a collection with localized fields, the locale written: the default's code unless the write named another; empty for `?locale=*`, a publish, a delete and a schedule ([localisation.md](localisation.md)). `Changed` then names localized fields with their locale (`title.de`) |
| `Schedule` | the schedule set or cancelled, for `schedule` and `unschedule` |
| `File` | the uploaded file of a media `create`, in `BeforeWrite` and `BeforeCommit` |
| `Form`, `Submission`, `Reason` | for a write to `access.Submissions`: the form (ID, slug, version and, for a create, the visitor's `Locale`), the submission written, and why submissions were deleted ([forms.md](forms.md#hooks-and-events)) |
| `Files` | the files of a submission being made, in `BeforeWrite` and `BeforeCommit` of a create to `access.Submissions`: each one's field, cleaned name, type, extension, size, SHA-256 and `Open` on its temporary file; nil in `AfterWrite` |

## Which writes run hooks

| Write | `Event.Op` | Notes |
| --- | --- | --- |
| create, update, delete a record | `create`, `update`, `delete` | An update that changes nothing writes nothing and runs no hook after `BeforeWrite`. |
| restore a version | `update`, or `create` for a deleted record | `Event.RestoredFrom` is the version restored. |
| publish, unpublish (also `_publish: true`, also when scheduled) | `publish`, `unpublish` | For a publish, `Values` are the values about to be published: changing them changes the published copy only. Publishing what is published already runs no hooks. |
| set or cancel a schedule | `schedule`, `unschedule` | One event per schedule; `Event.Schedule` holds it, `Record` is the working copy. When the schedule runs, the publish or unpublish runs its own hooks, and a hook that stops it fails the schedule with the hook's message. |
| upload, change, delete a media item | `create`, `update`, `delete`, on `access.Media` | `Values` hold `alt`, `filename` and, for an update, `focal_point` (a `*store.FocalPoint`). `Event.File` gives `BeforeWrite` the upload's bytes before the file is stored. |

Reads run no hooks (ADR 0030 explains why). Sign-in and other account events are not
write hooks; they come as events with Milestone 2.

## Transactions

`BeforeWrite` and `BeforeCommit` run inside the write's transaction, and `ctx` carries
it: a query or a store call made with that `ctx` joins the transaction, and commits or
rolls back with the write. Returning an error, or panicking, rolls everything back,
including what earlier hooks wrote.

Keep them fast. The transaction holds its locks while they run, and on SQLite the whole
database waits for them. Call other services from `AfterWrite` or a queued listener.

`AfterWrite` runs after the **outermost** transaction commits. When your own code wraps
store calls in a transaction, the hooks wait for it:

```go
err := db.Transaction(ctx, func(ctx context.Context) error {
	if _, err := s.Create(ctx, p, "authors", map[string]any{"name": "Ada"}); err != nil {
		return err
	}
	// The AfterWrite hooks for Ada have not run yet.
	_, err := s.Create(ctx, p, "articles", map[string]any{"title": "Notes", "author": …})
	return err
})
// Both writes' AfterWrite hooks have run now, or none if the transaction rolled back.
```

Until this release `AfterWrite` ran when the store's own transaction ended, before such
an outer transaction committed; see the CHANGELOG.

A media upload with a matching `BeforeWrite` hook writes the file to the media disk
inside the transaction, after the hook, so a refused file is never stored. Without such
a hook the file is written first and the transaction stays short; either way a write
that fails removes the file.

## Locks

On PostgreSQL a write locks what it changes until its transaction ends, so two writes of
one record run one after the other: the second waits, then works from what the first
wrote. Every write takes its locks in one order, so two writes never each hold what the
other waits for:

1. A release's row, for publishing, scheduling, unscheduling or reverting it.
2. The working rows of the records the write changes, before it reads them. A write that
   changes several records it knows up front (`PublishAll`, a release, a transfer of
   owners) locks them all first, by collection name, then by ID, whatever order it then
   writes them in.
3. A record's schedules. The scheduler locks the record before it claims the schedule,
   as a delete (which removes the schedules) does.
4. The rest: the published copy, links, the version history, a `NoOverlap` rule's group.

Every decision about a record (is a newer version published, is the release in conflict,
what will a revert go back to) is made after its row is locked, on the record as it is
then.

**A hook that writes another record** locks that record when its write does, after the
ones its own write holds, and both stay locked until the outermost transaction commits.
Two hooks that write each other's records in opposite directions (an article's hook
updates its author, while an author's hook updates the author's articles) can each wait
for the other: PostgreSQL then aborts one write with SQLSTATE 40P01 (`deadlock detected`),
and it returns an error, as any failed write does; tried again, it goes through. To rule
this out, have hooks write in one direction only (from the record to its parent, say, or
to a counter row), or keep such writes out of the transaction, in `AfterWrite` or a
queued listener. A record action's `Run` holds its record's lock already.

SQLite runs one write at a time, so none of this waits or deadlocks there; it costs
nothing.

## Errors

Return one of these from `BeforeWrite` or `BeforeCommit` to stop the write:

| A hook returns | REST | Admin |
| --- | --- | --- |
| `store.Invalid(field, msg)` | 422, under `errors.<field>` | the message on the field |
| `store.Invalid(schema.CollectionKey, msg)` | 422, under `errors._collection` | the message above the form |
| `store.Deny(reason)` | 403 with the reason | the reason, as a refusal |
| `store.Conflict(msg)` | 409 with the message | the message |
| any other error, or a panic | 500 ("Server Error" unless debug), logged with the hook's name | "The change was not saved: something went wrong on the server." |
| an error or panic in `AfterWrite` | none: logged with the hook's name | none: the change is saved |

Any other error reaches the caller as a `*store.HookError`, which names the hook and the
point. `store.DeniedError` and `store.ConflictError` have a `StatusCode()` (403, 409), so
`web.Fail(err)` in your own handler answers with the right status.

The messages are shown as you write them. To answer an editor in their admin language,
ask `pannier.Language(ctx)`: a tag such as `fr` for a request from the admin, `en` for the
REST API (whose messages stay English), jobs, commands and the local API
([translating.md](translating.md), "Hooks").

## Nesting

A hook that writes with the `ctx` it was given runs the hooks of that write too, in the
same transaction. A hook that writes to the collection that runs it would never stop, so
Pannier refuses to nest deeper than `store.MaxHookDepth` (8): the write fails with an
error that matches `store.ErrHookDepth` and names the chain, such as
`echo → echo → … → echo`.

To tell its own writes apart, a hook puts a value in `ctx`:

```go
type syncing struct{}

BeforeCommit: func(ctx context.Context, e store.Event) error {
	if ctx.Value(syncing{}) != nil {
		return nil // our own write
	}
	ctx = context.WithValue(ctx, syncing{}, true)
	_, err := pannier.From(ctx).Store().Update(ctx, access.SystemPrincipal("mirror"), "mirrors", …)
	return err
},
```

`pannier.From(ctx)` comes with the local API (ADR 0030, phase 1); a program that holds
its `*pannier.Pannier` may use it directly, except from a hook in the same package-level
initialisation, where Go reports an initialisation cycle.

## Events

Pannier dispatches Laravel Go events for every write, from inside the transaction, so
their listeners run after the outermost commit and never for a write that rolled back:

| Event | Dispatched for | Fields |
| --- | --- | --- |
| `pannier.Changed` | every write to a record | `Op`, `Collection`, `ID`, `Version`, `ChangesetID`, `Actor`, `ChangedFields`, `Record`, `Previous`, `RestoredFrom`, `Schedule` |
| `pannier.MediaChanged` | every write to the media library | `Op`, `ID`, `Version`, `ChangesetID`, `Actor`, `ChangedFields`, `Item`, `Previous` |
| `pannier.ScheduleFailed` | a schedule that could not be carried out | `Collection`, `ID`, `Action`, `Reason`, `SetBy` (who set it), `Text` (the reason as a message key) |

Listen with `laravel.Listen`, or `laravel.ListenQueued` for slow work with retries (see
Laravel Go's events guide). A listener registered with `laravel.ListenAtDispatch` runs
inside the transaction, like a `BeforeCommit` hook, and its error rolls the write back.
Events are dispatched to the application in `ctx`; a program that calls the store with a
plain database context has no listeners, but its `AfterWrite` hooks still run.

A listener that returns an error stops the after-commit work queued after it in that
transaction (Laravel Go's rule), which may include other writes' events. Report the
error with `laravel.Report` and return `nil` unless that is what you want.

### Muting

`event.Muted(ctx)` silences `AfterWrite` hooks and Pannier's events, as it silences model
events. A seeder with `WithoutEvents: true` runs with a muted context, so sample content
does not purge caches or send email:

```go
var All = []laravel.Seeder{
	{Name: "sample-content", WithoutEvents: true, Run: sampleContent},
}
```

`BeforeWrite` and `BeforeCommit` hooks still run: they are part of the write, not side
effects.

### Event names

Webhooks ([webhooks.md](webhooks.md), ADR 0045) use these names, from each event's
`EventName()` method and listed in `pannier.EventNames` (and `webhooks.Events`):

```
record.created  record.updated  record.deleted  record.published  record.unpublished
record.scheduled  record.unscheduled  schedule.failed
media.created  media.updated  media.deleted
submission.created  submission.updated  submission.deleted
review.requested  review.approved  review.changes_requested
comment.created  comment.resolved  comment.reopened
mail.failed  schema.applied
```

The submission, review, comment, mail and schema events have no Go event type of their
own beyond `pannier.Submitted` and `pannier.MailFailed`: hooks on `access.Submissions` and
those two events cover applications.

Names are public API: new ones may be added in a minor release, and none is renamed.
Account events (sign-in, tokens, users) are never webhook events.

Webhooks are written to an outbox by a listener that runs inside the write's transaction
(`laravel.ListenAtDispatch`), so a webhook is never sent for a write that rolled back and
never lost by a crash after the commit; `event.Muted` sends none.

## Examples

### A slug normaliser

`BeforeWrite` may change the values; Pannier validates them again, so a normalised slug
must still be unique.

```go
pannier.Hook{
	Name:       "slug",
	Collection: "articles",
	Ops:        []version.Op{version.Created, version.Updated},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		slug, _ := e.Values["slug"].(string)
		if slug == "" {
			return nil
		}
		slug = strings.ToLower(strings.Trim(slug, "-"))
		if slices.Contains([]string{"admin", "api", "feed"}, slug) {
			return store.Invalid("slug", "This address is reserved. Choose another.")
		}
		e.Values["slug"] = slug
		return nil
	},
}
```

### Refusing a publish

```go
pannier.Hook{
	Name:       "needs-cover",
	Collection: "articles",
	Ops:        []version.Op{version.Published},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		if e.Values["cover"] == nil {
			return store.Deny("Add a cover image before publishing.")
		}
		return nil
	},
}
```

A scheduled publish that this hook stops fails with its reason, which the admin shows
on the schedule.

### A counter kept in the same transaction

```go
pannier.Hook{
	Name:       "article-count",
	Collection: "articles",
	Ops:        []version.Op{version.Created, version.Deleted},
	BeforeCommit: func(ctx context.Context, e store.Event) error {
		author, _ := e.Record["author"].(string)
		if author == "" {
			return nil
		}
		s := pannier.From(ctx).Store()
		system := access.SystemPrincipal("article-count")
		page, err := s.List(ctx, system, "articles", store.ListOptions{
			Limit: 1, Filters: []store.Filter{{Path: "author", Values: []string{author}}},
		})
		if err != nil {
			return err
		}
		_, err = s.Update(ctx, system, "authors", author, map[string]any{"article_count": page.Total})
		return err
	},
}
```

The count is written in the article's transaction: if anything later fails, neither
change is saved.

### Scanning uploads

```go
pannier.Hook{
	Name:       "virus-scan",
	Collection: access.Media,
	Ops:        []version.Op{version.Created},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		f, err := e.File.Open()
		if err != nil {
			return err
		}
		defer f.Close()
		if infected, err := scanner.Scan(ctx, f); err != nil {
			return err
		} else if infected {
			return store.Invalid("file", "This file contains a virus and was not uploaded.")
		}
		return nil
	},
}
```

The scan holds the transaction; on SQLite, keep scans short or scan in a queued job
after the upload and delete what fails.

The files visitors send with forms come in `Event.Files`, on `access.Submissions`, before
any of them reaches the forms disk. [forms.md](forms.md#scanning-files-with-clamav) has
a complete recipe for ClamAV, which the reference app runs against a fake `clamd` in its
tests: an infected file is refused on its field, and a scanner that cannot answer keeps
the submission as spam.

### A cache purge after publishing

An `AfterWrite` hook runs after the commit, in the request:

```go
pannier.Hook{
	Name:       "purge-cdn",
	Collection: "articles",
	Ops:        []version.Op{version.Published, version.Unpublished, version.Deleted},
	AfterWrite: func(ctx context.Context, e store.Event) {
		if err := cdn.Purge(ctx, "/articles/"+e.Record["slug"].(string)); err != nil {
			slog.WarnContext(ctx, "Could not purge the CDN.", "error", err)
		}
	},
}
```

Or as a listener, which needs no change to `pannier.Config`:

```go
// listeners/purge_cdn.go
func PurgeCDN(ctx context.Context, e pannier.Changed) error {
	if e.Collection != "articles" || (e.Op != version.Published && e.Op != version.Unpublished) {
		return nil
	}
	if err := cdn.Purge(ctx, "/articles/"+e.Record["slug"].(string)); err != nil {
		laravel.Report(ctx, err) // the article is saved; let other listeners run
	}
	return nil
}

var All = []laravel.Listener{laravel.Listen(PurgeCDN)}
```

### A queued listener

Slow work belongs on the queue, where it is retried. A queued listener turns the event
into a job; copy the IDs the work needs, not the whole record, and read the record
again when the job runs:

```go
// listeners/index_article.go
type IndexArticle struct {
	Collection string
	ID         string
}

func QueueIndexArticle(e pannier.Changed) IndexArticle {
	return IndexArticle{Collection: e.Collection, ID: e.ID}
}

// ShouldQueue skips the other collections before anything reaches the queue.
func (j IndexArticle) ShouldQueue() bool { return j.Collection == "articles" }

func (IndexArticle) JobOptions() queue.Options {
	return queue.Options{Queue: "search", Tries: 3, Backoff: []time.Duration{time.Minute}}
}

func (j IndexArticle) Handle(ctx context.Context) error {
	article, err := pannier.From(ctx).Store().Get(ctx, access.SystemPrincipal("search"), "articles", j.ID)
	if errors.Is(err, store.ErrNotFound) {
		return search.Remove(ctx, j.ID) // deleted or unpublished
	}
	if err != nil {
		return err
	}
	return search.Index(ctx, article)
}

var All = []laravel.Listener{laravel.ListenQueued(QueueIndexArticle)}
```

The job is pushed only after the write commits, and not at all if it rolls back.
