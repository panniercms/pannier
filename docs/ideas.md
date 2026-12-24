# Ideas beyond the brief

A running list of proposals that go beyond the kickoff brief. Nothing here gets built
without a maintainer's yes. Each entry says the problem, the idea, who benefits, a
rough cost (S = days, M = 1–2 weeks, L = more), and what it would change in the brief.

**Novelty:** unless an entry says otherwise, the "Prior art" line comes from what I
already know. I have not run a web search for it, so it may miss products that do
the same thing. Nothing in this list is claimed as new.

Last updated: 2026-12-22.

### 24. Saved views of a collection's table

- **Status:** not built; no release yet. A view (table or timeline) is already part of the
  address and can be bookmarked (ADR 0050).
- **Problem:** Filters, sort, columns and page size live in the table's address. One
  person can bookmark it; a team cannot share a named view ("Scheduled this week",
  "Reviews without a cover") inside the admin.
- **Idea:** Name the current address and columns as a view, per collection, private or
  shared with the team, listed above the table. Stored as data, not code, so editors
  can make them; permissions decide who may share.
- **Cost:** M (a table, a small API in the admin, a menu).

### 25. Search engines: metadata, sitemaps and redirects

- **Status:** built, phases 1 to 5 of [ADR 0033](adr/0033-seo.md) (accepted; phase 5 on 2026-12-11).
- **Problem:** The brief does not mention SEO, and today each site writes its own
  `seo_title` fields, fallbacks, sitemap and `hreflang`, and nothing adds a redirect when
  an editor changes a published slug.
- **Idea:** One record URL definition per collection, shared with live preview; opt-in
  SEO fields with fallbacks resolved on read into `_seo`; `sitemap.xml` and `robots.txt`
  for monoliths and headless sites; a redirects collection with automatic redirects on
  publish; a search-result preview and a short list of checks in the admin; JSON-LD types.
- **Who benefits:** anyone publishing a website with Pannier, and their editors.
- **Cost:** L in five phases (M, S–M, M, M, S).
- **Brief change:** adds SEO to "usable for a real small site".
- **Prior art:** Payload's SEO and redirects plugins, Sanity's SEO guide, Umbraco's URL
  tracking, Yoast (read 2026-12-08; see the ADR).

## Ranking

Recommended for milestone 0. These three change design decisions that are cheap now
and expensive to reverse later:

1. **#1 Schema plan and apply.** Code-defined models make silent data loss the main
   risk. The migration engine is being written in M0 anyway, so writing it this way
   costs little extra.
2. **#2 First-run setup token instead of a default password.** The brief asks for a
   seeded admin. Without this, every early install starts with a known password.
3. **#3 Read any record as it was at a version or time.** This is the cheapest way to
   prove that version records are complete enough for rollback, drafts and releases.
   If they are not, M0 is the time to find out.

**Status after milestone 0:** #1 is built (plan, dry run, renames, destructive steps
need a flag; since then kind changes are detected too, top-level and inside groups and
blocks, with refused steps for changes that have no mapping; writing a plan to a
reviewed migration file is not built yet). #2 is built (setup link in
production, random dev password). #3 is built (`?version=`, `?at=`, history in the
admin). #12 is built (`make check`, `make test-postgres`). #7 and #8 are built as
design choices (reasons on decisions, `changeset_id` on versions).

**Since milestone 0:** #16 (command palette) and #5 (`pannier:doctor`) are built. #7 is built: refusals show their
reason, roles show which ones may not be changed and why, and the "view as user"
simulator is "View as" (ADR 0043).

**#14 (translation-ready admin)** is built: every admin string goes through `t()`, a
check fails on a literal, and since ADR 0036's phase 1 each person picks one of 14
languages (13 of them translated with AI, final, corrections welcome); see
[docs/translating.md](translating.md).

Next tier, after M0: #4, #5, #6, #9, #18. The rest are for later.

Decided as in-scope developer-experience work (no approval needed; listed so they are
visible): an architecture test that fails when a core package imports the framework,
golden-file tests for generated SQL, OpenAPI and TypeScript, a `changeset_id` and a
principal type on every version record, and permission checks that return a reason
rather than a bool. See the ADRs.

---

### 1. Schema plan and apply (M0 candidate)

