# 29. Content localisation

Status: Accepted, 2026-12-08. Builds on
[ADR 0004](0004-one-table-per-collection.md), [ADR 0005](0005-plan-and-apply-for-collection-tables.md),
[ADR 0007](0007-versions.md), the delivery API in [ADR 0023](0023-delivery-api.md), drafts in
[ADR 0024](0024-drafts-and-publishing.md) and lists in [ADR 0025](0025-repeatable-groups-and-blocks.md).

## Context

The brief lists localisation under modelling, and milestone 0 left it out of scope. ROADMAP.md
still has "localisation of content" under **Later**. The owner now wants it: a bilingual site
(Greek and English, say) is a common small site, and today it can only be modelled by hand, with
a `locale` select and a `translation_of` relation, which gives no fallback, no unique slug per
language and no help in the admin. This ADR proposes moving it into milestone 1 (question 5).

Where translated values live decides tables, indexes, unique checks, the snapshot format and
the response shape, all public once a site depends on them. This is about content; the admin's
interface is already translation-ready ([docs/translating.md](../translating.md)).

**Prior art.** Checked on 2026-12-08: Payload's localisation docs and SQL table RFC,
Contentful's locale and locale-based publishing docs. Strapi and Sanity are from memory.

- **Payload**: field-level `localized: true`; `locales`, `defaultLocale`, `fallback`, and a
  `fallbackLocale` per locale. `?locale=`, `?fallback-locale=none`, `locale=all` returns objects
  keyed by locale. SQL keeps localized columns in `<table>_locales` with a `_locale` column, also
  for array and block tables. Per-locale draft status is experimental.
- **Contentful**: field-level, fallback chains without cycles, applied only when a locale has no
  value; `locale=*`. Roles can limit the locales a user edits. Locale-based publishing (some
  plans) publishes each locale on its own; a published fallback never shows an unpublished locale.
- **Strapi 5**: opt in per content type, then per field; one row per locale sharing a
  `documentId`, unlocalized fields synced by copying, each locale published on its own.
- **Sanity**: a document-level plugin (one document per language, linked by metadata) and a
  field-level one (an array of `{_key: "en", value}`); document-level is advised when content
  differs by market.
- **Directus**: a `<collection>_translations` table, one row per item and language.

## Decision

**Field-level localisation, one side table per collection.** A field opts in with
`schema.Localized`. A collection with at least one localized field is a localized collection;
there is no second flag to keep in step. Locales are application settings:

```go
pannier.Config{
	Collections: content.Collections,
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "el", Label: "Ελληνικά"},
		{Code: "de", Label: "Deutsch"},
		{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "de"},
	},
	DefaultLocale: "en", // defaults to the first locale
}

var Articles = &schema.Collection{
	Name: "articles", Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Localized),
		schema.Slug("slug", "title", schema.Unique, schema.Localized),
		schema.RichText("body", schema.Localized),
		schema.Relation("author", "authors"),
		schema.Media("cover"),
		schema.Relations("tags", "tags"),
		schema.Blocks("sections", []*schema.Block{Hero, Text}, schema.Localized),
	},
}
```

