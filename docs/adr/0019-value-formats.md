# 19. How dates, decimals, rich text, media and many-to-many are stored

Status: accepted, 2026-12-07. The project owner chose each option below.

## Context

Milestone 1 adds field kinds that need a storage format and an API format. These are
expensive to change after people build sites and apps on the API, so each was decided
up front.

## Decision

- **Dates** are sent as `"2026-03-01"` and stored in a `date` column. **Dates and
  times** are instants: input may carry any UTC offset, Pannier stores and sends them
  in UTC to the second (`"2026-03-01T07:30:00Z"`), and the admin edits them in the
  editor's own time zone.
- **Decimals** are sent as strings with a fixed number of places (`"19.90"`), so no
  client rounds them, and stored in a `decimal(18, places)` column. Input may be a
  string or a JSON number; more places than the field allows is an error, never a
  silent rounding. SQLite keeps 15 significant digits exactly and falls back to text
  beyond that. (Wrong; see the note under Consequences.)
- **Rich text** is a JSON document: a tree of blocks and marks. Pannier never stores
  HTML, so there is nothing to sanitize on the way in, and Go helpers render the tree
  to HTML on the way out. The admin edits it with Tiptap (MIT), but the stored format
  is Pannier's own, documented and versioned, so the editor can change.
- **JSON** fields hold any JSON value, stored as JSON text in the same column type as
  rich text, and sent and received as that value, not as a string. Input that is not
  valid JSON is an error. **Emails** are text with spaces trimmed; they must parse as
  a bare address (no display name) and keep their case. **URLs** are text that must be
  an absolute `http` or `https` address with a host (up to 2048 characters). **Colours**
  are `#rrggbb` in lower case; `#RGB` and any case are accepted on input and
  normalised.
- **Media** is one library: a built-in table of files, stored on Laravel Go storage
  disks (local by default, S3-compatible by configuration). A `media` field points at
  a library item.
- **Many-to-many relations** are stored in a link table per field. The API shows an
  array of IDs in the record, and the database keeps the links valid.

## Consequences

- Each format is part of the public API from its first release and changes only with
  a new major version (ADR 0017).
- Rich text and media get their own ADRs for the document schema and the library's
  tables once they are built.

Note, 2026-12-08: the sentence about SQLite above was wrong. Laravel Go makes a
`numeric` column on SQLite, which converts text to a float and keeps only about 15
significant digits, with no fallback to text. On SQLite a decimal is now a text
column holding the canonical string (`"12.50"`), so every digit is kept. Sorting and
range filters (`lt`, `lte`, `gt`, `gte`) cast the column to a number there and are
exact to about 15 digits; equality compares the text. PostgreSQL still uses
`decimal(18, places)`. Existing SQLite columns are converted by a planned migration step.

Note, 2026-12-08: changing a field's kind. `pannier:migrate` compares each field, and
each sub-field inside groups and blocks, with the shape it recorded when it last applied
a plan (the `pannier_schema` row of ADR 0025, which now holds every field: its kind, a text
kind's length, a select's options, a decimal's places and a relation's target). A
database migrated before this records the shapes on its next plan; changes made before
that are not detected.

| From → to | Plan |
| --- | --- |
| Same text kind, longer or unlimited, or a select with more options; slug, select, email, URL or colour → text or long text that holds as much; text → long text | Safe: the column type changes if it differs (`Column.Change`); nothing is rewritten |
| Any other change between text, long text, slug, select, email, URL and colour (shorter, options removed, text → slug, long text → text) | Converted |
| Text kinds → integer, decimal, boolean, date, date and time, rich text (paragraphs, as `richtext.FromText`), JSON (a JSON string) | Converted |
| Integer, decimal, boolean, date, date and time → text kinds | Converted (as the API sends them: `"42"`, `"19.90"`, `"true"`) |
| Integer ↔ decimal, decimal places | Converted (a fraction, or more digits than fit, is not kept) |
| Date → date and time | Converted (midnight UTC) |
| Date and time → date | Converted (only values at midnight UTC are kept) |
| Rich text ↔ JSON | Converted (JSON must be a valid document) |
| Relation → relations (same target) | A column's IDs move to the new link table and the column is dropped (IDs of deleted records are left out of the working copies' links); inside items, converted to a list of one ID |
| Relations → relation; anything ↔ relation, relations or media; a relation's target; group ↔ blocks or anything ↔ a list; rich text or JSON → anything but each other; boolean ↔ number or date; number ↔ date | Refused |

*Converted* means each stored value is treated as if the record were saved again with
it: the value as reads return it is validated as input for the new field. Pannier never
rounds, truncates or guesses: a value the new field cannot hold exactly is cleared. The
dry run counts those per table (and per list field for sub-fields), with an example and
the validation message. A step that clears nothing is risky, and fails if, when it runs,
it would clear something written since the plan; a step that clears values is
destructive and needs `--allow-destructive`. The count uses Pannier's validation, not a
database cast: SQLite's casts never fail (`CAST('abc' AS INTEGER)` is 0) and
PostgreSQL's accept values Pannier does not (any date format), so neither would match
what the step keeps. For the same reason a column is converted by copying each value,
in the store's own format, into a new column of the new type that then replaces the
old one, and not by `Column.Change().Using(...)`, which is PostgreSQL only. A unique
index comes back on the new column; the step fails if two values became equal.

*Refused* steps say why and suggest the path: add a field of the new kind, copy the
values in your own code, then remove the old field. A plan with a refused step cannot
be applied, with or without `--allow-destructive`.

Like the decimal conversion above and every rename, a kind change appends no versions:
it changes how values are stored, not what an editor wrote, and the history keeps the
old values. Restoring an old version validates its values against the new kind, as any
save does, so a value that no longer fits is reported at its field.

## Note, 2026-12-09: links (ADR 0040)

A link field is stored as one JSON object in a JSON column, `{"type": "record" | "url" |
"media", …}`, with its keys sorted and `false` and empty strings dropped, so equal links
are stored alike; an empty link is `NULL`. Its kind changes: URL and text to link,
converted to address links (invalid addresses cleared and counted); relation to link,
converted to record links when the relation's target is among the link's `Targets`; media
to link, converted to file links; link to URL, address links keep an absolute address and
others are cleared and counted; link to anything else, refused. See
[docs/links.md](../links.md).

## Note, 2026-12-09: multi-selects (ADR 0041)

A multi-select (`schema.Select(…, schema.Many)`, kind `multiselect`) is sent and received
as an array of strings in the order of the field's options, without duplicates; `[]` is
empty and `null` is read as `[]` on input. At the top level its values are rows of a side
table, `<collection>__<field>` (`record_id`, `value` as long as the select's values,
`position`), unique per record and value and indexed on `(value, record_id)`, with
published and localized copies as link tables have (`<collection>__published__<field>`,
`<collection>__locales__<field>` with a `locale` column, and the field's column in the
locales table marking the locales with a list of their own); the record's snapshot holds
the array. Inside groups and blocks it is a JSON array in the item. Its kind changes:

| From → to | Plan |
| --- | --- |
| Select → multi-select | A column's values move to the new side table as lists of one and the column is dropped; values the multi-select's options do not include are dropped and counted. Inside items, converted to a list of one |
| Multi-select, options added or reordered | Safe; reads follow the new order |
| Multi-select, options removed | Their values are taken out of each list (working, published and localized copies), counted: risky when none are stored, else destructive. Inside items, converted |
| Multi-select → select; multi-select ↔ anything else | Refused |
