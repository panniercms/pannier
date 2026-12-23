# The media library

Pannier keeps uploaded files in one library. Editors upload, search and describe files
on the admin's Media page, and a `schema.Media` field points a record at one of them.
The design is in [ADR 0021](adr/0021-media-library.md).

```go
schema.Media("cover", schema.Accept("image/*"), schema.Help("Shown at the top of the article."))
```

`schema.Accept` limits a field to some file types: an exact type such as
`"application/pdf"`, or a family such as `"image/*"`. Without it, a field takes any
file the library takes.

## The Media page

The admin's Media page shows the library as a grid or as a list; the switch beside the
filters is remembered in the browser. The list is a table like a collection's: name, type,
size, dimensions, alt text ("Missing" for an image without it), when the file was uploaded
and by whom, and how many records use it. Click a column's header to sort by it (name, type,
size, dimensions or upload date); the grid has the same orders in a menu. Search, the file
type filter, the order and the page are kept in the address.

Opening a file shows it in a dialog: a large preview with the focal point, the alt text,
caption and file name to edit, its details, the records that use it ("Used in", only those you may read)
and its history. Previous and next move through the files on the page, with the buttons or
the left and right arrow keys. Every file has its own address, `/admin/media/<id>`, which
opens the library with the dialog on top; Escape or the close button returns to the library
and puts focus back on the file. With unsaved changes, leaving the file asks first. On a
narrow screen the dialog fills it.

## Alt text and captions in each language

A file has alt text and a caption, both optional. On a site with more than one content
locale ([localisation.md](localisation.md)), each is written per language, as a localized
field is (ADR 0055, section 6); the file itself, its name, focal point and folder are the
same in every language.

- **In the dialog**, the editor's language switcher sits in the header. It opens the file
  in another language (the address takes `?locale=de`, so unsaved text asks first, in any
  language) and marks with **Missing** a language that has neither text of its own while
  another has. A text the language on view lacks is empty, with the one the site shows
  instead under it ("From English: …") and **Copy from English**. That fallback is never
  saved as a translation: saving an empty text clears the language's own, so it falls back
  again. The file name says it is the same in every language. **Write with AI** writes in
  the language on view.
- **Reads** give each text in the read's locale, along its fallback chain, each on its own:
  the media API with `?locale=` (and `?fallback=false`), an expanded media field, an image
  in rich text whose own alt text is `null`, `Media.Alt` and `Media.Caption` in Go,
  `_seo.image.alt`, a link to a file, the editor's checks and the library search (which
  matches any language). `?locale=*` gives both as objects keyed by locale.
- **A decorative image** stays decorative in every language: a rich text image whose own
  alt text is `""` keeps it whatever the locale, and a seed's `"decorative": true` leaves
  every language without alt text.
- **Storage.** The default locale's texts stay in `pannier_media`'s `alt` and `caption`;
  the others are rows of `pannier_media_locales` (one per file and language, deleted with
  the file). An upgraded site keeps every alt text as the default language's, with nothing
  to do but `pannier:migrate`. A site without locales sees one text each, as before, and
  the new caption.

```sh
curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alt": "Das Eichenzimmer am Morgen"}' 'https://example.com/api/v1/media/0192e2b4-…?locale=de'
curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"caption": {"en": "The oak room", "de": "Das Eichenzimmer", "es": null}}' \
  'https://example.com/api/v1/media/0192e2b4-…?locale=*'
```

`null` in an object clears that language's text. Versions name what changed per language
(`alt.de`, `caption.en`) and hold every language's texts. A role limited to some
languages ([permissions](permissions.md)) changes the texts in those only; the file's
other details are shared, as before.

## Folders

