# 35. Mail settings and delivery

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Builds on Laravel Go's mail and queues
([ADR 0001](0001-laravel-go-at-the-edges.md)), extension points
([ADR 0016](0016-extension-points.md)), versions ([ADR 0007](0007-versions.md)), roles as data
([ADR 0015](0015-roles-are-data.md)), backups ([ADR 0027](0027-backup-and-restore.md)), the local
API and events ([ADR 0030](0030-local-api-and-hooks.md)) and the audit log
([ADR 0031](0031-releases-reviews-and-audit.md)). Would replace the answer to question 10 of
[ADR 0034](0034-forms-and-submissions.md) (SMTP raised upstream, not built in Pannier), for the
reason in "Context". Takes up [ideas #24](../ideas.md) ("An SMTP mailer").

## Context

Form notifications (ADR 0034) are the first email Pannier sends. More will follow: sign-in and
password emails, review notifications (ADR 0031), failure alerts. The owner pointed at the
WordPress plugin Easy WP SMTP as the model: a site owner who is not a developer sets mail up
in the admin, chooses SMTP or a provider, sends a test email, reads a log, and hears about
failures. Pannier must work headless and monolithic, and everything stays free.

### What exists today

Found in the code on 2026-12-09:

- **Pannier sends no mail.** No Go file imports `go.laravel.com/mail`. Pannier has no
  password-reset links (docs/security/accounts.md). The reference app sets no mail options,
  so `MAIL_MAILER` is Laravel Go's default, `log`.
- **Settings that are not content** live in Pannier's own tables and are versioned: roles are
  rows of `pannier_roles`, changed through `internal/accounts` with `version.Append` (ADR 0015).
  The site's own settings (name, logo, SEO defaults) are a single collection of the
  application (ADR 0033). ADR 0031 says future Pannier settings "are versioned rows".
- **Nothing is encrypted with `APP_KEY` at rest** except cookies and queued jobs. ADR 0027
  leaves the key out of backups because of that: "restoring under another key only signs
  people out". docs/security/cryptography.md says "Pannier stores no encrypted fields".
- **Subjects that `*` does not cover.** `access.RoleDef.Allows` lets `*` cover collections and
  `@media` only, so `@users`, `@roles`, `@audit` and `@submissions` must be granted on purpose.
- **ADR 0034** sends notifications from its own job, `SendSubmissionMail{ID}`, calling
  `mail.Send`, with a delivery row per email and **Send again**; it says mail settings are
  Laravel Go's and that SMTP would be raised upstream.

### What Laravel Go v0.3.0 gives, and what it removed

Read in its bundled docs and source (`go.laravel.com@v0.3.0`: `docs/mail.md`,
`docs/queues.md`, `docs/encryption.md`, `mail/`, `mailers.go`, `deliveries.go`), 2026-12-09:

- **Mailers** `resend`, `ses`, `log` and `failover`. `MAIL_MAILER` picks the default;
  `mail.Use(name)` picks another for one email. `MAIL_FROM_ADDRESS` and `MAIL_FROM_NAME` fill
  the sender of every email that names none.
- **A transport is one method**, `Send(ctx, *mail.Email) error`. It receives an email that is
  already rendered and checked; `email.MIME(ctx)` returns the full message with attachments
  and a `Message-ID` built from the sender's domain. An application registers one in
  `Options.Mailers`; a package registers one with `Registrar.Mailer(name, t)`, and "an
  application's own mailer with the same name wins".
- **Checks before any transport runs.** Addresses through `net/mail`; subject, names and
  custom headers refused when they hold line breaks or control characters (`checkLine`);
  reserved headers (`From`, `To`, `Subject`, …) cannot be set as custom headers.
- **Queued mail.** `mail.Queue` renders at once, encrypts the email with `APP_KEY`, and the
  `laravel.mail.deliver` job tries **three times, 10 seconds and then a minute apart**
  (`deliveryOptions`, not configurable). An error whose `Permanent() bool` returns true fails
  the job at once; a joined error (the failover mailer's) is permanent only when every part
  is. `RejectedError` marks 4xx HTTP answers other than 408, 409 and 429 as permanent.
- **Failover** tries mailers in the order of `cfg.Mail.Failover`, logs a warning for each
  failure, and returns the joined errors. The list is fixed when the application starts.
- **Queue events.** The worker emits `queue.JobFailed{Job, Err}` when a job fails for good,
  and a job can read its attempt with `queue.AttemptOf(ctx)`.
- **Encryption.** `crypt.EncryptString` and `crypt.Encrypted[T]` with `APP_KEY`;
  `APP_PREVIOUS_KEYS` decrypts values written with an older key. Loading a model whose
  `Encrypted` column no key can decrypt fails the whole query.
- **No SMTP.** Laravel Go had an SMTP mailer and removed it on purpose on 2026-11-26
  ([laravel/go-framework PR #117](https://github.com/laravel/go-framework/pull/117), "Remove the
  SMTP mailer"): "Applications send email through Resend, Amazon SES, or a custom transport, as
  in Laravel for Rust, which doesn't bundle SMTP either." It deleted `mail/smtp` and the
  `MAIL_SCHEME`, `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD` and
  `MAIL_EHLO_DOMAIN` variables; `MAIL_MAILER=smtp` now fails until the application registers
  its own `smtp` transport. The repository accepts no issues.

So ADR 0034's plan, to ask upstream for SMTP, cannot work. Many sites send through their
host's, their company's or their provider's SMTP server; without it their form notifications
never arrive. Pannier has to provide the transport itself, on Laravel Go's interface.

### What others do (read 2026-12-09, ideas only)

- **Easy WP SMTP** ([plugin page](https://wordpress.org/plugins/easy-wp-smtp/),
  [Other SMTP](https://easywpsmtp.com/docs/setting-up-the-other-smtp-mailer/),
  [email log](https://easywpsmtp.com/docs/how-to-set-up-email-logging/)). Mailers in the free
  plugin: SendLayer, Mailgun, Mailjet, SendGrid, Brevo, SMTP.com, Postmark, SparkPost,
  SMTP2GO and "Other SMTP"; Amazon SES, Gmail, Microsoft 365 and Zoho are Pro. "Force From
  Email" and "Force From Name" switches. A test email page. Debug events for failed sends
  (free). The email log (Pro) keeps status, times, subject, recipients, sender, mailer and
  source; the body only when "Log Email Content" is on, stored "as plain text (not
  encrypted)"; retention defaults to forever; resending needs the stored body. Failure alerts
  by email, Slack, Teams, Discord, SMS and webhooks, a backup connection, smart routing and
  rate limits are Pro. The SMTP password "will be encrypted in the database" (algorithm not
  named). Credentials can be set as constants in `wp-config.php` (changelog 2.9.0); the
  constant names and the DNS checker were **not found** on the pages read.
- **WP Mail SMTP** ([plugin page](https://wordpress.org/plugins/wp-mail-smtp/),
  [constants](https://wpmailsmtp.com/docs/how-to-secure-smtp-settings-by-using-constants/)).
  The same shape: many free mailers, Microsoft 365, SES and Zoho in Pro; log, alerts, backup
  connection and smart routing in Pro. Fields set by constants (`WPMS_*`) show greyed out and
  cannot be edited. Its domain check sends the From address and domain to the vendor's
  server. The test reports the exact error with steps to fix it. We did not find how it
  encrypts stored passwords (the `WPMS_CRYPTO` constant we remembered is not on the pages
  read).
- **Payload** ([email](https://payloadcms.com/docs/email/overview)). Adapters in code:
  Nodemailer (any transport, SMTP included) and Resend. `defaultFromAddress` and
  `defaultFromName` are required. Without an adapter it logs a warning at start and on each
  send. No admin settings, no test email.
- **Strapi** ([email](https://docs.strapi.io/cms/features/email)). Providers in code
  (`config/plugins.js`): sendmail by default ("not production-ready"), Nodemailer, SendGrid
  and others. The admin has a read-only Email page with the sender, the provider, a **Send
  test email** button and, for Nodemailer, a connection test, behind a role permission.
- **Directus** ([email](https://directus.com/docs/configuration/email)). Environment only:
  `EMAIL_TRANSPORT` is sendmail, smtp, mailgun, ses or mailtrap, with `EMAIL_SMTP_*`
  variables. The health check verifies the transport.
- **Umbraco** ([global settings](https://docs.umbraco.com/umbraco-cms/reference/configuration/globalsettings)).
  `Umbraco:CMS:Global:Smtp` in `appsettings.json`: `From`, `Host`, `Port`, `Username`,
  `Password`, `SecureSocketOptions` (`None`, `Auto`, `SslOnConnect`, `StartTls`,
  `StartTlsWhenAvailable`) and a pickup directory for development. Configuration file only.
- **Ghost** ([config](https://docs.ghost.org/config/)). Transactional mail over SMTP in the
  configuration file, any key overridable by environment variable (`mail__options__auth__pass`);
  newsletters need Mailgun. The docs warn that DigitalOcean blocks ports 25, 465 and 587 and
  Google Cloud port 25.

What the headless CMSs share: mail is configuration, set by a developer, with no log and no
alerts. What the WordPress plugins add: settings a site owner edits, a test, a log, alerts and
a backup, with the useful parts sold as Pro, and fields locked when set in code. Pannier can
have both, free, on top of a transport model that Laravel Go already gives.

## Decision

Pannier ships its own transports and a **Mail** tool in the admin, in three phases. Mail stays
Laravel Go's: Pannier adds transports through `Registrar.Mailer`, sends through `mail.Send` and
`mail.Queue`, and never builds a message itself.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | The SMTP transport; the `pannier` mailer driven by settings; `pannier_mail_settings` with encrypted secrets, versioned; environment variables that lock fields; `@mail`; the Mail tool with connection, sender and **Send test email**; Resend from the admin; behaviour when mail is not set up; `pannier:mail test` and `status`; `pannier:reencrypt`; doctor checks | M, about 2 weeks |
| 2 | The email log with statuses, retention and erasure; a sending cap; `pannier.MailSent` and `pannier.MailFailed`; the local API; Amazon SES, Postmark and Mailgun from the admin | M, about 1–2 weeks |
| 3 | A backup connection; failure alerts; the DNS check for SPF, DKIM and DMARC | S–M, about 1 week |

Costs include SQLite and PostgreSQL tests, the admin, `docs/mail.md` and the reference app.

### 1. Transports Pannier ships

**One new package, `github.com/panniercms/pannier/mailer`.** It holds transports that satisfy
Laravel Go's `mail.Transport` and nothing else: `mailer.SMTP`, later `mailer.Postmark` and
`mailer.Mailgun`. It imports `go.laravel.com/mail` and `httpclient`; it does not import
`schema`, `store` or the web layer, and the architecture test keeps `schema`, `store`,
`access` and `version` from importing it. An application may use these types on their own,
without the admin, in `Options.Mailers` (section 7).

**SMTP.**

| Setting | Values | Default |
| --- | --- | --- |
| Encryption | `starttls` (upgrade a plain connection; **required**, refused if the server does not offer it), `tls` (TLS from the first byte, usually port 465), `none` | `starttls` |
| Port | 1–65535 | 587 for `starttls`, 465 for `tls`, 25 for `none` |
| Authentication | `auto` (the strongest the server offers among those below), `plain`, `login`, `cram-md5`, `none` | `auto` with a username, `none` without |
| Username, password | text; the password is a secret (section 2) | empty |
| HELO name | a host name | the host of `APP_URL` |

- **No opportunistic TLS.** `starttls` means TLS or no mail, so a server that drops the
  `STARTTLS` offer (or an attacker on the path who strips it) cannot make Pannier send a
  password in the clear. `none` exists for a relay on the same machine or network; with it,
  Pannier refuses to send a password unless the host is a loopback address, as Go's
  `smtp.PlainAuth` already does.
- **Certificates are always checked**, against the host name typed, with Go's defaults for
  versions and ciphers (cryptography.md, rule 5). There is no "skip verification" switch. A
  server with a private certificate authority is trusted by naming its certificate file in
  `MAIL_CA_FILE`, an environment variable only.
- **Timeouts.** 10 seconds to connect, 30 seconds for each reply, 2 minutes for the whole
  conversation; 15 seconds in all for the admin's test. They are deadlines on the connection,
  and the job's context cancels them.
- **One connection per email** in phase 1. Sites that send a few hundred emails a day do not
  need a pool; a pool can come later behind the same type.
- **The message is Laravel Go's.** The transport calls `email.MIME(ctx)` and writes it after
  `DATA`, dot-stuffed by the client. Envelope sender is the From address; envelope
  recipients are To, Cc and Bcc. If the server announces `SIZE` and the message is larger, the
  send fails before `DATA` with a permanent error that says so.
- **Errors carry the reply.** The transport returns `*mailer.SMTPError{Stage, Code, Enhanced,
  Message}`, where `Stage` is `connect`, `tls`, `auth`, `from`, `rcpt` or `data`.
  `Permanent()` is true for a 5xx reply and for a certificate error, false for 4xx replies,
  timeouts and refused connections, so Laravel Go's queue retries the second kind and stops on
  the first. When some recipients are refused and others accepted, the email goes to the
  accepted ones and the error lists the refused ones; the email log (phase 2) shows both.

**`net/smtp` is enough; no new dependency.** Go's standard `net/smtp` has the client,
`STARTTLS`, PLAIN (refusing plain text over an unencrypted remote connection) and CRAM-MD5,
and works on any `net.Conn`, so implicit TLS and deadlines need no help. It is frozen to new
features, but it is maintained for security fixes, and Pannier needs no new feature from it.
What Pannier writes itself: the LOGIN mechanism (about 30 lines; Microsoft 365 and many hosts
offer only LOGIN and PLAIN), choosing a mechanism for `auto`, the error type above, and a
wrapper around the connection that records the conversation for the test (section 3). About
400 lines with tests, plus a scripted fake server for tests written in Pannier, so no test
dependency either.

The alternative, if `net/smtp` falls short (XOAUTH2, SCRAM, `SMTPUTF8`), is
**`github.com/wneessen/go-mail/smtp`, v0.8.2** (released 2026-11-08, MIT licence, maintained
since 2022 with regular releases). Pannier would import only its `smtp` package, a maintained
fork of `net/smtp` that adds LOGIN, XOAUTH2 and SCRAM and a debug log that hides credentials
by default; its non-test code needs only the standard library. Its full `Msg` type is not
needed, because Laravel Go builds the message. We keep it in reserve rather than add it now
(question 2).

**Providers with an API.** SMTP already reaches almost every provider (Postmark, Mailgun,
SendGrid, Brevo, SES and Microsoft 365 all offer an SMTP relay). An API transport is still
worth having where cloud hosts block SMTP ports (Ghost's warning above) and because API errors
are clearer. Which ones:

| Provider | Where | Why |
| --- | --- | --- |
| Resend | phase 1, Laravel Go's `resend.Transport` built from the admin's key | Already in Laravel Go; a key is the only setting |
| Amazon SES | phase 2, Laravel Go's `ses.New` built from the admin's region and keys | Already in Laravel Go; needs region, keys and a configuration set |
| Postmark | phase 2, `mailer.Postmark` | Widely used for transactional mail; one token; Laravel Go's guide already shows the transport |
| Mailgun | phase 2, `mailer.Mailgun` | Common with agencies; US and EU regions as a choice, not a URL |
| SendGrid, Brevo, Mailjet, SparkPost, SMTP2GO | Later, one at a time when asked | Each is reachable over SMTP today |
| Microsoft 365 and Gmail with OAuth | Later, with its own ADR | OAuth app registration, consent screens, refresh tokens stored and renewed, per-tenant settings; a different kind of work. Until then both work over SMTP with an app password where the account allows it. From memory, not re-checked: Microsoft has announced the end of basic SMTP authentication for Exchange Online, which would make this the first Later item to move up |

API transports use Laravel Go's HTTP client and return `mail.RejectedError`, so their
permanent and temporary errors follow Laravel Go's rule. Endpoints are fixed in code; the
admin never takes a URL for them.

### 2. Where settings live

**Both: the admin and the environment, and the environment wins.** A site owner sets mail up
in the admin; an operator who prefers files, or runs several servers from one configuration,
sets environment variables, and each field set there shows in the admin as locked: "Set by the
server's environment (MAIL_HOST). Change it there." This is Easy WP SMTP's and WP Mail SMTP's
constants model, with environment variables, which is how Laravel Go and every container
platform already configure an application.

**Which mailer reads the admin.** Pannier registers a mailer named **`pannier`** from its
package `Register`. Its transport loads the settings on each send (one small indexed read;
sending is rare, and every server sees a change at once) and passes the email to the chosen
connection: an SMTP, Resend or other transport built from the settings.

| `MAIL_MAILER` | Who decides |
| --- | --- |
| `pannier` (the reference app's default when `MAIL_MAILER` is unset) | The admin, with fields locked by the variables below |
| `smtp` | The environment only, through Pannier's `smtp` package mailer and the variables below |
| `resend`, `ses`, `failover`, `log` or an application's mailer | The application's code and environment. The Mail tool is read-only and says which mailer is used; the test email still works |

**Variables.** Pannier reads the SMTP variables Laravel Go removed, because people coming from
Laravel know them and hosts document them:

| Field | Variable |
| --- | --- |
| Connection kind (`smtp`, `resend`, …) | `PANNIER_MAIL_CONNECTION` |
| SMTP host, port, user, password, HELO name | `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD`, `MAIL_EHLO_DOMAIN` |
| Encryption | `MAIL_ENCRYPTION` (`starttls`, `tls`, `none`); `MAIL_SCHEME=smtp` or `smtps` from older configurations is read as `starttls` or `tls` |
| Private certificate authority | `MAIL_CA_FILE` (environment only) |
| Resend key | `RESEND_API_KEY` (Laravel Go's) |
| From address and name | `MAIL_FROM_ADDRESS`, `MAIL_FROM_NAME` (Laravel Go's) |
| Always use this sender | `PANNIER_MAIL_FORCE_FROM` |
| Private hosts allowed | `PANNIER_MAIL_PRIVATE_HOSTS=allow` (environment only; section 8) |

A field is locked only when its variable is **set** (`env.Lookup`), so Laravel Go's default
sender, `hello@example.com`, does not lock the From field.

**Storage.** Two Pannier tables, created by Pannier's migrations:

```
pannier_mail_settings     one row
  from_address, from_name, force_from (default true), reply_to
  alert_to, alert_webhook (secret), alerts_on                         (phase 3)
  updated_at, updated_by

pannier_mail_connections  one row per connection
  id             UUIDv7
  role           primary | backup                                     (backup: phase 3)
  kind           smtp | resend | ses | postmark | mailgun
  host, port, encryption, auth, username, helo                        (smtp)
  region                                                              (ses, mailgun)
  secret         nullable text: the password or API key, encrypted
  secret_hint    nullable string(4): the last four characters of an API key; never for a password
  secret_set_at, secret_set_by
  updated_at, updated_by
```

Not a collection: a collection would put the secret in the REST API's reach, in generated
types and in every version's snapshot, and a collection's values cannot be locked by the
environment.

**Secrets.** The SMTP password, API keys and the alert webhook URL (section 6) are secrets:

- **Encrypted with `APP_KEY`** through `crypt.EncryptString` when saved (AES-256-GCM, Pannier's
  cipher), and decrypted with `crypt.DecryptString` only inside the transport, just before a
  send. Pannier does not use `crypt.Encrypted[T]` here: a value no key can read would fail the
  whole query, and the Mail page must still open to say "The saved password cannot be read
  with this server's key. Enter it again."
- **Never sent to the browser.** The page receives `secret_set: true`, the date and who set it,
  and for API keys the last four characters. A secret is changed by typing a new one, or
  removed with **Remove**. An empty input means "keep the saved one". In Go, a secret is a
  `mailer.Secret` whose `String` prints `[hidden]` and whose JSON encoding fails, so it
  cannot reach a log line, an Inertia prop or an API response by accident.
- **Versioned without the value.** Saving appends a version on the subject `@mail`, like
  `@media`, with a snapshot in which each secret is `{"set": true}` and the changed fields
  named (`smtp_password`), as user password changes already are (ADR 0031). Activity reads
  "Ada Lovelace changed the mail settings (host, password)".
- **Rotated with the key.** Laravel Go's `APP_PREVIOUS_KEYS` keeps old secrets readable after
  `APP_KEY` changes. Saving the page re-encrypts with the current key, and a new command,
  `pannier:reencrypt`, re-encrypts every value Pannier encrypts (only these, for now) and says
  how many it moved. `pannier:doctor` warns while any secret still needs a previous key.
- **In backups as ciphertext.** `pannier:backup` copies the tables as they are; the key is
  still never in the archive (ADR 0027). A backup restored under another key loses only the
  mail secrets: the Mail page and `pannier:doctor` then ask for them again, and mail is not
  sent until they are entered (section 4). ADR 0027's sentence "nothing Pannier stores is
  encrypted with it" changes; docs/backups.md and docs/security/cryptography.md are updated
  in phase 1.

### 3. The Mail tool

A top-level tool, **Mail**, beside Activity in the studio (ADR 0018), built from
the primitives in `ui.tsx` and the tokens of `app.css`, every string through `t()`.

**Permissions.** A new subject, `@mail`:

| Action | Allows |
| --- | --- |
| `read` | the Mail tool: status, settings without secrets, the email log (phase 2) |
| `update` | changing settings, sending a test email, **Send again** from the log |
| `delete` | deleting log entries (phase 2) |

`*` does not cover it, as with `@audit` and `@submissions`: the settings decide where every
email of the site goes, and the log holds addresses. The migration grants it to full-access
roles only, as a versioned role change. The Public role can never be given it.

**What the page shows**, top to bottom:

1. **Status**: "Sending through SMTP at smtp.example.com:587 as Example <hello@example.com>.
   Last email sent 3 minutes ago." Or a warning: not set up, the saved password unreadable,
   recent failures (phase 2).
2. **Connection**: the kind (SMTP, Resend; more in phase 2), then its fields. Locked fields
   show their variable. Choosing a kind shows a one-line note on where to get the settings.
3. **Sender**: From address and name; **Always send from this address** (on by default);
   default Reply-To.
4. **Send a test email** to the signed-in user's address or another, from the values in the
   form, saved or not (an empty secret means the saved one), so an owner can try before
   saving.
5. Later tabs: **Log** (phase 2), **Backup connection**, **Alerts** and **Domain check**
   (phase 3).

**Forcing the sender.** With **Always send from this address** on, the `pannier` transport
replaces the From address and name of every email with the settings' values, because a
mailbox provider that sees a From domain the server is not allowed to send for fails SPF and
DMARC, and many SMTP servers refuse it outright. The Reply-To of the email is kept. With it
off, Pannier replaces From only when it is Laravel Go's configured default, so an application
that sets its own sender per email keeps it. ADR 0034 already keeps forms from setting From.

**The test email, in plain words.** The result lists each step with its outcome, and on a
failure says what it most likely means and what to try:

```
✓ Connected to smtp.example.com:587 (203.0.113.10)
✓ Started TLS 1.3; the certificate is valid for smtp.example.com until 2027-03-01
✗ Signing in as hello@example.com was refused: 535 5.7.8 Authentication failed
  The username or password is wrong. Some providers need an app password instead of
  the account password.                                              [Show the conversation]
```

| What happened | What the page says |
| --- | --- |
| Connection refused or timed out | The server did not answer on this port. Check the host and port; some hosting companies block outgoing mail ports (25, 465, 587); try 2525 or an API connection |
| Certificate error | The server's certificate is not valid for this host name (or has expired). Use the host name the provider gives, not an IP address |
| No `STARTTLS` offered | This server does not offer encryption on this port. Try TLS on port 465 |
| 535 on sign-in | Wrong username or password, or an app password is needed |
| 530 or 5.7.0 on MAIL FROM | The server wants you to sign in first |
| 550 or 553 on MAIL FROM | The server will not send from this address; it may need to be verified with the provider |
| 554 or 5.7.1 on RCPT | The server refuses to relay to this address for this account |
| Provider API 401 or 403 | The API key is wrong, or lacks permission to send |
| Provider API 422 | The provider refused the sender; its domain is probably not verified there |

**The conversation** opens below, as the server and Pannier wrote it, with the `AUTH` lines
and every credential replaced by `[hidden]`, and any occurrence of the secret or its base64
form removed from the server's replies too. It is shown, never stored. API connections show
the HTTP status and the provider's error message instead.

The test sends a short email, "Pannier test email from {site}", rendered with Laravel Go's mail
layout. It is limited to 10 an hour per user and recorded in the audit log as
`mail.test_sent` with the outcome, the connection kind and host and the reply code, without
the recipient's address.

**Command line**, for headless operators and CI: `pannier:mail test --to ada@example.com`
prints the same steps and the conversation; `pannier:mail status` prints which mailer and
connection are used and which fields come from the environment.

### 4. Delivery

**Through the queue.** Pannier's own emails are sent by Pannier jobs that load what they need
and call `mail.Send`, as ADR 0034's `SendSubmissionMail` does, so the jobs table holds IDs,
not personal data. An application's email through `mail.Queue` goes through Laravel Go's
`laravel.mail.deliver` job, encrypted, and reaches the `pannier` mailer like any other.

**Retries.** A mail server that is down for maintenance is usually down for minutes, not
seconds. Pannier's mail jobs therefore try **five times, 1 minute, 5 minutes, 30 minutes and
2 hours apart** (about 2.5 hours in all), and stop at once on a permanent error. This changes
ADR 0034's "three times with backoff" for `SendSubmissionMail`. Laravel Go's own
`laravel.mail.deliver` job keeps its three tries over about 70 seconds; its options are not
configurable, so an application that needs longer retries for its own email dispatches its
own job that calls `mail.Send`, as Laravel Go's guide shows. **This is a conflict with
Laravel Go that we document rather than work around.**

**Permanent or temporary.** As in section 1: SMTP 5xx and certificate errors are permanent;
4xx, timeouts and refused connections are temporary; API errors follow `RejectedError`.
A temporary error on the last try is recorded as failed like a permanent one.

**A backup connection** (phase 3). Settings may name a second connection. The `pannier`
transport tries the primary, then the backup, with the same rule as Laravel Go's failover: try
the next on any error unless the context is done, log a warning naming the connection, and
return the joined errors, so the queue retries unless both refused for good. Pannier cannot use
Laravel Go's `failover` mailer for this, because its list is fixed at start and the admin's
choice changes while the server runs. An operator who configures mail only in the environment
can still use Laravel Go's failover (`MAIL_MAILER=failover`, `cfg.Mail.Failover = {"smtp",
"resend"}`).

**When mail is not set up.** The `pannier` mailer with no connection:

- In a **local** environment (`APP_ENV=local`), writes each email to the log like Laravel Go's
  `log` mailer, so development needs nothing.
- **Anywhere else**, sends nothing and returns a permanent error, "Mail is not set up", which
  the delivery row or email log records as **not sent**, with **Send again** once mail works.
  The log mailer would write form answers into the application log, which ADR 0034 forbids.
- The **home page** shows people with `@mail` `read` a warning: "Email is not set up. Form
  notifications are not being sent." with a link to the Mail tool.
- **`pannier:doctor`** fails in production when the default mailer is `pannier` with no
  connection or `log`, and warns when a secret is unreadable, when it needs a previous key,
  when the sender is Laravel Go's default, when encryption is `none` with a host that is not
  loopback, when the queue connection is `sync`, and when no queue worker has been seen in
  `pannier_processes` for five minutes while mail jobs wait.

### 5. The email log (phase 2)

The `pannier` transport writes one row per email it handles, updated on each attempt. Mail sent
through other mailers is not logged (section 7 says how an application can add it).

```
pannier_mail_log
  id            the email's ID (Laravel Go's email.ID), primary key
  mailable      the mailable's type name (pannier.SubmissionNotification, pannier.TestEmail, …)
  source        nullable: kind and ID that can rebuild it (submission_mail:0193…, test)
  connection    primary | backup, and kind (smtp, resend, …)
  from_address
  recipients    JSON: [{"type": "to", "email": "ada@example.com"}, …], lower case
  subject       string(200), cut
  status        sent | retrying | failed | not_sent
  attempts      integer
  error         nullable string(1000): the plain-words summary and the reply, secrets removed
  provider_id   nullable: the SMTP queue ID from the final 250 reply, or the API's message ID
  job_id        nullable: queue.AttemptOf(ctx).ID(), to match queue.JobFailed
  created_at, sent_at, updated_at, delete_after
  index (created_at), (status, created_at), (delete_after)

pannier_mail_log_recipients     log_id (cascade), email (lower case)    index (email)
```

- **Status.** `sent` after the server or API accepted it. After a failure inside a queue job
  that will try again, `retrying`; a `queue.JobFailed` listener for `laravel.mail.deliver` and
  Pannier's mail jobs turns the row whose `job_id` matches into `failed`. A failure outside a
  queue job (`mail.Send` from a command) is `failed` at once. `not_sent` when mail is not set
  up.
- **No bodies.** The body is not stored. Form notifications carry submitted answers, which
  ADR 0034 keeps only in `pannier_submissions`, under retention and erasure; a copy in the log
  would escape both. Bodies are also most of the size. Easy WP SMTP stores bodies only on
  request, unencrypted; we leave them out and say why. The subject is kept, cut to 200
  characters, because it is how people recognise an email; ADR 0034 lets editors put a value
  in a subject, so erasure covers it (below).
- **Send again** works where the source can rebuild the email: form notifications (through
  ADR 0034's delivery row) and test emails. An application's email has no stored body, so its
  row shows the error and no button. Storing bodies, encrypted and kept for days, is a later
  option if owners ask for it (question 9).
- **Retention.** `Mail.LogRetention`, 30 days by default; `pannier:mail prune` runs daily at
  03:40 beside `pannier:audit prune` and `pannier:forms prune`, and records `mail.log_pruned`
  with the count.
- **Personal data and erasure.** Recipients are personal data. ADR 0034's **Find a person**
  (its phase 2) also finds log rows by recipient through `pannier_mail_log_recipients`, and
  **Erase** deletes them, with rows whose `source` is an erased submission, in the same
  transaction; the screen counts them. After a restore, rows tied to erased submissions are
  deleted again through ADR 0034's audit tail; rows found only by address cannot be, since the
  audit log keeps no address, and fall to the 30-day retention.
- **The Log tab** lists rows with filters in the URL (status, date, recipient, mailable),
  shows a row's attempts and error, and offers Send again and Delete. The home page shows
  failures of the last 24 hours to `@mail` readers, as ADR 0034 does for notifications.

**A sending cap** (phase 2). `Mail.MaxPerHour`, 500 by default, counted for the whole site in
the rate-limit store. Over it, the transport returns Laravel Go's rate-limit error, which
releases the job until the next hour instead of failing it, and an alert is raised (section
6). Whether a release counts against `laravel.mail.deliver`'s three tries is checked when phase
2 is built; if it does, application mail over the cap fails rather than waits, and the docs say
so. It keeps a flood or a misused form from spending a provider account or a domain's
reputation in an afternoon.

### 6. Failure alerts (phase 3)

**Who.** Everyone with `@mail` `update`, and any addresses in **Alert addresses** in the
settings (an operations mailbox).

**When.** The first email that fails for good after a success; any `not_sent` in production;
the sending cap reached; the saved secret unreadable. Then at most one alert an hour per
cause, carrying the count since the last one, and one "sending works again" message when a
send succeeds after an alert.

**How, without loops.**

- **In the admin, always**: the home page warning and a count on the Mail tool. It needs no
  mail, so it works when mail does not.
- **By email, only through the other connection.** An alert about the primary goes out
  through the backup connection, and an alert about the backup through the primary. With no
  backup, no alert email is sent, because it would go through the connection that is failing.
  Alert emails are marked as alerts: their own failure is logged and never raises an alert.
- **A webhook** (optional): an HTTPS URL that receives `{"text": "…"}`, the format Slack,
  Mattermost and Rocket.Chat incoming webhooks accept; Microsoft Teams and Discord expect
  other shapes and are Later. The URL holds a token, so it is stored as a secret. A webhook
  failure is logged and never raises an alert.
- **Events**: `pannier.MailFailed` (section 7), so an application can page someone its own way.

No SMS: it needs a paid provider and phone numbers, and an event covers it.

**The DNS check** (phase 3), the **Domain check** tab. For the From domain, Pannier looks up,
with the server's resolver and a 5-second timeout:

- **SPF**: the `v=spf1` TXT record; none, more than one, or more than ten lookups is a
  problem; for Resend, SES, Postmark and Mailgun, whether the provider's include is there.
- **DKIM**: the provider's selectors where the provider fixes them (for example
  `resend._domainkey`), otherwise a selector the owner types; Pannier cannot guess an SMTP
  server's selector.
- **DMARC**: the `_dmarc` TXT record and its policy.

Each result is a sentence and the record as found, with a note that large mailbox providers
expect SPF or DKIM aligned with the From domain, and DMARC from bulk senders (from memory, not
re-checked). Pannier signs nothing itself; DKIM signing by Pannier would be public-key
cryptography and needs its own ADR (cryptography.md, rule 4). The check is safe and cheap:
DNS reads of the site's own From domain, made by the server, sent to no service of ours or
anyone else's (WP Mail SMTP sends the domain to its vendor). `pannier:doctor --network` runs
the same check.

### 7. Developers

**Registering a transport.** Unchanged from Laravel Go: `Options.Mailers` or
`Registrar.Mailer`, selected by `MAIL_MAILER` or `mail.Use`. Pannier adds three package mailers:
`pannier`, `smtp` (environment only) and, in phase 2, `postmark` and `mailgun`. An
application's own mailer of the same name wins, as Laravel Go promises.

```go
// bootstrap/app.go: SMTP in code, no admin settings
Mailers: map[string]mail.Transport{
	"smtp": &mailer.SMTP{
		Host: env.String("MAIL_HOST", ""), Port: 587,
		Encryption: mailer.StartTLS,
		Username:   env.String("MAIL_USERNAME", ""),
		Password:   mailer.NewSecret(env.String("MAIL_PASSWORD", "")),
	},
},
```

**How the admin and `Options.Mailers` work together.**

- `MAIL_MAILER=pannier`: the admin decides. Email that code sends with `mail.Use("other")`
  bypasses it, its sender rules and its log.
- Any other default mailer: the code decides, and the Mail tool is read-only.
- `pannier.Config.Mail.Offer` (phase 2) lists application mailers the admin may choose as a
  connection, shown by name with no fields: "Application mailer: postal". This lets an
  application keep a custom transport in code while the owner switches between it and SMTP.
- `mailer.Logged(name, t)` (phase 2) wraps any transport so its emails appear in the email log.

**Settings in code.** `pannier.Config.Mail`:

| Field | Default | For |
| --- | --- | --- |
| `LogRetention` | 30 days | section 5 |
| `MaxPerHour` | 500 | section 5; 0 turns the cap off |
| `Offer` | none | section 7 |

**Local API** (phase 2): `g.Mail().Status(ctx)` (mailer, connection, locked fields, last
success, recent failures), `g.Mail().Test(ctx, to)` returning the same steps as the admin, and
`g.Mail().Log(ctx)` with the query builder of ADR 0030, for an application's own dashboard.
All check `@mail` like the admin. There is no REST endpoint for mail settings in this record:
they are operator settings, and the admin, the commands and the local API cover headless and
monolithic sites alike. A read-only log endpoint can follow if monitoring tools ask for it.

**Events** (phase 2), on Laravel Go's events like ADR 0030's:

```go
pannier.MailSent{ID, Mailable, Connection, ProviderID}
pannier.MailFailed{ID, Mailable, Connection, Err, Final}   // Final: no more tries
```

They carry IDs, not addresses or subjects; a listener that needs them reads the log row. There
is no before-send hook: Laravel Go has none, and an application that must change every email
wraps the transport.

### 8. Security risks

| Risk | Mitigation |
| --- | --- |
| **SSRF through the SMTP host.** The test connects to any host and port an admin types, and shows what came back, which could map an internal network or read a service's banner | Only `@mail` `update`, not covered by `*`. The address is checked **after** resolution, at dial time (a `net.Dialer` `Control` function, so DNS rebinding does not help): loopback, private (RFC 1918, unique local), link-local and the cloud metadata addresses (`169.254.169.254`, `fd00:ec2::254`) are refused from the admin unless `MAIL_HOST` is set in the environment or `PANNIER_MAIL_PRIVATE_HOSTS=allow`; metadata addresses are refused always. Ports 25, 465, 587 and 2525 only from the admin; others through the environment. A server that does not answer with an SMTP greeting gets "This address did not answer like a mail server" and none of its bytes. Tests are limited and audited |
| SSRF through API endpoints or the alert webhook | Provider endpoints are fixed in code (SES and Resend endpoint overrides are environment only, as in Laravel Go). The webhook must be HTTPS to a public address, checked at dial time; redirects are not followed; its response is not shown |
| **Credentials leaking** into logs, errors, versions, audit, the browser or traces | Secrets encrypted at rest, decrypted only in the transport; `mailer.Secret` prints `[hidden]` and refuses JSON; never in Inertia props; versions say "set"; the conversation hides `AUTH` and scrubs the secret and its base64 form from replies and errors before they are shown, logged or stored; Laravel Go's mail spans carry no addresses or bodies |
| Passwords sent in the clear | `starttls` is required, not opportunistic; `none` refuses to authenticate to a remote host; certificates always checked |
| **Header injection** | Pannier never writes headers: Laravel Go's checks refuse control characters in subjects, names and custom headers and builds the message. The From name and address and Reply-To from the admin are checked with `net/mail` and `checkLine` when saved. Envelope commands use bare checked addresses; `net/smtp` refuses line breaks in commands |
| **Open-relay abuse through forms** | ADR 0034's limits on confirmations (per address, per form, none for spam, captcha warning); the site-wide cap per hour with an alert; the sender forced to the site's own address, so a form cannot send as someone else |
| **Secrets in backups** | Only ciphertext; the key is never in the archive (ADR 0027); docs/backups.md says the archive and the key must be kept apart |
| A changed or lost key | The page and doctor say which secret cannot be read; mail is `not_sent`, not lost silently; `APP_PREVIOUS_KEYS` and `pannier:reencrypt` for planned rotation |
| A person with `@mail` redirecting the site's mail to their own server | Settings changes are versions with the actor; fields set in the environment cannot be changed from the admin; `@mail` is granted to full access only |
| Personal data in the log, the failed-jobs table and logs | No bodies; 30-day retention; erasure through ADR 0034; error texts may still contain an address from a server's reply, so docs/mail.md recommends pruning `failed_jobs` |

### 9. Phases

S = days, M = 1–2 weeks. Each phase is one or more feature commits with ROADMAP, CHANGELOG,
`docs/mail.md` and tests on SQLite and PostgreSQL. Public names are fixed in the phase that
ships them (ADR 0017).

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `mailer.SMTP` (`starttls`, `tls`, `none`; PLAIN, LOGIN, CRAM-MD5, `auto`; timeouts; `MAIL_CA_FILE`; `SMTPError` with `Permanent`); `mailer.Secret`; the `pannier` and `smtp` package mailers; the reference app defaulting `MAIL_MAILER` to `pannier`; `pannier_mail_settings` and `pannier_mail_connections` with encrypted secrets and versions on `@mail`; locks from the environment; `@mail` and its migration; the Mail tool (status, SMTP and Resend, sender, force from, Reply-To, test with steps and the conversation); not set up behaviour and the home warning; Pannier mail jobs with five tries; `pannier:mail test`, `pannier:mail status`, `pannier:reencrypt`; doctor checks; docs/backups.md and cryptography.md updated | A scripted fake server: STARTTLS required and refused when missing, implicit TLS, each auth mechanism, `auto` choosing, a bad certificate refused, timeouts, 4xx temporary and 5xx permanent through Laravel Go's queue, some recipients refused, `SIZE`; credentials absent from the recorded conversation, errors and logs (golden); private and metadata addresses refused at dial time, including a name that resolves to one; a non-SMTP service answered without its bytes; secrets never in props or snapshots; a key change leaving the page usable; env locks; `@mail` refused to `*` and Public; `npm run i18n:check` |
| 2 | `pannier_mail_log` and its recipients; statuses with the `JobFailed` listener; the Log tab; Send again; retention and prune; erasure through ADR 0034's Find a person; `MaxPerHour`; `pannier.MailSent`, `pannier.MailFailed`; `g.Mail()`; SES, `mailer.Postmark`, `mailer.Mailgun`; `Config.Mail.Offer`, `mailer.Logged` | Status through retries to final failure; prune; erasure by address and by submission; the cap releasing jobs; events carry no addresses; each provider's errors classified (HTTP fake) |
| 3 | Backup connection; alerts in the admin, by email through the other connection, and by webhook; the Domain check and `pannier:doctor --network` | Failover order and joined permanence; no alert loop when both connections fail; alert throttling and recovery; webhook SSRF checks; DNS parsing of SPF (lookup count), DKIM and DMARC records with a fake resolver |
| Later | Microsoft 365 and Gmail with OAuth (own ADR); SendGrid, Brevo and others when asked; bodies kept encrypted for a few days; connection pooling; Teams and Discord webhooks; provider bounce and complaint webhooks | — |

**Relative to ADR 0034.** Form notifications need phase 1: without it a site that sends
through SMTP gets nothing, and an unset site would write answers to the log. Phase 1 should land
before or with ADR 0034's phase 1, and is small enough not to delay it; ADR 0034's delivery
rows already show each notification's state, so forms do not wait for the email log. Phase 2
belongs with ADR 0034's phase 2, because erasure must reach the log. Phase 3 can follow when
needed.

## Alternatives considered

- **Keep ADR 0034's answer: ask Laravel Go for SMTP.** Laravel Go removed SMTP on purpose on
  2026-11-26 and takes no issues. Waiting means SMTP never comes, and form notifications
  fail for most self-hosted sites.
- **Document how to write a transport, ship none.** Cheapest, and it keeps mail out of
  Pannier's code, but a site owner cannot write Go, and every site would have its own SMTP
  code with its own TLS mistakes.
- **A mail stack of Pannier's own** (its own message builder and queue). ADR 0034 rejected a
  second mail stack, rightly: it would drift from Laravel Go's checks, views, queue
  encryption and tracing. This record adds transports only.
- **Settings in the environment only** (Directus, Umbraco, Ghost, Payload, Strapi). No secrets
  in the database and nothing to encrypt, but the owner's model is a site owner setting mail
  up without a deploy, and the test and log are needed either way. The environment still
  wins, so operators lose nothing.
- **Settings in the admin only.** Simpler, but operators of several servers, and anyone who
  keeps secrets in a secret manager, need the environment; locked fields serve both.
- **Secrets in the environment only, everything else in the admin.** Safer at rest, but an
  owner on shared hosting cannot set environment variables, which is the Easy WP SMTP case the
  owner named. Encrypting with `APP_KEY` keeps a stolen database file from giving the
  password away; the residual risk (database and key stolen together) is the same as for
  queued mail today.
- **`crypt.Encrypted[T]` columns.** Less code, but an unreadable value fails the whole query,
  so the page could not open to ask for the secret again.
- **Opportunistic STARTTLS** (Umbraco's `StartTlsWhenAvailable`). Works with more old
  servers, but an attacker on the path can strip the offer and read the password.
- **go-mail's `smtp` package now** instead of `net/smtp`. More mechanisms and a debug log,
  for a dependency Pannier does not yet need. Kept in reserve (question 2).
- **Laravel Go's `failover` mailer for the backup connection.** Its list is fixed at start
  and cannot follow the admin.
- **Storing bodies in the log** (Easy WP SMTP's option). Resend works for every email, but
  form answers would escape ADR 0034's retention and erasure.

## Consequences

- Public API added: the `mailer` package (`SMTP`, its options and `SMTPError`, `Secret`,
  later `Postmark`, `Mailgun`, `Logged`), the `pannier`, `smtp`, `postmark` and `mailgun`
  package mailers, `pannier.Config.Mail`, the `@mail` subject and `access.Mail`, the
  environment variables above, `pannier:mail test|status|prune` and `pannier:reencrypt`, the
  `pannier.MailSent` and `pannier.MailFailed` events, `g.Mail()`, the audit event names
  `mail.test_sent` and `mail.log_pruned`, and the tables `pannier_mail_settings`,
  `pannier_mail_connections`, `pannier_mail_log` and `pannier_mail_log_recipients`.
- Pannier stores data encrypted with `APP_KEY` for the first time. Losing or changing the key
  without `APP_PREVIOUS_KEYS` loses the mail secrets (not the mail settings), and the admin
  says so. ADR 0027's note about the key and cryptography.md's inventory change.
- Pannier owns SMTP code, the part of mail with the most network and TLS edge cases. It is
  kept small by reusing `net/smtp` and Laravel Go's message, and tested against a scripted
  server.
- The reference app defaults `MAIL_MAILER` to `pannier`, so a new site's mail is set up in the
  admin; applications built on Pannier choose for themselves.
- Settings change at runtime, so the `pannier` mailer reads them on each send: one small query
  per email.
- Pannier's mail jobs retry over about 2.5 hours; Laravel Go's own queued mail keeps its 70
  seconds. The docs say so.
- ADR 0034 changes in three places when this is accepted: question 10, "Laravel Go has no SMTP
  mailer" in its section 5, and "three times with backoff" for `SendSubmissionMail`.
- What stays free: everything here, in core, with no service of ours.

## Questions for the owner

1. **Ship SMTP in Pannier, replacing ADR 0034's answer to question 10?** Recommended: yes. Laravel
   Go removed SMTP on purpose and takes no issues; building on its transport interface is the
   only way sites that send through SMTP get mail.
2. **`net/smtp` from the standard library, with Pannier's own LOGIN mechanism, and no new
   dependency?** Recommended: yes. Alternative: `github.com/wneessen/go-mail/smtp` v0.8.2 (MIT),
   if XOAUTH2 or SCRAM are needed before the OAuth work.
3. **Settings in the admin and the environment, the environment winning and shown as locked?**
   Recommended: yes. Alternatives: environment only, as the headless CMSs do; or secrets in the
   environment only.
4. **Secrets in the database encrypted with `APP_KEY`, kept in backups as ciphertext, with
   `pannier:reencrypt` for key rotation?** Recommended: yes. It is the first data Pannier encrypts
   at rest, and it changes ADR 0027's note about the key.
5. **The reference app defaults `MAIL_MAILER` to `pannier`, and Pannier reads Laravel's old SMTP
   variable names (`MAIL_HOST`, …)?** Recommended: yes to both; familiar names, and the admin
   works on a new site with no configuration.
6. **When mail is not set up in production: send nothing, record it as not sent with Send again,
   and warn, rather than write to the log?** Recommended: yes; the log would hold form answers.
7. **A new `@mail` subject, not covered by `*`, granted to full access only?** Recommended: yes.
   Alternative: fold it into `@roles` or `@users` (fewer subjects, but unrelated rights).
8. **Private, loopback and link-local SMTP hosts allowed only through the environment, metadata
   addresses never?** Recommended: yes. A relay on localhost is common, and its operator can set
   one variable; an admin account should not be able to probe the network.
9. **An email log without bodies, kept 30 days, with Send again only for Pannier's own emails?**
   Recommended: yes. Alternative: keep bodies encrypted for 7 days so every email can be sent
   again, at the cost of form answers outside ADR 0034's retention.
10. **Providers: Resend in phase 1; SES, Postmark and Mailgun in phase 2; others when asked;
    Microsoft 365 and Gmail OAuth with their own ADR?** Recommended: yes.
11. **Pannier's mail jobs retry five times over about 2.5 hours, changing ADR 0034's three
    tries?** Recommended: yes. Laravel Go's own queued mail keeps its 70 seconds, which we
    document.
12. **Alerts in the admin always, by email only through the other connection, and by a
    Slack-compatible webhook; no SMS?** Recommended: yes.
13. **Where on the roadmap?** Recommended: Milestone 2, phase 1 before or with ADR 0034's phase
    1, phase 2 with ADR 0034's phase 2, phase 3 after.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above. In particular Pannier ships its own
SMTP transport (on `net/smtp`, no new dependency), which replaces ADR 0034's answer to its
question 10; settings live in the admin and the environment, the environment winning; secrets
are encrypted with the app key and kept as ciphertext in backups (amending ADR 0027's note on
the key and the inventory in docs/security/cryptography.md when built); `@mail` is a new subject
for full access only; Pannier's mail jobs retry five times over about 2.5 hours (amending ADR
0034's three). Phase 1 lands before or with ADR 0034's phase 1, in Milestone 2.

## Note, 2026-12-09: phase 1 moves to Milestone 1, with ADR 0038

Phase 1 (the SMTP transport, the `pannier` mailer, the Mail tool and the test email) moves from
Milestone 2 to Milestone 1, because invites and password reset
([ADR 0038](0038-accounts.md), proposed) need mail before a client site can go live. It lands
before ADR 0038's phase 1b. Phases 2 and 3 stay in Milestone 2 as decided. If ADR 0038 is
accepted as proposed, its emails that carry a link (invitations, reset links) are queued with
Laravel Go's encrypted `mail.Queue` and its three tries, an exception to section 4, because the
link's secret is stored only as a hash and cannot be rebuilt by a Pannier job.

## Note, 2026-12-09: phase 1 built

Phase 1 is built as decided, with these details settled while building it:

- **No role change in the migration.** Full-access roles are super roles, which hold every
  subject already, `@mail` included, so the migration creates the two tables only.
- **The status line has no "last email sent"** yet: Pannier records nothing per email before
  the email log (phase 2), and a write on every send only for that line was not worth it.
- **STARTTLS by hand.** `net/smtp`'s own `StartTLS` would hide the rest of the conversation
  from the recorder, so the transport sends `STARTTLS` itself and starts a new client on the
  encrypted connection; the mechanisms (PLAIN, LOGIN, CRAM-MD5) are Pannier's, which refuse a
  password over a plain connection to a host that is not loopback before any is sent.
- **Refused settings are permanent errors** besides 5xx replies and certificate errors: no
  STARTTLS offered, a private or metadata address, a password refused over plain text, no
  sign-in method in common, a message over `SIZE`, and an email that some recipients
  refused (it went to the others; sending again would send it twice).
- **`pannier:doctor`** does not yet check for a queue worker seen while mail jobs wait: Pannier
  has no mail jobs of its own until ADR 0038 phase 1b and ADR 0034. The options for them are
  `mailsettings.JobOptions` and `mailsettings.Settle`.
- The test email's own text is English; the emails of ADR 0038 bring the recipient's
  language.

## Note, 2026-12-09: failed jobs on the `sync` queue

Found while building ADR 0042 phase 1b (see its note of this date): on the `sync` queue,
Laravel Go v0.3.0 never dispatches `queue.JobFailed`, and inside a transaction
`mail.To(…).Queue(…)` returns nil because the dispatch waits for the commit. A job's own
`Failed` method does run on `sync`. So phase 2's email log cannot rely on `JobFailed`
alone: Pannier's own mail jobs record failure in `Failed`, and sends that go through
Laravel Go's `laravel.mail.deliver` record it at the call site when the connection is
`sync` (`mailsettings.DeliveredOnSync`), as the notifications already do.

## Note, 2026-12-10: phase 2 built

Phase 2 is built as decided, with these details settled while building it, for the owner
to review:

- **No new dependency.** Laravel Go's `mail/ses` transport already signs with AWS
  Signature Version 4, so Pannier builds it from the admin's region, keys and
  configuration set (empty fields fall back to Laravel Go's AWS settings, so an IAM role
  works). `mailer.Postmark` and `mailer.Mailgun` use Laravel Go's HTTP client.
- **Storage.** `pannier_mail_log.id` is the email's ID for an application's email (stable
  across `laravel.mail.deliver`'s tries); Pannier's own jobs render the email again on
  each try, so their rows get their own UUIDv7 and a `source`
  (`submission_mail:<row id>`, `test:<email id>`) that ties the tries to one row and lets
  Send again rebuild it. `connection` is the role and kind (`primary:smtp`), or
  `mailer:<name>` for `mailer.Logged`, `log` for a local site without settings and `none`
  when mail is not set up. `pannier_mail_connections` gains `region` (SES, Mailgun); the
  other provider fields reuse columns: `host` holds SES's configuration set, Postmark's
  message stream, Mailgun's domain or the offered mailer's name, and `username` SES's
  access key ID. The secrets are `ses_secret`, `postmark_token` and `mailgun_key` in
  versions, as `{"set": true}`. No environment variables lock the new providers' fields.
- **`Mail.MaxPerHour`: 0 means the default (500); a negative value turns the cap off**,
  as `Forms.RateLimits` does, because Go's zero value cannot mean both. Checked in Laravel
  Go v0.3.0's worker: a rate limit's release counts as one of the job's tries ("as if
  Release had been returned"), so application mail over the cap through
  `laravel.mail.deliver` (three tries) can fail rather than wait; the docs say so. The
  alert of section 6 is phase 3.
- **Events.** `pannier.MailFailed.Err` is a `*pannier.MailError` with a reason code
  (`not_set_up`, `refused`, `cap`, …), not the transport's error, whose text may quote a
  server's reply with an address. `MailFailed` is dispatched for each failed try, with
  `Final` on the last one (from the transport, the job's `Failed`, or the
  `queue.JobFailed` listener, which now marks the rows of any job that sent mail).
- **`mailer.Logged`** finds the log as a service implementing the new `mailer.Logger`
  interface (`laravel.ServicesOf`), so `mailer` still imports nothing of Pannier's; it now
  imports Laravel Go's root package and HTTP client. Provider message IDs reach the log
  through `mailer.Receipt`; Postmark's and Mailgun's are recorded, SMTP's queue ID is not
  (`net/smtp` does not return the last reply) and SES's is not (Laravel Go's transport
  does not expose it).
- **`Config.Mail.Offer`** is a list of names in `Options.Mailers`; the pannier transport
  hands the rendered email to `mail.Use(name).SendEmail`. A mailer listed there should not
  also be wrapped with `mailer.Logged`, or its emails are logged twice.
- **The local API** is `g.Mail()` (as the user signed in to the admin in the context) and
  `Content.Mail()` (`g.As(p).Mail()`, `g.System(name).Mail()`), with `Status`, `Test` and
  `Log()`, a builder with `Status`, `Between`, `Recipient`, `Mailable`, `Limit`, `Offset`
  and `Get`. `MailLogEntry` and `MailLogPage` alias the log's internal types.
- **Test emails are in the log** (`pannier.TestEmail`), and Send again on one runs the test
  again to its first recipient. The home page counts failed and not-sent emails of the
  last 24 hours for `@mail` readers.
- The reference app's seeded contact form has a notification rule, and its seeder sends
  the sample submissions' notifications at once (`queue.DispatchSync`), so the Log tab has
  rows in the browser tests without a worker.

The owner accepted the phase 2 decisions above on 2026-12-10, including `MaxPerHour = 0` as
the default of 500 (a negative value turns the cap off) and a release over the cap counting
as one of a job's tries; the latter is to be raised with Laravel Go.

## Note, 2026-12-10: phase 3 built

Phase 3 is built as decided, with these details settled while building it, for the owner
to review:

- **Storage.** The backup is a row of `pannier_mail_connections` with the role `backup`.
  `pannier_mail_settings` gains `alert_to` (the alert addresses, one per line, at most 10),
  `alert_webhook` (the URL, encrypted like the other secrets, `{"set": true}` in versions),
  `alerts_on` (read as "send alert emails"; alerts in the admin cannot be turned off) and
  `dkim_selector` (the selector the Domain check reads, so `pannier:doctor --network` can use
  it too). A new table, `pannier_mail_alerts`, keeps one row per cause (`open`, the count
  since the last alert, the total, `opened_at`, `alerted_at`, `resolved_at`), so every
  server throttles alike; two servers counting at once are kept apart by a conditional
  update. In versions the backup's fields carry the prefix `backup_` (`backup_kind`,
  `backup_smtp_password`).
- **The backup is used only while a primary exists**, and no environment variable sets its
  fields; its host may be private only with `PANNIER_MAIL_PRIVATE_HOSTS=allow` (`MAIL_HOST`
  allows it for the primary only). A primary whose secret cannot be read is skipped for the
  backup. Both failing returns `mailsettings.FailoverError`, permanent only when both errors
  are and "not set up" only when both are; its reason code is the backup's.
- **Causes.** Besides the four of section 6 (failed for good, `not_sent` in production, the
  cap, an unreadable secret), **the backup taking over** is a cause of its own
  (`failover`): the email was sent, so it is not a failure, but the primary is broken, and
  this is the alert that section 6 sends "through the backup". A success through the
  primary closes every cause; through the backup, only failed, not sent and the cap.
- **In the admin**, as ADR 0042 says: failed for good stays `mail.failed` where it is seen
  today; mail not set up and an unreadable secret stay the home page's warning (states, not
  events); the backup taking over and the cap are a new notification kind, **`mail.alert`**
  (a public name), coalescing per cause and day. The Alerts tab lists each cause, and its tab
  shows how many are open.
- **Alert emails** go out at once, in the send that raised them (not queued), one per
  language with the other recipients in Bcc, through the other connection only; none about
  the cap (it would wait behind the cap) and none when both connections failed. They are in
  the email log as `pannier.MailAlert` and dispatch `pannier.MailSent` like any email; their
  failure raises nothing. The webhook's text is in the site's default language.
- **The Domain check** reads the settings' From domain, else `MAIL_FROM_ADDRESS`'s, through
  `mailsettings.Resolver` (the standard library's resolver; tests use a fake). It runs when
  the tab asks (`POST /admin/mail/domain/check`, 20 a minute per person), not on every page
  load of the Mail tool. SPF counts `include`, `a`, `mx`, `ptr`, `exists` and `redirect`
  through nested records, once per name, and does not follow macros. The providers' SPF
  includes (`amazonses.com` for SES and Resend, `spf.mtasv.net`, `mailgun.org`) and
  Resend's DKIM selector (`resend`) are from memory, not re-checked; a missing provider
  include is a note, not a problem, because the providers send with their own return path.
  DMARC falls back to parent domains down to two labels, without a public suffix list, so a
  subdomain of `example.co.uk` may read `_dmarc.co.uk`. `pannier:doctor --network` reports
  the check's problems as warnings, not failures.

The owner accepted the phase 3 decisions above on 2026-12-10.

## Note, 2026-12-10: a stricter address guard (security review)

The guard in `internal/netguard`, shared with the webhooks (ADR 0045), let some ranges that
are not public through. It now always refuses `0.0.0.0/8`, `240.0.0.0/4` (with
`255.255.255.255`) and IPv4-compatible `::a.b.c.d`; refuses `192.0.0.0/24`,
`198.18.0.0/15`, `fec0::/10` and local-use NAT64 `64:ff9b:1::/48` unless private hosts are
allowed; checks a NAT64 (`64:ff9b::/96`), 6to4 or Teredo address by the IPv4 address it
reaches; and counts the ECS task credentials (`169.254.170.2`) and EKS Pod Identity
(`169.254.170.23`, `fd00:ec2::23`) endpoints as metadata, always refused, as the docs
already said of "metadata". The Mail tool's check of a host typed in the admin now uses the
same rules instead of its own shorter list.
