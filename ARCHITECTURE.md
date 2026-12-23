# Architecture

This page explains how Pannier is put together, so you know where a change belongs.
Each decision has a short record in [docs/adr](docs/adr) that says why.

## The idea in one paragraph

You describe collections (Articles, Authors) as Go values. From those values Pannier
derives everything else: the database tables, the validation rules, the REST API and
its OpenAPI document, TypeScript types, the permission checks and the admin screens.
Every write goes through one place, the store, which checks permissions, validates,
writes the row and appends a version record in the same transaction.

## Modules

| Module | What it is |
| --- | --- |
| `github.com/panniercms/pannier` (the repository root) | The library. A [Laravel Go](https://go.laravel.com) package plus the core packages. |
| `app` (in `app/`) | The reference application: a Laravel Go app that installs Pannier with a sample blog. The official binary and Docker image are built from it. |
| `github.com/panniercms/pannier/starters/<name>` (in `starters/`) | Starter sites ([ADR 0037](docs/adr/0037-starter-sites.md)): whole applications with demo content, which `cmd/pannier-new` copies into a new site. Each replaces Pannier with the checkout, so CI builds them against the same commit. |

Pannier is a library first ([ADR 0002](docs/adr/0002-library-first-with-a-reference-app.md)).
You add it to your own Laravel Go application, or start by copying `app/`.

## Packages

```
schema    Collections and fields, validation, slugs. No database, no HTTP.
access    Roles as data, principals, and permission decisions with a reason.
internal/version The append-only version table: append, list, read at a
          version or time.
internal/audit Changesets, their origins and the events that are not changes.
internal/store Reads and writes records. Permission check → validation →
          database checks → write → version, in one transaction. Also plans
          and applies schema changes to collection tables.
store, version, audit, mailer
          What sites use of the four packages of the same names under
          internal/ (ADR 0056): aliases and nothing else. Pannier's own code
          imports the internal ones. A name a site needs is added here, and
          internal/publicapi fails while a public signature names a private
          type or a public name changes.
internal/openapi The OpenAPI 3.1 document, derived from the registry.
internal/tsgen TypeScript types, derived from the registry.
internal/gogen Go types for the local API (pannier:generate --go), derived from
          the registry.
internal/engine The door to a Pannier's inside (its store, the scheduler's work)
          for Pannier's own packages and tests; sites have none (ADR 0056).
internal/forms The forms of ADR 0034 without a database or HTTP: the
          collection forms.Collection gives, its blocks and checks, a
          published form's definition, compiling it to a schema and checking
          a submission, placeholders and the visitors' messages (package
          forms until ADR 0054, step 6). The store writes submissions
          (internal/store/submissions.go) to pannier_submissions, outside the
          versions; the root package serves them (forms*.go).
i18n      Messages as keys with parameters, and the English of the server's
          messages (ADR 0036). Standard library only; the admin translates them.
          Dates in a language (FormatDate, ADR 0055) from formats.json, which
          admin/scripts/formats.mjs writes from Node's Intl; internal/datefmt
          writes them, and the admin's server messages through it.
menus     The menus' public names (ADR 0040; moved from the root by ADR 0054,
          step 1): Collection and its options, Item and Link, Name and Key.
          Builds on schema and internal/menus; the root imports it, reads
          _menu and gives templates the menu view function (menus.go).
redirects The redirects' public names (ADR 0033; moved from the root by
          ADR 0054, step 2): Collection, Name, DefaultMaxRegex and WithoutAuto,
          and the limits of the log of missing pages. Builds on schema,
          internal/redirects and internal/missingpages; the root checks and
          serves the rules and adds automatic ones (redirects*.go,
          RecordMoved).
sitestrings The site strings' public names (ADR 0040; moved from the root by
          ADR 0054, step 2): Collection, String, Entry, Long and Name. Builds
          on schema and internal/sitestrings; the root reads them
          (Content.String, StringIn) and gives templates str (strings.go).
calendars Calendar sync's public names (ADR 0050; moved from the root by
          ADR 0054, step 3): Block, FeedPath and FetchTask. Builds on store;
          the root serves the feeds, fetches the calendars and reads the
          blocked ranges (calendars.go, CalendarBlocks, fetchCalendars).
agents    The agent tools' settings (ADR 0039; moved from the root by
          ADR 0054, step 3): Config, which Config.Agents takes, DefaultPath
          and the limits' defaults. Standard library only; the root serves
          the tools (agents.go, agents_tools.go, serveStdio).
seo       Search engine metadata (ADR 0033; moved from the root by ADR 0054,
          step 4): Meta (a record's _seo), SiteMeta, MetaTag, Page and the
          checks' names, beside the JSON-LD types. Standard library only, and
          schema imports it; the root fills it (seo*.go, Content.SEOPage,
          Pannier.SiteSEO, {{seo}}, the checks).
webhooks  The senders' names (ADR 0045; moved from the root by ADR 0054,
          step 5): Config, which Config.Webhooks takes, Declared, Input,
          Header, MessageQuery, TestResult, the events Failed and Disabled,
          Events, Families and the limits; Webhook, Message and Attempt are
          internal/webhooks' types. Builds on access and internal/webhooks;
          the root delivers (webhooks.go, local_webhooks.go, WebhookService,
          deliverWebhooks). Receivers use package webhooks/receiver instead.
          ── the core above does not import Laravel Go's HTTP layer ──
forms     The forms' public names (ADR 0034; moved from the root by ADR 0054,
          step 6): Collection and its options, Config, which Config.Forms
          takes, Form and Control for the views, the captcha providers
          (CaptchaProvider, Turnstile, HCaptcha, ReCAPTCHA), the emails' data,
          PersonExport, and aliases of internal/forms' Definition, Check,
          Messages and the rest that sites used. Sits above the store: it
          uses Laravel Go's mail and HTTP client (the providers' checks), not
          its HTTP layer. The root runs forms (forms*.go, FormsService,
          SendSubmissionMail, PruneSubmissions).
pannier    (root) The Laravel Go package: the public API and the glue that wires
          the implementations in internal/. Register wires migrations,
          seeders, views, assets, routes, console commands, its services
          (pannier.From), the scheduled tasks (tasks.go) and the view
          functions. Also the local API (local.go, query.go, typed.go), the
          rendering helpers (rendering.go), the site's addresses, search
          engine metadata, sitemaps, redirects, menus and strings (site.go,
          seo*.go, sitemap.go, redirects*.go, menus.go, strings.go), the
          current language, dates and routes per locale (locale.go,
          dates.go, routes.go), forms
          (forms*.go), seeds (seed*.go) and mail sent once to whom it is
          meant (mail_once.go): see below. Config.Payments is an interface
          (payments.go), so the root package never imports payments. No package in
          internal/ imports it but the test helpers; each gets what it needs
          as values (a struct of dependencies or a few functions), which the
          architecture test checks.
internal/api      REST handlers under /api/v1 (bearer tokens; reads without one
                  are guests with the Public role).
internal/adminui  Inertia handlers for the admin (sessions), and the setup link.
internal/accounts Users, roles, API tokens (and agent tokens, ADR 0039),
                  deactivation, invite and reset links, passkeys (ADR 0038,
                  pannier_passkeys, on github.com/go-webauthn/webauthn, which no
                  other package imports but internal/passkeytest), and two-step
                  sign-in (pannier_user_factors: TOTP on crypto/hmac, recovery
                  codes).
internal/qrcode   A small QR code encoder (byte mode, level M, versions 1-20)
                  for the otpauth URI of two-step sign-in; no dependency.
internal/passkeytest A software authenticator for tests: builds the WebAuthn
                  answers a browser would send, signed in code.
internal/mcp      The MCP server for AI agents (ADR 0039): Streamable HTTP at
                  /mcp and stdio for pannier:mcp, on the official Go SDK, the only
                  package that imports it. It authenticates the agent token and
                  adapts the tools, which are plain functions on the local API in
                  the root package (agents.go, agents_tools.go); their settings
                  are package agents' Config.
internal/backup   The backup archive (manifest, SHA256SUMS), the SQLite and
                  pg_dump copies, and the pannier_processes heartbeat that
                  pannier:restore checks (ADR 0027), and the two commands
                  (commands.go).
internal/presence The pannier_presence table: who has which document open in the
                  admin, written by the editors' heartbeats (ADR 0028).
internal/preview  Live preview tokens (ADR 0032): pannier_pv1_ signing and checking
                  with a key from APP_KEY, and the helper script sites include
                  (helper.js, served as v1.js and v1.mjs).
internal/notifications The admin's notifications (ADR 0042): pannier_notifications,
                  the rules that pick recipients by permission, the coalescing
                  upsert, listing and counting filtered by what the reader may
                  see, marking read and the daily prune. Fed by Pannier's
                  events after commit (notifications.go in the root package).
internal/mailsettings The mail settings (ADR 0035): pannier_mail_settings and
                  pannier_mail_connections, the secret encrypted with APP_KEY, the
                  environment's locks, the pannier mailer (SMTP, Resend, SES,
                  Postmark, Mailgun or an offered application mailer) and the test
                  email.
internal/ai       AI in the editor (ADR 0053): the Provider interface (text, image
                  and text, text to JSON with a schema) and its two providers,
                  Anthropic on the official Go SDK (the only package that imports
                  it) and OpenAI-compatible services over plain HTTP; the
                  settings (pannier_ai_settings, the key encrypted with APP_KEY,
                  PANNIER_AI_* locks); pannier_ai_usage and the limits; and the
                  tasks (Translate, Alt text, Shorten, Rewrite, Fix spelling
                  and Search engine fields), which read records and images
                  through the store as the person and return values for the
                  form. internal/adminui serves them; nothing here saves content.
internal/maillog  The email log (ADR 0035, phase 2): pannier_mail_log and
                  pannier_mail_log_recipients, a row per email updated on each
                  attempt, the sending cap, the prune. The pannier mailer and
                  mailer.Logged write through it; the root package (mail_log.go)
                  dispatches MailSent and MailFailed and wires Find a person.
internal/mailsvc  pannier:mail (test, status, prune), pannier:reencrypt and
                  pannier:doctor's look at mail, over the two packages above.
internal/missingpages The log of missing pages (ADR 0033): pannier_missing_pages,
                  what is logged (probes and private paths left out), the
                  in-memory counter with its limits and bounds, the flush, the
                  prune. The redirects middleware counts; a tick flushes
                  (missing_pages.go); internal/adminui shows it.
internal/webhooks Webhooks (ADR 0045): pannier_webhooks (secrets and headers
                  encrypted with APP_KEY), the outbox pannier_webhook_events, the
                  delivery log pannier_webhook_messages and pannier_webhook_attempts,
                  the cached filters the outbox checks, claims and leases, the retry
                  schedule, and the HTTP sender (dial-time guard, no redirects,
                  Standard Webhooks v1 signing). No permissions: internal/webhooksvc
                  checks them.
internal/webhooksvc The webhooks' service over internal/webhooks: the permission
                  checks on @webhooks, validation and versions of every change,
                  the outbox rows each write adds, the fan-out that renders each
                  message through the webhook's role (store.ViewForWebhook), the
                  delivery passes, the webhooks declared in code, and the admin's,
                  the API's and pannier:webhooks' adapters. The root package
                  (webhooks.go) converts package webhooks' types for it and
                  hands it Pannier's events.
internal/calendar Calendar sync (ADR 0050, phase 4): RFC 5545 written and read
                  with the standard library, the feeds' hashed tokens
                  (pannier_calendar_feeds), the imported calendars
                  (pannier_calendar_imports, addresses encrypted with APP_KEY),
                  the guarded fetch, and the service the admin, the feed's
                  address, the scheduler and seeds call. The blocked ranges
                  are the store's (pannier_calendar_blocks), which NoOverlap
                  reads.
internal/netguard The dial-time address check shared by the mailer, webhooks and
                  calendar sync:
internal/jobs     The Jobs tool's reads and actions (ADR 0050, section 6): Laravel Go's
                  database queue, failed jobs and workflow runs, by name, never a
                  payload; Retry and Cancel with their audit events under @jobs.
internal/background Which queued job or workflow step a ctx runs in, for audit (a
                  core package, which may not import Laravel Go's queue): the root
                  package fills it in from queue.AttemptOf and workflow.CurrentStep.
internal/netguard The dial-time address check shared by the mailer and webhooks:
                  cloud metadata always refused, private and loopback unless
                  allowed. Standard library only.
webhook           For receivers: Verify, Sign, NewSecret and the payload's Go types.
                  Standard library only, so a receiver imports it alone.
mailer            Mail transports on Laravel Go's mail.Transport: SMTP on net/smtp,
                  Postmark and Mailgun on Laravel Go's HTTP client, Secret,
                  SMTPError, and Logged, which finds the email log as a
                  mailer.Logger service. Imports nothing of Pannier's but
                  internal/netguard, so applications may use it alone; the core
                  packages do not import it.
payments          One-off payments for records and full refunds through the
                  application's provider (ADR 0050; docs/payments.md): the
                  Provider interface, a collection's declaration, the ledger
                  (pannier_payments, pannier_checkouts), settlement under the
                  record's row lock, refunds recorded as decisions, the sweep,
                  reconciliation, the hold's workflow and the webhook. It imports
                  the root package and writes records through the local API as
                  the system; Pannier installs it through Config.Payments, so an
                  application without payments does not compile it.
payments/fakepay  A pretend provider (payments.Provider and a Laravel Go package
                  with its tables, page, routes, webhook job and retries), for
                  development, tests and the starters.
internal/fakesmtp A scripted SMTP server for tests.
tests/            The black-box tests of the root package, over HTTP (package tests).
internal/testkit  Their shared helpers: the test application, tokens, sign-in, the
                  MCP client, mail and webhook receivers. The root package's few
                  black-box tests that need export_test.go use them too.
admin/            The admin front end (React, TypeScript, Inertia, Tailwind),
                  built by Vite+ into admin/dist and embedded with go:embed;
                  its catalogues are built to admin/dist/locales (ADR 0036).
internal/brand    The product name, table prefix and token prefix, in one place.
internal/doctor   pannier:doctor and the System page's checks: the report, and
                  the checks that read only the configuration, the database and
                  the store. The root package (doctor.go) lists them with the
                  checks that read a feature's state.
internal/commands The console commands that act on the installation as a whole
                  (migrate, user, token, role, workflow, generate, publish-due,
                  references, paths, translations, media, audit, notifications,
                  tokens, accounts), given what they read as an Install value.
internal/cli      What the commands share: the "Command line" actor, counts with
                  the word that agrees, validation errors one per line.
internal/clock    The clock writes and tasks read (Laravel Go's, which tests move).
internal/buildinfo The Pannier version a binary was built with.
internal/jsonbody  Request JSON as the client sent it, past the application's input
                  middleware (ADR 0001, note of 2026-12-16).
cmd/pannier-new    The starter installer. Standard library only, so `go run …@latest`
                  downloads nothing but Pannier's module.
```

Seeds (`seed.go`, `seed_files.go`, `seed_command.go`) read a seed's JSON, Markdown and
images and write them through the local API as the system, named by `Seed.ActorName` ("Studio starter content"), remembering what
they made in `pannier_seeds` so a second run changes only what changed.

### The boundary, and the test that keeps it

The core packages may use Laravel Go's database, schema builder, validation messages,
hashing and a few utilities, but not routing, sessions, auth, Inertia or the console.
[`internal/archtest`](internal/archtest/arch_test.go) fails the build if they do. This
keeps the core testable without HTTP, and keeps a future second front end (GraphQL, a
CLI, agent tools) from going through web handlers.

The same test keeps the root package at the edge: no package in `internal/` imports it
(except `internal/testkit` and the fixture `internal/fixture/blog`, which are for tests),
so an implementation that moves out of the root gets what it needs as values.

## A write, step by step

`PATCH /api/v1/articles/{id}` with a bearer token:

1. `internal/api` resolves the token to a user (`auth.Via`) and builds an
   `access.Principal` (kind, ID, name, role).
2. `store.Update` asks its `access.Authorizer` whether the principal may update
   articles. The default authorizer reads the roles from `pannier_roles`; an
   application may wrap it (`Config.Authorization`). A denial carries a reason, which
   becomes the 403 message. A role that holds update for its own records only
   (`"update:own"`, ADR 0043) is refused by the authorizer; the store then asks the roles
   (`access.Policy.DecideOwn`) and, inside the transaction, checks the stored record's
   `_owner` against the record rule (`internal/store/owner.go`) before anything else, with a 403
   that names the owner.
3. The collection validates the input (`schema.Collection.Validate`), normalising
   values and filling a slug from its source. Errors become a 422 with messages per field.
   Before validation the store takes the writer's **field view** (`internal/store/fields.go`,
   [ADR 0043](docs/adr/0043-field-and-record-permissions.md)): a value for a field the
   role hides is refused, hidden sub-fields of items get their stored values back by
   `_key`; once validated, a value that changes a read-only or hidden field (or a `When`
   rule clearing one) is refused with a 403 and the reason.
