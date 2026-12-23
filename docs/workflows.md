# Review workflows

A review workflow is a list of stages a document goes through before it is published,
such as Draft, In review and Approved. A stage that may be published asks for approvals,
from the roles it names, **for the version being published**: approving version 12 never
approves version 13. Workflows are data, set up in the admin or with `pannier:workflows`,
not code, so a process can change without a deploy. The design is phase 3b of
[ADR 0031](adr/0031-releases-reviews-and-audit.md); the decisions made while building it
are in that record's dated note.

Workflows apply to collections with drafts ([api.md](api.md)): in a collection
without drafts every save is live, so there is nothing to review.

## Setting one up

**Workflows** (under the settings in the sidebar) is for roles with `read` on
`@workflows`; changing workflows needs `update`. Only full access holds them to start
with. **New workflow** offers three stages to start from:

| Stage | Key | May be published |
| --- | --- | --- |
| Draft | `draft` | no |
| In review | `in_review` | no |
| Approved | `approved` | yes, with 1 approval |

For each workflow:

- **Label** and **Name**: the name (`editorial`) is what the API and `pannier:workflows`
  use; it is made from the label.
- **Collections**: collections with drafts whose documents go through it. A collection
  is in one workflow at most.
- **Stages**, in order. The first is where documents start and where a request for
  changes sends them, so it cannot be one that may be published. At least one stage
  must be. A stage that **may be published** has:
  - **Approvals needed**: 1 to 20.
  - **Who approves**: the roles whose approvals count. With none ticked, every role
    that holds **Approve** on the collection.
  - **The author of a version may approve it**: off by default. Nobody counts as an
    approver of a version they wrote (a token's version counts as its user's, also
    after the token is revoked or has expired; a version whose token's user cannot be
    told counts as anyone's, so nobody's approval of it counts).
  - Approvals count **per person**: a reviewer's approvals through their session and
    any number of their tokens count once.

Approving needs the new **Approve** column of the roles matrix
([permissions.md](permissions.md)), on the collection or on "Every collection". It has no
"own records" form: who may approve is the stage's choice, and nobody approves their own
version anyway. Only full access holds it after upgrading; give it to the roles that
review.

Deleting a workflow lets its collections publish without approval again; the reviews
stay in each document's history and in Activity. Changing a workflow keeps each
document's stage while its key is still there; a document whose stage is gone is in the
first stage.

## In the editor

A document in a collection with a workflow has a **Review** section at the top of the
details rail:

- The stages, with the current one marked, and who moved the latest save there.
- How many approvals the latest save has, of how many the next stage that may be
  published needs; or "Approved: this version may be published".
- **Move to …**: anyone who may edit the document moves it between the stages that do
  not themselves allow publishing. Moving to a stage after the first that waits for
  approvals tells the people who may give one.
- **Approve** and **Request changes**, for the people who may approve. With enough
  approvals the document moves to the stage that may be published at once, and its
  author is told. **Request changes** asks what should change; the document goes back
  to the first stage, its author is told, and approvals of that version given before no
  longer count.
- Every review, newest first, with **Withdraw** on your own. A withdrawn approval the
  stage needed moves the document back to the stage before it.

