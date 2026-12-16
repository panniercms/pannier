# Links

A link field points at a page of your site, another site or a file, with an optional
label and "Open in a new tab": a button's target, a "Read next", a footer link. Unlike a
URL field, a link to a page follows the page: when its slug changes (or, in a page tree,
its parent's; [trees.md](trees.md)) the link changes with it, and while the page is not published the link is not there for visitors. Unlike a
relation, it can also hold an outside address or a file. See
[ADR 0040](adr/0040-site-structure.md) for why it works this way.

```go
schema.Link("cta")                                                     // a page, an address or a file
schema.Link("read_next", schema.Targets("articles", "pages"))          // records of these collections only
schema.Link("brochure", schema.LinkKinds(schema.LinkMedia), schema.Accept("application/pdf"))
schema.Link("website", schema.LinkKinds(schema.LinkURL), schema.Required)
```

- **Kinds.** `schema.LinkRecord`, `schema.LinkURL` and `schema.LinkMedia`; a link takes all
  three unless `LinkKinds` narrows them.
- **Targets.** The collections a link to a record may point at. Without `Targets`, they are
  the collections with a route on the site (`pannier.Site.Routes`), or every collection
  (but the redirects and menus) when none has a route, for a headless site that builds its own URLs.
- **Accept** limits links to files, as it limits a media field.
- A link may be a top-level field, a sub-field of a group or block (a hero's button, a
  menu's entries: see [menus.md](menus.md)), `Localized`, and take `When` and `RequiredWhen` like any field
  ([docs/rules.md](rules.md)). It cannot be unique, have a default or be sorted by, and the
  admin's table of records does not show it as a column.

## What is stored

One JSON value, as a group is:

```json
{"type": "record", "collection": "pages", "id": "0193f1c2-…", "fragment": "team", "label": "Meet us"}
{"type": "url", "url": "https://example.org/tickets", "label": "Tickets", "new_tab": true}
{"type": "media", "id": "0193f1d0-…", "label": "Price list (PDF)"}
```

- `url` follows the same rule as links in rich text: `https:`, `http:`, `mailto:`, `tel:`,
  a path starting with `/` (a route your application owns, such as `/search`) or a
  fragment (`#top`). `javascript:` and `data:` are refused. Up to 2,048 characters.
- `fragment`, for links to records only, is an anchor on the page, without the `#`.
- `label` is plain text, up to 200 characters; `new_tab` is `true` or left out.
- Other keys are refused. `false`, empty strings and the `#` of a fragment are dropped, so
  equal links are stored alike, and a link with nothing in it is `null`. The keys a read
  adds (`_url`, `_label`, `_state`, `_record`) are ignored on input, so a record read from
  the API can be sent back as it is.
- On every write the store checks that the record or file exists, and that a file is of a
  type the field accepts.

## Reading

A read adds what the link means for whoever reads it:

```json
"cta": {"type": "record", "collection": "pages", "id": "0193…", "fragment": "team",
        "_url": "https://example.com/about#team", "_label": "About us"}
```

- `_url` is the page's own `_url` ([docs/seo.md](seo.md)) in the read's locale, with the
  fragment; a file's URL; or the address, made absolute against `Site.URL` when it is a
  path. A link to a record follows the record's current URL, never a redirect.
- `_label` is the label, else the page's title in the read's locale (with its fallback),
  else the file's alt text or name, else the address. A link with no label therefore reads
  right in every language.
- **When the target is not there for the reader**, `_url` and `_label` are `null`: the
  page is not published (in a read of published copies), the reader may not read its
  collection, or it no longer exists. The stored part stays, so an editor can see which page
  it was. Readers who may preview the target's drafts also get `_state`: `"draft"` or
  `"missing"`. In a read of drafts (`?draft=true`, the admin), a page that is not published
  resolves to its working copy and carries `_state: "draft"`.

Templates check `_url`:

```html
{{with .cta}}{{with ._url}}<a href="{{.}}">{{$.cta._label}}</a>{{end}}{{end}}
```

and generated Go types hold a `*pannier.Link`, whose `Href()` and `Text()` are `_url` and
`_label` (empty when the link does not resolve).

Resolving costs one query per target collection for the whole page of records, whatever the
number of links, plus the route's own cost, and one for the media library. Only the records
a read returns are resolved, not those it expands to.

### Expand, fields and filters

- `expand=cta` keeps the link and adds `_record`: the page read as the caller (or `null`),
  or a file as an expanded media field gives it. `fields=cta.slug,cta._url` narrows it. It
  counts as one hop, and a link cannot be expanded further. Inside items:
  `expand=sections.button`.
- `filter[cta][null]=true` finds records without a link;
  `filter[cta][eq]=pages:0193…` (or `media:0193…`) finds what links to a page or a file, in
  any language. In a read of published copies, a link to a page that is not published
  matches nothing.
- Sorting by a link is refused.

## References: "used by" and deletes

Links count as references, like relations. Each write lists the record or file a link
points at in the references table (`pannier_references`), per copy (working and published)
and per locale, with the field's path (`cta`, or `items.link` inside items). So:

- A linked page's or file's "Used by" lists the records that link to it
  (`Store.UsedBy`).
- **Deleting a linked record or file is refused**, with the same reason as for a relation
  ("This page is still used by 1 record in Menus. Change or delete those first.").
- Unpublishing is allowed: the link reads as `null` for visitors until the page is back.
- `pannier:references --rebuild` rebuilds the rows from the records, links included.

## Changing a field to a link

`pannier:migrate` converts stored values (ADR 0019's kind changes):

| From → to | Plan |
| --- | --- |
| URL, text → link | Converted: a valid address becomes `{"type": "url", "url": …}`; others are cleared and counted |
| Relation → link (its target among the link's `Targets`) | Converted: `{"type": "record", "collection": …, "id": …}` |
| Media → link | Converted: `{"type": "media", "id": …}` |
| Link → URL | Converted: address links keep an absolute address; other links are cleared and counted |
| Link → anything else | Refused |

Inside items too: a group of label and URL becomes a group of links by changing the
sub-field's kind. The references index is rebuilt in the same plan.

## In rules

A rule may test a link with `null`, or with `eq` and what it points at:
`schema.When(schema.Eq("cta", "pages:0193…"))`.

## The admin

The input is a group named by the field's label: a segmented control (Page, Address,
File), then a page picker (the collection first when there are several, then the same
search as a relation, and an optional anchor), an address with its rule checked as you
type, or the media library's picker; then Label, whose placeholder is the page's title,
and "Open in a new tab". A link to a page that is not published says "Not published:
hidden from visitors".

## API shapes

OpenAPI describes each link field as a `oneOf` of the kinds it allows, discriminated by
`type`, with its targets as an enum and `_url`, `_label`, `_state` and `_record` as
read-only properties. `pannier:generate` writes TypeScript's `Link<C>` and
`ResolvedLink<C>` (narrowed with `Extract` when the field allows fewer kinds), and Go's
`*pannier.Link`.
