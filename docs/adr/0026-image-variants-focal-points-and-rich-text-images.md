# 26. Image variants, focal points and images in rich text

Status: Accepted, 2026-12-08. Builds on the media library ([ADR 0021](0021-media-library.md)),
the rich text format ([ADR 0020](0020-rich-text-format.md)) and the references table in
[ADR 0025](0025-repeatable-groups-and-blocks.md).

## Context

The media library keeps one file per item and gives its URL. A front end that wants a
400-pixel card image downloads the 6,000-pixel original, the admin's grids do the same, and
there is no way to say which part of a photo matters when it is cropped. Rich text cannot
hold an image at all; ADR 0020 and 0021 both left room for "a node that points at a library
item". Milestone 1 lists all three. The URL shape of a resized image, where copies live and
the image node's JSON become public API with the first release.

The binary is built with `CGO_ENABLED=0` (Makefile, Dockerfile) and runs on a distroless
static image, so the image code must be pure Go. What pure Go offers today:

| Format | Decode | Encode |
| --- | --- | --- |
| JPEG | standard library (baseline and progressive) | standard library (baseline only) |
| PNG | standard library | standard library |
| GIF | standard library (first frame, or all frames) | standard library |
| WebP | `golang.org/x/image/webp` (lossy, lossless, alpha) | **no** |
| AVIF | **no** | **no** |

`golang.org/x/image` is already a dependency (for WebP sizes); its `draw` package scales with
Catmull-Rom. Neither decoder applies a JPEG's EXIF orientation or its colour profile.

## Decision

**Named presets, defined in Go. No free sizes.** An application lists the sizes it uses:

```go
pannier.New(pannier.Config{
	ImagePresets: []store.ImagePreset{
		{Name: "card", Width: 800, Height: 450},              // fills 800×450, cropped round the focal point
		{Name: "card_2x", Width: 1600, Height: 900},
		{Name: "content", Width: 1200, Fit: store.FitWithin}, // at most 1200 wide, never cropped
	},
})
```

A preset has `Name` (a letter, then letters, digits or `_`, at most 32 characters, so it is a
valid TypeScript property), `Width` and/or `Height` (1 to 4,000), `Fit` (`FitCover` when
both sizes are given, else `FitWithin`), `Format` (`FormatAuto`, `FormatJPEG`, `FormatPNG`)
and `Quality` (JPEG, default 82). A variant is never larger than its original. Pannier adds a
built-in `thumbnail` preset (400 pixels within) that the admin uses for grids and pickers; an
app may change its size but not remove it. For `srcset`, a front end lists several presets.

**The URL** is Pannier's, worked out when an item is read, like the original's:

```
GET /api/v1/media/{id}/variants/{preset}/{token}.{ext}
    → 200 image/jpeg, Cache-Control: public, max-age=31536000, immutable
```

`token` is the first 12 hex characters of a SHA-256 over the item's file path, the preset's
settings, the focal point and the version of Pannier's resizing code. Anything that changes
the picture changes the URL, so the response can be cached forever by browsers and CDNs. A
request with an old token gets a `302` to the current URL, so old HTML keeps working. An
unknown item or preset, or an item Pannier cannot resize, is a `404`.

**How abuse is limited.** Only (item, preset, current token) can cause work, so the number of
variants is at most items × presets, whatever anyone requests. Images over
`Config.ImageMaxPixels` (default 40 megapixels, about 160 MB in memory while resizing) get no
variants: Pannier checks the header before decoding, so a small file that claims to be huge
costs nothing. At most `Config.ImageWorkers` variants (default 2) are made at once in a
process; concurrent requests for the same variant wait for one result. The route checks no
permission, as the original on the public disk checks none (ADR 0021, ADR 0023 question 2).

