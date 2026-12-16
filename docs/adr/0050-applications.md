# 50. Pannier for applications, not only sites

Status: Accepted, 2026-12-14 (see the note at the end). Builds on the library-first design ([ADR 0002](0002-library-first-with-a-reference-app.md)),
the extension points ([ADR 0016](0016-extension-points.md)), drafts
([ADR 0024](0024-drafts-and-publishing.md)), the local API and hooks
([ADR 0030](0030-local-api-and-hooks.md)), forms and submissions
([ADR 0034](0034-forms-and-submissions.md)), mail ([ADR 0035](0035-mail-settings-and-delivery.md)),
starters ([ADR 0037](0037-starter-sites.md)), accounts ([ADR 0038](0038-accounts.md)), field and
record permissions ([ADR 0043](0043-field-and-record-permissions.md)), webhooks
([ADR 0045](0045-webhooks.md)), the dashboard ([ADR 0047](0047-dashboard.md)) and field indexes
([ADR 0048](0048-field-indexes.md)). Takes up ADR 0016's "Admin extensions" and the roadmap's
"custom field kinds and admin extensions" under Later, for the part of them an application
needs first.

## Context

Pannier is described, and so far built, as a content platform for websites: articles, pages,
menus, SEO, previews, a publish button. The owner wants it not to feel like a CMS only for
websites. Umbraco is the example: hotels in England run their own booking engines on it,
because the editors already know the back office and the developers already know the
framework.

Pannier is closer to that than its documentation suggests. An application imports it, defines
collections in Go, and reads and writes through the local API (`cms.System`, `cms.As`,
`cms.Viewer`) with the same permissions, validation and history as the admin. It has hooks in
the write's transaction, events and webhooks, roles with field and own-record rules, forms with
private submissions, mail with a log, and dashboard widgets drawn from Go. What it lacks is
the part of an application that is not content. This record checks the gaps the main session
listed against the code on 2026-12-14, refines them, and proposes how to close them in phases,
with a small English guesthouse as the starter that proves each phase.

### What exists today

Found in the code and in Laravel Go v0.3.0 on 2026-12-14:

- **Collections are already lighter than "content".** `Drafts` is opt-in
  (`schema.Collection.Drafts`), as are `SEO`, `Tree` and `Single`. A collection without drafts
  has one table and publishes every save. Reviews, releases and schedules are only offered where
  drafts are.
- **Every write appends a full version.** The store's write path is permission → validate →
  `BeforeWrite` → database checks → write → `version.Append` (a full snapshot) →
  `BeforeCommit`, in one transaction (docs/hooks.md). History, restore, `?version=`, compare and
  Activity read those snapshots. There is no way to turn this off per collection. The two
  existing exceptions are Pannier's own tables: `pannier_audit`, and form submissions, which
  ADR 0034 keeps out of collections on purpose (an editor sets their shape, and personal data
  must be deletable while versions are never pruned).
- **Hooks can enforce rules, but not race-free across rows by themselves.** A `BeforeWrite`
  hook can query other bookings and refuse an overlap. On PostgreSQL two such writes can both
  pass the check and both commit. Laravel Go has `LockForUpdate` (`db/query.go`; a no-op on
  SQLite, which serialises writers), and Pannier uses it in releases, so a hook could lock the
  room's row first. Nothing tells an application to, and nothing tests it.
- **The admin draws only Pannier's pages.** Collections get a table and an editor; Home gets
  widgets from Go (ADR 0047 phase 2: `pannier.Widget` with `Load` returning one of four views the
  admin draws, no application JavaScript). There are no record actions, no tool pages and no
  view other than the table (and the tree, ADR 0040). ADR 0016 plans "tools, document actions and
  field inputs, shipped as an ES module".
- **Accounts are staff accounts.** `accounts.User` signs in through `auth.Session[accounts.User]`
  in the admin's middleware, with invites, reset links, passkeys, two-step sign-in,
  deactivation and sign-out everywhere (ADR 0038). Every user has a role and may open the admin.
  Laravel Go v0.3.0 allows several user types (`Options.Users` is keyed by type), but a session
  holds one signed-in user (`session.UserIDKey`) and one remember cookie (`remember_web`), so a
  second user type for guests would share, and fight over, the same session slot.
