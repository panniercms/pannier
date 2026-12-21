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

## Note, 2026-12-17: phase 4 part 2, calendar sync is built (for the owner to confirm)

Calendar sync is built as the note of 2026-12-15 describes ([docs/calendar-sync.md](../calendar-sync.md)),
and Fernhallow House uses it: a feed per room and for the house, and its Riverside room
importing a made-up booking site's calendar, whose last good copy the seed stores. The
choices the note left open:

- **Cancelled records drop out of a feed** rather than appear as `STATUS:CANCELLED`:
  booking sites block every event a calendar holds, so a cancelled stay left in would keep
  the room closed there. "Cancelled" is the lane's `NoOverlap` rule's `Unless`, read from
  the stored values whatever the feed's role may see.
- **The feed's role** is chosen when its address is made, from the roles the person's own
  covers, never a full-access one; `FeedRole` names the default ("viewer" when unset). Its
  text may not name a private field, checked at start, so no role makes a feed show one.
- **Repeating events are left out** of an import and counted, not expanded: booking sites
  write each stay as its own event, and one rule could close a lane for ever.
- **Imported dates are not re-exported** in feeds: a booking site would import them back as
  its own and they could never be freed.
- **Managing it is a new subject, `@calendars`** (read, update), not covered by every
  collection, like `@webhooks`: a feed sends records to whoever holds its address.
- **The admin's place** is a page of the collection opened from the timeline's toolbar,
  since it is about the lanes together.
- **Tokens are hashed** (SHA-256) and the address shown once, as API tokens; an imported
  calendar's address is encrypted with `APP_KEY`, as webhook URLs are, and covered by
  `pannier:reencrypt` and `pannier:doctor` (after review, below).
- **The fetch** shares the webhooks' dial-time guard with no setting to open it (https only,
  no private or metadata address, no redirect, 2 MB, 20 seconds); tests give the fetcher an
  HTTP client of their own.

Public API and storage this adds:

| Kind | Name |
| --- | --- |
| schema | `schema.CalendarFeeds(...FeedOption) TimelineOption`, `schema.FeedTitle`, `schema.FeedDescription`, `schema.FeedRole`, `schema.FeedOption`, `schema.FeedSpec` (`Title`, `Description`, `Role`, `FeedRoleOf()`), `schema.CalendarImports` (a `TimelineOption`), `schema.DefaultFeedRole`, `schema.CalendarsName`; `TimelineSpec.Feeds` and `TimelineSpec.Imports`; `Collection.LaneOverlap()`, `ImportsCalendars()`, `CalendarFeedsOf()`; no collection may be called `calendars` |
| store | `store.Block`, `store.BlocksTable`, `store.BlocksMigration`, `store.ReplaceBlocks` (`ErrNotFound` for a lane that is gone), `store.RenameBlocks`, `store.DeleteBlocks`, `store.BlocksReady` (`(bool, error)`), `store.Blocks` (every range, read a page at a time), `store.BlockValue`, `(*Store).Holding`; `NoOverlap` on a timeline's lanes and range refuses blocked ranges (`server.rules.blocked`, `server.rules.blockedHidden`), and refuses the write when the blocks' table is missing |
| access | `access.Calendars` (`@calendars`), `access.CalendarActions` (read, update), `access.CalendarFeeds` (`@calendar-feeds`) and `access.CalendarImports` (`@calendar-imports`), the subjects of their versions |
| pannier | `Pannier.CalendarBlocks(ctx, collection, from, to)`, `pannier.CalendarBlock`, `Pannier.FetchCalendars`, `pannier.CalendarsFetchTask` (`pannier:calendars fetch`, every five minutes when a collection offers calendar sync), `pannier.CalendarFeedPath` |
| Seeds | `calendars` in `seed.json`: `handle`, `collection`, `lane`, `name`, `url`, `events` (`start`, `end`) |
| Tables | `pannier_calendar_feeds` (id, collection, lane, reads_as, token_hash, hint, created_at, rotated_at, last_read_at), `pannier_calendar_imports` (id, collection, lane, name, url, url_masked, created_at, updated_at, fetched_at, copied_at, error, error_detail, etag, last_modified, events, recurring, skipped, and after review generation, failing_since, failing_notified_at, unknown_zone), `pannier_calendar_blocks` (id, source_id, source, collection, lane, start_at, end_at); migrations `2026_12_17_000010_create_pannier_calendar_tables`, `2026_12_17_000020_create_pannier_calendar_blocks_table` and `2026_12_18_000010_add_fetch_state_to_pannier_calendar_imports` (which also shortens the stored masked addresses and those in versions to scheme and host), and after the second review `2026_12_18_000030_canonicalize_pannier_calendar_lanes` (lane IDs lower case, old redirect details cut) |
| Notifications | `calendar.failing` (subject `@calendars`), to the active users who may update calendar sync and read the collection and the calendar's lane; it names no calendar |
| Routes | `GET /api/v1/calendars/{token}.ics` (guests, limited per IP address); admin `GET /admin/collections/{collection}/calendar-sync`, `POST …/calendar-sync/feeds`, `POST …/feeds/{id}/rotate`, `DELETE …/feeds/{id}`, `POST …/calendar-sync/imports`, `POST …/imports/{id}/fetch`, `DELETE …/imports/{id}` |
| History | versions under `@calendar-feeds` and `@calendar-imports` (created, updated on a rotation, deleted), shown in Activity as `calendar_feed.*` and `calendar_import.*`; no new audit events |
| Token format | `pannier_cal_1_` and 43 base64url characters |

Not done: a `pannier:calendars` command beside the task, and OpenAPI for the feed's address
(it is not JSON). The rest of what this list first held is done after review, below.

Checked: unit tests of the writer (a golden feed: all-day and timed events, escaping,
folding inside a character), the parser (time zones, all-day, durations, cancelled, free,
repeating, malformed, too many) and the fetcher (the dial-time guard refusing loopback, a
redirect, an error status, the size limit, a 304); Go tests on SQLite and PostgreSQL of
feeds (the role's hidden field, cancelled and too-old records left out, the ETag, rotate,
revoke, one per lane, the role ceiling, versions without the token, `@calendars` not
covered by every collection) and imports (private and plain-http addresses refused, a
fetch through a test client, `NoOverlap` naming the source, the timeline's props, a failed
fetch keeping the last good copy, removing freeing the dates); schema checks; Fernhallow's
test (the seeded import, the refusal, the booking pages, a room's feed without guests'
names); and Playwright with axe for Calendar sync, the address shown once, rotate and
revoke, blocked bars, a refused move, a failed fetch, the form's error, the phone's agenda,
light, dark and 320 px.

### After review (2026-12-18)

An independent review found 25 defects (security, import integrity, and the admin's
behaviour); all are fixed, each with a test that fails without its fix (the security ones
without exception), and the four gaps above are closed. What changed:

- **Access.** Every change checks `@calendars` and the collection again inside its
  transaction. A lane's feed and calendars are listed, rotated, revoked, fetched and removed
  only by someone who may read that lane, read as the timeline reads it (its draft with
  preview, its published copy without; this also lets a person without preview choose a
  published lane). Rotating needs a role that covers the feed's, as making one does;
  revoking does not. A feed's role is looked up by name on every read, and one that is gone,
  full access or Public is refused; deleting a role revokes its feeds in the same
  transaction (`accounts.OnRoleDeleted`). Activity names a feed's lane, or an imported
  calendar, only to a reader who may read the collection and the lane, with the title as
  they read it now; the versions keep the title as the person who made the change read it,
  no longer as the system.
- **What a feed shows.** An empty `FeedTitle` gives the singular label, not the record's
  title; without one, the title only when it is not private; lane titles only when theirs
  is not private; and the timeline's start, end and lane fields may not be private when it
  has feeds (checked at start). Cancelled records no longer count toward the 5,000. No
  `METHOD` in the body.
- **Secrets.** The token is taken out of the request's path before anything logs it (the
  request log shows `pannier_cal_1_…` and the last four characters); proxies' own logs are
  documented. Imported addresses, and a redirect's target, show scheme and host only, and
  the logs carry the failure's code only.
- **Imports.** The reader rejects components that do not close in order (a damaged file
  keeps the last good copy), builds unfolded lines without quadratic copying, and limits a
  line (256 KB), the components (80,000), nesting (8) and time (10 s). Each fetch claims a
  generation and stores its result, error or 304 only while it is the newest and its
  calendar and lane exist (the lane locked first, as `NoOverlap` and a deletion lock it).
  Validators too long for their columns are dropped; a copy that cannot be stored is
  reported (`not_saved`). `DURATION`'s days and weeks are nominal. Availability
  (`Pannier.CalendarBlocks`, Today) reads every range; the timeline shows 5,000 and says
  so, and reads a day either side for date-times. Without the blocks' table, writes to a
  collection that imports calendars are refused. A seed no longer takes as its own a
  calendar of the same name that someone added.
- **Admin.** The new address is an Inertia flash (`calendarAddress`), not a prop, so Back
  does not bring it back; confirmations no longer leave the page busy; the dialogs keep
  what was entered through a refusal; a lane refused when making a feed is shown; a copy the
  browser refuses is said and the address selected; the page counts events left out as
  unreadable and those in an unknown zone.

The gaps:

1. **Deleting a lane** removes its feeds and calendars with their blocked ranges, in the
   deletion's transaction (a `BeforeCommit` hook on each lanes collection), each with a
   version by whoever deleted the lane, rather than refusing the deletion: the person
   deleting a room with no bookings means it to go, and its feed and calendars mean nothing
   without it. Restoring the lane from History restores the lane alone, under its old ID:
   the feed's old address stays dead (its hash is gone) and its calendars must be added
   again.
2. **`pannier:reencrypt`** re-encrypts the imported calendars' addresses as it does the
   webhooks' URLs; `pannier:doctor` warns about an address only a key of
   `APP_PREVIOUS_KEYS` reads, and fails for one no key reads (such a calendar fails to
   fetch with "the address could not be read").
3. **Time zones.** A `TZID` resolves as an IANA name, then a Windows name through CLDR's
   windowsZones ("001" territory; generated from CLDR release 49 into
   `internal/calendar/windows_zones.go` by `gen_windows_zones.go`, committed, never fetched
   at run time), then the file's `VTIMEZONE` of that name (`X-LIC-LOCATION`), then an IANA
   name at the end of a path. An unknown zone is read in the site's zone and counted on the
   page, rather than refusing the event: refusing would free a date someone booked, while
   the site's zone is right for most stays, which are whole days.
4. **A calendar that keeps failing**: after 24 hours without a good fetch (since the last
   one, or since it was added), `pannier:doctor` reports it and the people who may update
   calendar sync and read the collection get one `calendar.failing` notification, linking
   to Calendar sync; no other until a good fetch and another day of failures. Hours rather
   than a count of fetches, so it does not depend on how often the scheduler runs.

Also found while testing: the seed's imported events counted relative days ("+2d") from
the server's local date, while the seed's date fields and Fernhallow's booking pages count
them from the UTC date, so for part of each day in zones ahead of UTC the blocked nights and
the booking pages disagreed; they are UTC dates now, with a test at 20:00 UTC in Tokyo. And
the phone agenda's end-to-end test took "today" in UTC, a day out just after midnight in
Europe.

### After the second review (2026-12-18)

A second, independent review found 14 more defects (seven high) and 11 of the first 25
only partly fixed. All are fixed, each with a test that fails without its fix, except where
noted. What changed:

- **Feeds and the application's own rules.** A feed reads as a role's stored permissions,
  which `RoleDef.Covers` compares, but an application can narrow what a person reads beyond
  them (`RecordAuthorizer`, `FieldAuthorizer`, own grants). The new `Store.Narrowed(ctx, p,
  collection)` says whether it does. Someone narrowed on the timeline's collection, or in
  the lanes' fields, may not make or rotate any feed of it; someone limited to some lanes
  may make and rotate those lanes' feeds but not the whole collection's, which names every
  lane (`server.calendars.narrowed`). Comparing two rules for coverage is not attempted:
  refusing is the simple, safe answer, and someone whose access is not narrowed can act.
- **Tokens in logs.** A log handler (`Registrar.LogHandler`) takes feed tokens out of every
  record, message and attributes, so the request log of any answer the address gives is
  clean, including those middleware gives before the handler (429, 405) and errors
  reported with the path. OpenTelemetry's span still records the path as it arrived:
  Laravel Go starts the span before any of Pannier's code runs, which the guide says.
- **Lane IDs** are stored and compared lower case (`store.CanonicalID`) in the feeds',
  imports' and blocks' tables, where PostgreSQL's `uuid` columns would read any case as the
  same lane. The migration `2026_12_18_000030_canonicalize_pannier_calendar_lanes` lowers
  old rows (revoking, with a version, a second feed of a lane that lowering would make) and
  cuts old failure details that are whole addresses (a redirect's target before the first
  fix) to scheme and host.
- **Creation and deletion.** Making a feed locks the lane's row, then the role's
  (`accounts.LockRole`), and adding a calendar the lane's, before checking and writing, in
  the order the deletions take them; a deletion at the same moment waits and its hook then
  removes what was made, or goes first and the making finds no lane or role. Tests run in
  one transaction, so the test checks the `FOR UPDATE` statements on PostgreSQL rather
  than racing two transactions. Reading a feed checks its role and its row again once the
  body is written.
