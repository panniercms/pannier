# Menus

Menus let editors change a site's navigation without a developer. Each menu is a record of
a collection Pannier provides, found by its key (`main`, `footer`), with entries two levels
deep. Every entry is a [link](links.md), so an entry for a page follows the page when its
address changes, shows the page's title when it has no label, and drops out of the site's
menu while the page is not published. See [ADR 0040](adr/0040-site-structure.md) for why it
works this way.

```go
import "github.com/panniercms/pannier/menus"

Collections: []*schema.Collection{Articles, Pages, menus.Collection()},
```

Then run `go run . pannier:migrate`, which creates the `menus` table, and add a menu in the
admin under **Menus**. Templates ask for one by key:

```html
<nav aria-label="Main">
  <ul>
    {{range menu "main"}}
    <li><a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}{{if .NewTab}} target="_blank" rel="noopener"{{end}}>{{.Label}}</a></li>
    {{end}}
  </ul>
</nav>
```

## A menu

| Field | What it holds |
| --- | --- |
| `title` | What editors call the menu: "Main menu". |
| `key` | What templates ask for: `main`, `footer`. Unique, made from the title when left empty. |
| `items` | The entries, in order, up to 50. Each is a `link` and its `children`: entries one level down, up to 30, each a `link`. |

- **An entry is a link** to a page, an address or a file ([links.md](links.md)). Its label
  is the link's own label; left empty, it is the page's title in the language read, so a
  menu of pages needs no translation. A link to an address with no label reads as the
  address.
- **Two levels**: entries and the entries under them. That is what a header and a footer
  need, what fits on a phone, and as deep as groups nest
  ([ADR 0025](adr/0025-repeatable-groups-and-blocks.md)).
- **Menus are content**: versions, history, restore, the roles matrix ("may edit menus"),
  REST, backups and the audit log work as for any collection. A page that a menu links to
  cannot be deleted until the entry is removed; the refusal says which menu holds it.
- **The collection is named `menus`.** An application may rename the value
  `menus.Collection()` returns before passing it in; Pannier still knows it. A site has one
  menus collection.

## Languages

By default a menu has **one list of entries for every language**. Entries for pages without
a label read their page's title in each language; a label that is written is the same in
every language.

```go
menus.Collection(menus.Localized)
```

makes `items` localized as a whole ([localisation.md](localisation.md)): each language has
its own list, which reads the default language's until it is written, and an editor starts
it with "Copy from English". Use it when the languages need different entries, such as a
link to `/articles` in English and `/fr/articles` in French: a link to an address is used as
written, while a link to a page goes to the page's address in the language read.

## What visitors see: `_menu`

A menu record has `_menu`, the menu as the reader should see it:

```json
"_menu": [
  {"label": "About", "url": "https://example.com/about", "new_tab": false, "children": [
    {"label": "Team", "url": "https://example.com/about/team", "new_tab": false}
  ]},
  {"label": "Tickets", "url": "https://example.org/tickets", "new_tab": true}
]
```

- **An entry whose link does not resolve for the reader is left out, with the entries
  under it**: a page that is not published (for a visitor), a collection the reader may not
  read, a file that is gone. The stored `items` stay as they are, so editors see the left
  out entries in the admin, marked "Not published".
- Empty `children` are left out.
- **A read of drafts** (`?draft=true`, an editor previewing) resolves links to pages that are
  not published yet to their working copies, so the preview shows the menu as it will be
  once they are published. A guest cannot read drafts, so a guest's `_menu` and an editor's
  preview differ exactly by those pages.
- `_menu` is computed on read, like `_url` ([seo.md](seo.md)). A read of one record has it;
  a list has it when `fields` names it. It costs nothing beyond resolving the links, one
  query per collection the entries point at.

## In templates

`{{menu "main"}}` returns the entries of the menu with that key, as the site's visitors see
them (published pages only), in the language of the page being rendered: the locale whose
address (host and path prefix, from `Site.Locales` or `/fr/…`) the request is on. A second
argument names the language instead: `{{menu "footer" .Locale}}`. A key no menu has gives
no entries, so a page does not fail while an editor renames a menu.

Each entry is a `menus.Link`:

| Field | |
| --- | --- |
| `Label`, `NewTab` | As in `_menu`. |
| `URL` | As in `_menu`, except that a path an editor wrote, such as `/guides`, stays a path, so it leads to the same page on whichever address the site is visited at. |
| `Current` | The entry leads to the page being rendered: write `aria-current="page"`. |
| `Active` | The current page is in the entry's section: mark it for the reader. It is the entry's page, that of an entry under it, or a page whose address is under the entry's. |
| `Children` | The entries under it, as `Link`s. |

A page is the current one when the entry's URL has the request's path (decoded, without a
trailing slash; the query and fragment do not count), on the request's host or as a path.
Pages under a page never make its entry current. They make it active when the entry leads
to an address (`/guides` on `/guides/forms`) or to a page of a page tree
([docs/trees.md](trees.md)), where a page's address is its parent's and one more segment. An
entry to a home page, the site's or a language's (`/fr`), is active only there, or it would
be on every page. So is an entry to a record of any other collection, whose address says
nothing about where other pages sit. When a menu has both `/guides` and `/guides/forms`,
both are active on the second, and only the second is current.

Two levels in a header, with no script, as the reference app and the Journal starter do:

```html
<nav aria-label="Main">
  <ul>
    {{range menu "main"}}
    <li>
      {{if .Children}}
      <details{{if .Active}} data-active{{end}}>
        <summary>{{.Label}}</summary>
        <ul>
          <li><a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a></li>
          {{range .Children}}<li><a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a></li>{{end}}
        </ul>
      </details>
      {{else}}
      <a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}>{{.Label}}</a>
      {{end}}
    </li>
    {{end}}
  </ul>
</nav>
```

The view function reads the view's language, as `str` does
([localisation.md](localisation.md#the-current-language)): on a page, the locale of its
address; in a mail view, the language the email was queued or built in. It needs the request
to mark the current page; Pannier keeps it for views rendered by the application's web
routes, and elsewhere marks nothing current.

## From Go

```go
items, err := pannier.From(r).Site().Menu(r, "main")      // []menus.Item, in the request's language
items, err := pannier.From(ctx).Site().MenuIn(ctx, "footer", "fr")
for _, it := range items {
	if it.Active(r.Request) { … }
}
```

`Menu` and `MenuIn` read as the content they are called on: `Site()` sees published pages,
`Viewer(r)` what the signed-in editor may read. `menus.Item` has `Label`, `URL`, `NewTab` and
`Children`, and `Current(r)` and `Active(r)` for an `*http.Request`. Generated Go types
(`pannier:generate --go`) give the menus collection a `Menu` field holding `_menu`.

## From a front end elsewhere

```
GET /api/v1/menus?filter[key][eq]=main&fields=_menu&locale=fr
```

An ordinary read under the menus collection's permissions: give the Public role "read" on
menus, as for any public content. The answer has an ETag, so an unchanged menu is a 304.
TypeScript types (`pannier:generate`) and the OpenAPI document describe `_menu` as
`MenuItem[]`.