4. In a transaction, the store locks the record's working row (on PostgreSQL; several
   records by collection, then ID, after a release's row and before any schedule: the
   order in [docs/hooks.md](docs/hooks.md#locks)), runs the `BeforeWrite` hooks (which may change the
   values, validated again, or stop the write), checks unique values and that related
   records exist, runs the collection's rules (`Collection.Rules`, ADR 0050:
   `NoOverlap` locks its group first; `internal/store/data.go`), writes the row, and calls
   `version.Append` with the changed fields and the full record, or no record for a
   collection whose history keeps changes only (`schema.ChangesOnly`). An update that names an older `_version` is refused. An update
   that changes nothing writes nothing. Then the `BeforeCommit` hooks run, still in the
   transaction, and the store hands the write to its dispatch function
   (`store.WithDispatch`), which the root package turns into Laravel Go events
   (`pannier.Changed`); their listeners and the `AfterWrite` hooks run after the
   outermost commit. See [docs/hooks.md](docs/hooks.md).
5. The handler returns the record as JSON, without what the writer's role hides.

Reads use the same field view: for each principal and collection a call reaches, the
store computes it once (memoised in the call's `decisions`, from the decision it made and
the roles `store.WithRoles` gives it) and every path asks it: the fields a record keeps,
`filter`, `sort`, `fields` and `expand` (a hidden field fails exactly like an unknown
one), version snapshots and `changed`, Activity and the audit log, "Used by", reverse
fields, previews and comments. Private fields (`schema.Private`) are one more source of
hidden fields. A path that served records without the store would skip it, so there is
none; [docs/permissions.md](docs/permissions.md) keeps the table of paths.

