# 24. Drafts, publishing and scheduled publishing

Status: Accepted, 2026-12-08. Builds on [ADR 0007](0007-versions.md) and the delivery API
in [ADR 0023](0023-delivery-api.md).

## Context

Today every save is live: the row in `articles` is what the API returns, so an editor
cannot rework a published page without the site showing each half-finished save. The
sample app fakes a workflow with a `status` select and a `published_at` field. Milestone 2
plans "drafts and publishing workflows built on versions". Where the published state lives
decides how public reads are filtered and indexed, how unique values behave and what the
planner must create, so it is expensive to change once sites depend on it.

## Decision

**Opt in per collection** with `Drafts: true`. A collection without it behaves exactly as
now: every saved record is published.

```go
var Articles = &schema.Collection{
	Name:   "articles",
	Drafts: true,
	Fields: []*schema.Field{ /* as before */ },
}
```

**Two tables.** `articles` stays the working copy of every record: each save updates it and
appends a version, as now, and nothing in it is public. A second table,
`articles__published`, holds the published copy of each published record, with the same
columns, and published link tables (`articles__published__tags`). Publishing copies a record
into it; unpublishing deletes it from there. Public reads, ADR 0023's filters, sorting and
expansion all run on real columns and indexes of the published table. The working table gets
one column, `_published_version`. The leading underscore keeps it clear of field names, which
must start with a letter, so adding it breaks no existing collection.

**Publishing is a write, with a version.** `Store.Publish` checks the `publish` permission,
validates the values being published (with every rule, see Required below), runs the hooks
with `Event.Op` `publish`, copies the row, and appends a version with the new operation
`publish` whose snapshot is the published record, all in one transaction. `Unpublish`
appends `unpublish`. History then reads "Published by Ada Lovelace", and `AfterWrite` hooks
can purge a CDN on publish rather than on every save.

```
POST /api/v1/articles/{id}/publish     {"_version": 9}     → 200, the published record
POST /api/v1/articles/{id}/unpublish                       → 200
PUT  /api/v1/articles/{id}/schedule    {"publish_at": "2026-12-24T08:00:00Z", "_version": 9}
DELETE /api/v1/articles/{id}/schedule
```

`_version` on publish works as on update: it publishes only if the working copy is still at
that version, so nobody publishes something they have not seen. Create and update accept
`"_publish": true` to save and publish in one changeset (it needs both permissions).
`Publish` may name an older version, whose snapshot is validated and published.

**What reads return.** `GET /api/v1/articles` and `/{id}` return published copies to every
caller, tokens included, so a build that uses an editor's token never leaks a draft. A record
that is not published is a 404. `?draft=true` returns working copies, including records never
published, and needs the new `preview` action:

```json
{"id": "0193…", "version": 11, "title": "Hello again", "…": "…",
 "_status": "changed", "_published_version": 9,
 "_schedule": {"publish_at": "2026-12-24T08:00:00Z", "version": 11}}
```

`_status` is `draft` (never published), `published` (no changes since) or `changed`. Published
copies carry `_published_at`, the time of the latest publish. History (`/versions`,
`?version=`, `?at=`) shows working copies, so it needs `preview` too.

**Permissions.** Two actions join `read`, `create`, `update` and `delete`: `publish` (publish,
unpublish, schedule) and `preview` (read working copies and history; "Read drafts" in the
matrix). Both apply only to collections with drafts; the matrix greys them out elsewhere. The
`public` role (ADR 0023) can never have `preview`. Deleting a published record needs `delete`
and `publish`, since it changes the site. To keep today's behaviour on upgrade, a migration
gives `publish` wherever a role has `update` (saving used to publish) and `preview` wherever
a role other than `public` has `read`.

**Required fields and unique values.** In a drafts collection, a save skips `Required`, so a
half-written article can be saved; every other rule still applies. Publishing enforces it.
A unique value is taken if another record's working copy **or** published copy holds it, so
publishing cannot hit a duplicate; the published table's unique index stays as the backstop.
A slug changes on the site only when the record is published again.

**Relations to unpublished records.** Allowed, because editors write the article and its new
author at the same time. In published reads, a relation to a record that is not published
reads as `null`, and a many-to-many list leaves it out; ADR 0023's expansion and filters
through relations use the target's published table. When publishing, the admin lists linked
records that are not published and offers to publish them in the same changeset. Deleting is
still refused while working copies point at a record.

**Scheduling.** A schedule is a row in `pannier_schedules`: subject, record ID, action
(`publish` or `unpublish`), the version to publish (pinned when scheduled, so later edits do
not go live by surprise), the time, and who set it. Pannier's package registers a task with
Laravel Go's scheduler from `Register` (`app.Schedule`): `pannier:publish-due` runs every
minute with `OnOneRunner().WithoutOverlapping()` and carries out every schedule that is due.
It runs as a system principal named "Schedule set by Ada Lovelace", after checking that Ada
may still publish; if not, the schedule fails and the admin shows why. A missed minute only
delays a publish, because every overdue schedule runs on the next pass.

