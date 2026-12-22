# Content in several languages

Pannier stores content in several locales field by field: a field marked
`schema.Localized` holds a value per locale, and every other field is shared by all of
them. The design is in [ADR 0029](adr/0029-content-localisation.md). This guide covers
storage and the APIs (phase 1) and the admin (phase 2).

This is about content. The admin's own interface is translated separately
([translating.md](translating.md)).

## Set up

List the locales in `pannier.Config`, and mark the fields that differ by language:

```go
var Articles = &schema.Collection{
	Name: "articles", Singular: "Article", Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Localized),
		schema.Slug("slug", "title", schema.Unique, schema.Localized),
		schema.RichText("body", schema.Localized),
		schema.Relation("author", "authors"), // shared
		schema.Media("cover"),                // shared
	},
}

var Pannier = pannier.MustNew(pannier.Config{
	Collections: []*schema.Collection{Authors, Articles},
	Locales: []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "es", Label: "Español"},
		{Code: "de", Label: "Deutsch"},
		{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "de"},
		{Code: "fr", Label: "Français", Fallback: schema.NoFallback},
	},
	DefaultLocale: "en", // the first locale when left out
})
```

Then run `pannier:migrate`. It creates `articles__locales` (and
`articles__published__locales` for a collection with drafts); existing values stay
where they are and become the default locale's.

- **Codes** are BCP 47 tags in their canonical form (`es`, `pt-BR`), at most 35
  characters. **Labels** are shown as written, so write each language's own name.
- **Fallback.** A locale without a value for a field reads its `Fallback`'s value,
  then that locale's fallback's, and finally the default locale's. `Fallback` defaults
  to the default locale; `schema.NoFallback` turns fallback off for one locale. A chain
  may have at most three locales after the one asked for, and no cycles.
- **What may be localized.** Any field with a column, many-to-many fields
  (`schema.Relations`: each locale has its own list of links), and groups and blocks
  as a whole field (each locale has its own list; a sub-field cannot be localized on
  its own). A localized slug needs a
  localized source; a shared slug may follow a localized title, and then uses the
  default locale's title. A collection cannot have a field named `locales`.

The registry refuses each of these mistakes when Pannier starts, naming the locale or
field.

## Where values are stored

The default locale's values stay in the collection's own columns, so a site with one
language reads without a join and SQL tools still see the main language. Every other
locale is a row of `<collection>__locales`: `record_id`, `locale`, a nullable column
per localized field and the row's own `updated_at` and `updated_by`. Null is "not
translated". A row whose values are all null is removed.

A localized many-to-many field keeps the default locale's links in its usual link
table, `<collection>__<field>`, and the other locales' in
`<collection>__locales__<field>`: `record_id`, `locale`, `target_id` and `position`,
one row per link. Its column in `<collection>__locales` is a boolean, true when the
locale has its own list, so an empty list in German ("no tags in German") is a value
and does not fall back; null is "not translated". Deleting a related record that is
linked in any locale is refused, as before, naming the records that use it.

## Reading

```
GET /api/v1/articles/0193…?locale=de
{"id": "0193…", "title": "Hallo", "slug": "hallo", "body": {…English body…},
 "author": "0193…", "_locale": "de", "_locales": ["en", "de"], "_fallback": {"body": "en"}}

GET /api/v1/articles/0193…?locale=de&fallback=false
{… "title": "Hallo", "body": null, …}

GET /api/v1/articles/0193…?locale=*
{… "title": {"en": "Hello", "es": null, "de": "Hallo", "de-AT": null, "fr": null}, "_locale": "*", "_locales": ["en", "de"]}
```

- Without `?locale=`, reads return the default locale, as before. A collection
  without localized fields ignores `?locale=` and has none of the keys below.
- `_locale` is the locale asked for; `_locales` lists the locales the record has
  values in, in the order of `Locales`, the default always among them; `_fallback`
  names each field whose value came from another locale, so a page can set `lang` on
  it, or `"default"` for a site string that reads as its default from Go
  ([strings.md](strings.md)).
- `?fallback=false` returns `null` for a field the locale has no value of (an empty
  list for a group, blocks or many-to-many field).
- A localized many-to-many field falls back as a whole list: German without its own
  tags reads the English tags, and `_fallback` names it.
- `?locale=*` returns every configured locale for each localized field, `null` where
  untranslated, and no `_fallback`. A localized relation, many-to-many or media field
  cannot be expanded with `*`; ask for one locale.
