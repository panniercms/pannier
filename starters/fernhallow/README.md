# Fernhallow House

A Pannier starter: "Fernhallow House", a made-up six-room guesthouse at Mill Lane, Combe
Ashley, a made-up village in Devon on the made-up river Ashe. Guests book a room on the
site; the owner sees the rooms and the bookings in Pannier's admin, under **Bookings**. In
English, French and German. It is the proving ground of Pannier's building blocks for applications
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
<http://localhost:8000>, with a queue worker and the scheduler beside it, in one terminal
(Ctrl-C stops all three). The admin is at <http://localhost:8000/admin>. Without make, run
the three yourself:

```sh
go run . migrate && go run . pannier:migrate -n && go run . db:seed
go run .                  # the site and the admin
go run . queue:work       # queued jobs: emails, the payment's webhook, the holds' processes
go run . schedule:work    # the schedule: pre-arrival emails, the arrivals report, Pannier's tasks
```

The worker and the scheduler are what move a held booking on (see [Holds and the
deposit](#holds-and-the-deposit)); `.env.example` sets `QUEUE_CONNECTION=database`, so
without a worker a guest's payment is never confirmed.

If port 8000 is taken, set `SERVER_PORT` in `.env` to another port, and `APP_URL` to match
(links, feeds and sitemaps use it).

`go run . pannier:seed --users` also makes a demo account, Robin Hale, with the **Front
desk** role: they may take and change bookings, keep the rooms' pages up to date and edit
the home page and pages, but not change Site settings. Their password is printed once.

## Booking a room

The booking pages are five steps of plain HTML forms that work without JavaScript. A small
hand-written script, `public/js/booking.js`, makes the first two easier when it runs:

1. **Dates and guests** (`/book`). The home page asks for the dates and guests in one line
   under its welcome and leads on to the next step. Without the script, two date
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
4. **Deposit**: `POST /book` writes the booking **held** through Pannier's local API, as the
   system, with the form's key as `store.CreateOptions.IdempotencyKey`, so a form sent twice
   (a double click, a reload) makes one booking. The guest lands on the booking's page, a
   signed address with the reference, such as `BK-2026-0042`: the room is held for them for
   30 minutes, and **Pay the £145 deposit** takes them to the payment provider's page.
   Back from it, the page says the payment is being confirmed (and checks again by itself),
   or that it failed, with **Try again** and **Choose other dates**.
5. **Confirmed**: once the provider's webhook has reached the booking's process, the same
   page is the confirmation, with the deposit paid and its reference, and what is left to
   pay on arrival. If the hold ran out first, it says so and offers to book again.

### Holds and the deposit

The site takes **the first night as a deposit**; the rest is paid on arrival. The payment
machinery is Pannier's (`github.com/panniercms/pannier/payments`, Pannier's
docs/payments.md), so an upgrade of Pannier reaches its fixes; `content/holds.go` says how
bookings take part, and `handlers/payments.go` opens the checkout. There is no real payment
provider: Pannier's `payments/fakepay` is a pretend one, whose page says it is a
demonstration, asks for no card, and lets you choose whether the payment succeeds or fails.
So the starter runs with no account anywhere.

- A booking from the site is created **held**, with **Held until** 30 minutes ahead
  (`BOOKING_HOLD_MINUTES`), and its **quote frozen**: the nightly rate, the total and the
  deposit due. Checkout, the booking's page and the emails use the quote, so a rate changed
  meanwhile changes nothing for this guest; saving the booking in the admin prices it again
  only when its room or dates really change. The bookings' `NoOverlap` rule counts held
  bookings, so two guests cannot pay for the same room: the second is told it has just been
  taken.
- **A booking has a revision**, which counts the changes to its guest (name, email), room,
  dates and number of guests. Its links, the checkouts opened for it and their payments are
  all bound to it: once the house changes any of these, the earlier links open nothing, the
  open payment pages are expired at the provider, and a payment one of them took anyway is
  refunded rather than confirming a stay or a guest it was not for. The booking form sent
  again with its key shows the booking it made only while it is still that guest and stay.
  Two edits at once never share a revision: Pannier's store locks a record's row before it
  reads it for a write, so on PostgreSQL the second edit waits for the first and counts on
  from it.
- **Each checkout is recorded** (`pannier_checkouts`) when `Pay` opens it: for which
  booking, at the revision the guest's page was for, for what amount. It is recorded under
  the booking's lock only while the booking is still at that revision; a booking changed
  meanwhile sends the guest nowhere, and **Choose other dates** releases a hold only at the
  revision the guest's page was for.
- **A payment is a fact, recorded once, and only this site's.** The provider's webhook
  comes to `POST /webhooks/fakepay`, which checks the event's signature and fetches the
  payment from the provider. A payment without the site's mark (`Site` in
  `content/holds.go`) is another site's, and ignored; one with it but on no checkout the
  site recorded for the booking is logged and kept aside (outcome `unmatched`) for the house
  to look at at the provider, never refunded. Any other is recorded in Pannier's table
  `pannier_payments`, by the provider's payment ID: a duplicate delivery records nothing new.
