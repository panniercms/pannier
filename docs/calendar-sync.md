# Calendar sync

A collection with a [timeline view](applications.md#views) can share its records as iCal
feeds, and its lanes can import other calendars, whose dates are then blocked. A guesthouse
gives each room a feed for Airbnb or Booking.com to subscribe to, and imports their
calendars back so a room booked there cannot be booked here. The same works for venues and
their events, or staff and their shifts. The design is
[ADR 0050](adr/0050-applications.md), phase 4 (notes of 2026-12-15 and 2026-12-17).

Two-way sync with Google or Outlook through their APIs, and repeating events, are not part
of it: see [What it does not do](#what-it-does-not-do).

## Turning it on

Both are options of the timeline:

```go
Views: []schema.View{
	schema.Timeline("check_in", "check_out",
		schema.Lanes("room"), schema.BarText("{guest_name} · {guests}"),
		schema.CalendarFeeds(
			schema.FeedTitle("{reference}"),           // each event's SUMMARY; the record's title by default
			schema.FeedDescription("{guests} guests"), // its DESCRIPTION; none by default
			schema.FeedRole("front-desk"),             // the role new feeds read as; "viewer" by default
		),
		schema.CalendarImports, // lanes may import calendars
	),
},
Rules: []schema.WriteRule{
	schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled"))),
},
```

Pannier checks them at start: `FeedTitle` and `FeedDescription` fill `{field}` like
`BarText` and may not name a [private](permissions.md) field, nor may the timeline's start,
end and lane fields be private when it has feeds, since every event shows them and a feed is
read by calendar apps and booking sites; `CalendarImports` needs a `NoOverlap` rule on the
timeline's lanes and range, since that rule is what refuses a blocked date. No collection
may be called `calendars`.

Managing either needs the **Calendar sync** row of a role (`@calendars`): **Read** opens the
page, **Update** makes, rotates and revokes addresses and adds, fetches and removes
calendars. Like webhooks, it decides where the site's data goes, so "every collection"
does not cover it, only full access does, and the Public role can never hold it. The person
must also be able to read the collection, and a lane's feed and calendars are listed, and
can be changed, only by someone who may read that lane (as the timeline shows it to them:
its draft with preview, its published copy without). Each change, **Fetch now** included,
checks the permissions again inside its transaction.

## Where it is in the admin

**Calendar sync** is a page of the collection, opened from the timeline's toolbar (and the
foot of the agenda on a phone), at `/admin/collections/{collection}/calendar-sync`. It
lives there rather than in the lane's editor or under Settings because it is about the
timeline's lanes all together: a person compares the rooms' feeds and sees which calendar
fails from one page, and comes back to the timeline in one step. Its changes are versions
under `@calendar-feeds` and `@calendar-imports` and show in Activity, to whoever may read
calendar sync; an entry names its lane only to someone who may read the collection and that
lane, as they read it now.

The page lists the lanes as the timeline does, at most 300, and every lane with a feed or an
imported calendar besides, so their controls are always there. When it does not list every
lane it says so, with a search that finds lanes by title (`?q=` on the page's address).

## Feeds out

Each lane, and the whole collection, can have one feed: a private address such as

```
https://example.com/api/v1/calendars/pannier_cal_1_Qm9vay4uLg….ics
```

that Google Calendar (Add calendar → From URL), Outlook (Subscribe from web), Apple
Calendar (New calendar subscription) or a booking site's calendar import subscribes to.

- **The address is the secret.** Its token is made with 32 random bytes and stored only as
  a SHA-256 hash; the address is shown once, when it is made or rotated, as an API token
  is, in the page's flash, so going back through the browser's history does not show it
  again. **Rotate** gives a new one and stops the old at once, and needs a role that covers
  the feed's, as making it does; **Revoke** stops it, whatever role it reads as. The page
  shows its last four characters, when it was made and when a calendar last read it.
- **What it shows.** The feed reads through the ordinary list query as the role chosen when
  its address is made (the collection's `FeedRole`, among the roles the person's own role
  covers; never a full-access role), so field rules, own grants and record authorisers
  apply: a field the role may not read is empty in the text, a record it may not read is
  not there. The role must read the timeline's start and end and, for a lane's feed, the
  lane field, which the feed's list filters and sorts on: making or rotating a feed for a
  role that may not is refused, and a feed whose role has lost one since answers 404, as a
  feed whose role is gone does. It holds the records that end after 90 days ago and start before two years
  from now, at most 5,000 of those that hold their lane.
- **Nothing the maker could not read.** A role's permissions are not all that decides what a
  person reads: an application's own rules (a `RecordAuthorizer` that limits a manager to
  some rooms, a `FieldAuthorizer` that hides a field, an own grant) narrow it further, and a
  feed reads as the role alone. So someone whom such a rule narrows on the collection, or
  whose fields of the lanes are narrowed, may not make or rotate any feed of it; someone
  limited to some lanes may make and rotate the feeds of those lanes, but not the whole
  collection's, which names every lane. Ask someone whose access is not narrowed.
- **Its role, each time.** The role is looked up by name whenever the feed is read, and
  again once its body is written: one made a full-access role since, or the Public role, is
  refused (404), as is a feed revoked while it was read. Deleting a role revokes the feeds
  that read as it, with a version each, so a role made again under its name never opens an
  old address.
- **Nothing it did not ask for.** A `FeedTitle` that comes out empty (its fields hidden from
  the role) gives the collection's singular label ("Booking"), never the record's title in
  its place; without a `FeedTitle`, the title is the record's only when the title field is
  not private. `LOCATION` and the calendar's name carry the lane's title only when the
  lanes' title field is not private.
- **Cancelled records drop out.** A record that the lane's `NoOverlap` rule leaves out
  (`Unless`, a cancelled booking), decided on the stored values, is not in the feed rather
  than marked `STATUS:CANCELLED`. Booking sites block every event a calendar holds, so a
  cancelled stay left in would keep the room closed there.
- **The events.** `UID` is the record's ID (`<id>@<collection>.pannier`), so an app updates
  an event rather than adding another; `DTSTAMP` and `LAST-MODIFIED` are when the record last
  changed; `LOCATION` is the lane's title. Date fields give all-day events
  (`DTSTART;VALUE=DATE`), date-and-time fields UTC times. Text is escaped and lines folded
  at 75 octets, as RFC 5545 asks.
- **The response** is `text/calendar; charset=utf-8` with `Cache-Control: private,
  max-age=300` and an `ETag`, so a calendar that asks again with `If-None-Match` gets a
  304. An unknown, rotated or revoked address is a 404. Each IP address is limited as
  guests of the API are (`Config.PublicRateLimit`). The body has no `METHOD`: a
  subscription is a snapshot, not a scheduling message.
- **Logs and traces.** The token is the credential, so it leaves the request's path before
  anything else runs, routing included (the first middleware of Laravel Go's global stack),
  and everything after sees the address with the token's last four characters only
  (`/api/v1/calendars/pannier_cal_1_…Ab3x.ics`): the request log for any answer the address
  gives (the feed, 404, 405 for another method, 429 when throttled, an error), the span
  events Laravel Go makes of log lines, and an application's own `LogHandler`. This holds
  whether or not a collection offers feeds today: an address given out earlier is still
  polled. OpenTelemetry's request span is started before any middleware, with the path as it
  arrived; Pannier writes the redacted path over its `url.path` before the span ends, so an
  exported span carries the redacted form. Two things stay outside Pannier's reach: a
  middleware the application prepends to the global stack itself runs before Pannier's, so
  keep `/api/v1/calendars/` out of what it logs; and a proxy, load balancer or CDN in front
  keeps its own access log with the whole path: leave `/api/v1/calendars/` out of it, or
  keep that log as private as the feeds (in nginx, a `location /api/v1/calendars/` with
  `access_log off;`). Where a trace must never hold even the redacted path, give Laravel Go a
  `TracerProvider` (`laravel.Options.TracerProvider`) that leaves these spans out: a sampler
  decides when the span starts, before `http.route` is set (Laravel Go sets it as the span
  ends), so it must look at the starting `url.path` (it begins `/api/v1/calendars/`); a span
  processor, which sees the span as it ends, may look at `http.route`
  (`/api/v1/calendars/{token}`). Or turn the built-in exporter off
  (`OTEL_TRACES_EXPORTER=none`). An address that reached a log or trace before this was in
  place should be rotated.
- **Not in a feed:** the dates the lane's imported calendars block. A booking site would
  import them back as its own, and they could never be freed (see below).

## Calendars in

Each lane can import calendars: a booking site's export address (iCal, `.ics`, `https://`
or `webcal://`) and a name, such as "Airbnb", which the timeline and refusals show.

- **Fetching.** Adding a calendar fetches it at once; the `pannier:calendars fetch` task
  (`calendars.FetchTask`) then fetches each every 15 minutes (the scheduler runs it every five, on one server), and
  **Fetch now** at any time. A calendar that has not changed answers 304 to the `ETag` or
  `Last-Modified` it last gave.
- **The guard.** Fetches go through the same check as webhooks (`internal/netguard`, at dial
  time after the name is resolved): https only, never a private, loopback, link-local or
  cloud metadata address, no redirects (a redirect is a failure that shows where it
  pointed, by its scheme and host only; one kept by an earlier version whose scheme and host
  cannot be read, a relative target, is cleared by the upgrade), at most 2 MB in at most 20 seconds, no proxy. There
  is no setting to open it. The address is stored encrypted with `APP_KEY` (booking sites
  put a token in it, sometimes a short one); the page and the versions show its scheme and
  host only, and the logs say why a fetch failed without what the calendar's server
  answered. `pannier:reencrypt` moves the addresses to the current key after a rotation,
  and `pannier:doctor` names those only an old key, or no key, reads.
- **Reading.** A calendar is read only when its parts close in order and each is where RFC
  5545 puts it: one cut off, that ends while an event is open, that has an event anywhere
  but directly in the calendar (inside another event or an extension's part), or a `BEGIN`
  or `END` line that is not exactly `BEGIN:` or `END:` and a part's name (`BEGIN :VEVENT`,
  `END:VEVENT ` with a trailing space, a parameter: nothing is trimmed), is damaged ("a part of it is not closed, or is not
  where it may be") and keeps the last good copy rather than replacing it with less.
  Reading is bounded too: a line at most 256 KB once unfolded, at most 10,000 events
  (counting those it leaves out) and 80,000 parts, nesting eight deep, a `DURATION` with
  each unit once and in order, and ten seconds for the whole of it. A validator (`ETag`,
  `Last-Modified`) too long to keep, or with anything but plain ASCII, is dropped, so the
  next fetch is a whole one.
- **The newest fetch wins.** Each fetch claims a number before it reaches the network, with
  the calendar locked, and sends the address and validators of the row it claimed; it
  stores its result (a copy, a 304, an error) only if no newer fetch has claimed one since
  and the calendar and its lane still exist: a slow scheduled fetch never overwrites a
  newer **Fetch now**, the scheduler skips a calendar fetched since it listed them, and a
  calendar removed while it was being fetched stays removed. A copy read but not stored
  (the database refused it) is reported as such, keeping the last good one.
- **The last good copy.** Each event becomes a blocked range of the lane. A fetch that
  fails (an error status, a timeout, a body that is not a calendar) keeps the ranges it had,
  and the page says when the last good copy was taken and why the last fetch failed.
- **A calendar that keeps failing.** Once a calendar fails 24 hours or more after its last
  good fetch (or after it was added, if it never had one), `pannier:doctor` reports it, and
  the people who may manage it as Calendar sync lists it (update on calendar sync, read on
  the collection and on its lane) get one notification ("An imported calendar has not been
  fetched for over a day"), which leads to Calendar sync. The notice names no calendar: it
  stays in the inbox of whoever may read calendar sync, who may since have lost sight of the
  lane; the page says which one fails and why. The notice and the mark that it was sent are
  written together, so one that cannot be written, or that reaches no one (no one may manage
  that calendar today), is tried again at the next failure, and a good fetch in between ends
  the run. There is no other until it has been fetched again and
  then failed for another day. 24 hours rather than a number of fetches, so it does not
  depend on how often the scheduler runs, and long enough that a booking site's short
  outage tells nobody.
- **Blocked ranges.** The collection's `NoOverlap` rule on the lanes and range refuses a
  create, update or restore that overlaps one, from the admin, the API, an agent or the
  application's code, as it refuses a record in the way: "Room 3 is blocked by Airbnb from
  2026-12-19 to 2026-12-21." (dates as stored; to someone who may not read the room, "Room
  is blocked by an imported calendar for these dates", naming neither). The timeline draws them as striped
  "Blocked: Airbnb" bars, which are not records and take no focus; the phone's agenda lists
  them under Blocked; the Today widget does not count a blocked lane as free. A site's own
  availability reads them with `Pannier.CalendarBlocks`, as `calendars.Block`s (Fernhallow House's booking pages
  do), since `NoOverlap` would refuse the booking anyway; it returns every range, however
  many, in one query. The timeline shows at most 5,000 and says so past that, and the
  phone's agenda then (or when they could not be read, or when the day's records were cut
  short) says it cannot tell which lanes are free rather than counting them; it never counts
  free a lane the person may not read, whose blocked dates it does not ask for; with date-times it reads a day either side of its weeks,
  since the browser places them in its own zone. Without the blocked ranges' table
  (`pannier:migrate` not run, or its last migration not yet recorded), a write to a collection
  that imports calendars is refused rather than let through, and `Pannier.CalendarBlocks` and
  the Today widget return an error (`store.ErrBlocksUnavailable`) rather than every lane free.
- **Lane IDs.** A lane's ID is stored and compared lower case in calendar sync's tables:
  PostgreSQL reads a UUID in any case as the same record, so a feed, calendar or booking
  given an upper-case ID is the same lane's.
- **Migrations.** While calendar sync's migrations are incomplete (its tables in part,
  without a later migration's columns, or before Laravel Go's `migrations` table records its
  last migration, `2026_12_18_000030_canonicalize_pannier_calendar_lanes`, which puts old
  rows right: the columns can exist while it has not run, or after it rolled back), no feed
  is served, the blocked dates are unavailable (above), the scheduler fetches nothing and
  says why, deleting a lane or a role is refused rather than leaving its feeds and
  calendars behind, and `pannier:doctor` fails; `pannier:reencrypt` still moves the
  addresses. Run `pannier:migrate`.
- **Reading events.** All-day events keep their dates. With date fields, a timed event
  blocks every day it touches in the site's time zone (the server's, as for the
  scheduler); with date-and-time fields, an all-day event runs from midnight to midnight
  there. A `TZID` is an IANA zone of Go's time zone database ("Europe/Paris"; Pannier
  embeds a copy, so a server image without one still reads them); a Windows
  name as Outlook and Exchange write it ("W. Europe Standard Time"), through CLDR's mapping
  (its "001" zone, `internal/calendar/windows_zones.go`, CLDR release 49); the IANA zone the
  file's `VTIMEZONE` of that name gives (`X-LIC-LOCATION`); or an IANA name at the end of a
  path ("/mozilla.org/…/America/New_York"). An event in a zone none of these finds is read
  in the site's zone, and still blocks, and the page counts it ("Events in a time zone
  Pannier does not know"): leaving it out would free a date someone booked, and the site's
  zone is right for most stays, which are whole days. A time without a zone is the site's.
  `DURATION` stands in for `DTEND`, its days and weeks counted on the calendar (a day
  across a change of the clocks ends at the same time of day); an all-day event without
  either takes its day. Cancelled (`STATUS:CANCELLED`) and free (`TRANSP:TRANSPARENT`)
  events block nothing; events whose dates cannot be read are left out and counted.