Codes are BCP 47 tags (`el`, `pt-BR`), as in docs/translating.md. `Fallback` defaults to the
default locale; `schema.NoFallback` turns it off for one locale. The registry refuses cycles,
chains longer than three locales after the requested one, an unknown code, `schema.Localized`
when `Config.Locales` is empty, and a localized slug whose source is not localized (a shared
slug may follow a localized title; it then uses the default locale's value).

**Storage.** The default locale stays where it is now, in the collection's own columns. Every
other locale is a row in `<collection>__locales`, keyed by record and locale, with a nullable
column per localized field (same column type as in the main table) and its own `updated_at` and
`updated_by`:

```
articles__locales
  record_id   → articles.id, on delete cascade
  locale      varchar(35)
  title, slug, body, sections        (nullable, as in articles)
  updated_at, updated_by
  primary key (record_id, locale);  unique (locale, slug)
```

A localized many-to-many field keeps its other locales' links in `<collection>__locales__<field>`
(record, locale, target, position). A drafts collection mirrors both under its published name:
`articles__published__locales`. The registry refuses a field named `locales` in a localized
collection, as ADR 0024 refuses `published`, and any table name over 63 characters.

`NULL` means "not translated": the value falls back. An empty list or rich text document is a
value. Clearing a translated input in the admin sends `null`, so the fallback comes back.

**Reading.** `?locale=de-AT` resolves each localized field along its chain (`de-AT`, `de`, `en`)
with one `LEFT JOIN` on the side table per locale in the chain; the default locale needs no
join. Fallback is per field; `?fallback=false` returns `null` for untranslated fields. Without
`?locale` reads return the default locale, as today. An unknown code is a 422; a collection with
no localized field ignores `?locale`. No `Accept-Language` negotiation: the locale is in the URL,
which keeps CDN cache keys plain.

```json
GET /api/v1/articles/0193…?locale=de
{"id": "0193…", "title": "Hallo", "slug": "hallo", "body": {"…": "English body"},
 "author": "0193…", "_locale": "de", "_locales": ["en", "de"], "_fallback": {"body": "en"}}

GET /api/v1/articles/0193…?locale=*
{"id": "0193…", "title": {"en": "Hello", "el": null, "de": "Hallo", "de-AT": null}, "…": "…"}
```

`_locales` lists the locales the record has (the default always); `_fallback` names each field
whose value came from another locale, so a front end can set `lang` on it. `?locale=*` returns
every configured locale for localized fields, `null` where untranslated, and no `_fallback`.

**Filters, sorting, search, expansion** (ADR 0023) use the requested locale. A condition on a
localized field compares the resolved value. `eq` and `in` are written as an `OR` of indexed
conditions (`l1.slug = ? OR (l1.slug IS NULL AND a.slug = ?)`), so a slug lookup uses the
indexes; ranges, `contains` and sorting compare `COALESCE(…)` and may scan. A pseudo-field `_locales` takes `any`, `all` and `none`:
`filter[_locales]=de` lists only records translated into German, `filter[_locales][none]=de` is
"missing in German": document-level behaviour (an article for one market only) without a
second model. `expand` and paths through relations (`author.name`) read the target in
the same locale.

**Writing.** `PATCH /api/v1/articles/{id}?locale=de {"title": "Hallo"}` writes German values of
localized fields and creates the `de` row if needed. Shared fields in the same body are shared:
they change for every locale. With `?locale=*`, localized fields take objects keyed by locale,
and error keys are paths: `{"errors": {"title.de": ["The title field is required."]}}`.
`DELETE /api/v1/articles/{id}/locales/de` removes a translation. `Required` applies to the
default locale, and to a locale with `NoFallback` once the record has it; elsewhere a missing
value is a missing translation, not an error. `BeforeWrite` and `AfterWrite` hooks get
`Event.Locale` (empty for `*`).

**Unique values** are unique per locale. A localized unique field has a unique index on
`(locale, field)` in the side table besides the main column's index. Because of fallback, a
German slug that equals another record's English slug would make `filter[slug]=x&locale=de`
match two records, so Pannier's check before a write (ADR 0024 already checks working and
published copies) compares resolved values in every locale; the indexes are the backstop.

**Versions.** One write is one version, whatever locales it touches, as now. The snapshot always
has every locale, in the `?locale=*` shape; `Changed` names `title.en` or `title.de` for a
localized field and `author` for a shared one. An older snapshot's plain value reads as the
default locale. Restore brings back every locale. `?version=` and `?at=` take `?locale=`.

**References** (ADR 0025). `pannier_references` gains a `locale` column (empty for the main
table), so rich text images, list items and media in each locale are indexed, deleting checks
all locales, and "used by" says "Pages, in German".

