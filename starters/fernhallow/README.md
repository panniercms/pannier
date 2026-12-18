# Fernhallow House

A Pannier starter: "Fernhallow House", a made-up six-room guesthouse at Mill Lane, Combe
Ashley, a made-up village in Devon on the made-up river Ashe. Guests book a room on the
site; the owner sees the rooms and the bookings in Pannier's admin, under **Bookings**. In
English. It is the proving ground of Pannier's building blocks for applications
([ADR 0050](https://github.com/panniercms/pannier/blob/main/docs/adr/0050-applications.md),
[docs/applications.md](https://github.com/panniercms/pannier/blob/main/docs/applications.md)):
bookings are a data collection with rules checked in each write's transaction.

This is your site now. Change anything; nothing ties it to the starter.

## Run it

```sh
make dev
```

That creates `.env` with a key if it is missing, the SQLite database in `storage/`, loads
the demo content (six rooms and about thirty bookings over the coming weeks), prints a
development admin's email and password once, and serves the site on
<http://localhost:8000>. The admin is at <http://localhost:8000/admin>. Without make:

```sh
go run . migrate && go run . pannier:migrate -n && go run . db:seed
go run .
```

If port 8000 is taken, set `SERVER_PORT` in `.env` to another port, and `APP_URL` to match
(links, feeds and sitemaps use it).

`go run . pannier:seed --users` also makes a demo account, Robin Hale, with the **Front
desk** role: they may take and change bookings, keep the rooms' pages up to date and edit
the home page and pages, but not change Site settings. Their password is printed once.

## Booking a room

The booking pages are four plain HTML forms that work without JavaScript. A small
hand-written script, `public/js/booking.js`, makes the first two easier when it runs:

1. **Dates and guests** (`/book`, and on the home page). Without the script, two date
   fields; with it, a calendar (two months on a wider screen, one on a phone) that shows
   which nights a room that sleeps the party is free, the nights as they are chosen, and
   the stay's rules. It is a WAI-ARIA grid: arrow keys, Home, End, Page Up and Page Down
   move, Enter chooses, and each day is read as its full date. It fills in the same date
   fields, and the room step checks them again.
2. **Room** (`/book/rooms`): the rooms free for the stay first, with its price and the
   nightly rate, then the others, greyed, with "Booked these dates" and a link to the first
   day a stay as long fits; a room too small for the party says so. With the script,
   "Your stay" follows the room chosen.
3. **Your details** (`/book/details`): name, email and a note. The form carries a random
   key.
4. **Confirmed**: `POST /book` writes the booking through Pannier's local API, as the system,
   with the form's key as `store.CreateOptions.IdempotencyKey`, so a form sent twice (a
   double click, a reload) makes one booking. The guest lands on a signed address with
   the reference, such as `BK-2026-0042`.

**No payment is taken.** A booking is created as confirmed, and "Your stay" says the whole
stay is paid on arrival. Holds that wait for a payment, and a fake payment provider, come
with ADR 0050's phase 4.

### The rules

They are the bookings collection's (`content/bookings.go`), checked in the write's
transaction for every writer: the site, the admin, the REST API and Go code.

- **No two stays in a room on the same nights**, unless one is cancelled:
  `schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status",
  "cancelled")))`. Pannier locks the room's row first, so two guests confirming the same
  room at the same moment cannot both succeed. On the site the refusal sends the guest back
  to the room step with "Sorry, Mill has just been booked by someone else for these dates."
- **The stay fits the room** (`schema.CheckFunc`): no more guests than the room sleeps
  (shown on the first step), and a total that is the room's rate times the nights.
- **The total** is filled in by the "booking total" hook (`BeforeWrite`) from the room's
  nightly rate, on a create and whenever the room or the dates change, so neither the
  guest nor an editor types it, and changing a rate leaves earlier bookings at their price.
  (A rule cannot change values, so the hook fills the total and the check holds it.)
- **References** come from `schema.Sequence("reference", "BK-{yyyy}-{n:4}")`, one count a
  year.
- **History keeps who changed what, not the guests' details**: bookings are `Kind:
  schema.Data` with `History: schema.ChangesOnly`. Each change is recorded with its author,
  time and the names of the fields it changed; the guest's name, email and note are not
  copied into history. The guest's email is `Private`.

### The confirmation email

Each new booking queues a `SendConfirmation` job from a queued listener on
`pannier.Changed` (`content/mail.go`, `laravel.ListenQueued`). The job carries only the
booking's ID and reads the booking when it runs, so the queue never holds a guest's
details; it is pushed only once the booking's transaction commits. Seeded bookings send
nothing.

With `QUEUE_CONNECTION=sync` (the default in `.env.example`) the job runs right after the
booking is saved. With `database` or `redis`, run `go run . queue:work` beside the server.
The email goes through the application's mailer: while developing that is the log, so you
see it in the server's output; set `MAIL_MAILER` (Resend, SES, …) for a live site. Replies
go to the email address in Site settings.

## The front desk's buttons

A booking in the admin has the front desk's actions where Publish is on a page
(`content/actions.go`, ADR 0050's record actions): Pannier draws them from Go, as it
draws everything else in the admin.

| Action | When | What it does |
| --- | --- | --- |
| **Check in** | The booking is confirmed | The main button; sets the status to Checked in. Also for a selection in the table. |
| **Check out** | The guest is checked in | The main button; sets the status to Checked out. Also for a selection. |
| **Cancel booking…** | The booking is confirmed (not once the guest is in) | Asks first, naming the guest and the room, with an optional reason kept in the booking's history; the room is free again for those nights. In the danger colour, last in the menu. |
| **Resend confirmation** | Confirmed or checked in | Queues the confirmation email again, once the run is saved. Changes nothing. |

Each one runs as the person who clicked, so the booking's rules and their role apply, and
the history says which action changed the booking and who ran it. The **Front desk** role
(seeded with the demo's front desk account) may run all but Cancel booking; an
administrator can change that under Settings → Roles, in the Actions rows, without code.
The same actions are in each booking's row menu, and through the REST API at
`POST /api/v1/bookings/{id}/actions/{action}`.

## The bookings calendar

Bookings open on a timeline (`content/bookings.go`, ADR 0050's views): the rooms down the
side in their order, with how many each sleeps, two weeks across, and a bar per stay from
check-in to check-out, saying who and how many, in its status's colour: confirmed green,
checked in dark, checked out grey, cancelled red. The table is one click away, under the
same search and filters.

Click a stay to open it. Drag it to other nights or another room, or focus it and use Alt
with the arrow keys, or M for a small Move to… form: each move is saved like an edit, so
the rules above still hold, and a move onto another stay is refused with the booking in
the way. On a phone the page is the day's agenda: arriving, leaving, staying, and the
rooms free tonight.

Because bookings open on their timeline, the admin's Home opens on **Bookings today**:
who arrives, leaves and stays today, and the rooms free tonight, each a link to the
booking or the room. Edit dashboard moves or removes it like any other widget.

## Calendar sync

**Calendar sync**, in the timeline's toolbar, offers each room (and the whole house) a
private iCal feed for Google Calendar, Outlook or a booking site to subscribe to, carrying
each stay's reference and number of guests, never the guest's name; and lets each room
import a booking site's calendar, whose dates are blocked on the timeline, on the booking
pages and for every new booking. The demo's Riverside room imports **Moorland Stays**, a
made-up booking site, from a copy the seed stores; the site serves that calendar at
`/calendars/moorland-stays.ics` (`handlers/calendar.go`), which a site at a public https://
address fetches like any other. Fernhallow makes no feed addresses: an administrator makes
each one under Bookings → Calendar sync. Imported calendars are fetched by the scheduler
(`go run . schedule:work`, or `schedule:run` from cron every minute), which a real site runs
alongside the queue worker. See Pannier's docs/calendar-sync.md.

## What is where

| Path | What |
| --- | --- |
| `content/content.go` | Site settings, the home page and pages, image sizes, where each record lives on the site |
| `content/bookings.go` | The rooms and bookings collections, their rules, the "booking total" hook and the bookings' timeline |
| `content/actions.go` | The bookings' record actions: Check in, Check out, Cancel booking and Resend confirmation |
| `content/mail.go` | The confirmation email: the queued listener, the job and the email |
| `content/strings.go` | Every phrase the templates say, with its English default (Site strings in the admin) |
| `content/types_gen.go` | Go types for the collections; `make types` writes it again after a change |
| `handlers/booking.go` | The four booking steps and the confirmation |
| `handlers/pages.go`, `handlers/site.go` | The home page, the rooms, a room's page, pages, the 404 page and the layout |
| `routes/web.go` | `/`, `/rooms`, `/rooms/{slug}`, `/book…`; pages are the fallback, at their slug (`/breakfast`) |
| `resources/views/` | `layout.html`, one template per page, `book/` for the steps, `mails/confirmation.html` |
| `public/css/site.css` | The one stylesheet: warm off-white, cream cards, deep green and rust; light only |
| `seed/` | The demo content: JSON, Markdown and photographs |
| `tests/feature/` | Every page answers, the booking flow end to end, the email, the bookings' actions and timeline, the sitemap, links and images work |

## The pages

| Page | Address |
| --- | --- |
| Home: the welcome, the first booking step, the rooms, "Around the house" | `/` |
| The rooms | `/rooms` |
| A room: photographs, description, rate, beds, features, "Book this room" | `/rooms/{slug}` |
| The booking steps and the confirmation (not indexed) | `/book`, `/book/rooms`, `/book/details`, `/book/confirmed/{reference}` |
| Pages: Breakfast, The village, Privacy, Photo credits | `/breakfast`, … |

The look is one stylesheet with no web fonts (the system's serif for headings, its sans for
text) and no JavaScript beyond the booking pages' script. It has a light scheme only. On a
phone the room cards stack with the photograph on top, the step's buttons stay at the foot
of the screen with the stay or its price, and "Your stay" follows the form.

## What to change first

1. **Settings.** In the admin, open Site settings: the name, where you are, contact details,
   check-in and check-out times and the cancellation note; then Menus.
2. **The rooms.** Under Bookings → Rooms: name, photograph, sleeps, beds, nightly rate and
   features, then publish.
3. **The home page and pages.**
4. **The demo content.** Delete the demo bookings and records, or run `go run . pannier:seed
   fernhallow --forget` to keep some as your own. Moorland Stays blocks Riverside's nights
   until it is removed: `--forget` removes it, or remove it yourself under Bookings →
   Calendar sync (Remove), and check on the timeline that Riverside's nights are free.
   Only then delete `seed/`, the `Seeds` line in `content/content.go`, and the Moorland
   Stays handler (`handlers/calendar.go`) and its route in `routes/web.go`: deleting the
   code alone leaves the calendar's last good copy blocking those nights.

After changing a collection, run `go run . pannier:migrate` and `make types`.

## Production

Set `APP_ENV=production`, `APP_DEBUG=false` (`.env.example` turns debugging on for your own
computer, and its error pages show code and settings), `APP_URL` to the site's address and
`DATABASE_URL`. Set a mailer (`MAIL_MAILER`, such as `resend` or `ses`) so confirmations are
sent: without one, Laravel Go's log mailer writes each confirmation to the log, the guest's
name, email address and stay included, and sends nothing. Set a real queue
(`QUEUE_CONNECTION=database` with `go run . queue:work`) so a slow mail server never holds up
a guest's page, and run the scheduler beside it (`go run . schedule:work`, or `schedule:run`
from cron every minute), which fetches the imported calendars. `POST /book` takes ten tries a minute and thirty a day from one address
(`routes/web.go`), and three bookings a day for one email (`handlers/booking.go`). See
Pannier's documentation for backups and deployment.

**Before a public site takes bookings:** this first phase takes no payment and does not
check that the guest's email is theirs, so anyone can hold a room under any name and
address. A real site should wait for hold-and-pay (ADR 0050, phase 4), or at least add an
email confirmation step, before it goes live.

## Credits

The landscape photographs are CC0 and the generated images are Apache-2.0. [CREDITS.md](CREDITS.md) lists each with its source.
