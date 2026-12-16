# 8. SQLite by default, PostgreSQL supported, both tested

Status: accepted, 2026-12-07 (milestone 0).

## Context

## Decision

SQLite (pure Go, no cgo) is the default for local development and small installs,
with the database file in `storage/`. PostgreSQL is supported through `DATABASE_URL`.
The test suite runs on both in CI; `PANNIER_TEST_DATABASE_URL` selects PostgreSQL.

## Consequences

Only features both databases support portably are used. The binary stays static
(`CGO_ENABLED=0`).

Case-insensitive search folds both sides of a `LIKE` the same way on each database:
lower case, and σ for a final sigma (ς). SQLite's own `lower()` and `LIKE` fold only
ASCII, so on SQLite the fold is `pannier_fold`, a function Pannier registers with the
SQLite driver; on PostgreSQL it is `translate(lower(…), 'ς', 'σ')`. Nothing is stored
folded. Accents are not folded, as PostgreSQL cannot without the `unaccent` extension.
(Until December 2026 search used the query builder's case-insensitive `WhereLike`, which
on SQLite ignored case only for ASCII letters.)
