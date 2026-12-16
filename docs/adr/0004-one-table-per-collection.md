# 4. One table per collection, nullable field columns

Status: accepted, 2026-12-07 (milestone 0).

## Context

Content can be stored as one table per collection, as JSON documents in one table, or
as entity-attribute-value rows.

## Decision

One table per collection, named after it, with real columns per field and the system
columns `id`, `version`, `created_at`, `updated_at`, `created_by`, `updated_by`.
Field columns are always nullable; "required" is enforced in validation. Pannier's own
tables use the `pannier_` prefix.

## Consequences

- Other tools (BI, SQL, backups) can read the data directly. Indexes and unique
  constraints are real.
- Adding a required field never fails on existing rows. The trade-off: the database
  alone does not stop a NULL written by another program.
- Collection names must not start with `pannier_`.
