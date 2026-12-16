# Releases

A release is a named set of changes to documents, such as a campaign or a launch,
published together: every document goes live in one step, in one transaction, or not at
all. It can be published now or at a scheduled time, previewed as a whole before that,
and reverted afterwards. The design is phase 4 of
[ADR 0031](adr/0031-releases-reviews-and-audit.md); the decisions made while building it
are in that record's dated note.

Releases hold documents of collections with drafts ([api.md](api.md)). In a collection
without drafts, and in the media library, every save is live already.

## Who may do what

Releases are a subject of their own in the roles matrix, `@releases`, with four actions:

| Action | Lets a role |
| --- | --- |
| Read | open the Releases tool and a release's page, and preview the site through a release |
| Create | make a release |
| Update | change a release's title, add, update and remove its documents, unschedule it |
| Delete | delete a release |

Only full access holds them to start with; `*` (every collection) does not cover them.
A release grants nothing a role does not have already:

- Adding a document also needs **Read drafts** (`preview`) on its collection, and the
  record within reach (a role that reads only its own records adds only those).
- **Publishing, scheduling and reverting** need `update` on `@releases` **and Publish
  on every collection the release touches**. A document a role may not publish is a
  blocker, with the reason.
- A release's page leaves out the documents of collections the reader may not preview,
  and, for a role that reaches only its own records there, other people's documents,
  with the blockers and warnings that name them; it says how many it left out. Previews
  and reads through a release apply the reader's field rules (ADR 0043) as a read of
  drafts does: a pinned save is not published yet, so a field the role hides stays
  hidden even when the Public role reads it on the site.

## Making a release and adding documents

**Releases** (in the navigation rail) lists the releases, the latest changed
first. **New release** asks for a title and, optionally, what it is for.

Documents are added from their editor: the details rail has a **Releases** section that
lists the releases holding the document, and **Add to release…**, which offers the open
releases and whether the release **publishes** or **unpublishes** the document.

A release **pins the latest save** of each document it publishes, as a schedule does
(ADR 0024). Editors keep working; a save made after the document was added is not in the
release, and the release's page marks it **Changed since added** with **Update to latest
save**. Unsaved changes are not in any save, so Add to release waits for a save. A
release holds at most 500 documents.

## What stands in the way: blockers and warnings

The release's page lists what must be resolved before it is published or scheduled:

| Blocker | Why | What to do |
| --- | --- | --- |
| **Conflict** | the document was published or unpublished outside the release since it was added (by hand, a schedule, or another release that went first) | **Keep release version** (the release's version overwrites the live change), **Update to latest save**, or **Remove** |
| Deleted document | the record was deleted | **Remove** |
| Does not validate | the pinned save breaks a rule now, such as Required or a unique value another live document has | fix it in the editor, save, **Update to latest save** |
| Not approved | the collection has a [review workflow](workflows.md) and the pinned save is not approved, or is not the latest save (approvals belong to the latest) | get it approved, then **Update** |
| May not publish | the role lacks Publish on the collection, or on this record | someone who may publishes it |
| Own schedule (when scheduling) | the document has a publish schedule of its own | cancel that schedule |

A **warning** does not stop the release: a document links to a record that is neither
published nor in the release, so the link will read as empty on the site (as the editor's
"publish both" offers for one document).

Nothing is merged automatically: a conflict is always resolved by a person, document by
document.

## Previewing

**Preview on site** opens the first document the release publishes on the site, with
`?release=<id>`: the site's pages then read every collection with the release laid over
what is published, so lists, related records and navigation show what the site will look
like once the release goes out. It needs the reader signed in to the admin, with `read`
on `@releases` and Read drafts on the collections.

For a site that renders itself with Pannier's templates, `pannier.From(r).Reader(r)` does
this already. A front end of its own passes `release` to the API:

```
GET /api/v1/articles?release=0193…&sort=-_published_at
GET /api/v1/articles/0193…?release=0193…
```

and the local API takes `Query.Release(id)`:

```go
page, err := cms.As(editor).Collection("articles").Release(id).List(ctx)
```

A read through a release returns the published copies of documents the release does not
touch, the pinned saves of those it publishes, and leaves out those it unpublishes.
Filters, sorting, search and paging run over that, and relations to records the release
publishes resolve. Such reads are never cached. Two limits for now: filters on
many-to-many fields, and on values in other locales than the default, compare the
published values of the documents the release holds; the values returned are always the
release's.

## Publishing

**Publish release** publishes every document as the release has it, in **one
transaction and one changeset**: each pinned save is checked with every rule and
published, each unpublish carried out; if any fails, nothing changes. The changeset's
row says it came from the release (`via: release`, and the release's ID), so Activity
shows the release's changes together, and hooks and webhooks see the release's ID on
each document's event (`store.Event.Release`, `release_id` in the payload).

A release changed since you opened it is refused (the release's `revision` is compared),
so nobody publishes something they have not seen. A published release's documents
cannot change; revert it to change them.

## Scheduling

**Schedule** picks a time. The release is checked now and again when it runs; until then
its documents cannot change (**Unschedule** opens it again), and none of them may have a
publish schedule of its own. At the time, it is published as whoever scheduled it, after
checking that they may still publish every collection in it.

When it cannot be published (a conflict appeared, a document no longer validates, the
person who scheduled it lost the right), the release goes back to **Open** with the
reason on its page, and everyone who may update releases is told (the
`release.failed` notification).

## Reverting

**Revert** gives each document back what was published before the release: the earlier
published save, or unpublished when it was not published. It is one changeset too. A
document whose published state changed since the release (published or unpublished
again) is left alone unless you tick it in the dialog. A save that no longer validates
against today's rules is refused with the reason, and nothing is reverted.

A reverted release may be changed and published again; what is live after the revert is
its new starting point, so that is not a conflict.

Deleting a release deletes it and its list of documents, and cancels its schedule; what
it published stays published, and its history stays in Activity.

## Notifications, webhooks and Activity

- **Notifications** (ADR 0042): `release.failed` to everyone who may update releases
  when a scheduled release could not be published; `release.published` to whoever made
  a release when someone else publishes it.
- **Webhooks** (ADR 0045): `release.published` (family `release.*`), with the release's
  ID, title and documents (those the webhook's role may read), sharing the changeset of
  each document's own `record.published` or `record.unpublished`, which carry
  `release_id`.
- **Activity** lists `release.created`, `release.updated`, `release.published` and
  `release.deleted` under "Comments and reviews", for whoever may read the audit log or
  releases.

## The API

| Route | Does |
| --- | --- |
| `GET /api/v1/releases` | the releases (`?status=open,scheduled,published,reverted`) |
| `POST /api/v1/releases` | a new release: `{"title": "…", "description": "…"}` |
| `GET /api/v1/releases/{id}` | a release with its documents, `blockers` and `warnings` |
| `PATCH /api/v1/releases/{id}` | its title and description, with `_revision` |
| `DELETE /api/v1/releases/{id}` | deletes it |
| `POST /api/v1/releases/{id}/items` | adds a document: `{"collection", "id", "action": "publish"\|"unpublish", "_version", "_revision"}` |
| `PATCH /api/v1/releases/{id}/items/{collection}/{record}` | `{"resolve": "latest"\|"keep"}` |
| `DELETE /api/v1/releases/{id}/items/{collection}/{record}` | removes it |
| `POST /api/v1/releases/{id}/publish` | publishes it: `{"_revision": 7}` |
| `POST /api/v1/releases/{id}/schedule` | `{"publish_at": "2027-01-01T09:00:00Z", "_revision": 7}` |
| `DELETE /api/v1/releases/{id}/schedule` | unschedules it |
| `POST /api/v1/releases/{id}/revert` | `{"_revision": 8, "include": ["articles/0193…"]}` |

A release with blockers is a **409** whose body lists them:

```json
{"message": "…", "problems": [{"item": "articles/0193…", "code": "conflict", "message": "…"}]}
```

Codes: `conflict`, `missing`, `invalid`, `approval`, `denied`, `scheduled`, `empty`; a
warning is `link`. OpenAPI describes every route and the `Release`, `ReleaseDetail`,
`ReleaseItem` and `ReleaseProblem` schemas, and the generated TypeScript has the same
types. In Go, `cms.As(p).Releases()` has `List`, `Get`, `Of`, `Create`, `Update`,
`Delete`, `Add`, `UpdateItem`, `Remove`, `Publish`, `Schedule`, `Unschedule` and
`Revert`.

## How it is stored

`pannier_releases` holds each release; `pannier_release_items` what it does to each record:
the save it pins, the record's latest publish or unpublish when it was added (`base`; a
different one now is the conflict) and, once published, the save published before
(`previous`). Each collection with drafts has a `<collection>__release` table with the
pinned saves' columns, which only previews read; `pannier:migrate` makes it and rebuilds
it from the pinned versions when the collection's columns change. See
[ARCHITECTURE.md](../ARCHITECTURE.md).