- **Background work is Laravel Go's, and it is complete.** v0.3.0 has queues and jobs (with
  retries, chains, batches, debounced jobs), the scheduler (`Options.Schedule`, and
  `app.Schedule` from a package, which Pannier already uses for publishing and pruning) and
  **durable workflows** (`go.laravel.com/workflow`: steps run once, `run.Sleep` for days,
  waits resumed by a webhook URL, on the existing queue workers). Jobs and tasks already reach
  Pannier with `pannier.From(ctx)` and write as `cms.System("Nightly report")`. What is missing is
  small: audit records jobs as `local`, not as a job; nobody can see a failed job without the
  logs (ideas #34); and Laravel Go's workflow tables, like its cache tables before
  (ADR 0001, note of 2026-12-09), are the application's to create.

### What others do

- **Umbraco** (from what I know; no web search): content and "members" are separate; members
  sign in to the site, never the back office. Bookings are usually custom database tables with
  a custom back-office section (a dashboard or a "tree" written as an Angular, now Lit, package).
- **Payload**: any collection can turn versions off; `auth: true` on any collection makes it
  an account type, so customers are a collection; custom admin views and buttons are React
  components in the config.
- **Directus** and **Strapi**: every table is a collection; revisions can be kept or not;
  "flows" and custom endpoints; app-like modules as extensions.
- **Filament** (Laravel): resources, record actions with forms and confirmation, custom pages
  and a calendar plugin, all from PHP. Closest in spirit to Pannier's "described in Go, drawn
  by the admin".

## Decision

Pannier supports applications in the same way it supports sites: the application writes Go;
Pannier gives it storage, permissions, history, the admin and the API for it. It does not
become a booking, shop or payment product. Six changes, each small on its own, in the order
of the phases below.

### 1. Data collections: records that are not content

A collection may say it holds **data**:

```go
var Bookings = &schema.Collection{
	Name:       "bookings",
	Kind:       schema.Data,          // not content: see below
	History:    schema.ChangesOnly,   // the default for Data; or schema.FullHistory
	Retain:     schema.Retain{After: 6 * 365 * 24 * time.Hour, From: "check_out"},
	Icon:       "calendar-days",
	TitleField: "reference",
	Fields: []*schema.Field{
		schema.Sequence("reference", "BK-{yyyy}-{n:4}"), // section below
		schema.Relation("room", "rooms", schema.Required),
		schema.Date("check_in", schema.Required, schema.Indexed),
		schema.Date("check_out", schema.Required, schema.Indexed),
		schema.Integer("guests", schema.Required),
		schema.Select("status", []string{"held", "confirmed", "checked_in", "checked_out", "cancelled"}),
		schema.Text("guest_name", schema.Required),
		schema.Email("guest_email", schema.Required, schema.Private),
		schema.Decimal("total", 2), // filled by a Check from the rates
		schema.Text("payment_ref", schema.Private),
		schema.DateTime("hold_expires_at"),
	},
	Rules: []schema.Rule{
		schema.NoOverlap("room", "check_in", "check_out",
			schema.Unless("status", schema.In, "cancelled")),
	},
}
```

**What `Kind: schema.Data` changes.** It is a statement of intent the boot check enforces, so
an application cannot half-mix the two:

- Refused with it: `Drafts`, `SEO`, `SiteSEO`, `Tree`, `Single`, review workflows, releases,
  publish schedules, live preview, comments. None of them means anything for a booking.
- The admin files it under its group (bookings under "Bookings", not "Content"), shows no
  publish button and no status pill, and its records open in the editor with the actions of
  section 3.
- The REST API, the local API, OpenAPI, TypeScript types, webhooks, field rules and own grants
  work as for any collection. A data collection is still a collection: one table per
  collection (ADR 0004), planned and migrated by `pannier:migrate`.

**History, and the "every write appends a version" rule.** `History` has two values:

- `schema.FullHistory`, as today: a snapshot per write; restore, compare and `?version=`.
- `schema.ChangesOnly`, the default for data: `version.Append` still runs in the write's
  transaction, so every write still has its number, actor, time, operation, changeset and the
  **names** of the changed fields, and Activity, "Last changed by", webhooks' changesets and
  audit export keep working. The snapshot is `nil`. Restore, compare and reading a version are
  not offered for it, and say why.

So the write path in AGENTS.md is kept for data collections too, with nothing skipped; what is
smaller is the version row. This is not a third exception like the audit log and submissions.
A `schema.NoHistory` value is deliberately not proposed: a booking whose status changed with
nothing recording who changed it is the thing a guesthouse owner asks about when a guest
complains (question 2).

`ChangesOnly` also answers volume. A guesthouse writes a few hundred bookings a year; a small
hotel group or a shop writes hundreds a day, each edited several times. Full snapshots of
rows that hold personal data, kept for ever, are the wrong default for that.

**Retention.** `Retain` deletes records some time after a date field (or `_created_at`), with
their version rows' field names kept and the actor kept, through the scheduler Pannier already
runs, recorded as one `record.pruned` audit event per run, as submissions are pruned
(ADR 0034, section 7). Erasing one guest's data on request is `Delete` with
`store.DeleteOptions{Erase: true}`, which also removes their name from the version rows that
named the record. Snapshots never hold the values in the first place.

**Rules in the transaction.** `Rules` runs in the database checks step, after `BeforeWrite`,
in the write's transaction, on create, update and restore, for every caller:

- `schema.NoOverlap(group, start, end, conditions...)`: no two records with the same `group`
  value (a relation or scalar) have overlapping `[start, end)` ranges, ignoring records the
  conditions exclude. Pannier first locks the group's row (the room) with `LockForUpdate`, then
  queries for an overlap through the index ADR 0048 gives the date fields. On PostgreSQL the
  lock serialises two bookings of the same room; on SQLite writers are serialised already. The
  refusal is a field error on `check_in` ("Room 3 is booked from 12 to 15 May: BK-0142"),
  shown in the admin like any other.
- `schema.Check(name, func(ctx context.Context, r schema.Row) error)`: any other rule in Go,
  run at the same point, given a context whose queries join the transaction. It is a
  `BeforeWrite` hook in a better place: after the database checks it can rely on, declared on
  the collection rather than in `Config.Hooks`, and listed by `pannier:doctor`.

A PostgreSQL exclusion constraint (`EXCLUDE USING gist`) was considered: it is the strongest
guarantee, but needs the `btree_gist` extension, has no SQLite equivalent, and its error does
not say which booking is in the way (alternatives, below).

**Reference numbers.** `schema.Sequence("reference", "BK-{yyyy}-{n:4}")` fills a read-only
field from a counter row locked in the write's transaction, per collection and, with `{yyyy}`,
per year. Guests, staff and payment providers quote references, not UUIDs. Small, and useful
to orders and invoices too (question 5).

### 2. Public writes from the site

A booking is made by a visitor, not a staff member. The application's own handler writes it:

```go
func book(r *web.Request) *web.Response {
	in, errs := validateBooking(r) // the app's own form, or a Laravel Go validator
	if errs != nil {
		return inertia.Back(r).WithErrors(errs)
	}
	rec, err := pannier.From(r).System("Booking page").Collection("bookings").
		Create(r, map[string]any{ /* … */ "status": "held"},
			store.CreateOptions{IdempotencyKey: in.Key, Owner: guestOf(r)})
	// a field error from NoOverlap comes back as *store.InvalidError
	…
}
```

This already works today except for two options, which this record adds to
`store.CreateOptions`: **`IdempotencyKey`** (a second submit of the same form returns the first
record instead of a second booking; stored in a small `pannier_idempotency` table with an
expiry, as submissions keep theirs) and **`Owner`** on a `System` write (ADR 0043 lets only
`As` set it today). Rate limits are the application's, with Laravel Go's `rate` package, as the
starters' contact forms do.

Forms (ADR 0034) are not used for bookings: a submission is free-shaped and lives outside
collections, while a booking must be a record other records point at, with rules.

### 3. Record actions, described in Go

```go
pannier.Action{
	ID:         "guesthouse.check-in",
	Collection: "bookings",
	Label:      "Check in",
	Icon:       "log-in",
	Tone:       pannier.ActionPrimary,
	// Shown and allowed only when this returns true; the reader is c's principal.
	When: func(ctx context.Context, c *pannier.Content, rec store.Record) bool {
		return rec["status"] == "confirmed" && c.Can(ctx, access.Update, "bookings")
	},
	Confirm: "Check {guest_name} in to {room.name}?",
	Fields:  []*schema.Field{schema.LongText("arrival_note")}, // an optional small form
	Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
		_, err := c.Collection("bookings").Update(ctx, rec["id"].(string),
			map[string]any{"status": "checked_in"})
		return pannier.ActionResult{Message: "Checked in"}, err
	},
}
```

- Listed in `pannier.Config.Actions`. The admin draws them as buttons in the editor's header
  (primary first, the rest in a menu), in the table's row menu and for a selection (when
  `Bulk` is set), with the confirmation and form in its own dialog. No application JavaScript,
  as with widgets.
