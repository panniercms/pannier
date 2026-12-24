# 40. Site structure: links, page trees, menus and site strings

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on collections as values
([ADR 0003](0003-collections-are-runtime-values.md)), the planner
([ADR 0005](0005-plan-and-apply-for-collection-tables.md)), versions
([ADR 0007](0007-versions.md)), value formats ([ADR 0019](0019-value-formats.md), which it
amends with a new stored format), rich text links ([ADR 0020](0020-rich-text-format.md)), the
media library ([ADR 0021](0021-media-library.md)), the delivery API
([ADR 0023](0023-delivery-api.md)), drafts ([ADR 0024](0024-drafts-and-publishing.md)), groups
and their references index ([ADR 0025](0025-repeatable-groups-and-blocks.md)), localisation
([ADR 0029](0029-content-localisation.md)), the local API and computed keys
([ADR 0030](0030-local-api-and-hooks.md)), record URLs and redirects
([ADR 0033](0033-seo.md), answering its question 8 for page trees) and the starters
([ADR 0037](0037-starter-sites.md), whose Studio starter needs menus and nested pages).
Item 4 of the comparison with Tenon (another CMS) and [ideas #27](../ideas.md).

## Context

Nearly every website needs four things Pannier does not have:

1. **A link that points at a page, a file or another site.** A "Call to action" button, a
   footer link, a menu entry. Today a developer picks a URL field (which breaks when the
   page's slug changes and cannot tell that the page was unpublished) or a relation (which
   cannot hold an outside address).
2. **Pages under pages.** `/about`, `/about/team`, `/about/team/ada`. ADR 0033 lets a route
   function build such a path from a `parent` relation, but nothing keeps paths unique,
   refuses a page inside its own child, moves children with their parent, or adds redirects
   for them.
3. **Menus.** Editors want to change the navigation without a developer, and an unpublished
   or deleted page should drop out of it rather than show a broken link.
4. **Site strings.** "Read more", "Search", "Opening hours", the cookie notice: short texts
   in the templates that must be translated with the content, not hard-coded in English.

### What exists today

Found in the code on 2026-12-09:

- Field kinds include `url` (an absolute `http` or `https` address), `relation`, `relations`
  and `media`, and `group` and `blocks` with two levels of nesting (ADR 0025). No field holds
  "a record **or** a URL".
- Rich text links (ADR 0020) take `href` only: `https:`, `http:`, `mailto:`, `tel:`, a path or
  a fragment. Links to records inside rich text are not in scope here.
- `Config.Site.Routes` gives each routed collection a `Path` pattern or a `Func`; `_url` is a
  computed key (`store.Computer`, `computed.go`), absolute, in the read's locale, `null` when
  the record has no page. Redirects (ADR 0033 phase 3) are next on the roadmap, with
  `to_record` targets so renames never chain, and automatic redirects for the published
  record only; children "are a later step".
- **The references index**: `pannier_references` (collection, record, published, path,
  locale, target, target ID) lists IDs held inside JSON fields, so delete checks and
  `Store.UsedBy` see a file used in a page's sections. Relation columns and link tables are
  checked directly.
- The starters (ADR 0037) keep navigation as a `nav` group of label and URL in the settings
  single. Journal and Studio both need a menu; Studio needs pages under pages (a service under
  `/services/`), and ADR 0037 names a parent tree as what a Handbook starter would need.

### What others do

Read on 2026-12-09 where a link is given; the rest is from memory and marked so.

- **Tenon**. A `link` field (a record, a URL or a
  file). Presets, which are plain collections, globals and hooks: pages with a parent and
  nested paths, breadcrumbs, a menu (nested, drops unpublished links) and strings (translatable
  UI texts). A redirects plugin adds redirects when paths change.
- **Payload** (from memory). The website template's `link` is a group: a radio (reference or
  custom URL), a polymorphic relationship, a URL, a label and "open in new tab". The
  nested-docs plugin adds `parent` and a stored `breadcrumbs` array (each with a URL) and
  rewrites the descendants' breadcrumbs in a hook when a parent changes. Header and Footer are
  globals holding arrays of links.
- **Craft CMS** (from memory). Structures: entries in a tree with a maximum level, URIs built
  from the parent's URI. Craft 5's Link field: entry, asset, URL, email, phone, category, with
  an optional label and "open in new tab". Navigation via plugins or a structure.
- **Statamic** (from memory). Structures order a collection as a tree and build URLs from it;
  Navigation is a separate structure of links to entries or URLs, with a max depth, per site.
