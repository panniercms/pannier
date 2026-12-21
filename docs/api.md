# The REST API

Pannier serves every collection under `/api/v1`, with an OpenAPI 3.1 document at
`/api/v1/openapi.json`. The design is in [ADR 0009](adr/0009-rest-api.md) and
[ADR 0023](adr/0023-delivery-api.md).

Each record's fields come in a fixed order: `id`, `_version`, the timestamps and
authors, the keys drafts and locales add, then the fields as the collection declares
them. Items of groups and blocks start with `_key` and `_type`, and an expanded record
follows its own collection's order.

### System keys

Every key Pannier adds to a record starts with `_`, except `id`. A model's field names
start with a letter, so a field can never collide with a system key, and a reader can
tell the two apart at a glance ([ADR 0023](adr/0023-delivery-api.md)).

| Key | On | Holds |
| --- | --- | --- |
| `id` | every record | The record's UUID. |
| `_version` | every record | Counts the record's changes from 1. Send it back with an update (or a publish) to be refused when someone saved since. |
| `_created_at`, `_updated_at` | every record | When it was created and last changed, in UTC. |
| `_created_by`, `_updated_by` | every record, not for visitors | Who created and last changed it: `user:<id>`, `token:<id>` or `system`. Left out where [private fields](#private-fields) are: for guests, and where a caller reads the collection only through the Public role. |
| `_owner` | every record, not for visitors | The user who owns it, `user:<id>`, or `null` for nobody ([own records](#own-records)). A record made through a token is owned by the token's user. Left out like `_created_by`. |
| `_published_at` | published copies; working copies of a collection with drafts | When the record was last published. |
| `_first_published_at` | published copies; working copies of a collection with drafts | When the record was first published. A later publish does not change it, and it stays after an unpublish; `null` on a working copy never published. |
| `_status`, `_published_version`, `_schedule` | working copies of a collection with drafts | What they say about publishing; see [Drafts and publishing](#drafts-and-publishing). |
| `_locale`, `_locales`, `_fallback` | records of a collection with localized fields | The locale read, the locales the record has, and the fields that fell back, with `"default"` for a site string that reads as its default from Go; see [localisation.md](localisation.md) and [strings.md](strings.md). |
| `_url` | records of a collection with a route in `Config.Site`, expanded ones too | The record's absolute URL on the site, in the locale read; see [seo.md](seo.md). |
| `_path`, `_breadcrumbs` | records of a tree collection (`Tree: true`) | The page's path in its tree (`/about/team`) in the copy and locale read, and the pages above it with the page itself, root first (`[{"id", "title", "url"}]`); `null` when the page has none there. See [trees.md](trees.md). |
| `_seo` | a single record of a collection with `SEO`; lists only with `fields=_seo` | The resolved title, description, share image, canonical URL, robots, alternates, Open Graph and Twitter values, and the structured data (`jsonld`); see [seo.md](seo.md). |
| `_menu` | a single record of the menus collection; lists only with `fields=_menu` | The menu as the reader should see it: entries whose link does not resolve for the reader left out with the entries under them; see [menus.md](menus.md). |
| `_key`, `_type` | items of group and blocks fields | The item's identity and block type. |

Input may send `_version` (to an update or publish) and `_publish`; the other system keys
are managed by Pannier and refused. A media item has the same `id`, `_version`,
`_created_at`, `_updated_at`, `_created_by` and `_updated_by` beside its own fields.
The database columns keep their names (`version`, `created_at`, …), and so do version
snapshots as stored; the API shows both with these keys.

## Public read

A website can read the API without a token. A request without an `Authorization`
header is a **guest**, and the built-in **Public** role decides what a guest may read.
Pannier creates that role with no permissions, so nothing is public until you say so.

Make a collection public under **Roles → Public** in the admin, or from the command
line:

```sh
go run . pannier:role public --allow articles=read --allow tags=read --allow @media=read
curl http://localhost:8000/api/v1/articles
```

### What the Public role may hold

- **Only `read`.** Guests list and show records (`GET /{collection}`,
  `GET /{collection}/{id}`) and, with `@media`, the media library (`GET /media`,
  `GET /media/{id}`). They never create, edit or delete: those routes answer 401
  without a token, and the store refuses a guest's write even if an application's own
  authorizer would allow it.
- **Collections one by one.** The Public role cannot use "Every collection" (`*`), so
  a collection added later is never public by accident. It cannot see users or roles.
- **Nobody is given it.** Users and tokens cannot have the Public role, and it cannot
  be deleted or renamed. To make nothing public, take its permissions away.

The admin shows the Public role in the permission matrix with only the Read column
open, and says why on each locked box.

### Tokens see at least as much

A request with a token may do what the token's role allows **or** what the Public role
allows. Adding a token to a front end never hides content. A 403 names the role that
decided: "The Public role may not read authors." for a guest, the token's own role
otherwise.

A wrong, revoked or malformed token is always a **401**, never a silent fall back to
guest, and so is a token whose user was deleted. Earlier versions (`?version=`, `?at=`,
`/versions`) need a token, and so does the activity log (`/audit`, `/audit/export`; see
[audit.md](audit.md)).

A token never does more than its user's role **as it is now**. If the user is given a
role that no longer covers the token's role (an Editor token after its user became a
Viewer, or after the user's role lost permissions), every request with the token is a
**403** that says so; create a new token. Giving the user back the role makes the token
work again. See [docs/security/accounts.md](security/accounts.md).

### Token expiry, permissions, rotation and service accounts

Tokens are made on the admin's Account page (or, for a service account, on its Users
page) and with `pannier:token` (ADR 0031, phase 2):

- **Expiry.** A token works for 30, 90 or 365 days, or never; 90 unless you choose.
  After that every request is a **401** that says when: `{"message": "This token expired
  on 2027-03-09 14:00 UTC. Rotate it for a new secret, or create a new token."}`. Tokens
  made before expiry existed never expire. The owner is told in the admin seven days
  before, and again when it has expired ([notifications.md](notifications.md)).
- **Permissions.** A token may be narrowed below its role, in the role matrix's shape
  (`articles: read`, `*: read`). It may then do only what its role, its permissions and
  its user all allow; anything else is a **403** such as "The token Deploy may not create
  articles: its permissions leave it out." A read the Public role allows still works.
  Permissions never add to a role: one the role does not grant is refused when the token
  is made.
- **Rotation.** Rotating gives a token a new secret with the same name, role,
  permissions and limit, and starts its lifetime again. The old secret keeps working for a
  grace period, 24 hours unless you choose (none, 1 hour, 24 hours or 7 days in the admin;
  `--grace` with the command), so programs can switch without an outage.
- **Agent tokens.** A token of the kind "Agent token" (`pannier:token --agent`) is for an
  AI agent and works only at the MCP endpoint and with `pannier:mcp`
  ([agents.md](agents.md)). At `/api/v1` it is a **403**: "The token … is an agent token.
  It works only at the MCP endpoint and with pannier:mcp; use an API token for the REST
  API."
- **Service accounts.** A user of kind `service` cannot sign in and has no password; it
  exists to own tokens, so a deploy script keeps working when the person who set it up
  leaves. Its tokens follow the same rules as anyone's.

```sh
go run . pannier:token ada@example.com --name "Site build" --expires 30 --allow articles=read --allow pages=read
go run . pannier:token <token-id> --rotate --grace 1h
go run . pannier:user deploy@example.com --service --name "Deploy bot" --role editor
```

### Private fields

`schema.Private` keeps a field out of public responses, such as an author's email
address:

```go
schema.Email("email", schema.Unique, schema.Private)
```

The rule: a private field is left out of every response whose read permission comes
**only from the Public role**. That is every response to a guest, and any response to
a token or user whose own role cannot read the collection (they read it through
Public). Such callers cannot sort by a private field either: they get the same 422 as
for a field that does not exist. Anyone whose own role reads the collection sees the
field as usual, in records and in version snapshots.

Who made a record follows the same rule: `_created_by` and `_updated_by` are left out
for the same callers, in records, expanded records, media items and snapshots, and they
cannot sort, filter or choose by them. Signed-in users and tokens whose own role reads
the collection get them.

The OpenAPI document marks a private field in its description and leaves it out of
`required`; the TypeScript type makes it optional (`email?: string | null`). The
admin shows a small "Private" hint next to its label.

### Field rules

Roles may also make a field read-only or hidden for the people and tokens that have them
([docs/permissions.md](permissions.md), ADR 0043). A hidden field is left out of records,
inside items too (`_key` kept), never sent as `null`; filtering, sorting, `fields` or
`expand` on it answers the same 422 as for a field that does not exist. History and
`?version=` / `?at=` leave its values out, and out of `changed`. A write that changes a
read-only field, or sends any value for a hidden one, is refused with a **403** and the
reason in `message` ("The Author role may read Slug but not change it."); sending back the
stored value of a read-only field is accepted, so a GET then PATCH of the whole record
works. What a write returns leaves hidden fields out. When a principal reads published
records and the Public role reads them too, a field is hidden only when both roles hide
it.

### Own records

A role may hold read, update, delete, publish and preview for the records its user owns
only (`"update:own"` in the role's permissions; [docs/permissions.md](permissions.md), ADR
0043). For such a caller:

- Lists, `total` and pages count only the records it reaches. `GET` of someone else's
  record, its versions and `?at=` answer **404**, as for a record that does not exist.
- `PATCH`, `DELETE`, publish, unpublish and schedules of someone else's record answer
  **403** with the owner in `message`: "The Contributor role may update only posts they
  own; Grace Hopper owns this one." When the caller may not read the record either, they
  answer **404**.
- A relation to a record it cannot reach keeps the ID; `expand` leaves that ID as a
  string where reachable records are objects. A filter through a relation only matches
  reachable records.

`_owner` is set on create to the caller's user. Sending `_owner` (a user's ID or
`user:<id>`, or `null` for nobody) changes it, which needs update on **every** record of
the collection; under `update:own` the stored value sent back is accepted and any other
is refused with a 403. A change of owner is a version of its own, with `changed:
["_owner"]`. Restoring a version keeps the current owner.

### Caching

Every successful `GET` carries an `ETag` and `Vary: Authorization`. A request with
`If-None-Match` set to the current ETag gets an empty **304**.

| Caller | `Cache-Control` |
| --- | --- |
| Guest | `public, no-cache`: a CDN or browser may keep the response but must ask again; an unchanged response costs a 304. |
| Guest, with `Config.PublicMaxAge` set | `public, max-age=<seconds>`: caches may reuse it for that long without asking. |
| A token | `private, no-store`: never cached. |

Errors are never marked cacheable. To clear a CDN as soon as content changes, call its
purge API from an `AfterWrite` hook or a `pannier.Changed` listener (see
[A cache purge after publishing](hooks.md#a-cache-purge-after-publishing)).

Image variants (`/media/{id}/variants/…`) are the exception: their address changes
whenever the picture does, so they are sent with `public, max-age=31536000, immutable`,
need no permission and are not rate limited. See [Image sizes](media.md#image-sizes).

The ETag is weak (`W/"…"`): Laravel Go writes JSON object keys in no fixed order, so
Pannier hashes the content with its keys sorted rather than the bytes sent.

### Rate limit

Guests are limited per IP address with Laravel Go's throttle: by default 120 requests
a minute across all guest reads, with `X-RateLimit-Limit` and `X-RateLimit-Remaining`
on each response. Over the limit, the answer is **429** with `Retry-After`. Requests
with a token are not counted here.

Tokens are not limited unless you say so. `TokenRateLimit` limits each token, counted by
the token's ID, and a token made with a limit of its own (`--rate-limit`, or "Requests a
minute" in the admin) uses that one instead. Each token has its own count, in the same
cache store.

```go
pannier.MustNew(pannier.Config{
	Collections:     content.Collections,
	PublicRateLimit: 300,              // a minute, per IP address; -1 turns it off
	PublicMaxAge:    30 * time.Second, // let a CDN reuse guest responses for 30 s
	TokenRateLimit:  600,              // a minute, per token; 0 (the default) is no limit
})
```

The counts live in the application's cache store. In production, use a shared store
(`CACHE_STORE=database` or `redis`) so every server counts together; the `memory`
store counts per process, and `discard` counts nothing. Behind a proxy or CDN, list it
in Laravel Go's trusted proxies, or every visitor shares the proxy's address.

## Filtering, expanding and choosing fields

A front end can ask for exactly what a page shows in one request: "the ten newest
published articles tagged News, with their author and cover image".

```
GET /api/v1/articles?filter[status]=published
    &filter[date][gte]=2026-01-01T00:00:00Z
    &filter[tags.name]=News
    &expand=author,tags,cover
    &fields=title,slug,cover,author.name,tags.name
    &sort=-date&limit=10
```

```json
{"data": [{"id": "0193…", "title": "Hello", "slug": "hello",
  "cover": {"id": "0193…", "url": "https://example.com/storage/media/0193….webp",
            "mime_type": "image/webp", "width": 1600, "height": 900, "alt": "A harbour",
            "filename": "harbour.webp", "size": 183204},
  "author": {"id": "0193…", "name": "Ada Lovelace"},
  "tags": [{"id": "0193…", "name": "News"}]}],
 "total": 42, "limit": 10, "offset": 0}
```

With `curl`, let it encode the brackets: `curl -G --data-urlencode 'filter[status]=published' …`.

### Filters

`filter[<field>][<operator>]=<value>` keeps the records that match; `filter[<field>]=<value>`
means `eq`. Every condition must match (AND). A value is taken literally, commas
included: to give several values, repeat the parameter
(`filter[author][in]=0193a…&filter[author][in]=0193b…`). There is no OR across
fields; `in` gives OR within one field.

| Operator | Meaning | Field kinds |
| --- | --- | --- |
| `eq`, `ne` | equal, not equal | every kind except rich text and JSON |
| `in`, `nin` | one of, none of | text, slug, select, integer, decimal, date, date-time, relation, media, `id` |
| `lt`, `lte`, `gt`, `gte` | less than, at most, more than, at least | integer, decimal, date, date-time, `_created_at`, `_updated_at`, `_first_published_at` |
| `contains`, `starts` | contains, starts with, ignoring case | text, long text, slug |
| `null` | `true`: empty; `false`: set | every kind except rich text; many-to-many: "has no links"; multi-select: "none chosen" |
| `any`, `all`, `none` | links to (holds) one of, all of, none of these IDs (options) | many-to-many and multi-select (`eq` means `any`, `ne` means `none`) |

- `ne` and `nin` keep records where the field is empty: `filter[author][ne]=…` also
  returns articles without an author.
- Values are read like a write reads them: a date-time may carry any UTC offset and is
  compared in UTC, a decimal may not have more places than its field, a relation value
  must be an ID, a select value must be one of its options.
- `contains` and `starts` take `%` and `_` literally.
- `contains`, `starts` and `search` ignore case in every script, on SQLite and PostgreSQL
  alike, and a final sigma matches σ (`λόγος` finds `ΛΌΓΟΣ`). Accents count: `ecole` does
  not find `école`.
- `id` takes `eq`, `ne`, `in` and `nin`; `_created_at` and `_updated_at` take `eq`, `ne`
  and the ranges. In a collection with drafts, `_first_published_at` takes them and `null`
  (`filter[_first_published_at][null]=true` with `draft=true` finds records never
  published). `_owner` takes `eq`, `ne`, `in`, `nin` and `null`, with a user's ID,
  `user:<id>` or `me` for the caller's own user (`filter[_owner]=me`); it cannot be sorted
  by. Other system keys cannot be filtered.
- A multi-select (`schema.Select(…, schema.Many)`) takes `eq`, `ne`, `any`, `all`, `none`
  and `null`, with its options as values:
  `filter[topics][any]=news&filter[topics][any]=jobs` keeps the records that hold
  either. It cannot be sorted by, and `search` does not look at it.
- Email, URL, colour and boolean fields take `eq`, `ne` and `null`. JSON fields take only
  `null`, and rich text cannot be filtered.
- In a tree collection ([docs/trees.md](trees.md)), `_path` takes `eq`
  (`filter[_path]=/about/team`), `starts` (`filter[_path][starts]=/about/`, the pages
  under About) and `null` (`[null]=true`: pages not on the site in this copy and
  locale), answered from the paths table.
- Link fields ([docs/links.md](links.md)) take `null`, and `eq` with what the link points
  at: `filter[cta][eq]=pages:0193…` or `filter[cta][eq]=media:0193…`, answered from the
  references index. In a read of published copies, a link to a page that is not published
  matches nothing.

**Through a relation.** A path may go through one relation, many-to-many or media
field: `filter[author.name]=Ada Lovelace`, `filter[tags.name]=News`,
`filter[cover.mime_type][starts]=image/`. Through a many-to-many field, a condition
matches when any linked record matches. Your role must allow reading the collection the
path goes into (here `authors` or `tags`); a media item needs nothing more than the
record holding it. A media item can be filtered by `filename`, `mime_type`, `alt`,
`size`, `width`, `height`, `id`, `_created_at` and `_updated_at`.

A request may have 20 conditions, and an operator 100 values.

The same operators, per kind, are the vocabulary of conditional fields: see
[Conditional fields](#conditional-fields) below.

### Expanding

`expand=author,tags,cover` replaces each ID with the record or media item it points to,
in place: a relation becomes a record (or `null`), a many-to-many field a list of
records in their order, a media field a media item with `id`, `url`, `mime_type`,
`width`, `height`, `alt`, `filename`, `size`, `focal_point` and `variants` (its resized
copies; see [Image sizes](media.md#image-sizes)).

`expand=room.photo.image` follows three hops, which is the limit; a request may expand 10
paths. Asking to expand is asking to read: if the caller may not read the collection a
path goes into, the request fails with 403 and the reason
(`{"message": "The Public role may not read authors."}` for a guest). An expanded media
item needs no permission on the media library, because its URL is public anyway.

A link field ([docs/links.md](links.md)) is not replaced: `expand=cta` adds `_record` to
the link, the page it points at (read as the caller, or `null`) or the file. A link always
carries `_url` and `_label`, worked out for the reader, whether expanded or not.

### Private fields in filters and expansion

Each collection a request reaches is decided on its own. Where a caller reads a
collection only through the Public role, that collection's [private
fields](#private-fields) are left out of the records it expands into, and cannot be
filtered by (`filter[author.email]`), chosen (`fields=author.email`) or expanded: the
request gets the same 422 as for a field that does not exist. A token whose own role
reads authors sees `author.email` as usual.

### Choosing fields

`fields=title,slug,author.name` returns only those fields, and `id` always. System keys
are chosen the same way (`fields=title,_updated_at`); the keys drafts and locales add
(`_status`, `_locale`, …) always come along. `_url`, `_seo`, `_path` and `_breadcrumbs`
are computed: they come only when `fields` names them, or without `fields` as the table
above says. Expanded
records get `_url` the same way (`fields=author._url`), never `_seo`. A dotted
name narrows an expanded field and needs it in `expand`: with `expand=author`,
`fields=author.name` returns each author as `{"id": …, "name": …}`, while
`fields=author` returns the whole author. `fields` narrows what is read; it is not a
permission.

`GET /api/v1/{collection}/{id}` takes `expand` and `fields` too, also with `?version=`
or `?at=` (an old version expands to the related records as they are now).

### Mistakes

A mistake in any of these is a 422 keyed by the parameter, with every problem at once,
like `sort`:

```json
{"message": "…",
 "errors": {
   "filter[body]": ["Records cannot be filtered by body."],
   "filter[status][gt]": ["The gt operator cannot be used on status, a select field. Use one of: eq, ne, in, nin, null."],
   "expand": ["room.next.photo.image goes too deep: expand follows at most 3 fields, such as author.avatar."]}}
```

### TypeScript

`pannier:generate` writes, for each collection, what its fields expand to, and a helper
type:

```ts
import type { Article, Expanded, Page } from './generated/pannier';

const res = await fetch('/api/v1/articles?expand=author,cover');
const page: Page<Expanded<Article, 'author' | 'cover'>> = await res.json();
page.data[0].author?.name; // string
page.data[0].cover?.url;   // string | null
```

`Expanded` does not narrow for `fields`, and types one hop.

### From Go

The store takes the same options, so the admin, a seeder or your own handler get the
same checks:

```go
page, err := cms.Store().List(ctx, principal, "articles", store.ListOptions{
	Filters: []store.Filter{
		{Path: "status", Values: []string{"published"}},
		{Path: "tags.name", Op: "in", Values: []string{"News", "Events"}},
	},
	Expand: []string{"author", "cover"},
	Fields: []string{"title", "slug", "author.name", "cover"},
	Sort:   "-date",
})
record, err := cms.Store().Get(ctx, principal, "articles", id, store.ReadOptions{Expand: []string{"author"}})
```

## Single documents

A collection declared with `Single: true` holds at most one record, such as the site
settings. The API has no extra routes or shapes for it:

- `GET /api/v1/settings` lists it as usual, so `data` has at most one record. Filters,
  `expand` and `fields` work as for any collection.
- `GET`, `PATCH` and `DELETE /api/v1/settings/{id}` read, change and delete it by ID,
  and `/versions` lists its history.
- `POST /api/v1/settings` creates it. While it exists, a second create is refused with
  a 422 keyed `_collection`, a key no field can have:

```json
{"message": "Site settings already exists. Change it instead.",
 "errors": {"_collection": ["Site settings already exists. Change it instead."]}}
```

The check runs inside the write's transaction (on PostgreSQL the table is locked
against other writes until it commits), so two creates at the same moment cannot both
succeed.

Deleting it is a delete like any other: its history is kept, and it can be created
again. Restoring the deleted record while a new one exists is refused with a 409; delete
the new one first, or change it instead.

From Go, `cms.System("Import").Single("settings").Update(ctx, values)` changes it
without its ID, through the same checks and versions as `Collection("settings").Update`,
in the locale `Locale` chose. Before the record exists it is `store.ErrNotFound`;
create it with `Collection("settings").Create`.

The OpenAPI document marks the record schema and the list and create operations with
`x-pannier-single: true`, and TypeScript types say so in a comment. Turning an existing
collection into a single one does not delete records: until only one is left, the list
shows them all and creating is refused.

## Data collections

A data collection (`Kind: schema.Data`, [applications.md](applications.md)) has the same
routes as any collection without drafts. What differs:

- Its record schema has `x-pannier-kind: data`, and `x-pannier-history: changes` when its
  versions keep only which fields changed. Such a version's `snapshot` is `null`;
  `?version=`, `?at=` and restoring it answer **409** with the reason.
- A sequence field is `readOnly` and left out of the input schema; sending another value
  is a 422 on the field.
- Its rules (`x-pannier-rules` lists their names) refuse a write with a 422 on a field,
  such as `check_in` for a double booking.
- It has no comments: they answer 403.

## Record actions

An application's record actions ([applications.md](applications.md#record-actions)) run
with `POST /api/v1/{collection}/{id}/actions/{action}`, with the action's form as
`{"input": {…}}` or no body. The token's role needs `run` on `@actions/<action>` (or
`@actions`); without it the answer is **403**. An action that does not apply to the record
as it is now is **409**, a form or a write that does not validate is **422**, an unknown
action or record **404**. A run answers `{"message": "…", "data": {…}}`: the action's
message and the record after it, when the token may still read it. Its writes are made as
the token, in one transaction, and recorded with the origin `action`. The OpenAPI document
lists each collection's actions, and the TypeScript types have `<Type>Actions` (each
action's input by ID) and `ActionAnswer<T>`. There is no bulk form in the API: run one per
record.

## Comments

`/api/v1/{collection}/{id}/comments` lists, starts and replies to conversations about a
record or one of its fields, with routes to edit, delete, resolve and reopen; they need a
token whose role may read the record's history. See [comments.md](comments.md#the-api).

## Review workflows

In a collection with a review workflow (ADR 0031, phase 3b), publishing needs the latest
save approved: `POST /{collection}/{id}/publish` is a 403 with the reason until it is.
`_bypass_reason` in the publish body, or beside `_publish: true` on a save, publishes
without approval for a role with full access, and is kept as the change's note.
`/api/v1/workflows` lists and changes the workflows (`@workflows`),
`/api/v1/workflows/reviews` lists what waits for the token's approval, and
`/{collection}/{id}/workflow`, `/{collection}/{id}/workflow/stage` and
`/{collection}/{id}/reviews` read a record's stage, move it, approve it or ask for
changes. No collection may be called `workflows`. See [workflows.md](workflows.md#the-api).

## Releases

`/api/v1/releases` lists, creates, changes and deletes releases (ADR 0031, phase 4;
`@releases`); `/releases/{id}/items` adds a document (pinning its latest save) and
`/releases/{id}/items/{collection}/{record}` updates it (`resolve`: `latest` or `keep`)
or removes it; `/releases/{id}/publish`, `/schedule` and `/revert` publish, schedule
(and, with `DELETE`, unschedule) and revert it. Each takes the release's `_revision`; a
release with blockers is a 409 listing them in `problems`. Every read of records takes
`?release=<id>`: the published copies with the release laid over them, which needs
`@releases` read and preview on the collection. No collection may be called `releases`.
See [releases.md](releases.md#the-api).

## The media library

`/api/v1/media` lists, uploads, changes and deletes the files of the media library
(`@media`), and `/api/v1/media-folders` its folders (ADR 0044). `GET /media?folder=<id>`
lists one folder's files, `folder=root` those in no folder, and `deep=1` adds the folders
inside; a file's `folder` is `null` or `{"id", "name", "path"}`, and `PATCH /media/{id}`
with `{"folder": "<id>"}` or `null` moves it without changing its URL. `DELETE
/media-folders/{id}` is a 409 while the folder holds files or folders, unless
`?move_contents=1` moves them to its parent first. See [media.md](media.md#the-api).

## Webhooks

The OpenAPI document describes the requests the site's webhooks send under its top-level
`webhooks` (OpenAPI 3.1): one entry per event, each with the payload format 1 schema
(`WebhookRecordEvent`, `WebhookMediaEvent`, `WebhookScheduleFailedEvent`,
`WebhookSubmissionEvent`, `WebhookReviewEvent`, `WebhookCommentEvent`,
`WebhookMailFailedEvent`, `WebhookSchemaAppliedEvent`, `WebhookTestEvent`, and
`WebhookEvent`, their union on `type`) and the Standard Webhooks
headers. `pannier:generate` writes the same as `WebhookEvent` in TypeScript; Go receivers
use the `webhook` package. Webhooks are set up in the admin (Settings → Webhooks), the
command line, the local API, in code (`Config.Webhooks.Declared`), or through
`/api/v1/webhooks` with a token whose permissions name `@webhooks` (ADR 0045, phase 4); no
collection may be called `webhooks`. See [webhooks.md](webhooks.md#the-rest-api).

## Calendar feeds

A collection whose timeline offers calendar sync serves its iCal feeds at
`GET /api/v1/calendars/{token}.ics`: no bearer token, as the token in the address is the
credential, limited per IP address as guests are, `text/calendar` with an `ETag` (ADR 0050,
phase 4). The addresses are made in the admin's Calendar sync page, not through the API,
and the OpenAPI document leaves the route out, as its answer is not JSON. No collection may
be called `calendars`. See [calendar-sync.md](calendar-sync.md).

## Duplicating

`POST /api/v1/{collection}/{id}/duplicate` copies a record through the same create as
`POST /api/v1/{collection}` and answers `201` with `{"data": [copy, …]}`, the record's
copy first. The title gets "(copy)" (in each locale's language for a localized title,
and in the language the token's user chose in the admin for one that is not), a unique
slug gets `-copy` or `-copy-2`, other unique values are left empty, and in a collection
with drafts the copy is a draft. In a tree collection a page keeps its parent with a
free sibling slug, and `?with=subpages` copies every page under it too, in one
transaction. `?locale=` returns the copies as a read in that locale. Singles answer 409,
and redirects 422. See [docs/duplicating.md](duplicating.md).

## Drafts and publishing

A collection declared with `Drafts: true` keeps two copies of each record: the
**working copy**, which every save changes, and the **published copy**, which is what
the site sees. The design is in [ADR 0024](adr/0024-drafts-and-publishing.md).

```go
var Articles = &schema.Collection{
	Name:   "articles",
	Drafts: true,
	Fields: []*schema.Field{ /* as before */ },
}
```

`pannier:migrate` then creates `articles__published` (and `articles__published__<field>`
for each many-to-many field) and copies every existing record into it, since all of
them were live. Turning drafts off again drops those tables, which puts every working
copy on the site, drafts included; the plan says how many drafts that is.

### Saving and publishing

```
POST   /api/v1/articles                    {"title": "Hello"}                → 201, a draft
PATCH  /api/v1/articles/{id}               {"title": "Hello", "_publish": true}
POST   /api/v1/articles/{id}/publish       {"_version": 9}                   → 200, the published copy
POST   /api/v1/articles/{id}/unpublish                                       → 200, the working copy
```

- A save skips **Required**, so a half-written record can be saved. Every other rule
  still applies. Publishing checks every rule, Required included, and answers 422 with
  the usual `errors` when one fails.
- `_version` on publish works as on update: publishing is refused with a 409 when the
  record was saved after the version you name, so nobody publishes a change they have
  not seen. `"version": 7` (a parameter, not a record key) publishes the record as it
  was at that earlier save; the working copy stays as it is.
- `"_publish": true` on a create or update also publishes, in the same changeset. It
  needs permission to publish too.
- Publishing and unpublishing are versions in the record's history (op `publish` and
  `unpublish`) and run hooks with those ops, so an `AfterWrite` hook can purge a CDN on
  publish rather than on every save. They raise the record's `_version`, but do not make
  an editor's copy stale: an update is refused only when someone **saved** since.
- **Unique** values are checked across every record's working and published copies.
- Deleting a published record takes it off the site, so it needs `publish` as well as
  `delete`. A deleted record comes back from history as a draft.

### Reads

`GET /api/v1/articles` and `/{id}` return published copies to **every** caller, tokens
included, so a site build that uses an editor's token never shows a draft. A record that
is not published is a 404. Published copies carry `_published_at`, and may be sorted by
it (`sort=-_published_at`, newest published first); a read of working copies cannot.
They also carry `_first_published_at`, when the record was first published, which a later
publish does not move and an unpublish keeps: sort by it (`sort=-_first_published_at`) for
a list that a fixed typo does not reorder. Both reads sort and filter by it.

`?draft=true` returns working copies instead, never-published records included, with
what they say about publishing:

```json
{"id": "0193…", "_version": 11, "title": "Hello again",
 "_status": "changed", "_published_version": 9, "_published_at": "2026-12-08T10:00:00Z",
 "_first_published_at": "2026-11-02T09:15:00Z",
 "_schedule": {"publish_at": "2026-12-24T08:00:00Z", "version": 11}}
```

`_status` is `draft` (not published), `published` (the published copy holds the latest
save) or `changed` (saved since it was published). Writes return the working copy in the
same shape. Drafts need a token whose role has `preview`; a guest asking for them gets a
401, and the Public role can never have `preview`. History (`/versions`, `?version=`,
`?at=`) shows working copies, so it needs `preview` too.

A relation to a record that is not published reads as `null` in published reads, and a
many-to-many list leaves it out. Expanding a relation and filtering through one
(`filter[author.name]=Ada`) use the target's published copies too. With `?draft=true`,
relations show working copies.

### Permissions

Two actions join `read`, `create`, `update` and `delete`, for collections with drafts:

- `publish`: publish, unpublish, schedule, and delete a published record.
- `preview`: read working copies (`?draft=true`) and history.

```sh
go run . pannier:role writer --allow articles=read,create,update,preview
go run . pannier:role preview --allow articles=read,preview   # for a front end's draft mode
```

On upgrade, a migration gives `publish` to every role that may `update`, since saving
used to publish, and `preview` to every role other than Public that may `read`.

### Scheduling

```
PUT    /api/v1/articles/{id}/schedule    {"publish_at": "2026-12-24T08:00:00Z", "_version": 11}
DELETE /api/v1/articles/{id}/schedule?action=publish
```

`PUT` takes `publish_at`, `unpublish_at` or both, in the future, and answers with the
record's schedules. Each replaces the planned publish or unpublish; the one left out is
kept. A scheduled publish pins the latest save, so later edits do not go live by
surprise, and is checked with every rule when it is set. `DELETE` cancels one (with
`action=publish` or `action=unpublish`) or both. Setting and cancelling need `publish`.

The `pannier:publish-due` task carries schedules out. Pannier registers it with Laravel
Go's scheduler to run every minute, so the scheduler must run:

```sh
go run . schedule:work           # a long-running process, or
* * * * * pannier schedule:run    # cron, every minute
```

`go run . pannier:publish-due` runs it once by hand. A schedule runs as a system
principal named "Schedule set by Ada Lovelace", and only while Ada may still publish. A
schedule that fails (Ada lost the permission, or the record no longer passes a rule)
keeps its error in `_schedule.error` and is not tried again until it is set again. A
missed minute only delays a publish: every overdue schedule runs on the next pass.

With more than one server running the scheduler, all of them need a shared cache store
(the database or Redis): the task runs on one server per minute and never overlaps
itself, using cache locks.

### From Go and TypeScript

```go
record, err := cms.Store().Publish(ctx, principal, "articles", id, store.PublishOptions{Expect: 9})
_, err = cms.Store().Unpublish(ctx, principal, "articles", id)
page, err := cms.Store().List(ctx, principal, "articles", store.ListOptions{Draft: true})
```

Generated TypeScript has `Article` for the published copy and `ArticleDraft` for the
working copy, whose fields may all be empty, with `_status` and the other publishing
keys. The OpenAPI document marks both schemas with `x-pannier-drafts: true`.

Drafts work for single documents too: the site settings can be edited and published
when ready.

## Groups and blocks

A **group** is a list of items that all have the same sub-fields, such as the
questions of an FAQ. A **blocks** field is a list of items that each take one of
several shapes, such as the sections of a page. Both live inside the record: one JSON
column, saved, versioned and published with it. The design is in
[ADR 0025](adr/0025-repeatable-groups-and-blocks.md).

```go
var Hero = &schema.Block{
	Name: "hero",
	Fields: []*schema.Field{
		schema.Text("heading", schema.Required),
		schema.Media("image", schema.Accept("image/*")),
	},
}

var Featured = &schema.Block{
	Name:  "featured",
	Label: "Featured articles",
	Fields: []*schema.Field{schema.Relations("articles", "articles", schema.Required)},
}

var Pages = &schema.Collection{
	Name: "pages",
	Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Blocks("sections", []*schema.Block{Hero, Featured}, schema.MaxItems(50)),
		schema.Group("faq", []*schema.Field{
			schema.Text("question", schema.Required),
			schema.RichText("answer"),
		}, schema.Label("FAQ")),
	},
}
```

Sub-fields are ordinary fields of any kind: text, rich text, media, relations and
many-to-many relations included. An item may hold one more group or blocks field, but
not a third level. A block is declared once and may be used in several fields; it is
one TypeScript type (`HeroBlock`) wherever it appears. `schema.MaxItems` defaults to
100 and may go up to 1000; `schema.MinItems` asks for at least that many items once
the list has any (use `Required` to ask for at least one). Sub-fields cannot be
unique or private; the whole list field may be private.

### The JSON shape

```json
{
  "title": "Home",
  "sections": [
    {"_key": "k3Xa91Lm", "_type": "hero", "heading": "Welcome", "image": "0192…"},
    {"_key": "Q7pz02Rb", "_type": "featured", "articles": ["0193…", "0194…"]}
  ],
  "faq": [
    {"_key": "c81TnWq0", "question": "Open on Sundays?", "answer": {"type": "doc", …}}
  ]
}
```

- Every item has a `_key`, a short random ID that Pannier gives a new item and keeps
  across saves, so the admin and your code can follow an item when the list is
  reordered. Leave it out of a new item; send it back unchanged for an existing one.
  Keys are 1 to 32 letters, digits, `-` or `_`, and unique within the list.
- A block also has a `_type`, the name of its block type.
- A save replaces the whole list. Items are not merged by key: send every item you
  want to keep. Defaults apply to items without a `_key`.
- Reads always return a list (`[]` when empty), and every item has all of its
  sub-fields, empty ones as `null` (or `[]` for many-to-many).
- A list holds at most 1 MiB of JSON.

### Block previews

A block may show editors a picture of what it looks like. Set `Preview` to an image
(PNG, JPEG, WebP or SVG) that your application serves:

```go
var Hero = &schema.Block{
	Name:    "hero",
	Preview: "/previews/hero.svg", // the file is public/previews/hero.svg
	Fields:  []*schema.Field{schema.Text("heading", schema.Required)},
}
```

Laravel Go serves the files in the application's `public` directory from the site
root, so putting `hero.svg` in `public/previews/` is enough; any route that returns
the image works too, as does an absolute `https://` URL (a CDN). A path without a
leading slash (`previews/hero.svg`) is read from the site root, never from the
admin's path. Pannier refuses an empty `Preview`, and any URL that is not `http` or
`https`: `data:` (an SVG in a data URL can carry script) and `javascript:` included.

When any block of a field has a preview, **Add block** opens a grid of cards instead
of a menu: the picture, the label and the help line. Arrow keys move between cards,
Enter picks one, Escape closes it, and a field with more than eight block types has
a filter box. A block without a picture shows its coloured tile, and so does one whose
image fails to load. Fields where no block has a preview keep the menu. Previews are
for the admin only: they are not in the API, OpenAPI or TypeScript output. Use
neutral greys in SVG previews so they read on light and dark surfaces.

### Validation

Problems inside items are reported by path, with the item's position:

```json
{"message": "The heading field is required.",
 "errors": {"sections.0.heading": ["The heading field is required."],
            "sections.1._type": ["Each item of the sections field needs a _type: one of hero, featured."],
            "faq.2.colour": ["The colour field does not exist in the items of faq."]}}
```

Unknown keys in an item are refused rather than dropped. In a collection with drafts,
saves skip Required inside items as they do for top-level fields; publishing enforces
it. `MinItems` and `MaxItems` apply to every save.

### Reading: expand, fields and filters

- `expand` follows relation and media fields inside items by their path:
  `?expand=sections.image,sections.articles`. The list itself is not a hop, so
  `sections.articles.author.avatar` is three hops, the limit. A path that names the list
  alone (`expand=sections`) is refused with a hint. A path may name a field only some
  block types have: `sections.items.image` expands the images of the blocks whose items
  have one and leaves the others as they are. It is refused when no block type has it,
  or when two block types give the name to fields that point at different things.
- `fields` chooses whole lists: `?fields=title,sections`. Choosing parts of items
  (`sections.heading`) is refused.
- Lists can be filtered only by whether they have items:
  `?filter[faq][null]=false`. Filters on what is inside items (`filter[faq.question]`)
  are refused with a 422.
- In a collection with drafts, published reads drop relations inside items that point
  at records which are not published, as they do for top-level relations, and
  publishing offers to publish those records with it (the path, such as
  `sections.author`, is in `field`).

### References inside items

Pannier keeps an index of every relation and media ID inside items, and of every image
in a rich text field that allows them, in `pannier_references`, written in the same transaction as each save. It is what makes
these work:

- The IDs are checked on save: a record or file that does not exist, or a file whose
  type a media field does not accept, is a 422 at the item's path.
- A record or file used inside items cannot be deleted (409):
  `"This file is still used by 1 record in Pages. Change or delete those first."`
- The admin's media library shows a file as in use when it is used inside items.

The index only covers collections whose items hold relations or media. If it was
changed outside Pannier (a SQL import, a restored backup of only some tables), rebuild
it from the records:

```sh
go run . pannier:references --rebuild
```

### Changing sub-fields and block types

Renames and removals are planned by `pannier:migrate`, like top-level fields. Pannier
records the shape of every list in `pannier_schema` each time it applies a plan, and
compares the declared shape with it the next time:

- Give a renamed sub-field or block `RenamedFrom: "old_name"` (or
  `schema.RenamedFrom` on a sub-field). The plan rewrites the stored items in batches,
  and is marked risky. Until it is applied, reads already return the new names.
- A removed sub-field or block type is a destructive step that says how many items it
  touches. Removing a block type removes its items.
- Kind changes of sub-fields are not detected yet.

Versions are not rewritten. A version saved before a rename reads with the new names,
and restoring it follows `RenamedFrom`; sub-fields and block types that no longer
exist are left out.

### From Go and TypeScript

In Go, a list is `[]map[string]any`, each item with `_key` (and `_type`); a
relation or media sub-field holds a string ID, a many-to-many sub-field `[]string`.

```go
page, err := cms.Store().Get(ctx, principal, "pages", id, store.ReadOptions{Expand: []string{"sections.image"}})
```

The generated TypeScript has one interface per block and a union for each blocks
field, plus input twins in which `_key` is optional:

```ts
export interface HeroBlock { _key: string; _type: "hero"; heading: string; image: string | null }
export type PageSections = HeroBlock | FeaturedBlock;
export interface Page { id: string; title: string; sections: PageSections[]; faq: PageFaqItem[]; /* … */ }
```

`Expanded<>` does not type expansions inside items yet: an expanded `sections.image`
is a media object at run time but typed as its ID. The OpenAPI document has a
`HeroBlock` and `HeroBlockInput` schema per block, and a `oneOf` with a discriminator
on `_type` for each blocks field.

## Conditional fields

A field may be used only while a rule holds (`schema.When`), or be required only while
one holds (`schema.RequiredWhen`); see [docs/rules.md](rules.md). For an API client:

- **OpenAPI** carries the rule on the property, as `x-pannier-when` or
  `x-pannier-required-when`, in the filter vocabulary above, and a sentence in its
  `description` ("Only used, and then required, when type is video."). `required` lists
  only fields that are always required; a field with `When` allows `null`.
- **A write that hides a field clears it.** A PATCH that changes `type` from `video` to
  `article` sets `video_url` to `null`; the response shows it, and the version's changed
  fields name it. The previous version keeps the value.
- **Setting a hidden field is refused** with a 422 on that field: `The video url field is
  only used when type is video. Leave it out, or send null.` `null`, and the value the
  record already holds, are accepted, so a client can send a record back as it read it.
- Required-when is checked against the record after the write: changing `type` to
  `video` without a `video_url` is a 422 on `video_url`. In a collection with drafts,
  saves skip it like `Required`, and publishing checks it.

## Multi-selects

`schema.Select("topics", []string{"news", "events", "jobs"}, schema.Many)` holds some of
its options ([ADR 0041](adr/0041-editor-rules.md)). The API sends and takes an array:

- **In the options' order, without duplicates.** `["jobs", "news", "jobs"]` is stored and
  returned as `["news", "jobs"]`, so two equal selections are equal in versions, compares
  and ETags. `[]` is none, and `null` in input means `[]`; a read never returns `null`.
- **Validation**: an option the field does not have is a 422 (`The topics field must be a
  list of options from: news, events, jobs.`), as are more than `schema.MaxItems` or, for
  a list that has some, fewer than `schema.MinItems`. `schema.Required` needs one.
- **Filters**: `any`, `all`, `none`, `null`, and `eq` and `ne` for one option
  ([above](#filters)). It cannot be sorted by.
- **Locales**: with `schema.Localized` each locale has its own selection, which falls back
  like any value; `[]` in a locale is its own empty selection, and `null` removes it so
  the locale falls back again.
- **OpenAPI**: `{"type": "array", "items": {"type": "string", "enum": [...]},
  "uniqueItems": true}` with `minItems` and `maxItems`. TypeScript:
  `("news" | "events" | "jobs")[]`. Go: `[]string`.
- **Rules** may test it (`schema.Eq("topics", "events")`: holds events; `schema.Any`,
  `All`, `None`, `Null`), and so may the rules of other fields ([docs/rules.md](rules.md)).

Option labels are not part of the API: the options are values, and their labels are
translated in the admin's language files (`articles.topics.option.news`,
[docs/translating.md](translating.md)).

A many-to-many field takes the same limits: `schema.Relations("featured", "rooms",
schema.MaxItems(3))` links to at most three rooms, and `schema.MinItems(2)` to at least
two when it links to any. They count the IDs without duplicates, give the messages above
as a 422 on the field, and appear in OpenAPI as `minItems` and `maxItems`. Without them
there is no limit.

## Reverse fields

`schema.Reverse(name, collection, field)` ([ADR 0041](adr/0041-editor-rules.md)) lists the
records of `collection` whose `field` points at this record: an author's articles, a tag's
articles. It is read-only and computed on read; nothing is stored, migrated or versioned.

```go
schema.Reverse("articles", "articles", "author", schema.ReverseSort("-date"), schema.ReverseLimit(5))
```

A read gives an object, never an array, so it is not mistaken for a list to write:

```json
"articles": {"total": 23, "items": ["0193…", "0193…"], "more": "/api/v1/articles?filter[author]=0193…&sort=-date"}
```

- **`items`** holds the IDs of the first records, `ReverseLimit` of them (10 unless set, at
  most 50), in `ReverseSort`'s order (`-_created_at` unless set). `expand=articles` turns
  them into records, under the usual limits, and `fields=articles.title` narrows them;
  `expand=articles.cover` goes one hop further.
- **`more`** is the target collection's ordinary list with the filter that gives them all,
  so pages, sorting and permissions are the list's: nothing new is needed for page 2. It
  adds `draft=true` when the read counted working copies, and `locale=` when it was read
  in a locale.
- **When it is computed**: a read of one record has every reverse field unless `fields`
  leaves it out (one query per field). A list computes one only when `fields` or `expand`
  names it, with **one query per reverse field for the whole page** (a window function
  numbers and counts each record's referrers, on SQLite and PostgreSQL alike), never a
  query per record.
- **Permissions and drafts**: only records the reader may read count. A read of drafts
  (`draft=true`) counts the target's working copies, which needs the preview action on it;
  other reads count published copies, as the list `more` names does. A reader who may not
  read the target collection, or for whom the field it follows is private, does not get
  the reverse field; asking for it by name (`fields`, `expand`) is a 403, as expanding is.
  Private fields of expanded records follow the reader's permissions.
- **Writing it** is a 422 that says where to write instead: `The articles field lists
  what points here and cannot be set. Set the author on each article instead.`
- **Sources**: a collection's own relation (`filter[author]=<id>`), many-to-many
  (`filter[tags]=<id>`) or link field (`filter[cta]=authors:<id>`, ADR 0040). A localized
  one is read in the read's locale with fallback, as the list filtered by it is: a French
  tag lists the articles tagged with it in French, or in English where an article has no
  French tags. A path inside the items of groups and blocks (`sections.author`) is refused
  at startup, because filters do not reach inside items, so neither `more` nor the admin's
  "Show all" could list them. Filtering or sorting by a reverse field is not offered yet.
- **Checked at startup**: the collection and field exist and point at this collection,
  `ReverseSort` names a sortable field or system field, and the reverse field takes only
  `Label`, `Help`, `Sidebar` and `Tab`.
- **OpenAPI**: a `readOnly` object (`total`, `items`, `more`) with `x-pannier-reverse`
  naming the collection and field, left out of the create and update schemas. TypeScript:
  `readonly articles?: Reverse` (`Reverse<Article>` among the expansions). Go:
  `Articles *pannier.Reverse[Article]`, nil when the read did not compute it.

The admin draws it as a card on the editor ([docs/admin-layout.md](admin-layout.md#reverse-fields)).

## Locales

Fields marked `schema.Localized` hold a value per locale ([ADR 0029](adr/0029-content-localisation.md));
the full guide is [localisation.md](localisation.md).

```
GET    /api/v1/articles?locale=de&filter[slug]=hallo        German, falling back to English
GET    /api/v1/articles/{id}?locale=de&fallback=false        only German values; the others null
GET    /api/v1/articles/{id}?locale=*                        every locale: {"title": {"en": …, "de": …}}
GET    /api/v1/articles?filter[_locales][none]=de            records missing in German
PATCH  /api/v1/articles/{id}?locale=de   {"title": "Hallo"}  German title; shared fields change for all
PATCH  /api/v1/articles/{id}?locale=*    {"title": {"de": "Hallo"}}
DELETE /api/v1/articles/{id}/locales/de                      remove the German values
```

A record of a localized collection has `_locale`, `_locales` (the locales it has values
in) and `_fallback` (the fields whose value came from another locale). A localized
many-to-many field holds a list of links per locale; `[]` in a locale is an empty list
of its own, `null` removes the locale's list so it falls back. Filters, sorting,
search and expansion use the locale asked for, on the values a read returns. Unique
values are unique per locale, and errors of a `?locale=*` write are keyed by path
(`title.de`). Without `?locale=`, reads and writes are the default locale's, as before.

## Search engines

With routes in `Config.Site` ([seo.md](seo.md), [ADR 0033](adr/0033-seo.md)), the API
serves what a site needs for search engines, for a front end on another host:

```
GET /api/v1/seo/site?locale=fr                         the site's own metadata, for pages that are not records
GET /api/v1/seo/robots.txt                             the site's robots.txt
GET /api/v1/seo/llms.txt                               the site's llms.txt, for AI tools
GET /api/v1/seo/sitemap.xml                            the sitemap index
GET /api/v1/seo/sitemaps/articles.xml?after=0193…      a sitemap file
GET /api/v1/seo/sitemap?collection=articles&after=…    a sitemap file's entries as JSON
GET /api/v1/seo/redirect?path=/blog/old-post           where the site sends a path that has no page
GET /api/v1/seo/redirects                              every redirect, with pages resolved to addresses
```

The XML and text are the documents the site itself would serve, with the site's URLs in
them: proxy the front end's `/robots.txt`, `/llms.txt`, `/sitemap.xml` and `/sitemaps/*`
to them and every link in the index stays on the site's own host. The sitemaps and
`llms.txt` list what the caller
may read: a guest, the collections the Public role may read. A guest's copy is
`Cache-Control: public, max-age=3600` (`Site.SitemapMaxAge`); a token's is not cached.
Each file has an ETag, so an unchanged file is a 304.

The JSON form is for a front end that renders its own sitemap; follow `next` until it is
`null`:

```json
{"data": [{"loc": "https://example.com/articles/the-harbour-at-dawn",
           "lastmod": "2026-12-08T10:00:00Z",
           "alternates": [{"hreflang": "en", "url": "https://example.com/articles/the-harbour-at-dawn"},
                          {"hreflang": "fr", "url": "https://example.com/fr/articles/le-port-a-l-aube"},
                          {"hreflang": "x-default", "url": "https://example.com/articles/the-harbour-at-dawn"}],
           "images": ["https://cms.example.com/api/v1/media/…/variants/share/9c2d….jpg"]}],
 "next": "0193f1c2-…"}
```

With `redirects.Collection()` among the collections ([seo.md](seo.md#redirects)), a front end
asks where a path goes from its not-found handler:

```json
GET /api/v1/seo/redirect?path=/blog/old-post
{"to": "https://example.com/articles/new-post", "status": 301, "force": false}
```

`to` is absolute; it is `null` for a 410. A chain of exact rules is followed to its end,
and a rule whose page (`to_record`) is not published is no redirect: the answer is a
404, as for a path no rule matches. `locale` names the locale whose site the path is on:
the rules for that locale apply, ahead of rules for every language from the same path,
and a page is sent to its address in that locale. By default it is the locale whose
host and path prefix fit the path on the site's own host, so the path's prefix (`/fr/…`)
names it; a front end with a host per language passes its own. `GET
/api/v1/seo/redirects` lists every rule (`from`, `match`, `to`, `to_record`, `status`,
`force`, and `locale`, `null` for every language) with an ETag, for a CDN or a build. Both need read
permission on the redirects collection; the rules themselves are ordinary records at
`/api/v1/redirects`.

Every API response, like every admin page, carries `X-Robots-Tag: noindex, nofollow`;
image variants do not, since a site's pages show them.

## Menus

With `menus.Collection()` among the collections ([menus.md](menus.md),
[ADR 0040](adr/0040-site-structure.md)), each menu is a record of `/api/v1/menus`, and a
front end reads one by its key, with `_menu`:

```json
GET /api/v1/menus?filter[key][eq]=main&fields=_menu&locale=fr
{"data": [{"id": "0193…", "_menu": [
  {"label": "À propos", "url": "https://example.com/fr/about", "new_tab": false, "children": [
    {"label": "Équipe", "url": "https://example.com/fr/about/team", "new_tab": false}]},
  {"label": "Tickets", "url": "https://example.org/tickets", "new_tab": true}]}],
 "total": 1, "limit": 20, "offset": 0}
```

It is an ordinary read under the menus collection's permissions: the Public role needs
read on menus. An entry whose link does not resolve for the caller is left out with the
entries under it, so a guest never sees an unpublished page; an editor's read with
`draft=true` includes them, resolved to their working copies, for previews. Labels left
empty read the page's title in `locale`. The stored entries are in `items`, as written,
with each link's `_url`, `_label` and, for editors, `_state`.

## Site strings

With `sitestrings.Collection(...)` among the collections ([strings.md](strings.md),
[ADR 0040](adr/0040-site-structure.md)), the site's strings are the one record of
`/api/v1/strings`, a single with a localized text field per string:

```json
GET /api/v1/strings?locale=fr
{"data": [{"id": "0193…", "read_more": "Lire la suite", "by_author": "By {author}",
  "_locale": "fr", "_locales": ["en", "fr"], "_fallback": {"by_author": "default"}}],
 "total": 1, "limit": 20, "offset": 0}
```

A string nobody has written in the locale, nor in one it falls back to, reads as its
default from Go, and `_fallback` names `"default"` for it; the OpenAPI schema gives each
default as `default`. A read with `fallback=false` or `locale=*` returns only what is
written. Before anyone saves the strings there is no record, and the list is empty: a front
end then uses the defaults from the OpenAPI document. Writes are those of any single
(`POST`, then `PATCH /api/v1/strings/{id}?locale=fr`); an empty value clears a string back
to its default. Reads need read on `strings`: give it to the Public role for a front end
that reads without a token.



## Forms

With `forms.Collection()` among the collections ([forms.md](forms.md),
[ADR 0034](adr/0034-forms-and-submissions.md)), forms are records of `/api/v1/forms`
under the forms collection's permissions, and these endpoints serve visitors and the
people who read what they send. No collection may be called `submissions`.

```
GET    /api/v1/forms/{id-or-slug}/definition?locale=fr    public, for a published form
POST   /api/v1/forms/{id-or-slug}/submissions?locale=fr   public, for a published, open form
GET    /api/v1/forms/{id-or-slug}/submissions             token with read on its submissions
GET    /api/v1/submissions/{id}                           token with read
PATCH  /api/v1/submissions/{id}    {"status": "done"}     token with update
DELETE /api/v1/submissions/{id}                           token with delete
```

The definition leaves private settings out and carries `submit_url`, the honeypot's
name and, when the form asks for one, its `captcha` (`provider`, `site_key`, and `field`,
the key to send the widget's token under; [forms.md](forms.md#captcha)); it has an ETag and `Cache-Control: public, max-age=60`. A submit answers:

```json
201 {"id": "0193…", "_form": "0192…", "_form_version": 4, "_created_at": "…",
     "confirmation": {"type": "message", "message": {"type": "doc", "…": "…"}, "html": "<p>Thank you…</p>"}}
201 {"id": "0193…", "…": "…", "confirmation": {"type": "redirect", "url": "https://example.com/thanks"}}
422 {"message": "Enter an email address, such as ada@example.com. (and 1 more error)",
     "errors": {"email": ["Enter an email address, such as ada@example.com."], "topic": ["Choose one of the options."]}}
409 {"message": "This form is closed."}
429 {"message": "Too many submissions. Try again in 1 minute."}    with Retry-After
422 {"message": "Please confirm you are not a robot.", "errors": {"_captcha": ["Please confirm you are not a robot."]}}
```

Messages are in the visitor's language (`locale`). Spam gets the same 201. An
`Idempotency-Key` header (at most 100 characters) makes a repeat return the first
submission's 201 and store nothing. The body is limited to 64 KiB (413), and a key the
form does not have is a 422 on that key. No CSRF token is needed and no session is read:
the submit acts as a guest, or as the token sent. A token with `create` on `@submissions`
is not limited by the forms' rate limits and passes no captcha. A submission whose captcha
the provider could not check gets the same 201 and is kept as spam.

Listing a form's submissions takes `status`, `since`, `until` (RFC 3339), `search`,
`limit` (1 to 100, 25) and `offset`; without `status`, spam is left out. Listing and
reading are recorded in the audit log (`submission.listed`, `submission.viewed`, at most
once per person and hour).