Own records (ADR 0043) ride on the same call: when a read is allowed only for the
principal's own records, `decisions` keeps the **record rule** (`_owner eq $me`) for that
collection, and the `source` the call reads from carries it, so `source.from()` adds it as
an indexed `WHERE _owner = ?` to every list, count, page, expand, filter through a
relation, reverse field and "Used by" query. A single record (`Get`, history, a write) is
checked with the same rule by the Go evaluator. `_owner` is a system column of every
collection's working and published tables, indexed, filled on upgrade from `created_by`;
a change of owner (`store.TransferRecords`, or `_owner` in an update by a role that may
update every record) writes both copies and appends a version whose only change is
`_owner`.

The admin goes through the same `store` calls, with a session instead of a token.
A copy (`store.Duplicate`, `internal/store/duplicate.go`; [docs/duplicating.md](docs/duplicating.md))
is the same create, called once per record copied in one transaction, with the input
made from the original (the title marked in each locale's language by a function the
caller passes, free `-copy` slugs, unique values left out) and `Event.CopyOf` set.

## The local API

An application that installs Pannier reads and writes content in its own process
through the root package ([ADR 0030](docs/adr/0030-local-api-and-hooks.md),
[docs/local-api.md](docs/local-api.md)):

- `pannier.From(ctx)` finds the `*Pannier` in Laravel Go's services (`Register` adds it).
- `Site`, `Public`, `Viewer`, `As` and `System` return a `*pannier.Content`: a principal
  and, for `Site`, a flag. `Site` reads as `access.SystemPrincipal("Site")` and refuses
  drafts and writes before the store is called; it is not a new principal kind.
  `Viewer` runs the admin's session middleware (`auth.Session[accounts.User]`) on the
  request to find the user.