Files can be kept in folders ([ADR 0044](adr/0044-media-folders.md)). The Media page shows
the folder tree beside the files (under 1024 px, behind the **Folders** button), and a
breadcrumb above them: **Library** is the top level. It lists every file, in whatever
folder, and its count (in the tree and the page's header) is the whole library's; a folder
narrows the list, and the header then says how many are in it ("12 · 4 in Work"). The
folder on view is in the address, `/admin/media?folder=<id>`, so it can be linked, and the
dialog's previous and next stay inside it. Uploads go into the folder on view.

- **New folder** makes a folder inside the one on view. Names are up to 100 characters,
  without slashes, and unique among the folders beside it, ignoring case.
- The **⋯** menu beside the breadcrumb renames the folder, moves it into another folder
  (or to the top level), or deletes it. Folders nest at most 8 levels deep, and a folder
  cannot move into itself or a folder inside it.
- **Move to…** in a file's dialog puts the file in another folder.
- A folder with files or folders inside is not deleted as it is. Its dialog says what it
  holds and offers **Move contents to the parent folder and delete**, which moves them
  up and deletes the folder in one go. Pannier never deletes files with a folder.

Folders are virtual: a file's address is `media/<id>.<ext>` wherever it is filed, so
moving or renaming changes no URL, variant or backup. A file is in one folder, or at the
top level.

Browsing a folder shows its own files; the top level shows them all, each saying which
folder it is in (the list view gains a **Folder** column). A search or a file type filter
covers the folder and every folder inside it, and each file then says which folder it is
in; at the top level it covers the whole library. Once a search is
typed inside a folder, **Search the whole library** widens it to every file.

The tree works with the keyboard as a WAI-ARIA tree: Tab reaches the folder on view, the
up and down arrows move, right and left open and close a folder or go into it and back to
its parent, Home and End go to the ends, a letter goes to the next folder that starts with
it, and Enter or Space shows the folder's files.

### Moving many files

Whoever may update the library can select files and move them together.

- Each file in the grid and the list has a checkbox (in the grid it shows on hover or
  focus, and stays once something is selected). Shift and a click, or Shift and Space,
  also selects the files between it and the one chosen last. The list's first column
  header selects every file on the page.
- A bar under the library says how many files are selected, and offers **Select all on
  this page**, **Move to…** and **Clear selection**; Escape clears the selection too.
  Screen readers hear the count as it changes. The selection holds files of the page on
  view: opening another folder or page starts again.
- **Move to…** moves every selected file to the folder chosen, or the top level, at once.
  It is all or nothing: one transaction, with a version per file that moves, all in one
  changeset, so the Activity page shows one line ("moved 12 files to Spring") with each
  file in its details. Files already in that folder are left as they are; `@media` hooks
  run for each file that moves, as for a move from its dialog.
- Files can also be **dragged** onto a folder in the tree or the breadcrumb. Dragging a
  selected file moves the whole selection; a file that is not selected moves alone. A
  folder in the tree can be dragged onto another folder (or **Library**) to move it
  inside, within the 8-level limit. A folder that cannot take the drag does not light up.

Every drag has a way without dragging (WCAG 2.5.7): select the files with the checkboxes
and use **Move to…**, or a folder's **Move to…** in its **⋯** menu.

Folders follow the library's permissions; there are none per folder. Reading the library
shows the folders, `create` makes one, and `update` renames, moves and deletes folders and
moves files between them. Every change to a folder is a version under `@media-folders`,
and moving a file is a version of the file; Activity shows both under **Media**.

## Upload folders and the picker

A field can name the folder its uploads go in, by its path from the top level:

```go
schema.Media("cover", schema.Accept("image/*"), schema.UploadFolder("Covers")),
schema.Media("photo", schema.UploadFolder("People/Staff")),
schema.RichText("body", schema.AllowImages, schema.UploadFolder("Article images")),
```

`UploadFolder` suits media fields (inside groups and blocks too), link fields that allow
files and rich text fields with images. Each name in the path follows the folders' rules
(1 to 100 characters, at most 8 deep); the registry refuses any other path.

- A file uploaded from the field, by its **Upload** button, by dropping it on the field
  or from its picker, goes in that folder. The folder, and any folder above it that is
  missing, is made on the first upload, in the upload's transaction, as a version under
  `@media-folders`; that needs `create` on the library, as uploading does.
- The folder is found by its path, comparing names without case. After an editor renames
  it, uploads make a new folder under the old name; the picker says where new files go
  ("New files go to Covers"), so this shows.
- The field is not limited to its folder: a logo can be used anywhere. A field without an
  upload folder uploads into the folder on view in its picker, or the top level.

The picker opens in the field's upload folder (or at the top level, also while that
folder has not been made yet). On wide screens the folder tree is beside the files, and
works with the keyboard as on the Media page; on every screen a breadcrumb and the
folders inside the one on view are above the files. At the top level it shows every file
of the library, each saying which folder it is in, so it never says the library is empty
while folders hold files; a folder shows its own files. A search covers the folder and the
folders inside it, and at the top level the whole library; once a search is typed inside a folder, **Search the whole library** widens it.
Results from another folder say which one. The field's type (`schema.Accept`) still
greys out files it does not take.

