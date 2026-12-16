# 16. Extension points: Pannier is a dependency you build on

Status: accepted, 2026-12-07. Hooks extended by [ADR 0030](0030-local-api-and-hooks.md)
on 2026-12-08: `BeforeCommit`, `Name` and `Ops`, hooks for media and schedules, and
`AfterWrite` after the outermost commit, on Laravel Go's events. See
[docs/hooks.md](../hooks.md).

## Context

Pannier is meant to be used the way Filament, Strapi or Payload are: an application
depends on it, adds its own behaviour, and upgrades to new releases. Forking to add
behaviour would make upgrades painful. Extension points are public API, so each one is
a promise; we add them deliberately and few at a time.

## Decision

Three extension points exist now, all on `pannier.Config`:

1. **Collections** (`Config.Collections`): the models, as Go values (ADR 0003).
2. **Hooks** (`Config.Hooks`): `BeforeWrite` runs in the write's transaction after
   validation. It may change the values, which are then validated again, or stop the
   write with an error; `store.Invalid(field, message)` shows a field error to the
   editor. `AfterWrite` runs after the commit for side effects (webhooks, cache
   purges); a panic there is logged and never fails the saved write. Hooks run for the
   admin, the API and direct `Store` calls alike. (2026-12-08: ADR 0030 adds
   `BeforeCommit` and moves `AfterWrite` to after the outermost commit.)
3. **Authorization** (`Config.Authorization`): receives the default, role-based
   `access.Authorizer` and returns the one to use. Wrapping it adds rules written in
   code and defers to the roles for everything else.

Planned, each with its own ADR when built:

- **Field kinds**: a Go registration (validation, column type, OpenAPI and TypeScript
  output) paired with an admin input. The admin already picks inputs from a registry,
  `fieldInputs` in `admin/src/components/FieldInput.tsx`.
- **Admin extensions**: tools (top-level pages beside Content, Users and Roles),
  document actions and field inputs, shipped as an ES module the application serves
  and Pannier loads after its own bundle. The studio already lists its tools in one
  place (`TopBar` in `admin/src/components/Studio.tsx`).
- **Agent tools**: the same store calls exposed for agents, with the same permission
  decisions.

Rules for every extension point:

- It goes through `store`, so permissions, validation and versions always apply.
- It works the same from the admin, the API and code.
- It is documented with an example in the reference app before it is released.

## Consequences

- Applications can add behaviour without forking and keep upgrading.
- Every exported name in `pannier`, `schema`, `store`, `access` and `version` is now a
  compatibility promise, governed by [ADR 0017](0017-versioning-and-releases.md).
  `internal/` stays free to change.

## Note, 2026-12-10: field and record rules for applications (ADR 0043)

[ADR 0043](0043-field-and-record-permissions.md), phase 3, adds two optional interfaces an
application's authorizer may implement beside `Decide`, as it may implement
`access.LocaleAuthorizer`: `access.FieldAuthorizer` (read-only and hidden fields) and
`access.RecordAuthorizer` (a record rule per action). `Authorizer` itself does not change.
Their rules only add to the roles' field rules and own grants, which the store applies
whatever authorizer is installed, so wrapping the authorizer can restrict more but never
switch off what an administrator set. `access.Scoped` forwards both. The reference app shows
one (`app/content/rules.go`); [docs/permissions.md](../permissions.md) documents them.
