# Comments

People who work on a document can talk about it where it is: a conversation about the
whole document, or about one of its fields, an item of a group or blocks field, or a
phrase in one. Mentions tell a colleague in the admin's bell. The design is phase 3a of
[ADR 0031](adr/0031-releases-reviews-and-audit.md); the notifications are
[ADR 0042](adr/0042-notifications.md)'s.

## In the editor

The details rail has a **Comments** view beside Details and History; its tab says how
many conversations are open. It holds:

- **New conversation**: choose what it is about (the whole document, or a field), write,
  and press **Comment** or ⌘↵ (Ctrl+Enter).
- **Open** and **Resolved**: the conversations, oldest first, each with what it is about,
  the version it was started on, any quoted text, its comments and replies. **Resolve**
  closes one; **Reopen**, or a reply, opens it again.
- Your own comments have **Edit** and **Delete**. Someone who may edit the document may
  also delete other people's comments.

A field with open conversations shows a count at the end of its label row (beside the
title for the title). The count opens the rail on the first of them. On hover, a field
without any shows a button that starts one about it. Both sit at the end of the label
row: in the field's top right corner, or, when the row ends in an action of its own
(**Expand all** on a group or blocks field, a yes/no field's switch), beside that action,
never over it. With the cursor in a field,
**⌘⌥M** (Ctrl+Alt+M) starts a conversation about that field, the keyboard's way to the
same button. A conversation's heading, "About Slug", goes back to the field: it opens the
field's tab and the item cards around it, and puts the cursor in it, as clicking a part
of the live preview does.

With the live preview open, the preview takes the rail's place; a field's count or the
shortcut closes the preview and opens the comments.

**Mentions.** Type `@` and the first letters of a name: the list offers the people who
may read the document (names only). The arrow keys choose, Enter or Tab mention, Escape
closes the list. A mention reads as `@Ada Lovelace` in the text. When the comment is
sent, the people still named in it are told; editing a comment tells only the people it
adds.

## Who may do what

| | Needs |
| --- | --- |
| Read and write comments, resolve and reopen | What reading the record's working copy and history needs: **Read drafts** (`preview`) on a collection with drafts, `read` on any other. Never a visitor without a token |
| Edit a comment | Having written it |
| Delete a comment | Having written it; or `update` on the collection |
| Delete a conversation (its first comment) | Having written it when nobody else replied; otherwise `update` on the collection |

A comment written with an API token belongs to the token. Comments of a deleted record
stay in the table and come back if the record is restored.

## Notifications

| Kind | Who is told |
| --- | --- |
| `comment.mentioned` | Each person a comment mentions, once per comment, if they are active and may read the document now. Mentioning yourself tells nobody |
| `comment.replied` | The conversation's participants (who wrote in it, and who was mentioned in it), except the person replying and anyone the reply mentions (they get the mention). Replies to one conversation on one day are one item with a count |

An item says "Ada mentioned you in a comment on Launch plan." and opens the document with
the conversation shown. It never holds the comment's text. See
[notifications.md](notifications.md).

## History and Activity

Every comment written, edited, resolved, reopened or deleted is a version of the comment
under the subject `pannier_comments`, in the same transaction, with who did it and the
changeset's origin. Activity lists them under **Comments and reviews** (`group=reviews`):
"Ada commented on a document in Articles", with a link to the conversation. A person sees
them there with the audit log's `read`, or when they may comment on every collection.

## The API

With a token whose role may read the record's history:

```
GET    /api/v1/{collection}/{id}/comments                ?status=open|resolved  ?path=sections
POST   /api/v1/{collection}/{id}/comments                {"body", "mentions", "path", "quote", "version"}
POST   /api/v1/{collection}/{id}/comments                {"body", "mentions", "thread_id"}     a reply
PATCH  /api/v1/{collection}/{id}/comments/{comment}      {"body", "mentions"}
DELETE /api/v1/{collection}/{id}/comments/{comment}      the first comment deletes the conversation
POST   /api/v1/{collection}/{id}/comments/{thread}/resolve
POST   /api/v1/{collection}/{id}/comments/{thread}/reopen
```

Each answers the whole conversation (`CommentThread` in OpenAPI and the generated
TypeScript):

```json
{
  "id": "0193…", "collection": "articles", "record_id": "0193…",
  "path": "sections.b7Kq2mXa.heading", "quote": "Why", "version": 4,
  "resolved_at": null, "resolved_by": null,
  "comments": [
    {"id": "0193…", "thread_id": "0193…", "body": "@Ada Lovelace is this the word?",
     "mentions": [{"id": "0193…", "name": "Ada Lovelace"}],
     "author": {"kind": "user", "id": "0193…", "name": "Grace Hopper"},
     "created_at": "2026-12-10T09:30:00Z", "edited_at": null}
  ]
}
```

`path` names a field as the form and the preview's marks do: a field's name, then for an
item of a group or blocks field the item's `_key` and the sub-field's name, joined with
dots. The key, not the position, so the anchor survives reordering. A path to the item
itself (`sections.b7Kq2mXa`) is allowed too. `quote` is the text the conversation is
about; it is matched again by text, because positions in rich text drift. `version`
defaults to the record's latest. `mentions` are user IDs; a mention of someone who does
not exist or is deactivated is refused with a 422.

## The local API

```go
articles := pannier.From(r).Viewer(r).Collection("articles") // as the signed-in editor
thread, err := articles.Comment(ctx, id, store.CommentInput{
	Body: "@Ada Lovelace is this the word?", Mentions: []string{ada.ID},
	Path: "sections.b7Kq2mXa.heading", Quote: "Why",
})
thread, err = articles.Reply(ctx, id, thread.ID, store.CommentInput{Body: "Yes."})
thread, err = articles.ResolveThread(ctx, id, thread.ID)
threads, err := articles.Comments(ctx, id, store.ThreadsQuery{Status: "open"})
```

`EditComment`, `DeleteComment` and `ReopenThread` complete it. The Site reader has no
comments.

## Not yet

Review workflows (ADR 0031, phase 3b) add **Request changes**: a review with a comment,
tied to the version it reviews, which moves the document back to its first stage. The
comments' `version` is what lets a review's remarks sit beside it. Comments are not sent
by email; digests come with ADR 0042's phase 2.