- `Content.Collection` returns a `*pannier.Query`, a copy-on-write value that builds a
  `store.ListOptions` (typed `Where` values are written as the text the store parses,
  once, in `query.go`) and calls `Store.List`, `Get` and the write methods. REST builds
  the same options from the query string, so both share `internal/store/filter.go` and
  `internal/store/expand.go`: same checks, limits, permissions and messages.
- Store errors carry `StatusCode()` (404, 422, 403, 409), a plain `int`, so the store
  still imports nothing from the HTTP layer and an application's `web.Fail(err)` gives
  the right status.
- `typed.go` holds what generated Go types are made of (`Meta`, `Drafted`, `Ref`, `Refs`,
  `Date`, `Decimal`, `MarshalBlock`) and `pannier.Of[T]`, a `TypedQuery[T]` that wraps a
  `Query` and decodes each `store.Record` into `T` through its JSON form, so a typed
  record holds exactly what REST returns. `gogen` writes the types; `pannier:generate
  --go FILE [--check]` writes or checks the file, and `pannier:doctor` warns about a
  generated file under the working directory that no longer matches.
- `rendering.go` reads media items (`pannier.Media`) and registers the view functions
  `richtext`, `variant`, `srcset`, `focal`, `seo` and `jsonld` with `app.ViewFuncs`.
  `richtext.HTMLWith` writes inline images from a preset's variant.