**Storage.** A variant is made on its first request, written to the media disk at
`media/variants/<id>/<preset>-<token>.<ext>`, and streamed from there afterwards. It works on
every Laravel Go disk (local, S3, Laravel Cloud, read-through), because it only uses the
storage API. `store.MediaDisk` gains `ReadStream`, `Exists`, `Files` and `DeleteDirectory`,
which `*storage.Disk` already has. Cleanup:

- Deleting an item, or changing its focal point, deletes `media/variants/<id>/` after the
  transaction commits; variants come back on demand.
- A preset changed or removed in code leaves files with old tokens. `pannier:media prune`
  deletes variant files that no current (item, preset, token) names, and files under
  `media/` with no row; `-n` shows what it would delete.
- `pannier:media warm [--preset card]` makes variants ahead of time, for example after a deploy.

Variants are derived data: backups (ADR 0027) leave them out.

**Formats.** Pannier resizes JPEG, PNG, GIF and WebP. `FormatAuto` writes PNG when the source
can be transparent and has transparent pixels, and JPEG otherwise. An animated GIF becomes a
still of its first frame. AVIF files stay accepted and, as today, have no `width` or `height`;
they get no variants, since nothing pure Go reads them. **WebP and AVIF output are not built in.** An application
that wants them sets `Config.ImageEncoder`, an interface with `Encode(w, img, format)`, and
may back it with a cgo or WebAssembly library of its choosing; Pannier's binary stays pure Go.
Pannier applies the JPEG EXIF orientation itself (a small reader for one tag, no dependency)
and writes variants without metadata, which also drops location data from phone photos.

**Focal point.** Two nullable columns on `pannier_media`, `focal_x` and `focal_y`, from 0 to 1
measured from the top left; null means the centre. They are added by a new migration (ADR
0017) and set through the existing update, so the change is checked, written and versioned
like `alt`:

```json
PATCH /api/v1/media/0193…   {"focal_point": {"x": 0.62, "y": 0.35}}
```

Only images with a known size take one. For `FitCover`, Pannier takes the largest rectangle of
the preset's shape, centres it on the focal point, moves it back inside the image where it
would overflow, and scales it. `FitWithin` ignores the point. Front ends that crop in CSS can
use it directly as `object-position: 62% 35%`.

In the admin, the Media page's preview takes the point: clicking the image sets it, a small
ring in `--accent` marks it, arrow keys move it when the image has focus (1%,
or 10% with Shift), and "Reset to centre" clears it. Under the preview, each cover preset is
shown as a small frame cropped with CSS `object-position`, so the editor sees every crop
before saving. It saves with alt text and file name, as one version. No new primitives.

**Images in rich text.** A new block node, allowed wherever a paragraph is:

```json
{"type": "image", "attrs": {"media": "0193…", "alt": null, "caption": "The harbour at dawn"}}
```

`media` is a library item's ID and is required. `alt` overrides the item's alt text for this
use (the same photo may need different words in different places); null uses the item's.
`caption` is plain text, at most 500 characters. Fields opt in with
`schema.RichText("body", schema.AllowImages)`; elsewhere the node is an error at its path.
On write the store checks that each ID is an image in the library, with one query for the
document, and adds a row per image to `pannier_references` (path `body`, or
`sections.answer` inside items; target `@media`). Deleting the file is then refused while a
document shows it, and `pannier:references --rebuild` covers rich text too.

The stored document holds only the ID. Every response adds a read-only `file` attribute,
the same summary an expanded media field gives, with one query per response for all images:

```json
{"type": "image", "attrs": {"media": "0193…", "alt": null, "caption": "The harbour at dawn",
  "file": {"id": "0193…", "url": "https://…/storage/media/0193….jpg", "width": 1600, "height": 1067,
           "alt": "Boats at sunrise", "focal_point": null, "variants": {"content": {"…": "…"}}}}}
```

A document cannot be drawn without the file, so this needs no `expand`. Normalizing drops
`file` like any unknown attribute, so a client may send a document back unchanged. A
missing item gives `"file": null`. `richtext.HTML` renders `<figure>`, `<img>` (with `src`,
`width`, `height`, the resolved alt and `loading="lazy"`) and `<figcaption>`. The admin
adds a small Tiptap node of its own (no new package) and inserts images with the existing
media picker.

