# 1. Use Laravel Go at the edges, pinned to v0.2.0

Status: accepted, 2026-12-07 (milestone 0).

## Context

The brief asks for a single Go binary with routing, auth, queues and Inertia from
Laravel Go. Laravel Go is in beta (v0.2.0, needs Go 1.27), so its APIs can change.

## Decision

- Use Laravel Go for routing, sessions, authentication, hashing, CSRF, the console,
  migrations of system tables, seeding, Inertia and HTTP tests.
- Use its database layer (`go.laravel.com/db`, `schema`) in the core too, because a
  second database layer would be worse than a dependency.
- Keep routing, sessions, auth, Inertia and the console out of the core packages,
  enforced by `internal/archtest`.
- Pin the exact version in `go.mod`. Upgrade on purpose, one version at a time.
- Read the bundled docs (`go.laravel.com@v0.2.0/docs`) before using an API.

## Consequences

A breaking change in Laravel Go touches `pannier.go`, `commands.go` and `internal/*`,
not the core. Where Laravel Go and Pannier's needs disagree, we raise it upstream
rather than work around it silently (see the "Inertia version" note in ADR 0011).

## Note, 2026-12-09: upgraded to v0.3.0

Pannier now pins v0.3.0; read `go.laravel.com@v0.3.0/docs`. The upgrade, done with the
`upgrading-laravel-go` skill in `.agents/skills/`, needed three changes:

- `accounts.User` and `accounts.Token` implement `auth.Authenticatable`. A user's
  identifier is its ID text, as before, so existing sessions and remember cookies stay
  valid. A token has no password or remember token and never signs in to a session.
- A CSRF mismatch is now a 403 with `X-CSRF-Error: token-mismatch`, not a 419. The admin
  keeps the page and what was typed, and says the page expired; the sign-in page
  reloads to get a fresh token.
- Maintenance mode and non-GET fallbacks are gone from Laravel Go; Pannier used neither.

v0.3.0 was one day old when Pannier took it. The owner decided that while Laravel Go
is on 0.x, Pannier takes each release as soon as it is out rather than waiting the two
weeks AGENTS.md asks of other dependencies: a beta's fixes matter, and its breaking
changes are cheaper to absorb one release at a time than several at once. This
replaces "one version at a time" above only in timing; upgrades still go one release
at a time, each with every check.

## Note, 2026-12-09: two findings in v0.3.0

**The sessions table does not fit Pannier's user IDs.** `session.CreateTable`
(`session/migration.go`) makes `user_id` a `BIGINT`, but the `database` driver writes
`session.Write.UserID`, the user's `AuthIdentifier` text, and Pannier's user IDs are
UUIDs, so signing in fails on PostgreSQL. Laravel Go's session guide says to create the
table yourself with a UUID `user_id` in that case, but `CreateTable` itself and the
migration new applications start with assume integer IDs. Pannier also registered no
sessions table at all, so `SESSION_DRIVER=database` could not work. Laravel Go's
repository has GitHub issues turned off, so this could not be reported upstream.

