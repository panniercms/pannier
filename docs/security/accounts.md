# Accounts, tokens and sign-in

This page lists the rules that keep users and API tokens within what they were given,
how sign-in is protected against password guessing, and what is recorded about it. Last reviewed: 2026-12-10.
Cryptography (password hashing, token format) is in [cryptography.md](cryptography.md).

## A token never does more than its user

Every API token belongs to a user and has a role of its own. The rule
([ADR 0015](../adr/0015-roles-are-data.md), [ADR 0031](../adr/0031-releases-reviews-and-audit.md))
is that a token may never do more than its user's role allows **now**:

- When a token is made, its role must be covered by the user's role.
- On every API request, Pannier reads the token's user and the roles again. If the
  user's current role no longer covers the token's role (the user was demoted, or their
  role lost a permission), the request is refused with **403** and a message naming
  both roles and telling the owner to create a new token. Nothing is revoked: giving the
  user back their role makes the token work again.
- A token whose user no longer exists is a **401**, like a revoked token. Deleting a user
  deletes their tokens, with a version for each, in the same changeset as the user's.
- Scheduled publishing checks the same rule when a schedule runs: a schedule set with a
  token that now allows more than its user fails with the same message.
- "Covers" includes field rules on every collection the token's role reaches, own grants
  ("read:own") included: a user whose role hides a field cannot make or keep a token whose
  role shows it, even one that reads only its own records.
- What a token writes is its user's for review workflows, for good: a reviewer cannot
  approve their own version by writing it with a token and then revoking the token, and
  one person's approvals through several tokens count once
  ([workflows.md](../workflows.md)).

**Why refuse instead of narrowing.** The alternative is to let the token do only what both
roles allow. That overlap is a role nobody wrote and nobody can read in the admin, so a
script would silently lose permissions with reasons that name a role it does not have.
Refusing is simpler to reason about and says what to do.

**Cost.** The check adds two small queries to each API request with a token: the user by
primary key and the roles table. Permission decisions already read the roles for each
decision ([ADR 0015](../adr/0015-roles-are-data.md)), so changes apply at once on every
server.

## Token expiry, permissions, rotation and limits

ADR 0031's phase 2 gives tokens a lifecycle. What the API answers is in
[docs/api.md](../api.md#token-expiry-permissions-rotation-and-service-accounts).

- **Secrets are never stored.** A token's text (`pannier_1_` and 43 characters from 256
  random bits) is shown once; Pannier keeps its SHA-256 hash, finds the row by it through a
  unique index and compares again in constant time. A rotation keeps the previous hash in
  `previous_hash` until its grace period ends, and nothing else.
- **Expiry** is `expires_at`; the admin offers 30, 90 or 365 days or never, 90 by default,
  and so does `pannier:token` (`--expires`). An expired token is a **401** that says when it
  expired, recorded as `token.expired_used` at most once an hour; a schedule it set fails
  with the same reason. Tokens from before expiry existed keep `expires_at` empty and never
  expire. Owners are notified seven days before and when it has expired; a service
  account's tokens notify the people who may manage it.
- **Permissions (scopes)** narrow a token below its role, in the role matrix's shape. They
  are applied around whatever authorizer the site uses, an application's own included
  (`access.Scoped`), so a scoped token can never do more than its permissions. They never
  widen: a permission the role lacks is refused when the token is made. The three ceilings
  together: the token's role, its permissions, and its user's current role.
- **Rotation** gives a new secret with the same settings and restarts the lifetime. The old
  secret works for the grace period (24 hours unless chosen; at most 7 days; none for an
  expired token). A second rotation ends the first one's old secret at once. Rotations are
  versions that name `secret` as changed, without a value; uses of the old secret are
  marked in `token.used`.
- **Rate limits.** `Config.TokenRateLimit` (default 0, none) and a per-token limit, counted
  per token ID with Laravel Go's throttle.
