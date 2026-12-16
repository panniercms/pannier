# 28. Presence: who else has a document open

Status: Accepted, 2026-12-08. Builds on [ADR 0007](0007-versions.md), the stale-save check
of the admin, [ADR 0024](0024-drafts-and-publishing.md) (who may read what) and the
heartbeat table of [ADR 0027](0027-backup-and-restore.md).

## Context

Two editors can open the same document without knowing it. Version checks keep either of
them from overwriting the other (a save names the version it started from, and a stale
save is refused and kept), but each learns about the other only on saving, after the work
is done. Teams ask the first question of collaboration first: "is anyone else on this?"
Milestone 2 is about teams, and live co-editing is on the Later list. Presence is the
first step towards it. How it is stored and carried decides whether Pannier keeps running
as one binary on SQLite and on several servers behind a load balancer, so it is decided
here.

## Decision

**Heartbeats over plain HTTP.** Each open document editor in the admin posts a heartbeat
every 15 seconds, right away when the tab comes back into focus or view, and right away
when its unsaved-changes state flips. A tab hidden for more than a minute stops beating;
closing the tab or leaving the document sends a leave request with
`navigator.sendBeacon`. No websockets or server-sent events: every request is an ordinary
admin request, so it works behind any proxy, on any number of servers, with SQLite or
PostgreSQL.

```
POST /admin/collections/{collection}/{id}/presence
     {"session": "3f0c…", "editing": true, "base": 11}
→ 200 {"people": [{"name": "Ana Silva", "editing": true, "since": "2026-12-08T10:15:00Z", "self": false}],
       "latest": 13, "saved": 12, "list": {"0193…": [{"name": "Ana Silva", "editing": true}]}}

POST /admin/presence/leave   session=3f0c…
```

**A small table, `pannier_presence`**, one row per open tab: the user's ID, the
collection, the record ID, a per-tab session ID made in the browser, `editing` (the tab
has unsaved changes), the version the tab is based on, when it opened this document
(`started_at`) and when it was last seen (`seen_at`, indexed). The primary key joins the
user's ID and the session ID, so one user cannot overwrite another's row. Moving a tab to
another document replaces its row. A row older than **45 seconds** (three beats) is
ignored, and rows older than that are deleted now and then by a heartbeat, so the table
holds about as many rows as there are open editors.

**The response says who else is here and what the newest version is.** `people` lists the
other users on the document, one entry per user however many tabs they have, earliest
first, with their name, whether any of their tabs has unsaved changes, and since when. The
user's own other tabs come last, as one entry with `self: true`; the tab asking is never
listed. `latest` is the record's newest version number and `saved` its newest save (create
or update), the numbers the editor already compares (ADR 0024: publishing does not make a
copy stale). The editor therefore learns of someone else's save within about 15 seconds
instead of on its own save. `list` maps the IDs of the collection's records that others
have open to the people on each, for the document list.

**Permissions.** The endpoints are admin-session routes with CSRF protection, like the
admin's other writes, rate limited per user (120 a minute, enough for several tabs). A
heartbeat needs `read` on the collection and a record the user can see: in a collection
with drafts, a user without `preview` sees the published copy (ADR 0024), so `latest` and
`saved` are the published copy's version, a record that was never published is a 404, and
`list` is left out, since it would name records they cannot see. Only names are shown, the
names that version history already shows to the same people; e-mail addresses never are,
since the Users page shows them only to those who may read users.

**What the admin shows.**

- A "People here" section at the top of the details rail: avatars and names, an "editing"
  marker for unsaved changes, and "You (another tab)" last when you have the document open
  twice.
- A compact stack of avatars in the document header, visible while the rail is closed.
- When `saved` moves past the version the editor is based on, the editor reloads the
  document's props, keeps your changes and your base, and shows the stale-save bar that a
  refused save shows today ("Ana saved v12 while you were editing", "Load v12", "Save
  anyway"). It is the same code path, not a second one.
- When you start typing while someone else has unsaved changes, a quiet one-line notice in
  the editor: "Ana is also editing this document." No dialog.
- A dot on each row of the document list that others have open. The list page reads it
  with one query per page, from the same table; an open editor refreshes it with each
  heartbeat.

**Backups.** `pannier:restore` clears the table along with `pannier_processes`: rows in a
backup describe tabs that were open when it was made.

## Alternatives considered

- **Websockets or server-sent events** through Laravel Go's broadcasting and Reverb.
  Instant, but another server to run and scale, sticky connections behind load balancers,
  and a pub/sub backend for more than one server. A 15-second delay is fine for "someone
  else is here".
- **Presence in the cache** (Laravel Go's cache with expiring keys). No table, but a list
  of who is on a document needs a scan or a shared set, the `array` and `file` stores are
  not shared between servers, and the document list could not ask for a page of records in
  one query.
- **Reusing `pannier_processes`.** Its rows are processes, not people, and restore refuses
  while any is fresh; mixing them would make an open browser tab block a restore.
- **Locking a document while someone edits it** (WordPress's "is currently editing"). It
  blocks people for a tab left open over lunch, and the version check already makes
  concurrent saves safe. Presence informs; it does not lock.

## Consequences

- Every open editor writes a row every 15 seconds: a busy team of 20 editors is under two
  writes a second, well within SQLite's reach in WAL mode.
- Presence is at most about 15 seconds behind, and a tab that dies without saying goodbye
  stays listed for up to 45 seconds.
- `Store.Newest` reports a record's newest version numbers under the same permission rules
  as history and reads.
- The API and the generated types do not change; presence is part of the admin.

## Later

Real-time co-editing (multiplayer) is not built, and nothing here is in its way. When it
comes, it gets its own ADR. The likely shape:

- **Shared editing** with a CRDT (Yjs or Automerge style) per document, synchronised over
  a websocket or SSE channel per open document (Laravel Go's broadcasting, Reverb), with
  the server folding updates into the record and appending a version on save or on a
  timer. The version check becomes a merge rather than a refusal.
- **Live cursors and selections**, and who is in which field, sent on the same channel.
- **Comments** on a document or a field, as rows of their own with mentions and
  notifications.

This table is the first step of that path: it already knows which tabs are on which
document, under whose name and based on which version, and its heartbeat would become the
channel's join and keep-alive, the place where a server decides who may join the shared
session and the fallback when a websocket cannot connect.