- **Umbraco** (from memory). The content tree is the site: URLs come from the tree, moves
  update descendants and record redirects. The Multi URL Picker links to content, media or an
  outside URL with a title and target.
- **WordPress** (from memory). Pages have parents; menus are posts of type `nav_menu_item`
  assigned to theme locations, with a depth the theme decides. A trashed page leaves a broken
  menu item behind until someone removes it.
- **Directus, Strapi** (from memory). No tree or menu built in: a self-relation with a tree
  view (Directus) or a navigation plugin (Strapi).

*What Pannier takes:* one link value with three target kinds and a label (Craft, Umbraco,
Payload); a tree whose paths the system keeps (Umbraco, Craft, Statamic) rather than a hook
the developer maintains; menus as content (WordPress) that drop dead links (Tenon). *What it
does differently:* paths are derived data kept outside the records, so moving a parent writes
one version, not one per descendant; and links count as references, so the page a menu points
at cannot be deleted by accident.

## Decision

A **link field and page trees in core**, because they are storage. **Menus and site strings
as provided collections** (the way `pannier.Redirects()` and `pannier.Forms()` are), which a
starter adds to its list. No pages preset.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | `schema.Link`: the stored format, validation, references, "used by" and delete checks, `_url` and `_label` on read, `expand`, OpenAPI, TypeScript and Go types, the admin input, kind conversions from URL and relation | S–M, about 1½ weeks |
| 2 | Page trees: `Tree: true`, the `pannier_paths` table, `_path` and `{_path}` in routes, sibling-unique slugs, cycles and depth refused, moves, breadcrumbs, the admin's tree view and parent picker; redirects for moved descendants once ADR 0033 phase 3 exists | M, about 2 weeks |
| 3 | `pannier.Menus()`: the collection, `_menu` resolved on read, the local API helper and view function, the current item | S, about 1 week |
| 4 | `pannier.Strings(...)`: the localized single, Go defaults, the view function | S, days |

Costs follow `docs/ideas.md` (S = days, M = 1–2 weeks, L = more) and include SQLite and
PostgreSQL tests, the admin (every string through `t()`), docs and the reference app. Phases
1, 3 and 4 come before the Studio starter (ADR 0037 phase 2); phase 2 may follow it if Studio
keeps services one level deep.

### 1. The link field

```go
schema.Link("cta", schema.Targets("pages", "articles"))         // a record in these, a URL or a file
schema.Link("brochure", schema.LinkKinds(schema.LinkMedia), schema.Accept("application/pdf"))
schema.Link("website", schema.LinkKinds(schema.LinkURL), schema.Required)
```

- **Kinds**: `record`, `url` and `media`, all allowed unless `LinkKinds` narrows them.
  `Targets` names the collections a record link may point at; by default every collection with
  a route in `Config.Site.Routes`, or every collection when no routes are configured (a
  headless site that builds URLs itself). `Accept` limits media links as it does media fields.
- **Labels and new tab** are always available and optional. A label is plain text, up to 200
  characters.
- A link may be a top-level field, a sub-field in a group or block (a menu's items, a hero's
  button), and `Localized` like any top-level field.

**Stored format (amends ADR 0019).** One JSON column, as groups are, holding one object:

```json
{"type": "record", "collection": "pages", "id": "0193f1c2-…", "fragment": "team", "label": "Meet us", "new_tab": false}
{"type": "url",    "url": "https://example.org/tickets", "label": "Tickets", "new_tab": true}
{"type": "media",  "id": "0193f1d0-…", "label": "Price list (PDF)"}
```

- `url` follows rich text's rules (ADR 0020): `https:`, `http:`, `mailto:`, `tel:`, a path
  starting with `/`, or a fragment; `javascript:` and `data:` are refused. Up to 2048
  characters. A path makes an internal link to a route the application owns ("/search").
- `fragment` (record links only) is an anchor on the target page, without the `#`.
- Keys not listed are refused, `false` and empty strings are dropped on save, so equal links
  are stored alike. An empty link is `null`.

**Why one JSON column, and not columns per part.** Six nullable columns per link
(`cta_type`, `cta_collection`, `cta_id`, …) would let the database index the target, but a
field would no longer be one column, which the planner, localisation's side tables, kind
changes and version snapshots all rely on; and a link inside a group is JSON anyway. The target
is indexed where Pannier already indexes IDs held in JSON: **the references index**. Each write
lists a record or media link in `pannier_references` with the field's path (`cta`, or
`items.link` inside items), per locale and per copy (working, published), exactly as ADR 0025
does for IDs inside items. The database cannot check the target; the store does on every write,
as it does for items.

