# 23. The delivery API: filters, expansion, fields and public read

Status: Accepted, 2026-12-08. Extends [ADR 0009](0009-rest-api.md) and
[ADR 0015](0015-roles-are-data.md).

## Context

A website front end needs more than the API gives now: "the ten newest articles tagged
News, with their author and cover image", in one request and without a token. Today
`GET /api/v1/{collection}` takes only `limit`, `offset`, `sort` and `search` (on the title
field), every route needs a bearer token, and a relation or media field is an ID that costs
another request to resolve (ADR 0021 already notes this). Query parameters become public API
the day a site depends on them (ADR 0017), so their syntax is decided once.

Prior art: Strapi writes `filters[title][$eq]=x` with `$or` arrays, Directus
`filter[title][_eq]=x` or a JSON object with `_and`/`_or`, and Payload
`where[title][equals]=x` with `or`/`and` arrays. All three nest bracket keys deeply enough
that people build query strings with the `qs` library rather than by hand, and their sigils
(`$`, `_`) add nothing that a fixed list of operator names does not.

## Decision

**Filters.** `filter[<path>][<op>]=<value>`, and `filter[<path>]=<value>` means `eq`.
Conditions are joined with AND. A value is taken literally: commas are not special, and
`in`, `nin`, `any`, `all` and `none` take several values by repeating the parameter. There
is no OR across fields in this version; `in` covers OR within one field.

```
GET /api/v1/articles?filter[status]=published
    &filter[published_at][gte]=2026-01-01T00:00:00Z
    &filter[tags.name]=News
    &filter[author][in]=0193a…&filter[author][in]=0193b…
    &expand=author,tags,cover&fields=title,slug,cover,author.name,tags.name
    &sort=-published_at&limit=10
```

| Operator | Meaning | Kinds |
| --- | --- | --- |
| `eq`, `ne` | equal, not equal (`ne` keeps empty values) | every kind except rich text |
| `in`, `nin` | one of, none of | text, slug, select, integer, decimal, date, datetime, relation, media, `id` |
| `lt`, `lte`, `gt`, `gte` | ranges | integer, decimal, date, datetime, `created_at`, `updated_at` |
| `contains`, `starts` | substring or prefix, ignoring case | text, long text, slug |
| `null` | `true`: empty; `false`: set | every kind; for many-to-many, "has no links" |
| `any`, `all`, `none` | links to one of, all of, none of these IDs | many-to-many (`eq` means `any`) |

Rich text cannot be filtered. A path may go through one relation, many-to-many or media
field: `author.name`, `tags.name`, `cover.mime_type`. Through a many-to-many field, a
condition matches when any linked record matches. The target must be readable by the caller.

**How filters reach SQL.** `internal/api` parses the keys with one strict pattern
(`^filter\[[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)?\](\[[a-z]+\])?$`) into
`store.ListOptions.Filters []store.Filter{Path, Op, Values []string}`. The store resolves
each path against the registry (a column name never comes from the request), checks the
operator against the table above, and turns each value into the field's own type with the
same normalisation as a write (a decimal is checked against its places, a date-time is
converted to UTC, a relation value must be a UUID). It then calls Laravel Go's builder:
`WhereEq`, `WhereDistinctFrom` for `ne`, `WhereIn`, `WhereLike` with the existing
`escapeLike`, and a subquery for paths:

```go
// filter[tags.name]=News
q.WhereIn("id", db.Table("articles__tags").Select("record_id").
    WhereIn("target_id", db.Table("tags").Select("id").WhereEq("name", "News")))
```

Values are always bound parameters. A request may have 20 conditions and 100 values per
operator. Any mistake is a 422 keyed by the parameter, like `sort` today:
`{"errors": {"filter[body]": ["Records cannot be filtered by body."]}}`.

**Expansion.** `expand=author,tags,cover` replaces each ID with the record or media item, in
place. `expand=author.avatar` follows two hops; that is the limit, with at most 10 paths.
Each expanded field costs one query per page of records, as `loadLinks` does for links.
An expanded record is read with the caller's own rights: if the caller may not read the
target collection, the request fails with 403 and the role's reason ("The Public role may not read authors."), because asking to
expand is asking to read. A target that the caller cannot see for another reason (an
unpublished record, ADR 0024) expands to `null` or is left out of a list. Media items expand
to `id`, `url`, `mime_type`, `width`, `height`, `alt`, `filename` and `size`, and need only
that the record holding them is readable (see the open questions).

```json
{"data": [{"id": "0193…", "title": "Hello", "slug": "hello",
  "cover": {"id": "0193…", "url": "https://example.com/storage/media/0193….webp",
            "mime_type": "image/webp", "width": 1600, "height": 900, "alt": "A harbour"},
  "author": {"id": "0193…", "name": "Ada Lovelace"},
  "tags": [{"id": "0193…", "name": "News"}]}],
 "total": 42, "limit": 10, "offset": 0}
```

**Fields.** `fields=title,slug,author.name` returns only those fields, plus `id` always. A
dotted name needs the matching `expand`. It narrows the `SELECT`; it is not a permission.