- Computed keys ([ADR 0033](docs/adr/0033-seo.md), [docs/seo.md](docs/seo.md)): the
  store asks a `store.Computer` (`internal/store/computed.go`) which keys a collection computes
  and which fields each needs, reads those fields too, and calls it after a top-level
  `Get` or `List`, never in a write. The root package's `computed.go` implements it:
  `_url` from `Config.Site` (`site.go`) and `_seo` from `Collection.SEO` and the site's
  defaults (`seo.go`, a `*seo.Meta`; `{{seo}}` in `seo_head.go`), and `_menu` on the records of
  `menus.Collection()` (package `menus`; the glue in `menus.go`, the collection in
  `internal/menus`), built from entries whose links the store resolved for the reader
  first. The admin's Search engines card runs the same code on the unsaved form:
  `seoEditor` in `seo_checks.go` adds what each empty field falls back to (`fallbackOf` in
  `seo.go`, which `_seo` uses too, with the route's generators) and the checks, reading
  other records as the editor.
  `_seo.jsonld` is built in `seo_jsonld.go` with the types of package `seo`, which imports
  only the standard library and escapes JSON-LD for a `<script>` (ADR 0033, phase 5).
- Live preview ([ADR 0032](docs/adr/0032-live-preview-visual-editing-and-variants.md),
  [docs/preview.md](docs/preview.md)): `preview.go` checks `Config.Preview`, issues and
  checks tokens and keeps unsaved values in the cache; `store.GetPreview` lays them over
  the working copy inside the read (after the row, before expansion and computed keys).
  `site_preview.go` is the monolith's side: `Pannier.Reader`, the `/pannier/preview` route,
  and the `editBar` web middleware, which notes the records a page reads one at a time
  (`notePage` in `query.go`) and adds the bar to the page whose `_url` it is. A token-scoped
  `Content` (`Content.pv`) reads only its record as a draft. `internal/api/preview.go`
  gates `pannier_pv1_` bearer tokens to the one read; `internal/adminui/preview.go` has the
  admin's routes and CSP, and `admin/src/components/PreviewColumn.tsx` the column.
- Site strings ([ADR 0040](docs/adr/0040-site-structure.md), [docs/strings.md](docs/strings.md)):
  `sitestrings.Collection()` (package `sitestrings`; the glue in `strings.go`) is a
  localized single whose fields carry
  `schema.Field.ReadDefault`. The store fills a field's read default after a top-level
  `Get` or `List` in one locale with fallback (`internal/store/defaults.go`) and names `"default"`
  in `_fallback`; nothing is written. `str` and `Content.String` read the single once per
  request and reader, from a cache a web middleware puts in the request's context.
- The current language ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md),
  [docs/localisation.md](docs/localisation.md#pages-in-each-language)) is Laravel Go's
  (`lang.Locale`). On a site with locales, the `siteLanguage` global middleware
  (`locale.go`), appended to the global stack after Laravel Go's own, sets it for a page of
  the site from its address (`requestLocale`), leaving the admin, the API, the media files
  and Pannier's own routes alone. `localeOf` maps it to a site locale for `str`, `menu`,
  `form`, `localdate`, `localroute` and `Content.String`; `LocalizedRoutes` (`routes.go`)
  registers a group of routes per locale from the same addresses (`localeBase`).

The reference app's `/articles`, `/articles/{slug}` and `/pages/{slug}` (in
`app/handlers` and `app/resources/views`) use it, so the path is tested end to end.