**Reading.** A link comes back with computed keys beside what was stored:

```json
"cta": {"type": "record", "collection": "pages", "id": "0193…", "label": null, "new_tab": false,
        "_url": "https://example.com/about#team", "_label": "About us"}
```

- `_url` is the target's `_url` (ADR 0033) in the read's locale, plus the fragment; a media
  link's file URL; a URL link's URL, made absolute against `Site.URL` when it is a path.
- `_label` is the label, else the target's title in the read's locale (with its fallback),
  else the media item's title, else the URL. A shared link with no label therefore reads
  correctly in every language.
- **When the target is not there for this reader**, `_url` and `_label` are `null`: the target
  is unpublished and the reader cannot read drafts, the reader may not read its collection, or
  (for a link written before a restore) it no longer exists. The stored part stays, so an
  editor sees which page it was. Readers who may preview drafts get `_state: "draft"` or
  `"missing"` as well; others get no reason, so a guest learns nothing about unpublished pages.
  Templates write `{{with .cta._url}}<a href="{{.}}">…{{end}}`.
- Resolving costs one query per target collection per read (IDs gathered from the page of
  records), plus the route's cost. `expand=cta` replaces nothing but adds `_record`, the target
  record read as the caller with `fields` paths such as `cta.slug`, for headless front ends that
  build their own URLs; it counts against ADR 0023's expansion limits.
- Filters: `filter[cta][null]=true|false`, and `filter[cta][eq]=pages:0193…` for "everything
  that links to this page", answered from the references index. Sorting by a link is refused.

**Unpublish, delete and "used by".** Links count as references, like relations:

- `Store.UsedBy` and the admin's "Used by" list them ("Main menu, in Greek").
- **Deleting a record or media item that a link points at is refused**, with the same reason
  as for relations ("Used by Main menu and 2 pages. Remove those links first."). A menu that
  silently loses an entry when a page is deleted is the WordPress problem; refusing is
  Pannier's existing rule for relations and media, and the "Used by" list says where to look.
- **Unpublishing is allowed**: the link resolves to `null` for the public and drops out of
  menus (section 3) until the page is back.
- Restoring a deleted record makes links to it resolve again; it was never removed from them.

