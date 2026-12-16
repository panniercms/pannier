# 31. Audit log, team tokens, review workflows and releases

Status: Accepted, 2026-12-08. Builds on [ADR 0007](0007-versions.md) (versions),
[ADR 0015](0015-roles-are-data.md) (roles), [ADR 0024](0024-drafts-and-publishing.md)
(drafts, publishing, schedules) and [ADR 0027](0027-backup-and-restore.md) (backups); takes
up ideas [#7, #8, #10, #11 and #19](../ideas.md) and Milestone 2 of the [roadmap](../../ROADMAP.md).

## Context

The owner asked about audit logs, API token management, roles, releases and review
workflows. The brief names all of them as features other products sell as "enterprise",
and says they ship free here. It also says drafts, history, rollback, approvals,
scheduling and the audit log are all built on the one version mechanism.

This record covers the four areas together because they share foundations: the
`changeset_id` on every version, the `publish` operation, the schedule table and the
permission decision with a reason. It sets the direction, the storage shapes that are
expensive to change, and the order of work. Each phase gets a short ADR of its own for
its public API before it is built, as ADR 0017 requires for anything public.

### What exists today

Found in the code on 2026-12-08:

- **Versions** (`version/`). One row per create, update, delete, publish and unpublish, in
  the write's transaction, with the actor (kind, ID, name), a changeset ID, the changed
  fields and a full snapshot. Subjects today: every collection, `@media` (uploads,
  changes, focal points, deletes), `pannier_users`, `pannier_tokens`, `pannier_roles` and
  `pannier_schedules` (set, cancelled, carried out, failed). `Store.Activity` feeds the
  home page's "Recent activity", filtered by what the viewer may read.
- **Users** (`internal/accounts`). Name, email, role, bcrypt password. Creating, changing
  and deleting a user is versioned, and a password change is listed as a changed field
  without its value. The last full-access user cannot be demoted or deleted. There is no
  way to disable a user without deleting them.
- **Tokens.** Each belongs to a user and has a name and a role. Pannier stores only a
  SHA-256 hash; the text (`pannier_1_…`) is shown once. A token's role must be covered by
  its user's role when it is created. `last_used_at` is updated at most once a minute.
  Create and revoke are versioned; revoke deletes the row. Tokens are made in the admin
  (Account page; administrators revoke from the Users page) and with `pannier:token`.
- **Roles** are rows with a permission matrix: subjects (a collection, `*`, `@users`,
  `@roles`, `@media`) × actions (`read`, `create`, `update`, `delete`, `publish`,
  `preview`). Nobody can grant more than their own role. Decisions carry a reason.
  Applications add rules in code by wrapping the authorizer (ADR 0016).
- **Rate limits.** Guests are limited per IP address (120 a minute). Requests with a
  token are not limited at all.

### Gaps found while reading

Four are bugs or near-bugs, worth fixing before any new feature (phase 0 below):

1. **A token can outlive its user's rights.** `Covers` is checked only when the token is
   created. If Ada's role goes from Administrator to Viewer, her Administrator token keeps
   acting as Administrator, because the decision uses the token's role alone
   (`internal/api/api.go`, `principal`).
2. **Sign-in is not throttled.** The admin's login calls `auth.Attempt` with no limit, so
   passwords can be guessed at network speed. Laravel Go's guide shows the fix
   ("Throttling login attempts": count failures per email and IP with `rate.Hit`).
3. **Some account writes have no version.** `DeleteUser` deletes the user's tokens with a
   bulk query, so those tokens vanish without a version each. The migration that granted
   `publish` and `preview` (ADR 0024) changed roles without versions; future migrations
   that change roles must append them as the system.
4. **`pannier_versions` has no index on `created_at`**, which every activity feed sorts by.

## Decision

### 1. Audit log

**What versions already record, and what is missing.**

| Event | Today | Proposal |
| --- | --- | --- |
| Record create, update, delete | version | unchanged |
| Publish, unpublish | version | unchanged |
| Schedule set, cancelled, carried out, failed | version (`pannier_schedules`) | unchanged |
| Media upload, change, focal point, delete | version (`@media`) | unchanged |
| User created, changed (role, email, password changed), deleted | version | add tokens deleted with a user |
| Token created, revoked | version | add rotate, expire, scope changes |
| Role and permission changes | version, full matrix in the snapshot | add role changes made by migrations; show the diff as sentences |
| Settings | the app's `settings` single collection is versioned; Pannier has no admin-edited settings yet | future Pannier settings are versioned rows |
| Sign-in, sign-out, failed sign-in | nothing | audit event |
| Token use (who, when, from where) | `last_used_at` only | `last_used_ip`, and a coalesced audit event |
| Schema plan applied (`pannier:migrate`) | nothing (Laravel's migrations table has names only) | audit event with the steps |
| Backup made, restore run | nothing; a restore also replaces the whole history | audit events, and keep the lost tail (below) |
| `pannier:media prune` deleting files | nothing | audit event |
| Where a change came from (admin, API, command, schedule), IP | nothing | changeset row |
| Audit exported or pruned | n/a | audit event |

**Two sources, one log.** Versions stay the record of every change to something that has
state. A new table, `pannier_audit`, holds only events that are not a change to a versioned
subject: sign-ins, token use, schema applies, backups, restores, exports. The Activity view,
the API and the export read both and merge them by time.

Why not put everything in versions: a sign-in has no snapshot and no "record as it was";
a failed sign-in for an unknown email has no subject at all; and these events need a
retention period, while versions are history the brief promises to keep. Writing them as
versions would give every user a new "version" per sign-in and put personal data (IP
addresses) in a table that is never pruned. Why not copy every version into `pannier_audit`
too: it doubles every write, and two copies of the truth can disagree. This bends the
brief's "built on one mechanism" slightly; the log is still built on versions for every
change, and the new table covers what is not a change.

```
pannier_audit
  id            UUIDv7, primary key (sorts by time)
  created_at    timestamp, indexed
  event         string(60)   auth.signed_in, auth.sign_in_failed, auth.signed_out,
                             token.used, token.expired_used, schema.applied,
                             backup.created, backup.restored, media.pruned,
                             access.denied, audit.exported, audit.pruned
  outcome       string(20)   ok | failed | denied
  actor_kind, actor_id, actor_name     as on versions; empty for an unknown sign-in
  subject, subject_id                  nullable strings (a user, a token, a backup file)
  changeset_id  nullable
  ip            nullable string(45)
  user_agent    nullable string(255), truncated
  data          JSON, small and event-specific; never a password, token text or snapshot
  index (actor_kind, actor_id, created_at), (event, created_at), (subject, subject_id)
```

**Changesets get a row.** A new table, `pannier_changesets`, holds one row per changeset:
its actor, `via` (`admin`, `api`, `cli`, `schedule`, `release`, `system`), IP, user agent,
request ID, an optional note (a reason, such as "Published without approval: legal
signed off by phone") and, later, a release ID. `version.Append` inserts it with the
first version of the changeset (`INSERT … ON CONFLICT DO NOTHING`, which SQLite and
PostgreSQL both support). This puts "from where" on every content change for one row
per request rather than a column per version, and gives releases (part 3) a natural
place to hang. The HTTP layer puts the origin into the context; `version` and a new core
package `audit` read it from there and import nothing from the web layer, so the
architecture test still holds. Old changesets simply have no row.

**What is recorded, and how much.**

- Every sign-in, sign-out and failed sign-in. For a failed sign-in Pannier records the
  user only when the email belongs to one; an unknown email is recorded as "unknown
  account" with the IP, never the text typed, because people type passwords into the
  email field. A throttled attempt is one event per lockout, not one per request.
- Token use: at most one `token.used` event per token, per IP, per hour, written where
  `last_used_at` is updated now. Writes made with a token are versions already.
  Presenting an expired token is recorded (once per token per hour); an unknown token
  cannot be tied to anything and goes to the application log only.
- `access.denied` only for refused changes to `@users`, `@roles` and `@audit`: low
  volume, and it is what a security review asks for ("who tried to make themselves an
  administrator"). Refused content writes are not recorded.
- Commands (`pannier:migrate`, `pannier:backup`, `pannier:restore`, `pannier:user`,
  `pannier:token`, `pannier:role`, `pannier:media prune`) record the operating-system user
  and host in their changeset or event, since they run as the system.

**A restore must not erase its own trail.** A restore replaces `pannier_versions` and
`pannier_audit` with the backup's. Before swapping, `pannier:restore` writes every version
and audit row newer than the backup's `created_at` to
`storage/backups/audit-before-restore-<time>.jsonl`, next to the safety copy ADR 0027
already keeps. After the swap it writes `backup.restored` into the restored database with
the backup's date, the path of that file and who ran it.

**Retention.** `pannier_audit` rows are deleted after `AuditRetention` (default 365 days)
by `pannier:audit prune`, which Pannier registers to run daily, like `pannier:publish-due`.
Pruning records `audit.pruned` with the range and count. Versions are never pruned by
retention; erasure of personal data in them stays the redaction of ideas #10, which will
also cover `actor_name` and `ip` in audit rows and changesets.

**Privacy.** IP addresses are personal data. `Config.AuditIPs` is `full` (default),
`truncated` (IPv4 to /24, IPv6 to /48) or `off`. The IP is the one Laravel Go resolves
through its trusted-proxy settings; `pannier:doctor` warns when every recent event has the
same private address, which usually means the proxy is not trusted. The admin page that
lists users' sign-ins needs `@audit`, and each user can always see their own recent
sign-ins and tokens on their Account page.

**Tamper evidence: later, and simple.** An append-only table is only append-only while
nobody edits the database. The proposal, for a later phase: a daily task writes a seal row
with the SHA-256 of that day's audit and version rows (canonical JSON in ID order) and of
the previous seal, and also writes the seal hash to the application log, which is the copy
that lives outside the database. `pannier:audit verify` recomputes the chain. A per-row
hash chain (ideas #19) is rejected for now: it serialises every write in PostgreSQL, and
redaction would break it. Seals are compatible with redaction if a redaction re-seals the
day and records that it did.

**Admin: an Activity tool.** A top-level tool beside Content, Media, Users and Roles in the
studio (ADR 0018), built from the primitives in `ui.tsx`, every string through `t()`.

- One line per changeset, written as a sentence: "Ada Lovelace published 3 records",
  "Deploy token updated Hello world", "Grace Hopper failed to sign in (wrong password)
  from 203.0.113.7". A changeset opens to its versions; a version opens the existing
  version view with its diff. Role changes read as sentences ("Editor may now delete
  articles"), not JSON.
- Filters, kept in the URL: who (a user, a token, the system), what (Content, Publishing,
  Media, People and roles, Sign-ins and tokens, Schema and backups, Reviews and releases
  when they exist), collection, record, time range, and "failed or denied only".
- Links in: "Activity" on a user, a token and a record's details rail open the tool
  already filtered. Export downloads what the filters show.
- What a viewer sees: content changes follow each collection's `read` (or `preview` for
  drafts collections), as the home page does now. Changes to users, tokens and roles,
  and every `pannier_audit` event, need `read` on a new subject, `@audit`. Only full
  access has it by default.

**API and export.**

```
GET /api/v1/audit?since=…&until=…&event=auth.*&actor=user:0193…&subject=articles&cursor=…
GET /api/v1/audit/export?format=jsonl|csv&since=…      streamed
pannier:audit export --since 2026-12-01 --format jsonl > audit.jsonl
```

Each entry has `kind` (`version` or `event`), time, actor, subject, `changeset_id`, IP and
user agent (from the changeset for versions), and `data`; versions carry `number` and
`changed` but no snapshot (fetch it from `/versions`). Pages use a cursor on
`(created_at, id)`. A token with `@audit` `read` can pull the log into a SIEM. Every audit
event is also written to Laravel Go's log as a structured line, so a log shipper gets it
with no Pannier code. Exports are themselves recorded.

### 2. API tokens and roles: gaps and proposal

**Tokens.**

| Gap | Proposal | Cost |
| --- | --- | --- |
| Token keeps rights its user lost | Decide a token with its role **and** its user's current role; both must allow. Reason: "Ada's role no longer allows this, so her tokens cannot either." | S |
| No expiry | `expires_at`; the admin offers 30, 90, 365 days or never, default 90. An expired token is a 401 that says when it expired. A notification 7 days before. | S |
| No scopes narrower than a role | Optional `permissions` on the token in the role matrix's shape; the token may do what its role, its scopes and its user all allow. The admin reuses the matrix component. Saves inventing one role per integration. | S–M |
| No last-used IP | `last_used_ip`, and the coalesced `token.used` events above | S |
| No rotation | `POST …/tokens/{id}/rotate` issues a new secret with the same settings; the old one keeps working for a grace period (default 24 hours, 0 for at once). Versioned. | S |
| Tokens are never rate limited | `TokenRateLimit` (default off, to keep today's behaviour) and an optional per-token limit, with Laravel Go's throttle keyed by token ID | S |
| Every token belongs to a person | **Service accounts**: users of kind `service` that cannot sign in (no password; email optional), own tokens, and survive people leaving. History reads "Deploy bot (service)". The ceiling rule stays "a token cannot do more than its user". | M |
| No way to suspend a person | `disabled_at` on users: they cannot sign in, their sessions and tokens stop working, history and ownership stay | S |

A second sign-in factor (TOTP, passkeys) is a gap too, but separate from this record.

**Roles: field-level and record-level permissions (Milestone 2).** Briefly, because each
needs its own ADR:

- **Field level.** A role may mark a field of a collection `hidden` or `read-only`
  (`fields: {"articles": {"internal_notes": "hidden", "slug": "read"}}` beside
  `permissions`). Reads leave hidden fields out, as private fields already are for the
  Public role (`omitPrivate`); writes that change a read-only or hidden field are refused
  with a reason; history hides them too. The matrix row for a collection unfolds into its
  fields. Cost M.
- **Record level.** Start with one rule, "own records": `update`, `delete` or `publish`
  only on records the principal created. It needs a `_created_by` system column (filled
  for existing rows from each record's first version) so lists can filter on it. General
  conditions ("region = emea", attributes on users) are later, L. Because `Authorizer`
  is public (ADR 0016), record rules come as a new optional interface
  (`Filter` for lists, `DecideRecord` for one record), not a change to `Decide`. Cost M.
- **"View as" simulator** (ideas #7): pick a user and see what they may do and why. M,
  after field and record rules, which make it worth having.

### 3. Releases (ideas #8)

A release is a named set of changes to records in drafts collections, published together
in one transaction and one changeset, now or at a time, previewable as a whole, and
revertible.

**Storage.**

```
pannier_releases
  id, title, description
  status        open | scheduled | publishing | published | reverted | archived
  revision      bumped by every change to the release or its items
  publish_at, published_at, published_changeset_id, reverted_changeset_id, error
  actor fields, created_at, updated_at                (versioned under pannier_releases)

pannier_release_items
  release_id, subject (collection), subject_id
  action        publish | unpublish
  version       the working-copy version the item holds
  base          the record's latest publish/unpublish version number when added (0 if never)
  previous      on publish: the version ID of the published state the release replaced
  added_by, added_at
  unique (release_id, subject, subject_id)
```

**Items pin a version, materialised for preview.** Adding a record to a release pins a
version of its working copy, as a schedule does (ADR 0024). Editors keep working; the item
shows "changed since added" with Update. The pinned content is copied into a third table
per drafts collection, `<collection>__release` (same columns plus `_release_id`, primary
key `(id, _release_id)`, with link tables), using the code that already copies a snapshot
into the published table. That gives preview real columns and indexes, keeps pinned
content apart from the working copy, and lets one record be in two releases at once. The
planner treats the new tables like the published ones (ADR 0024 already made `store` take
table names). Media and collections without drafts cannot be in releases: their saves are
live.

**Preview.** `GET /api/v1/articles?release=<id>` and `/{id}?release=<id>` read the
published state with the release laid over it: the published table without the release's
records, `UNION ALL` the release table's rows for this release, minus records the release
unpublishes. ADR 0023's filters, sorting and expansion run over that union (expansion also
sees other collections through the same release). It needs `preview` on each collection
and a token; responses are never cached and use the draft types (`ArticleDraft`), since
items may not validate yet. The admin gets a release switcher that previews the whole
site's content through the release.

**Publishing.** `POST /api/v1/releases/{id}/publish {"_revision": 7}` checks `publish` on
every collection in it, then in one transaction and one changeset (`via: release`, the
changeset row naming the release): validates every item with every rule (Required, unique
across working, published and this release's copies), checks conflicts (below), copies
each item into the published table or unpublishes it, appends `publish`/`unpublish`
versions, and records `previous` per item. All or nothing. `_revision` works like
`_version`: nobody publishes a release that changed since they looked at it. `AfterWrite`
hooks run per record with the release ID on the event, so a webhook or CDN purge can act
once per release.

**Scheduling** reuses `pannier_schedules`: subject `pannier_releases`, the release ID,
action `publish`. `pannier:publish-due` dispatches on the subject. Scheduling freezes the
release (items cannot change until it is unscheduled), checks the scheduler may still
publish every collection when it runs, and on failure returns the release to `open` with
the reason and a notification. A record in a scheduled release cannot also have its own
publish schedule.

**Conflicts** with changes outside the release, checked when publishing and shown on the
release page at all times:

| Situation | Rule |
| --- | --- |
| Working copy saved after the item was added | Not a conflict. "Changed since added", with Update. |
| Record published or unpublished outside the release since it was added (`base` differs) | Conflict. Publishing refuses until each is resolved: keep the release's version (overwrites the live change), update the item to the latest working copy, or remove it. |
| Record in another release that published first | The same conflict, because `base` moved. |
| Record deleted | Item invalid; refused until removed. |
| Item links to a record not published and not in the release | Warning with "Add to release", as ADR 0024 offers "publish both". |
| Schema changed since the item was added | The planner migrates release tables; validation at publish catches new rules. |

No automatic merging at first. Because the base, release and live snapshots all exist, a
field-level three-way merge ("both sides changed only different fields") can come later.

**Revert.** `POST /api/v1/releases/{id}/revert` restores, in one changeset, each item's
`previous` published state (republish that snapshot, or unpublish a record that was not
published before). Items whose published state changed again after the release are listed
and left alone unless chosen one by one. A previous snapshot that no longer validates
against today's rules is refused with the reason. The release becomes `reverted`; it can
be published again.

**Permissions.** A new subject `@releases`: `read`, `create`, `update`, `delete`. Adding an
item also needs `preview` on its collection; publishing, scheduling and reverting need
`publish` on every collection the release touches, so a release grants nothing a role
does not already have.

### 4. Review workflows

**Workflows are data**, edited in the admin by people with `update` on a new `@workflows`
subject (and with `pannier:workflow` for scripts), and assigned to collections with drafts.
Processes change more often than models, and the owner chose data over code for roles.

```
pannier_workflows       id, name, label, collections (JSON list), stages (JSON), timestamps
  stages: [
    {"key": "draft",     "label": "Draft"},
    {"key": "in_review", "label": "In review"},
    {"key": "approved",  "label": "Approved", "publishable": true,
     "approvals": 1, "approvers": ["editor", "legal"]}
  ]
```

**Rules.**

- A stage belongs to a version, not a record. The working copy's stage moves to the first
  stage when a save changes content after review started, so approval of version 12 does
  not approve version 13.
- Anyone with `update` moves a document between stages that are not publishable. A
  document enters a publishable stage only when enough approvals exist **for that version**
  from roles listed in `approvers` that also hold a new `approve` action on the collection.
  Nobody counts as an approver of a version they wrote (configurable per stage).
- **Publishing is gated**: in a collection with a workflow, `Store.Publish` refuses a
  version that is not approved, with a reason ("Hello needs one more approval before it is
  published"). Publishing a version that was published before needs no new approval, so a
  rollback stays fast. Full-access roles may bypass with a written reason, which is stored
  as the changeset note and shown in Activity. `_publish: true` on save is refused in a
  workflow collection unless the caller may bypass.
- **Request changes** is a review with a comment; it moves the document back to the first
  stage and notifies the author of the version.

**Storage**, every write versioned like schedules (subject the table, ID the record):

```
pannier_workflow_states   subject, subject_id, workflow_id, stage, version, assignee_id, updated_by, updated_at
pannier_reviews           id, subject, subject_id, version, verdict (approve | request_changes), actor, body, created_at
pannier_comments          id, thread_id, subject, subject_id, version, path, quote, body,
                         actor, created_at, edited_at, resolved_at, resolved_by
pannier_notifications     id, user_id, kind, subject, subject_id, actor, data, created_at, read_at
```

**Comments.** One stream of threads per document in the details rail, with optional field
anchors: `path` is a field path that names items by ADR 0025's `_key` rather than their
position (`blocks[_key=b7Kq2mXa].heading`), so an anchor survives reordering. A field with open threads shows a count beside its label.
Anchors to a range of rich text keep a `quote` and are matched again by text; exact
ProseMirror positions are not stored, because they drift. Writing and reading comments
needs `preview` on the collection. Comments are useful without workflows and can ship
first.

**Notifications.** In the admin first: a bell in the top bar with the unread count as a
shared Inertia prop, refreshed on navigation and every minute; a "My reviews" list of
documents waiting for an approval I may give. Kinds: review requested, changes requested,
approved, mentioned (`@name` in a comment), reply, schedule or release failed, token
expiring. Email later through Laravel Go's notifications and mail, opt-in per user with a
daily digest. No websockets.

**How it composes.**

- **Drafts:** a workflow needs `Drafts: true`; the gate is on publish.
- **Scheduling:** setting a schedule needs the pinned version approved, and the check runs
  again when it is due; a withdrawn approval makes the schedule fail with the reason.
- **Releases:** any stage may be added to a release; publishing or scheduling a release
  needs every item's pinned version approved, and the release page lists the blockers.
  Approving a release as a whole is later.
- **Audit:** stage moves, reviews, comments, bypasses and releases are versions or
  changeset notes, and Activity filters them as "Reviews and releases".
- **Hooks and webhooks** gain `review.requested`, `review.approved` and `release.published`.

### How this compares

Checked on vendor pages and search results on 2026-12-08; plan names and prices move, and
sources disagreed, so treat the tiers as indicative.

| | Releases | Review workflows | Audit log |
| --- | --- | --- | --- |
| Sanity | Content Releases: release versions are separate documents (`versions.<release>.<id>`), a perspective previews one or a stack; scheduled releases lock their versions. Paid plans (sources say Growth or Enterprise); instant rollback listed as Enterprise. | No built-in stages; a workflow plugin. Comments and tasks built in. | Not checked. |
| Payload | None built in. | None built in; drafts, versions and scheduled publish are free, workflows are built with hooks and access functions. | Enterprise. |
| Strapi 5 | Releases on the Growth plan, with partial releases recently. | Review Workflows on Enterprise; stage moves appear in the audit log. | Enterprise, with CSV export. |
| Contentful | Launch app: releases published now or on schedule, on paid tiers. | Workflows app on Premium. | Not checked. |
| **Pannier** | Pinned items, materialised preview, conflict rules, revert. Free. | Stages as data, approvals per version, publish gate, field-anchored comments. Free. | Versions plus audit events in one feed, export and API. Free. |

What Pannier does differently: approvals attach to a version, so editing after approval
cannot slip into a publish; releases, schedules and reviews all go through the one
`publish` operation and changeset; and the audit log is the history the product already
keeps, not a second system. None of this is claimed as new.

Sources: [Sanity content releases](https://www.sanity.io/content-releases),
[Sanity release document flow](https://www.sanity.io/docs/content-lake/content-release-document-flow),
[Strapi features and plans](https://docs.strapi.io/cms/features),
[Strapi enterprise updates](https://strapi.io/blog/strapi-enterprise-updates-your-own-ai-provider-wider-audit-logs-and-partial-releases),
[Payload audit logs](https://payloadcms.com/enterprise/audit-logs),
[Payload drafts](https://payloadcms.com/docs/v3/versions/drafts.md),
[Contentful Launch](https://www.contentful.com/marketplace/launch),
[Contentful pricing and Workflows](https://contentful.com/blog/updated-pricing-and-workflows-app).

### Phases and cost

S = days, M = 1–2 weeks, L = more. Everything ships in the open-source build; nothing is
behind a plan, a licence key or a flag that a paid service turns on.

| Phase | Contents | Cost |
| --- | --- | --- |
| 0. Fixes | Token ceiling at decision time, sign-in throttle, versions for tokens deleted with a user and for role migrations, index on `pannier_versions.created_at` | S |
| 1. Audit | `audit` package, `pannier_audit`, `pannier_changesets`, sign-in and token events, command events, restore trail, retention, IP setting, API and export, log mirror | M |
| 1b. Activity tool | Admin view with filters, sentences, links in, export | S–M |
| 2. Tokens | Expiry, scopes, last IP, rotation, token rate limits, disabled users, service accounts | M |
| 3a. Comments and notifications | Threads with field anchors, bell, mentions | M |
| 3b. Review workflows | Workflows as data, stages, `approve`, approvals per version, publish gate, bypass, My reviews | M–L |
| 4. Releases | Tables, release copies in the planner, preview, publish, schedule, conflicts, revert, admin | L |
| Later | Field-level permissions (M), "own records" (M), view-as simulator (M), seals and `pannier:audit verify` (S–M), email notifications (S–M), three-way merge for release conflicts (M), release approval, per-stage permissions | — |

Reviews come before releases because Milestone 2 names them, more teams hit them first,
and releases then only need to check approvals rather than be retrofitted. Field and
record permissions can run in parallel with phase 2 under their own ADR.

## Alternatives considered

- **Audit events as versions.** One table, but sign-ins are not changes, would need fake
  subjects for unknown accounts, and would put IPs into history that is never pruned.
- **Copy every version into `pannier_audit`.** One table to query, at the cost of every
  write twice and two copies that can disagree.
- **IP columns on versions instead of a changeset row.** Repeats the same IP on every
  version of a request, and gives releases and bypass notes nowhere to live.
- **Per-row hash chain now** (ideas #19). Serialises writes on PostgreSQL and breaks on
  redaction; daily seals give most of the value later.
- **Releases that publish the latest working copy, with nothing pinned.** Simpler, but a
  save made after review goes live unseen, which ADR 0024 refused for schedules.
- **One open release per record, overlaid from snapshots in Go.** No new tables, but list
  previews with filters, sorting and paging would be wrong or slow.
- **Editing inside a release** (Sanity's model, a separate working copy per release).
  Allows two different futures for one record authored separately; L, and it changes
  what the editor screen edits. Kept for later, if teams ask.
- **Workflows in code** (`schema.Collection{Workflow: …}`). Reviewed in pull requests, but
  every process change needs a deploy, unlike roles.
- **Approval as a stage on the record** (Strapi's model). Simpler, but approval survives
  later edits unless every save resets it; tying approval to a version makes the rule
  exact.

## Consequences

- Five new tables at most per phase, all Pannier's own; the release phase adds a third
  table per drafts collection and its link tables, which backups, the planner and
  `pannier:doctor` must know.
- `version.Append` gains one cheap insert per changeset.
- New permission subjects `@audit`, `@releases`, `@workflows` and the action `approve`
  enter the roles matrix; migrations grant them to full access only, and keep every
  role doing what it did.
- `Store.Publish` gains a workflow gate, which applications and the API see as a refusal
  with a reason, like any other.
- A restore keeps the trail it would otherwise lose, in a file beside the safety copy.
- Pannier stores IP addresses for the first time; the privacy setting, retention and the
  redaction design of ideas #10 must ship together with phase 1.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **Audit storage: versions for changes, a separate `pannier_audit` table for sign-ins,
   token use, schema applies and backups, and a `pannier_changesets` row for "from where",
   merged in one Activity feed?** Recommended: yes. Alternative: everything as versions.
2. **Retention and IP addresses: keep audit events 365 days, store full IPs by default
   with `truncated` and `off` settings, never prune versions, tamper-evident seals later?**
   Recommended: yes. Alternative: truncate by default (more private, less useful after
   an incident).
3. **Ship phase 0 now as fixes: a token never does more than its user's current role,
   and sign-in is throttled?** Recommended: yes, before any feature; the first is a
   privilege bug today.
4. **Tokens: expiry defaulting to 90 days (never allowed), scopes in the matrix's shape,
   and service accounts as users that cannot sign in?** Recommended: yes. Alternative:
   tokens without a user, which breaks the one ceiling rule.
5. **Review workflows as data edited in the admin, with approvals tied to a version, a
   publish gate, and a full-access bypass that requires a written reason?** Recommended:
   yes. Alternative: workflows in code; or no bypass at all (safer, but an outage fix
   would wait on a reviewer).
6. **Releases: pinned versions copied into `<collection>__release` tables, a record
   allowed in several open releases, conflicts refusing publish until resolved per record,
   and this order (fixes, audit, tokens, comments and reviews, releases)?** Recommended:
   yes. Alternative: releases before reviews, if a campaign need is closer than a team
   need.

## Note, 2026-12-09: notifications start in Milestone 1 ([ADR 0042](0042-notifications.md))

`pannier_notifications` and the bell are built in Milestone 1 for system events (failed
schedules, deactivation and reactivation, accepted invites, reset links used, failed email).
The table's shape is refined there: the actor is split into `actor_kind`, `actor_id` and
`actor_name`; `count`, `group_key` and `updated_at` carry coalescing; the text is a
`server.notification.*` key rendered when shown; links are built by the admin. Phase 3a adds
its kinds (review requested, changes requested, approved, mentioned, reply, release failed) to
that table and bell rather than creating them. "Token expiring" is built with token expiry in
phase 2. Email is a digest through ADR 0035's Pannier mail jobs, not Laravel Go's notifications
package, for the reasons in ADR 0042 section 1.

## Note, 2026-12-09: phase 2 as built

Phase 2 is built as the table in section 2 says, with these details decided while
building it (none changes a decided question):

- **Rotation keeps the row.** A rotation replaces `hash` and keeps the old one in
  `previous_hash` until `previous_expires_at`, so the token keeps its ID, history and last
  use. One previous secret at most: a second rotation within the grace period ends the
  first one's at once. The grace period is at most 7 days, and none for an expired token.
  A rotation starts the token's lifetime again (or takes a new one).
- **Scopes are applied around the authorizer.** `access.Principal` gains `Scopes`; the
  store wraps whatever authorizer it has with `access.Scoped`, so an application's own
  authorizer (ADR 0016) cannot let a scoped token past its scopes. A read the scopes leave
  out still works when the Public role allows it, as "tokens see at least as much" says.
  A scope the token's role does not grant is refused when the token is made.
- **Service accounts' email** is optional in the admin. The column stays unique and
  required, so an account without one stores a reserved address under `service.invalid`
  (RFC 2606), shown as none. Service accounts never count as the administrator Pannier
  keeps and receive no notifications.
- **Expiry notices** are recorded on the token (`expiry_notice`), not as versions, so each
  kind is sent once per expiry date. The date is shown as an ISO date in every language,
  since the server has no locale-aware date formatting.
- **`pannier:token` defaults to 90 days** like the admin; this is the release's one
  breaking change for scripts, and is marked in the changelog.
- ADR 0039's `audience` column is left to that phase; it is one added column beside these.


## Note, 2026-12-10: phase 3a (comments) as built

Comments are built as section 4 says, on ADR 0042's table and bell. These details were
decided while building them; the ones marked **for review** touch storage or the public
API and wait on the owner's agreement:

- **Path notation (for review).** A thread's `path` uses the dotted form ADR 0032 built for
  the preview's marks and the form's `data-field` (`sections.b7Kq2mXa.heading`), not the
  bracket form this record sketched (`blocks[_key=b7Kq2mXa].heading`). The rule is the
  same, an item named by its `_key`, never its position; one notation across marks, the
  form and comments lets the admin reuse click-to-edit's `reveal` to go to a comment's
  field. A path to an item itself (`sections.b7Kq2mXa`) is allowed. Paths are checked
  against the schema (a field, a list's item key, a sub-field any of its block types
  has), not against the record's current items, so an anchor outlives its item; the
  admin then says "a field that is no longer in the document".
- **Storage (for review).** `pannier_comments` is the line above, refined as ADR 0042
  refined notifications: `actor` and `resolved_by` are each split into `_kind`, `_id` and
  `_name`; a `mentions` JSON column keeps each mentioned user's ID and name at the time;
  a thread's anchor (`path`, `quote`, `version`) and its resolution live on its first
  comment, whose `thread_id` is its own ID. Indexes: `(subject, subject_id, created_at)`
  and `thread_id`. Limits: 5,000 characters a comment, 500 a quote, 20 mentions.
- **Permissions.** Reading and writing comments needs `preview`, as section 4 says, on a
  collection with drafts, and `read` on one without (where `preview` does not apply):
  the action that reads the record's working copy and history. Never a guest. Only the
  author edits a comment. The author deletes it, or anyone with `update` on the
  collection; deleting a thread's first comment deletes the thread, which needs `update`
  when others replied. Anyone who may comment resolves and reopens; a reply to a resolved
  thread reopens it.
- **Audit.** Every write is a version under the subject `pannier_comments` with the
  comment's ID (create, update for an edit or a resolve/reopen, delete), in the write's
  transaction, so the changeset row says where it came from. Activity lists them as
  `comment.created`, `comment.updated` and `comment.deleted`, in a new "What" group,
  `reviews` ("Comments and reviews"), which reviews and releases join later. As for
  schedules, the version subject does not carry the collection, so a person sees them
  with `@audit` `read`, or when they may comment on every collection.
- **Notifications.** `comment.mentioned` (one item per mention, never coalesced) and
  `comment.replied` (the thread's authors and mentioned people; coalesced per thread and
  UTC day, through a new `Occurrence.Group`). A reply that mentions a participant tells
  them once, as a mention; an edit tells only the people it adds. Recipients must be
  active people who may read the document now. Items keep the record's title, never the
  comment's text, and link to the document with `?comment=<thread>`.
- **Public API (for review).** REST: `GET|POST /api/v1/{collection}/{id}/comments`
  (a reply is a POST with `thread_id`), `PATCH|DELETE …/comments/{comment}`,
  `POST …/comments/{thread}/resolve` and `/reopen`, each answering the whole thread; in
  OpenAPI as `CommentThread`, `Comment`, `CommentAuthor`, `CommentInput`, `CommentEdit`,
  and in the generated TypeScript. Local API: `Query.Comments`, `Comment`, `Reply`,
  `EditComment`, `DeleteComment`, `ResolveThread`, `ReopenThread`, with
  `store.CommentInput`, `store.Thread`, `store.ThreadsQuery`. There is **no public event**
  (`pannier.Commented`) and no webhook name for comments yet: the store hands new comments
  to the root package through `store.WithCommented`, and Pannier's own dispatcher notifies
  after the commit. An event can be added when an application asks.
- **Ready for "Request changes".** Each thread keeps the version it was started on, so
  phase 3b's `pannier_reviews` row (verdict `request_changes`, with its body) can list the
  comments made on the same version beside it; a nullable `review_id` on comments can be
  added then without migrating data. Nothing of phase 3b is built.
- **Not built yet.** The admin does not yet start a thread from a selection inside rich
  text, nor highlight a quote in the field; the API takes and returns `quote`, and the
  rail shows it. Comments of a deleted record stay, and come back with a restore. No
  email for comments: digests are ADR 0042's phase 2.

The owner accepted these decisions on 2026-12-10, including the REST and local API shapes
for comments (3).

## Note, 2026-12-10: field-level permissions (ADR 0043)

The paragraph "Roles: field-level and record-level permissions" is replaced by
[ADR 0043](0043-field-and-record-permissions.md). Its field level is built (phase 1):
read-only and hidden fields per role, the matrix unfolding into fields, reads and history
leaving hidden values out, refused writes with reasons. Where this record sketched
"history hides them too", ADR 0043 also removes hidden fields from `changed` and keeps the
version, and where it sketched "own records" on a `_created_by` column, ADR 0043 uses a new
`owner` column (phase 2). Hidden fields are audited as content: a version of a record
hides them from whoever cannot see them, in the audit API and export too.

## Note, 2026-12-10: phase 3b (review workflows) as built

Review workflows are built as section 4 says ([docs/workflows.md](../workflows.md)). These
details were decided while building them; the ones marked **for review** touch storage,
permissions or the public API and wait on the owner's agreement:

- **`approve` (for review).** A new action in `access.Actions`, applying to collections
  with drafts and to `*`, never to an `@` subject (`Normalize` drops it there). It has
  **no own form**: ADR 0043 gives `:own` to the actions that act on a record one owns, and
  approving one's own version is what the stage's self-approval rule decides, so
  `approve:own` would only ever mean "approve nothing". Super roles hold it, as they hold
  everything; no migration grants it to anyone else, so every role keeps doing what it
  did. The matrix gains an **Approve** column, and ticking it brings Read and Read drafts.
- **`@workflows` (for review)** takes `read` (the Workflows tool, `GET /workflows`) and
  `update` (create, change and delete), like `@mail` takes three; `*` does not cover it
  and the Public role can never hold it.
- **Storage (for review).** `pannier_workflows` as sketched, with `name` unique and
  `label` up to 80 characters; a stage gains `self_approval` (section 4's "configurable
  per stage"), and `approvals` and `approvers` are refused on a stage that may not be
  published. The first stage may not be publishable, and at least one stage must be.
  `pannier_workflow_states` is keyed by `(subject, subject_id)` with `updated_by` split into
  `_kind`, `_id` and `_name`, as comments split their actor; `assignee_id` is there,
  unused. `pannier_reviews` splits the actor the same way and adds `actor_role`, the
  reviewer's role when reviewing, so a stage's `approvers` are checked against what the
  reviewer was. Indexes: `(workflow_id, stage)` on states, `(subject, subject_id, version)`
  on reviews.
- **A save starts over without a write.** A state row holds the save (`version`) it was
  given to; a document whose latest save is newer, or whose row names another workflow or
  a stage the workflow no longer has, is in the first stage. The reset of section 4 is
  therefore exact without touching the save path, and is not a version of its own; the
  next move is. Deleting a workflow leaves its rows, ignored from then on.
- **Counting approvals.** An approval counts for one version, once per reviewer, when
  given after that version's last request for changes, by a role the stage names (any,
  when it names none), and not by the version's author (the user, or a token's user)
  unless the stage allows it. Approving moves the document at once to the next stage that
  may be published when the count is reached (from the first stage too: approving a draft
  directly is allowed). Moving into a publishable stage by hand needs the same count;
  moving between other stages needs only `update` on the record (`update:own` reaches own
  records). Withdrawing an approval the stage needed moves the document back to the
  nearest earlier stage that is not publishable.
- **The gate.** `Store.Publish` (and `PublishAll`, `_publish`, bulk Publish, restore and
  publish, and scheduled publishes) refuses a version unless its document is in a
  publishable stage at that version with the approvals the stage asks for now, or the
  version was published before (a rollback). The refusal is a `DeniedError` with the
  reason ("“Hello” needs 1 more approval before it is published."). Setting a schedule
  checks the pinned version the same way, with no bypass; the due run checks again.
- **Bypass (for review).** `PublishOptions.Bypass`, `_bypass_reason` in the publish body
  and beside `_publish: true` on a save. Allowed for a super role, and for the system
  principal; never for a token narrowed by scopes, and never from an agent (the origin
  says `agent`), whatever the token's role. The system does **not** bypass by itself: a
  seeder publishing into a workflow collection passes `Bypass`. The reason, at most 500
  characters, is the note of a changeset of its own (`audit.Origin.Note`), which Activity
  already shows. A reason sent with a version that turns out approved is kept all the
  same.
- **Request changes** needs `approve` and a body, and keeps the body on the review row;
  no comment thread is made and no `review_id` is added to comments. It moves the
  document to the first stage and voids the version's earlier approvals.
- **Notifications.** `review.requested` when a document moves to a stage after the first
  that waits for approvals, to everyone who may approve it then and may read the
  document; `review.approved` when an approval makes it publishable, and
  `review.changes_requested`, to the version's author. Items keep the stage's label and
  the record's title, never a review's text.
- **Audit.** Workflows are versions under `pannier_workflows` (shown with `@audit` or
  `@workflows` `read`); stage moves under `pannier_workflow_states` and reviews under
  `pannier_reviews` (shown like comments). Event names: `workflow.created|updated|deleted`,
  `review.moved`, `review.given` and `review.withdrawn` (the verdict is in `data`), in the
  "Comments and reviews" group.
- **Public API (for review).** REST: `GET|POST /api/v1/workflows`,
  `GET|PATCH|DELETE /api/v1/workflows/{id or name}`, `GET /api/v1/workflows/reviews`,
  `GET /{collection}/{id}/workflow`, `POST /{collection}/{id}/workflow/stage`,
  `POST /{collection}/{id}/reviews`, `DELETE /{collection}/{id}/reviews/{review}`, and
  `_bypass_reason`; no collection may be called `workflows` (a new
  `schema.WorkflowsName`). OpenAPI and TypeScript: `Workflow`, `WorkflowStage`,
  `WorkflowInput`, `DocumentReview`, `Review`, `ReviewActor`, `StageMove`, `ReviewInput`,
  `WaitingReview`. Go: `access.Approve`, `access.Workflows`, `access.WorkflowActions`;
  `store.Workflow`, `Stage`, `WorkflowInput`, `DocumentReview`, `Review`, `ReviewActor`,
  `ReviewInput`, `MoveInput`, `Verdict` (`Approve`, `RequestChanges`), `WaitingReview`,
  `ReviewChange` and its kinds, `WithReviewed`, `ErrNoWorkflow`, `PublishOptions.Bypass`,
  the tables and `WorkflowMigration`, and `Store.Workflows`, `Workflow`, `WorkflowOf`, `WorkflowCollections`,
  `CreateWorkflow`, `UpdateWorkflow`, `DeleteWorkflow`, `ReviewOf`, `MoveStage`, `Review`,
  `WithdrawReview`, `ApproveDecision`, `BypassDecision`, `WaitingReviews`, `Stages`; the
  local API's `Content.Workflows()` (`WorkflowService`) and `Query.Review`, `MoveStage`,
  `Approve`, `RequestChanges`, `WithdrawReview`; `pannier:workflow`.
- **Not built yet.** Section 4's hook and webhook events (`review.requested`,
  `review.approved`): as for comments, the store hands moves and reviews to Pannier's own
  notifier only. Assignees. A stage column in the collection table. Email for these
  notifications (ADR 0042's digests). Releases (phase 4) will check approvals per item.
- The reference app gains an `announcements` collection with drafts, which the admin's
  browser tests put through a workflow without touching the collections other tests
  publish.

## Note, 2026-12-10: Activity pages like the collection tables

The owner found Activity's paging hard to use: **Older** and **Back to the newest**, with
no count and no way back one page. Activity now has what the collection tables have: the
entries shown out of how many, a page size (25, 50 or 100; 50 by default, as theirs, where
it was a fixed 100), and previous and next with "Page N of M", all in the URL.

It keeps cursor paging rather than the tables' offsets. The log is two tables merged
(versions and audit events), so a page at offset *n* means reading *n* + the page size
from each and merging them, slower the further back one goes, while a cursor (an entry's
time and ID) costs the same on every page. So there is no jump to a numbered page. The
store gained the other direction: `LogQuery.After` reads the page just newer than a
cursor and `LogPage.PrevCursor` gives it (the HTTP API still pages forward only, and its
responses are unchanged). The count, `Store.LogCount`, is two `count(*)`s with the same
filters, in all and newer than the page's first entry (which numbers the page); each stops
at 10,000 so a long log is never counted in full, and past that the page says "of more
than 10,000".

The owner accepted the phase 3b decisions above on 2026-12-10, including that no collection
may be named `workflows` and that `approve` has no `:own` form, and the Activity paging note
(previous and next with a count capped at 10,000, no jump to a page number).

## Note, 2026-12-10: the "View as" simulator (ADR 0043)

The "View as" simulator sketched under ideas #7 is built as phase 4 of
[ADR 0043](0043-field-and-record-permissions.md): a full-access administrator sees a user's
access with its reasons, then opens the admin as that user, read-only. Opening it is a new
audit event, **`access.simulated`** (the administrator is the actor, the user the subject),
in `audit.Events`, the Activity view and [docs/audit.md](../audit.md). The requests made
while viewing are reads as the user; nothing they could change is let through.

## Note, 2026-12-10: phase 4 (releases) as built

Releases are built as section 3 says ([docs/releases.md](../releases.md)). These details
were decided while building them; the ones marked **for review** touch storage,
permissions or the public API and wait on the owner's agreement:

- **Release copies hold columns only (for review).** `<collection>__release` has the
  collection's own columns (system columns, owner and every field with a column), without
  unique indexes, plus `_release_id`, keyed by `(id, _release_id)`. It has **no link
  tables and no locales table** yet, where section 3 sketched "with link tables": the
  copies are a read model for previews, and publishing reads the pinned version itself
  (`Store.publish` with `Version`, as a schedule does), so nothing is lost. A read through
  a release takes the rows to show, their filters, sorting, search and paging from the
  union of published and release rows, and then lays each held record's pinned version
  over it, many-to-many links and every locale included. What this leaves: a filter on a
  many-to-many field, or on another locale's value, compares the **published** links and
  values of the records the release holds. Link and locales tables for release copies can
  be added later without changing the API.
- **The planner rebuilds, never converts (for review).** Since the copies are derived
  from the items, `pannier:migrate` creates the table (a safe step, filling it from the
  pinned versions), rebuilds it when the collection's columns change name or kind, and
  drops it (a risky step that counts the items left invalid) when drafts are turned off.
  Rebuilding takes values by name, honours `RenamedFrom`, and leaves empty a value the new
  kind cannot hold; publishing validates the pinned version anyway. Backups carry the
  tables like any other.
- **Storage (for review).** `pannier_releases`: `id`, `title` (120), `description`,
  `status`, `revision`, `publish_at`, `published_at`, `published_changeset_id`,
  `reverted_changeset_id`, `error` and `error_text` (the reason as a message, as
  schedules keep it), `created_by_kind|id|name` (the actor split as elsewhere),
  `created_at`, `updated_at`. `pannier_release_items`: as sketched, with `added_by` split
  the same way, primary key `(release_id, subject, subject_id)`, an index on
  `(subject, subject_id)` and a cascading foreign key to the release. **`previous` is the
  number of the save that was published before** (null when none), not a version ID:
  reverting republishes that save through the same path as a rollback, which also needs
  no new approval. `pannier_changesets` gains a nullable, indexed `release_id`, and
  `audit.Origin` a `Release`, with the new origin `via: release`, which a scheduled
  release's changeset also carries (rather than `schedule`).
- **Statuses.** `open`, `scheduled`, `published`, `reverted`. `publishing` is not stored:
  a release is published in one transaction, so nobody sees it half done. `archived` is
  not built: a release that is no longer wanted is deleted, which keeps what it published
  and its history.
- **Revision.** Every change to a release or its items bumps `revision`; publishing,
  scheduling, reverting, changing and the item routes take `_revision` (optional; zero
  skips the check), and a stale one is a 409. A schedule stores the revision the release
  has once scheduled.
- **Items.** Adding pins the latest save (zero for an unpublish) and takes `_version` as
  publishing does. "Update" (`resolve: latest`) re-pins the latest save **and** accepts
  what is live now as the base, which also resolves a conflict; "Keep release version"
  (`resolve: keep`) only accepts the base. Changing a reverted release's items opens it
  again. A release holds at most 500 items. A published release's items are frozen; so
  are a scheduled one's.
- **Permissions (for review).** As section 3, with one addition: publishing, scheduling
  and reverting also need `update` on `@releases` (they change the release), besides
  `publish` on every collection; unscheduling needs `update`. `@releases` takes read,
  create, update and delete; `*` does not cover it; the Public role can never hold it; no
  migration grants it, so only full access has it until someone gives it. Reads through
  a release need `read` on `@releases` and `preview` on each collection with drafts the
  read reaches; a guest never may. Record rules (ADR 0043) apply: adding needs the record
  within the role's reach, publishing checks each record with the owner rule, and a
  release's page leaves out items of collections the reader may not preview, counting
  them.
- **The gate.** Every publish item's pinned version is validated with every rule and the
  database's unique checks against live records, and must pass the review workflow's gate
  as `Store.Publish` runs it: approved, at the latest save, or published before. There is
  **no bypass reason for a release**; publishing a single document with a reason stays
  the way out of a hurry. Unique values between two documents of the same release are
  not compared until publishing, where the table's own index refuses the whole release.
- **Conflicts and blockers** are computed on reading (`Store.Release`) and again inside
  the publishing transaction; they are a `store.ReleaseBlockedError` (409) listing each
  with a code (`conflict`, `missing`, `invalid`, `approval`, `denied`, `scheduled`,
  `empty`). Links to records neither published nor in the release are warnings (`link`),
  from the working copy's links.
- **Scheduling** uses `pannier_schedules` with subject `pannier_releases`; `PublishDue`
  dispatches it. A failed release schedule is **deleted, not kept as failed**: the release
  goes back to `open` with the reason (`error`, `error_text`), and `ScheduleFailed` is not
  dispatched for it; the release's own `release.failed` notification goes to every active
  user who may update releases, from the system named after whoever scheduled it, as
  `schedule.failed` is.
- **Revert** republishes each item's `previous` save, or unpublishes, in one changeset;
  items whose published state changed since (or whose record was deleted) are skipped
  unless named in `include` (`collection/id`), and listed in the answer. After a revert
  each item's base is what is live then, so publishing the release again is not a
  conflict.
- **Hooks, notifications and webhooks.** Each record's hooks run as for any publish,
  with `store.Event.Release` set (and `pannier.Changed.Release`). There is no hook event
  for a release as a whole; the store hands publishes, reverts and failures to Pannier's
  root package through `store.WithReleaseChanges`, which writes the `release.published`
  webhook (family `release.*`: the release's ID, title and items the webhook's role may
  read, with the changeset of the records' own events, which carry `release_id`) and
  notifies (`release.failed`; `release.published` to the release's creator when someone
  else publishes it). Activity lists `release.created|updated|deleted|published` in the
  "Comments and reviews" group, for `@audit` or `@releases` readers.
- **Public API (for review).** REST: `GET|POST /api/v1/releases`,
  `GET|PATCH|DELETE /api/v1/releases/{id}`, `POST /releases/{id}/items`,
  `PATCH|DELETE /releases/{id}/items/{collection}/{record}`, `POST /releases/{id}/publish`,
  `POST|DELETE /releases/{id}/schedule`, `POST /releases/{id}/revert`, and `?release=` on
  every read of records; no collection may be called `releases` (`schema.ReleasesName`),
  a breaking change for an application that had one. OpenAPI and TypeScript: `Release`,
  `ReleaseItem`, `ReleaseProblem`, `ReleaseDetail`, `ReleaseInput`, `ReleaseItemInput`,
  `ReleaseItemUpdate`, `ReleaseRevision`, `ReleaseSchedule`, `ReleaseRevert`,
  `ReleaseBlocked`, and the webhook's `WebhookReleasePublishedData` (`webhook.ReleasePublishedData`
  in Go). Go: `access.Releases`, `access.ReleaseActions`; `store.Release`, `ReleaseItem`,
  `ReleaseDetail`, `ReleaseProblem`, `ReleaseBlockedError`, `ReleaseInput`,
  `ReleaseItemInput`, `ReleaseResolve`, `ReleaseStatus`, `ReleaseAction`,
  `ReleasesQuery`, `RevertResult`, `ReleaseChange`, `WithReleaseChanges`, the tables and
  `ReleaseMigration`, `ReadOptions.Release`, `ListOptions.Release`, and
  `Store.Releases`, `Release`, `ReleasesOf`, `CreateRelease`, `UpdateRelease`,
  `DeleteRelease`, `AddToRelease`, `UpdateReleaseItem`, `RemoveFromRelease`,
  `PublishRelease`, `ScheduleRelease`, `UnscheduleRelease`, `RevertRelease`;
  `audit.Release`, `Origin.Release`, `Changeset.Release`, `audit.ReleaseMigration`;
  `version.ChangesetOf`, `version.Pinned`; the local API's `Content.Releases()`
  (`ReleaseService`) and `Query.Release`; `?release=` on the site's draft view
  (`pannier.Reader`).
- **Not built yet.** MCP tools for releases (section 3 does not ask for them). Link and
  locales tables for release copies (above). Approving a release as a whole, and the
  three-way merge, are Later as section 3 says. Per-locale publishing is not built, so a
  release publishes every locale of its documents.

The owner accepted the phase 4 (releases) decisions above on 2026-12-10, including that no collection may be named `releases` and that release tables hold columns only.


## Note, 2026-12-10: security review fixes (phases 3b and 4)

- **Who wrote a version** is read once and for good: a token's user comes from the
  token's own history (its first version's `user_id`), which outlives revocation and
  expiry, before the token as it is now. Without this, a reviewer could write with a token,
  revoke it, and approve their own version. A version made by a token whose user cannot be
  told at all counts as anyone's: nobody's approval of it counts, unless the stage allows
  self-approval. No column was added and no backfill is needed: every token has had a
  creation version since phase 0.
- **Approvals count per person**: `countApprovals` and "already approved" key on the user
  a token acts for, not on the token, so several tokens of one reviewer count once. An
  approval whose person cannot be told is not counted.
- **Release detail** shows a role that reaches only its own records in a collection only
  its own items there, and leaves out the blockers and warnings that name the others;
  they count in `hidden`.
- **Reads through a release** are not published reads for field rules (ADR 0043): the
  Public role's softening applies only to what the site already shows.