## Schema changes

`go run . pannier:migrate [--dry-run]` does both kinds of schema work:

- It runs Pannier's system migrations (`pannier_users`, `pannier_tokens`, `pannier_roles`,
  `pannier_passkeys`, `pannier_user_factors`, `pannier_versions`, `pannier_schedules`, and the others under
  `internal/`) with Laravel Go's migrator. Laravel Go's own `migrate` runs them
  too, with the application's migrations.
- Pannier's planner then compares the collections with the database and prints a plan:
  create table, add column, rename column (with `RenamedFrom`), add or remove a unique
  index, change a field's kind, drop column. Drops, and conversions that clear values,
  are destructive and need `--allow-destructive`; kind changes with no mapping are
  refused. Kind changes are found by comparing with the field shapes the planner
  recorded in `pannier_schema` (`internal/store/kinds_plan.go`).

See [ADR 0005](docs/adr/0005-plan-and-apply-for-collection-tables.md).

## Storage layout

- One table per collection, named after it. System columns: `id` (UUIDv7), `version`,
  `created_at`, `updated_at` (UTC), `created_by`, `updated_by`. A record shows them as
  `id`, `_version`, `_created_at`, `_updated_at`, `_created_by` and `_updated_by`
  (`schema.SystemFields`, `internal/store/columns.go`); version snapshots are stored with the column
  names and read back with the keys (`clean` and `fromSnapshot` in `internal/store/copies.go`).
- Field columns are always nullable. "Required" is a validation rule, so adding a
  required field never fails on existing rows.
