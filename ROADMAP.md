# Roadmap

Pannier is a free, open-source content and data platform. This roadmap shows the order
we plan to work in, not dates. Anything here can move after discussion in an issue.
Proposals that are not planned yet are in [docs/ideas.md](docs/ideas.md).
Milestones 0 to 2 are what the 0.1 beta ships.

## Milestone 0: the foundation (done)

- Models in Go → tables, REST API with validation, OpenAPI, TypeScript types, admin.
- Schema plan and apply, with protection against data loss.
- Sign-in, setup link, API tokens, three roles with explained decisions.
- A version for every write, and reading any record as it was.
- SQLite and PostgreSQL in CI. Docker image, Compose file, dev container.
- Contributor docs, ADRs and first issues.
- The name: Pannier, chosen on 2026-12-15 before the first release; the module is
  `github.com/panniercms/pannier` and the site panniercms.com
  ([ADR 0051](docs/adr/0051-the-product-is-called-pannier.md)).
- The Splice logo joins the two n's in the admin mark. They stay separate in
  the README wordmark.

## Milestone 1: usable for a real small site

Done so far: the admin (an icon rail and a list column, as in Mail or Xcode, with
collections in groups the developer names, each an area of the rail, and a drawer on
narrow screens ([docs/admin-layout.md](docs/admin-layout.md#groups-in-the-navigation-group);
ADR 0022, note of 2026-12-11), each collection with the line icon its developer names
from a curated list ([docs/admin-layout.md](docs/admin-layout.md#icons)), pages centred in three widths
with one header style, on a panel with cards instead of lines, a ⌘K
palette that searches records in every collection,
numbered versions with restore, marks on unsaved changes, stale-save protection that
keeps your edits, themes, a searchable relation picker, a details rail with status,
IDs, what links to a document and its history; fields in cards, a right column for
organising fields and collapsed optional fields; previous and next, and Duplicate (from
the editor, the table's selection and row menu, a page tree with its subpages, roles, the
REST and local APIs, with "(copy)" in each locale's language;
[docs/duplicating.md](docs/duplicating.md)); a table per collection with columns,
sorting, filters, pages and bulk Publish, Unpublish, Duplicate and Delete),
users, roles and tokens in the admin, under Settings in the navigation with Mail and
a read-only System page (configuration with where each value comes from, and the
`pannier:doctor` checks; [docs/system.md](docs/system.md)), roles as data with a permission matrix, hooks
and an authorization wrapper, date, date-time and decimal fields, many-to-many
relations, rich text, the media library, and JSON, email, URL and colour fields.
The admin and API use indexed creation and edit times for collection lists, including
published copies. Existing sites get the indexes with `pannier:migrate`.
Fields a site filters or sorts by can ask for an index with `schema.Indexed`
([ADR 0048](docs/adr/0048-field-indexes.md)), and the System page suggests which, from the
lists the server has run ([ADR 0049](docs/adr/0049-index-suggestions.md)).
The admin's keyboard, focus, target sizes and reflow meet WCAG 2.2 AA
([docs/accessibility.md](docs/accessibility.md)), and so do its colours (below).
A toast's Undo is reached with ⌘Z or F6 and waits until it is used, and a pass over
the accessibility tree (sign-in to Media) fixed the names and focus a screen reader
needs. A manual WCAG 2.2 AA audit (manual review, no screen reader) fixed focus that fell
to the page, popovers left over focused controls, unannounced result counts and
relation pickers' names; its open items are listed in docs/accessibility.md.
The strong focus ring shows while someone moves with the keyboard, not after a click
(a clicked text field shows a darker border).
Browser tests (Playwright with axe) check this on every pull request: WCAG 2.2 AA on
each screen in both themes and at 320 px, and the keyboard's focus handling; they also
make room for ADR 0038 phase 2a's passkey tests with a virtual authenticator.
One prefix for every system key: a record's keys other than `id` start with `_`
(`_version`, `_created_at`, …), who made it is hidden from visitors, and the sample
app's editorial date is `date` ([ADR 0023](docs/adr/0023-delivery-api.md), note of
2026-12-08).
Accounts, phase 1c ([ADR 0038](docs/adr/0038-accounts.md)): deactivating and reactivating
users (on Users and with `pannier:user --deactivate|--reactivate`), with sign-in, sessions,
remember cookies, tokens, schedules and the local API refusing them; signing out everywhere
(Account for your other devices, Users for someone else, `pannier:user --sign-out`) through
a session epoch checked on every admin request; the Active and Deactivated filters on
Users; and the last *active* administrator kept.
Accounts, phase 1b: invites and password reset on Pannier's own link table (hashed, used
once, replaced by a newer link, never spent by a mail scanner, built from `APP_URL`);
**Invite someone**, the Invited filter with re-send, a link to copy and revoke; "Forgot
password?" with the same answer for every address, and reset links from Users and
`pannier:user --reset`; administrators no longer type passwords for other people; the
account emails in the recipient's language; `pannier:accounts prune`.

Notifications in the admin, phase 1a ([ADR 0042](docs/adr/0042-notifications.md),
[docs/notifications.md](docs/notifications.md)): a bell with an unread count, a panel and
a Notifications page, for failed schedules (told to whoever set them, and to those who may
publish when they cannot) and for users deactivated and reactivated; recipients chosen by
permission and checked again on every listing; coalescing per collection and day; a
60-second poll while the tab is visible with a polite live region; the daily prune; and
schedule failure reasons as message keys, so Home, the document's page and its list show
them in the reader's language. Phase 1b: accepted invitations (told to the inviter), reset
links used (told to the administrator who made them), and email that could not be sent
(told to those who may update mail, as a reason code, one item a day), with a worker and
on the `sync` queue connection.
What waits on the network shows a skeleton of its content after a moment (the search
engines card, ⌘K, the relation picker and filter values, the media library, Home's chart),
and lists keep their rows, dimmed, while newer ones load.

Next, in this order (decided 2026-12-08):

1. ~~The delivery API~~ (done: filters, expanding relations and media, choosing
   fields, public read through a built-in Public role, private fields, ETags;
   [ADR 0023](docs/adr/0023-delivery-api.md), [docs/api.md](docs/api.md)).
2. ~~Single documents~~ (done: `Single: true`, one record, opened straight in the admin).
3. ~~Drafts, publishing and scheduled publishing~~ (done: storage, publish and
   unpublish, published reads, `preview` and `publish`, scheduling with
   `pannier:publish-due`, OpenAPI and TypeScript; in the admin the status, Publish and
   "Save and publish" (⌘⇧↵), publishing linked records with it, scheduling, publishing
   an earlier version, and the Publish and Read drafts columns of the roles matrix; the
   sample app's articles have drafts; `_first_published_at`, which a later publish does
   not move, filled in from history on upgrade, and the sample site dated and ordered by
   it; comparing versions as a read-only mode, old on the start side and the draft on the
   end side, every change marked where it is down to words, unchanged fields folded in
   place, J/K and a list of changes, restores that save at once with Undo, Restore all,
   any two versions, one column on phones, and History showing a publish on the version
   it published (notes of 2026-12-11 and 2026-12-15);
   [ADR 0024](docs/adr/0024-drafts-and-publishing.md)).
4. ~~Repeatable groups and blocks~~ (done: declaration, validation by path, storage
   and versions, the references index with save, delete and media checks, expand
   through items, drafts, plan steps for renamed and removed sub-fields and block types,
   OpenAPI and TypeScript; in the admin a list of foldable cards with a menu of block
   types, reordering by drag, buttons and Alt+↑/↓, duplicate, remove with Undo, errors
   and change marks inside items, read-only in old versions; the sample app's `pages`;
   [ADR 0025](docs/adr/0025-repeatable-groups-and-blocks.md)). Comparing versions lines
   items up by `_key`. Later: inserting a block between two others in the form (a
   page's outline in Preview does it). Block
   previews (`Block.Preview`) add a picture picker to "Add block".

Also in this milestone:

- ~~Media: resized images and focal points, images in rich text~~ (done: named presets
  with a built-in `thumbnail`, variants made on demand and stored on the media disk at
  addresses that change with the picture, a 302 for old addresses, size and concurrency
  limits, EXIF orientation, focal points through the versioned update, `pannier:media
  prune|warm|refresh`, an image node behind `schema.AllowImages` with reference checks
  and the file added on read, OpenAPI and TypeScript; in the admin a focal point editor
  with crop previews, thumbnails in grids and an image button in the rich text editor;
  the sample app's articles allow images and add a `card` preset;
  [ADR 0026](docs/adr/0026-image-variants-focal-points-and-rich-text-images.md),
  [docs/media.md](docs/media.md)). Later: WebP output without cgo, a crop rectangle.
- ~~Media library: details in a dialog, a list view~~ (done, 2026-12-10: a file opens in a
  modal dialog with a large preview, previous and next by button or arrow key, its own
  address, a question before unsaved changes are lost, and full screen at 320 px; a
  grid/list switch remembered per browser, the list a sortable table with type, size,
  dimensions, alt text, upload, uploader and how many records use each file; "Used in" in
  the dialog; [docs/media.md](docs/media.md)).
- ~~Media folders, phase 1~~ (done, 2026-12-10: virtual folders nested to 8 levels in
  `pannier_media_folders`, one folder per file through `pannier_media.folder_id`; the store
  writes with permission → validation → database checks → write → version under
  `@media-folders`; `/api/v1/media-folders`, `?folder=<id>|root&deep=1` and `folder` on
  items, OpenAPI and TypeScript; a non-empty folder is refused or its contents move up;
  in the admin a WAI-ARIA folder tree (a drawer under 1024 px), a breadcrumb, new, rename,
  move and delete, "Move to…" in a file's dialog, uploads into the folder on view, and
  searches that cover the folders inside with "Search the whole library"; Activity shows
  folder changes and moves; backups copy the table;
  [ADR 0044](docs/adr/0044-media-folders.md), [docs/media.md](docs/media.md#folders)).
- ~~Media folders, phase 2: bulk moving~~ (done, 2026-12-10: selection in the grid and the
  list view with Shift ranges, the page's box and a selection bar whose count screen
  readers hear; **Move to…** for the selection through `Store.MoveMedia`, one transaction
  and one changeset, shown on Activity as one line; files, the selection and folders
  dragged onto the tree and the breadcrumb with the platform's drag and drop, each with a
  keyboard alternative; a search typed while a folder opens searches that folder;
  [ADR 0044](docs/adr/0044-media-folders.md), [docs/media.md](docs/media.md#moving-many-files)).
- ~~Media folders, phase 3: upload folders and the picker~~ (done, 2026-12-10:
  `schema.UploadFolder` on media fields, link fields that allow files and rich text fields
  with images, a path made on the first upload in the upload's transaction; the editor's
  picker opens there, with the folder tree, a breadcrumb, the folders inside, search in
  the folder or the whole library and each result's folder; the seed format's `"folder"`
  and the Journal's folders; [ADR 0044](docs/adr/0044-media-folders.md),
  [docs/media.md](docs/media.md#upload-folders-and-the-picker)). Folders in the MCP
  media tools come after 0.1 (below).
- Schema plan: ~~detect kind changes~~ (done: top-level fields and sub-fields in groups
  and blocks; widenings are safe, conversions count what they clear, relation → relations
  moves the IDs to a link table, changes with no mapping are refused; note in
  [ADR 0019](docs/adr/0019-value-formats.md)). Writing a plan to a reviewed migration file
  comes after 0.1 (below).
- ~~Backups~~ (done: `pannier:backup` and `pannier:restore`, one archive with a manifest
  and checksums, SQLite `VACUUM INTO`, `pg_dump`/`pg_restore`, media without variants,
  `--disk`, `--keep`, `--no-media`; restore checks format, driver, migrations, version,
  running processes (the `pannier_processes` heartbeat) and checksums, swaps SQLite
  atomically and never migrates; the Litestream guide in docs/backups.md;
  [ADR 0027](docs/adr/0027-backup-and-restore.md)).
- ~~Stable JSON field order in API responses~~ (done: system keys, then fields in
  declared order, also in items and expanded records).
- ~~`pannier doctor`~~ (done: `pannier:doctor`), and ~~the admin strings ready for
  translation~~ (done: `t()`; the language picker is ADR 0036, below).
- The local API for applications that render their own pages, typed hooks on Laravel Go
  events, and generated Go types ([ADR 0030](docs/adr/0030-local-api-and-hooks.md),
  phases 1 to 3). ~~Phase 1, the local API~~ (done: `pannier.From`, the `Site`,
  `Public`, `Viewer`, `As` and `System` readers, queries with typed `Where` values on
  the REST API's options and checks, `List`, `First`, `Get`, `All`, `Single` and the
  writes, `Page`, `StatusCode` on store errors, `pannier.Media`, `richtext.HTMLWith`, the
  `richtext`, `variant`, `srcset` and `focal` view functions; the sample app's
  `/articles`, `/articles/{slug}` and `/pages/{slug}` with `?preview`;
  [docs/local-api.md](docs/local-api.md)). Phase 2, ~~hooks~~, is done: `Hook.Name` and `Ops`, `BeforeCommit`,
  `AfterWrite` after the outermost commit on Laravel Go's events (muted by
  `event.Muted`), hooks for media uploads (with the file's bytes), changes and deletes
  and for setting and cancelling schedules, `Event.RestoredFrom`, a nesting limit of 8,
  `store.Deny` and `store.Conflict` mapped to 403 and 409 in REST and the admin,
  `pannier.Changed`, `MediaChanged`, `ScheduleFailed` and the webhook event names,
  `pannier:doctor` listing hooks; [docs/hooks.md](docs/hooks.md).
  ~~Phase 3, generated Go types~~ (done:
  `gogen`, `pannier:generate --go FILE` with `--go-package` and `--check`, `pannier:doctor`
  warning about a stale file, `pannier.Of[T]` and `TypedQuery[T]` with typed reads and
  writes, `Meta`, `Drafted`, `Ref`, `Refs`, `Date`, `Decimal`, blocks items with a
  pointer per block type; the sample app's article page reads `content.Article`).
- Content localisation, phases 1 and 2 (storage and API, then the admin)
  ([ADR 0029](docs/adr/0029-content-localisation.md)). ~~Phase 1, storage and API~~
  (done: `Config.Locales` and `DefaultLocale`, `schema.Localized`, `<collection>__locales`
  tables with planner steps for localizing, unlocalizing, removing a locale and changing
  the default, `?locale=` with fallback chains, `fallback=false` and `*`, `_locale`,
  `_locales`, `_fallback`, filters, sorting, search and expansion on resolved values,
  `filter[_locales]`, writes per locale and with `*`, `DELETE …/locales/{locale}`, unique
  values per locale, versions holding every locale, publishing every locale together,
  references per locale, roles limited to locales, `Event.Locale`, the local API's
  `Locale` and `Fallback`, OpenAPI and TypeScript types, the sample app in English,
  French, German and Spanish; [docs/localisation.md](docs/localisation.md)). ~~Phase 2, the admin~~ (done: the
  editor's locale switcher with Missing and Out of date marks, `?locale=` in the admin's
  addresses, fallback hints with "Copy from English", "Same in every language" marks,
  shared fields read-only for roles limited to other locales, compare (now side by side),
  the table's locale picker and "Missing in …" filter, Languages per role, titles that
  fall back to another locale everywhere, duplicates with every locale, the command
  palette searching titles in every locale, changed localized fields named by label and
  language). ~~Localized many-to-many fields~~ (done: a list of links per locale in
  `<collection>__locales__<field>`, fallback as a whole list, filters, expansion, "used
  by" and delete checks in every locale, versions, publishing, planner steps, a picker
  per locale in the admin, the sample app's tags in each of its languages). ~~Filling a
  translation from another locale~~ (done: "Fill from another language…" in the switcher
  and a prompt on an empty translation, only empty fields or replace all, `_key`s kept,
  read-only and shared fields left alone, admin-only; ADR 0029, note of 2026-12-10).
  ~~Compare side by side~~ (done: two columns where the editor has room, a row per field
  with the title, rich text, relations, media, groups and blocks lined up, items one row
  each with their fields level and the hatch for an item one side lacks, Copy per field,
  shared fields across both, sticky column heads with a short rule and a language switch,
  the rail and preview closed to make room, stacked under each input when narrow; ADR
  0029, note of 2026-12-10; ADR 0024, note of 2026-12-15). Editing both languages at once is left for later.
- Search engines, phases 1 to 3 ([ADR 0033](docs/adr/0033-seo.md)). ~~Phase 1~~ (done:
  `Config.Site` with the site URL, locale bases and routes as patterns or functions,
  `_url`, `Collection.SEO` and its fields with hand-written ones kept, `SiteSEO`, the
  `share` preset, `_seo` resolved on read, OpenAPI, TypeScript and Go types, `{{seo}}`,
  `SEOPage`, `GET /api/v1/seo/site`, "Open on site" and the search-result preview with
  counters in the editor, the sample site in English, French, German and Spanish;
  [docs/seo.md](docs/seo.md)). ~~Phase 2~~ (done: `/sitemap.xml` as an index of
  per-collection files paged by ID, published and indexable records only, `lastmod`
  from `_published_at`, `hreflang` alternates and images, ETags, the cache store and
  304s, `robots.txt` with `Site.Robots` and a `Sitemap:` line, `Site.Index` keeping
  sites outside production out of search results, the same documents and a JSON form
  under `/api/v1/seo/`, `X-Robots-Tag` on the admin and API, a `pannier:doctor` check).
  ~~Phase 3~~ (done: `pannier.Redirects()` with exact, prefix and regex rules, pages as
  targets, loop checks and the regex limit on save, automatic redirects per locale when
  a published address changes, in the publish's changeset and never chained, the
  monolith answering where it would 404 and `force` before its pages, chains followed
  when served, the in-memory table reloaded across servers, `GET /api/v1/seo/redirect`
  and `/seo/redirects`, the page picker, the chain note and the publish dialog's move
  warning in the admin, `pannier:doctor` checks, the sample app and the Journal starter;
  then a Language on each redirect, for sites with a domain per language, with automatic
  redirects carrying the locale that moved).
  Phase 4 is done (Milestone 2, below); with it `pannier:doctor` lists routes, empty SEO
  inputs show their fallback, and `{path}` came with live preview.
- Admin languages, in the phases of [ADR 0036](docs/adr/0036-admin-languages.md): phases 1
  and 2 back to back, then developer labels and right-to-left preparation. ~~Phase 1, the
  picker and the loading~~ (done: the registry in `admin/src/locales/languages.ts`, catalogues built to
  `dist/locales/<tag>.json` and preloaded, the admin waiting for them before it draws,
  `pannier_users.language` with the Account card, the palette command and the Users
  form, the sign-in and setup pickers and their cookie, `Accept-Language`,
  `AdminLanguage` and `AdminLanguages`, a `pannier:doctor` check, `<html lang dir>`,
  `lang` and `dir` on content inputs, `formatLocale()` and `Intl.ListFormat`, `pt.ts`
  renamed `pt-PT.ts`; [docs/translating.md](docs/translating.md)). ~~Phase 2, the text
  that comes from Go~~ (done: the `i18n` package with keys and parameters, about 190
  `server.*` messages whose English lives in `i18n/messages.go` and is generated into
  `admin/src/locales/server.ts`, translation at the edge in `internal/adminui` for
  flashes, field errors, refusals, conflicts and the sign-in and setup forms, Go plural
  rules checked against `Intl.PluralRules`, and a Go test that refuses literal
  sentences; the API, logs and audit stay English). Every catalogue is complete: all 13
  languages besides English have every message, translated and reviewed with AI and final
  (owner's decision, ADR 0036 note of 2026-12-15): no draft state or notice, corrections
  by pull request. The rail uses a shorter word where a name is too wide for it.
  ~~Phase 3, developer labels~~ (done:
  `Config.AdminTranslations` with JSON files keyed by schema path, labels resolved in
  `internal/adminui` for the sidebar, palette, table, filters, editor, Activity,
  dashboard, notifications and Go's messages through `i18n.Label`, option labels for
  selects, `pannier:translations` with `--check` and `--empty`, `pannier:doctor` coverage
  and stale keys, `pannier.Language(ctx)` for hooks, the SEO fields' labels from Go with
  `lib/seo.ts` removed, `lang/fr.json`, `de.json` and `es.json` in the reference app and
  Greek `lang/el.json` in the Journal).
  ~~Phase 4, right-to-left preparation~~ (done: logical start/end styles across the
  admin, the `direction:check` in `npm run i18n:check` with `direction-ok` exceptions,
  `<html dir>` from the registry normalised in Go, mirrored icons, arrow keys and
  switches that follow the direction, and `e2e/rtl.e2e.ts` with forced `dir="rtl"`;
  [docs/translating.md](docs/translating.md#right-to-left), ADR 0036 note of
  2026-12-10). No one is sought out to review a language (ADR 0036, note of 2026-12-15).
  Next: a right-to-left language when a translator who reads it is found.
- Starter sites, phases of [ADR 0037](docs/adr/0037-starter-sites.md). ~~Phase 1~~ (done:
  `pannier.Seed` and `Config.Seeds`, `pannier:seed` with `--users`, `--dry-run`, `--fresh`,
  `--forget` and `--force`, the `pannier_seeds` table, seed format 1 with values read by
  field kind, relative dates, `_handle`, `_publish`, `_locales`, `_schedule` and
  `_history`, `richtext.FromMarkdown`, media with alt text, focal points and licences,
  stored files removed on rollback, the `pannier:doctor` warning about demo content;
  `cmd/pannier-new` with `--from`, `--module`, `--version`, `--setup`, `--no-seed` and
  `--list`; the Journal starter in English and Greek with public-domain images; `make
  starters` and a CI job per starter on SQLite and PostgreSQL;
  [docs/starters.md](docs/starters.md); the Journal rebuilt as a complete publication:
  topic, author, archive, search, newsletter, privacy and image credits pages, page trees,
  feeds per topic and author, a dark mode, axe-clean; then three themes from the approved
  designs, picked in Site settings: Bureau by default, Studio and Signal, each a stylesheet
  over the shared templates with its own font, a home page driven by site strings, settings
  and counts, every page axe-clean in each theme at 390 and 1440 px in light and dark and
  under 300 KB at DPR 1, 2 and 3 (`make journal-themes`); the release script,
  `scripts/release.sh` with `make release-prepare` and `make release`, which tags Pannier and
  every starter (`starters/<name>/vX.Y.Z`) on one commit and never pushes, and `pannier-new`
  without `--from`, fetching the starter at its own version with clear errors for a
  development build, an unknown starter and no network; then release readiness for v0.1.0:
  the CHANGELOG as release notes, each starter and the library path installed afresh by
  following the docs, and the README's feature list and docs index brought up to date).
  Next: the first tagged release checks a real proxy fetch. Phase 2 (Studio) is in
  Milestone 2 (below); phases 3 and 4 (demo images, Folio and presets) come after 0.1.
- ~~A monochrome identity that meets WCAG 2.2 AA~~ (done: neutral greys, the text colour as
  the accent, colour only for danger, success and warning, Geist Mono for IDs and slugs,
  `npm run contrast:check` in `make lint`; a note on
  [ADR 0022](docs/adr/0022-admin-identity.md)). The keyboard and focus side is done too (above).
- Accounts ([ADR 0038](docs/adr/0038-accounts.md), accepted; mail (phase 1a), invites and
  reset (phase 1b) and deactivation and signing out everywhere (phase 1c) done): invites, password reset,
  deactivating users and signing out everywhere, so a client site can go live. It brings
  phase 1 of [ADR 0035](docs/adr/0035-mail-settings-and-delivery.md) (SMTP, Resend, the Mail
  tool) forward from Milestone 2, since reset and invite emails need it. ~~Phase 1a, mail~~
  (done: the `mailer` package with Pannier's own SMTP transport on `net/smtp` (STARTTLS
  required, TLS, none; PLAIN, LOGIN, CRAM-MD5 and automatic; timeouts; `MAIL_CA_FILE`;
  `SMTPError` with `Permanent`; the address guard at dial time) and `mailer.Secret`; the
  `pannier` and `smtp` mailers, the reference app defaulting to `pannier`;
  `pannier_mail_settings` and `pannier_mail_connections` with the secret encrypted with
  `APP_KEY` and versions on `@mail`; fields locked by the environment; the `@mail` subject;
  the Mail tool with the status, SMTP and Resend, the sender, the test email with its steps,
  advice and conversation, and the home page's warning; `pannier:mail test|status`,
  `pannier:reencrypt` and `pannier:doctor` checks; job options for Pannier's mail jobs (five
  tries over about 2.5 hours); [docs/mail.md](docs/mail.md)). ~~Phase 1b, invites and reset
  links~~ (done: `pannier_account_links`; invite, accept, re-send, copy, revoke; "Forgot
  password?", the reset page, reset links on Users and `pannier:user --reset`; the Invited
  filter; no typed passwords on Users; the five account emails; the audit events;
  `pannier:accounts prune`; doctor checks; [docs/security/accounts.md](docs/security/accounts.md)).
  Passkeys follow in Milestone 2. From the
  comparison with Tenon (another CMS).
- ~~Notifications in the admin~~ (done, phases 1a and 1b; [ADR 0042](docs/adr/0042-notifications.md),
  [docs/notifications.md](docs/notifications.md)): a bell
  with an unread count and a list, for system events only (failed schedules, users deactivated
  and reactivated; then accepted invites, reset links used and failed email with ADR 0038
  phase 1b), on the `pannier_notifications` table that ADR 0031's comments, mentions and
  reviews will use in Milestone 2. Email digests come later.
- ~~The fresh-eyes UX review's quick findings~~ (done, 2026-12-15: option labels and tones
  on the status chip, page header actions on their own row on phones, two page widths, the
  Dashboard name, the bell in the rail, Site settings first under Settings, "Command line"
  and "Studio starter content" as actors, the page tree's actions only for a chosen page,
  key hints only on focus and never on touch, a form-level sign-in error, the setup link's
  expired page, the phone bookings day's sum, one row action as a button, add buttons named
  after their field, left-to-right slugs, paths and addresses, and Fernhallow's bookings by
  guest). ~~The review's medium and design findings~~ (done, 2026-12-15: comparing
  versions as its own mode, Details as a column in Preview, a compact outline, a phone
  preview that fits, View as a read-only mode, the media library listing every file, and
  actions that ask first; notes of 2026-12-15 on ADRs 0024, 0032, 0043, 0044 and 0050).

## Milestone 2: teams

Starter sites, phase 2 of [ADR 0037](docs/adr/0037-starter-sites.md), begun. Done: the
**Studio** starter, "Tidewell Studio", a six-person design studio in a harbour town, in
English: a home page and pages built from twelve blocks (hero, text, features, services,
picture and text, testimonials, gallery, questions, call to action, contact, clients,
team), services with a page each, team and testimonials, a contact form that notifies
owner@example.com, site strings for every phrase, menus, JSON-LD (a Service and its
breadcrumbs), a site editor role that may not change Site settings, and a dashboard widget.
Three themes from the approved mock-ups, picked in Site settings: Warm by default, Bold
(dark, with a light variant) and Calm, with a colour scheme setting; the pictures are
generated for the starter (Apache-2.0) and the team shows initials. Every page is axe-clean in
each theme at 390 and 1440 px in light and dark and under 300 KB at DPR 1, 2 and 3 (`make
studio-themes`); `make starters`, the CI job per starter and `pannier-new --list` include
it. Both starters are now English only (one content language; adding one is a line in
`Locales`). The Journal’s header and footer share a woven L unless an editor supplies a logo.
Playwright and axe for the starters in CI, and the reference app's seeders on the seed
format, come after 0.1 (below).

Done so far: presence, the first step of collaboration (who else has a document open,
who has unsaved changes, and news of their saves within about 15 seconds, over plain
HTTP heartbeats; [ADR 0028](docs/adr/0028-presence.md)). Live co-editing stays under
Later; the ADR sketches how it would build on presence.

Also done: phase 0 of [ADR 0031](docs/adr/0031-releases-reviews-and-audit.md), the
fixes before any feature: a token is checked against its user's current role on every
request (refused with a 403 when the role no longer covers it, a 401 when the user is
gone), sign-in is throttled per email and IP address and per IP address, deleting a user
versions each token, role changes made by migrations are versioned as the system, and
`pannier_versions.created_at` is indexed ([docs/security/accounts.md](docs/security/accounts.md)).

Also done: phase 1 of ADR 0031, the audit log ([docs/audit.md](docs/audit.md)). The
`audit` package; `pannier_changesets` (where each change came from: admin, REST, local
API, command or scheduler, with the address, user agent and, for commands, the
operating-system user and host); `pannier_audit` for sign-ins, failed sign-ins (no stored
email for unknown accounts), sign-outs, token use, `pannier:migrate`, backups, restores,
media prune, refused changes to users and roles, and exports and prunes of the log; a
token's `last_used_ip`; the **Activity** tool (one line per changeset, filters in the
URL, links from users and tokens, export) under the new `@audit` subject;
`GET /api/v1/audit` with a cursor and `/audit/export` as JSON Lines or CSV;
`pannier:audit export|prune` with a daily prune (365 days by default; versions are kept);
`Config.AuditIPs`; a structured log line per event; and a restore that saves the history
written after the backup to a JSON Lines file.

Also done: phase 2 of ADR 0031, tokens: expiry (30, 90, 365 days or never, 90 by
default; a 401 that says when; `token.expired_used`), permissions narrower than a role in
the matrix's shape, applied around any authorizer, rotation with a grace period, token
rate limits (`TokenRateLimit` and per token), and service accounts that cannot sign in
and own tokens. With it, ADR 0042's `token.expiring` and `token.expired` notifications
from a daily task. Disabled users came earlier, as ADR 0038's deactivation.

Also done: phase 3a of ADR 0031, comments ([docs/comments.md](docs/comments.md)):
conversations on a document, about the whole of it, a field, an item's sub-field by its
`_key`, or a quote, at a version; replies, resolving and reopening, editing and deleting
your own; every write a version under `pannier_comments`, shown in Activity under Comments
and reviews; `@` mentions of the people who may read the document; ADR 0042's
`comment.mentioned` and `comment.replied` notifications; the REST and local API, OpenAPI
and TypeScript; and in the editor a Comments view in the details rail, a count beside
each field with open conversations, and ⌘⌥M to comment on the field you are in.

Also done: phase 3b of ADR 0031, review workflows ([docs/workflows.md](docs/workflows.md)):
workflows as data on `@workflows`, edited in a Workflows tool and with `pannier:workflows`;
stages with `publishable`, `approvals`, `approvers` and `self_approval`; a stage that
belongs to a version, so a save starts over; the `approve` action in the roles matrix;
Approve, Request changes (a review with a comment) and Withdraw in the details rail; the
publish gate in `Store.Publish`, for schedules, bulk Publish, `_publish` and agents, with
a full-access bypass that needs a written reason, kept as the changeset's note; My
reviews; `review.requested`, `review.approved` and `review.changes_requested`
notifications; stage moves and reviews in Activity; the stage in the live preview and the
site's edit bar; the REST and local API, OpenAPI and TypeScript.

Also done: phase 4 of ADR 0031, releases ([docs/releases.md](docs/releases.md)):
`pannier_releases` and `pannier_release_items` on a new `@releases` subject; documents added
from their editor ("Add to release…"), each pinning a save; a `<collection>__release` table
per collection with drafts, made and rebuilt by `pannier:migrate`, that previews read; a
release published as a whole in one transaction and one changeset (`via: release`, the
changeset naming the release), with every pinned version validated and, where a review
workflow applies, approved; conflicts (a document published or unpublished outside the
release since it was added) shown and resolved per document (keep, update, remove);
scheduling through `pannier_schedules`, frozen until unscheduled, back to open with the
reason when it fails; revert of a published release, leaving documents changed since
unless chosen; `?release=<id>` on every read of records and on the site's draft view;
the Releases tool and release page; `release.failed` and `release.published`
notifications; the `release.published` webhook and `release_id` on its records' events;
releases in Activity; the REST and local API, OpenAPI and TypeScript. ADR 0031 is now
built, but for the items marked Later.

Also done: versions say why they were saved ([ADR 0052](docs/adr/0052-why-a-version-was-saved.md)):
a nullable `cause` on each version (a restore, a duplicate, a release's publish or revert),
in Activity and History, the REST API, OpenAPI and TypeScript. Activity also names
release schedules, cancellations and reverts, the record a schedule is for, transfers of
records and refused agent calls. Then every gap of the audit of actions against Activity
(2026-12-16): the missing events listed and scoped (a guard test), unrecorded actions
recorded, publishes without approval (`without_approval`) and removed translations
(`removed_locale`, awaiting the owner's agreement) told apart, a webhook change shown once,
schedules carried out or failed, release documents, owners and tree moves named, the
"What" groups complete, and the admin language kept out of the log.

Order agreed on 2026-12-09 after the comparison with Tenon (another CMS): live
preview first, then the rest below.

- Live preview with an edit bar on the site for signed-in editors, then click-to-edit
  ([ADR 0032](docs/adr/0032-live-preview-visual-editing-and-variants.md) phases 1 and 2; the
  edit bar is a note on that ADR). Then a page layout for blocks fields and A/B variants
  of blocks (phases 3 and 4). Done so far: phase 1 and the edit bar
  ([docs/preview.md](docs/preview.md)). Signed, one-hour, one-record preview tokens
  (`pannier_pv1_`, HMAC from `APP_KEY`, the user checked on every use); `Config.Preview`
  with URL templates, breakpoints and a no-setup default for monoliths; the draft view at
  `/pannier/preview` and `pannier.Reader`; unsaved values kept in the cache and laid over the
  working copy (`store.GetPreview`); the API's one-record scope; the admin's preview column
  (breakpoints scaled to fit, resizable, reload, new tab, the path, a checklist when the
  site does not answer) and its CSP, since the security review a complete nonce-based policy
  on every admin response ([docs/security/csp.md](docs/security/csp.md)), with optional
  violation reports to an address or Pannier's own log (`PANNIER_CSP_REPORT_URL`, off by
  default); the helper script and protocol v1 served from the
  binary; and the edit bar on routed pages, which the Journal and the reference app show
  with no template change. Phase 2, click-to-edit, is built too: the `data-pannier` marks
  (`editable` in views, `Pannier.Editable`, `attr` in the helper), written only in a draft
  view framed by the preview column; the column's **Click to edit** mode (or Alt held in the
  page), with outlines and the field's label drawn in the helper's own layer, a click or
  Enter opening the field in the form (its tab, collapsed field and item cards), Esc to
  leave, and another record's field opening that record with the preview; highlight back
  from the form; marks in the Journal's article and page views (all three themes) and the
  reference app's. Phase 3's page layout is built too: `schema.PageLayout` on the blocks
  field that is a record's main content, and in the editor, chosen per user, an outline of
  the blocks (drag or Alt+↑/↓ to reorder, add between two, duplicate and remove), the
  preview in the middle and the selected block's fields beside it, with "Page settings" for
  the rest; selecting from the outline or by a click in the preview, the block outlined in
  the preview; error counts on blocks; the same form, save bar and publishing; the Journal's
  and the reference app's pages opt in. Preview and the page layout are now one Preview
  mode (note of 2026-12-15): the edit pane (a form, or a page's outline and one block's
  fields with ‹ 1 of 5 ›) and the preview with a handle between them, Desktop by default
  with its percentage, Focus (F) with a field drawer, the list column folded on a laptop,
  and pages opening in Preview by default; after the UX review, Details as its own column
  beside the preview, a 320 px outline of compact rows with Add block pinned, narrower
  gutters (64% at 1440, 53% at 1280), and on phones the phone layout at full size with a
  More menu in the toolbar. Next: outline and fields side by side when the
  pane is dragged wide (after 0.1), dragging and inserting inside the preview,
  decided after the outline has been used on a real site, then variants (phase 4).
- Passkeys, after the accounts work of Milestone 1 ([ADR 0038](docs/adr/0038-accounts.md)).
  Done so far: phase 2a ([docs/security/passkeys.md](docs/security/passkeys.md)).
  `pannier_passkeys`, versioned like tokens without the public key; adding, naming, renaming
  and removing passkeys on Account after proving who you are in the last 5 minutes;
  **Sign in with a passkey** and the email field's autofill on the sign-in page; challenges
  kept 5 minutes and used once; signature counters; removing the password with two
  passkeys, and never fewer than two without one; administrators removing a user's
  passkeys on Users; recovery through "Forgot password?" and reset links;
  `Config.Passkeys`; a `pannier:doctor` check; on `github.com/go-webauthn/webauthn` v0.18.2.
  Browser tests use Chromium's virtual authenticator. Phase 2b
  ([docs/security/two-step-sign-in.md](docs/security/two-step-sign-in.md)):
  `pannier_user_factors`; TOTP set up on Account after proving who you are, with a QR
  code drawn by Pannier's own encoder and the key as text, confirmed by one code; 10
  recovery codes shown once, hashed, each used once, replaced on request; the code asked
  for after a correct password (and after a reset), not after a passkey; each step used
  once, one step of drift, 5 wrong codes then one every 30 seconds; administrators and
  `pannier:user --remove-second-factor` removing it; `pannier:reencrypt` and a
  `pannier:doctor` check. After the security review (note of 2026-12-11): creating or
  rotating an API token needs "Confirm it's you", and sign-in has a per-email limit
  across IP addresses (10 in 15 minutes). Requiring a second factor per role (note of
  2026-12-11), never by default: **Require two-step sign-in** on each role, off for every
  role, set in Roles (with a confirmation that counts who has none yet) or with
  `pannier:role --require-second-factor`; people of such a role without TOTP or a passkey
  sent to set one up after their password, with only setup and sign-out open; their last
  factor kept; "No two-step sign-in" on Users; API tokens unaffected.
- Agent tools: an MCP endpoint over the local API, after the token work of ADR 0031, with
  agent writes saved as drafts by default, scoped and in the audit log
  ([ADR 0039](docs/adr/0039-agent-tools.md), accepted). Done so far: phase 1
  ([docs/agents.md](docs/agents.md)): `Config.Agents`, Streamable HTTP at `/mcp` and stdio
  through `pannier:mcp`, MCP 2026-07-28 and 2025-11-25 through the official Go SDK (v1.8.0,
  only in `internal/mcp`); agent tokens (`audience`, safe default permissions, 30 days,
  private fields by opt-in) in the admin and `pannier:token --agent`; seventeen generic
  tools on the local API with Markdown rich text; drafts by default; content labelled as
  data; `via: agent` and `pannier_changesets.client`; `agent.refused`; limits per token;
  `pannier:doctor` checks. Next: phase 2, signing in by URL with OAuth for chat apps, after
  an outside security review.
- Site structure: a link field (record, URL or media), pages with nested paths, menus and
  translatable site strings, before the Studio starter that needs them
  ([ADR 0040](docs/adr/0040-site-structure.md), accepted). Done so far: phase 1, the link
  field (`schema.Link`, `Targets`, `LinkKinds`; one JSON value checked on write, listed in
  the references index so linked records and files show in "Used by" and cannot be
  deleted; `_url`, `_label` and `_state` worked out per reader, one query per target
  collection; `expand`, `filter[…][eq]=pages:<id>` and `[null]`; conversions from URL,
  relation and media fields; OpenAPI, TypeScript and Go types; the admin's input;
  [docs/links.md](docs/links.md)); phase 2, page trees (`Tree`, `TreeDepth`; paths in
  `pannier_paths`, so a move writes one version; `_path`, `{_path}`, `filter[_path]`,
  `AtPath`; sibling-unique slugs, cycles and depth refused; a page under an unpublished page
  off the site; a redirect for every moved page; `_breadcrumbs` and `breadcrumbs`; the
  admin's tree view, Move dialog and parent picker; [docs/trees.md](docs/trees.md)); phase
  3, menus (`pannier.Menus()`, `LocalizedMenus`; keyed menus two levels deep whose entries
  are links, `_menu` with unresolved entries left out for the reader, the `menu` view
  function with the current entry, `Content.Menu`, `MenuItem.Active`; the reference app
  and the Journal starter use it; [docs/menus.md](docs/menus.md)); phase 4, site strings
  (`pannier.Strings()`, `String`, `Long`; defaults from Go at the end of the fallback
  chain, `"default"` in `_fallback`, `str` and `Content.String` read once per request; the
  admin's default hints; the reference app and the Journal starter use them;
  [docs/strings.md](docs/strings.md)). ADR 0040 is complete.
- String translation: the site strings as a table edited in place, like WPML's String
  Translation ([ADR 0046](docs/adr/0046-string-translation.md), accepted on 2026-12-11 with
  the scope, layout, files and storage the owner chose). Done so far: the
  screen at `/admin/strings` (a row per string with its source and the chosen language's
  text, a language picker with each language's progress, search, filters All / Not
  translated / Translated / Source changed, section headings, placeholder warnings, "Use
  the default", "Copy the source" and "Still correct"; one Save, ⌘S and the save bar, as
  one version; recent saves summarised per language); "Source changed" from
  `pannier_string_sources`, kept by a built-in BeforeCommit hook on every save of the
  strings; JSON export and import per language, with a preview before anything is saved;
  the strings' links open the screen, their versions the read-only editor;
  `admin/e2e/strings.e2e.ts`.
- Editor rules: conditional fields, tabs, multi-select and reverse relations
  ([ADR 0041](docs/adr/0041-editor-rules.md), accepted). Done so far: phase 1, tabs
  (`schema.Tab`, `Collection.FirstTab`, the SEO card as a "Search engines" tab, error
  counts per tab, an error list, the open tab in the address, the right column outside
  the tabs) and half widths (`schema.Half`, on sub-fields too)
  ([docs/admin-layout.md](docs/admin-layout.md#tabs-schematab)); phase 2, conditional
  fields (`schema.When`, `RequiredWhen`, `KeepWhenHidden`, one rule language from the
  filter operators evaluated in Go and TypeScript against shared vectors, hidden values
  cleared on save and refused in input, per-locale rules, counts in `--dry-run` and
  doctor, `x-pannier-when` in OpenAPI) ([docs/rules.md](docs/rules.md)); phase 3,
  multi-selects (`schema.Many`, values in the options' order in a side table with
  published and localized copies, `any`, `all`, `none` and `null` filters and rules,
  select → multi-select and removed options in the planner, OpenAPI, TypeScript and Go
  types, checkboxes or a combobox with chips in the admin, the table's chips and filters)
  ([docs/api.md](docs/api.md#multi-selects)); phase 4, reverse fields (`schema.Reverse`,
  `ReverseSort`, `ReverseLimit`; a read-only `total`, `items` and `more` from relation,
  many-to-many and link sources, localized ones in the read's locale; one grouped query
  per page of a list, computed only when asked for; `expand`; the 422 for input; OpenAPI
  `readOnly`, TypeScript and Go types; the editor's card with "Show all" and "New … with
  this …") ([docs/api.md](docs/api.md#reverse-fields)). ADR 0041 is complete. Next:
  forms' conditional logic (ADR 0034) can use the rules; filtering by a reverse field
  (`filter[articles][null]=true`) and item paths as sources wait for filters inside items.
- Per-field and per-record permissions as data, in the phases of
  [ADR 0043](docs/adr/0043-field-and-record-permissions.md) (accepted). Done so far: phase
  1, field rules (`RoleDef.Fields` and `pannier_roles.fields`; editable, read-only or hidden
  per role, sub-fields of groups and block types included; the store's field view in place
  of the private-field flag, on reads, filters, sorts, `fields`, `expand`, history and
  `changed`, Activity and the audit log, "Used by", reverse fields, previews, comments,
  `describe_content` and what writes return; writes refused with reasons, hidden sub-fields
  kept by `_key`, `When` clearing refused, restore partial with a message, duplicates with
  defaults; Public and the role both hiding in published reads; save-time checks and
  `Covers`; the matrix's field rows and the editor's locked and hidden fields), and phase
  2, own records (`:own` grants inside `permissions`, failing closed; the `_owner` column
  on working and published tables, filled from `created_by` and tokens' users with dry-run
  counts, indexed, filterable with `me`, changeable only with update on every record; one
  record rule compiled to SQL for lists, counts, pages, expand, filters through relations,
  reverse fields, "Used by", Activity and the audit log, and evaluated for single reads and
  writes, publish and schedules; 404 for reads and 403 naming the owner for writes;
  unreachable relation targets kept as IDs; the matrix's None, Own and All; the owner in the
  details rail and the table's Mine; Transfer records…, the delete dialog and
  `pannier:user --transfer-records`; notifications, comments, preview, the edit bar and the
  MCP tools per record; measured on 100k rows on PostgreSQL; no Open button for an
  unreachable relation, the mention picker per record, and a placeholder in the page tree for
  an unreachable parent)
  ([docs/permissions.md](docs/permissions.md)), phase 3, rules of applications
  (`access.FieldAuthorizer` and `access.RecordAuthorizer`, only ever adding to the roles'
  rules on every path they reach, with reasons; `access.Scoped` forwarding both;
  `Store.View`; `pannier:doctor` checks for field rules naming missing fields and ownerless
  records; an example in the reference app), and phase 4, "View as" (a user's access with
  its reasons, from Roles and a user's menu, then the admin as they see it, read-only, under
  a banner, audited as `access.simulated`; since the note of 2026-12-15 a mode that hides
  every write action, lets the live preview through and keeps the banner on error pages).
  Next: general conditions and user attributes,
  field rules on token scopes and per-locale field rules, each with an ADR of its own.
- In the order of [ADR 0031](docs/adr/0031-releases-reviews-and-audit.md): ~~token expiry, scopes, rotation and service accounts~~ (done); ~~comments~~
  (done); ~~review workflows with approvals on top of drafts~~ (done); ~~releases~~ (done).
- Webhooks, signed with a format-versioned scheme, in the phases of
  [ADR 0045](docs/adr/0045-webhooks.md) (accepted). Done so far: phase 1 (the outbox
  written in each write's transaction, the fan-out through the webhook's role from the
  version's snapshot, Standard Webhooks `v1` signing with rotation, payload format 1 with
  the 256 KB cap, 9 attempts over about three days with jitter and `Retry-After`, `410` and
  72-hour disabling with notifications, one request at a time per webhook, the
  `pannier.webhooks.deliver` job and the every-minute task, the dial-time address guard in
  `internal/netguard` shared with the mailer, `@webhooks`, audit events, `pannier:webhooks`,
  `g.Webhooks()`, the stdlib-only `webhook` package with `Verify` and payload types, the
  OpenAPI `webhooks` section and the `WebhookEvent` TypeScript union, doctor checks with
  `--network`, the restore and address pauses, the 30-day log and its prune) and phase 2
  (Settings → Webhooks: the list, the form with event families, collections, locales,
  role, record and drafts, custom headers, the secret shown once, rotation with an
  overlap, Pause and Resume with Send or Discard the waiting, Send test, the Deliveries
  tab with filters, attempts, Redeliver and Redeliver failed since…, the home page's
  warning, the System page's card, browser tests with axe) and phase 3 (`submission.*`
  with values opt-in, to `https://` only, never sensitive answers, bodies dropped once
  delivered and waiting messages deleted by an erasure; `review.requested`,
  `review.approved`, `review.changes_requested`; `comment.created`, `comment.resolved`,
  `comment.reopened`; `mail.failed` for good; `schema.applied`; each only to roles that may
  read it, with OpenAPI, TypeScript and Go types and the admin's event families), and
  URLs encrypted at rest, masked in versions and for readers (note of 2026-12-11), and
  phase 4 (webhooks declared in `Config.Webhooks.Declared`, their secrets, headers and
  token-bearing URLs from the environment, brought into the database by `pannier:migrate`
  and once per process with versions by "Code", read-only in the admin; and
  `/api/v1/webhooks` with `…/{id}/rotate` and `…/{id}/messages` for tokens whose
  permissions name `@webhooks`, in OpenAPI and TypeScript)
  ([docs/webhooks.md](docs/webhooks.md), [docs/security/webhooks.md](docs/security/webhooks.md)).
  Next: `release.published` is done with releases; the rest is Later in the ADR.
- Forms and submissions, in the phases of [ADR 0034](docs/adr/0034-forms-and-submissions.md).
  Done so far: phase 1 (`pannier.Forms()` and its blocks and checks, compiled to a schema;
  the definition and submit endpoints with validation, honeypot, rate limits, origin
  check, idempotency and size limits, spam answered as success; `@submissions` and
  `@submissions/<form id>` with the Roles editor's per-form rows; the Submissions tab with
  filters, status, delete and export, and the pane; audit events; retention and the daily
  prune; notifications through the queue with delivery rows and Send again; hooks,
  `store.MarkSpam`, `pannier.Submitted`; `pannier::form` and the web route; localized forms
  with the structure check and the visitors' messages, in the admin's 14 languages with
  each language's plural forms; TypeScript types; doctor checks;
  the Journal's Contact page; the same form more than once on a page, each copy with its
  own ids, errors and confirmation); phase 2 (Find a person in the admin and as
  `pannier:forms find|export|erase`, with the email log's rows; erasures, deletions and
  prunes applied again after a restore; sensitive fields, masked in the table, out of
  exports unless chosen and never emailed; consent records shown; confirmations to the
  sender, off by default, with 3 an hour per address and 100 per form and none for spam;
  the top-level Submissions tool and the home page's link to it; `Forms.IPs` tested in its
  three modes); phase 3 (captcha, off by default: `pannier.Captcha` with Turnstile,
  hCaptcha and reCAPTCHA v2 and v3 built in, keys from the environment, server-side
  checks with a timeout and one retry, an unreachable provider keeping the submission as
  spam, the widget in `pannier::form` through `pannier::captcha` and Pannier's own script,
  loaded only where a form asks for it, the per-form Captcha box shown only with a
  provider, the System page's Forms card, doctor checks for confirmations without a
  captcha; and the fix for browser submissions kept as honeypot spam); phase 5
  (`submission.created`, `.updated`, `.deleted` webhooks, values opt-in, through ADR 0045's
  phase 3; status changes and every delete now run the submissions' hooks)
  ([docs/forms.md](docs/forms.md)). Next: file uploads when a site needs them.
- Mail delivery, in the phases of [ADR 0035](docs/adr/0035-mail-settings-and-delivery.md)
  (phase 1 moved to Milestone 1 with accounts). Done so far: phase 2 (the email log and its
  recipients, statuses through retries with the `queue.JobFailed` listener and the jobs'
  `Failed`, the Mail tool's Log tab with filters, Send again and Delete, 30-day retention
  and `pannier:mail prune` at 03:40, erasure through Find a person, the sending cap
  `Mail.MaxPerHour`, `pannier.MailSent` and `pannier.MailFailed` without addresses,
  `g.Mail()` in the local API, Amazon SES, Postmark and Mailgun from the admin,
  `Config.Mail.Offer` and `mailer.Logged`) ([docs/mail.md](docs/mail.md)); phase 3 (the
  Backup connection tab with failover in the `pannier` mailer and joined permanence; alerts
  for failures, the backup taking over, an unreadable secret, mail not set up and the cap,
  at most one an hour per cause with a recovery message, in the admin (`mail.alert`), by
  email only through the other connection, and by a Slack-style webhook behind
  `internal/netguard`; the Domain check tab and `pannier:doctor --network` for SPF with
  lookup counting, DKIM and DMARC). Next: Teams and Discord alert webhooks and Microsoft 365
  and Gmail OAuth when asked (ADR 0035, Later).
- Search engines, phases 4 and 5 ([ADR 0033](docs/adr/0033-seo.md)). ~~Phase 4~~ (done:
  the editor's checks from the server, each with what to do and a button to its field,
  `Site.Checks` to turn any off, the shared-link preview beside the search result,
  `Route.Title`, `Description` and `Image` as Go generators, what an empty field falls
  back to under it with "Use suggestion", the social title and description
  (`SEO.Social`), field rules respected throughout, routes in `pannier:doctor`, page
  suggestions in the Journal; ADR 0033, note of 2026-12-10; then the details rail's
  "Search: n suggestions", the search previews in the preview column and "Decorative
  image" on rich text images, second note of 2026-12-10). ~~Phase 5~~ (done: package `seo`
  with Article, Person, Organization, WebSite, BreadcrumbList and Thing, `seo.JSONLD`
  escaped so content cannot end the `<script>`; `SEO.Type`, `Published` and `Author` fill
  `_seo.jsonld`; the home page, `SEOPage` and `/seo/site` carry the site's WebSite and
  Organization; `{{seo}}` prints it and `{{jsonld}}` prints the rest; the Journal's
  articles as BlogPosting, authors as ProfilePage and Person, and the reference app's
  articles as Article; ADR 0033, note of 2026-12-11).
- A dashboard people arrange ([ADR 0047](docs/adr/0047-dashboard.md), accepted;
  [docs/dashboard.md](docs/dashboard.md)). Done so far: phase 1. Home's cards are widgets in a
  grid of preset sizes (small, medium, wide, full; twelve columns, two on a tablet, one on a
  phone); Edit dashboard moves them by dragging or with Alt and the arrows (announced),
  resizes, removes and adds them from a gallery; the layout is saved per person in
  `pannier_dashboards` with Reset to default, and a site default set by whoever may update the
  new `@dashboard` subject (audited). New widgets: Latest in a collection, My drafts, Waiting
  for my review, Quick create and Note; Coming up is the Scheduled widget. Each widget loads
  its own data and fails alone. Then a default per role: "Edit the default" has a role
  picker; a person starts from their own layout, then their role's default, then the site's,
  then Pannier's; Reset to default goes back to the one that applies to them; saving and
  resetting a role's default is audited, and deleting the role drops it (audited). And phase
  2: widgets registered from Go (`pannier.Config.Widgets`, `pannier.Widget`), with a permission
  rule, settings, labels translated in `lang/<tag>.json`, and a server-side `Load` returning
  one of four views the admin draws (`WidgetFigures`, `WidgetList`, `WidgetLinks`,
  `WidgetText`); "Recently published" in the reference app, "The Journal at a glance" in the
  Journal (API shape: ADR 0047, note of 2026-12-11, accepted). Next: nothing planned.
- Pannier for applications, not only sites ([ADR 0050](docs/adr/0050-applications.md),
  accepted 2026-12-14): data collections, rules such as no overlapping bookings, record actions, a
  timeline view, members and background work (with calendar sync, iCal feeds out and in, in
  phase 4), proved by a third starter, Fernhallow House.
  Done so far: phase 1's building blocks ([docs/applications.md](docs/applications.md)):
  `Kind: schema.Data`, `History: schema.ChangesOnly` (the default for data) and
  `schema.FullHistory`, `Collection.Rules` with `schema.NoOverlap` (the group locked, a field
  error naming the record in the way) and `schema.CheckFunc`, `schema.Sequence`, and
  `store.CreateOptions` with `IdempotencyKey` and `Owner`; the admin's History for versions
  without values; rooms and reservations in the reference app; Fernhallow House (`starters/fernhallow`),
  whose rooms, bookings, four-step booking flow and queued confirmation email use them,
  which finishes phase 1. Phase 2, record actions: `pannier.Config.Actions` drawn in the
  editor's main button and menu, the row menu, the selection bar and a dialog, run as the
  person in one transaction, `@actions` in roles, an `action.run` event and `via: action`,
  the REST endpoint; Fernhallow House's Check in, Check out, Cancel booking and Resend
  confirmation. Phase 3, the timeline view: `Collection.Views` with `schema.Timeline`
  (lanes, bar text, tone by a select) and `DefaultView`, `schema.OptionTones`, the admin's
  Timeline | Table switch with moves by dragging, Alt and the arrow keys or Move to…, and
  the day's agenda on a phone; Fernhallow House opens its bookings on it
  ([docs/applications.md](docs/applications.md#views)). The Today dashboard widget for any
  collection with a timeline (arriving, leaving, staying, free), first on Home when the
  collection opens in its timeline, as Fernhallow's does ([docs/dashboard.md](docs/dashboard.md#today)). After the security review before
  v0.1.0: NoOverlap names the record in the way only to a writer who may read it, an
  action's run locks its record before When, and Fernhallow cancels through Cancel booking
  only, with daily limits on its booking form. After the fresh-eyes UX review of
  2026-12-15: `schema.SetByActions` (a booking's status is the actions', shown as a badge),
  `Action.Ask` (Check in asks first on any day but the stay's first), `schema.UsedInCode`
  for keys the code asks for, the media library's top level listing every file, and the
  `log` mailer's emails in Mail › Log as logged, with a warning that it delivers nothing.
  Then `schema.SetByCode` (a booking's total, which a hook works out, shown as a value and
  refused in a person's edit) and owner controls only where owners mean something (no
  Owner row or Mine on bookings). Next: background work (phase 4).

## 0.2 (released 2026-12-17)

AI inside the admin ([ADR 0053](docs/adr/0053-ai-in-the-admin.md), accepted 2026-12-16),
phases 1 and 2, and `llms.txt`.

Done:

- `llms.txt` ([ideas #30](docs/ideas.md#30-llmstxt), [docs/seo.md](docs/seo.md#llmstxt)).
- AI inside the admin, phase 1 ([docs/ai.md](docs/ai.md)): `internal/ai` with Anthropic
  (official Go SDK) and OpenAI-compatible providers; Settings → AI with the key encrypted
  and `PANNIER_AI_*` locks; the `@ai` subject's Use, which no role has by default; usage
  rows, a monthly token allowance and a daily request count; Translate and Alt text, filled
  in unsaved and marked until edited; the `ai` version cause and Activity's AI filter; the
  audit events, the System page section and `pannier:doctor`'s checks.
- AI inside the admin, phase 2: Shorten, Rewrite (with an optional instruction) and Fix
  spelling in the AI menu of a text, long text and rich text field, shown beside the old
  text before it replaces it; Suggest in the Search engines card for a search title and
  description; each its own task in usage rows and the `ai` cause, with its own History and
  Activity sentence.
- AI inside the admin, review fixes (2026-12-17): keys bound to where they go, Translate's
  record check, limits held under concurrent requests, locale rules on every task, late
  answers and Undo, and the rest of the review's findings (ADR 0053's dated note).
- AI inside the admin: Reasoning (OpenAI-compatible services) and Speed (Fast, for both
  providers) in Settings → AI, off by default, with `PANNIER_AI_REASONING` and
  `PANNIER_AI_SPEED` locks (ADR 0053's note on reasoning and speed).

Not yet given a release:

- AI inside the admin, [ADR 0053](docs/adr/0053-ai-in-the-admin.md) phase 3: bulk work,
  which needs ADR 0050 phase 4 and a dated note on the ADR first.
- Starters, [ADR 0037](docs/adr/0037-starter-sites.md) phases 3 and 4: a demo image per
  starter, the Folio starter and presets.
- File uploads in forms when a site needs them
  ([ADR 0034](docs/adr/0034-forms-and-submissions.md) phase 4).
- Starters' browser and axe checks in CI, with screenshots as artefacts, and the
  reference app's seeders on the seed format (ADR 0037 phase 2).
- Writing a schema plan to a reviewed migration file
  ([ideas #18](docs/ideas.md#18-plans-written-to-migration-files)).
- Folders in the MCP media tools ([ADR 0044](docs/adr/0044-media-folders.md)).
- Signing in with OAuth for chat apps ([ADR 0039](docs/adr/0039-agent-tools.md) phase 2),
  after an outside security review.
- The rest of the webhooks ADR's Later ([ADR 0045](docs/adr/0045-webhooks.md)): a debounce
  per subscription, payload projections or a Slack-shaped format, static egress addresses,
  and an ML-DSA scheme if receivers ask.

## 0.3 (released 2026-12-18)

Background work and calendar sync ([ADR 0050](docs/adr/0050-applications.md) phase 4).

Done so far:

- Background work, part 1 ([docs/background.md](docs/background.md)): a job's and a
  workflow step's writes recorded as `job` and `workflow`; Laravel Go's queue tables, and its
  workflow tables for an application that lists workflows (`Config.Workflows`); Settings →
  Jobs with queued and failed jobs and processes, Retry and Cancel, under `@jobs`; the
  independent review's twelve findings fixed, the second review's (a retry's durable claim,
  the effective queue driver, every physical table name reserved) and the third's, which
  simplified Retry to two states, Retry and Dismiss (ADR 0050, phase 4 part 1 note).
- Calendar sync ([docs/calendar-sync.md](docs/calendar-sync.md)): iCal feeds per lane and
  per collection at private addresses, imported calendars as blocked ranges that
  `NoOverlap` refuses, the Calendar sync page and `@calendars`; Fernhallow House's room
  feeds on offer and sample import. The security review's 25 findings are fixed, and the
  gaps the first version left: deleting a lane, `pannier:reencrypt` and `pannier:doctor`
  for the imported addresses, Windows time zone names, and a calendar failing for a day reported
  and told once. A second review's 14 findings are fixed too (application rules and feeds,
  tokens in refusal logs, lane IDs' case, deletion during creation, incomplete
  migrations, misplaced events, and availability that could look free), and a third's
  eight (tokens in traces, readiness as a recorded migration, old redirect details, exact
  `BEGIN`/`END` lines, calendar sync taken out, the agenda's free lanes, unsent notices).
- The final release review's six findings fixed (ADR 0050, note of 2026-12-18): two of
  Laravel Go's tables given one name refused at start-up; every lane with a feed or
  calendar listed on Calendar sync, with a lane search past 300; the workflow tables checked
  as a set; a feed's role must read its dates and lane (404 once it cannot); the upgrade
  notes list every start-up refusal first; `pannier:seed --forget` removes a seed's imported
  calendars, and Fernhallow's README says to remove Moorland Stays first.

Moved to 0.4: Fernhallow's held bookings, deposit payment workflow, pre-arrival mail and
arrivals report (phase 4, part 3). They were built and reviewed three times, and the last
review still found the payment pattern unsafe to copy (a mail retry to an old address, a
revision race on PostgreSQL, refund states); the work is kept on the `payments-0.4` branch.

## 0.4 (released 2026-12-19)

Payments in Fernhallow House ([ADR 0050](docs/adr/0050-applications.md) phase 4, part 3,
moved from 0.3): held bookings, a deposit taken through a pretend provider, refunds,
pre-arrival mail and the arrivals report, made safe to copy for real money.

Done so far:

- Background work in Fernhallow House, part 3 ([docs/background.md](docs/background.md#a-worked-example-fernhallow-house)):
  bookings from the site are held while the guest pays the first night on a pretend
  provider's page; a `HoldBooking` workflow confirms the booking on the provider's webhook
  (a Laravel Go resume URL) or releases it after 30 minutes, and refunds a late payment;
  Refund deposit; the pre-arrival email at 09:00 two days ahead and the arrivals report at
  06:00 on the schedule; `make dev` runs the worker and the scheduler beside the server.
  After the release review: payments recorded once and settled under the booking's lock
  by the provider's time, one refund per payment, a sweep independent of the workflow, a
  signed webhook, a frozen quote, guest-bound expiring links, rechecked emails and local
  times. After the payments re-review: links, checkouts and payments bound to the
  booking's revision, refunds as recorded decisions, reconciliation of missed payments, the
  grace in either order, capacity checked on confirmation, stable email deliveries and
  capped new links. After the second re-review: kept emails checked against their
  recipient and the booking's revision before a retry, refunds counted only once done,
  refund records kept together on the payment and the booking, and core's store locking a
  record's row before a write reads it, so concurrent edits on PostgreSQL never share a
  revision.

- `pannier/payments` ([docs/payments.md](docs/payments.md), ADR 0050 note "pannier/payments
  built"): the general payment code moved from Fernhallow into Pannier, so upgrades reach
  it. `Config.Payments` takes a provider (six methods) and a declaration per payable
  collection, and brings the ledger (`pannier_payments`, `pannier_checkouts`), the hold's
  workflow, the webhook, the sweep and reconciliation; `payments/fakepay` is the pretend
  provider; `pannier.SendMailOnce` sends a kept email only to the address and basis it was
  made for. Fernhallow keeps its bookings, price, pages, emails and Refund deposit, and
  uses the package.
- The payments review of 2026-12-19, part A (ADR 0050 note "payments review fixes, part
  A"): only the site's payments (its mark, a recorded checkout) are acted on, unmatched ones
  kept for a person; the revision the payer was shown is kept through checkout and give-up;
  refunds looked up before made, terminal states kept; `RefundPayment` checked against the
  ledger; drafts and aliased fields refused; kept guest emails follow the money; a page's
  state is one snapshot; no test reaches outside.
- Part B (ADR 0050 note "payments review fixes, part B"): `SendMailOnce` claims a delivery
  before sending; one lock order in the store on PostgreSQL.
- The payments re-review of 2026-12-19 (ADR 0050 note "payments re-review fixes"):
  `RefundPayment` refuses payments the ledger never recorded (imports left out of 0.4);
  giving an email up wins over a replacement, with `MailDelivery.Check` at the claim; the
  mail claim starts when written; malformed amounts stay retryable and a paid page blocks
  another payment; `OpenCheckout` rechecks under its lock; refund logs follow the ledger.
  The Stripe adapter is out of the guide, replaced by what any adapter must do and a
  test-mode checklist; a full Stripe example follows once run against a Stripe test
  account.

- The payments recheck's four fixes (2026-12-19): Refund deposit never tells the house to
  refund another booking's payment at the provider; the booking's page waits while a payment
  page is known paid and its payment unrecorded; an amount longer than a record holds is
  refused; a refund reported without its ID is asked about again, and the guide's adapter
  rules say what a refund's ID, partial coverage, a final failure and a webhook must be.
- Fernhallow's generated Go types brought up to date, with a test that keeps them so, and
  a history test that no longer assumes the starter's module path (CI's starter check
  installs it as a new site).

Released as v0.4.0 on 2026-12-19. Left for later: a full Stripe example once it has run
against a Stripe test account, partial refunds, and payments that were imported.

## 0.7 (released 2026-12-26)

What 1.0 promises, deployment, and what building panniercms.com found (below), so that all of
it is settled before 1.0. On Laravel Go v0.6.0
([ADR 0001](docs/adr/0001-laravel-go-at-the-edges.md), note of 2026-12-26).

## 0.8 (planned)

Payment models, a second payment on one record, partial refunds and providers without a
list ([ADR 0050](docs/adr/0050-applications.md), note of 2026-12-20).
Beside them, a small trial: calling AI providers through Laravel Go's SDK
([ideas #44](docs/ideas.md#44-call-ai-providers-through-laravel-gos-sdk)), kept only if nothing
[ADR 0053](docs/adr/0053-ai-in-the-admin.md) promises is lost. Moved from 0.7 on 2026-12-24, so
that it is out sooner. After 0.8, each with an ADR
first: search by meaning ([#45](docs/ideas.md#45-search-by-meaning)) and an assistant that asks
before each change ([#46](docs/ideas.md#46-an-assistant-in-the-admin-that-asks-before-each-change)).

**What 1.0 promises** ([ADR 0056](docs/adr/0056-what-1-0-promises.md)) is built
(2026-12-23): the names 0.6 deprecated are gone; the engine (`store`, `audit`, `version`,
`mailer` and the generators) is under `internal/`, with what sites use of it named by small
public packages; `Pannier.Store()` is gone, and `Content` gained `Media`, `Versions` and
`Submit`; five names changed, the old ones working until 0.8; and `internal/publicapi` lists
every public name, so none changes by accident.

## 0.6 (released 2026-12-22)

Chosen by the owner on 2026-12-20 and 2026-12-21:

- **Finish splitting the root package** ([ADR 0054](docs/adr/0054-split-the-root-package.md)):
  steps 4 (seo), 5 (webhooks) and 6 (forms), each with the old names kept until 0.7, and the
  names deprecated in 0.5 removed (under Breaking).
- **File uploads in forms** ([ADR 0034](docs/adr/0034-forms-and-submissions.md) phase 4,
  the owner's decisions of 2026-12-20), built in `pannier/forms` after step 6.
- **Trailing slashes as a site option, and a log of missing pages**
  ([ADR 0033](docs/adr/0033-seo.md), note of 2026-12-20).
- **What rebuilding a real site found** (a villa site with bookings, in English and Greek):
  - a bug: expanding a path that only some blocks have is refused;
  - expand three relations deep;
  - a view's language for emails and jobs (`str`, `menu`, `form` without a request);
  - dates written in the reader's language (a view function over the admin's locale formats);
  - a helper for routes in a second language, and the request's locale;
  - alt text and captions per language on media items (ADR 0029 phase 3);
  - a seed of a site's own content (its own photographs, videos, links forward, a redirect
    to a record by handle, a calendar import without an address yet), and a shorter
    report of what a second seed kept;
  - `SEO.Image` as a path, `MaxItems` on many-to-many fields, `Update` on a single's query,
    and an `InvalidError` that names its field.

  Their public names are in
  [ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md), accepted on 2026-12-21.
  A view's language, dates and routes in a second language waited for Laravel Go's
  localization, released in v0.5.0 on 2026-12-22; the ADR's note of that day says what it
  changes.

Done so far:

- Step 4 of the root package split: seo
  ([ADR 0054](docs/adr/0054-split-the-root-package.md)). `pannier/seo`, beside the JSON-LD
  types and still standard library only, holds `Meta`, `SiteMeta`, `MetaTag`, `Page`,
  `Image`, `Alternate`, `OpenGraph`, `Twitter`, `Checks` and the ten `Check…` names. The
  root keeps the old names for one release (`deprecated_seo.go`, until 0.7) and its glue
  (`Content.SEOPage`, `Pannier.SiteSEO`, `SharePreset`, the head and the checks); generated
  Go types write `seo.Meta`, and `app/`, the starters, the tests and the guides use the new
  names.
- Step 5 of the root package split: webhooks
  ([ADR 0054](docs/adr/0054-split-the-root-package.md)). `pannier/webhooks`, beside the
  receivers' `pannier/webhook`, holds `Config`, `Declared`, `DeclaredSync`, `Webhook`,
  `Attempt`, `Message`, `MessageQuery`, `Input`, `Header`, `TestResult`, `PassResult`, the
  events `Failed` and `Disabled`, `Events`, `Families`, `RotationOverlaps`, the two tasks'
  names and the limits. The root keeps the old names for one release
  (`deprecated_webhooks.go`, until 0.7) and the delivery (`WebhookService`,
  `DeliverWebhooks`, `SyncDeclaredWebhooks`, `PruneWebhooks`); `Config.Webhooks` takes a
  `webhooks.Config`, and the tests and the guides use the new names.
- The four small fixes of [ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md):
  `expand` follows a path through every block type that has it, and three relations deep;
  `MinItems` and `MaxItems` on many-to-many fields (API, OpenAPI and the admin's picker);
  `SingleQuery.Update`; and an `InvalidError` whose text names its first field.
- Step 6 of the root package split: forms
  ([ADR 0054](docs/adr/0054-split-the-root-package.md)). What `pannier/forms` held
  (definitions, blocks, checks, messages) moved to `internal/forms`, which the store and the
  admin import; `pannier/forms` now holds `Collection`, `CollectionOption`, `Localized`,
  `Config`, `RateLimits`, `Form`, `Control`, `CaptchaProvider`, `Turnstile`, `HCaptcha`,
  `ReCAPTCHA`, `CaptchaError`, the three verify URLs, the emails' data, `PersonExport`,
  `PersonSubmission`, `DefaultPath`, `DefaultMaxBody` and `PruneTask`, beside aliases of the
  names sites used (`Definition`, `Check`, `Messages`, `DefaultMessages`, `Name`, the message
  keys). The root keeps the old names for one release (`deprecated_forms.go`, until 0.7)
  and what runs forms (`FormsService`, `SendSubmissionMail`, `PruneSubmissions`);
  `Config.Forms` takes a `forms.Config`, and `app/`, the starters, the tests and the guides
  use the new names.
- The names deprecated in 0.5 removed from the root: menus, redirects, site strings,
  calendars and agents (27). A site on 0.4 goes through v0.5.1, where `go fix` rewrites
  them ([docs/upgrading.md](docs/upgrading.md#moved-names)).
- Trailing slashes as a site option ([ADR 0033](docs/adr/0033-seo.md), note of
  2026-12-20, section 1): `Site.TrailingSlash`, one function (`pagePath`) for every
  address Pannier writes for a page, a `301` from the other form in both modes for HTML
  pages that answer `200`, redirect targets in the site's form, Pannier's own `route` and
  `url` view functions while it is on, a route `Path` ending in `/` refused, and a
  `pannier:doctor` line. `Content.PagePath` gives links written in Go the site's form; the
  starters use it.
- File uploads in forms, part 1 of 2: the server
  ([ADR 0034](docs/adr/0034-forms-and-submissions.md), phase 4, steps 1–4). The `file`
  block; files judged from their bytes against the allow-list, DOCX and ODT by their ZIP
  directory alone; written to the private forms disk only once they pass, and deleted with
  their submission; the routes' per-form limits and rate limits before the body is read;
  the daily budget; the two download routes with `submission.file_downloaded`;
  `Event.Files`, `Forms().OpenFile`, the sweep in `pannier:forms prune`, and doctor.
- File uploads in forms, part 2 of 2 (phase 4, steps 5–8). The admin's pane lists a
  submission's files with Download links under a warning, the table's column, exports and
  Find a person give names and sizes; `pannier::form` draws the file input, asks for a
  file again after an error, and checks sizes with a small script; emails and webhooks
  carry names, types and sizes; backups are format 2 with the forms' files and
  `--no-form-files`; the ClamAV recipe and its hook, and a Job application form, in the
  reference app.
- The log of missing pages ([ADR 0033](docs/adr/0033-seo.md), note of 2026-12-20,
  section 2): `pannier_missing_pages`, counted in memory by the redirects middleware and
  written by a tick once a minute (and on shutdown), the limits on new paths, the cap and the
  daily prune (`MissingPagesPruneTask`), the deletes when a rule, a move or a publish takes a
  path, the **Missing pages** page of the redirects with **Create redirect**, **Ignore** and
  **Remove**, `missing_pages.removed` in the audit log, `Site.NoMissingPages` and a
  `pannier:doctor` line. Left out of backups.
- A seed of a site's own content ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md),
  section 4): `Seed.Own` (any licence, not demo content for `pannier:doctor`, "Fernhallow
  content" in History, its calendars kept by `--forget`); media of the library's types,
  videos too, checked as uploads and read as streams; references to later entries in a
  second pass; a redirect's `to_record` by handle; a calendar import without an address,
  never fetched, with **No address yet** and **Give its address** on Calendar sync and a
  doctor line; kept and deleted records summed per collection, `pannier:seed -v` for each.
  The starters' seeds load the same records, versions and checksums.
- `SEO.Image` as a path ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md),
  section 5): `SEO: &schema.SEO{Image: "photo.image"}`, one relation and a media field of
  its target, checked at start-up; `_seo` and the sitemap read the targets as the site does,
  in one more query per list or file; the editor's hint says "From Photo → Image". A first
  page of a list that holds every record needs no count query.
- Alt text and captions per language ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md),
  section 6, ADR 0029 phase 3): `Media.Caption`; `pannier_media_locales` for the locales
  other than the default, read with each locale's chain and one more query per list;
  `?locale=` on the media API; versions per locale; the planner's delete and swap steps;
  the file dialog's language switcher, fallbacks and **Copy from …**; search, links, rich
  text images, `_seo`, the alt text check, AI alt text, the agents' tools, backups and
  seeds follow. The starters' seeds load the same records and checksums.
- Laravel Go v0.5.0 ([ADR 0001](docs/adr/0001-laravel-go-at-the-edges.md), note of 2026-12-22):
  emails take the context, and per-address limits count an IPv6 network as one client.
- The current language, dates and routes in a second language
  ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md), sections 1 to 3, as its
  note of 2026-12-22 changed them): Laravel Go's `lang.Locale` set for a page of the site
  from its address by global middleware, read by `str`, `menu`, `form`, `Content.String`
  and `Content.Menu`, and `pannier.LocaleOf`; a form's confirmation in the submission's
  language; `i18n.FormatDate`, its seven styles and `{{localdate}}` from
  `i18n/formats.json` (Node's Intl, 34 tags, checked against Intl for every day of two
  years); `LocalizedRoutes`, `RouteName` and `{{localroute}}`. The reference app and the
  Journal and Studio starters use them and drop their month tables and per-locale route
  loops, every address answering as before.
- Two independent reviews of what is new since 0.5.1 (2026-12-22): security (a download that
  left no record, a scanner's timeout, a slow list check) and the upgrade itself, on four
  real sites (a server now waits for its migrations, `migrated.go`; the guide corrected).

## 0.5 (released 2026-12-20)

The first three steps of splitting the root package, and creating a record from a timeline's
free days. Chosen by the owner on 2026-12-20:

- **Split the root package**, the first steps of the item under Before 1.0
  ([ADR 0054](docs/adr/0054-split-the-root-package.md), accepted 2026-12-20): steps 1–3
  (menus; redirects and site strings; calendars and agents), each with the old names kept
  for one release and rewritten by `go fix -inline`.
- **Creating a record from an empty timeline cell**
  ([ideas #41](docs/ideas.md#41-create-a-record-from-an-empty-timeline-cell)): mock-ups
  first, then the collection's normal New form with the lane and dates filled in.

Done so far:

- Step 1 of the root package split: menus. `pannier/menus` holds `Collection`, `Option`,
  `Localized`, `Name`, `Key`, `Item` and `Link`; the root keeps the old names for one
  release (`deprecated_menus.go`, rewritten by `go fix -inline`), generated Go types write
  `menus.Item`, and `app/`, the starters, the tests and the guides use the new names. The
  measuring programs are in `scripts/rootsplit/`.
- Step 2: redirects and site strings. `pannier/redirects` holds `Collection`, `Name`,
  `DefaultMaxRegex` and `WithoutAuto`; `pannier/sitestrings` holds `Collection`, `String`,
  `Entry`, `Long` and `Name`. The root keeps the old names for one release
  (`deprecated_redirects.go`, `deprecated_strings.go`) and its glue (`RecordMoved`, serving,
  `Content.String`); `app/`, the starters, the tests and the guides use the new names.
- Step 3: calendars and agents. `pannier/calendars` holds `Block`, `FeedPath` and
  `FetchTask`; `pannier/agents` holds `Config` (`Config.Agents` is now `*agents.Config`),
  `DefaultPath` and the limits' defaults. The root keeps the old names for one release
  (`deprecated_calendars.go`, `deprecated_agents.go`) and its glue (`CalendarBlocks`,
  `FetchCalendars`, `ServeStdio`, the tools). With it the 0.5 part of the split is done;
  steps 4 to 6 (seo, webhooks, forms) follow in a later release.
- Creating from a timeline's free days, option B of the mock-ups ("choose, then confirm"):
  the grid for the keyboard, the prompt, a bar's card, the agenda's New button, dates and
  date-times in `prefill[…]` with the **Filled in** mark, and refusals that write their
  dates in the person's locale ([docs/applications.md](docs/applications.md#views)).

Released as v0.5.0 on 2026-12-20. The old names stay as deprecated aliases until 0.6, which
removes them; steps 4 to 6 of the split (seo, webhooks, forms) are left for later.

## Before 1.0

After 1.0 a minor release never breaks a site's code, so what changes import paths or the
public API's shape happens before it, a little at a time, each step under Breaking.

- **Split the root package.** `github.com/panniercms/pannier` holds 55 files and 165
  exported names: forms, SEO, menus, redirects, calendars, mail, webhooks and the rest
  beside the core. Features move into packages of their own (`pannier/forms`,
  `pannier/seo`, …) so each one's API and guide stand apart and the root keeps only what
  every application uses (`Config`, `Content`, the hooks). Each move needs an ADR note
  listing the names it changes, and the starters and `app/` move with it.

**Getting ready for 1.0**, chosen by the owner on 2026-12-22 as what comes next. 1.0 itself
waits for Laravel Go's (ADR 0017). In this order:

1. **First impression**: the README brought up to date, with screenshots; the GitHub page.
2. **panniercms.com**, built with Pannier: a home page, the guides with search, read from this
   repository, and a first site in 15 minutes. Mock-ups first.
3. **A live demo**: Fernhallow House with an admin anyone may click through, set back to its
   seed every hour.
4. **A stable base**: every exported name, the REST API, commands and tables reviewed for what
   1.0 promises; what should not be is hidden or renamed in 0.7, under Breaking.
5. **Deployment**: a published Docker image and guides tried on a few hosts. Done so far
   (2026-12-24): every starter has a `Dockerfile` and `TRUSTED_PROXIES`, tried by
   `scripts/check-image.sh` in CI, and [docs/deploy.md](docs/deploy.md) covers a server of
   one's own and Coolify, tried there for real. An image to try Pannier with, without Go
   (`docker/try`, `make try-image`), is built and tried in CI, and published with each release
   since 0.7.0 (`ghcr.io/panniercms/pannier`)
   ([ADR 0057](docs/adr/0057-how-a-site-goes-online.md)).
6. **Telling people**: a launch post, for the owner to publish.

**What building panniercms.com found** in 0.6.0. What breaks nothing is fixed for 0.6.1: the
port checked before `make dev` sets up, the audit log line's length, a sitemap file of the
site's own, media files' `Cache-Control`, icon names that are nearly right, a warning when no
proxy is trusted, History's missing numbers, and the guides' mistakes. For 0.7, as each
changes the API or what a site sees:

- ~~Every visitor gets a session cookie, with no way for a site to turn it off~~ (done
  2026-12-24: [ADR 0058](docs/adr/0058-cookies-and-pages-that-are-not-records.md)).
- ~~Pages that are not records cannot be in the sitemap or `llms.txt`~~ (done 2026-12-24:
  `Site.Pages`, the same ADR).
- ~~A menu entry to a path comes out as a full address, and is never active for pages under
  it~~ (done 2026-12-24: [ADR 0040](docs/adr/0040-site-structure.md), note of that day).
- ~~A sitemap opened in a browser is unreadable~~ (done 2026-12-24: `/sitemaps/style.css`).
- An application's own `/llms.txt` or `/sitemap.xml` as a bare route stops the start (the
  guide says to use a web route); compression, which is Laravel Go's to do.

Done so far:

- Fernhallow House, for the live demo: a new design, its pages made of sections an editor
  adds and orders, in English, French and German, with bookings and emails in the guest's
  language. It found two faults in `pannier:seed`, both fixed: a second run rewrote records
  in several languages, and `--fresh` kept records an earlier one linked to.
- The live demo is online at demo.panniercms.com (2026-12-23), starting afresh every hour:
  github.com/panniercms/demo.
- History gives every version a row of its own, with Live and Draft marks (ADR 0024, note of
  2026-12-23): the owner twice read a publish shown inside its save as a missing version.
- panniercms.com is live (2026-12-23), built with Pannier: github.com/panniercms/website.
- A tutorial, `docs/first-site.md`, followed step by step from an empty directory.
- First impression: the README rewritten and checked by doing what it says, with
  screenshots (`docs/images/`), its long guides moved to `docs/collections.md` and
  `docs/application.md`, and the GitHub page's topics.
- An upgrading guide ([docs/upgrading.md](docs/upgrading.md)): what `go get` changes and
  what it never touches, the steps from build to deploy, rolling back, a starter's copy,
  v2's import path, and patching Pannier with `replace`.

## Later

GraphQL, SSO, per-locale publishing (localisation phase 3, ADR 0029), live
collaborative editing, dragging blocks inside the preview and shared experiments
(ADR 0032 phase 5), multi-tenancy, custom field kinds and admin extensions (see ADR 0016).
These are out of scope until the core is stable. Each will start with an ADR.

## Never

An enterprise edition, paid features or a licence change.
