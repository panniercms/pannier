# 42. Notifications in the admin

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on versions ([ADR 0007](0007-versions.md)), roles as data
([ADR 0015](0015-roles-are-data.md)), the admin studio ([ADR 0018](0018-admin-studio.md)), drafts
and schedules ([ADR 0024](0024-drafts-and-publishing.md)), the local API's events
([ADR 0030](0030-local-api-and-hooks.md)), the audit log ([ADR 0031](0031-releases-reviews-and-audit.md)),
mail ([ADR 0035](0035-mail-settings-and-delivery.md)), admin languages
([ADR 0036](0036-admin-languages.md)) and accounts ([ADR 0038](0038-accounts.md)). Brings a small
part of ADR 0031's phase 3a ("Comments and notifications") forward into Milestone 1.

## Context

ADR 0031 designs notifications for review workflows: a bell with an unread count, a
`pannier_notifications` table, and kinds such as "review requested", "mentioned", "schedule or
release failed" and "token expiring", in its phase 3a (Milestone 2). The owner asked to bring a
small version forward into Milestone 1, carrying only **system events** now, on the same table
and model that comments, mentions and reviews will use later, so phase 3a extends it rather than
replacing it. Email digests stay later.

The need is real today. A scheduled publish that fails at 06:00 is listed on Home's "Scheduled"
card, but only for someone who opens Home and looks; the person who set it is not told. When
mail starts carrying invites and reset links (ADR 0038 phase 1b), an email that fails for good
is written to the log and nowhere a person sees it.

### What exists today

Found in the code on 2026-12-09:

- **Events** (`events.go`, ADR 0030). `pannier.Changed`, `MediaChanged` and `ScheduleFailed` are
  Laravel Go events, dispatched from inside the write's transaction, so listeners run after the
  outermost commit and never for a rolled-back write; `event.Muted(ctx)` silences them (seeds).
  `UserDeactivated{UserID}` and `UserReactivated{UserID}` (ADR 0038 phase 1c) are dispatched from
  `internal/accounts/deactivation.go` inside the deactivation's transaction.