**Groups and blocks** are localized as a whole field: each locale has its own list. The registry
refuses `schema.Localized` on a sub-field. "Copy from English" in the admin copies the items and
keeps their `_key`s, so a later compare lines items up across locales.

**Drafts** (ADR 0024). Phase 1 publishes a record with every locale at once: one `publish`
version, the side table copied with the row, the existing `publish` permission. Per-locale
publishing is phase 3 (question 2): publishing `de` would copy only the `de` row, and shared
fields would go out with the default locale.

**Permissions.** A role gains `Locales` (empty means all): the locales whose content it may
create, update and publish. Shared fields, creating and deleting a record count as the default
locale, so a "German translators" role edits German text and nothing else. Reads are not
limited. The decision keeps a reason ("The German translators role may not edit English.") and
the matrix gets a locale picker per role. `pannier_roles` gets a `locales` column; a custom
`Authorizer` (ADR 0016) may implement an optional `DecideLocale`.

**The planner** records `localized` in each field's shape (the `pannier_schema` row) and adds:

| Change | Plan |
| --- | --- |
| A field becomes localized | Safe: create the side table if needed, add the column. Existing values become the default locale's |
| A field stops being localized | Destructive: drop its side column (or link table); counts the values per locale. The default locale's values stay |
| A locale is removed from `Config.Locales` | Destructive: delete its rows; counts them per collection |
| A locale is added, or a fallback changes | Nothing to apply |
| `DefaultLocale` changes | Risky: swap the old and new default's values between the main and side tables; a record with no value in the new default keeps the old one, so nothing disappears |
| Kind change of a localized field | ADR 0019's rules, applied to the main column and the side column alike |

**Generated types.** OpenAPI gets a `locale` parameter (an enum of the codes, plus `*`) and
`fallback`. TypeScript gets `type Locale = "en" | "el" | "de" | "de-AT"`, the flat `Article`
with `_locale`, `_locales` and `_fallback`, and `ArticleAllLocales` where localized fields are
`Localized<T> = Record<Locale, T | null>`.