**What the API returns for an image.** A media field's value stays the item's ID. The item
(from `/media/{id}`, the list, or `expand`) gains two keys:

```json
"focal_point": {"x": 0.62, "y": 0.35},
"variants": {
  "thumbnail": {"url": "https://…/api/v1/media/0193…/variants/thumbnail/3f9a0c1d2e4b.jpg", "width": 400, "height": 267},
  "card":      {"url": "…/variants/card/8b1e…jpg", "width": 800, "height": 450}
}
```

Width and height come from the original's size and the preset, without making the file, so
`<img>` can reserve its space. `variants` is null for files Pannier cannot resize. OpenAPI
gains `FocalPoint`, `MediaVariant` and `MediaVariants`, whose properties are the
application's presets, all required; the variant route is described with an `image/*`
response; `RichTextNode` documents the image attributes. TypeScript gets the same, so
`item.variants.card.url` type-checks and a removed preset fails the front end's build.
`ExpandedMedia` gains `focal_point` and `variants`. Presets therefore change the generated
files: run `pannier:generate` after changing them.

## Alternatives considered

- **Free sizes in the query string** (`?w=800&h=450`, as imgix or Directus allow). Every size
  is a new file and new CPU work, so anyone can fill the disk. **Signing** those URLs
  (imgproxy, Thumbor) makes it safe, but then only the server can make a URL, so front ends
  gain nothing over presets and Pannier gains key handling.
- **Every preset made at upload** (Payload, Strapi, WordPress). Slow uploads, files nobody
  uses, a backfill on every preset change, and a focal point change would block on every
  crop. On demand costs one slow first request per variant, which `warm` or a CDN hides.
- **Redirect to the disk's URL after making a variant**, instead of streaming it. Less
  traffic through Pannier on S3, but one more round trip for every image. Can be added later
  as an option for remote disks without changing the API.
- **libvips through cgo** (bimg, govips) ends the static cgo-free binary and the distroless
  image. **WebAssembly builds of libwebp and libavif** stay cgo-free but are a large
  dependency with a runtime of their own. `Config.ImageEncoder` leaves both open to apps.
- **An image node with a `src` URL** (Tiptap's default). It breaks when files move to another
  disk and cannot be checked before a delete.

## Consequences

- The first request for each variant is slow, up to a second or more for a large photo. A CDN
  in front, or `pannier:media warm`, hides it.
- Colour profiles are ignored, so wide-gamut photos may look slightly duller in variants.
  Originals keep their EXIF data; only variants are stripped.
- Today's stored `width` and `height` ignore EXIF orientation, so they are swapped for some
  phone photos. `pannier:media refresh` recomputes them; new uploads store the shown size.
- The variant route is public and unauthenticated. If private media comes later, it must
  sign variant URLs as it signs originals.
- `store.MediaDisk` grows four methods, a breaking change for custom disks, allowed before
  1.0 (ADR 0017) and listed in the CHANGELOG.
- `golang.org/x/sync` (already indirect) becomes direct, for `singleflight`.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **Presets only, no free sizes or signed URLs?** Recommended: yes. It bounds disk and CPU
   use by design, and generated types can name every preset.
2. **JPEG and PNG output only, with WebP and AVIF through an app-supplied encoder?**
   Recommended: yes. It keeps the binary pure Go and adds no dependency; a CDN can convert
   formats for sites that want them.
3. **Images in rich text opt-in per field (`schema.AllowImages`)?** Recommended: yes. Short
   fields such as an FAQ answer should not grow images by default, and turning it on later is
   safe while turning it off is not.
4. **A focal point only, no manual crop rectangle?** Recommended: yes for now. It covers
   most crops with one click; a crop rectangle can be added later as two more columns and a
   new token input, without changing URLs.