- **Schedule failures** (`store/schedule.go`). `PublishDue` runs each due schedule in its own
  transaction; a schedule that cannot run is marked `failed_at` with an `error` and a version on
  `pannier_schedules`, then `pannier.go`'s `publishDue` dispatches `ScheduleFailed{Collection, ID,
  Action, Reason}` **outside** any transaction (`dispatchFailures` in `hooks.go`), so listeners
  run at once. Two gaps for this record: the event does not say **who set the schedule** (the
  `Schedule` value has `ActorKind`, `ActorID` and `ActorName`, the event drops them), and the
  reason is an **English sentence** built with `fmt.Sprintf` in `runSchedule` and
  `failureReason`, not an `i18n.Message`, although ADR 0036 phase 2 is built. Home's failed list
  shows the same English text in every admin language.
- **Home already lists failed schedules** (`internal/adminui/dashboard.go`, `schedules`) to people
  who may preview the collection, and shows the "Email is not set up" warning
  (`internal/adminui/mail.go`, `mailWarning`) to people with `@mail` `read`.
- **Accounts.** Deactivation and reactivation are built (ADR 0038 phase 1c) and are versions on
  the user. Invites and password reset (phase 1b) are **not built**: there is no
  `pannier_account_links`, and none of the events ADR 0038 names (`pannier.InviteAccepted`,
  `pannier.PasswordReset`, `pannier.UserInvited`) exists yet.
- **Mail** (ADR 0035 phase 1, built). The `pannier` transport returns `*NotSetUpError` (permanent)
  when mail is not set up; `mailsettings.JobOptions` and `Settle` exist for Pannier's mail jobs, but
  **Pannier has no mail jobs yet** (ADR 0035's note of 2026-12-09); the only email it sends is the
  test email, which is excluded here. `pannier.MailFailed` and the email log are phase 2
  (Milestone 2).
- **Token expiry does not exist.** `pannier_tokens` has no `expires_at`; `audit.TokenExpiredUsed`
  is declared and "reserved for token expiry (ADR 0031, phase 2)".
- **Audit** (`audit/audit.go`): sign-ins, token use, `access.denied`, `mail.test_sent` and others,
  pruned after 365 days at 03:15. Activity merges versions and audit events.
- **The admin.** There is no top bar on wide screens: the sidebar (`Sidebar.tsx`) holds the site
  name, the collapse button, search, navigation, and at the foot the account menu and the theme
  button; narrow screens get a slim `PageHeader` in `Studio.tsx`. Shared props come from
  `Handlers.share` (`internal/adminui/adminui.go`). Presence (ADR 0028) already polls with plain
  `fetch` heartbeats on a throttled route group. `ui.tsx` has `Popover`, `Badge`, `EmptyState`,
  `Skeleton`. `package.json` asks for `@inertiajs/react` `^3.8.0`. The reference app's
  `.env.example` sets `QUEUE_CONNECTION=sync`.

### What Laravel Go v0.3.0 gives

Read in `go.laravel.com@v0.3.0/docs` (`notifications.md`, `events.md`, `queues.md`,
`broadcasting.md`, `inertia.md`) and the `notification` package's file list on 2026-12-09:

- **Notifications** deliver "over email, SMS, Slack, and package channels like Discord". A
  notification's `Messages(notifiable)` builds one message per channel; "`Messages` receives no
  `ctx`, so it can't query the database or build route URLs". `notification.Queue` "dispatches one
  job for each notifiable and channel", waits for the commit inside a transaction, and needs a
  worker. A package may add a channel with `notification.NewChannel(name, route, send)` and
  `Registrar.NotificationChannels`. There is **no database channel, no read state and no way to
  list a user's notifications**: the package (`channel.go`, `mail.go`, `notification.go`,
  `queue.go`, `sent.go`, `context.go`) is delivery only.
- **Events.** A package registers listeners with `app.Listeners(laravel.Listen(…))`; they "run
  before the application's own listeners of the same event". Inside a transaction, listeners run
  after the outermost commit and "`db.Transaction` reports" a held listener's error rather than
  failing the write; `laravel.ListenAtDispatch` runs a listener inside the transaction, and "its
  error fails `Dispatch`". Background dispatch "is kept only in memory and isn't retried".
- **Queues.** `queue.JobFailed` "fires once a job fails permanently", but "the `sync` connection
  and `DispatchSync` don't dispatch these events" (queues.md, line 1375). With `sync`, the job's
  error comes back from the dispatch instead.
- **Polling and live props.** Inertia's `usePoll(ms, {only: [...]})` reloads props on an
  interval; a partial reload goes back through the page's handler ("it receives the latest value
  from your handler"). **Live props** refresh a prop when a broadcast event arrives, but need a
  Reverb server and "Inertia's frontend client `3.11` or later".
- **Shared props** may be `inertia.Lazy`, evaluated when the page renders.

### What others do

From memory, not re-checked on 2026-12-09. Ideas only.

- **Strapi and Payload** have no built-in in-app notification centre for system events; failures
  of scheduled publishing show in logs or in plugins.
- **WordPress** shows admin notices on the dashboard (states, not events) and emails the site
  administrator about some failures; there is no per-user inbox.
- **Sanity** has an in-studio inbox for comments and tasks (mentions, assignments), not for
  system events.
- **GitHub, Linear** and similar: a bell with an unread count, an inbox list, "mark all as
  read", grouping of repeated events, per-kind settings, and email as a digest or per event.

What Pannier can do differently: one inbox for system events now and editorial ones later, with
the recipients decided by the roles the site already edits, and every item re-checked against
the reader's current permissions.

## Decision

Pannier adds **notifications in the admin**: a `pannier_notifications` table, an internal notifier
fed by Pannier's events, a bell with an unread count, a panel and a full list. Milestone 1 carries
system events only. Pannier uses **its own table**, not Laravel Go's notifications package
(section 1). Nothing here is sent by email; digests come later on ADR 0035's mailer (section 9).

| Phase | What | Cost |
| --- | --- | --- |
| 1a | The table, the notifier, coalescing, retention; the bell, panel and Notifications page; the summary endpoint and polling; kinds `schedule.failed`, `user.deactivated`, `user.reactivated`; schedule failure reasons as message keys | S–M, about 1 week |
| 1b | With ADR 0038 phase 1b: `invite.accepted`, `password.reset_link_used`, `mail.failed` | S, 2–3 days |
| 2 (Milestone 2) | `token.expiring` and `token.expired` with ADR 0031 phase 2; comments, mentions and reviews with ADR 0031 phase 3a/3b; per-kind muting; email digests | S each, digests S–M |
| Later | Application kinds and `pannier.NotificationCreated` (own ADR, public API); live props over broadcasting when a site runs Reverb | — |

Costs follow `docs/ideas.md` (S = days, M = 1–2 weeks, L = more) and include SQLite and
PostgreSQL tests, the admin with every string through `t()`, the browser tests and the docs.

### 1. Pannier's own table, not Laravel Go's notifications package

Laravel Go's package sends a message to a channel; an inbox needs rows a person reads later,
marks read, and that Pannier re-checks against permissions on every listing. The package has no
database channel, no read state and no listing (above). Writing a Pannier "database" channel with
`notification.NewChannel` would still leave coalescing, listing, read state and the permission
check to Pannier, add a queued job per recipient that needs a worker (the reference app ships
`sync`), and build text in `Messages`, which has no `ctx` to find the recipient's language or
permissions. A table of Pannier's own is less code and matches the audit log, presence and account
links, which are Pannier tables for the same reasons.

What Pannier **does** take from Laravel Go: its events (the notifier is a package listener), its
transaction rules (after commit), its scheduler (pruning) and, for digests later, its mail through
ADR 0035's `pannier` mailer.

### 2. Storage

Created by Pannier's migrations. Refines ADR 0031's line
`pannier_notifications id, user_id, kind, subject, subject_id, actor, data, created_at, read_at`.

```
pannier_notifications                                 not versioned; not audited (section 3)
  id           UUIDv7, primary key
  user_id      UUID → pannier_users, cascade on delete         the recipient
  kind         string(60)      schedule.failed, user.deactivated, …   (section 5)
  subject      nullable string(100): a collection name, @users, @mail, @account, pannier_tokens
  subject_id   nullable string(100): the record, user or token; NULL when a group spans several
  actor_kind, actor_id, actor_name   as on versions; who caused it (system for the scheduler)
  data         JSON, small: the parameters of the kind's message, IDs and names only (section 7)
  count        integer, not null, default 1: occurrences coalesced into this row
  group_key    nullable string(200): set while unread for kinds that coalesce; NULL once read
  created_at   timestamp: the first occurrence
  updated_at   timestamp: the latest occurrence; the list's order
  read_at      nullable timestamp
  index (user_id, read_at)            the unread count
  index (user_id, updated_at, id)     the list, newest first, with a cursor
  index (updated_at)                  pruning
  unique (user_id, group_key)         coalescing; NULLs never collide in SQLite or PostgreSQL