**Admin.** A locale switcher in the document header beside the status, marking each locale
that is missing or out of date (a later version changed a field's default-locale value, such as
`title.en`, after this locale's `updated_at`); the locale is in the admin URL. Shared fields
carry a "same in every language" mark and are read-only, with the reason, for roles limited to
other locales. An untranslated input shows the fallback greyed out ("From English: …") with
"Copy from English". Compare opens a second pane (ADR 0018) of the same document in another
locale, read-only, field beside field. Lists get a locale picker and a "Missing in…" filter.
The interface language (docs/translating.md, a user preference, not built) is separate; the
content locale starts at the default locale, or the interface language if it is a content
locale. Locale labels are shown as written, so endonyms ("Deutsch") are recommended.

**Note, 2026-12-09 (phase 2, the admin).** Decisions the text above leaves open:

- *Out of date* is worked out from the versions, not from the side table's
  `updated_at`, so no storage changes. A locale is out of date for the localized fields
  whose default-locale value (`title.en` in `Changed`) a save numbered after the
  locale's last save changed. Version numbers order saves exactly, where one save that
  writes English and German gives two times microseconds apart; it also works for old
  versions on view. Publishing changes no values and does not count.
- *Compare* shows the other locale's value, read-only, under each localized input
  rather than in a second pane. The editor is one centred column with a details rail
  (docs/admin-layout.md, "Page widths"); a second pane would halve every input, and
  would not fit a phone. Under each field lines the two values up for every kind,
  including the title in the header. Shared fields have nothing to compare.
- The admin's content locale is `?locale=` alone. A new record starts in the default
  locale, and the interface language (not built) does not choose it yet.
- Saving in a locale other than the default sends the localized fields and only the
  shared fields that changed, so a translator's save never touches the default locale.
- Titles shown for a record elsewhere (palette, pickers, "used by", dashboard,
  Activity) use the page's locale, then its fallback chain, then the first locale in
  configured order with a value (`Store.ValueIn`).
- Duplicating a record copies every locale.

**Note, 2026-12-09 (localized many-to-many fields).** Phase 1 left them out; they
are built as the storage paragraph above says. What it leaves open:

- `<collection>__locales__<field>` has `record_id`, `locale`, `target_id` and
  `position`, primary key `(record_id, locale, target_id)`, like a link table: deleting
  the record deletes its links, and a working copy's links keep their targets from
  being deleted. The published one, `articles__published__locales__tags`, has no
  foreign key to the target, as published link tables have none.
- The field also has a column in `<collection>__locales`, as every localized field
  has: a nullable boolean that is true where the locale has a list of its own, an
  empty one included, and `NULL` where it is not translated. The links alone cannot
  tell an empty list from a missing translation, which the rule above ("An empty list
  is a value") needs, and with the mark `_locales`, the `_locales` filter, removing
  a row left without values and counting values per locale work as for any field.
- Reads resolve the list along the chain, like other fields: the first locale whose
  mark is set, else the default locale's links. `?fallback=false` reads an
  untranslated list as an empty one, as a group reads. Filters on the field
  (`any`, `all`, `none`, `null`, and paths such as `tags.name`) compare the list a
  read returns.
- A many-to-many field cannot be named `locales__…` in a localized collection, whose
  link table would be another field's locales link table.
- The planner: localizing the field adds its column to the locales table and creates
  its locales link tables; its links stay the default locale's. Unlocalizing drops
  both in one destructive step that counts the links per locale. Removing a locale
  deletes its links with its rows; changing the default swaps links as it swaps
  values. A localized relation that becomes a localized many-to-many field moves each
  locale's ID into the locales link table, as ADR 0019 moves the default's.

**Note, 2026-12-10 (filling a translation from another locale).** Strapi's "Fill in
from another locale", built in the admin only:

- *Where.* "Fill from another language…" in the editor's locale switcher opens a dialog
  that chooses the locale to copy from (the default locale first, else the first with
  something to copy), and an empty translation (the locale is Missing) offers "Fill it
  from English?" in a banner. It works in any locale, the default included, wherever
  the user may edit the locale on view.
- *What it does.* It sets the form's values of every localized field from the other
  locale's own values, as unsaved changes: the editor reviews and saves, through the
  ordinary save. Where a field here has a value of its own that differs, the dialog
  asks: fill only the empty fields (the default) or replace them all; with nothing to
  overwrite, it fills at once.
- *What it copies.* Values as stored: rich text, relations and media IDs, and lists with
  their items' `_key`s (question 3). A field the other locale has not translated is left
  alone rather than emptied. Shared fields are not touched. A field the role may read but
  not change (ADR 0043) is left alone, and inside items a read-only sub-field keeps the
  value the same item has in this locale, or none in a new item, as restoring a version
  does (`keepLocked`), so the server accepts the save. Hidden fields are already absent
  from what the editor receives, inside items too, and the server keeps their values by
  `_key`. A localized slug is copied like any value; the editor may empty it to have it
  made from the translated title.
- *No new API.* The editor already receives every locale's values of the localized
  fields (`values`, for compare and "Copy from English"), so filling reads nothing more
  and nothing new reaches the browser. Scripts and agents already can: a read with
  `?locale=en&fallback=false` or `?locale=*`, then a `PATCH` with `?locale=el`, in REST,
  the local API and MCP alike; docs/localisation.md shows how. A copy endpoint would be
  a second write path with its own permission and field-rule checks for no new power.

**Note, 2026-12-10 (compare side by side).** This replaces the phase 2 note's *Compare*
decision ("under each localized input rather than in a second pane"). That choice was made
because two half-width inputs did not fit the editor's narrow column; the editor now
measures its own width (`useEditorRoom`, ADR 0032's note of the same day), so it can use
two columns where they fit and keep the stacked compare where they do not. The owner
asked for side by side and agreed to this design:

- *When.* While the editor compares and has room for two columns of at least 420 px
  (`compareFits`: 2 × 420 + 32 px between + the card's padding, so from about 1230 px of
  window with the sidebar open). The page takes the wide width. Below that, and on
  phones, compare is stacked under each input as before, with the "Comparing with …"
  chip.
- *Rows.* Each field is one row: on the left the input of the language edited, as
  always (errors, comment buttons, rules and read-only fields unchanged); on the right
  the other language's value, read-only, in the shape its input gives it (rich text
  formatted, related records by title, files by name and thumbnail, a select by its
  label), with **Copy from …** where the field can change and the values differ. The
  title in the header is a row too. Groups and blocks draw each item's card on the left
  and its counterpart on the right, matched by `_key` (copies and fills keep keys), open
  while the card on the left is open; an item the other language lacks shows a quiet
  "Not in …" placeholder, and items only the other language has are listed under it.
  Two lists that share no key at all were written apart in each language, as sample
  content often is, and line up by place instead. Tabs need nothing: both columns are in
  the tab's panel. Shared fields span both columns once, with their "Same in every
  language" mark. Hidden fields are hidden in both, since the row is.
- *Copy.* It copies the stored value, items with their keys, as an unsaved change, and
  puts the cursor in the field; replacing a value can be undone from the toast (⌘Z).
- *Column heads.* Sticky over the columns: "English · editing" and "Ελληνικά ·
  read-only", the latter a menu of the other languages on sites with more than two, and
  Stop comparing.
- *Room.* Starting compare closes the details rail (without changing the user's saved
  choice) and the live preview. Opening either again while comparing, including from a
  comment button, shows compare stacked, as a narrow editor does; closing it brings the
  columns back. This is the simplest rule that never hides the rail or the preview
  someone asked for, and needs no new state.
- *Keyboard and screen readers.* The right column has no inputs and no ids of its own;
  its only focusable elements are the Copy buttons ("Copy from English into Tagline"),
  so Tab goes down the rows, the input then its Copy. Each value is a group named with
  its language ("Tagline, English") and carries `lang` and `dir`; links in rich text are
  drawn but not focusable.
- *Media.* The editor receives the library items of every locale's values
  (`documentMedia` takes the `values` it already sends), so the right column names the
  other language's files. Nothing else new reaches the browser.
- *Left for later.* Editing both languages at once (two editable columns, one save per
  locale) is not built: it needs two forms, two versions to check and two sets of
  errors.

## Alternatives considered

- **Document per locale** (Strapi 5's rows per locale, Sanity's document plugin). `id` stops
  being one record, the same problem ADR 0024 rejected for draft rows: every relation column,
  link table and version subject ID would have to say which locale it means, and shared fields
  must be synced by copying. The `_locales` filter covers "only in one market"; content that
  truly differs per market can still be modelled as separate records with a `locale` field.
- **Every locale in the side table, the default included** (Payload's SQL layout). One code
  path, but turning a field on moves its data, the main table loses its values for BI tools,
  and every read needs a join.
- **A column per locale** (`title_en`, `title_de`). No joins, but adding a locale changes every
  localized table, and a site with ten locales and twenty fields has two hundred columns.
- **JSON objects in the column** (`{"en": …, "de": …}`, Contentful's API shape, Payload on
  MongoDB). Loses real indexes, unique checks and the type of each column (ADR 0004).
- **Localized sub-fields inside a shared list.** Values keyed by locale inside each item make the
  items' JSON, validation paths and reference index much harder. Revisit if sites ask.

## Consequences

- Every query builder that names a field's column must ask whether it is localized and which
  join holds it: list, filter, sort, search, expand, unique checks, references, copies to the
  published table, backup's table list. This is the bulk of the cost.
- Snapshots of localized records grow with the number of locales.
- Changing `DefaultLocale` is possible but rewrites data; the docs should say to choose it once.
- The media library's alt text and titles are not localized; a localized media field can pick
  a different image per locale. Library alt text per locale is a later step.
- Model labels (`schema.Label`, help text) stay in one language; translating them belongs with
  the interface language picker.

**Migration of existing data.** None is needed. Add `Config.Locales` with the language the
content is already in as the default, mark fields `schema.Localized`, and the plan is safe:
existing values become the default locale, the API without `?locale` answers as before, and old
versions read as the default locale. Sites that modelled locales by hand keep working; moving
them is an app-level script, with a guide in docs/localisation.md.

**Cost and phases.** L in all.

1. Storage and API (M–L): config and registry rules, side tables and planner steps, reads with
   fallback, `*`, writes, filters, sorting, search, expansion, unique checks, references,
   versions, drafts with whole-record publishing, hooks, OpenAPI and TypeScript, the sample app
   (`articles` in English and Greek), docs/localisation.md.
2. Admin (M): switcher, fallback hints, copy, missing and out-of-date marks, compare pane, list
   filter, `Locales` on roles in the matrix.
3. Later, each its own step: per-locale publishing and scheduling, media alt text per locale,
   translated model labels.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **Keep the default locale in the main table and other locales in `<collection>__locales`?**
   Recommended: yes. Turning localisation on moves no data, single-language reads need no join,
   and SQL tools still see the main language. The price is a data swap if the default changes.
2. **Publish all locales together in phase 1, per locale later?** Recommended: yes. One publish
   version, no change to ADR 0024's tables or permissions. Per-locale publishing (Strapi and
   Contentful have it) is real value for translation teams but doubles the publish states.
3. **Localize lists only as a whole field, not per sub-field?** Recommended: yes for now.
   "Copy from English" keeps `_key`s, so a page's sections can be translated without retyping.
4. **Limit roles by locale role-wide, with shared fields counting as the default locale?**
   Recommended: yes, close to Contentful, where unlocalized fields live in the default
   locale. Per-collection locale limits can be added later
   without changing stored roles.
5. **Move localisation from "Later" into milestone 1, phases 1 and 2, after the schema plan
   files?** Recommended: yes; phase 3 stays in "Later".

## Note, 2026-12-09: equality without scans

The `OR` of conditions above covers both sides of the join between the main table and the
locales table, so neither PostgreSQL nor SQLite answers it from an index: with 10,000
articles, every Greek slug lookup and every unique check scanned both tables. `eq` and `in`
are now `id IN` a union of lookups on the tables themselves, one per locale in the chain,
each keeping a match only where no earlier locale has a value:
`SELECT record_id FROM side WHERE locale = 'el' AND slug = ? UNION ALL SELECT id FROM main m
WHERE slug = ? AND NOT EXISTS (SELECT 1 FROM side WHERE record_id = m.id AND locale IN ('el')
AND slug IS NOT NULL)`. Results are the same; the indexes listed under unique values answer
each part. See docs/localisation.md.

## Note, 2026-12-09: interface language

The admin's interface language never chooses the content locale; the two are separate
([ADR 0036](0036-admin-languages.md), section 8). This replaces any line here that suggests
the editor's content locale follows the interface.

The owner accepted the decisions of the note on filling a translation on 2026-12-10, including
copying a localized slug like any other field.

The owner accepted the side-by-side compare decisions above on 2026-12-10.

## Note, 2026-12-22: media alt text per locale (phase 3)

The media library's alt text, and the caption media items gained, are per locale as
[ADR 0055](0055-what-rebuilding-a-real-site-found.md) section 6 designs it, on this record's
design for fields: the default locale's in `pannier_media`, the others in
`pannier_media_locales` (`NULL` is "not translated"), read along each locale's chain, `*`
for every locale, versions in the `*` shape naming `alt.de`, and the planner's delete and
swap steps. The consequence above, "the media library's alt text and titles are not
localized", no longer holds for alt text and captions; file names stay shared. What
differed is in ADR 0055's note of the same day. Per-locale publishing and translated model
labels remain for later.
