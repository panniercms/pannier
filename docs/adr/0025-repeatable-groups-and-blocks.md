# 25. Repeatable groups and blocks

Status: Accepted, 2026-12-08. Adds field kinds under [ADR 0019](0019-value-formats.md);
touches [ADR 0005](0005-plan-and-apply-for-collection-tables.md) and
[ADR 0021](0021-media-library.md).

## Context

Two shapes come up in almost every site and cannot be modelled well today:

- A **repeatable group**: a list of items with the same fixed sub-fields, such as an FAQ
  (question, answer) or opening hours (day, opens, closes).
- **Blocks**: a list where each item is one of several named shapes, such as a page built
  from a hero, a text section, a gallery and a list of featured articles.

Both belong to their record: they have no life, permissions or history of their own. Their
storage decides how validation, versions, references, the planner and the generated types
work, and it becomes public API with the first release.

## Decision

**Declaring them.** Two kinds, `group` and `blocks`. A block type is a value, so it can be
declared once and used in several fields.

```go
schema.Group("faq", []*schema.Field{
	schema.Text("question", schema.Required, schema.Max(200)),
	schema.RichText("answer", schema.Required),
}, schema.Label("FAQ"), schema.MaxItems(30))

var Hero = &schema.Block{Name: "hero", Fields: []*schema.Field{
	schema.Text("heading", schema.Required),
	schema.Media("image", schema.Accept("image/*")),
}}
var Featured = &schema.Block{Name: "featured", Fields: []*schema.Field{
	schema.Relations("articles", "articles", schema.Required),
}}

schema.Blocks("sections", []*schema.Block{Hero, Text, Gallery, Featured}, schema.MaxItems(50))
```

`Field` gains `Fields`, `Blocks`, `MinItems` and `MaxItems`. Sub-fields may be of any kind,
including relations, many-to-many and media, and may be one more group or blocks field: a
gallery block may hold a group of images, whose items hold no further lists. The registry
refuses deeper nesting, `Unique` on a sub-field (unique within what?), a list as a title
field, and a block or sub-field name used twice. A list holds 100 items unless `MaxItems`
says otherwise (at most 1,000), and a field's JSON may be up to 1 MiB.

**The JSON shape.** An item is an object of its sub-fields plus `_key`, a short random ID
Pannier gives each item and keeps across saves, and, for blocks, `_type`. Both start with an
underscore, so they cannot clash with a sub-field name, which must start with a letter. Values
inside items use the same formats as top-level fields (ADR 0019): decimals as strings, dates
in UTC, rich text as a document, relations as IDs, many-to-many as an array of IDs.

```json
PATCH /api/v1/pages/0193…
{"sections": [
  {"_type": "hero", "heading": "Spring menu", "image": "0193…"},
  {"_key": "b7Kq2mXa", "_type": "featured", "articles": ["0193…", "0193…"]}
]}

422 {"message": "…", "errors": {"sections.0.heading": ["The heading field is required."]}}
```

An item sent without `_key` is new: it gets a key and its sub-fields' defaults. A response
always has keys. Error keys are dotted paths, as in Laravel, so the admin puts each message
under its input.

**Storage: one JSON column per field**, as rich text is stored (ADR 0020). The planner adds
the column like any other (safe). Reads, writes and version snapshots handle the whole list
as one value: `Changed` names the field (`sections`), and the admin's history compares items
by `_key` to show what was added, moved or changed. Restore brings the whole list back.

**References inside items.** The database cannot check IDs inside JSON, so Pannier does:

- On write, every relation, many-to-many and media ID in the items is checked to exist, with
  one query per target collection (and one for the library), not one per item.
- A new table, `pannier_references`, lists the references held inside JSON: source collection
  and record, path (`sections.image`), target subject (`articles` or `@media`) and target ID.
  The store rewrites a record's rows in the write's transaction. Deleting a record or a media
  item looks there as well as at relation columns and link tables, so "This file is still
  used by 3 records in Pages" covers files inside blocks. With drafts (ADR 0024), working and
  published copies are indexed apart. The table is derived data; `pannier:references
  --rebuild` refills it, and rich text images (ADR 0020) will use it too.

**Delivery** (ADR 0023). Lists cannot be filtered except with `null` (no items) and are not
searched. `expand` follows paths through items, and the list does not count as a hop:
`expand=sections.image,sections.articles` loads every image and article in all sections with
one query each. `fields` selects whole lists, not parts of items.

