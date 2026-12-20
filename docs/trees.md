# Page trees

A tree collection holds pages under pages: `/about`, `/about/team`, `/about/team/ada`.
Pannier keeps each page's path, refuses a page inside itself, keeps slugs unique among
siblings, moves a page's descendants with it and adds redirects for every page that
moved. See [ADR 0040](adr/0040-site-structure.md) for why it works this way.

```go
var Pages = &schema.Collection{
	Name:   "pages",
	Drafts: true,
	Tree:   true, // a parent relation; slugs unique among siblings; _path and _breadcrumbs
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Localized),
		schema.Slug("slug", "title", schema.Required, schema.Localized),
		schema.Blocks("sections", Blocks, schema.Localized),
	},
}

Site: pannier.Site{Routes: map[string]pannier.Route{"pages": {Path: "{_path}"}}} // or "/docs{_path}"
```

- `Tree: true` needs exactly one slug field, which must not be `Unique`: `/about/team` and
  `/careers/team` may both exist. Pannier refuses both mistakes at startup, saying why.
- It adds a relation called `parent` to the collection itself, in the editor's right
  column, unless the collection declares one with that name and target. The parent is
  shared, not localized: a page has the same place in every language. Slugs may be
  localized, so paths are per locale, the slug resolved with fallback as a read resolves it.
- `TreeDepth` limits how deep the tree goes: 1 to 10, 5 by default. A sixth level is
  refused with "Pages go at most 5 levels deep."
- Pages under one parent are in order of title. A tree has no order of its own yet (ideas
  #33), so the admin moves pages under other pages but does not reorder them.

## Paths

A page's path is its ancestors' slugs and its own, each after a `/`, percent-encoded:
`/about/team`. Paths are derived data, kept in a table of their own (`pannier_paths`, one
row per page, copy and locale), so moving a parent writes one version, the parent's, not
one per descendant: their content did not change, only where they appear.

- **Reads.** `_path` is a system key on every page: the path in the copy and locale read,
  or `null` when the page has none there. With `locale=*` it is an object by locale.
- **Routes.** `{_path}` is a route placeholder, the whole path, so `_url`, sitemaps,
  "Open on site", previews, link fields and redirects follow the tree. It is the route's
  only placeholder, with text before it if you like: `"/docs{_path}"`.
- **Lookups.** `filter[_path]=/about/team`, `filter[_path][starts]=/about/` (the pages
  under About) and `filter[_path][null]=true` use the table's index. The local API's
  `AtPath` is what a monolith's catch-all route calls:

  ```go
  route.Get("/pages/{path...}", func(r *web.Request) *web.Response {
  	page, err := pannier.From(r).Site().Collection("pages").AtPath(r, r.PathValue("path"))
  	if errors.Is(err, store.ErrNotFound) {
  		return web.Abort(http.StatusNotFound)
  	}
  	…
  })
  ```

  The path may be decoded or percent-encoded, with or without a trailing slash.
  `pannier.Of[Page](…).AtPath` returns a typed page.
- **Slugs unique among siblings.** A save that would give a page a path another page has,
  in either copy, is refused with a 422 on the slug that names the page in the way ("The
  address /about/team is already taken by Team."), as unique values are checked, so
  publishing never meets a clash a save could have told you about.
- **Cycles** are refused: "About cannot be inside Team, because Team is inside About."
  The admin's parent picker leaves out the page itself and the pages under it.
- **Moving a page** (a new parent or slug) rewrites the paths of the page and all its
  descendants in the same transaction, for the copy that changed: a save moves the working
  copies, publishing moves the published ones. A clash anywhere refuses the whole move.
  Moving a subtree of 200 pages takes a few milliseconds on SQLite and PostgreSQL.
- `pannier:paths --rebuild` (`store.RebuildPaths`) fills the table again from the pages,
  after writing to a tree collection's table outside Pannier; `pannier:doctor` warns when a
  tree has pages but no paths. `pannier:migrate` fills it when a collection becomes a tree,
  and existing pages become pages at the top, at the paths they had.

## Drafts

The published path is made of the published copies of the page and its ancestors. **A
page whose ancestor is not published has no published path**: it is not on the site, not
in the sitemap, `AtPath` does not find it, and `_url` is `null` for visitors. Publishing
the ancestor puts it back.

- The admin's publish button warns first: "This page will not be on the site until About
  is published." The unpublish dialog says how many published pages under it go too.
- Deleting a page with pages under it is refused by the relation check ("This page is
  still used by 3 records in Pages"); move or delete those first.

## Redirects

With `redirects.Collection()` among the collections and automatic redirects on, a write that
moves the public paths of a subtree adds an automatic redirect for **each** page whose URL
changed, in each language, pointing at the page (`to_record`) in the same changeset.
Renaming a section with 40 pages adds 40 redirects, and none chains: each leads to its
page's current address. The public paths are the published copies' in a collection with
drafts (so a publish moves them), the working copies' in one without. Moving a page back
removes the automatic redirect that would lie over it. The publish dialog lists where the
page moves and says how many pages under it move with it.

`pannier.RecordMoved` is the entry point a write uses, and `store.Event.Moves` lists the
moves (the page and its descendants, each with its paths before and after by locale) to
`BeforeCommit` and `AfterWrite` hooks.

## Breadcrumbs

`_breadcrumbs` holds the pages above the page and the page itself, root first, in the
locale read: `[{"id": …, "title": "About", "url": "https://example.com/about"}, …]`. It
costs one query for the titles and URLs of every page's ancestors in a read, and comes
like `_url`: without `fields`, or when `fields` names it. A page without a path has `null`.

The `breadcrumbs` view function renders it as a `<nav>` with a list of links, the last
with `aria-current="page"`:

```html
{{with ._breadcrumbs}}{{if gt (len .) 1}}{{breadcrumbs .}}{{end}}{{end}}
{{breadcrumbs .page._breadcrumbs "Fil d’Ariane"}}   {{/* the nav's aria-label in the page's language */}}
```

## The admin

- The collection's page shows the tree: pages under their parents, opened one level at a
  time, with each page's path and status. It is a WAI-ARIA tree: one Tab stop, ↑ and ↓
  move, → opens a page's children (and moves into them), ← closes them (or goes to the
  parent), Home and End, Enter opens the editor. A search or a filter lists the pages
  flat, as the table does; "Table" switches to the table for good.
- **Moving** a page: drag it onto another page, or onto "Drop here to move the page to the
  top level". Without a pointer (WCAG 2.5.7): **Alt+→** moves it into the page above it,
  **Alt+←** out of its parent, and **M** (or "Move…" above the tree) opens a dialog with a
  parent picker and "At the top level". The server refuses a cycle, a tree too deep or a
  taken path, and the dialog says why.
- "Add page inside" (above the tree, or in a page's row) opens a new page with its parent
  chosen.
- "Duplicate *page*" (above the tree) copies the page beside it with a free slug
  (`/about/team-copy`), or with **Duplicate with subpages** the page and every page under
  it, keeping their structure under the copy, in one transaction. The editor's More
  actions offers both too. See [docs/duplicating.md](duplicating.md).
- The editor shows the page's ancestors in its breadcrumbs, and the parent picker in the
  right column, with the address the page will have under it as you type.

## API shapes

OpenAPI gives tree records `_path` (string or null) and `_breadcrumbs` (an array of
`Breadcrumb`, or null), both read-only. TypeScript has `readonly _path?: string | null`
and `readonly _breadcrumbs?: Breadcrumb[] | null`; generated Go types have `Path string`
and `Breadcrumbs []pannier.Breadcrumb`.