**Stale saves and history.** `publish` and `unpublish` versions bump the row's `version`, but
they do not make an editor's open copy stale: the update check refuses only when a `create`
or `update` version is newer than the one the editor named. Restore changes the working copy
only; "Restore and publish" in the admin is the two calls in one changeset. A deleted
published record comes back as a draft.

**Turning drafts on or off** is a planner step. On: create the published tables and copy
every row, since all of them were live (risky). Off: drop the published tables, which makes
every working copy live, including drafts (destructive; the plan counts them).

## Alternatives considered

- **A status column on the one row** (Directus, the sample app's `status`). Simple, but a
  published record cannot be edited without the edits going live, which is the point of
  drafts.
- **A published-version pointer, read from version snapshots.** No second table, but public
  reads would decode JSON snapshots and could not use ADR 0023's filters, sorting or
  indexes. Public reads are the most frequent reads by far.
- **The draft as a JSON column on the published row.** Drafts would lose unique checks,
  relation checks, search and sorting in the admin, and never-published records would have
  empty columns.
- **Two rows per record in one table** (Strapi 5's draft and published rows). `id` stops
  being the primary key, and every relation column, link-table foreign key and version
  subject ID would have to say which row it means.
- **Releases first** (ideas #8). Larger; releases can be built later on the `publish`
  operation and changesets.

## Consequences

- Each drafts collection has twice the tables. Every place that uses the collection name as
  the table name (`store`, the planner, link tables) must take a table name instead.
- Version numbers now include publish and unpublish, so `version` is "latest event", not
  "latest content". The new `_status` says what front ends and editors need.
- Generated types gain a working-copy type with every field optional (`ArticleDraft`) for
  preview builds; `Article` stays the published shape.
- Scheduling needs `schedule:run` every minute (or `schedule:work`) and a shared cache store
  for its locks. The Docker image and Compose file need a scheduler process, and the admin
  should warn when a schedule is overdue.
- The sample app's `status` and `published_at` fields go away when this is built.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08.

1. **Do drafts skip Required?** Recommended: yes, as in Sanity and Payload; publishing
   enforces it.
2. **A separate `preview` action, or let `read` include drafts?** Recommended: separate. A
   preview token for a front end's draft mode then needs no write rights, and `public` can
   share the meaning of `read` with every other role.
3. **Published copies by default even to editors' tokens?** Recommended: yes.
4. **Does a schedule pin the version?** Recommended: yes, and the admin shows "you have
   changes since this was scheduled".
5. **Does deleting a published record need `publish`?** Recommended: yes.
6. **Relations to unpublished records: drop them from published reads, or refuse to
   publish?** Recommended: drop them, and offer "publish both" in the admin.
7. **Table names.** Recommended: `<collection>__published` and
   `<collection>__published__<field>`; the registry then refuses a many-to-many field called
   `published` in a drafts collection, and names longer than 63 characters.

## Note, 2026-12-09: when a record was first published

`_published_at` moves with every publish, so a site that shows it, or lists by it, dates an
old article to the day a typo was fixed. Editors and sites want the date a record first
went live. Decided:

1. **A new read-only key, `_first_published_at`**, on records of collections with drafts:
   when the record was first published. Publishing again does not change it, an unpublish
   keeps it, and a publish after an unpublish keeps the first time. It is `null` on a
   working copy that was never published. Like the other keys drafts add, it comes with
   every read (`fields` does not choose it), is refused as input, and is not in version
   snapshots, which hold content.
2. **Storage: a nullable timestamp column of the same name in both tables.** The working
   table holds the truth, so an unpublish (which deletes the published row) loses nothing;
   publishing copies it to the published row. Reads of either copy then filter and sort by a
   real column on SQLite and PostgreSQL, with no join. `_published_at` stays where it was.
   A publish sets the column when the working copy has none: to the time of the record's
   first `publish` version if history has one (a record deleted and restored comes back as a
   new row without it), else to the time of this publish, the same instant as its
   `_published_at`.
3. **Filters and sorting.** `filter[_first_published_at]` takes `eq`, `ne`, the ranges and
   `null` (`null=true` finds working copies never published), in published and draft reads
   and through relations to collections with drafts. `sort=-_first_published_at` works in
   both reads. A collection without drafts refuses both.
4. **Types.** OpenAPI and `SystemFields`-based TypeScript have it on the published copy
   (`string`) and in `DraftFields` (`string | null`); Go has `pannier.Drafted.FirstPublishedAt`
   next to `PublishedAt`, since `pannier.Meta` holds the keys every record has.

**Backfill.** `pannier:migrate` adds the column to each table of a collection with drafts
that lacks it, as a safe step that says how many records it fills in, and fills it from
history in the same transaction: the `created_at` of the record's first `publish` version,
or its `_published_at` when its latest publish was its first (a publish sets
`_published_at` a moment before it appends its version, and a new first publish sets both
keys to that same moment). A record that is published, or was unpublished, but has no `publish` version gets its
`created_at`: that is a record published by turning drafts on, which writes no version, and
without drafts a record is live from its creation. Turning drafts on now sets the column the
same way. A record never published stays `null`. Two cases are approximations, documented
rather than guessed at:

- A record published when drafts were turned on and published again since gets the time of
  that later publish, the first one its history shows, not its creation.
- Versions are never pruned (the audit prune keeps them), and a backup holds the versions
  with the tables, so a restored database backfills the same. A database whose history is
  missing (imported without `pannier_versions`) falls back to `created_at` for every
  published record.

## Note, 2026-12-11: compare with live

The Changed status said that the site shows an older version, and History marked it Live,
but nothing showed what differs. The editor now compares the draft with the published
version field by field ([docs/admin-layout.md](../admin-layout.md#comparing-versions)).

1. **It reuses the compare of languages** (ADR 0029, note of 2026-12-10) rather than a diff
   view of its own: the same rows, cells, list items lined up by `_key`, stacked fallback
   and keyboard order, with the right column describing a version instead of a language.
   What is new is the highlight of the fields that differ, folding the others, and Restore
   in place of Copy.
2. **A field differs while the form's value is not the version's**, compared as the
   unsaved-change mark compares (`sameValue`), not the saved draft's. A restored field
   stops differing before the save; the fields that differed when comparing started stay
   unfolded until it stops, so restoring one does not take it, and the cursor, away.
3. **The values are read as History reads versions.** A small JSON endpoint,
   `GET …/{id}/versions/{n}/values`, calls `store.GetVersion`: a role without `preview`
   is refused, and fields hidden from the role are left out (ADR 0043). A localized field
   is that language's own value, `null` where it is not translated, as the form starts
   from, not the fallback the site reads. It answers the titles of related records and
   the media items the version points at, which the draft may no longer have. A version
   never changes, so the admin keeps the answer for the session.
4. **"Live" follows `_published_version`**, so comparing survives a save and a publish
   (after which the header says the draft matches). Any other version compares from its
   read-only view, "Compare with the current draft".

The owner accepted these choices on 2026-12-11: "Differs" compares the form's current values, "Compare with this version" only on the read-only version view, and "Live · vN" naming the save that was published.

## Note, 2026-12-15: comparing versions is its own read-only mode (accepted)

Using the Studio demo, the owner found the comparison of a draft with a version hard to
read and easy to misuse: one side was editable inputs and the other not, the editor's
actions (Preview, Details, More actions) stayed available, a change inside a block was not
marked, the heads had an oversized rule, and "Show unchanged fields" had no visible effect.
Mock-ups from the real admin compared side by side with an inline layout; the owner chose
side by side.

- **A mode, not a form.** Comparing replaces the editor: nothing is editable, and Preview,
  Details, More actions, previous/next and the save bar are hidden. A bar holds "Change n
  of m" with previous/next (J/K), a list of the changes, "Restore all of vN…" and **Exit
  comparison** (Esc).
- **Old on the start side, new on the end side.** The heads say what is compared ("v2 ·
  Live · published by …" → "Draft · your working copy …"); each opens a version menu. Two
  versions where neither is the draft can be compared too; then nothing can be restored.
- **Every change is marked where it is**, by colour plus an icon and a word (Changed,
  Added, Removed, Moved "was at n"): fields, blocks, list items and fields inside them, with
  word-level marks in text. Only blocks that were moved are marked as moved.
- **Unchanged fields fold in place**, each run naming what it hides ("Show 3 unchanged
  fields · Note above, Heading, Intro"); "Show unchanged fields" goes.
- **Restoring saves.** Restoring a field, block or item saves a new draft version at once,
  with Undo in the toast; History keeps every version. "Restore all of vN" asks first, then
  returns to the editor with "Draft restored from vN · Undo". Entering the comparison with
  unsaved edits asks to save first.
- **Narrow screens** show one column with each change inline (before → after).
- **Translating side by side** (ADR 0029) stays an editor; it shares the heads, a rule only
  as tall as its text, rows that line up, and the hatch for what one side lacks.

The owner accepted these decisions on 2026-12-15, to ship in 0.1.

## Note, 2026-12-23: every version has a row in History (accepted)

A publish used to show on the save it published, first without its number, then (0.6.1) with
it. Both times the owner read the list as missing versions: the numbers at the start of the
rows went from v5 to v7. Now each version has a row of its own, a publish as one line. What
the older rule guarded against, a newest row that reads as newer than what is live, is said
by the marks: **Live** is on the publish the site shows, **Draft** on the newest save until
it is published, and no other row has one. The comparison's menus still list saves only, as
a publish has the values of the save under it.
