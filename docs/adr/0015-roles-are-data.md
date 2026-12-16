# 15. Roles are data, edited in the admin

Status: accepted, 2026-12-07. Supersedes the "three roles" part of [ADR 0010](0010-auth-and-roles.md).

## Context

Milestone 0 had three roles fixed in code (admin, editor, viewer), and editors could
not delete. The project owner wants complete freedom over roles and what they allow,
without changing code. Laravel Go's own authorization (`auth.Ability`, policies) is
written in code, so it does not fit roles that administrators edit at run time.

## Decision

- A role is a row in `pannier_roles`: name, label, description, a "full access" flag,
  and permissions as JSON mapping a subject to actions (`read`, `create`, `update`,
  `delete`). Subjects are a collection name, `*` (every collection, including ones
  added later), `@users` and `@roles`.
- The first migration creates admin (full access), editor (all four actions on every
  collection) and viewer (read). Administrators can change all of them except that
  `admin` always keeps full access, so an installation cannot lock itself out.
- The default authorizer reads the roles from the database for each decision, so a
  change applies at once on every server. Decisions still carry a reason that names
  the role's label ("The Author role may not delete articles.").
- Nobody can give, edit or delete a role that allows more than their own role
  (`RoleDef.Covers`). The same rule limits API tokens to their user's role. This keeps
  "may manage users" from turning into "may become an administrator".
- The last user with full access cannot be demoted or deleted.
- `pannier:role` creates or changes a role from the command line, for scripts and agents.

## Consequences

- Each decision costs one small query. If that shows up in profiles, cache the policy
  per request (Laravel Go's `r.WithContext` allows it) rather than across requests, so
  changes stay immediate.
- Per-field permissions and record-level rules ("authors edit only their own
  articles") are not data yet. Applications write them in code by wrapping the
  authorizer ([ADR 0016](0016-extension-points.md)).

## Note, 2026-12-10: field rules are data (ADR 0043)

The consequence above is half outdated. Per-field permissions are data since
[ADR 0043](0043-field-and-record-permissions.md), phase 1: a role holds `fields` beside
`permissions` (`pannier_roles.fields`), marking a field of a collection read-only or
hidden, and `Covers` compares them, so nobody gives a role that shows a field their own
role hides. The store applies the roles' field rules whatever authorizer an application
installs. Record-level rules ("own records") follow in that ADR's phase 2; until then they
are still written in code. See [docs/permissions.md](../permissions.md).
