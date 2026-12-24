# Starter sites

A starter is a whole Pannier site you copy and make your own: collections, routes,
templates, stylesheets and demo content. Once installed it is your application; nothing
ties it to the starter afterwards. The decision is [ADR 0037](adr/0037-starter-sites.md).

| Starter | What it is |
| --- | --- |
| `journal` | "Loom & Lever", a magazine in English, in three themes an editor picks in Site settings (Bureau, Studio, Signal; see [Themes](#themes)), each light and dark. Home (lead story, newsletter, numbers counted from the content, topics, latest, a timeline, a quotation, authors; arranged by the theme), articles (cover with caption and credit, byline, reading time, pull quotes, author box, newer and older, related), the article list with topic links and numbered pages, topic, author and authors pages, an archive by month, server-side search, pages built from blocks in a tree with breadcrumbs (About, Privacy, Image credits), Contact and Newsletter pages built with Pannier's forms, header and footer menus, site strings for every phrase, Atom feeds for all articles, each topic and each author, sitemaps. No JavaScript; per theme two stylesheets and one font (Manrope, Geologica or Inter, SIL OFL 1.1). |
| `studio` | "Tidewell Studio", a small design studio's site in English, in three themes an editor picks in Site settings (Warm, Bold, Calm; see [Themes](#themes)), each light and dark. A home page (a single with drafts) and pages built from twelve blocks (hero, text, features, services, picture and text, testimonials, gallery, questions, call to action, contact, clients, team), services with a page each (price, duration, what is included, their testimonials, JSON-LD), team members with initials, testimonials with stars, a contact form that emails each message, opening hours and contact details in Site settings, a site editor role that may not change the settings, header and footer menus, site strings for every phrase, sitemaps. No JavaScript. The demo images were generated for Studio (Apache-2.0). Warm and Bold serve one font each (Inter, Manrope); Calm uses the system's. |
| `fernhallow` | "Fernhallow House", a made-up six-room guesthouse in a Devon village, in English, French and German, where guests book a room: every page built from sections, bookings and their emails in the guest's language, and the proving ground of [applications](applications.md) (ADR 0050). Rooms with a page each (photograph, rate, beds, features), and bookings as a data collection: `ChangesOnly` history, references such as `BK-2026-0042`, no overlapping stays in a room unless cancelled or released, no more guests than the room sleeps, a total filled in from the rate. A five-step booking flow in plain HTML forms (dates and guests, room, details, deposit, confirmed) beside a "Your stay" summary, written through the local API with an idempotency key: the booking is held while the guest pays the first night on a pretend provider's page, and a workflow confirms it on the provider's webhook or releases it after 30 minutes. A confirmation email from a queued listener, a pre-arrival email and an arrivals report on the scheduler, and Refund deposit; `make dev` runs a queue worker and the scheduler beside the server. Home page, pages (Breakfast, The village, Privacy, Photo credits), a front desk role, about thirty demo bookings, calendar sync (a feed offered for each room, and the Riverside room importing a sample booking site's calendar), header and footer menus, site strings for every phrase, sitemaps. One stylesheet, light only, no web fonts and no JavaScript; generated images and CC0 landscapes. Check it in a browser with `make fernhallow-check`. |

## Installing one

You need [Go 1.27](https://go.dev/dl/).

```sh
go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite
cd mysite
make dev
```

`pannier-new` downloads the starter at its own version through the Go module proxy, as
`go get` does, and copies it into `mysite/`, which must not exist or be empty. It then:

1. gives the copy its own module path (`--module example.com/mysite`; the directory's name by
   default) and rewrites the imports to it;
2. makes it depend on that Pannier release, and runs `go mod tidy`;
3. writes `starter.json` (`{"starter": "journal", "pannier": "v0.1.0"}`), so `pannier:doctor` and
   bug reports can say what the site was made from;
4. writes `.env` with a new key (`go run . key:generate`).

`make dev` creates the database, loads the demo content, prints a development admin's
password once and serves the site on <http://localhost:8000>, with the admin at `/admin`.
If port 8000 is taken, it stops before setting anything up and says so
(`go run . pannier:doctor --port` checks the port alone): set `SERVER_PORT` in `.env` to
another port, and `APP_URL` to match (links, feeds and sitemaps use it). Without make:

```sh
go run . migrate && go run . pannier:migrate -n && go run . db:seed
go run .
```

| Flag | Does |
| --- | --- |
| `--starter <name>` | The starter to copy (default `studio`). |
| `--module <path>` | The new site's module path. |
| `--version <v>` | The Pannier release to use, when it is not `pannier-new`'s own, such as `v0.1.0`. |
| `--setup` | Also run the three commands above. |
| `--no-seed` | Leave the demo content (`seed/`) out. |
| `--list` | List the starters. |
| `--from <dir>` | Copy from a starter directory in a Pannier checkout, such as `./starters/journal`, and build against that checkout; the directory names the starter, so `--starter` is not needed. CI and contributors use it. |

The copy has a `Dockerfile` for putting it online ([deploy.md](deploy.md)).

`pannier-new` never runs `git init` and never pushes anything.

**Which version.** `pannier-new` reads its own version from Go's build information: `go run
github.com/panniercms/pannier/cmd/pannier-new@v0.1.0` (or `@latest`, or `go install …@v0.1.0`)
is version `v0.1.0`, and downloads `github.com/panniercms/pannier/starters/<name>@v0.1.0`, which
each release tags on the same commit as Pannier itself
([CONTRIBUTING.md](../CONTRIBUTING.md#releasing)). A `pannier-new` built or run from a
checkout (`go run ./cmd/pannier-new`) is not a release and does not guess one: it asks for
`--from ./starters/<name>`, which uses the checkout, or `--version`.

When the download fails, `pannier-new` says why: a starter that release does not have (`--list`
shows this `pannier-new`'s), a version that is not a Pannier release, or no connection to the
module proxy (`GOPROXY`), when `--from` with a checkout works offline. It honours `GOPROXY`,
`GOPRIVATE` and `GOFLAGS` like `go get`, and the download is checked against the checksum
database.

**Upgrading later.** Upgrade Pannier as in any application (`go get
github.com/panniercms/pannier@v0.2.0`); CHANGELOG.md says what to change. Improvements to a
starter are not pushed into existing sites; each release's CHANGELOG links the diff of
`starters/` for anyone who wants to copy a fix.

## Seeding

`pannier:seed` loads a seed: demo content written as JSON and Markdown, with its images. A
site registers its seeds in `pannier.Config`:

```go
//go:embed seed.json content media
var Files embed.FS // in the seed package

pannier.Config{
	Seeds: []pannier.Seed{{Name: "journal", Files: seed.Files}},
}
```

```sh
go run . pannier:seed                  # every seed (or name one: pannier:seed journal)
go run . pannier:seed --dry-run        # check the files and say what would change
go run . pannier:seed --users          # also make the demo accounts, printing their passwords once
go run . pannier:seed journal --fresh  # delete what the seed made, then load it again
go run . pannier:seed journal --forget # keep the records as your own; the seed lets go of them
                                       # (and removes the calendars its lanes import)
go run . pannier:seed -v               # list each record kept as it is, not a line per collection
```

Every write goes through the local API as the system, named "Journal starter content"
(`Seed.ActorName`, which a hook can compare with a change's actor to leave the demo content
alone), so it has a version in History like any other change, and one transaction holds the whole run: a mistake in the
files writes nothing, and names the file and line.

**Running it again is safe.** Pannier remembers what each seed made (the `pannier_seeds`
table). A second run changes only what changed in the seed's files. A record an editor has
changed since is kept as it is, and a record someone deleted is not made again; the summary
says which, one line per collection and who changed them ("rooms: 12 kept as they are,
changed since by Room import"), or one line per record with `-v`. `--fresh` deletes only the records the seed made, lists those an editor changed
and asks first (`--force` skips the question); each delete can be restored from History.

A field you take out of an entry keeps the value it has on the site. To empty it, give it as
`null`: a redirect that changes from a path to a page is `"to": null, "to_record": "pages:about"`.

**In production** `pannier:seed` asks before it writes, and `--force` is needed in scripts.
`db:seed` loads seeds only in the local environment. While published demo content remains
in production, `pannier:doctor` warns about it: replace it, delete it, or run `pannier:seed
<name> --forget` to keep it as your own.

**Media.** A file is never replaced in place: to change one, give the new one a new file
name. Alt text and the focal point are updated when they change.

### A site's own content

A seed is also how a site brings in its own content, such as the pages of a site being
moved to Pannier. Mark it `Own` ([ADR 0055](adr/0055-what-rebuilding-a-real-site-found.md)):

```go
Seeds: []pannier.Seed{{Name: "fernhallow", Files: os.DirFS("seed"), Own: true}},
```

An own seed is the site's content, not demo content:

- its media need alt text (or `"decorative": true`) as every seed's do, but no free licence:
  `licence`, `source` and `author` are optional, and a licence may be any text
  ("All rights reserved"). `Own` is a promise you make about your photographs; Pannier
  cannot check it;
- `pannier:doctor` does not report its records as demo content in production;
- `pannier:seed` in production asks before it "loads the site's own content";
- History names it "Fernhallow content" rather than "Fernhallow starter content";
- `--forget` hands its records over as for any seed, and keeps its imported calendars,
  which are the site's.

A starter's seed is never `Own`; each starter has a test that says so.

**Large files.** `Files` is any `fs.FS`. Videos make a binary large when embedded: give the
seed with `os.DirFS("seed")` and deploy the directory beside the binary instead. A seed's
files are read as streams, never whole into memory.

## The seed format

```
seed/
  seed.go              //go:embed seed.json content media
  seed.json            the seed's name, the order of collections, demo users
  media/media.json     every file: alt text, focal point, source and licence
  media/*              the images, and videos or any file the media library accepts
  content/<name>.json  the records of a collection, as a JSON array
  content/<name>/*.md  long rich text, one file per text
```

`seed.json`:

```json
{
  "format": 1,
  "name": "journal",
  "order": ["settings", "authors", "tags", "articles", "pages"],
  "users": [
    {"handle": "editor", "name": "Alex Editor", "email": "editor@example.com", "role": "editor"}
  ]
}
```

`order` lists the collections. A record may point to any record of the seed, earlier or
later in the files: references to a record not made yet are left out of its first write
and written in a second pass, in the same transaction, so two pages can link each other.
The record then has two saves in History, both by the seed, on the first run only (later
runs find the targets made). A required field still needs its record earlier, since the
first write must be valid, and the error says so. Records that point to each other through
relations (a page to a room, the room to the page) cannot be removed by `--fresh`: each is
still used by the other, so both are kept, with a note; links between pages do not count.
A user's `role` is a role's name, or a role to create
(`{"name", "label", "description", "allow", "locales"}`).

`media/media.json`:

```json
[
  {
    "file": "analytical-engine.jpg",
    "alt": "Babbage's Analytical Engine trial model in a glass case at the Science Museum in London, with brass columns and rows of gear racks.",
    "focal_point": {"x": 0.5, "y": 0.5},
    "folder": "Covers",
    "title": "Analytical engine trial model, Charles Babbage, 1834-1871 - Science Museum, London",
    "source": "https://commons.wikimedia.org/wiki/File:Analytical_engine_trial_model,_Charles_Babbage,_1834-1871_-_Science_Museum,_London_-_DSC05565.jpg",
    "author": "Daderot (photograph); Charles Babbage (object, 1834-1871)",
    "licence": "CC0-1.0",
    "checked": "2026-12-09"
  }
]
```

A seed's media may be any type the media library accepts (`Config.MediaTypes`: images, and
MP4 and WebM videos by default), up to `Config.MediaMaxSize`, checked from the files' bytes
as uploads are, before anything is written. A focal point is for images only. `alt` and
the optional `caption` are one text, the default locale's, or on a site with locales an
object keyed by locale (`{"en": "The oak room", "el": "Το δρύινο δωμάτιο"}`); an object
needs the default locale's alt text. A decorative image has no alt text in any locale. Every file
needs `alt` (or `"decorative": true`), a `source` and an `author`, and a
licence anyone may reuse without asking: `PDM` (public domain), `CC0-1.0`, or `Apache-2.0`
for the project's own images (an own seed's need only `alt`). `folder`, optional, is the path of the media library's
folder the image goes in (`"Campaigns/Spring"` nests), made when missing; give it the
same path as the fields' `schema.UploadFolder`, so a demo's files are where an editor's
uploads would go. When an entry gains a folder, running the seed again moves the image it made
there, unless an editor has changed the image since; `--fresh` leaves the folders, empty. Every file in `media/` must be listed. A starter's
`CREDITS.md` repeats the list for readers.

`content/articles.json`:

```json
[
  {
    "_handle": "analytical-engine",
    "_publish": true,
    "title": "Notes on the Analytical Engine",
    "body": "@analytical-engine.en.md",
    "cover": "analytical-engine.jpg",
    "date": "-2d",
    "author": "ada",
    "tags": ["machines", "ideas"],
    "_locales": {
      "de": {"title": "Notizen zur Analytischen Maschine", "body": "@analytical-engine.de.md"}
    },
    "_history": [{"title": "On the Analytical Engine"}]
  }
]
```

Each value is read by its field's kind:

| Field | In a seed |
| --- | --- |
| Relation, relations | A record's `_handle` (`"ada"`), or `"authors/ada"` |
| Link | `{"type": "record", "collection": "pages", "id": "about"}`, the record by handle |
| Media | A file name in `media/` |
| A redirect's `to_record` | `"pages:about"`, the page by handle; written as `pages:<id>`. A redirect may come before its page: it is then made in the second pass |
| Date, date and time | `"-2d"`, `"+3h"`, `"-1w"`, `"+30m"` from the time of seeding, or a date (`2026-12-24`) or time (`2026-12-24T09:00:00Z`) |
| Rich text | Markdown, or `"@file.md"` for `content/<collection>/file.md` |
| Group, blocks | Objects, read field by field the same way; a block has `_type` |
| Anything else | As the API takes it |

The keys that start with `_` are the seed's own:

| Key | Does |
| --- | --- |
| `_handle` | Names the record, so others can point to it and a second run finds it. |
| `_publish` | Publishes the record (collections with drafts). |
| `_locales` | The record's values in other languages, for a site with more than one: `{"de": {…}}`, localized fields only. Fernhallow House's seed has French and German. |
| `_schedule` | Schedules the publish: `"+3d"` or a time. |
| `_history` | Earlier states, oldest first, saved before the final one, so History and Compare have something to show. |

**Markdown.** Rich text takes a subset that maps to Pannier's rich text
(`richtext.FromMarkdown`): paragraphs, `##` to `####` headings, bold, italic, code,
links, flat bullet and numbered lists, block quotes, fenced code, and an image on a line of
its own, `![alt](file.jpg "caption")`, in fields that allow images. Anything else (tables,
HTML, nested lists, `#` headings) is refused with its line, rather than lost.

## Writing a starter

A starter is a Laravel Go application module in `starters/<name>/`, shaped like `app/`:

```
starters/journal/
  go.mod                module github.com/panniercms/pannier/starters/journal
                        replace github.com/panniercms/pannier => ../..
  main.go, bootstrap/   as in app/
  content/content.go    collections, blocks, image presets, locales, Site routes, Seeds
  content/types_gen.go  go run . pannier:generate --go content/types_gen.go
  handlers/             the pages, reading content with the local API
  routes/web.go
  resources/views/      layout.html and one template per page; home/<theme>.html
                        where a theme's home page differs (the Journal's)
  public/themes/        base.css, shared, and <theme>.css, one per theme; no build step
  public/fonts/         the fonts the starter serves, with their licences (the Journal's)
  public/previews/      block preview pictures (SVG)
  seed/                 demo content (above)
  tests/feature/        every page answers; the seed is idempotent
  Dockerfile, .dockerignore, docker/site.sh
                        the container image; the same files in every starter (a test
                        checks), tried with scripts/check-image.sh <name>
  README.md, CREDITS.md
```

**Languages.** A starter registers its pages with `content.Pannier.LocalizedRoutes`, so a
language a site adds to `Locales` gets every page under its code (`/de/articles`, named
`de.articles`), reads the page's language with `pannier.LocaleOf(r)`, and writes dates with
`{{localdate}}` or `i18n.FormatDate` rather than tables of month names
([localisation.md](localisation.md#pages-in-each-language)).

Run it in place while you work on it, against the checkout:

```sh
cd starters/journal
go run . pannier:migrate -n && go run . db:seed && go run .
```

Check it as users get it, installed with `pannier-new --from`, built, tested, seeded twice
(the second run must change nothing) and served:

```sh
make starters
```

CI runs the same on SQLite and PostgreSQL. A pull request that changes Pannier's public API
fixes the starters in the same pull request.

**Budgets.** No JavaScript and no web fonts unless the starter needs them; one stylesheet
under 15 KB; a page under 300 KB on a phone at 390 px on a first visit, everything the
browser fetches counted. The Journal bends two of these, as ADR 0037's note on its three
themes records: one self-hosted font per theme (32–67 KB) and 41–44 KB of CSS per theme
(`base.css` and the theme's file, 10–11 KB gzipped). The 300 KB budget stays, for every
page of every theme at device pixel ratios 1, 2 and 3: its `partials/picture.html` offers
phones images at most at twice their size, and lists show only their first article large on
phones, the others as rows with a small square picture. Studio has the same two
exceptions, smaller: one font for Warm and Bold, none for Calm, and 24–26 KB of CSS per
theme; its pages weigh 37–133 KB. Images are public domain or CC0, or the project's own
images under Apache-2.0, each with its source and licence in `media/media.json`, and are left out when the
licence cannot be confirmed.

## Themes

The Journal and Studio each come in three themes over their own templates and content;
Fernhallow House has one look. An editor picks one
in **Site settings → Look → Theme**; the next page shows it. (The Journal's Studio theme
and the Studio starter only share a name.)

### The Journal's

| Theme | Look | Font |
| --- | --- | --- |
| **Bureau** (default) | A business-site structure for a magazine: the lead article beside its picture, the newsletter, the archives the pictures come from, numbers counted from the content, numbered topics, "why read" with a picture and a list, the latest, a timeline of the articles' years, a quotation on a dark band. Articles in a feed beside a sidebar. Tinted article head with "On this page". | Manrope |
| **Studio** | A creator-style publication: a large photograph under the magazine's line, the newsletter, four picked articles as tall cards, a feed beside a sidebar (about, search, topics with counts, newest). | Geologica |
| **Signal** | Product-site polish: a centred heading on a soft glow with the numbers, a grid of the newest, topic tiles, a list of older stories, the writers, the newsletter card. | Inter |

**What an editor changes in the admin.** The home page's words (headings, the quotation,
the list of reasons, the archives' names, the numbers' labels) are site strings, under
**Site strings → Home page** and **Sidebar**. Its pictures and links (the
picture beside "why" and where its button leads, the quotation's portrait and link, Studio's
"Start here" articles) are in **Site settings → Home page**. An article's **Year of the
story** places it on Bureau's timeline. The numbers (articles, minutes of reading, topics,
authors, the years covered, and languages once there is more than one) are counted from the content; nothing is made up.
**Site settings → Look → Brand colour** replaces the theme's colour on buttons and bands in
the light scheme.

**How it works.** `handlers/theme.go` reads the theme from Site settings. The layout loads
`public/themes/base.css`, the rules every theme shares, then `public/themes/<theme>.css`,
which sets the tokens (colours, radii, the font) for the light and dark schemes and adds the
theme's own sections, and preloads only that theme's font. Every page uses the same
templates and partials; a theme changes markup only where its layout differs: the home page
is a view per theme (`resources/views/home/<theme>.html`, chosen by `themed`, which falls
back to the shared view and then to Bureau's), and the article and list views ask
`.Theme` where the sidebar or "On this page" goes. While developing (`APP_ENV=local`),
`?theme=studio` shows any page in another theme without changing the setting; a live site
ignores it.

**Making a new theme.**

1. Add its name to `Themes` in `content/content.go` (and its label to each
   `lang/<code>.json`, `settings.theme.option.<name>`, if you translate the admin), then
   `go run . pannier:migrate`.
2. Copy the theme closest to what you want, such as `public/themes/studio.css`, to
   `public/themes/<name>.css` and change the tokens; add sections for what the base does
   not have.
3. Put its font in `public/fonts/` with its licence, credit it in `CREDITS.md`, and add it
   to `themeFonts` in `handlers/theme.go`.
4. Only if its home page is arranged differently, add `resources/views/home/<name>.html`
   (start from the closest one); other pages follow the base.
5. Check it: `go test ./...` in `starters/journal` (add its home page's text to `homes` in
   `tests/feature/site_test.go`), then `make journal-themes`, which runs axe (WCAG 2.2 AA) on
   every page at 390 and 1440 px in light and dark, and weighs every page at 390 px and
   device pixel ratios 1, 2 and 3 against the 300 KB budget.

### Studio's

| Theme | Look | Font |
| --- | --- | --- |
| **Warm** (default) | Cream and terracotta: a pill menu, the hero beside a painted panel with two figures as chips, a row of clients, services as a grid of cards with one large and dark, a testimonial on a soft card, a terracotta call to action. | Inter |
| **Bold** | Dark with a lime accent: oversized type with the hero's emphasis outlined, a strip of figures, services as numbered rows, work as tiles with captions on them, a lime call to action. Dark by default, with a light variant. | Manrope |
| **Calm** | Serif headings and sage green: the name centred between the menu and the button, the hero beside an arch with the opening hours, services in two columns, a testimonial on a full-width band, round portraits, a footer in columns. | The system's serif and sans |

**What an editor changes.** Every block's words and pictures, in the home page and the
pages; the hero's **Emphasis** (set in colour, outlined or in italics, by theme) and its
**Figures** (chips on Warm's panel, Bold's strip; Calm shows the first opening hours
instead); the services' **Set large** (Warm's large card) and **Icon**. **Site settings →
Look → Colour scheme** keeps the theme's own (Warm and Calm follow the visitor's device,
Bold is dark), or follows the device, or fixes light or dark. **Brand colour** replaces
the theme's on buttons and bands in the light scheme.

**How it works.** As the Journal's, with three differences. Colours are `light-dark()`
pairs in each theme's tokens, so one value serves both schemes, and `<html
data-scheme="auto|light|dark">` (from `scheme` in `handlers/theme.go`) sets CSS's
`color-scheme`. The pages share one block renderer, `partials/blocks.html`, and only the hero
has a partial per theme (`partials/hero-<theme>.html`); a theme arranges the rest with CSS.
Without a picture, a hero and a service show `partials/art.html`, abstract shapes coloured
by the theme's `--art-*` tokens. While developing, `?theme=bold` and `?scheme=light` show
any page another way.

**Making a new theme.** As for the Journal: add its name to `Themes` in
`content/content.go` (and its label to each `lang/<code>.json`, if any); copy the closest
`public/themes/<theme>.css` and change the tokens; add its font to `themeFonts` in
`handlers/theme.go` (or none); add `partials/hero-<name>.html` and a line for it in
`partials/blocks.html` only if its hero is arranged differently; add it to `darkThemes` if
it is dark by default. Check it with `go test ./...` in `starters/studio` (add its hero to
`heroes` in `tests/feature/site_test.go`), then `make studio-themes`, which runs axe on every
page at 390 and 1440 px in light and dark (with `?scheme=`, so Bold's light variant is
checked too), checks the edit bar, and weighs every page at 390 px and device pixel ratios
1, 2 and 3. `scripts/studio-themes.sh --shots <dir>` saves screenshots of the main pages.
