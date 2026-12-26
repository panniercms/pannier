# Changelog

Every release of Pannier is listed here, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and Pannier uses
[semantic versioning](https://semver.org): while the major version is 0, a minor
release may break the public API; a patch release never does. See
[ADR 0017](docs/adr/0017-versioning-and-releases.md).

## Unreleased

## [0.7.0] - 2026-12-26

Starters: what changed in them since v0.6.2 is `git diff v0.6.2 v0.7.0 -- starters/`.

### Breaking

What 1.0 promises to keep is decided ([ADR 0056](docs/adr/0056-what-1-0-promises.md)), and
what it does not promise becomes private. The starters need no change for it.

- **`Pannier.Store()` is gone.** The content API does the same work with the same checks:

  | Instead of | Write |
  | --- | --- |
  | `cms.Store().List(ctx, p, "articles", store.ListOptions{…})` | `cms.As(p).Collection("articles").Where(…).List(ctx)` |
  | `cms.Store().Create(ctx, access.SystemPrincipal("Import"), "articles", v)` | `cms.System("Import").Collection("articles").Create(ctx, v)` |
  | `cms.Store().History(ctx, p, "articles", id)` | `cms.As(p).Collection("articles").Versions(ctx, id)` (new) |
  | `cms.Store().ListMedia`, `UpdateMedia`, `DeleteMedia` | `cms.As(p).Media()` with `List`, `Get`, `Update`, `Delete`, `Versions` (new) |
  | `cms.Store().Submit(…)` | `cms.System("Import").Submit(ctx, "contact", answers)` (new) |

- **What only Pannier's scheduler and admin call is private:** `Pannier.PublishDue`,
  `DeliverWebhooks`, `FetchCalendars`, `NotifyTokenExpiry`, `SyncDeclaredWebhooks`,
  `ServeStdio`, the eight `Prune…` methods, `OpenPreview`, `CheckPreview`, `ReadPreview`,
  `SavePreviewValues`, the job `DeliverWebhooks`, and the names of the scheduled tasks
  (`PublishDueTask`, `forms.PruneTask`, `webhooks.DeliverTask`, `calendars.FetchTask` and the
  others). The commands that do the same work by hand stay.
- **Packages `store`, `audit`, `version` and `mailer` keep what sites use.** Their code is
  under `internal/`; the packages stay where they were and name the errors, options, records,
  events, image presets and transports, so code that uses those does not change. A name that
  is gone was the engine's: its tables, migrations, limits and functions such as
  `version.Append`. If your site used one, [say so](https://github.com/panniercms/pannier/issues).
- **Packages `openapi`, `gogen` and `tsgen` are private.** `pannier:generate` and
  `Pannier.OpenAPI` are how a site uses them.
- **Five names that misled have new ones.** The old ones work through 0.7 and go in 0.8:

  | Now | Was |
  | --- | --- |
  | `Config.BackgroundWorkflows` | `Config.Workflows` |
  | package `webhooks/receiver` | package `webhook` (`go fix -inline ./...` rewrites it) |
  | `pannier:workflows` | `pannier:workflow` |
  | `pannier:token --notify-expiring` | `pannier:tokens notify` |
  | `PUT /api/v1/releases/{id}/schedule` | `POST` |

- **Package `payments` is marked experimental**: it may change in any minor release, after 1.0
  too, until the CHANGELOG says otherwise. Nothing in it changes with this.
- **The names 0.6 deprecated are gone** from the root package, now in `seo`, `webhooks` and
  `forms`: run `go fix -inline ./...` on 0.6 first ([docs/upgrading.md](docs/upgrading.md)).

- **A visitor gets no cookie from a page that needs none.** The session's cookie and
  `XSRF-TOKEN` came with every page of a site; now only with one that uses the session, such as
  a page with a form. If a script of yours reads the `XSRF-TOKEN` cookie to post from a page
  without a form, put `{{csrfToken}}` in the page or set `Site.VisitorSessions: true`
  ([docs/application.md](docs/application.md#cookies)). Check what your privacy page says.
- **A menu entry to an address is active for the pages under it**: `/guides` on
  `/guides/forms`, as an entry to a page of a page tree already was. A home page's entry, the
  site's or a language's, is active only there. In templates its `URL` stays the path the
  editor wrote (`/guides`, not `https://example.com/guides`); `_menu` in the API and
  `Content.Menu` still give the whole address. If your template compares `.URL` with an
  address, or works out the section itself, use `.Active` ([docs/menus.md](docs/menus.md)).
  A site made from the Journal has a test of its menu, `TestTheMenu`, to change:
  `<a href="/articles">Articles</a>`.
- **Laravel Go v0.6.0** is needed. If your `bootstrap/app.go` lists its proxies, rename
  `m.Proxies` to `m.TrustedProxies`; the build names the line. Models of your own without a
  `TableName` may read another table, such as `feedback` for `feedbacks`, and the build does
  **not** say so: check them before you deploy
  ([docs/upgrading.md](docs/upgrading.md#laravel-go-v060-07)).

### Added

- **`Site.Pages` lists the pages that are not records**, such as `/articles` or a guide read from
  a file, in the sitemap and `llms.txt`, with `Section` and `Updated` new on `seo.Page`
  ([docs/seo.md](docs/seo.md#pages-that-are-not-records)). The Journal lists its home page and
  its lists, which its sitemap left out; copy `content/pages.go` and the `Pages` line in
  `content/content.go` into a site made from it.
- **Sitemaps a person can read**: opened in a browser, they show an address on each line. The
  stylesheet is at `/sitemaps/style.css`, and at `/api/v1/seo/sitemaps/style.css` for a front
  end that proxies them.
- `Content.Media()`, with `List`, `Get`, `Folders`, `Update`, `Delete` and `Versions`;
  `Versions` on a query; and `Content.Submit`, for a form filled in by code.
- **A new site comes with its own container image.** `pannier-new` copies a `Dockerfile` that
  any host can run: the server, the scheduler and the queue's worker in one container, none of them
  as root, tables brought up to date on each start (a change that would delete data stops
  and asks for `ALLOW_DATA_LOSS=yes`), everything that changes in `/data`.
  `site restore`, in the container, replaces the running site's content with a backup, which is
  how content made on your computer goes online. New guide: [Putting a site online](docs/deploy.md), which
  also says what to copy into a site you already have.
- **`TRUSTED_PROXIES`** in the starters: the networks of the proxies in front of the site,
  without editing code.
- **Pannier can be tried without Go**, from this release on: `docker run --rm -p 8000:8000
  ghcr.io/panniercms/pannier` is the Studio starter with its demo content, and prints the
  admin's address, email and password. It is for looking around, not a base for a site.
- `pannier:restore --stopped-here`, when this machine's own processes are already stopped.

## [0.6.2] - 2026-12-23

Starters: what changed in them since v0.6.1 is `git diff v0.6.1 v0.6.2 -- starters/`.

Nothing to change in a site.

### Fixed

- **Loading a seed again no longer rewrites records in several languages.** An entry with two
  or more `_locales` that name files (`"@about.fr.md"`) could count as changed when it was
  not, and was written and published again. After the upgrade such an entry may be written
  once more, then stays as it is; records an editor changed are still left alone.
- **`pannier:seed --fresh` removes records that link forward.** One that an earlier entry of
  the same seed points to was kept, as still in use; it is now tried again once the other is
  gone.

### Changed

- **History gives every version a row of its own.** A publish used to be a line inside the
  save it published, so the numbers seemed to skip from v5 to v7. It is now one line with its
  number. **Live** marks the publish the site shows, and **Draft** the newest change until it
  is published.

### Starter sites

- **Fernhallow House has a new look.** A photograph across the screen with the dates to book
  under it, the owners' story, the rooms in their own colours, a day at the house, what is
  included, what guests say, a map and questions; the rooms, pages and booking steps follow
  it. The full calendar is on `/book`. The site serves two fonts of its own, and the
  photographs were made for it.
- **Its pages are made of sections** an editor adds, removes and orders
  (`content/sections.go`): the home page, the rooms page, now a record too, and every other,
  where they had fixed fields. Rooms have a `colour` and a second photograph.
- **It is in English, French and German**, each at addresses of its own (`/fr/petit-dejeuner`),
  with a language switcher. A booking keeps the guest's language: the steps, its page and its
  emails are in it, with dates and prices written as the language writes them.

  A site made from an earlier starter keeps what it has.

## [0.6.1] - 2026-12-23

Starters: what changed in them since v0.6.0 is `git diff v0.6.0 v0.6.1 -- starters/`.

Fixes for what building [panniercms.com](https://panniercms.com) with 0.6.0 found. Nothing
to change in a site.

### Changed

- **`make dev` checks the port first.** With port 8000 in use it used to set the site up,
  print the admin's password once, and only then stop. The starters' `make dev` now asks
  `pannier:doctor --port` (new: the port alone) before anything else, which names a free port
  and what to put in `.env`. The password's note says how to set another when it is lost. A
  site made from an earlier starter keeps its Makefile; `git diff v0.6.0 v0.6.1 --
  starters/*/Makefile` shows the lines.
- **History numbers the publishes.** A publish has a version number and no row of its own, so
  History seemed to skip from v1 to v3. Its line under the save it published now starts with
  its number: "v2 · Published by …".
- The media library's files, on a public disk this server serves, are sent with
  `Cache-Control: public, max-age=86400`, where browsers asked again each time. A header your
  own middleware sets is kept.
- `pannier:doctor` warns when `APP_URL` is https in production and no proxy is trusted:
  share pictures then have `http` addresses and cookies are not `Secure`.
- An `Icon` Pannier does not have is refused with the nearest one it has: "did you mean
  "calendar-days"?" for `calendar`.
- The log line of an audit event writes a list of more than five as its length. The first
  `pannier:migrate` of a starter wrote every step on one line of 4,500 characters. The audit
  log keeps the list.

### Fixed

- A route of the application's own such as `/sitemaps/guides.xml` turned off every
  collection's sitemap, which `/sitemap.xml` still listed. It now takes only its own path; a
  pattern such as `/sitemaps/{name}` still takes them all.

### Documentation

[Behind a proxy](docs/application.md#behind-a-proxy): trusting it, and compression. Which
values a backup holds encrypted (more than the mail password, which was all it said). That
the site's own `/sitemap.xml` or `/llms.txt` must be a web route, that `en` writes American
dates, and where to set a Content-Security-Policy so the edit bar gets its nonce. A new README, with the guides it held as [docs/collections.md](docs/collections.md)
(content in Go, field kinds, blocks, the editor's layout, roles) and
[docs/application.md](docs/application.md) (Pannier in an application of your own), and a
tutorial, [docs/first-site.md](docs/first-site.md).

## [0.6.0] - 2026-12-22

Starters: what changed in them since v0.5.1 is `git diff v0.5.1 v0.6.0 -- starters/`.

### Breaking

- **Laravel Go v0.5.0.** `go get github.com/panniercms/pannier` brings it. A mailable's
  `Build` and a notification's `Messages` take a `context.Context` first, so a site's own
  emails do not compile until they do; `forms.SubmissionEmail.Build` and
  `forms.ConfirmationEmail.Build` take it too
  ([docs/upgrading.md](docs/upgrading.md#emails-take-the-context-06)).
- **A route `Path` that ends with `/`** (`"/rooms/{slug}/"`, `"{_path}/"`) stops the site at
  start-up. Before, it was an undocumented way to give pages a trailing slash: write the path
  without it and set `Site.TrailingSlash: true`
  ([docs/upgrading.md](docs/upgrading.md#trailing-slashes-06)).
- **A site with the forms collection needs a private disk for visitors' files**, whether or
  not a form asks for one, and does not start without it. `Forms.Disk` is `local` unless
  you set it: if your `config.Filesystems.Disks` has no `local` disk, or it is public, or it
  is your media disk, name another private disk
  ([docs/upgrading.md](docs/upgrading.md#a-private-disk-for-forms-06)). The starters'
  configuration needs no change.
- The twenty-seven names 0.5 deprecated are gone from the root package
  ([ADR 0054](docs/adr/0054-split-the-root-package.md)): write them from `pannier/menus`,
  `pannier/redirects`, `pannier/sitestrings`, `pannier/calendars` and `pannier/agents`, as
  [0.5.0's Deprecated section](#050---2026-12-20) lists them. **From 0.4, go to v0.5.1
  first** and run `go fix -inline ./...` there: it rewrites the names only while they exist
  ([docs/upgrading.md](docs/upgrading.md#moved-names)). A site that did this on 0.5 has
  nothing to do.
- `pannier/forms` (step 6 of [ADR 0054](docs/adr/0054-split-the-root-package.md)):
  `forms.Collection` is the forms collection, as `pannier.Forms` was, and takes
  `forms.Localized` instead of a bool: write `forms.Collection(forms.Localized)` for
  `forms.Collection(true)` and `forms.Collection()` for `forms.Collection(false)`. The rest
  of what the package held for Pannier's own use (`Blocks`, `CheckForm`, `Parse`, the
  `Field…`, `Sub…` and `Rule…` names, the limits and the like) is internal now. A
  `pannier.Form`'s embedded definition is the field `Definition`, not `FormDefinition`;
  the promoted fields (`form.Slug` …) do not change. Neither `app/` nor the starters used
  these.
- **The current language is Laravel Go's** ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md),
  sections 1 to 3). On a site with locales, a page of the site sets Laravel Go's language
  (`lang.Locale`) to the locale of its address, so its `htmlLang` and Laravel Go's own
  messages (validation, pagination) are in the page's language rather than `APP_LOCALE`'s.
  Outside a page, `str`, `menu`, `form`, `Content.String` and `Content.Menu` read the language
  a job was dispatched in, or an email is sent in, rather than always the default locale. A
  site that does not set `APP_LOCALE` has its default locale there, so its jobs and emails
  stay as they were; one that sets it to another of its locales gets that language in them,
  and `pannier:doctor` says so
  ([docs/upgrading.md](docs/upgrading.md#languages-dates-and-routes-06)).
- On a site that lists `Locales`, even one (the starters do), a media item's versions hold
  `alt` and `caption` as objects keyed by locale, as a localized field's are, and name what
  changed `alt.en` or `caption.de`
  rather than `alt` (`GET /api/v1/media/{id}/versions`, Activity). Older versions read as
  before. A read of every language (`?locale=*`, `schema.AllLocales`) gives an expanded
  media item's `alt` by language too, so `MediaOf` finds no single one there: read in the
  language you render. A site with no `Locales` is unchanged.

### Added

- The current language, dates and routes in a second language
  ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md), sections 1 to 3;
  [docs/localisation.md](docs/localisation.md#pages-in-each-language)):
  - `pannier.LocaleOf(ctx)`: the site's locale of Laravel Go's current language
    (`lang.WithLocale`, `mail.To(…).Locale("el")`), matched with `-` or `_` in any case, the
    default when it is none of the site's. A job, a workflow and a queued email keep the
    language they were started in, so a mail view's `str`, `menu` and `form` read the guest's
    language without passing it to each call.
  - `i18n.FormatDate(locale, t, style)` and `i18n.DateStyle` (`DateShort`, `DateMedium`,
    `DateLong`, `DateFull`, `DateDay`, `DateMonth`, `TimeShort`), and the view function
    `{{localdate .arrival "day"}}`: dates as the browser's Intl writes them in 34 languages
    and regions, a Greek, Polish, Czech, Russian or Ukrainian long date with its month in
    the genitive and `month` in the nominative. A locale outside them is written in English,
    which Pannier logs once at start-up.
  - `(*Pannier).LocalizedRoutes(route, register)` registers a group of routes once per
    locale where `Site` puts its pages (`/el/rooms/{slug}` named `el.room`, or on a locale's
    own host), `pannier.RouteName(ctx, locale, name)` names one in a language for
    `urls.Route` and `urls.SignedRoute`, and `{{localroute "room" "slug" .slug}}` links to it
    in the view's language, in the site's form with `Site.TrailingSlash`.
  - A form's confirmation is built in the submission's language, Laravel Go's words and
    `<html lang>` in its layout too.
- A seed of a site's own content
  ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md), [docs/starters.md](docs/starters.md#a-sites-own-content)).
  `pannier.Seed{Own: true}` marks it: its media need alt text but no free licence,
  `pannier:doctor` does not report it as demo content, History names it "Fernhallow
  content", and `--forget` keeps its imported calendars. In every seed (still format 1):
  media of any type the library accepts, such as MP4 and WebM videos, up to `MediaMaxSize`;
  references to entries later in the files, written in a second pass, so two pages can link
  each other; a redirect's `to_record` by handle (`"pages:about"`); and a calendar in
  `calendars` without a `url`, never fetched until someone gives it its address on Calendar
  sync (**No address yet**, **Give its address**), which `pannier:doctor` counts and, in
  production, warns about ([docs/calendar-sync.md](docs/calendar-sync.md)).
- `pannier:seed -v` lists each record kept as it is, or deleted since it was seeded.
- Alt text and captions per language on media items
  ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md), section 6;
  [docs/media.md](docs/media.md#alt-text-and-captions-in-each-language)). Media items gain a
  `caption` (`Media.Caption`); on a site with locales both are per locale, the default's in
  `pannier_media` and the others in `pannier_media_locales`, read along each locale's
  fallback chain: the media API's `?locale=` and `?fallback=` (and `*`, `MediaAllLocales`),
  expanded media, rich text images without alt text of their own, `Media.Alt`,
  `_seo.image.alt`, links, the alt text check, the agents' media tools (`locale`) and seeds
  (`alt` and `caption` as one text or an object by locale, still format 1). The file dialog
  has the editor's language switcher, marks empty languages, shows a fallback as one with
  **Copy from …**, and asks before unsaved text in any language is lost; AI alt text writes
  in the language on view. Existing alt texts stay, as the default language's.
- `schema.SEO.Image` may be a path of one relation and a media field of its target, such
  as `"photo.image"`, for a page whose picture lives on another record. `_seo` and the
  sitemap read the targets as the site does (a photograph that is not published, or has no
  image, gives none), in one more query per list or sitemap file; `seo_image` and
  `Route.Image` still win, and the editor's hint says "From Photo → Image"
  ([docs/seo.md](docs/seo.md#search-engine-fields-collectionseo), [ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md)).
- `SingleQuery.Update`: `cms.System("Import").Single("settings").Update(ctx, values)` changes
  a single's record without its ID, in the locale `Locale` chose, through the same checks and
  versions as `Collection(name).Update`. Before the record exists it is `store.ErrNotFound`
  ([ADR 0055](docs/adr/0055-what-rebuilding-a-real-site-found.md)).
- `schema.MinItems` and `schema.MaxItems` on many-to-many fields, as on multi-selects: counted
  without duplicates, a 422 on the field, `minItems` and `maxItems` in OpenAPI, and the
  admin's picker says how many it takes and offers no more at the limit.
- `Site.TrailingSlash`: every address Pannier writes for a page ends with a slash
  (`https://example.com/our-story/`, as WordPress has it): `_url`, `_seo`, `hreflang`,
  JSON-LD, sitemaps, `llms.txt`, menus, redirect targets, preview and the edit bar, and
  templates' `route` and `url` while it is on. Turning it on changes every `_url` and the
  ETags of API answers and sitemaps, and adds no redirect. `Content.PagePath` gives a path
  written in Go the site's form, and the starters' own links use it
  ([docs/seo.md](docs/seo.md#trailing-slashes), [ADR 0033](docs/adr/0033-seo.md)).
- File uploads in forms ([ADR 0034](docs/adr/0034-forms-and-submissions.md), phase 4). A form
  field of type `file` takes PDF, PNG, JPEG, WebP, plain text, DOCX or ODT, judged from the
  bytes, with a name that must agree, at most 5 MiB a file and one file by default. Files
  are kept on a private disk (`forms.Config.Disk`, `local` by default; Pannier refuses to
  start with a public one), never opened on the server, and deleted with their submission.
  New settings: `forms.Config.MaxFileSize` (20 MiB), `MaxUpload` (25 MiB a submission) and
  `RateLimits.FileBytesPerFormDay` (1 GiB). The API takes `multipart/form-data` on
  `POST /api/v1/forms/{form}/submissions`, a submission gains `files`, and
  `GET /api/v1/submissions/{id}/files/{file}` (and the admin's
  `/submissions/{id}/files/{file}`) downloads one as an attachment, recorded as
  `submission.file_downloaded`. Hooks get `Event.Files` before the write;
  `Forms().OpenFile` reads a stored file. `pannier:forms prune` removes files no submission
  names after a day. Run `pannier:migrate` for the new table.
  `pannier::form` draws a file input with its types and size, posts `multipart/form-data`,
  asks for a file again after an error, and loads a small script that checks sizes before
  sending (`{Forms.Path}/files/v1.js`); a form in another language posts with `?locale=`,
  so every message is in the visitor's. The admin lists a submission's files with Download
  links under a warning, never a preview; the table's column, the CSV and JSON exports and
  Find a person give names and sizes; emails and webhooks carry each file's name, type and
  size, never the file. `store.FormRef.Locale` is the visitor's language for a hook's
  message. The reference app has a Job application form and a ClamAV hook, the recipe in
  [docs/forms.md](docs/forms.md#scanning-files-with-clamav).
- Backups hold the files visitors sent with forms ([docs/backups.md](docs/backups.md)): the
  archive's format is 2, an older Pannier refuses it by that number, and this one still
  restores format 1. `pannier:backup --no-form-files` leaves them out. A restore writes them
  back only to `submissions/<form id>/<file id>`, and deletes again those of submissions
  erased or deleted since the backup.
- A log of missing pages beside the redirects: the paths of the site that answered 404 with
  no redirect, how often, when and where from (another site's host, or a page of this one),
  on a **Missing pages** page of the redirects with **Create redirect**, **Ignore** and
  **Remove**. Kept while the site is indexed and has `redirects.Collection()`, off with
  `Site.NoMissingPages`; counted in memory and written once a minute, with limits on new
  paths, at most 5,000 rows, a daily prune (`pannier:missing-pages prune`) and no query
  string, address or user agent. A new table, `pannier_missing_pages`: run `pannier:migrate`
  ([docs/seo.md](docs/seo.md#missing-pages), [ADR 0033](docs/adr/0033-seo.md)).

### Changed

- A server whose database lacks Pannier's migrations answers `503` and says in its log which
  commands to run, instead of starting and failing on most pages; it serves once they have
  run, without a restart. `pannier:doctor` reports it as a failure. Migrate before the new
  version takes visitors ([docs/upgrading.md](docs/upgrading.md#steps)).
- `{{form .form}}` without a locale renders the form in the page's language, where it took
  the default's: on `/fr/contact` the French form, posting with `?locale=fr`.
- The reference app and the Journal and Studio starters register their pages with
  `LocalizedRoutes` and read the page's language with `LocaleOf`; every address answers as
  before. **Routes renamed:** the reference app's `articles.index.fr` and `articles.show.fr`
  are `fr.articles.index` and `fr.articles.show` (and the same for `de` and `es`); the
  Journal's `home.de`, `articles.de`, `article.de`, `tags.de`, `tag.de`, `tag.feed.de`,
  `authors.de`, `author.de`, `author.feed.de`, `archive.de`, `search.de`, `page.de` and
  `feed.de` are `de.home`, `de.articles` and so on, and Studio's `home.de` and `service.de`
  are `de.home` and `de.service`, for any language a site adds. A site made from a starter
  keeps its own routes until it moves to the helper. The Journal drops its month tables and
  writes its dates with `i18n.FormatDate`: English dates read "December 9, 2026" (they read
  "9 December 2026"), another language's in its own words, and the archive's month headings
  "December 2026".
- The admin's date formats moved from `internal/adminui/formats.json` to `i18n/formats.json`,
  widened with the seven styles; the admin's dates and the server messages' read the same
  as before (`admin/scripts/formats.mjs`, `make update-golden`).
- Pannier's limits per client address (sign-in, passkeys, "Forgot password?", form
  submissions, new missing pages) count an IPv6 `/64` network as one client, as Laravel Go's
  own do since v0.5.0. IPv4 is still per address. What is recorded (the audit log's and
  submissions' addresses) does not change.
- A list whose first page holds every record it matches no longer counts them in a second
  query: `total` is the page's length. Lists by IDs, such as the sitemap's, are one query.
- The media library's search matches captions too, and alt text in every locale.
  `store.GetMedia` and `GetMediaItems` take optional `store.ReadOptions` (the locale), and
  `store.MediaQuery` has `Locale` and `NoFallback`.
- `pannier:seed` sums the records it keeps because someone changed them, per collection and
  who changed them ("rooms: 12 kept as they are, changed since by Room import"), and those
  deleted since, per collection; `-v` lists each as before. A single record keeps its line.
- A seed's media are checked as the media library checks an upload (the type from the bytes,
  among `Config.MediaTypes`, and the size), and stored as a stream; the error for a refused
  type names the library's types.
- A page asked for in the other form than the site's is answered with a `301` to it: without
  `Site.TrailingSlash`, `/our-story/` now redirects to `/our-story` instead of answering
  `200` with the same page. Only HTML pages that answer `200` are redirected (not JSON,
  feeds, files, the API, the admin or signed links), with the query kept; a redirect rule
  answers in the site's form, in one hop. See
  [docs/upgrading.md](docs/upgrading.md#trailing-slashes-06).
- `expand` follows three relations deep (`room.photo.image`), not two:
  `store.MaxExpandDepth` is 3.
- `store.InvalidError`'s text names the first field and its message, and how many more
  (`store: title: The title field is required. (and 1 more)`), instead of "store: the given
  data was invalid". Its `Errors`, `Problems` and the API's 422 do not change.

### Deprecated

- Nineteen search engine names moved out of the root package into `pannier/seo`, beside the
  JSON-LD types, twenty-one webhook names into `pannier/webhooks`, and twenty-five forms
  names into `pannier/forms`, steps 4 to 6 of splitting it
  ([ADR 0054](docs/adr/0054-split-the-root-package.md)).
  The old names still work in this release, as deprecated aliases, and go in 0.7. Nothing a
  visitor, an editor or the REST API sees changes: `_seo` and `GET /api/v1/seo/site` write
  the same JSON, `{{seo}}`, `{{jsonld}}`, `{{form}}` and the checks' names and messages stay
  as they are, and forms take submissions, check captchas and send mail as before.
  - **`pannier/seo`**: `pannier.SEO` → `seo.Meta`, `SiteSEO` → `seo.SiteMeta`, `SEOMeta` →
    `seo.MetaTag`, `SEOPage` → `seo.Page`, `SEOImage` → `seo.Image`, `SEOAlternate` →
    `seo.Alternate`, `SEOOpenGraph` → `seo.OpenGraph`, `SEOTwitter` → `seo.Twitter`,
    `SEOChecks` → `seo.Checks`, and the ten `Check…` names → the same names in `seo`
    (`seo.CheckTitle` …). `Content.SEOPage` and `Pannier.SiteSEO` keep their names and take
    and return the new types; `SharePreset` stays in the root.
  - **`pannier/webhooks`** (step 5; the receivers' `pannier/webhook` does not change):
    `pannier.WebhooksConfig` → `webhooks.Config` (so `Config.Webhooks: webhooks.Config{…}`),
    `DeclaredWebhook` → `webhooks.Declared`, `DeclaredSync`, `Webhook`, `PassResult` → the
    same names in `webhooks`, `WebhookAttempt` → `webhooks.Attempt`, `WebhookMessage` →
    `webhooks.Message`, `WebhookMessageQuery` → `webhooks.MessageQuery`, `WebhookInput` →
    `webhooks.Input`, `WebhookHeader` → `webhooks.Header`, `WebhookTestResult` →
    `webhooks.TestResult`, the events `WebhookFailed` and `WebhookDisabled` →
    `webhooks.Failed` and `webhooks.Disabled` (the same events under either name),
    `WebhookEvents` → `webhooks.Events`, `WebhookFamilies` → `webhooks.Families`,
    `RotationOverlaps`, `DefaultRotationOverlap` → the same names in `webhooks`,
    `WebhooksDeliverTask` → `webhooks.DeliverTask`, `WebhooksPruneTask` →
    `webhooks.PruneTask`, `MaxWebhookHeaders` → `webhooks.MaxHeaders` and
    `MaxWebhookConcurrency` → `webhooks.MaxConcurrency`. `WebhookService`,
    `DeliverWebhooks`, `SyncDeclaredWebhooks`, `PruneWebhooks` and the `Webhooks()` methods
    stay in the root. Webhook payloads, signatures, event and task names do not change.
  - **`pannier/forms`** (step 6; what the package held before moves to Pannier's internal
    code, and `forms.Definition`, `Check`, `Messages`, `DefaultMessages`, `Name`, the
    message keys and the field types keep their names): `pannier.Forms(…)` →
    `forms.Collection(…)`, `FormsOption` → `forms.CollectionOption`, `LocalizedForms` →
    `forms.Localized`, `FormsCollection` → `forms.Name`, `FormDefinition` →
    `forms.Definition`, `FormsConfig` → `forms.Config` (so `Config.Forms: forms.Config{…}`),
    `FormRateLimits` → `forms.RateLimits`, `Form` → `forms.Form`, `FormField` →
    `forms.Control`, the interface `Captcha` → `forms.CaptchaProvider`, `Turnstile`,
    `HCaptcha`, `ReCAPTCHA`, `CaptchaError` and the three `…VerifyURL` → the same names in
    `forms`, `ConfirmationEmail`, `SubmissionEmail` → the same names in `forms`,
    `SubmissionAnswer` → `forms.Answer`, `PersonExport`, `PersonSubmission` → the same names
    in `forms`, `DefaultFormsPath` → `forms.DefaultPath`, `DefaultFormMaxBody` →
    `forms.DefaultMaxBody` and `FormsPruneTask` → `forms.PruneTask`. `FormsService`,
    `SendSubmissionMail`, `Pannier.Forms` and `PruneSubmissions` stay in the root.

  To upgrade, run `go fix -inline ./...`, write `seo.Checks`, `webhooks.Events`,
  `webhooks.Families`, `webhooks.RotationOverlaps` and `forms.Localized` for the variables
  if they remain, rename a variable called `seo`, `webhooks` or `forms` where `go fix`
  imported the package as `seo0`, `webhooks0` or `forms0`, and
  regenerate Go types with `go run . pannier:generate --go content/types_gen.go`, which now
  writes `SEO *seo.Meta`: until then `pannier:generate --go content/types_gen.go --check` fails.
  [docs/upgrading.md](docs/upgrading.md#moved-names) has the commands.

### Fixed

- A form in several languages (`forms.Localized`) can be published with a confirmation to its
  sender. The publish read none of its questions, so it refused the confirmation and passed
  over the other checks of the questions.
- `pannier:restore` no longer asks for migrations this build does not have, when going back
  from a newer version.
- A many-to-many field given a very long list of IDs is checked in time that grows with the
  list, not with its square.
- Roles: a permission's note (such as AI's "Full access does not include it.") sits level with
  its checkbox instead of below its line.
- `expand` through blocks: a path that only some block types have, such as
  `sections.items.image` where one block's items have no image, is expanded where it exists
  instead of refused.
- Media: a search typed just before opening a file no longer asks "Leave without saving?"
  once the file has changes; the list behind the dialog updates and the file stays open.

## [0.5.1] - 2026-12-21

Starters: what changed in them since v0.5.0 is `git diff v0.5.0 v0.5.1 -- starters/`.

### Security

- Pannier's routes no longer let anyone make the server write files to disk. Laravel Go
  reads a multipart body on any route before the handler runs, and the CSRF check reads it
  even earlier. It copied up to 20 files, 16 MiB a request, to the temporary directory, so
  anyone could send files to a form, the sign-in page, the API or any other Pannier address,
  even where nothing takes files and without signing in. The files went once the request was
  answered, and nothing was kept. Now every Pannier route except the two media uploads refuses
  a file with a 413 before any of it is written, and holds a multipart body to the route's body
  limit. A multipart form without files is still accepted. The application's own routes keep
  Laravel Go's limits. Sites need do nothing but upgrade.

### Changed

- `scripts/release.sh` also tags a patch release (vX.Y.Z, Z above 0) on a branch named
  `release/X.Y` that matches the version, and that branch must match `origin/release/X.Y`, as
  `main` must match `origin/main`. A fix can then be released on its own, without what is on
  `main` since vX.Y.0 ([ADR 0017](docs/adr/0017-versioning-and-releases.md)).

## [0.5.0] - 2026-12-20

Starters: what changed in them since v0.4.0 is `git diff v0.4.0 v0.5.0 -- starters/`.

### Added

- Creating a record from free days on a timeline
  ([ideas #41](docs/ideas.md#41-create-a-record-from-an-empty-timeline-cell)): a click, a drag
  or Shift and the arrow keys choose days in one lane, a small prompt confirms them, and
  **New …** opens the collection's own New form with the lane and the days filled in. The
  timeline is now a grid for the keyboard (each free day and each bar a stop, Page Up and Page
  Down for the next two weeks), a bar shows a card of its table columns on hover or focus, the
  phone's agenda has **New …** on each free lane, and the empty timeline offers a new lane.
- The New form fills in date and date-time fields from `prefill[…]` as well, and marks every
  field filled in this way **Filled in** until it is changed, for "New … with this" too.

### Deprecated

- Twenty-seven names moved out of the root package into packages of their own, the first
  three steps of splitting it ([ADR 0054](docs/adr/0054-split-the-root-package.md)). The old
  names still work in this release, as deprecated aliases, and go in the next. Nothing a
  visitor, an editor or the REST API sees changes: the database, routes, `{{menu}}`,
  `{{str}}`, the task's name, the feeds' addresses and the MCP tools stay as they are.
  - **`pannier/menus`**: `pannier.Menus` → `menus.Collection`, `MenusOption` →
    `menus.Option`, `LocalizedMenus` → `menus.Localized`, `MenusCollection` → `menus.Name`,
    `MenuKey` → `menus.Key`, `MenuItem` → `menus.Item`, `MenuLink` → `menus.Link`.
    `Content.Menu` and `MenuIn` keep their names and return `[]menus.Item`.
  - **`pannier/redirects`**: `pannier.Redirects` → `redirects.Collection`,
    `RedirectsCollection` → `redirects.Name`, `DefaultMaxRegexRedirects` →
    `redirects.DefaultMaxRegex`, `WithoutAutoRedirects` → `redirects.WithoutAuto`.
    `RecordMoved` keeps its name.
  - **`pannier/sitestrings`**: `pannier.Strings` → `sitestrings.Collection`, `String` →
    `sitestrings.String`, `SiteString` → `sitestrings.Entry`, `Long` → `sitestrings.Long`,
    `StringsCollection` → `sitestrings.Name`. `Content.String` and `StringIn` keep their
    names.
  - **`pannier/calendars`**: `CalendarBlock` → `calendars.Block`, `CalendarFeedPath` →
    `calendars.FeedPath`, `CalendarsFetchTask` → `calendars.FetchTask`. `CalendarBlocks` and
    `FetchCalendars` keep their names.
  - **`pannier/agents`**: `pannier.Agents` → `agents.Config` (so
    `Config.Agents: &agents.Config{…}`), `DefaultAgentsPath` → `agents.DefaultPath`, and the
    six `DefaultAgent…` limits → `agents.DefaultCallsPerMinute`, `DefaultWritesPerMinute`,
    `DefaultWritesPerDay`, `DefaultMaxUpload`, `DefaultMaxResult`, `DefaultCallTimeout`.
    `ServeStdio` keeps its name.

  To upgrade, rewrite the site strings with `gofmt -r` and `goimports` (`go fix` leaves the
  nested `pannier.Strings(pannier.String(…))` alone), then run `go fix -inline ./...` for the
  rest, write `menus.Localized` and `sitestrings.Long` for the two variables if any remain,
  and regenerate Go types with `go run . pannier:generate --go content/types_gen.go`: until
  then `pannier:generate --go content/types_gen.go --check` fails. [docs/upgrading.md](docs/upgrading.md#moved-names)
  has the commands.

### Fixed

- The `NoOverlap` and blocked-dates refusals in the admin write their dates as the admin writes
  dates in the person's locale ("Dec 18, 2026") instead of ISO; the REST API keeps ISO.

## [0.4.0] - 2026-12-19

Starters: what changed in them since v0.3.0 is `git diff v0.3.0 v0.4.0 -- starters/`.

### Added

- [docs/upgrading.md](docs/upgrading.md): upgrading a site to a newer Pannier, what an
  upgrade changes and never touches (your code, a starter's copy, your content), the steps,
  rolling back, and v2's import path.

- **`pannier/payments`** ([docs/payments.md](docs/payments.md), [ADR 0050](docs/adr/0050-applications.md)):
  one-off payments for records, with full refunds, through a payment provider the
  application plugs in. Set `Config.Payments` to `payments.New(payments.Config{…})` with:
  - a `payments.Provider`, six methods over the provider's library (`NewCheckout`,
    `ExpireCheckout`, `Payment`, `Recent`, `Refund`, `VerifyWebhook`). The guide says what
    an adapter must do and has a test-mode checklist; a full Stripe example will follow
    once it has run against a Stripe test account.
  - a `payments.Collection` for each payable collection: its status, hold, revision, amount
    and reference fields, and an optional check before a payment is accepted.
  - `Site`, the site's mark in the provider's metadata. Only a payment with the mark, on a
    checkout the site recorded for that record, is acted on; another one is ignored, and
    an unmatched one is kept aside for a person, never refunded.

  Pannier then creates the `pannier_payments` and `pannier_checkouts` tables, holds a
  record while its payer pays (the `pannier.payments.hold` workflow), routes the webhook
  (`POST /webhooks/payments`, or a path of the site's), and schedules a sweep every
  minute, an hourly reconciliation that records payments whose webhook never came,
  `workflow:recover` and `workflow:prune`. A payment that comes too late is refunded. A
  refund is recorded as a decision before the provider is asked, looked up before it is
  made, and asked about again until the provider says it is done or failed. The site calls
  `OpenCheckout`, `GiveUp`, `Settle` and `RefundPayment` on its collection, and a page reads one snapshot of a record's payment state.
  `payments/fakepay` is a pretend provider, for development and tests. Limits for 0.4:
  one-off payments, full refunds, two-decimal currencies, no collections with drafts, and
  payments that were imported or seeded are refunded at the provider, not from the site.
- **Fernhallow House takes a deposit** through `pannier/payments`
  ([ADR 0050](docs/adr/0050-applications.md) phase 4, part 3,
  [docs/background.md](docs/background.md#a-worked-example-fernhallow-house)): a booking
  from the site is **held** for 30 minutes while the guest pays the first night on Fakepay,
  a pretend provider's page that asks for no card. The payment confirms the booking; the
  hold running out, or the guest choosing other dates, releases it. The booking's page
  shows each state: pay, confirming, failed (try again or choose other dates), confirmed,
  being refunded, refunded and expired. A booking has a revision (guest, room, dates,
  guests), and the quote (rate, deposit due, total) is frozen on it: changing the booking
  ends its old links and payment pages, and refunds what they took. Also new: the record
  action **Refund deposit**; links to a booking that last 30 days, with a new one by email;
  the pre-arrival email two days before a stay at 09:00 and the arrivals report at 06:00,
  at the house's local time; the guests' emails' words as site strings; and `make dev`
  running a queue worker and the scheduler beside the server. A site made from the 0.3
  starter that copies these changes needs `QUEUE_CONNECTION=database` and
  `CACHE_STORE=database` in its `.env`.
- **`pannier.SendMailOnce`** sends an email once for each delivery ID, even when its job
  runs again: a run claims the delivery before it sends, and a second run, or
  `GiveUpMail`, meanwhile returns an error and its job tries again. An email kept for a retry goes only to
  the address and the basis (such as a record's revision) it was made for; once either
  changes, a new email with its own ID replaces it. `MailDelivery.Check`, optional, reads
  the record again when the email is claimed and stops an email that is no longer wanted.
  `pannier.GiveUpMail` and `pannier.GiveUpMailAbout` give kept emails up. A mailable that
  names recipients of its own is refused. Every install gets the `pannier_mail_deliveries`
  table.

### Fixed

- Two edits of one record at once on PostgreSQL could both read it before either wrote,
  so both counted the same next version, and a `BeforeWrite` hook working from
  `e.Previous` (a counter, a revision) gave both the same value, the second overwriting
  the first. An update, a delete, a publish, an unpublish and a change of owner now lock
  the record's row before they read it; the second write waits for the first and works
  from what it wrote. SQLite, which runs one write at a time, is unchanged.

- PostgreSQL: deleting a record while its scheduled publish fell due could deadlock (one
  of the two failed with SQLSTATE 40P01), and so could two `PublishAll` calls naming the
  same records in different orders. Every write now locks in one order: a release, then
  the records' rows (several by collection, then ID, all before the first is touched),
  then a record's schedules, then the rest; [docs/hooks.md](docs/hooks.md#locks) says
  what a hook that writes another record should expect.

- PostgreSQL, **also in 0.3**: a scheduled publish that fell due while a newer version of
  its record was being published could put the older version back live once the newer
  committed (and leave the record's `_version` behind its history); a release published,
  scheduled or reverted beside a publish of one of its records decided its conflicts, and
  the version a revert goes back to, from what it read before the publish committed. Each
  now decides after locking the records, and sees the newer publish: the schedule keeps
  it, and the release is blocked by the conflict.

- German and Spanish: four messages from 0.3 (the Calendar sync lane search, a feed's role
  that cannot read its dates, and a queue that cannot be retried here) used the formal
  "Sie"/"usted" where the rest of the admin says "du"/"tú".

## [0.3.0] - 2026-12-18

Starters: what changed in them since v0.2.0 is `git diff v0.2.0 v0.3.0 -- starters/`.

### Breaking

- **A collection that takes a table Pannier now reserves stops the application at
  start-up**, before even `pannier:migrate` can run: its name, or a `<collection>__…` name,
  matches one of these tables on the site's own database (compared without regard to case).
  - **Fixed names:** `calendars` (the feeds' address, `/api/v1/calendars/…`), and the
    workflow tables `workflow_runs`, `workflow_steps`, `workflow_waits`, `workflow_resumes`
    and `workflow_attributes`, reserved even without workflows. No setting moves them, and
    Pannier cannot yet rename a collection with its records, references and history: a site
    with such a collection should stay on 0.2 for now. Moving the records into a new
    collection by hand gives them new IDs, so references, history and addresses do not
    follow.
  - **Configurable names:** Laravel Go's `jobs`, `failed_jobs`, `job_batches`,
    `job_batch_jobs`, `cache` and `cache_locks`. Keep the collection and its data, and give
    Laravel Go's table another name before the first `pannier:migrate` on 0.3:
    `DB_QUEUE_TABLE`, `DB_QUEUE_FAILED_TABLE`, `DB_CACHE_TABLE`, `DB_CACHE_LOCK_TABLE`, or
    in code `config.Queue.Batches.Table` and `.JobsTable` (such as
    `DB_QUEUE_TABLE=laravel_jobs`). The error names the setting. The same applies to a
    configured name that a collection's `<collection>__…` tables would take, such as
    `DB_QUEUE_TABLE=articles__jobs` with a collection `articles`.
- **Laravel Go table settings that are now refused at start-up:** a name starting with
  `pannier_` for a table on the site's own database (choose another name), and two tables
  of different columns given one name, such as `DB_QUEUE_TABLE=failed_jobs` (the error
  names both settings; give one another name). Queues may still share one jobs table.
- **The workflow tables are one set:** with `Config.Workflows`, a migration that finds some
  of the five but not all stops with the missing ones' names. Drop the existing ones if
  they hold no runs you need, or create the missing ones with Laravel Go's columns, then
  migrate again.

### Added

- Calendar sync ([ADR 0050](docs/adr/0050-applications.md) phase 4,
  [docs/calendar-sync.md](docs/calendar-sync.md)): a timeline's records as private iCal
  feeds, one per lane and one for the collection, which an administrator makes, rotates and
  revokes (`schema.CalendarFeeds`); and calendars a lane imports from booking sites, fetched
  every 15 minutes through the webhooks' outbound guard, whose dates `NoOverlap` refuses
  and the timeline shows as "Blocked: <name>" (`schema.CalendarImports`). Managed on the
  collection's Calendar sync page, under the new `@calendars` subject. Fernhallow House
  offers a feed for each room (an administrator makes each address) and imports a sample
  calendar for its Riverside room, which `pannier:seed fernhallow --forget` removes:
  `--forget` removes the calendars the seed itself created (whether or not the timeline
  still imports calendars; `--dry-run` shows what it would do and changes nothing), and keeps
  its other records as yours. After its security
  review: a lane's feed and calendars are shown and changed only by someone who may read
  the lane; rotating needs a role covering the feed's; a feed whose role was made full
  access is refused, and deleting a role revokes its feeds; deleting a lane removes its
  feeds and calendars; feed tokens stay out of the request log; addresses show their host
  only; a damaged calendar keeps the last good copy; the newest fetch wins; Outlook's
  Windows time zone names are read (CLDR); `pannier:reencrypt` and `pannier:doctor` cover
  the imported calendars' addresses; and a calendar failing for a day is reported by
  `pannier:doctor` and told once in the admin's notifications (`calendar.failing`). After
  a second review: someone whom the application's own rules read less to (record or field
  rules, own grants) may not make or rotate a feed that would show more, nor the whole
  collection's when their lanes are limited; no log line keeps a token, throttled and
  refused requests included; lane IDs are stored lower case (a migration lowers old rows
  and cleans old redirect details); a lane or role deleted while a feed or calendar is
  made takes it with it; incomplete calendar migrations refuse lane and role deletion and
  fail `pannier:doctor` rather than skipping; an event inside another component makes the
  file damaged; availability is an error, not "all free", without the blocked dates'
  table, and the phone agenda withholds its free count when they are cut short; the
  failure notice names no calendar and goes only to those who may read its lane, a day
  after the last good copy; and the hidden-lane refusal no longer names the calendar.
  After a third review: the feed token leaves the request's path before routing, so
  OpenTelemetry spans, their log events and an application's own log handler never see it
  (the log handler that formatted every value is gone); calendar sync and the blocked dates
  count as ready only once Laravel Go records the migration that puts old rows right; an
  old redirect detail without a readable scheme and host is cleared; a `BEGIN` or `END` line
  that is not exactly the keyword and a name makes the file damaged; with calendar sync taken
  out of a timeline, its feed addresses still answer 404 with redacted logs, and deleting a
  lane still removes its feed and calendars; the phone agenda never counts a lane the person
  may not read as free, nor any when the day's records were cut short; and a failure notice
  that reaches no one is tried again rather than marked sent. After the final review: the
  page lists every lane with a feed or an imported calendar however many lanes sort before
  it, and when it does not list every lane it says so and finds others by name (`?q=`); a
  feed's role must read the timeline's start and end and, for a lane's feed, the lane
  (`server.calendars.roleFields`; rotating refuses one that no longer does,
  `server.calendars.roleFieldsRotate`), and a feed whose role lost one answers 404, never
  500; a hidden title or text field stays blank.
- Background work ([ADR 0050](docs/adr/0050-applications.md) phase 4, part 1,
  [docs/background.md](docs/background.md)): **Settings → Jobs** lists the jobs waiting on
  the database queue, the jobs that failed for good and the runs of the application's
  workflows ("processes"), with **Retry** and **Cancel**, never what a job carries nor an
  error's text: the kind of error and a reference the server log carries with the whole
  message. A new `@jobs` subject guards it, which every collection (`*`) does not cover;
  full access has it. Retry queues a job once however many people press it, or however old
  the page, and keeps the failure until the job is back on its queue: a retry whose outcome
  is not known (any error, a stopped process) stays marked "may have run or been queued
  again; check before acting", with **Dismiss** only, in a new table `pannier_job_claims`
  beside the failed jobs. It refuses a connection that throws jobs away or cannot say it
  keeps them, as the queue has it after the application's own connections, failed jobs on
  another database connection, and on SQLite a failed jobs table without `AUTOINCREMENT`. Cancel refuses a job a worker holds, a unique, batched
  or debounced job, a payload of an unknown format, and a form submission's email, saying
  why.
- A queued job's or a workflow step's changes are recorded as theirs: History says
  "Nightly import (job)" and Activity names the job, with `via` `job` or `workflow` and the
  new changeset columns `job` and `job_id`. Nothing has to opt in. A job run on the `sync`
  connection from a request writes in changesets of its own, through the local API or
  straight to the store, and a job a workflow step runs is the job's.
- Pannier's migrations create Laravel Go's queue tables (`jobs`, `failed_jobs`, the batch
  tables), so `QUEUE_CONNECTION=database` and `queue:work` need no migration of your own,
  and its workflow tables for an application that lists workflows in the new
  `Config.Workflows`. These tables are reserved: a collection that would take one stops the
  application at start-up (see Breaking); before, the two shared the table. A table in the
  place of one of Laravel Go's must have all its columns and unique keys. What is reserved is
  what the migrations create, from one list: tables on the site's own database, none on
  another connection. A start-up refusal is the only error reported, not also a mailer
  that `MAIL_MAILER` names.
- Audit events `job.retried`, `job.dismissed`, `job.cancelled`, `workflow_run.retried` and
  `workflow_run.cancelled`.
- Public API ([ADR 0050](docs/adr/0050-applications.md) lists each with its notes):
  - Routes: `GET /api/v1/calendars/{token}.ics` (the feed, for guests) and the admin's
    Calendar sync and Jobs pages.
  - `pannier`: `Config.Workflows`, `Pannier.CalendarBlocks`, `CalendarBlock`,
    `Pannier.FetchCalendars`, `CalendarFeedPath`, `CalendarsFetchTask`; `calendars` in a
    seed's `seed.json`.
  - `schema`: `CalendarFeeds`, `FeedTitle`, `FeedDescription`, `FeedRole`, `FeedOption`,
    `FeedSpec` (`FeedRoleOf`), `CalendarImports`, `DefaultFeedRole`, `CalendarsName`;
    `TimelineSpec.Feeds` and `.Imports`; `Collection.LaneOverlap`, `ImportsCalendars` and
    `CalendarFeedsOf`.
  - `access`: `Calendars` (`@calendars`), `CalendarActions`, `CalendarFeeds`
    (`@calendar-feeds`), `CalendarImports` (`@calendar-imports`), `Jobs` (`@jobs`),
    `JobActions`.
  - `audit`: `JobRetried`, `JobDismissed`, `JobCancelled`, `WorkflowRunRetried`,
    `WorkflowRunCancelled`, the `Via` values `Job` and `Workflow`, `BackgroundOrigin`,
    `Origin.Job` and `.JobID`, `Changeset.Job` and `.JobID`, `MaxJob`, `JobMigration`.
  - `version`: `ForBackground`.
  - `store`: `Block`, `Blocks`, `BlocksTable`, `BlocksMigration`, `BlocksReady`,
    `ReplaceBlocks`, `RenameBlocks`, `DeleteBlocks`, `BlockValue`, `ErrBlocksUnavailable`,
    `CanonicalID`, `CanonicalLanesMigration`, `MigrationRan`, `(*Store).Holding`,
    `(*Store).Narrowed`, `(*Store).HiddenFields`, `FrameworkTable`, the `Table…` kinds,
    `FrameworkTables`, `FrameworkTablesOf`, `OnOwnDatabase`, `FrameworkTableError`,
    `CheckFrameworkTables`, `CheckFrameworkTable`, `CheckFrameworkTableNames`;
    `LogEntry.Job` and `LogScope.Calendars` in the activity log.
  - Tables: `pannier_calendar_feeds`, `pannier_calendar_imports`, `pannier_calendar_blocks`,
    `pannier_job_claims`, the changesets' `job` and `job_id` columns, and Laravel Go's queue
    and workflow tables, which Pannier's migrations now create.

## [0.2.0] - 2026-12-17

Starters: what changed in them since v0.1.0 is `git diff v0.1.0 v0.2.0 -- starters/`.

### Added

- `/llms.txt` for AI tools ([llmstxt.org](https://llmstxt.org)): the site's name and
  description, then the pages the sitemap lists, a section per collection and locale;
  only while the site is indexed, off with `Site.NoLLMsTxt`, and in the API at
  `/api/v1/seo/llms.txt` ([docs/seo.md](docs/seo.md#llmstxt)).
- The three starters' demo content has a search description for the site, so their home
  pages have a meta description and their `/llms.txt` a summary line.
- AI in the editor, phase 1 ([ADR 0053](docs/adr/0053-ai-in-the-admin.md),
  [docs/ai.md](docs/ai.md)): **Translate from English** on a record in another language,
  and **Write with AI** for an image's alt text in the media library and an image field.
  Each suggestion fills the form unsaved, marked "Suggested by AI" until edited or saved.
  Off until an administrator saves a key in Settings → AI (Anthropic, by default
  `claude-opus-5-5` at low effort, or any OpenAI-compatible service, a server of your own
  included), and until a role is given **Use** under **AI** in Roles, which no role has by
  default. `PANNIER_AI_PROVIDER`, `PANNIER_AI_API_KEY`, `PANNIER_AI_MODEL` and
  `PANNIER_AI_BASE_URL` lock their fields. Only what each task needs is sent, never private
  fields (unless `Config.AI.Private` names the collection) or fields the person may not read.
- AI in the editor, phase 2 ([docs/ai.md](docs/ai.md)): **Shorten**, **Rewrite** (with an
  optional instruction, such as "for children") and **Fix spelling** in the AI menu of a
  text, long text or rich text field, which shows the old and the new text side by side
  before **Accept** fills the form, unsaved and marked; and **Suggest** in the Search
  engines card, which writes a search title and description from the record's title, main
  text and address. Each is its own task in the usage rows and the `ai` cause, and History
  and Activity say what AI did ("shortened text", "fixed the spelling", "wrote the search
  engine fields", or the tasks of a save that had several).
- **Reasoning** and **Speed** in Settings → AI ([docs/ai.md](docs/ai.md#reasoning-and-speed)):
  an OpenAI-compatible service can be sent a reasoning setting (`reasoning_effort` Low,
  Medium or High; by default nothing, the service's own), and either provider can run Fast:
  Anthropic's fast mode on Claude Opus 5.5 and Claude Fable 5.2, or an OpenAI-compatible
  service's priority processing. Both cost or behave differently per model, so both are off
  by default; `PANNIER_AI_REASONING` and `PANNIER_AI_SPEED` lock them, and a service that
  refuses either says which setting to change. Choosing another provider clears the old
  one's model, address, reasoning, speed and a typed key; choosing the saved one again
  restores them, and Anthropic is never saved with OpenAI's own address. The Speed help names
  the models that have fast mode from the server's list, and a model without it is said
  before saving, with Fast unavailable for it.
- A monthly token allowance for the site and a daily request count per person, a usage row
  per request (no content), and the System page's AI section with this month's usage per
  model and per person.
- The `ai` version cause (ADR 0052): a save with AI's suggestions says so in History and
  Activity ("translated this with AI (Claude Opus 5.5)"), and Activity and `/api/v1/audit`
  can keep only those (`?ai=true`). Audit events `ai.settings_changed` and `ai.refused`.
- `pannier:doctor` reports a saved AI key that cannot be decrypted, and AI on in production
  without HTTPS; `pannier:reencrypt` moves the AI key too.
- Fixes from a review of AI in the editor (ADR 0053's note of 2026-12-17): a saved key is
  removed when the provider or address changes without a new key, and a key from
  `PANNIER_AI_API_KEY` goes only to the provider and address the environment sets;
  Translate checks the record as a save does (own records, the application's rules); limits
  hold when requests arrive together; the text tasks and Search engine fields follow the
  locale rules (a field that is the same in every language needs the default locale) and
  leave out fields set by code or record actions; an answer that arrives after the person
  changed the field leaves their text; Translate and Alt text have Undo; a mark ends for good
  with an edit; limits such as "12,000" are refused with a field error; rich text keeps link
  addresses with parentheses and decorative images; Activity's AI filter includes alt text
  saves; zoned IPv6 addresses are checked as the address itself; a request the provider
  refuses writes the provider's status and reason (such as an expired key) to the server's
  log, while the page keeps its plain sentence; Shorten, Rewrite and Fix spelling take off
  the quotation marks some OpenAI models copy from the JSON string the text is sent in.

### Fixed

- The compare of Shorten, Rewrite and Fix spelling no longer grows an empty area and a
  second scrollbar below its buttons on a long text: the diff's screen-reader words stay
  inside each side.
- The OpenAPI document no longer panics on a localized field set by code
  (`schema.Localized` with `schema.SetByCode`); the field is read-only and in no input.
- A new dependency, the official Anthropic Go SDK (`github.com/anthropics/anthropic-sdk-go/v2`
  v2.17.0), used only in `internal/ai`.

## [0.1.0] - 2026-12-16

Pannier's first release. Pannier is an open-source content and data platform in one Go
binary: you define collections in Go, and Pannier gives them database tables, a REST API
with OpenAPI and TypeScript types, a local API for your own Go code, permissions, a
version for every write, and an admin in 14 languages. It runs a website (routes, search
engine tags, sitemaps, redirects, menus, forms), a headless front end, or an application's
records, such as a guesthouse's bookings. Three starter sites install with `pannier-new`:
Studio (a small studio's site, the default), the Journal (a magazine) and Fernhallow House
(a guesthouse where guests book a room). It needs Go 1.27 and runs on SQLite or PostgreSQL.

Pannier 0.1 is a beta. It is built on [Laravel Go](https://go.laravel.com) v0.4.0, which
is in beta too ([ADR 0001](docs/adr/0001-laravel-go-at-the-edges.md)), so while
Pannier's major version is 0 a minor release may break the public API
([ADR 0017](docs/adr/0017-versioning-and-releases.md)). The admin's 13 translations
beside English were made and reviewed with AI and are final; corrections are welcome
([docs/translating.md](docs/translating.md#suggesting-a-correction)).

New installs can skip "Changed": it is only for sites made from a development build
before this release.

### Added

#### Models and storage

- **Collections in Go** ([ADR 0003](docs/adr/0003-collections-are-runtime-values.md),
  [ADR 0004](docs/adr/0004-one-table-per-collection.md)), one table each. Field kinds:
  text, long text, slug, select, boolean, integer, `schema.Decimal` (exact, sent as a
  string), `schema.Date`, `schema.DateTime` (UTC), `schema.JSON`, `schema.Email`,
  `schema.URL`, `schema.Color` (lower-case `#rrggbb`) ([ADR 0019](docs/adr/0019-value-formats.md)),
  `schema.RichText` (a JSON document, never HTML; [docs/rich-text.md](docs/rich-text.md),
  [ADR 0020](docs/adr/0020-rich-text-format.md)), `schema.Media`, `schema.Relation`,
  `schema.Relations` (ordered many-to-many, in a link table), and:
  - **Multi-selects**, `schema.Select(…, schema.Many)` (ADR 0041, phase 3;
    [docs/api.md](docs/api.md#multi-selects)): an array in the options' order, kept in a
    side table indexed on the value, with `MinItems`, `MaxItems`, `any`, `all`, `none`
    filters, and checkboxes or a combobox with chips in the admin.
  - **Repeatable groups and blocks** ([ADR 0025](docs/adr/0025-repeatable-groups-and-blocks.md)):
    `schema.Group` and `schema.Blocks` with `schema.Block`, `MinItems` and `MaxItems`
    (default 100, at most 1000). Each item keeps a `_key`, a block a `_type`; relations
    and media inside items are indexed in `pannier_references`, checked, expanded and
    protected from deletion; renames with `RenamedFrom` rewrite stored items.
    `schema.Block.Preview` gives the block chooser a picture.
  - **Link fields**, `schema.Link` (ADR 0040, phase 1; [docs/links.md](docs/links.md)):
    one value that points at a record, an address or a file, with a label, "open in a new
    tab" and an anchor. Reads add `_url`, `_label` and `_state`; links count as references.
  - **Reverse fields**, `schema.Reverse` (ADR 0041, phase 4;
    [docs/api.md](docs/api.md#reverse-fields)): read-only lists of the records that point
    at this one, such as an author's articles.
- **Single documents** (`Single: true`) for site settings or a home page.
- **Drafts and publishing** ([ADR 0024](docs/adr/0024-drafts-and-publishing.md)):
  `Drafts: true` keeps a working copy and a published copy; reads return the published
  copy, `?draft=true` the working one with `_status`, `_published_version`,
  `_published_at`, `_first_published_at` and `_schedule`. Publish, unpublish and
  scheduled publishing (`pannier:publish-due`, run by Laravel Go's scheduler every minute).
- **Page trees**, `Collection.Tree` (ADR 0040, phase 2; [docs/trees.md](docs/trees.md)):
  a `parent`, slugs unique among siblings, `_path`, `_breadcrumbs`, `Query.AtPath` for a
  catch-all route, moves in one transaction with automatic redirects, and a tree view in
  the admin.
- **Conditional fields** (ADR 0041, phase 2; [docs/rules.md](docs/rules.md)):
  `schema.When(rule)` and `schema.RequiredWhen(rule)`, rules built from the filter
  operators with `And`, `Or` and `Not`, evaluated by the store on every write and by the
  admin as you type, with shared vectors for Go and TypeScript.
- **Indexes**: Pannier indexes creation and edit times, unique fields, relations and media;
  `schema.Indexed` indexes a field your site filters or sorts by
  ([ADR 0048](docs/adr/0048-field-indexes.md)), and Settings → System suggests fields to
  index from the lists this server has run ([ADR 0049](docs/adr/0049-index-suggestions.md);
  [docs/system.md](docs/system.md)).
- **`pannier:migrate` plans every change** ([ADR 0005](docs/adr/0005-plan-and-apply-for-collection-tables.md)):
  it creates Pannier's own tables and the collections', applies safe steps, converts a
  field's kind where values can be kept (the table of kind pairs is in ADR 0019's note),
  counts what a destructive step would lose, and needs `--allow-destructive` for it;
  `--dry-run` shows the plan. Changes it cannot map are refused with a suggestion.
- **Every write is a version** ([ADR 0007](docs/adr/0007-versions.md)): who, when, what
  changed and the full record, in a changeset that says where it came from (admin, API,
  local API, command, schedule, agent, action, release or system). History restores any
  version, deleted records included. Updates that send `_version` are refused when
  someone saved in between.
- **SQLite by default and PostgreSQL** ([ADR 0008](docs/adr/0008-sqlite-and-postgres.md)),
  both in CI. On SQLite, decimals are stored as text so no digit is lost, and search
  ignores case in every script (Greek, Cyrillic, accented Latin), as on PostgreSQL.
  `SESSION_DRIVER=database` and `CACHE_STORE=database` work: Pannier's migrations create
  the sessions table (with a text `user_id`) and the cache tables
  ([docs/security/accounts.md](docs/security/accounts.md#where-sessions-are-kept),
  ADR 0001's notes).

#### APIs

- **A REST API** under `/api/v1` ([ADR 0009](docs/adr/0009-rest-api.md),
  [ADR 0023](docs/adr/0023-delivery-api.md); [docs/api.md](docs/api.md)) with validation,
  search, sorting and paging; `filter[<field>][<op>]` (also through one relation),
  `expand` (two hops) and `fields`; an OpenAPI 3.1 document at `/api/v1/openapi.json`
  and TypeScript types from `pannier:generate`. Keys Pannier adds start with `_`, except
  `id`, and come first in a fixed order. Errors from the store carry their status
  (`StatusCode()`), so `web.Fail(err)` answers 404, 403, 409 or 422.
- **Public read**: a built-in **Public** role decides what guests may read, collection by
  collection (nothing until you allow it); `schema.Private` keeps a field out of public
  responses. GET responses carry weak ETags; guests are rate limited per IP address
  (`Config.PublicRateLimit`, 120 a minute).
- **The local API** (ADR 0030; [docs/local-api.md](docs/local-api.md)):
  `pannier.From(ctx)` reads and writes content in the application's own process as
  `Site()`, `Public()`, `Viewer(r)`, `As(principal)` or `System(name)`, with the REST
  API's filters, permissions and errors. `pannier:generate --go` writes a struct per
  collection for `pannier.Of[T]` (`--check` for CI).
- **Hooks and events** ([ADR 0030](docs/adr/0030-local-api-and-hooks.md);
  [docs/hooks.md](docs/hooks.md)): `BeforeWrite` and `BeforeCommit` in the write's
  transaction, `AfterWrite` after the outermost commit, for collections, the media
  library and schedules, with `store.Invalid`, `store.Deny` and `store.Conflict` to refuse.
  `pannier.Changed`, `pannier.MediaChanged`, `pannier.ScheduleFailed` and others are Laravel
  Go events, dispatched after commit. `Config.Authorization` wraps the roles with rules
  of your own ([ADR 0016](docs/adr/0016-extension-points.md)).
- **Rendering on the server**: the `richtext`, `variant`, `srcset`, `focal`, `editable`,
  `menu`, `str`, `seo`, `jsonld`, `breadcrumbs` and `form` view functions for Laravel Go
  views, and `pannier.Reader(r)` for pages that show drafts in previews.

#### Applications

[ADR 0050](docs/adr/0050-applications.md), phases 1 to 3; [docs/applications.md](docs/applications.md).

- **Data collections**, `Kind: schema.Data`, for records that are not content (bookings,
  orders): no drafts, SEO, tree or preview. `History: schema.ChangesOnly` keeps who changed
  which fields and when, without the values.
- **Rules in each write's transaction**: `schema.NoOverlap` refuses two overlapping ranges
  in a group (a room booked twice), `schema.CheckFunc` runs any rule in Go.
- **Sequences**: `schema.Sequence` fills a reference such as `BK-2026-0042`.
- **Repeat-safe creates**: `store.CreateOptions` with `IdempotencyKey` (a form sent twice
  returns the first record) and `Owner`.
- **Record actions**, `pannier.Config.Actions` ([docs/applications.md](docs/applications.md#record-actions)):
  buttons such as Check in or Mark shipped, with a condition, a confirmation (or a question
  computed for the record, `Ask`), a small form and bulk use, drawn by the admin beside
  Save, in the row menu and the selection bar. `schema.SetByActions` leaves a field such as
  a booking's status to the actions: read-only in the editor, refused in a person's edit;
  `schema.SetByCode` does the same for a value a hook works out, such as a booking's total,
  which the editor shows as a value, formatted as the table does (which now writes a
  decimal with its places: 780.00). A
  run is one transaction, an `action.run` audit event and changes with `via: action`.
  Roles grant `run` on `@actions` or `@actions/<id>`. `POST /api/v1/{collection}/{id}/actions/{action}`
  and `Pannier.RunAction`.
- **The timeline view**, `schema.Timeline` in `Collection.Views` ([docs/applications.md](docs/applications.md#views)):
  records as bars from a start to an end date in lanes, two weeks at a time, beside the
  table; drag, Alt and the arrow keys or Move to… (M) to move a bar; the day's agenda on a
  phone. `schema.OptionTones` colours a select's options.
- **The Today dashboard widget** for a collection with a timeline: who arrives, leaves and
  stays today, and the lanes free, each row a link to its record, as the reader may read
  them ([docs/dashboard.md](docs/dashboard.md#today)). A collection that opens in its
  timeline puts it first on Home; Fernhallow House's does.

#### The admin

[ADR 0011](docs/adr/0011-embedded-admin.md), [ADR 0018](docs/adr/0018-admin-studio.md),
[ADR 0022](docs/adr/0022-admin-identity.md); embedded in the binary, so `go get` gives a
working admin without Node.js.

- **Pannier's logo** joins the two n's in the navigation, on sign-in screens and in
  the browser tab. The README shows the full name in both light and dark themes.
- **Navigation**: an icon rail and a list column, as in Mail or Xcode
  ([docs/admin-layout.md](docs/admin-layout.md#groups-in-the-navigation-group)): search,
  Home, one area per collection group (`schema.Collection.Group`, `InGroup`), Media,
  Activity, My reviews, Releases, Submissions and Settings, the account (with
  notifications) at the bottom; `⌘\` shows or hides the list; a drawer on narrow screens.
  Each collection has a line icon (`Icon`, from `schema.Icons`). The command palette (⌘K
  or /) finds records by title in any language, recent records, pages, create and actions.
- **A table per collection** ([docs/admin-layout.md](docs/admin-layout.md#the-collections-table)):
  chosen columns (`schema.Collection.Columns`), sorting, search, status and field
  filters in the address, page sizes, keyboard movement, and bulk Publish, Unpublish,
  Delete and Duplicate.
- **The editor**: one form's width with a details rail (⌘.) of status, owner, what links
  to the record, History and Comments; previous and next that follow the table; unsaved
  change marks and a save bar (⌘S, ⌘⇧↵ to publish); keeping your edits when someone
  else saved first. Layout options change only the editor
  ([docs/admin-layout.md](docs/admin-layout.md)): `schema.Section`, `schema.Sidebar`,
  `schema.Collapsed`, `schema.Tab` (with `Collection.FirstTab`), `schema.Half` and
  `schema.PageLayout`. `schema.UsedInCode` keeps a key the site's code asks for (a menu's
  key, a form's handle) read-only, with Copy and a Change… that warns first. **Comparing versions** is a read-only mode in the editor's place:
  the older version on the start side and the draft (or a newer version) on the end side,
  every change marked where it is (fields, blocks, items, words in text), unchanged
  fields folded in place, J and K between changes, a list of changes, and Restore,
  Remove, Put back or Move back per change, each saving the draft at once with Undo;
  Restore all asks first. History shows a publish on the version it published
  ([docs/admin-layout.md](docs/admin-layout.md#comparing-versions)).
- **Duplicating** ([docs/duplicating.md](docs/duplicating.md)): a record, the selected
  rows, or a tree page with its subpages, through `store.Store.Duplicate`, also as
  `POST /api/v1/{collection}/{id}/duplicate` and `Query.Duplicate`.
- **Presence** ([ADR 0028](docs/adr/0028-presence.md)): who else has a record open, and
  a stale-save warning within about 15 seconds.
- **A dashboard people arrange** ([ADR 0047](docs/adr/0047-dashboard.md);
  [docs/dashboard.md](docs/dashboard.md)): widgets to move, resize, add and remove,
  layouts per person, per role and for the site, and widgets from Go
  (`pannier.Config.Widgets`).
- **Notifications** (ADR 0042; [docs/notifications.md](docs/notifications.md)) in the
  account menu and a Notifications page: failed schedules, reviews, mentions and replies,
  invitations accepted, reset links used, email that failed, tokens about to expire,
  failing webhooks and releases.
- **Fourteen languages** ([ADR 0036](docs/adr/0036-admin-languages.md);
  [docs/translating.md](docs/translating.md)): English, Čeština, Deutsch, Ελληνικά,
  Español, Français, Italiano, Magyar, Nederlands, Polski, Português, Română, Русский
  and Українська, chosen per person or from the browser, server messages included.
  Labels you write in Go translate through `Config.AdminTranslations` (`lang/<tag>.json`,
  written and checked by `pannier:translations`). Ready for right-to-left languages,
  though none is offered yet. The translations are made and reviewed with AI and final;
  the Account card says so with a link to suggest a correction. The icon rail uses a
  shorter word where a name is too wide for it, and never hyphenates.
- **A monochrome identity** that meets WCAG 2.2 AA in light and dark
  ([docs/accessibility.md](docs/accessibility.md)), checked by `npm run contrast:check`,
  axe in Playwright browser tests and a manual audit; Inter, with Geist Mono for IDs
  and code.
- **The System page** (`/admin/system`; [docs/system.md](docs/system.md)) for
  full-access roles: the configuration and where each value comes from, the
  `pannier:doctor` checks, index suggestions and **Copy diagnostics**.

#### Content and media

- **The media library** ([ADR 0021](docs/adr/0021-media-library.md);
  [docs/media.md](docs/media.md)): files on a Laravel Go storage disk, judged by their
  bytes (SVG and HTML refused), with alt text, history, "Used in", a grid and a list view,
  and a dialog per file. **Folders** ([ADR 0044](docs/adr/0044-media-folders.md)), virtual
  and nested up to 8 levels, with moving many files at once and upload folders per field
  (`schema.UploadFolder`); the top level and the picker list every file, in any folder. **Image variants and focal points**
  ([ADR 0026](docs/adr/0026-image-variants-focal-points-and-rich-text-images.md)):
  `Config.ImagePresets`, made on first request and cached; images in rich text
  (`schema.AllowImages`), with a Decorative image choice. A **rich text link** picks a page
  or record by search, an address or a file, as link fields do.
- **Content in several languages** ([ADR 0029](docs/adr/0029-content-localisation.md);
  [docs/localisation.md](docs/localisation.md)): `Config.Locales` and `schema.Localized`,
  with fallback chains, `?locale=`, `?locale=*`, unique values per locale, localized
  many-to-many fields, and roles limited to some locales. The editor has a language
  switcher that marks missing and out-of-date translations, compares two languages side
  by side, copies a field from another language and fills a translation from another
  language.
- **Site strings** (ADR 0040, phase 4; [ADR 0046](docs/adr/0046-string-translation.md);
  [docs/strings.md](docs/strings.md)): `pannier.Strings()` and `pannier.String(name,
  default)`, `{{str "name"}}` in templates, and a translation screen with filters,
  progress, placeholder warnings, export and import.
- **Menus** (ADR 0040, phase 3; [docs/menus.md](docs/menus.md)): `pannier.Menus()`, two
  levels of links, `{{range menu "main"}}` with `Current` and `Active`.
- **Comments** ([ADR 0031](docs/adr/0031-releases-reviews-and-audit.md), phase 3a;
  [docs/comments.md](docs/comments.md)) on a record, a field or an item, with replies,
  resolving and `@` mentions.
- **Review workflows** (ADR 0031, phase 3b; [docs/workflows.md](docs/workflows.md)):
  stages with approvals from the roles they name, gating every publish; a full-access role
  may publish without approval with a written reason. **My reviews** lists what waits for
  you.
- **Releases** (ADR 0031, phase 4; [docs/releases.md](docs/releases.md)): named sets of
  changes published together now or at a scheduled time, previewed with `?release=<id>`,
  with conflicts, blockers and warnings, and revert.
- **Live preview** ([ADR 0032](docs/adr/0032-live-preview-visual-editing-and-variants.md);
  [docs/preview.md](docs/preview.md)): one **Preview** mode, the site beside the form or,
  for a page built from blocks (`schema.PageLayout`), beside its outline and one block's
  fields, showing what the editor types before saving, on the site's desktop layout scaled
  to fit (64% on a 1440-wide screen, with a 320 px outline of compact rows and Add block
  always in view), on a phone at the phone layout's real size with a More menu for the
  toolbar's other tools; a handle that sizes the two panes; Details as a column of its own
  beside the preview; **Focus** (F), the preview filling the editor
  with the fields in a drawer; pages open in Preview by default (`Config.Preview` for
  headless sites, preview tokens, a helper script); **click-to-edit** through
  `data-pannier` marks; an **edit bar** on the site's pages for signed-in editors.

#### A website

[ADR 0033](docs/adr/0033-seo.md); [docs/seo.md](docs/seo.md).

- **Routes and search engine tags**: `Config.Site` gives the site's address, each
  locale's base and each collection's route; records carry `_url` and `_seo` (title,
  description, share image, canonical, robots, `hreflang`, Open Graph, Twitter);
  `Collection.SEO` and `SiteSEO` add the fields; `{{seo}}` writes the head tags.
  Structured data (JSON-LD) through the `seo` package and `SEO.Type`.
- **Checks while editing**: a Search engines card with a search-result and shared-link
  preview, suggestions, and checks for missing or duplicate titles and descriptions, images
  without alt text and more (`Site.Checks` turns any off).
- **Sitemaps and `robots.txt`**, served by the application or under `/api/v1/seo/`.
  `Site.Index` keeps a site out of search results outside production.
- **Redirects** (`pannier.Redirects()`; [docs/seo.md](docs/seo.md#redirects)): exact,
  prefix and regex rules per language, automatic 301s when a published page moves, loop
  checks, and `GET /api/v1/seo/redirect` for front ends elsewhere.
- **Forms and submissions** ([ADR 0034](docs/adr/0034-forms-and-submissions.md);
  [docs/forms.md](docs/forms.md)): `pannier.Forms()`, forms editors build from blocks, sent
  through the API or the site's own pages without JavaScript, with a honeypot, limits,
  idempotency, notification emails, confirmations to the sender, a captcha (Turnstile,
  hCaptcha, reCAPTCHA or your own), sensitive fields, and **Find a person** to export or
  erase someone's submissions. The messages visitors see come in every admin language.

#### People, roles and tokens

- **Roles are data** ([ADR 0015](docs/adr/0015-roles-are-data.md)): Administrator, Editor
  and Viewer to start with, changed or added in the admin or with `pannier:role`; nobody
  gives a role more than their own, and every decision has a reason.
- **Own records, field rules and rules of your own** ([ADR 0043](docs/adr/0043-field-and-record-permissions.md);
  [docs/permissions.md](docs/permissions.md)): grants for one's own records
  (`"update:own"`, the `_owner` field, **Transfer records…**; the Owner row and **Mine**
  only where owners mean something: drafts, or a role's own grant); fields editable, read-only
  or hidden per role, on every path; `access.FieldAuthorizer` and
  `access.RecordAuthorizer`; and **View as** someone, a read-only mode: nothing that would
  change anything is offered, the live preview works, and a page the person may not open
  keeps the banner, **Stop viewing** and the way back. On Roles below 1536 pixels, a role
  is chosen from a list above it, so its permissions table fits, its first column pinned.
  The list keeps a role's name whole: its badge and user count move to a second line first.
- **Accounts** ([ADR 0038](docs/adr/0038-accounts.md);
  [docs/security/accounts.md](docs/security/accounts.md)): a one-time setup link for the
  first administrator; invites and password reset by email or as a link to copy;
  deactivating users; signing out everywhere; deleting your own account (never the last
  active administrator). **Passkeys** ([docs/security/passkeys.md](docs/security/passkeys.md))
  and **two-step sign-in** with an authenticator app and recovery codes
  ([docs/security/two-step-sign-in.md](docs/security/two-step-sign-in.md)), which a role
  can require.
- **API tokens** ([docs/api.md](docs/api.md#token-expiry-permissions-rotation-and-service-accounts)):
  made in the admin or with `pannier:token`, expiring after 90 days unless told otherwise,
  narrowed below their role (`--allow`), rotated with a grace period, rate limited, and
  owned by service accounts that cannot sign in.
- **Tools for AI agents** ([ADR 0039](docs/adr/0039-agent-tools.md);
  [docs/agents.md](docs/agents.md)): an MCP server at `/mcp` and `pannier:mcp` over stdio,
  with seventeen tools on the local API, agent tokens with safe permissions, writes as
  drafts, and every change a version with `via: agent`.

#### Activity, email and webhooks

- **The audit log** (ADR 0031, phase 1; [docs/audit.md](docs/audit.md)): sign-ins, token
  use, schema changes, backups, restores and refused changes, beside every version, in the
  **Activity** view with filters and export, `GET /api/v1/audit`, `pannier:audit export`
  and `prune` (`Config.AuditRetention`, 365 days).
- **Versions say why they were saved** ([ADR 0052](docs/adr/0052-why-a-version-was-saved.md)):
  a restore, a duplicate, a release's publish or revert is kept as the version's `cause`,
  so Activity and History say "restored version 3", "duplicated", "published with the
  release Spring launch" instead of "edited". The REST API's versions and activity log
  carry `cause` (the CSV export as its last column). Activity also says when a release was
  scheduled, unscheduled, failed or reverted, names the record a schedule is for, and
  phrases transfers of records and refused agent calls.
- **Activity shows every recorded action, once, in its own words**: the webhooks',
  submissions' and email log's events reach Activity, the audit API and the export (a
  test fails when an event is not listed or has no sentence); deleting email log rows,
  Send again (from the log or on a submission) and confirming a translated site string
  are recorded. It says when a publish skipped the required approval (`cause`
  `without_approval`), a translation was removed (`removed_locale`), a record was given
  to another owner, a page moved, a schedule was carried out or failed and why, a
  release's documents changed, a password or email address changed, an agent token was
  used or a token was sent where it does not work; a webhook's rotation, pause or
  shutdown is one line. The submissions' events need the audit log and that form's
  submissions; **Forms and submissions** is a new "What" group, and every event is in
  one. **Failed only** finds failed schedules and scheduled releases. Choosing the admin
  language is a preference, not in Activity or History.
- **Email** ([ADR 0035](docs/adr/0035-mail-settings-and-delivery.md);
  [docs/mail.md](docs/mail.md)): a **Mail** tool for SMTP, Resend, Amazon SES, Postmark or
  Mailgun, with fields the environment sets locked, a test email that explains each step,
  a log of every email (the `log` mailer's too, as *Logged, not delivered*, with a warning
  that it delivers nothing), a sending cap, a backup connection, alerts and a domain check
  (SPF, DKIM, DMARC). The `mailer` package (`mailer.SMTP` and others) works without the
  admin.
- **Webhooks** ([ADR 0045](docs/adr/0045-webhooks.md); [docs/webhooks.md](docs/webhooks.md)):
  signed HTTPS requests (Standard Webhooks) for record, media, submission, review,
  comment, mail, schema, release and schedule events, each sent only what its role may
  read, through an outbox with retries, a delivery log and Redeliver; set up in **Settings
  → Webhooks**, declared in code (`Config.Webhooks.Declared`) or through
  `/api/v1/webhooks`. The `webhook` package verifies them in a receiver.

#### Operations

- **`pannier:doctor`** checks an installation and prints a fix for each problem (`--json`
  for scripts, `--network` for DNS, TLS and mail records).
- **Backups and restores** ([ADR 0027](docs/adr/0027-backup-and-restore.md);
  [docs/backups.md](docs/backups.md)): `pannier:backup` writes the database and media to
  one archive while Pannier runs; `pannier:restore` checks it first, refuses a newer backup
  or a running server, and never migrates. Litestream is covered too.
- **Seeds** ([ADR 0037](docs/adr/0037-starter-sites.md); [docs/starters.md](docs/starters.md#seeding)):
  `pannier:seed` loads demo content from JSON and Markdown files with their images, safely
  again and again; `richtext.FromMarkdown`.
- A Docker image, a Compose file with PostgreSQL, and a dev container.
- Dependencies besides Laravel Go and the standard library include
  `github.com/go-webauthn/webauthn` v0.18.2 (passkeys, BSD-3-Clause), the official MCP Go
  SDK v1.8.0 (only in `internal/mcp`) and `golang.org/x/sync`; `go.mod` lists them all.
  TOTP, QR codes and SMTP are Pannier's own.

#### Starter sites

[ADR 0037](docs/adr/0037-starter-sites.md); [docs/starters.md](docs/starters.md).
`pannier-new mysite` installs Studio, and `--starter <name>` another one, from the Go module proxy at
`pannier-new`'s own version (each release tags the starters too), or from a checkout with
`--from` (the starter is then named by its directory, in `starter.json` too). All three
are in English and work without JavaScript; Fernhallow's booking pages add a small script.

- **The Journal** (`journal`): "Loom & Lever", a magazine in three themes (Bureau,
  Studio, Signal), each light and dark, with articles, authors, topics, pages in a tree,
  search, an archive, feeds, forms and real public-domain or CC0 photographs.
  A woven L now marks the header and footer in all three Journal themes.
- **Studio** (`studio`): "Tidewell Studio", a small design studio's site in three themes
  (Warm, Bold, Calm), with pages built from twelve blocks, services, team, testimonials and
  a contact form. Generated images show the studio, its process, services and client work.
- **Fernhallow House** (`fernhallow`): a made-up six-room Devon guesthouse where guests
  book a room in four plain HTML steps, proving the application building blocks: bookings
  as data with no overlapping stays, references, record actions (Check in, Check out,
  Cancel booking, Resend confirmation) and the timeline. Generated images show the house, rooms and
  breakfast alongside CC0 landscape photographs. No payment yet.
  - Booking pages: a keyboard- and screen-reader-friendly two-month calendar (the date
    fields stay without JavaScript), free rooms first, links to the next free dates, a
    sticky price bar on phones, and a confirmation that says what happens next.

#### For contributors

- Browser tests of the admin with Playwright and axe (WCAG 2.2 AA, keyboard, right to
  left, CSP violations), `npm run i18n:check` and `npm run contrast:check` in `make lint`,
  `make test-postgres` with `POSTGRES_TEST_URL`, `make starters` and a CI job that
  installs every starter on SQLite and PostgreSQL. New dependencies for the admin's tests:
  `@playwright/test` and `@axe-core/playwright`.
- Releases are made with `scripts/release.sh` (`make release-prepare`, `make release`),
  which tags Pannier and every starter on one commit and never pushes
  ([CONTRIBUTING.md](CONTRIBUTING.md#releasing), ADR 0017's notes).
- `make dev` runs the Journal starter as the demo; `make dev-reference` runs the
  reference app in `app/` that the tests use.
- CI runs the browser tests in four parts on its Build job's binary, the SQLite tests
  in four jobs and the PostgreSQL tests in two; one "CI result" check sums up every job.
- The root package holds the public API and the glue; the doctor, backup and restore,
  webhooks service, mail commands and console commands moved to `internal/`, and the
  architecture test keeps internal packages from importing the root.

### Changed

Only for sites made from a development build before this release. Run `go run .
pannier:migrate` (and `migrate`) once after upgrading: every change to Pannier's own tables
is a migration. Then check the points that apply to you:

- **The product is called Pannier** ([ADR 0051](docs/adr/0051-the-product-is-called-pannier.md)),
  not Galley: the module is `github.com/panniercms/pannier`, and commands, `PANNIER_*`
  variables, `pannier_*` tables and `pannier_1_` tokens replace the old names, with no
  fallback. Make development databases again; they do not carry over.
- **Keys Pannier adds start with `_`** (ADR 0023, note of 2026-12-08): `version`,
  `created_at`, `updated_at`, `created_by` and `updated_by` are now `_version`,
  `_created_at`, `_updated_at`, `_created_by` and `_updated_by` in responses, filters,
  `sort` (default `-_created_at`), `fields`, the local API, hooks and generated types.
  Run `pannier:generate` again. `_created_by` and `_updated_by` are left out for callers
  who read only through the Public role.
- **API tokens expire** after 90 days unless made with `--expires never`; tokens made
  earlier keep working. A token whose role allows more than its user's current role now
  answers 403.
- **Administrators no longer set passwords** for others: people are invited, and
  `POST /admin/users` is replaced by `POST /admin/users/invites`. `pannier:user --password`
  stays.
- **Reserved collection names**: `media`, `seo`, `audit`, `workflows`, `releases` and
  `webhooks`.
- **Roles are data**: `access.Decide` is gone (ask `Store.Can` or an
  `access.Authorizer`), and Editors may delete; take it away under Roles if you want.
- **Hooks**: `AfterWrite` runs after the outermost transaction commits, and not when it
  rolls back; other hook errors reach the caller as a `*store.HookError`. Hooks without
  `Ops` also run when a schedule is set or cancelled (`Op` `schedule` or `unschedule`),
  and hooks on `access.Submissions` also run for status changes and retention deletes;
  check `e.Op`.
- **Go API**: `schema.Collection.Validate`, `ValidateDraft` and `ValidateLocale` return
  `i18n.Problems`; `store.MediaDisk` has `ReadStream`, `Exists`, `Files` and
  `DeleteDirectory` (Laravel Go disks need no change); `store.ErrNotFound` is a value of
  an unexported type (`errors.Is` and `==` still work).
- **Laravel Go 0.4.0** (was 0.2.0, then 0.3.0): `accounts.User` and `accounts.Token`
  implement `auth.Authenticatable`, and a CSRF mismatch is a 403 rather than a 419. With
  0.4.0, Pannier reads admin and API request bodies as sent, so Laravel Go's default
  `TrimStrings` and `ConvertEmptyStrings` middleware never trim record values or turn an
  empty string into null. An application built on Pannier that uses Laravel Go's
  relationship or attach APIs follows Laravel Go's upgrade guide.
- **Indexing**: outside production, a site with routes is not indexed unless `Site.Index`
  says so.
- **Starters**: the Journal and Studio are English only, Studio is now "Tidewell Studio",
  and the Journal's look is its three themes. A Journal made earlier that takes these
  changes runs `go run . pannier:migrate -n --allow-destructive` (it drops the `font`
  setting and the old `nav` group; add the entries as a `main` menu first), then
  `go run . db:seed` for the new settings and strings.
- **Spam**: development builds kept every submission sent through the site's own form
  route as spam (an empty honeypot was taken for a filled one), so no email was sent. Look
  in the forms' Spam filter for submissions with the reason "honeypot" and release the
  real ones.
- **Decimals on SQLite** lost digits beyond about 15. `pannier:migrate` stores them as text
  from now on; digits already lost cannot be recovered, so re-enter those values.
- **Review approvals** count once per person, not once per token, which may move a
  document back below its stage's approvals.
- **Media**: the library's top level and the picker list every file, not only those in no
  folder (ADR 0044, note of 2026-12-15).
- **The email log**: an email written to the server's log (the `log` mailer, or no
  connection with `APP_ENV=local`) is `logged` (`pannier.MailLogLogged`), not `sent`,
  and is not a `MailSent`.
- **Webhook URLs** are now encrypted, and their messages remember the role they were
  rendered as; the migration encrypts and masks the URLs saved before.
- **Names people read** (the UX review of 2026-12-15): what the `pannier:` commands change is
  by "Command line" (was "Console"), and a seed's records by "Studio starter content" (was
  "Seed: studio"; `Seed.ActorName` gives it, for hooks that leave demo content alone). A
  refused sign-in answers under `errors.signIn` (was `errors.email`), as "Wrong email or
  password.". Fernhallow's bookings go by the guest's name, with the reference as a column.
- **Admin**: Home is now **Dashboard**; Settings starts with **Site settings**; the rail has
  the notifications bell; pages use two widths (wide for lists and tools, narrow for one
  form); a used setup link gets the "link no longer works" page; phone headers, the page
  tree's actions and the bookings day view fit a phone. `bed-double` is a collection icon.

### Security

How Pannier protects the data it holds; [docs/security/](docs/security/accounts.md) has
the details, and [docs/security/cryptography.md](docs/security/cryptography.md) every use
of cryptography ([ADR 0014](docs/adr/0014-cryptography.md)).

- **Reporting a vulnerability**: [SECURITY.md](SECURITY.md) explains how to report
  privately (GitHub's private reporting or security@panniercms.com) and what happens next.
- **Sign-in**: failure limits per email and IP address, per IP address, and per email
  address from any IP address (10 in 15 minutes), taken atomically before the check and
  answered alike whether or not an account exists; a one-time setup link instead of a
  default password.
- **Passkeys and two-step sign-in**: origins and relying party checked, challenges used
  once, signature counters checked; TOTP secrets encrypted and each step accepted once;
  recovery codes kept as SHA-256 hashes; "Confirm it's you" within 5 minutes before
  adding a passkey, removing the password or creating or rotating a token.
- **Tokens**: 256 random bits stored as SHA-256 hashes, checked against their user's current role on every
  request, refused where they do not belong (agent tokens at the REST API, API tokens at
  MCP), and narrowed with permissions that apply around any authorizer.
- **Permissions on every path**: field rules and own grants apply to REST, the local and
  delivery APIs, agents, webhooks, history, filters, releases and previews, and fail
  closed. "View as" never lets an administrator act as someone else, and what it records
  names the administrator.
- **Secrets at rest**: the mail password or API key, webhook secrets, URLs and headers,
  and TOTP secrets are encrypted with `APP_KEY` (AES-256-GCM), never in versions, props or
  logs, and `pannier:reencrypt` moves them to a new key.
- **Outgoing requests**: webhooks and the mail server reach only public addresses,
  checked after DNS resolution at dial time, cloud metadata endpoints always refused
  (NAT64, 6to4 and Teredo addresses checked by the IPv4 address they reach); webhooks
  follow no redirects, time out after 10 seconds, and pause after a restore or a changed
  `APP_URL` so a copy never calls the original's receivers
  ([docs/security/webhooks.md](docs/security/webhooks.md)).
- **The admin's headers**: a complete `Content-Security-Policy` with a nonce per response
  and no `'unsafe-inline'`, optional violation reports (`PANNIER_CSP_REPORT_URL`;
  [docs/security/csp.md](docs/security/csp.md)), `frame-ancestors 'self'`,
  `Referrer-Policy: same-origin`, and `X-Robots-Tag: noindex, nofollow`. Responses to
  signed-in editors and draft views are `private, no-store`
  ([docs/security/preview.md](docs/security/preview.md)).
- **Redirects** never send a browser to another host through a path that starts with
  `//` or `/\`.
- **Forms**: captcha tokens checked on the server, secrets never sent to a browser, an
  unreachable provider keeping the submission as spam, sensitive fields never emailed,
  and erasure that leaves no address behind ([docs/security/forms.md](docs/security/forms.md)).
- **The last active administrator** cannot be deleted, demoted or deactivated, checked in
  the change's transaction with the user rows locked.

A security review of everything built after the review of 2026-12-10 found nothing
critical or high; what it found is fixed in this release:

- A NoOverlap refusal names the record in the way only to a writer who may read it
  (with their field rules); anyone else reads "Room is already taken for these dates."
- A record action's When holds under concurrent runs: the run locks the record first
  (`Store.LockRecord`).
- An `action.run` audit event keeps a refusal's message, never a failed run's raw error.
- A user whose role requires two-step sign-in and who has not set it up is a visitor on
  the site's own pages (`Pannier.Viewer`) until they do.
- The authors in `_seo.jsonld` are read as the reader, so the API leaves out authors a
  token or visitor may not read.
- The CSP report receiver logs one line per request body.
- Fernhallow House: only Cancel booking changes a booking to or from cancelled; the booking
  form takes thirty sends a day from one address and three bookings a day for one email;
  the confirmation email no longer greets the guest by the name typed in the form; the
  README says a public site needs payment or an email check first.
- Every starter's README says to set `APP_DEBUG=false` in production, and Studio's contact
  form notifies the studio's own address.