- An unknown locale is a 422 keyed `locale`.
- `?version=` and `?at=` take `?locale=` too: a version holds every locale.

### Filters, sorting, search and expansion

They all use the locale asked for, compared on the value a read returns (after
fallback). `filter[slug]=hallo&locale=de` finds the article whose German slug is
`hallo`, or, without a German slug, whose English one is. `eq` and `in` look the value
up in each locale of the chain, in the locales table and then in the collection's own,
and keep a match only where no earlier locale has a value of its own. On a unique field
(a slug) each lookup uses an index: the unique index on `(locale, field)` in the locales
table, the field's own unique index, and the locales table's primary key. A field with
no index of its own (one that is not unique) is scanned, as it is in the default locale.
Ranges, `contains`, `starts` and sorting compare the resolved value and may scan.

`search` with `?locale=*` matches the title in any locale: `?locale=*&search=hola`
finds an article whose Spanish title has "hola" in it, whatever its English title. It
scans the locales table besides the collection's own, as a search scans anyway.

`_locales` filters by the locales a record has values in:

```
GET /api/v1/articles?filter[_locales]=de                 translated into German
GET /api/v1/articles?filter[_locales][any]=de,es         German or Spanish
GET /api/v1/articles?filter[_locales][all]=de,es         both
GET /api/v1/articles?filter[_locales][none]=de           missing in German
```

`expand` and paths through a relation (`filter[author.name]`) read the related record
in the same locale. Filters on a localized many-to-many field (`filter[tags][any]=…`,
`filter[tags.name]=Geschichte`, `filter[tags][null]=true`) compare the list the locale
reads, its own or the one it falls back to.

## Writing

```
PATCH  /api/v1/articles/{id}?locale=de    {"title": "Hallo"}
PATCH  /api/v1/articles/{id}?locale=*     {"title": {"de": "Hallo", "es": "Hola"}}
POST   /api/v1/articles?locale=*          {"title": {"en": "Hello", "de": "Hallo"}}
DELETE /api/v1/articles/{id}/locales/de   → 200, the record in German, now all fallback
```

- A write in a locale sets that locale's values of localized fields. **Shared fields
  in the same body change for every locale.** A localized slug is made from the
  locale's own title, from Latin letters only: a title in Greek or Cyrillic makes no
  slug, so that locale reads the default locale's slug until one is written. A field set to `null` in a locale removes its translation, so it
  falls back again.
- With `?locale=*`, localized fields take objects keyed by locale; a locale left out
  keeps its values. Errors are keyed by path: `{"errors": {"title.de": ["…"]}}`, and
  inside lists `sections.de.0.heading`.
- `Required` applies to the default locale, and to a locale with `NoFallback` once
  the record has a value in it. Elsewhere a missing value is a missing translation,
  not an error. A collection with drafts checks it on publish, as before.
