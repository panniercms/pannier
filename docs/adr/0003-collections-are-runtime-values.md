# 3. Collections are values, not generated structs

Status: accepted, 2026-12-07 (milestone 0).

## Context

Models could be Go structs with tags, code generated from a DSL, or runtime values.

## Decision

A collection is a `*schema.Collection` value with a list of `*schema.Field` values
built by constructors (`schema.Text`, `schema.Relation`, ...). The store builds row
types at runtime with `reflect.StructOf`.

## Consequences

- No code generation step for the server. One registry drives tables, validation,
  OpenAPI, TypeScript and the admin.
- Records are `map[string]any` inside Pannier, so Go code that reads records gets no
  compile-time field names yet. A typed accessor generator is a possible later addition.
- The same values could later be loaded from a file or edited in the admin, without
  changing the store.
