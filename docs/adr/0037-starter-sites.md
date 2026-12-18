# 37. Starter sites

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on Pannier as a library with a reference app
([ADR 0002](0002-library-first-with-a-reference-app.md)), collections as values declared in
Go ([ADR 0003](0003-collections-are-runtime-values.md)), versions
([ADR 0007](0007-versions.md)), extension points ([ADR 0016](0016-extension-points.md)),
versioning and releases ([ADR 0017](0017-versioning-and-releases.md)), the media library and
image presets ([ADR 0021](0021-media-library.md),
[ADR 0026](0026-image-variants-focal-points-and-rich-text-images.md)), drafts
([ADR 0024](0024-drafts-and-publishing.md)), blocks
([ADR 0025](0025-repeatable-groups-and-blocks.md)), backups
([ADR 0027](0027-backup-and-restore.md)), localisation
([ADR 0029](0029-content-localisation.md)), the local API
([ADR 0030](0030-local-api-and-hooks.md)), search engines ([ADR 0033](0033-seo.md)) and forms
([ADR 0034](0034-forms-and-submissions.md)). Amends ADR 0017 (release tags) if accepted.

## Context

The owner pointed at [Widgetizer's designs](https://widgetizer.org/designs) and asked for "a
few start examples … similar to a seeder kind of solution, so someone can try the cms". Two
people are meant:

- **Someone trying Pannier.** They want a site with real-looking content, pictures, two
  languages and an admin full of records, in minutes, without writing Go.
- **Someone starting a real site.** They want a working site to change, not a blank app:
  collections, routes, templates, CSS and SEO already wired, and demo content they can
  delete when their own is in.

In Pannier, collections are Go code (ADR 0003) and pages are rendered by the application
(ADR 0030). So a starter is **code, templates, assets and content**, not only data. That is
the main difference from Widgetizer, Directus or a WordPress demo importer, where the content
model is itself data.

### What exists today

Found in the code on 2026-12-09:

- **The reference app** (`app/`, its own module `app` with `replace ../`, ADR 0002) is "The
  Pannier Gazette": `authors`, `tags`, `articles` (drafts, localized title, slug and body, a
  cover, `SEO`), `settings` (a single, with `SiteSEO`) and `pages` (blocks `hero`, `text`,
  `gallery`, `featured` with SVG previews, and an FAQ group). English and Greek. Routes
  `/articles`, `/articles/{slug}`, `/el/articles…` and `/pages/{slug}`; `/` redirects to the
  admin. One layout with inline CSS, no JavaScript, `{{seo .SEO}}` in the head. Image presets
  `card`, `card_2x` and `content`. The official binary and Docker image are built from it.
- **Its seeders** (`app/database/seeders`) are Go functions run by Laravel Go's `db:seed`:
  settings, two authors, three articles (one a draft), a Greek translation of one article
  and an About page. Each returns early unless `APP_ENV=local`, and each is idempotent only
  by "skip if the collection has any record". They write through `content.Pannier.Store()` as
  `access.SystemPrincipal("Sample content")`, so every record is validated and versioned.
  **They upload no media**: no record has a picture, so the image presets, focal points and
  share images are never seen by someone trying Pannier.
- **Pannier's own seeder** (`pannier.go`, `seedDevAdmin`) creates `admin@example.com` with a
  random password printed once, in a local environment with no users. Production uses a
  one-time setup link (ideas #2).
- **Writes from Go.** The local API's `System(name)` reader writes through the same path as
  REST (permission, validation, database checks, write, version, one transaction);
  `Content.Upload` adds a file to the media library; `store.UploadMedia` takes alt text.
  `richtext.FromText` turns a plain string into paragraphs; there is no Markdown reader.
- **Ideas already on file.** `docs/ideas.md` #6 (fake data from the model,
  `pannier seed --fake`) and #13 (`pannier new --template` with blog, product catalogue and
  room bookings, to show Pannier is not only for websites).

### What Laravel Go v0.3.0 already gives

Read in `go.laravel.com@v0.3.0` on 2026-12-09:

- **Seeders** (`seed.go`): `laravel.Seeder{Name, Run, WithoutEvents}` in `Options.Seeders`,
  packages' seeders first. `db:seed [SEEDER]` runs them; **every seeder in a run shares one
  database transaction**, so a failure rolls back the whole run. `db:seed` asks for
  confirmation in production unless `--force`.
- **Environments** (`config`): `local`, `testing`, `staging`, `production`; `APP_ENV` defaults
  to `production` when unset.
- **Factories** with a faker (`factory/`), for typed models; Pannier's records are maps, so
  they do not apply directly.
- **Public files** under `public/` served from the site root, and embedded views with
  overrides in debug mode.

### What others do

Read on 2026-12-09 where a link is given; the rest is from memory and marked so.

