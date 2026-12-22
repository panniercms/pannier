# 55. What rebuilding a real site found

Status: Accepted, 2026-12-21 (proposed the same day; the owner accepted every recommendation
in "Questions for the owner"). Planned for
0.6 (ROADMAP.md, "What rebuilding a real site found"). Builds on content localisation
([ADR 0029](0029-content-localisation.md)), the local API ([ADR 0030](0030-local-api-and-hooks.md)),
search engines ([ADR 0033](0033-seo.md), and its note of 2026-12-20 on trailing slashes),
admin languages ([ADR 0036](0036-admin-languages.md)), starters and seeds
([ADR 0037](0037-starter-sites.md)), site structure ([ADR 0040](0040-site-structure.md)),
calendar sync ([ADR 0050](0050-applications.md)) and the root package split
([ADR 0054](0054-split-the-root-package.md)).

## Context

A private rebuild of a real WordPress site on Pannier v0.5, from the Fernhallow starter,
recorded what it ran into: a villa site with bookings, in English and Greek. The site works
today, with workarounds in its own code. The owner chose for 0.6 the items below
(ROADMAP.md, "0.6 (planned)"), and asked that the public names among them get one record
first. This is that record. Examples use Fernhallow's names (`rooms`, `bookings`, `pages`,
`settings`), not the site's.