**What a reviewer approves.** On a document the site already shows, **Compare with
live** in the Status section opens the comparison of versions: the published version and
the draft side by side, every change marked where it is and the rest folded away
([docs/admin-layout.md](admin-layout.md#comparing-versions)).

**A save starts over.** The stage belongs to the version it was given to. Saving again
makes a new version, which starts in the first stage with no approvals. The Review
section asks you to save first while you have unsaved changes.

**Publishing.** Publish works only for an approved save. Otherwise the button says how
many approvals are missing. A role with **full access** sees **Publish without
approval…** instead, which asks why ("Legal signed off by phone"); the reason is kept as
the change's note, the publish's version says the approval was skipped (`cause`
`without_approval`, [ADR 0052](adr/0052-why-a-version-was-saved.md)), and Activity and
History say "published … without the required approval" with the reason. Publishing an earlier version that was
published before ("Publish v12", a rollback) needs no new approval.

The live preview's toolbar and the site's edit bar show the stage too.

## My reviews

**My reviews** (in the sidebar, for people who may approve in a collection with a
workflow) lists the documents waiting for an approval you may give, the longest waiting
first: in a stage after the first that waits for approvals, at their latest save, not
approved by you since the last request for changes, and not written by you unless the
stage allows it.

## How it works with the rest

| Feature | With a workflow |
| --- | --- |
| Publish, `_publish: true` on save | The gate in `Store.Publish` refuses a version that is not approved, with the reason: "“Hello” needs 1 more approval before it is published." A new save is never approved, so `_publish: true` needs `_bypass_reason` (full access only) |
| Scheduled publishing ([api.md](api.md)) | Setting a schedule needs the pinned version approved; it is checked again when it is due, so a withdrawn approval fails the schedule with the reason, and whoever set it is told |
| Bulk Publish in tables | Each record goes through the gate; the ones refused are listed with the reason |
| Duplicate | The copy is a new record: it starts in the first stage |
| Restore | A restore is a new save: it starts in the first stage. "Restore and publish" keeps the restore as a draft and says why it was not published |
| Agents ([agents.md](agents.md)) | Their publishes go through the gate and never bypass, whatever their token's role |
| Own records ([permissions.md](permissions.md)) | Moving needs `update` on the record (`update:own` reaches own records); approving needs `approve` and reading the record |
| Comments ([comments.md](comments.md)) | Separate from reviews: a request for changes keeps its comment in the review |
| Activity ([audit.md](audit.md)) | Workflows, stage moves and reviews are versions, listed under **Comments and reviews** (`group=reviews`) as `workflow.created`, `workflow.updated`, `workflow.deleted`, `review.moved`, `review.given` and `review.withdrawn`; a bypass is its publish's version's `without_approval` cause, with the reason as the changeset's note |
| Notifications ([notifications.md](notifications.md)) | `review.requested`, `review.approved`, `review.changes_requested` |

## The API

Every route needs a token. See [api.md](api.md#review-workflows).

```
GET    /api/v1/workflows                          read on @workflows
POST   /api/v1/workflows                          update on @workflows
GET    /api/v1/workflows/{id or name}
PATCH  /api/v1/workflows/{id or name}             all of its settings
DELETE /api/v1/workflows/{id or name}
GET    /api/v1/workflows/reviews                  documents waiting for the token's approval

GET    /api/v1/{collection}/{id}/workflow         stage, approvals and reviews (preview)
POST   /api/v1/{collection}/{id}/workflow/stage   {"stage": "in_review", "_version": 12} (update)
POST   /api/v1/{collection}/{id}/reviews          {"verdict": "approve", "_version": 12} (approve)
                                                  {"verdict": "request_changes", "body": "Cite the source."}
DELETE /api/v1/{collection}/{id}/reviews/{review} withdraw your own

POST   /api/v1/{collection}/{id}/publish          {"_bypass_reason": "Outage fix."} (full access)
PATCH  /api/v1/{collection}/{id}                  {…, "_publish": true, "_bypass_reason": "…"}
```

A workflow's body:

```json
{
  "name": "editorial",
  "label": "Editorial",
  "collections": ["articles"],
  "stages": [
    {"key": "draft", "label": "Draft"},
    {"key": "in_review", "label": "In review"},
    {"key": "approved", "label": "Approved", "publishable": true,
     "approvals": 1, "approvers": ["editor", "legal"]}
  ]
}
```

A refused publish is a 403 with the reason. No collection may be called `workflows`.

The OpenAPI document has `Workflow`, `WorkflowStage`, `WorkflowInput`, `DocumentReview`,
`Review`, `ReviewActor`, `StageMove`, `ReviewInput` and `WaitingReview`; the generated
TypeScript has the same types.

## The local API

```go
editorial, err := cms.System("Setup").Workflows().Create(ctx, store.WorkflowInput{…})
review, err := cms.As(p).Collection("articles").Review(ctx, id)
review, err = cms.As(p).Collection("articles").MoveStage(ctx, id, store.MoveInput{Stage: "in_review"})
review, err = cms.As(reviewer).Collection("articles").Approve(ctx, id, store.ReviewInput{})
review, err = cms.As(reviewer).Collection("articles").RequestChanges(ctx, id, store.ReviewInput{Body: "Cite the source."})
_, err = cms.As(admin).Collection("articles").Publish(ctx, id, store.PublishOptions{Bypass: "Outage fix."})
waiting, err := cms.As(reviewer).Workflows().Waiting(ctx)
```

`cms.System` publishes through the gate like anyone: a seeder that publishes into a
collection with a workflow passes `Bypass`.

## The command

```
pannier:workflows list
pannier:workflows show editorial                 prints the JSON above
pannier:workflows set --file editorial.json      creates, or replaces the one with that name
pannier:workflows delete editorial
```

## Not built yet

- Webhook and hook events (`review.requested`, `review.approved`): the store hands stage
  moves and reviews to Pannier's own notifier only, as comments do.
- Assignees: `pannier_workflow_states` has an `assignee_id` column, unused for now.
- Per-stage permissions beyond approvals, and approving a release as a whole (releases
  are phase 4).
- Email for review notifications: the bell only, until ADR 0042's digests.
