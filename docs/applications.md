# Applications

Pannier is for applications as well as sites: a guesthouse's bookings, a shop's orders, a
club's enquiries. The application writes Go; Pannier gives it storage, permissions,
history, the admin and the API for its records, as it does for articles and pages. The
design is [ADR 0050](adr/0050-applications.md), which builds it in phases. This page
covers phases 1 to 3, the building blocks every application needs first:

- [Data collections](#data-collections): records that are not content.
- [History that keeps changes only](#history).
- [Rules](#rules) checked in each write's transaction: `NoOverlap` and `CheckFunc`.
- [Sequences](#sequences): references such as `BK-2026-0042`.
- [Writes from the site](#writes-from-the-site): `IdempotencyKey` and `Owner`.
- [Record actions](#record-actions): buttons such as Check in, described in Go.
- [Views](#views): the timeline, bookings by room, beside the table.

Members, background work and retention follow in the later phases. Each is a general building block: an action is a button any collection can
declare, the timeline a view of any collection with a date range. The admin stays one
admin, whatever the records are.

The reference app in `app/` has an example: rooms and their reservations
(`app/content/bookings.go`).

## Data collections

```go
var Bookings = &schema.Collection{
	Name:       "bookings",
	Singular:   "Booking",
	Kind:       schema.Data,
	Group:      "Bookings",
	TitleField: "reference",
	Fields: []*schema.Field{
		schema.Sequence("reference", "BK-{yyyy}-{n:4}"),
		schema.Relation("room", "rooms", schema.Required),
		schema.Date("check_in", schema.Required, schema.Indexed),
		schema.Date("check_out", schema.Required, schema.Indexed),
		schema.Integer("guests", schema.Required),
		schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("held")),
		schema.Text("guest_name", schema.Required),
		schema.Email("guest_email", schema.Required, schema.Private),
	},
	Rules: []schema.WriteRule{
		schema.NoOverlap("room", "check_in", "check_out",
			schema.Unless(schema.Eq("status", "cancelled"))),
	},
}
```

`Kind: schema.Data` says the records are not content. Pannier holds the application to it
at startup, so the two never half-mix:

- **Refused**: `Drafts`, `SEO`, `SiteSEO`, `Tree` and `Single`, and with them review
  workflows, releases, publish schedules (which need drafts), live preview
  (`Preview.URLs` may not name a data collection, and `Preview.URL` leaves it out) and
  comments.
- **The same as any collection**: one table, planned and migrated by `pannier:migrate`;
  the REST API, the local API, OpenAPI (with `x-pannier-kind: data`), TypeScript and Go
  types, webhooks, roles with field rules and own grants, `Private` fields, filters,
  `Indexed` fields.
- **The admin**: the collection sits in its sidebar group like any other, opens the same
  table and editor, and shows no publish button or status, since nothing is published.
- **Links**: a link field without `Targets` does not offer data collections; name one in
  `Targets` to link to it.

A content collection without drafts may use rules, sequences and `ChangesOnly` too; the
kind is a statement of intent the boot check enforces.

## History

Every write still appends a version in the write's transaction: its number, who made it,
when, how (create, update, delete), its changeset and the **names** of the fields that
changed. What `History` decides is whether the version also keeps a snapshot of the
record:

| `History` | The version keeps | Read, compare, restore an earlier version |
| --- | --- | --- |
| `schema.FullHistory` (default for content) | the whole record | yes |
| `schema.ChangesOnly` (default for data) | who, when, which fields, not their values | no |

With `ChangesOnly`, Activity, "Last changed by", the audit log and export, webhooks'
changesets and `version.List` work as before; the snapshot is `nil` (JSON `null` in the
API). Reading one (`?version=`, `?at=`, `GetVersion`) or restoring one is refused with a
409 that says why, and the admin's History lists the entries without opening them, with
a note. A booking's guest details are then not copied into history for ever, and a busy
collection's version table stays small.

Choose `FullHistory` for data an editor must be able to roll back, such as prices or
rates. A collection with drafts always keeps full history: publishing, schedules and
releases read earlier versions whole. There is no option to skip versions: "who
cancelled this booking?" always has an answer.

A webhook's message about a `ChangesOnly` version carries the record as it is when the
message is made, or only its ID after a delete.

A deleted record of a `ChangesOnly` collection cannot be restored, and a role that reads
only its own records cannot reach a deleted one's history: the version that would say
who owned it holds no values.

## Rules

`Collection.Rules` are checked on every create, update and restore, for every caller
(admin, REST API, local API, agents), in the write's transaction, after the `BeforeWrite`
hooks and the database checks (unique values, related records). A refusal is an ordinary
validation error: a 422 with the message on a field in the API, a field error in the
admin, an `*store.InvalidError` in Go.

### NoOverlap

```go
schema.NoOverlap("room", "check_in", "check_out",
	schema.Unless(schema.Eq("status", "cancelled")))
```

No two records with the same `room` may have overlapping `[check_in, check_out)` ranges.
A range ends before its end, so a stay from the 12th to the 15th and one from the 15th
to the 17th do not overlap. `Unless` takes a [rule](rules.md) (`schema.Eq`, `schema.In`,
`schema.And` …): records it holds for are left out, and so is the record being written
when it holds for it, so a cancelled booking never blocks a room.

- The group is a relation or a field holding one plain value (text, select, integer,
  slug, email). Start and end are both dates, both date-times or both integers. None of
  them may be localized or have a `When` rule.
- Before it looks, Pannier locks the group: the related record's row (`SELECT … FOR
  UPDATE`), or for a plain value an advisory lock, on PostgreSQL. Two bookings of the same
  room at the same moment are checked one after the other, so exactly one commits; SQLite
  runs one writer at a time already. Different rooms do not wait for each other.
- The refusal is on the start field and names what is in the way:
  "Room 3 is already taken from 2026-05-12 to 2026-05-15 by BK-2026-0142." An end that is
  not after the start is refused on the end field.
- An update is checked only when it changes the group, the range or a field `Unless`
  reads, so editing a guest's name never trips over old data.
- Mark start and end `schema.Indexed`; `pannier:doctor` warns when they are not.

A PostgreSQL exclusion constraint was considered and set aside: it needs an extension,
has no SQLite equivalent, and its error does not say which booking is in the way.

### CheckFunc

Any other rule, in Go:

```go
schema.CheckFunc("guests fit the room", func(ctx context.Context, row schema.Row) error {
	var rooms []struct{ Sleeps int64 }
	if err := db.Table("rooms").Select("sleeps").WhereEq("id", row.Values["room"]).GetInto(ctx, &rooms); err != nil {
		return err
	}
	if g, _ := row.Values["guests"].(int64); len(rooms) == 1 && g > rooms[0].Sleeps {
		return store.Invalid("guests", fmt.Sprintf("The room sleeps %d.", rooms[0].Sleeps))
	}
	return nil
})
```

`row` has the collection, `Mode` (`schema.Create` or `schema.Update`), the record's `ID`
(empty on create), `Values` as they will be (for an update, the stored values with the
change applied), `Previous` and `Changed`. Queries made with `ctx` join the write's
transaction. Return `store.Invalid(field, message)`, `store.Conflict` or `store.Deny` as
from a hook; any other error, or a panic, stops the write as a `*store.RuleError` (a
server error) that names the rule. It is a `BeforeWrite` hook in a better place: after the
checks it can rely on, declared on the collection, and listed by `pannier:doctor` with the
NoOverlap rules.

Rules need a collection without drafts: a draft is not yet what the site shows.

## Sequences

```go
schema.Sequence("reference", "BK-{yyyy}-{n:4}") // BK-2026-0001, BK-2026-0002 …
```

A read-only text field that Pannier fills on create from a counter, for references that
guests, staff and payment providers quote instead of IDs.

- The pattern holds `{n}` or `{n:W}` (the number, padded with zeros to W digits, 1 to
  12) exactly once, and may hold `{yyyy}` or `{yy}`, the year the record is created in
  (UTC); with a year, the count starts again at 1 each year. Other text is kept as
  written.
- The counter is a row of `pannier_sequences`, locked in the write's transaction. Two
  creates at the same moment never get the same number; a create that fails gives its
  number back; a deleted record keeps its number, so numbers may have gaps but are never
  reused. Creates in one collection wait for each other at that row until they commit.
- The field is unique and indexed, and is filled before the `BeforeWrite` hooks, so a
  hook (or the confirmation mail) sees it. Input that sets it on create, or changes it,
  is refused; sending the stored value back is fine. A duplicate gets a new number; a
  restored deleted record (with `FullHistory`) keeps its own.
- The admin shows it read-only with "Filled in automatically when the record is
  created."; OpenAPI marks it `readOnly` and leaves it out of the input schema, and
  TypeScript makes it `readonly`.
- It cannot be localized, have a default or a rule, sit in a group or block, or belong
  to a single collection or one with drafts.

## Writes from the site

A booking is made by a visitor, not a staff member: the application's own handler
validates its form and writes as the system, with two options on `Create`:

```go
func book(r *web.Request) *web.Response {
	in, errs := validateBooking(r) // the application's own form
	if errs != nil {
		return inertia.Back(r).WithErrors(errs)
	}
	rec, err := pannier.From(r).System("Booking page").Collection("bookings").
		Create(r, map[string]any{ /* … */ "status": "held"},
			store.CreateOptions{IdempotencyKey: in.Key, Owner: guestID})
	var invalid *store.InvalidError
	if errors.As(err, &invalid) && len(invalid.Errors.Messages("check_in")) > 0 {
		// A NoOverlap refusal is a field error on check_in. Written as the
		// system, it names the other booking and its dates: show the
		// visitor the application's own message instead.
		return inertia.Back(r).WithErrors(map[string]string{"check_in": "That room is taken for these dates."})
	}
	if errors.As(err, &invalid) {
		return inertia.Back(r).WithErrors(invalid.Errors)
	}
	…
}
```

- **`IdempotencyKey`**: a second create with the same key returns the record the first
  one made, rather than a second booking: a form submitted twice, or a request retried.
  Put a random key in the form (at most 200 characters). Keys are kept per collection in
  `pannier_idempotency` for a day (`store.IdempotencyRetention`) and pruned daily. The key
  is claimed before the record is written, so on PostgreSQL a second send waits for the
  first to commit and then gets its record. The same key with different values is a 409,
  so a key cannot be used to read someone else's record. Once the record is deleted, the
  key makes a new one.
- **`Owner`**: the user who owns the new record (ADR 0043), by ID or `"user:<id>"`. It
  is `_owner` in the values, with its rule: setting someone else as the owner needs
  permission to update every record, which `System` has. Give it once, not also as
  `_owner`.

Rate limits are the application's, with Laravel Go's `rate` package, as the starters'
contact forms do. Payments stay the application's too (ADR 0050, "Payments stay the
application's").

## Record actions

A record action is a button on a collection's records, such as "Check in", "Mark shipped"
or "Refund", described in Go and drawn by the admin, as dashboard widgets are
([dashboard.md](dashboard.md)). It ships no JavaScript.

```go
pannier.Config{
	Actions: []pannier.Action{{
		ID:         "guesthouse.check-in",
		Collection: "bookings",
		Label:      "Check in",
		Icon:       "log-in",
		Tone:       pannier.ActionPrimary,
		Bulk:       true,
		When: func(ctx context.Context, c *pannier.Content, rec store.Record) bool {
			return rec["status"] == "confirmed"
		},
		Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
			_, err := c.Collection("bookings").Update(ctx, rec["id"].(string), map[string]any{"status": "checked_in"})
			return pannier.ActionResult{Message: "Checked in"}, err
		},
	}},
}
```

- **`ID`**: a prefix and a dot, then lowercase letters, digits and dashes. It names the
  action in roles, the API and the audit log; changing it takes it away from the roles
  that grant it.
- **`Label`**, **`Icon`** (one of `schema.ActionIcons` or a collection's icons) and
  **`Tone`**: `ActionPrimary` may take the editor's main button, `ActionDanger` goes last
  in the danger colour, the default sits in the menu.
- **`When`** reports whether the action applies to a record, read as the person: one that
  does not apply is neither shown nor run (running it anyway is a 409).
- **`Confirm`** asks first, with `{field}` and `{relation.field}` filled in from the
  record: `"Cancel {reference} for {guest_name} in {room.name}?"`.
- **`Ask`** computes a question for one record, or `""` to ask nothing: for a warning
  that holds for some records only. The Fernhallow starter's Check in asks "This stay
  starts on 19 December. Check in now?" on any day but the stay's first, and runs at once
  on the day. Its question takes `Confirm`'s place for that record; write it in the
  language `ctx` carries. The table asks each row its own question, and a selection is
  asked once, in the admin's words. A panic in `Ask` asks nothing.
- **`Fields`** are a small form in the same dialog: text, long text, email, number,
  boolean, select and date fields, checked as a collection's are, and given to `Run` as
  `ActionInput` (`in.String("reason")`).
- **`Bulk`** offers the action for the table's selection: it runs on each record on its
  own, and those it does not apply to are reported.
- **`Done`** is the message after a run whose result has none.

**Running one.** The admin's editor, the table's row menu, a selection and
`POST /api/v1/{collection}/{id}/actions/{action}` all go the same way: the person's role
must grant the action (below), the record is read as them, `When` must hold, the form's
values are checked, then `Run` runs inside one transaction Pannier opens. `c` acts as the
person who clicked, so every write it makes goes through their permissions, validation,
rules, hooks and history; a write that is refused fails the whole run, and nothing it wrote
stays. A panic rolls back too. To write as the system, use `c.System("Check-in")`: the
version is the system's, and the changeset still names the action and the person.
`ctx` carries the person's language (`i18n.LanguageOf`) for a message written at run time,
and joins the transaction, so `db.AfterCommit` waits for it, as the Fernhallow starter's
"Resend confirmation" does before it queues the email. The local API runs one with
`g.RunAction(ctx, principal, collection, id, action, input)`.

**Recorded.** Every write of a run shares one changeset whose origin is `via: action`,
with the action's ID and the person who ran it (`action`, `action_by`), which Activity and
`GET /audit` show. Each run, refused or not, is an `action.run` event with the action, the
record, its title and the message or the reason ([audit.md](audit.md)). A reason the
person gives can go with the change as its note: set `Note` on the origin
(`audit.OriginOf(ctx)`, then `audit.WithOrigin`) before writing.

**Roles.** Actions are a subject of their own: `@actions` for every action, including
ones added later, and `@actions/<ID>` for one, with the one permission `run`. The roles
screen lists them under Actions, so an administrator can take "Cancel booking" away from
the front desk without code. Every collection (`*`) does not cover them, the Public role
never holds them, and `pannier:role desk --allow @actions/guesthouse.check-in=run` grants
one from the command line ([permissions.md](permissions.md)).

**In the admin.** The same patterns as everywhere: for a collection with drafts, Publish
stays the main button and the actions are in its menu; otherwise the first primary action
that applies takes the main button's place beside Save, with the others in its menu,
destructive ones last after a separator. The table's row menu holds those that apply to
each row, and the selection bar the `Bulk` ones. An action waits for unsaved changes to be
saved. A run says what happened in a toast; a refusal (permission, `When`, a rule) is an
error toast, and the form's errors show under its fields.

**Fields the actions own.** A field that only actions should change, such as a booking's
status, takes `schema.SetByActions`:

```go
schema.Select("status", statuses, schema.Default("confirmed"), schema.Required, schema.SetByActions)
```

The editor shows it read-only (a select as the badge the table and the timeline use) with
"Changed by actions, from the button beside Save", and a new record takes the default. A
person's write through the admin, the REST API or an agent may not change it (a 422 on the
field); an action's `Run`, the application's own code, the seed, commands, publishing and
restoring still may. A duplicate starts at the default. A required field set by actions
needs a `Default`. Rules about which action may set which value, such as "only Cancel
booking cancels", stay a `CheckFunc` on the collection, as in the Fernhallow starter.

**Values the application works out.** A field whose value a hook or other code fills in,
such as a booking's total from the room's rate and the nights, takes `schema.SetByCode`:

```go
schema.Decimal("total", 2, schema.Label("Total (£)"), schema.SetByCode)
```

The editor shows the value, formatted as the table shows it (a dash until it is filled
in), with "Worked out by the application, not typed", rather than an input. A person's
write through the admin, the REST API or an agent may not set it (a 422 on the field):
on a create any value but the `Default`, on an update any value but the stored one, so
a form that sends the field back unchanged still saves. Hooks, actions, the
application's own code, the seed, commands, publishing and restoring still write it, and
a duplicate starts at the default for the hooks to fill in. The OpenAPI document marks it
`readOnly` and leaves it out of the input schema, the TypeScript types make it
`readonly`, and `describe_content` tells agents it is read-only. A required field set by
code needs a `Default`, since validation runs before the hooks. Fernhallow's booking
total and the reference app's reservation nights use it.

**Translated.** Labels, confirmations, `Done` and the form's fields are translated in the
application's files (`Config.AdminTranslations`) under `_action.<ID>.label`,
`_action.<ID>.confirm`, `_action.<ID>.done` and `_action.<ID>.<field>`; `pannier:translations`
writes the keys.

## Views

A collection may offer other views of its records besides the table. The timeline shows
records with a start and an end as bars, in lanes, with days across: bookings by room,
events by venue, shifts by person.

```go
var Bookings = &schema.Collection{
	Name: "bookings",
	// …
	Fields: []*schema.Field{
		schema.Relation("room", "rooms", schema.Required),
		schema.Date("check_in", schema.Required, schema.Indexed),
		schema.Date("check_out", schema.Required, schema.Indexed),
		schema.Select("status", []string{"held", "confirmed", "checked_in", "cancelled"},
			schema.OptionTones(map[string]schema.Tone{
				"held": schema.ToneWarning, "confirmed": schema.ToneSuccess,
				"checked_in": schema.ToneStrong, "cancelled": schema.ToneDanger,
			})),
		// …
	},
	Views: []schema.View{
		schema.Timeline("check_in", "check_out",
			schema.Lanes("room"), schema.LaneSort("position"), schema.LaneNote("Sleeps {sleeps}"),
			schema.BarText("{guest_name} · {guests}"), schema.ToneBy("status")),
	},
	DefaultView: schema.TimelineView, // or leave it out: the table stays the default
}
```

- **Start and end** are two date fields or two date-and-time fields, not localized. With
  dates a bar covers the days from the start up to the day before the end (a stay's
  nights), as `NoOverlap` compares ranges.
- **`Lanes`** (required) names a relation to one record; its collection's records, as the
  person may read them, are the rows. `LaneSort` orders them by one of that collection's
  fields (`"position"`, `"-position"`), else by title. `LaneNote` is a lane's second line
  from its record.
- **`BarText`** is what a bar says, with `{field}` filled from the record (a select by its
  option's label); the title follows in small type. **`ToneBy`** names a select field whose
  option colours the bar, with the field's tones.
- **`OptionTones`** gives a select's options a colour wherever the admin shows them as a
  badge: the table, the bars and the timeline's legend. The tones are `ToneNeutral`,
  `ToneStrong` (the identity's dark), `ToneAccent`, `ToneSuccess`, `ToneWarning` and
  `ToneDanger`. An option without one is coloured by the admin's guess from its word
  ("published" green, "draft" amber), else grey.
- **`DefaultView`** is the view the collection's page opens in. Every editor can switch,
  and the view is part of the address (`?view=timeline&from=2027-05-17`), so a bookmark
  keeps it.
- Pannier checks it all at start: fields that exist and are of the right kind, a lane note
  and sort that name the lanes' fields, at most one view of a kind, no views on a single
  collection. `BarText` and `LaneNote` are translated under
  `<collection>._timeline.bar` and `<collection>._timeline.laneNote`.

**What it reads.** Two weeks, from Monday of this week until an editor moves on. The
records come from the ordinary list query with the range added as two filters
(`filter[check_in][lt]=…&filter[check_out][gt]=…`) and the page's own search and filters,
so field rules, own grants and record authorisers apply as they do to the table, and
nothing new is exposed. A filter on the lanes' field keeps only those lanes. At most 1,000
records show in one range; the page says when there are more.

**Moving a bar.** Dragging a bar to another day or lane, Alt and the arrow keys on a
focused bar (← → a day, ↑ ↓ a lane, said aloud as the dashboard's moves are), or the
Move to… form (M, or the context menu) all send
`POST /admin/collections/{collection}/{id}/timeline` with the new start, end and lane. It
is an ordinary update of those three fields and nothing else: the person's permissions,
validation, rules and history apply, and `NoOverlap` refuses a move onto another stay with
its usual message, shown in a toast (or under the field in Move to…), and the bar goes
back. The message's dates are written as the admin writes dates in the person's locale
("from Dec 18, 2026 to Dec 21, 2026"; the REST API keeps them as ISO).

**The keyboard.** The timeline is a grid (`role="grid"`) and one Tab stop. Each free day
and each bar is a stop: ← → go day by day (a bar is one step), ↑ ↓ the same day in the lane
above or below (overlapping bars in one lane first), Home and End the lane's first and last
stop, Page Up and Page Down the previous and next two weeks. On a bar, Enter opens the
record in the usual editor, as a click does, and Alt+arrows and M move it. A day an
imported calendar blocks is a stop too, and says so.

**Creating from free days.** For someone who may create records in the collection (the
check of its New button), a click on a free day, a drag across free days in one lane, or
Shift+← → from a focused day chooses days, and Enter or the end of the drag opens a small
prompt beside them: the lane and the days, and **New …**, which opens the collection's own
New form with the lane and the days filled in
(`/new?prefill[room]=…&prefill[check_in]=2026-12-18&prefill[check_out]=2026-12-21`). The
prompt saves nothing, and Escape, Cancel or a click elsewhere drops the choice. A choice
stays in the lane it started in and stops before a record that holds the lane (as
`NoOverlap` counts them: a cancelled stay does not) or the days an imported calendar
blocks, and the prompt says where it stopped; when the timeline may not show everything
(more than 1,000 records, or blocked dates that could not be read), it says that too. Past
days can be chosen. The form is the ordinary one, so the save checks everything again;
each field filled in this way carries a **Filled in** mark until it is changed, the form
starts at the first required field still empty, and its way back returns to the same two
weeks. On a date-time timeline a day fills in midnight to midnight in the browser's time
zone, as the timeline places bars; the times are marked to adjust. The "No …" lane of
records without one never offers creation, and someone who may not create reads the free
days but cannot choose them. With no lanes yet, the empty timeline offers **New …** in the
lanes' collection to whoever may create there.

**A bar's card.** Pointing at a bar for a moment, or focusing it, shows a card with its
title, status, lane and dates, and the collection's table columns (`Columns`) other than
the lane, the dates and the tone, which the bar shows already. The values are written by
the server as the table writes them, and only those the person may read reach the page: a
private field or one a field rule hides is left out. Screen readers hear the same fields in
the bar's description.

**On a phone** (below 640 px) the timeline is one day's agenda: who arrives, who leaves,
who stays, and the lanes free that night, each free lane with a **New …** button for that
night (for someone who may create). A record the lane's `NoOverlap` rule leaves out (a
cancelled booking, with `Unless`) does not hold its lane there.

**On the dashboard** the same day is the **Today** widget, for any collection with a
timeline: who arrives, leaves and stays, and the lanes free, each row a link to its record
([docs/dashboard.md](dashboard.md#today)). A collection that opens in its timeline puts it
first on Home.

**Calendar sync.** A timeline may offer private iCal feeds of its records, per lane and for
the whole collection, and let each lane import other calendars (a booking site's), whose
dates its `NoOverlap` rule then refuses: `schema.CalendarFeeds` and `schema.CalendarImports`,
in [calendar-sync.md](calendar-sync.md).

Board and calendar views, by a select field and by one date, may follow if an
application asks for them.

## Migrating

`pannier:migrate` creates the tables: a data collection's table like any other, and
Pannier's `pannier_sequences` and `pannier_idempotency`. Record actions add four columns to
`pannier_changesets` (`action`, `action_by_kind`, `action_by_id`, `action_by_name`), in
Pannier's own migrations. Changing `History` needs no
migration: it changes what new versions keep. Versions written before keep their
snapshots, and those written with `ChangesOnly` stay without one.