- `Run` gets `c` acting **as the person who clicked** (`cms.As`), so every write it makes goes
  through the store's whole path: permission, validation, rules, write, `version.Append`, in one
  transaction that Pannier opens around `Run`. An action whose writes are refused fails whole.
  An action that must write as the system says so (`c.System("Check-in")`), and the version
  still names the person through the changeset's origin.
- Each run is an audit event (`action.run`, with the action, record and result), and the
  changeset's origin is `Via: "action"`. Actions are an `@actions/<id>` subject in roles, so an
  administrator can take "Cancel booking" away from the front desk without code.
- Labels, confirmations and messages go through the application's translation files
  (`_action.<ID>.label`), as widgets' titles do (ADR 0047).

This is the "document actions" of ADR 0016, done the way ADR 0047 did widgets: described on
the server, drawn by the admin.

### 4. Views of a collection beyond the table

A collection may offer other views of the same records, same filters, same permissions:

```go
Views: []schema.View{
	schema.Timeline("check_in", "check_out", schema.Lanes("room"),
		schema.BarText("{guest_name} · {guests}"), schema.ToneBy("status")),
	schema.Board("status"), // later
},
```

- **Timeline** is the bookings calendar: lanes (rooms) down the side, days across, a bar per
  record from start to end. It reads a date range through the ordinary list query
  (`filter[check_in][lt]=…&filter[check_out][gt]=…`), so field rules, own grants and
  `RecordAuthorizer` apply unchanged and nothing new is exposed. Dragging a bar to another day or
  lane is an ordinary update, refused by `NoOverlap` like any other; the same move is a
  keyboard command (focus a bar, Alt with arrows, announced as the dashboard's moves are) and a
  form in the record, so it is never drag-only. On a phone it becomes an agenda: one day, a row
  per room.
- **Board** (columns by a select field) and **Calendar** (a month grid by one date) follow if
  the starter or an issue asks for them.
- The table stays the default; the view is a switch in the collection's header and part of the
  address, so it can be bookmarked and, with ideas #24, saved.

Tool pages, the third piece of ADR 0016's admin extensions, start the same way: a
`pannier.Tool` whose `Load` returns the views the admin already draws (figures, lists, links,
text, a table) at its own address in the navigation. An ES-module escape hatch for screens
Pannier cannot describe (ADR 0016's plan) stays Later, with its own ADR, after these show what
it must be able to do.

### 5. Members: people who sign in to the site, not the admin

Guests sign in to see and change their bookings. They are **members**: rows of
`pannier_users` with `kind = member`, not a second user type.

- **Why not a second user type.** Laravel Go v0.3.0 keeps one signed-in user and one remember
  cookie per session, so a `Guest` type next to `accounts.User` would sign a member who opens
  the admin out of the site and the other way round, and would need its own copy of invites,
  reset links, passkeys, two-step, deactivation and sign-out everywhere. As a kind of user,
  members get all of ADR 0038 for free.
- **Never the admin.** The admin's middleware refuses a member as it refuses a deactivated user:
  no admin page, no admin API route, no tokens, no agent tools. Members have a role like
  everyone else (a "Guest" role the starter seeds), and the roles screen marks member roles; a
  member role may not hold `@users`, `@roles`, `*` or any `@` subject, checked on save.
- **Own records.** ADR 0043's own grants already do the rest: the Guest role has `read:own` and
  `update:own` on bookings with field rules making everything but `guest_name` and
  `arrival_note` read-only, and the site reads with `cms.Viewer(r)`. A member sees their
  bookings, and an attempt to read another's is a 404, with no application code.
- **Signing up and in** are site pages the application owns; Pannier gives the handlers and
  the mail behind them (`accounts.RegisterMember`, the existing sign-in, reset and passkey
  endpoints on the site's routes), and an opt-in `pannier.Config.Members` to turn the kind on.
  A booking made before signing up is attached to the member who verifies the same address.
- **In the admin**, members are their own page under Settings, beside Users, and never counted
  in seats, Presence or "Top contributors". Deactivating and erasing a member works as for
  users, with erasure also clearing `_owner` on their records (ADR 0043's transfer).

### 6. Background work: Laravel Go's, made visible

No new mechanism. The guide and the starter show the three tools Laravel Go already has, and
Pannier adds what makes them fit:

- **Jobs** for one-off work (the confirmation mail, from a queued listener on
  `pannier.Changed`).
- **Schedules** for clock work (`Options.Schedule`: the nightly arrivals report at 06:00, the
  monthly occupancy figures).
- **Workflows** for processes over time (a held booking: wait for the payment webhook or 30
  minutes, whichever comes first, then confirm or release). Durable across deploys, on the
  same workers.

What Pannier adds: an audit origin `Via: "job"` (and `"workflow"`) set by a small job middleware
and a workflow helper, so Activity says "Release unpaid holds (job)" rather than "Pannier";
Laravel Go's workflow tables in a Pannier system migration, created only when the application
lists workflows, as the cache tables are; and the Jobs tool of ideas #34 under Settings
(queued, failed and recent jobs and workflow runs, with Retry and Cancel, under a `@jobs`
subject not covered by `*`).

### Payments stay the application's

Pannier does not take payments, store card data or ship a payment provider. The guide and
the starter show the pattern:

1. The booking is created `held` with `hold_expires_at`; `NoOverlap` already counts holds, so
   two guests cannot pay for the same room.
2. The application creates a checkout session with its provider (its own dependency) and
   starts a `HoldBooking` workflow whose wait is resumed by the provider's webhook URL
   (Laravel Go's "Resume URLs").
3. On payment, the workflow updates the booking to `confirmed` with `payment_ref`, as
   `cms.System("Payments")`; the confirmation mail follows from the change. On timeout it sets
   `cancelled` and the room is free again.
4. Refunds are a record action ("Refund deposit") whose `Run` calls the provider, then writes.

Only the provider's reference and amounts are stored, in private fields. The starter uses a
fake provider (a "Pay" page that succeeds or fails), so it runs with no account anywhere.

### What this changes elsewhere

- **Core packages**: `schema` gets `Kind`, `History`, `Retain`, `Rules`, `Sequence` and
  `Views`; `store` runs rules in its database checks step and honours `History`; `version`
  accepts a nil snapshot; `access` gets the member kind and `@actions/<id>`. None of them
  imports the HTTP layer. Actions, tools and members' site handlers live in `pannier` and
  `internal/adminui`.
- **Storage**: `pannier_users.kind` (default `staff`); `pannier_idempotency`; `pannier_sequences`;
  Laravel Go's workflow tables when used. No change to existing collection tables or version
  rows; `ChangesOnly` only writes smaller new ones.
- **Public API** (ADR 0017): every name above is a promise once released. Phases ship them in
  order, each behind an ADR note.

## The starter: Fernhallow House

A third starter beside the Journal and Studio (ADR 0037): **Fernhallow House**, a made-up
six-room guesthouse in a made-up Devon village, Combe Ashley. English only. It is the proving
ground: each phase below is done when the starter uses it for something real, and its
Playwright and axe checks cover it. Mock-ups: `admin-calendar.html` (the admin's bookings
calendar and a booking with its actions) and `booking.html` (the public booking flow), made
for this record.

- **Collections.** Content: `rooms` (name, slug, description, photos, sleeps, nightly price,
  features; drafts and SEO, since rooms are pages), `pages`, `settings`. Data: `bookings`
  (above), `closures` (a room out of use for some dates, also under `NoOverlap` with bookings
  through a shared group rule), `rates` (seasonal prices).
- **The public site.** Home, rooms, a room's page, and the booking flow: dates and guests,
  then available rooms with the price for the stay, then the guest's details, then a held
  booking and its payment (fake), then the confirmation with the reference. "Your bookings"
  for members.
- **The admin.** A Bookings group with Bookings (timeline by room as the default view,
  the table one click away), Rooms, Rates and Closures; actions Confirm, Check in, Check out,
  Cancel, Resend confirmation; a dashboard widget "Arriving today"; roles Owner, Front desk
  (no Rates, no Cancel after check-in, guest email read-only) and Guest (member).
- **Background.** Confirmation and pre-arrival mail (two days before, at 09:00), holds released
  after 30 minutes, the arrivals report by mail at 06:00.

## Phases

Each phase is shippable alone, ends with the starter using it, and runs the full checks.
Costs as in docs/ideas.md (S = days, M = 1–2 weeks, L = more).

| Phase | Builds | Proves in Fernhallow House | Cost |
| --- | --- | --- | --- |
| 1 | `Kind: Data`, `History: ChangesOnly`, `Rules` with `NoOverlap` and `Check`, `Sequence`, `CreateOptions.IdempotencyKey` and `Owner` | Rooms, bookings and the booking flow on the site with the confirmation mail as a queued listener; no admin changes beyond the table | M |
| 2 | Record actions (`pannier.Action`, `@actions/<id>`, audit, bulk) | Confirm, Check in, Check out, Cancel, Resend | M |
| 3 | The Timeline view; keyboard moves; agenda on phones | The bookings calendar as the default view | M–L |
| 4 | Background: `Via: job` and `workflow`, the workflow tables, the Jobs tool (ideas #34); the payment guide; calendar sync: iCal feeds out and in (note of 2026-12-15) | Holds released by a workflow, the fake provider, the arrivals report; a private iCal feed per room, and dates booked elsewhere (an Airbnb or Booking.com calendar) blocking the room | M–L |
| 5 | Members (`kind`, the admin refusing them, site handlers, member roles, attaching earlier bookings) | "Your bookings" on the site | M–L |
| 6 | `Retain` and erasure for data collections; tool pages (`pannier.Tool`) | Bookings deleted six years after check-out; an Occupancy tool page | M |

Tests in each phase, on SQLite and PostgreSQL: two concurrent bookings of the same room on
PostgreSQL, exactly one committed and the other a field error; a `ChangesOnly` write's version
row with field names and no snapshot, restore refused with its reason; an action refused by a
field rule rolling back whole; a timeline read returning exactly the list query's records for
a role with own grants; a member refused by every admin route and token endpoint, and a
member role holding `@users` refused on save; idempotent creates returning the first record.

## Alternatives considered

- **Tables outside Pannier.** The application uses Laravel Go's `db` and `model` for bookings
  and Pannier for content only. Works today, and is what Umbraco sites often do. But bookings
  then have no admin, no permissions, no history, no API, no webhooks, and the staff use two
  tools. The point of this record is that they should not have to.
- **Submissions for bookings** (ADR 0034). Private and prunable already, but free-shaped,
  outside collections, with no relations or rules. A booking is a record.
- **A `NoHistory` option**, skipping `version.Append`. The smallest version table, but a third
  exception to the write path, and no answer to "who cancelled this booking?". `ChangesOnly`
  keeps the rule at a fraction of the size.
- **A PostgreSQL exclusion constraint** for overlaps. The strongest guarantee, but an
  extension, PostgreSQL only, and an error without the booking in the way. The lock and query
  give the same guarantee on both databases with a useful message.
- **A second user type for members.** Cleaner in the type system, but Laravel Go's single
  session slot makes staff and members sign each other out, and every account feature would
  need a second copy.
- **Admin extensions as ES modules first** (ADR 0016's plan). Most flexible, but a public
  JavaScript API, a build story for applications and a security boundary (application code in
  the admin's origin), all before knowing what applications need. Described actions, views and
  tools cover the starter; the module system can follow with evidence.
- **Payments in Pannier.** Many products do (Shopify-like platforms, Umbraco Commerce). It would
  make Pannier a payment platform with its compliance burden, and every provider differs. A
  pattern and a guide serve more applications.
- **A Pannier job system.** Laravel Go's queue, scheduler and workflows already do it; Pannier
  adds visibility, not a second mechanism.

## Consequences

- Pannier's README, docs index and the starter chooser present it as a platform for sites and
  applications, with Fernhallow House as the example; docs gain `docs/applications.md`
  (data collections, rules, actions, views, members, background work, payments).
- Public API added over the phases: the schema options above, `pannier.Action`, `pannier.Tool`,
  `pannier.Config.Members`, `store.CreateOptions.IdempotencyKey`, `store.DeleteOptions.Erase`,
  the member kind and `@actions`, `@jobs` subjects, the `action.run` and `record.pruned` audit
  events, and `Via` values `action`, `job`, `workflow`.
- A third starter to maintain, with its own Playwright, axe and size checks, and a
  maintenance cost ADR 0037 already accepts for two.
- `ChangesOnly` means some records cannot be restored to an earlier state. The admin says so
  where it would offer restore, and the docs say when to choose `FullHistory`.
- Members make Pannier hold customers' accounts, so the security docs (docs/security/) gain a
  section, and the threat model a row: a member reaching the admin.
- Dated notes, when accepted: ADR 0016 (actions and tools as built here; ES modules still
  Later), ADR 0034 (bookings are not submissions), ADR 0037 (the third starter), ADR 0038
  (members), ADR 0043 (own grants for members; `Owner` on system writes).

## Questions for the owner

1. **Data collections as a `Kind` that refuses drafts, SEO, trees and the publishing tools?**
   Recommended: yes. Alternative: no kind; the application just leaves those options off, and
   the admin hides publishing when `Drafts` is false (less to learn, but nothing stops a
   "data" collection from growing SEO fields later).
2. **`ChangesOnly` history (field names, no values) as the default for data, `FullHistory`
   on request, and no `NoHistory`?** Recommended: yes.
3. **Overlap rules in Pannier (`NoOverlap`, with a row lock), and other rules as `Check` on
   the collection?** Recommended: yes. Alternative: document the `BeforeWrite` plus
   `LockForUpdate` pattern only.
4. **Record actions and views described in Go and drawn by the admin, ES modules later?**
   Recommended: yes, as widgets were.
5. **`schema.Sequence` for references in phase 1, or left to a `BeforeWrite` hook?**
   Recommended: in phase 1; orders and invoices need it as much as bookings.
6. **Members as a kind of user (one session, all of ADR 0038), rather than a second user
   type?** Recommended: yes. Accepting this means one browser cannot be signed in to the
   admin as staff and to the site as a member at once; staff test as guests in a private
   window.
7. **Payments only as a documented pattern with a fake provider in the starter, never a
   provider in Pannier?** Recommended: yes.
8. **The starter: Fernhallow House, a six-room Devon guesthouse, English only, built phase by
   phase with this record?** Recommended: yes; the mock-ups are the starting point for its
   design, as the Studio's were.
9. **Order?** Recommended: phases 1 to 3 in Milestone 2 after the starters' CI work (they make
   the starter usable by staff), 4 to 6 after. Members (5) could move before the timeline (3)
   if "guests see their bookings" matters more for the first demo than the calendar.

## Note, 2026-12-14: accepted, with two changes to the mock-ups

The owner accepted this record with the recommended answer to each question above. Two
changes to the mock-ups before the starter's design is settled:

- **The admin looks as it does today.** The timeline is another view of the collection's
  own page (the same header, toolbar, filters and Table switch), the bookings collection sits
  in the sidebar like any other, and a booking opens in the usual editor, with its actions
  where Publish is and its history in the usual rail. No sidebar, record panel or styles of
  its own. The mock-up is redone from screenshots of the running admin.
- **Real photographs, not drawings,** on the starter's site, within ADR 0037's licence rule
  (public domain or CC0, recorded per file).

## Note, 2026-12-14: one experience, whatever the use case

The owner's direction, for this record and the ones after it: Pannier must not feel like a
different product depending on what it is used for. A blog, a guesthouse's bookings and,
next, a shop's orders are all collections, opened the same way, filtered the same way, with
the same editor, actions in the same place and history in the same rail. Think of WordPress:
plugins add a great range of use cases, yet the admin stays one admin.

So each addition in this record is a general building block, never a feature of one use case:
the timeline is a view any collection with a date range can use (bookings, events, rota
shifts); an action is a button any collection can declare (Check in, Mark shipped, Refund);
a data collection is how orders, enquiries and bookings are all stored. A use case is then a
bundle of collections, rules, actions, views and widgets, which is what a WordPress plugin is.
How such bundles are packaged, installed and upgraded (Go modules that register themselves),
and an e-commerce bundle as the next one after bookings, are for a record of their own.

## Note, 2026-12-14: phase 1's building blocks are built

The core of phase 1 is built ([docs/applications.md](../applications.md)): `Kind:
schema.Data`, `History` with `schema.ChangesOnly` (the default for data) and
`schema.FullHistory`, `Collection.Rules` with `NoOverlap` and a check in Go, `schema.Sequence`,
and `store.CreateOptions` with `IdempotencyKey` and `Owner`. The reference app has rooms and
reservations that use them. Fernhallow House, which proves the phase, is not started.

Where the code made the sketch above impossible, or left something open, it differs:

- **`Rules []schema.WriteRule`**, not `[]schema.Rule`: `schema.Rule` is already the editor
  rule of ADR 0041 (`schema.Eq`, `schema.In` …).
- **`schema.CheckFunc(name, fn)`**, not `schema.Check`: `schema.Check` is already the
  validation options. `fn` gets a `schema.Row`: the collection, `Mode` (create or update),
  `ID`, `Values` as they will be, `Previous` and `Changed`.
- **`schema.Unless(rule)`** takes an editor rule, such as `schema.Unless(schema.Eq("status",
  "cancelled"))`, rather than `("status", schema.In, "cancelled")`: `schema.In` is a rule
  constructor, and one rule language serves both.
- **`Query.Create(ctx, values, opts ...store.CreateOptions)`**, variadic so existing calls are
  unchanged, and `store.Store.CreateWith` below it. `Owner` is a user ID or `"user:<id>"`,
  the same as `_owner` in the values (which `System` could set already); naming both is
  refused. The REST API has no `Idempotency-Key` header yet.
- **Locks.** A relation group is locked with `LockForUpdate` on the related row, as
  proposed; a plain value as the group takes a PostgreSQL advisory lock
  (`pg_advisory_xact_lock`), since there is no row to lock. The idempotency key is claimed
  before the record is written, so a second send waits for the first and gets its record
  rather than meeting it in `NoOverlap`. The same key with other values is a 409, so a key
  cannot read another create's record; a deleted record frees its key.
- **The refusal** is "Room 3 is already taken from 2026-05-12 to 2026-05-15 by
  BK-2026-0142." on the start field, dates as stored. `NoOverlap` also refuses an end that
  is not after the start, on the end field, and checks an update only when it changes the
  group, the range or a field `Unless` reads.
- **Beyond data collections.** Rules, sequences and `ChangesOnly` work on any collection
  without drafts, and are refused with `Drafts` (publishing, schedules and releases read
  versions whole; a draft is not what the site shows). Data collections are left out of the
  default targets of link fields, `Preview.URLs` may not name one and `Preview.URL` skips
  them, and comments on them answer 403.
- **`ChangesOnly` versions** hold JSON `null` as their snapshot, with no change to the
  versions table. A webhook's message about one carries the record as it is when the
  message is made (or only its ID after a delete). The admin's History lists them without
  a link, with a note; an old version's address leads to the record. A role that reads only
  its own records cannot reach a deleted record's history there, since no version holds
  the owner.
- **`pannier:doctor`** lists every collection rule, and warns of a `NoOverlap` range without
  an index.

## Note, 2026-12-14: Fernhallow House, phase 1

The starter exists (`starters/fernhallow`, [docs/starters.md](../starters.md)) and finishes
phase 1: rooms (content, with drafts and SEO), bookings (`Kind: schema.Data`,
`ChangesOnly`, `schema.Sequence("reference", "BK-{yyyy}-{n:4}")`, `NoOverlap` on room and
dates unless cancelled, a `CheckFunc` "stay fits the room"), pages, settings and site
strings, a four-step booking flow in plain HTML forms that creates bookings as
`System("Booking page")` with an `IdempotencyKey`, and the confirmation email from
`laravel.ListenQueued` on `pannier.Changed`. Where it differs from the sketch above:

- **No holds or payments**: a booking from the site is `confirmed` at once, and the status
  list has no `held`. Holds, `hold_expires_at` and the fake provider come with phase 4.
- **The total** is filled by a `BeforeWrite` hook from the room's nightly rate, since a
  `CheckFunc` sees the values but cannot change them; the check then refuses a total that
  is not the rate times the nights, and more guests than the room sleeps.
- **No `Owner`** on the site's creates: there are no members yet (phase 5).
- **No `closures` or `rates` collections**, and no actions, timeline or widget: those are
  phases 2, 3 and 6.
- **Photographs** are real CC0 photographs from Wikimedia Commons and StockSnap, recorded
  per file in `seed/media/media.json` and `CREDITS.md`.

Checked: the starter's tests (pages, the booking flow, a double submit, an overlapping
booking, capacity, the total, the queued email, one language, the sitemap), `make starters`,
and `make fernhallow-check` (axe on every page and step at 390 and 1440 px with no
violations; the heaviest page 192 KB at 390 px).

## Note, 2026-12-14: phase 2, record actions

Record actions are built ([docs/applications.md](../applications.md#record-actions)):
`pannier.Config.Actions` with `pannier.Action` (ID, Collection, Label, Icon, Tone, When,
Confirm, Fields, Bulk, Run), drawn by the admin in the editor's main button and its menu,
the table's row menu, the selection bar and the admin's dialog; run as the person in one
transaction Pannier opens; `@actions/<id>` in roles; an `action.run` event; `Via: "action"`;
`POST /api/v1/{collection}/{id}/actions/{action}`. The reference app's reservations have
Confirm and Cancel, and Fernhallow House has Check in, Check out, Cancel booking and Resend
confirmation, with the front desk allowed all but Cancel booking. Where it differs from
section 3 or leaves something open:

- **Roles.** Besides `@actions/<id>` there is `@actions`, every action including later
  ones, as `@submissions` covers every form. Both take one permission, `run`
  (`access.Run`), which applies to nothing else; the matrix has no column for it, so an
  action's row holds one Run checkbox across the columns. Every collection (`*`) does not
  cover actions and the Public role never holds them. In Go the subject is
  `access.RecordActions` and `access.RecordActionOf(id)`, since `access.Actions` is
  already the list of actions.
- **`Done`**, a field the sketch lacks: the message after a run whose `ActionResult` has
  none, translated under `_action.<ID>.done`. `ActionResult.Message` is shown as written,
  so Run writes it in the language `ctx` carries.
- **`Confirm`** fills `{field}` and one level of `{relation.field}`, reading the related
  record as the person; values are written as stored. **`Fields`** take text, long text,
  email, number, decimal, boolean, select and date fields, labelled under
  `_action.<ID>.<field>` and checked with the new `schema.Form`. **`Icon`** is one of the
  new `schema.ActionIcons` (check, log-in, log-out, circle-x, send …) or a collection's
  icons, checked at start, as the admin ships only those.
- **`c.System(name)`** is a new method of `Content`. The person is kept in the changeset,
  not only the origin in memory: `pannier_changesets` gains `action`, `action_by_kind`,
  `action_by_id` and `action_by_name` (a Pannier migration), `audit.Origin` gains
  `ActionID` and `ActionBy`, and Activity and `GET /audit` show both. Every write of a run
  shares one changeset; each run of a bulk action has its own.
- **The audit event** is written for refused runs too, with outcome `denied` (no grant) or
  `failed` (When, the form, a write) and the reason; a run that succeeds writes it in its
  transaction, so it exists only if the run committed.
- **The record a run sees** is the working copy, for a collection with drafts, when the
  person may read it, else the published copy.
- **Bulk** runs through the admin's existing bulk endpoint (`"action": "run"`), each record
  on its own as the other bulk actions are. The REST API has no bulk form: a path of
  `/{collection}/actions/{action}` would overlap the record routes, and a run per record
  answers per record.
- **Go** runs an action with `Pannier.RunAction(ctx, principal, collection, id, action,
  input)`, the same path as the admin and the API.
- **The admin**, as the owner's mock-up described: in a collection with drafts Publish
  keeps its place, the other actions follow Schedule in its menu, and destructive ones go
  last with Unpublish after a separator; otherwise the first primary action that applies
  takes the main button beside Save, and when none applies the others are in an "Actions"
  menu button there. An action waits for unsaved changes to be saved. A row menu's
  confirmation is filled in on the server, per row.
- **Fernhallow House** has no Confirm action: its bookings are confirmed when made, since
  holds come with phase 4. "No Cancel after check-in" is the action's `When` (confirmed
  only), for everyone; the front desk is not granted Cancel booking at all. A cancellation's
  optional reason is the changeset's note, not a field of the booking.

Checked: Go tests on SQLite and PostgreSQL (one transaction refused whole, When hiding and
refusing, the grants, the event and the changeset, `c.System` keeping the person, bulk, the
endpoint, translations), the reference app's and the starter's tests, and Playwright with
axe for the split button, its menu, the row menu, the selection bar, the dialog with its
form and error, a refusal, the keyboard and the roles screen.

## Note, 2026-12-14: phase 3, the timeline view

The timeline is built ([docs/applications.md](../applications.md#views)) as the owner's
mock-up described: the collection's own page, with a Timeline | Table switch where a tree
has Tree | Table, two weeks of days across, lanes down the side, bars in their status's
colours, a dashed edge on a stay that runs past the range, a count and a legend under it,
and the day's agenda below 640 px. Fernhallow House opens its bookings on it; the
reference app's reservations have one beside their table. Where it differs from section 4
or leaves something open:

- **Go.** `Collection.Views []schema.View`, made with `schema.Timeline(start, end,
  options...)`; a view is `{Kind, Timeline *schema.TimelineSpec}`, and the kinds are
  `schema.TableView` and `schema.TimelineView`. `Collection.DefaultView` names the view the
  page opens in (the table unless set). Besides `Lanes`, `BarText` and `ToneBy` there are
  `LaneSort` (the lanes' order, by a field of their collection) and `LaneNote` (a lane's
  second line, "Sleeps {sleeps}"), which the starter needed. `Lanes` is required: a
  timeline without lanes would stack every record in one row. All of it is checked at
  start.
- **Tones are the field's, not the view's.** `schema.OptionTones(map[string]schema.Tone)`
  on a select field gives each option a colour (neutral, strong, accent, success, warning,
  danger), so the table's badges, the bars and the legend agree, and "held" or
  "checked_in" no longer depend on the guess by word, which stays the fallback.
- **Cancelled bookings** are shown, in red, not hidden: the admin has no default filters
  yet. A record that a `NoOverlap` rule on the same lane and range leaves out (`Unless`)
  is marked as not holding its lane, so the agenda's "Free tonight" counts the room free.
- **The range** is two weeks from a `from` day in the address, by default the Monday of the
  current week in the server's time zone. With date-and-time fields the range's bounds are
  midnight UTC; the bars are drawn in the browser's time zone. At most 1,000 records and
  300 lanes show; the page says when records are left out.
- **Moving** posts to an admin route, `POST /admin/collections/{collection}/{id}/timeline`,
  which updates only the start, end and lane fields through the store's ordinary update;
  the REST API's update does the same for scripts. The "form in the record" of section 4 is
  a Move to… dialog on the timeline (M on a focused bar, or the context menu), with the
  same three fields; the editor itself still edits them as before. A drag starts with the
  mouse or a pen, not a finger, so a touch screen scrolls; a phone has the agenda.
- **The agenda's sections** are named as in the mock-up (Arriving, Leaving, Staying, Free
  tonight). They suit stays; a collection of events or shifts would want other words,
  which can come with the first such application.

Checked: schema tests for every refusal, Go tests of the admin's props (views, default
view, bars, lanes, the page's search and filters, a refused and an accepted move, own
grants), the starter's test of its timeline, and Playwright with axe for the switch, the
grid and tones, opening a bar, keyboard and drag moves, a refused move, Move to…, and the
phone agenda, in light, dark and at 320 px.

## Note, 2026-12-15: calendar sync joins phase 4

The owner added calendar sync to phase 4, after comparing Pannier with booking plugins such
as Amelia (whose hotel product, Amelia Stay, syncs iCal with booking sites). It is a general
building block for any collection with a timeline view, not a feature of the guesthouse:

- **Feeds out.** A collection with a `Timeline` view can offer iCal feeds (RFC 5545): one per
  lane (a room, a staff member) and one for the whole collection, each at a private address
  with an unguessable token that an administrator can rotate or revoke, so Google Calendar,
  Outlook and Apple Calendar can subscribe. A feed reads through the ordinary list query as
  a stated role (by default one that sees no private fields), so it exposes nothing that role
  cannot read; which fields make an event's title and description is declared like
  `BarText`. Cancelled records drop out of the feed or are marked cancelled.
- **Feeds in.** A lane can import external iCal feeds (a booking site's calendar for that
  room). A scheduled job fetches them, through the outbound-request guard webhooks already use
  (no private addresses, size and time limits), and keeps their events as blocked ranges that
  `NoOverlap` treats like records in the way, shown on the timeline as "Blocked: Airbnb" and
  named in the refusal. A failed fetch keeps the last good copy and shows when it was taken.
- **Proved in Fernhallow House:** a feed per room, and one room importing a sample feed.

Two-way sync with Google or Outlook through their APIs (OAuth, push), appointment slots
(services, staff working hours, free times) and events with tickets are not part of this
record; appointments are a candidate bundle for the record on packaging use cases.

## Note, 2026-12-15: fields the actions own, and questions per record (accepted)

The fresh-eyes UX review before 0.1 found two gaps in phase 2 (findings 2 and 15). Both
are additions to the public API, for the owner to confirm:

- **`schema.SetByActions`** (a field option): the booking's Status offered Cancelled,
  Checked in and Checked out in the form, which saving then refused (only Cancel booking
  cancels) or which skipped the actions made for those steps. The choice was between
  offering only the states a save may set and leaving the whole field to the actions; the
  second is taken, because a status that actions move is one door, not two, and a form
  with one option left would still look editable. The rule is in core, not in the
  starter: the store refuses a person's change through the admin, the REST API or an
  agent (`via` admin, api or agent), on a create any value but the default; actions,
  the application's code, the seed, commands, publishing and restoring may. The editor
  shows a select as its option's badge with "Changed by actions, from the button beside
  Save", and a copy starts at the default. Which action may set which value stays the
  application's rule (Fernhallow's "only Cancel booking cancels" `CheckFunc`). A field
  per option ("these options belong to actions") was not needed by any starter and can
  come later without breaking this.
- **`Action.Ask`**: a question computed for one record, or `""` for none, which takes
  `Confirm`'s place for that record. Check in asks "This stay starts on 19 December.
  Check in now?" on any day but the stay's first. The admin's editor and each table row
  get the record's question; a selection is asked once in the admin's words; the REST API
  asks nothing, as with `Confirm`. `actions.Service` gains `Ask`, and the action's props
  say `confirm` per record in the editor.

Also in passing: duplicating a record whose title is a sequence (a booking) failed, as the
copy sent "BK-… (copy)" as its reference; a copy now gets a new number.

The owner accepted this on 2026-12-15, with the fixes from the admin UX review.

## Note, 2026-12-15: phase 3, the Today widget (accepted)

The owner accepted a **Today** dashboard widget as part of phase 3, after the UX review
(finding 35) found that the guesthouse owner's Home opened on content statistics while their
first question each morning is who arrives and leaves today. It is a general building block
on the existing widget system (ADR 0047), for any collection with a timeline view, not a
feature of the guesthouse ([docs/dashboard.md](../dashboard.md#today)):

- **What it shows.** For today in the server's time zone: Arriving (start is today),
  Leaving (end is today), Staying (spanning today) and Free (the lanes nothing takes today),
  each with a count, its first eight rows (lane, the timeline's `BarText`, the record's
  title) linking to the record, and a link to the timeline. It is the phone agenda's day,
  computed on the server; one difference is that with date-times a record leaving today is
  under Leaving only, not Staying too.
- **Reads.** Through the ordinary list query with two range filters, as the reader may (own
  grants and record authorisers apply); a record the lane's `NoOverlap` rule leaves out
  (`Unless`, a cancelled booking) is not listed and leaves its lane free, as the timeline
  marks it. The free lanes are the lanes' records the reader may read.
- **Placing it.** A built-in widget, `today`, with a required choice of collection (those
  with a timeline the reader may read), sizes medium, wide and full, and placeable more than
  once. Applications have no Go API to set the default layout, and this record does not add
  one: instead Pannier's built-in default starts with a Today for each collection that
  opens in its timeline (`DefaultView: schema.TimelineView`). Fernhallow House's bookings
  do, so its Home opens on the day; the reference app's reservations open in their table,
  so its dashboard is unchanged. A site default or a person's own layout still wins.
- **Time zone.** There is no site time zone setting; the server's (`TZ`) is the site's, as
  for the scheduler. A setting can come if a site's server and its guests are in different
  zones.

Checked: unit tests of the day at its edges (dates, date-times in Athens and UTC, a range
ending at midnight, cancelled, free lanes), Go tests of the widget's props and permissions
(no read, own read, settings refused), Fernhallow's test that Home opens on it, and a
Playwright test with axe, wide and at 390 px.

## Note, 2026-12-15: values the application works out, and owners only where they mean something (accepted)

Two things the owner saw in a Fernhallow booking, and their general fixes, for the owner to
confirm (the first adds to the public API):

- **`schema.SetByCode`** (a field option). A booking's Total was an input, although the
  "booking total" hook overwrites it from the room's rate and the nights on every write that
  changes them; typing there did nothing but confuse. Nothing existing fit: a role's
  read-only field rule (ADR 0043) is per role and still lets the REST API's other roles
  write it; `SetByActions` says the buttons beside Save change it, which is not true here;
  a sequence is Pannier's own counter; and `UsedInCode` is a key the site's code reads,
  which people may still change. So `SetByCode` sits beside `SetByActions`, with the same
  rule in the store and the same exceptions: a person's write through the admin, the REST
  API or an agent may not change the field (on a create any value but the `Default`, on an
  update any value but the stored one, so a form sending it back unchanged saves); hooks,
  actions, the application's code, the seed, commands, publishing and restoring may. The
  check runs on the input before the hooks, so the hook still writes it. The editor shows
  the value as the table writes it (a decimal with its places) with "Worked out by the
  application, not typed"; OpenAPI marks it `readOnly` and leaves it out of the input, the
  TypeScript types make it `readonly`, `describe_content` marks it read-only for agents, and
  a copy starts at the default for the hooks. A field is set by actions or by code, not
  both; a required one needs a `Default`. Fernhallow's total and the reference app's
  reservation nights use it. Not taken: a computed field with no column, worked out on
  read, which would lose the price a booking was made at when the rates change.
- **Owner controls where owners mean something.** Bookings showed "Owner: Nobody" and the
  table's Mine, but guests are not users and no role is given its own bookings (members
  come in phase 5). The admin now shows the Owner row and Mine only on a collection with
  drafts, which My drafts lists by owner, or one where some role reaches records only as
  their owner (an own grant on it or on every collection, `access.Policy.OwnGranted`).
  It is decided from the roles at each request, not declared, so one experience holds:
  give a role its own bookings and the controls appear. The store keeps `_owner` either
  way, so the owners are there when they do; the API's `filter[_owner]=me` is unchanged.
  Not taken: hiding owners on every data collection, which phase 5's members will own, or
  a collection option to opt out, which an application would have to remember.

The owner accepted this on 2026-12-15, including `schema.SetByCode`.
