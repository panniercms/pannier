# 44. Folders in the media library

Status: Accepted, 2026-12-10.
Builds on the media library ([ADR 0021](0021-media-library.md)), image variants
([ADR 0026](0026-image-variants-focal-points-and-rich-text-images.md)), backups
([ADR 0027](0027-backup-and-restore.md)), roles as data ([ADR 0015](0015-roles-are-data.md)) and
field and record permissions ([ADR 0043](0043-field-and-record-permissions.md)). Answers
[ideas #37](../ideas.md#37-folders-in-the-media-library).

## Context

The media library is one flat list. On 2026-12-10 it gained a list view with sorting, a file
type filter and search by name and alt text (docs/media.md), which helps, but a site with a few
hundred photos, logos and PDFs is still one long list, and editors ask "where are the
images for the spring campaign?". Ideas #37 proposes folders, an upload folder per media field,
and moving files.

Folders change the storage (a new table, a new column on `pannier_media`), the public API
(`/api/v1/media` gains a filter and a field, and maybe `/api/v1/media/folders`), the OpenAPI
document and generated types, backups, and possibly permissions. Each of these is public with
the first release, so this record settles them before anything is built.

### What exists today

- **`pannier_media`** (ADR 0021): one row per file with `disk`, `path`
  (`media/<id>.<ext>`), `filename`, `mime_type`, `size`, `width`, `height`, `alt`, the focal
  point, and the `created_*`/`updated_*` columns. Every change is a version under `@media`.
- **The file's path never depends on anything an editor chooses.** It is the item's ID and an
  extension from its bytes. This is what makes renaming free and URLs stable.
- **`ListMedia`** filters by search (file name and alt text) and type prefix, and since
  2026-12-10 sorts by name, type, size, pixels and upload date.
- **Permissions** are one subject, `@media`, with read, create, update and delete. ADR 0043's
  field rules apply to `@media` too (a role may have `alt` hidden); its record rules (own
  records) are not applied to the media library.
- **Media fields** (`schema.Media`) take `schema.Accept(...)`; the picker in the editor
  searches the whole library, filtered by the accepted type.
- **Backups** (ADR 0027) copy every Pannier table and the files under `media/`.

### What others do

From each product's public documentation, read on 2026-12-10.

- **Tenon** has folders in its media library (its documentation lists "Folders" as the
  one media feature it has that Pannier lacks).
- **Payload** (3.x, "folders", marked beta): `folders: true` on a collection adds a hidden
  relationship field, `folder` by default, pointing at one folder or none. Folders are
  documents of their own collection (`payload-folders`) and nest, since a folder has the same
  `folder` field. A "browse by folder" view lists folders across collections. The docs do not
  describe permissions per folder or deleting a non-empty folder.
- **Strapi** (Media Library): nested folders without a depth limit, names unique among
  siblings. Files and folders move by drag and drop, a "Move elements to" dialog or a Location
  field in the file's details. **Deleting a folder deletes everything inside it**, subfolders
  and files, and the docs warn that the confirmation does not say so and content using those
  files breaks. No permissions per folder: folders follow the asset permissions. Folders are in
  the REST and GraphQL APIs, and the upload API can put a file in a folder. Search at the root
  covers the library; inside a folder it covers that folder and its subfolders, with a "Search
  all media" switch.
- **Directus**: folders are virtual (not mirrored on the storage disk), rows of
  `directus_folders` with a `parent`, so they nest. Each file has a `folder`. **Deleting a
  folder moves its files to the root** through the API. Because files are items, row-level
  permissions can filter on `folder`, so per-folder access is possible with a filter. The file
  and image interfaces have a folder option for where uploads go.
- **WordPress**: no folders in the Media Library. Files are stored in year/month directories on
  disk, which editors do not browse. Folder plugins (FileBird, Real Media Library and others)
  add virtual folders, usually as a taxonomy on attachments.

Two lessons: every product that has folders keeps them **virtual** (the file's address does not
change when it moves), and the two that document deleting disagree, one deleting the files,
which loses content, the other moving them to the root.

## Decision

### 1. Virtual folders, nested, one folder per item

- A new table **`pannier_media_folders`**: `id` (UUID v7), `parent_id` (nullable, a folder),
  `name`, `version`, and the `created_*`/`updated_*` columns. Names are unique among siblings,
  compared without case, 1 to 100 characters, no `/`.
- **`pannier_media.folder_id`**, nullable: an item is in one folder, or at the root (`null`).
- **Folders nest**, to a depth of 8. One level covers most sites, but every product that has
  folders nests them, and "Campaigns / 2027 / Spring" is the first thing editors build. The
  limit keeps the tree, the paths and the picker small; it can rise later, not fall.
- **Virtual.** A file's path stays `media/<id>.<ext>`. Moving changes one column, never a URL,
  a variant or a backup's file list.
- **Folders are not tags.** One place per file, like a file system, is what editors expect and
  what the picker can browse. Tags (many per file) answer a different question ("every image of
  the harbour") and can come later as their own field; they do not replace folders.

### 2. Permissions: the library's, not per folder

Folders use `@media`'s actions: reading folders needs `read`, creating one `create`, and
renaming, moving and deleting folders and moving files between them `update`. There are **no
permissions per folder** in this record. They are a real need for some sites ("the agency
uploads only to Agency/"), but they are record rules on `@media` and `pannier_media_folders`, the
general conditions ADR 0043 left for later, and would be designed there. Nothing in this record
prevents them: a rule on `folder_id` fits ADR 0043's record rule language.

### 3. The API

- **Items** gain `folder`: `null` or `{ "id": "…", "name": "Spring", "path": ["Campaigns",
  "2027", "Spring"] }`. The path is worked out on read, so renaming a folder is one write.
- **`GET /api/v1/media?folder=<id>`** lists one folder's items; `folder=root` the root's;
  without `folder`, the whole library, as today. `&deep=1` includes subfolders.
- **`PATCH /api/v1/media/{id}`** takes `folder` (an ID or `null`) to move an item.
  **`POST /api/v1/media`** takes `folder` on upload.
- **Folders**: `GET /api/v1/media/folders` (the whole tree, flat with `parent`, which is small
  enough to send at once: at most a few hundred folders), `POST`, `PATCH /{id}` (`name`,
  `parent`), `DELETE /{id}`. Every change is a version under the subject `@media-folders`, so
  the Activity page and history show them.
- The OpenAPI document and generated TypeScript gain `MediaFolder` and `Media.folder`. All of
  this is additive: an application that ignores folders sees the library it sees today.

### 4. Moving

- Files: a "Move to…" action on a file (in the details dialog) and on a selection in the list
  view (which brings selection and bulk actions to the library), and drag and drop onto a folder
  in the tree. One move of many files is one transaction, a version per file.
- Folders: rename and move in the tree. Moving a folder into itself or below itself is refused.

### 5. Deleting a non-empty folder

**Refused**, with the number of files and folders inside ("Spring has 12 files and 1 folder.
Move or delete them first."). The dialog offers "Move contents to the parent folder and delete",
one transaction. Pannier never deletes files as a side effect of deleting a folder: a file in use
cannot be deleted (ADR 0021), and deleting a file cannot be undone, so a folder delete that
removes files would either fail half-way or lose content, as Strapi warns.

### 6. Upload folder per media field

`schema.Media("cover", schema.UploadFolder("Covers"))` names a folder path. Files uploaded from
that field's picker go there; the folder is made on first upload if it is missing. It is named
by path, so after an editor renames the folder, uploads make a new one under the old name; the
picker says where uploads will go, so this is visible. The picker **opens in that folder** but
can browse and search the whole library: the field does not limit which files it accepts beyond
`schema.Accept`. A rich text field with images takes the same option.

### 7. The picker and the library page

- The library page gets a folder tree beside the grid or list (a drawer under 1024 px), a
  breadcrumb, and "New folder". The URL holds the folder (`/admin/media?folder=<id>`), so a
  folder can be linked, and the dialog's previous and next stay within it.
- The editor's picker gets the same breadcrumb and folder list above its grid.

### 8. Search across folders

Search and the type filter cover **the current folder and its subfolders**; at the root, the
whole library. A "Search the whole library" switch appears once a search is typed inside a
folder, as Strapi does. Results show each file's folder path.

### 9. Backups and restore

`pannier_media_folders` is a Pannier table, so ADR 0027's backups copy it with `pannier_media`,
and the files on disk do not move. A restore into a version of Pannier without folders refuses,
as it does for any newer schema. `pannier:media prune` is unchanged: folders hold no files.

## Phases and cost

1. **Folders (M).** Table and column, store functions with permission → validate → database
   checks → write → `version.Append`, the API above, OpenAPI and TypeScript, the tree,
   breadcrumb and "Move to…" on the library page, deleting with "move contents up", search in a
   folder and below. Tests on SQLite and PostgreSQL, e2e with axe and keyboard (the folder tree
   is a WAI-ARIA tree view; the page tree's `TreeView` component may be reused).
2. **Bulk moving (S).** Selection in the list view and grid, "Move to…" for many, drag and
   drop onto the tree.
3. **Upload folder per field and the picker (S).** `schema.UploadFolder`, the picker's folders.

About a week in all; phase 1 alone is useful.

## Alternatives considered

- **One level only.** Simpler tree and API, but the first request would be a second level, and
  changing `parent_id` from "always null" to "may be set" later is an API change. Rejected;
  the depth limit keeps nesting cheap.
- **Tags instead of folders.** Many per file, good for finding, but no single place to browse,
  and the picker cannot open "in" a tag the way a field's upload folder needs. Left for later,
  alongside.
- **Real directories on the disk.** Moving would rename files on S3 (copy and delete), change
  URLs and break caches and pages that link to the file. Rejected; ADR 0021's rule that the path
  never depends on editors' choices stays.
- **Deleting a folder deletes its files** (Strapi). Rejected (see 5).
- **Deleting a folder moves its files to the root silently** (Directus's API). Rejected in
  favour of refusing and offering "move to the parent": the root may already be a long list.
- **Permissions per folder now.** Rejected for this record; they belong with ADR 0043's general
  conditions.

## Consequences

- The media API gains a field and an endpoint group; both are additive.
- `pannier_media` gains a column; a migration adds it, `null` for every existing file.
- The library page grows a tree and the picker a breadcrumb, which have to work at 320 px.
- A new subject, `@media-folders`, appears in history and Activity, but not in the role matrix
  (it follows `@media`).
- Moving files does not change any URL, variant or backup.

## Questions for the owner

1. **Virtual folders: moving a file changes a column, never its address or the disk?**
   Recommended: yes.
2. **Nested, to a depth of 8, rather than one level?** Recommended: nested with the limit.
   Alternative: one level (simpler; ideas #37's "or one level of them").
3. **One folder per file, not tags?** Recommended: yes, tags later and separately if asked for.
4. **No permissions per folder now; folders follow `@media` (create to add, update to rename,
   move and delete)?** Recommended: yes, with per-folder rules designed with ADR 0043's general
   conditions.
5. **API: `folder` on items as `{id, name, path}`, `?folder=<id>|root&deep=1` on the list, and
   `/api/v1/media/folders` for the tree?** Recommended: yes.
6. **Deleting a non-empty folder is refused, with "Move contents to the parent folder and
   delete" offered?** Recommended: yes. Alternatives: delete the files too (Strapi), or move them
   to the root (Directus).
7. **`schema.UploadFolder("Covers")` names a path, made on first upload; the picker opens there
   but may browse the whole library?** Recommended: yes. Alternative: the field accepts only
   files from its folder (stricter, but breaks reusing a logo across fields).
8. **Search in a folder covers its subfolders, with a "Search the whole library" switch?**
   Recommended: yes.
9. **Folder changes are versions under `@media-folders`, shown in Activity?** Recommended: yes.
10. **Order and milestone?** Recommended: phase 1 in Milestone 2 after the review workflows,
    then 2 and 3; selection and bulk actions in the list view come with phase 2.

## Owner's decision, 2026-12-10

Accepted with the recommendation of every question above. Phase 1 (folders) starts now;
bulk moving and upload folders per field follow.

## Note, 2026-12-10: phase 1 built

Phase 1 is built as decided above, with these choices the record left open. Each is for the
owner to confirm.

1. **The folders' endpoints are `/api/v1/media-folders`**, not `/api/v1/media/folders`.
   Go's router refuses `DELETE /media/folders/{id}` beside the collections' `DELETE
   /{collection}/{id}/schedule`: both match `/media/folders/schedule` and neither is more
   specific. No collection name may hold a hyphen, so `/media-folders` can never clash, and
   it matches the subject `@media-folders`. The rest of section 3 is as written:
   `GET /media?folder=<id>|root&deep=1`, `folder` on items, `PATCH /media/{id}` and
   `POST /media` take `folder`.
2. **Deleting with the contents moved up** is `DELETE /api/v1/media-folders/{id}?move_contents=1`
   (the admin's own route takes `?move=1`). Without it, a folder that holds anything is a
   409 whose message counts what is inside ("Spring has 12 files and 1 folder. Move or
   delete them first."). The folder is deleted first and its folders then move up, so a
   folder inside with the same name can take its place; a clash with another folder in the
   parent refuses the whole delete.
3. **Deleting a folder needs `update`** on `@media`, as section 2 says (not `delete`, which
   stays the right to delete files).
4. **Names are unique through a column**, `name_key` (the parent's ID and the name in lower
   case, unique), so two editors saving at once cannot make twins. Names are trimmed; 1 to
   100 characters; no `/` or control characters.
5. **The admin's top level shows the files in no folder.** Without a search or a type
   filter, `/admin/media` lists the top level's own files, and a folder its own; with a
   search or filter, the folder and every folder inside (at the top level, the whole
   library), as section 8 says. A site with no folders sees what it saw before.
6. **Activity**: folder versions are `media_folder.created`, `media_folder.updated` and
   `media_folder.deleted`, in the **Media** group. A moved file is `media.updated` with
   `changed: ["folder"]`, written "moved tulips.png to Campaigns / Spring"; a moved folder
   says where it went. A file's version snapshot holds its folder as `{id, name, path}`
   as it was then.
7. **Hooks**: moving a file is an update of the file, so `@media` hooks see `folder` in
   `Event.Values`. Folder writes run no hooks; they are not records of a collection.
8. **Reading folders follows `@media`'s read**, including the Public role's: a site that
   lets visitors list the library lets them list its folder names too.
9. **Left for phase 2, as the phases above put it**: dragging files and folders onto the
   tree, selection and "Move to…" for many files. In phase 1 a folder moves through its
   "Move to…" dialog (keyboard and pointer alike) and a file through "Move to…" in its
   dialog. The picker's folders and `schema.UploadFolder` stay in phase 3.

The owner accepted the phase 1 decisions above on 2026-12-10, including `/api/v1/media-folders`,
the top level listing only files in no folder, and deleting a folder needing update. Phase 2
(bulk moving) starts next.

## Note, 2026-12-10: phase 2 built

Phase 2 is built as section 4 and the phases above describe: selection in the grid and
the list view, **Move to…** for many files, and dragging files and folders onto the tree
and the breadcrumb, with **Move to…** as the way without dragging (WCAG 2.5.7). These
choices were left open; each is for the owner to confirm.

1. **No bulk endpoint in the public API.** Section 3 lists none, and every item already
   moves with `PATCH /api/v1/media/{id}`. The admin moves many files through its own route
   (`POST /admin/media/move` with `{ids, folder}`) and the store's `MoveMedia`, which Go
   code may call. A `POST /api/v1/media/move` can be added later without breaking anything
   if API users ask for it; adding it now would fix a shape in OpenAPI before anyone needs
   it.
2. **All or nothing.** A move of many files is one transaction and one changeset with a
   version per file that moves (section 4). If one file cannot move (a hook refuses it, or
   it was deleted in another tab), nothing moves and the editor is told why. Files already
   in the destination are skipped, and the toast counts the files that did move.
3. **At most 500 files per move** (`store.MediaMoveMax`), more than a page of the library
   (60), to keep the transaction short.
4. **One Activity line.** The changeset's versions were already one line; when every
   version in it is a file moved to the same folder, the line says "moved 12 files to
   Spring" instead of naming the first file with "+11 changes". No new audit event or
   version kind was needed.
5. **Hooks and webhooks.** Each moved file goes through the same update as a move from its
   dialog, so `@media` hooks run per file and each file's generic `media.updated` event
   is emitted as before; no webhook code changed.
6. **Selection is per page.** It holds files of the page on view and empties when the
   folder, search or page changes. There is no "select every file in the folder" across
   pages, as the collection tables have; with 60 files a page and a 500-file limit it can
   come later.
7. **No bulk delete.** Section 4 and the phases name moving only. Deleting many files at
   once would need its own answer to files that are in use (ADR 0021 refuses each), so it
   is left for a decision of its own; the selection bar has room for it.
8. **Dragging folders** is from the tree only (the breadcrumb takes drops but its crumbs
   are not dragged): the tree has every folder, and its rows are where a folder is.

The search race of phase 1 is fixed too: a search typed while another folder is opening
searches that folder.

## Note, 2026-12-10: phase 3 built

Phase 3 is built as sections 6 and 7 describe: `schema.UploadFolder` and the picker's
folders. These choices were left open; each is for the owner to confirm.

1. **Which fields take it.** Media fields (in groups and blocks too), rich text fields
   with `AllowImages`, as section 6 says, and link fields that allow files, whose picker
   is the same. The registry refuses it on any other field, and refuses a path that breaks
   the folders' rules (names of 1 to 100 characters, at most 8 deep).
2. **The path is written with `/`** (`"Campaigns/Spring"`), since no folder name holds
   one; spaces around each name are trimmed. A folder is found by its path, comparing
   names without case, as names are unique (`name_key`).
3. **Not in the REST API.** Section 3 has `POST /api/v1/media` take `folder`, an ID, and
   nothing more; it is unchanged, as are OpenAPI and the generated types. The admin's own
   upload route takes `folder_path`, and so do `Store.UploadMedia` and
   `pannier.Content.Upload` in Go; `Store.MediaFolderAt` finds or makes a folder by path. A
   `folder_path` on the public upload can be added later without breaking anything.
   Giving both `folder` and `folder_path` is refused.
4. **Made in the upload's transaction.** Permission (`create` on `@media`, which uploading
   needs anyway) → the path checked → the folders found or made, each a version under
   `@media-folders` → the file's row → its version, all in one changeset, so Activity
   shows one change. An upload refused later makes no folder. Two first uploads at the
   same moment: the second meets the unique `name_key` and is refused with the usual
   conflict message; trying again finds the folder.
5. **Hooks see the folder, not the path.** `Event.Values` carries no `folder_path`; a
   `BeforeWrite` hook that sets `folder` wins over the field's path.
6. **Where a field without an upload folder uploads from its picker**: into the folder on
   view (the top level when it opens), as the Media page does. A field with one always
   uploads into it, wherever the picker has been browsed, and the picker says so ("New
   files go to Covers"; "…, which is made on the first upload" while it is missing).
7. **Where the picker opens**: the field's upload folder, or the top level when it has
   none or the folder is not made yet. It does not open where the field's current file
   is; that may be worth adding if editors ask.
8. **The picker's search follows section 8, except for the type**: the field's accepted
   type (`image/*`) is a limit, not a filter the editor chose, so browsing a folder with
   it still shows only that folder's own files; a typed search covers the folders inside.
9. **The picker's layout.** The tree is beside the files from 768 px; below that the
   breadcrumb and the list of folders inside the one on view (section 7's "folder list")
   do the browsing, so it works at 320 px without a drawer. Dragging is not offered in the
   picker; it is for choosing.
10. **Folder names are data**, never translated: the Greek admin says "Τα νέα αρχεία
    πηγαίνουν στον φάκελο Covers." A site that wants Greek folder names writes them in
    Greek in `UploadFolder`.
11. **Seeds** gain an optional `"folder"` per image in `media/media.json` (a path, made
    when missing); the Journal files its portraits in Authors, its covers in Covers and
    the punched card in Site. `--fresh` removes the images, not the folders, which stay
    empty. Its fields: cover → Covers, author photo → Authors, the body's images →
    Article images, the page blocks' images → Pages, the gallery's → Gallery, the logo and
    home page pictures → Site.
12. **Left out**: the MCP media tools (`list_media`, `upload_media`, `update_media`) know
    nothing of folders yet; phase 1's note did not list them, and adding `folder` to them
    is a change of the agents' tool list (ADR 0039) best made on its own.

The owner accepted the phase 3 decisions above on 2026-12-10, including upload folders staying out of the public REST API.

## Note, 2026-12-15: the top level lists every file (accepted)

The fresh-eyes UX review before 0.1 (finding 1) found that a new Studio site opens Media on
"Media 0" and "No files at the top level", and the picker on "The library is empty", while
nine images sit in folders: the first thing an editor checks tells them they have none.
This changes phase 1's choice 5, for the owner to confirm:

1. **The top level ("Library") lists every file**, in whatever folder, each saying which
   folder it is in, as a search there already did. A folder narrows the list to its own
   files, as before; a search or filter inside it covers the folders inside, as section 8
   says. The REST API is unchanged (`GET /media?folder=root` is still the files in no
   folder).
2. **Counts are the library's.** The tree's Library row and the page's header count every
   file; inside a folder the header adds its own ("12 · 4 in Work"). `GET
   /admin/media/folders` gains `total` beside `rootFiles`.
3. **The picker opens on the whole library** when the field has no upload folder, so it
   never says the library is empty while folders hold files.
4. There is no view of only the files in no folder; organising is done by dragging from
   the whole list, or by Move to…. One can be added (`?folder=root`) if editors ask.

The owner accepted this on 2026-12-15, with the fixes from the admin UX review.
