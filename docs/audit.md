# The audit log and the Activity view

Pannier keeps one history of who did what, when and from where
([ADR 0031](adr/0031-releases-reviews-and-audit.md)). It has three parts:

- **Versions** (`pannier_versions`), as before: every create, update, delete, publish and
  schedule of a record, a media item, a user, a token or a role.
- **Changesets** (`pannier_changesets`): one row per request, command or scheduled run
  that wrote versions. It says where the change came from.
- **Audit events** (`pannier_audit`): what is not a change to a record, such as a
  sign-in.

The **Activity** tool in the admin, `GET /api/v1/audit` and `pannier:audit export` show the
three merged, newest first.

## What is recorded

| Event | When | Notes |
| --- | --- | --- |
| `auth.signed_in` | A sign-in to the admin, or the first-run setup link | |
| `auth.sign_in_failed` | A wrong password, an unknown email, a throttled attempt, a deactivated account | See below |
| `auth.signed_out` | Signing out | |
| `auth.signed_out_everywhere` | A user signed out of every session, by themselves or an administrator (ADR 0038) | `except_current` when it was Account's "everywhere else" |
| `token.used` | An API or agent token is used, or refused (outcome `denied`) because its user is deactivated (`reason: deactivated`) or it was sent where it does not work, an agent token to the REST API or an API token to the MCP endpoint (`reason: audience`) | Once per token, per IP address, per hour, for each outcome; `previous_secret` when the secret from before a rotation was used. A refused token's last use is not changed |
| `token.expired_used` | An expired API token was presented (outcome `denied`) | Once per token per hour; `expired_at` |
| `schema.applied` | `pannier:migrate` changed the database | The plan's steps and their risk |
| `backup.created` | `pannier:backup` | The file name and what it holds |
| `backup.restored` | `pannier:restore` | The backup's date, the trail file, the safety copy, how many submissions erased, deleted or pruned since the backup were deleted again (`reapplied_deletions`), and how many webhooks the restore paused (`paused_webhooks`) |
| `media.pruned` | `pannier:media prune` deleted files | How many sizes and files |
| `access.denied` | A refused change to users or roles in the admin | The action and the reason |
| `audit.exported` | An export from the admin, the API or the command | Format, filters, count |
| `audit.pruned` | Retention deleted old events | The cut-off and the count |
| `invite.sent` | Someone was invited (ADR 0038) | The invited address as the title, the role, and `delivery`: `mail` or `shown` |
| `invite.resent` | An invite got a new link, emailed or to copy | `delivery` |
| `invite.revoked` | An invite was revoked, by a person or by deactivating its inviter (the system) | `reason`: `revoked` or `deactivated` |
| `invite.accepted` | An invitee created their account | The new user is the actor; `link_id`, `inviter`, `role`; the changeset of the user's first version |
| `invite.refused` | An invite link that no longer works was used | `reason`: `used`, `expired`, `revoked`, `inviter`, `taken`; once per link per hour; only for links that exist |
| `password.reset_requested` | "Forgot password?" for an address that belongs to a user | No actor; the user is the subject. Outcome `denied` with a `reason` (`limit`, `deactivated`, `mail`) when nothing was sent. Unknown addresses are not recorded |
| `password.reset_link_created` | An administrator or `pannier:user --reset` made a reset link | `delivery` |
| `password.reset` | A user chose a new password with a reset link | The version that changed `password` is beside it |
| `password.reset_refused` | A reset link that no longer works was used | As `invite.refused` |
| `accounts.links_pruned` | `pannier:accounts prune` deleted old links | `count` |
| `notifications.pruned` | `pannier:notifications prune` applied the notifications' retention ([notifications.md](notifications.md)) | How many it deleted, and the limits |
| `submission.listed` | Someone listed a form's submissions, in the admin or the API ([forms.md](forms.md)) | The form; at most once per person, form and hour |
| `submission.viewed` | Someone opened a submission | The form and the submission; at most once per person, submission and hour |
| `submission.exported` | An export of a form's submissions, or of one person's (Find a person) | The format, the filters and the count; for a person, `by: person`, the IDs and the count per form, never the address |
| `submission.updated` | A status change | The form, the IDs, the count from each status and the new status; one event per request |
| `submission.deleted` | Submissions deleted by a person, or with their form | The form, the IDs, the count and the reason (`manual`, `form deleted`) |
| `submission.erased` | A person's submissions erased on request, through Find a person or `pannier:forms erase` | The IDs, the count per form, the note and how many email log rows went with them; never the address |
| `submission.pruned` | Retention deleted submissions, per form | The form, the IDs and the count |
| `submission.mail_resent` | **Send again** on an email of a submission | The form, the submission, the email's kind; never the address |
| `mail.test_sent` | A test email from the Mail tool or `pannier:mail test` ([mail.md](mail.md)) | The outcome, the connection's kind and host and the reply code; never the recipient |
| `mail.log_pruned` | Retention deleted rows of the email log ([mail.md](mail.md#the-email-log)) | The count |
| `mail.log_deleted` | Someone deleted rows of the email log (Mail → Log) | The count and the IDs |
| `missing_pages.removed` | Someone removed rows of the log of missing pages (Redirects → Missing pages, [seo.md](seo.md#missing-pages)) | The count, never the paths; the subject is the redirects collection |
| `mail.resent` | **Send again** on a row of the email log | The row as subject, its mailable and its source (`submission` or `test`); outcome `failed` when sending failed. A submission's email sent again from the log is this event only |
| `webhook.secret_rotated` | A webhook's secret was rotated, or its previous secret ended early (`ended_previous`) ([webhooks.md](webhooks.md)) | The name and the overlap; `declared` for a webhook declared in code |
| `webhook.test_sent` | A test sent to a webhook | The name, the status and the error |
| `webhook.redelivered` | Messages of a webhook sent again, one or every failed one | The name and the count |
| `webhook.disabled` | A webhook turned off by Pannier, failing or gone | The name and the `reason` |
| `webhook.enabled` | A webhook turned on again | The name, what it was and why, and how many waiting messages were discarded |
| `webhooks.pruned` | Retention deleted messages of the delivery log | The count |
| `records.transferred` | Every record a user owns given to another user or to nobody ([permissions.md](permissions.md)) | The user who owned them is the subject; the new owner, how many moved and how many stayed, by collection. Each record has a version too |
| `dashboard.default_saved`, `dashboard.default_reset` | The site's default dashboard saved or reset ([dashboard.md](dashboard.md)) | The widgets. A person's own layout is a preference and is not recorded |
| `strings.confirmed` | A translator confirmed that translations of site strings are still current after their source changed | The locale and the names |
| `access.simulated` | A full-access administrator opened the admin as another user ("View as", [permissions.md](permissions.md#view-as)) | The administrator is the actor, the user the subject; `title` (their name) and `role` |
| `agent.refused` | An AI agent's tool call was refused for want of permission ([agents.md](agents.md)) | `tool`, `collection`, `reason`, `scope`, `client`; once per token and reason an hour |
| `action.run` | A record action ran, or was refused ([applications.md](applications.md#record-actions)) | The collection and record as subject; `action`, `label`, `title`, and `message` or `reason`; the changeset of its writes. Outcome `denied` without the grant, `failed` when `When`, the form or a write refused it |
| `job.retried`, `job.dismissed`, `job.cancelled` | A failed job retried, a failed job whose retry did not confirm dismissed after an administrator checked it, a queued job cancelled, in Settings → Jobs ([background.md](background.md#the-jobs-tool)) | `@jobs` and the job's ID as subject; `name`, `title`, `connection`, `queue`; for a retry whose dispatch returned an error (the job may have run or been queued), outcome `failed`, `error_kind` and `error_ref` (a reference the server log carries with the error); for one handed off whose failure stayed in the list, `settled: false`. Never what the job carries, nor the error's text |
| `workflow_run.retried`, `workflow_run.cancelled` | A failed process (a workflow run) retried, an unfinished one cancelled | `@jobs` and the run's ID as subject; `name` and `title`; when it failed, outcome `failed`, `error_kind` and `error_ref` |

None of the submission events carries an answer, an email address or a hash of one; each
keeps the form's title when it happened, so Activity names the form after it is deleted.
A test in the `audit` package fails when code records an event that is not in
`audit.Events` or has no sentence in the admin, so none is recorded and left out of
Activity.

Changes are not copied into `pannier_audit`: they are versions, and the Activity view
names them from the version (`record.published`, `user.created` (and `user.updated` with `deactivated` for a deactivation or reactivation), `token.revoked`,
`token.updated` with `secret` among the changed fields for a rotation, `role.updated` with the permissions granted and taken away, and so on).
It says more when the version shows it: a user's password or email address changed (by
themselves or by someone else); an agent token called one; a record given to another
owner, a page moved under another, a single record named by its collection; a release's
documents added, removed or brought up to date; a schedule carried out (its version's
snapshot has `carried_out`, in the changeset of the publish it made) or failed, with the
reason; a webhook's secret rotated, paused, turned off or on again.

A webhook's rotation, its turning off by Pannier and its turning on again write a version
and an event. Whoever may read the webhooks sees the change once, as the version; the
event is shown to those who may read the audit log but not the webhooks.

The **admin language** a person chooses (on the Account page, the sign-in page or setup)
is a preference, like their own dashboard: it is not in the user's versions, so it is
neither in Activity nor in History.

**Failed sign-ins.** When the email belongs to a user, the event names that user. When it
belongs to nobody, the event has no actor and the typed address is **not stored**: people
type passwords into the email field. A throttled sign-in is one event per lockout, not one
per request.

**Links.** No event, version or log line holds an invite or reset link, its secret or a
password.

**Refused requests.** Only refused changes to users and roles are recorded: they are rare
and they are what a security review asks for. Refused content writes are not recorded.

## Where a change came from

Each changeset row has:

| Column | Holds |
| --- | --- |
| `via` | `admin`, `api` (REST), `local` (the local API), `cli` (a command), `schedule` (scheduled publishing), `system` (migrations), `agent` (an AI agent's tool call, [agents.md](agents.md)), `release` (a release published or reverted), `action` (a record action's run), `job` (a queued job), `workflow` (a workflow's step, [background.md](background.md)) |
| `action`, `action_by_kind`, `action_by_id`, `action_by_name` | For `action`: the action's ID and the person who ran it, kept even when the action wrote as the system |
| `job`, `job_id` | For `job`: the job's name as Laravel Go records it and its ID; for `workflow`: the workflow's name and the run |
| `client` | For `agent`: the agent's own name and version, as it reported them (self-reported) |
| `actor_kind`, `actor_id`, `actor_name` | Who: a user, a token, or the system with a name |
| `ip`, `user_agent`, `request_id` | For web requests, per the IP setting below |
| `host` | For commands and scheduled runs: the operating-system user and machine (`deploy@web-1`) |
| `note` | A reason given with the change, such as a record action's "why" (set on the origin by the code that writes) |

Commands (`pannier:user`, `pannier:token`, `pannier:role`, `pannier:migrate`,
`pannier:backup`, `pannier:restore`, `pannier:media prune`, `pannier:publish-due`) are
recorded as `cli` with the operating-system user and host. Scheduled publishing is
`schedule`. A write through the local API is `local`, with the request's address when the
context is a request. A write in a queued job is `job`, and in a workflow's step `workflow`,
with the machine that ran it, whichever queue connection ran it, unless the job set an origin
of its own ([background.md](background.md#where-a-change-came-from)).

## The Activity view

**Activity** in the top bar shows one line per changeset ("Ada published *Hello* in
Articles", "+2 changes" when the changeset touched more), and one line per audit event.
Open a line for the versions (each links to the version view), the permissions a role
change granted or took away, and where it came from: through what, the address, the
browser or program, the machine.

The filters (who, what, collection, from, to, failed and refused only) are kept in the
URL, so a filtered view can be bookmarked or sent. Under the list, as under a collection's
table, are the entries shown out of how many ("26–50 of 136"), **Per page** (25, 50 or
100), and previous and next with "Page 2 of 6"; the page is in the URL too. Activity pages
by cursor, an entry's time and ID, older (`cursor`) or newer (`after`) than the page's
last or first entry, so the hundredth page costs what the first does; there is no jump
to a numbered page, and **Back to the newest** goes to the start. Counting stops at
10,000 entries ("of more than 10,000"). "Activity" on a user and on each of
their tokens (under **Users**) opens the view filtered to them; a record's filter is
`?subject=<collection>&subject_id=<id>`. **Export** downloads what the filters show, as
CSV or JSON Lines.

**Who sees what.** Content changes follow each collection's `read` permission (`preview`
for collections with drafts), like the home page. Changes to users, tokens and roles,
and every audit event, need `read` on **Audit log** (`@audit`) in the role matrix; only
full access has it by default. `@audit` can only be read. Every user sees their own recent
sign-ins on their Account page, whatever their role.

The submissions' events (ADR 0034) need `read` on the audit log **and** on the form's
submissions (`@submissions/<form id>`, or `@submissions` for every form); an erasure and
an export by person span forms, so they need `@submissions`. They are under **Forms and
submissions** (`group=submissions`).

Comments ([comments.md](comments.md)) are versions under `pannier_comments`, listed as
`comment.created`, `comment.updated` (an edit, or a conversation resolved or reopened) and
`comment.deleted` under **Comments and reviews** (`group=reviews`). Like schedules, they
are shown to people with `@audit` `read`, and to people who may comment on every
collection. They say who and where, never the comment's text.

Review workflows ([workflows.md](workflows.md)) add `workflow.created`, `workflow.updated`
and `workflow.deleted` (versions under `pannier_workflows`, for `@audit` or `@workflows`
`read`), `review.moved` (a stage move, under `pannier_workflow_states` with the record's
ID) and `review.given` and `review.withdrawn` (under `pannier_reviews`, with the verdict),
in the same group and shown to the same people as comments; never a review's text. A
publish without approval carries its reason as the changeset's note, as every changeset
with a reason does, and its version's `cause` has `without_approval`, so Activity and
History say "published … without the required approval" (an application's own note is
not mistaken for one).

## API

```
GET /api/v1/audit?since=2026-12-01&until=2026-12-07&group=auth&actor=user:0193…&limit=100
GET /api/v1/audit?cursor=<next_cursor from the previous page>
GET /api/v1/audit/export?format=jsonl|csv&event=auth.*        streamed download
```

| Parameter | Meaning |
| --- | --- |
| `since`, `until` | A date (`2026-12-01`, and `until` then means the end of that day) or an RFC 3339 time |
| `event` | Comma-separated names; `auth.*` matches a prefix |
| `group` | Comma-separated: `content`, `publishing`, `media`, `people`, `auth`, `schema`, `reviews`, `submissions` |
| `actor` | `user:<id>`, `token:<id>`, `user` or `token` (any), or `system` |
| `subject`, `subject_id` | A collection, `pannier_users`, `pannier_tokens`, `pannier_roles`, `@media`, `backup`, and an ID |
| `changeset` | One changeset |
| `failed` | `true` for failed and refused events only, and the versions that record a failure: a schedule or a scheduled release that could not be carried out |
| `limit`, `cursor` | Page size (1 to 500, default 50) and the `next_cursor` of the previous page |

A page is `{"data": [...], "next_cursor": "..." | null}`, ordered by `(created_at, id)`
descending. Each entry has `kind` (`version` or `event`), `event`, `outcome`, `actor`,
`subject`, `subject_id`, `title`, `changeset_id`, `via`, `ip`, `user_agent`, `host` and
`data`, and for a record action's change `action` and `action_by`; versions also carry `number`, `op` and `changed`, but never a snapshot (read it
from `/versions`). A record's version saved for a reason has `cause` ([ADR
0052](adr/0052-why-a-version-was-saved.md)): `restored_from`, `copy_of`, `release`,
`reverted`, `without_approval` and `removed_locale`, with `data.release_title` (the release's title now) and `data.original` (the
title of the record a duplicate copies, while it exists and the token may read it). The
OpenAPI document and the generated TypeScript describe `AuditEntry`, `AuditPage` and
`VersionCause`.

A token whose role shows nothing at all gets **403**; otherwise the log is filtered to
what the role may see, as in the admin. A token with `@audit` read can pull the log into a
SIEM. From the command line:

```sh
go run . pannier:audit export --since 2026-12-01 --format jsonl > audit.jsonl
go run . pannier:audit export --group auth --failed --format csv
```

**Log lines.** Every audit event is also written to Laravel Go's log as a structured line
(`pannier: audit auth.sign_in_failed`, with the event's fields; warnings for failed and
refused outcomes), so a log shipper gets it with no Pannier code. A list of more than five,
such as the steps of a first `pannier:migrate`, is its length there (`steps:17 items`); the
audit log and its export have it whole.

## Retention

Audit events are deleted after `Config.AuditRetention` (default 365 days) by
`pannier:audit prune`, which Pannier schedules daily at 03:15 on one server, like
`pannier:publish-due` (run `schedule:run` or `schedule:work`). A negative retention keeps
everything. Pruning also clears the IP address and user agent of older changesets, but
keeps the rows, since versions point at them. **Versions are never pruned.** Each prune
records `audit.pruned`.

```sh
go run . pannier:audit prune
```

## IP addresses

IP addresses are personal data. `Config.AuditIPs` decides what is kept, in audit events,
changesets and a token's `last_used_ip`:

| Setting | Keeps |
| --- | --- |
| `full` (default) | The address |
| `truncated` | IPv4 to /24 (`203.0.113.0`), IPv6 to /48 |
| `off` | Nothing |

The address is the one Laravel Go resolves through its trusted proxies. When every recent
change and event has the same private or loopback address, `pannier:doctor` warns that the
proxy in front of Pannier is probably not trusted.

## Restores keep their trail

A restore replaces the whole database, history included. Before the swap,
`pannier:restore` writes every changeset, version and audit event recorded after the
backup was made to `storage/backups/audit-before-restore-<time>.jsonl` (one
`{"kind": "changeset" | "version" | "event", "row": {...}}` per line, readable by the owner
only), next to the safety copy. After the swap it records `backup.restored` in the
restored database, with that file's path. A backup made before the audit tables existed
has no table to record it in until `pannier:migrate`; the log line is written either way.

## Not yet

Tamper-evident seals (`pannier:audit verify`) and redaction of personal data in old
versions are later phases of ADR 0031 and [docs/ideas.md](ideas.md). A changeset's
`note` exists, and holds the reason given for publishing without approval
([docs/workflows.md](workflows.md)); the admin has no field yet for typing a reason with
any other change.