- **Incomplete migrations.** `calendar.TablesState` tells absent tables (nothing to clean
  up) from incomplete ones and from a database that cannot say. Lane and role deletion,
  the scheduler, the page and `pannier:doctor` refuse or fail on the last two rather than
  skipping; `pannier:reencrypt` reads only the first migration's columns, so it still moves
  the addresses, and errors rather than reporting nothing moved.
- **Reading.** An event anywhere but directly in the calendar, an alarm or a time zone's
  part out of place, and a `BEGIN` or `END` line that cannot be read make the file damaged.
  Every event counts toward the 10,000; the deadline is checked throughout, events and time
  zones included; a duration's units come once each, in order. Validators with anything
  but visible ASCII are dropped, and details are cut on a character's boundary.
- **Fetches.** A claim returns the row it locked, and the fetch sends that row's address and
  validators; the scheduler's "is it due" is checked again under the lock, and **Fetch
  now** checks who asks inside the claim's transaction, as the note above says every change
  does.
- **The failure notice.** The clock runs from the last good copy (or from when the calendar
  was added), as this record and the guide said. The mark and the notice are written in one
  savepoint under the generation's lock, so a good fetch cannot come between them and a
  notice that cannot be written is tried again. It goes only to those who may manage the
  calendar as Calendar sync lists it, lane included, and names no calendar, since the inbox
  shows it later to whoever may read calendar sync; the page says which. The refusal of a
  booking on a lane the writer may not read no longer names the calendar either.
- **Availability.** `store.Blocks` reads in one query (no pages to skip a row between) and
  returns `store.ErrBlocksUnavailable` without its table, so `Pannier.CalendarBlocks` and
  the Today widget fail rather than say every lane is free. The phone agenda withholds its
  free list and count when the blocked dates were cut at 5,000 or could not be read.
- **Activity** names a feed's lane as the reader reads it, or by its ID when that copy has
  no title, never by the title the version kept, which may be a draft's; the version's
  name stands only for a lane verified deleted.

Not tested by a test that fails without the fix: the second check of a feed's role after
rendering (it needs a promotion during a read), and the locks on SQLite, which has no row
locks and runs one write at a time.

### After the third review (2026-12-18)

A third review found five high and three medium defects, most of them where the second
review's fixes stopped short. All are fixed, each with a test that fails without its fix.
What changed:

- **Tokens in traces and outer log handlers.** The log handler of the second review only
  saw records after Laravel Go's span events and an application's own `LogHandler` had
  them, and the request span's `url.path` was set before any of Pannier's code. The token
  now leaves the request's path in the first middleware of Laravel Go's global stack,
  before routing (`feedPaths`), which also writes the redacted path over the active span's
  `url.path`; the feed's handler takes the token from the request's context. Everything
  after (the request log of a 200, 404, 405 or 429, span events, an outer handler) sees the
  redacted path, tested with an in-memory exporter. The log handler is gone (the review's
  seventh finding: it formatted every application value). Not reachable from Pannier: a
  middleware the application prepends to the global stack itself, and a proxy's log; the
  guide says how to drop feed spans with `laravel.Options.TracerProvider` or
  `OTEL_TRACES_EXPORTER=none`, and to rotate an exposed address.
- **Readiness is a recorded migration.** Columns existing did not mean the data upgrade
  had run (it can stop or roll back after `StateMigration`). `calendar.TablesState` and
  `store.BlocksReady` now also need Laravel Go's `migrations` table to record
  `2026_12_18_000030_canonicalize_pannier_calendar_lanes` (`store.CanonicalLanesMigration`,
  read with `store.MigrationRan`), which the migrator writes in the migration's own
  transaction. Until then feeds, the page, lane deletion and availability refuse, and a
  booking of a collection that imports calendars is refused rather than compared with
  upper-case lanes.
- **Old redirect details** are kept only when a scheme and host can be read from them; a
  relative target (the first fetcher stored the raw `Location`) is cleared. A status stays as
  its number and a refused address as an IP address, chosen by the failure's code.
- **`BEGIN` and `END` lines are exact**: the keyword, a colon and a component's name, with
  nothing trimmed. `BEGIN :VEVENT`, a trailing space or a parameter makes the file damaged,
  where it was read as a property and its event's dates dropped.
- **Calendar sync taken out.** The feed's route and its path redaction are registered
  whether or not a collection offers feeds today (an address given out earlier is still
  polled; it answers 404), and the lane-deletion hook runs on every collection, finding a
  lane's feeds and calendars by its ID alone, so a lane deleted while a timeline's options
  are out still takes them with it, and turning the options on again revives nothing.
  Records of a collection no timeline names as lanes are not held up by calendar sync's
  migrations.
- **The phone agenda** never counts free a lane the person may not read (as Today), and says
  it cannot tell which lanes are free when the day's records were cut short.
- **A failure notice that reaches no one** (no one may manage the calendar today) leaves the
  outage unmarked, so someone given access later is told at the next failure.

`go.opentelemetry.io/otel`, `.../otel/trace` (and, for the test, `.../otel/sdk`) become direct
requirements; they were already in the module graph through Laravel Go, at the same
versions.

### After the fourth review (2026-12-18)

A fourth review found the rest small, and the main session fixed it directly, each with a
test that fails without its fix: a BEGIN or END line that lost its colon ("BEGINVEVENT") is a
damaged file, not a line to ignore; a record that no timeline names as a lane any more, but
that a feed or calendar still names, cannot be deleted while the upgrade is pending (it would
leave them to come back with the lane); and the request path is rewritten only where it holds
a token, which on any route but the feed's means the token's exact shape (its prefix and 43
characters), so another route keeps its path and query. The guide now says that a sampler
must look at the starting `url.path`, since `http.route` is set as the span ends. The review's
last point, an earlier development build of the upgrade migration under the same name, does
not apply: no database outside throwaway tests ran it.

## Note, 2026-12-17: phase 4 part 1, background work made visible

Built, for the owner to confirm at review; calendar sync (part 2) and Fernhallow's holds and
payment workflow (part 3) follow. The guide is [docs/background.md](../background.md).

- **The audit origin, without a middleware.** Laravel Go has no application-wide job
  middleware: a `queue.Middleware` belongs to each job type, so a "small job middleware"
  would have to be added to every job, Pannier's and the application's, and Fernhallow's
  queued confirmation email would show as a job only if someone remembered. Laravel Go
  does put the attempt in every job's ctx (`queue.AttemptOf`) and the step in every
  workflow step's (`workflow.CurrentStep`), so Pannier reads those instead, and nothing
  opts in: a change made in a job is `via: job`, one made in a step `via: workflow`, with
  the job's or workflow's name, its ID or run, and the machine. The name the change is
  saved under stays the one the code chose (`System("Release unpaid holds")`); History
  marks it "(job)" or "(process)", and Activity shows the origin and the job's name. A job
  run on the `sync` connection inside a request is still the job's; an origin the job sets
  itself (a record action run from a job) is kept. The core package `audit` may not import
  Laravel Go's queue, so the root package tells it through `internal/background`, which
  imports nothing (the architecture test allows it).
