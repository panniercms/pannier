# Duplicating

Every record can be copied: from its editor, from the collection's table (one row, or
every selected row), from a page tree with or without the pages under it, through the
REST API and the local API. Roles can be copied too. A copy is an ordinary new record,
so nothing about it is special afterwards.

The public parts (`POST /api/v1/{collection}/{id}/duplicate` and its `{"data": [...]}`
answer, `Query.Duplicate`, `store.DuplicateOptions` and `Event.CopyOf`) were approved by the
project owner on 2026-12-09 as built; they follow the deprecation rules of
[ADR 0017](adr/0017-versioning-and-releases.md) from the first release.

## What a copy is

A copy is made by the same create as a record an editor types in: the permission to
create, validation, the `BeforeWrite` and `BeforeCommit` hooks, the database checks, the
write and a version of its own (version 1, by the person who copied it), in one
transaction (`Duplicate` on a query of the local API). In a collection with drafts the copy is a draft,
whatever the original's status; `Required` is checked when it is published, as for any
draft. A localized record is copied in every locale. Someone who may not preview drafts
copies the published copy.

What a copy cannot keep is changed so the create does not fail on it:

| Value | In the copy |
| --- | --- |
| The title (a text field) | Followed by "(copy)" in a language: see below. Shortened at a word when the field's limit would be passed. A unique title gets a number when that is taken: "Go (copy) 2". |
| A unique slug (`schema.Unique`), and a tree's slug | The original's slug followed by `-copy`, or `-copy-2`, `-copy-3` and so on: the first that no record has, in any copy or locale (for a tree, among the page's siblings). |
| Other unique values (an email, a code) | Left empty: nothing says what they should be. |
| A sequence (`schema.Sequence`), such as a booking's reference | A new number, as any new record gets, even when it is the title. |
| A field set by actions (`schema.SetByActions`), such as a booking's status | The field's default: its actions have not run on the copy. |
| A field set by code (`schema.SetByCode`), such as a booking's total | The field's default, which the hooks that fill it in then do for the copy. |
| Everything else | The same, links and media included. |

Why `about-copy` rather than a slug made again from the marked title: it reads like the
original's address in every language and script (a title in Greek or Cyrillic gives no
Latin slug), a second copy of the same page still gets a free one, and an address written
by hand stays recognisable.

`store.Event.CopyOf` holds the original's ID in the hooks of a copy's create, so a
collection whose records cannot have twins can refuse one with a reason.

## The word "(copy)" in each language

The words are the server message `server.document.copyTitle`, `{title} (copy)`, in the
admin's catalogues (`admin/src/locales`), so translators can move or change them: a
French catalogue would write `{title} (copie)`. Greek is the only catalogue that
translates it so far; the others write English until a translator adds it.

- A **localized title** gets the word of each locale's language: "About (copy)" in
  English and "À propos (copie)" in French, in one copy, once the French catalogue has
  the word. A content locale is matched to an admin language (`fr-CA` finds French),
  whether or not the admin offers it.
- A **title that is not localized** gets the word of the person duplicating: their admin
  language. Through the API, the language the token's user chose in the admin, else the
  request's `Accept-Language`, else the site's (`Config.AdminLanguage`).
- A language without a translation writes English. The local API writes the site's admin
  language unless `DuplicateOptions.CopyTitle` says otherwise.

## Pages and their subpages

In a tree collection ([docs/trees.md](trees.md)) a copy keeps its parent, so it sits
beside the original with a free slug: `/about/team` gives `/about/team-copy`.

**Duplicate with subpages** copies the page and every page under it, keeping their
structure under the new copy: `/about`, `/about/team` and `/about/team/ada` give
`/about-copy`, `/about-copy/team` and `/about-copy/team/ada`. The pages under it keep
their titles and slugs, since nothing else is under the new copy. Every page is created
through the same path, each with its version, in one transaction and one changeset: one
refusal (a hook, a permission) leaves nothing copied. The copies are drafts in a
collection with drafts. A page the person cannot read (unpublished, for someone who may
not preview) is left out with the pages under it. At most 500 pages are copied at once.
The copy sits at the original's depth, so the tree's `TreeDepth` holds.

## In the admin

- **The editor**: More actions → **Duplicate** opens the copy. In a tree, a page with
  pages under it also has **Duplicate with subpages**. Both wait for unsaved changes to be
  saved: the copy is made from the last save.
- **The table**: **Duplicate** in the bar of the selected rows copies each (not the pages
  under them), and each row's menu (⋮, "Actions for …") has **Duplicate** for that row.
  The list reloads, a message says how many were copied ("Copied 3"), and the details
  list any that were refused, with why. After the bar's action, focus goes to the
  checkbox that selects the page; after a row's, it stays on that row's menu button.
- **The tree**: "Duplicate *page*" above the tree, for the page that has the focus, offers
  **Duplicate** and **Duplicate with subpages**; the copy opens in the editor.
- **Roles**: **Duplicate** on a role creates "*Label* (copy)" named `<name>-copy` (or
  `-copy-2`, within the 40 characters a name may have) with the same permissions, locales
  and description, through the same create as the form: permission to create roles, and
  a role that covers it (you cannot copy a role that may do more than yours). It is
  recorded with a version, as any role change. A copy of Public is an ordinary role.
- The Duplicate actions show only to people who may create records of the collection.

## Through the API

```http
POST /api/v1/pages/{id}/duplicate?with=subpages&locale=fr
```

answers `201` with the copies, the record's first, each as a read in `locale` would
return it (with `_path`):

```json
{"data": [{"id": "…", "title": "About (copy)", "_path": "/about-copy", "_status": "draft"},
          {"id": "…", "title": "Team", "_path": "/about-copy/team", "_status": "draft"}]}
```

`with=subpages` is for tree collections only (a 422 elsewhere). The errors are a create's:
403 without permission to create, 404 for an unknown ID, 422 when a hook or validation
refuses the copy, and 409 for a single collection. OpenAPI documents the path for every
collection that can be copied.

From Go, `Query.Duplicate`:

```go
copies, err := cms.System("Import").Collection("pages").
	Duplicate(ctx, id, store.DuplicateOptions{Subpages: true})
```

## What cannot be copied

- **Singles** hold one record (a 409 through the API; no Duplicate in the admin).
- **Redirects**: a redirect's From address can have one redirect only, so a copy could
  only be refused; the admin offers no Duplicate and the API answers 422 with "A redirect
  cannot be duplicated…".
- **Menus** can: the copy's key is `main-copy`, which no template asks for until you
  change it.
