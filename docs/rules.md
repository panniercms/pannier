# Conditional fields

A field can depend on the values of others: shown only while a rule holds
(`schema.When`), or required only while one holds (`schema.RequiredWhen`). The admin
evaluates the rules as an editor types, and the store evaluates the same rules on every
write, from the admin, the REST API, the local API, seeds and agents. The design is
[ADR 0041](adr/0041-editor-rules.md), phase 2.

```go
schema.Select("type", []string{"article", "video", "gallery"}, schema.Required),
schema.URL("video_url", schema.Required, schema.When(schema.Eq("type", "video"))),
schema.Boolean("multi_day"),
schema.Date("ends_on", schema.When(schema.Eq("multi_day", true))),
schema.Decimal("price", 2),
schema.Text("offer_code", schema.RequiredWhen(schema.Gt("price", "0"))),
```

## When and RequiredWhen

- `When(rule)` shows the field only while the rule holds. While it does not, the field is
  **hidden**: the admin leaves it out of the form, validation skips it (`Required` on such
  a field means "required when shown"), its value is **cleared on save**, and input that
  sets it is **refused** with a 422.
- `RequiredWhen(rule)` keeps the field shown and makes it required while the rule holds.
  The admin marks it required (`*`) as soon as the rule holds.
- `KeepWhenHidden` keeps a hidden field's value instead of clearing it, and accepts input
  to it; validation still skips it. Use it for the rare value that should survive, such
  as a sale price shown only while an item is on sale.

A field can have both: `schema.When(a), schema.RequiredWhen(b)` is shown while `a` holds
and required while `b` holds too.

## Writing rules

A rule compares one field with a value, or combines rules:

| Helper | JSON | Holds while |
| --- | --- | --- |
| `Eq("type", "video")` | `{"field": "type", "op": "eq", "value": "video"}` | the field equals the value |
| `Ne(f, v)` | `"op": "ne"` | it does not, including while it is empty |
| `In(f, v1, v2)`, `Nin(f, …)` | `"op": "in"`, `"nin"` with a list | it is one (none) of the values; `nin` holds while empty |
| `Lt`, `Lte`, `Gt`, `Gte` | `"op": "lt"` … | numbers, dates and date-times compare |
| `Contains(f, "x")`, `Starts(f, "x")` | `"op": "contains"`, `"starts"` | text contains (starts with) the text, ignoring case |
| `Null(f)`, `NotNull(f)` | `"op": "null", "value": true` (`false`) | the field is empty (has a value) |
| `Any(f, ids…)`, `All`, `None` | `"op": "any"` … with a list | a many-to-many field links to any (all, none) of the IDs; a multi-select holds any (all, none) of the options |
| `And(r…)`, `Or(r…)`, `Not(r)` | `{"and": […]}`, `{"or": […]}`, `{"not": …}` | all hold, one holds, it does not hold |

The operators are the delivery API's [filter operators](api.md#filters), with the same
list per kind (`schema.Operators`): a developer who knows `filter[type][eq]=video` knows
the rules. On a many-to-many field `eq` means "links to" and `ne` "does not link to"; on
a multi-select, "holds this option" and "does not" (`schema.Eq("regions", "europe")`).
Rich text, JSON, groups and blocks can only be tested with `null`. `and`, `or` and `not`
nest at most four deep.

**Values are compared by the field's kind**: decimals and integers as exact numbers
(`"10.5"` equals `"10.50"`; write a decimal as text), dates by day, date-times as instants
whatever their offset, colours and IDs ignoring case, booleans as `true` and `false`, and
text and select values exactly. **Empty** is `null`, `""`, an empty list or an empty rich
text document; `false` and `0` are values.

**What a rule may name.** A plain name is a sibling: another top-level field for a
top-level field, another sub-field of the same item for a sub-field of a group or block.
A name starting with `/` is a top-level field of the record, so an item can follow the
record's type:

```go
schema.Group("links", []*schema.Field{
    schema.Text("label"),
    schema.URL("href", schema.RequiredWhen(schema.NotNull("label"))),
    schema.Text("video_note", schema.When(schema.Eq("/type", "video"))),
})
```

