# 10. Sessions for the admin, tokens for the API, three roles

Status: accepted, 2026-12-07 (milestone 0). The roles part is superseded by [ADR 0015](0015-roles-are-data.md).

## Context

## Decision

- The admin uses Laravel Go sessions (encrypted cookie by default) and CSRF protection.
- The API uses bearer tokens: `pannier_1_` + 256 random bits, stored as SHA-256 only.
  A token's role cannot exceed its user's.
- Roles: admin (everything), editor (read, create, update; no delete), viewer (read).
  `access.Decide` returns a decision with a reason that the API and admin show.
- No default password. Production prints a one-time setup link (30 minutes) when no
  user exists. `db:seed` in a local environment creates `admin@example.com` with a
  random password printed once.

## Consequences

Custom roles and per-field rules can replace the fixed table in `access` later without
changing callers, because they already receive a reason.