Folder names are the site's data: the admin shows them as they are written, in every
interface language.

## Where files go

Files are stored on a Laravel Go storage disk, by default `public`, which Laravel Go
serves at `/storage`. A file is stored at `media/<id>.<extension>`; the name it was
uploaded with is kept for editors but never used as a path.

```go
pannier.New(pannier.Config{
	Collections:  []*schema.Collection{Articles},
	MediaDisk:    "s3",       // any disk with public URLs
	MediaMaxSize: 32 << 20,   // 32 MiB; the default is 16 MiB
})
```

Each item's `url` is worked out from the disk when it is read, so moving files to
another disk or a CDN changes every URL at once.

## Which files are accepted

Pannier judges a file by its bytes, not by its name or the type the browser sent.
By default it takes JPEG, PNG, GIF, WebP and AVIF images, PDF, MP4 and WebM video,
and MP3 audio. SVG and HTML are refused: browsers run the scripts they can hold, and
the files are served from your site's own domain. `Config.MediaTypes` replaces the
list; add `image/svg+xml` only if every uploader is trusted, or if the disk serves
files from another domain.

## Permissions

The media library has its own row in the role matrix, "Media library" (`@media`).
A role that may act on every collection may do the same in the library. To give a
role the library alone:

```sh
go run . pannier:role librarian --label Librarian --allow @media=read,create,update
```

A file cannot be deleted while a record's media field points at it, or a rich text
field shows it. Deleting a file removes it and its variants from the disk; its history
is kept, but it cannot be restored.

## Image sizes

A front end rarely wants the original photo. Pannier makes smaller copies, called
variants, from named presets the application lists in Go. The design is in
[ADR 0026](adr/0026-image-variants-focal-points-and-rich-text-images.md).

```go
pannier.New(pannier.Config{
	ImagePresets: []store.ImagePreset{
		{Name: "card", Width: 800, Height: 450},              // fills 800×450, cropped round the focal point
		{Name: "card_2x", Width: 1600, Height: 900},
		{Name: "content", Width: 1200, Fit: store.FitWithin}, // at most 1200 wide, never cropped
	},
})
```

| Setting | Means |
| --- | --- |
| `Name` | A letter, then letters, digits or `_`, at most 32 characters |
| `Width`, `Height` | 1 to 4,000 pixels; give one or both |
| `Fit` | `store.FitCover` (fill the size, cropping) when both sizes are given, else `store.FitWithin` (fit inside, never cropped) |
| `Format` | `store.FormatAuto` (the default), `FormatJPEG` or `FormatPNG` |
| `Quality` | JPEG quality, 1 to 100; 82 by default |

`FormatAuto` writes PNG for an image with transparent pixels and JPEG for any other.
A variant is never larger than its original. Pannier always has a `thumbnail` preset
(400 pixels within), which the admin uses for its grids; an application may list its
own `thumbnail` to change the size, but cannot remove it.

Every image item lists its variants with their size, worked out without making the
file, so `<img>` can reserve its space:

```json
"variants": {
  "thumbnail": { "url": "https://example.com/api/v1/media/0192e2b4-…/variants/thumbnail/3f9a0c1d2e4b.jpg", "width": 400, "height": 267 },
  "card": { "url": "https://example.com/api/v1/media/0192e2b4-…/variants/card/8b1e5d7a90c2.jpg", "width": 800, "height": 450 }
}
```

`variants` is `null` for a file Pannier cannot resize: anything but a JPEG, PNG, GIF or
WebP image, an image of unknown size, or one over the pixel limit. For `srcset`, list
several presets. The generated TypeScript types name every preset, so
`item.variants?.card.url` type-checks and removing a preset breaks the front end's
build; run `pannier:generate` after changing presets.

