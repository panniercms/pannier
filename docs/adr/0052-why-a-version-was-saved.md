# 52. Versions say why they were saved

Status: Accepted, 2026-12-16 (the owner's decision).

## Context

Every change is a version (ADR 0003), and Activity (ADR 0031) and a record's
History describe each one by its operation: create, update, delete, publish,
unpublish. Some saves are more than their operation, and the store knows it
when it writes them, but the version does not keep it:

- A restore of version 3 is written as an `update`, so Activity says "edited".
  A deleted record restored is a `create`, and reads "created".
- A duplicate is a `create` (hooks see `Event.CopyOf`, history does not).
- Publishing or reverting a release publishes each of its records; each
  record's `publish` version does not say a release did it.

Hooks already see `Event.RestoredFrom` and `Event.CopyOf`, so the facts exist;
they are lost at `version.Append`. Comparing snapshots to guess a restore is
unreliable (a record edited back by hand looks the same), and history that
keeps changes only (ADR 0050) has no snapshot to compare.

This is a storage format: once 0.1 is out, versions written without the reason
cannot get it back. It is cheap now, before the first release.

## Decision

The versions table gets one nullable JSON column, `cause`. A version saved by
plain editing has none (SQL NULL). Otherwise it holds one or more of:

| Key | Value | Written by |
| --- | --- | --- |
| `restored_from` | the version number restored | Restore, Restore and publish, also when a deleted record comes back |
| `copy_of` | the ID of the record duplicated | Duplicate |
| `release` | the release's ID | each record publish or unpublish a release makes |
| `reverted` | `true`, with `release` | each record a release revert publishes again |
| `without_approval` | `true` | a publish a review workflow had not approved, by someone allowed to skip it (ADR 0031); the reason they gave stays the changeset's note |
| `removed_locale` | the locale code | an update that removed a record's translation in one locale (`DELETE …/locales/{locale}`), so its localized fields fall back again |

In Go, `version.Version` gets `Cause version.Cause`, a struct with these
fields, each omitted when empty. The store says the cause through the
context, as it says the changeset (`version.WithCause(ctx, Cause)`), so
`version.Append` keeps its signature and its 65 callers do not change. A cause
applies to the versions written under that context, the record's own and none
of Pannier's own tables (a release's own version is described by its status,
which it already keeps).

A new migration adds the column. Laravel Go runs migrations in the order of
their names and later ones read versions, so its name sorts right after the
versions table's creation. Existing versions read back with no cause,
and are described as before. New keys may be added later; readers ignore keys
they do not know.

**What people see.** Activity and History use the cause:

- "Ada restored version 3 of **About us** in Pages" (and "restored the deleted
  **About us**" when the restore created it again);
- "Ada duplicated **About us** in Pages" (linking the original while it
  exists);
- a record published by a release: "… published **About us** with the release
  **Spring launch**"; by a revert: "… put back **About us** as it was before
  the release **Spring launch**".

The REST API's version and activity responses, and the activity exports,
include `cause` when set (OpenAPI and the generated TypeScript types say so).
Webhooks send no version object; their payloads already carry
`restored_from` and `release_id`, and stay as they are.

## Consequences

- One more column on the busiest table, NULL on almost every row.
- History tells restores from edits, which also helps someone reading why a
  value came back.
- The column records why, never who or where: who stays the actor, where the
  changeset (ADR 0031).

## Note, 2026-12-16

An audit of every action against Activity found that a publish skipping a
required approval was told apart only by the changeset's note, which
applications also write. The owner agreed to add `without_approval` to the
cause (table above), so Activity can say "… published **About us** without
the required approval" and show the reason given.

The same audit found that removing a translation reads as a plain edit, and that telling
it from one needs the locale the update removed: comparing snapshots cannot, for history
that keeps changes only. Built with the fixes of that audit as `removed_locale` (table
above), under this record's rule that new keys may be added. The owner agreed on
2026-12-16, so Activity says "… removed the Greek translation of **About us**".
