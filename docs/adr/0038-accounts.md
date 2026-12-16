# 38. Accounts

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on sessions and tokens ([ADR 0010](0010-auth-and-roles.md)),
roles as data ([ADR 0015](0015-roles-are-data.md)), cryptography
([ADR 0014](0014-cryptography.md), [docs/security/cryptography.md](../security/cryptography.md)),
the audit log ([ADR 0031](0031-releases-reviews-and-audit.md)), mail
([ADR 0035](0035-mail-settings-and-delivery.md)) and admin languages
([ADR 0036](0036-admin-languages.md)). Takes the "disabled users" item out of ADR 0031's phase 2
and moves it to Milestone 1 as deactivation. Answers ADR 0031's "a second sign-in factor (TOTP,
passkeys) is a gap too, but separate from this record". From gap 2 of the
comparison with Tenon (another CMS) ("account basics").

## Context

A client site cannot go live without "Forgot password?" and a way to add an editor without
passing a password around. When someone leaves, an administrator needs to stop their access
without deleting the history they wrote, and anyone who left a session open on a shared
computer needs to end it from elsewhere. Pannier has none of these today. The roadmap puts them
at the end of Milestone 1, and brings ADR 0035's phase 1 (mail) forward with them, because
invites and resets need mail. Passkeys follow in Milestone 2.

### What exists today

Found in the code on 2026-12-09:

- **Users** are rows of `pannier_users` (`internal/accounts`): `id` (UUIDv7), `name`, `email`
  (unique), `role`, `password` (bcrypt through Laravel Go's `hash`), `remember_token`,
  timestamps. `accounts.User` implements Laravel Go's `auth.Authenticatable`; its
  `AuthIdentifier` is the ID. `CreateUser`, `UpdateUser` and `DeleteUser` append a version; a
  password change is listed as a changed field without its value and clears the remember token.
  ADR 0036 adds a nullable `language` column (accepted, not built yet).
- **Roles limited to locales** (ADR 0029) are a property of the role (`pannier_roles.locales`),
  not of the user. A user gets locales by getting a role.
- **Who may change whom.** Changing users needs `@users` and a role that **covers** the target
  user's role and the role being given (`covers` and `within` in `internal/adminui/people.go`):
  "The Editor role allows more than yours, so you cannot give it, change it or change its
  users." Refusals are recorded as `access.denied`.
- **Keep an administrator.** `keepAnAdministrator` refuses to delete or demote the last user
  with a super role, locking every user row (`FOR UPDATE`, in `id` order) on PostgreSQL before
  counting (docs/security/accounts.md).
- **Adding a user** today means an administrator types or generates a password on Users and
  passes it on (`users.generate`, `users.passwordGenerated`), or runs
  `pannier:user ada@example.com`, which prints a generated password once. An administrator can
  also set another user's password on Users.
- **Sign-in** (`internal/adminui/adminui.go`) calls `auth.Attempt` with "Remember me", throttled
  per email and IP address (5 failures, then one try every 12 seconds) and per IP address
  (20 failures), counted in the cache store. `Login.tsx` already sets `autocomplete="username"`
  and `current-password` and does not block paste.
- **The setup link** (`internal/adminui/setup.go`): 256 random bits from `crypto/rand`, kept in
  memory, valid 30 minutes, used once, compared with `subtle.ConstantTimeCompare`, printed to
  the server's output when the login page is opened with no users; its routes are limited to 10
  requests a minute per IP address. `db:seed` in a local environment creates
  `admin@example.com` with a random password printed once.
- **Tokens** (`internal/accounts/tokens.go`) store a SHA-256 hash, are looked up by it and
  compared again in constant time, and are checked against their user's current role on every
  request: a token whose user is gone is a 401.
- **Sessions.** The reference app and the Docker image set `SESSION_DRIVER=cookie`: the session
  lives in an encrypted cookie and the server keeps nothing. Signing out (`auth.Logout`) ends
  this session and rotates the remember token.
- **Audit events** (`audit/audit.go`): `auth.signed_in`, `auth.sign_in_failed` (with a reason;
  the typed address is not stored for an unknown account), `auth.signed_out`, `token.used`,
  `access.denied` and others. Each user sees their own recent sign-ins on Account.
- **Mail.** Pannier sends none yet. ADR 0035 (accepted) adds the `pannier` mailer, SMTP and Resend
  set up in the admin, a test email and Pannier's mail jobs.

### What Laravel Go v0.3.0 gives

Read in `go.laravel.com@v0.3.0` (`auth/passwords.go`, `auth/guard.go`, `auth/users.go`,
`session/`, `users.go`, `package.go`, `docs/passwords.md`, `docs/authentication.md`,
`docs/session.md`, `docs/urls.md`) on 2026-12-09:

- **A password reset broker.** `auth.SendResetLink` and `SendResetLinkWith` keep an HMAC
  (with `APP_KEY`) of the token and the email in the **cache store**, never the token; a link
  lives 60 minutes (fixed), a second request within a minute is ignored, a new link replaces the
  old one, and nothing is sent for an unknown email. `auth.ResetPassword` spends the token with
  a compare-and-swap, so it works once. The link is built from the request (`urls.Route`) and
  carries the email in its query string. There is no way to list or revoke pending links, and
  the broker needs a `*web.Request`, so a command cannot make a link.
- **Changing a password signs out every other session.** Laravel Go keeps a signed fingerprint
  of the password hash in each session and remember cookie and checks it on every request, so a
  new hash ends every other session on any session driver, "even when you store it another way,
  like from a command". `auth.UpdatePassword` keeps the current device signed in.
- **Signing out other devices without a new password** is not offered. The documented way is
  to confirm the current password and call `auth.UpdatePassword` with it (a new bcrypt salt
  gives a new fingerprint). An administrator signing someone else out has no password to use.
- **`Session.DestroyOtherSessions`** deletes the user's other sessions only for stores that
  implement `session.UserSessions` (the `database` driver; not `cookie`).
- **Suspended users.** The documented way to keep suspended accounts out is an `auth.Users`
  implementation registered in `laravel.Options.Users`, or a check after `auth.Validate`
  before `auth.Login`. `Options.Users` is an application option: a package's `Registrar` has no
  way to register one.
- **Signed URLs** (`urls.SignedRoute`, `TemporarySignedRoute`) prove a link was not altered and
  can expire, but hold no state: they cannot be used once, revoked, or replaced by a newer link.
- **Queued mail** is encrypted with `APP_KEY` (ADR 0035). The password guide says to keep reset
  links out of logs and unencrypted storage, and to queue them with `mail.To(…).Queue(…)` rather
  than in a plain job.

### What others do

Tenon from a comparison with Tenon (another CMS) (read 2026-12-09); the others from
memory, not re-checked on 2026-12-09. Ideas only.

- **Tenon.** Invites, password reset, deactivation, sign out everywhere, passkeys, magic links
  and email codes. Without mail it shows the link to copy. Mail is sent inside the request.
- **Payload.** Any collection can have auth: `forgotPassword` emails a token (one hour by
  default), `verify` confirms an email, `maxLoginAttempts` with `lockTime` locks an account after
  failures, and sessions kept on the user let it end them. No built-in invites, deactivation or
  second factor; plugins add them.
- **Strapi.** Admin users are invited: the admin enters an email and roles and gets a
  registration link to share, which Strapi does not email itself. Each admin user has an
  **Active** switch. "Forgot password" needs an email provider. Single sign-on is in the paid
  edition.
- **WordPress.** "Add New User" can email a link to set a password; "Lost your password?" emails a
  key valid for a day, and says when no account matches. Each user's sessions are tokens in user
  meta, so Profile has "Log Out Everywhere Else", and an administrator can log another user out
  everywhere. No deactivation or second factor in core; plugins (Two Factor) add TOTP and
  security keys.
- **Umbraco.** Backoffice users are invited by email when SMTP is set up (otherwise created with
  a password), can be **disabled** and re-enabled, and are locked after a number of failed
  sign-ins. Password reset needs SMTP. Two-factor providers (TOTP) are added in code.

What they share: an invite link instead of a typed password, a reset link by email, and a way to
switch a person off without deleting them. Pannier can do all of this free, audit every step,
work without mail, and avoid the account lockout that lets anyone lock out a known editor.

## Decision

Pannier adds **account links** (one table for invite and reset links), **invites**, **password
reset**, **deactivation** and **signing out everywhere** in Milestone 1, with ADR 0035's mail.
Passkeys and TOTP follow in Milestone 2. Everything is in core and free.

| Phase | What | Cost |
| --- | --- | --- |
| 1a | ADR 0035 phase 1, as costed there: the SMTP transport, the `pannier` mailer, the Mail tool, the test email | M, about 2 weeks |
| 1b | `pannier_account_links`; invites with the Users list of pending invites, re-send and revoke; "Forgot password?" by email; reset links made by an administrator or `pannier:user --reset`; the account emails; audit events | M, about 1–2 weeks |
| 1c | Deactivation and reactivation; signing out everywhere (yourself, or a user by an administrator); the `session_epoch` check; Users filters; `pannier:user --deactivate`, `--reactivate`, `--sign-out` | S, 3–5 days |
| 2a | Passkeys: sign-in, registering and removing them on Account, removing the password with two passkeys | M, about 1–2 weeks |
| 2b | TOTP as a second factor with recovery codes | S–M, about 1 week |

Phases 1a to 1c are Milestone 1; 2a and 2b are Milestone 2. Costs follow `docs/ideas.md`
(S = days, M = 1–2 weeks, L = more) and include SQLite and PostgreSQL tests, the admin, every
string through `t()`, docs/security/accounts.md and the reference app.

### 1. Account links

Invites and password resets are the same thing underneath: a secret link, sent or shown once,
that lets one person set a password once before a deadline. Pannier keeps both in one table,
`pannier_account_links` (section 9), with a `purpose` of `invite` or `reset`.

- **The secret** is 256 random bits from `crypto/rand`, written base64url (43 characters) in the
  path: `/admin/invite/{secret}` and `/admin/reset/{secret}`. Only its SHA-256 hash is stored, as
  for API tokens; the row is found by the hash through a unique index and compared again with
  `subtle.ConstantTimeCompare`. A database copy gives nobody a working link.
- **Lifetimes**, fixed in code like the setup link's: an invite 7 days; a reset link sent by
  email 60 minutes (Laravel Go's broker uses the same); a reset link made by an administrator or
  the command, to be passed on by hand, 24 hours.
- **Once.** Setting the password spends the link with one conditional update
  (`… SET used_at = now WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL AND
  expires_at > now`), in the same transaction as the password write; zero rows changed means
  the link was spent, revoked or expired, and the write is rolled back. Two tabs submitting at
  once cannot both succeed.
- **One live link per purpose and address.** Re-sending, or making a new link to copy, replaces
  the row's hash and expiry, so the older link stops working at once. Revoking sets
  `revoked_at`. Changing a user's email or password revokes their pending reset links.
- **Opening a link changes nothing.** Mail scanners and link previews open links before people
  do, so `GET` only checks the link and shows the form. On a valid link, Pannier puts the secret
  in the session and redirects to `/admin/invite` or `/admin/reset` without it, so it stays out of
  the browser's history and any `Referer`. Link pages send `Referrer-Policy: no-referrer` and
  `Cache-Control: no-store`.
- **Links are built from `APP_URL`** and the admin path, never from the request's `Host`, so a
  command can make one and a forged header cannot point one elsewhere. `pannier:doctor` fails in
  production when `APP_URL` is unset or not `https`.
- **A spent, revoked or expired link** shows one page: "This link has expired or was already
  used. Ask for a new one." with a link to "Forgot password?" when mail is set up. It does not
  say which of the three it was.
- **Pruning.** Rows spent, revoked or expired more than 30 days ago are deleted by
  `pannier:accounts prune`, daily at 03:20 on one server, beside the audit prune. The audit log
  keeps the history.

**Why not Laravel Go's reset broker.** It is the documented path, and Pannier follows its
choices (60 minutes, once, a hash at rest, the same answer for unknown addresses, a new link
replacing the old). But it keeps links in the cache store (`memory` loses them on restart and
does not share them between servers), cannot list or revoke a link, cannot make a link from a
command (it needs a request), and has no invites. Pannier needs all four, and one table serves
both purposes. This is the one place Pannier does not use Laravel Go's own account feature, and
docs/security/accounts.md says why.

**Why not signed URLs.** They cannot be used once or revoked, and a re-sent invite would leave the
first one working.

### 2. Invites

**Who.** Anyone with `@users` `create` whose role covers the invited role, as for creating a user
today. Refusals are `access.denied`.

**The form**, on Users (**Invite**): email, role (only roles the inviter covers), language
(ADR 0036's "Automatic" by default), and an optional name the invitee can change. The role's
content locales, if it is limited to some, are shown under the role as a reminder; locales are
not chosen per person, because they belong to the role (ADR 0029). An address that already
belongs to a user is refused: "Ada Lovelace already has this address." For a deactivated user it
says "Reactivate them instead." with a link.

**Delivery.**

- **Mail set up** (section 6): the invite is emailed, and the flash says "Invitation sent to
  ada@example.com. It works for 7 days."
- **Mail not set up**: nothing is sent, and the link is shown once to copy, with the same
  "shown only once" treatment as a new API token (`pannier.token` flash, a **Copy** button):
  "Send this link to Ada yourself. It works once, for 7 days. Anyone with the link can create
  this account."
- Either way, **Get a link to copy** on a pending invite issues a new link and shows it once,
  for an inviter who would rather send it themselves. The emailed one then stops working.

**Accepting.** The page shows the site's name, who invited them and the role: "Grace Hopper
invited you to Example as an Editor." The invitee enters their name and a password (12
characters at least, as everywhere), then:

1. In one transaction: spend the link; check again that the inviter still exists, is active,
   and that their role still covers the invited role (the rule tokens follow: an invite never
   grants more than its inviter may grant **now**); check the address is still free; create the
   user with `accounts.CreateUser`, whose version names **the inviter** as the actor, because the
   decision to give the role was theirs; the version's changeset carries the invite's ID.
2. Record `invite.accepted` with the new user as the actor.
3. Sign the new user in and land on the home page: "Welcome to Example."

If the inviter's check fails, the page says "This invitation is no longer valid. Ask for a new
one." and nothing is created.

**Pending invites on Users.** The list gets a status filter in the URL: **Active** (the default),
**Invited** and **Deactivated** (section 4), each with a count. An invited row shows the address,
role, who invited them, when, when the link expires, and **Re-send** (mail set up), **Get a link
to copy** and **Revoke**. Expired invites stay listed, marked "Expired", until revoked, re-sent or
pruned, so an inviter can see why someone never arrived.

**Replacing passwords typed by administrators.** The Users form stops offering "Set a password"
and "Generate a password" for new and existing users: an administrator never knows another
person's password. A new user is invited; an existing user who forgot their password gets a reset
link (section 3). `pannier:user` keeps `--password` and the generated password for the command line
and first installs (question 4).

### 3. Password reset

**"Forgot password?"** appears under the password field on the sign-in page only when mail is set
up. Without mail it reads "Forgot your password? Ask an administrator for a reset link." and links
nowhere.

**The request** (`/admin/forgot-password`). The person enters an email address. Pannier always answers the same, after the
same lookup, with the same status code: "If this address belongs to an account, we've sent a link
to it. It works for 60 minutes." It then:

- sends a reset email when the address belongs to an **active** user and the per-address limit
  allows it; otherwise sends nothing, silently;
- records `password.reset_requested` only when the address belongs to a user (the typed address is
  never stored for an unknown account, as for failed sign-ins);
- queues the email, so the mail server's time never shows in the response. The difference left
  between the two paths is one database write; if measurement shows it, the whole step moves
  into a job.

**Limits** (Laravel Go's rate limiter, in the cache store like sign-in):

| Count | Limit | Past it |
| --- | --- | --- |
| Per address, counted whether or not it exists | 1 a minute, 5 an hour | Nothing is sent; the answer is unchanged, so the limit reveals nothing |
| Per IP address | 10 an hour | 429 with `Retry-After` and "Too many requests. Try again in N minutes." |
| Link pages (open and submit), per IP address | 10 a minute, as the setup link | 429 |

**Setting the new password.** The page shows the address as text (and in a hidden
`autocomplete="username"` field, so a password manager saves the new password for the right
account) and a new password field. On submit, in one transaction: spend the link, set the
password through `accounts.UpdateUser` (a version with `changed: ["password"]`, actor the user),
and revoke the user's other pending reset links. Laravel Go's fingerprint then ends every other
session and remember cookie of that user on any session driver. Pannier signs the person in
(question 11), records `password.reset`, and sends "Your password was changed" (section 6).

**API tokens are not touched** by a reset. The "password changed" email and the Account page say
so and link to the tokens, because a person who resets after a compromise may want to revoke them.

**Without mail, or for someone who cannot reach their mailbox.**

- **On Users**, **Get a reset link** on a user's row, for anyone with `@users` `update` whose role
  covers the user's role, never for yourself (use Account or "Forgot password?"). The link is
  shown once to copy, works for 24 hours, and is recorded as `password.reset_link_created` with the
  administrator as actor. With mail set up the same menu also offers **Email a reset link**.
- **On the command line**, `pannier:user ada@example.com --reset` prints a 24-hour link built from
  `APP_URL`, recorded with the command's origin (operating-system user and host, ADR 0031).

A reset link for a deactivated user is never made: the address gets nothing, and Users does not
offer it.

### 4. Deactivating users

**Deactivate** and **Reactivate** sit in a user's menu on Users, for anyone with `@users` `update`
whose role covers the user's role. Nobody can deactivate themselves: they would lock themselves
out with no way back but an administrator, and deleting their own account already exists.

Deactivating, in one transaction:

1. **Keep an administrator.** The last **active** user with a super role cannot be deactivated,
   with `keepAnAdministrator`'s locks and messages. That function changes to count only active
   super users, so deleting or demoting an administrator is also refused when every other
   administrator is deactivated.
2. Set `deactivated_at`, bump `session_epoch` and clear `remember_token` (section 5), and append a
   version on the user with `changed: ["deactivated"]`; the snapshot gains `"deactivated": true`.
   Activity reads "Grace Hopper deactivated Ada Lovelace".
3. Revoke the user's pending reset links, and the invites they sent that are still pending, each
   recorded as `invite.revoked`.

**What it does, at once:**

- **Sign-in is refused.** Pannier's sign-in moves from `auth.Attempt` to Laravel Go's documented
  pattern for suspended users: `auth.Validate`, then a check, then `auth.Login`. With the right
  password, the answer is "This account is deactivated. Ask an administrator to reactivate it."
  (only someone who knows the password learns that), recorded as `auth.sign_in_failed` with the
  reason `deactivated`. With a wrong password the answer is the usual one.
- **Every session ends** on its next request, through the check of section 5, which also refuses
  any session of a user with `deactivated_at` set. Presence ends with the next heartbeat.
- **Tokens stop.** `FindToken` and `FindPrincipal` treat a deactivated user like a missing one:
  401 "This token's user is deactivated.", recorded as `token.used` with the outcome `denied`,
  coalesced per token, address and hour like other token use. Tokens are kept, and work again on
  reactivation, as a token works again when its user gets back their role (question 6).
- **Schedules they set** fail when due, with the reason "Ada Lovelace is deactivated, so the
  schedule they set did not run. Set it again." (ADR 0024's failure path). The Deactivate dialog
  lists them first: "Ada has 2 scheduled changes. They will not run unless someone sets them
  again."
- **The local API** (ADR 0030) refuses a principal built from a deactivated user with a
  `store.DeniedError` that says so.

**What it keeps:** the user row, their name on every version, record, comment and audit event,
their email address (still unique), their role, and their tokens. Activity shows
"Ada Lovelace (deactivated)".

**Reactivating** clears `deactivated_at` (a version with `changed: ["deactivated"]`). It does not
sign them in or reset anything: they sign in with their old password, or are sent a reset link.

**On Users**, the **Deactivated** filter lists them with when and by whom. The Deactivate dialog
names what happens, and offers **Tell Ada by email** (off by default; section 6).

### 5. Signing out everywhere

**Two buttons.**

- **Account → Sign out everywhere else**, for every signed-in user: ends every other session and
  "remember me" cookie of theirs; this one stays signed in. No password is asked: it only removes
  access, and a person who suspects a stolen session should not need anything to do it.
- **Users → Sign out everywhere**, on a user's menu, for anyone with `@users` `update` whose role
  covers the user's role: ends every session of that user.

**How: a `session_epoch` on the user, checked on every request.** Pannier's sessions are cookies by
default, so the server cannot find or delete them (`DestroyOtherSessions` needs the `database`
driver), and Laravel Go's own trigger, a new password hash, needs the password. Instead:

- `pannier_users.session_epoch`, an integer, 0 by default.
- Every sign-in Pannier performs (password, setup link, invite, reset; passkeys later) puts
  `pannier.epoch` with the user's current epoch into the session, after `auth.Login`.
- A middleware right after `auth.Session[accounts.User]` compares it with the user that Laravel Go
  has just loaded (no extra query: the row is already read). When they differ, or the user is
  deactivated, it calls `Session.Invalidate()` and sends the browser to the sign-in page with
  "You were signed out. Sign in again." It does not call `auth.Logout`, which would rotate the
  remember token again and end a fresh sign-in on another device.
- **Signing out everywhere** increments `session_epoch` and clears `remember_token` in one update.
  Clearing the remember token makes Laravel Go refuse every old "remember me" cookie. For
  "everywhere else", Pannier then writes the new epoch into the current session, so this device
  stays; its "remember me" is asked for again at the next sign-in.
- **A session without `pannier.epoch`** gets the current epoch written into it. Such a session is
  either one that Laravel Go has just restored from a "remember me" cookie (which, since the
  remember token was cleared, must have been issued after the last bump), or one started before
  the release that adds the column. The second kind is the one gap: a session started before the
  upgrade and not used between the upgrade and a sign-out everywhere survives it once. It is
  bounded by `SESSION_LIFETIME` after the upgrade (120 minutes idle by default), and the release
  notes say so.
- The same middleware runs on every route group that reads Pannier's signed-in user: the admin
  today, and the site's edit bar of ADR 0032 when it is built.

**What else ends sessions.** A password change or reset already ends every other session through
Laravel Go's fingerprint; Pannier does not also bump the epoch for it. Deactivation bumps it
(section 4). Deleting a user removes the row, so Laravel Go signs them out already.

**Tokens are left alone.** API tokens are for programs, not devices; signing out of a laptop
should not break a deploy script. Account says under the button "Your API tokens keep working.
Revoke them below if you need to." Revoking all of a user's tokens at once can come with ADR 0031's
token work if asked for.

**Audit.** `auth.signed_out_everywhere`, with the actor, the user as subject and `"except_current":
true` for the Account button. It is an audit event, not a version: the epoch is not something
anyone reads "as it was", and it is not in the user's snapshot.

### 6. Emails

All go through ADR 0035's mailer and Laravel Go's mail layout, from the site's sender, in the
recipient's language (their `language`, else `AdminLanguage`, else English, ADR 0036; for an
invite, the language chosen on the invite). Each is a Pannier mailable with a view under the
`pannier` namespace, which an application can override with `vendor:publish` like any package
view.

| Email | When | Contains |
| --- | --- | --- |
| **Invitation** | An invite is created or re-sent, with mail set up | Who invited them, the site, the role, the link, "works for 7 days", "If you weren't expecting this, ignore it." |
| **Reset your password** | "Forgot password?", or **Email a reset link** on Users | The link, "works for 60 minutes", "If you didn't ask, ignore this; your password has not changed." |
| **Your password was changed** | Any password change: Account, reset, `pannier:user` | When, from which IP address and browser (as `Config.AuditIPs` allows), "API tokens still work", and "If this wasn't you, reset your password and tell an administrator." with the reset link page |
| **Your email address was changed** | Account's email change, sent to the **old** address | The new address partly hidden (`a***@example.org`), when, and the same advice |
| **Your account was deactivated** | Deactivation, only when **Tell … by email** was ticked | Who to contact; nothing else |

The last two are additions to the brief's list: an email change is the usual first step of an
account takeover, and only the old address can warn the owner.

**How they are queued.** Emails that carry a link (invitation, reset) are queued with
`mail.To(…).Queue(…)`, which renders them at once and encrypts the queued email with `APP_KEY`, as
Laravel Go's password guide says to do. This is an exception to ADR 0035's section 4 ("Pannier's
own emails are sent by Pannier jobs that load what they need", five tries over 2.5 hours): the link's
secret is stored only as a hash, so a job cannot rebuild it, and the secret must not sit in a plain
job. They get Laravel Go's three tries over about 70 seconds, which is enough for a link that lives
60 minutes; an inviter can re-send. The other three emails carry no secret and use Pannier's own
mail jobs with IDs and ADR 0035's retries.

**"Mail set up"** means: the default mailer is not `log`, and when it is `pannier`, a connection
exists and its secret can be read (ADR 0035 section 4). In a local environment with no connection,
Pannier treats mail as not set up and shows links to copy, which is easier than finding them in the
log. Before ADR 0035's email log (its phase 2), a pending invite shows "Emailed at 14:02"; after,
it shows the log's status and the error of a failed send.

### 7. Passkeys and a second factor (Milestone 2)

The shape is decided now; the code waits for Milestone 2 and the owner's choice of library.

**Passkeys sit beside passwords.**

- **Registering**, on Account (**Add a passkey**), after the person has proved who they are in the
  last 5 minutes (their password, or an existing passkey). They name it ("MacBook"); Pannier
  suggests a name from the authenticator's AAGUID where a known list has one.
- **Options:** discoverable credentials (`residentKey: required`), user verification required (a
  PIN or biometric), attestation `none` (no device vetting, so no FIDO metadata service and no
  JWT parsing at sign-in), algorithms ES256, EdDSA and RS256. The relying party ID is the host of
  `APP_URL`, with `Config.Passkeys.RPID` for an admin served from another host.
- **Signing in:** a **Sign in with a passkey** button on the sign-in page, and passkeys offered in
  the email field's autofill (`autocomplete="username webauthn"`, conditional mediation), so no
  address needs typing. The challenge is kept in the session for 5 minutes and used once. A passkey
  with user verification is two factors on its own (something you have and something you know or
  are), so it needs nothing more.
- **Signature counters** are checked when non-zero; a counter that goes backwards is refused and
  audited. Synced passkeys report 0, which is accepted.
- **Removing the password** is allowed when the user has **two or more passkeys**, and removing a
  passkey is refused when it would leave a user with no password and fewer than two. One lost
  phone must not lock anyone out. WebAuthn's backup flag could tell a synced passkey from a
  device-bound one, but it is reported by the authenticator and sync can be turned off later; "two"
  is a rule a person can understand (question 13).
- **Recovery.** A user without a password can still use "Forgot password?" or an administrator's
  reset link, which sets a password again. That makes the mailbox as strong as the account; the
  docs say so. An administrator can also remove a user's passkeys (lost device), with the same
  "covers" rule.
- **Storage:** `pannier_passkeys` (section 9), versioned like tokens: created and deleted, with the
  name, AAGUID and dates in the snapshot, never the public key.
- **Audit:** sign-ins are `auth.signed_in` with `"method": "passkey"`; failures
  `auth.sign_in_failed` with a reason; adding and removing are versions.
- **Cryptography.** Verifying passkey signatures is public-key cryptography, which
  docs/security/cryptography.md (rule 4) says needs an ADR: this is it. Pannier verifies signatures
  made with keys the user's device holds; it owns no private keys. Authenticators offer no
  post-quantum algorithm today, so the rule's "prefer a hybrid or post-quantum scheme" cannot apply
  yet; the inventory gets a passkeys row in phase 2a.

**Candidate libraries** (a new dependency, so the owner chooses; read on GitHub on 2026-12-09):

| Library | Licence | State | Size and dependencies |
| --- | --- | --- | --- |
| **`github.com/go-webauthn/webauthn` v0.18.2** (2026-09-19) | BSD-3-Clause | Maintained: v0.18.0 to v0.18.2 between August and September 2026, commits weekly, 30 contributors, about 1,400 stars; the successor of `duo-labs/webauthn`; Gitea depends on v0.18.2 | About 2 MB of Go source with test data. Pulls `fxamacker/cbor/v2` (MIT), `go-webauthn/x` (BSD-3-Clause), `golang-jwt/jwt/v5` (MIT, for the metadata service), `google/go-tpm` (Apache-2.0, TPM attestation), `go-viper/mapstructure/v2` (MIT), `tinylib/msgp` (MIT) and `google/uuid` (already used). The binary growth is measured when phase 2a is built |
| `github.com/egregors/passkey` v2 | MIT | Maintained, small (40 stars) | A wrapper over go-webauthn with its own session handling; adds a layer Pannier does not need |
| Pannier's own verifier on `github.com/fxamacker/cbor/v2` v2.10.0 (2026-10-28) | MIT (CBOR) | CBOR is well maintained (about 1,100 stars, used widely) | About 800 lines Pannier would own: client data, authenticator data, COSE keys, ES256, EdDSA and RS256 with the standard library, attestation `none` only. Fewest dependencies; Pannier owns a security-critical parser |
| `duo-labs/webauthn`, `koesie10/webauthn`, `fxamacker/webauthn` | BSD-3, MIT, Apache-2.0 | Archived (2022, 2020) or untouched since 2020 | Not candidates |

Recommended: `go-webauthn/webauthn`, the maintained library most Go projects use, with
attestation `none` so the metadata and TPM code is never reached. Second choice: Pannier's own
verifier on `fxamacker/cbor`.

**TOTP comes with passkeys, after them, in phase 2b.** Not before: passkeys resist phishing, store
no shared secret and are a second factor by themselves, and platforms are moving people to them.
Not never: some editors work on shared office computers or browsers without passkey support, many
use password managers that keep TOTP codes, and Tenon has none.

- **Enrolment** on Account: a QR code and the secret as text, then one code to confirm. The QR
  code needs an encoder: `github.com/boombuler/barcode` (MIT, maintained, about 1,600 stars) or
  `rsc.io/qr` (BSD-3-Clause, no dependencies, unchanged since 2022), chosen when 2b is built. The
  TOTP code itself is RFC 6238 on `crypto/hmac`, about 60 lines, with no dependency
  (`github.com/pquerna/otp`, Apache-2.0, is the alternative).
- **The secret** must be read back to check codes, so it is **encrypted with `APP_KEY`**
  (`crypt.EncryptString`), like ADR 0035's mail secrets, re-encrypted by `pannier:reencrypt`, and
  never in a snapshot. A backup restored under another key loses it, and the user is asked to set
  TOTP up again after signing in with a recovery code or a passkey.
- **Codes:** 6 digits, 30 seconds, one step either side, each step used once (the last used step is
  stored), 5 wrong codes per user then one try every 30 seconds.
- **Recovery codes:** 10 codes of 80 random bits (16 characters in groups of four), shown once,
  stored as SHA-256, each usable once; generating new ones replaces the old.
- **Sign-in with a second factor:** after a correct password, Pannier holds "password checked for
  user X" in the session for 5 minutes (`auth.Validate`, not `auth.Login`), asks for a code, a
  recovery code or a passkey, then signs in. A password reset does not skip the second factor.
- **An administrator** can remove a user's second factor (covers rule, audited). Requiring a second
  factor for some roles is Later.

### 8. Security and accessibility

**WCAG 2.2.**

- **3.3.8 Accessible Authentication (Minimum).** No cognitive function test at any step: no
  CAPTCHA, no puzzles, no security questions, no "type the characters you see". Every field takes
  paste and password-manager filling; nothing blocks either. Fields carry `autocomplete`:
  `username` (with `webauthn` in phase 2), `current-password`, `new-password` on invite, reset and
  Account, `one-time-code` on TOTP and recovery codes, and `email` on the invite form and "Forgot
  password?". A person who cannot transcribe a TOTP code from a phone has a password manager that
  fills it, or a passkey.
- **3.3.7 Redundant Entry.** The reset and invite pages show the address instead of asking for it.
  New-password fields have **Show password**; the setup page keeps its confirmation field.
- Errors are text under the field, named by `aria-describedby`, as `Field` and `describedBy` in
  `ui.tsx` already do on the sign-in page. The "shown once" link has a **Copy** button and a visible
  status message when copied.

**No security questions, ever.** Their answers are guessable or public, and they are a cognitive
test.

**No account lockout.** Throttling per address and IP address slows guessing without letting a
stranger lock a known editor out by failing on purpose.

**Secrets at rest.**

| Secret | Stored as |
| --- | --- |
| Invite and reset links | SHA-256 of 256 random bits; compared in constant time |
| Recovery codes (2b) | SHA-256 of 80 random bits |
| TOTP secret (2b) | Encrypted with `APP_KEY` (it must be read) |
| Passkey public keys (2a) | As they are; not secret |
| `session_epoch` | An integer; not secret |

Every new use goes into the inventory in docs/security/cryptography.md in the same commit
(rule 6).

**Other rules.** No REST endpoints for any of this: account management stays in the admin and
the commands. Invites and reset links made by an administrator are limited to 30 an hour per
administrator, so a stolen session cannot use Pannier to mail strangers in bulk; ADR 0035's
site-wide cap (phase 2) also applies. The invite and reset pages run the same throttle as the
setup link. Links never appear in logs, flashes after the first page, or audit data.

### 9. Storage

Created by Pannier's migrations.

```
pannier_users                                       versioned (existing)
  + deactivated_at   timestamp, nullable           in the snapshot as "deactivated": true|false
  + session_epoch    integer, not null, default 0  not in the snapshot
  (password becomes nullable in phase 2a, for users with two passkeys and no password)

pannier_account_links                               not versioned; audited
  id             UUIDv7, primary key
  purpose        string(10): invite | reset
  hash           string(64), unique: SHA-256 of the secret, hex
  email          string, lower case: the invited address, or the user's address when made
  user_id        nullable UUID → pannier_users, cascade on delete (reset)
  role           nullable string(20) (invite)
  name           nullable string (invite, a suggestion)
  language       nullable string(35) (invite, ADR 0036)
  created_by_kind, created_by_id, created_by_name   as on versions; "self" for "Forgot password?"
  delivery       string(10): mail | shown
  expires_at     timestamp
  used_at, revoked_at   nullable timestamps
  created_at, updated_at
  index (purpose, email), (expires_at), (user_id)

pannier_passkeys (phase 2a)                         versioned like tokens
  id, user_id (cascade), name, credential_id (bytes, unique), public_key (COSE bytes),
  sign_count, aaguid, transports (JSON), backup_eligible, backup_state,
  created_at, last_used_at, last_used_ip

pannier_user_factors (phase 2b)                     changes are versions on the user, without values
  user_id (primary key, cascade), totp_secret (encrypted), totp_last_step,
  confirmed_at, recovery_codes (JSON of SHA-256 hashes, each with used_at)
```

**Why links are not versioned.** A link lives hours or days and holds a hash nobody reads later;
ADR 0031's rule puts events that are not changes to a versioned subject in the audit log, and a
version per link would keep personal data (an invited address) in a table that is never pruned.
What a link **does** is versioned: the user it creates or the password it sets. It joins
`pannier_audit`, `pannier_submissions` (ADR 0034) and the mail log (ADR 0035) as tables that are not
versioned, for the same reason.

**Backups** (ADR 0027) copy the tables as they are. A restore brings back links that were live at
the time of the backup; they still expire on time, and the restore notes say pending invites and
reset links from the archive may work again until they do.

### 10. Audit events

Added to `audit/audit.go`, shown on Activity with `activity.*` messages and in the API and
export. None ever holds a link, a code or a password.

| Event | Actor | Subject | Data |
| --- | --- | --- | --- |
| `invite.sent` | the inviter | the link | role, delivery (`mail` or `shown`) |
| `invite.resent` | the inviter or another administrator | the link | delivery |
| `invite.revoked` | whoever revoked it, or the system with a deactivation | the link | reason |
| `invite.accepted` | the new user | the user | link ID, inviter |
| `invite.refused` | none | the link, when known | reason: `expired`, `used`, `revoked`, `inviter` (once per link per hour) |
| `password.reset_requested` | none (the address's user as subject) | the user | only for addresses that belong to a user |
| `password.reset_link_created` | the administrator, or the command | the user | delivery |
| `password.reset` | the user | the user | |
| `password.reset_refused` | none | the link, when known | reason, once per link per hour |
| `auth.signed_out_everywhere` | the user or an administrator | the user | `except_current` |
| `auth.sign_in_failed` | (existing) | | new reason `deactivated`; in phase 2, `passkey`, `second_factor` |
| `accounts.links_pruned` | the system | | count |

Deactivation, reactivation, created users, password changes, passkeys and second factors are
**versions**, not audit events, because they change a versioned subject (ADR 0031). Activity
merges both, so a security review reads one timeline.

**Events for applications.** Laravel Go events with IDs only, like ADR 0035's:
`pannier.UserInvited{LinkID}`, `pannier.InviteAccepted{UserID, LinkID}`,
`pannier.UserDeactivated{UserID}`, `pannier.UserReactivated{UserID}` and
`pannier.PasswordReset{UserID}`, so an application can sync a directory or a CRM.

### 11. Command line

`pannier:user` keeps creating users and gains:

| Command | Does |
| --- | --- |
| `pannier:user ada@example.com --invite --role editor` | Creates an invite and prints its link (or emails it with `--mail` when mail is set up) |
| `pannier:user ada@example.com --reset` | Prints a 24-hour reset link |
| `pannier:user ada@example.com --deactivate` / `--reactivate` | As on Users, with `keepAnAdministrator` |
| `pannier:user ada@example.com --sign-out` | Signs the user out everywhere |
| `pannier:accounts prune` | Deletes old links (also scheduled daily) |

Each runs as the system with the command's origin, so Activity shows who ran it from which machine
(ADR 0031). `pannier:doctor` warns when mail is not set up ("Password reset by email is off"), when
`APP_URL` is unset or not `https` in production, and, in phase 2a, when the passkey relying party
ID does not match `APP_URL`'s host.

### 12. What we deliberately don't do

- **Magic-link-only or email-code-only sign-in** (Tenon has both). It makes the mailbox the only
  factor, makes mail a hard dependency of signing in (a failing SMTP server locks everyone out),
  makes every sign-in wait for delivery, and link scanners spend links. Reset links give the same
  recovery without making it the front door.
- **Security questions**, **CAPTCHAs** on sign-in and **account lockout**: section 8.
- **SMS codes.** SIM swaps, a paid provider and phone numbers to keep; TOTP and passkeys cover it.
- **Forced password expiry and composition rules.** Current guidance (NIST SP 800-63B, from memory)
  advises against both; Pannier keeps its 12-character minimum and lets password managers do the
  rest.
- **A breached-password check against an online service.** It would send part of a password hash
  to a third party, and Pannier sends nothing to services by default. An application can add one in
  a `BeforeWrite`-style hook on users later if asked.
- **Single sign-on (OIDC, SAML)** is not part of this record. It is free in Pannier when it comes,
  with its own ADR.
- **A list of signed-in devices** needs sessions Pannier can see, which the cookie driver does not
  allow; Account's recent sign-ins (ADR 0031) cover most of the need.

### 13. Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1a | ADR 0035 phase 1 | As in ADR 0035 |
| 1b | `pannier_account_links` and its migration; invite, accept, re-send, copy, revoke; "Forgot password?", the reset page, links made on Users and by `--reset`; the Invited filter; removing typed passwords from Users; the emails and their views; the audit events; the link pages' headers and redirects; `pannier:accounts prune` and its schedule; `pannier:doctor` checks; docs/security/accounts.md, cryptography.md | Same answer and status for known, unknown and deactivated addresses; per-address limit silent and per-IP limit a 429; a link works once under two concurrent submits (SQLite and PostgreSQL); re-send kills the old link; expiry; `GET` never spends; the secret absent from the URL after the redirect, from logs, flashes after the first, audit data and versions (golden); the inviter's role re-checked at acceptance; an inviter cannot invite above their role; links built from `APP_URL` whatever the `Host`; emails in the recipient's language; `npm run i18n:check` |
| 1c | `deactivated_at`, `session_epoch`; the middleware; deactivate, reactivate, sign out everywhere on Users and Account; `keepAnAdministrator` counting active users only; tokens, schedules and the local API refusing deactivated users; the Deactivated filter; the remaining `pannier:user` flags | A second browser signed out on its next request after "everywhere else" while the first stays; a remember cookie refused after a bump and accepted when issued after it; a deactivated user's session, remember cookie and token refused at once; their token working again after reactivation; the last active administrator kept, including two administrators deactivating each other at once on PostgreSQL; a session without the stamp accepted and stamped |
| 2a | `pannier_passkeys`; registration and sign-in; autofill; removing passwords with two passkeys; administrators removing passkeys; the library chosen by the owner | Go tests with recorded authenticator responses; a virtual authenticator in browser tests (Chrome's WebAuthn emulation, once ADR 0037 phase 2 brings Playwright to CI); counters; wrong origin and RP ID refused; a challenge used twice refused |
| 2b | `pannier_user_factors`; TOTP enrolment and sign-in; recovery codes; the second step after a password | RFC 6238's test vectors; a code reused in the same step refused; drift of one step accepted, two refused; a reset not skipping the factor; an unreadable secret after a key change |
| Later | Requiring a second factor per role (built: note of 2026-12-11); revoking all of a user's tokens at once; single sign-on (own ADR); a device list if Pannier ever tracks sessions | — |

## Security risks

| Risk | Mitigation |
| --- | --- |
| **Account enumeration** through "Forgot password?" | One answer, one status, the same lookup either way, mail queued; the per-address limit is silent; the per-IP limit does not depend on the address; unknown addresses are not stored |
| **A stolen or leaked link** (mailbox, shared screen, logs) | Hashed at rest, short-lived, used once, replaced by re-sending, revoked on email or password change; moved out of the URL on first use; `no-referrer`; never logged; the "password changed" email warns the owner |
| **Link scanners spending links** | `GET` never spends; only the form's `POST` does |
| **Host header injection** into emailed links | Links built from `APP_URL` only |
| **An administrator taking over another account** with a reset link | Only for users whose role theirs covers; never their own; audited with the actor; the user gets "Your password was changed" |
| **A deactivated person keeping access** | Sessions, remember cookies and tokens refused on the next request; schedules fail with a reason; invites they sent revoked |
| **Locking everyone out** | The last active administrator cannot be deactivated, deleted or demoted; `pannier:user --reactivate` and `--reset` work from the server |
| **Stale sessions after sign-out everywhere** | The epoch check on every request; remember tokens cleared; the one gap (sessions from before the upgrade, bounded by `SESSION_LIFETIME`) documented |
| **Mass mail through invites** from a stolen admin session | 30 invites or links an hour per administrator; ADR 0035's site-wide cap; every invite audited |
| **Passkey phishing or replay** (2a) | Origin and RP ID checked by the library; challenges used once and expire; counters checked when non-zero |
| **TOTP secrets leaking** (2b) | Encrypted with `APP_KEY`, never in snapshots or props, used steps not accepted twice |

## Alternatives considered

- **Laravel Go's reset broker for resets, and something else for invites.** Less code for resets,
  and the documented path. Rejected for section 1's four reasons: links in the cache store, no
  listing or revoking, no links from a command, no invites; two mechanisms where one does.
- **Signed URLs** for both. Stateless, so neither single use nor revocation.
- **Invited users as pending rows in `pannier_users`**, with no password. They would appear in every
  count and check (administrators, roles in use, sign-in), need a "has no password yet" state
  everywhere, and be versioned before they exist as people. A link row is simpler, and the user is
  created when someone actually accepts.
- **Deactivation by deleting tokens and sessions**, without a column. Not reversible, and tokens are
  shared with programs that should come back with the person.
- **Signing out everywhere with `DestroyOtherSessions`.** Works only with the `database` driver
  (Pannier defaults to `cookie`), only for the current user's own request, and, as read in the code,
  Laravel Go's `session.CreateTable` makes `user_id` a `BIGINT`, which a UUIDv7 user ID does not fit
  on PostgreSQL.
- **Putting the epoch in `AuthIdentifier`** (`id~3`) with an `auth.Users` that checks it, so Laravel
  Go refuses stale sessions and remember cookies itself. Closes the upgrade gap, but changes what
  every Laravel Go feature sees as the user's ID, and needs `laravel.Options.Users`, which a package
  cannot register: every application would have to add it, and one that forgot would silently lose
  deactivation.
- **Rehashing the password** to change the fingerprint, as Laravel Go documents for "log out other
  devices". Needs the plain password, so an administrator cannot do it for someone else.
- **Account lockout** after failed attempts (Payload, Umbraco). Lets anyone lock out a known editor.
- **TOTP before passkeys.** Easier to build, but weaker, needs a stored secret and a QR dependency,
  and would be the one second factor for a whole milestone.

## Consequences

- Public names added: the routes `/admin/invite/{secret}`, `/admin/reset/{secret}`,
  `/admin/forgot-password`; the audit event names of section 10; the Laravel Go events
  `pannier.UserInvited`, `InviteAccepted`, `UserDeactivated`, `UserReactivated`, `PasswordReset`;
  `pannier:user --invite|--reset|--deactivate|--reactivate|--sign-out` and `pannier:accounts prune`;
  the tables and columns of section 9; in phase 2, `Config.Passkeys`.
- Pannier's sign-in changes from `auth.Attempt` to `auth.Validate` then `auth.Login`, which Laravel Go
  documents for suspended users.
- Pannier does not use Laravel Go's password reset broker. If Laravel Go adds listing, revoking and
  command-line links later, this can be revisited.
- The Users form no longer sets or generates passwords for other people. Sites without mail use
  links to copy. `pannier:user --password` stays.
- `keepAnAdministrator` counts only active administrators.
- A deactivated user's schedules fail when due instead of running.
- Account emails with links use Laravel Go's queued mail and its three tries, an exception to ADR
  0035 section 4, recorded here.
- ADR 0031's phase 2 loses "disabled users", taken here as deactivation in Milestone 1; ADR 0031
  gets a dated note when this is accepted. docs/security/accounts.md loses "There is no way to
  disable a user yet" and "Pannier has no password-reset links".
- Milestone 2 adds one dependency for passkeys (the owner's choice) and perhaps one for QR codes,
  each pinned to a release at least two weeks old with the reason recorded.
- What stays free: everything here, in core, with no service of ours.

## Questions for the owner

1. **One Pannier table, `pannier_account_links`, for invite and reset links, instead of Laravel Go's
   reset broker or signed URLs?** Recommended: yes. Laravel Go's broker keeps links in the cache,
   cannot list, revoke or make links from a command, and has no invites. Alternative: the broker for
   emailed resets, the table for invites and copied links.
2. **Invites create the user only when accepted; the version names the inviter as actor; acceptance
   re-checks that the inviter is active and still covers the role?** Recommended: yes. Alternative:
   a pending user row.
3. **Lifetimes: invite 7 days, emailed reset 60 minutes, copied reset link 24 hours, fixed in code?**
   Recommended: yes. Alternative: settings in `pannier.Config`.
4. **The Users form stops setting and generating passwords for other people; invites and reset links
   replace it; `pannier:user --password` stays?** Recommended: yes; an administrator never knows
   another person's password. Alternative: keep "Set a password" behind a disclosure.
5. **Without mail, no "Forgot password?" link, but "Ask an administrator for a reset link", and
   links shown once to copy everywhere else?** Recommended: yes.
6. **A deactivated user's tokens are refused but kept, and work again on reactivation; their
   schedules fail with a reason; their pending invites are revoked?** Recommended: yes, matching how
   a token stops and comes back with its user's role. Alternative: revoke their tokens on
   deactivation.
7. **Sign out everywhere through `session_epoch`, checked by Pannier's middleware on every request,
   with the remember token cleared; API tokens left alone?** Recommended: yes. It works with the
   default cookie sessions; the one gap is sessions from before the upgrade, bounded by
   `SESSION_LIFETIME`. Alternatives: the epoch in `AuthIdentifier` with an application-registered
   `auth.Users` (closes the gap, but each application must register it); database sessions only.
8. **"Sign out everywhere else" on Account without asking for the password?** Recommended: yes; it
   only removes access.
9. **Emails: invitation, reset, password changed and email changed (to the old address) always;
   "account deactivated" only when the administrator ticks the box, off by default?** Recommended:
   yes. The email-changed notice is an addition to the brief.
10. **Emails that carry a link go through Laravel Go's encrypted queued mail with its three tries,
    an exception to ADR 0035's Pannier jobs with five tries?** Recommended: yes; the secret is stored
    only as a hash, and a 60-minute link gains nothing from retries over 2.5 hours.
11. **Sign the person in after a reset or an accepted invite, rather than sending them to the
    sign-in page?** Recommended: yes, one step fewer; once a second factor exists (2b), it is still
    asked for.
12. **Passkeys with `github.com/go-webauthn/webauthn` v0.18.2 (BSD-3-Clause)?** A new dependency, so
    your call. Recommended: yes, with attestation `none`. Alternatives: Pannier's own verifier on
    `fxamacker/cbor/v2` (MIT; about 800 lines Pannier owns); `egregors/passkey` (MIT; a wrapper we do
    not need).
13. **Passkeys discoverable, with user verification required and attestation `none`; a user may
    remove their password only with two passkeys?** Recommended: yes. Alternative: allow one synced
    passkey, using the backup flag the authenticator reports.
14. **TOTP with recovery codes in Milestone 2, after passkeys, its secret encrypted with `APP_KEY`,
    RFC 6238 in Pannier's own code, and a QR encoder (`boombuler/barcode`, MIT, or `rsc.io/qr`,
    BSD-3-Clause) chosen when it is built?** Recommended: yes. Alternatives: TOTP before passkeys;
    or never, keeping passkeys as the only second factor and no stored shared secrets.
15. **Where on the roadmap?** Recommended: Milestone 1, phase 1b and 1c right after ADR 0035's phase
    1 (1a); Milestone 2, phase 2a and 2b where the roadmap already lists passkeys.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above. In particular: passkeys use
`github.com/go-webauthn/webauthn` v0.18.2, taken when phase 2a starts (re-checked then against the
two-week rule); administrators no longer set or generate passwords for other people in Users, and
invite or send a reset link instead, while `pannier:user --password` stays on the command line;
Pannier keeps its own link table rather than Laravel Go's password reset; and the phases are mail
(1a, ADR 0035 phase 1), invites and reset (1b), deactivation and signing out everywhere (1c) in
Milestone 1, then passkeys (2a) and TOTP (2b) in Milestone 2.

The owner also asked that the two Laravel Go findings in "Context" be documented and fixed: the
`sessions` table's integer `user_id` (Pannier ships its own sessions table with a text `user_id`,
recorded in a dated note on [ADR 0001](0001-laravel-go-at-the-edges.md)), and the missing way to
end another person's sessions (the `session_epoch` of section 5, built in phase 1c).

## Note, 2026-12-09: Pannier's own sessions table

Pannier now creates the `database` driver's sessions table itself, with a text `user_id` (see the
note of this date on [ADR 0001](0001-laravel-go-at-the-edges.md)). So the `BIGINT` reason against
signing out everywhere with `DestroyOtherSessions` (under "Alternatives considered") no longer
holds. The other reasons still do: the default `cookie` driver keeps no rows to delete, and it
works only for the current user's own request. The session epoch stays the design.

## Note, 2026-12-09: Playwright is in CI

Playwright now runs in CI (`make test-e2e`, [docs/accessibility.md](../accessibility.md)), ahead of
ADR 0037 phase 2, so phase 2a's browser tests with Chrome's virtual authenticator can use it
directly.

## Note, 2026-12-10: phase 2a as built

Phase 2a (passkeys) is built as section 7 decides, on `github.com/go-webauthn/webauthn`
v0.18.2. What was decided while building, for the owner to review:

- **The library.** v0.18.2 (2026-09-19) was still the newest release on 2026-12-10, so the
  two-week rule holds and nothing newer was weighed. It adds `fxamacker/cbor/v2` v2.9.4,
  `go-webauthn/x` v0.3.1, `golang-jwt/jwt/v5` v5.3.1, `google/go-tpm` v0.9.8,
  `go-viper/mapstructure/v2` v2.5.0, `tinylib/msgp` v1.6.4, `philhofer/fwd` v1.2.0 and
  `x448/float16` v0.8.4, all indirect; no existing dependency moved. With attestation
  `none` the metadata, JWT and TPM code is linked but never reached.
- **Binary growth**, the reference app built as `make build` does (`CGO_ENABLED=0
  -trimpath`, darwin/arm64, Go 1.27.4): 73,542,690 → 77,231,890 bytes, **+3.7 MB (+5.0%)**;
  stripped (`-ldflags="-s -w"`) 50,943,602 → 53,672,098, **+2.7 MB (+5.4%)**. The new
  packages' code symbols come to about 700 KB (go-webauthn 224 KB, cbor 133 KB, msgp 97 KB,
  go-webauthn/x 85 KB, go-tpm 75 KB, mapstructure 49 KB, jwt 32 KB, Pannier's own passkey
  code about 50 KB); the rest is type data, tables and debug information.
- **No password is an empty hash, not a NULL column.** Section 9 said the `password` column
  would become nullable. A service account already stores an empty hash, which no password
  matches and Laravel Go's `auth.Validate` refuses, so a person who removes their password
  gets the same, and `pannier_users` is not changed (on SQLite a nullability change rebuilds
  the table that tokens, links and passkeys reference). `User.HasPassword` reads it. The
  user's snapshot gains `"password": false` only while a person has none.
- **`Config.Passkeys.Origins`** beside `RPID`. An admin served from another host than
  `APP_URL`'s needs the origin it is served from checked, not only a parent domain as the
  relying party ID; both default to `APP_URL`. A relying party ID must be every origin's host
  or a parent domain of it, and an IP address turns passkeys off (WebAuthn refuses one), so
  the admin's browser tests moved from `127.0.0.1` to `localhost`.
- **Challenges used once, also with cookie sessions.** The challenge is removed from the
  session when it is answered, and also claimed in the cache store for its 5 minutes: with
  the default `cookie` session driver the browser holds the session, and a saved cookie
  would otherwise bring a used challenge back.
- **"Proved who you are in the last 5 minutes"**: a sign-in of any kind (password, passkey,
  setup link, invite, reset), or Account's **Confirm it's you** dialog with the password or
  a passkey (5 wrong tries a minute per person). It is asked before adding a passkey and
  removing the password, and, for someone without a password, before changing their address
  or setting a password (in place of the current password).
- **Names after adding.** The authenticator's AAGUID is only known once it answers, so
  Pannier stores the passkey under the suggested name (a short list of well-known AAGUIDs:
  iCloud Keychain, Google Password Manager, Windows Hello, 1Password, Bitwarden and others,
  else "Passkey" in the person's language) and then opens **Name this passkey**. Renaming is
  a version too, so passkeys have created, updated and deleted versions (Activity:
  `passkey.added`, `passkey.renamed`, `passkey.removed`).
- **The two-passkey rule binds administrators too.** An administrator cannot take someone
  without a password below two passkeys; the message says to send a reset link first. To
  stop a stolen device at once they deactivate the person. The alternative, letting
  administrators remove any passkey and relying on recovery, is open if the owner prefers it.
- **Removing a passkey asks nothing more** than the confirm dialog, like "Sign out
  everywhere else": it only removes a way in, and the rule keeps a way in.
- **Audit.** A refused passkey is `auth.sign_in_failed` with the reason `passkey` and
  `"passkey": "invalid" | "unknown" | "expired" | "counter"`; a counter that did not go up is
  recorded with the outcome `denied`. Failed passkey sign-ins count towards the
  per-address sign-in limit; there is no address to count per account.
- **Emails and notifications.** ADR 0042 lists no passkey notification kinds (a sign-in
  from a new device was left to email), so none was added. Removing the password sends the
  existing "Your password was changed" email. No email for a new passkey was added.
- **Found and fixed while building.** Changing your password on Account signed out the
  browser it was changed in, because Laravel Go's fingerprint of the new hash no longer
  matched; Pannier now signs that browser in again, as `auth.UpdatePassword` does. Needed
  here so that someone without a password who sets one again stays signed in.
- **Tests.** Go tests answer ceremonies with `internal/passkeytest`, a software
  authenticator that builds and signs the answers in code (ES256 and EdDSA; origin,
  relying party, type, user verification, counters, synced passkeys, a challenge used twice
  with cookie sessions, a challenge after 5 minutes). Browser tests use Chromium's virtual
  authenticator over the DevTools protocol: adding, renaming, removing, signing in with the
  button and from the autofill, the password rule, an administrator removing a passkey, and
  axe on each. Chromium's virtual authenticator answers an autofill request at once, which
  is how the autofill test signs in; the button test turns autofill off in the page.

The owner accepted these decisions on 2026-12-10, including that the "no password means
at least two passkeys" rule binds administrators too (6).

## Note, 2026-12-10: records follow their owner (ADR 0043)

[ADR 0043](0043-field-and-record-permissions.md) (phase 2) gives every record an owner, a
user, separate from who created it, so a role can be given update, delete, publish, read
or read drafts for the records its user owns only. That reaches the lifecycle of section 4:

- **Deactivating keeps ownership.** A deactivated user's records stay theirs, so
  reactivating restores everything, as for their tokens.
- **Transfer records…** joins a user's menu on Users, for whoever may change the user (a
  role that covers theirs, as for deactivating). It gives every record they own to someone
  else, or to nobody, in one changeset with a version per record (`changed: ["_owner"]`)
  and one audit event, `records.transferred`. Records of a collection the actor may not
  update all of stay, and the message counts them.
- **Deleting a user asks first**, in the same dialog, on Users and on Account: give their
  records to someone, or leave them without an owner (reachable then only by roles that
  reach every record). A user who owns records is never deleted without that choice.
- `pannier:user <email> --transfer-records <email|nobody>` does the same from scripts.

A token acts for its user, so the records it makes are its user's, and they follow the
user through all of the above.

## Note, 2026-12-10: phase 2b as built

Phase 2b (TOTP with recovery codes) is built as section 7 decides: RFC 6238 on
`crypto/hmac` in Pannier's own code (`internal/accounts/totp.go`, tested with the RFC's
vectors), the secret encrypted with `APP_KEY` and covered by `pannier:reencrypt`, 6 digits,
30 seconds, one step either side, each step used once, 5 wrong codes per person then one
every 30 seconds, and 10 recovery codes of 80 bits stored as SHA-256. Guides:
[docs/security/two-step-sign-in.md](../security/two-step-sign-in.md). What was decided
while building, for the owner to review:

1. **No QR dependency: Pannier's own encoder.** Section 7 named `boombuler/barcode` or
   `rsc.io/qr` "chosen when 2b is built". Neither was added. `internal/qrcode` (about 430
   lines with comments) encodes byte mode at level M, versions 1 to 20, which is all an otpauth URI
   needs. It was checked module by module against `rsc.io/qr` v0.2.0 (BSD-3-Clause,
   2018) for all eight masks and 98 lengths across versions 1 to 20 (784 codes, all
   identical) in a scratch module, and golden hashes from that run keep it from drifting.
   It only encodes and reads nothing from outside, so the risk of owning it is a code a
   phone cannot scan, which the setup's confirmation step catches and the key as text
   works around. If the owner prefers the library, `rsc.io/qr` v0.2.0 (no dependencies)
   drops in behind `qrcode.Encode`.
2. **Storage as section 9, plus timestamps.** `pannier_user_factors`: `user_id` (primary
   key, cascade), `totp_secret` (encrypted text), `totp_last_step`, `confirmed_at`,
   `recovery_codes` (JSON of `{hash, used_at}`), `created_at`, `updated_at`. A row with
   `confirmed_at` NULL is a setup not finished: never asked for at sign-in; starting again
   replaces its secret.
3. **Versions without values.** Turning it on or off and new recovery codes are `updated`
   versions on the user, `changed: ["second_factor"]` or `["recovery_codes"]`, and only
   those versions carry `"second_factor": true|false` in the snapshot (so the history of
   other changes reads as before, as `"password": false` does for passkeys). A setup
   never finished leaves no version.
4. **Moving to a new phone means turning it off first.** Setting up is refused while it is
   on ("Turn it off first"), so a session left open cannot quietly move the factor to
   another phone; turning off needs proof of who you are.
5. **The code page.** After a correct password the session holds `pannier.second_step`
   (user, time, "remember me", and whether it came from a reset) for 5 minutes;
   `/admin/two-factor` asks for a code, a recovery code or a passkey. The page is not
   guest-only, because a reset link opened while someone else is signed in leads there.
   The per-account password limit is cleared once the password is right; codes have
   their own per-person limit (with a lockout recorded once, like sign-ins) and the page
   30 requests a minute per IP address. A passkey sign-in drops a waiting password.
   Deactivating the person, or an administrator removing the factor, ends a waiting
   sign-in.
6. **Recovery codes when codes cannot be checked.** A secret no key reads (a backup
   restored under another key) shows "cannot be checked" on the code page, which opens on
   recovery codes; after signing in with one, Account says to turn it off and set it up
   again. Turning it off works whatever the key.
7. **`pannier:user <email> --remove-second-factor`.** Not in section 11's list; added so the
   last administrator who lost phone and codes is never locked out, as `--reset` and
   `--reactivate` already guarantee for passwords and deactivation. It runs as the
   system with the command's origin.
8. **Administrators** remove a user's second factor on Users for roles theirs covers
   (`POST /admin/users/{id}/remove-second-factor`, a version with the administrator as
   actor), never their own there (Account). Nothing else: they never see a secret.
9. **Emails and notifications.** ADR 0042 lists no kinds for a second factor, so none was
   added; a reset still sends "Your password was changed". An email when two-step sign-in
   is turned off or removed by an administrator is a candidate for later.
10. **Audit.** `auth.signed_in` gains `"second_factor": "totp" | "recovery_code"` (and
    `"reset": true` after a reset); `auth.sign_in_failed` the reason `second_factor` with
    the kind and `refused` (`invalid`, `reused`, `unreadable`, `recovery`), or
    `throttled` with the outcome `denied`.
11. **`pannier:doctor`** gains "second factors": how many people use an app, and secrets that
    need `pannier:reencrypt` or that no key reads.

12. **Binary size.** No dependency was added. The reference app built as `make build` does
    (`CGO_ENABLED=0 -trimpath`, darwin/arm64): 81,146,162 → 81,337,602 bytes, +191 KB
    (+0.24%), the admin's larger bundle included.

Unchanged: API tokens are never asked for a code; sessions and the session epoch work as
before (an existing session is not ended when the factor is turned on: "Sign out
everywhere else" does that); "View as" sees only whether a person has it on.

The owner accepted the phase 2b decisions above on 2026-12-10, including the built-in QR encoder.

## Note, 2026-12-10: limits taken before the check (security review)

A security review found that the failure limits were check-then-hit: `rate.Check` before
the password or code was checked, `rate.Hit` after a failure. A burst of parallel requests
all passed the check before any of them counted, so a burst of 12 wrong passwords got 12
tries where the limit is 5. Each limit is now taken with `rate.Attempt` before the check,
which counts atomically (compare and swap in the cache), and cleared on success: sign-in
(both counts), the two-step code, setting up two-step sign-in, "Confirm it's you", passkey
sign-in, and Send test mail. The per-address sign-in count cannot be given back on success
without clearing it for every account on that address, so successful sign-ins now count
towards it (20 a minute, refilling one every 3 seconds); an office behind one address
would need more than 20 people signing in within a minute to notice.

Left for the owner, from the same review: whether creating an API token should need
"Confirm it's you", and whether to add a per-account limit across addresses (a slow guess
spread over many addresses is limited today only per address).

## Note, 2026-12-11: the two decisions left by the review

The owner accepted both on 2026-12-11.

**A new token secret needs "Confirm it's you".** Creating or rotating a token in the admin,
one's own on Account or a service account's on Users, needs the proof of section 7 (a
password or a passkey in the last `ConfirmWindow`, 5 minutes; signing in counts), checked
on the server before anything else is written. A token outlives the session that made it,
so a borrowed session that could mint one would keep access after it is signed out.
Rotation is included because it shows a new secret just as creating does. Revoking is not:
it only removes access. Without the proof the server answers as the other guarded changes
do (403 with `"confirm": true`), and the admin's own requests get a form error named
`confirm`, so the token dialog stays open while "Confirm it's you" asks and sends again. The
dialog is Account's, moved to a shared component; the token form's props carry the
signed-in person's `confirmedUntil`, `hasPassword` and `hasPasskeys` so Users can ask too.
`pannier:token` runs on the server and is not affected.

**A per-email limit on sign-in.** A third count, `signInPerEmail`, keyed by the email
address as typed (trimmed, lower case) from any IP address: 10 attempts in 15 minutes, then
one every 90 seconds (Laravel Go's token bucket, `rate.Per(10, 15*time.Minute)`). It is
taken with `rate.Attempt`, atomically and before the password is checked, as the others
since the review's fix, and cleared by a right password (before the code, for an account
with two-step sign-in). It is keyed whether or not an account has the address and refuses
with the same 429 and message, at the same point, so it does not tell which addresses have
accounts. It is taken after the other two, so an IP address already refused does not
spend the email address's tries. The cost is that someone guessing at a person's address
also keeps that person's password sign-in waiting; passkeys, "Forgot password?" and reset
links still sign them in. The numbers are fixed in the code, as the other two limits are.

## Note, 2026-12-11: requiring a second factor per role

The owner decided on 2026-12-11 that a second factor is **never enforced by default**: "2fa
should not be enforced. maybe we want to have a flag per each setup to enforce or not?" It
is built as an opt-in setting per role, which moves "Requiring a second factor per role"
out of Later in section 13.

- **The setting.** Each role has **Require two-step sign-in**, stored with the role (ADR
  0015) as `pannier_roles.require_second_factor`, a boolean that defaults to false. Every
  role is off after the migration, super roles included, in every starter and in the
  reference app: nothing changes for a site until someone turns it on, in the Roles screen
  or with `pannier:role <name> --require-second-factor` (`=false` turns it off; leaving the
  flag out keeps an existing role's setting). A copy of a role keeps it. It is in the
  role's version snapshot only while on, so the history of roles made before it is
  unchanged; turning it on or off is a role version naming `require_second_factor`, which
  Activity shows as "Two-step sign-in required" or "no longer required".
- **What counts.** TOTP turned on, or at least one passkey (a passkey is two factors on its
  own). Service accounts never sign in and are left out.
- **Sent to set it up.** A person whose role requires it and who has neither is signed in
  after their password as before, then sent to `/admin/two-factor/required` instead of
  anywhere else: every admin page and request sends them there (JSON requests get 403 with
  "Your role, {role}, requires two-step sign-in. Set it up before you continue."), except
  the page itself, setting up an app, adding and naming a passkey, "Confirm it's you" for
  those, and signing out. The recovery codes are shown once on that page, then the admin
  opens. The check runs on every request, so sessions that were already signed in are sent
  there too, and "View as" ends while it applies. A passkey sign-in already has a factor.
  A person with only a passkey who signs in with their password is not asked for more: the
  requirement is that a factor exists, as decided, not that every sign-in uses it.
- **No lockout.** Turning it on for your own role, even as the last administrator with no
  second factor, saves the role and sends you to set one up with the session you have;
  signing in in the last 5 minutes counts as proving who you are, and after that the
  password (or a passkey) does, as on Account. Tested.
- **Keeping the last one.** While the role requires it, a person cannot remove their own
  last second factor (turning TOTP off with no passkey, or removing their last passkey with
  TOTP off): "Your role, {role}, requires two-step sign-in, so you cannot remove your last
  way to use it. Add a passkey or set up an authenticator app first." An administrator may
  still remove it for them on Users, or `pannier:user --remove-second-factor` from the
  server, for a lost device: they are sent to set one up again at their next request.
- **API tokens** are a separate credential and are not affected.
- **Asking first.** Turning it on in the Roles screen asks for confirmation and says how
  many active people of the role have no second factor yet; the command prints the same
  count. Users shows a small "No two-step sign-in" line under people whose role requires
  it and who have not set it up.

The owner accepted these choices on 2026-12-11, including that a passkey-only person may
sign in with a password alone and that an administrator may remove a factor for a lost device.