- **Tables.** Laravel Go's workflow tables are a system migration that Pannier includes
  only when the application lists workflows, as the ADR says; Laravel Go gives a package
  no way to see `laravel.Options.Workflows`, so they are listed in a new
  `Config.Workflows`, which Pannier registers with Laravel Go. Laravel Go's queue tables
  are a system migration on every install, as the cache tables are: no Pannier application
  had them, so `QUEUE_CONNECTION=database` (Laravel Go's default with a database) and the
  guide's `queue:work` failed, and a worker could not keep a failed job for the Jobs tool.
  Tables that exist already are left alone.
- **The Jobs tool** (Settings → Jobs, ideas #34): queued jobs of the default connection
  when it is a database queue, the failed jobs every connection's workers keep, and workflow
  runs, called
  **processes** in the admin so they are not taken for the review workflows. Retry (a
  failed job, a failed run) and Cancel (a queued job no worker holds, an unfinished run,
  asking first). Never a payload or a run's input. "Recent jobs" is not there: Laravel Go
  keeps nothing of a job that succeeded, and a table of Pannier's to keep them would be a
  storage decision of its own; the page says the worker's log has them. A question for the
  owner: such a table (`queue.JobProcessed` into a pruned `pannier_job_runs`), or not.
- **Fernhallow:** its confirmation email is the job it was: waiting in Settings → Jobs with a
  worker's queue (a test), failed there if the send fails for good, and `via: job` for
  anything it records, with no change to its code. The reference app has a sample job, a
  workflow and `reference:sample-jobs` for the browser tests.
- **Not done:** a REST API for jobs (the admin only), the scheduler's tasks in the tool.

Public API this adds (ADR 0017), for confirmation:

- `pannier.Config.Workflows []any`.
- `access.Jobs` (`"@jobs"`, actions read and update, not covered by `*`, never Public, full
  access included) and `access.JobActions`.
- `audit.Job` (`"job"`) and `audit.Workflow` (`"workflow"`) values of `audit.Via`;
  `audit.Origin.Job` and `audit.Origin.JobID`; `audit.Changeset.Job` and
  `audit.Changeset.JobID` (JSON `job`, `job_id`); `audit.BackgroundOrigin`;
  `audit.JobMigration` and `audit.MaxJob`.
- The changeset columns `job` and `job_id` (`pannier_changesets`), and `job` on the audit
  API's entries; `via` may be `job` or `workflow` there and in OpenAPI.
- Audit events `job.retried`, `job.cancelled`, `workflow_run.retried` and
  `workflow_run.cancelled` (`audit.JobRetried`, `audit.JobCancelled`,
  `audit.WorkflowRunRetried`, `audit.WorkflowRunCancelled`), under `@jobs`; and the `job`
  and `job_id` data of any event recorded in a job.
- `store.LogEntry.Job`.
- Migrations `2026_12_17_000100_add_job_to_pannier_changesets`,
  `2026_12_17_000200_create_queue_tables` and, with workflows,
  `2026_12_17_000300_create_workflow_tables`.
- The admin's routes under `/admin/jobs` (not a public API, listed for completeness).

After an independent review, before the part was pushed (twelve findings, all fixed, each
with a test that fails without its fix):

- **Table names.** Laravel Go lets the application name the queue's, failed jobs' and
  batches' tables (`DB_QUEUE_TABLE`, `DB_QUEUE_FAILED_TABLE`, `config.Queue.Batches`), but
  not a package: `Registrar.Config()` is the application's final configuration, and the
  failed-job and batch stores are built from it with no hook of a package's. The workflow
  tables have fixed names (`DatabaseStore.WithPrefix` exists, but only on a store Pannier
  could not make the default without `WORKFLOW_STORE`). So **no tables were renamed**: Pannier
  keeps Laravel Go's names and refuses a collection named like one of them or like the
  database cache's tables (`store.FrameworkTables`): at start-up (`Register` returns the
  error, naming the setting that renames Laravel Go's table), in `store.PlanMigration` (a
  refused plan, never a dropped column), and in the queue, workflow and cache migrations,
  which refuse an existing table without Laravel Go's columns. A collection's other tables
  have `__` in their names, so only its name can collide.
- **Retry** claims the failure (a delete of the row it read, by its ID, that one request
  wins) before it dispatches, and hands Laravel Go's `Queue.Retry` an ID no row has, so its
  trailing forget cannot delete a failure the job's next attempt recorded. A dispatch that
  fails puts the failure back as it was; a sync run that fails keeps it with the new error
  (Laravel Go's sync run keeps nothing). A `discard` connection is refused. The admin says
  which happened: queued, ran, not queued (with a reference), lock taken, or done but not
  recorded.
- **Errors** are never shown or recorded as text: the tool shows a kind (`jobs.Problem`:
  error, timeout, panic, tries, unknown, lock, dispatch, step) and a reference, the end of
  the job's or run's ID, which Laravel Go's log lines carry, or a random one Pannier logs
  with the full error. Audit events have `error_kind` and `error_ref` in place of `reason`.
- **Cancel** lists and acts on the default connection's database queue only, takes the job's
  ID with its row, and refuses a unique, batched or debounced job, a job whose payload
  cannot be read, and the jobs the application protects (`jobs.Protect`; Pannier protects
  `SendSubmissionMail`, whose email would stay queued). A reservation older than
  `queue.Lease` shows as stopped, not running, and is not cancelled. The list is oldest
  first, by row, as a worker takes each queue's jobs.
- **Processes:** "Not finished" reads the newest runs of each unfinished status, so a waiting
  run outlasts fifty that ended after it.
- **Origins:** a workflow's name is read only when no origin of the attempt carries it, and
  inside a transaction through the transaction (a savepoint), never from a second pool
  connection (SQLite has one); a job that a step runs on the sync connection is the job's,
  told apart from the advance job by its attempt; and a job's local API writes leave a
  changeset inherited from the request that dispatched it (`version.ForBackground`), keeping
  one the job started.

Public API this adds, for confirmation: `store.FrameworkTable`, `store.FrameworkTables`,
`store.CheckFrameworkTables`, `store.CheckFrameworkTable`, `store.FrameworkTableError`;
`version.ForBackground`; the audit data `error_kind` and `error_ref` of a failed `job.*` or
`workflow_run.*` event.

After the second review (twelve findings and the parts of the first twelve it found
unfinished, all fixed, each high one with a test that fails without its fix; the existing
mail diagnostics it mentions are ADR 0035's and unchanged):

- **Retry keeps the failure until the hand-off is confirmed.** Deleting the failure as the
  claim, before the dispatch, could lose the only copy of a job (a crash in between, or a
  failed restore). The claim is now a row of Pannier's own table `pannier_job_retries`
  (`jobs.ClaimsTable`): the failure's row ID and job ID, a token, when, and the outcome. One
  request inserts it; the failure is read again under it, so a retry that settled meanwhile
  is not repeated. The admin sends the row ID with the job ID and both must match, so a
  stale page whose failure a worker replaced (same job ID, new row) retries nothing. The
  dispatch and the settling run under a context the request's end does not cancel, the
  settling bounded by a timeout. Outcomes: queued (failure and claim deleted); certainly
  not queued, by Laravel Go's errors before any hand-off (unknown job, unreadable payload,
  connection gone, unique lock held: claim released); queued but the failure could not be
  deleted (claim `dispatched`: Remove only); anything else uncertain (claim `uncertain`,
  with the error's reference). Laravel Go's `queue.Retry` reports a failed trailing forget
  after a successful push, and a sync job's error, the same way, and has no hook to tell
  them apart, so both are uncertain rather than guessed. An uncertain claim, or one older
  than `jobs.ClaimPatience` (fifteen minutes) that never settled, offers **Retry again**
  (after a warning, taking the claim by its token) and **Remove** (`jobs.Remove`,
  `job.removed`), never a plain Retry. `queue:retry` and `queue:forget` do not see claims;
  docs/background.md says to use one or the other for a failure.
- **The effective driver.** The configuration does not say what a connection does once
  `laravel.Options.QueueConnections` or a package replaced it, and Laravel Go's queue
  exposes no driver. Retry asks the queue: a driver that counts its jobs (`queue.Sizer`,
  asked under a cancelled context so nothing reaches its server) keeps them; the sync one
  (`Queue.Delays`, or the configuration under `APP_ENV=testing`, where Laravel Go routes to
  the default connection) runs them; anything else, `discard` included, is refused as not
  verified. A custom driver without `Sizes` therefore cannot be retried onto from the admin
  (`queue:retry` still works). A process retry checks its run's queue connection the same
  way, since Laravel Go resets a failed run before it queues the advance.
- **Framework tables** are reserved by every physical name a collection uses (its name and
  `<collection>__…`), compared without regard to case, with every database queue's
  configured table; `store.PlanMigration` leaves them out of the tables it plans for, so it
  never proposes dropping one. A table in a framework table's place must have all of
  Laravel Go's columns and unique keys (`FrameworkTable.Columns`, `.Keys`).
  `store.CheckFrameworkTable` now takes the table's name only.
- **Workflow names** on a named workflow connection (`DB_WORKFLOW_CONNECTION`) are read
  through `db.Connection`, which reuses the caller's transaction when the connection is the
  same pool; the memory store is asked, any other store is not (the run ID stands in).
- **Changesets.** `version.ChangesetOf` itself ignores a changeset inherited across a job's
  boundary, so direct store writes and `version.InChangeset` inside a job start the job's
  own; `version.ForBackground` remains, built on it.
- **Cancel** reads only Laravel Go's payload format 1 with its known keys; anything else is
  unreadable and kept. **Processes** list a run that changed status between reads once, and
  name a run by the end of its ID and its start in Cancel. The audit log's readers drop a
  `reason` the first build of the tool may have stored in a `@jobs` event.

Public API this changes or adds, for confirmation: `jobs.Retry` takes the row and `again`;
`jobs.Remove`, `jobs.Claim`, `jobs.ClaimsTable`, `jobs.ClaimPatience`, `jobs.StageUncertain`
(`StageRun` is gone), `Retried.Sync` and `.Unsettled` (internal packages); `audit.JobRemoved`;
`store.FrameworkTable.Columns` and `.Keys`; `store.CheckFrameworkTable(ctx, name)`; the
migration `2026_12_18_000100_create_pannier_job_retries`; the audit data `stage` and
`settled`; the admin route `DELETE /admin/jobs/failed/{row}`, and Retry's route now takes the
row with `?id=`.

After the third review (five high findings, three medium, and the parts of the second it
found unfinished, all fixed, each with a test that fails without its fix where one can be
written). Each round had added a state (Retrying, Retry not confirmed, Retried, Retry again,
Remove, removing) and each state opened a race, so this round **simplified Retry** to the
fewest states that are safe, and refuses with a sentence where Pannier cannot be sure:

- **Two states, two actions.** A failure without a claim offers **Retry**. A claim is
  **pending** (in progress, under `jobs.ClaimPatience`: nothing offered) or **uncertain**
  ("This job may have run or been queued again; check before acting": **Dismiss** only).
  The `dispatched` and `removing` outcomes, Retry again (`again=1`), `jobs.Remove`, the
  `beforeDispatch` reading of Laravel Go's error words and the `stage` audit data are gone.
  `queue:retry` stays for an administrator who checked that the job did not run.
- **Claims beside the failures.** `jobs.ClaimsTable` is now `pannier_job_claims`, keyed by
  the failure's row ID and job ID together, with a unique random token (the migration
  `2026_12_18_000200_create_pannier_job_claims` drops the unreleased `pannier_job_retries`).
  Retry inserts the claim and then reads the failure in one transaction on the failed jobs'
  connection; a transaction runs on the writer, so a lagging replica never authorizes a
  dispatch (Laravel Go's `db` sends only selects outside a transaction to replicas). Retry
  is refused when the failed jobs are on another connection than the site's own
  (`DB_QUEUE_FAILED_CONNECTION` naming another connection), where one transaction cannot hold
  both.
- **Settling by the token.** No error from `queue.Retry`: one transaction deletes the claim
  (by token) and, when it was still there, the failure (by row and job ID; none left is a
  failure the job's next attempt replaced under a new row). Any error, from the queue, from
  a sync job or the next job of its chain, or from Laravel Go's trailing forget, marks the
  claim uncertain by its token; an error text or a nested `queue.UnknownJobError` is never
  taken as proof that nothing ran. A settle whose transaction fails marks the claim
  uncertain; a process that stops leaves it pending, shown uncertain after the patience.
- **Dismiss** (`jobs.Dismiss`, `DELETE /admin/jobs/failed/{row}?id=…&token=…`, audit event
  `job.dismissed`, which replaces `job.removed`) deletes the failure and its claim in one
  transaction, for the token the page showed and only while the claim is uncertain; it
  needs one claim and one failure deleted, or changes nothing. A stale page, a second
  administrator or a page that showed an earlier claim is refused. A slow retry whose claim
  was dismissed meanwhile finds no claim to settle and changes nothing.
- **SQLite row numbers.** Laravel Go deletes a job's failure before it records the next, so a
  failed jobs table without `AUTOINCREMENT` can number the new failure as the old one, which
  a settling retry would delete. The token identifies the claim, and Retry also refuses
  such a table (checked on each read of the Jobs tool), saying how to recreate it. Pannier's
  migration and `queue.CreateTables` use `AUTOINCREMENT`; PostgreSQL never reuses a number.
  Pannier refuses Retry on such a table rather than refusing to start, since the rest of the
  application uses it safely.
- **Testing overrides.** Under `APP_ENV=testing`, Laravel Go routes dispatches to the
  default connection but `queue.Retry` uses the named connection's own driver, so a
  connection other than the default that cannot count its jobs is refused as not verified,
  the configured `sync` included.
- **Framework tables from one list.** `store.FrameworkTables` lists the tables on the site's
  own database (`store.OnOwnDatabase`: no connection, or the default's name), each with its
  `Kind`; the cache, queue and workflow migrations create exactly those
  (`store.FrameworkTablesOf`), and the start-up check, the plan and the migration's shape
  check reserve exactly those. A queue on another connection is neither created nor
  reserved; the `database` connection keeps its configured table whatever its driver; every
  database queue on the site's database gets its table.
- **Wording.** A sync retry without error "was run again on the sync connection and returned
  no error"; one with an error "finished with an error, so it may have run or been queued
  again", never that it ran.

Public API this changes, for confirmation: `jobs.Retry(ctx, p, row, id)` (no `again`);
`jobs.Dismiss(ctx, p, row, id, token)` replaces `jobs.Remove`; `jobs.Claim.Token`;
`jobs.Failed.Dismissable` replaces `.Again` and `.Removable`; `jobs.RetryError` has no
`Stage`, and `jobs.StageDispatch`, `jobs.StageUncertain`, `jobs.ClaimDispatched` are gone;
`audit.JobDismissed` (`job.dismissed`) replaces `audit.JobRemoved`; `store.OnOwnDatabase`,
`store.FrameworkTablesOf`, `FrameworkTable.Kind` and the `store.Table…` kinds; the claims
table and migration named above; the route `jobs.dismiss`.

## Note, 2026-12-18: phase 4 part 3 moves to 0.4

Fernhallow House's held bookings, its `HoldBooking` workflow and pretend provider, refunds,
pre-arrival mail and the arrivals report were built for 0.3 and reviewed three times. Each
review found the payment pattern closer, and the third still found it unsafe for a starter
that people copy for real money (a mail retry sent to an address the guest had corrected, a
revision two edits can share on PostgreSQL, a refund reported before it finished). Rather
than hold 0.3, whose background work and calendar sync are reviewed and ready, part 3 moves to
0.4; the work and the reviews are kept (the `payments-0.4` branch). Fernhallow keeps paying on
arrival in 0.3.

## Note, 2026-12-18: the 0.3 final review

The final release review of 0.3 found six defects; each is fixed with a test that fails
without its fix.

- **Two of Laravel Go's tables given one name** (`DB_QUEUE_TABLE=failed_jobs`) lost one of
  them: the list of framework tables kept the first of a name. Two tables of different kinds
  given one name now stop the application at start-up, naming both settings (or the setting
  and the fixed name), before the names are made one; queues may still share one jobs
  table. The cache, queue and workflow migrations check the same. The framework-table check
  now runs at the end of `Register`, once the mailers and template functions are in place,
  so its refusal is the only error Laravel Go reports.
- **Calendar sync listed only the timeline's first 300 lanes**, so a lane's feed or calendar
  past them had no Rotate, Revoke, Fetch now or Remove. The page now adds every lane with a
  feed or calendar (that the person may read), says when it does not list every lane, and
  finds lanes by title (`?q=`).
- **The workflow migration took `workflow_runs` for the whole set.** It now checks all five
  (each that exists must have Laravel Go's columns and keys): none are created together,
  all pass, and some without the others is an error naming the missing ones, so the
  migration is not recorded as done.
- **A feed's role that may not read the timeline's start, end or (for a lane's feed) lane
  field made an address that always answered 500**, since the feed's list filters and
  sorts on them. Making or rotating such a feed is refused (`server.calendars.roleFields`
  on `reads_as`, and `server.calendars.roleFieldsRotate`), and a feed whose role lost one
  since answers 404, as a feed whose role is gone does, with a warning in the log. Other
  fields the role may not read, such as the title, stay blank as before.
- **The upgrade notes** now list every start-up refusal first, under Breaking, separating
  the fixed names (`calendars`, the workflow tables), for which there is no data-preserving
  route yet (Pannier cannot rename a collection with its records, references and history),
  from Laravel Go's configurable ones, for which a setting keeps the collection as it is.
- **Fernhallow's clean-up left Moorland Stays blocking Riverside.** `pannier:seed --forget`
  now removes the calendars a seed's lanes import (they are the demo's, and a failed fetch
  keeps their last good copy), and keeps the seed's other records as before (ADR 0037's
  note). The README and the calendar guide say to remove it before deleting the demo code,
  to check the timeline, and to run the scheduler beside the queue worker. Fernhallow offers
  feeds; the seed makes no feed address.

Public API this adds, for confirmation: `store.CheckFrameworkTableNames(ctx)`,
`(*store.Store).HiddenFields(ctx, p, collection, fields...)`; the messages
`server.calendars.roleFields` and `server.calendars.roleFieldsRotate`; the Calendar sync
page's `q` query and its `lanesCut` and `search` props; and `pannier:seed --forget` removing
a seed's imported calendars.

## Note, 2026-12-18: phase 4 part 3, Fernhallow's holds, payments and mail (for the owner to confirm)

Fernhallow House now proves background work ([docs/background.md](../background.md#a-worked-example-fernhallow-house)).
Nothing was added to core: the starter uses part 1's `Config.Workflows`, `via: job` and
`via: workflow`, and Laravel Go v0.4.0's workflows, queue and scheduler as they are.

- **Held bookings.** The booking page creates a booking `held`; a `BeforeWrite` hook sets
  `hold_expires_at` (30 minutes, `BOOKING_HOLD_MINUTES`), and a `BeforeCommit` hook starts a
  `HoldBooking` workflow in the write's transaction with `ClaimToken` and `StartOnce`, so a
  booking that rolls back has no process and a webhook before the first wait is kept.
  `NoOverlap` counts holds. The booking's page (`/book/stay/{reference}`, signed) shows
  each state: pay the deposit, confirming (it reloads itself), failed (Try again, Choose
  other dates), confirmed, hold ended.
- **A released hold is `released`, not `cancelled`.** Nobody cancelled it, "only Cancel
  booking cancels" stays literally true, and the owner can tell an abandoned payment from a
  cancellation on the timeline (grey, not red). `NoOverlap`'s `Unless` and the booking
  pages' free nights take both. A rule (`holds belong to payments`) lets only the
  application's code confirm or release a hold, and keeps a released booking released.
- **The workflow** waits on an inbox for the booking's token: the provider's payment, or
  the guest's "Choose other dates", until the hold's own expiry (measured from
  `run.StartedAt()`). Paid: it confirms with `payment_ref` and `deposit` as
  `System("Payments")`, and the confirmation mail's listener reacts to held → confirmed.
  Otherwise it releases with a note in the changeset. It then listens an hour more and
  refunds any payment that comes late (a second tab, a webhook just after the deadline),
  with the step's key as the refund's idempotency key. Runs therefore stay "waiting" in
  Settings → Jobs for an hour after their booking is decided.
- **The deposit is the first night**, the rest on arrival; "Your stay" says both. Private,
  `SetByCode` fields: `deposit`, `payment_ref`, `refund_ref`, `hold_expires_at`, and
  `confirmation_sent` and `pre_arrival_sent`, which the mail jobs write so History shows
  "(job)" and the pre-arrival schedule is idempotent.
- **The pretend provider** (`fakepay/`, its routes and view) keeps a checkout encrypted with
  `APP_KEY` in its page's address, so it needs no table; its page says it is a
  demonstration and asks for no card; its webhook is a queued job posting to the
  `workflow.WebhookURL`, retried like a provider's; its refunds are deterministic from the
  idempotency key. Its page's words are the provider's, not site strings.
- **Refund deposit** is a record action (danger, asks first) on a confirmed or cancelled
  booking with an unrefunded deposit; it calls the provider, then writes `refund_ref`. The
  front desk is not granted it.
- **Mail and the report.** The pre-arrival email (09:00, two days ahead, one job per booking,
  unique per booking and checked again before sending) and the arrivals report (06:00, to
  Site settings' email) are scheduled. Laravel Go's scheduler counts in UTC, so the tasks
  run hourly with a `When` on the house's hour in the server's time zone. The guests' email
  words moved to site strings (an "Emails" section, the confirmation's too); the report is
  for the house and keeps its words in its view. `workflow:recover` runs every minute,
  `workflow:prune` daily.
- **Running it.** `.env.example` sets `QUEUE_CONNECTION=database` and `CACHE_STORE=database`
  (shared by the three processes); `make dev` builds once and runs the server, `queue:work`
  and `schedule:work` together. `make fernhallow-check` runs a worker and the scheduler too,
  with two-minute holds, and covers the payment's states and the provider's page with axe.

Not done: a real provider's integration (the README says what to replace); a hold's expiry
shown live on the page (it says the time); members (phase 5) seeing their holds.

### After the release review (2026-12-18)

The 0.3 release review found the payment pattern wrong in reproducible cases (findings
1–8 and 10–13; finding 9 was core's and fixed separately). The starter is copied for real
money, so the pattern changed rather than patched. Still nothing in core.

- **A payment is a fact, recorded once, apart from the booking's state.** The webhook is a
  route of the application's own (`POST /webhooks/fakepay`), not a workflow resume URL: a
  signed address authenticates the link only, never the amount or the event. It checks the
  provider's signature on the raw body, fetches the payment from the provider and compares
  it, then records it in the application's own `fernhallow_payments` table by the
  provider's payment ID (`InsertOrIgnore`), before anything is decided.
- **One decision function, under the booking's row lock.** `Settle` locks the booking's
  row (`LockForUpdate`) and decides from what is recorded: a payment captured before
  `hold_expires_at` for the frozen deposit confirms; any other is refunded with
  `RefundKey(paymentID)`, one key per payment across the process, the sweep and Refund
  deposit; a payment the booking already has is a replay, never refunded; a confirmation the
  rules refuse (a calendar import since) refunds and releases in a savepoint; an ended or
  given-up hold is released. The deadline is the provider's capture time, with two
  minutes' grace for a webhook in flight before release.
- **The workflow is the fast path.** It waits on its inbox and calls `Settle`; it no longer
  listens an hour for late payments (the webhook settles inline when no process owns the
  token), so runs finish with their booking. A sweep every minute settles undecided
  payments and stale holds, continues past failures and returns them all.
- **Fakepay models a real provider**: its own table of payments with pending delivery,
  events signed per delivery (`Fakepay-Signature: t=…,v1=…`, five minutes' tolerance),
  re-sent for three days by a scheduled task until acknowledged, `Retrieve`, and refunds
  that are idempotent by key and refused for another key once refunded.
- **The quote is frozen** on the booking (`rate`, `deposit_due`, with `total`), set by the
  hook that sets the total, and used by checkout, the pages and the emails.
- **Release never meets capacity**: "stay fits the room" checks capacity only when the
  room or guests change.
- **Links follow their guest**: each signed address carries a key made with the app key
  from the booking and the guest's name and email, so a reassigned booking's old page, Pay
  and Release links fail; they expire after 30 days, and the expired page offers a
  confirmed stay's guest a fresh link by email (the confirmation, which now carries one),
  at most every ten minutes. A derived key rather than a stored random token keeps the
  admin free of a secret field; it rotates whenever the guest changes.
- **Mail rechecks before sending**: the confirmation only for a confirmed or checked-in
  stay and once (Resend confirmation carries its own key); the pre-arrival email only for
  the day it was queued for (`pre_arrival_sent` clears when the stay moves). Each email's
  ID is derived from what it is for, so a retried delivery reuses it as the mailer's
  idempotency key (Resend).
- **Local times**: the house's daily tasks run every minute through `AtHouseTime`, which
  runs them once per house date from their local time, remembered in the shared cache.

Not done: a concurrent test of the row lock (laraveltest runs each test in one transaction,
so two connections cannot race in a feature test; the ordering cases are tested, the lock
is in `Settle`); a real provider's integration (the README lists its steps).

### After the payments re-review (2026-12-18)

The re-review found four high and three medium problems left, and five of the first
review's findings only partly fixed (4, 6, 10, 11 and 12). Each is fixed with a test that
fails without it (`tests/feature/rereview_test.go`). Still nothing in core.

- **A booking has a revision** (`revision`, private, set by code), which the "booking
  quote" hook counts up when the guest's name or (case-folded) email, the room, the dates
  or the number of guests change, compared with the booking as it was. Everything a
  payment depends on is bound to it: the guest's links (their key is made from the booking
  and its revision, no longer from the guest's name and email), the checkouts (recorded in
  `fernhallow_checkouts` with the revision when Pay opens them, and expired at the
  provider by an `AfterWrite` hook once the booking changes or is held no more), and so
  each payment, which confirms only if its checkout is the booking's at its revision now.
  The booking form sent again with its key goes to the booking only while it is still the
  guest and stay the form asks for. A counter rather than a fingerprint: changing a
  booking back does not revive its old links. The cost: when the house moves a confirmed
  stay, the guest's old link stops working; Resend confirmation sends a new one.
- **Repricing compares values**, not the presence of fields: the admin sends every field it
  shows, so a note edited after a rate rise kept the date and repriced the quote.
- **A refund is a decision first.** `Settle` records it on the payment's row (key, reason,
  `refund_status` decided) in its transaction and asks the provider only after the commit;
  the answer is recorded as pending, succeeded (then the booking's `refund_ref`) or failed;
  the sweep asks again, with the same key, about decided and pending refunds. A payment
  with a refund decided is never accepted afterwards. Refund deposit records its decision
  in the action's run and refunds after it commits. With a real provider a refund can
  succeed while the site's transaction then rolls back; recorded first, the decision
  survives. An hourly `ReconcilePayments` lists the provider's payments of the last week
  and records any the site never heard of, for webhooks the provider stopped retrying.
- **The grace holds in either order**: a payment taken after the hold's end is refunded but
  no longer ends the hold, so one taken in time and delivered later still confirms. The
  booking's page renders from the recorded payments: while one is undecided, or the hold's
  grace runs, it says it is confirming (a new "ending" state, which reloads itself); a
  payment refunded on the booking's latest checkout while it is held says so at once,
  with Pay; a released hold says a payment was refunded rather than "Nothing was taken".
- **A confirmation checks the room again**: "stay fits the room" checks the guests against
  the room on held → confirmed (not the total, which is the frozen quote); refused, the
  payment is refunded and the hold released with the rule's words in the note. Release
  stays unconditional.
- **Each email delivery is a row** (`fernhallow_emails`, keyed by the booking and what it is
  for), with the ID Laravel Go's mailer gave it and, until sent, the rendered email: a
  retry sends the very same email (Resend refuses a key reused with other words), and the
  words are dropped once it is sent. A renewal's key is random, so two bookings renewed in
  one second no longer share an ID. New links: one every ten minutes and three a day per
  booking, five a day per email address, only for a confirmed stay until its last day.
- **Fakepay is a Laravel Go package** (`fakepay.Package` in `Packages`), which brings its
  tables, page, routes, webhook job and scheduled task, so the application registers none
  of it and a real integration removes one line. Its checkouts are rows (the page's
  address carries the ID), so the site can expire one; `Refund` reports a status;
  `Recent` lists payments. The README's real-provider steps say what each part becomes.

Not done: a real provider's refund webhooks (`refund.failed` after success is described in
the README, not modelled by Fakepay); a failed refund is logged and reported once by the
sweep or the call that learns it, not shown in the admin.

## Note, 2026-12-18: payments for 0.4, after the second re-review

Part 3 is now 0.4's ([the note above](#note-2026-12-18-phase-4-part-3-moves-to-04)),
ported onto 0.3.0 unchanged. The second re-review found four problems left, and three of
the first re-review's findings (2, 4, 5) and two of the original review's (6, 10, 12) only
partly fixed because of them. Each is fixed with a test that fails without it
(`starters/fernhallow/tests/feature/rereview2_test.go`, and core's
`store/write_lock_test.go`).

- **A kept email goes only where it is meant.** Each delivery's row keeps whom it is for
  (the address, in lower case) and what it was made from, its basis: for a guest's email
  the booking's revision, for the arrivals report a hash of what it says. Before a kept
  email is sent again, both are compared with the booking and the settings as they are:
  one for another address or another revision is never sent; a new email, with an ID of
  its own, replaces it (only if the row is still the one read, so two runs do not both
  replace it), or, when the job finds it no longer wanted (the booking cancelled or gone,
  the stay moved, no report address), it is given up (`suppressed_at`) and its words
  dropped. The confirmation, the pre-arrival email and the report share the one helper.
- **Two edits at once never share a revision (core).** On PostgreSQL two updates of one
  record could both read it before either wrote: both counted the same next version, a
  `BeforeWrite` hook working from `e.Previous` (Fernhallow's revision) gave both the same
  value, and the second overwrote the first's columns. The store now locks the record's
  working row (`SELECT … FOR UPDATE`) before it reads the record for an update, a delete,
  a publish, an unpublish or a change of owner, so the second write waits for the first
  to commit and works from what it wrote. This fixes it for every hook, not only
  Fernhallow's, and keeps last-writer-wins for writes without `_version` (a write with it
  is refused as stale, as before, now reliably). SQLite runs one write at a time and is
  unchanged. Locking rather than a conditional update was chosen because a write that
  loses the race should still succeed, as it does on SQLite, not fail with a conflict the
  application's code would have to retry. The test runs two transactions in a fixed order
  without sleeps: the first stops in its hook having read the record, and the test goes on
  once the second either reaches its hook (the lost update) or waits on a lock in
  `pg_locks`.
- **A refund counts once it is done.** The booking's page reads how each payment's refund
  stands: being refunded (decided, or pending at the provider), failed, or refunded. While
  one is not done it says the payment is being refunded and updates itself; a failed one
  says the provider could not return it and gives the house's address; neither offers Pay,
  and `Pay` sends nobody to the provider while a payment is unsettled or a refund
  unresolved. A deposit whose refund is not done counts as paid in the balance, with a
  line saying it is being refunded (or could not be). A released hold says "Nothing was
  taken" only when every checkout it opened was closed unpaid at the provider: a checkout
  the provider says was paid (`fernhallow_checkouts.paid`), or one not closed, without a
  recorded payment says no payment has reached the site and that one which does is
  refunded.
- **A refund is recorded on the payment and the booking together.** `recordRefund` writes
  the provider's answer on the payment and, once the refund is done, the booking's
  `refund_ref`, in one transaction under the booking's lock (the order `Settle` takes), so
  a failed booking write leaves the refund decided for the sweep to ask about again. The
  sweep also records on its booking any refund its payment has and it lacks
  (`repairRefunds`), for one written apart before.

Removed as unneeded: `refunded` (folded into `recordRefund`), and `PaymentState`'s
`Refunded`/`DepositRefunded` booleans, which counted a decided refund as done.

For the owner to confirm:

- **Core, no new public API, one behaviour change:** every update, delete, publish,
  unpublish and change of owner on PostgreSQL takes a row lock on the record before it
  reads it (`findForWrite`, unexported). Concurrent writes of one record now queue rather
  than overwrite; writes of different records are unaffected.
- **Fernhallow:** the site strings `refunding_heading`, `refunding_text`,
  `refund_failed_heading`, `refund_failed_text`, `expired_refunding`,
  `expired_refund_failed`, `expired_maybe`, `deposit_refunding` and
  `deposit_refund_failed`; the booking page's states `refunding` and `refund_failed`;
  `content.PaymentState` now `Refund`, `LatestRefunded`, `DepositRefund`, `Unheard` and
  `Unresolved()`, with `content.Refunding`, `content.RefundFailed` and `content.Refunded`;
  the columns `recipient`, `basis` and `suppressed_at` on `fernhallow_emails` and `paid`
  on `fernhallow_checkouts`, folded into their tables' first migrations as none of these
  tables was ever released (a database made from the `payments-0.4` branch needs
  `migrate:fresh`).

Not done: a kept email whose job failed for good keeps its words until the job is retried
(Settings → Jobs) or removed; a failed refund is still shown to the guest and logged, not
in the admin.

## Note, 2026-12-18: the payment machinery moves into Pannier

**Status: accepted** by the owner on 2026-12-18, with every recommendation below.

**Why.** A starter is copied once and never updated (ADR 0037). Fernhallow's payment code
is the hardest code Pannier has shown: it took three reviews and a core fix to get close,
and each review found ways to lose a guest's money or tell them the wrong thing. If it
ships as starter code, every site made from Fernhallow keeps that day's version, and a
later fix reaches only new sites. Code people copy for real money should be code that an
upgrade reaches. What is general in it (about 1,500 of its 2,400 lines, Fakepay included)
moves into Pannier; what is Fernhallow's stays.

**What does not change.** Pannier still takes no money, stores no card data and ships no
real provider, and no provider's library becomes Pannier's dependency. The site still
calls its provider. "Payments stay the application's" (above) is amended only so far that
the bookkeeping around a provider moves into Pannier, where it can be fixed for everyone.

**The package.** `github.com/panniercms/pannier/payments`, inside Pannier's module, so it
is released and upgraded with Pannier, and compiled into a site only when the site imports
it. It covers one-off payments for a record (a deposit, a full payment) and full refunds of
them. Not subscriptions, partial refunds, disputes or payouts.

What moves from the starter:

- **The ledger.** `pannier_payments` and `pannier_checkouts`, created only for an
  application that sets `Config.Payments` (as the workflow tables are for
  `Config.Workflows`). A payment is recorded once, by the provider's payment ID, against a
  record and the record's revision; a checkout against the same. Today:
  `fernhallow_payments`, `fernhallow_checkouts`, `ReceivePayment`, `RecordCheckout`.
- **Settlement.** One function decides each payment under the record's row lock: accept it,
  or refund it because it came after the hold ended, the record changed since the
  checkout, or the application's confirmation check refuses it (a room made smaller).
  Today: `Settle`, `decide`, `accept`.
- **Refunds as recorded decisions.** Decided and stored before the provider is asked; the
  provider's answer stored on the payment and the record together; pending, failed and
  missing ones asked again by a sweep; payments whose webhook never came found by
  reconciliation. Today: `decideRefund`, `refundNow`, `recordRefund`, `repairRefunds`,
  `ReconcilePayments`, `SweepHolds`.
- **The hold workflow.** A record created held, a deadline, a workflow that settles on the
  provider's event or releases at the deadline. Today: `HoldBooking`, `setHoldExpiry`,
  `startHold`.
- **Fakepay**, as `payments/fakepay`: the pretend provider, so tests and starters still run
  with no account anywhere.
- **The state a page shows.** What has been paid, refunded, is being refunded or could not
  be refunded, for a record. Today: `PaymentsOf`, `PaymentState`.

What stays in Fernhallow: the bookings collection, its price and deposit, its pages and
words, the emails' contents, the arrivals report, the rule that a stay must still fit the
room, and the Refund deposit action (which calls the package).

**The application's side.** The site gives the package a provider and says how its records
take part:

```go
type Provider interface {
	NewCheckout(ctx context.Context, c Checkout) (id, url string, err error)
	ExpireCheckout(ctx context.Context, id string) error
	Payment(ctx context.Context, id string) (Payment, error)
	Recent(ctx context.Context, since time.Time) ([]Payment, error)
	Refund(ctx context.Context, paymentID, amount, key string) (Refund, error)
	VerifyWebhook(r *http.Request) (Event, error)
}
```

A Stripe or Mollie adapter is these six methods over the provider's own library, in the
site's code. The guide shows a Stripe one in full; Pannier does not ship it. Each
collection that takes payments names its status values, its hold field, its revision and
its reference fields, and may give a check that runs before a payment is accepted.

**Questions for the owner**, each with a recommendation (all accepted as recommended):

1. **Move the general payment code into Pannier as `pannier/payments`, released with
   Pannier?** Recommended: yes. A separate module would version apart from Pannier and add
   a second thing to upgrade.
2. **Only one-off payments and full refunds, nothing else?** Recommended: yes. It is what
   a deposit, a ticket or an order needs, and anything more is a payment platform.
3. **Six-method provider interface, Fakepay in Pannier, no real adapter shipped?**
   Recommended: yes. A real adapter would make a provider's library Pannier's dependency.
4. **Also move the email check (a kept email is sent only to its intended recipient, from
   the record's current revision) into Pannier's mail, for every application?**
   Recommended: yes. It was the review's most serious finding, and any application that
   emails about a record that can change needs it. It is not tied to payments.
5. **Also move the guest links bound to a record's revision (`GuestKey`, `GuestLink`)?**
   Recommended: not in 0.4. They are small and Fernhallow's own; revisit if a second
   starter needs them.
6. **Show a record's payments and refunds in the admin?** Recommended: not in 0.4. The
   record's private reference fields and the logs are enough to start, and an admin panel
   needs its own design.

**Effect on 0.4.** The work moves from the starter into the package without changing what
it does, and Fernhallow then uses the package. Every existing test stays, the package gets
its own tests on SQLite and PostgreSQL, and the independent review follows the move, so
it reviews what ships. 0.4 grows by that move, about one agent's task.

## Note, 2026-12-18: pannier/payments built

The owner confirmed the public API below on 2026-12-19.

The move [accepted above](#note-2026-12-18-the-payment-machinery-moves-into-pannier) is
built. Fernhallow's general payment code is now `github.com/panniercms/pannier/payments`,
its pretend provider `payments/fakepay`, and its kept-email check `pannier.SendMailOnce`
([docs/payments.md](../payments.md)). Fernhallow keeps the bookings collection, its price
and deposit, pages, words, emails, the arrivals report, guest links and Refund deposit, and
declares how bookings take part (`content/holds.go`). Every rule the reviews forced holds
in the package; Fernhallow's feature tests pass with only names, imports and table names
changed, and the package has its own tests (`payments/payments_test.go`, SQLite and
PostgreSQL), as does the mail check (`tests/mail_once_test.go`).

**How it plugs in.** `pannier.Config.Payments` is an interface (`pannier.Payments`, with
one method returning `pannier.PaymentsParts`), so the root package never imports
`payments`, and a site that takes no payments does not compile it. `payments.New` returns
the value to give it. From it Pannier takes the payments' hooks (after the application's),
the hold's workflow (registered beside `Config.Workflows`), the ledger's migrations (with
the workflow tables, only when payments are set), the scheduled tasks and the webhook's
bare route. Writes to records go through the local API as `System("Payments")` (or "Holds
sweep"), so permissions, validation, rules, `via` and history hold as before.

**Changes from Fernhallow's code**, each mechanical or needed to make it general:

- Names: `content.Settle` → `Collection.Settle`; `ReceivePayment` → `payments.Receive`;
  `SweepHolds` → `payments.Sweep`; `ReconcilePayments` → `payments.Reconcile`;
  `RefundBookingDeposit` → `Collection.RefundPayment` (the note is the caller's);
  `PaymentsOf`/`PaymentState` → `Collection.State`/`State` (`DepositRefund` is
  `OwnRefund`; the refund states `Refunding`, `Unrefundable`, `Refunded` keep their
  values); `Nudge(…, HoldReleased)` → `Collection.GiveUp`; `HoldBooking`
  (`fernhallow.hold-booking`) → `payments.Hold` (`pannier.payments.hold`), its runs'
  attribute named after the collection's singular ("booking"); the refund key's prefix
  `fernhallow.refund.` → `pannier.payments.refund.`.
- Tables: `fernhallow_payments` → `pannier_payments` and `fernhallow_checkouts` →
  `pannier_checkouts`, with `collection` and `record_id` in place of `booking_id` and the
  refund columns folded into the first migration; `fernhallow_emails` →
  `pannier_mail_deliveries` (`about` in place of `booking_id`), created for every install;
  Fakepay's tables carry `collection` and `record` in place of `booking`. None was
  released: a database made from the `payments-0.4` or `payments-port` branch needs
  `migrate:fresh`.
- The webhook is Pannier's bare route at `Config.WebhookPath` (Fernhallow keeps
  `/webhooks/fakepay`), no longer a web route without CSRF; the provider's `Checkout`
  carries it for a provider that takes one per checkout. A signed event for a payment the
  provider does not have is now 400 (it was a 404 through an unmatched error).
- `Pay` opens the checkout through `Collection.OpenCheckout`, which reads the record again
  and refuses (`ErrNotPayable`) a record not held, past its hold, or with a payment
  unsettled or a refund not done: the rule "Pay sends nobody to the provider meanwhile" is
  the package's.
- The confirmation check: `Collection.Check` runs before a payment is accepted; Fernhallow's
  is "the room still sleeps the guests" (`stillFits`). Its "stay fits the room" rule still
  checks the same on held → confirmed, so a hold confirmed by other code is checked too.
- Notes: the package's are generic, with the collection's singular and the amount field's
  label ("Paid for a booking that no longer exists", "not the deposit due"), so
  Fernhallow's read as before; `GaveUpNote` and `RefusedNote` keep its "The guest chose
  other dates." and "Paid, but the stay could not be confirmed…".
- Scheduling: Pannier schedules the sweep (`pannier payments sweep`), reconciliation
  (`pannier payments reconciled`), `workflow:recover` and `workflow:prune` for an
  application with payments; Fernhallow no longer schedules them.
- Fakepay's page says "where things stand" and "what it was for" rather than "booking", and
  shows the currency's sign (`Price`, for `Pounds`).

**The exact new public API, for confirmation:**

- Root package: `Config.Payments`; `type Payments interface{ PaymentsParts() PaymentsParts }`;
  `type PaymentsParts struct{ Check, Hooks, Workflows, Migrations, Schedule, Routes }`;
  `(*Pannier).Payments() Payments`; `type MailDelivery struct{ Key, About, To, Basis, Make }`;
  `SendMailOnce(ctx, MailDelivery) (bool, error)`; `GiveUpMail(ctx, key)`;
  `GiveUpMailAbout(ctx, about)`; the table `pannier_mail_deliveries`.
- `payments`: `Config{Provider, Collections, WebhookPath}`; `New`, `MustNew`, `From(ctx)`;
  `(*Payments).Provider()`, `.Collection(name)`, `.PaymentsParts()`;
  `Collection{Name, Status, Held, Confirmed, Released, HoldExpires, Revision, AmountDue,
  Paid, PaymentRef, RefundRef, Reference, Currency, HoldFor, Check, GaveUpNote,
  RefusedNote}` with `Settle(ctx, by, id, gaveUp)`, `GiveUp(ctx, id)`,
  `OpenCheckout(ctx, id, Checkout)`, `RecordCheckout(ctx, id, record, amount)`,
  `State(ctx, record)`, `RefundPayment(ctx, record, note)`;
  `Provider` (`NewCheckout`, `ExpireCheckout`, `Payment`, `Recent`, `Refund`,
  `VerifyWebhook`); `Checkout{Collection, Record, Amount, Currency,
  Description, Merchant, SuccessURL, CancelURL, Expires, Webhook}`; `Payment{ID, Checkout,
  Collection, Record, Amount, Currency, Status, CapturedAt, Event}`; `Event{ID, Type,
  Payment}`; `Refund{ID, Status}`; `State{Undecided, Refund, LatestRefunded, OwnRefund,
  Unheard}` with `Unresolved()`; `RefundState` (`Refunding`, `Unrefundable`, `Refunded`);
  `Hold{Collection, RecordID}`; `Receive`, `Sweep`, `Reconcile`, `RefundKey`,
  `RefundDecided`, `Webhook`; the constants `Captured`, `PaymentSucceeded`,
  `RefundPending`, `RefundSucceeded`, `RefundFailed`, `Grace`, `ReconcileAfter`,
  `WebhookRoute`, `SweepTask`, `ReconcileTask`; the errors `ErrNoPayment`, `ErrRefunded`,
  `ErrCheckoutPaid`, `ErrNotPayable`, `ErrRefundNotMade`; the tables `pannier_payments`
  and `pannier_checkouts`; the route `POST /webhooks/payments` by default.
- `payments/fakepay`: `Package` (a `payments.Provider` and a Laravel Go package), `Retrieve`,
  `Refund`, `Secret`, `Signature`, `VerifyEvent`, `DeliverPending`, `Show`, `Pay`,
  `Decline`, `DeliverWebhook`, `Checkout`, `Payment`, `Event`, `Page`, `SignatureHeader`,
  `Tolerance`, `GiveUpAfter`, `Captured`, `Succeeded`, `ErrSignature`, `ErrRefunded`,
  `ErrNoPayment`; its tables `fakepay_payments` and `fakepay_checkouts`; its routes under
  `/fakepay/checkout`.

The Provider's six signatures are the note's, unchanged.

Not done: as the note above recommended, the guest links (question 5) stay Fernhallow's,
and the admin shows no payments panel (question 6). A provider's refund that fails after
it succeeded (Stripe's `refund.failed`) is not modelled; the guide says so.

## Note, 2026-12-19: payments review fixes, part A

For the owner to confirm: the public API changes listed at the end.

An independent review of `pannier/payments` at `e61c09d8` held 0.4. This part fixes its
findings 1–8 and 12–15 (the payments package, Fernhallow and the Stripe guide); part B
fixes 9–11 (`SendMailOnce`, and the store's lock order on PostgreSQL). Each fix has a test
that fails without it (`payments/review_test.go`, Fernhallow's
`tests/feature/review_fixa_test.go`).

1. **Only this site's payments.** `Config.Site` (required) marks the site's checkouts at
   the provider, as `Checkout.Site` in its metadata, and comes back as `Payment.Site`. The
   webhook and `Reconcile` follow one policy: a payment without the mark is acknowledged
   and ignored, never recorded or refunded; one with it, on a checkout the site recorded in
   `pannier_checkouts` for that collection and record, is recorded and settled (a known
   obsolete checkout is still refunded); one with it that matches nothing is logged as an
   error and kept with the outcome `unmatched`, neither accepted nor refunded, for a person
   to look at at the provider (docs/payments.md, "A payment left for a person").
2. **A refund's state apart from creating it**, within the six methods: `Provider.Refund`'s
   contract now says it looks the refund up first (by the key it writes in the refund's
   metadata, or a refund the payment already has, made another way) and creates one only
   when there is none. No method changes. `ErrRefunded` now means "refunded already, and
   the refund not found": Pannier keeps the refund unresolved and asks again, never marks
   it failed. Fakepay returns the payment's one refund whatever the key.
3. **The revision the payer was shown, all the way.** `OpenCheckout` and `GiveUp` take it;
   `OpenCheckout` refuses another, records the checkout under the record's lock only while
   the record is still at it, and expires the new checkout at the provider otherwise. The
   hold's inbox carries the revision with a give-up, and settlement releases only at it.
   The page after paying is at an address for that revision (Fernhallow's guest key), so a
   booking changed meanwhile shows the payer nothing.
4. **Drafts and aliases** are refused at start-up: a payable collection with drafts, three
   statuses that are not all different, or one field named for two roles.
5. **`RefundPayment` checks the ledger** under the record's lock: the payment is the
   record's, in that collection, accepted, for the record's `Paid` amount in the
   collection's currency, or `ErrNotItsPayment` and the provider is not asked. A payment the
   ledger never saw (a seed's) is still entered first as the record's.
6. **Terminal refund states stay terminal**: an answer updates only a refund decided or
   pending; the record is given the refund its payment has, so the repair still works.
7. **Stripe** (the guide): cards only (`AllowedPaymentMethodTypes`), the time a payment
   succeeded from its charge's balance transaction (when Stripe booked the funds), never the
   PaymentIntent's or charge's creation, and reconciliation by the Checkout Sessions
   completed rather than by PaymentIntent creation time.
8. **Guest emails' basis** is the revision and a digest of what the email says, the money
   included (deposit, its reference, total, balance), so a kept email about an old balance
   is replaced after a refund.
12. **`Receive` is internal** (`receive`), and checks the site's mark, a captured status
    with its time, the ID's length, and the checkout, collection, record, amount and
    currency against a recorded checkout before inserting; a malformed payment is not
    inserted, so a corrected replay is taken. `Settle` is narrowed to `Settle(ctx, id)`.
    `RecordCheckout` stays, documented as a trusted low-level call for tests and
    applications that open checkouts themselves. Fakepay's handlers are unexported; its
    other exported functions are documented as the provider's API, trusted, for tests.
13. **The Stripe setup** (the guide) is a `*Stripe` configured from
    `laravel.Options.Configure` with Laravel Go's loaded environment (`env.Require`, and an
    empty value refused), never `os.Getenv` at package init; it refuses currencies without
    two decimals and holds over 24 hours, and pins the webhook to `stripe.APIVersion`
    (`ConstructEvent` checks it; `WebhookEndpoint` creates the endpoint at it).
14. **One snapshot** for a page's state: `State` reads the payments, then the checkouts, and
    a checkout counts as heard from only if its payment is among the payments read.
15. **No outside requests in tests**: the payments' fixture and every Fernhallow test client
    install Laravel Go's HTTP fake with stray requests prevented; the delayed-webhook test
    answers the delivery with a controlled 503.

The Stripe adapter compiles against stripe-go v87.3.0 but has not been run against a Stripe
account; the guide says so, with a test-mode checklist. Fakepay's tables gain a `site`
column, in their unreleased migrations: a database made from the `payments-port` branch
needs `migrate:fresh`.

**Public API changes, for confirmation:**

- `payments.Config.Site` (new, required); `Checkout.Site`, `Checkout.Revision` and
  `Payment.Site` (new fields).
- `Collection.OpenCheckout(ctx, id, revision, Checkout)` and
  `Collection.GiveUp(ctx, id, revision)` take the revision; `Collection.Settle(ctx, id)`
  loses `by` and `gaveUp`.
- `payments.Receive` is removed (internal); `ErrNotItsPayment` is new; `ErrRefunded`'s
  meaning changes as in 2.
- `payments/fakepay`: `Show`, `Pay`, `Decline` and `ErrRefunded` are removed (unexported or
  dropped); `Checkout` and `Payment` gain `Site`.

## Note, 2026-12-19: payments review fixes, part B

The review of `payments-port` (findings 9 to 11) found three faults outside the payments
package: in `SendMailOnce`, and in the order PostgreSQL locks are taken. Each fix has a
PostgreSQL test that fixes the interleaving with no sleeps (a write held in a hook or a
mailer) and fails without the fix.

**9. `SendMailOnce` claims a delivery before sending.** Two new nullable columns on
`pannier_mail_deliveries`, `claim` and `claimed_until`, in a migration of their own
(`2026_12_19_000100_add_claim_to_pannier_mail_deliveries_table`), so a database made from
the branch needs no `migrate:fresh`. A run claims the delivery in one conditional write:
on the kept email, only while it is unsent, unclaimed and for the same recipient and basis
(so the basis is checked again as it is claimed); or with a new email that replaces an
obsolete or given-up one, only if nothing changed it meanwhile. The claim lasts ten
minutes; the mailer's call gets nine (a context deadline), so a live run never outlasts
its claim. On success the row is marked sent, its words dropped and the claim cleared; on
the mailer's error the claim is given back at once. A claim is a lease, not a row lock
held across the mailer's call: on SQLite a transaction open for the call would stop every
write to the database while the mailer answered. A run that died mid-send leaves a claim
that runs out; the next run sends the same email with the same ID, so the transport's
idempotency covers only that case, and only if the transport honours the ID (Resend does;
SMTP does not). Giving up (`GiveUpMail`, `GiveUpMailAbout`) is the same kind of
conditional write: it skips a claimed delivery and then returns an error naming how many
are being sent, so its job tries again and finds them sent, or given back.

Recipients: **refused, not overwritten.** After rendering, the email must go to
`MailDelivery.To` alone: a mailable whose `Message` adds To, CC or BCC is refused with
`queue.Fail` (the job does not retry; it would fail the same way). Overwriting would drop,
silently, a copy the developer wrote on purpose (a BCC to the house, say), which they would
only find out about from a guest; refusing fails the first test that sends it. A kept email
whose recipients are not the delivery's alone (one kept before this check) is treated as
obsolete and replaced, never sent.

**10 and 11. One lock order** (docs/hooks.md, "Locks"): a release's row, then the records'
working rows (several at once by collection name, then ID, all before the first is
written), then a record's schedules, then the rest. Every decision is made after the lock.
Concretely: the scheduler locks the record's row before it claims the schedule, and checks
"a newer version was published since" on the locked record (a delete held the row and then
waited for the schedule: SQLSTATE 40P01); setting and cancelling a schedule lock the
record's row first too; a release (publish, schedule, revert) locks its items' rows right
after its own and before its blockers, conflicts and the previous published versions are
read; a due release, and a failed one, lock the release before its schedule, as scheduling
and unscheduling do; `PublishAll` locks every record first, in that order, then publishes
in the caller's order; `TransferRecords` goes through collections by name and locks each
collection's records before moving the first. Hooks that write other records are the
caller's to order; the guide says what to expect.

**Finding 11 and 0.3: the review is right.** A probe on `v0.3.0` (a due schedule held in
its publish hook after deciding, a newer publish committing meanwhile, then the schedule
going on) put the older title live and left the record's `_version` at 5 with its history
at 6. In 0.3 nothing locked the record, so the check and the write could straddle another
publish. The CHANGELOG lists it under Fixed as also in 0.3. The deadlock of finding 10
came from the row lock added on the branch; whether 0.3 could deadlock the same pair by
another path (its delete and its scheduler also wrote the published row and the schedule
in opposite orders) was not tested.

**For the owner, public API and behaviour:**

- No new exported names. `SendMailOnce`, `GiveUpMail` and `GiveUpMailAbout` keep their
  signatures (none was released).
- Behaviour: `SendMailOnce` returns an error while another run is sending the same
  delivery, and refuses (with `queue.Fail`) a mailable that names recipients of its own.
  `GiveUpMail` and `GiveUpMailAbout` return an error when a delivery is being sent (they
  give up the others). Fernhallow's jobs already return these errors for a retry.
- On PostgreSQL, `SetSchedule`, `CancelSchedule`, `PublishAll`, release publish, schedule
  and revert, and `TransferRecords` now lock the records they touch before reading them; a
  concurrent write of one of those records waits for them. A release blocked by a publish
  that committed while it waited is refused with its conflict, as it would have been had
  it started later.
- `pannier_mail_deliveries` gains `claim` and `claimed_until`.
- docs/payments.md ("Mail about a record that can change") should say the same as
  docs/background.md does now: one run at a time, recipients of its own refused, and the
  same ID sent once only by a mailer that honours it. It was another agent's file in this
  round and is left as it was.

## Note, 2026-12-19: payments re-review fixes

The re-review of `payments-port` at `8be2c1b4` held 0.4 on eight findings. Each fix below has
a test that fails without it (in `payments/rereview_test.go`, `tests/mail_once_test.go`,
Fernhallow's `content/mail_check_test.go` and `tests/feature/rereview3_test.go`); the
interleavings are fixed with hooks (the provider's `NewCheckout` and `Refund`, a mailer that
holds its first send, `Make` and `Check`), with no sleeps, and run on SQLite and
PostgreSQL.

**1. Imports are left out of 0.4 (the smaller option).** `RefundPayment` no longer enters a
payment the ledger never recorded: it returns `ErrNotItsPayment`, and the provider is not
asked. A reference on a record proves nothing about whose payment it is, and a separate
verification step (asking the provider for the payment, checking the site's mark, the
collection and record, the amount, the currency and the capture) is a new public call to
design and test; it can come later if sites need it. The guide says imported and seeded
payments are refunded at the provider. Fernhallow's Refund deposit turns the error into a
message on the action ("Refund it in the payment provider's dashboard"); the demo
content's two deposits are such payments.

**2. Giving an email up wins over a replacement in flight; `MailDelivery.Check`.** The
write that replaces a kept delivery now takes it only as it was read: the same ID, still
unsent and unclaimed, and with its words still kept (or still dropped, for one given up
before). An email's ID is new each time it is made, so this is the generation the finding
asked for without a new column: `GiveUpMail` during `Make` drops the words, the replacement
finds no row, and its run returns an error. A later run, for a fresh request, may still
replace a delivery given up; whether the email is still wanted then is business state the
table cannot know, so `MailDelivery.Check` (new, optional) runs in the claiming transaction,
after the row is claimed and before the email goes, for the first email, a retry and a
replacement, and an error from it claims and sends nothing. Fernhallow's guest emails lock
the booking's row in it, read the booking and the settings again, and compare status,
recipient and basis with what the job read, so a cancellation or a corrected address waits
for the claim or refuses it.

**3, 4 and 8. The Stripe adapter is out of 0.4 (the owner's decision).** docs/payments.md
no longer has Stripe code. In its place, "What an adapter must do": set and return the
site's mark; report captured only with a verified success time, taken from one field in both
`Payment` and `Recent` (not a balance's booking time, which can fall after the hold); look
refunds up before creating one; treat a refund as done when succeeded refunds cover the
payment, in whatever order the provider lists them, and never report failure beside a
success; verify signatures and the exact API version, compared in full. The test-mode
checklist stays, generalised, and the guide says a full Stripe example will follow once it
has run against a Stripe test account. The `Provider` interface's comments say the same.
In the package (the second half of 4): `recordRefund` returns the refund as recorded, and
`refundNow` logs and errs from that, never from the provider's answer, so a stale "failed"
after the sweep recorded success logs neither "refund it another way" nor an error.

**5. Malformed amounts and currencies.** `receive` checks a payment's amount (digits, a
point, two digits, no sign, no leading zero) and currency (three capitals) before anything
is inserted. One that fails is not recorded: the webhook answers 400 and `Reconcile` returns
an error, so the provider's next delivery, or the next reconciliation, records it once the
adapter reports it properly. Its checkout, if the site's, is marked paid (the existing
`paid` column), as is the checkout of a payment kept aside as unmatched because it was
reported for another record: that record's `State` then has `Unheard` and `Unresolved()`,
so its page never says nothing was taken and `OpenCheckout` refuses another payment.
`Unresolved()` now also means "a page known to be paid whose payment is not recorded" (an
unexported part of `State`, so no new field).

**6. `OpenCheckout` reads the payments again under its final lock**, and expires the page
it had made when it refuses. `receive` now records a payment in a transaction holding the
record's row lock (the same lock order as Settle: the record, then the ledger), so a payment
recorded while the provider made the page is seen by that recheck, or comes after the
checkout is recorded and is settled as usual.

**7. The mail claim starts at the claiming write**, after `Make`, so a slow render no longer
eats the lease. After the claim commits, the run hands the email to the mailer only if the
claim has more than a minute left, with a context deadline at the claim's end less a minute;
otherwise it gives the claim back and returns an error. The guide says a transport that
ignores its context's end needs the email's ID as an idempotency key.

**For the owner, public API and behaviour:**

- New: `MailDelivery.Check func(ctx context.Context) error` (optional). No other exported
  name is added or removed.
- `RefundPayment` returns `ErrNotItsPayment` for a payment the ledger never recorded,
  instead of entering it as accepted; `ErrNotItsPayment`'s doc says so.
- `State.Unresolved()` is also true while a payment page of the record is known to be paid
  and its payment is not recorded; `OpenCheckout` refuses then too, and rechecks under the
  lock.
- A payment whose amount or currency is not canonical is answered 400 by the webhook and
  is an error from `Reconcile`, not recorded; the `Provider` doc states the formats and ID
  limits.
- `SendMailOnce`'s claim lasts ten minutes from the claiming write (not from the start of
  the call), and a replacement made while the delivery was given up returns an error.
- docs/payments.md: no Stripe adapter; "What an adapter must do" and a generalised
  checklist instead.

## Note, 2026-12-19: the payments recheck's four fixes

The recheck of the re-review fixes (`5b8a963e`) found the two serious findings fixed and
judged the payments ready for 0.4 after four small fixes, made by the main session, each with
a test that fails without it:

- **Refund deposit's refusal no longer sends the house to the provider's dashboard as if the
  payment were this booking's.** The reference may be another booking's: the message says
  nothing was refunded, that it may be another booking's, and to check at the provider that
  the payment is this booking's, for this amount, and not refunded already, before refunding
  it there (`TestAnotherBookingsPaymentIsNotRefundedHere`).
- **The booking's page waits** (`paying`) whenever the payments are unresolved, including a
  payment page known to be paid whose payment could not be recorded, on its own address and
  on the one a failed attempt returned to: it neither offers Pay nor says nothing was taken
  (`TestAPaymentNotYetRecordedKeepsThePageWaiting`).
- **An amount with more digits than a record's decimal field holds** (`schema.DecimalDigits`)
  is malformed, refused before it is recorded and left retryable like the others.
- **A refund the provider reports succeeded or pending without its ID** is not recorded: the
  sweep asks again (`payments.ErrRefundWithoutID`, new public API, for the owner to confirm)
  (`TestARefundWithoutItsIDIsAskedAgain`). The guide's "What an adapter must do" now requires
  a stable, non-empty refund ID (the covering refund's, the same each time), says partial
  coverage is `RefundFailed` with nothing created, that `RefundFailed` is final, and lists
  the event's fields Pannier compares with the provider's own record (ID, site, checkout,
  collection, record, amount, currency, and captured).


## Note, 2026-12-19: the last API additions confirmed; 0.4 released

The owner confirmed `payments.ErrRefundWithoutID` and `MailDelivery.Check` as they are, and
0.4 was released with `pannier/payments`. Its limits stay as recorded above: one-off
payments, full refunds, two-decimal currencies, no collections with drafts, no imported
payments, and no full Stripe example until one has run against a Stripe test account.

## Note, 2026-12-20: payment models, a second payment, partial refunds, and providers without a list

**For the owner to agree before it is built.** Planning a rebuild of a WordPress villa site
on Pannier found four gaps in `pannier/payments` (gaps 2, 3 and 4 of that inventory, and the
choice of how a booking is paid). The owner agreed they belong in Pannier and asked, of the
ways a booking can be paid, "why not all of these to be possible?" They can be: the
package gives the mechanics, and the site chooses.

### 1. Payment models, chosen by the site

| Model | Paid online | Today |
| --- | --- | --- |
| **Full price** | the total, when booking | works: `AmountDue` is any amount the site freezes |
| **Deposit, balance on arrival** | a deposit; the rest at the desk | works: what Fernhallow does (`Stay.Deposit`, the first night; `Balance` shown and in the arrivals report) |
| **Deposit, balance online later** | a deposit; the balance by a due date, from a link in a reminder | needs a second payment on the record (section 2) |
| **Enquiry** | nothing when asking; the owner confirms, then optionally asks for a payment | the confirmation is site code today; a payment after it needs section 2 |

**What is Pannier's and what is the site's.** `pannier/payments` knows nothing of models.
It gives three mechanics: a held record paid once before its hold ends (today), payments
due later on a confirmed record (section 2), and refunds of part of a payment (section 3).
Each model is a way of using them, in the site's code:

- *Full price* and *deposit on arrival* are the site's `AmountDue`.
- *Deposit, balance online* is the first payment for the deposit, then a later part,
  `balance`, with its amount and due date frozen on the booking.
- *Enquiry* creates the booking in a status of the site's own (`requested`, beside Held,
  Confirmed and Released, which the package allows), with no hold. The owner's **Accept**
  action confirms it, with the collection's rules checked as for any write, and, if the site
  takes a payment, the booking then has a later part due, as a balance has.

**How a starter lets the owner choose.** Fernhallow's settings single gains a "Payments"
card:

| Field | What |
| --- | --- |
| `payment_model` | select: "The full price, online", "A deposit online, the rest on arrival", "A deposit online, the rest online before arrival", "No payment online: guests ask, you confirm" |
| `deposit_rule`, `deposit_percent` | "The first night" or "A percentage of the total" |
| `balance_days` | "The balance is due this many days before arrival" |
| `reminder_days` | "Remind the guest this many days before it is due" |

A booking freezes its model, deposit due, balance due and balance due date when it is made
(fields `SetByCode`, as its quote is today), so changing the settings changes new bookings
only. A booking made after its balance would be due takes the full price at once. With no
provider configured, only the enquiry model is offered, and `pannier:doctor` says why.

**Per collection or per record.** Per site in the settings; frozen per record; and per
collection where a site has two (rooms on a deposit, events paid in full), since each
`payments.Collection` is declared on its own. A per-room choice is site code if a site wants
it; Fernhallow will not.

### 2. A second payment on one record

**Today** a record has one hold, one amount due, one accepted payment (`Paid`,
`PaymentRef`) and one refund (`RefundRef`). Settle refunds any other payment: after the
hold, for another revision, for another amount, or once the record is not held.

**The design: later parts, declared beside the first payment.**

```go
var BookingPayments = &payments.Collection{
	Name: "bookings", AmountDue: "deposit_due", Paid: "deposit", Currency: "GBP",
	// Payments due once the booking is confirmed.
	Later: []payments.Part{{
		Name:       "balance",
		AmountDue:  "balance_due",    // decimal, frozen by the site
		DueBy:      "balance_due_by", // date and time, optional: for the site's reminders and pages
		Paid:       "balance_paid",   // decimal, written by the payments
		PaymentRef: "balance_ref",    // text, written by the payments
	}},
}
```

The first payment keeps the collection's own fields, so every site written for 0.4 is
unchanged. A part's fields are checked at start-up as the first payment's are (each must
exist, of the right kind, `Private` and `SetByCode`, no field named twice).

- **Holds do not change.** Only the first payment has a hold. A later part is payable while
  the record is **Confirmed**, the part is unpaid, and no payment of the record is
  unresolved (`State.Unresolved()`).
- **Opening a page.** `OpenCheckout(ctx, id, revision, payments.Checkout{Part: "balance",
  …})`: a new field, empty for the first payment. The page is for the part's amount due at
  the record's revision, and stops taking payments after `HoldFor` (the page's life, since
  there is no hold to end), so a link in an email opens a fresh page each time.
- **The ledger.** `pannier_checkouts` and `pannier_payments` gain a `part` column (text,
  default `""`), so every existing row is a first payment. A payment takes its checkout's
  part when it is recorded.
- **Settle** decides a payment by its part. For the first, the rules of today. For a later
  part, it is accepted when the record is Confirmed, the checkout was recorded for that
  part at the record's revision now, the part is unpaid, and the amount and currency are
  the part's; it writes the part's `Paid` and `PaymentRef`. Otherwise it is refunded, with a
  note naming the part ("Paid the balance for a booking that is no longer confirmed, and
  refunded."). `Check` runs for the first payment only. A balance paid after its `DueBy`
  is accepted: the due date is the site's, for reminders and for deciding to cancel, never
  a reason to refuse money for a booking that stands (question 3).
- **Pages closed.** The hook that expires open pages when the revision changes or a record
  is held no more also expires a later part's open pages when the revision changes or the
  record leaves Confirmed (a cancellation).
- **State** is unchanged in shape: its fields already cover every payment of the record
  (`Undecided`, `Refund`, `Unheard` and `Unresolved()`); what each part has paid is on the
  record. `LatestRefunded` keeps meaning the record's latest checkout.
- **The Provider does not change.** The part is Pannier's own record of the checkout, as the
  revision is. An adapter may carry it in metadata; Pannier goes by its ledger.
- **Reminders and links are site code**: a daily task like Fernhallow's pre-arrival email
  finds confirmed bookings whose balance is unpaid and due within `reminder_days`, sends
  one email each through `SendMailOnce` (its basis the revision and the amount due), with
  the booking's signed link, whose page offers **Pay the balance**. A balance still unpaid
  at its due date is listed in the arrivals report for the owner to act on. The starter
  never cancels on its own (question 4).

**Public API.** `Collection.Later []Part`; `Part{Name, AmountDue, DueBy, Paid, PaymentRef}`;
`Checkout.Part`; the `part` columns; the refund notes for later parts. No Provider change.

**Tests**, on SQLite and PostgreSQL: a deposit, then a balance, each recorded and accepted
once; a balance paid before the deposit confirmed, for another amount, on a page of an
older revision, after a cancellation, twice from two tabs, each refunded with its note; a
balance after its due date accepted; a balance page expired on a change of dates and on a
cancellation; a webhook and reconciliation deciding a balance alike; a 0.4 ledger migrated
with every row a first payment; a collection without `Later` behaving exactly as before
(every existing test unchanged); Fernhallow's four models end to end, the reminder sent
once, and the settings frozen per booking.

### 3. Partial refunds

**Today** a refund is the whole of a payment, one per payment, keyed `RefundKey(paymentID)`,
its state on the payment's row; an adapter's `Refund` treats a payment as refunded once
succeeded refunds, made any way, cover it.

**The design.**

```go
// Refund decides a refund of one of the record's accepted payments: Part "" is the first
// payment, or a Later part's name; Amount "" is all of it not yet refunded.
err := BookingPayments.Refund(ctx, rec, payments.RefundOf{
	Part: "", Amount: "150.00", Note: "Cancelled 20 days before arrival: half the deposit back.",
	Expect: "0.00", // what the record says is refunded already, as the person was shown it
})
```

- **Amounts.** At most what is left of the payment: its amount less every refund decided
  and not failed. More is `ErrRefundTooLarge`. `Expect` (optional) is the record's refunded
  amount the caller saw; if it is not the same under the record's lock the call returns
  `ErrRefundsChanged`, so a form sent twice refunds once. A record action's `Ask` shows a
  question but carries nothing into its run, so an action cannot pass `Expect` from what
  its dialog showed. **Cancel** needs none (a second run finds the booking cancelled, and
  its `When` refuses it); **Refund…** with an amount does, and gets it if a run refuses a
  record changed since its dialog opened, a small change to actions (question 7).
- **`RefundPayment(ctx, record, note)` stays**, as `Refund` with the first payment and the
  whole remainder.
- **The ledger.** A new table, `pannier_refunds`: `key` (the provider's idempotency key, the
  primary key), `payment_id`, `collection`, `record_id`, `amount`, `currency`, `note`,
  `status` (decided, pending, succeeded, failed), `decided_at`, `attempts`, `ref`,
  `finished_at`. A refund of the whole remainder is keyed `RefundKey(paymentID)` as today,
  so two requests for "the rest" make one refund; a partial refund is keyed
  `RefundKey(paymentID) + "." + n`, its number among the payment's refunds, given under the
  lock. The migration copies each existing refund from its payment's row with its key, so
  the provider finds the same refunds; the payment's refund columns stay, unread, for one
  release. The sweep asks again about every refund not finished, from this table, as it
  does today from the payment's row.
- **The record.** A new optional field, `Refunded` [amount_refunded]: the refunds decided and
  not failed, added up (needed for a partial refund; `Refund` with an `Amount` refuses a
  collection without it). `RefundRef` keeps the reference of the refund that completes the
  payment, as today. `State.Refund` and `OwnRefund` keep their meaning, the least finished
  refund, so a page says "on its way" until every refund is done.
- **The Provider.** A 0.4 adapter must never be asked for part of a payment: its `Refund`
  looks for any refunds covering the *whole* payment, and would report a partial one as
  failed or pending. So partial refunds go through a new optional interface:

  ```go
  // PartialRefunds is a Provider that can refund part of a payment.
  type PartialRefunds interface {
  	// RefundPart refunds amount of a payment, once, under key, and says how that
  	// refund stands. It looks for the refund made with key (in its metadata) first
  	// and reports that one only; refunds made another way never count for it. Before
  	// making one, it checks that the provider can still refund amount, and returns
  	// ErrRefundTooLarge, making nothing, if not.
  	RefundPart(ctx context.Context, paymentID, amount, key string) (Refund, error)
  }
  ```

  A provider without it gets `ErrNoPartialRefunds` for any refund of less than the whole
  payment, and `pannier:doctor` says partial refunds are off. A refund of the whole of a
  payment that never had a partial one still goes through `Refund`, with today's rules
  (a refund made in the dashboard is found and counts).
- **A cancellation policy is site code.** Fernhallow's **Cancel** action works out what
  goes back from the settings (for example "everything up to 30 days before arrival, half
  up to 14, nothing after"), says it in `Ask` ("Under the policy, £150 of the £300 paid goes
  back to Ada Lovelace."), cancels and calls `Refund` in the same run. **Refund deposit**
  becomes **Refund…**, with an amount (at most what is left) and a reason.
- **The admin** shows the record's `Refunded` field and its notes in the history. A list of
  the record's payments and refunds is section 5, question 5.

**Public API.** `Collection.Refund(ctx, record, RefundOf) error`; `RefundOf{Part, Amount,
Note, Expect}`; `Collection.Refunded`; `PartialRefunds`; `ErrRefundTooLarge`,
`ErrRefundsChanged`, `ErrNoPartialRefunds`; `payments.Refundable(ctx, paymentID) (string,
error)`, what is left, for a page or an action's `When`; the table `pannier_refunds`.
`RefundDecided` keeps its meaning (a refund of the whole remainder is decided). `Refund`
in the Provider is unchanged.

**Tests**: two partial refunds and then the rest, each made once at the provider, with
retries and the sweep asking again; a refund above what is left refused; `Expect` refusing
a second submission; a partial refund pending while another succeeds, and the page's state;
a provider without `PartialRefunds` refusing part and refunding the whole; a refund made in
the dashboard counted for a whole refund and not for a keyed partial one; `ErrRefundTooLarge`
from the provider leaving the refund failed for a person; the migration of 0.4 refunds with
their keys, and the provider finding them; fakepay refunding part of a payment; Fernhallow's
policy at each boundary day in the house's time zone.

### 4. Providers without a list or reliable webhooks

Greek bank gateways may send the payer back to the site with a signed result, post a
notification that is not retried, and have a status query by order but no list of
payments. Which of these Eurobank's has is not known yet (the inventory's question 4 to the
villa's owner). Today `Provider` needs `Recent` (hourly reconciliation) and `VerifyWebhook`.

**The design: what a provider cannot do becomes optional, and a provider must offer at least
one way to find every payment of the site's checkouts.**

- `Recent` moves to an optional interface, `payments.Lister`, and `VerifyWebhook` to
  `payments.Webhooks`. An existing adapter still has both methods and satisfies both, so
  it keeps working unchanged; Pannier finds them by type assertion at start-up.
- New optional interface, `payments.CheckoutLookup`:

  ```go
  // CheckoutPayment returns the payment taken on one of the site's payment pages, or
  // ErrNoPayment while it has none. Its Payment is held to the rules of Payment.
  CheckoutPayment(ctx context.Context, checkoutID string) (Payment, error)
  ```

- **Reconciliation by checkout.** With `CheckoutLookup` and no `Lister`, `Reconcile` asks
  about each checkout the site recorded in the last week with no payment recorded and not
  closed unpaid (a page that `ExpireCheckout` closed cannot have been paid): five minutes
  after it was opened, then an hour, six hours, a day, then daily for the week. That finds
  every payment on the site's own pages, which is all Pannier accepts.
- **The return.** Pannier serves `GET` and `POST /payments/return/{checkout}`
  (`Config.ReturnPath`, a bare route, as the webhook's). `OpenCheckout` gives the provider
  that address as the success and cancel addresses, and stores the site's own `SuccessURL`
  and `CancelURL` with the checkout. When the payer comes back, Pannier asks the provider
  about that checkout at once (`CheckoutPayment`), records and settles what it finds as the
  webhook would, then sends the browser on to the stored address. Nothing in the request is
  believed: it only says which checkout to ask about. This also makes Stripe's return
  quicker, so it is used whenever `CheckoutLookup` is there.
- **A gateway with no status query** but a signed result on the return: a further optional
  interface, `payments.ReturnVerifier` (`VerifyReturn(r *http.Request) (Payment, error)`),
  held to `VerifyWebhook`'s rules (signature, freshness, exact version), after which Pannier
  fetches nothing and believes the signed result.
- **At start-up**, Pannier refuses a provider with neither `Lister` nor `CheckoutLookup`:
  without one, a payment whose notice never comes is never found. `ReturnVerifier` alone is
  not enough, since a payer who closes the page before the return leaves no trace.
- **Before a hold is released**, Pannier asks, with `CheckoutLookup`, about each of the
  record's pages that is not closed unpaid. Today a page that `ExpireCheckout` reports paid
  makes the record wait (`Unheard`), but a payment that reaches the site after the release
  is refunded; asking first lets a payment taken in time confirm the booking instead.

**What safety is lost, and how it is kept.**

| Lost | Kept by |
| --- | --- |
| Webhooks: the site hears of a payment late, or only when the payer returns | the return route, the lookups' schedule, and asking before a release; `CapturedAt` still decides against the hold, whenever it is heard |
| A list: payments made with the site's mark on pages it never recorded (a page made by hand) are not found, so not kept aside as unmatched | nothing in Pannier; the guide says so, and such a payment shows in the bank's back office |
| A signed result in the browser can be replayed | each payment is recorded once by its ID; the checkout, amount and currency are compared with what Pannier recorded; a status query is preferred whenever there is one |
| A gateway that cannot expire a page (`ExpireCheckout` has nothing to call) | the page's own timeout, set when it is made, and Settle's refund of a late payment, as today; the adapter returns nil and the guide says what that costs |
| A capture time to the minute, or in local time | the adapter converts it to UTC from the gateway's zone; HoldFor long enough that a minute does not matter |
| A gateway with no refund call | the adapter returns `RefundFailed`, final, and the refund is made in the back office, as today for a failed refund |

**Public API.** `Provider` keeps `NewCheckout`, `ExpireCheckout`, `Payment` and `Refund`;
`Recent` moves to `Lister` and `VerifyWebhook` to `Webhooks` (both methods unchanged); new
`CheckoutLookup`, `ReturnVerifier`, `Config.ReturnPath` (default `/payments/return`, route
`pannier.payments.return`) and the `success_url` and `cancel_url` columns of
`pannier_checkouts`. Code that calls `Recent` or `VerifyWebhook` through a `Provider`
value breaks; no site's does, since Pannier is the caller.

**Tests**, with fakepay gaining modes that leave out its list, its webhooks or both: a
payment found on return, by the lookup schedule, and on asking before a release (confirmed,
not refunded); a payer who never returns found within the schedule; a forged or replayed
return changing nothing; the return sending the browser only to the stored address; a
provider with neither list nor lookup refused at start-up; with every capability, today's
tests unchanged.

The Eurobank adapter itself is site code (an M, with its sandbox), and is built once its
documentation and test credentials are in hand; the interfaces above should be checked
against it before they are released.

### 5. Questions for the owner

1. **Models as site code over three mechanics in the package, chosen in Fernhallow's
   settings and frozen per booking?** Recommended: yes. A `payments.Model` setting in the
   package is the alternative; it would have to know about deposits, arrival dates and
   enquiries, which are the site's.
2. **A second payment as later parts on the record (`Collection.Later`)?** Recommended:
   yes: one record, one lock, one history, and fields an owner recognises ("Balance paid").
   The alternative is a second collection of charges, each a payable record of its own,
   which needs no change in Settle but makes every booking two or three records kept in
   step under two locks.
3. **A balance paid after its due date is accepted?** Recommended: yes; the due date drives
   reminders and the owner's decision to cancel. The alternative is to refund it, as a late
   deposit is.
4. **The starter never cancels an unpaid balance by itself?** Recommended: yes; it lists it
   for the owner. An automatic cancellation after N days is the alternative, as a setting.
5. **Show a record's payments and refunds in the admin now?** (0.4's question 6.)
   Recommended: yes, a read-only list in the record's details rail (each payment, its
   part, amount, time, status and refunds, with the provider's references), since two
   payments and several refunds no longer fit in a few private fields. About 3 days more.
6. **Partial refunds through an optional `PartialRefunds`, and every refund moved to
   `pannier_refunds`?** Recommended: yes; a 0.4 adapter is never asked for part of a
   payment, and one table keeps the sweep to one path. The alternative keeps today's
   columns for whole refunds and a second table for partial ones.
7. **`Expect` against a refund sent twice, or record actions refusing a run on a record
   changed since the dialog opened?** Recommended: both: `Expect` for code and the API,
   and the action check for every action, which is worth having anyway. Check first
   whether actions already carry the record's version.
8. **`Recent` and `VerifyWebhook` as optional interfaces, with `CheckoutLookup` and the
   return route, refusing a provider with neither a list nor a lookup?** Recommended: yes.
   The alternative is a sentinel error from the two methods (`ErrNotSupported`), which
   changes no signature but leaves Pannier unable to tell at start-up whether every
   payment can be found.

### 6. Estimate and release

| Work | Days |
| --- | --- |
| Later parts: the ledger's `part`, Settle, `OpenCheckout`, closing pages, start-up checks, fakepay, tests | 5 |
| Partial refunds: `pannier_refunds` and its migration, `Refund`, `PartialRefunds`, the sweep, fakepay, tests | 5 |
| Providers without a list or webhooks: the optional interfaces, `CheckoutLookup` reconciliation, the return route, asking before a release, fakepay's modes, tests | 4 |
| Fernhallow: the settings card, the four models, enquiry and Accept, the balance reminder and Pay the balance, Cancel with the policy, Refund…, its tests and strings | 4 |
| The admin's payments list (question 5) | 3 |
| docs/payments.md, docs/applications.md, the upgrading notes | 1 |
| An independent review and its fixes (0.4 took four rounds) | 4 |

About **26 days**, L. The order is later parts first (the villa's terms ask for 50% and the
rest later), partial refunds next, then providers without a list once the Eurobank
documentation is in hand.

**Release: 0.7, not 0.6.** 0.6 already holds the removal of 0.5's deprecated names, steps 4
to 6 of the root split, form uploads (about 13 days) and now trailing slashes and the
missing pages log (about 10 days together). Adding about five weeks of payment work, which
needs its own review rounds, would hold everything else back, and the split's steps move
`site.go`, `seo*.go` and the forms while they are built. None of this is needed before the
villa's owner answers how they want to be paid and which gateway they have, so 0.7, as a
payments release on its own, loses nothing.

## Owner's decisions, 2026-12-21

The owner accepted every recommendation of the note of 2026-12-20 on payments: the four
payment models as site code over the package's mechanics; later parts on the same record,
paid after their due date if need be, never cancelled by the starter on its own; a read-only
list of a record's payments and refunds in the admin; `PartialRefunds` as an optional
interface with every refund in one table, guarded by `Expect` and by actions that refuse a
record changed since their dialog opened; `Recent` and `VerifyWebhook` optional, with
`CheckoutLookup` and the return route. Planned for 0.7, the later parts first.