- **Then one function decides** (`payments.Collection.Settle`), in a transaction that locks the
  booking's row, so it never acts on a stale read, on SQLite or PostgreSQL:
  - a payment the provider took **before the hold ended**, on a checkout of the booking as
    it is now, for the deposit due, **confirms** the booking as the system "Payments", if
    its rules still allow it, and the confirmation email follows;
  - any other payment is **refunded**: one taken after the hold, a second payment, one from
    a payment page for the booking as it was before a change, or one the booking can no
    longer take (nights a booking site's calendar has taken meanwhile, or a room made too
    small since: the hold then ends, and the history says why);
  - a payment the booking already has is its deposit, whatever happened since: it is never
    refunded by a replay;
  - a hold that has ended, two minutes after **Held until** (its grace, for a payment
    already on its way), or that the guest gave up with **Choose other dates**, is
    **Released**: its own status, not Cancelled, with why in its history, and the room is
    free again. A late payment arriving during the grace is refunded without ending the
    hold, so a payment made in time and delivered after it still confirms the booking.
- **A refund is a decision first.** It is recorded on the payment, with its idempotency key
  (`payments.RefundKey(paymentID)`) and its reason, in the transaction that decides; the
  provider is asked only once that commits, and the sweep asks again, with the same key,
  about any refund not finished (the provider could not be reached, its answer was lost,
  or it is pending). A payment with a refund decided never becomes a deposit, and a retry,
  a duplicate or Refund deposit never refunds it twice. The provider's answer is recorded
  on the payment and, once the refund is done, on the booking (its **Refund reference**) in
  one transaction, so the emails and the arrivals report never count a deposit that was
  returned; the sweep also records on its booking any refund the payment has and the
  booking does not. A refund the provider reports as failed is logged as an error for the
  house to settle another way. A refund recorded done stays done, whatever a late answer
  says. Refund deposit refunds only the booking's own payment as Pannier's records have it,
  for the deposit paid. A deposit Pannier did not take (the demo content's, or one
  imported) is not refunded from the site: the action says to refund it in the provider's
  dashboard.
- **Who calls it**: the booking's hold's process (`pannier.payments.hold`, a Laravel Go
  workflow Pannier registers), which waits for a payment, the guest's choice, or the hold's
  end; the webhook itself when the process is gone (cancelled in Settings → Jobs, or
  finished); and a **sweep every minute** (`payments.Sweep`) for whatever either left.
  The deadline is the provider's time against **Held until**, never when a worker gets to it.
- The pretend provider keeps each event until the site acknowledges it, and sends it again
  for three days, as real providers do; after that, **an hourly reconciliation**
  (`payments.Reconcile`) lists the provider's payments of the last week and records
  any the site never heard of.
- **The booking's page says what is recorded**, and counts a refund only once the provider
  says it is done: while a payment is recorded and not settled, or the hold's grace runs,
  it says it is confirming and updates itself; while a refund is not done it says it is
  being refunded, and offers no Pay (Pay itself sends nobody to the provider meanwhile); a
  refund the provider could not make says so, with the house's address, and still no Pay;
  a payment refunded while the hold is open is said so once it is done, with Pay again; a
  deposit whose refund is not done still counts in the balance. A hold that ended says
  whether a payment was refunded or is being refunded, and says "Nothing was taken" only
  when every payment page it opened was closed unpaid at the provider: one paid, or not
  closed, may still bring a payment, which is then refunded.
- Only the provider's references and amounts are kept, in private fields that only the
  application's code sets: **Deposit due**, **Deposit paid**, **Payment reference**,
  **Refund reference** (once the refund is done) and **Revision**.
- Links last 30 days; an expired one offers the guest of a confirmed stay still to come
  (until its last day) a new one by email, at most one every ten minutes and three a day for
  a booking, and five a day for an email address. Every confirmation email carries one, and
  **Resend confirmation** sends a guest whose booking the house changed a fresh one.
- An email kept for a retry (the mailer failed) is sent again only while what it says
  still holds: the guest, the stay and the money (the deposit paid, a refund, the balance).
  Otherwise a new one replaces it.