Payments (a second payment, partial refunds, providers without a list) are planned for 0.7
in [ADR 0050](0050-applications.md#note-2026-12-20-payment-models-a-second-payment-partial-refunds-and-providers-without-a-list).
Trailing slashes and the log of missing pages are in [ADR 0033](0033-seo.md)'s note of
2026-12-20. Neither is repeated here.

Each section says what the site ran into, the design, the public names it adds or changes,
what does not change, the tests, the risks and a size (S: a day or less, M: a few days).

## Decision

### 1. A view's language without a request

**What the site ran into.** Booking emails are written in the guest's language and sent by a
queued job. `{{str}}` takes its language from the request's address, so in a job it always
read the default language. The site added its own `{{tr .Locale "name"}}` over
`Site().StringIn`.

**Today.** `str`, `menu` and `form` find the language with `(*Pannier).contextLocale`
(`menus.go`): the locale of the request `ctx` is or carries (`requestLocale`, from host and
path), else the default locale. `menu` and `form` take a locale as an extra argument;
`str` cannot, since its arguments are name and value pairs. View functions get a context, not
the view's data: Laravel Go binds them once to a scope that stands for each render's context
(`ViewFuncs`, `internal/viewrequest.Scope`), and `view.Render` and `mail.Render` pass the
caller's `ctx` through to it. So a value on the context reaches every view function, and a
field on the view's data (`.Locale`) does not, unless each call passes it.

**Design.** A locale on the context:

```go
ctx = pannier.WithLocale(ctx, booking["locale"].(string))
went, err := pannier.SendMailOnce(ctx, delivery) // its views read Greek
```

The language a view or `Content.String` uses is, first to last:

1. a locale given to the function (`{{menu "footer" "el"}}`, `{{with form .form "el"}}`);
2. the locale `WithLocale` put on the context;
3. the locale of the request's address, as now;
4. the default locale ("" without locales).

`str`, `menu`, `form`, `Content.String`, and the new `localdate` (section 2) and `localroute`
(section 3) all read it. `form` without a locale reads the view's language rather than the
default. A code that is not one of the site's locales is an error at the first read that uses
it, as a read with an unknown `Locale` is today (a `store.InvalidError` on `locale`), so a
typo fails in tests. Pannier's own queued mail sets it too: a form's confirmation, which
`SendSubmissionMail` sends, renders with the submission's locale.

`WithLocale` is the content's language. `i18n.WithLanguage` stays the editor's interface
language (ADR 0036, section 8); the two never set each other.

**Public names.**

- `pannier.WithLocale(ctx context.Context, code string) context.Context`
- `pannier.LocaleOf(ctx context.Context) string`: the language as above (steps 2 to 4), for
  a site's own Go code; it is the old `contextLocale`, made public, and the request's locale
  section 3 needs.

**What does not change.** The view functions' names and arguments; `StringIn`, `MenuIn` and
`Forms().Definition` with an explicit locale; how a request's locale comes from its address.
No `strIn` view function: with the context, mail views do not need one.

**Tests.** A job that renders a view with `str`, `menu` and `form` under `WithLocale("el")`
gets Greek; the order above (an argument beats the context, the context beats the address);
an unknown code fails the render with an error naming `locale`; a form confirmation in the
submission's language; `LocaleOf` in a request, a job and a command.

**Risks.** `mail.Queue` renders a mailable later, in the queue worker, with the worker's
context, so a locale set before queueing does not travel. docs/mail.md says to send from a
job that sets the locale (as the starters do with `SendMailOnce`), or to pass the locale to
`menu` and `form` and use `StringIn` for strings.

**Size.** S.

### 2. Dates in the reader's language

**What the site ran into.** Go's `time` writes English names. The site wrote Greek month
and day names by hand (months in the genitive, "22 Μαΐου"), and the Journal starter keeps its
own month tables (`starters/journal/handlers/messages.go`).

**Where the names come from today.** The admin writes dates with the browser's
`Intl.DateTimeFormat` (`admin/src/lib/format.ts`); it has no tables of its own. For the dates
inside server messages and on timeline cards, `admin/scripts/formats.mjs` asks Node's `Intl`
how each admin language, and the regions most often paired with them (34 tags in all), writes
a medium date and a date and time, and writes `internal/adminui/formats.json` (12 KB), which
`internal/adminui/formats.go` reads. `make update-golden` runs the script, and
`src/lib/formats.test.ts` fails when the file is stale. So Pannier already carries CLDR data
for its languages, taken from the ICU in Node, with no Go dependency.

Go has no CLDR in the standard library. `golang.org/x/text`, already in `go.mod`, has plural
rules and language matching but no date formatting. A Go CLDR package (go-playground/locales,
for one) would be a new dependency of generated per-locale packages, pinned two weeks old as
AGENTS.md asks, with a CLDR version that differs from the browsers', so Go and the admin
could write the same date two ways (the reason `i18n/plurals.go` gives for writing its rules
out).

**Design.** Widen what `formats.mjs` already does. For each tag it records, per style, the
parts `Intl.DateTimeFormat.formatToParts` gives for twelve sample days and seven weekdays: the
pattern, and the month and weekday names as that style writes them. Taking the names per style
keeps the forms CLDR gives: the genitive month in a Greek, Russian, Polish or Czech date, the
nominative in a heading. The file moves to `i18n/formats.json` (about 50 KB), and the
formatting code moves from `internal/adminui` to `i18n`, which the admin then calls. A locale
is matched exactly, then by its base language (`de-AT`, then `de`), then English, as
`formatFor` does now. Pannier logs once at start-up for a site locale that falls back to
English.

The styles:

| Style | Intl options | English (en-GB) | Greek |
| --- | --- | --- | --- |
| `short` | dateStyle short | 22/05/2026 | 22/5/26 |
| `medium` (the default) | dateStyle medium | 22 May 2026 | 22 Μαΐ 2026 |
| `long` | dateStyle long | 22 May 2026 | 22 Μαΐου 2026 |
| `full` | dateStyle full | Friday, 22 May 2026 | Παρασκευή 22 Μαΐου 2026 |
| `day` | weekday short, day, month short | Fri 22 May | Παρ 22 Μαΐ |
| `month` | month long, year | May 2026 | Μάιος 2026 |
| `time` | timeStyle short | 14:30 | 2:30 μ.μ. |

(The cells are what Node 24's `Intl` writes for 22 May 2026, 14:30; the file holds whatever
the Node in CI writes.) `day` is what a
booking shows, `month` what an archive heading shows. A date is written in its own location:
date fields read as UTC midnight, and a site that wants a date-time in its zone calls
`t.In(loc)` first, since Pannier has no site time zone.

**Public names.**

- `i18n.FormatDate(locale string, t time.Time, style i18n.DateStyle) string`
- `i18n.DateStyle`, with `i18n.DateShort`, `DateMedium`, `DateLong`, `DateFull`, `DateDay`,
  `DateMonth` and `TimeShort`
- the view function `{{localdate .arrival "day"}}`: a `time.Time` or a date field's value,
  an optional style (`medium` without one) and an optional locale; the view's language
  (section 1) without one. A zero time gives "".

Laravel Go already has a `date` view function (a Go layout, `view/format.go`), so Pannier's
needs another name; a Pannier function of the same name would replace Laravel's in every view.

**What does not change.** Laravel Go's `date`, `forHumans` and `now`; the admin's own
formatting in the browser; the server messages' dates (they read the same data from its new
place).

**Tests.** Every style for every tag in the file, against Node's output (the golden check that
exists, widened); Greek `long` uses the genitive and `month` the nominative; matching by base
language and the English fallback; `localdate` with a date field's string, a `time.Time`, nil
and an unknown style (an error naming the styles); the admin's dates unchanged.

**Risks.** The file follows the Node in CI: a Node upgrade with new ICU data changes a few
strings, which shows as a golden diff to accept on purpose. Locales outside the 34 tags get
English names; the start-up log says so (question 3 offers a way for a site to add its own).

**Size.** S–M (the script and the move are most of it).

### 3. Routes in a second language, and the request's locale

**What the site ran into.** Pannier puts Greek records under `/el`, but the routes are the
site's. The site registers every page twice (`route.Prefix("/el").Name("el.")`), works out
the language from the path in every handler, prefixes every link and form action by hand,
and picks the `el.` route for a guest's signed link by the booking's language. The reference
app and the Journal and Studio starters do the same, each in its own way (the Journal names
its routes `article.de`, the site `el.villa`).