- **Unique values are unique per locale**, compared as reads resolve them: a German
  slug may not equal another record's German slug, nor its English slug when that
  record has no German one, because `filter[slug]=x&locale=de` would then find both.
  The error names the locale when it is not the one written ("The slug has already been
  taken in Deutsch.").
- `DELETE …/locales/{locale}` removes a translation. The default locale cannot be
  removed; delete the record instead.
- Writes without `?locale=` write the default locale, so existing clients and the
  admin work unchanged.

- **Copying one locale into another** from a script or an agent needs no endpoint of its
  own: read the record with `?locale=en&fallback=false` (or `?locale=*`), take the
  localized fields you want, and write them with `PATCH …?locale=fr`. Items keep their
  `_key`s when sent back as read. The local API does the same with `Locale` and
  `Fallback`, and so does MCP with `get_record` and `update_record` and their `locale`.

### Versions

One write is one version, whatever locales it touches. The snapshot holds every
locale, each localized field in the `?locale=*` shape. `Changed` names a localized
field with its locale (`title.de`) and a shared one plainly (`author`). Restoring a
version brings back every locale. Versions written before a field was localized read
as the default locale's value.

### Drafts

Phase 1 publishes a record with every locale at once: one `publish` version, the
locales copied to `<collection>__published__locales` with the record, under the
existing `publish` permission. Publishing one locale on its own is phase 3.

### Roles

A role may be limited to some locales (`Locales`; empty means all). It may then
create, update and publish only those locales' values. Shared fields, creating,
deleting and publishing a record count as the default locale, so a "German
translators" role edits German text and nothing else:

```sh
go run . pannier:role translators --label "German translators" \
  --allow articles=read,update --locales de
```

The refusal keeps a reason: "The German translators role may not edit English." Reads
are not limited, and collections without localized fields are not limited either. A
custom `Authorization` (ADR 0016) may implement `access.LocaleAuthorizer`
(`DecideLocale`) to decide locales itself; otherwise the roles decide them.

### Hooks

`store.Event.Locale` is the locale a write was made in: the default locale's code
unless the write named another, and empty for `?locale=*`, a publish, a delete and a
schedule. `Values` then hold that locale's values with the shared fields, or for `*`
each localized field as an object keyed by locale. See [hooks.md](hooks.md).

## From Go

```go
articles := pannier.From(r).Site().Collection("articles")
a, err := articles.Locale("de").Where("slug", pannier.Eq, slug).First(r)
missing, err := articles.Where("_locales", pannier.None, "de").List(r)
strict, err := articles.Locale("de").Fallback(false).Get(r, id)

writer := pannier.From(r).Viewer(r).Collection("articles")
_, err = writer.Locale("de").Update(r, id, map[string]any{"title": "Hallo"})
_, err = writer.DeleteLocale(r, id, "de")
```

`Locale("*")` reads and writes every locale, with each localized field a
`store.ByLocale`. The store has `CreateIn`, `UpdateIn` and `DeleteLocale`, and
`ReadOptions` and `ListOptions` take `Locale` and `NoFallback`.

## In the admin

With two or more locales the admin edits every one of them. With one locale, or
none, nothing below appears.

- **The locale switcher** sits beside the record's status in the editor's header. It
  lists each locale by its label, as written, and marks a locale **Missing** (the
  record has no values in it) or **Out of date** (a later save changed a localized
  field's value in the default locale, such as `title.en`, after the locale was last
  saved; the hint names the fields). The locale is in the address, `?locale=fr`, and so
  in previous and next, the way back to the table, versions and the command palette's
  and pickers' searches. Without it the editor shows the default locale. A new record
  starts in the default locale; translate it once it is created.
- **Editing in a locale.** Localized inputs show and save that locale's own values
  (a localized many-to-many field has its own picker per locale),
  through the same save as before with `?locale=`. Shared fields carry a quiet "Same in
  every language" mark, and saving in another locale sends only the shared fields you
  changed. Out of date shows as a banner that names the fields, with "Compare with
  English".
- **Untranslated inputs** are empty and show the value they fall back to, greyed:
  "From English: …", with **Copy from English** to start the translation from it. An
  empty title shows its fallback in the heading. Copying a group or blocks field copies
  its items with their `_key`s. Clearing a translated input sends `null`, so the field
  falls back again (a switch is a value, so it is never cleared). In the default
  locale, a field that has a value only in another locale shows that one the same way.
- **Filling a translation from another language.** In the switcher, **Fill from another
  language…** opens a dialog: choose the language to copy from (the default language
  first), and it copies every localized field's value from it into the form, as unsaved
  changes you review and then save; nothing is saved by itself. Where fields here already
  have values of their own it asks first, **Fill only the empty fields** (the default) or
  **Replace them with the English values**, and names those fields. A translation with no
  values at all offers it in a banner: "This translation is empty. Fill it from
  English?". The fill copies rich text and relations as stored, and groups and blocks
  with their items' `_key`s, so compare and a later save line the items up across
  languages. It leaves alone shared fields, fields the role may read but not change (ADR
  0043; inside items, a read-only sub-field keeps the value the same item has here, or
  none), and fields the other language has not translated. Hidden fields never reach the
  browser, so they are never copied; the server keeps their values by `_key`. A localized
  slug is copied too: edit it, or empty it to have one made from the translated title.
- **Compare** (in the switcher, "Compare with …") shows another language beside the one
  you edit. Translating is editing, so it stays the editor: Preview, Details and the save
  bar stay. Where the editor has room for two columns (a laptop or wider, with the
  details rail and the preview closed; starting compare closes them), each field is one
  row: your language on the left, editable, and the other on the right, read-only, as
  its input shows it (rich text formatted, related records by title, files by name),
  with **Copy from …** to copy that one field (undo from the toast), and a quiet "Not
  translated yet" where your language has no value of its own. The title, groups and
  blocks line up too: each item is one row with both cards, matched by its `_key`
  (which copies and fills keep), and an opened item's fields stay level with their
  inputs. Where the other language lacks an item it shows the hatch ("Not in English");
  an item only the other language has is a row of its own, with the hatch on your side
  ("Not in Français yet"). Shared fields span both columns once, with their "Same in
  every language" mark. A sticky header names the columns, with a rule between them
  only as tall as their text, switches the language on the right on sites with more than
  two, and stops comparing. In a narrow window, or with the details rail or the preview
  open, compare shows the other value under each input instead. Comparing versions is a
  read-only mode of its own, in the language on view: see
  [Comparing versions](admin-layout.md#comparing-versions).
- **Roles limited to locales.** For a role whose `Locales` leave out the default
  locale, shared fields are read-only, with the reason ("The German translators role
  may not edit English."), and so is the whole record in a locale the role may not
  edit. The Roles page has a **Languages** choice per role: every language (the
  default), or only some.
- **The table** has a locale picker, which shows (and searches, filters and sorts)
  that locale's values, greying those that fell back, and a **Missing in …** filter,
  `filter[_locales][none]=fr`.
- **Titles** in the command palette, relation pickers and fields, "used by", previous
  and next, the dashboard's schedules and Activity are the record's title in the
  page's locale, else its fallback, else any locale that has one, so a Spanish-only
  article is not "Untitled" in English.
- **The command palette** searches titles in every locale, since reads are not limited
  by locale: searching a Spanish title from the English admin finds the article. A match
  shows the title that matched, names its language when it is not the one on view
  ("Articles · Español"), and opens the editor in it. Record pickers search the page's
  locale.
- **What changed**, in the history, Home's recent activity and Activity, names a
  localized field with its language: "Slug (Français)" for `slug.fr`.
- **Duplicate** copies every locale, adding " (copy)" to each title.

## Generated types

OpenAPI gets a `Locale` schema (the codes), a `locale` parameter on reads and writes
(the codes and `*`), `fallback` on reads, `_locale`, `_locales` and `_fallback` on each
localized record, `<Type>AllLocales` and `<Type>AllLocalesInput` for `?locale=*`, and
the `DELETE …/locales/{locale}` operation. TypeScript gets the same:

```ts
export type Locale = "en" | "es" | "de" | "de-AT" | "fr";
export interface Article extends SystemFields, DraftFields, LocaleFields { … }
export type ArticleAllLocales = AllLocales<Article, ArticleLocalized>;  // title: ByLocale<string>, …
export type ArticleAllLocalesInput = AllLocalesInput<ArticleInput, ArticleLocalized>;
```

Applications without localized fields get exactly the types they had.

## Changing the locales later

`pannier:migrate` plans each change:

| Change | Plan |
| --- | --- |
| A field becomes localized | Safe: create the locales table if needed and add the column. Existing values are the default locale's |
| A field stops being localized | Destructive: drop its column from the locales table, counting the values per locale. The default locale's values stay |
| A many-to-many field becomes localized | Safe: create `<collection>__locales__<field>` and add its column to the locales table. Existing links are the default locale's |
| A many-to-many field stops being localized | Destructive: drop its locales link table and column, counting the links per locale. The default locale's links stay |
| A locale is removed | Destructive: delete its rows and its links, counting them |
| A locale is added, or a fallback changes | Nothing to apply |
| `DefaultLocale` changes | Risky: swap the old and new default's values between the collection's columns and the locales table. A record with no value in the new default keeps the old one, so nothing disappears |
| A localized field's kind changes | The usual rules ([ADR 0019](adr/0019-value-formats.md)), applied to both columns; a localized relation that becomes many-to-many moves each locale's link into its link table |

## Not yet

- Removing a translation from the admin (`DELETE …/locales/{locale}`); clear its
  inputs instead, or use the API.
- Slugs made from non-Latin titles: Pannier's slugs are ASCII, so a title in Greek or
  Cyrillic makes no slug by itself; give one.
- Per-locale publishing and scheduling (phase 3). Model labels are translated per admin
  language, not per content locale ([translating.md](translating.md), "Your own labels").
  The media library's alt text and captions are per locale since 0.6
  ([media.md](media.md#alt-text-and-captions-in-each-language)).
