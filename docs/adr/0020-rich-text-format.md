# 20. The rich text format

Status: accepted, 2026-12-07. Details the rich text decision in
[ADR 0019](0019-value-formats.md).

## Context

ADR 0019 settled that rich text is a JSON document, never HTML, with a format Pannier
owns. This record fixes the shape of that document, because API clients, front ends
and stored data all depend on it from the first release.

## Decision

- A document is a tree of nodes. Every node has a `type`; blocks hold `content`, text
  nodes hold `text` and `marks`, and a few nodes have `attrs`. The shape follows the
  ProseMirror JSON that Tiptap produces, so the admin needs no conversion, but the list
  of types is Pannier's, written in `package richtext` and in
  [docs/rich-text.md](../rich-text.md).
- Version 1 has these types. Blocks: `paragraph`, `heading` (`level` 1 to 6),
  `blockquote`, `bulletList`, `orderedList` (`start`), `listItem`, `codeBlock`
  (`language`), `horizontalRule`. Inline: `text`, `hardBreak`. Marks: `bold`, `italic`,
  `underline`, `strike`, `code`, `link` (`href`).
- Links may only point at `https:`, `http:`, `mailto:`, `tel:`, a path (`/about`) or a
  fragment (`#top`). `javascript:` and `data:` links are refused on the way in and
  skipped on the way out.
- Pannier normalizes every document it accepts: unknown attributes are dropped, marks are
  sorted, neighbouring text with the same marks is joined, empty text is removed, and a
  document with nothing in it is stored as null. Unknown node and mark types are an
  error, so nothing passes through unchecked. A document may nest 20 levels deep and
  hold 50,000 nodes.
- A plain JSON string sent to a rich text field is text: blank lines separate
  paragraphs. HTML in it stays text and is escaped when rendered.
- The column is a JSON column (`text` on SQLite). Records cannot be sorted by it, and
  it cannot be a collection's title.
- `richtext.HTML` renders a document as escaped HTML and `richtext.Text` as plain text.
- The format is public API under ADR 0017: a minor release may add a node, mark or
  attribute; only a major release removes or changes one. The format carries no
  version number of its own; Pannier's version is the format's version.

## Consequences

- Front ends in any language can render documents with a small recursive function, or
  with ProseMirror and Tiptap tools that read the same JSON.
- Images, tables and embeds are not in version 1. Images will come with the media
  library as a node that points at a library item, which a minor release can add.
- Changing the admin's editor does not change stored data, as long as the new editor's
  output is converted to this format.
