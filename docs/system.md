# The System page

**Settings → System** in the admin (`/admin/system`) shows how this installation is set
up and whether it is healthy, so an administrator can answer "why is X like this?"
without reading the code. Nothing on it can be changed: configuration stays in Go code
and in the server's environment.

## Who sees it

Roles with full access (the Administrator role, or any role with **Full access** ticked).
There is no permission subject for it: the page shows how the server is set up, which a
role that edits content does not need, and full access is the simplest rule that says so.
A subject such as `@system` can be added later, as ADR 0035 added `@mail`, if a site needs
to give the page to a narrower role. Others get 403 and do not see it in the sidebar or
the ⌘K palette.

## What it shows

- **Health:** the checks of `pannier:doctor`, run when the page opens (in a request of
  their own, so the page shows at once) and again with **Run checks again**. Problems are
  listed first, each with how to fix it; the checks that passed are behind **Show every
  check**. The port check is left out, since the running server holds the port, and the
  database is named by its driver only. The checks' sentences are the command's, in
  English.
- **Performance:** fields worth an index, from the collection lists this server has run
  since it started ([ADR 0049](adr/0049-index-suggestions.md)). Pannier times each list
  it serves, by the field it sorts by and the fields it filters by with `eq`, `in`, `lt`,
  `lte`, `gt` or `gte`. A field is suggested when at least 20 lists used it, at least half
  of them took 20 ms or longer, its collection has at least 1,000 records, and it has no
  index yet. Each suggestion says what was seen and what to change: add `schema.Indexed`
  to the field ([ADR 0048](adr/0048-field-indexes.md)) and run `pannier:migrate`. The
  counts are kept in memory, so they start again when the server restarts, and each
  server of a site counts its own; `pannier:doctor` cannot show them. Searches, localized
  reads and filters through relations are not counted. A list can be slow for other
  reasons, so check the query plan on the site's database before adding an index.
- **Site:** name, address (`APP_URL`), the site address (`Site.URL`) when set,
  environment, debug mode, whether search engines may index, the admin path, the Pannier,
  Laravel Go and Go versions, the database driver, the session, cache and queue drivers,
  the server's time zone, the content languages and the admin languages.
- **Storage and uploads:** the media disk and where it keeps files, the largest upload,
  the file types accepted, the image sizes, the storage directory and the last backup
  recorded in the audit log ([backups](backups.md)).
- **Mail:** one line on how the site sends email, with a link to the Mail page
  ([mail](mail.md)).
- **AI:** whether AI in the editor is on, with which provider and model, the limits,
  this month's usage per model and per person, what each task sends and whose terms apply
  ([AI in the editor](ai.md)), with a link to the AI settings.

Each value says where it comes from:

| Source | Meaning |
| --- | --- |
| Environment variable `NAME` | The variable is set and its value is the one in effect. |
| Set in code: `pannier.Config.X` or `config.X` | The application's Go code set it, in `pannier.Config` or in the Laravel Go configuration after reading the environment. |
| Default | Nothing sets it. |
| Built into this version | The binary's build: the versions. |
| The server's setting | The operating system, such as the time zone when `TZ` is not set. |
| From the audit log | Something Pannier recorded, such as the last backup. |

## Secrets

The page never shows the application key, passwords, API keys, tokens or the database
URL. Values are chosen one by one (the database is shown as SQLite or PostgreSQL), and
everything, the checks included, then passes through a filter that replaces any value of
`APP_KEY`, `APP_PREVIOUS_KEYS`, the database URLs and their passwords, and any environment
variable whose name says it holds a secret (`KEY`, `SECRET`, `PASSWORD`, `TOKEN`, …) with
`[hidden]`. A test (`tests/system_test.go`) checks the page and its checks for such values.

**Copy diagnostics** puts the page as plain text on the clipboard, for a support request.
It holds what the page shows and nothing more.

## Adding a value

The root package fills the page in (`system.go`); the admin names each value by its ID
(`system.item.<id>` in `admin/src/locales/en.ts`). Add a `SystemItem` with its source and
a message, and the page and the diagnostics show it. A new `pannier:doctor` check
(listed in `doctor.go`) appears on the page by itself; give its group a name with
`system.check.<id>`.
