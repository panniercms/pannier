# Notifications

The admin tells people about things that went wrong or changed while they were not
looking: a bell with the unread count, a panel of the
newest items, and a Notifications page. Milestone 1 carries system events only. The design is
[ADR 0042](adr/0042-notifications.md).

## What you are told, and who

| Kind | When | Who is told |
| --- | --- | --- |
| `schedule.failed` | A scheduled publish or unpublish did not run | Whoever set the schedule, if they are active and may still preview the collection. If they may no longer publish it (their role changed, they were deactivated or deleted), also everyone active who may publish it, so someone who can fix it hears of it |
| `user.deactivated` | Someone deactivated a user | Every other active user who may update users and whose role covers that user's role (the people who could have made the change), except the one who did |
| `user.reactivated` | Someone reactivated a user | The same people, and the user themselves ("Ada reactivated your account", seen when they next sign in) |
| `invite.accepted` | Someone accepted an invitation and created their account | Whoever sent the invitation, if they are active and may read users. An invitation made with `pannier:user --invite` tells nobody |
| `password.reset_link_used` | Someone set a new password with a reset link an administrator made for them on Users | That administrator, if they are active and may read users. A link from "Forgot password?" or `pannier:user --reset` tells nobody: the person did it, and they get an email |
| `mail.failed` | An email Pannier queued could not be sent, for good: an invitation, a reset link, an account notice, or any `mail.To(…).Queue(…)` of the application when a worker runs it | Everyone active who may update the mail settings. The Mail tool's test email never notifies: you see its result at once |
| `token.expiring` | An API token expires within 7 days (ADR 0031) | The token's user, if active. For a service account's token, every active user who may update users and whose role covers the account's role |
| `token.expired` | An API token has expired | The same people |
| `comment.mentioned` | A comment mentions you (ADR 0031, phase 3a; [comments.md](comments.md)) | Each person mentioned, if active and they may read the document now. One item per mention |
| `comment.replied` | Someone replied in a conversation you wrote in or were mentioned in | The conversation's participants, except the person replying and anyone the reply mentions. Replies to one conversation on one day are one item with a count |
| `review.requested` | A document moved to a stage that waits for approvals (ADR 0031, phase 3b; [workflows.md](workflows.md)) | Everyone active who may approve it now: `approve` on the collection, a role the stage names, not the version's author unless the stage allows it, and who may read the document |
| `review.approved` | The document gathered its approvals and may be published | The version's author (a token's user), if active and they may read the document |
| `review.changes_requested` | A reviewer asked for changes to a version | The version's author, the same way |

Rules every kind follows:

- **Never about your own action.** You are not told of something you did.
- **Active users only.** A deactivated user receives nothing new.
- **Only what you may read now.** Recipients are chosen by permission, never by role
  name: a site that renames "Editor" or adds "Publisher" needs no change. The count, the
  panel and the page check again on every visit, so an item about a collection you can
  no longer preview is neither listed nor counted.
- **At most 200 people** are told of one occurrence, oldest account first; the log says
  so when the limit cuts.

Failures repeat, so **one item per kind, collection and day** collects them: ten
scheduled changes to Articles that fail in one run are one item, "10 scheduled changes to
Articles did not run.", which links to Home's Scheduled card; a mail server down for an
afternoon is one item, "12 emails could not be sent. The latest: the mail server could
not be reached.", which links to the Mail tool. Once you read it, the next failure starts
a new item. Accepted invitations and reset links used are one item each.

Why an email failed is a **code**, never the server's reply, which may hold an address:
email is not set up, the server refused to sign in, the server refused the email, the
server could not be reached, its certificate or encryption is not valid, the email
service rejected it, or an unexpected error (the log has the details). Open the Mail tool
to test the connection.

"Email is not set up" is not a notification: it is a state, shown on Home until it is
fixed. An email refused because mail is not set up is an event, and is told. Email
digests are not built yet.

**Token expiry** is checked by `pannier:token --notify-expiring`, which the scheduler runs daily at
03:30 on one server (run it by hand the same way). Each token is told about once when it
is about to expire and once when it has expired, never more: the token records which
notice was sent, and rotating it clears that for the new date. The date is written as
`2027-03-09` (UTC) in every language. An item about your own token opens Account; one
about a service account's opens that account on Users.

## Where they show

