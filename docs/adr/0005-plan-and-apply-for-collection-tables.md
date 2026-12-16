# 5. Plan and apply schema changes for collection tables

Status: accepted, 2026-12-07 (milestone 0).

## Context

With models in code, a renamed field looks like a dropped column plus a new one.
Silent schema push can lose data; hand-written migrations are easy to forget.

## Decision

`pannier:migrate` compares the registry with the database and prints a plan of steps,
each marked safe, risky or destructive. Safe and risky steps apply. Destructive steps
(drop a column) need `--allow-destructive`. `schema.RenamedFrom("old")` turns a drop
and add into a rename. `--dry-run` prints the plan only. Laravel Go's migrator still
owns Pannier's system tables.

## Consequences

- Two migration commands to run (`migrate`, then `pannier:migrate`). Compose and
  `make setup` run both.
- Not yet detected: a change of a field's kind. It is listed as a first issue.
- Later: write a plan to a reviewed migration file so production replays exactly what
  was reviewed.

Note, 2026-12-08: kind changes are detected now, and a fourth mark joins the three:
**refused**, a change Pannier does not make (such as text to a relation). A plan with a
refused step does not apply, even with `--allow-destructive`; the step says what to do
instead. Which changes are safe, converted or refused is listed in the note at the end
of [ADR 0019](0019-value-formats.md).