Pannier's fix: its own system migration (`accounts.SessionsMigration`) creates the table,
named by `SESSION_TABLE`, with Laravel Go's columns but `user_id` a nullable, indexed
string of 36 characters, not a native UUID, so it holds whatever text
`AuthIdentifier` returns. Every install gets it, whichever driver it uses. When the
table already exists, as when an application created it with `session.CreateTable`,
the migration only changes an integer `user_id` to text. Pannier does not call
`session.CreateTable`. The supported drivers are in
[docs/security/accounts.md](../security/accounts.md#where-sessions-are-kept).

**Ending a user's other sessions needs their password.** Laravel Go's only built-in way
to end other sessions is a password change (`auth.UpdatePassword`, or a reset): the new
hash changes the session fingerprint, and `Session.DestroyOtherSessions` deletes rows
only with a store that implements `session.UserSessions`, which the default `cookie`
driver does not. So the user must type their own password, and an administrator cannot
sign someone else out. Pannier adds a per-user session epoch instead, designed in
[ADR 0038](0038-accounts.md) (signing out everywhere) and to be built in its phase 1c.

## Note, 2026-12-09: the cache tables

A third finding of the same kind as the sessions table: Pannier counts rate limits,
sign-in lockouts, agent limits and the redirects' reload token in Laravel Go's cache, but
made no tables for its `database` store, so with `CACHE_STORE=database` every one of
those requests failed (every MCP tool call answered "internal"). Laravel Go's guide has
the application call `cache.CreateTables` in a migration of its own; an application that
uses only `pannier:migrate` has none.

Pannier's fix: a system migration (`2026_12_09_000615_create_cache_tables`) makes the
values and locks tables with `cache.CreateTables`' columns, named by `DB_CACHE_TABLE` and
`DB_CACHE_LOCK_TABLE`, for every install whichever store it uses. Unlike
`cache.CreateTables`, which fails when a table exists, it skips a table that is already
there, so an application that made them itself is not broken. Like the sessions table,
they are on the default connection; `DB_CACHE_CONNECTION` is the application's to
provide for, and `pannier:doctor` probes the store so a missing table there is reported
rather than found by a failing request. See
[docs/security/accounts.md](../security/accounts.md#where-sessions-are-kept).

## Note, 2026-12-16: upgraded to v0.4.0

Pannier now pins v0.4.0, taken the day it was tagged; read `go.laravel.com@v0.4.0/docs`.
The upgrade, done with the `upgrading-laravel-go` skill, needed one change:

- **JSON bodies are read untransformed.** Since v0.4.0, `r.JSON` and `r.JSONInto` apply
  the request's input transforms, and an application's default global middleware include
  `TrimStrings` and `ConvertEmptyStrings`. Pannier read every admin and REST API body with
  `r.JSON`, so a record's strings, inside rich text too, would have been trimmed ("Hello "
  then a bold "world" lost its space), and an empty string would have arrived as null (an
  administrator could not set someone's language back to Automatic). Global middleware
  cannot be left out per route, and the list is the application's, so Pannier's handlers
  now decode `r.Body`, which keeps the bytes the client sent, with `internal/jsonbody`;
  the body limits still apply. This keeps v0.3.0's behaviour. `TestJSONBodiesAreNotTrimmed`
  fails without it. An application's own handlers keep the middleware.
- The renamed relationship methods (`WithWhere`, `HasWhere` and the rest), relationship
  names moved to the end, `Attach`/`AttachTo`, `r.ValidateIntoBag` and `r.AfterResponse`:
  Pannier, the reference app and the starters use none of them.
- Other behaviour changes, checked: password resets find users by email, which Pannier's
  own accounts already do; `UpdateOrInsert` needs lookup attributes, which both of
  Pannier's calls pass; lowercase ULIDs do not matter, as Pannier's IDs are UUIDs. The
  server now ends a request whose body stops arriving for 60 seconds
  (`SERVER_BODY_TIMEOUT`), which a slow upload that keeps sending is not.
- The sessions finding above still holds: `session.CreateTable` still makes `user_id` a
  foreign ID, so `accounts.SessionsMigration` stays.

0.4.0 adds what ADR 0050's background work (phase 4) can use: unique jobs, isolatable
commands and batch assertions. Precognition, authentication events and
`auth.AttemptThrottled` may replace parts of Pannier's own code later; each is a change of
its own, not part of this upgrade.

## Note, 2026-12-22: upgraded to v0.5.0

Pannier now pins v0.5.0, taken the day it was tagged; read `go.laravel.com@v0.5.0/docs`.
What the upgrade needed:

- **Emails take the context.** `Build(ctx)` on Pannier's own emails, the forms' public ones
  and the starters'. `Input.Mismatches` and notifications are not used.
- **IPv6 limits.** Pannier's own per-address limits use `r.IPNetwork()`, as Laravel Go's do
  now, so one line's `/64` network is one client. The addresses recorded are still the
  exact ones, masked by `Config.AuditIPs`.
- **A query is retried once after a lost connection**, outside a transaction. Checked: the
  payment checkouts and the emails kept once are written in transactions or under a key that
  refuses a second row, and a repeated insert elsewhere is refused by its ID.
- **Localization** (`lang`, `__`, `transChoice`, `htmlLang`, the `Translations` option) is new.
  It replaces nothing in Pannier: site strings and content are edited in the admin, and the
  admin's own words have their catalogues. Its current language, which jobs and emails
  carry, bears on ADR 0055, sections 1 to 3; see the note there.
- **The AI SDK** is not used: `internal/ai` stays (ADR 0053).

## Note, 2026-12-26: upgraded to v0.6.0

Pannier now pins v0.6.0, taken the day it was tagged; read `go.laravel.com@v0.6.0/docs`.
What the upgrade needed:

- **`Middleware.Proxies` is `TrustedProxies`** in `pannier:doctor` and the starters.
- **`auth.Validate` counts attempts**, five a minute for a login and network, as the admin's
  sign-in does. Checked: the admin's own limit has the same size and is counted first, so its
  message and its audit event stay; and both counts are cleared by a right password.
- **Table names follow new plurals.** Pannier names its own tables, and a collection's comes
  from its schema.
- **A unique job already waiting gives an empty ID.** Fernhallow's pre-arrival email is the
  only one, and does not read it.
- **Personal access tokens, two-factor authentication and password confirmation** are new in
  Laravel Go. They replace nothing: Pannier has its own (ADR 0038), and they stay off unless a
  site turns them on.