**Kind changes** (rows for ADR 0019's table):

| From → to | Plan |
| --- | --- |
| URL, text → link | Converted: a value that is a valid link URL becomes `{"type": "url", "url": …}`; others are cleared and counted |
| Relation → link (the target among `Targets`) | Converted: an ID becomes `{"type": "record", "collection": target, "id": …}` |
| Media → link | Converted: `{"type": "media", "id": …}` |
| Link → URL | Converted: URL links keep their URL, record and media links are cleared and counted |
| Link → anything else | Refused |

Moving a group of label and URL (the starters' `nav`) to links is a kind change inside items,
which the planner already handles for sub-fields.

**API shapes.** OpenAPI gets one `Link` schema per field (its `Targets` and kinds as enums):

```yaml
Link_cta:
  oneOf:
    - {type: object, required: [type, collection, id], properties: {type: {const: record}, collection: {enum: [pages, articles]}, id: {type: string, format: uuid}, fragment: {type: [string, "null"]}, label: …, new_tab: …}}
    - {type: object, required: [type, url], properties: {type: {const: url}, url: {type: string, maxLength: 2048}, label: …, new_tab: …}}
    - {type: object, required: [type, id], properties: {type: {const: media}, id: …, label: …, new_tab: …}}
  discriminator: {propertyName: type}
```

with `_url`, `_label` and `_state` as read-only properties in responses. TypeScript gets a
discriminated union:

```ts
type Link<C extends string = string> =
  | { type: "record"; collection: C; id: string; fragment?: string | null; label?: string | null; new_tab?: boolean }
  | { type: "url"; url: string; label?: string | null; new_tab?: boolean }
  | { type: "media"; id: string; label?: string | null; new_tab?: boolean };
type ResolvedLink<C extends string = string> = Link<C> & { _url: string | null; _label: string | null; _state?: "draft" | "missing" };
```

and generated Go a `pannier.Link` struct with `Type`, `Collection`, `ID`, `Fragment`, `URL`,
`Label`, `NewTab`, `ResolvedURL` and `ResolvedLabel`.

**The admin.** One input: a segmented control (Page, Address, File) over a record picker (the
⌘K search, limited to `Targets`), an address input or the media picker, then Label (with the
target's title as its placeholder) and "Open in a new tab". A link to an unpublished record
shows "Not published: hidden from visitors"; a link inside a menu to such a page shows the same
in the menu's list. All text through `t()`.

### 2. Page trees

**A collection option, not a preset.** Storage, uniqueness and cycles have to be enforced by
the store, and a developer should own their `pages` collection (ADR 0037: starters are code
people change). So:

```go
var Pages = &schema.Collection{
	Name:   "pages",
	Drafts: true,
	Tree:   true, // adds a parent relation; slugs unique among siblings; _path and _breadcrumbs
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Localized),
		schema.Slug("slug", "title", schema.Required, schema.Localized),
		schema.Blocks("sections", Blocks, schema.Localized),
	},
}

Site: pannier.Site{Routes: map[string]pannier.Route{"pages": {Path: "{_path}"}}}  // or "/docs{_path}"
```

- `Tree: true` needs exactly one slug field and adds a builtin `parent` relation to the
  collection itself (in the right column), unless the collection declares one with that name
  and target. `TreeDepth` limits depth (default 5, at most 10).
- **Parent is shared, not localized**: a page has the same place in every language. Slugs may
  be localized, so paths are per locale.
- **Slugs are unique among siblings** (per locale), not across the collection: `/about/team`
  and `/careers/team` may both exist. `schema.Unique` on the slug of a tree collection is
  refused at startup, with that reason.

**Paths are derived data, kept in a table of their own**, like the references index:

```
pannier_paths
  collection   string(63)
  record_id    UUID
  published    boolean          working and published copies apart (ADR 0024)
  locale       string(35)       every configured locale, the slug resolved with fallback
  parent_id    UUID, nullable
  depth        integer          1 for a root page
  ancestors    JSON             the ancestors' IDs, root first
  path         string(1000)     "/about/team", percent-encoded segments
  unique (collection, published, locale, path)
  index  (collection, published, parent_id)
```

- `_path` is a system key on records of tree collections (read-only, from this table), and
  `{_path}` a route placeholder, so `_url`, sitemaps, preview and redirects all follow the tree.
  `filter[_path][eq]=/about/team` and `[starts]=/about/` use the table's index; the local API
  gets `q.AtPath(ctx, path)` for a monolith's catch-all route.
- **Moving a page** (a new parent or slug) rewrites the rows of the page and all its
  descendants in the same transaction, for the copy that changed: saves move the working rows,
  publishing moves the published rows. **Descendants get no versions**: their content did not
  change, only where they appear, and their path is derived from their ancestors' versions. A
  path that would clash with an existing one refuses the whole move with a 422 naming the
  clash. `RebuildPaths` (and `pannier:doctor --fix`) rebuild the table from the records, as for
  references.
- **Cycles and depth are refused** on write, from the proposed parent's `ancestors`: "About
  cannot be inside Team, because Team is inside About." and "Pages go at most 5 levels deep."
  The admin's parent picker leaves out the page itself and its descendants.
- **Drafts.** The published path is built from the published copies of the ancestors. **A page
  whose ancestor is not published has no published path**: it is not on the site, not in the
  sitemap, and `_url` is `null` for the public. The publish dialog warns ("This page will not be
  on the site until About is published"), and unpublishing a page warns how many pages under it
  go too. Deleting a page with children is refused by the existing relation check ("Used by 3
  pages"); the dialog offers to open them.
- **Redirects** (ADR 0033 phase 3, answering its question 8 for trees): when a publish changes
  the published paths of a subtree, Pannier adds an automatic redirect for each published
  descendant whose URL changed, with `to_record`, in the same changeset. Renaming a section with
  40 pages adds 40 redirects, all pointing at records, so none chains.
- **Breadcrumbs**: `_breadcrumbs`, a computed key, the ancestors and the page itself, root
  first: `[{"id": …, "title": …, "url": …}]`, in the read's locale, one query for the titles.
  Computed only when `fields` names it or no `fields` is given, as `_url` is. ADR 0033 phase 5's
  BreadcrumbList JSON-LD reads it, and the `breadcrumbs` view function renders a `<nav>` with
  `aria-label` and `aria-current="page"`.
- **Order of siblings** is by title unless the collection is `Orderable` (ideas #33), which the
  tree view then uses for dragging. Without ideas #33, the tree view does not reorder.

**The admin.** The collection's table gets a tree mode: rows indented under their parent,
expandable, with the path in a column, and the table's search and filters falling back to a
flat list. "Add page inside" in a row's menu. The parent is a picker in the right column, with
the resulting path under it as the editor types.

### 3. Menus

**A provided collection, `pannier.Menus()`**, holding any number of menus by key, rather than a
single per menu: editors can add a "Legal" menu without a deploy, and the templates ask for one
by key.

| Field | Kind | Notes |
| --- | --- | --- |
| `title` | text, required | "Main menu" |
| `key` | slug, required, unique | `main`, `footer`; what templates ask for |
| `items` | group (`label` text, `link` link, required, `children` group of `label` and `link`) | two levels, ADR 0025's nesting limit |

- **Depth is two levels**: items and their children. It is what ADR 0025's nesting allows, what
  a small site's header and footer need, and what is usable on a phone. A third level ("mega
  menus") would need deeper nesting and is left out.
- **Localisation: one structure for every language by default.** Labels left empty take the
  target's title in the read's locale, so most menus need no translation at all; a label that
  is written is the same in every language unless the menu is localized.
  `pannier.Menus(pannier.LocalizedMenus)` makes `items` localized as a whole (ADR 0029): each
  language has its own list, copied from the default with "Copy from English".
- **`_menu`**, a computed key on menu records, is the menu as visitors should see it: items as
  `{"label", "url", "new_tab", "children"}` with links resolved for the reader, **entries whose
  link does not resolve dropped, with their children**, and empty children lists left out. The
  stored `items` stay as they are, so editors see the dropped entries, marked.
- **Local API**: `cms.Site().Menu(ctx, "main")` returns `[]pannier.MenuItem` (`Label`, `URL`,
  `NewTab`, `Children`), in the request's locale, and `pannier.MenuItem.Active(r)` says whether
  the item or one of its children is the current page (by path). The `menu` view function does
  the same in templates.
- **REST**: `GET /api/v1/menus?filter[key]=main&fields=_menu`, an ordinary read with the
  computed key, under the menus collection's own permissions (the Public role needs read on it,
  as for any public content). One request per menu, cacheable with the API's ETags.
- Menus are a collection: versions, history, restore, the roles matrix ("may edit menus"), the
  agents of [ADR 0039](0039-agent-tools.md) and backups come free.

### 4. Site strings

**A provided localized single, `pannier.Strings(...)`**, with each string and its default
declared in Go:

```go
pannier.Strings(
	pannier.String("read_more", "Read more"),
	pannier.String("opening_hours", "Opening hours"),
	pannier.String("cookie_notice", "We use one cookie to remember your language.", pannier.Long),
)
```

- It is a single named `strings` with one localized text field per string (long text with
  `pannier.Long`), the default shown as each input's placeholder and help.
- **Defaults come from Go, at the end of the fallback chain.** A string nobody has written
  reads as its Go default, and `_fallback` names `"default"` for it (ADR 0029's `_fallback`
  gains that value). A developer adds a string in code and it works at once, in every language,
  until a translator writes it.
- `{{str "read_more"}}` in templates and `cms.Site().String(ctx, "read_more")` read in the
  request's locale, from one cached read per request. REST and headless use the single as any
  other: `GET /api/v1/strings?locale=el`.
- Removing a string from Go removes its field (a destructive plan step, as for any field).

**Why a provided collection and not only a documented pattern.** The pattern (a localized single
of text fields) works today, but misses the two things that make it pleasant: defaults that
apply to strings added after the single was created (a field `Default` applies only to new
records, and a single is created once), and a one-word view function. Both are small and
generic.

### 5. Core and presets

| Piece | Where | Why |
| --- | --- | --- |
| `schema.Link` | core (`schema`, `store`) | a stored format and references |
| `Tree`, `pannier_paths`, `_path`, `_breadcrumbs` | core | uniqueness, cycles and derived data must be the store's |
| `pannier.Menus()` | provided collection (root package) | a collection anyone could write, plus `_menu` and helpers |
| `pannier.Strings()` | provided collection (root package) | same, plus Go defaults |
| A pages collection | the starter's own code | developers own their page model (ADR 0037) |

Tenon ships pages, menus and strings as presets. Pannier already has the provided-collection
form of a preset (`pannier.Redirects()`, `pannier.Forms()`); menus and strings fit it. A pages
preset would hide the collection people most need to change, and with `Tree: true` it would be
three lines anyway. The Studio and Journal starters add `pannier.Menus()` and `pannier.Strings()`
and replace their `nav` groups; Studio's pages use `Tree: true`.

## Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `schema.Link`, `Targets`, `LinkKinds`; validation and normalisation; references rows; `_url`, `_label`, `_state`; `expand`; filters; delete checks and "used by"; kind conversions; OpenAPI, TypeScript, Go; the admin input; `docs/links.md` | Each kind valid and invalid (a `javascript:` URL refused); equal links stored alike; references rows per locale and copy; delete refused and "used by" listed; an unpublished target `null` for a guest and `"draft"` for an editor; `_label` fallback per locale; one query per target collection; kind conversions with counts; golden OpenAPI, TypeScript and Go; `npm run i18n:check` |
| 2 | `Tree`, `TreeDepth`, `pannier_paths`, `RebuildPaths`, `_path`, `{_path}`, `AtPath`, sibling-unique slugs, moves, cycles, depth, drafts rules, `_breadcrumbs`, `breadcrumbs`, the tree view and picker, descendant redirects | A move rewrites a subtree of 200 pages in one transaction with one version; a clash refuses the whole move; a cycle and a sixth level refused; per-locale paths with fallback; a child of an unpublished parent not in the sitemap; rebuild equals incremental; redirects per descendant, none chained; SQLite and PostgreSQL |
| 3 | `pannier.Menus()`, `LocalizedMenus`, `_menu`, `Menu`, `MenuItem.Active`, `menu` view function | Dropped entries with children; labels from titles per locale; a localized menu per locale; `Active` on a child path; guest and editor reads differ |
| 4 | `pannier.Strings()`, `String`, `Long`, `"default"` in `_fallback`, `str`, `Content.String` | A string added in Go reads its default in every locale; a written translation wins; one read per request |

## Alternatives considered

- **A link as several columns.** Indexable without the references table, but breaks "a field
  is a column" everywhere and does not help links inside items.
- **A link as two fields** (a relation and a URL, one of them empty). No new kind, but no single
  input, no label, nothing to tell an unpublished target from an outside link, and every
  template checks both.
- **Links that set themselves to empty when the target is deleted** (Payload's set-null).
  Deletes never block, but a menu loses entries silently; Pannier refuses deletes of anything in
  use everywhere else.
- **Paths stored on the records** (Payload's breadcrumbs). Simple reads, but moving a parent
  writes a version for every descendant, filling history with changes nobody made.
- **Paths computed on every read by route functions** (what ADR 0033's `DocPath` example does).
  No table, but no uniqueness, no lookup by path without a scan, and one query per level per
  record.
- **A pages preset** (Tenon). Fast to start, but it is the collection a site changes most.
- **One single per menu.** Clear in code, but a new menu needs a deploy.
- **Menus of three or more levels.** Possible with a tree collection of menu items; heavier for
  editors, rare on small sites, and outside ADR 0025's nesting.
- **Site strings in translation files** (gettext, JSON per locale). Familiar to developers, but
  editors cannot change them, and the admin's language system (ADR 0036) is for the admin, not
  the site.

## Consequences

- Public API added: `schema.Link`, `Targets`, `LinkKinds` and the link kinds; the stored and
  read shapes of links (`_url`, `_label`, `_state`, `_record`); `Collection.Tree` and
  `TreeDepth`; `_path`, `_breadcrumbs`, `{_path}`; `Query.AtPath`; `pannier_paths`;
  `pannier.Menus()`, `LocalizedMenus`, `_menu`, `MenuItem`, `Content.Menu`; `pannier.Strings()`,
  `String`, `Long`, `Content.String`; the `menu`, `str` and `breadcrumbs` view functions; and
  `"default"` as a `_fallback` value. `menus` and `strings` become names the provided
  collections take when added.
- ADR 0019 gains the link format and its kind-change rows; ADR 0033 gains `{_path}` and
  descendant redirects (its question 8); ADR 0029's `_fallback` gains `"default"`. Each as a
  dated note when this record is accepted.
- `pannier_paths` is a new Pannier table: backups, `pannier:doctor` and the architecture test must
  know it. It holds no personal data and can be rebuilt.
- Reads of records with links cost one query per target collection; tree moves cost a write per
  descendant row, not per version.
- Deleting a page that a menu links to now needs the menu changed first. That is intended, and
  the refusal says where.

## Questions for the owner

1. **A link is one JSON value (record, URL or media, with label, new tab and a fragment),
   stored in one column, with its targets in the references index?** Recommended: yes.
   Alternative: a column per part.
2. **URL links follow rich text's rules (`http`, `https`, `mailto`, `tel`, paths,
   fragments)?** Recommended: yes, one rule for every link in Pannier.
3. **Links count as references: deleting a linked record or file is refused, unpublishing drops
   the link for visitors?** Recommended: yes, as relations do.
4. **An empty label reads as the target's title in the read's locale?** Recommended: yes; most
   links then need no translation.
5. **Page trees as a collection option (`Tree: true`) with paths in a derived `pannier_paths`
   table, so moving a parent writes one version, not one per descendant?** Recommended: yes.
   Alternative: paths stored on each record (Payload).
6. **Slugs unique among siblings in a tree, and the parent shared across languages?**
   Recommended: yes.
7. **A page under an unpublished page is not on the site?** Recommended: yes, with warnings in
   the publish and unpublish dialogs.
8. **Automatic redirects for every moved descendant (ADR 0033 question 8)?** Recommended: yes,
   with `to_record` targets.
9. **Menus as a provided collection of keyed menus, two levels deep, one structure for every
   language unless `LocalizedMenus`, with unresolved entries dropped in `_menu`?**
   Recommended: yes.
10. **Site strings as a provided localized single with defaults in Go, rather than a documented
    pattern?** Recommended: yes.
11. **No pages preset; starters declare their own pages with `Tree: true`?** Recommended: yes.
12. **Order?** Recommended: links, menus and strings before the Studio starter in Milestone 2;
    page trees right after ADR 0033 phase 3 (redirects), and before Studio if Studio nests
    pages.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above: links as one JSON value counted as
references, page trees as `Tree: true` with derived paths and automatic redirects, menus and site
strings as provided collections, no pages preset. Links, menus and strings come before the Studio
starter in Milestone 2; page trees follow ADR 0033 phase 3.

## Note, 2026-12-09: phase 1 as built

Phase 1 (the link field) is built as decided, with these details settled in the code:

- `schema.Operators` gives a link `eq` and `null`, for filters and rules alike: `eq` takes
  what the link points at, `pages:<id>` or `media:<id>`, in both evaluators (shared vectors in
  `schema/testdata/rules/links.json`). A filter on `eq` matches a link in any locale.
- In a read of drafts (the admin, `?draft=true`), a link to a page that is not published
  resolves to its working copy and carries `_state: "draft"`, so the editor shows the page's
  title and "Not published: hidden from visitors". In a read of published copies it is `null`,
  with `_state` for readers who may preview the target's collection. `_state: "missing"` for a
  file goes to readers who may change the media library.
- A link to an address reads with `_label` the address as written (`/search`), and `_url`
  the address made absolute against `Site.URL`.
- With no routes, a link without `Targets` may point at every collection but the redirects.
- The keys a read adds are dropped from input, not refused, so a record read from the API can
  be written back.
- Links inside records that a read expands to are not resolved, like computed keys.

## Note, 2026-12-09: phase 3 as built

Phase 3 (menus) is built as decided, with these details settled in the code:

- **An entry is a link, without a label of its own.** The table above lists a `label` text
  beside each entry's `link`, but a link already has a label, whose placeholder in the admin
  is the page's title; two label inputs per entry would leave editors guessing which one
  shows. So `items` and `children` hold `link` (required) and `children`, and the entry's
  label is the link's: written, or the target's title in the read's locale, or the address.
- `_menu` is on a read of one menu by default, and on lists when `fields` names it, as
  `_seo` is; records a read expands to never have it (their links are not resolved).
- In a read of drafts (an editor's preview), entries for pages that are not published
  resolve to their working copies and stay in `_menu`; for everyone else they are left out.
  The menus collection itself has no drafts: a saved menu is live.
- **The current item.** `MenuItem.Current(r)` is true when the entry's URL has the
  request's path (decoded, without a trailing slash, query and fragment ignored) on the
  request's host or as a path; `Active(r)` when the entry or one of its children is current.
  A page under an entry's page does not make it active: without page trees a URL says
  nothing about ancestry. Phase 2 can add that from `_path` (an entry is active when the
  current record's ancestors include its target) without changing the API.
- The `menu` view function reads as the site (published content), in the locale whose
  address the request is on, which Pannier finds from `Site.Locales` and the request's host
  and path as redirects do; a second argument names a locale. It returns `pannier.MenuLink`
  values with `Current` and `Active` worked out, since a template has no request to pass.
  Pannier adds a small web middleware, only with `pannier.Menus()`, that keeps the request
  for it.
- `Menus()` refuses a route for the menus collection and a second menus collection, and
  links without `Targets` do not point at menus, as they do not at redirects.
- The Journal starter uses `LocalizedMenus`: its "Articles" entry is an address
  (`/articles`, `/el/articles`), which a shared list could not give per language. The
  reference app uses one shared list.

## Note, 2026-12-09: phase 2 as built

Phase 2 (page trees) is built as decided, with these details settled in the code:

- **Rows per locale.** A collection with localized fields has a row per page, copy and
  locale; one without has a single row per page and copy, under the locale `""`, read
  in every locale. A page without a slug in a locale has no path there, nor have the
  pages under it.
- **Clashes are checked in both copies**, as unique values are: a save cannot take a path
  another page has published, so a publish never meets a clash a save could have shown.
  The 422 is on the slug and names the page in the way ("The address /about/team is
  already taken by Team.").
- **Cycles and depth** are checked by walking up the parent column (one query per level,
  at most 11), not from `ancestors`, so a page without a path (no slug yet) cannot be put
  inside its own child either. Both are 422s on `parent`.
- **Moves on the event.** A write to a tree collection lists the pages whose public paths
  it changed in `store.Event.Moves` (before and after, by locale): the published copies'
  in a collection with drafts, the working copies' in one without. Pannier's automatic
  redirects read it, for `{_path}` routes, and call `RecordMoved` per page; a page's
  address in a language it has no translation in gets none, as ADR 0033's note of
  2026-12-09 decided for fallback pages.
- **`{_path}`** must be the route's only placeholder (`"{_path}"`, `"/docs{_path}"`).
- **`_path`** is set on every read of a tree page, expanded ones too, so `_url`, link
  fields and sitemaps follow the tree; with `locale=*` it is an object by locale.
  `_breadcrumbs` is a computed key like `_url`, `null` for a page without a path.
- **Order.** Without ideas #33 the tree view does not reorder: siblings are by title, and
  Alt+↑/↓ have nothing to do. The keyboard alternative to dragging (WCAG 2.5.7) is
  Alt+→ (into the page above), Alt+← (out of the parent) and the Move dialog (M).
- **`pannier:doctor --fix`** does not exist (doctor changes nothing); the rebuild is
  `pannier:paths --rebuild`, and doctor warns when a tree has pages but no paths.
- **The planner** adds a step that fills the paths when a collection becomes a tree with
  pages already, after any step that changes a tree's tables, and one that removes them
  when a collection stops being a tree. Existing pages become top-level pages at the paths
  they had, so a route changed from `/pages/{slug}` to `/pages{_path}` keeps every URL.
- Deleting a page with pages under it is refused by the existing relation check; the
  dialog does not yet offer to open them.

## Note, 2026-12-09: phase 4 as built

Phase 4 (site strings) is built as decided, with these details settled in the code:

- **The generic piece is `schema.Field.ReadDefault`**, a text a read gives a text or long
  text field while it has no value in the locale read nor in one it falls back to. It is
  never written, so changing a default in Go changes every language without text of its
  own, and the planner ignores it. The store fills it after a top-level `Get` or `List` in
  one locale with fallback; reads with `fallback=false` or `locale=*`, expanded records and
  a write's response show what is written. `pannier.String` sets it; nothing else does yet.
- **No record until someone saves.** The single is not created for the defaults: `str` and
  `Content.String` read the defaults from Go when there is none, and REST lists nothing,
  as for any single not saved yet.
- **Placeholders.** A string may hold `{name}` placeholders, filled from name and value
  pairs (`{{str "by_author" "author" .name}}`); one without a value stays as written, so a
  translator's typo shows rather than failing the page. A name not declared is an error.
- **The language** is that of the request's address, as for `menu`; `StringIn` names one.
  The per-request cache is a web middleware Pannier adds only with `pannier.Strings()`,
  keyed by reader and language.
- **Labels** are the name in sentence case unless `schema.Label` gives one, and go through
  the translation files as `strings.<name>`; the Journal and the reference app give
  labels where the name reads badly ("Byline" for `by_author`).
- **The admin** leaves an unwritten string empty, with its default as placeholder and
  under it, with **Copy the default**; it never writes the default down. The compare view
  shows the other language's default where it has no text.
- Without locales, the strings are plain text fields, and an empty one reads as its
  default (with no `_fallback` to say so).

## Note, 2026-12-24: entries to an address

Phase 3 made an entry to an address active only on its own page, since a URL says nothing
about ancestry. Building panniercms.com showed what that costs: its menu's `/guides` was
never marked on a guide, and the site worked the section out by itself. An address an editor
puts in a menu is nearly always a section of the site, so such an entry is now active on the
pages under it. A home page's entry, the site's or a language's, is not, and an entry to a
record outside a page tree stays as it was.

In a template the entry's URL is the path as written, as docs/menus.md's "a link to an address
is used as written" says; `_menu` and `Content.Menu` keep the whole address, for a front end
elsewhere.