- **Status:** built: `pannier:migrate` plans, has a dry run, renames with `RenamedFrom`,
  needs `--allow-destructive` for destructive steps, and detects kind changes or refuses
  them ([ADR 0005](adr/0005-plan-and-apply-for-collection-tables.md),
  [ADR 0019](adr/0019-value-formats.md)). Writing a plan to a reviewed migration file is
  not built (#18).
- **Problem:** When models live in code, a renamed field looks like "drop column, add
  column". Products that generate schema from code either push changes silently, which
  can lose data, or ask developers to write migrations by hand, which they forget.
- **Idea:** `pannier migrate` compares the models with the database and prints a
  plan: additive changes, risky ones (type change, NOT NULL added) and destructive
  ones (drop). Additive changes apply. Destructive changes need `--allow-destructive`
  or an explicit `RenamedFrom("old_name")` on the field. A plan can be written to a
  reviewed migration file that is committed and replayed in production.
- **Who benefits:** developers, and the teams whose production data is at stake.
- **Cost:** M. A plain "create table" migrator would be S. The diffing adds the rest.
- **Brief change:** M0 item 2 changes from "produces a migration" to "produces a
  reviewed migration plan".
- **Prior art:** Terraform's plan and apply. Atlas and Prisma Migrate diff schemas.
  Payload and Strapi both have dev-mode schema push. Not new; new for a Go CMS as far
  as I know (not checked).

### 2. First-run setup token instead of a default password (M0 candidate)

- **Status:** built: the setup link in production and a random development password
  ([docs/security/accounts.md](security/accounts.md)).
- **Problem:** A seeded `admin@example.com` / `password` works in a demo and is then
  forgotten on a public server.
- **Idea:** On first start with no users, Pannier prints a one-time setup link to the
  terminal, valid for 30 minutes. The link opens "create the first admin". The
  development seed (`pannier dev`) still creates an admin, with a random password
  printed once.
- **Who benefits:** whoever deploys it. It is also a better first five minutes for an
  editor: they choose their own password.
- **Cost:** S.
- **Brief change:** M0 item 3 "seeded admin user" becomes "dev seed with a random
  password; setup link in production".
- **Prior art:** Jupyter's token URL, Grafana and Home Assistant onboarding flows.

### 3. Read a record as it was (M0 candidate)

- **Status:** built: `?version=` and `?at=` ([docs/api.md](api.md)), History in the admin,
  restore and comparing any two versions ([ADR 0024](adr/0024-drafts-and-publishing.md)).
- **Problem:** History and rollback are usually added late and turn out to be
  incomplete: relations are missing, deletes are not recorded, schema changes are not
  tracked.
- **Idea:** `GET /api/v1/articles/{id}?version=7` and `?at=2026-12-01T10:00:00Z`
  return the record from its version history. The admin edit screen gets a read-only
  "History" list in M0. Restore comes later.
- **Who benefits:** editors (undo), developers (debugging "who changed this"), and
  the project itself, because it tests the version design early.
- **Cost:** S, once versions exist.
- **Brief change:** adds one endpoint and one read-only screen to M0.
- **Prior art:** SQL:2011 temporal tables, Datomic, Dolt. Most CMSs have a
  version-history UI but no point-in-time API (not checked thoroughly).

### 4. "Use this from code" panel in the admin

- **Status:** not built; no release yet.
- **Problem:** Editors and developers work in separate worlds. A developer looks for
  a record's ID and its API shape in the docs.
- **Idea:** Every edit screen has a collapsible panel with a ready `curl` command, a
  TypeScript `fetch` call using the generated types, and the JSON response for this
  exact record.
- **Who benefits:** developers and technical editors. It is the kind of detail people
  show a colleague.
- **Cost:** S.
- **Brief change:** none, beyond admin scope.
- **Prior art:** Supabase's per-table API docs, Stripe's dashboard showing API
  requests.

### 5. `pannier doctor`

- **Status:** built as `pannier:doctor` (`--json` for scripts). It also checks the schema
  plan and the production settings, and applies nothing.
- **Problem:** "It doesn't start" issues that come down to an old Go or Node, a
  locked SQLite file, or a database URL that can't be reached.
- **Idea:** One command checks the toolchain versions, the database connection, the
  migration state, the data directory permissions and the port, and prints fixes. The
  bug report template asks for its output.
- **Who benefits:** new developers, and maintainers triaging issues.
- **Cost:** S.
- **Brief change:** none.
- **Prior art:** `flutter doctor`, `brew doctor`.

### 6. Realistic fake data from the model

- **Status:** not built; no release yet. Starters ship hand-written demo content in the seed
  format instead ([ADR 0037](adr/0037-starter-sites.md)).
- **Problem:** A fresh install has empty tables, so lists, pagination and relations
  can't be judged.
- **Idea:** `pannier seed --fake 50 articles` generates plausible values from field
  types and names (a `title` gets a title, a `slug` follows it, relations pick
  existing records). The output is deterministic for a given seed number.
- **Who benefits:** a developer's first five minutes, demos, and contributors who
  need data to reproduce a bug.
- **Cost:** S–M.
- **Brief change:** none.
- **Prior art:** Laravel factories and Faker. Generating from a runtime schema is
  less common (not checked).

### 7. Explainable permissions ("why can't I edit this?")

- **Status:** built. Reasons came first; the "view as user" simulator is phase 4 of
  [ADR 0043](adr/0043-field-and-record-permissions.md) ("View as", see
  [permissions.md](permissions.md#view-as)).
- **Problem:** Editors see greyed-out buttons with no reason given. Admins can't
  debug custom roles.
- **Idea:** Every permission check returns a decision with a reason ("role Editor
  has no delete on Articles"). The admin shows it on hover, and a "view as user"
  simulator explains any user's access.
- **Who benefits:** editors and administrators.
- **Cost:** decision type with a reason: S, done in M0 as a design choice. Simulator:
  M, later.
- **Brief change:** none for M0.
- **Prior art:** AWS IAM policy simulator. Laravel Go's `auth.Deny("message")`
  carries a reason too.

### 8. Changesets and releases built on versions

- **Status:** built: `changeset_id` on every version, and releases published as one
  changeset, now or scheduled, with revert (ADR 0031 phase 4,
  [docs/releases.md](releases.md)).
- **Problem:** Scheduled releases are usually a separate system bolted on next to
  drafts, so the two disagree.
- **Idea:** Every version row carries a `changeset_id`. A release is a named
  changeset applied atomically, now or at a scheduled time. Preview, scheduling and
  rollback of a release all reuse the version mechanism.
- **Who benefits:** content teams running campaigns, and the codebase (one mechanism).
- **Cost:** column in M0: S (done). Release feature: L, later.
- **Brief change:** none for M0.
- **Prior art:** Sanity's content releases, Contentful's releases, git commits.

### 9. Backup and restore as first-class commands

- **Status:** built as `pannier:backup` and `pannier:restore`
  ([ADR 0027](adr/0027-backup-and-restore.md)): one archive with the database, the media
  files, a manifest and checksums; restore refuses newer backups and running servers,
  and never migrates. The Litestream guide is [docs/backups.md](backups.md).
- **Problem:** "One database file" is easy to start with. The first-week question is
  how to back it up safely while it is running.
- **Idea:** `pannier backup` does an online, consistent SQLite copy (`VACUUM INTO`)
  or a `pg_dump` wrapper. `pannier restore` checks the schema version. Docs cover
  continuous replication with Litestream.
- **Who benefits:** anyone running it in production.
- **Cost:** S.
- **Brief change:** none.
- **Prior art:** PocketBase has built-in backups. Litestream.

### 10. Erasure that respects history

- **Status:** not built; no release yet. Submissions can be erased (Find a person,
  [docs/forms.md](forms.md)) and ADR 0050 phase 6 plans erasure for data collections, but
  nothing yet redacts personal data in record versions.
- **Problem:** "Every write is a version" conflicts with the right to erasure (GDPR).
  An immutable history keeps the personal data that was deleted.
- **Idea:** A `redact` operation rewrites the chosen fields in past snapshots to a
  tombstone, and records that redaction as a version itself (who, when, why, but not
  what).
- **Who benefits:** every EU deployment, and the legal review that decides adoption.
- **Cost:** M, later. In M0, only a design note in the versioning ADR.
- **Brief change:** adds a governance item to the roadmap.
- **Prior art:** event-sourcing "crypto-shredding". Not common in CMSs (not checked).

### 11. Audit of schema and permission changes, not only content

- **Status:** built: users, tokens, roles, mail settings, media and webhooks write versions,
  and `pannier:migrate` records `schema.applied` in the audit log
  ([docs/audit.md](audit.md)).
- **Problem:** Audit logs that cover content but not "who gave this user admin" fail
  security reviews.
- **Idea:** The version mechanism is generic over the kind of subject: records,
  users, roles, settings and applied migrations all produce version rows.
- **Who benefits:** administrators and security reviewers.
- **Cost:** S if designed in M0. Users already produce versions in M0.
- **Brief change:** "every write" explicitly includes users, roles and settings.

### 12. One command that runs exactly what CI runs

- **Status:** built: `make check` (SQLite) and `make test-postgres`.
- **Problem:** First-time contributors push, wait for CI, and fail on lint.
- **Idea:** `make check` runs the same lint, build and tests as CI, against SQLite.
  `make check-postgres` starts the Compose `db` service and runs the Postgres suite.
- **Who benefits:** contributors.
- **Cost:** S (in scope; will do).
- **Brief change:** none.

### 13. Templates that show it is not only for websites

- **Status:** built in another form: `pannier-new` with three starters, the Journal (a
  publication), Tidewell Studio (a business site) and Fernhallow House (room bookings)
  ([docs/starters.md](starters.md)). No product catalogue, and starters are full sites, not
  100-line samples.
- **Problem:** The brief says websites are one use case. Every sample in this
  category is a blog, so people conclude otherwise.
- **Idea:** `pannier new --template` with three small starters: blog, product
  catalogue, room bookings. Each one stays under 100 lines of model code.
- **Who benefits:** evaluators and the project's positioning.
- **Cost:** S–M.
- **Brief change:** none.

### 14. Admin strings ready for translation from day one

- **Status:** built, and since ADR 0036 the admin is in 14 languages
  ([docs/translating.md](translating.md)).
- **Problem:** Admin UI translation is a natural first contribution for people who
  don't write Go. Adding it later means touching every screen.
- **Idea:** Every admin string goes through `t()` from the first screen, with English
  only in M0. Content localisation stays out of scope; this is the interface only.
- **Who benefits:** non-English editors, and non-Go contributors.
- **Cost:** S now, M later.
- **Brief change:** a small M0 convention.

### 15. Content-model diagram

- **Status:** not built; no release yet.
- **Problem:** New team members can't see how collections relate.
- **Idea:** The admin draws an entity diagram from the models, with relation
  cardinality. The same diagram is exported to the docs by `pannier generate`.
- **Who benefits:** developers onboarding to an existing project.
- **Cost:** S–M.
- **Brief change:** none.
- **Prior art:** Directus's data model screens. Prisma ERD generators.

### 16. Command palette in the admin

- **Status:** built: ⌘K jumps to collections, records in every collection and commands.
- **Problem:** Editors in large installs click through menus all day.
- **Idea:** ⌘K to jump to any collection or record, or to run an action.
- **Who benefits:** frequent editors.
- **Cost:** S–M.
- **Brief change:** none.
- **Prior art:** Linear, Raycast. Sanity has search but no palette, as far as I know.

### 17. Contributor recognition and a visible path

- **Status:** built: the ladder and thanks in release notes are in
  [CONTRIBUTING.md](../CONTRIBUTING.md); [docs/first-issues.md](first-issues.md) marks each
  task with its skill.
- **Problem:** People make one pull request and leave.
- **Idea:** Thank first-time contributors by name in release notes. Publish a
  contributor ladder (contributor, reviewer, maintainer) with clear criteria. Label
  issues by required skill: Go, React, docs, translation, design.
- **Who benefits:** the community goal in the brief.
- **Cost:** S.
- **Brief change:** CONTRIBUTING gains a ladder.

---

## Added while building milestone 0

### 18. Plans written to migration files

- **Status:** not built; after 0.1, not yet given a release (owner, 2026-12-16).
- **Problem:** `pannier:migrate` plans against whatever database it runs on. In
  production you want to apply exactly the plan that was reviewed.
- **Idea:** `pannier:migrate --write` saves the plan as a Laravel Go migration file in
  the app, which is committed, reviewed and run by the ordinary `migrate`.
- **Who benefits:** teams with a review process and a production database.
- **Cost:** M.
- **Prior art:** Django's `makemigrations`, Atlas's versioned migrations.

### 19. Hash-chained versions

- **Status:** not planned. ADR 0031 rejected a per-row chain (it serialises writes on
  PostgreSQL and breaks on redaction) and proposes daily seals with `pannier:audit verify`
  for later instead; seals are not built.
- **Problem:** An append-only table is only append-only while nobody edits the
  database directly.
- **Idea:** Each version stores a SHA-256 of its content plus the previous version's
  hash. `pannier verify` reports a broken chain. Compatible with redaction (#10) if the
  hash covers a redaction marker instead of the removed values.
- **Who benefits:** regulated users, audits.
- **Cost:** S–M. Must be designed together with #10.
- **Prior art:** Certificate Transparency, git, AWS QLDB. Not new.

### 20. Raise the per-app Inertia middleware with Laravel Go

- **Status:** not done. Pannier still wraps its own middleware (ADR 0011), and the Laravel
  Go repository takes no issues (see #24, the SMTP mailer).
- **Problem:** Laravel Go's Inertia middleware is configured once per app (root view,
  version, shared props). A package that brings its own Inertia pages has to wrap the
  middleware in its own type so `route.Without` can tell them apart.
- **Idea:** Propose upstream a supported way for packages to own an Inertia scope.
  This is a report to Laravel Go, not code in Pannier.
- **Cost:** S (an issue upstream).

### 21. Supply-chain hygiene for CI

- **Status:** not built: Actions are pinned to version tags, not commit SHAs; there is no
  Dependabot, SBOM or image signing, and no image is published yet.
- **Idea:** Pin Actions to commit SHAs, add Dependabot, generate an SBOM and sign the
  image with keyless signing when releases start. The signing algorithm question
  follows docs/security/cryptography.md.
- **Cost:** S, except signing (M, needs a decision on the registry).

### 22. Stable JSON field order

- **Problem:** Records are Go maps, so the API returns fields in random order. Diffs of
  responses and snapshot tests are noisy.
- **Idea:** Encode records in collection order. Small, listed as a first issue.
- **Status:** built. `internal/api/order.go` wraps each record in an object that writes
  system keys, then the declared fields (items and expanded records included), then
  any other key sorted. Go's encoder sorts map keys, so the old order was
  alphabetical, not random.

### 23. Load the rich text editor only when it is needed

- **Status:** not built: the admin is still one script.
- **Problem:** Tiptap and ProseMirror add about 410 KB (128 KB gzipped) to the admin's
  single script, which every page loads, also pages without a rich text field.
- **Idea:** Split the editor into its own chunk and load it on first use. The admin is
  built with fixed file names (ADR 0011), so this needs fixed chunk names too.
- **Cost:** S.


### 24. An SMTP mailer

- **Problem:** Laravel Go v0.3.0 sends mail through Resend, Amazon SES, a log or a
  transport you write; it has no SMTP mailer. Many sites send through their host's or
  their company's mail server, so form notifications (ADR 0034) would not reach them.
- **Found (2026-12-09):** Laravel Go had an SMTP mailer and removed it on purpose on
  2026-11-26 ("Remove the SMTP mailer", laravel/go-framework PR #117), to match Laravel
  for Rust; an application that wants SMTP registers its own transport in
  `Options.Mailers`. The repository takes no issues. So asking upstream (ADR 0034,
  question 10) will not help.
- **Idea:** Pannier ships an optional `smtp` transport, registered in `Options.Mailers`
  when the app asks for it, or the docs show how to write one. Needs the owner's
  decision.
- **Cost:** S–M (a transport with TLS, auth and tests), plus a dependency choice.
- **Status:** built, all three phases of [ADR 0035](adr/0035-mail-settings-and-delivery.md):
  Pannier's own SMTP transport on `net/smtp` with no new dependency, mail settings in the
  admin with environment variables winning, a test email, the email log, a backup connection
  and failure alerts ([docs/mail.md](mail.md)). Teams and Discord alerts and OAuth for
  Microsoft 365 and Gmail are Later in the ADR.

---

## Added after reading Tenon (2026-12-09)

Gaps found in a comparison with Tenon (another CMS) that have no ADR or roadmap
item yet. Agent tools are not listed: they are on the roadmap under Later (ADR 0016); the
comparison recommends moving them to Milestone 2.

### 26. Invites, password reset, deactivation and passkeys

- **Problem:** Pannier signs in with a password only and has no password-reset links
  (docs/security/accounts.md). Adding an editor means choosing a password for them and
  passing it on; a forgotten password needs a developer with `pannier:user`.
- **Idea:** Invites by email (or a link to copy when mail is not set up), reset links,
  deactivating a user without deleting them, signing out on every device, all audited.
  Then passkeys, and a second factor (ADR 0031 names it as a gap). Needs ADR 0035 phase 1
  for mail.
- **Who benefits:** every site with more than one editor, and whoever supports it.
- **Cost:** M for invites, reset, deactivation and sign-out; M for passkeys (a new
  dependency for WebAuthn). Needs an ADR.
- **Prior art:** Tenon (better-auth: password, passkey, magic link, email code, invites),
  Payload's auth collections, WordPress.
- **Status:** built, every phase of [ADR 0038](adr/0038-accounts.md): mail, invites and
  password reset, deactivation and signing out everywhere, passkeys
  ([docs/security/passkeys.md](security/passkeys.md)), TOTP with recovery codes, and
  two-step sign-in required per role
  ([docs/security/two-step-sign-in.md](security/two-step-sign-in.md)).

### 27. Links, page trees, menus and site strings

- **Status:** built: [ADR 0040](adr/0040-site-structure.md) is complete
  ([docs/links.md](links.md), [docs/trees.md](trees.md), [docs/menus.md](menus.md),
  [docs/strings.md](strings.md)), with string translation on top
  ([ADR 0046](adr/0046-string-translation.md)).
- **Problem:** Pannier has no field that points at either a record or a URL, no pages under
  pages, and no menu: the starters keep navigation as a group of links in settings, so a
  link to a page breaks when its slug changes and an unpublished page stays in the menu.
- **Idea:** `schema.Link` (a record, a URL or a media item, resolved to `_url` on read,
  dropped or flagged when the target is unpublished or deleted); an opt-in page tree (a
  parent relation, a computed path, children moved with their parent, redirects through
  ADR 0033 phase 3); a menu single built on links, nested to a set depth; a localized
  single of short site texts ("Read more") with defaults in Go.
- **Who benefits:** anyone building a website, and the Studio starter (ADR 0037 phase 2).
- **Cost:** M overall (Link S–M, page tree M, menu S, strings S). Needs an ADR, since
  `Link` is a stored value format (ADR 0019).
- **Prior art:** Tenon's pages, menu and strings presets; Payload's nested-docs plugin and
  link fields; WordPress menus.

### 28. Conditional fields, tabs, multi-select and reverse relations

- **Status:** built: [ADR 0041](adr/0041-editor-rules.md) is complete
  ([docs/rules.md](rules.md), [docs/api.md](api.md#multi-selects)). Forms do not use the
  rules yet.
- **Problem:** A field that only matters for some records ("video URL" when the type is
  video) is always shown and cannot be required only then. Long forms have no tabs. A
  select holds one value. A record cannot list the records that point at it in the API.
- **Idea:** A `schema.When` condition in a small JSON rule language that the admin and the
  server both evaluate (hidden fields saved as empty, Required only when shown), tested
  with the same cases in Go and TypeScript; `schema.Tab` beside `Section`; a select with
  several values; a read-only reverse field from the references index.
- **Who benefits:** developers comparing field options, and editors of long forms.
- **Cost:** conditions M, tabs S, multi-select S–M, reverse field S–M. Conditions and
  multi-select need a short ADR; ADR 0034 already defers the same rule language for forms.
- **Prior art:** Tenon's `condition` and `join`, Payload's `admin.condition` and join
  field, Sanity's `hidden` callbacks.

### 29. An editing bar on the site

- **Status:** built as the edit bar, with live preview and click-to-edit
  ([ADR 0032](adr/0032-live-preview-visual-editing-and-variants.md),
  [docs/preview.md](preview.md#the-edit-bar)).
- **Problem:** An editor reading the live site has to find the page again in the admin to
  change it.
- **Idea:** On monolith pages, signed-in editors get a small bar: Edit (opens this record,
  or the live preview once ADR 0032 phase 1 exists), Draft/Published, and links the
  application adds. Visitors never load it. Headless sites include it with one script.
- **Who benefits:** editors, and the first demo to a client.
- **Cost:** S–M. A note on ADR 0032 rather than a new ADR.
- **Prior art:** Tenon's admin bar, the WordPress admin bar, Payload's admin bar package.

### 30. `llms.txt`

- **Status:** built for 0.2 (2026-12-16; [docs/seo.md](seo.md#llmstxt), a note on
  ADR 0033).
- **Problem:** AI tools look for `/llms.txt` the way search engines look for
  `sitemap.xml`; Pannier writes the sitemap but not this.
- **Idea:** Serve `/llms.txt` (title, tagline, then the sitemap's pages per collection, in
  the llmstxt.org format) from the same data and rules as the sitemap: indexable published
  records only, nothing outside production unless `Site.Index` says so.
- **Who benefits:** site owners who want to be found by AI tools.
- **Cost:** S. A dated note on ADR 0033.
- **Prior art:** Tenon serves it by default; llmstxt.org.

### 31. A typed TypeScript client

- **Status:** not built; no release yet. Pannier generates TypeScript types only.
- **Problem:** Headless front ends get generated types but write their own `fetch` calls,
  query strings and error handling.
- **Idea:** A small package (or a generated file next to the types) with typed `list`,
  `get`, `create`, `update` and `publish` calls, the filter, expand and fields options,
  and errors with their status. No runtime dependency.
- **Who benefits:** JavaScript front ends.
- **Cost:** S–M, plus deciding how it is published (a new npm package is a public API).
- **Prior art:** Tenon's `createClient()`, Payload's REST SDK, the Supabase client.

### 32. Export a collection's table as CSV

- **Status:** not built; no release yet. Activity and submissions export CSV; collection
  tables do not.
- **Problem:** Editors are asked for "a spreadsheet of all products" and have only the API.
- **Idea:** Export the current table (its filters, sort and columns) as CSV, streamed, with
  formula prefixes escaped as in the audit export, and audited.
- **Who benefits:** editors and their managers.
- **Cost:** S.
- **Prior art:** Tenon 0.31's table view, Directus, Strapi's import-export plugin.

### 33. A custom order for a collection

- **Status:** not built; no release yet. Without it a page tree orders siblings by title
  (ADR 0040).
- **Problem:** Team members, FAQs and services are shown in an order editors choose, so
  sites add a "position" number field that editors keep renumbering.
- **Idea:** `Orderable: true` on a collection: drag rows or use Alt+↑/↓ in the table, a
  default `sort` of that order, moves that write no content version but are audited.
- **Who benefits:** editors of small lists.
- **Cost:** S–M.
- **Prior art:** Tenon's `orderable`, Payload's `orderable`, Craft's structures.

### 34. A Jobs tool in the admin

- **Status:** built (2026-12-17) as ADR 0050 phase 4, part 1: Settings → Jobs with queued,
  failed and workflow runs ("processes"), Retry and Cancel, under `@jobs`
  ([docs/background.md](background.md#the-jobs-tool)). Recent jobs that succeeded are not
  shown: Laravel Go keeps no record of them (an open question in ADR 0050's note).
- **Problem:** Scheduled publishes, mail and (later) webhooks run on Laravel Go's queue,
  and nobody can see a failed job without the logs.
- **Idea:** A Jobs tool listing queued, failed and recent jobs with their error, Retry and
  Cancel, under a system subject not covered by `*`.
- **Who benefits:** whoever runs the site.
- **Cost:** S–M, depending on what Laravel Go's queue exposes.
- **Prior art:** Tenon's Manage → Jobs, Laravel Horizon.

### 35. Move a site between SQLite and PostgreSQL

- **Status:** not built; no release yet.
- **Problem:** Sites start on SQLite and grow. `pannier:restore` refuses another driver,
  because a backup is a database dump.
- **Idea:** A portable export (records, versions, users, roles, tokens, audit, media) as
  JSON Lines in the same archive format, and an import into an empty database of either
  kind, checked like a restore.
- **Who benefits:** sites that outgrow SQLite, and anyone changing hosts.
- **Cost:** M. A note on ADR 0027 or a new ADR.
- **Prior art:** Tenon 0.31 ("restore a backup into another database"), PocketBase.

### 36. Rich text features per field, and tables

- **Status:** not built; no release yet. Only images are chosen per field
  (`schema.AllowImages`), and there is no table node.
- **Problem:** A short summary field offers headings and lists it should not have, and
  there are no tables.
- **Idea:** `schema.Features(...)` on a rich text field, checked on save like images are
  now; a table node.
- **Who benefits:** developers keeping content clean, and editors of comparison pages.
- **Cost:** S–M. Changes ADR 0020's node set, so a dated note or a short ADR.
- **Prior art:** Tenon's `allowed`, Payload's Lexical features, Sanity's block config.

### 37. Folders in the media library

- **Problem:** A library of a few hundred files is one long grid.
- **Idea:** Folders (or one level of them) on media items, an upload folder per media
  field, and moving files between folders.
- **Who benefits:** editors of sites with many images.
- **Cost:** S–M.
- **Prior art:** Tenon's media folders, Payload's folders, WordPress plugins.
- **Status:** built, phases 1 to 3 of [ADR 0044](adr/0044-media-folders.md) (folders, bulk
  moving, upload folders per field and the picker; [docs/media.md](media.md#folders)). Left:
  folders in the MCP media tools.

### 38. A Settings group and a System page

- **Status:** approved by the owner and built (2026-12-09; [docs/system.md](system.md)).
- **Problem:** Asking "why is X like this?" (why mail goes to the log, why search engines
  are kept out, which database the site uses) meant reading the code, the environment or
  running `pannier:doctor` on the server. The sidebar's "Admin" group mixed configuration
  with Activity, which every editor uses.
- **Idea:** A **Settings** group in the sidebar (Users, Roles, Mail, System; later API
  tokens, webhooks, backups) and a read-only System page with the configuration, where
  each value comes from, and the doctor's checks, for roles with full access.
- **Who benefits:** whoever runs or supports a site.
- **Cost:** S.
- **Prior art:** WordPress's Site Health, Directus's and Strapi's system information.

### 39. An icon for each collection

- **Status:** built. The owner accepted it on 2026-12-11 (ADR 0022, note of
  2026-12-11): `Icon` on `schema.Collection` (or `WithIcon`), one of a curated list of
  58 lucide icons, `schema.Icons` ([docs/admin-layout.md](admin-layout.md#icons)).
- **Problem:** The navigation rail and list column (ADR 0022, note of 2026-12-11) show
  each collection with a line icon. Collections have no icon in the schema, so the
  admin guesses one from the name (`admin/src/lib/collectionIcon.ts`): "articles" gets
  a newspaper, but "dispatches" or a name in another language gets a stack of pages.
- **Idea:** An `Icon` option on `schema.Collection`, naming a lucide icon
  (`Icon: "mic"`), checked at boot against the icons the admin ships, sent with the
  collection's metadata and used wherever the admin shows the collection. The guess
  stays as the default.
- **Who benefits:** developers of sites whose collections are not the common kinds;
  editors who find their way by shape.
- **Cost:** S. A public API change, so an ADR and the owner's yes first.
- **Prior art:** Sanity's `icon` on a document type, Payload's `admin.icon`, Strapi's
  collection icons.

---

## Added for applications (2026-12-14)

### 40. Pannier for applications, not only sites

- **Status:** partly built. [ADR 0050](adr/0050-applications.md) was accepted on 2026-12-14;
  phases 1 to 3 are built (data collections and rules, record actions, the timeline view;
  [docs/applications.md](applications.md)) and proved in Fernhallow House. Background work
  (phase 4) comes after 0.1; members (5), retention and tool pages (6) have no release yet.
- **Problem:** Pannier is built and described as a CMS for websites. An application such as a
  booking engine needs records that are not content (no drafts, history without snapshots,
  rules like "no two bookings of a room overlap" in the write's transaction), buttons such as
  "Check in", a calendar instead of a table, guests who sign in to the site, and visible
  background work.
- **Idea:** Data collections with `ChangesOnly` history, retention and rules; record actions
  and a timeline view described in Go and drawn by the admin; members as a kind of user that
  never reaches the admin; Laravel Go's jobs, schedules and workflows with an audit origin and
  a Jobs tool (#34). Payments stay the application's, as a documented pattern. A third starter,
  Fernhallow House, a six-room guesthouse, proves each phase.
- **Who benefits:** developers building small business applications on Pannier, and their staff.
- **Cost:** L in six phases (M, M, M–L, M, M–L, M).
- **Brief change:** adds applications beside sites to what Pannier is for.
- **Prior art:** Umbraco members and custom sections, Payload's auth collections and custom
  views, Filament's actions and calendar plugin, Directus flows (from memory; see the ADR).

## Added from the admin UX review (2026-12-15)

### 41. Create a record from an empty timeline cell

- **Status:** built in 0.5: option B of the mock-ups, "choose, then confirm" (owner,
  2026-12-20); see [docs/applications.md](applications.md#views).
- **Problem:** in the Timeline view, clicking an empty cell (a room on a night) does nothing,
  while every booking calendar opens a new booking there. Hovering a bar shows nothing more.
- **Idea:** clicking, or dragging across, empty cells opens the collection's New form with the
  lane (room) and the dates filled in; a hover or focus card on a bar with its main fields.
  It must stay inside the one-experience rule: the same New form and save path as anywhere
  else, keyboard and screen-reader operable (Enter on a focused cell).

## Added before the 0.1 beta (2026-12-16)

### 42. AI inside the admin

- **Status:** planned for 0.2; [ADR 0053](adr/0053-ai-in-the-admin.md) accepted 2026-12-16.
- **Problem:** editors already use AI tools to translate, write alt text and tighten copy,
  but they do it in another window: they copy text out and paste it back, nothing records
  that AI was involved, and the site's content goes to whatever service each person uses.
- **Idea:** AI from the editor itself, with the site's own API key for a provider
  (Anthropic, OpenAI and others), off until an administrator turns it on: translate a
  record into another locale, write alt text for images, draft, shorten or rewrite text,
  and suggest the SEO fields. Permissions and the usual write path apply (permission →
  validate → database checks → write → version), and every change AI makes is a normal
  version with the person as its actor.
- **Who benefits:** editors of multilingual sites and of large media libraries, and
  whoever has to answer "which AI saw our content?".
- **Questions the ADR must answer:**
  1. Which providers, and through what: one interface in Pannier, a dependency per
     provider, or plain HTTP?
  2. Where keys live: the environment, the database encrypted with `APP_KEY` as mail
     secrets are, or both with the environment winning; who may set them.
  3. Cost limits: per site, per person or per role, per day or month; what an editor sees
     when a limit is reached.
  4. What is sent to the provider, and privacy: which fields (never private, hidden or
     sensitive ones?), whether images leave the server, what the System page and docs tell
     site owners, and the providers' data-retention terms.
  5. Review before saving: whether AI output always lands in the form as an unsaved change
     the person accepts, or may save directly (a bulk translation, for example).
  6. Activity: how a version made with AI is marked (a `via`, a cause as in ADR 0052, or a
     changeset note), and whether prompts or provider names are kept.
- **Cost:** M–L, depending on the answers.
- **Prior art:** WordPress's Jetpack AI Assistant in the block
  editor; Sanity's AI Assist, which works on fields with instructions per field.

## Added while designing form uploads (2026-12-20)

### 43. Scan uploaded files after the submit, and hold them until they pass

- **Status:** not built; proposed in ADR 0034's note on phase 4.
- **Idea:** a submission's files start as "not checked"; a queued job asks a scanner, and
  the admin offers a download only once the file passes, so a slow scanner never holds the
  visitor's request or the database transaction open (ADR 0034's `Event.Files` scans inline).
- **Cost:** S–M (a status on `pannier_submission_files`, a job, the pane's states).

## Added with Laravel Go's AI SDK (2026-12-22)

Laravel Go v0.5.0 has an AI SDK (`go.laravel.com/ai`): providers, structured output, tools
with approvals, embeddings and classification. Pannier's own `internal/ai` (ADR 0053) stays
for 0.6: of its 2,900 lines about 400 call a provider, and the rest (keys, limits, privacy,
review before saving) is what a CMS needs whoever makes the call.

### 44. Call AI providers through Laravel Go's SDK

- **Status:** a trial is planned for 0.8, once the SDK has had a fix release or two.
- **Problem:** Pannier calls Anthropic with Anthropic's SDK and other services with its own
  HTTP code, and follows two APIs as they change.
- **Idea:** `internal/ai` keeps its interface, settings, limits and usage, and calls providers
  through `go.laravel.com/ai`. The Anthropic dependency goes, and Gemini, xAI, Ollama and a
  second provider when the first is down come with it.
- **Must keep:** keys from the admin, encrypted, per request; reading usage for the limits;
  Reasoning; Speed (Fast), for which the SDK had no option when read; a refusal, a cut-off
  answer and a timeout told apart; nothing sent that ADR 0053 does not list; no SDK type
  outside `internal/ai`. If one cannot be kept, the code stays as it is.
- **Cost:** S. ADR 0053 gets a note first, since it chose the provider code.

### 45. Search by meaning

- **Status:** not built; after 0.7. Needs an ADR.
- **Problem:** search finds words. A visitor who asks for "somewhere quiet by the sea" does not
  find a room described as "a secluded cove at the end of the path".
- **Idea:** a collection opts in with the fields to read; a job makes an embedding of each
  published record per language and keeps it up to date; the API and the local API order by
  closeness, with filters and permissions as in any list. Search as it is now stays the
  default, and the answer where there are no embeddings.
- **Questions the ADR must answer:** PostgreSQL needs `pgvector`, and SQLite has no vector
  column in Laravel Go: does a SQLite site compare in memory up to a size, or go without?
  What does it cost to index and to search, and who pays for a visitor's query? What is
  sent to the provider, and never a private field? What happens when the model changes?
- **Who benefits:** sites with many records, and help centres and shops most.
- **Cost:** M–L.

### 46. An assistant in the admin that asks before each change

- **Status:** not built; after 0.7. Needs an ADR.
- **Idea:** an editor writes "translate every room into Greek" or "which pages have no
  description?", and the assistant works with the tools Pannier already gives agents (ADR
  0039), as that person: their permissions, their fields, their languages. Reading needs no
  question; each change is shown as a diff and waits for a yes, one by one or for the batch.
  Every change is a version, marked as AI's, and can be undone.
- **Questions the ADR must answer:** what a record's own text may make the assistant do (text
  an outsider wrote, such as a form's submission, must never give it orders); a limit on
  steps and cost per request; how long a conversation is kept, and who may read it; how it
  relates to bulk work (ADR 0053, phase 3).
- **Cost:** L.

### 47. Sort form submissions

- **Status:** not built.
- **Idea:** a form may ask for its submissions to be sorted as they arrive, into labels the
  editor names ("booking question", "press", "likely spam"), for a filter and for who gets
  the notification. A label never deletes a submission or refuses a visitor.
- **Care:** it sends what visitors wrote to an AI service, so it is off by default, per form;
  sensitive fields and files are never sent; and the form's privacy text has to say so.
- **Cost:** S–M.
