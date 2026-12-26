<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup-horizontal-light.svg">
    <img src="assets/lockup-horizontal.svg" width="250" alt="Pannier">
  </picture>
</h1>

**An open-source CMS for sites, data and applications, in one Go binary.**

You describe your content in Go. Pannier gives you the database tables, a REST API,
permissions, and an admin your editors will like, and renders your site too if you want it
to. It is built on [Laravel Go](https://go.laravel.com). Everything is free: there is no
enterprise edition, and there never will be.

**[Try the live demo](https://demo.panniercms.com/demo)**, a guesthouse whose admin is open to
anyone and starts afresh every hour, or read the guides on
[panniercms.com](https://panniercms.com).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/timeline-dark.webp">
  <img src="docs/images/timeline-light.webp" alt="The admin's timeline of a guesthouse's bookings: a row for each room, a bar for each stay, and dates blocked by an imported calendar.">
</picture>

## From this

```go
var Rooms = &schema.Collection{
	Name:   "rooms",
	Drafts: true, // saves stay off the site until published
	Fields: []*schema.Field{
		schema.Text("name", schema.Required),
		schema.Slug("slug", "name", schema.Unique),
		schema.RichText("description", schema.Localized),
		schema.Decimal("nightly_rate", 2),
		schema.Media("photo", schema.Accept("image/*")),
	},
}
```

**to this:** an editor with drafts, history, comments and preview,

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/editor-dark.webp">
  <img src="docs/images/editor-light.webp" alt="The admin's editor open on a room: its fields, rich text, and a panel with details, history and comments.">
</picture>

an API (`GET /api/v1/rooms?filter[nightly_rate][lt]=150&expand=photo`) with an OpenAPI
document and TypeScript types, and pages of your own, from the same binary:

<img src="docs/images/site.webp" alt="The home page of Fernhallow House, the guesthouse starter, where guests book a room.">

## Run it yourself

**To look around**, with Docker and nothing else:

```sh
docker run --rm -p 8000:8000 ghcr.io/panniercms/pannier
```

That is a small demo site; the terminal prints where its admin is, with an email and password.
It is gone when you stop it.

**To make a site**, you need [Go 1.27](https://go.dev/dl/) and `make`, which macOS and Linux have.

```sh
go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite
cd mysite && make dev
```

Open <http://localhost:8000/admin/>: the terminal prints the email and password of your first
admin. `--starter` chooses which site you begin from:

| Starter | What it is |
| --- | --- |
| `studio` (the default) | A small business: services, a team, a contact form |
| `journal` | A magazine: articles, topics, authors, feeds, three designs |
| `fernhallow` | The guesthouse above, where guests book a room, with a deposit (through a pretend payment provider until you connect yours) |

If port 8000 is taken, set `SERVER_PORT` and `APP_URL` in `.env`. If something does not
start, `go run . pannier:doctor` names the problem and the fix. New to Go? Follow
[Your first site in 15 minutes](docs/first-site.md). More in
[docs/starters.md](docs/starters.md), or put Pannier in [an application of your
own](docs/application.md).

## What you get

- **Content the way editors work.** Rich text, blocks, groups, relations, page trees,
  conditional fields; drafts, scheduled publishing, releases that go out together, review
  workflows, comments, and a live preview you can click to edit.
- **Every change is a version**: who, when, what, and one click to restore it, beside an audit
  log and an Activity view.
- **Several languages, all the way down**: fields, addresses, menus, emails, dates and alt
  text, with fallbacks. The admin itself speaks 14.
- **Applications, not only pages.** Bookings that cannot overlap, numbered orders, record
  actions, a timeline, calendars synced with booking sites, jobs, and payments through your
  provider.
- **The parts a site always needs**: search engine tags, sitemaps, redirects and the pages
  people did not find, menus, forms with file uploads and spam protection, email with a log.
- **People and permissions**: roles you define, down to one's own records and single fields;
  passkeys, two-step sign-in, tokens that expire, and tools for AI agents over MCP.
- **AI in the editor, if you turn it on**, with your own key: translate, write alt text,
  shorten, rewrite. Nothing is saved until a person says so.
- **Easy to run**: one binary, SQLite or PostgreSQL, backups and restores, webhooks, and
  migrations that refuse to lose data unless you ask.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/media-dark.webp">
  <img src="docs/images/media-light.webp" alt="The media library: folders beside a grid of photographs, with search and filters.">
</picture>

## Where it stands

**Pannier is in beta (0.7), and so is Laravel Go.** Until 1.0 a minor release may change the
public API. Each one says what to change in the [CHANGELOG](CHANGELOG.md), and
[docs/upgrading.md](docs/upgrading.md) takes you through it. Every change runs the tests on
SQLite and PostgreSQL. Keep backups of anything you care about (`pannier:backup`).

What comes next is in the [ROADMAP](ROADMAP.md).

## Use the API

Create a token for a user, then send it as a bearer token (in your site's directory, while
`make dev` runs):

```sh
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

## With Docker

In a checkout of this repository:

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

## Learn more

The project:

- [ARCHITECTURE.md](ARCHITECTURE.md): how the code is organised and why.
- [docs/adr](docs/adr): one short record per design decision.
- [CHANGELOG.md](CHANGELOG.md): what each release contains, and what to change when you upgrade.
- [ROADMAP.md](ROADMAP.md) and [docs/ideas.md](docs/ideas.md): what comes next.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/first-issues.md](docs/first-issues.md): how to help.
- [AGENTS.md](AGENTS.md): checks, rules and where progress is recorded, for people and coding agents.

Building a site or an application:

- [docs/first-site.md](docs/first-site.md): your first site in 15 minutes, for someone who has never written Go.
- [docs/collections.md](docs/collections.md): your content in Go: field kinds, drafts, single documents, blocks, laying out the editor, and roles.
- [docs/application.md](docs/application.md): Pannier in an application of your own, rendering pages, and extending it.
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
- [docs/ai.md](docs/ai.md): AI in the editor, with your own key: translations, alt text, shorter and clearer text.
- [docs/permissions.md](docs/permissions.md): own records, field rules, rules of your own and "View as".
- [docs/translating.md](docs/translating.md): the admin's languages and how to translate it.
- [docs/accessibility.md](docs/accessibility.md): the admin's WCAG 2.2 AA target, how it is checked, and the known gaps.

Running it:

- [docs/deploy.md](docs/deploy.md): putting a site online with its own container image, on a host or a server of your own.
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