**Browser caching.** On a public disk this server serves (the default), a file's own address,
`/storage/media/…`, is sent with `Cache-Control: public, max-age=86400`: its address is its
ID, which no other file takes, so a copy a browser or CDN keeps is never wrong, and a
deleted file is gone from them within a day. A `Cache-Control` your own middleware sets is
kept.

### How variants are made

A variant is made on its first request, stored on the media disk at
`media/variants/<id>/<preset>-<token>.<ext>`, and served from there afterwards with
`Cache-Control: public, max-age=31536000, immutable`. The token changes whenever the
picture would: a new focal point, a changed preset, a new version of Pannier's resizing
code. A request with an old token is redirected (302) to the current address, so old
HTML keeps working. The route needs no token, as the original on the public disk needs
none.

- Only an item, a preset and the current token can cause work, so there are at most
  items × presets variants, whatever anyone asks for.
- `Config.ImageMaxPixels` (default 40 megapixels) is the largest image Pannier resizes.
  It reads the size from the file's header before decoding.
- `Config.ImageWorkers` (default 2) variants are made at once in a process. Requests for
  a variant that is being made wait for it.
- A JPEG's EXIF orientation is applied, and variants carry no metadata, so location
  data in phone photos does not reach visitors. Colour profiles are ignored.
- An animated GIF's variant is its first frame. AVIF files get no variants.

WebP and AVIF output are not built in, because Pannier stays pure Go. To write them, set
`Config.ImageEncoder` to a `store.ImageEncoder` of your own and use
`store.FormatWebP` or `store.FormatAVIF` in a preset.

## Focal point

An image may have a focal point: the part that must stay in view when it is cropped,
as fractions of its width and height from the top left. On the Media page, click the
image to set it, or focus the image and use the arrow keys (1%, or 10% with Shift).
Under the image, each cropping preset is previewed. "Reset to centre" clears the
point. It is saved with the alt text, caption and file name, as one version.

```sh
curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"focal_point": {"x": 0.62, "y": 0.35}}' https://example.com/api/v1/media/0192e2b4-…
```

`null` is the centre. Only an image of known size takes a focal point. A `FitCover`
preset takes the largest rectangle of its shape centred on the point, kept inside the
image; `FitWithin` ignores it. A front end that crops in CSS can use the point as is:
`object-position: 62% 35%`. Changing the point deletes the item's variants, which are
made again on demand under new addresses.

## Commands

```sh
go run . pannier:media warm                # make every variant now, for example after a deploy
go run . pannier:media warm --preset card  # only one preset's
go run . pannier:media prune --dry-run     # list what prune would delete
go run . pannier:media prune               # delete variants no preset names, and files with no item
go run . pannier:media refresh             # recompute stored sizes and transparency
```

`prune` deletes variant files with an old token or preset, and files under `media/`
that no library item points at; files uploaded in the last hour are left alone, as
their upload may not have finished. `refresh` matters for images uploaded before
Pannier applied EXIF orientation, whose width and height may be swapped; each
correction is a version of the item. Backups leave variants out; they come back on
demand.

## The API

| Request | Does |
| --- | --- |
| `GET /api/v1/media?search=&type=image/&folder=&deep=&limit=&offset=&locale=` | Lists files, newest first |
| `POST /api/v1/media?locale=` | Uploads `file` (multipart), with optional `alt`, `caption` and `folder` |
| `GET /api/v1/media/{id}?locale=&fallback=` | One file, with its `url`, `variants` and `folder` |
| `PATCH /api/v1/media/{id}?locale=` | Changes `alt`, `caption`, `filename`, `focal_point` or `folder` |
| `DELETE /api/v1/media/{id}` | Deletes a file no record uses |
| `GET /api/v1/media/{id}/versions` | The file's history |
| `GET /api/v1/media/{id}/variants/{preset}/{token}.{ext}` | A resized copy (public) |
| `GET /api/v1/media-folders` | Every folder, flat, a parent before the folders inside it |
| `POST /api/v1/media-folders` | Makes a folder: `name`, and `parent` (an ID, or null) |
| `PATCH /api/v1/media-folders/{id}` | Renames (`name`) or moves (`parent`) a folder |
| `DELETE /api/v1/media-folders/{id}?move_contents=1` | Deletes a folder; refused with a 409 while it holds anything, unless `move_contents` moves it all to the parent first |