**Design.** One helper registers a group of routes once per locale, where `Site` puts that
locale's pages:

```go
func Web(route *routing.Router, _ *config.Config) {
	content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
		route.Get("/", handlers.Home).Name("home")
		route.Get("/rooms/{slug}", handlers.Room).Name("room")
		route.Get("/book/stay/{reference}", handlers.BookingPage).Name("book.stay")
	})
	route.Fallback(handlers.Page)
}
```

- The default locale's routes have no prefix and keep their names (`room`).
- A locale under a path (`Site.Locales` unset for it, or a URL with a path) gets
  `Prefix("/el")` and `Name("el.")`: `/el/rooms/{slug}`, named `el.room`.
- A locale on a host of its own (`"el": "https://example.gr"`) gets `Domain("example.gr")` and
  `Name("el.")`, with the same paths.
- With `Site.TrailingSlash` (ADR 0033, note of 2026-12-20) the helper adds the slash as
  Pannier's own routes do.

`pannier.LocaleOf(r)` (section 1) is the request's locale, so a handler does not work it out
from the path. For links:

- `pannier.RouteName(ctx, locale, name)` returns `el.room` for a route `LocalizedRoutes`
  registered, and `name` for any other, so it works with `urls.Route`, `urls.SignedRoute` and
  the rest of Laravel Go's URL functions: a guest's signed link in their language is
  `urls.SignedRoute(ctx, pannier.RouteName(ctx, booking.Locale, "book.stay"), ref)`.
- `{{localroute "room" .slug}}` is `route` in the view's language.

**Public names.** `(*Pannier).LocalizedRoutes(route *routing.Router, register func(route
*routing.Router))`; `pannier.RouteName(ctx context.Context, locale, name string) string`; the
view function `localroute`. A method, not a package function, because it reads the site's
locales and their addresses.

**What does not change.** Routes a site registers by hand; Laravel Go's `route`; where
`Site` puts each locale's records (`_url`, canonicals and hreflang come from `Site`, not
from routes). The starters and `app/` move to the helper in the same change, and
docs/localisation.md documents it.

**Tests.** Locales under paths and on hosts (route table, names and matching); the home page
of a prefixed locale; `RouteName` for localized and plain routes; `localroute` under
`WithLocale` in a job; `_url` of a record equals the URL its localized route builds, for
each locale of the reference app.

**Risks.** The Journal's route names change (`article.de` becomes `de.article`); a site that
copied it keeps working until it switches. A route registered both ways would clash at start-up,
which Laravel Go reports.

**Size.** S.

### 4. A seed of a site's own content

**What the site ran into.** The rebuild's content is a seed in the starters' format, and the
format assumes demo content:

- a seed's images must be PDM, CC0-1.0 or Apache-2.0 (`seedLicences`, `seed_files.go`), so
  the owner's own photographs could not be in it; a site command uploaded them afterwards;
- `pannier:doctor` would report the site's real pages as demo content left in production;
- an entry may point only to entries earlier in the files, so two pages whose buttons link
  each other cannot both be seeded;
- a redirect's `to_record` is a text field (`collection:id`), so the seed cannot name a page
  by handle;
- a seeded calendar import must have an address, and a real one carries a secret token that
  must not be in the repository; a placeholder is fetched and reported as failing;
- a seed's media are images only, so the pages' background videos could not be seeded;
- a second `pannier:seed` printed one line for each of dozens of records a site command had
  changed.

**Design.**

- **An own seed.** `pannier.Seed{Name: "fernhallow", Files: seed.Files, Own: true}` is the
  site's own content, not demo content. Its media need alt text (or `"decorative": true`) as
  every seed's do, but no free licence: `licence`, `source` and `author` are optional, and a
  licence may be any text ("All rights reserved"). `pannier:doctor`'s demo content check
  leaves it out. `pannier:seed` in production asks to confirm with "loads the site's own
  content" instead of the demo warning. History names it "Fernhallow content" rather than
  "Fernhallow starter content" (`ActorName`). After launch, `pannier:seed fernhallow --forget`
  hands its records over as now. A test in Pannier keeps every starter's seed not `Own`.
- **Videos.** A seed's media may be any type the library accepts (`Config.MediaTypes`, which
  includes MP4 and WebM by default), up to `MediaMaxSize`, checked when the seed is read. In a
  starter the licence rule still applies. A focal point is refused on a file that is not an
  image. `Seed.Files` is any `fs.FS`; docs/starters.md says to give large files with
  `os.DirFS` rather than embed them in the binary.
- **Links forward.** References resolve in two passes in the one transaction: the first
  writes each entry with its optional references to entries not yet made left out, the second
  updates those entries with them. Relation, many-to-many and link fields, at any depth in
  groups and blocks, can point forward. A required relation still needs its target earlier,
  since the first write must be valid, and the error says so. An entry written twice in one
  run gets two versions, both by the seed; the checksum and the recorded version are the
  second's.
