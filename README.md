<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup-horizontal-light.svg">
    <img src="assets/lockup-horizontal.svg" width="250" alt="Pannier">
  </picture>
</h1>

Pannier is an open-source content and data platform. You define your models in Go,
and Pannier turns them into database tables, a REST API, permissions and an admin
interface, all in one binary.

Everything is free. There is no enterprise edition and there never will be.

> **Status: beta (0.1).** Pannier is built on [Laravel Go](https://go.laravel.com),
> which is itself in beta. While the version starts with 0, a minor release may break the
> public API; read the CHANGELOG before upgrading, and keep backups of production data.

## What works today

- **Models in Go.** Collections of text, rich text, numbers, decimals, dates, selects and
  multi-selects, relations, links, media, JSON, groups and blocks; single documents;
  page trees; conditional fields; tabs, sections and half-width fields in the editor.
  `pannier:migrate` plans every change and refuses to lose data unless you ask.
- **A REST API** under `/api/v1` with filters, expansion, field selection, public read
  for the collections you choose, ETags, an OpenAPI 3.1 document and generated
  TypeScript; a **local API** and generated Go types, so your application reads and
  writes content in its own process and renders its own pages with Laravel Go views.
- **An admin** embedded in the binary: a table per collection, the editor with a
  details rail, ⌘K, history and restore, compare with live, a dashboard people arrange,
  a media library with folders and image variants, light and dark themes, WCAG 2.2 AA
  as the target, in 14 languages ([translations](docs/translating.md) are machine
  drafts awaiting review).
- **Publishing**: drafts, scheduled publishing, releases (sets of changes published
  together), review workflows with approvals, comments, live preview with
  click-to-edit, and an edit bar on the site.
- **Content in several languages**: localized fields with fallback, a language
  switcher and side-by-side compare in the editor, roles limited to some languages,
  and site strings with a translation screen.
- **A site**: routes, search engine tags and JSON-LD, sitemaps, `robots.txt`,
  redirects (automatic when a page moves), menus, forms with submissions, captcha and
  privacy tools.
- **Applications**: data collections such as bookings or orders, history that keeps
  changes only, rules checked in each write (no overlapping bookings), sequences
  (`BK-2026-0042`), repeat-safe creates, record actions (Check in, Mark shipped) and a
  timeline view ([docs/applications.md](docs/applications.md)).
- **People and permissions**: roles you define, own records, field rules, "View as",
  invites and password reset, passkeys, two-step sign-in, API tokens that expire,
  rotate and can be narrowed, service accounts, and tokens for AI agents over MCP.
- **Every change is a version**, with who, when, what and where from, beside an audit
  log, an Activity view, notifications, webhooks and email with a log and alerts.
- **Operations**: `pannier:doctor`, a System page, backups and restores, SQLite by
  default and PostgreSQL, both in CI.
- **Three starter sites** to copy: the Journal (a magazine), Studio (a small studio's
  site) and Fernhallow House (a guesthouse where guests book a room).

## Quick start

**To start a site of your own**, install a starter: a whole site with collections,
templates and demo content in English, which you then change to suit you. You
need only [Go 1.27](https://go.dev/dl/).

```sh
go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite
cd mysite && make dev
```

`pannier-new` downloads the starter from the Go module proxy at its own version (`@latest`,
or `@v0.1.0` for that release), gives the copy your module path (`--module
example.com/mysite`) and writes `.env`. `--list` shows the starters: `studio` (a small business, the default), `journal` (a magazine) and
`fernhallow` (a guesthouse where guests book a room). In a Pannier checkout,
`go run ./cmd/pannier-new --from ./starters/journal mysite` installs from the checkout instead.
See [docs/starters.md](docs/starters.md) for the starters, the installer and seeding demo
content. If port 8000 is taken, set `SERVER_PORT` in `.env` to another port, and
`APP_URL` to match, since links, feeds and sitemaps use it.

**To work on Pannier itself**, run the demo site in this repository, the Journal starter. You need
[Go 1.27](https://go.dev/dl/) and [Node.js 24](https://nodejs.org/). Docker is optional.

```sh
make dev
```

That builds the admin, creates `starters/journal/.env` with a new key, creates the SQLite
database in `starters/journal/storage`, adds the Journal's content and starts it on
<http://localhost:8000>. The tests use a smaller reference app in `app/`
(`make dev-reference` runs it).
The seeding step prints the email and a random password for a development admin, once.
Sign in at <http://localhost:8000/admin/>.

Without make, run the same steps yourself:

```sh
cd admin && npm ci && npm run build && cd ..
cd starters/journal
cp .env.example .env
go run . key:generate      # fills in APP_KEY
go run . migrate
go run . pannier:migrate -n # Pannier's own tables, then the collections' tables
go run . db:seed           # the Journal's content (local only)
go run .                   # serves http://localhost:8000
```

Run `make help` for every target.

If something does not start or behave, run `go run . pannier:doctor` in the site's directory
(`starters/journal`, `app/`, or your own). It checks
the configuration, the database, the migrations, the directories and the port, prints a
fix for each problem, and exits non-zero when a check fails (`--json` for scripts). It
changes nothing. Paste its output in bug reports.

### Back up and restore

```sh
go run . pannier:backup                      # storage/backups/pannier-backup-<time>.tar.gz
go run . pannier:backup --disk backups --keep 14
go run . pannier:restore storage/backups/pannier-backup-20261208T101500Z.tar.gz
```

`pannier:backup` copies the database and the media files into one archive while Pannier
runs (SQLite with `VACUUM INTO`, PostgreSQL with `pg_dump`). `pannier:restore` checks the
archive, refuses a newer backup or a running server, and never migrates by itself. See
[docs/backups.md](docs/backups.md), which also covers Litestream.

### Use the API

Create a token for a user, then send it as a bearer token (here in the demo site, while
`make dev` serves it):

```sh
cd starters/journal
go run . pannier:token admin@example.com --role editor
curl -H "Authorization: Bearer pannier_1_…" http://localhost:8000/api/v1/articles
```

To let a website read without a token, give the built-in Public role read access to
the collections it shows. Nothing is public until you do, guests never write, and
`schema.Private` keeps a field (such as an author's email) out of public responses.
Guest responses carry ETags and may be cached by a CDN. See [docs/api.md](docs/api.md).

```sh
go run . pannier:role public --allow articles=read
curl http://localhost:8000/api/v1/articles
```

The OpenAPI document is at <http://localhost:8000/api/v1/openapi.json>.
`go run . pannier:generate` writes it, and the TypeScript types, to `generated/`.

Lists take filters, and lists and single records can expand relations and media and
return only some fields:
`/api/v1/articles?filter[tags.name]=Machines&expand=author,cover&fields=title,author.name`.
See [docs/api.md](docs/api.md#filtering-expanding-and-choosing-fields).

### With Docker

```sh
docker compose up
```

Compose runs Pannier with PostgreSQL on <http://localhost:8000>. There is no default
password: open <http://localhost:8000/admin/>, and while no account exists the server
prints a one-time setup link (valid 30 minutes) that creates the first admin.

```sh
docker compose logs pannier | grep setup
```

`docker compose up -d db` starts only PostgreSQL, for running the tests against it
(`make test-postgres`). The repository also has a dev container for VS Code and
GitHub Codespaces.

## Start an application of your own

The reference app in [`app/`](app) is a complete example; copy it, or start from
this file. Pannier is a Laravel Go package: list it in `laravel.Options.Packages`.

```go
// main.go
package main

import (
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/schema"
)

var articles = &schema.Collection{
	Name:   "articles",
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.Slug("slug", "title", schema.Unique),
		schema.LongText("body"),
	},
}

func main() {
	laravel.Run(laravel.Options{
		Packages: []laravel.Package{pannier.MustNew(pannier.Config{
			Collections: []*schema.Collection{articles},
		})},
		Drivers: []db.Driver{sqlite.Driver, postgres.Driver},
		// Add Routes and Views for pages of your own; see "Render your own pages".
	})
}
```

```sh
go mod init example.com/site
go get github.com/panniercms/pannier@latest
# Before Pannier's first release is tagged, clone this repository next to your
# application instead and point the module path at it:
#   go mod edit -require=github.com/panniercms/pannier@v0.0.0 -replace=github.com/panniercms/pannier=../pannier
go get go.laravel.com@v0.5.0 && go mod tidy
go run . key:generate          # writes .env with APP_KEY
```

Then add to `.env` what the reference app's `bootstrap` and
[`app/.env.example`](app/.env.example) set for you: `DATABASE_URL`
(`sqlite:storage/pannier.sqlite`, and create the `storage` directory), `APP_ENV=local`
while you develop, `APP_CIPHER=aes-256-gcm`
([why](docs/security/cryptography.md)), and `MAIL_MAILER=pannier` so email is set up in
the admin's Mail tool rather than written to the log ([docs/mail.md](docs/mail.md)).
`SERVER_PORT` (8000 by default) and `APP_URL` say where it is served.
`go run . pannier:migrate` creates the tables, `go run . pannier:user you@example.com` the
first admin (its password is printed once), `go run .` serves the admin at
<http://localhost:8000/admin/>, and `go run . pannier:doctor` says what is still missing.

## Define your own collections

Collections live in [`app/content/content.go`](app/content/content.go):

```go
var Articles = &schema.Collection{
	Name:     "articles",
	Singular: "Article",
	Drafts:   true, // saves stay off the site until published
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.Slug("slug", "title", schema.Unique),
		schema.LongText("body"),
		schema.Select("format", []string{"news", "feature", "review"}, schema.Default("news")),
		schema.Relation("author", "authors"),
	},
}
```

The field kinds are:

| Constructor | Holds | API value |
| --- | --- | --- |
| `schema.Text`, `schema.LongText` | A line, or paragraphs, of text | `"…"` |
| `schema.RichText` | Formatted text: headings, lists, links ([format](docs/rich-text.md)) | `{"type": "doc", …}` |
| `schema.Slug` | A URL-safe name, made from another field when empty | `"hello-world"` |
| `schema.Select` | One of a fixed list of values | `"news"` |
| `schema.Select(…, schema.Many)` | Some of a fixed list of values, in the list's order (a multi-select) | `["news", "jobs"]` |
| `schema.Boolean` | True or false | `true` |
| `schema.Integer` | A whole number | `42` |
| `schema.Decimal` | An exact number with fixed places, such as a price | `"19.90"` |
| `schema.Date` | A calendar date | `"2026-03-01"` |
| `schema.DateTime` | An instant, sent in UTC | `"2026-03-01T07:30:00Z"` |
| `schema.Relation` | The ID of a record in another collection | `"0192…"` |
| `schema.Relations` | IDs of records in another collection, in order (many-to-many) | `["0192…", "0193…"]` |
| `schema.JSON` | Any JSON value: an object, array, number, string or boolean | `{"theme": "dark"}` |
| `schema.Email` | An email address (no display name), case kept | `"ada@example.com"` |
| `schema.URL` | A full web address starting with `http://` or `https://` | `"https://example.com"` |
| `schema.Color` | A colour, stored as lower-case `#rrggbb` (`#RGB` is accepted) | `"#1a2b3c"` |
| `schema.Media` | The ID of a file in the media library ([media](docs/media.md)) | `"0192…"` |
| `schema.Group` | A list of items with the same sub-fields, such as FAQ entries | `[{"_key": "…", "question": "…"}]` |
| `schema.Blocks` | A list of items that each take one of several shapes (`schema.Block`) | `[{"_key": "…", "_type": "hero", …}]` |

Files live in one media library, on a Laravel Go storage disk (`public` by default).
Editors upload and describe them on the admin's Media page; the API serves them at
`/api/v1/media`. See [docs/media.md](docs/media.md).

A `schema.Relations` field keeps its links in a table of its own,
`<collection>__<field>`, which `pannier:migrate` creates. A record that others link
to cannot be deleted until the links are removed. A multi-select keeps its values the
same way, so `filter[topics][any]=news` uses an index on both databases
([ADR 0041](docs/adr/0041-editor-rules.md)).

Pannier indexes what its own lists use: creation and edit times, unique fields,
relations and media. Mark a field your site filters or sorts by with `schema.Indexed`,
such as `schema.DateTime("date", schema.Indexed)`, and `pannier:migrate` adds an index on
it. Index only fields your queries use: each index takes disk space and work on every
write ([ADR 0048](docs/adr/0048-field-indexes.md)).

### Single documents

Some content exists once: site settings, the home page. Mark the collection
`Single: true` and it holds at most one record:

```go
var Settings = &schema.Collection{
	Name:   "settings",
	Label:  "Site settings",
	Single: true,
	Fields: []*schema.Field{
		schema.Text("site_name", schema.Required),
		schema.Media("logo", schema.Accept("image/*")),
		schema.Color("brand_colour"),
	},
}
```

It is an ordinary collection otherwise: same table, API, history and permissions, and
relations may point at it. Creating a second record is refused. The admin opens the
record straight away (or the form that creates it) instead of a list. See
[docs/api.md](docs/api.md#single-documents).

### Drafts

Mark a collection `Drafts: true` and saves stay off the site until they are published.
Reads return the published copy; `?draft=true` with a token that may preview returns
the working copy. Publishing can be scheduled, which needs Laravel Go's scheduler
running (`go run . schedule:work`). In the admin, each record shows Draft, Published or
Changed; the editor saves (⌘S) or publishes (⌘⇧↵), offers to publish the unpublished
records it links to, and schedules. See
[docs/api.md](docs/api.md#drafts-and-publishing).

### Groups and blocks

Repeatable content inside a record, such as the sections of a page or the questions of
an FAQ, is a group (items with the same sub-fields) or a blocks field (items that each
take one of several block types):

```go
var Hero = &schema.Block{Name: "hero", Fields: []*schema.Field{
	schema.Text("heading", schema.Required),
	schema.Media("image", schema.Accept("image/*")),
}}

var Pages = &schema.Collection{
	Name: "pages",
	Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Blocks("sections", []*schema.Block{Hero, Quote}, schema.MaxItems(50)),
		schema.Group("faq", []*schema.Field{
			schema.Text("question", schema.Required),
			schema.RichText("answer"),
		}),
	},
}
```

Each item has a `_key` that Pannier keeps across saves, and a block a `_type`. Relations
and media inside items are checked, expanded (`?expand=sections.image`) and protected
from deletion like top-level ones; errors point at the item (`sections.0.heading`).
Renaming a sub-field or block type with `RenamedFrom` rewrites the stored items. See
[docs/api.md](docs/api.md#groups-and-blocks). The sample app's `pages` collection, in
[`app/content/content.go`](app/content/content.go), is a working example: hero, text,
gallery and featured-articles blocks, and an FAQ.

In the admin, each item is a card that folds to one line (the block type and its first
text), with buttons to move, duplicate and remove it; removing offers Undo. Sub-fields
use the same inputs as top-level fields, so rich text, media and relations work inside
items. Errors show under the sub-field they are about, and the unsaved-change marks show
which items and sub-fields changed.

### Laying out the editor

These field options arrange the admin's editor and change nothing else (storage, the
API and the generated types stay the same):

| Option | Effect |
| --- | --- |
| `schema.Section("Pricing")` | Puts the field in a card with that title; fields with the same section share it. Fields without one share the first, untitled card. |
| `schema.Sidebar` | Draws the field in the right column beside the editor, for fields that organise a record (tags, author, date). On narrow screens it goes at the end of the form. |
| `schema.Collapsed` | While empty, the field is a small "+ Label" button under its card; a click opens it. Not for required fields. |
| `schema.PageLayout` | On the blocks field that is a page's main content: its records open in Preview, with an outline of the blocks or one block's fields beside the live preview ([docs/preview.md](docs/preview.md#preview-for-a-page-the-outline)). |

The sample app's articles use the first three, and its pages the last. See
[docs/admin-layout.md](docs/admin-layout.md).

After a change, `go run . pannier:migrate --dry-run` shows the plan and
`go run . pannier:migrate` applies it. To rename a field without losing its data,
give the new field `schema.RenamedFrom("old_name")`.

Your application's own migrations still run with Laravel Go's `migrate`, which also
creates Pannier's tables. Use whichever fits; running both is safe.

## Roles

Pannier starts with three roles: Administrator (everything), Editor (create, edit and
delete content) and Viewer (read). Change them, or add your own, under **Roles** in the
admin, or from the command line:

```sh
go run . pannier:role author --label Author \
  --allow articles=read,create,update --allow authors=read
go run . pannier:user mary@example.com --role author
```

Nobody can give or change a role that allows more than their own, and an API token
never does more than its user. See [ADR 0015](docs/adr/0015-roles-are-data.md).

## Render your own pages

Pannier is headless (a front end in any language reads `/api/v1`) and can also be the
content layer of a monolith: the application reads content in its own process and
renders it with Laravel Go views, in the same binary as the admin.

```go
func Show(r *web.Request) *web.Response {
	article, err := pannier.From(r).Site().Collection("articles").
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover").
		First(r)
	if err != nil {
		return web.Fail(err) // 404 for an unknown or unpublished slug
	}
	return web.View("articles.show", article)
}
```

```html
<h1>{{.title}}</h1>
{{with .cover}}<img src="{{variant . "card"}}" srcset="{{srcset . "card" "card_2x"}}" alt="{{.alt}}">{{end}}
<div class="prose">{{richtext .body}}</div>
```

The handler gets a route, and the views are embedded in the binary; in `main.go`:

```go
//go:embed views
var files embed.FS // views/articles/show.html is the view "articles.show"

views, _ := fs.Sub(files, "views")
laravel.Run(laravel.Options{
	// Packages and Drivers as above
	Routes: laravel.Routes{Web: func(route *routing.Router, cfg *config.Config) {
		route.Get("/articles/{slug}", Show).Name("articles.show")
	}},
	Views: views,
})
```

Every read names who is acting: `Site()` (published content, whatever the Public role
allows; cannot write or read drafts), `Public()`, `Viewer(r)` (the editor signed in to
the admin, for previews), `As(principal)` or `System(name)`. Queries take the REST API's
filters, expansion and fields and give the same errors. The reference app's `/articles`
and `/pages/about` are built this way. See [docs/local-api.md](docs/local-api.md).

## Extend it

Pannier is a library: your application imports it and adds behaviour through
`pannier.Config`, so you keep upgrading with `go get`.

```go
pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	Hooks: []pannier.Hook{{
		Name:       "publish-rules", // in logs, errors and pannier:doctor
		Collection: "articles",
		// Runs in the write's transaction, after validation.
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			if e.Op == version.Published && e.Values["body"] == nil {
				return store.Invalid("body", "Write something before publishing.")
			}
			return nil
		},
		// Runs after the outermost commit: cache purges, notifications.
		AfterWrite: func(ctx context.Context, e store.Event) { purgeCache(e.Record["slug"]) },
	}},
	// Add rules in code; the roles decide everything else.
	Authorization: func(roles access.Authorizer) access.Authorizer {
		return access.AuthorizerFunc(func(ctx context.Context, p access.Principal, a access.Action, subject string) access.Decision {
			if subject == "settings" && p.Kind == access.Token {
				return access.Decision{Reason: "Settings cannot be changed with a token."}
			}
			return roles.Decide(ctx, p, a, subject)
		})
	},
})
```

Hooks, their order and transactions, and the events you can listen to are in
[docs/hooks.md](docs/hooks.md). See [ADR 0016](docs/adr/0016-extension-points.md) for
what is planned next (custom field kinds, admin extensions) and
[ADR 0017](docs/adr/0017-versioning-and-releases.md) for how releases and breaking
changes work.

## Learn more

The project:

- [ARCHITECTURE.md](ARCHITECTURE.md): how the code is organised and why.
- [docs/adr](docs/adr): one short record per design decision.
- [CHANGELOG.md](CHANGELOG.md): what each release contains, and what to change when you upgrade.
- [ROADMAP.md](ROADMAP.md) and [docs/ideas.md](docs/ideas.md): what comes next.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/first-issues.md](docs/first-issues.md): how to help.
- [AGENTS.md](AGENTS.md): checks, rules and where progress is recorded, for people and coding agents.

Building a site or an application:

- [docs/starters.md](docs/starters.md): the three starter sites, `pannier-new`, and seeding demo content with `pannier:seed`.
- [docs/upgrading.md](docs/upgrading.md): moving a site to a newer Pannier, what an upgrade changes and never touches, and rolling back.
- [docs/api.md](docs/api.md): the REST API: public read, filters, expansion, fields, drafts, groups and blocks.
- [docs/local-api.md](docs/local-api.md): reading and writing content in your own process, generated Go types, and rendering with views.
- [docs/hooks.md](docs/hooks.md): hooks around writes, and the events to listen to.
- [docs/applications.md](docs/applications.md): data collections, history that keeps changes only, rules, sequences, repeat-safe creates, record actions and the timeline view.
- [docs/calendar-sync.md](docs/calendar-sync.md): a timeline's iCal feeds, and calendars its lanes import to block dates.
- [docs/rich-text.md](docs/rich-text.md), [docs/media.md](docs/media.md), [docs/links.md](docs/links.md), [docs/trees.md](docs/trees.md), [docs/rules.md](docs/rules.md): rich text, the media library, link fields, page trees and conditional fields.
- [docs/localisation.md](docs/localisation.md): content in several languages.
- [docs/seo.md](docs/seo.md), [docs/menus.md](docs/menus.md), [docs/strings.md](docs/strings.md), [docs/forms.md](docs/forms.md): search engines and redirects, menus, site strings, and forms with their submissions.
- [docs/preview.md](docs/preview.md): live preview, Preview and Focus, click-to-edit and the edit bar.

The admin and teams:

- [docs/admin-layout.md](docs/admin-layout.md): the navigation, the collections table, and laying out the editor.
- [docs/dashboard.md](docs/dashboard.md), [docs/duplicating.md](docs/duplicating.md), [docs/comments.md](docs/comments.md), [docs/workflows.md](docs/workflows.md), [docs/releases.md](docs/releases.md), [docs/notifications.md](docs/notifications.md): the dashboard, duplicating, comments, review workflows, releases and notifications.
- [docs/permissions.md](docs/permissions.md): own records, field rules, rules of your own and "View as".
- [docs/translating.md](docs/translating.md): the admin's languages and how to translate it.
- [docs/accessibility.md](docs/accessibility.md): the admin's WCAG 2.2 AA target, how it is checked, and the known gaps.

Running it:

- [docs/system.md](docs/system.md): the System page and index suggestions.
- [docs/backups.md](docs/backups.md): backups, restores and Litestream.
- [docs/audit.md](docs/audit.md): the audit log, the Activity view, export and retention.
- [docs/mail.md](docs/mail.md): setting up email, the email log, the backup connection and alerts.
- [docs/webhooks.md](docs/webhooks.md): webhooks, in the admin or declared in code.
- [docs/background.md](docs/background.md): jobs, schedules and workflows, running the worker and the scheduler, and the Jobs tool.
- [docs/payments.md](docs/payments.md): one-off payments for records and full refunds through your provider (`pannier/payments`), what an adapter must do, and mail sent once to whom it is meant.
- [docs/agents.md](docs/agents.md): tools for AI agents over MCP.

Security:

- [docs/security/accounts.md](docs/security/accounts.md): tokens, sign-in limits, sessions, invites and password reset.
- [docs/security/passkeys.md](docs/security/passkeys.md) and [docs/security/two-step-sign-in.md](docs/security/two-step-sign-in.md): passkeys and authenticator apps.
- [docs/security/cryptography.md](docs/security/cryptography.md): how Pannier uses cryptography.
- [docs/security/csp.md](docs/security/csp.md) and [docs/security/preview.md](docs/security/preview.md): the admin's Content-Security-Policy, and the live preview.
- [docs/security/forms.md](docs/security/forms.md) and [docs/security/webhooks.md](docs/security/webhooks.md): public writes, and data that leaves the site.

## Licence

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