`GET /{collection}/{id}` takes `expand` and `fields` too. Store calls take them in
`ListOptions` and a new `store.ReadOptions`, so the admin and a future GraphQL layer use the
same code. TypeScript gets, per collection, a map of what each field expands to and a helper:
`Expanded<Article, "author" | "cover">`.

**Public read is a role.** A migration adds a built-in role `public` (label "Public",
described as "Anyone, without signing in") with no permissions, so nothing becomes public
on upgrade. It appears in the permission matrix like any role, with these limits, each
shown in the matrix with its reason:

- It may only `read`. Writes by anonymous callers (forms, comments) need rate limits and
  spam checks and get their own ADR.
- It cannot use `*`: collections are made public one by one, so a collection added later is
  never public by accident. `@media` may be granted, which lets guests list the library.
- It cannot be given to a user or a token, renamed or deleted.

A request without an `Authorization` header gets `access.Principal{Kind: access.Guest,
Role: access.Public}`. A request with a token that is wrong or revoked still gets 401,
never a silent fall back to guest. A signed-in principal may do what its role allows **or**
what `public` allows, so giving a front end a token never shows it less. Guests may list and
show records and media items; `?version=`, `?at=` and `/versions` need a signed-in principal.
Guest routes are throttled per IP with Laravel Go's `Throttle` (default 120 a minute,
`Config.PublicRateLimit`).

**Caching.** GET responses carry an ETag (Laravel Go's `CacheHeaders` with `ETag: true`, so
an unchanged response is a 304) and `Vary: Authorization`. Guest responses are
`Cache-Control: public, no-cache` by default (a CDN may keep them but must revalidate);
`Config.PublicMaxAge` allows a fresh lifetime. Signed-in responses are `private, no-store`.
Purging a CDN on change is an `AfterWrite` hook (ADR 0016).

## Alternatives considered

- **Strapi, Directus or Payload syntax.** Deeper nesting and sigils for an OR we leave out;
  copying one would also suggest compatibility we do not offer.
- **A JSON `filter` parameter.** Expressive and easy to parse, but unreadable once
  URL-encoded, hard to write in a browser or `curl`, and it makes CDN cache keys opaque.
  It can be added later for OR without changing the bracket form.
- **Comma-separated lists** (`filter[status][in]=a,b`). A value may contain a comma.
- **A `public: true` flag on the collection.** Simple, but it would be a second permission
  system beside roles, invisible in the matrix, and changing it would need a deploy.
- **Expanded data in a side list** (JSON:API's `included`). Field types stay fixed, but
  every front end writes the same join code.

## Consequences

- The operator table is public API: an operator may be added in a minor release, never
  removed or changed.
- Every expanded or filtered-through collection is another permission decision, and the
  default authorizer reads `pannier_roles` for each one (ADR 0015). The per-request policy
  cache that ADR mentions becomes necessary here.
- Fields marked "not shown publicly" (the sample app's `authors.email`) leak once their
  collection is public, because `fields` is not a permission. See the first open question.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08.

1. **Private fields before per-field permissions?** Recommended: yes, a small
   `schema.Private` option now. A private field is never returned to, filtered or sorted by
   a principal whose access comes only from `public`. Per-field permissions as data can
   absorb it later.
2. **Does reading an expanded media item need `@media` read?** Recommended: no. Media URLs
   are public on the disk already (ADR 0021); requiring `@media` would force giving guests
   the whole library listing to show one cover image.
3. **Does a signed-in principal also get the public role's rights?** Recommended: yes (the
   union described above). Strapi keeps "Public" and "Authenticated" separate, and people
   are regularly surprised that adding a token hides content.
4. **OR across fields now?** Recommended: no. Add it later as a JSON `filter` parameter if
   real sites ask; the bracket syntax stays.
## Note, 2026-12-08: one prefix for every system key

The owner noticed that a record mixed `published_at` (a field of the sample app) with
`_published_at` (the time of the latest publish), and that the oldest system keys had no
prefix while the newer ones did. Decided, before any release:

1. Every key Pannier adds starts with `_`, except `id`: `version`, `created_at`,
   `updated_at`, `created_by` and `updated_by` become `_version`, `_created_at`,
   `_updated_at`, `_created_by` and `_updated_by`, in responses, filters, sorting,
   `fields`, OpenAPI, TypeScript and Go types. A model's own fields can then never collide
   with a system key, and a reader can tell the two apart at a glance. Nothing has been
   released, so there is no deprecation period.
2. `_created_by` and `_updated_by` are left out for visitors and for principals whose
   access comes only from the Public role; signed-in users and tokens still get them.
3. The sample app's editorial date becomes `date` ("shown on the article; leave empty to
   use when it was last published"), and its site falls back to `_published_at`.

Built as follows. The database columns keep their names (`version`, `created_at`, …), and
so do stored version snapshots: only a record's keys change, so no migration was needed and
old history reads the same as new. The column names stay reserved, and a field name must
already start with a letter, so no field can be named like a system key. "Only the Public
role" is decided per collection, exactly as for private fields (`store.HidesPrivate`: a
guest, or a read decision that came from Public), so a token whose own role reads articles
sees who made them, but not who made the authors it expands into. Media items use the same
five keys. Published copies may also be sorted by `_published_at`, which the sample site's
article list uses.
