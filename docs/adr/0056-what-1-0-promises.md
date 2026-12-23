# 56. What 1.0 promises

Status: accepted, 2026-12-23, to build in 0.7.

## Context

From 1.0 on, a site upgrades without changing its code until 2.0. [ADR 0017](0017-versioning-and-releases.md)
promises every exported name outside `internal/`, the REST API, the commands and the database
tables. That is more than anyone meant to promise. Counted on v0.6.2:

- 24 public packages export 1,509 names: 3,685 with their fields and methods. 268 are used by
  the six sites we have (the reference app, the three starters, panniercms.com, the demo);
  another 494 are words the guides also use; 747 are neither.
- Most of those 747 are the engine: `store` exports 356 names, and sites use 24.
- One method opens it all: `Pannier.Store()` returns the store, with its 163 methods.
  Without it, what sites can reach refers to about 50 of the store's names.

Every one of these would have to stay as it is, so ordinary work inside Pannier (a new
argument, a renamed field) would break the promise.

## Decision

### 1. The engine moves to `internal/`

- `store`, `audit`, `version` and `mailer` move their code to `internal/`. The public
  packages stay, at the same import paths, and re-export (as aliases) what a site needs: the
  errors, options and results of the content API, hooks' events, image presets, SMTP and the
  other transports. Code that uses those names does not change.
- `openapi`, `gogen` and `tsgen` move whole: `pannier:generate` and `Pannier.OpenAPI` are how
  a site uses them. `admin`, which only embeds the built admin, moves too.
- `Pannier.Store()` goes. `System`, `As`, `Reader` and `Public` do the same work with the
  same checks; the guides' and the reference app's uses of `Store()` are rewritten, and what
  they lack is added to `Content` first.
- Methods only Pannier's own scheduler and admin call leave `*Pannier`: the eight `Prune…`,
  `PublishDue`, `DeliverWebhooks`, `FetchCalendars`, `NotifyTokenExpiry`,
  `SyncDeclaredWebhooks`, `ServeStdio` and the preview tokens' four. So do the names of the
  scheduled tasks.
- Helpers of `schema` and `access` that only Pannier calls (table names, links' storage,
  the lists of actions) move to `internal/`.

About 1,509 names become about 920.

### 2. Renames, for names that mislead

The old name works through 0.7 as a deprecated alias, and goes in 0.8.

| Now | Becomes | Why |
| --- | --- | --- |
| `Config.Workflows` | `Config.BackgroundWorkflows` | Everywhere else, "workflow" in Pannier is the review of a document (`Content.Workflows`, `/api/v1/workflows`, `pannier:workflow`) |
| package `webhook` | `webhooks/receiver` | One letter from `webhooks`. This one is for the program that receives them |
| `pannier:workflow` | `pannier:workflows` | As `pannier:webhooks` |
| `pannier:tokens notify` | `pannier:token --notify-expiring` | `token` and `tokens` were two commands |
| `POST /api/v1/releases/{id}/schedule` | `PUT` | As a record's schedule |

### 3. What the promise covers

- **Go:** the exported names of the public packages, after section 1.
- **REST:** the addresses, fields and errors under `/api/v1`. New fields may appear in
  answers. A new address of Pannier's own has a hyphen or a dot in its first part, which no
  collection's name can have, so it never takes a site's collection.
- **Commands:** names, arguments, flags, exit codes and `--json`. Not the words they print,
  nor the four that only the scheduler runs (`accounts`, `notifications`, `missing-pages`,
  `tokens`), which `list` no longer shows.
- **Data:** an upgrade always migrates every earlier version's data. The tables of a site's
  own collections keep their documented shape. Pannier's own tables (`pannier_…`) may change
  in any release: read them through the API. This replaces ADR 0017's "the database tables".
- **Webhooks:** event names, headers, the signature and the payloads' fields.
- **Files a site keeps:** the seed format, its translation files and the view functions.
- **Not covered:** the admin's pages, HTML and addresses; the wording of messages; the names
  and arguments of the agents' tools, which agents read afresh each time.

### 4. Payments stay out of the promise for now

`payments` and `payments/fakepay` are marked experimental: 0.7 adds payment models, partial
refunds and providers without a list, which change `payments.Provider`. An interface that
sites implement cannot gain a method after 1.0.

### 5. A test keeps it

A golden file lists every public name with its signature. A change to it fails the checks
until the file is updated on purpose, and after 1.0 a removal is refused.

## Order

In 0.7: the names 0.6 deprecated go; section 1, a package at a time, each a commit with its
CHANGELOG entry under Breaking; section 2; section 5 last. The upgrading guide lists every
renamed name. Names that move to `internal/` and that no guide mentions go without a release
as deprecated, an exception to ADR 0017 while the major version is 0.

## Alternatives considered

- **Promise everything as it is.** No work now, and every later change inside the store waits
  for 2.0.
- **Say in the guides which names are promised.** Go's tools do not read guides: an editor
  still completes the others, and sites come to depend on them.
- **Move `store` without a public package.** Smaller still, and every site changes its
  imports.

## Consequences

- A site that calls `Store()` changes those calls. The starters and the website do not.
- About 590 names stop being public, most of which no guide mentions.

## Note, 2026-12-23: as built

- **1,509 names became 974**, about 50 more than estimated, for the reasons below.
- **`admin` stays public.** `go:embed` needs it beside the built files. It is no part of the
  promise: `internal/publicapi`, which lists the promised names, leaves it out.
- **Most helpers of `schema` and `access` stay.** Read one by one, they are a site's
  vocabulary too: the names of a collection's tables, which a site's own SQL needs, the kinds,
  the keys of the API, the lists of actions. Moving the packages behind aliases, as `store`
  was, would also take their documentation away from the names sites use most. The 17 that
  nothing outside their package used are private.
- **The four commands only the scheduler runs are still listed**: Laravel Go's console cannot
  hide a command. They are not promised all the same.
- **The content API gained** `Content.Media()`, `Versions` on a query and `Content.Submit`,
  which is all the sites and the guides had used `Store()` for.
- **A second rule in the test**: a public signature names no private type unless a public
  package names it too. It found 20 leftovers the count had missed.
