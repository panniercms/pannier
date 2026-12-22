# Collections

A collection is a kind of content, written in Go: its fields, and how it behaves. Pannier
makes the database tables, the REST API, the permissions and the admin from it.

Collections live in [`app/content/content.go`](../app/content/content.go):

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
| `schema.RichText` | Formatted text: headings, lists, links ([format](rich-text.md)) | `{"type": "doc", …}` |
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
| `schema.Media` | The ID of a file in the media library ([media](media.md)) | `"0192…"` |
| `schema.Group` | A list of items with the same sub-fields, such as FAQ entries | `[{"_key": "…", "question": "…"}]` |
| `schema.Blocks` | A list of items that each take one of several shapes (`schema.Block`) | `[{"_key": "…", "_type": "hero", …}]` |

Files live in one media library, on a Laravel Go storage disk (`public` by default).
Editors upload and describe them on the admin's Media page; the API serves them at
`/api/v1/media`. See [docs/media.md](media.md).

A `schema.Relations` field keeps its links in a table of its own,
`<collection>__<field>`, which `pannier:migrate` creates. A record that others link
to cannot be deleted until the links are removed. A multi-select keeps its values the
same way, so `filter[topics][any]=news` uses an index on both databases
([ADR 0041](adr/0041-editor-rules.md)).

Pannier indexes what its own lists use: creation and edit times, unique fields,
relations and media. Mark a field your site filters or sorts by with `schema.Indexed`,
such as `schema.DateTime("date", schema.Indexed)`, and `pannier:migrate` adds an index on
it. Index only fields your queries use: each index takes disk space and work on every
write ([ADR 0048](adr/0048-field-indexes.md)).

## Single documents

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
[docs/api.md](api.md#single-documents).

## Drafts

Mark a collection `Drafts: true` and saves stay off the site until they are published.
Reads return the published copy; `?draft=true` with a token that may preview returns
the working copy. Publishing can be scheduled, which needs Laravel Go's scheduler
running (`go run . schedule:work`). In the admin, each record shows Draft, Published or
Changed; the editor saves (⌘S) or publishes (⌘⇧↵), offers to publish the unpublished
records it links to, and schedules. See
[docs/api.md](api.md#drafts-and-publishing).

## Groups and blocks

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
[docs/api.md](api.md#groups-and-blocks). The sample app's `pages` collection, in
[`app/content/content.go`](../app/content/content.go), is a working example: hero, text,
gallery and featured-articles blocks, and an FAQ.

In the admin, each item is a card that folds to one line (the block type and its first
text), with buttons to move, duplicate and remove it; removing offers Undo. Sub-fields
use the same inputs as top-level fields, so rich text, media and relations work inside
items. Errors show under the sub-field they are about, and the unsaved-change marks show
which items and sub-fields changed.

## Laying out the editor

These field options arrange the admin's editor and change nothing else (storage, the
API and the generated types stay the same):

| Option | Effect |
| --- | --- |
| `schema.Section("Pricing")` | Puts the field in a card with that title; fields with the same section share it. Fields without one share the first, untitled card. |
| `schema.Sidebar` | Draws the field in the right column beside the editor, for fields that organise a record (tags, author, date). On narrow screens it goes at the end of the form. |
| `schema.Collapsed` | While empty, the field is a small "+ Label" button under its card; a click opens it. Not for required fields. |
| `schema.PageLayout` | On the blocks field that is a page's main content: its records open in Preview, with an outline of the blocks or one block's fields beside the live preview ([docs/preview.md](preview.md#preview-for-a-page-the-outline)). |

The sample app's articles use the first three, and its pages the last. See
[docs/admin-layout.md](admin-layout.md).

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
never does more than its user. See [ADR 0015](adr/0015-roles-are-data.md).