- **Widgetizer** ([designs](https://widgetizer.org/designs),
  [themes](https://docs.widgetizer.org/themes),
  [theme structure](https://docs.widgetizer.org/theme-dev-structure),
  [repository](https://github.com/tsiger/widgetizer)). A visual builder that exports static
  sites. It ships **one free theme, Arch, with 31 designs**, each aimed at one kind of
  business: consultants, accountants, lawyers, cafés, bakeries, restaurants, dentists, vets,
  yoga studios, hair salons, plumbers, photographers, web studios, hotels, florists and more.
  Each design has a live demo. A design is a **preset**: `themes/<theme>/presets/<id>/` with
  `preset.json` (theme settings it overrides: colours and fonts), a 1024×1024
  `screenshot.png` shown as a card when a project is created, and optionally `templates/`
  (each becomes a page), `menus/`, `collections/` (starter items) and `media/` (starter
  images with a `manifest.json`). A "settings-only" preset changes colours and fonts and keeps
  the theme's demo pages; a "full" preset brings its own pages, menus, items and images. **A
  preset is chosen once, at project creation; choosing another later does not rewrite the
  project.** Arch keeps preset images in a shared `preset-media/` pool where files are only
  ever added, never renamed or removed, so theme updates stay safe. Widgetizer is GPL-3.0, so
  Pannier takes ideas only, no code or assets. *Good:* breadth from one theme (one set of
  templates, many seeds and colour sets), a picture of each design before choosing, real
  demo content and images, chosen once and then owned. *Weak for us:* its content model is
  the theme's; ours is Go code.
- **Payload** ([website template](https://github.com/payloadcms/payload/tree/main/templates/website),
  [templates](https://github.com/payloadcms/payload/tree/main/templates)). `create-payload-app`
  copies a template (`blank`, `website`, `ecommerce`, `plugin`, and deployment variants such
  as `with-postgres` and `with-vercel-website`; the `-t` flag is from memory). `website` has
  Users, Posts, Pages, Media and Categories, Header and Footer globals, layout blocks (Hero,
  Content, Media, Call To Action, Archive), drafts, live preview, scheduled publishing, and the
  SEO, search and redirects plugins (the form builder plugin too, from memory). Demo content
  comes from a "seed database" link in the admin, which creates a demo author and **drops the
  current database first**; the README warns to use it only on a new project. *Good:* one
  rich website template that shows every feature. *Weak:* a destructive seed one click away
  in the admin.
- **Strapi** ([CLI](https://docs.strapi.io/cms/installation/cli),
  [templates](https://docs.strapi.io/cms/templates)). `create-strapi-app --example` adds
  "an example structure and data"; `--template` takes a name (`website`) or any GitHub
  repository, with `--template-path` and `--template-branch`; a template is a whole Strapi
  application. Strapi 4 also had "starters" (template plus front end), later dropped, and
  the LaunchPad demo with a Next.js front end and data loaded by `strapi import` (all three
  from memory). *Good:* any repository is a template. *Weak:* starters with their own front
  ends were hard to keep healthy, which is why they went.
- **Sanity** ([templates](https://www.sanity.io/templates)). A gallery of official,
  community and paid templates, nearly all a Studio plus a front end (Next.js, Astro,
  SvelteKit, Remix, Nuxt). Installed with `npm create sanity@latest -- --template …`, with
  sample data imported as a dataset (both from memory). *Good:* many front ends. *Weak:* each
  is a separate repository with its own upkeep; quality varies.
- **Directus** (search results on 2026-12-09; not read in full). `npx directus-template-cli
  apply` writes a template's collections, fields, content, files and roles into a running
  instance over its API, and `init --frontend=nextjs|nuxt|astro --template=cms` scaffolds a
  matching front end. *Good:* content model and demo content applied as one unit. *Not
  possible for us:* our model is code, not data applied over an API.
- **WordPress** (from memory). Starter themes such as Underscores are code you copy and own,
  with no update path. Demo content comes from importers (the WXR importer, One Click Demo
  Import and theme-specific importers) that load posts, pages, menus and media into a live
  site. Their known problem: the demo cannot be removed cleanly once mixed with real content,
  and importing twice duplicates it. WordPress Playground runs a demo in the browser from a
  JSON "blueprint".
- **Statamic** ([creating a starter kit](https://statamic.dev/starter-kits/creating-a-starter-kit)).
  Installed by `statamic new` or `php please starter-kit:install vendor/kit`. A kit is a
  repository with `starter-kit.yaml` listing `export_paths` (content, blueprints, views,
  public assets), `dependencies`, and optional **modules** with prompts. `updatable: true`
  keeps the kit as a Composer dependency so it can be updated; otherwise the files are copied
  and owned. `StarterKitPostInstall.php` runs after install. Any Git repository works; paid
  kits sell through a marketplace. *Good:* the closest match to Pannier (code plus content,
  copied into the new site), optional modules, community kits from any repository.
- **`gonew`** (from memory). `golang.org/x/tools/cmd/gonew`, experimental: downloads a module
  from the Go module proxy (checked against the checksum database) and copies it into a new
  directory under a new module path, rewriting imports. It does not drop `replace`
  directives.

What none of them does: tell demo content apart from real content after the fact, so it can
be updated, removed or kept safely. Pannier can, because every write is already a version
with an actor.

## Decision

A starter is a **complete Pannier application kept in this repository** under
`starters/<name>/`, built and tested in CI against the same commit. A small installer copies
one into a new directory as the user's own code. Its demo content is **data files** loaded by
a new `pannier:seed` command through the local API, tracked so it can be updated, reset or
kept. Phase 1 builds the seeder, the installer and one starter.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | `pannier:seed` and the seed format, the `pannier_seeds` table, the installer, the **Journal** starter (blog and magazine) in English and Greek, CI that builds, seeds and crawls it | L, about 5 weeks |
| 2 | The **Studio** starter (a small business site built from blocks, with a contact form), screenshots and accessibility checks in CI, the reference app's seeders moved to the seed format | M–L, about 3 weeks, after ADR 0034 phase 1 |
| 3 | A demo image per starter (`docker run … journal-demo`), demo users and limits, a gallery page in the docs | S–M, about 1 week |
| 4 | Presets for Studio (Widgetizer's idea: same code, other seed, colours and fonts), the **Folio** starter, community starters by module path | M, about 2 weeks |
| 5 | A matching Astro front end for Journal, for headless users, if they ask | M |

Costs follow `docs/ideas.md` (S = days, M = 1–2 weeks, L = more) and include SQLite and
PostgreSQL tests, docs and CI.

### 1. What a starter is

**A starter is a Laravel Go application module**, shaped like `app/`:

```
starters/journal/
  go.mod                  module github.com/panniercms/pannier/starters/journal
                          replace github.com/panniercms/pannier => ../..
  main.go, bootstrap/     as in app/
  content/content.go      the collections, blocks, presets, locales, Site routes
  content/types_gen.go    generated Go types (pannier:generate --go)
  handlers/               home, articles, tags, authors, pages, feed
  routes/web.go
  resources/views/        layout.html and one template per page
  public/site.css         the whole look, no build step
  public/previews/        block preview pictures (SVG)
  seed/                   demo content: JSON, Markdown and images (section 3)
  tests/feature/          every page answers, the seed is idempotent
  README.md               what it shows, how to run it, what to change first
  CREDITS.md              every image: source, author, licence (generated from seed/media)
```

It is ordinary code. A developer can read every line, and nothing in it is a "theme API"
that Pannier must keep stable beyond its usual public API (ADR 0017).

**Why code in the repository, and not separate repositories or GitHub template repos.** The
starters break whenever Pannier's public API changes, which pre-1.0 is every minor release.
In the same repository, the pull request that changes an API also fixes the starters, and CI
proves it on the same commit. Separate repositories, Sanity's and Strapi's way, drift: each
needs its own CI, Dependabot and releases, and Strapi dropped its starters for that reason
(from memory). A GitHub template repository has no version link to Pannier at all.

**Why not content-only seeds loaded into the existing sample app.** It would be the cheapest
way to try Pannier, but it cannot start a real site: a business site needs different
collections, blocks, routes and templates from a blog, and those are code. It also turns the
reference app into a switchboard of unrelated models. Content seeds are still part of every
starter (section 3); they are not the starter.

**Versions.** A starter has no version of its own. Starter `journal` at Pannier `v0.4.0` is
the directory `starters/journal/` at tag `v0.4.0`. The release script also tags each starter
as a nested module, `starters/journal/v0.4.0`, so the Go module proxy serves
`github.com/panniercms/pannier/starters/journal@v0.4.0`, checked against the checksum database
like any module. This amends ADR 0017's release steps; nothing else in it changes.

**Updating later: the user owns the copy.** Once installed, the starter is the user's
application. They upgrade Pannier with `go get github.com/panniercms/pannier@v0.5.0` like any
app, and CHANGELOG's breaking changes say what to change, which applies to starter code too.
Improvements to a starter are not pushed into existing sites. Each release's CHANGELOG has a
"Starters" line linking the diff of `starters/` between the two tags, for anyone who wants to
copy a fix by hand. The installer writes `starter.json` (`{"starter": "journal", "pannier":
"v0.4.0"}`) so `pannier:doctor` and bug reports can say what a site was made from.

Statamic's `updatable` kits (kept as a dependency) do not fit: the whole point of a Pannier
starter is to edit its collections and templates, and an update would overwrite them.
Shared helpers that a starter should not own belong in Pannier itself (a view function, a
block helper), where upgrades reach them.

### 2. Getting one: the installer

```sh
go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite --starter journal
cd mysite && make dev     # migrate, seed (prints the admin password once), serve :8000
```

`cmd/pannier-new` is a small program in the main module that imports only the standard
library, so `go run …@latest` downloads nothing but Pannier's own module. It:

1. Takes its own version from the build information (`v0.4.0`), or `--version`.
2. Runs `go mod download -json github.com/panniercms/pannier/starters/<name>@<version>`, as
   `gonew` does, and copies the files into `mysite/`, refusing a non-empty directory.
3. Sets the module path (`--module example.com/mysite`, default the directory name), drops
   the `replace` line and requires `github.com/panniercms/pannier <version>`, with
   `go mod edit`; rewrites import paths in `.go` files with `go/parser` and `go/printer`.
4. Writes `starter.json`, and `.env` with a new key (`go run . key:generate`).
5. With `--setup`, also runs `pannier:migrate` and `pannier:seed`; otherwise prints the next
   three commands. It never runs `git init` or pushes anywhere.

`pannier-new --list` prints the starters of that version, each with one line. `--no-seed`
leaves the `seed/` directory out for someone who wants the code without demo content.
`--from ./starters/journal` copies from a local directory instead of the module proxy, with
`replace` pointing at the checkout; CI uses it (section 8).

Contributors run a starter in place: `cd starters/journal && go run . pannier:migrate && go run
. pannier:seed && go run .`, with the `replace` pointing at the checkout and its `admin/dist`.

**Why a Pannier installer and not `gonew`.** `gonew` is the same idea, but it keeps the
`replace ../..` line (the copy would not build), knows nothing of `.env` or seeding, and is
marked experimental. **Why not a `pannier new` command in the binary.** The `pannier` binary
is the reference application (ADR 0002), whose commands are `pannier:*` inside an app; a
command that creates another app does not belong there, and naming the installer `pannier`
would clash with the Docker image's entry point. The name follows ADR 0013: it lives in
`cmd/` and moves with a rename.

Later (phase 4), `--starter` also takes any module path (`--starter
github.com/someone/pannier-bakery@v1.2.0`), Statamic's "any repository" rule. The installer
says that a community starter is someone else's Go code that will run on the machine, as
`go get` does.

### 3. Seeding

#### The format

Demo content is data, not Go: translators can edit it, images sit next to it, and a page of
JSON is easier to review than the Go that writes it. Each starter has a `seed/` directory,
embedded in the binary with `//go:embed seed` so a demo image needs no files beside it:

```
seed/
  seed.json               name, format, order of collections, demo users
  media/media.json        each image: file, alt text, focal point, source, author, licence
  media/*.jpg|png|svg
  content/settings.json
  content/authors.json
  content/articles.json   records; long rich text in Markdown files beside it
  content/articles/analytical-engine.en.md
  content/articles/analytical-engine.el.md
```

`seed/seed.json`:

```json
{
  "format": 1,
  "name": "journal",
  "order": ["settings", "authors", "tags", "articles", "pages"],
  "users": [
    {"handle": "editor", "name": "Eleni Editor", "email": "editor@example.com", "role": "editor"},
    {"handle": "translator", "name": "Nikos", "email": "translator@example.com",
     "role": {"name": "translator-el", "label": "Greek translator",
              "allow": {"articles": ["read", "update"]}, "locales": ["el"]}}
  ]
}
```

`seed/content/articles.json`:

```json
[
  {
    "_handle": "analytical-engine",
    "_publish": true,
    "title": "Notes on the Analytical Engine",
    "author": "ada",
    "tags": ["history", "machines"],
    "cover": "engine.jpg",
    "date": "-12d",
    "body": "@analytical-engine.en.md",
    "_locales": {
      "el": {"title": "Σημειώσεις για την Αναλυτική Μηχανή",
             "slug": "simeioseis-gia-tin-analytiki-michani",
             "body": "@analytical-engine.el.md"}
    },
    "_history": [{"title": "On the Analytical Engine"}]
  },
  {"_handle": "moth", "title": "What we learned from a moth", "author": "grace"},
  {"_handle": "next-week", "title": "Punched cards, again", "author": "ada", "_schedule": "+3d"}
]
```

The loader knows each field's kind from the collection, so values need no sigils:

| In a field of kind | A seed value | Becomes |
| --- | --- | --- |
| relation, relations | a handle, `"ada"` (or `"authors/ada"` when ambiguous) | the record's ID |
| media | a file name in `seed/media/` | the uploaded file's ID |
| date, date-time | `"2026-11-02"`, or relative `"-12d"`, `"+3h"` | a value relative to the seeding time, so a demo always looks recent |
| rich text | Markdown, inline or `"@file.md"` | Pannier's rich text, through a new `richtext.FromMarkdown` |
| blocks, group | a list of items with `_type`; values inside follow the same rules | items, `_key` given by Pannier |

System keys are those of the API (`_publish`), plus four seed-only keys: `_handle` (required,
unique per collection), `_locales` (values per locale, written with `UpdateIn`), `_schedule`
(a scheduled publish) and `_history` (earlier states written first, so the History pane and
compare have something to show).

`richtext.FromMarkdown` reads a small subset: paragraphs, headings 2 to 4, bold, italic,
inline code, code blocks, links, bullet and numbered lists, block quotes, and images whose
source is a seed media file (`![Alt](engine.jpg)`, only where `schema.AllowImages` allows).
Anything else is refused with the file and line. It is written in Pannier, about 300 lines,
with no new dependency, and is public API because applications can use it too (importing
old posts, for example).

#### The command

```sh
go run . pannier:seed                 # every seed the application registers
go run . pannier:seed journal --users # also the demo users and roles, passwords printed once
go run . pannier:seed --dry-run       # validate everything, write nothing (one rolled-back transaction)
go run . pannier:seed --fresh         # remove what the seed made, then seed again
go run . pannier:seed --forget        # keep the records as your own; stop tracking them
```

An application registers seeds in `pannier.Config`:

```go
//go:embed seed
var seedFiles embed.FS

pannier.MustNew(pannier.Config{
	Collections: …,
	Seeds: []pannier.Seed{{Name: "journal", Files: seedFiles}},
})
```

Pannier also registers a Laravel Go seeder per seed, so `db:seed` (and `make dev`) runs them
in a local environment, as today's sample seeders do.

Every write goes **through the local API as `System("Seed: journal")`**: permission,
validation, database checks, write and version, so versions, references, the media
reference index, slugs, localisation and publishing are all real. The History pane shows
"Seed: journal" as the author of the first version. The run is **one transaction**, as
Laravel Go's seeders are; media files are written to the disk before commit, and the seeder
deletes the files it wrote if the transaction rolls back.

#### Idempotent, and safe with real content

A new Pannier table, `pannier_seeds`, records what each seed made:

| Column | Holds |
| --- | --- |
| `seed`, `handle`, `subject` | `journal`, `analytical-engine`, `articles` (or `@media`, `@users`, `@roles`) |
| `subject_id` | the record's ID |
| `version` | the version number the seed last wrote |
| `checksum` | SHA-256 of the seed entry (and its files) last applied |

Running `pannier:seed` again, for each entry:

- **Not in the table:** create it.
- **In the table, record unchanged since** (current version = recorded version): update it
  if the seed entry's checksum changed, else skip. So a starter's improved demo content
  reaches a demo that has not been touched.
- **In the table, edited since:** leave it, and list it as "kept: edited by Maria on 3
  December".
- **In the table, record deleted:** leave it deleted. Someone removed it on purpose.

`--fresh` deletes every record the seed made, edited or not, after listing the edited ones
and asking (no question with `--force`), then seeds again. **It never touches a record the
seed did not make**, and its deletes are versions, so anything removed by mistake can be
restored from History. This is the difference from Payload's seed, which drops the database.

`--forget` deletes the seed's rows from `pannier_seeds` and nothing else: the demo records
become ordinary records, for someone who builds their real site on the demo pages.
(2026-12-18, the 0.3 final review: the one exception is the calendars a seed's lanes
import (ADR 0050, calendar sync), which `--forget` removes. They are the demo's, often
served by the demo's own code, and kept they would go on blocking their lanes' dates from
their last good copy after that code is gone.)

Why a table and not matching by a unique field (slug, email): several collections have no
unique field (testimonials, FAQ-like records), media have none, and a table also tells
`pannier:doctor` and `--fresh` exactly what is demo content.

#### Never in production by accident

- `pannier:seed` refuses when `APP_ENV=production` unless `--force`, with Laravel Go's
  `confirmInProduction` question; the `db:seed` seeders run only in `local`, as now.
- The demo users get random passwords printed once (like the development admin), never a
  fixed one, except in the demo image (section 7), which says so on its sign-in page.
- `pannier:doctor` warns in production while published records from a seed remain: "12
  published records are demo content from the journal starter. Replace or delete them, or run
  `pannier:seed --forget` to keep them." It is a warning, not a failure.
- A starter's README says to delete `seed/` and the `Seeds` entry once the site is real; the
  installer's `--no-seed` leaves them out from the start.

#### Fake data

Ideas #6 (`--fake 50 articles`, values made from field kinds and names) stays separate:
written demo content shows a site; fake data tests lists and paging. It can reuse the loader
later.

### 4. The starters

Each starter is small enough to read in an afternoon, shows a clear set of Pannier features,
and has content in **English and Greek** (the sample app's two languages; a native speaker
reviews the Greek before a release). Every starter turns on `Collection.SEO`, `SiteSEO`,
`Config.Site.Routes`, the `share` preset and `{{seo}}` in its layout, and gets the sitemap,
redirects and JSON-LD as ADR 0033's later phases ship.

**Journal (phase 1): a blog or magazine.**

| | |
| --- | --- |
| Collections | `settings` (single: name, tagline, logo, colours, social links, `nav` group of links), `authors` (name, photo, bio, links), `tags`, `articles` (drafts, localized title, slug, standfirst and body with images, cover with focal point, date, author, tags, `SEO`), `pages` (blocks, drafts, `SEO`) |
| Blocks | `hero`, `text`, `image`, `quote`, `gallery`, `featured` (articles) |
| Pages | home (lead article and latest), `/articles` with paging, article, tag, author, About, `/feed.xml` (Atom, written with the local API's `All`), 404; each under `/el/…` too |
| Content | 3 authors, 6 tags, 12 articles (10 published, 1 draft, 1 scheduled; 6 also in Greek, so the "Missing in Greek" filter has work), About page, settings; about 15 images |
| Shows | drafts and scheduling, history with several versions, localisation with fallback and per-locale slugs, rich text with images, focal points and presets with `srcset`, SEO preview, the local API and generated Go types, roles limited to a locale (the Greek translator) |

The subject continues the Gazette's: short pieces on the history of computing, which also
makes licence-clean pictures easy to find (section 5).

**Studio (phase 2): a small business or agency site.**

| | |
| --- | --- |
| Collections | `settings` (single: name, logo, contact details, opening hours group, `nav` and footer groups), `home` (single, blocks), `pages` (blocks, drafts), `services`, `team`, `testimonials`, `forms` (`pannier.Forms()`, ADR 0034) |
| Blocks | `hero`, `text`, `features` (a group of title, text and icon), `services`, `split` (image and text), `testimonials`, `gallery`, `faq`, `cta`, `contact` (a form relation) |
| Pages | home, services and one page per service, about with team, contact with the form, privacy, 404 |
| Content | 5 services, 4 team members, 6 testimonials, 6 pages, one contact form with a seeded notification to `owner@example.com` (the log mailer in local) |
| Shows | pages built from blocks with previews, singles, forms and submissions, the contact form in both languages, roles (an editor who may not change settings) |

It waits for ADR 0034 phase 1 (and ADR 0035's mail settings for notifications). Payload's
`website` template is the bar for what it covers.

**Later, proposed but not committed:**

- **Folio (phase 4): a portfolio** for a photographer or designer: `projects` with a gallery
  group, categories, a client relation and a year; shows the media library, focal points,
  presets and alt text at their best.
- **Studio presets (phase 4)**, Widgetizer's best idea: the same Studio code with another
  `seed/` and another `tokens.css` (colours, font stack, radius). Three to start, for
  example `studio` (default), `cafe` and `clinic`, chosen with `--preset cafe`. Breadth costs
  content and a screenshot, not code.
- **Handbook (a documentation site)** and **a restaurant or events site** are good
  community starters. Handbook needs ordering and a parent tree that Pannier does not have
  yet (an integer `position` and a `parent` relation work for now). Ideas #13 (a product
  catalogue and room bookings, to show Pannier beyond websites) fits a headless-only starter
  with no templates, and stays an idea.

At most **three starters are kept in this repository** (Journal, Studio, Folio), plus
Studio's presets. Others live in their owners' repositories and install by module path.

### 5. Images and licences

Every image in a starter must be safe to redistribute inside an Apache-2.0 repository and to
reuse on a real site:

- **Allowed:** public domain and CC0 only. Good sources (from memory; each file is checked
  when added): museum open-access collections that publish CC0 (the Smithsonian, the Met,
  the Art Institute of Chicago, the Rijksmuseum), public-domain government photographs (NASA,
  US Navy history; insignia rules apply), Wikimedia Commons files marked public domain or
  CC0, and photographs a contributor took and donates under CC0. Our own SVG illustrations
  and block previews are Apache-2.0 like the code.
- **Not allowed:** Unsplash and Pexels (free licences, but not CC0: they restrict compiling
  their photos into a competing collection, which a starter's media folder could be read
  as), CC BY (the attribution would have to follow every copy of every site made from the
  starter), stock photos, and AI-generated images (unclear provenance and rights).
- `seed/media/media.json` records each file's `source` URL, `author`, `licence` (`CC0-1.0` or
  `PDM`) and the date it was checked. CI fails when a file has no entry or a licence outside
  the list, and generates `CREDITS.md`.
- Images are prepared for the web before they are committed: at most 2400 pixels on the long
  edge, JPEG or PNG, under 400 KB each, under 8 MB per starter. Variants are made on demand
  by Pannier (ADR 0026), so only originals are stored.
- People in photographs: only historical public-domain portraits or people who agreed.
  Names in demo content are invented or historical (Ada Lovelace, Grace Hopper), never a
  living private person.

Business-style photographs for Studio (a team, an office, a café) are the hard part: CC0
museum collections do not have them. The recommendation is a small commissioned or donated
CC0 set, and SVG illustrations until it exists.

### 6. Design and front end

**Plain HTML and one CSS file, no build step.** Go templates in `resources/views`, one
`public/site.css` (target under 15 KB uncompressed), no JavaScript by default. The look comes
from CSS custom properties (`--ink`, `--paper`, `--accent`, `--font-body`, `--radius`, …) set
in one `tokens.css` block, with `--accent` overridable from `settings.brand_colour` as the
sample layout does. A `font` select on settings chooses between system font stacks (serif,
sans, rounded); no web fonts are downloaded. Dark mode follows `prefers-color-scheme`. The
mobile menu is a `<details>` element. A starter must look finished and its own, not like the
admin and not like a Bootstrap demo; the owner signs off each one's look before release.

**Accessibility: WCAG 2.2 AA.** Landmarks, a skip link, one `h1`, visible focus, `lang` per
page and on translated fragments, `alt` on every content image (the seed requires alt text;
decorative images say so), text contrast at least 4.5:1 in both themes for the seeded colours,
and a `contrast` view function that picks black or white text over an editor's brand colour
so a bad colour cannot make buttons unreadable. Forms use the `pannier::form` view of ADR 0034.

**Performance.** Every image has `width` and `height`, `srcset` from presets and
`loading="lazy"` below the fold; the first large image has `fetchpriority="high"`. The home
page at 390 pixels wide loads under 300 KB in total on a first visit, with no third-party
requests. The target is Lighthouse 95 or more for performance and 100 for accessibility,
best practices and SEO on mobile, checked by hand each release in phase 1 and in CI from
phase 2. CSS is served with a version query from the build, so it can be cached for a year.

**Headless users** get the same content model and seed: `go run .` serves the REST API, and
`pannier:generate` writes the OpenAPI document and TypeScript types for the starter's
collections. Each starter's README has a "Use it headless" section with the Public role
command and three `fetch` examples. A matching front end is phase 5 and only for Journal:
**Astro**, because it renders to plain HTML with no client JavaScript by default, close to the
Go templates, and can be checked by the same crawl. A Next.js front end is not planned;
Sanity's and Strapi's experience is that every extra front end is a second product to keep
alive.

### 7. A demo you can run

**Phase 3: one image per starter**, built from `starters/<name>` by the same Dockerfile with
a build argument:

```sh
docker run --rm -p 8000:8000 ghcr.io/panniercms/journal-demo:0.4
```

It runs `pannier:demo`, a command that migrates an empty SQLite database in a temporary
directory, runs `pannier:seed --users`, and serves. Its sign-in page shows the demo accounts
and their password (`PANNIER_DEMO_PASSWORD`, or a random one printed in the logs). In demo
mode an `Authorization` wrapper (ADR 0016) refuses media uploads, user, role and token
changes, and form notifications go to the log mailer. Nothing survives the container, so
`docker run` again is the reset. Pages are not indexed (`Site.Index` is off outside
production, ADR 0033).

**A hosted public demo is not part of this decision.** It needs hosting, a reset (recreate
the container every hour; `--fresh` would grow the version history forever), and moderation:
whatever a visitor types is public until the next reset. If the owner wants one later, it
runs the demo image with the limits above, behind rate limits, with an "abuse" link, and
resets hourly.

### 8. Maintenance

**CI.** A job per starter, on SQLite and PostgreSQL:

1. Scaffold it with the installer from the checkout (`pannier-new --from ./starters/journal`),
   so CI tests exactly what users get, not the in-repo copy.
2. `go vet`, `go test ./...` (the starter's feature tests) and
   `pannier:generate --go … --check`.
3. `pannier:migrate`, `pannier:seed`, then `pannier:seed` again: the second run writes no new
   version. `--fresh` leaves the same counts.
4. Start the server and crawl every link from `/` and `/el/`: every page answers 200 (or the
   expected 404), no broken internal links or images, every `<img>` has `alt`, the home page is
   under its byte budget, the media licence check passes.
5. From phase 2: Playwright with axe-core (CI only, pinned to versions at least two weeks
   old; needed because no Go tool checks rendered accessibility) runs the accessibility
   rules and takes screenshots at 390 and 1280 pixels in light and dark. Screenshots are
   uploaded as CI artefacts and used for the docs gallery and the installer's `--list`
   page; they do not fail the build, because pixel comparisons are flaky.

`make check` gains `make starters` (steps 1 to 4 on SQLite), so a pull request that breaks a
starter fails locally first.

**Ownership.** The maintainers own Journal and Studio; a pull request that changes Pannier's
public API fixes the starters in the same pull request. Folio, and each Studio preset beyond
the first, needs a named maintainer in `CODEOWNERS` before it is merged. A starter that has
no maintainer, or fails CI on `main` for two releases, is taken out of `--list` and moved to
its own repository, where it still installs by module path.

**How many.** Three starters and three presets is what a small core team can keep healthy:
each costs a little at every breaking release and a review of its content and screenshots
before each release. Breadth beyond that comes from presets (content, not code) and community
starters.

### 9. The reference app stays

`app/` stays the reference application and the official binary (ADR 0002): it exercises
every feature, including awkward ones a starter should not show, and its tests guard them.
It is not one of the starters and is not designed for looks. In phase 2 its Go seeders move
to the seed format, so the format is tested on blocks, groups, Greek and drafts in two
places, and the sample site finally has pictures.

## Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `pannier.Seed`, `Config.Seeds`, `pannier:seed` with `--users`, `--dry-run`, `--fresh`, `--forget`, `--force`; `pannier_seeds`; seed format 1 with kind-aware values, relative dates, `_locales`, `_schedule`, `_history`; `richtext.FromMarkdown`; media with alt and focal points; file clean-up on rollback; the doctor warning; `cmd/pannier-new`; release tags for starters; the Journal starter in English and Greek with ~15 CC0 images; `docs/starters.md`; the CI job | Each value kind resolved, and an unknown handle refused with its file and line; Markdown subset golden tests and refusals; second run writes no versions; an edited record kept; a deleted record not recreated; `--fresh` leaves records the seed did not make; rollback removes written files; production refusal without `--force`; installer output builds with no `replace` and the right module path; Journal's feature tests and crawl on SQLite and PostgreSQL |
| 2 | The Studio starter with a contact form; Playwright, axe-core and screenshots in CI; `app/` seeders on the seed format | Studio's crawl and form submit in both languages; axe rules pass; the reference app's existing tests unchanged |
| 3 | `pannier:demo`, demo images per starter in the release workflow, the demo sign-in note and limits, the docs gallery | Uploads and account changes refused in demo mode; the image starts, seeds and answers `/` |
| 4 | Studio presets (`--preset`), Folio, `--starter <module path>` | Each preset seeds and crawls; a community module path installs from a test proxy |
| 5 | Astro front end for Journal | Its build and crawl against a seeded Journal |

If phase 1 must be smaller, the installer moves to phase 2: Journal then runs from a clone
(`cd starters/journal && make dev`), which covers "try it" but not "start a site from it".

## Alternatives considered

- **Content-only seeds into the sample app** (`pannier:seed --demo blog`). Cheapest for trying
  Pannier, useless for starting a site whose collections differ. Kept as the seed format, used
  by every starter and by `app/`.
- **A GitHub template repository per starter.** One click on GitHub, but no tie to a Pannier
  version, a CI setup per repository, and no way to install without GitHub.
- **Starters embedded in the installer** (not nested modules). One download, but `go:embed`
  cannot include a directory with its own `go.mod`, so the starters could not be built as
  they are in the repository; they would need renamed `go.mod.tmpl` files.
- **`gonew` as the installer.** Same mechanism, but leaves the `replace`, no seeding, and is
  experimental. The installer does what `gonew` does plus three steps.
- **Seeds written in Go** (today's seeders). Compile-checked and typed with generated Go
  types, but long, hard for translators, and every image needs code. The seed run in CI
  catches the same mistakes against the real schema.
- **Seeds as a backup archive** (ADR 0027) restored on install. Exact and fast, but opaque in
  review, tied to one database driver and one Pannier version, and it would overwrite users.
  Useful only inside the demo image, where a fresh seed is fast enough anyway.
- **YAML front matter with Markdown files** (Hugo, Astro). Pleasant to write, but needs a
  YAML dependency; JSON plus Markdown files gets most of the comfort with none.
- **Matching seeded records by a unique field** instead of a table. No new table, but no
  answer for collections without one, or for media.
- **Updatable starters** (Statamic's `updatable`, a theme as a dependency). Fits themes, not
  code people are meant to change.
- **A hosted demo now.** The fastest "try it", but a running cost and moderation work before
  there is a release worth showing.

## Consequences

- Public API added: `pannier.Seed` and `Config.Seeds`, the `pannier:seed` and `pannier:demo`
  commands and their flags, the seed format (version 1) and its seed-only keys,
  `richtext.FromMarkdown` and its subset, `cmd/pannier-new` and its flags, `starter.json`, and
  the `pannier_seeds` table. Each starter's code is not public API; its install command is.
- Release work grows: a nested-module tag per starter, demo images from phase 3, a check of
  each starter's content and screenshots before a release.
- Every breaking change to the public API now also edits two or three starters. That is the
  cost of keeping them honest, and a useful brake on breaking things.
- The repository grows by about 8 MB of images per starter. The images are in the module zip
  of the starter only, not in the main module, so `go get` of Pannier does not download them.
- `pannier_seeds` is a new Pannier table: backups, `pannier:doctor` and the architecture test
  must know it. It holds no personal data.
- The admin is unchanged in phases 1 and 2. The demo sign-in note in phase 3 is the only
  admin change, through `t()`.

## Questions for the owner

1. **A starter is a whole application in `starters/<name>/`, copied into a new directory and
   then owned by the user?** Recommended: yes. Alternatives: content-only seeds for the
   sample app, or a GitHub template repository per starter.
2. **Installed with `go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite
   --starter journal`, with starters tagged as nested modules at each release?**
   Recommended: yes; it needs only Go and uses the checksum database. Alternatives: `gonew`
   with a fix-up step, or a download from GitHub releases.
3. **Demo content as JSON and Markdown files loaded by `pannier:seed` through the local API,
   rather than Go seeders?** Recommended: yes, with a small in-house Markdown reader and no
   new dependency.
4. **A `pannier_seeds` table, so a seed can update untouched records, keep edited ones,
   `--fresh` only its own records and `--forget` them?** Recommended: yes. Alternative: match
   by unique fields, with no reset of media.
5. **Which starters, and in what order?** Recommended: Journal in phase 1, Studio (with the
   contact form) in phase 2 after ADR 0034 phase 1, Folio and Studio presets in phase 4; at
   most three in this repository; Handbook, restaurant and ideas #13 left to community
   starters.
6. **English and Greek in every starter?** Recommended: yes, matching the sample app, with a
   native speaker's review before each release.
7. **Images: public domain and CC0 only, recorded per file and checked in CI; no Unsplash,
   Pexels, CC BY or AI-generated images?** Recommended: yes, and a small commissioned or
   donated CC0 set for Studio.
8. **Plain HTML and one CSS file, no JavaScript, no web fonts, WCAG 2.2 AA and the
   Lighthouse targets above?** Recommended: yes, with your sign-off on each starter's look.
9. **A demo image per starter in phase 3, and no hosted public demo for now?** Recommended:
   yes. If you want a hosted demo, it uses the demo image with uploads and account changes
   off and resets hourly.
10. **Headless: the content model, seed and generated types now; an Astro front end for
    Journal only if users ask?** Recommended: yes. Alternative: Next.js, which more people
    know but which is a heavier second product.
11. **Keep `app/` as the reference app, separate from the starters, and move its seeders to
    the seed format in phase 2?** Recommended: yes.
12. **Where on the roadmap?** Recommended: phase 1 at the end of Milestone 1, as the proof
    that Pannier is usable for a real small site; phases 2 to 4 in Milestone 2, with forms;
    phase 5 under Later.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above: starters are whole apps in
`starters/<name>/`, copied and then owned; the `pannier-new` installer with nested-module tags
(amending ADR 0017's release steps); JSON and Markdown seed files loaded by `pannier:seed` and
tracked in `pannier_seeds`; English and Greek in every starter; public-domain and CC0 images
only; plain HTML and CSS with the stated accessibility and speed targets, each starter's look
signed off by the owner; a demo Docker image, no hosted demo for now; Astro only on request;
`app/` stays separate; phase 1 (seeding, the installer and Journal) at the end of Milestone 1,
phases 2 to 4 in Milestone 2.

## Note, 2026-12-09: the Journal is redesigned in the "Atelier" direction

The owner found the Journal's first look dated and asked for a modern, complete site, since
it is now the local demo (`make dev`). Of three mocked-up directions (Atelier, contemporary
editorial; Marquee, bold magazine; Plaintext, minimal tech blog), the owner chose
**Atelier**: warm paper background, the Journal's rust accent, Literata for headlines with
the system sans for text, a strong grid, drop caps and pull quotes, and a dark mode. Every
mock-up page passed axe (WCAG 2.2 AA) in light and dark at 390 and 1280 px.

It bends two rules of this record, which the owner accepts:

- **One self-hosted web font**: Literata (SIL Open Font License 1.1), Latin and Greek
  subsets, about 53 KB as WOFF2, for headlines only. Without it the layout falls back to the
  system serif.
- **CSS a little over the 15 KB target** (about 16 KB uncompressed, 4 KB gzipped).

The page budget (a 390-px page under 300 KB on a first visit) stays, and images get a
smaller size so high-density phones stay within it. The rebuild adds the pages a real
publication needs: topic, author and authors pages, an archive, search, Contact (with the
form of ADR 0034), a newsletter page, privacy and image credits, in English and Greek.

## Note, 2026-12-09: three themes for the Journal, Bureau by default (replaces the Atelier note)

The owner found the Atelier look still too traditional and pointed at two references for a
2026–27 look: the small-business designs at widgetizer.org/designs and CSSIgniter's Spencer
theme (ideas only, never their code or assets). Three directions were mocked up from them
with the Journal's real content and passed axe (WCAG 2.2 AA) on every page at 390 and 1440
px, light and dark: **Bureau** (split hero, archive-sources strip, stats, numbered topics,
timeline, quote, CTA band), **Studio** (photo hero, newsletter strip, portrait cards, feed
with an author sidebar) and **Signal** (product-site polish: glow hero, bento grid, ⌘K
search button). The mock-ups and their study are kept outside the repository, in
`pannier-design-mockups/` next to it.

The owner chose **Bureau, with Studio's newsletter strip and feed-with-sidebar Articles page**,
and asked for all three as themes of the Journal: a `theme` setting (Bureau by default),
one stylesheet per theme over the same semantic templates, and template variants only
where a theme's layout differs. Each theme is checked by the starter's tests (pages, axe,
page weight). This replaces the Atelier decision above, and bends this record's rules as
the owner accepts:

- **One self-hosted font per theme** (SIL OFL, with Greek): Manrope (Bureau), Geologica
  (Studio), Inter (Signal), about 32–67 KB each, loaded only by the theme in use.
- **CSS per theme above 15 KB** (the mock-ups are about 33 KB each, 8 KB gzipped); shared
  rules go in one base file so a theme adds only its own.
- **The 300 KB budget at 390 px stays**, measured at device pixel ratios 1, 2 and 3 for every
  theme; heroes and card grids load images sized for the layout.

## Note, 2026-12-10: the release script and `pannier-new` without `--from`

Built as section 2 decides, with these choices left open above, for the owner to review:

- **Where the version comes from.** `pannier-new` reads only Go's build information
  (`runtime/debug.ReadBuildInfo`), which `go run …/cmd/pannier-new@vX.Y.Z` and `go install
  …@vX.Y.Z` fill in. There is no linker variable: `pannier-new` is published only through the
  module proxy, and a second source could disagree with the first. Only a release counts: a
  semantic version without build metadata that is not a pseudo-version. A build from a
  checkout (`(devel)`, or since Go 1.24 a pseudo-version such as
  `v0.4.1-0.20261210093000-0123456789ab+dirty`) is refused with a message suggesting `--from
  ./starters/<name>` or `--version`, rather than guessing a release. `--version` itself
  accepts anything the go command does.
- **Fetching.** The Go module proxy, with `go mod download -json`, as section 2 says; not
  git. `GOPROXY`, `GOPRIVATE` and `GOFLAGS` apply as for `go get`.
- **Errors.** Without `--version`, a starter missing from this `pannier-new`'s list is refused
  before any download. A download error is sorted by the go command's message: no
  connection (or `GOPROXY=off`) suggests `--from`; not found says the version is not a
  release or that release has no such starter. Anything else is shown as the go command
  wrote it.
- **Module paths** stay `github.com/panniercms/pannier/starters/<name>`, the path the tag
  prefix needs for the proxy to serve it. The release script refuses a starter whose
  `go.mod` declares another path.
- **The release script** is `scripts/release.sh` (`make release-prepare`, `make release`). It
  never commits or pushes and is tested only in temporary repositories (`scripts/`). See
  the note of the same date on [ADR 0017](0017-versioning-and-releases.md).

Not verified: a fetch from the real proxy.golang.org, which needs the first pushed tags. The
tests use a `file://` proxy holding fake Pannier and starter modules.

The owner accepted the decisions of the note above on 2026-12-10.

## Note, 2026-12-11: Studio, phase 2

The Studio starter is built as section 4 describes, with the owner's three approved
mock-ups kept as three themes of one starter, as the Journal's are: **Warm** (default),
**Bold** and **Calm**. Choices left for the owner to review:

- **Content model.** The blocks are section 4's ten plus `clients` (a "Trusted by" row) and
  `team`, which the mock-ups need. Settings hold contact details and opening hours, and
  the navigation is `pannier.Menus()`, as in the Journal, not the `nav` and footer groups
  section 4 names. The services page is a page built from blocks at `/services`, and each
  service is at `/services/{slug}` in every language (`/el/services/istoselides`). Pages
  are at their path from the root (`/about`), served by the fallback route, since a
  `/{path...}` route would hide `public/`.
- **Pictures.** No photographs: the hero panels, the arch and a service's picture when it
  has none are drawn by the templates in the theme's colours; the gallery and "picture and
  text" blocks use six drawings made for the starter (`seed/art/*.svg`, rendered to JPEG by
  `scripts/studio-art.mjs`, since the media library takes no SVG), recorded as
  `Apache-2.0` own work; the team shows initials. A commissioned CC0 photo set (section 5)
  can replace them later.
- **Fonts and CSS.** As the Journal's note allows: Inter for Warm and Manrope for Bold, the
  files the Journal already ships; Calm uses the system's serif and sans and loads no
  font. Each theme is 24–26 KB of CSS (`base.css` and its own file), above the 15 KB
  target.
- **Colour schemes.** A `scheme` setting (theme default, follow the device, light, dark).
  Bold is dark by default whatever the device prefers; Warm and Calm follow the device.
  Colours are CSS `light-dark()` pairs, which needs a 2024 browser (Chrome 123, Safari
  17.5, Firefox 120); older browsers get no colours from the tokens.
- **The editor role** is a seeded role, `site-editor`, which may read Site settings but not
  change them, and may not manage users or roles.

Checked: every page is axe-clean (WCAG 2.2 AA) in each theme at 390 and 1440 px, light and
dark, and the heaviest page weighs 133 KB at 390 px (`make studio-themes`). Not done yet
in phase 2: Playwright and axe in CI for the starters, and the reference app's seeders on
the seed format.


The owner accepted these choices on 2026-12-11: the same content in every theme, Calm on the system serif, colours with `light-dark()`, and the name Studio for both a Journal theme and this starter.

## Note, 2026-12-14: a third starter, Fernhallow House

ADR 0050 adds a third starter, `fernhallow`: a made-up six-room guesthouse in Devon, in
English, where guests book a room. It follows this record's rules: real photographs that
are CC0 (Wikimedia Commons and StockSnap, which the owner accepts), each recorded with its
source, author, licence and the date checked, at most 1600 px and under 400 KB; one
stylesheet (14 KB) and no web fonts, the system's serif and sans; no JavaScript; every page
under 300 KB at 390 px and device pixel ratios 1, 2 and 3 (the heaviest 192 KB). It has a
light scheme only. It is in the CI matrix, `make starters` and `pannier-new --list`, and
`scripts/fernhallow-check.sh` runs axe and the page weights in a browser, as
`studio-themes.sh` does for Studio.

**Note (2026-12-15): Fernhallow's booking calendar.** The owner asked for a better booking
experience before 0.1. Fernhallow's booking pages now load one small script,
`public/js/booking.js` (no dependency), that turns the two date fields into a two-month
range calendar. It is progressive enhancement: without JavaScript the date fields and the
server-side steps work as before, and the server stays the source of truth. The rule
"no JavaScript by default" still holds for every other starter page.