- A many-to-many field's links, and a multi-select's values (ADR 0041), are rows of a
  table per field, `<collection>__<field>` (`target_id` or `value`, and `position`;
  `linkColumn` in `internal/store/rows.go`), read into the record as an array; the snapshot holds
  the array.
- A reverse field (ADR 0041, `schema.Reverse`) stores nothing: the registry keeps it out
  of `Collection.Fields`, and reads compute it (`internal/store/reverse.go`) with one grouped query
  per field and page.
- `pannier_versions` holds one row per write to any subject (a collection record or a
  user): number, operation, actor, changeset ID, changed fields and a JSON snapshot.
- A collection with drafts (ADR 0024) has a second table, `<collection>__published`,
  with the same columns plus `_published_at` and `_first_published_at`, and published
  link tables `<collection>__published__<field>`. Its own table holds the working copies,
  a `_published_version` column and `_first_published_at`, which outlives an unpublish
  and which publishing copies to the published row. In `store`, a `source` names the table a read or write
  uses, so the same code serves both copies. `pannier_schedules` holds scheduled
  publishes and unpublishes; the `pannier:publish-due` task carries them out.
- `pannier_comments` (ADR 0031, phase 3a) holds the comment threads on records: a thread is
  its first comment and the replies that name it in `thread_id`; the first comment keeps
  the anchor (a field path by item `_key`, a quote, a version) and the resolution. Every
  write is a version under `pannier_comments` with the comment's ID. `internal/store/comments.go`
  writes them; `store.WithCommented` hands each new comment to the root package, whose
  own dispatcher notifies the mentioned and the participants after the commit
  (`notifications.go`, `internal/notifications/comments.go`).
- `pannier_media` holds the media library (ADR 0021): one row per file, whose `path` is
  `media/<id>.<ext>` and never depends on what an editor chooses. `pannier_media_folders`
  (ADR 0044) holds its folders: `parent_id` (null at the top level), `name`, and
  `name_key`, the parent and the lower-case name, unique, so two folders beside each
  other never share a name. `pannier_media.folder_id` puts a file in one folder, or none.
  Folders are virtual: moving a file or a folder writes one column and changes no path,
  URL or variant. A folder's path is worked out on read from the whole table (a few
  hundred rows at most), so renaming is one write. Every change to a folder is a version
  under `@media-folders` with the folder's ID; moving a file is a version of the file
  under `@media` that changes `folder`. `internal/store/media_folders.go` writes them.
- `pannier_workflows`, `pannier_workflow_states` and `pannier_reviews` (ADR 0031, phase 3b)
  hold the review workflows: a workflow's stages and collections as JSON; each record's
  stage, one row per record, for the save (`version`) it was given to, so a newer save is
  in the first stage without a write; and each approval or request for changes of a
  version, with the reviewer's role at the time. Every write is a version: under
  `pannier_workflows` with the workflow's ID, `pannier_workflow_states` with the record's ID
  (as schedules are) and `pannier_reviews` with the review's ID. `internal/store/workflows.go`
  writes them and holds the publish gate that `Store.Publish` and scheduled publishes run
  before copying a version; a bypass reason is the changeset's note (`audit.Origin.Note`).
  `store.WithReviewed` hands review requests, approvals and requests for changes to the
  root package, which notifies after the commit (`notifications.go`,
  `internal/notifications/reviews.go`).
- `pannier_releases` and `pannier_release_items` (ADR 0031, phase 4) hold the releases: a
  release's title, status (`open`, `scheduled`, `published`, `reverted`), a `revision`
  bumped by every change, and its publish and revert changesets; and per record what the
  release does (`publish` or `unpublish`), the save it pins (`version`), the record's
  latest publish or unpublish version number when it was added (`base`: a different one
  now is a conflict) and, once published, the save that was published before (`previous`,
  what a revert brings back). Every change is a version under `pannier_releases` with the
  release's ID, whose snapshot lists the items. Each collection with drafts also has
  `<collection>__release`: its columns, without unique indexes, plus `_release_id`, keyed
  by `(id, _release_id)`, one row per record and release holding the pinned save's
  default-locale values. It is derived from the items, so the planner creates it and
  rebuilds it from the pinned versions when the collection's columns change
  (`internal/store/releases_plan.go`), never converts it. A read through a release
  (`ReadOptions.Release`) selects from a derived table under the published table's name:
  the published rows the release does not hold, `UNION ALL` its release rows; the
  records it holds are then read from their pinned versions, links and locales included
  (`internal/store/releases_preview.go`). Publishing runs `Store.publish`/`unpublish` per item in
  one transaction under a changeset whose row says `via: release` and names the release
  (`audit.Origin.Release`); a scheduled release is a `pannier_schedules` row with subject
  `pannier_releases`, which `publishDue` dispatches to `internal/store/releases_publish.go`.
  `store.WithReleaseChanges` hands publishes, reverts and failures to the root package
  (`notifications.go`), which writes the `release.published` webhook and notifies.
