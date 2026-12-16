# Rich text

A `schema.RichText` field holds a document: headings, paragraphs, lists, quotes,
code and links. Pannier stores and sends it as JSON, never as HTML, so there is nothing
to sanitize when it comes in and nothing unsafe to print when it goes out. The design
is in [ADR 0020](adr/0020-rich-text-format.md).

```go
schema.RichText("body", schema.Help("The article itself."))
```

## The document

```json
{
  "type": "doc",
  "content": [
    { "type": "heading", "attrs": { "level": 2 }, "content": [{ "type": "text", "text": "Hello" }] },
    {
      "type": "paragraph",
      "content": [
        { "type": "text", "text": "Read the " },
        { "type": "text", "text": "docs", "marks": [{ "type": "link", "attrs": { "href": "/docs" } }] },
        { "type": "text", "text": "." }
      ]
    }
  ]
}
```

An empty field is `null`.

### Blocks

| Type | Holds | Attributes |
| --- | --- | --- |
| `paragraph` | text | |
| `heading` | text | `level`: 1 to 6 |
| `blockquote` | blocks | |
| `bulletList` | `listItem`s | |
| `orderedList` | `listItem`s | `start`: the first number, when not 1 |
| `listItem` | blocks | |
| `codeBlock` | text without marks | `language`, such as `"go"` |
| `horizontalRule` | nothing | |
| `image` | nothing | `media`, `alt`, `caption`; only in fields that allow images (see [Images](#images)) |

### Inline

| Type | Notes |
| --- | --- |
| `text` | `text` is the words; `marks` style them |
| `hardBreak` | A line break inside a paragraph |

### Marks

`bold`, `italic`, `underline`, `strike`, `code`, and `link`. A link has `attrs.href`,
which must start with `https:`, `http:`, `mailto:`, `tel:`, `/` or `#`.

In the admin, the link button offers what a link field does: **Content** (a page or record
of a collection with routes, found by search, with an optional anchor), **Address**, or
**File** from the media library. A link stores its address only: a page is written as its
path at the time (`/about#team`), and a file as its URL. When a page moves, the automatic
redirect ([trees.md](trees.md#redirects)) keeps the link working; a link that follows the
page itself, as link fields do, would change this format and needs an ADR first.

## Images

A field may hold images from the [media library](media.md) when it allows them:

```go
schema.RichText("body", schema.AllowImages)
```

An image is a block, allowed wherever a paragraph is:

```json
{ "type": "image", "attrs": { "media": "0193…", "alt": null, "caption": "The harbour at dawn" } }
```

| Attribute | Means |
| --- | --- |
| `media` | The library item's ID; required. It must be an image. |
| `alt` | Alt text for this use, at most 500 characters. `null` uses the item's own; `""` marks the image as decorative. |
| `caption` | Plain text under the image, at most 500 characters, or `null` |
| `decorative` | Write-only: `true` marks the image as decorative, the same as `alt: ""`, and is stored as `alt: ""`. See below. |

**Decorative images.** An image that only decorates has `alt: ""`: the site writes
`alt=""`, so screen readers skip it, and the Search engines card's "images without alt
text" check passes it. Pannier, like Laravel, reads every empty string in a request as
null, which would turn `alt: ""` into "use the library's alt text"; so a request (the
admin's, or one to the REST API) sends `"decorative": true` instead. Pannier stores it as
`alt: ""` and does not keep `decorative`, so what you read back is always `alt: ""`.
Code that saves through the local API may send either. Markdown has no way to say it:
`![](file.jpg)` uses the library's alt text.

In a field without `schema.AllowImages`, an image is an error at its path. Saving
checks that every image is in the library, and a file a document shows cannot be
deleted. `pannier:references --rebuild` finds images too.

The stored document holds only the ID. Every response adds a read-only `file`
attribute, the same summary an expanded media field gives, with its `url`, size, alt
text, focal point and variants, so a front end needs no second request:

```json
{
  "type": "image",
  "attrs": {
    "media": "0193…",
    "alt": null,
    "caption": "The harbour at dawn",
    "file": { "id": "0193…", "url": "https://example.com/storage/media/0193….jpg", "width": 1600, "height": 1067, "alt": "Boats at sunrise", "focal_point": null, "variants": { "…": "…" } }
  }
}
```

`file` is `null` when the item is gone. Pannier drops `file` when a document is saved,
so a client may send back what it read. In the admin, the editor's image button
picks or uploads an image; alt text and caption are typed under it, with a
**Decorative image** box between them that takes the alt text away.

## Sending documents

Send a document as a JSON object. Pannier tidies it before saving: attributes it does
not know are dropped, marks are put in a fixed order, and runs of text with the same
marks are joined, so you get back exactly what Pannier stores. A node or mark type that
is not in the lists above is an error that names where it is
(`content[2].content[0]: "video" is not a rich text block`).

You may also send a plain string. Pannier reads it as text: a blank line starts a new
paragraph. HTML in the string stays text.

In Go, `richtext.FromMarkdown(text, image)` converts Markdown to a document, as seeds do
([docs/starters.md](starters.md)). It reads the subset that has a place in the format:
paragraphs, `##` to `####` headings, bold, italic, code, links, flat lists, block quotes,
fenced code, and an image on its own line, `![alt](src "caption")`, whose `src` the
`image` function turns into a media ID (pass nil to refuse images). Anything else, such
as tables, HTML, nested lists or a `#` heading, is an error that names its line, rather
than text silently lost.

## Showing documents

In Go, `richtext.HTML` renders a document as HTML with every piece of text escaped:

```go
import "github.com/panniercms/pannier/richtext"

doc, _ := record["body"].(*richtext.Node)
page := richtext.HTML(doc) // template.HTML, safe to print
```

An image becomes `<figure><img src width height alt loading="lazy"><figcaption>`, from
the original file's address; a document read through the store has its `file`
attributes already. To serve a variant instead, walk the tree and use
`attrs.file.variants`.

`richtext.Text` returns the words alone, for a search index or an email.

In another language, walk the tree: each node type maps to one HTML element (`p`,
`h1`–`h6`, `blockquote`, `ul`, `ol`, `li`, `pre><code`, `hr`, `br`, and `figure><img` for an image) and each mark to
one inline element (`strong`, `em`, `u`, `s`, `code`, `a`). Escape `text`, and check
`href` the same way Pannier does. Generated TypeScript types include `RichText`.