- **A redirect to a record by handle.** In the collection `redirects.Collection()` returns,
  `"to_record": "pages:about"` names the record of `pages` with that handle, and is written
  as `pages:<id>`. A value whose second part is already an ID is kept. It resolves in the
  second pass, so a redirect may come before its page.
- **A calendar import without an address.** In `seed.json`'s `calendars`, `url` is optional.
  Without one the import is made with an empty address (`urlMasked` is ""), is never fetched,
  keeps its seeded `events` if it has any, and Calendar sync shows it as "No address yet" with
  **Give its address**, which opens the import's edit dialog. The calendar doctor check counts
  such imports and warns in production.
- **A shorter report.** Records kept because someone changed them are summed per collection
  and reason: "rooms: 12 kept as they are, changed since by Room import". `pannier:seed -v`
  (Laravel Go's verbosity flag) lists each one, as today's lines do. Deleted records are
  summed the same way.

**Public names.** `pannier.Seed.Own bool`. In the seed format (still format 1; every change
is optional or a relaxed rule): media of the library's types, not only images; `licence`,
`source` and `author` optional in an own seed; `url` optional in `calendars`;
`collection:handle` in a redirect's `to_record`; references to later entries. `pannier:seed
-v`.

**What does not change.** Starters' seeds keep every rule of ADR 0037; how a second run treats
edited and deleted records; `--fresh`, `--forget`, `--dry-run`; the seeds table.

**Tests.** An own seed with an "All rights reserved" image loads and a starter seed with it
fails; doctor with an own seed in production reports nothing; a video in a seed; a focal point
on a video refused; two pages linking each other; a required relation pointing forward fails
with its message; `to_record` by handle, before and after its page; an import with no address
is never fetched by `FetchAll` and shows its state; a second run with 12 changed records prints
one line, and with `-v` 12.

**Risks.** `Own` is a promise the site makes about its images; Pannier cannot check it. The
two passes add a version to each entry that points forward, on the first run only (later runs
find the targets in the seeds table). Large videos in an embedded seed grow the binary; the
docs point to `os.DirFS`.

**Size.** M in all: own seed and videos S, links forward and `to_record` S, the import without
an address S (with its admin state), the report S.

### 5. Smaller API changes

#### `SEO.Image` as a path

**What the site ran into.** Alt text per language (section 6) was missing, so the site's
photographs are records of their own, with a localized description, and a room's share image
is `photo.image`. `schema.SEO.Image` must name a media field, so the site's `Route.Image`
reads the photograph in each call, which docs/seo.md asks route functions not to do.

**Design.** `schema.SEO.Image` may be a path of one relation and a media field of its target:
`SEO: &schema.SEO{Image: "photo.image"}`. The registry checks it when the application starts
(the relation exists, its target has that media field, neither is private). `_seo` resolves it
for a list in one more query: the targets' IDs from every record, read once as the site's
reader, then the media items in the one query it makes now. The editor's hint under an empty
share image says where the suggestion comes from ("from Photo → Image"), and "Use suggestion"
copies the media item's ID into `seo_image` as now. Sitemaps read the relation for their image
entries the same way, one query per chunk. The result is `seo.Meta.Image` (`*seo.Image`,
`pannier.SEOImage` before 0.6's step 4).

**Public names.** None new: `schema.SEO.Image` accepts a path; its doc comment and docs/seo.md
say so.

**What does not change.** A plain media field name; `seo_image` winning over the fallback;
`Route.Image`, which still returns a media item's ID and still wins over `SEO.Image`.

**Tests.** `_seo` and the sitemap with a path, for a list (query count), an unpublished target
(no image), a target without an image; the registry refusing a path through a many-to-many
field, two relations, or a field that is not media.

**Risks.** Only one relation, so the cost stays one query per list. Size: S.

#### `MaxItems` on many-to-many fields

**What the site ran into.** `schema.Relations("featured", "rooms", schema.MaxItems(3))`
panics at start-up: "only a group, blocks or multi-select field has a number of items".

**Design.** `MinItems` and `MaxItems` apply to a relations field as they do to a multi-select
(ADR 0041): 0 means no limit, the value is checked after duplicates are removed
(`schema/validate.go`), the OpenAPI schema says `minItems` and `maxItems`, the admin's
relation picker stops offering more at the limit and says how many it takes, and the
validation messages are the ones lists use.

**Public names.** None new: `schema.MinItems` and `schema.MaxItems` accept a relations field.

**What does not change.** A relations field without a limit still has none; groups and blocks
keep their default of 100.

**Tests.** A write over the limit is a 422 on the field; under `MinItems` with items, a 422;
OpenAPI golden; the picker at the limit, in an admin test. Size: S.

#### `Update` on a single's query

**What the site ran into.** `Single("settings")` has `Get` but no `Update`; code reads the
record's ID and updates through `Collection("settings")`.

**Design.** `SingleQuery.Update` writes the single's record, in the locale `Locale` chose.
It goes through the same write path as `Query.Update` (permission, validation, the row lock,
`version.Append`). A single that has no record yet is `store.ErrNotFound`, as `Get` is;
creating it stays `Collection(name).Create`.

**Public names.** `(*SingleQuery).Update(ctx context.Context, values map[string]any)
(store.Record, error)`.

**What does not change.** `Get`; the REST API's singles. `Publish` stays on `Collection`; it
can be added to `SingleQuery` the same way when asked.

**Tests.** An update of the settings in the default locale and in another; before the record
exists (`ErrNotFound`); a reader that may not write (the same error as `Query.Update`); a
collection that is not single (an error, as `Get` gives). Size: S.

#### An `InvalidError` that names its field

**What the site ran into.** `store.InvalidError.Error()` is "store: the given data was
invalid", so a refused read showed as a bare 404 until the site logged the errors itself.

**Design.** `Error()` names the first field and its first message, and how many more:
`store: expand: sections.items.image goes too deep: expand follows at most 3 fields, such as
author.avatar. (and 1 more)`. Without fields it stays as now.

**Public names.** The text of `(*store.InvalidError).Error()`. No code in Pannier, `app/` or
the starters compares it.

**What does not change.** `Errors`, `Problems`, the 422 and its JSON body.

**Tests.** One field, several, none. **Risks.** Messages name fields and rules, not the values
sent, so logs gain no personal data; a test keeps a value out of the text. Size: S.

### 6. Expand, and alt text per language

**Expanding a path some blocks have (a bug).** A blocks field with two block types that
both have a group `items`, one with an `image` and one without:
`Expand("sections.items.image")` fails, because `itemField` (`store/expand.go`) follows the
first block's `items` only. The fix follows every candidate: each step through a list keeps
all the sub-fields of that name across block types, and the path is refused only when none of
them has the next field, or when they point at different things (the rule that exists).
Records whose block has no `image` expand nothing there. `expandHops` counts the same way. No
public names. Tests: the case above, a path no block has (refused), and two blocks whose
`image` fields point at different things (refused, as now). Size: S.

**Expand three deep.** `store.MaxExpandDepth` goes from 2 to 3, so
`Collection("bookings").Expand("room.photo.image")` reads. Every hop is one batched query, so a
request's worst case grows from 20 to 30 queries (10 paths). The constant's value, its error
message, docs/api.md and the OpenAPI description change; nothing else. Tests: three hops read,
four are refused. Size: S, with the bug.

**Alt text and captions per language** are [ADR 0029](0029-content-localisation.md) phase 3,
which says only "media alt text per locale" and leaves the design for later. ADR 0029's design
for fields applies as it is, and this record adds what phase 3 needs:

- The default locale's alt text stays in `pannier_media.alt`; other locales go in a side
  table, `pannier_media_locales` (media ID, locale, `alt`, `caption`), read with the locale's
  fallback chain, as `<collection>__locales` is (ADR 0029, question 1).
- Media items get a **caption** (the library has none today; rich text images keep their
  own caption), localized the same way.
- An expanded media item, `Media.Alt` and the new `Media.Caption` read in the read's locale;
  so do `seo.Image.Alt` and an image in rich text whose own alt is empty.
- The media dialog edits alt and caption per locale with the editor's locale switcher; the
  media API takes `?locale=` as records do; `media/media.json` in a seed may give `alt` and
  `caption` as one text or an object by locale.

New public names: `Media.Caption` (`caption` in expanded media and the media API), `?locale=`
on the media API. With it, the site's collection of photographs can go, and with it the need
for `SEO.Image` as a path and a third expand hop, though both stay useful. Tests follow ADR
0029's (fallback, `*`, versions of media). Size: M.

## Order and size

**Independent, each S:** the `InvalidError` text, `MaxItems` on relations, `SingleQuery.Update`,
and the expand bug with the third hop (one change in `store/expand.go`). They can go in one
pull request, first, in a day or two.

**Sharing code:**

- Sections 1, 2 and 3 share the view's language: `localdate` and `localroute` read
  `LocaleOf`. Section 1 comes first.
- Section 2 moves the date data into `i18n`, which the admin's server messages also use.
- The seed items (section 4) are all in `seed*.go`; the import without an address also touches
  `internal/calendar` and Calendar sync. Alt per language changes `media.json`'s `alt` too,
  so it follows the seed work.
- `SEO.Image` as a path is in `seo.go` and `sitemap.go`, after step 4 of the root split (done).

**Recommended order for 0.6:**

1. The four small fixes above (S each).
2. A view's language (S).
3. Routes in a second language (S); the starters and `app/` move to the helper.
4. Dates in the reader's language (S–M).
5. The seed of a site's own content (M).
6. `SEO.Image` as a path (S).
7. Alt text and captions per language (M).

About two weeks of work in all. Each step updates the site's workaround list, and the rebuild
drops a workaround when its step is released.

## Consequences

- Four new root names (`WithLocale`, `LocaleOf`, `RouteName`, the `LocalizedRoutes` method),
  one method on `SingleQuery`, one field on `Seed`, a date function and style type in `i18n`,
  and two view functions. ADR 0054's rule puts pure features below the root: the date
  formatting goes to `i18n`, and the three locale names stay in the root because they read the
  running site.
- The starters lose their own month tables and per-locale route loops.
- One more file of generated data (`i18n/formats.json`), kept in step by the check that exists.

## Questions for the owner

1. **The view's language on the context, `pannier.WithLocale` (section 1)?** Recommended: yes.
   View functions get the context, not the data, so a `.Locale` field on the view's data would
   need passing to every call. Alternative: explicit locales only, adding `{{strIn .Locale
   "name"}}` beside `menu` and `form`'s locale argument (works with `mail.Queue`, but every
   mail view writes the locale in every call).
2. **The date function's name: `{{localdate}}`?** Recommended: `localdate`. Alternatives:
   `datestr` (after `str`), or `when`. Not `date`, which is Laravel Go's and would replace it
   in every view.
3. **Date names from Node's `Intl`, through the script that exists, for the admin's 14
   languages and 20 regions (section 2)?** Recommended: yes, no new dependency, and the server
   writes dates as the browser does. Alternatives: a Go CLDR package (every locale, a new
   dependency, a CLDR version that differs from the browser's); or letting a site add its own
   names for a locale outside the list (`i18n.AddDateNames`), which can come later if a site
   asks.
4. **The seven styles (`short`, `medium`, `long`, `full`, `day`, `month`, `time`)?**
   Recommended: yes; `day` and `month` are what bookings and archives need. Alternative: only
   Intl's four date styles, leaving the rest to sites.
5. **Other locales' route names start with the code, `el.room` (section 3)?** Recommended:
   yes, as Laravel Go's `Name("el.")` groups do and as the rebuild did. Alternative: the
   Journal's suffix, `room.el`.
6. **`Own` in Go (`pannier.Seed{Own: true}`) rather than `"own": true` in `seed.json`
   (section 4)?** Recommended: Go. `pannier:doctor` and `ActorName` read the `Seed` value
   without opening its files, and a starter's test can check it. Alternative: the seed.json key,
   which travels with the files when a seed is copied.
7. **Videos in every seed, starters keeping the licence rule?** Recommended: yes. Alternative:
   videos in own seeds only, keeping starters small.
8. **`SingleQuery.Update` before the record exists is `ErrNotFound`?** Recommended: yes, as
   `Get` is. Alternative: create the record then (an "upsert"), which hides a missing seed or
   migration.
9. **Captions on media items with alt per language (section 6)?** Recommended: yes, as the
   roadmap item says. Alternative: alt only, captions staying on rich text images.

## Owner's decisions, 2026-12-21

The owner accepted every recommendation above: the view's language on the context
(`pannier.WithLocale`); the date function named `localdate`; date names from Node's `Intl`
through the script that exists, with no new dependency; the seven styles; other locales'
route names starting with the code (`el.room`); `Own` set in Go (`pannier.Seed{Own: true}`);
videos in every seed, starters keeping the licence rule; `SingleQuery.Update` before the
record exists is `ErrNotFound`; and captions on media items with alt text per language.
They are built in 0.6 in the order above, after the root package split.

## Note, 2026-12-22: the seed of a site's own content, as built

Section 4 is built as written, with these differences:

- **Give its address.** Calendar sync had no edit dialog for an imported calendar. The
  service gains `UpdateImport` (name and address, the add dialog's checks, a version), the
  admin a `PATCH …/calendar-sync/imports/{id}` and an edit dialog with both fields. It opens
  only from **Give its address**, on a calendar without one; saving fetches it once, as
  adding does. A calendar with no address and no seeded `events` stores no copy.
- **A redirect before its page** cannot be written without `to_record`, since a redirect
  needs a path or a page. It waits, and is made in the second pass (one version), rather
  than written twice; so does a redirect the seed made before and now points at a page added
  later in the files. A redirect that points to another waiting entry is refused, naming it.
- **Versions of an entry written twice.** Each write has the versions any save has: with
  `_publish`, the second pass is an update and a publish, so the entry has four on the first
  run. The seed records the second pass's update, as it records an entry's last save, not
  its publish.
- **A required many-to-many field** is refused only when all its targets are later in the
  files; with some earlier, the first write keeps those.
- **Type from the bytes.** A seed's media are read with the detector uploads use
  (`mimetype`, already a dependency) instead of `http.DetectContentType`. The three
  starters' seeds give the same records, versions and checksums: each was seeded with the
  old code and run again with the new, and the other way round, writing nothing either
  way, and the two databases hold the same records and versions.
- **`--forget` of an own seed** keeps its imported calendars with its other records: they are
  the site's booking calendars, not a demo's, and once given an address removing them would
  free booked dates.
- **The shorter report** keeps one record's own line ("rooms/oak is kept as it is: edited by
  …"); a group of more than one becomes one line.
- **`--fresh` and cycles.** The store refuses to delete a record another still uses, so
  records the seed made that point to each other through relations (a room to its page, the
  page's block to the room) are kept by `--fresh`, each with a note. Links do not count.
  Before forward references a seed could not hold such a cycle; docs/starters.md says so.

## Note, 2026-12-22: `SEO.Image` as a path, and alt text per language, as built

Sections 5 (`SEO.Image` as a path) and 6 (alt text and captions per language) are built as
written, with these differences and choices:

- **One more query.** The targets are read with one `store.List` of their IDs as the site's
  reader. A list used to run a count beside its select; a first page with room to spare now
  takes its length as the total, so the read is one statement, and so is each of the
  sitemap's reads by ID. A 15-room list reads the photographs' images in one query, as a
  5-room list does; a sitemap file in two locales does too (`tests/seo_path_test.go`). The
  other query on the photographs is the store's existing check that a relation's target is
  published, which every read of a relation makes.
- **A sitemap in several locales.** When the target's media field is localized, the one
  query reads it with `*` and each locale takes its value along its chain. A chunk whose
  records point to more than a page (100) of distinct targets, possible only through a
  localized relation, takes a query per 100.
- **The hint** joins the two labels in Go ("Photo → Image") rather than adding a message.
- **Decorative images.** The library has no decorative mark: an item without alt text in the
  default locale has none, and the dialog's help says so in that locale only; in another,
  an empty text falls back. What marks an image decorative, a rich text image's own alt
  `""` and a seed's `"decorative": true`, holds in every locale: the first is never
  replaced by the file's text, the second writes no alt text in any locale.
- **Missing.** The dialog's switcher marks a language other than the default *Missing*
  when it has neither text of its own while another language has one. Nothing is out of
  date: media versions are not compared per field as records' are.
- **Where the fallback comes from.** Media items get no `_locale`, `_locales` or
  `_fallback` keys, which the ADR does not name; the admin works out a missing text's
  fallback and its locale on the server, from a `*` read.
- **Permissions.** A role's `Locales` limit which languages' texts it changes, as for a
  record's localized fields. The file's other details, and uploading, stay shared and
  unlimited, as before; a German translator still uploads, and writes German alt text.
- **History.** Media items have a list of changes, not compare or restore, so what follows
  is the list (each language's change named, "Alt text (Deutsch)") and the snapshots, which
  hold every locale.
- **The planner** deletes a removed locale's rows and swaps texts when the default locale
  changes, as ADR 0029 does for collections; with no texts in the new default it plans
  nothing.
- **Writes.** `UploadMedia` and `UpdateMedia` take `"alt"` and `"caption"` as one text, the
  default locale's, or an object keyed by locale, so neither signature changes; the API,
  the admin and the agents' tools turn `?locale=de` into `{"de": …}`. A multipart upload
  takes one text in `?locale=`. The answer to a write in a locale is in that locale.
- **Captions** take at most 500 characters, as a rich text image's caption does, and a
  rich text image without a caption of its own does not show the file's.
- **Types.** OpenAPI has `MediaAllLocales`, `MediaAllLocalesInput` and `MediaTexts` on a
  site with locales; the TypeScript `MediaAllLocales` needs the `ByLocale` helper that
  localized collections bring, so a site with locales but no localized field does not get
  it.
- **Seeds.** The three starters' seeds give the same records and checksums: each was seeded
  with the code before this change and run again with the new, and the other way round,
  writing nothing either way; the media rows are identical. On a site with locales, the
  upload's version names `alt.en` rather than `alt`.
- **Found in review.** A read of every language (`?locale=*`) gave each image in rich text an
  object of texts, so a page rendered from it lost its images' alt text. A document is one
  language's: its images' files have that language's texts, along its fallback chain.

## Note, 2026-12-22: Laravel Go v0.5.0 and sections 1 to 3

**The owner accepted this on 2026-12-22.** Laravel Go v0.5.0 has a current language on the
context: `lang.WithLocale(ctx, "el")` sets it, `lang.Locale(ctx)` reads it (`APP_LOCALE` when
none was set), and queued jobs, workflows and queued emails keep it. It has no dates in a
language and no routes per language.

- **Section 1 changes: no `pannier.WithLocale`.** Two current languages on one context would
  disagree. A site uses `lang.WithLocale`, or `mail.To(…).Locale("el")`, and Pannier's `str`,
  `menu`, `form` and `Content.String` read Laravel Go's. For a request, Pannier's middleware
  sets it from the page's address, so Laravel Go's own messages and `htmlLang` are in the
  page's language too, and a site that sets another afterwards wins. The admin and the API
  are left alone. The order is otherwise section 1's: a locale given to the function, the
  context's, the default. A current language that is not one of the site's locales gives the
  default locale rather than an error, since `APP_LOCALE` may be any language. Codes are
  matched with `-` or `_` (`pt-BR`, `pt_BR`).
- `pannier.LocaleOf(ctx)` stays: the content locale of the current language.
- **The risk section 1 names goes away:** a queued email is built in the language it was
  queued in.
- **Section 2 (`localdate`, `i18n.FormatDate`) and section 3 (`LocalizedRoutes`, `RouteName`,
  `localroute`) stay as accepted**, reading `LocaleOf`.
- **Section 1's public names** are then `pannier.LocaleOf` alone.

## Note, 2026-12-22: sections 1 to 3, as built

Sections 1 to 3 are built as the note above changed them, with these choices and
differences:

- **Where the language is set.** `siteLanguage` is appended to Laravel Go's global stack by
  Pannier's `Register`, so it runs after Laravel Go's own global middleware and before every
  middleware the application adds (Laravel Go applies `Options.Middleware` after packages),
  every web route, the fallback and a 404. A middleware or handler of the application that
  calls `lang.WithLocale` afterwards wins; one it prepends to the global stack runs first and
  is replaced on a page of the site. It leaves alone the admin, `/api`, `/storage`, the draft
  view and form posts, and is not installed on a site without locales.
- **Matching.** `pt` on the context is `pt-BR` on a site with `pt-BR` (the first of the
  site's locales with that language), as Laravel Go's `PreferredLocale` matches; `de-AT` is
  `de`; a language that is none of the site's is the default. A locale given to `menu`,
  `form`, `MenuIn` or `StringIn` that is none of the site's stays an error naming `locale`;
  one that matches after normalizing (`pt_br`) is used.
- **Jobs and commands** that set no language read `APP_LOCALE` through `lang.Locale`, where
  0.5 read the default locale. Laravel Go's own default is `en`, which would have turned the
  background emails of a site in Greek first into English on upgrading. So on a site with
  locales Pannier sets Laravel Go's default to the site's default locale when `APP_LOCALE` is
  not set; when it is, it is honoured, and `pannier:doctor` warns if it is another locale.
- **`LocaleOf` panics without an application**, as `From` does; Pannier's own reads (a
  `Content` used with a plain context in a test) fall back to the default.
- **A form's confirmation** is sent with `mail.To(…).Locale(sub.Locale)`. Found on the way,
  not fixed here: on a site with `forms.Localized`, a form with a confirmation cannot be
  published, since the publish's check reads its fields by locale.
- **Dates.** The data is `i18n/formats.json` (52 KB), as written; the code is in
  `internal/datefmt`, which `i18n` and the admin both call, so `i18n` exports only
  `FormatDate`, `DateStyle` and its seven names and stays standard library only (tags are
  normalized by hand instead of with `golang.org/x/text/language`). `formats.mjs` checks
  each style's pattern and names against `Intl` for every day of 2009 and 2026 before it
  writes, and writes `i18n/testdata/dates.json`, Intl's output for 14 sample moments in
  every style, which Go's test compares `FormatDate` with. V8's `format` writes a space
  where `formatToParts` has a narrow no-break space (before AM and PM, inside `a. m.`):
  the styles take `format`'s, what a page shows; the admin's existing fields are unchanged,
  and the server messages' dates were checked identical for every tag. `FormatDate` writes
  an unknown style as `medium`; `localdate` refuses one, naming the styles. On a site
  without locales, `localdate` reads `lang.Locale` (`APP_LOCALE`).
- **Routes.** `LocalizedRoutes` records the names the default locale's pass added (from the
  router's table), so `RouteName` localizes only those; `""` is the current language, and a
  locale that is none of the site's gives the plain name. The default locale's routes and a
  path locale's carry no domain, so a site that has a host locale and path locales answers
  `example.gr/de/…` too (in Greek, the host's language); restricting them to the default's
  host would break `localhost`. Laravel Go's kernel trims a trailing slash before routing,
  so `Site.TrailingSlash` changes no route, only what `localroute` writes.
- **The starters** ship English only. Their route tables (`route:list`) and a crawl of every
  page from the home pages and sitemap were compared before and after, also with German
  added: the same addresses, statuses and redirects; route names change as listed in the
  CHANGELOG. The Journal's dates follow `Intl`'s English (`December 9, 2026`, it wrote
  `9 December 2026`) and its archive's month headings are `month` (`December 2026`).
- **A bug found on the way, fixed.** A form on a site with `forms.Localized` could not be
  published with a confirmation to its sender: a publish holds each localized field by
  locale, and the check read none of the form's questions there. The other checks of its
  questions were passed over at a publish for the same reason; they run now, for the
  default locale's list, and every other locale's is compared with it.

## Note, 2026-12-22: 0.6 released

Every section is built and released in v0.6.0.