In the admin, a held booking is amber on the timeline; its history says **Payments
(process)** for the process's changes and **Holds sweep (job)** for the sweep's, and
Settings → Jobs lists the processes waiting for a payment. To see a hold run out without
waiting half an hour, set `BOOKING_HOLD_MINUTES=1` in `.env`.

### Taking real payments

The webhook's address is public, and a signed address only proves that someone was given
the link: never what a payment was. Pannier's payments believe nothing a webhook says until
they have checked it with the provider, and decide from their own records. What a real
provider needs is an adapter: six methods over its own library (`payments.Provider`).
Pannier's docs/payments.md says what an adapter must do, whatever the provider, and has a
test-mode checklist to go through before taking money; a full Stripe example will follow
there once it has run against a Stripe test account.

1. Write the adapter in your site (say `pay/`), with its keys in `.env`, read through
   Laravel Go's configuration (`bootstrap/app.go`'s `configure`), never `os.Getenv` at
   package level: `.env` is not loaded yet then.
2. In `content/holds.go`, give `payments.Config` your adapter as its `Provider`, set `Site`
   to your site's domain (it marks the site's payments at the provider, so other sites' and
   tools' on the same account are ignored), and set `WebhookPath` to the address you give
   the provider's dashboard (or leave it out for `/webhooks/payments`).
3. Remove `fakepay.Package{}` from `bootstrap/app.go`'s `Packages`: the pretend provider
   brings its own tables, page, routes, webhook job and scheduled task, so nothing else of
   it is registered by the site. Drop its tables (`fakepay_payments`, `fakepay_checkouts`)
   from your database if you ran it there.
4. Listen for your provider's refund updates too (its refund-failed event), since a refund
   can fail days later; Pannier's payments ask again about a pending refund, but do not
   model one that fails after it succeeded.

### The rules

They are the bookings collection's (`content/bookings.go`), checked in the write's
transaction for every writer: the site, the admin, the REST API and Go code.

- **No two stays in a room on the same nights**, held ones included, unless one is
  cancelled or released: `schema.NoOverlap("room", "check_in", "check_out",
  schema.Unless(schema.In("status", "cancelled", "released")))`. Pannier locks the room's row first, so two guests confirming the same
  room at the same moment cannot both succeed. On the site the refusal sends the guest back
  to the room step with "Sorry, Mill has just been booked by someone else for these dates."
- **Holds belong to the payments** (`schema.CheckFunc`): only the process confirms or
  releases a held booking, and a released one stays released.
- **The stay fits the room** (`schema.CheckFunc`): no more guests than the room sleeps
  (shown on the first step), checked again when a hold is confirmed, and a total that is the
  room's rate times the nights. Releasing, cancelling or checking out is never refused for
  it.
- **The total** is filled in by the "booking quote" hook (`BeforeWrite`) from the room's
  nightly rate, on a create and whenever the room or the dates really change (compared with
  the booking as it was, since the admin sends every field), so neither the guest nor an
  editor types it, and changing a rate leaves earlier bookings at their price. The same hook
  counts the booking's revision.
  (A rule cannot change values, so the hook fills the total and the check holds it.)
- **References** come from `schema.Sequence("reference", "BK-{yyyy}-{n:4}")`, one count a
  year.