```

Changes from ADR 0031's line, each for a reason:

- **`actor` becomes `actor_kind`, `actor_id`, `actor_name`**, as on versions, audit events and
  schedules, so "no notification about your own action" (section 4) compares IDs, and a deleted
  actor still has a name.
- **`count`, `group_key` and `updated_at`** carry coalescing (section 4). Reviews and mentions
  in phase 3a leave `group_key` NULL when each item matters on its own.
- **No text column.** The text is a message key and `data` as its parameters, rendered when
  shown, in the reader's language: ADR 0036's rule "translate when shown, never when stored".
- **No URL column.** The admin builds the link from `kind`, `subject` and `subject_id`
  (section 5), so a changed admin path or a moved page never leaves stale links, and a stored
  value can never become an open redirect.

**Retention.** `pannier:notifications prune` runs daily at 03:25 on one server, beside the audit
prune (03:15) and the account links prune (03:20), and deletes:

- read rows 30 days after `read_at`;
- unread rows 90 days after `updated_at`;
- beyond the newest 500 rows of a user, the oldest, read or not, so a runaway source cannot grow
  one inbox without bound.

The limits are fixed in code (question 6). Pruning writes `notifications.pruned` to the audit log
with the count, as the other prunes do.

**Backups** (ADR 0027) copy the table like any other. A restore brings back the notifications of
the backup's time, which are still true statements about that time.

### 3. Derived, not versioned

Notifications are **derived** from things that are already recorded, so they are not a second
record of them:

| What | Recorded as |
| --- | --- |
| The event itself (a schedule failed, a user deactivated, an invite accepted) | A version (schedules, users) or an audit event (ADR 0031, ADR 0038), as today |
| A notification created, coalesced, read or pruned | Nothing per row; `notifications.pruned` once a day |
| Marking read, marking all read | Nothing |

Why: a notification holds nothing anyone reads "as it was"; deleting all of them loses no history,
because Activity still has every event. A version per notification would put recipients' reading
habits into history that is never pruned, which ADR 0031 refused for sign-ins. This puts
`pannier_notifications` with `pannier_audit`, `pannier_presence`, `pannier_account_links` and the mail
log as tables outside "every write is a version", for the same reason.

The write rule of AGENTS.md ("permission → validate → database checks → write →
`version.Append`") governs changes to content and settings. The notifier's writes are the system
writing derived rows, like presence heartbeats; marking read changes only the reader's own rows
and is checked by `user_id`, not by a role.

### 4. Who receives what

**Recipients are decided by permissions, never by role names.** Each kind names a rule in terms
of actions on subjects (ADR 0015); the notifier asks the site's `access.Authorizer` (including an
application's wrapper, ADR 0016) about each candidate user, as that user, at the time of the
event. A site that renames "Editor" or invents "Publisher" needs no change.

**Rules every kind follows:**

1. **Not about your own action.** A user is never notified of something they caused: the
   recipient is skipped when `actor_kind` is `user` and `actor_id` is theirs. The scheduler is the
   system, so a person whose schedule failed is told.
2. **Active users only.** Deactivated users receive nothing new. Rows they had stay until pruned;
   they see them only if reactivated.
3. **Only what they may read now.** A candidate is skipped if they may not read the subject (a
   collection's `preview` for a drafts collection's schedule, `@users` `read`, `@mail` `read`).
   Listing checks again (section 8).
4. **Bounded fan-out.** At most 200 recipients per occurrence, chosen oldest account first, with
   a warning in the log naming the kind when the cap cuts. The Milestone 1 kinds reach a handful
   of people; the cap stops a mistaken rule from writing a row per user of a large site.

**Coalescing.** A kind that repeats gives a recipient **one unread item with a count**, not one
row per occurrence. Its `group_key` is the kind, the subject and the UTC day:
`schedule.failed:articles:2026-12-09`. The notifier writes with one statement that SQLite and
PostgreSQL both accept:

```sql
INSERT INTO pannier_notifications (…, count, group_key, created_at, updated_at)
VALUES (…, 1, ?, ?, ?)
ON CONFLICT (user_id, group_key) DO UPDATE SET
  count = pannier_notifications.count + 1,
  updated_at = excluded.updated_at,
  data = excluded.data,
  actor_kind = excluded.actor_kind, actor_id = excluded.actor_id, actor_name = excluded.actor_name,
  subject_id = CASE WHEN pannier_notifications.subject_id = excluded.subject_id
                    THEN pannier_notifications.subject_id END