`folder` on the list is a folder's ID, or `root` for the files in no folder; without it, the
whole library. `deep=1` adds the files of the folders inside (with `folder=root`, every
file). A file's `folder` is `null` at the top level, or its folder with the names from the
top:

```json
"folder": { "id": "0193…", "name": "Spring", "path": ["Campaigns", "2027", "Spring"] }
```

A folder is `{"id", "_version", "name", "parent", "path", "_created_at", "_updated_at",
"_created_by", "_updated_by"}`. The folders are at `/api/v1/media-folders` rather than
under `/media/`, because `DELETE /media/folders/{id}` would clash with the routes of
collections (ADR 0044, note of 2026-12-10).

```sh
curl -H "Authorization: Bearer $TOKEN" -F file=@harbour.jpg -F alt="The harbour at dawn" \
  https://example.com/api/v1/media
```

```json
{
  "id": "0192e2b4-…",
  "filename": "harbour.jpg",
  "mime_type": "image/jpeg",
  "size": 482113,
  "width": 1600,
  "height": 1067,
  "alt": "The harbour at dawn",
  "caption": null,
  "focal_point": null,
  "folder": null,
  "url": "https://example.com/storage/media/0192e2b4-….jpg",
  "variants": { "thumbnail": { "url": "https://example.com/api/v1/media/0192e2b4-…/variants/thumbnail/3f9a0c1d2e4b.jpg", "width": 400, "height": 267 } },
  "_version": 1,
  "_created_at": "2026-12-07T16:36:09Z",
  "_updated_at": "2026-12-07T16:36:09Z"
}
```

A media field's value in a record is the item's ID. Fetch `/api/v1/media/{id}` for
its URL and alt text, or `expand` the field. The OpenAPI document and the generated
TypeScript types include `Media`, `FocalPoint`, `MediaVariant`, `MediaVariants`,
`MediaFolder` and `MediaFolderRef`, and on a site with locales `MediaAllLocales` (and in
OpenAPI `MediaAllLocalesInput` and `MediaTexts`) for `?locale=*`.

## Images in rich text

A rich text field with `schema.AllowImages` may hold images from the library; see
[Rich text](rich-text.md#images).

## In Go

`Store.ListMedia`, `GetMedia`, `GetMediaItems` (several at once, by ID),
`UploadMedia`, `UpdateMedia`, `DeleteMedia` and `MediaHistory` do the same with the
same permission checks; `MediaQuery.Locale` and `NoFallback`, and a `store.ReadOptions`
given to `GetMedia` and `GetMediaItems`, choose the texts' locale, and `UploadMedia` and
`UpdateMedia` take `"alt"` and `"caption"` as one text (the default locale's) or an
object keyed by locale; `MediaQuery.Folder` (an ID or `store.MediaRoot`) and `Deep` narrow
a list to a folder. Folders have `MediaFolders`, `MediaFolder`, `CreateMediaFolder`,
`UpdateMediaFolder`, `DeleteMediaFolder` (with `moveContents`), `MediaFolderHistory` and
`MediaFolderCounts`. `MediaFolderAt` finds a folder by its path (`"Campaigns/Spring"`),
making it when missing; `UploadMedia` (and `pannier.Content.Upload`) takes `"folder_path"`
to do the same for one upload, or `"folder"`, an ID, but not both. `MoveMedia` moves up to `store.MediaMoveMax` (500) files into a folder
(or the top level, with `nil`) in one transaction. `MediaVariant` returns a variant's file, making it if needed;
`WarmVariants`, `PruneMedia` and `RefreshMedia` back the commands.

A custom `store.MediaDisk` needs `WriteStream`, `ReadStream`, `Exists`, `Files` (every
file under a directory, at any depth), `Delete`, `DeleteDirectory` and `URL`. Pannier
adapts a Laravel Go `*storage.Disk` itself.