A field hidden by its own rule reads as empty to the rules of others, so rules chain.

## Checked at startup

`schema.NewRegistry` refuses, naming the collection and field: a name that is not a field
(or, from an item, a top-level field written without `/`), an operator the kind does not
allow, a value the field could not hold (an option a select does not have, text for a
boolean, a float for a decimal), a rule that names its own field, rules nested more than
four deep, and **cycles** (A shown when B is set, B shown when A is set). The title field,
the source of a slug and a required unique field cannot have a rule, `KeepWhenHidden`
needs `When`, and a field with `RequiredWhen` cannot be `Collapsed`.

## What a write does

On every write the store merges the input with the stored record, evaluates the rules on
the result, and then:

1. **Refuses input that sets a hidden field**, with a 422 that says why: `The video url
   field is only used when type is video. Leave it out, or send null.` Sending `null`,
   or sending back the value the record already holds (a client that writes a whole
   record back), is fine.
2. **Clears hidden values** before validation and the `BeforeWrite` hooks, so hooks see the
   cleared value. The cleared field is in the version's changed fields, and the version
   before keeps the old value: restoring it brings the value back, with the type that
   showed it.
3. **Skips validation** of hidden fields, and checks `Required` of shown ones and
   `RequiredWhen` against the merged record: a PATCH that changes the type to video
   without a video URL is refused.

A save can therefore change fields the client did not send. Publishing, and restoring a
version, copy a stored record: they clear hidden values instead of refusing them.

Inside groups and blocks, lists are sent whole, so a hidden sub-field with a value is
refused unless the item (by `_key`) had that value already; a rule naming a `/` field
clears sub-fields in stored items even when the list is not in the input.

## Localized fields

A rule reads the record as it is in a locale, after fallback ([ADR 0029](adr/0029-content-localisation.md)):

- a **localized** field is shown in the locales where its rule holds, and a write in a
  locale clears (so it falls back) or refuses it there;
- a **shared** field is shown in the locales where its rule holds, and the server clears
  it only when the rule holds in none.

The admin shows the fields of the locale on view; it leaves hidden fields out of a save,
so a shared field hidden in one locale but shown in another keeps its value.

## Adding a rule to existing content

Stored values are not touched when a rule is added: each record keeps its values until it
is next saved, and its history keeps them after. Clearing them in bulk is not automatic,
since it would write a version per record that nobody asked for. `pannier:migrate
--dry-run` and `pannier:doctor` count them:

```
[note] 3 records in talks hold values their rules hide (video_url 3); each is cleared the next time it is saved, and its history keeps the value
```

## In the API and generated types

- OpenAPI puts each rule on its property as `x-pannier-when` or `x-pannier-required-when`,
  and a sentence in the description: "Only used, and then required, when type is video.
  Cleared when a save hides it; a write that sets it then is refused." `required` lists
  only fields that are always required, and a field with `When` allows `null`.
- TypeScript and Go types carry the sentence as a doc comment; a field with `When` is
  nullable (`T | null`) and optional in the input type.
- The admin receives each field's rules in its schema (`when`, `requiredWhen`,
  `keepWhenHidden`).

## In the admin

Fields a rule hides leave the form; fields it shows fade in where they will stay, and
screen readers hear once, politely, which fields appeared ("Video URL is now shown.").
A field that becomes required gets its `*` and `aria-required`. Errors of hidden fields
are left out of the tab counts and the error list. See
[docs/admin-layout.md](admin-layout.md#conditional-fields).

## One evaluator, twice

`schema/rules.go` evaluates rules for the store and `admin/src/lib/rules.ts` in the form.
Both run every vector in `schema/testdata/rules/*.json` (Go in `schema`, TypeScript with
`npm test`), so a difference fails the build. An operator or comparison added to one comes
to the other and to the vectors in the same change. Forms ([ADR 0034](adr/0034-forms-and-submissions.md))
will use the same rules for their conditional logic.