- **Repeating events are left out**, and counted on the page: an event with `RRULE`,
  `RDATE` or a `RECURRENCE-ID`. Booking sites write each stay as its own event, and
  expanding a rule would let one line of someone else's calendar close a room for ever.
- **Removing** a calendar frees its dates at once. Nothing changes on the booking site.
- **Deleting a lane** (a room with no bookings) revokes its feed and removes its calendars
  and their blocked ranges in the same transaction, each with a version by whoever deleted
  it, so the old address stops and the calendars are not fetched again. It does so whatever
  the timelines declare when it is deleted: with calendar sync taken out of a timeline (or
  the timeline taken out) its feeds and calendars stay in their tables, unused, and a lane
  deleted meanwhile still takes its own with it, so turning sync on again never brings back
  an address or a calendar of a lane deleted meanwhile. Restoring the lane
  from its history brings back the lane alone: make its feed and add its calendars again.
  Making a feed or adding a calendar locks the lane's row (and the feed's role's) while it
  checks and writes, so a deletion at the same moment either waits and then takes what was
  made with it, or comes first and the making is refused.

## Fernhallow House

The guesthouse starter ([starters.md](starters.md)) offers a feed for each room and for the
house, which an administrator makes under Bookings → Calendar sync (the seed makes none);
their events carry the reference and the number of guests, never a guest's name or email. Its Riverside room imports **Moorland Stays**, a made-up booking site, whose last good
copy the seed stores (`calendars` in `seed/seed.json`), so the demo shows blocked dates
without fetching anything. The starter also serves that calendar at
`/calendars/moorland-stays.ics`: on a site at a public `https://` address the scheduler
fetches it like any booking site's; on `localhost` the fetch is refused, and the page shows
why while the seed's copy stays. Before deleting the demo code, remove Moorland Stays:
`pannier:seed fernhallow --forget` removes the calendars the seed added (and keeps its
other records as yours), or remove it under Bookings → Calendar sync. Deleting the handler
and its route alone leaves the last good copy blocking Riverside's nights, since a failed
fetch keeps it. Check on the timeline that the nights are free, then delete the handler,
its route and the seed.

