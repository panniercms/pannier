# 46. String translation

Status: Accepted, 2026-12-11, with the storage choice and "Still correct" (see the note at the end). Builds on site strings
([ADR 0040](0040-site-structure.md), phase 4), content localisation
([ADR 0029](0029-content-localisation.md)), versions ([ADR 0007](0007-versions.md)), hooks
([ADR 0030](0030-local-api-and-hooks.md)), admin languages ([ADR 0036](0036-admin-languages.md))
and field and record permissions ([ADR 0043](0043-field-and-record-permissions.md)).

## Context

Site strings are the templates' own words ("Read more", "Page {page} of {pages}"), declared in
Go with `pannier.Strings` and `pannier.String` and kept in a localized single (ADR 0040). Editors
changed them through that single's ordinary form: one long page of inputs, each saying "Not
written yet. The site shows the default:" with a **Copy the default** button. For a translator
that is the wrong tool. Nothing says which strings still need a translation, nothing says which
translations are out of date, there is no search, and a string's English sits in a compare view
rather than beside the input. Translators who work outside the admin have no file to take away.

The owner asked for a screen like WPML's String Translation.

## The owner's choices (2026-12-11)

1. **Scope: site strings only.** Menus, forms and content records are not in scope.
2. **Layout: a table, edited in place.** One row per string: the string (label, section, name and
   help), its source, and the chosen target language as an editable cell (a text area for
   `pannier.Long`). A language picker; one editable column on a site without locales. A search
   over name, label, source and translation. Filters All / Not translated / Translated / Source
   changed, where "Source changed" means the source text changed after the translation was
   saved. A progress count per language ("Ελληνικά 34 of 52"). Rows grouped under the section
   headings. Edited cells marked; one Save (⌘S and the sticky save bar) writes every changed
   cell as **one** save through the normal write path, so one version and one entry in History
   and Activity. "Use the default" and "copy the source" stay, as small actions per row. A
   translation that drops or misspells a `{param}` of its source shows a warning, without
   blocking the save.
3. **Files: JSON export and import, per language.** Export downloads `{"name": "text", …}` for one
   language. Import uploads such a file and first shows a preview (what changes, what is
   unchanged, unknown keys, placeholder warnings, texts that are too long); confirming saves
   through the same write path, as one save. Permissions are those of editing the language.

## Decision

### The screen

`/admin/strings?locale=el` (`internal/adminui/strings.go`, `admin/src/pages/Strings.tsx`). It
opens on the first language besides the default that the user may edit, as translators are who
it is for. The sidebar's **Site strings**, the command palette and every link to the strings
record open it: `/admin/collections/strings` and `/admin/collections/strings/{id}` redirect to
it. The record's **versions** still open on the ordinary editor
(`/admin/collections/strings/{id}/versions/{n}`), read-only, for compare and restore; the
screen's **Recent saves** links to them. Nothing else of the old form is reachable.

**The source** of a string in a language is the default language's written text, or the
string's default from Go when none is written. In the default language itself, and on a site
without locales, it is the default from Go, so "Source changed" there means "the developer
changed the default since this text was written".

**Saving** is `PUT /admin/strings` with the language, the version the page loaded and the
changed cells. It is one `Store.UpdateIn` (or `CreateIn` while there is no record) in that
language, so it takes the usual path (permission, validation, database checks, write,
`version.Append`) and gives one version whose `changed` names each string (`title.el`). An
emptied cell sends `null`, so the string reads as its source again. A stale version is refused
as on the form. **History** on the screen summarises each save as "3 strings in Ελληνικά",
never string by string.

**Still correct.** A translator whose translation survives a change of source marks it "Still
correct"; the same Save records the current source for it, in the same transaction, without a
version (no content changed).

**Files.** `GET /admin/strings/export?locale=el` downloads every string the user may see, in
declaration order, **with an empty text for each string that has none**, so a translator sees
what is left to do. On import an empty text means "nothing given" and leaves the string as it
is, so an exported file comes back without clearing anything. `POST /admin/strings/import/preview`
answers what the file would do (changes with placeholder warnings, unchanged, empty, unknown
names, values that are not text, strings the role may not change, texts longer than the
string's limit) and saves nothing; `POST /admin/strings/import` recomputes the same plan and
saves its changes as one save. Files over 1 MB are refused.

**Permissions.** The screen reads as the user. Hidden strings (ADR 0043) are left out of the
table, the export and the import's matching (an import naming one lists it with unknown
names); read-only strings show locked, and an import skips them, listed. Editing, "Still
correct" and import need what editing that language needs: update on `strings` and the role's
languages (create while there is no record). A user who may only read sees the table without
editors. "View as" shows the screen as the user sees it; its writes are refused, as everywhere.

### Storage: a side table of source hashes

The strings themselves are stored exactly as before: the single, its versions, the delivery
API and `str` do not change. The only new storage is what "Source changed" needs:

```
pannier_string_sources
  id           "<locale>:<name>"   primary key
  locale       the language's code ("" on a site without locales)
  name         the string's name
  source_hash  SHA-256 of the source text the translation was saved against
  updated_at
```

A **BeforeCommit hook** on the strings collection, which Pannier adds itself
(`pannier: string sources`), keeps it: for each string a save writes in a language
(`Event.Changed`, `read_more.el`), it stores the hash of that string's current source, read in
the same transaction; for one the save empties, it drops the row. Because it is a hook, every
way of saving keeps it: the screen, the import, the API, the local API, a restore, a seeder.
A translation is "Source changed" when its row's hash differs from the hash of its source now.
A translation with no row (saved before this table existed) counts as translated, not changed.

Rows of a string removed from Go, or of a removed locale, are harmless leftovers; nothing reads
them.

#### Alternatives considered

- **Derive it from the versions, with no new storage.** The versions already say when
  `read_more.el` and `read_more.en` last changed, as the editor's "outdated" hint does
  (ADR 0029). But a version holds only written values, so a change of a **default in Go**, which
  needs no save, would never show; and a translation made against the default would never be
  compared with the English written later. It also means reading the whole history on every
  page.
- **Store the source hashes in the version's data.** That changes the version format, which
  every API client, restore and compare reads, for one screen's needs; and the hash a
  translation stands on would have to be found by walking versions back to its last change.
- **Store the source text itself, not a hash.** It would let the screen show the old source
  beside the new ("was: Read more"). It costs a long text per language and string, and the old
  text is in the history anyway. A hash is enough to answer the question the filter asks; the
  column can become a text later without changing anything else.
- **A generic table for every localized field of every collection.** Out of scope (choice 1); the
  table is keyed by string name only. Should content translation want the same signal later,
  this is the shape to generalise, with a collection and record ID in the key.

## Consequences

- One new table, created by `pannier:migrate` (or Laravel Go's `migrate`), and one built-in hook
  on the strings collection, which `pannier:doctor` lists like the redirects' own.
- Translators get a dedicated screen and files; developers' and API clients' view of strings is
  unchanged.
- Changing a default in Go now shows, on the next visit to the screen, in every language whose
  translation was made against it.
- The old single form is gone for the current record; its versions stay reachable for compare
  and restore.

The owner accepted the storage choice (the `pannier_string_sources` side table) and the "Still correct" action on 2026-12-11.