- **History keeps who changed what, not the guests' details**: bookings are `Kind:
  schema.Data` with `History: schema.ChangesOnly`. Each change is recorded with its author,
  time and the names of the fields it changed; the guest's name, email and note are not
  copied into history. The guest's email is `Private`.

### The emails and the report

Background work is Laravel Go's: a queue worker runs the jobs and the scheduler runs the
clock's work (Pannier's docs/background.md).

- **The confirmation**: each booking that becomes confirmed (paid, or made in the admin)
  queues a `SendConfirmation` job from a queued listener on `pannier.Changed`
  (`content/mail.go`, `laravel.ListenQueued`). The job carries only the booking's ID and
  reads the booking when it runs, so the queue never holds a guest's details; it is pushed
  only once the change's transaction commits. It sends nothing for a stay cancelled
  meanwhile, nor again when the job runs again; **Resend confirmation** sends it again on
  purpose. Seeded bookings send nothing.
- **Two days before a stay, at 09:00**: the pre-arrival email, with when the room is ready,
  the way and what is left to pay. A scheduled task queues one `SendPreArrival` job for each
  booking arriving the day after tomorrow (`content/arrivals.go`); a stay moved since gets
  nothing for its old day, and its email is due again for its new one.
- **At 06:00**: the arrivals report, today's arrivals by email to Site settings' address.
- Each email job records on the booking when it sent (**Confirmation sent**, **Pre-arrival
  email sent**), so the history shows "Confirmation email (job)", and a second run of the
  schedule sends nothing twice. Each delivery (a booking's first confirmation, each Resend
  or new link, a pre-arrival email for its day, a day's report) is kept in
  Pannier's `pannier_mail_deliveries` (`pannier.SendMailOnce`) with an ID of its own and, until it is sent, the email as it was first
  made, with whom it is for and what it was made from (for a guest's email, the booking's
  revision; for the report, what it says): a job tried again sends that very email, the
  same ID, words and link, which a mailer such as Resend takes as its idempotency key, but
  only while it is for the same address and the same revision. One kept for an address the
  guest has corrected since, or a stay that has changed, is never sent: a new email, with
  an ID of its own, goes in its place, or none if the job finds it no longer wanted (the
  booking cancelled, the stay moved), and the words kept are dropped. Once sent, the words
  are dropped too.

The times are the house's: the server's time zone (`TZ`). The scheduler counts in UTC, so
these tasks are looked at every minute and run once a day from the house's 09:00 and 06:00,
whatever the zone's offset (India's half hour too) and when the clocks change. The guests' emails' words are
Site strings, under **Emails**; the report is for the house and is written in its view.
The emails go through the application's mailer: while developing that is the log, so you
see them in the worker's output; set `MAIL_MAILER` (Resend, SES, …) for a live site.
Replies go to the email address in Site settings.

`QUEUE_CONNECTION=sync` runs each job straight away instead, with no worker; a hold then
moves on only when the scheduler's `workflow:recover` wakes it, within a minute of its end.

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
| **Refund deposit…** | A deposit was paid and no refund of it decided, and the booking is confirmed or cancelled | Asks first, then records the refund as decided and, once saved, asks the payment provider, and records the refund's reference when it is done; the booking is otherwise unchanged. In the danger colour. |

Each one runs as the person who clicked, so the booking's rules and their role apply, and
the history says which action changed the booking and who ran it. The **Front desk** role
(seeded with the demo's front desk account) may run all but Cancel booking and Refund
deposit; an
administrator can change that under Settings → Roles, in the Actions rows, without code.
The same actions are in each booking's row menu, and through the REST API at
`POST /api/v1/bookings/{id}/actions/{action}`.

## The bookings calendar

Bookings open on a timeline (`content/bookings.go`, ADR 0050's views): the rooms down the
side in their order, with how many each sleeps, two weeks across, and a bar per stay from
check-in to check-out, saying who and how many, in its status's colour: held amber,
confirmed green, checked in dark, checked out and released grey, cancelled red. The table is one click away, under the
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
| `content/home.go` | The home page, the rooms page and the other pages, each made of sections |
| `content/sections.go` | The sections: their fields, and the list every page chooses from |
| `content/language.go` | The languages, and how each writes dates, pounds and quotations |
| `content/content.go` | Site settings, image sizes, where each record lives on the site |
| `content/bookings.go` | The rooms and bookings collections, their rules, the "booking quote" hook (price and revision) and the bookings' timeline |
| `content/actions.go` | The bookings' record actions: Check in, Check out, Cancel booking, Resend confirmation and Refund deposit |
| `content/holds.go` | How bookings take part in Pannier's payments: the deposit's fields, the provider, the check that the room still fits; the quote and the balance |
| `content/links.go` | The booking's links, bound to its revision |
| `content/mail.go` | The confirmation email: the queued listener, the job and the email; each email's delivery, kept until it is sent |
| `content/arrivals.go` | The schedule: the pre-arrival email and the arrivals report (Pannier schedules the payments' sweep, reconciliation and `workflow:recover`) |
| `handlers/payments.go` | Pay (the deposit's checkout), Choose other dates, and a new link for an expired one |
| `content/strings.go` | Every phrase the templates say, with its English default (Site strings in the admin) |
| `content/types_gen.go` | Go types for the collections; `make types` writes it again after a change |
| `handlers/booking.go` | The booking steps, the booking's page (hold, payment, confirmation) and Pay |
| `handlers/pages.go`, `handlers/site.go` | The home page, the rooms, a room's page, pages, the 404 page and the layout |
| `routes/web.go` | `/`, `/rooms`, `/rooms/{slug}`, `/book…`, once per language (`/fr/rooms`); pages are the fallback, at their slug in each (`/breakfast`, `/fr/petit-dejeuner`) |
| `resources/views/` | `layout.html`, one template per page, `sections/` for the sections, `book/` for the steps, `mails/` for the emails |
| `public/css/site.css` | The one stylesheet: photographs on warm paper, deep green and rust, and each room's own colour; light only |
| `public/css/booking.css` | The booking pages' own styles, loaded on them alone |
| `public/fonts/` | Young Serif and Figtree, with their licences |
| `public/previews/` | The sections' pictures in the editor |
| `seed/` | The demo content: JSON, Markdown and photographs |
| `tests/feature/` | Every page answers, the booking flow end to end with holds and payments, the emails and report, the bookings' actions and timeline, the sitemap, links and images work |

## The pages

| Page | Address |
| --- | --- |
| Home: the welcome with the dates to book, then the sections | `/` |
| The rooms: a page of sections too | `/rooms` |
| A room: photographs, description, rate, beds, features, "Book this room" | `/rooms/{slug}` |
| The booking steps, and a booking's page (not indexed) | `/book`, `/book/rooms`, `/book/details`, `/book/stay/{reference}` |
| The pretend payment provider's page | `/fakepay/checkout` |
| Pages: Breakfast, The village, Privacy, Photo credits | `/breakfast`, … |

Every page but a room's and the booking's is made of **sections** (Content → Home page, Rooms
page, Pages): Story, Rooms, A day here, In every stay, What guests say, Getting here,
Questions, Text, Picture and text, List, Photographs and Last word. An editor adds, removes
and orders them with the page beside the form, in each language. To make one of your own, add
a block in `content/sections.go`, its template in `resources/views/sections/`, a line for it
in `resources/views/partials/sections.html` and a picture in `public/previews/`.

## The languages

The site is in English at `/`, French at `/fr` and German at `/de`, with a switcher in the
header. A visitor's language is the address's, never guessed. What is written in each
language is in the admin, beside the English; what is not translated shows the English.

- **A booking keeps its guest's language**: the steps, the booking's page, what the payment is
  for and the emails are in it (**Language**, on the booking). The arrivals report, for the
  house, is in English, and so is the pretend payment provider's page.
- **Dates, prices and quotation marks** follow the language (`content/language.go`): "£1,450",
  "1 450 £", "1.450 £".
- **To add a language**, list it in `content/language.go` with how it writes an amount, run
  `go run . pannier:migrate`, and translate in the admin: the pages, the rooms, Site settings,
  Menus and Site strings. **To have one language**, leave only its line, and take out the
  switcher in `resources/views/layout.html`.

The French and German were written with the help of an AI model. Corrections are welcome.

Each room has a **colour** (Bookings → Rooms), which the demo takes from the blanket on its
bed: a line under its photograph, and its page's accents.

The look is one stylesheet, two fonts the site serves itself (Young Serif for headings,
Figtree for text) and no JavaScript beyond the booking pages' script; the menu on a phone is
a popover the browser opens. It has a light scheme only. On a phone the booking step's
buttons stay at the foot of the screen with the stay or its price, and "Your stay" follows
the form.

The rating above the heading, what guests say, and Nell and Joss are made up. Write your
own, or take those parts out: a quotation or a rating nobody gave misleads your guests.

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

The `Dockerfile` makes an image any host can run, with the server, the scheduler and the
queue's worker in one container and everything that changes in `/data`:
[Putting a site online](https://panniercms.com/guides/deploy). Without it:

Set `APP_ENV=production`, `APP_DEBUG=false` (`.env.example` turns debugging on for your own
computer, and its error pages show code and settings), `APP_URL` to the site's address and
`DATABASE_URL`. Set a mailer (`MAIL_MAILER`, such as `resend` or `ses`) so confirmations are
sent: without one, Laravel Go's log mailer writes each confirmation to the log, the guest's
name, email address and stay included, and sends nothing. Run the binary three times under a
process supervisor: `serve`, `queue:work` and `schedule:work` (or `schedule:run` from cron
every minute), which also fetches the imported calendars, and `queue:restart` on each deploy. `POST /book` takes ten tries a minute and thirty a day from one address
(`routes/web.go`), and three bookings a day for one email (`handlers/booking.go`). See
Pannier's documentation for backups and deployment.

**Before a public site takes bookings:** replace the pretend payment provider with a real
one (above): `fakepay` takes no money, so anyone can confirm a booking with it. The site
does not check that the guest's email is theirs either.

## Credits

The photographs were generated for this starter and are Apache-2.0; the fonts are under the
SIL Open Font License. [CREDITS.md](CREDITS.md) lists each.
