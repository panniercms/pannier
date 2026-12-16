# 41. Editor rules: conditional fields, tabs, multi-select and reverse relations

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on collections as values
([ADR 0003](0003-collections-are-runtime-values.md)), the planner
([ADR 0005](0005-plan-and-apply-for-collection-tables.md)), versions
([ADR 0007](0007-versions.md)), the REST API and OpenAPI ([ADR 0009](0009-rest-api.md)), value
formats ([ADR 0019](0019-value-formats.md), which it amends for multi-select), the admin's
identity and layout ([ADR 0022](0022-admin-identity.md),
[docs/admin-layout.md](../admin-layout.md)), the delivery API's filters
([ADR 0023](0023-delivery-api.md)), drafts ([ADR 0024](0024-drafts-and-publishing.md)), groups
and blocks ([ADR 0025](0025-repeatable-groups-and-blocks.md)), localisation
([ADR 0029](0029-content-localisation.md)) and forms
([ADR 0034](0034-forms-and-submissions.md), whose deferred conditional logic should use the
same rules). Item 5 of the comparison with Tenon (another CMS) and
[ideas #28](../ideas.md).

## Context

Developers compare field options line by line, and editors live in long forms. Four gaps
show up first:

1. **Fields that only matter sometimes.** "Video URL" when the type is Video, "End date" when
   "Runs several days" is ticked, "Discount code" when a price is on offer. Today such a field
   is always shown and cannot be required only then; developers write a `BeforeWrite` hook per
   case, and the admin cannot hide anything.
2. **Long forms.** A product with content, pricing, media, search engine fields and settings is
   one long column of cards. Sections and the right column help, but there are no tabs.
3. **A select with several values.** Topics, audiences, days of the week. Today that is a
   relations field to a collection of five fixed options, or JSON.
4. **"What points at this?"** An author's page wants their articles; a tag its records. The
   API's filters answer it (`filter[author]=…`), and the admin shows "Used by", but a record
   cannot carry the list as a field, and the admin cannot show it as part of the form.

Two smaller ones: fields that fit side by side (first and last name, a price and its
currency) take a whole row each.

### What exists today

Found in the code on 2026-12-09:

- **Layout options** (`schema.Section`, `schema.Sidebar`, `schema.Collapsed`) place
  top-level fields in cards, the right column or behind a "+ Label" button. They change no
  storage; the registry refuses them on sub-fields and refuses a required collapsed field.
  The SEO fields sit in their own card (`schema.SEOSection`, "Search engines").
- **Filters** (`store/filter.go`) have one operator vocabulary per kind: `eq`, `ne`, `in`,
  `nin`, `lt`, `lte`, `gt`, `gte`, `contains`, `starts`, `null`, and `any`, `all` and `none`
  for many-to-many, with the list per kind in one place. The local API's `Where` uses the
  same names.
- **Many-to-many** values live in a link table per field (and published and localized link
  tables), shown in the API as an array; `any`, `all` and `none` work on them, as do
  per-locale lists since ADR 0029's note on localized many-to-many fields.
- **Kind changes** are planned field by field with Converted and Refused rows (ADR 0019's
  note of 2026-12-08), including "relation → relations".
- **"Used by"** (`Store.UsedBy`) lists the records whose relations, link tables or items (the
  references index) point at a record, limited to what the reader may read.
- **ADR 0034** deferred conditional logic in forms: "it needs the same rules in the browser
  and on the server, a design of its own".
- The admin has unit tests (`npm test`, Vite+), and Go has golden-file tests.

### What others do

From memory unless a link is given; marked where it matters.

- **Tenon**. `condition`: JSON rules that the admin
  and the server both evaluate. Tabs, fieldsets, half widths. `select` with `many`. `join`, a
  read-only list of the documents that point at this one.
- **Payload** (from memory). `admin.condition` is a function `(data, siblingData) => boolean`
  run in the browser only; hidden values are kept and validated as usual. Tabs are layout,
  except named tabs, which nest their fields under an object key (so a tab changes storage).
  `admin.width` and `row` for side-by-side fields. `select` with `hasMany` stores values in a
  side table on SQL databases. The `join` field is virtual and paginated (`defaultLimit` 10,
  `hasNextPage`).
- **Sanity** (from memory). `hidden` and `readOnly` callbacks in the Studio only; values are
  kept. Field groups appear as tabs; fieldsets with `columns`. Arrays of strings with a list
  of options for multi-select. References are one-way; "what refers to this" is a query.
- **Directus** (from memory). Field conditions written in its filter rule syntax set a field
  hidden, read-only or required, or change its options; a "clear hidden value on save"
  setting. One-to-many is an alias field over the other side's foreign key (the reverse
  relation). Tabs and groups as interfaces. Half and full widths.