- A collection with localized fields (ADR 0029) keeps the default locale in its own
  columns and the other locales in `<collection>__locales` (and
  `<collection>__published__locales`): one row per record and locale, keyed by
  `(record_id, locale)`, with a nullable column per localized field. A `source` carries
  a `localeView` (`internal/store/locales.go`); a read in another locale selects from a derived
  table that joins one locales row per locale in the fallback chain and coalesces each
  localized column, so filters, sorting and search work on resolved values unchanged.
  Writes split their input into the main row and locales rows
  (`internal/store/locales_write.go`); the planner's steps are in `internal/store/locales_plan.go`.
- Submissions (ADR 0034) are rows of `pannier_submissions`, outside the versions, with
  `pannier_submission_emails` (the addresses in email fields, lower case, for Find a
  person) and `pannier_submission_mail` (one row per notification or confirmation and its
  delivery: queued, sent, failed or skipped). Erasing deletes them in one transaction and
  records `submission.erased` with IDs and counts only (`internal/store/privacy.go`).
- The files visitors send with forms (ADR 0034, phase 4) are rows of
  `pannier_submission_files` (submission, form, field, disk, path, cleaned name, type
  judged from the bytes, size, SHA-256) and files on the private forms disk at
  `submissions/<form id>/<file id>`. `internal/forms/files.go` judges a file
  (`CheckFile`), `internal/store/submission_files.go` writes, reads, deletes and sweeps them,
  and the root sets each submit route's limits before the body is read, serves the
  downloads as attachments (`forms_files.go`) and the files script
  (`assets/files.js`). The admin shows names, types, sizes and download links, never a
  file. Backups hold them under the same paths (format 2, `internal/backup`).
- The email log (ADR 0035) is `pannier_mail_log`, one row per email with its recipients
  as JSON, status, attempts, last error, provider ID and job ID, and
  `pannier_mail_log_recipients` (`log_id`, `email`) for finding a person's rows. A Pannier
  job's email names its `source` (`submission_mail:<id>`, `test:<id>`), which ties its
  attempts to one row and lets Send again rebuild it. No body is stored.
- Webhooks (ADR 0045) are rows of `pannier_webhooks` (settings, status and reason, the
  `APP_URL` they were saved under, the current and previous secret and the custom headers
  as `APP_KEY` ciphertext, health timestamps, and `sending_until`, the lease of the runner
  sending them), versioned under `@webhooks` with the secret as `{"set": true}`. The
  outbox `pannier_webhook_events` gets one row per event an enabled webhook could match, in
  the write's transaction (a `laravel.ListenAtDispatch` listener), and is emptied by the
  fan-out, which inserts one `pannier_webhook_messages` row per webhook that may read the
  event (`msg_<uuidv7>`, the exact body, status, attempts, `retry_base`, `next_attempt_at`,
  `locked_until`, `delete_after`) and deletes the event. `pannier_webhook_attempts` has one
  row per attempt (status or failure code, duration, the response's first 1 KB). Messages
  and attempts go after 30 days; a restore empties all three and pauses every webhook.
- A tree collection (ADR 0040) keeps each page's path in `pannier_paths`, derived data
  like `pannier_references`: one row per page, copy and locale, with its parent, depth,
  ancestors and path. `internal/store/tree.go` rewrites a page's subtree there from `finish`,
  after `version.Append` and before the `BeforeCommit` hooks, and puts the moves on the
  event; reads set `_path` from it.

## Tests

- Core packages have unit tests against a real database: SQLite in memory by default,
  or PostgreSQL when `PANNIER_TEST_DATABASE_URL` is set. CI runs both.
- The tests in `tests/` drive the API and the admin through HTTP with Laravel Go's test client,
  as package `tests` importing Pannier like an application would; their shared helpers are in
  `internal/testkit`. The few that need a hook from `export_test.go` stay beside the code, as do
  the internal tests (`package pannier`).
- Golden files in `internal/openapi/testdata` and `internal/tsgen/testdata` pin the generated output
  (`make update-golden`). The Go types' golden file is `internal/fixture/blog/types_gen.go`,
  a package the local API's tests compile and read records into.
