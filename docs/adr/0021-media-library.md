# 21. The media library

Status: accepted, 2026-12-07. Details the media decision in
[ADR 0019](0019-value-formats.md).

## Context

ADR 0019 settled on one media library: a built-in table of files kept on Laravel Go
storage disks, and a `media` field that points at a library item. This record fixes the
table, where files go, which files are accepted and how the API shows them, since all of
that becomes public API with the first release.

## Decision

- **One table, `pannier_media`.** Each row is a file: `id`, `version`, `disk`, `path`,
  `filename` (the name it was uploaded with, shown to editors), `mime_type` and `size`,
  `width` and `height` for images, `alt` text, and the same `created_*`/`updated_*`
  columns as records. Every upload, change and delete appends a version under the
  subject `@media`, so the library has the same history as content.
- **Files live on a Laravel Go disk.** `pannier.Config.MediaDisk` names it and defaults to
  `public`, which Laravel Go serves at `/storage`. An S3 or Laravel Cloud disk works the
  same way. A file is stored at `media/<id>.<extension>`, where the extension comes from
  the file's bytes. The name a browser sent is never used as a path.
- **URLs are worked out when an item is read**, from the disk, and never stored. Moving
  to a CDN or another disk changes every URL at once. The disk must give public URLs;
  private media with signed links can come later without changing the API shape.
- **Only known file types are accepted**, judged by the file's bytes: JPEG, PNG, GIF,
  WebP and AVIF images, PDF, MP4 and WebM video, and MP3 audio. SVG and HTML are refused
  by default because a browser runs the scripts they can hold, and the files are served
  from the site's own domain. `Config.MediaTypes` replaces the list. Files may be up to
  16 MiB, Laravel Go's default upload limit; `Config.MediaMaxSize` changes it.
- **A media field holds an item's ID**, like a relation. `GET /api/v1/media/{id}` returns
  the item with its URL. `schema.Accept("image/*")` limits a field to some types.
- **An item in use cannot be deleted.** Deleting is refused while any record's media
  field points at it, as with relations. Deleting an item removes its file; the history
  keeps its details but not the file, so a deleted item cannot be restored.
- **Permissions use the subject `@media`** ("Media library" in the role matrix). A role
  that may act on every collection (`*`) may do the same in the media library.
- **The API serves the library at `/api/v1/media`**, so `media` cannot be a collection's
  name.

## Consequences

- Images get no resized copies yet. Thumbnails and focal points are a later, additive
  change (new columns and URL fields).
- A front end needs one more request, or a batch, to turn a media ID into a URL, as it
  does for a relation. A way to include related items in one response would help both.
- Rich text cannot hold images yet. An image node that points at a library item is the
  planned way, and can be added in a minor release (ADR 0020).