- **Strapi** (from memory). Conditional fields in version 5, written in JSON Logic, controlling
  visibility in the admin.

*What Pannier takes:* one rule language checked on both sides (Tenon), written in the filter
vocabulary people already know (Directus); tabs as layout only (Sanity, Payload's unnamed tabs);
a side table for multi-select (Payload); a virtual, paginated reverse list (Payload's join).
*What it does differently:* hidden values are cleared on save, which is safe because every save
is a version and the old value can be restored.

## Decision

Four features in four phases, each useful alone. Tabs and widths change no storage; rules
change what a write keeps; multi-select is a stored format (ADR 0019); reverse fields store
nothing.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | Tabs (`schema.Tab`) and half widths (`schema.Half`) | S, about 1 week |
| 2 | Conditional fields: `schema.When`, `schema.RequiredWhen`, the rule language in Go and TypeScript with shared test vectors, clearing on save, OpenAPI | M, about 2 weeks |
| 3 | Multi-select: `schema.Select(…, schema.Many)` in a side table, filters, localisation, kind changes | S–M, about 1 week |
| 4 | Reverse fields: `schema.Reverse`, read-only, paginated, in the admin | S–M, about 1 week |

Costs follow `docs/ideas.md` (S = days, M = 1–2 weeks, L = more) and include SQLite and
PostgreSQL tests, the admin (every string through `t()`), docs and golden files.

### 1. Conditional fields

```go
schema.Select("type", []string{"article", "video", "gallery"}, schema.Required),
schema.URL("video_url", schema.Required, schema.When(schema.Eq("type", "video"))),
schema.Boolean("multi_day"),
schema.Date("ends_on", schema.When(schema.Eq("multi_day", true))),
schema.Decimal("price", 2),
schema.Text("offer_code", schema.RequiredWhen(schema.Gt("price", "0"))),
```

**One rule language.** A rule is a small JSON value, written in Go with helpers and stored in
the registry as JSON:

```json
{"field": "type", "op": "eq", "value": "video"}
{"and": [{"field": "type", "op": "in", "value": ["video", "gallery"]}, {"field": "/published_on", "op": "null", "value": false}]}
{"or": [ … ]}
{"not": { … }}
```

- **Operators are the filter operators** of ADR 0023, with the same list per kind
  (`store/filter.go`): `eq`, `ne`, `in`, `nin`, `lt`, `lte`, `gt`, `gte`, `contains`, `starts`,
  `null`, and `any`, `all` and `none` for many-to-many and multi-select. A developer who knows
  `filter[type][eq]=video` already knows the rules, and one table says what each kind allows.
  `and`, `or` and `not` combine them, nested at most four deep.
- **Values are compared by the field's kind**, as filters compare them: decimals as exact
  numbers (`"10.50"` equals `"10.5"`), dates and times as instants, selects and text as
  strings (case-sensitive), relations by ID, booleans as booleans. `null: true` is "empty":
  `null`, `""`, an empty list or an empty rich text document.
- **What a rule may name.** A plain name is a sibling: another top-level field for a top-level
  field, another sub-field of the same item for a sub-field. A name starting with `/` is a
  top-level field of the record, so an item's field can follow the record's type. Rich text,
  JSON, groups and blocks may only be tested with `null`. Links (ADR 0040) with `null` and
  `eq` on their `type`.
- **Checked at startup**: unknown names, an operator the kind does not allow, a value that is
  not valid for the field (an option a select does not have), a rule that names its own field,
  and **cycles** (A shown when B is set, B shown when A is set). A title field, a slug's source
  and a required unique field cannot have a rule.
- **Localized fields.** A rule reads the value the record has in the locale being written or
  shown, after fallback (ADR 0029). A shared field shown only when a localized field has a value
  may therefore be shown in one language and not another; the admin shows it in the locales
  where its rule holds, and the server clears it only when the rule holds in none.

**`When` and `RequiredWhen`.**

- `When(rule)` shows the field only while the rule holds. While it does not, the field is
  **hidden**: left out of the admin's form, skipped by validation (including `Required`), and
  cleared on save (below). `Required` on such a field means "required when shown".
- `RequiredWhen(rule)` keeps the field shown and makes it required only while the rule holds.
  The admin marks it required as soon as the rule holds.

**Hidden values are cleared on save.** Three choices were weighed:

| | Kept | Cleared on save | Skipped by validation only |
| --- | --- | --- | --- |
| API reads | stale values (a video URL on an article) that front ends must know to ignore | what the form shows | stale values |
| Switching type back | value still there | value gone from the record, still in history | value still there |
| Server work | none | one rule check per write | one rule check per write |

**Recommended: cleared on save**, with validation skipped for hidden fields. A record then
means what its editor saw, front ends and agents never read a value that does not apply, and
because every save is a version, the cleared value is one click away in history. The rules
are:

- On every write (admin, REST, local API, agents), after the input is merged with the stored
  record, the store evaluates each rule on the merged values and sets hidden fields to `null`
  before validation and `BeforeWrite` hooks. The version records the change.
- **Input that sets a hidden field is refused**, rather than silently dropped: a 422 "Video
  URL is only used when Type is Video." An API client or agent learns the rule instead of
  losing data. Sending `null` is fine.
- `schema.KeepWhenHidden` keeps a hidden field's value (still skipped by validation), for the
  rare field that should survive a round trip, such as a price shown only while on sale.
- When a rule is added to an existing field, stored values are not touched until each record
  is saved; `pannier:migrate --dry-run` says how many records hold values their rules now hide,
  and `pannier:doctor` repeats it. Clearing them in bulk is not automatic: it would write a
  version per record that nobody asked for.

**The same evaluator in Go and TypeScript.** `schema/rules.go` evaluates rules for the store;
`admin/src/lib/rules.ts` evaluates them in the form on every change (the admin also receives
each field's rule in its schema). Both read the same test vectors from
`schema/testdata/rules/*.json`:

```json
{"name": "decimal equality ignores trailing zeros",
 "fields": {"price": {"kind": "decimal", "places": 2}},
 "rule": {"field": "price", "op": "eq", "value": "10.5"},
 "cases": [{"values": {"price": "10.50"}, "holds": true},
           {"values": {"price": null}, "holds": false}]}
```

The Go tests and the admin's tests both run every vector in CI, so a difference between them
fails the build. The vectors cover every operator for every kind, empty values, `/` names from
items, nesting, and locales.

**Forms (ADR 0034).** Its deferred "conditional logic" should store the same JSON on a form
field's `show_when` and use the same two evaluators; this record is that design. A dated note on
ADR 0034 says so when this record is accepted.

**OpenAPI and types.** JSON Schema's `if`/`then` could express "required when", but not for a
PATCH (which sends only some fields), and generators handle it poorly. So:

- each property with a rule gets `x-pannier-when` (or `x-pannier-required-when`) holding the rule
  as JSON, for tools that want it, and a sentence in its `description` ("Only used when Type
  is Video."), for people and agents;
- `required` lists only unconditionally required fields, as now;
- TypeScript and Go types are unchanged (the field is already `T | null`), with the sentence
  as a doc comment;
- ADR 0039's `describe_content` lists rules in words and JSON.

### 2. Tabs

```go
schema.Text("title", schema.Required),
schema.RichText("body"),
schema.Decimal("price", 2, schema.Tab("Pricing"), schema.Section("Regular")),
schema.Decimal("sale_price", 2, schema.Tab("Pricing"), schema.Section("Offer")),
schema.Relations("tags", "tags", schema.Sidebar),
```

- **Layout only.** Like sections, a tab changes where a field is drawn, never what is stored
  or sent; no migration, no API change.
- **Tabs hold sections.** Fields without a tab are in the first tab, titled "Content"
  (`Collection.FirstTab` renames it). Inside a tab, sections work as they do today. Tabs follow
  the order of their first field. A collection that uses no tabs has no tab bar.
- **The right column is outside the tabs.** Sidebar fields stay in the right column whatever
  tab is open; `Tab` on a sidebar field is refused. When the right column folds into the main
  column (narrow screens, new records), its fields go after the tab panels, not inside one.
- **The SEO card** becomes a tab of its own, "Search engines", in a collection that uses tabs.
- **Accessibility** follows the WAI-ARIA tabs pattern, for WCAG 2.2 AA: a `tablist` of `tab`
  buttons with `aria-selected` and `aria-controls`, `tabpanel`s labelled by their tab; one tab
  in the Tab order (roving `tabindex`); Left and Right arrows move between tabs, Home and End
  to the first and last; **activation follows focus**, since the panels are already rendered and
  switching is instant; Tab moves into the panel. Focus is visible (2.4.7, 2.4.11), tabs are at
  least 24 by 24 pixels (2.5.8), and the bar wraps to a second line on narrow screens rather
  than scrolling sideways (1.4.10).
- **Panels stay mounted** (hidden with `hidden`), so the form's state, unsaved marks and
  validation cover every field.
- **Errors on hidden tabs.** A tab with errors shows a count beside its name ("Pricing, 2
  errors" to screen readers). After a failed save the first tab with an error opens and focus
  goes to its first invalid field; the save bar's error message lists each error as a link that
  opens its tab and focuses the field. A tab with unsaved changes shows the same mark a field
  does.
- **The open tab is in the URL** (`#pricing`), so a reload, a shared link or the "Back" button
  keeps it, and live preview's click-to-edit (ADR 0032) opens the field's tab.
- Tabs apply to top-level fields only, like the other layout options. Groups and blocks keep
  their item cards.

### 3. Half widths

`schema.Half` draws a field at half the card's width; two consecutive half fields share a row.
On a card narrower than about 32rem (a phone, or the editor beside an open preview) every field
is full width. Only halves, not arbitrary widths: thirds and quarters rarely fit a label, an
input and an error message, and halves cover the common pairs (first and last name, start and
end, price and currency, a link's label and address). Unlike the other layout options, `Half` is
also allowed on sub-fields of groups and blocks, where short fields pile up most. Rich text,
groups, blocks and JSON cannot be half width.

### 4. Multi-select

```go
schema.Select("topics", []string{"news", "events", "jobs", "press"}, schema.Many, schema.MaxItems(3))
```

**Stored format (amends ADR 0019).** Values are sent and received as an array of strings, in
**the order of the field's options**, without duplicates (`["news", "jobs"]`, never
`["jobs", "news", "jobs"]`), so two equal selections are equal everywhere: in versions,
compares and ETags. `[]` is empty; `null` is accepted on input as `[]`. `MinItems`, `MaxItems`
and `Required` apply as they do to lists.

- **At top level, in a side table**, like many-to-many: `<collection>__<field>` with
  `record_id`, `value` (a string of the select's length) and a unique `(record_id, value)`,
  indexed on `(value, record_id)`, with published and localized copies exactly as link tables
  have. The rows are an index of the values; the record's snapshot holds the array.
- **Inside groups and blocks, as a JSON array** in the item, as every value inside items is
  (ADR 0025). Filters do not reach inside items today, so nothing is lost.

**Why a side table and not a JSON array column.** A JSON column is one column and simpler to
write, but `any`, `all` and `none` on it scan every row on SQLite (`json_each`) and need a GIN
index and `jsonb` operators on PostgreSQL, so the two databases behave differently at size. The
side table reuses the link-table code that already does `any`, `all`, `none`, `null`, drafts,
localized lists and the planner, on both databases, with plain indexes. Payload makes the same
choice on SQL databases (from memory).

**Filters**: `any` (has at least one of), `all` (has all of), `none` (has none of) and `null`
(none selected), the many-to-many operators: `filter[topics][any]=news,jobs`. Sorting by a
multi-select is refused. Search does not look at it.

**Localisation**: `schema.Localized` gives each locale its own selection, with fallback, through
the localized link-table machinery (ADR 0029's note on many-to-many fields). The options
themselves are values, not labels; their labels are translated in the admin's language system
(ADR 0036 phase 3, labels a developer writes), so `"news"` shows as "Νέα" to a Greek editor.

**The admin**: checkboxes for up to seven options, a multi-select combobox with chips for more.
The table shows chips, and its filter menu offers "any of", "all of" and "none of".

**Kind changes** (rows for ADR 0019's table):

| From → to | Plan |
| --- | --- |
| Select → select with `Many` | Converted: each value becomes a list of one, moved into the side table, and the column dropped (as relation → relations) |
| Select with `Many`, options added | Safe |
| Select with `Many`, options removed | Converted: removed values are taken out of each list and counted |
| Select with `Many` → select | Refused, as relations → relation: there is no rule for which value to keep |
| Select with `Many` ↔ anything else | Refused |

**OpenAPI**: `{"type": "array", "items": {"enum": [...]}, "uniqueItems": true}`, with
`minItems` and `maxItems`. TypeScript: `("news" | "events" | "jobs" | "press")[]`. Go:
`[]string`.

### 5. Reverse fields

```go
var Authors = &schema.Collection{Name: "authors", Fields: []*schema.Field{
	schema.Text("name", schema.Required),
	schema.Reverse("articles", "articles", "author", schema.ReverseSort("-date")),
}}
```

- **Read-only and computed, never stored.** `Reverse(name, collection, field)` lists the
  records of `collection` whose `field` points at this record. The field may be a relation, a
  many-to-many field, a record link (ADR 0040), or a sub-field path inside items
  (`sections.author`), answered by the same queries as `Store.UsedBy`: the column, the link
  table or the references index. Checked at startup. No column, no planner step, no version.
- **Permissions and drafts**: only records the reader may read are listed or counted; of a
  collection with drafts, the published copies, or the working copies for readers who may
  preview, as "Used by" does. Private fields of the listed records follow the reader's
  permissions as in any read.
- **API shape**: an object, not an array, so it is never mistaken for a writable list:

  ```json
  "articles": {"total": 23, "items": ["0193…", "0193…", …], "more": "/api/v1/articles?filter[author]=0193…&sort=-date"}
  ```

  `items` holds the first page (`schema.ReverseLimit`, default 10, at most 50); `expand=articles`
  turns them into records, under the expansion limits of ADR 0023, with `fields` paths such as
  `articles.title`. **The rest is the target collection's ordinary list**, whose filter `more`
  names: pagination, sorting and permissions are those of the list, so nothing new is needed
  for page 2. The local API's `Query` and REST already accept that filter.
- **Cost**: in a `Get`, one count and one read. In a list, computed only when `fields` names the
  field, with one grouped query per reverse field for the whole page (a count per parent and
  the first IDs by a window function, on SQLite and PostgreSQL), so a list never does a query
  per record.
- **Writing it** is refused with a 422 that says where to write instead: "Articles is filled
  from each article's Author. Set the author on the article." OpenAPI marks it `readOnly` and
  leaves it out of create and update schemas; TypeScript and Go get a read-only type
  (`{ total: number; items: string[]; more: string }`).
- **The admin** shows a card (or a right-column block with `Sidebar`) listing the first items
  with title and status, "Show all 23" opening the target collection's table with the filter
  applied, and "New article by this author", which opens a new article with the relation
  filled in. Nothing in the card is editable in place.
- Filtering by a reverse field (`filter[articles][null]=true`, authors without articles) is
  useful but left for later; it needs a `NOT EXISTS` per kind of source.

## Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `schema.Tab`, `Collection.FirstTab`, `schema.Half`, the tab bar and panels, error counts and the error list, `#tab` in the URL, the SEO tab, `docs/admin-layout.md` | Registry refusals (sidebar with a tab, half on rich text); keyboard behaviour (arrows, Home, End, Tab) in the admin's tests; axe checks on the editor with tabs; a failed save opens the first tab with an error; OpenAPI and TypeScript golden files unchanged |
| 2 | `schema.When`, `RequiredWhen`, `KeepWhenHidden`, the rule helpers and JSON, startup checks, `schema/rules.go`, `admin/src/lib/rules.ts`, the shared vectors, clearing on save, the 422 for input to hidden fields, dry-run and doctor counts, `x-pannier-when`, `docs/rules.md` | Every vector in Go and in TypeScript; a cycle refused at startup; a PATCH that changes the type clears the hidden field and writes it in the version; input to a hidden field refused; a hidden required field passes; a localized rule per locale; `BeforeWrite` sees the cleared value; golden OpenAPI |
| 3 | `schema.Many`, the side tables (working, published, localized), validation and ordering, filters, the planner's kind changes, OpenAPI, TypeScript and Go, the admin inputs and table filter | Order and duplicates normalised; `any`, `all`, `none`, `null` on SQLite and PostgreSQL with indexes used; select → many converted with no loss; options removed counted; many → select refused; per-locale selections with fallback; publish copies the rows |
| 4 | `schema.Reverse`, `ReverseSort`, `ReverseLimit`, the grouped query, `expand`, the 422, the admin card and "New … by this …" | Permissions and drafts as `UsedBy`; one query per page of a list; a relation, a many-to-many field, a link and an item path as sources; golden OpenAPI with `readOnly`; writes refused |

## Alternatives considered

- **Rules as Go functions** (Payload's `condition` callbacks). Any logic at all, but the admin
  cannot run Go, so the server and the browser would disagree, or the admin would ask the
  server on every keystroke.
- **JSON Logic** (Strapi). An existing standard with libraries in both languages, but a new
  dependency on each side, a vocabulary unlike Pannier's filters, and far more than fields need
  (arithmetic, string building).
- **Rules only in the admin** (Payload, Sanity). Cheap, but API clients and agents could write
  combinations the form never allows, and `Required` could not depend on anything.
- **Keep hidden values** (Payload, Sanity). Nothing is ever cleared, but the API returns values
  that do not apply, and every front end has to repeat the rule.
- **Drop input to hidden fields silently** (Directus' option, from memory). Fewer errors, but an
  API client never learns why its value vanished.
- **Named tabs that nest their fields** (Payload). Tidy JSON, but a layout choice would change
  the API and need a migration to undo.
- **Multi-select as a JSON array column.** Simpler storage, but filters that differ in speed
  and SQL between SQLite and PostgreSQL.
- **Multi-select as a relations field to an options collection.** Works today, but options are
  then content anyone with access can change, and the API returns IDs instead of values.
- **Reverse fields as stored arrays kept in sync** by hooks. Fast reads, but two copies of the
  truth and a write on the other side for every change.

## Consequences

- Public API added: `schema.When`, `RequiredWhen`, `KeepWhenHidden`, the rule helpers and the
  rule JSON (including `x-pannier-when` in OpenAPI); `schema.Tab`, `Collection.FirstTab`,
  `schema.Half`; `schema.Many` and the multi-select format and side tables;
  `schema.Reverse`, `ReverseSort`, `ReverseLimit` and the reverse field's read shape.
- **Clearing on save changes what a write does**: a save can now set fields the client did not
  send. It is visible in the version's changed fields and in history, and documented with
  every rule.
- The rule language becomes a second contract next to the filter syntax; a new operator must
  come to both evaluators and the vectors in the same change.
- ADR 0019 gains the multi-select format and kind-change rows; ADR 0034 gains a note that form
  logic uses these rules. Each as a dated note when this record is accepted.
- The admin's form grows a tab bar and a rule evaluator; both are small, and the evaluator is
  shared with forms later.

## Questions for the owner

1. **One rule language in JSON, built from the filter operators plus `and`, `or` and `not`,
   evaluated in Go and TypeScript and tested with the same vectors?** Recommended: yes.
   Alternative: JSON Logic.
2. **Hidden fields: cleared on save (the version keeps the old value), skipped by validation,
   input to them refused with a 422, and `KeepWhenHidden` for exceptions?** Recommended: yes.
   Alternatives: keep values (Payload, Sanity), or skip validation only.
3. **Both `When` (shown and required when shown) and `RequiredWhen` (always shown, required
   when the rule holds)?** Recommended: yes.
4. **Rules in OpenAPI as `x-pannier-when` and a sentence in the description, not as JSON Schema
   `if`/`then`?** Recommended: yes.
5. **Tabs as layout only, holding sections, with the right column outside them, activation on
   focus, error counts and the open tab in the URL?** Recommended: yes.
6. **Half widths only (`schema.Half`), allowed on sub-fields too?** Recommended: yes; no
   arbitrary widths.
7. **Multi-select in a side table like many-to-many, values in the options' order?**
   Recommended: yes. Alternative: a JSON array column.
8. **Select → multi-select converted, multi-select → select refused?** Recommended: yes, as for
   relations.
9. **Reverse fields as a read-only object (total, first items, a link to the full list),
   computed in lists only when asked for?** Recommended: yes.
10. **Order?** Recommended: tabs and half widths first (small, visible), then conditional
    fields, then multi-select and reverse fields, all in Milestone 2; form logic in ADR 0034
    follows conditional fields.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above. In particular a field hidden by a
condition is cleared on save (the version keeps the old value), skipped by validation, and input
to it is refused with a 422, with `KeepWhenHidden` as the per-field opt-out. Order: tabs and half
widths first, then conditional fields, then multi-select and reverse fields, all in Milestone 2.

## Note, 2026-12-09: phase 3 built

Multi-selects are built as written, with three details settled in the code:

- `schema.Many` makes the field a kind of its own, `multiselect`, so the planner's
  recorded shapes, the admin and the generators tell it from a select; `Many` on
  anything but a select is refused at startup, as are duplicate options and a default
  that is not a list of them.
- Like many-to-many fields, a multi-select also takes `eq` and `ne` with one option
  ("holds it", "does not"), so `schema.Eq("regions", "europe")` reads naturally in a
  rule; `schema.Operators` lists `eq`, `ne`, `null`, `any`, `all` and `none` for both
  kinds, and both evaluators and the vectors (`schema/testdata/rules/multiselect.json`)
  have them.
- Filter values are repeated parameters, as for every filter
  (`filter[topics][any]=news&filter[topics][any]=jobs`); a value is never split at
  commas. The side table keeps a `position` beside `record_id` and `value`, as link
  tables do, but reads put the values in the options' current order, so reordering the
  options needs no migration. ADR 0019 has the rows for kind changes.

## Note, 2026-12-09: phase 4 built

Reverse fields are built as written, with these details settled in the code:

- **Sources**: a collection's own relation, many-to-many and link fields. A sub-field path
  inside items (`sections.author`) is refused at startup: the rest of the list is the
  target's list filtered by the field (`more`, and the admin's "Show all"), and filters do
  not reach inside items, so such a field could show a first page it cannot link to the
  rest of. It can follow once filters reach inside items.
- **Localized sources** are allowed (the reference app's tags follow the localized
  `articles.tags`): they are read in the read's locale with fallback, exactly as the list
  filtered by them is, and `more` adds `locale=`.
- **Drafts follow the read**, not the reader alone: a read of drafts (`draft=true`, which
  needs preview on the target, as expanding does) counts working copies and `more` adds
  `draft=true`; other reads count published copies. "As Used by" in the decision would
  have shown working copies in a published read by an editor's token, which the list in
  `more` then would not show; the admin reads with drafts for editors who may preview, so
  its card matches its table.
- **Permissions**: a reader who may not read the target, or for whom the field followed is
  private, does not get the field in a read of one record; naming it in `fields` or
  `expand` is a 403 (a 422 for the private case), as expanding into it is.
- **Storage**: the registry takes reverse fields out of `Collection.Fields` when it checks
  a collection (`Collection.ReverseFields` lists them), so storage, validation, the
  planner, versions and the input schemas never meet one. The kind is `reverse`.
- **The grouped query** numbers and counts each parent's referrers with `row_number()` and
  `count(*)` over a partition, on both databases: one query per reverse field per page,
  plus one read of the records with `expand`.
- **The admin's "New … by this …"** reads "New article with this author" in English (built
  from the labels, so it also fits a tag: "with this tag"), with a translation of its own
  under `<field>.new`; the new record's form starts with `?prefill[<field>]=<id>`.