A seed's `calendars` entry names its `collection`, the `lane` by handle, a `name`, a `url`
(one starting with `/` is the site's own, from `APP_URL`) and `events` with a `start` and an
`end`, as days (`"+3d"`, counted from today's UTC date, as the seed's date fields and the
booking pages count them) or dates. When the lane already has a calendar of that name that
someone added, the seed leaves it alone and does not take it as its own, so removing the
seed's content never removes it.

**Without an address.** `url` is optional. A site's own seed cannot hold a booking site's
export address, whose token must not be in the repository, so it leaves `url` out: the
calendar is made with no address, keeps its seeded `events` if it has any, and is never
fetched, not by the scheduler, not by **Fetch now**, and never reported as failing. Calendar
sync shows it as **No address yet**, with **Give its address**, which opens its dialog
(its name and address) and fetches it once when saved. `pannier:doctor` counts such
calendars, and warns about them in production
([ADR 0055](adr/0055-what-rebuilding-a-real-site-found.md)).

## What it does not do

- Two-way sync through Google's or Microsoft's APIs (OAuth, push notifications).
- Expanding repeating events, or reading the rules of a `VTIMEZONE` whose zone none of the
  ways above finds.
- Re-exporting imported dates in a feed, which booking sites would import back as their
  own: with two booking sites, connect each site's calendar to the other as well.
- A feed of several collections at once, or of a filtered view.