```

So ten failed schedules of articles in one run are one item, "10 scheduled changes to Articles
did not run", that moves to the top with each new failure and links to the list rather than to
one record. Marking an item read sets `group_key` to NULL, so the next failure starts a new item
instead of reviving one the person already saw. A new day starts a new item, so a count never
spans weeks.

**Fan-out is decided per user, not per role.** Deciding once per role would be faster, but an
application's authorizer may decide per person (ADR 0016), and the Milestone 1 kinds have few
candidates. Each decision is one small query (ADR 0015), so a few dozen candidates cost a few
dozen queries, run after the commit in the request or task that made the change.

### 5. The kinds of Milestone 1

Texts are `server.notification.*` messages (section 7). The admin builds each link; "the
document" is `/admin/collections/{collection}/{id}`.

| Kind | Trigger (hook) | Recipients | Message key(s) | Link | Phase |
| --- | --- | --- | --- | --- | --- |
| `schedule.failed` | `pannier.ScheduleFailed`, from `publishDue` in `pannier.go` (exists; gains the author and a reason key, below) | The person who set it, if active and they may still `preview` the collection. If they may no longer `publish` it, or are deactivated or deleted (the usual reasons a schedule fails), also every active user who may `publish` the collection, so someone who can fix it hears of it | `scheduleFailed` ("The scheduled {action} of {title} did not run: {reason}"), `scheduleFailedMany` ("{count} scheduled changes to {collection} did not run.") | The document, which shows the failed schedule; for a count, Home's Scheduled card | 1a |
| `user.deactivated` | `pannier.UserDeactivated` (exists; dispatched in the transaction, so the listener runs after commit) | Every other active user with `@users` `update` whose role covers the user's role (the rule `people.go` uses to allow the change), except the actor | `userDeactivated` ("{actor} deactivated {name}.") | Users, the person's row | 1a |
| `user.reactivated` | `pannier.UserReactivated` (exists) | The reactivated user ("{actor} reactivated your account.", seen when they next sign in), and the same managers as above | `userReactivatedYou`, `userReactivated` | Account; Users | 1a |
| `invite.accepted` | `pannier.InviteAccepted{UserID, LinkID}` (ADR 0038 section 10; not built) | The inviter, if active and they may `read` `@users` | `inviteAccepted` ("{name} accepted your invitation and joined as {role}.") | Users, the new person | 1b |
| `password.reset_link_used` | `pannier.PasswordReset{UserID}`, when the link was made by someone else (`password.reset_link_created`'s actor; ADR 0038; not built) | The administrator who made the link, if active and they may `read` `@users`. Resets by "Forgot password?" notify nobody in the admin: the person did it, and ADR 0038 emails them | `resetLinkUsed` ("{name} set a new password with the link you made.") | Users, the person | 1b |
| `mail.failed` | A Pannier mail job or `laravel.mail.deliver` failing **for good** (below); the test email never | Every active user with `@mail` `update` (ADR 0035 section 6's alert rule) | `mailFailed` ("An email could not be sent: {reason}"), `mailFailedMany` ("{count} emails could not be sent. The latest: {reason}") | The Mail tool | 1b |
| `token.expiring`, `token.expired` | A daily task, once ADR 0031 phase 2 adds `expires_at`. **Token expiry does not exist yet**, so these kinds are named and reserved, not built | The token's user | `tokenExpiring` ("Your token {name} expires on {date}."), `tokenExpired` | Account, Tokens | 2 |

**`schedule.failed` needs two small changes in existing code.**

- `ScheduleFailed` gains `SetBy access.Principal` (kind, ID, name of who set it) and `Text
  i18n.Message`, the reason as a key and parameters. Both are additions to a public event, allowed
  in a minor release (ADR 0017). `Reason` stays, in English, for logs and applications.
- `runSchedule` and `failureReason` in `store/schedule.go` return an `i18n.Message`
  (`server.schedule.failed.noDrafts`, `.authorGone`, `.authorDeactivated`, `.mayNotPublish`,
  `.gone`, `.invalid`, `.hook`) whose English is today's sentence. A refusal's reason uses the
  `Text` that `access.Decision` already carries; a hook's message passes as written. The `error`
  column keeps the English for the API; a new nullable `error_text` JSON column keeps the key and
  parameters, so Home's failed list and the notification both show the reason in the reader's
  language. This closes the gap noted in Context.

**`mail.failed`: where "failed for good" is seen.** Laravel Go dispatches `queue.JobFailed` only
from workers, never on `sync`, which the reference app uses. So the notifier has two entry
points, both ending in one function:

- **With a worker:** a listener on `queue.JobFailed` for Pannier's mail jobs and for
  `laravel.mail.deliver` (ADR 0038's emails that carry a link).
- **On `sync`:** the job's error comes back from the dispatch, and there is one attempt. Pannier's
  mail jobs call the notifier themselves when they fail and their attempt runs on `sync`
  (`queue.AttemptOf(ctx).Connection()`), and ADR 0038's call sites of `mail.To(…).Queue(…)` do the
  same with the error the dispatch returns. With a worker they leave it to `JobFailed`, so a
  failure is never counted twice. Whether a job's `Failed` method runs on `sync` is
  checked when this is built; if it does, that one place replaces both.

The reason is a **code**, never the server's reply, which may contain an address:
`not_set_up`, `sign_in_refused`, `refused`, `unreachable`, `certificate`, `rejected`, `other`,
classified from `mailer.SMTPError`, `mail.RejectedError` and `NotSetUpError` as the Mail tool's
`advice` already does. The person opens the Mail tool to read details (and, from ADR 0035 phase 2,
the log). `mail.failed` coalesces per day, so a mail server that is down for an afternoon is one
item with a count. It becomes the "in the admin" half of ADR 0035 section 6's alerts (phase 3),
which then add email through the other connection and the webhook.

Before ADR 0035's email log, the notifier cannot tell which invite an email belonged to, because
`laravel.mail.deliver` carries an encrypted message; telling the inviter "your invitation to Ada
could not be sent" waits for the log (Milestone 2).

**"Mail is not set up" stays a Home warning, not a notification.** It is a state, not an event:
it is true until someone fixes it, and then it must disappear, which Home's warning already does
by being computed on each visit. A notification would be stale the moment mail is set up, or
would need "resolving" machinery. What is an event, an email refused because mail is not set up
in production, is a `mail.failed` with the reason `not_set_up`, so people with `@mail` `update`
learn that something was lost, not only that a setting is missing.

**Kinds considered and left out of Milestone 1:** a backup or restore (run from the command line
by an operator, who sees the output; candidates once backups are scheduled from Pannier); a
schema plan applied (same); a sign-in from a new device (an email per ADR 0038 is the right
channel, since a person whose account is taken over is not the one reading their bell); a role
changed (Activity covers it).

### 6. How they are produced

```
the write's transaction {
    … version.Append …
    event.Dispatch(ctx, UserDeactivated{…})     held until commit
}                                               ── rolled back: nothing is notified
Pannier's listener (after the outermost commit, inline)
    rule → candidates → authorizer per user → own action, active, may read
    one INSERT … ON CONFLICT per recipient, in one short transaction of its own
    any error or panic: laravel.Report, return nil
