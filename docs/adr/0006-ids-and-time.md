# 6. UUIDv7 IDs and UTC timestamps

Status: accepted, 2026-12-07 (milestone 0).

## Context

## Decision

Records, users, tokens and versions use UUIDv7 IDs, generated in Go. Timestamps are
stored and returned in UTC, as RFC 3339 in JSON.

## Consequences

IDs are unguessable enough not to leak counts, sort roughly by creation time, and can
be created before insert. They are longer than integers in URLs.