- **On wide screens**, a bell sits above the account at the bottom of the navigation rail,
  with the unread count on it ("99+" above 99) and its name saying it ("Notifications,
  3 unread"); it opens the panel beside the rail. The account menu still starts with
  **Notifications**, with the count at the end of the row, and choosing it opens the same
  panel with focus in it; Escape closes it and gives focus back to the avatar. (The bell
  moved into the account menu at the owner's request of 2026-12-11, and came back to the
  rail after the UX review of 2026-12-15, as phones show it; the menu kept its item.)
- **On narrow screens**, the bell stays in the slim header, its name saying the count
  ("Notifications, 3 unread"), and the account in the menu's drawer has the same dot and
  the same **Notifications** item, which opens the panel above it.

- **The panel** shows the newest 20 items, read or not. Opening it marks nothing read,
  so a glance does not lose the failure you meant to come back to. Opening an item marks
  it read and takes you to it; **Mark all read** marks every item you can see.
- **See all** opens `/admin/notifications`: Unread or All, 50 a page, with **Mark read**
  per item.
- **The count stays fresh** on every page you open, and the admin asks the server for it
  once a minute while the tab is visible (never in a hidden tab). When the count goes up,
  a polite live region says "2 new notifications" for screen readers, and the dot and
  the counts follow at once; a falling count, a
  page visit and opening the panel say nothing.
- The command palette has "Notifications" and "Mark all notifications read".

Every sentence is written in the reader's admin language when it is shown: a row stores
a kind, a subject and small parameters (IDs, names, titles, keys), never text or a URL.
The sentences are the `server.notification.*` messages (see
[translating.md](translating.md)). Why a schedule failed is stored as a message key too
(`server.schedule.failed.*`, in `pannier_schedules.error_text`), so Home's list of failed
schedules, the document's own page and the schedule mark in its list are translated as
well; the API's `error` and `_schedule.error` keep the English.

## Storage and retention

`pannier_notifications` holds one row per recipient and item. It is derived from things
already recorded (a schedule's version, a user's version), so it is neither versioned nor
audited row by row, and deleting it loses no history: Activity still has every event.

`pannier:notifications prune` runs daily at 03:25 on one server (after the audit log's
prune at 03:15) and deletes:

- read items 30 days after they were read;
- unread items 90 days after they last happened;
- beyond a user's newest 500 items, the oldest.

Each run records `notifications.pruned` in the audit log with the count. Run it by hand
with:

```sh
go run . pannier:notifications prune
```

The limits are fixed in code. Deleting a user deletes their notifications.

## How they are made

Pannier's own listeners of `pannier.ScheduleFailed`, `pannier.UserDeactivated`,
`pannier.UserReactivated`, `pannier.InviteAccepted`, `pannier.PasswordReset` and
`queue.JobFailed` write the notifications after the write's transaction commits,
in the request or task that made the change. A failure there is reported
(`laravel.Report`) and never fails or rolls back the original write; a write that rolls
back notifies nobody, and `event.Muted` (seeders) notifies nobody. A crash between the
commit and the insert loses that notification, which is accepted: the event itself is
recorded, and Home still lists failed schedules.

`pannier.ScheduleFailed` carries `SetBy` (who set the schedule) and `Text` (the reason
as a message key and parameters) beside the English `Reason`.

### Failed email, with a worker and on `sync`

"Failed for good" is seen in two places, because Laravel Go's `sync` queue connection
(the reference app's default) runs a job once, in the process that dispatched it, returns
its error from the dispatch, and dispatches no `queue.JobFailed`:

- **Pannier's own mail jobs** (the account notices: password changed, email changed,
  deactivated) notify from their `Failed` method. Laravel Go calls it when a job fails for
  good on a worker (after its five tries, or at once for a permanent error) and when its
  one attempt fails on `sync`, so that one place covers both.
- **`laravel.mail.deliver`**, the job behind `mail.To(…).Queue(…)` that carries the
  invitation and reset emails (encrypted, because they hold a link), has no `Failed`
  method Pannier can add. With a worker, a `queue.JobFailed` listener for that job name
  notifies. On `sync`, the admin queues these emails once the change that made the link
  commits, and notifies with the error the dispatch returns; it does so only on `sync`,
  so a failure is never counted twice.

On `sync` there is no retry, so a temporary error (a 4xx reply, a timeout) is a failure
too; with a worker, a temporary error that later succeeds tells nobody. An application's
own `mail.To(…).Queue(…)` is told with a worker; on `sync` its error comes back to the
application's call (or, inside a transaction, is reported by `db.Transaction`).

There is no REST endpoint, OpenAPI entry or local API for notifications in Milestone 1:
they belong to a person in the admin. A program that wants to know about failed
schedules listens to `pannier.ScheduleFailed`.