- **Who may do what in the admin.** You create, rotate and revoke your own tokens on
  Account. Someone who may update users, and whose role covers the owner's, may revoke
  anyone's tokens on Users, and create and rotate a **service account's**; nobody is ever
  shown the secret of another person's token.
- **A new secret needs "Confirm it's you".** Creating or rotating a token, your own on
  Account or a service account's on Users, needs proof of who you are in the last 5
  minutes: your password or a passkey, the same step that guards passkeys and two-step
  sign-in ([Passkeys](#passkeys)); signing in counts. A token outlives the session that
  made it, so someone at a borrowed, unlocked session cannot mint one that keeps working
  after the session is signed out. Without recent proof the admin asks first; the server
  refuses with **403** and `"confirm": true` (a form error named `confirm` for the
  admin's own requests), the same answer as the other guarded changes. Revoking asks for
  nothing: it only removes access. `pannier:token` runs on the server and is not affected.
  Accepted by the owner on 2026-12-11 ([ADR 0038](../adr/0038-accounts.md)).

## Agent tokens

ADR 0039 adds a second **audience** to tokens. An agent token (`audience: agent`) works
only at the MCP endpoint and with `pannier:mcp`; an API token only at `/api/v1`. Each is
refused at the other's door with a 403, so an agent's configuration file, often a plain
JSON file in a home directory, cannot be used to script the REST API, and the reverse.
The audience is checked before the token's use is recorded: a refused token keeps its
last use, and the refusal is `token.used` with outcome `denied` and `reason: audience`.
Agent tokens have the same hash, expiry (30 days by default), rotation and three ceilings
as any token, and always have permissions: by default read, drafts, create and update on
collections and read and upload in the media library, never publish or delete, and never
users, roles, the audit log or mail. Private fields are hidden from them unless the token
names the collection (`private`). See [docs/agents.md](../agents.md). The field rules of
the token's role (read-only and hidden fields, [docs/permissions.md](../permissions.md))
apply to agent and REST tokens alike, on top of private fields. A token acts for its user:
the records it creates are its user's, and own grants ("update:own") reach its user's
records; its scopes can narrow an action to own records, never widen one.

## Service accounts

A service account is a user of kind `service` (`pannier_users.kind`). It has no password
(the column holds no hash) and sign-in refuses it before checking one; it gets no reset
links and no notifications; its email address is optional, and without one Pannier stores a
reserved address under `service.invalid`, a domain that can never receive mail, and shows
none. It is never the administrator Pannier keeps: the last person with full access cannot
be demoted or deleted because a service account has it. Deactivating it stops its tokens,
as for anyone. Create one under **Users → New service account** or with
`pannier:user <email> --service --name "Deploy bot" --role editor`.

## Deleting users, yourself included

A user whose role may delete users (`@users` delete, or a super role) may delete their
own account, from their row on the Users page or from the Account page. The session
ends at once. Pannier is never left without an administrator: the last user with a super
role cannot be deleted (by anyone, themselves included) or lose the role, and the
refusal is a whole sentence. The rule lives in the `accounts` package and runs in the
same transaction as the change. On PostgreSQL it locks every user row (`FOR UPDATE`, in
`id` order, so two requests cannot deadlock) before counting administrators, so two
administrators deleting each other at once take turns and the second is refused. SQLite
holds its one write lock for the whole transaction. The deletion is in the user's
history with the user as the actor.

A user who owns records ([own records](../permissions.md#own-records), ADR 0043) is not
deleted until the dialog says where the records go: to someone else, or to nobody. The
records move in the same transaction as the deletion, with a version per record and one
`records.transferred` audit event; a request without the choice is refused with a 422.

## Deactivating users

An administrator stops someone's access without deleting the history they wrote with
**Deactivate** in the user's menu on Users ([ADR 0038](../adr/0038-accounts.md), section 4),
or `pannier:user ada@example.com --deactivate` on the server. It needs `@users` update and
a role that covers the user's, like any other change to them; nobody deactivates
themselves. In one transaction Pannier sets `deactivated_at`, increments the user's session
epoch and clears their "remember me" token (below), and records a version that changed
`deactivated` (Activity: "Grace Hopper deactivated Ada Lovelace"). At once:

- **Sign-in is refused.** The admin's sign-in is `auth.Validate`, then the check, then
  `auth.Login`, as Laravel Go documents for suspended users. With the right password the
  answer is "This account is deactivated. Ask an administrator to reactivate it.", so only
  someone who knows the password learns it; with a wrong one the answer is the usual one.
  The refusal is `auth.sign_in_failed` with the reason `deactivated`.
- **Every session and remember cookie ends** on its next request, through the epoch check.
- **API tokens stop** with a 401 "This token's user is deactivated.", recorded as
  `token.used` with the outcome `denied`, at most once per token, address and hour. Tokens
  are kept and work again on reactivation, as a token does when its user gets their role
  back.
- **Schedules they set fail** when due: "Ada Lovelace is deactivated, so the schedule they
  set did not run. Set it again." The Deactivate dialog says how many there are first.
- **The local API** refuses a request whose signed-in user is deactivated.

The user's row, name, email address (still unique), role, tokens and the records they own
stay; **Transfer records…** in their menu (or `pannier:user --transfer-records`) hands the
records on, which needs update on every record of each collection. Activity writes
"Ada Lovelace (deactivated)". The Users list has an **Active** and a **Deactivated** filter
with counts; a deactivated user shows when, and by whom. **Reactivate** (or `--reactivate`)
clears `deactivated_at` with a version; it signs nobody in and resets nothing.

**Keep an administrator** counts only active administrators: the last one cannot be
deactivated, deleted or demoted, and deleting or demoting an administrator is refused
when every other one is deactivated. Deactivating locks the user rows the same way as
deleting, so two administrators deactivating each other at once take turns and the
second is refused (tested on PostgreSQL). `pannier:user --reactivate` works from the server
if every administrator is ever locked out another way.

Deactivating also revokes the user's pending password reset links and the invites they
sent (`invite.revoked` by the system, reason `deactivated`). The Deactivate dialog offers
**Tell them by email** when mail is set up, off by default: a short email that says who
deactivated the account, and nothing else.

Applications hear of it through the Laravel Go events `pannier.UserDeactivated` and
`pannier.UserReactivated`, with the user's ID.

## Signing out everywhere

**Account → Sign out everywhere else** ends every other session and "remember me" of the
signed-in user and keeps this browser; it asks for no password, since it only removes
access. **Users → Sign out everywhere** (or `pannier:user ada@example.com --sign-out`) ends
every session of another user. API tokens are left alone: they are for programs, not
devices.

Pannier's sessions are encrypted cookies by default, which the server cannot list or
delete, and Laravel Go's own trigger, a new password hash, needs the password. So each
user has a `session_epoch`. Every sign-in Pannier performs writes the epoch into the
session (`pannier.epoch`). A middleware right after `auth.Session` compares it with the
user Laravel Go has just loaded (no extra query) and, when they differ or the user is
deactivated, invalidates the session and sends the browser to the sign-in page with "You
were signed out. Sign in again." (a request that expects JSON gets a 401). It does not
call `auth.Logout`, which would rotate the remember token and end a fresh sign-in
elsewhere. Signing out everywhere increments the epoch and clears the remember token in
one update, so Laravel Go refuses every older remember cookie; "everywhere else" then
writes the new epoch into the current session. It is the audit event
`auth.signed_out_everywhere`, with `except_current`, not a version.

A session without `pannier.epoch` is stamped with the current epoch and accepted: it was
just restored from a remember cookie (issued after the last sign out everywhere, since
that clears the remember token), or it started before the release that added the epoch.
**The one gap:** a session started before that release and not used between the upgrade
and a sign out everywhere survives it once. It is bounded by `SESSION_LIFETIME` after the
upgrade (120 idle minutes by default).

A password change already ends every other session through Laravel Go's fingerprint of
the password hash, and deleting a user signs them out because their row is gone; neither
bumps the epoch.

## Invites and password reset

Administrators never set or know another person's password ([ADR 0038](../adr/0038-accounts.md),
sections 1 to 3). Users has **Invite someone** instead of a password field, and a user's
menu has **Get a reset link** and, with mail, **Email a reset link**. Someone who forgot
their password uses **Forgot password?** on the sign-in page. `pannier:user --password`
stays for the command line and first installs.

**Pannier's own link table, not Laravel Go's reset broker.** Laravel Go's broker keeps
links in the cache store (the `memory` store loses them on restart and does not share them
between servers), cannot list or revoke a link, cannot make one from a command because it
needs a request, and has no invites. Pannier needs all four, so invites and reset links
live in one table, `pannier_account_links`, with a `purpose` of `invite` or `reset`. This
is the one place Pannier does not use Laravel Go's own account feature. It follows the
broker's choices otherwise: 60 minutes for an emailed reset link, once, a hash at rest,
the same answer for unknown addresses, and a new link replacing the old.

| Link | Works for | Made by |
| --- | --- | --- |
| Invitation | 7 days | Users → Invite someone, Re-send, Get a link to copy; `pannier:user --invite` |
| Reset link, emailed | 60 minutes | Forgot password?; Users → Email a reset link |
| Reset link, to copy | 24 hours | Users → Get a reset link; `pannier:user --reset` |

- **The secret** is 256 random bits from `crypto/rand`, base64url in the path
  (`/admin/invite/{secret}`, `/admin/reset/{secret}`). Only its SHA-256 hash is stored, found
  by a unique index and compared again in constant time: a copy of the database gives
  nobody a working link ([cryptography.md](cryptography.md)).
- **Once.** Setting the password spends the link with one conditional update (`used_at`
  set only when it is unused, not revoked and not expired), in the transaction that creates
  the user or sets the password. Two tabs submitting at once cannot both succeed.
- **One live link per purpose and address.** Re-sending, getting a new link to copy or
  inviting the same address again gives the same row a new hash and deadline, so the older
  link stops at once. Changing a user's email address or password revokes their pending
  reset links, and so does deactivating them.
- **Opening a link changes nothing.** Mail scanners and link previews open links before
  people do, so `GET` only checks the link, keeps its secret in the session and redirects
  to `/admin/invite` or `/admin/reset`, without it, so it stays out of the browser's history
  and any `Referer`. Only the form's `POST` spends it. Link pages send
  `Referrer-Policy: no-referrer` and `Cache-Control: no-store`.
- **Links are built from `APP_URL`** and the admin path, never from the request's `Host`, so
  a forged header cannot point one elsewhere and a command can make one. `pannier:doctor`
  fails in production when `APP_URL` is unset or not `https`.
- **A dead link** (spent, revoked or expired) shows one page: "This link has expired or was
  already used. Ask for a new one." It does not say which.
- **Links never appear** in logs, in audit data or versions, or in a flash after the first
  page. A link made to copy is shown once, like a new API token.
- **Pruning.** `pannier:accounts prune`, daily at 03:20 on one server, deletes links spent,
  revoked or expired more than 30 days ago; the audit log keeps their history.

**Invites.** Inviting needs `@users` create and a role that covers the invited one. The
user is created only when the invitee accepts, with their own name and password, and the
version names the **inviter** as its actor, because giving the role was their decision.
At acceptance Pannier checks again, in the same transaction, that the inviter still
exists, is active and may still give the role, and that the address is still free: an
invite never grants more than its inviter may grant now. If the check fails the page says
"This invitation is no longer valid. Ask for a new one." and nothing is created.
Accepting signs the new user in. Users lists pending invites under **Invited**, expired
ones too, marked so, until they are re-sent, revoked or pruned.

**Password reset.** "Forgot password?" answers the same, with the same status, after the
same lookup, whether or not the address belongs to an account: "If this address belongs
to an account, we've sent a link to it. It works for 60 minutes." A link is made and
emailed only for an active user. The email is queued, so the mail server's time never
shows in the response; what is left between the two paths is a few database writes,
which the queue keeps short. Setting the new password changes the hash, so Laravel Go's
password fingerprint ends every other session and "remember me" cookie of the user, on
any session driver; Pannier then signs the person in and sends "Your password was
changed". API tokens are not touched: the email and the Account page say so.

Nobody makes a reset link for themselves on Users (they use Account or "Forgot
password?"), and nobody gets one while deactivated. An administrator's reset link lets
them set someone's password, so it needs the same covering role as any change to that
user, is audited with the administrator as the actor, and the owner gets "Your password
was changed" when it is used.

**Limits** (Laravel Go's rate limiter, in the cache store like sign-in):

| Count | Limit | Past it |
| --- | --- | --- |
| "Forgot password?" per address, counted whether or not it exists | 1 a minute, 5 an hour | Nothing is sent; the answer is unchanged, so the limit reveals nothing |
| "Forgot password?" per IP address | 10 an hour | 429 with `Retry-After` |
| Invite and reset link pages, open and submit, per IP address | 10 a minute | 429 |
| Invites and reset links an administrator makes | 30 an hour | Refused with how long to wait |

**Without mail** (the default mailer is `log`, or the `pannier` mailer has no working
connection, as in a fresh local install), the sign-in page reads "Forgot your password?
Ask an administrator for a reset link.", and every invite and reset link is shown once to
copy. `pannier:doctor` says "Password reset by email is off".

**Account emails** are written in the recipient's admin language (their own, else
`Config.AdminLanguage`, else English; an invitation in the language chosen on it), with a
plain-text and an HTML part. Invitations and reset links are queued with Laravel Go's
`mail.Queue`, which renders them at once and encrypts the queued email with `APP_KEY`,
because the link's secret is stored only as a hash and must not sit in a plain job; they
get Laravel Go's three tries. "Your password was changed", "Your email address was
changed" (sent to the **old** address, with the new one partly hidden) and "Your account
was deactivated" carry no secret and are Pannier mail jobs with five tries over about 2.5
hours ([docs/mail.md](../mail.md)).

**Backups** copy the link table as it is. A restore brings back links that were live at
the time of the backup; they still expire on time.

## Passkeys

Since ADR 0038's phase 2a people can add passkeys on Account and sign in with them,
from a button on the sign-in page or the email field's autofill; with two passkeys they
may remove their password. How they work, the settings, the rules that keep a way in, and
recovery are in [passkeys.md](passkeys.md). In short:

- Passkeys are checked by `github.com/go-webauthn/webauthn` with attestation `none`, user
  verification required, and the origin and relying party ID (`APP_URL`'s host, or
  `Config.Passkeys`) checked on every answer.
- Adding a passkey or removing the password needs proof of who you are in the last 5
  minutes: your password, a passkey, or having just signed in.
- Nobody is left with fewer than two passkeys and no password; "Forgot password?" and
  reset links still give a password back, so the mailbox remains a way in.
- A deactivated person's passkeys are refused, and a session started with a passkey ends
  with the session epoch like any other.

## Two-step sign-in

Since ADR 0038's phase 2b people can turn on a second step after their password: a code
from an authenticator app, with recovery codes for a lost phone. How it works, the
limits, recovery and what is stored are in [two-step-sign-in.md](two-step-sign-in.md). In
short:

- TOTP (RFC 6238, 6 digits, 30 seconds), checked with Pannier's own code on `crypto/hmac`;
  the secret encrypted with `APP_KEY`, recovery codes stored as SHA-256 hashes.
- After a correct password the session holds only "password checked" for 5 minutes until
  a code, a recovery code or a passkey. A passkey alone never asks for a code; a password
  reset does.
- Each step works once, one step of drift is accepted, and wrong codes are limited to 5
  per person, then one every 30 seconds.
- Setting it up, new recovery codes and turning it off need proof of who you are in the
  last 5 minutes. Administrators whose role covers a person's, and
  `pannier:user --remove-second-factor`, remove it for a lost phone.

## "View as" never acts as anyone

A full-access administrator may open the admin as another user to see what they see
([permissions.md](../permissions.md#view-as), ADR 0043). It is a read-only view, not a
sign-in as them:

- Every admin request that could change anything is refused while viewing, whatever the
  person's role allows. Only signing out, stopping, and three requests that work something
  out for the editor and save nothing (the search preview, a page's path, where publishing
  moves pages) go through. A test sends every other admin route and expects the refusal.
- The person's own account page (tokens, passkeys, sign-ins), their notifications and
  exports are not shown. Password hashes, token values and webhook secrets are never shown
  to anyone; new secrets appear only after a write, and writes are refused.
- The session's checks (signed out everywhere, deactivated) and its language stay the
  administrator's. Losing full access, or the person being deleted, ends the view on the
  next request.
- Only roles with full access may use it, and not on oneself. Each start is the audit event
  `access.simulated`, with the administrator as the actor and the person as the subject.
- Whatever a request records while viewing (such as `submission.listed` and
  `submission.viewed`), it records with the administrator as the actor and `viewing_as`
  (the person's name) and `viewing_as_id` in its data, never as the person, who did
  nothing. The audit log does this for every event, so no page can forget it.
- The API and the agents' endpoint are not affected: they never read the admin's session.

## Sign-in is throttled

The admin's sign-in counts attempts with Laravel Go's rate limiter. Each attempt is taken
from both counts **before** the password is checked, atomically, so a burst of parallel
requests gets no more tries than the limit:

| Count | Limit |
| --- | --- |
| Per email address and IP address | 5 attempts, then one more try every 12 seconds; cleared by a successful sign-in |
| Per IP address, any email | 20 attempts, then one more try every 3 seconds; successful ones count too |
| Per email address, from any IP address | 10 attempts in 15 minutes, then one more try every 90 seconds; cleared by a successful sign-in |

Past a limit, sign-in answers **429 Too Many Requests** with `Retry-After` and the
message "Too many failed sign-in attempts. Try again in N seconds." The admin shows it
under the email field and keeps what was typed. A successful sign-in clears the count for
that email and address, not the address's own count, so knowing one password does not
reset the limit for guessing others. While throttled, even the right password waits.

**Per email address, from anywhere** (accepted by the owner on 2026-12-11). The first two
counts leave a slow guess spread over many addresses limited only per address. The third
counts every attempt at one email address, whichever address it comes from, so such a
guess gets 10 tries in 15 minutes, then one every 90 seconds. It is keyed by the email
address as typed (trimmed, in lower case), **whether or not an account has it**, is taken
before the password is checked, and answers with the same 429 and message as the
others, so it tells nobody which addresses have accounts. A right password clears it (and
so does a right password for an account with two-step sign-in, before the code). It is
taken last, so an address the per-address count already refuses does not spend the email
address's tries. The cost: anyone who keeps guessing at one person's address keeps that
person's password sign-in waiting too, since they share the count. That person can still
sign in with a passkey (which has no email address to count), or with "Forgot password?"
or a reset link from an administrator, which sign in without the password form. Each
lockout is recorded once as a throttled `auth.sign_in_failed`. The limits are fixed in the
code, as the other two are.

The first-run setup link (`/admin/setup/{token}`) is limited to 10 requests a minute per
IP address. Its token is 256 random bits, so this is defence in depth. Invite and reset
links have the same limit, and "Forgot password?" its own (below). Passkey
sign-ins count towards the per-address limit, taken before the answer is checked; there is no address to count per account
([passkeys.md](passkeys.md)). Wrong codes after a correct password have their own limit
per person ([two-step-sign-in.md](two-step-sign-in.md)).

**Where the counts live.** The rate limiter uses the application's default cache store
(`CACHE_STORE`). The `memory` store is enough for one process; with several servers, use
the `database` or `redis` store so they share the counts. The `discard` store throttles
nothing. The guest limit of the API ([docs/api.md](../api.md#rate-limit)) uses the same
store.

The client IP address is what Laravel Go's trusted proxies report. Behind a proxy that is
not trusted, every request seems to come from the proxy, so the per-address limit would
apply to everyone at once: configure trusted proxies.

## Where sessions are kept

The admin signs in with Laravel Go sessions. `SESSION_DRIVER` chooses where they are kept:

| Driver | Where | Use it for |
| --- | --- | --- |
| `cookie` | An encrypted cookie (`APP_KEY`), nothing on the server | The default of the reference app and the Docker image. Signing out ends the session in that browser; a copied cookie stays valid until it expires (`SESSION_LIFETIME`, 120 idle minutes by default) or until the user is signed out everywhere (above). |
| `database` | A table in the database, on SQLite and PostgreSQL | Several servers, and signing out that ends a session everywhere it was copied to. Each row records the user, IP address and browser. |
| `memory` | The process's memory, lost on restart | Tests, and nothing else. |

Laravel Go also has `file` and `redis` drivers; Pannier does not test them.

**The sessions table.** Pannier creates the `database` driver's table in its own
migrations, for every install whichever driver it uses, so switching to `database` needs
only `SESSION_DRIVER=database` and a restart. The table is named by `SESSION_TABLE`
(`sessions` by default) when the migration runs; set it before the first `migrate`, or
rename the table yourself when you change it later. It is created on the default
connection; an application that sets `SESSION_CONNECTION` creates the table on that
connection itself. Do not create it with Laravel Go's `session.CreateTable`: its
`user_id` is an integer, and Pannier's user IDs are UUIDs, so signing in fails on
PostgreSQL. If an application already did, Pannier's migration changes that column to
text and leaves the rest alone.

**The cache tables.** Rate limits, sign-in lockouts, invite and reset link limits, agent
limits and the redirects' reload token are kept in the cache store (`CACHE_STORE`).
Pannier's own migrations create the `database` store's two tables for every install, as for
the sessions table: `DB_CACHE_TABLE` (`cache`) for values and `DB_CACHE_LOCK_TABLE`
(`cache_locks`) for locks, with the columns of Laravel Go's `cache.CreateTables`. Switching
to `CACHE_STORE=database` needs only a restart. The names are read when the migration
runs, and a table that already exists is left alone. They are made on the default
connection; with `DB_CACHE_CONNECTION` or `DB_CACHE_LOCK_CONNECTION`, create them on that
database with `cache.CreateTables`. `pannier:doctor` writes, reads and locks a key in the
store and fails when it cannot, since every rate-limited request would fail with it.

## Sign-ins and token use are recorded

Every sign-in, failed sign-in, sign-out and sign-out everywhere is an audit event, with the IP address and
browser ([docs/audit.md](../audit.md)). A failed sign-in names the user when the email
belongs to one; when it belongs to nobody the typed address is **not stored**, because
people type passwords into the email field. A throttled sign-in is one event per lockout.

An API token records `last_used_ip` beside `last_used_at`, and a `token.used` event at
most once per token, per IP address, per hour. Each user sees their own recent sign-ins,
and where each of their tokens was last used, on their Account page. Seeing other users'
sign-ins needs `read` on **Audit log** (`@audit`).

Refused changes to users and roles in the admin (someone trying to give themselves a
bigger role, for example) are recorded as `access.denied`.

`Config.AuditIPs` (`full`, `truncated` or `off`) decides how much of each address is
kept. The address is the one the trusted proxies report, as for throttling;
`pannier:doctor` warns when every recent event has the same private address.
