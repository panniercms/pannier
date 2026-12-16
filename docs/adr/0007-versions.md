# 7. Every write appends a version

Status: accepted, 2026-12-07 (milestone 0).

## Context

The brief says every write appends a version record.

## Decision

`pannier_versions` is append-only. Each create, update and delete of a record (and of
a user or token) appends one row in the same transaction as the write, with:
subject and subject ID, a per-subject number from 1, the operation, the actor (kind,
ID and name; user, token or system), a changeset ID, the changed fields and a full
JSON snapshot of the record after the change (before it, for a delete). An update that
changes nothing writes no version.

Reads: a record's history, a single version, and the record as it was at a version
or at a time (`?version=` and `?at=`).

## Consequences

- Full snapshots cost storage but make reads and restores simple and independent of
  later schema changes.
- History is complete by construction, because there is no other write path.
- Erasure requests (GDPR) need a redaction operation over snapshots. It is designed
  in docs/ideas.md (#10), not built.