**Generated types.** OpenAPI describes a group as an array of objects with `_key` required,
and blocks as an array whose items are `oneOf` the block schemas, with a `_type`
discriminator. TypeScript gets a discriminated union:

```ts
export interface HeroBlock { _key: string; _type: "hero"; heading: string; image: string | null; }
export interface FeaturedBlock { _key: string; _type: "featured"; articles: string[]; }
export type PageSections = HeroBlock | TextBlock | GalleryBlock | FeaturedBlock;
export interface ArticleFaqItem { _key: string; question: string; answer: RichText; }
```

Types are named after the block, so a block used in two fields is one type; two different
blocks with the same name are refused at startup.

**Schema changes.** Inside JSON there are no columns for the planner to compare, so the
planner keeps the item shapes it last applied in a `pannier_schema` row and compares with
that, without reading records:

- A sub-field or block with `RenamedFrom` becomes a risky step that rewrites the stored JSON
  in batches. It appends no versions, as a column rename does not, and is safe to run twice.
- A removed sub-field or block type is a destructive step that strips it and says how many
  items it holds; it needs `--allow-destructive`. Until then, reads leave the removed parts
  out, and the next save of a record drops them from that record. Its history still has them.
- A sub-field whose kind changed is not detected, as for columns today. A value that no
  longer fits shows as an error at its path when the record is next saved.

**Admin.** A list of collapsible items to add, reorder and remove, plus a menu of block
types for blocks, registered in `fieldInputs` and reusing the existing inputs for sub-fields.

## Alternatives considered

- **Child tables per group and per block type** (Strapi's components, Payload's SQL
  adapters). Real foreign keys and filters, but a table per group, per block type and per
  nesting level, doubled again by drafts; a page read needs a query per table and has to
  re-sort items across block tables. Renaming a sub-field becomes a table change.
- **Items as records of their own collection**, linked in order with `schema.Relations`.
  Works today, but every FAQ entry gets its own permissions, history and list, and removed
  items are left behind. Still the right model when items are shared between records (a
  testimonial used on several pages).
- **A free JSON field** (on the roadmap). No validation, no types, no reference checks.
  Useful beside this, not instead of it.
- **Blocks as rich text nodes.** It mixes page layout into prose. Rich text stays prose.
- **Postgres and SQLite JSON path queries for the "in use" check**, instead of a reference
  table. Different SQL per database, a scan of every record on each delete, and nothing to
  show "where is this used" in the admin.

## Consequences

- Integrity inside items is Pannier's job, not the database's. A program that writes the
  table directly can leave a dangling ID (as ADR 0004 already accepts for NULLs).
- Every place that walks `c.Fields` for references must walk items too: the relation and
  media checks before a write, `Registry.ReferencesTo` and `Registry.MediaFields` (whose
  callers query a column by the field's name, so nested fields must not be returned there),
  and the registry's check that targets exist.
- The `pannier_schema` row also lets the planner detect kind changes of ordinary columns,
  which is a first issue today.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08.

1. **`_key` and `_type`, or `id` and `type`?** Recommended: the underscore names. They
   cannot clash with sub-fields and match `_version` and ADR 0024's `_status`.
2. **Two levels of nesting?** Recommended: yes. A gallery of images inside a page section is
   the deepest common case; more is hard to edit and usually wants its own collection.
3. **A reference table rather than JSON queries?** Recommended: yes (see the alternatives).
4. **Filters inside items?** Recommended: not in this version. Content that sites filter by
   belongs in a collection.
5. **Blocks named globally and reusable across fields?** Recommended: yes, with one
   TypeScript type per block.
6. **A recorded schema state for the planner?** Recommended: yes; without it the planner
   must read every record to notice a removed sub-field.

Note, 2026-12-08: a sub-field whose kind changed is detected now. The recorded state
holds every field, top-level ones too, with the settings that decide its values, in a
`field_shapes` row that replaces `item_shapes`. Stored items are converted the way
columns are, and a value that does not fit is cleared (set to `null`), counted in the
plan; see the note at the end of [ADR 0019](0019-value-formats.md).

Note, 2026-12-08: a block may have a `Preview`, an image the application serves (its
`public/` directory, a route or a CDN), shown on the cards of the admin's block picker
so editors do not rely on names alone. It is admin-only metadata: not in the API,
OpenAPI or TypeScript. Only `http(s)` URLs and paths are accepted; `data:` is refused
because an SVG in a data URL can run script. A relative path resolves against the site
root, never the admin. See the "Block previews" section of [docs/api.md](../api.md).