```

- **Pannier's events, not audit rows.** The notifier listens to Laravel Go events Pannier already
  dispatches (`ScheduleFailed`, `UserDeactivated`, `UserReactivated`, later `InviteAccepted`,
  `PasswordReset`, `queue.JobFailed`). Audit events are written by `audit.Record`, which
  dispatches nothing, and reading the audit table on a timer would add latency and a cursor to
  keep. Events also respect `event.Muted(ctx)`, so `pannier:seed` and seeders notify nobody.
- **Registered by the package**, with `app.Listeners(laravel.Listen(…))` in `Register`; package
  listeners run before an application's own.
- **After commit, never in the transaction.** Not `ListenAtDispatch`: its error would fail the
  write, and the owner's rule is that a notification never blocks the original write. Events
  dispatched outside a transaction (`ScheduleFailed`, `JobFailed`) run at once, which is the
  same thing.
- **Inline, not queued.** A queued listener needs a worker, and the reference app runs `sync`; the
  bell must work on a fresh site. The work is a handful of small inserts. The listener returns
  `nil` always and reports its errors, because a held listener's error would stop the work queued
  behind it for the same commit (`events.go`'s note).
- **What can be lost.** A crash between the commit and the insert loses that notification. This
  is accepted: the event itself is a version or an audit row, Home still lists failed schedules,
  and Activity has everything. Webhooks need an outbox for this reason (ADR 0030); notifications
  do not.

### 7. Text and languages

- **Keys in Go, rendered where shown.** Each kind's English lives in `i18n/messages.go` as
  `server.notification.<key>`, with `{name}` parameters and plural forms like the other server
  messages, and `make update-golden` writes it into `admin/src/locales/server.ts`. The admin
  renders an item with `t('server.notification.' + key, params)`; digests (section 9) render the
  same keys in Go with the recipient's language through ADR 0036's catalogues. One table of
  English serves both, and translators translate each sentence once.
- **Parameters are data or keys.** Names, record titles and role labels pass as written (ADR
  0036: they are data). A collection's name is stored and the admin shows its label, translated
  as ADR 0036 section 4a says. The action (publish, unpublish) and the mail reason are keys. A
  schedule's reason is a stored `i18n.Message`. Times are stored as UTC and formatted in the
  reader's locale.
- **What `data` may hold:** IDs, names, titles (cut to 200 characters), role labels, an action, a
  reason as a key and parameters, a count. **Never:** email addresses, IP addresses, link secrets,
  token text, mail server replies, record content beyond the title. A developer-written hook
  message in a schedule reason is kept as written, cut to 300 characters, and always shown as
  text.

### 8. The admin

**The bell.** An icon button in the sidebar's header row, before the collapse button (wide
screens); in the rail, under search; in the narrow `PageHeader`, beside search. It shows a
`Badge` with the unread count, "99+" above 99. Its accessible name says the number in words:
"Notifications, 3 unread" (`t('notifications.bellUnread', {count})`), "Notifications" with none.
The badge itself is `aria-hidden`. The badge uses the neutral inverted tone of the identity (ADR
0022), not danger: a count is not an error. The command palette gets "Notifications" and "Mark
all notifications read".

**The panel.** The bell opens a `Popover` (non-modal dialog, `aria-haspopup="dialog"`,
`aria-expanded`), headed "Notifications", with **Mark all read** and **See all**. It fetches the
newest 20 items when opened and shows three `SkeletonText` rows after a moment, as the admin does
wherever it waits on the network. Each item is one link: an icon per kind (danger tone for
failures, which ADR 0022 allows), the sentence, the actor's `Avatar` or the system mark, the
relative time with the full time in `title` and in the accessible name, and an unread dot with
visually hidden "Unread". Opening an item marks it read and visits its link. **Opening the panel
does not mark anything read**: people open it to glance, and a count that vanishes on a glance
loses the failures they meant to come back to. Escape and a click outside close it and return
focus to the bell. At 320 px the panel takes the width of the screen.

**The page.** `/admin/notifications`, an Inertia page: Unread and All filters in the URL, 50 a
page with a cursor, the same items, **Mark all read**, and **Mark read** per item. The empty state
uses `EmptyState`: "Nothing new. Failed schedules and changes to people you manage appear here."
for Unread, "No notifications yet." for All.

**Keyboard and screen readers (WCAG 2.2 AA).**

- Every part is reached with Tab and works with Enter and Space; the panel's items are a list of
  links in reading order; no keyboard trap (2.1.2); focus is visible on the panel's controls
  (2.4.7, 2.4.11); targets are at least 24 px (2.5.8).
- **Announcing (4.1.3 Status Messages).** One polite live region in the shell says "2 new
  notifications" only when a poll finds the unread count **higher** than the last count announced
  in this tab. Navigation, a count that falls, the first load and opening the panel announce
  nothing. Nothing is assertive: a failed schedule is not worth interrupting a sentence being
  read.
- Unread is not shown by colour alone (1.4.1): a dot, bold text and the hidden word.
- "Mark all read" moves focus to the panel's heading and announces "All marked as read."

**Refreshing: a shared prop, and a small poll.**

- `pannier.notifications` joins the shared props in `Handlers.share`: `{unread}`, the
  permission-filtered count. Every Inertia visit carries it, so the count is fresh on navigation.
  One indexed query (`count(*) … group by subject` for the user's unread rows), then a permission
  check per distinct subject in Go.
- `GET /admin/notifications/summary` returns `{unread, latest}` as JSON. The shell fetches it every
  60 seconds **while the tab is visible** (`document.visibilityState`), at once when the tab
  becomes visible again, and not at all in a hidden tab. It sits in the presence route group's
  throttle, answers 401 to a signed-out session like the heartbeats do, and sends
  `Cache-Control: no-store`.
- Not Inertia's `usePoll`: a partial reload runs the current page's handler, so every open
  editor, table or Home would rebuild its page each minute to refresh one number. Not live props:
  they need Reverb and an Inertia client of 3.11 or later; the admin asks for `^3.8.0`, and a
  self-hosted site should not need a WebSocket server for a bell. Live props stay an option for
  sites that run Reverb (Later).

**Every string through `t()`**, checked by `npm run i18n:check`; English first, the Greek drafts
with the feature, the other catalogues falling back to English until translated (ADR 0036).

**Routes**, all in the signed-in group, all limited to the signed-in user's own rows:

```
GET    /admin/notifications                 the page
GET    /admin/notifications/summary         {unread, latest}
GET    /admin/notifications/recent          the panel's 20, JSON
POST   /admin/notifications/{id}/read       mark one read (404 if not theirs)
POST   /admin/notifications/read-all        mark every visible unread one read
```

### 9. Email digests later, on ADR 0035's mailer

Phase 2 (Milestone 2), opt-in per user on Account: **Never** (default), **Daily** or **Weekly**.

- A scheduled task, `pannier:notifications digest`, finds users whose digest is due and who have
  unread notifications created since their last digest, and dispatches one Pannier mail job per
  user **with IDs only** (the user and the time range), as ADR 0035 section 4 requires of Pannier's
  own email: the job loads the rows, re-checks visibility as the list does, renders the
  `server.notification.*` keys in the recipient's language (their `language`, then
  `AdminLanguage`, then English, ADR 0036), and sends through the `pannier` mailer with Pannier's
  five tries. No body is stored.
- Not Laravel Go's `notification.Queue`: it renders at once and stores the rendered email in
  `laravel.mail.deliver` jobs with three tries, which ADR 0035 keeps for application email only.
- A digest is never sent for `mail.failed` through the connection that failed (ADR 0035 section
  6's rule): those go only through the other connection, or not at all.
- Each email has a link to Account to change the setting. Digest sends are counted under ADR
  0035's sending cap.

### 10. REST, the local API and preferences

- **No REST endpoint and no OpenAPI in Milestone 1.** Notifications belong to a person in the
  admin; tokens are for programs, and a program that wants to know about failed schedules listens
  to `pannier.ScheduleFailed` or, later, a `schedule.failed` webhook (ADR 0030). A token reading
  someone's inbox would be a new kind of access to reason about.
- **No local API in Milestone 1.** An application that wants to put its own items in the bell
  needs a public `pannier.Notify` and kinds it registers with their messages; that is a public API
  under ADR 0017 and gets its own short ADR when asked for (Later), together with
  `pannier.NotificationCreated` for applications that forward items to Slack through Laravel Go's
  notifications.
- **Per-kind muting later**, with digests (phase 2): `pannier_notification_settings (user_id, kind,
  in_admin bool, digest bool)`, defaults in code. Milestone 1 has five kinds of low volume, all
  about things a recipient can fix; a mute switch for them now would mostly hide failures.

### 11. Phase 3a of ADR 0031 on this

Comments, mentions, replies and reviews add kinds to the same table and the same bell:
`review.requested`, `review.changes_requested`, `review.approved`, `comment.mentioned`,
`comment.replied`, `release.failed`, with `subject` the collection and `subject_id` the record,
`group_key` NULL for mentions and review requests (each one matters), and a per-day group for
replies on one thread. "My reviews" stays a list computed from workflow state, as ADR 0031 says,
not a notification. Nothing in this record's table or admin changes for them.

## Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1a | Migration and `pannier_notifications`; `internal/notifications` (rules, recipients through the authorizer, coalescing upsert, list, count, mark read, prune); the listeners in the root package; `ScheduleFailed.SetBy` and `Text`; schedule reasons as `server.schedule.failed.*` and `pannier_schedules.error_text`; the three kinds; `pannier:notifications prune` and its schedule; the bell, panel, page, summary endpoint, polling and live region; `server.notification.*`; docs/notifications.md; ROADMAP and CHANGELOG | A failed schedule notifies its author and, when the author lost `publish`, the users who may publish, never a deactivated user or one without `preview` (SQLite and PostgreSQL); ten failures in one run make one row with count 10 and no `subject_id`; reading it then failing again makes a new row; a write that rolls back notifies nobody; a notifier that panics or errors leaves the deactivation saved; `event.Muted` notifies nobody; the actor is never notified; a renamed role still receives (rules use permissions); an item about a collection the reader lost `preview` on is neither listed nor counted; marking another user's item read is a 404; prune limits; the summary endpoint's 401 after deactivation; Greek text for a schedule refused by a role; Playwright with axe on the bell, panel and page in both themes and at 320 px; the live region speaks on an increase only; `npm run i18n:check` |
| 1b | `invite.accepted`, `password.reset_link_used`, `mail.failed` with the `JobFailed` listener and the `sync` path; reason codes | An accepted invite notifies the inviter, not the invitee; a self-service reset notifies nobody; a permanently failing SMTP fake gives one `mail.failed` per day per `@mail` updater with a growing count, through a worker and on `sync`; a temporary error that later succeeds gives none; the test email gives none; no address or server reply in `data` (golden) |
| 2 | Token kinds with ADR 0031 phase 2; muting; digests | A token expiring in 7 days notifies once; a muted kind is not written; a digest in the recipient's language, with IDs only in the job, skipping items the reader can no longer see |

## Security risks

| Risk | Mitigation |
| --- | --- |
| **Leaking a record the reader can no longer see**, through the list, the panel, the count or a digest | Visibility is checked when listing, counting and building a digest, against the reader's current permissions; hidden items are neither shown nor counted; the link goes through the normal pages, which check again |
| **One user reading or marking another's items** | Every query is scoped by the session's user ID; IDs in routes are checked against it and answer 404, not 403 |
| **Personal data in `data`** | Only IDs, names, titles and keys; no addresses, IPs, secrets, replies or content (golden test); 30 and 90 days of retention; cascade on user delete; included in the redaction of ideas #10 when it is built |
| **A deactivated user's session polling** | The session epoch middleware ends it on the next poll (ADR 0038); deactivated users receive nothing new |
| **A visible tab keeping a session alive** | The poll refreshes the session like presence heartbeats do today; hidden tabs do not poll, so an unattended background tab still idles out after `SESSION_LIFETIME` |
| **Script injection through titles or hook messages** | Rendered as text by React, never HTML; cut to 200 and 300 characters |
| **Open redirect through a stored link** | No stored URLs; the admin builds links from kind and subject |
| **A notifier failure blocking or rolling back a write** | After commit, never `ListenAtDispatch`; errors and panics reported, `nil` returned |
| **Flooding** (a misconfigured schedule run, a mail outage) | Coalescing per kind, subject and day; 200 recipients at most per occurrence; 500 rows per user |
| **Polling as load** | 60 seconds, visible tabs only, one indexed query, throttled per user |

## Alternatives considered

- **Laravel Go's notifications package with a Pannier database channel.** Uses the framework's
  vocabulary, but adds a queued job per recipient that needs a worker, builds text without a
  `ctx`, and still leaves read state, listing, coalescing and permission checks to Pannier
  (section 1).
- **No table: compute the bell from versions and audit events** ("failed schedules since you last
  looked"). No new storage, but read state per person needs a table anyway, and every kind would
  be a different query over large tables on every page.
- **Writing notifications in the write's transaction** (`ListenAtDispatch`). Exactly once, but a
  notifier error would fail a deactivation or a publish, which the owner ruled out.
- **A queued listener.** Survives a crash between commit and insert, but needs a worker the
  reference app does not run, and a site without one would have a silent bell.
- **Reading the audit log on a timer.** One source for everything, but audit does not cover
  schedule failures (they are versions), adds up to a minute's delay, and needs a cursor.
- **Inertia `usePoll` with `only`.** Uses Inertia's own tool, but re-runs the current page's
  handler each minute in every open tab.
- **Live props over broadcasting.** Instant, but needs a Reverb server and a newer Inertia client;
  kept for sites that have both.
- **"Mail not set up" as a notification.** It would be stale once fixed or need a "resolved"
  state; Home's live warning fits a state better.
- **Notifying every administrator of every failure.** Simple, but roles as data mean "administrator"
  is not a fixed thing, and people who cannot act on a failure learn to ignore the bell.

## Consequences

- One new table, `pannier_notifications`, outside "every write is a version", like the audit log
  and presence. One more daily task (03:25).
- One small query on every admin page for the count, and one request a minute per visible admin
  tab.
- `pannier.ScheduleFailed` gains `SetBy` and `Text` (additive). `pannier_schedules` gains
  `error_text`; schedule failure reasons become message keys, so Home's failed list is translated
  too.
- Public names added: the routes of section 8, `pannier:notifications prune` (and `digest` in phase
  2), the audit event `notifications.pruned`, the kind names of section 5 (stable, like event
  names), and the `server.notification.*` and `server.schedule.failed.*` keys.
- ADR 0031's phase 3a builds on this table and bell instead of creating them; its line for
  `pannier_notifications` is refined as in section 2 (note below).
- ADR 0035 section 6's "in the admin" alert becomes `mail.failed`; its phase 3 keeps the email and
  webhook alerts. ADR 0035 phase 2's `JobFailed` listener has the same `sync` limitation this
  record works around, which its phase 2 should note.
- What stays free: everything here, in core, with no service of ours.

## Note to add to ADR 0031 when this is accepted

> **Note, <date>: notifications start in Milestone 1 ([ADR 0042](0042-notifications.md)).**
> `pannier_notifications` and the bell are built in Milestone 1 for system events (failed
> schedules, deactivation and reactivation, accepted invites, reset links used, failed email).
> The table's shape is refined there: the actor is split into `actor_kind`, `actor_id` and
> `actor_name`; `count`, `group_key` and `updated_at` carry coalescing; the text is a
> `server.notification.*` key rendered when shown; links are built by the admin. Phase 3a adds
> its kinds (review requested, changes requested, approved, mentioned, reply, release failed) to
> that table and bell rather than creating them. "Token expiring" is built with token expiry in
> phase 2. Email is a digest through ADR 0035's Pannier mail jobs, not Laravel Go's notifications
> package, for the reasons in ADR 0042 section 1.

## Questions for the owner

1. **Pannier's own `pannier_notifications` table and notifier, rather than Laravel Go's
   notifications package?** Recommended: yes. The package delivers to email, SMS, Slack and
   package channels; it has no database channel, read state or listing, and its `Messages` has no
   `ctx`. Alternative: a Pannier channel on the package, which still leaves most of the work to us
   and needs a worker.
2. **Milestone 1 kinds: failed schedules, deactivation and reactivation (1a), accepted invites,
   reset links used and failed email (1b); token kinds reserved for ADR 0031 phase 2; "mail not
   set up" stays a Home warning?** Recommended: yes. Token expiry does not exist yet, so its kinds
   cannot be built now.
3. **A failed schedule notifies whoever set it, and also everyone who may publish the collection
   when the author can no longer publish it (lost rights, deactivated, deleted)?** Recommended:
   yes; the usual failures are ones the author cannot fix. Alternative: the author only, leaving
   orphaned schedules to Home's list.
4. **Deactivation tells the other people who may manage that user (`@users` `update`, role
   covers); reactivation also tells the user?** Recommended: yes. Alternative: nobody, since
   Activity records both.
5. **Coalesce repeats into one unread item per kind, subject and day, with a count; reading it
   ends the group?** Recommended: yes.
6. **Retention: read items 30 days after reading, unread 90 days, at most 500 per user, fixed in
   code?** Recommended: yes. Alternative: `Config.NotificationRetention`.
7. **Produce notifications inline after commit, from Pannier's events, never inside the write's
   transaction and never queued; a lost notification after a crash is accepted?** Recommended:
   yes; the event itself is always recorded.
8. **Refresh the count as a shared prop on navigation, plus a JSON summary fetched every 60
   seconds while the tab is visible, rather than Inertia's `usePoll` or live props?**
   Recommended: yes. `usePoll` re-runs the page's handler; live props need Reverb and Inertia
   3.11.
9. **Items are marked read when opened or with Mark all read, never by opening the panel?**
   Recommended: yes.
10. **Texts as `server.notification.*` keys rendered when shown, and schedule failure reasons
    turned into keys (with a new `error_text` column), so Home's failed list is translated too?**
    Recommended: yes. It touches `store/schedule.go`, which today builds English sentences.
11. **No REST endpoint, OpenAPI or local API for notifications in Milestone 1; application kinds
    get their own ADR later?** Recommended: yes.
12. **Per-kind muting and email digests (daily or weekly, opt-in) together in Milestone 2?**
    Recommended: yes. Alternative: muting now, which for these kinds mostly hides failures.
13. **Where on the roadmap?** Recommended: Milestone 1, phase 1a now (it depends on nothing
    unbuilt), phase 1b with ADR 0038 phase 1b; phase 2 in Milestone 2 with ADR 0031's token and
    review phases.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above: Pannier's own table and notifier; the
Milestone 1 kinds, with token kinds reserved and "mail not set up" left as a Home warning; a
failed schedule told to whoever set it, and to everyone who may publish the collection when they
no longer can; deactivation told to the others who may manage the user, reactivation also to the
user; coalescing per kind, subject and day; the fixed retention; writing inline after commit; a
shared prop with a 60-second poll; marking read on open or "Mark all read"; schedule failure
reasons as message keys; no REST, OpenAPI or local API in Milestone 1; muting and digests in
Milestone 2. Phase 1a starts now; phase 1b follows ADR 0038 phase 1b.

## Note, 2026-12-09: phase 1b, and what `sync` does with a failed job

Checked in Laravel Go v0.3.0 when phase 1b was built. On the `sync` connection,
`queue/worker.go`'s `runOnce` runs one attempt and, when it fails (for any error, since
there is no retry), calls the job's `Failed` method (`runFailed`) before returning the error
from the dispatch; it emits neither `JobProcessed` nor `JobFailed`. So the record's
"if it does, that one place replaces both" holds **for Pannier's own mail jobs**: the account
notices notify from `Failed`, with a worker and on `sync`. It cannot hold for
`laravel.mail.deliver`, which is Laravel Go's job with no `Failed` method: with a worker, the
`JobFailed` listener notifies; on `sync`, the call sites do, as section 5 says.

One more finding: inside a transaction, `mail.To(…).Queue(…)` returns nil on `sync`, because
the dispatch waits for the commit and `db.Transaction` reports the job's error instead of
returning it. The invitation and reset emails are made inside the link's transaction, so
the admin now renders them there and queues them with `db.AfterCommit`, where the dispatch
runs outside the transaction and its error comes back. `pannier.PasswordReset` gained
`LinkID` (additive), so the notifier can tell who made the link.
