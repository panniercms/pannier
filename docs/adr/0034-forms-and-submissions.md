# 34. Forms and submissions

Status: Accepted, 2026-12-09, with the owner's changes to permissions and captcha (see
"Owner's decisions" at the end). Builds on collections as values
([ADR 0003](0003-collections-are-runtime-values.md)), versions ([ADR 0007](0007-versions.md)),
extension points ([ADR 0016](0016-extension-points.md)), the delivery API and its system keys
([ADR 0023](0023-delivery-api.md), note of 2026-12-08), drafts
([ADR 0024](0024-drafts-and-publishing.md)), blocks ([ADR 0025](0025-repeatable-groups-and-blocks.md)),
backups ([ADR 0027](0027-backup-and-restore.md)), localisation
([ADR 0029](0029-content-localisation.md)), the local API and hooks
([ADR 0030](0030-local-api-and-hooks.md)), the audit log and roles
([ADR 0031](0031-releases-reviews-and-audit.md)) and record URLs
([ADR 0033](0033-seo.md)). Depends on the webhooks of Milestone 2 for one phase.

## Context

The owner wants forms that site visitors fill in: a contact form, a newsletter sign-up, a job
application. Editors build them in the admin, read what comes in, and get an email when it
does. Payload, Umbraco and Sanity are the comparison, parity is the bar, and it ships free.
It must work headless (a front end on another host, REST only) and monolithic (the Go
application renders its own pages through the local API).

A form is the first place Pannier accepts writes from people who are not signed in. That
changes the risks: spam, floods, mail abuse, files from strangers, and personal data that the
law says must be deleted on time and on request. Most of this record is about those. ADR 0023
kept the Public role read-only and said anonymous writes "need rate limits and spam checks
and get their own ADR"; this is that record, and the Public role stays read-only.

### What exists today

Found in the code on 2026-12-09:

- **Field kinds** (`schema/field.go`): text, long text, slug, select, boolean, integer,
  decimal, date, date-time, relation, relations, rich text, media, JSON, email, URL, colour,
  group and blocks. `schema/validate.go` checks values against a `*schema.Collection`, which
  is a value built at run time (ADR 0003), not generated code.
- **Blocks** (ADR 0025): a list of items, each one of several block types with sub-fields,
  stored as JSON, edited in the admin as foldable cards with add, reorder, duplicate and
  remove. A blocks field may be localized as a whole: each locale has its own list
  (ADR 0029). `schema.Localized` on a sub-field is refused.
- **Private fields** (`schema.Private`) are left out for the Public role.
- **Roles** have subjects (a collection, `*`, `@users`, `@roles`, `@media`, `@audit`) and
  actions. `*` does not cover `@users`, `@roles` or `@audit`.
- **The audit log** (`audit/`): `pannier_audit` with events such as `auth.signed_in` and
  `audit.exported`, a structured log line per event, a daily prune, `Config.AuditIPs`
  (`full`, `truncated`, `off`), and a restore that saves the history written after the backup
  to a JSON Lines file.
- **Hooks** (`Config.Hooks`): `BeforeWrite`, `BeforeCommit` and `AfterWrite`, per collection
  or for the media library (`access.Media`), with `Ops`. `pannier.Changed` and the other events
  run on Laravel Go's event dispatch after the outermost commit. ADR 0030 fixed the webhook
  event names and said webhooks go through an outbox written in `BeforeCommit` position.
- **Media** (`store/media.go`): files on a Laravel Go disk (default `public`), types judged
  from the file's bytes, SVG and HTML refused, 16 MiB by default. There is no private disk
  in use yet.
- **Rate limits**: guests 120 requests a minute per IP on the API; sign-in throttled with
  `rate.Hit`.
- **Scheduled tasks**: `pannier:publish-due` every minute, `pannier:audit prune` daily at 03:15.
- **Queues**: the Docker image and `.env.example` set `QUEUE_CONNECTION=sync`.

### What Laravel Go v0.3.0 already gives

Read in its bundled docs and source (`go.laravel.com@v0.3.0`), 2026-12-09:

- **Mail** (`docs/mail.md`). Mailers `resend`, `ses`, `log` (the default) and `failover`, plus
  transports an application writes. `Queue` renders the email at once, encrypts it with
  `APP_KEY`, and a worker retries it three times; queued from a transaction, it waits for the
  commit. Addresses are checked with `net/mail`; names with line breaks or control characters
  are refused (`checkLine`); the subject and custom headers are Q-encoded. Mail views are
  `html/template`, with a generated plain text part. **There is no SMTP mailer.**
- **Queues** (`docs/queues.md`): `database`, `redis`, `sqs`, `cloud`, `sync`, `discard`;
  jobs dispatched in a transaction wait for the commit and are dropped on rollback.
- **Rate limiting** (`docs/rate-limiting.md`): `rate.Attempt` with several limits, named
  buckets, global limits (`Globally`), a 429 with `Retry-After`.
- **CSRF** (`docs/csrf.md`): the `web` group checks `Sec-Fetch-Site`, then the session token;
  `{{csrfField}}` in views. Routes under `/api` are not checked.
- **CORS** (`docs/routing.md`): `HandleCORS` lets any origin call `api/*` by default.
- **Validation** (`docs/validation.md`): rules on Go structs. Forms built in the admin have no
  struct, so Pannier validates with its own schema code. What Laravel Go does give is the web
  side: `web.InvalidErrors(validation.Errors)` redirects a browser back with the errors and
  the old input flashed, and views read them with `error` and `old`. JSON clients get a 422.
- **Files** (`docs/filesystem.md`): the `local` disk is private (`storage/app/private`);
  temporary URLs; S3 and Laravel Cloud disks.
- **Packages** (`docs/packages.md`): namespaced views (`pannier::form`) that an application
  overrides by copying them to `resources/views/vendor/pannier/`; `ViewFuncs` receive the
  render's `ctx`, so a view function can read the request.
- **HTTP client** with timeouts and retries, for captcha checks.
- **Encrypted columns** (`crypt.Encrypted[T]`), not used here (see Alternatives).

### What others do

Read on 2026-12-09 where a link is given; the rest is from memory and marked so.

- **Payload, Form Builder plugin** ([docs](https://payloadcms.com/docs/plugins/form-builder)).
  Adds a `forms` and a `form-submissions` collection. Fields are blocks: text, textarea,
  select, radio, email, state, country, checkbox, number, message, date, payment and upload
  (the last three off by default). Confirmation is a message or a redirect to a document of
  the collections listed in `redirectRelationships`. Emails take `{{field_name}}`, `{{*}}` and
  `{{*:table}}`, with a `beforeEmail` hook. Anyone may create a submission; reading needs
  access. Payment is a field plus a `handlePayment` function you write. *Good:* editors build
  forms, submissions are in the same database, blocks make the builder cheap. *Weak:* the docs
  do not describe checking submitted values against the form on the server, and say nothing
  of spam; the `forms` collection is readable by anyone by default, so the docs warn to lock
  the email settings; no retention or erasure.
- **Umbraco Forms** ([docs](https://docs.umbraco.com/umbraco-forms),
  [security](https://docs.umbraco.com/umbraco-forms/developer/security)). A **paid** add-on, or
  part of Umbraco Cloud. Many field types, file upload, reCAPTCHA v2, v3 and Enterprise,
  conditional logic, "workflows" (send an email, post to a URL and others) run on submit or
  approval, entries with export and a recycle bin, per-form and per-user permissions
  (view, edit, delete entries), and a *sensitive data* flag per field that hides values from
  users without the right. A headless/AJAX mode exists. Scheduled deletion of old entries is
  a setting (from memory, not found in the index). *Good:* the most complete of the four, and
  the sensitive flag. *Weak:* paid, and its workflow model is large.
- **Sanity** ([webhooks](https://www.sanity.io/docs/webhooks)). No forms. Sites use a form
  service (Formspree, Netlify Forms, Basin; from memory) and, when they want the data in the
  Content Lake, a function that writes it. Webhooks are signed with a shared secret, carry an
  idempotency key, retry twice 30 seconds apart. *Good:* nothing personal in the CMS. *Weak:*
  data in another service, at another price, outside the CMS's roles and history.
- **Directus** ([access control](https://directus.com/docs/guides/auth/access-control)). A
  collection with `create` granted to the Public role, validation as filter rules, and Flows
  to send an email (Flows from memory). *Weak:* the docs warn that granting public `read`
  exposes every item; no spam, retention or erasure.
- **Strapi** (from memory; its forms page could not be reached). No official form builder;
  the usual answer is a collection type with public `create` plus a plugin or a lifecycle hook
  for email. Same gaps as Directus.

What all of them leave out in core: spam protection beyond a captcha, retention, erasure by
person, and a clear line between "content" and "a stranger's personal data". That is where
Pannier can be better, because it already has roles with reasons, an audit log, scheduled
tasks and a private disk in the framework.

## Decision

Forms are content; submissions are not. A form is a record of a collection Pannier provides,
edited and published like any other. A submission is a row in Pannier's own tables, private by
default, never versioned, deleted on a schedule, and every read of it is recorded.

### 1. Forms are records of an opt-in collection

An application adds the collection, as it adds redirects in ADR 0033:

```go
Collections: []*schema.Collection{Authors, Articles, Pages, Settings, pannier.Forms()},
```

`pannier.Forms()` returns an ordinary `*schema.Collection` named `forms`, with `Drafts: true`.
Being a collection gives forms the admin editor, versions, history and restore, drafts and
scheduled publishing, Duplicate, localisation, the roles matrix ("may edit forms"), REST,
backups and the audit log, with no second implementation. The name `forms` is fixed, because
endpoints, hooks and the admin name it; `submissions` becomes a name no collection may take.

| Field | Kind | Notes |
| --- | --- | --- |
| `title` | text, required | the form's name in the admin; may be shown as a heading |
| `slug` | slug of `title`, unique, not localized | the handle code uses (`Forms().Get(ctx, "contact")`) |
| `fields` | blocks (section 2) | the questions, in order |
| `submit_label` | text | default "Send" in the visitor's messages (section 9) |
| `confirmation` | select: `message`, `redirect` | default `message` |
| `confirmation_message` | rich text | shown after a successful submit |
| `redirect_record` | text, `collection:id` | a record with a URL (ADR 0033's `to_record` shape and picker) |
| `redirect_url` | URL | used when no record is chosen |
| `status` | select: `open`, `closed` | a closed form is still shown, with `closed_message`, and refuses submissions |
| `closes_at` | date-time | closes the form at that time without an edit |
| `closed_message` | rich text | |
| `honeypot` | boolean, default true | section 4 |
| `captcha` | boolean | shown only when a provider is configured (section 4) |
| `retention_days` | integer, default 180, private | section 7 |
| `notifications` | group, private | section 5 |
| `send_confirmation` and its fields | private | section 5 |

Fields marked private are left out of every response a visitor can get (the Public role, and
the definition endpoint), so recipient addresses and settings never reach a browser. The other
fields are ordinary columns (ADR 0004), so the table of forms can filter and sort them.

**Why data, not code.** Every product the owner compares with lets editors build forms, and a
new contact form should not need a deploy. Developers keep control where it matters: they
decide whether forms exist at all (`pannier.Forms()`), who may build them (roles), and add
behaviour with hooks keyed by the form's slug (section 6).

**Why drafts.** An editor changing a live form should not change what visitors fill in until
it is published, and each published version is the version a submission answers (section 3).

**A page links to a form** with an ordinary relation, or a block that holds one:

```go
schema.Relation("form", "forms")                                     // a page with one form
var FormBlock = &schema.Block{Name: "form", Fields: []*schema.Field{schema.Relation("form", "forms")}}
```

Expanding the relation follows the reader's permissions as usual (ADR 0023), so a visitor
gets the ID unless the Public role may read forms. Front ends and templates get what they
need to render a form from the definition (section 8), not from the raw record.

**Deleting a form** that has submissions is refused with the count, offering "Close the form"
instead, or "Delete the form and its 42 submissions" for someone who also has `delete` on
`@submissions`. That deletion is recorded (section 7).

### 2. The field blocks

Each question is one block. Every block type has the same first sub-fields:

| Sub-field | Notes |
| --- | --- |
| `name` | the key the value is stored under: snake_case, starts with a letter, at most 63 characters, unique in the form. It must not change once the form has submissions (refused, with "Add a new field instead"). |
| `label` | required |
| `help` | shown under the input, linked with `aria-describedby` |
| `required` | boolean |
| `error_message` | optional; replaces the default message for this field |

The block types of phase 1, and how each is checked on the server:

| Block | Extra sub-fields | Value and check |
| --- | --- | --- |
| `text` | `placeholder`, `max_length` (default 200, at most 1,000), `autocomplete` | a string, as `schema.Text` with `Max` |
| `email` | `placeholder` | as `schema.Email`; the address is also indexed for erasure (section 7) |
| `textarea` | `placeholder`, `max_length` (default 5,000, at most 20,000) | as `schema.LongText` |
| `number` | `min`, `max`, `decimals` (0 to 4) | as `schema.Integer` or `schema.Decimal`, sent as a string when decimal (ADR 0019) |
| `select` | `options` (a group of `value` and `label`), `display` (`dropdown`, `radio`, `checkboxes`) | one of the values; with `checkboxes`, a list of distinct values |
| `checkbox` | `default` | a boolean; `required` means it must be ticked |
| `date` | `min`, `max`, `not_in_past` | as `schema.Date` |
| `consent` | `text` (rich text with links, such as "I agree to the [privacy policy]") | must be `true` when required; never ticked in advance (the definition refuses a default). The stored value records the text as shown (section 7) |
| `message` | `text` (rich text) | no input and no value; text between questions |

File uploads are a later block type, `file` (section 10). Hidden fields filled from the page,
phone numbers with a format, countries, and anything that runs logic are Later (section 14).

**One set of rules.** A published form version compiles to a `*schema.Collection` that is
never registered and has no table (ADR 0003 makes this cheap), and submissions are validated
with `schema/validate.go`. Messages, limits and the meaning of "required" are then the same
as everywhere else in Pannier. The one rule the schema lacks, several values of a select, is
added to the compiler as a list of select values, tested on its own.

**Checks on the form itself**, in a built-in `BeforeWrite` hook on `forms` (so the admin
shows them on the field): unique `name`s; no name changed or reused with another kind once
submissions exist; select values unique and at most 200 options; at most 100 fields; `min`
not above `max`; a consent field not ticked in advance; `send_confirmation` naming an email
field of the form; a redirect that is either a record or a URL, not both.

### 3. Versions of a form, and what a submission records

Forms have drafts, so visitors always see the published copy, and each publish has a version
number (ADR 0024). A submission records the form's ID and the **version it answered**
(`form_version`). The admin shows a submission with the labels of that version, read with the
existing `?version=` (ADR 0007), so renaming a label later does not change what the visitor
was asked.

Across versions, a submission's values are keyed by field `name`. The submissions table shows
one column per name ever used, labelled from the newest version that had it; values of fields
since removed are shown under "No longer on the form". Because a `name` cannot change once
there are submissions, a column always means one question.

### 4. The public submit endpoint

```
GET  /api/v1/forms/{id-or-slug}/definition?locale=el
POST /api/v1/forms/{id-or-slug}/submissions?locale=el     application/json, or multipart with files (phase 4)
```

Both are public for a published form, whatever the Public role says: accepting submissions is
the point of a form, and its definition tells nothing the page would not show. Both answer 404
for a form never published. Under a monolith the same handler serves the application's web
route (section 8).

**What happens on submit**, in one transaction, in the order of the write path (AGENTS.md):

```
rate limit                       429 before any work
size limit and parse             413 or 422
permission                       the form is published and open (409 "This form is closed." otherwise)
origin check                     403 when Forms.Origins is set and Origin is not in it
captcha                          when the form asks for one (below)
validate                         against the published version: unknown keys, kinds, rules
BeforeWrite hooks                may change values, refuse, or mark as spam (section 6)
database checks                  idempotency key
write                            pannier_submissions, its email index, its mail rows, the webhook outbox
BeforeCommit hooks
commit                           then mail jobs, events and AfterWrite hooks
```

The answer:

```json
201 Created
{"id": "0193…", "_form": "0192…", "_form_version": 4, "_created_at": "2026-12-09T10:00:00Z",
 "confirmation": {"type": "message", "message": {"type": "doc", "…": "…"}, "html": "<p>Thank you…</p>"}}

201 Created
{"id": "0193…", "…": "…", "confirmation": {"type": "redirect", "url": "https://example.com/thanks"}}

422 Unprocessable Entity
{"message": "The email field must be a valid email address. (and 1 more error)",
 "errors": {"email": ["The email field must be a valid email address."], "topic": ["Choose one of the options."]}}
```

Errors are keyed by field `name`, as every 422 in Pannier is.

**Spam is answered like success.** A submission caught by the honeypot or marked as spam by a
hook gets the same 201 and confirmation, so a bot learns nothing. It is stored with status
`spam` and its reason, sends no email and no webhook, and is deleted after 30 days
(`Forms.SpamRetention`), so a real message caught by mistake can be found and released.

**Honeypot** (on by default per form). The definition names an extra text input that a person
never sees (hidden with CSS and `aria-hidden`, `tabindex="-1"`, `autocomplete="off"`); filling
it marks the submission as spam. Its name is derived from the form's ID, so it differs per
form and a bot cannot learn one name for every Pannier site. It is a filter for simple bots,
not a defence; the docs say so.

**Rate limits** with `rate.Attempt`, in buckets of their own, from the cache store:

| Limit | Default |
| --- | --- |
| per IP address and form | 5 a minute and 30 an hour |
| per form, all addresses (`Globally`) | 300 an hour |
| per IP address, all forms | 60 an hour |

`Forms.RateLimits` changes them. The guest API limit (120 a minute) applies as well. With
several servers the cache store must be shared, as for sign-in (docs/security/accounts.md).
A token with `@submissions` `create` (imports, tests) is not limited by the form limits.

**Captcha: Cloudflare Turnstile first, other providers too, off by default.** Configured
once in Go with keys from the environment. Turnstile is the one the docs and the sample app
show (owner's choice); hCaptcha and reCAPTCHA (v2 and v3, with a score threshold) are built
in as well, and any other provider implements a small interface:

```go
Forms: pannier.FormsConfig{
	Captcha: pannier.Turnstile{SiteKey: os.Getenv("TURNSTILE_SITE_KEY"), Secret: os.Getenv("TURNSTILE_SECRET")},
	// or pannier.HCaptcha{…}, pannier.ReCAPTCHA{…, MinScore: 0.5}
},

// Any other provider.
type Captcha interface {
	Provider() string // the name in the definition, such as "turnstile"
	SiteKey() string
	Field() string    // the form field the widget fills, such as "cf-turnstile-response"
	Verify(ctx context.Context, token, ip string) (bool, error)
}
```

The docs say plainly that reCAPTCHA sends visitors' data to Google, so a site that picks it
names it in its privacy notice.

Without a provider, the form's `captcha` box is hidden and nothing talks to a third party. With
one, a form that ticks the box puts the provider and site key in its definition; the submit
handler sends the token the provider's widget adds (`cf-turnstile-response`,
`h-captcha-response` or `g-recaptcha-response`) to the provider's verify endpoint with Laravel Go's HTTP client, a
5-second timeout and the visitor's IP. A failed check is a 422 on `_captcha` ("Please confirm
you are not a robot."), and nothing is stored. If the provider cannot be reached, the
submission is stored as spam with the reason "captcha unavailable" rather than lost. Secrets
stay in the environment, never in the database.

**CSRF.** The API route carries no cookie-based identity: the API uses tokens, and an
anonymous submission has nothing for a forged request to borrow. So the API route needs no
CSRF token, which is what lets a front end on any host post to it. The monolith's route is in
the `web` group and gets Laravel Go's CSRF check (section 8). The submit handler ignores
any session cookie that reaches the API route, so it can never act as a signed-in user.

**CORS.** Laravel Go answers cross-origin requests for `api/*` from any origin by default,
which is what headless sites need. `Forms.Origins` (a list) refuses a browser submission whose
`Origin` header is not listed, so another site cannot embed your form. It stops browsers only;
a script can send any `Origin`, so it is not a defence against bots, and the docs say so.

**Idempotency.** A client may send `Idempotency-Key` (the monolith's form sends a random
`_idempotency` value per page view). It is unique per form; a repeat with the same key returns
the first submission's 201 again and stores nothing. A double click therefore sends one email.
Keys live as long as their submission.

**Size limits**, checked before parsing where possible (`http.MaxBytesReader`, which Laravel Go
turns into a 413):

| Limit | Default | Setting |
| --- | --- | --- |
| request body without files | 64 KiB | `Forms.MaxBody` |
| any one value | the field's `max_length`, else 1,000 characters | per field |
| unknown keys | refused with a 422 naming the key | |
| fields per form | 100 | |
| request with files | the sum of the file limits plus 64 KiB | phase 4 |

Keys Pannier knows besides the fields: `_locale`, `_idempotency`, `_token` (CSRF, monolith),
the honeypot's name and the captcha provider's response key.

**What is stored with the values**: the locale, the page the form was on (the `Referer` or a
`_page` value, **without its query string**, which often holds tracking IDs or an email), the
IP address as `Forms.IPs` says (`truncated` by default: IPv4 to /24, IPv6 to /48, the same
code as `Config.AuditIPs`), and the user agent cut at 255 characters.

### 5. Email

**Notifications to editors.** `notifications` is a group, so a form may have several rules
(sales and support, say). Each has:

| Sub-field | Notes |
| --- | --- |
| `to` | one or more addresses, required |
| `subject` | text with placeholders; default "New submission: {form}" |
| `reply_to_submitter` | boolean, default true: Reply-To is the form's first email field, so an editor answers with one click |
| `include_values` | boolean, default true; sensitive fields are never included (section 7) |
| `only_when` | Later: a condition on a select value ("topic is Sales") |

**A confirmation to the submitter** is off by default. Turned on, it names the email field to
send to, a subject and a rich text body, and `include_values` (default **off**). It is the one
place a form sends mail to an address a stranger typed, which makes it a way to send mail to a
victim with text of the attacker's choosing. So:

- The body and subject are written by editors; submitted values appear only through
  placeholders, and in the subject only if the editor puts one there.
- At most 3 confirmations an hour to one address, and 100 an hour per form (both settings).
- None for spam.
- `pannier:doctor` warns about a form that sends confirmations without a captcha.

**Placeholders**, the same single-brace style as ADR 0033's title template: `{name}` for any
field, `{form}`, `{site}`, `{date}`, and `{answers}` for a table of every answer with its
label. They are replaced once; a value that contains `{email}` is not expanded again. They are
not Go templates: editors never write code that runs.

**Safe rendering.** The body is rendered by a Pannier mail view (`pannier::mail.submission`,
overridable like any package view) with `html/template`, so every value is escaped; rich text
goes through `richtext.HTML`. Laravel Go writes the plain text part. In the subject and the
display name of Reply-To, Pannier replaces line breaks and other control characters with a
space and cuts the result at 200 characters; Laravel Go already refuses control characters in
names and Q-encodes subjects, so this is defence in depth and keeps subjects readable.
Addresses come only from email fields, which `schema.Email` has already checked, and Laravel
Go checks them again with `net/mail`.

**Sending through the queue, by ID.** For each email the submit transaction writes a row in
`pannier_submission_mail` and dispatches a Pannier job, `SendSubmissionMail{ID}`, which waits
for the commit (Laravel Go does this). The job loads the submission when it runs, renders and
calls `mail.Send`, and records `sent` or `failed` with the provider's error on the row. Pannier
does not queue the rendered mail itself (`mail.Queue`), for two reasons: a submission erased
before the job runs then sends nothing, and the jobs table never holds a copy of the values.
The job retries three times with backoff; the submission's page in the admin shows each email's
state with **Send again**, and the home page lists failed notifications, because a lost lead
is the complaint people make most about form plugins.

**Mail settings** are Laravel Go's: `MAIL_MAILER`, `MAIL_FROM_ADDRESS`, `MAIL_FROM_NAME`,
`MAIL_QUEUE_CONNECTION`. Mail is always from the configured sender; a form cannot set From,
which would fail SPF and DMARC. `pannier:doctor` warns, in production, when a form sends mail
and the mailer is `log` (which also writes the values to the application log), when the queue
is `sync` (no retry after a crash), and when `MAIL_FROM_ADDRESS` is Laravel Go's default.

**Laravel Go has no SMTP mailer in v0.3.0.** Many self-hosted sites send through SMTP. Pannier
does not write its own SMTP transport in core: mail is Laravel Go's job, and a second mail
stack would drift from it. The docs show Resend and SES, and an application that needs SMTP
can write a transport, which Laravel Go documents. We raise SMTP with Laravel Go upstream
(question 10).

### 6. Hooks, events and webhooks

**Hooks.** Submissions get hooks the way the media library did in ADR 0030, under a new
subject constant:

```go
pannier.Hook{
	Name:       "crm",
	Collection: access.Submissions,           // "@submissions"; Event.Form says which form
	Ops:        []version.Op{version.Created},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		if e.Form.Slug != "contact" {
			return nil
		}
		if looksLikeSpam(e.Values) {
			return store.MarkSpam("keyword list") // stored as spam, answered as success
		}
		return nil
	},
	AfterWrite: func(ctx context.Context, e store.Event) { /* push to a CRM through a queued job */ },
}
```

- `Ops`: `create` (a visitor's submission), `update` (status changes by editors), `delete`
  (manual, retention or erasure). `Event.Collection` is the compiled form (section 2),
  `Event.Form` holds its ID, slug and version, and `Event.Files` gives a read-only view of
  uploads in phase 4 (as for media).
- `BeforeWrite` may change values (validated again), refuse with `store.Invalid(field, msg)`
  (a 422 on that field), or return the new `store.MarkSpam(reason)`.
- Event: `pannier.Submitted{Form, Submission}`, dispatched after the commit, for
  `laravel.ListenQueued`. Not dispatched for spam.

**Webhooks** (Milestone 2, their own ADR) gain three names, added to ADR 0030's list:

```
submission.created   submission.updated   submission.deleted
```

A delivery carries the event, form ID, slug and version, submission ID, status and time. The
**values** are included only when the subscription asks for them, its creator has `read` on
`@submissions`, and its URL is HTTPS; sensitive fields are never included. Spam sends nothing.
Erasing a person (section 7) deletes undelivered outbox rows that carry their values.
Signing is the webhooks ADR's decision; this record assumes what docs/security/cryptography.md
already asks for: a format-versioned scheme. An HMAC-SHA256 with a secret per subscription,
in a header such as `Pannier-Signature: v1,t=…,s=…`, fits it and needs no public-key
algorithm.

### 7. Privacy

**Everything submitted is personal data.** A free-text field can hold anything, so Pannier does
not ask editors to guess which fields are personal: every value, and the IP address, user
agent and page, is treated as personal data. All of it lives only in `pannier_submissions`
and its side tables, covered by retention, erasure and export. Nothing from a submission is
written to versions, the application log or the jobs table. Audit events about submissions
carry IDs and counts, never values.

**Sensitive fields** (Umbraco's idea). A field marked `sensitive` (a sub-field on every block)
is shown masked in the submissions table, left out of exports unless chosen, never included
in emails or webhooks, and shown only when a submission is opened. For a field such as a
health question or a national ID.

**Retention per form.** `retention_days` (default 180; editors may choose 30 to 3,650, or
"keep until deleted", which asks for confirmation and is listed by `pannier:doctor`). Each
submission stores `delete_after`, computed when it is made. `pannier:forms prune` runs daily at
03:30 (beside `pannier:audit prune`) and deletes submissions, their files and their mail rows
past `delete_after`, and spam past `Forms.SpamRetention` (30 days). Shortening a form's
retention recomputes `delete_after` for its submissions; the admin says first how many will go
at the next prune.

**Deletion on request.** A top-level **Submissions** tool in the admin has **Find a person**:
enter an email address and see every submission, in every form, that has it in an email field
(an exact, case-insensitive match through `pannier_submission_emails`), plus a search of all
values for the text, listed separately because it may find other people. From there:

- **Export** their submissions as JSON (a subject access request).
- **Erase** them, with a required note (a ticket number, "request by email of 2026-12-09").
  Erasing deletes the submissions, files, unsent mail rows and undelivered webhook rows that
  carry values, in one transaction, then the files after the commit. The screen says what it
  cannot reach: emails already sent and webhooks already delivered.

The same from the command line: `pannier:forms find --email ada@example.com`,
`pannier:forms export --email … > ada.json`, `pannier:forms erase --email … --note "…"`.

**Consent.** A consent field stores `{"given": true, "text": "I agree to the privacy policy",
"at": "2026-12-09T10:00:00Z"}`: the text as shown in the visitor's locale, taken from the
published version on the server (never from the request), with the time. With
`form_version`, that is proof of what was agreed to. Withdrawing consent is erasure or, for a
newsletter, the mailing tool's job.

**What the audit log keeps after a deletion.** `pannier_audit` keeps who deleted, when, why
(`manual`, `retention`, `erasure`, `form deleted`), the form, the number of submissions and
their IDs, and the note. It keeps **no** email address and no hash of one: a hash of an
address is still personal data, and can be reversed by guessing.

**A restore must not bring erased data back.** A backup made before an erasure still holds the
data. ADR 0031 already makes `pannier:restore` save the audit rows written after the backup to
a file. After a restore, Pannier reads `submission.erased`, `submission.deleted` and
`submission.pruned` events from that file and deletes the listed IDs again, and reports the
count. Retention catches the rest at the next prune. Backups themselves hold personal data;
docs/backups.md says so and recommends encrypting them at rest.

**IP addresses**: `Forms.IPs` is `full`, `truncated` (default) or `off`. Truncated is enough
to see that one network sent a flood.

### 8. Rendering a form

**Monolith.** Pannier's local API reads the published definition in a locale, and a package
view renders it:

```go
// app/handlers/pages/pages.go
func Contact(r *web.Request) *web.Response {
	form, err := pannier.From(r).Forms().Get(r, "contact") // a pannier.Form; 404 if not published
	if err != nil {
		return web.Fail(err)
	}
	return web.View("pages.contact", map[string]any{"Form": form})
}
```

```html
{{/* resources/views/pages/contact.html */}}
<h1>{{.Form.Title}}</h1>
{{template "pannier::form" .Form}}
```

`pannier::form` writes a `<form method="post">` to Pannier's web route
(`POST /forms/{slug}`, `Forms.Path` to change it) with `{{csrfField}}`, the idempotency key,
the honeypot and the captcha widget when asked for; each field with its `<label>`, help,
`required`, `aria-invalid` and `aria-describedby`; the errors and the old input from the session
(`error` and `old`); and, after success, the confirmation message in place of the form. It uses
no CSS framework, only `pannier-form` class names. An application that wants different markup
copies it to `resources/views/vendor/pannier/form.html` (`laravel vendor:publish pannier form`)
or loops itself: `{{range .Form.Fields}}{{template "pannier::field" .}}{{end}}`. The data each
view receives is documented, because it is public API (ADR 0017).

The web route runs the same submit code as the API. On a validation error it answers with
`web.InvalidErrors`, so Laravel Go redirects back with the errors and the old input; on success
it redirects to the confirmation URL, or back to the page with the confirmation flashed. A
captcha widget loads the provider's script, so a site with a Content Security Policy must
allow it; the docs list the hosts.

**Headless.** The definition endpoint gives a front end everything it needs, and nothing
private:

```json
GET /api/v1/forms/contact/definition?locale=el
{
  "id": "0192…", "slug": "contact", "_version": 4, "_locale": "el",
  "title": "Επικοινωνία", "status": "open", "submit_label": "Αποστολή",
  "submit_url": "https://cms.example.com/api/v1/forms/0192…/submissions?locale=el",
  "honeypot": "website_7f3a",
  "captcha": {"provider": "turnstile", "site_key": "0x4AAAA…"},
  "fields": [
    {"type": "text", "name": "name", "label": "Όνομα", "required": true, "max_length": 200, "autocomplete": "name"},
    {"type": "email", "name": "email", "label": "Email", "required": true},
    {"type": "select", "name": "topic", "label": "Θέμα", "display": "radio",
     "options": [{"value": "sales", "label": "Πωλήσεις"}, {"value": "support", "label": "Υποστήριξη"}]},
    {"type": "textarea", "name": "message", "label": "Μήνυμα", "required": true, "max_length": 5000},
    {"type": "consent", "name": "privacy", "required": true, "text": {"type": "doc", "…": "…"},
     "html": "<p>Συμφωνώ με την <a href=\"/privacy\">πολιτική απορρήτου</a></p>"}
  ]
}
```

Rich text comes as the document and as HTML. Responses carry an ETag and
`Cache-Control: public, max-age=60`, so a CDN may cache them; publishing a form changes the
ETag.

**Generated types.** Forms change without a deploy, so `pannier:generate` cannot know a form's
fields, and a type per form would go stale the day an editor adds a question. It generates
the shapes that do not change: `FormDefinition`, a `FormField` union by `type`,
`SubmissionResult`, `SubmissionErrors`, and their Go equivalents (`pannier.Form`,
`pannier.FormField`). OpenAPI describes both endpoints.

### 9. Localisation

**Labels and messages.** In a localized site, `title`, `submit_label`, `confirmation_message`,
`closed_message`, `redirect_url` and the confirmation email's subject and body are localized
(ADR 0029). The `fields` list is localized **as a whole**, because ADR 0029 localizes a blocks
field as a whole and refuses `Localized` on a sub-field. A built-in check keeps the locales'
lists in step: every locale must have the same fields, with the same `name`, type, rules and
option values, in the same order; only labels, help, placeholders, error messages, option
labels and rich text may differ ("The Greek fields must match the English ones: 'topic' is
missing."). "Copy from English" (ADR 0029) fills a new locale with the structure and English
text, keeping `_key`s. A locale without its own list falls back to the default locale's.
Submissions are keyed by `name`, so they read the same whatever the visitor's locale, and
record that locale.

If ADR 0029 later allows localized sub-fields, the structure becomes shared and only the text
localized, with a planner step that moves the default locale's structure into the shared list.
That is a migration we accept now in exchange for no new storage today (question 3).

**Visitor messages.** Errors a visitor sees ("This field is required.", "Choose one of the
options.", "Too many submissions. Try again in 5 minutes.") are not the admin's `t()` strings,
which are for editors. Pannier ships them in a small catalogue per locale (`forms/messages`),
English first and other languages as contributions, with `Forms.Messages` for an application
to add or override a locale. A field's `error_message` replaces the default for that field. The
catalogue follows ADR 0029's fallback chain, then English. Laravel Go v0.3.0's validation
messages are English only, as far as its docs show, so this does not duplicate anything.

**Emails** are sent in the submission's locale: editor notifications in the default locale
unless the rule names another, confirmations in the visitor's.

### 10. File uploads (phase 4)

Included, because job applications and support forms need them and Payload and Umbraco both
have them, but in a later phase, because they carry most of the risk.

- **A block type `file`**: `accept` (a list chosen from an allow-list: PDF, PNG, JPEG, WebP,
  plain text, DOCX, ODT), `max_size` (default 5 MiB, at most `Forms.MaxFileSize`, default
  20 MiB), `max_files` (default 1, at most 5). At most 25 MiB per submission.
- **Types from bytes.** As in the media library, the type is judged from the file's content,
  and the extension must agree. DOCX and ODT are ZIP files, so for them the check also reads the
  archive's directory (without extracting) for the parts that make the format. SVG, HTML and
  anything executable are never accepted.
- **A private disk.** `Forms.Disk` (default Laravel Go's `local`, `storage/app/private`).
  Pannier refuses at start-up a disk that is public, and never puts these files in the media
  library. Paths are random (`submissions/<form id>/<file id>`), never the visitor's name; the
  original name is kept, cleaned, for downloads only.
- **Downloads** only through an admin route that checks `read` on `@submissions`, answers with
  `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff` and
  `Content-Security-Policy: sandbox`, and records `submission.file_downloaded`. Files are never
  opened, resized or previewed on the server: no image decoder or document parser ever sees
  a stranger's file. Images show no thumbnail in phase 4.
- **Malware.** Pannier does not scan files in core. `BeforeWrite` hooks get `Event.Files`
  (read-only, as for media in ADR 0030), so an application can refuse a file after asking
  ClamAV (`clamd` over a socket) or a scanning service; docs/forms.md gives the recipe. The
  admin warns that files come from strangers.
- **Deletion.** Files go with their submission (manual, retention, erasure, form deleted),
  after the commit. `pannier:forms prune` also removes files on the disk with no row, older than a
  day, which covers a crash between the commit and the delete.
- **Uploads that fail validation** are never written to the disk: the request is read into a
  temporary file, checked, and moved only in the write step.
- **Backups.** `pannier:backup` adds the forms disk (`--no-form-files` to leave it out); the
  manifest lists it like the media disk (ADR 0027).

### 11. Permissions

A new subject, `@submissions`, beside `@media` and `@audit`:

| Action | Allows |
| --- | --- |
| `read` | the submissions tool, lists, opening one, exports, file downloads, Find a person |
| `update` | status: new, read, done, spam (and releasing from spam, which sends the notifications then) |
| `delete` | deleting submissions, erasing a person, deleting a form with its submissions |
| `create` | submitting through the API without the form limits (imports, tests) |

`*` does not cover it, as with `@audit`: personal data should be granted on purpose. The
migration grants it to full-access roles only, and keeps every role doing what it did. Editing
forms is the `forms` collection's own permissions. The Public role can never be given
`@submissions`.

**Per form, from phase 1** (owner's decision). `@submissions` covers every form, including
forms made later. `@submissions/<form id>` covers one form, with the same four actions, so
"HR reads applications, sales reads the contact form" is two roles with one grant each. A
role is allowed on a form's submissions when it has the action on `@submissions` or on that
form's subject; neither is covered by `*`. The subject uses the form's ID, not its slug,
because a slug can change. The Roles editor lists "All forms" and then each form by title
under Submissions. Deleting a form removes its subject from every role, as a versioned role
change in the same transaction. The submissions tool, its counts, exports, Find a person
(phase 2) and the API list only the forms the caller may read; Find a person searches those
forms only. A token's role must still be covered by its user's (`RoleDef.Covers` learns that
`@submissions` covers every `@submissions/<id>`).

### 12. Storage

```
pannier_submissions
  id              UUIDv7, primary key
  form_id         → forms.id (no cascade: a form is deleted with its submissions on purpose)
  form_version    integer
  locale          varchar(35)
  status          new | read | done | spam
  spam_reason     nullable string(100)
  data            JSON: {name: value}, in the field order of the version
  page            nullable string(2000), without query string
  ip              nullable string(45), per Forms.IPs
  user_agent      nullable string(255)
  idempotency_key nullable string(100)
  delete_after    nullable timestamp (null: keep until deleted)
  created_at, updated_at, updated_by
  index (form_id, created_at), (form_id, status, created_at), (delete_after)
  unique (form_id, idempotency_key)

pannier_submission_emails      submission_id (cascade), email (lower case)       index (email)
pannier_submission_mail        id, submission_id (cascade), kind (notify | confirm), rule,
                              recipient, status (queued | sent | failed), attempts, error,
                              sent_at, created_at
pannier_submission_files       id, submission_id (cascade), field, disk, path, name, mime_type,
                              size, sha256, created_at                                  (phase 4)
```

- **Not records, not versioned.** These are Pannier's own tables, created by Pannier's
  migrations, like `pannier_audit`. They are not a collection: a submission's shape is set by an
  editor, not by the schema planner (ADR 0005), and the values are personal data that must be
  deleted, where versions are history that is never pruned (ADR 0031). So a submission
  appends no version. This is the second exception to "every write appends a version", after
  `pannier_audit`, and is stated so here. Submissions still follow the rest of the write path:
  permission, validation, database checks and the write in one transaction, with hooks. What
  editors do to submissions is recorded as audit events (section 7, and the table below).
- **JSON values**, read with the JSON functions of each database (`json_extract` on SQLite,
  `->>` on PostgreSQL) for filters on a field. Both drivers are tested, as ADR 0008 requires.
- **The forms collection** is planned and migrated like any collection; `pannier.Forms()` adding
  a field in a later release is a safe plan step.

**Audit events**, new names in `pannier_audit` (public API, as ADR 0031's are):

| Event | When | Coalesced |
| --- | --- | --- |
| `submission.listed` | someone views a form's submissions in the admin or the API | once per person, form and hour |
| `submission.viewed` | someone opens a submission | once per person, submission and hour |
| `submission.exported` | an export, with filters and count | never |
| `submission.file_downloaded` | a file is downloaded | never |
| `submission.updated` | a status change, from and to | per request (bulk is one event) |
| `submission.deleted` | deleted by a person, or with its form | per request |
| `submission.erased` | erased by request, with the note | per request |
| `submission.pruned` | deleted by retention, per form | per run |

Reads are recorded, unlike content reads, because the owner asked for it and because a
stranger's personal data is the case audit logs exist for. The Activity tool gets a
"Submissions" filter. Making a submission records nothing: the row is the record.

### 13. The admin

All of it in `ui.tsx` primitives and the tokens of `app.css`, every string through `t()`.

- **Building a form** is the blocks editor of ADR 0025, with a menu of field types and a
  preview pane that renders the definition as a visitor would see it (plain HTML, Pannier's
  tokens). The details rail shows "42 submissions, 3 new" linking to them.
- **Submissions of a form** open from the form (a tab beside the editor). A table with one
  column per field (the first three by default), status, date and locale; filters, kept in
  the URL, for status, date range, a select field's value, and text in any value; sorting by
  date; bulk mark as read, done, spam or not spam, and delete; **Export** of what the filters
  show as CSV or JSON. Sensitive fields are masked.
- **A submission** opens in a pane with each answer under the label it was asked with, the
  consent records, files, metadata (time, locale, page, IP), and each email's delivery state
  with Send again. Values are shown as text; links are not made clickable.
- **The Submissions tool** (top level, needs `@submissions` `read`): every form with its new and
  total counts, and **Find a person** (section 7).
- **The home page** shows new submissions and failed notifications to those who may read them.

**CSV export** is streamed and written for spreadsheets: UTF-8 with a byte-order mark, one
column per field name with the label as heading, and any cell that starts with `=`, `+`, `-`,
`@`, a tab or a carriage return prefixed with `'`, so a value cannot run as a formula.

### 14. Out of scope, and Later

| Item | Where |
| --- | --- |
| Payments | Out of scope for core. A hook can call a payment provider; a payment field is a provider integration, not a CMS feature. |
| Multi-step forms, save and resume | Later; a `page_break` block and a resume token. |
| Conditional logic (show a field when another has a value) | Later; it needs the same rules in the browser and on the server, a design of its own. |
| Notification conditions (`only_when`) | Later, small. |
| Hidden fields filled from the page, phone and country fields, rating, signature | Later, one at a time when asked. |
| Double opt-in for newsletters | Application code: a hook and the mailing tool. |
| Encrypting values at rest | Later, if asked (Alternatives). |
| Form analytics (views against submissions) | Out of scope; analytics tools do it. |
| Image thumbnails of uploads | Later, if ever: it means decoding strangers' files. |

## Security risks

| Risk | Mitigation |
| --- | --- |
| Spam and floods filling the database and inboxes | Rate limits per address, form and globally; honeypot; optional captcha; hooks for custom checks; spam stored briefly and silently; size limits |
| Mail sent to victims through the confirmation email | Off by default; editor-written text; values only through placeholders; per-address and per-form limits; none for spam; doctor warning without captcha |
| Header injection in emails | Addresses only from checked email fields; control characters removed from subjects and names; Laravel Go refuses them and Q-encodes |
| HTML injection in emails | `html/template` escaping; rich text through `richtext.HTML`; placeholders replaced once |
| Cross-site scripting in the admin | Values rendered as text by React; no clickable links; files downloaded as attachments with `sandbox` CSP and `nosniff` |
| Formula injection in CSV | Prefixing risky first characters |
| Leaking settings or recipients | Private fields; the definition endpoint lists only what a form needs |
| Reading submissions without the right | `@submissions`, not covered by `*`; checked on every route, file downloads included; UUIDv7 IDs |
| Personal data in logs, jobs, versions | Not versioned; mail jobs carry IDs; audit events carry IDs and counts; doctor warns about the `log` mailer in production |
| A submission acting as a signed-in user | The API route ignores session cookies; the web route is CSRF-checked |
| Duplicate submissions | Idempotency keys |
| Large or malformed requests | Body limits before parsing; unknown keys refused; per-field lengths; at most 100 fields |
| Malicious files | Private disk; allow-list judged from bytes; no server-side processing; hook for scanning; download as attachment |
| Captcha bypass or outage | Server-side verification; replayed tokens are refused by the provider; an outage stores as spam |
| Erased data returning from a backup | Erasures re-applied after a restore from the saved audit tail |
| Editors writing code | Placeholders, not templates; no editor-written regular expressions in phase 1 |

## Phases

S = days, M = 1–2 weeks, L = more. Each phase is one or more feature commits with ROADMAP,
CHANGELOG, docs (`docs/forms.md`) and tests on SQLite and PostgreSQL. Each public name is
fixed in the phase that ships it; anything public not settled here gets a short ADR first
(ADR 0017).

| Phase | What | Cost |
| --- | --- | --- |
| 1. Forms and submissions | `pannier.Forms()` with the phase 1 blocks and checks; compiling a version to a schema; `pannier_submissions` and the email index; the definition and submit endpoints with validation, honeypot, rate limits, origin check, idempotency and size limits; spam answered as success; `@submissions` and `@submissions/<form id>` with the Roles editor's per-form rows; the submissions table and pane in the admin with filters, status, delete and CSV export; audit events; retention with the daily prune; editor notifications through the queue with delivery rows and Send again; hooks on `@submissions`, `store.MarkSpam`, `pannier.Submitted`; `pannier::form` and the web route; localized forms with the structure check and the visitor message catalogue; TypeScript and Go types for definitions; doctor checks | L, about 3 weeks |
| 2. Privacy and confirmations | Find a person, export and erase (admin and commands); re-applying erasures after a restore; sensitive fields; consent records shown; confirmation emails to submitters with their limits; the Submissions tool and home page counts; `Forms.IPs` | M, about 2 weeks |
| 3. Captcha | The `Captcha` interface, Turnstile, hCaptcha and reCAPTCHA, verification, outage handling, widget in `pannier::form` | S, a few days |
| 4. File uploads | The `file` block, the private disk, type checks, limits, downloads, `Event.Files`, deletion and orphan sweep, backups | M, about 2 weeks |
| 5. Webhooks | `submission.created`, `.updated`, `.deleted` on the Milestone 2 webhooks, with values opt-in | S here, once webhooks exist |
| Later | Section 14 | — |

Phase 1 is the smallest slice that is useful on a real site: a contact form, built by an
editor, shown by either kind of front end, whose messages arrive by email, can be read only by
those allowed, and disappear on schedule. It is large because a public write without spam
limits, retention or audit would be a liability on day one; none of those can wait. If it must
be smaller, notifications and the monolith view are the parts that could move to phase 2.

**Tests** include: every block type's valid and invalid values from the compiled schema; a
submission answering version 3 shown with version 3's labels after version 4 renames them; a
name change refused once submissions exist; the locale structure check; spam answered with the
same body as success; rate limits and idempotency; a body over the limit; unknown keys; a
closed form and `closes_at`; private fields absent from the definition and the Public read;
headers and HTML escaped in a mail with hostile values (golden); a submission erased before its
mail job runs sends nothing; CSV formula prefixing; retention and spam pruning; erasure
re-applied after a restore; `@submissions` refused to `*` and to the Public role; each audit
event and its coalescing; and in phase 4, a renamed executable refused, a public disk refused at
start-up, files deleted with their submission.

## Alternatives considered

- **Forms declared in Go code**, like collections. Reviewed in pull requests, typed end to end,
  generated TypeScript per form. But every new form or label change needs a developer and a
  deploy, and none of the products compared works that way. Code keeps control through
  `pannier.Forms()`, roles and hooks.
- **A collection per form**, so submissions are records with real columns (ADR 0004). Typed
  filters and the existing table for free, but an editor creating a form would need a schema
  plan applied by a developer (ADR 0005), and every submission would be versioned forever.
- **Submissions as records of one collection with a JSON field** (Payload's model). The
  admin table and REST for free, but versions would keep personal data that retention and
  erasure must remove, and public `create` on a collection is what Directus warns about.
- **A form service plus a webhook** (Sanity's way). Nothing personal in Pannier, but the data
  sits with a third party, at a price, outside Pannier's roles and audit, which is the opposite
  of the brief.
- **Queuing the rendered email** (`mail.Queue`). Simpler, and Laravel Go encrypts it, but the
  jobs table would hold a copy of the values and an erased submission could still be mailed.
- **Encrypting values at rest** with `crypt.Encrypted`. Protects a stolen database file, but
  filters and search in the admin would need to decrypt every row, and the key sits next to the
  database in most deployments. Encrypted backups and disks protect more for less. Later if
  asked, perhaps for sensitive fields only.
- **Rejecting spam with an error.** Honest, but it teaches bots what to change; a real message
  caught by mistake would also be lost.
- **A time trap** (refuse a submit made two seconds after the page loaded). Cheap, but needs a
  token issued with the page, which a cached headless definition cannot carry; left out.
- **Turnstile and hCaptcha only, reCAPTCHA by a hook.** Proposed first, for privacy. The owner
  preferred several built-in providers, with Turnstile the one shown; the docs warn about
  reCAPTCHA instead.
- **Editors' Go templates for emails.** Powerful, but template functions are code; placeholders
  cover what notification emails need.

## Consequences

- Public API added: `pannier.Forms()` and its field and block names, `pannier.FormsConfig`
  (`Captcha`, `Origins`, `RateLimits`, `MaxBody`, `IPs`, `SpamRetention`, `Messages`, `Path`,
  `Disk`, `MaxFileSize`), `access.Submissions`, `store.MarkSpam`, `Event.Form` and
  `Event.Files` for submissions, `pannier.Submitted`, `pannier.Form` and `pannier.FormField`, the
  `pannier::form`, `pannier::field` and `pannier::mail.submission` views and their data, the two
  public endpoints and the submissions API, the audit event names, the webhook event names, and
  the generated types. `forms` and `submissions` become reserved collection names.
- New tables: `pannier_submissions` and three side tables. Backups, `pannier:doctor` and the
  architecture test must know them; a new core package `forms` (definitions, compiling,
  placeholders, messages) imports `schema` and `richtext` only.
- Pannier accepts unauthenticated writes for the first time. The rate-limit store, the queue
  and the mailer become things an operator must configure for production; `pannier:doctor`
  checks each.
- A second documented exception to "every write appends a version", for the same reason as
  the audit log: personal data with a retention period does not belong in permanent history.
- Pannier stores strangers' personal data by default once forms are on: retention defaults to
  180 days, IPs are truncated, and erasure is in phase 2, which should ship close behind
  phase 1.
- Sites that need SMTP depend on a Laravel Go transport that does not exist yet.

## Questions for the owner

1. **Forms as an opt-in collection Pannier provides (`pannier.Forms()`), built in the admin, with
   drafts?** Recommended: yes. Alternative: forms declared in Go code.
2. **Submissions in Pannier's own tables, with values as JSON, never versioned, and editors'
   actions recorded as audit events?** Recommended: yes; it is the second exception to "every
   write appends a version" and needs your agreement. Alternatives: a collection per form, or
   records of one collection.
3. **Localize the field list as a whole, with a check that every locale has the same
   structure, until ADR 0029 allows localized sub-fields?** Recommended: yes; it needs no new
   storage now and a known migration later. Alternative: wait for localized sub-fields before
   forms ship in localized sites.
4. **One `@submissions` subject for every form, not covered by `*`, granted to full access
   only?** Recommended: yes, with per-form access through ADR 0031's record rules later.
   Alternative: grant Editors `read` and `update` by default, since they usually answer
   enquiries.
5. **Retention: 180 days by default, spam 30 days, "keep until deleted" allowed with a
   confirmation and a doctor warning?** Recommended: yes. Alternative: 365 days, to match the
   audit log.
6. **IP addresses of submitters truncated by default?** Recommended: yes; enough to see a
   flood. Alternatives: `off` (most private) or `full`.
7. **File uploads in phase 4 on a private disk, with no scanning in core and a hook for
   ClamAV?** Recommended: yes. Alternative: leave uploads out entirely, as several headless CMSs
   do.
8. **Spam stored for 30 days and answered as success?** Recommended: yes. Alternative: drop
   it at once (less data kept, but false positives are lost).
9. **Confirmation emails to submitters: available, off by default, without values unless an
   editor turns them on, limited per address?** Recommended: yes. Alternative: leave them to
   hooks.
10. **SMTP: raise it with Laravel Go rather than write a transport in Pannier?** Recommended:
    yes, as an issue upstream (like ideas #20); until then the docs show Resend, SES and a
    custom transport.
11. **Webhook payloads with submitted values only when a subscription opts in, over HTTPS,
    without sensitive fields?** Recommended: yes.
12. **Where on the roadmap?** Recommended: Milestone 2, phases 1 and 2 together after the
    token work of ADR 0031, phase 3 right after, phase 4 when a site needs it, phase 5 with
    webhooks.

## Owner's decisions, 2026-12-09

Accepted with every recommendation above, except:

- **Question 4:** access per form ships in phase 1, not later: `@submissions/<form id>` beside
  `@submissions` (section 11). Record rules (ADR 0031) are not needed for it.
- **Captcha:** Cloudflare Turnstile is the preferred provider and the one the docs show, and
  Pannier supports several: Turnstile, hCaptcha and reCAPTCHA built in, any other through the
  `Captcha` interface (section 4).
- **Question 2** (submissions are not versioned) is explicitly agreed, as the second
  exception after `pannier_audit`.
- **Question 10:** SMTP is raised with Laravel Go upstream, not built in Pannier.

## Note, 2026-12-09: changed by ADR 0035 and ADR 0036

- Question 10 and section 5's SMTP paragraph: Laravel Go removed its SMTP mailer on purpose
  (laravel/go-framework PR #117) and takes no issues, so asking upstream cannot work. Pannier
  ships its own SMTP transport and an admin Mail tool instead
  ([ADR 0035](0035-mail-settings-and-delivery.md)).
- Section 5: `SendSubmissionMail` retries five times over about 2.5 hours, not three (ADR 0035,
  section 4).
- Notifications to editors who are Pannier users go out in each recipient's admin language
  ([ADR 0036](0036-admin-languages.md), question 10).

## Note, 2026-12-09: conditional logic uses ADR 0041's rules

- The deferred conditional logic of form fields stores the rule language of
  [ADR 0041](0041-editor-rules.md) (filter operators with `and`, `or` and `not`) on a form
  field's `show_when`, and uses the same two evaluators (`schema/rules.go` and
  `admin/src/lib/rules.ts`, with the shared vectors in `schema/testdata/rules`). The
  evaluators exist since ADR 0041's phase 2; the form logic itself is still to be built.

## Note, 2026-12-09: phase 1 built

Phase 1 is built as decided, with these details settled while building it:

- **Block names have a prefix.** Block names are shared by every collection of a site
  (the registry refuses two blocks with one name), and sites often have a `text` block
  of their own, so the field blocks are `form_text`, `form_email` and so on. The
  definition, the API and the generated types keep the short names of section 2
  (`"type": "text"`); `forms.TypeOf` strips the prefix.
- **The mail view is `pannier::mails.submission`**, beside Pannier's other emails in
  `mails/`, not `pannier::mail.submission`. It receives a `pannier.SubmissionEmail`.
- **Hooks on deletes** run as `AfterWrite` with `version.Deleted` and the submission's ID;
  `BeforeWrite` runs for a create only. `Event.Submission` carries the stored submission.
- **The web route redirects without a fragment**: a browser skips `autofocus` when the
  address names an element (HTML's autofocus rules), and the first field with an error, or
  the confirmation, has it. The list of errors names each field by its label.
- **A form's retention** is applied to its submissions when it is published with a new
  value, not when a draft is saved. The admin does not yet say first how many will go at
  the next prune.
- **The form's errors use the error bag `pannier-form-<slug>`**, and old input is not
  bagged, as in Laravel Go.
- **Not in phase 1**, as the phase table says or left for later: the editor's preview
  pane of the visitor's form, the column chooser (the table shows the first three
  fields), conditional questions (`show_when` with ADR 0041's rules, still Later in
  section 14), Find a person, sensitive fields, confirmation emails, the top-level
  Submissions tool (phase 2), captcha (phase 3), files (phase 4) and webhooks (phase 5).
  The `forms` package's seams for them: `Field` gains fields, `FormsConfig` gains
  `Captcha`, `Disk` and `MaxFileSize`, and `store.SubmitInput` a captcha outcome.
- **A golden email** was replaced by a test that decodes the sent email's HTML part from
  the fake SMTP server and checks that hostile values are escaped and no header is made.

## Note, 2026-12-10: phase 2 built

Phase 2 is built as decided, with these details settled while building it, for the owner
to review:

- **The confirmation's fields** are on the forms collection, private, on the
  Notifications tab: `send_confirmation`, `confirmation_to` (the email field's name; empty
  means the first email field), `confirmation_subject` and `confirmation_body` (localized
  in a localized site), `confirmation_include_values` (off). A safe plan step; the form's
  check refuses a confirmation with no such email field. The view is
  `pannier::mails.confirmation` (a `pannier.ConfirmationEmail`). Placeholders in the body
  are filled in its text nodes before it is rendered, so values are escaped and links
  untouched; `{answers}` becomes empty there, and the answers come below the body with
  "Include the answers". The limits are `Forms.RateLimits.ConfirmationsPerAddressHour`
  (3) and `ConfirmationsPerFormHour` (100); the cache key holds a hash of the address.
- **A confirmation over a limit is kept as a delivery row with status `skipped`**
  ("Not sent: limit"), not dropped silently, so an editor sees it; Send again on it is
  allowed to someone with `update`, and goes past the limit. Releasing a submission from
  spam sends its notifications only, not the confirmation.
- **Sensitive** is a sub-field of every question block and part of the locale structure
  check. The admin's table never receives a sensitive value; exports leave it out unless
  "with sensitive answers" is chosen (recorded in the export's filters). **Open for
  review:** the REST API's submission list and read still return sensitive answers to a
  token that may read the form's submissions (masking there changes a public shape).
- **Find a person** lists the text matches apart, at most 100, chosen one by one in the
  admin; the commands act on exact matches only. It records `submission.listed` for each
  form with a match (no new event name); an export by person is `submission.exported`
  with `by: person`, the IDs and the count per form. `submission.erased` is one event per
  request on the subject `@submissions`, with the count per form, the IDs, the note and
  the email log's count. The address travels in JSON request bodies, never a URL.
- **Erasure and the email log:** the log's rows of the erased submissions' emails always
  go; rows found by the address go only when the eraser also has `@mail` `delete`.
- **After a restore** the deletions are applied again by `pannier:restore` itself, after
  the swap and before `backup.restored`, which records `reapplied_deletions`; the second
  deletion records no event of its own.
- **The confirmation's language:** the form's text in the submission's locale, Pannier's
  own sentences in the admin language closest to it.
- **Home** keeps its card of new submissions and failed notifications and links it to the
  Submissions tool. `pannier:doctor` warns about every form that sends confirmations, since
  there is no captcha until phase 3.
- `Forms.IPs` existed since phase 1; phase 2 adds a test of its three modes.

The owner accepted the phase 2 decisions above on 2026-12-10, including that the REST API
keeps returning sensitive answers to tokens allowed to read submissions.

## Note, 2026-12-10: phase 3 built

Phase 3 is built as decided, with these details settled while building it, for the owner
to review:

- **The interface's site key is `PublicKey()`, not `SiteKey()`.** Section 4's sketch has
  both a field `Turnstile.SiteKey` and a method `SiteKey()`, which Go refuses on one type.
  The structs keep the fields the docs show (`SiteKey`, `Secret`, `MinScore`), and the
  interface is `Provider()`, `PublicKey()`, `Field()` and `Verify(ctx, token, ip)
  (bool, error)`.
- **Keys from the environment by default.** A built-in provider's empty `SiteKey` and
  `Secret` are read when the application starts from `TURNSTILE_SITE_KEY` and
  `TURNSTILE_SECRET` (`HCAPTCHA_…`, `RECAPTCHA_…`, and `RECAPTCHA_MIN_SCORE`), so
  `pannier.Turnstile{}` works with a `.env` file, which a package-level `os.Getenv` would
  not see. A provider with no keys after that is no provider: forms take submissions
  without a captcha and `pannier:doctor` says why. No secret is stored, so nothing is
  encrypted; "the admin's settings" are read-only: the System page's **Forms** card with
  the provider, its site key, whether the secret is set and its CSP sources.
- **reCAPTCHA v3 is `ReCAPTCHA` with `MinScore` set**, and its provider in the definition
  is `recaptcha-v3`, so a front end knows to draw no box. A pass with no score (a v2 key
  used as v3) counts as "could not check". The action is not checked.
- **The definition's `captcha` has a third key, `field`**, the key the token is sent
  under, so a front end can post a custom provider's token. The definition's ETag
  includes the provider and site key.
- **Retries.** Each try waits 5 seconds; a refused connection, a 5xx or a 429 is tried
  once more after 250 ms; 8 seconds in all. Turnstile's tries share an `idempotency_key`.
  A token reported as already used on the second try counts as "could not check", since
  the first try's answer was lost.
- **What counts as an outage** (stored as spam, "captcha unavailable"): no answer, a 5xx,
  an answer that is not a verification, and error codes that blame the site's settings
  (`invalid-input-secret`, `sitekey-secret-mismatch`, `internal-error` and the like).
  They are logged as a warning with the provider and reason, never the token.
- **Order.** The captcha is checked after the honeypot: a submission it caught is spam
  already and the provider is not asked. A missing token is refused without asking the
  provider. A refusal comes with the answers' own errors, so the visitor fixes everything
  at once. A closed form is answered 409 before any check. A token with `create` on
  `@submissions` passes no captcha, as it passes no rate limit.
- **The widget.** `pannier::form` includes a new view, `pannier::captcha`, before the
  button, only while the form is shown. It loads Pannier's script from
  `{Forms.Path}/captcha/v1.js` (a bare route, so no session), which loads the provider's
  script once per page with explicit rendering and draws a widget in each copy of the
  form; when the provider's script does not load in 15 seconds or reports an error, the
  form's status line says so. No inline script, so a CSP needs only `'self'` and the
  provider's sources. A provider of the application's own draws its widget in its own
  copy of `pannier::captcha`. The keys the built-in widgets add
  (`cf-turnstile-response`, `h-captcha-response`, `g-recaptcha-response`) are taken out
  of the answers whichever provider is set; a form's own field names are snake_case, so
  they never collide.
- **The Captcha box** is a boolean on the forms collection's sidebar (not private, since
  the definition says the same). The admin leaves it out of the editor when the site has
  no provider, and its help names the provider when it has one.
- **`pannier:doctor`** names the provider (with the privacy note for reCAPTCHA), warns
  when its keys are missing, lists forms that send confirmations without a captcha
  (every one without a provider; those with the box unticked with one) and forms that
  ask for a captcha the site does not have.
- **Found while building it:** Laravel Go's middleware turns an empty string into nil, so
  the empty honeypot of every browser submission through the web route read as filled,
  and those submissions were stored as spam since phase 1. An empty or missing honeypot
  is now never spam; the CHANGELOG tells sites to look for real messages in Spam.
- **Not built:** checking a provider's keys from `pannier:doctor --network`, and a
  reCAPTCHA v3 action other than `submit`.

The owner accepted the phase 3 decisions above on 2026-12-10, including keeping captcha keys
in the environment only and leaving the Journal starter without a captcha.

## Note, 2026-12-10: phase 5 built

Phase 5 is built through ADR 0045's phase 3, whose note lists the details. For this
record:

- `submission.created`, `submission.updated` and `submission.deleted` carry the form's
  ID, slug and version, the submission's ID, status, locale and time, and for a delete
  the reason (`manual`, `retention`, `erasure`, `form deleted`). Spam sends nothing; a
  submission released from spam sends `submission.created`.
- **Values** come on `submission.created` only, when the webhook ticks **Include
  submitted values**, its role may read the form's submissions (section 6 said "its
  creator has read"; ADR 0045 made the webhook's role the test, with the role ceiling
  keeping a person who cannot read submissions from choosing such a role), and its URL is
  `https://`. Sensitive answers are never sent. A delivered body with values is dropped
  from the delivery log.
- **Erasure** deletes the webhooks' undelivered messages about the erased submissions in
  its transaction, and the bodies kept of failed ones; the erasure screen now says that
  webhooks already delivered cannot be taken back.
- **Hooks** now run for every write section 6 lists: status changes as `update`
  (`Event.Previous["status"]` holds the status before), and the retention prune as
  `delete`. Deletes carry `Event.Submission` without answers and the new `Event.Reason`.

## Note, 2026-12-20: phase 4 (file uploads), before building

Section 10 was written on 2026-12-09, against Laravel Go v0.3.0 and before phases 1, 2, 3
and 5 were built. This note checks it against the code as it is now (Laravel Go v0.4.0,
read in the module cache) and sets out the design to build, for the owner's agreement.
Nothing here is built yet.

### What has changed since section 10

- **The package split comes first.** ADR 0054's step 6 moves the root's form names into
  `pannier/forms` (`FormsConfig` becomes `forms.Config`) and today's `forms/` package into
  `internal/forms`. Uploads are written for that layout: the new settings go on
  `forms.Config`, and the block, its options and the file checks go in `internal/forms`.
  `internal/forms` stays in the architecture test's core list
  (`internal/archtest/arch_test.go`), so it may use `archive/zip` and
  `github.com/gabriel-vasile/mimetype` but not Laravel Go's HTTP or storage packages. So
  does `store`, which is why it reaches disks through an interface.
- **Laravel Go already writes uploads to temporary files.** `web/body.go` (`saveUpload`)
  copies each multipart file part to `os.CreateTemp("", "laravel-upload-*")` and removes
  it after the response (`AfterResponse`). `web.Upload` keeps only the base name the client
  sent, and its `ContentType()` and `Extension()` judge the type from the bytes with
  mimetype (`web/upload.go`). Section 10's "the request is read into a temporary file" is
  therefore the framework's job, not new code.
- **But the router reads the body before the handler.** `routing/table.go` (`pipeline`)
  calls `ParseInput` just before the handler, after the route's middleware. Today
  `limitSubmission` (`forms_submit.go`) runs in the handler, so a visitor over the rate limit
  has already had the files written to the temporary directory by then. For uploads, the
  limits must move into route middleware, which runs before the body is read. Route limits
  are `web.Limits{Body, Uploads, Fields, Files}`. A route middleware may still change them
  with `r.SetLimits`, because `limitedBody` reads them late.
- **Found while reading: the submit routes take 16 MiB of files today.** Both routes set
  only `Limits{Body: MaxBody}` (`internal/api/forms.go`, `pannier.go`). `routing/limits.go`
  (`override`) keeps the other fields, so `Uploads` stays at the kernel's 16 MiB and `Files`
  at `SERVER_MAX_FILE_UPLOADS` (20). A multipart POST to any form is written to the
  temporary directory, up to 16 MiB, before validation refuses the unknown key. Nothing is
  kept, but it lets anyone make the server write to disk. It can be fixed in a patch release
  before phase 4 by setting `Uploads` to `MaxBody` on both routes (question 11).
- **Download headers are in Laravel Go.** `web.DiskDownload(disk, path, name)`
  (`web/disk.go`) sends `Content-Disposition: attachment` (with a safe name), `X-Content-Type-Options:
  nosniff` and `Content-Security-Policy: sandbox; default-src 'none'`, and supports Range
  and conditional requests. Section 10's headers come with it.
- **Which disks are public is in the config.** `config.LocalDisk{Public: true}` is public;
  `config.CloudDisk` is public when `URL` is set. An `S3Disk` with `URL` set is meant for
  public links. A `ReadThroughDisk` names two other disks. Laravel Go's default `local`
  disk is `LocalDisk{Root: "storage/app/private", Mount: "/storage/private/local"}`, which
  serves only signed temporary URLs (`config/filesystems.go`). In the Docker image it is on
  the `/data` volume, since `APP_BASE_PATH=/data`.
- **What media offers, and what it does not.**
  - Reused: the `store.MediaDisk` interface and the root's `mediaDisk` adapter of a Laravel Go disk
    (`store/media.go`, `pannier.go`); `cleanFilename`; the order of `UploadMedia`, which
    writes the file before the transaction when no `BeforeWrite` hook looks at it, otherwise
    after the hooks inside it, and deletes it if the transaction fails; and the type judged
    from bytes against an allow-list.
  - **Media does not check the extension.** It keeps the client's name for display and stores
    the file under the detected extension (`media/<id>.<ext>`). Section 10's "the extension
    must agree" is new code.
  - **Media has no `Event.Files`.** It has `Event.File *MediaFile`: one file, set for
    `BeforeWrite` and `BeforeCommit` and nil in `AfterWrite` (`store/hooks.go`). Submissions
    get a new field, `Event.Files`, built the same way.
  - **Media keeps no hash.**
- **Phases 1–5 as built.**
  - All four kinds of deletion go through one function, `removeSubmissions`
    (`store/submissions.go`), called by `deleteSubmissions` (manual and form deleted),
    `PruneSubmissions` (retention and spam), `ErasePerson` and `ReapplyDeletions`
    (`store/privacy.go`). Files are added in that one place. Deleting after the commit uses
    `db.AfterCommit`, as `dispatchSubmission` already does.
  - Multiple-choice selects are left out of `Compile` and checked by `forms` code
    (`forms/validate.go`). A file field is treated the same way.
  - Sensitive fields (phase 2), Find a person and export (phase 2), the webhooks' values
    (phase 5) and the CSV export all exist now and each has to say what it does with files
    (below).
  - Agent tools have no submissions tool (`agents_tools.go`), and AI in the admin reads
    media only (`ImageForAI`). Neither changes.
- **Backups refuse files they do not know.** `internal/backup/archive.go` (`validName`)
  accepts only the manifest, the sums, the database and `media/…`. An archive with form files
  therefore needs a new format number, so an older build refuses it with "newer format"
  rather than "holds a file a backup does not hold".
- **Section 12's files table lacks `form_id`.** The daily budget per form and the sweep need
  it. It is added.

### The design as it would be built

**The `file` block** (`form_file` in the registry, `file` in the definition, phase 1's
prefix rule). It has the common sub-fields (`name`, `label`, `help`, `required`,
`error_message`, `sensitive`) and:

| Sub-field | Default | Rule |
| --- | --- | --- |
| `accept` | every type on the allow-list | one or more of the allow-list's names: `pdf`, `png`, `jpeg`, `webp`, `text`, `docx`, `odt` |
| `max_size` | 5 MiB | at most `forms.Config.MaxFileSize` (default 20 MiB); stored in bytes, edited in MiB |
| `max_files` | 1 | 1 to 5 |

The form's check (`internal/forms/check.go`) refuses an empty `accept`, a size or count out
of range, and a file field with a default. The locale structure check counts `accept`,
`max_size` and `max_files` as structure. A field's name and kind still cannot change once
there are submissions. A form has at most 5 file fields.

**The allow-list** (`internal/forms/files.go`, new) maps each name to its MIME type and to
the extensions a file name may end with:

| Name | Type judged from bytes | Extensions |
| --- | --- | --- |
| `pdf` | `application/pdf` | `pdf` |
| `png` | `image/png` | `png` |
| `jpeg` | `image/jpeg` | `jpg`, `jpeg` |
| `webp` | `image/webp` | `webp` |
| `text` | `text/plain` | `txt` |
| `docx` | `application/vnd.openxmlformats-officedocument.wordprocessingml.document` | `docx` |
| `odt` | `application/vnd.oasis.opendocument.text` | `odt` |

`CheckFile(r io.ReaderAt, size int64, name string, accept []string)` returns the type, the
extension, the cleaned name and the SHA-256, or a visitor message. In order:

1. The type comes from the bytes with mimetype, the same library and version Laravel Go's
   `Upload.ContentType()` uses (v1.4.16, already in `go.mod`), and must be on the field's
   `accept`. SVG, HTML, executables, archives, legacy Office files and anything else are
   refused because they are not on the list.
2. The name is cleaned as `cleanFilename` does, and Unicode format characters (category
   Cf: the bidirectional overrides U+202A–U+202E and U+2066–U+2069, zero-width characters)
   are removed too, so `cv\u202Efdp.exe` cannot pass as `cvexe.pdf`. `cleanFilename` is moved
   from `store` to `internal/forms` so both use one copy.
3. The cleaned name's extension must be one of the type's (`cv.exe` holding a PDF is
   refused: "The file's name ends in .exe, but it is a PDF. Rename it and choose it again.").
   A name with no extension gets the type's first one.
4. **DOCX and ODT, without extracting.** Both are ZIP files, and mimetype only looks at the
   local headers in the first 3 KiB, which is a guess. The check opens the archive's
   central directory with `archive/zip.NewReader` on the temporary file. That reads the
   directory and decompresses nothing. It refuses an archive:
   - whose first local header is not at byte 0, or with bytes after the end of the
     central directory record and its comment (a ZIP behind another format, or something
     appended to one);
   - with more than 1,000 entries, an entry name that is absolute, contains `..` or a
     backslash, or appears twice;
   - whose entries declare more than 100 MiB uncompressed in all, or more than 100 times
     their compressed size for any entry of more than 1 MiB (a ZIP bomb is refused by its
     declared sizes, never by unpacking it);
   - that lacks the parts of its format: `[Content_Types].xml` and `word/document.xml` for
     DOCX; for ODT, `content.xml` and a first entry named `mimetype`, stored uncompressed,
     whose at most 64 bytes read exactly `application/vnd.oasis.opendocument.text` (the only
     bytes of an entry ever read);
   - with macros or active content: `word/vbaProject.bin`, anything under `word/activeX/`,
     or, in ODT, anything under `Basic/` or `Scripts/`.
5. The SHA-256 is computed by reading the file once, for the admin and for hooks (a hook
   can compare it with a list of known bad files). PDFs and images are not parsed. Section 10 holds: no decoder or
   parser of a stranger's file runs on the server.

`CheckFile` gets a fuzz test and a set of hostile samples written by the tests themselves, so
no malware is committed.

**The private disk.** `forms.Config.Disk` names a Laravel Go disk (default `local`). When the
application starts (`pannier.go`, `Register`, where the routes receive `*config.Config`),
Pannier reads `config.Filesystems.Disks` and refuses to start, naming the setting, when the disk:

- is missing;
- is the media disk (`Config.MediaDisk`);
- is a `LocalDisk` with `Public: true`;
- is a `CloudDisk` or `S3Disk` with `URL` set;
- is a `ReadThroughDisk` whose primary or fallback would be refused.

Pannier cannot see an S3 bucket's policy. For an `S3Disk` without `URL`, `pannier:doctor`
says so and asks for a private bucket. Pannier never asks Laravel Go for a temporary URL to
these files. The `local` disk's signed mount stays unused, and every download goes through
the permission check and the audit log. `store` reaches the disk through `store.MediaDisk`
(the same interface, set with a new `store.WithSubmissionFiles(disk, diskName)`), and the
root adapts it with its existing `mediaDisk` type.

**Paths.** `submissions/<form id>/<file id>`, where the file ID is a UUIDv7. There is no
extension, so a disk wrongly served over HTTP gives the browser no type to guess from. The
visitor's name is kept, cleaned, in the database for the download only.

**Temporary files and the write step.** The flow runs in this order, with new parts marked:

```
route middleware (new)       look up the published form (cached); set r.SetLimits for this
                             form; run limitSubmission here; a 413 becomes the visitor's message
ParseInput (Laravel Go)      files go to os.TempDir, removed after the response
submit (forms_submit.go)     take *web.Upload values (one, or a list) out of the answers as files
validate                     answers as today; per file field: required, count, CheckFile, sizes;
                             the submission's total against MaxUpload
transaction:
  BeforeWrite hooks          Event.Files: read-only, may refuse a file with store.Invalid(field, …)
                             or return MarkSpam
  database checks            idempotency key (a repeat stores nothing, files included);
                             the form's daily file budget
  write                      copy each temporary file to the disk (before the transaction when
                             no BeforeWrite hook on @submissions, as UploadMedia does); rows in
                             pannier_submission_files; file IDs in data
  BeforeCommit hooks
commit                       mail jobs, events, AfterWrite hooks (no Event.Files: the temporary
                             files may be gone)
on any error                 delete the files written, with context.WithoutCancel
```

A file that fails validation is never written to the form disk, only to the temporary file
Laravel Go removes. A crash after a file is written and before the commit leaves a file with
no row, which the sweep removes (below).

**Limits.** The middleware sets the request's limits from the form before the body is read:

- `Uploads` is the smaller of the sum of the form's file fields (`max_size × max_files`) and
  `MaxUpload`, plus `MaxBody` and 64 KiB for the multipart framing.
- `Files` is the sum of `max_files`.
- A form with no file field gets `Uploads = MaxBody`.

The routes' static limits are the largest any form can need (`MaxUpload + MaxBody + 64 KiB`,
25 files). On the web route, a request without `Sec-Fetch-Site: same-origin` has its body
read by Laravel Go's CSRF check (`middleware/csrf.go`) before Pannier's middleware, so for
those the static limits apply. Pannier's middleware calls `ParseInput` itself, and a 413
becomes "The files are too large: at most 25 MB in all." in the visitor's language: JSON on
the API, a redirect back with the error on the web route. The rate limits move into the same
middleware, unchanged, so a limited address never gets a byte written.

| Limit | Default | Setting |
| --- | --- | --- |
| one file | field's `max_size`, 5 MiB | at most `forms.Config.MaxFileSize`, 20 MiB |
| files per field | field's `max_files`, 1 | 1 to 5 |
| all files of a submission | 25 MiB | `forms.Config.MaxUpload` (at least `MaxFileSize`) |
| file bytes a form stores per day | 1 GiB | `forms.RateLimits.FileBytesPerFormDay` |

The daily budget is a sum over `pannier_submission_files` by `form_id` and `created_at`, in
the transaction. Two submissions at once may go slightly over it, which is acceptable. A
submission over it gets a 422 on the file field ("This form is not taking files just now. Try
again later."). This is new: the per-address and per-form submission counts of section 4 bound
requests, not bytes. Without it, 300 submissions an hour of 25 MiB is 7.5 GiB an hour per form.

**Storage.** One migration adds the table section 12 named, with `form_id`:

```
pannier_submission_files
  id             UUIDv7, primary key
  submission_id  → pannier_submissions.id (cascade)
  form_id        UUID
  field          varchar(63)
  disk           varchar(100)
  path           varchar(200), unique
  name           varchar(255)       cleaned, for the download only
  mime_type      varchar(100)
  size           bigint
  sha256         char(64)
  created_at     timestamp
  index (submission_id), (form_id, created_at)
```

`data` holds, under the file field's name, the list of the submission's file IDs for that
field, in the order sent, so "required", the answers' order and the columns work as for any
field. The metadata is read from the table. `store.Submission` gains `Files []SubmissionFile`
(ID, field, name, type, size, SHA-256, time) for reads, and the REST submission gains `files`.

**`Event.Files`** (new, `store/hooks.go`): `[]store.SubmittedFile`, each with the field, the
cleaned name, the type, the extension, the size, the SHA-256 and `Open() (io.ReadSeekCloser,
error)` on the temporary file. It is set for `BeforeWrite` and `BeforeCommit` of a create to
`access.Submissions`, and nil otherwise, as `Event.File` is for media. Hooks get a copy:
changing it changes nothing. To read a stored file later (an `AfterWrite` hook queuing a push
to a CRM), the local API gains `pannier.From(ctx).Forms().OpenFile(ctx, submissionID, fileID)`,
on `FormsService`, which stays in the root (ADR 0054). It is for code only; there is no route.
A scan in a `BeforeWrite` hook runs inside the transaction, as a media hook's does. On SQLite
that holds the write lock, so the ClamAV recipe gives `clamd` a 10-second timeout and marks
the submission as spam ("scanner unavailable") when it cannot answer. Scanning after the
submit, with files held until they pass, is ideas #43.

**The download route.** The admin route is `GET {admin}/submissions/{id}/files/{file}` and the
REST route is `GET /api/v1/submissions/{id}/files/{file}` (a token). Both:

- check `read` on `@submissions` or `@submissions/<form id>`, with `AllowSubmissions`;
- check that the file belongs to that submission (404 otherwise, the same as a missing one);
- answer with `web.DiskDownload(disk, path, name)` and set `Content-Type` from the row
  (the checked type, so the file opens in the right program once saved);
- add `Cache-Control: private, no-store` and `Cross-Origin-Resource-Policy: same-origin`.

A file missing from the disk (a restore made with `--no-form-files`) is a 404 that says so.
`submission.file_downloaded` is recorded for every response that starts at byte 0: a whole
file, or a Range from 0. A resumed download is not recorded again. That is a narrowing of
"never coalesced" in section 12, so that a download manager does not write ten events.

**Deletion.** `removeSubmissions` selects the chunk's paths from `pannier_submission_files`
before it deletes the rows, and registers their deletion with `db.AfterCommit`. A failure
there is logged and left to the sweep, as `DeleteMedia` does. All of these get it with no
other change:

- manual delete;
- form deleted (which also calls `DeleteDirectory("submissions/<form id>")` after the commit);
- retention and spam prune;
- erasure;
- re-applied deletions after a restore.

The deletion events (`submission.deleted`, `.pruned`, `.erased`) gain a `files` count.

**The orphan sweep** runs at the end of `pannier:forms prune` (daily at 03:30). It lists
`submissions/` on the forms disk (`AllFiles`), looks the paths up 500 at a time, and deletes
each file with no row whose last change is more than a day old. That covers a crash between a
file's write and the commit, a crash between the commit and the delete, and files a restore
left that the backup's database does not name. It logs a count, never a name. It is not an
audit event, because no person did it and it deletes no submission.

**Spam.** A submission the honeypot caught keeps its files' metadata, but the files are not
written: a bot's files never reach the disk. Spam from a hook or "captcha unavailable" may be a
real person, so their files are written and go with the submission after 30 days. Releasing
it from spam keeps them (question 6).

**Backups.** `pannier:backup` adds the forms disk's `submissions/…` files to the archive under
the same paths, with `--no-form-files` to leave them out. The manifest gains `form_files`
(`disk`, `included`, `files`, `bytes`). `backup.Format` becomes 2. This build reads 1 and 2,
and an older build refuses a format 2 archive by its number. `pannier:restore` writes the
files back as it does media's and leaves files the backup lacks alone (the sweep removes
them), then `reapplyDeletions` deletes the erased submissions' files again through
`removeSubmissions`. `docs/backups.md` says the archive now holds strangers' files and
recommends encryption at rest, as it does for the values.

**The admin.** Everything below is in `ui.tsx` primitives, with every string through `t()`
in every admin locale.

- **The form builder** gets the block from `forms.Blocks()` as the other blocks; its help
  says files are kept on a private disk and come from strangers.
- **The submissions table** shows a file column as the name, or "3 files". A sensitive file
  field shows "1 file" without the name.
- **A submission's pane** lists each file under its question: name, type, size and a
  Download link, as a plain link to the admin route. There is no preview and no thumbnail.
  Above the list is a warning note: "These files come from people outside your
  organisation. Open them only if you expect them, with up-to-date software."
- **CSV and JSON exports** list file names and sizes, never contents. Names get the formula
  prefixing of section 13 (a name can start with `=`). Sensitive fields follow phase 2's
  rule.
- **Find a person's** export lists each file's metadata, and its screen links each file
  (question 8). Erasure says it deletes the files and that copies already downloaded cannot
  be reached.
- **The text search** of submissions does not search file names. That is Later, if asked.

**Email, webhooks, the visitor's form.**

- **Notifications.** `{answers}` shows a file field as its names and sizes, escaped, with
  the link to the submission in the admin that notifications already carry. No file is
  attached (question 7). Sensitive fields are left out, as today.
- **Webhooks.** `submission.created` values, when included, give a file field as a list of
  `{id, name, type, size, sha256}`, with no link and no bytes. A receiver that needs the
  bytes calls the REST download with a token.
- **`pannier::form`** sets `enctype="multipart/form-data"` on a form with a file field. It
  renders `<input type="file">` with `accept` (types and extensions), `multiple` when
  `max_files > 1`, and help naming the types and size. After an error, the old input cannot
  hold files, so the field says "Choose the file again." in the visitor's language. A small
  script, `{Forms.Path}/files/v1.js` (a bare route like the captcha's, no inline script),
  checks the count and sizes before sending and writes the message in the form's status
  (question 9).
- **New visitor messages** go in the catalogue (`internal/forms/messages_*.go`, 14
  languages): type refused, name and type disagree, too large, too many, all files too large,
  budget reached, choose again.

**The REST API, OpenAPI and generated types.**

- **Submit.** `POST /api/v1/forms/{form}/submissions` accepts `multipart/form-data`. Each
  file goes under its field's name, once or repeated, or as `name[0]`, `name[1]`, which
  Laravel Go folds into a list (`web/body.go`, `listed`). Text answers are form values, as
  on the web route. A JSON body cannot carry files: a required file field answers 422 "Choose
  a file." There is no base64 in JSON, which would make the body a third larger and hold it
  in memory.
- **Definition.** A file field gives `accept` (names), `accept_types` (MIME types and
  extensions, ready for the HTML attribute), `max_size` (bytes) and `max_files`.
- **OpenAPI** (`openapi/forms.go`). `FormField` gains `file` and its three properties; the
  submit path gains the multipart body; the download path is added with
  `application/octet-stream`; a `SubmissionFile` schema is added.
- **TypeScript** (`tsgen/forms.go`). The union gains
  `(FormFieldBase & { type: 'file'; accept: string[]; accept_types: string; max_size: number; max_files: number })`,
  and the submission read type gains `files: SubmissionFile[]`. The goldens change on
  purpose (`make update-golden`).

**Audit events.**

- `submission.file_downloaded`: form, submission, file ID and size. It carries no file
  name, since a name such as `Ada_Lovelace_CV.pdf` is personal data, as section 7 rules for
  every event.
- The three deletion events gain `files`.
- No new event names.

**`pannier:doctor`** names the forms disk and says whether it is local or a bucket. It warns
for an S3 disk without `URL` (the bucket's policy cannot be seen). It lists the forms that
accept files and says that core does not scan them, pointing at docs/forms.md.

**New code and reused code, in short.**

- **New:**
  - in `internal/forms`: the block, its checks, `CheckFile` with the ZIP directory check,
    the name's format characters, the extension check and the hash;
  - in `store`: the files table and its migration, `Event.Files`, the write step, file paths
    in `removeSubmissions`, the sweep and the daily budget;
  - in the root: the start-up refusal, the routes' middleware, the download routes and the
    view's file input with its script;
  - in `internal/backup`: the backup format 2;
  - in `admin/src`: the files in the pane and the table, and the exports.
- **Reused:**
  - from Laravel Go: temporary files, type detection, multipart parsing and folding, route
    limits, `DiskDownload` and its headers, `db.AfterCommit`;
  - from Pannier: `store.MediaDisk` and the `mediaDisk` adapter, `cleanFilename`,
    `UploadMedia`'s order of writes, `removeSubmissions` as the one path for deletions,
    `pannier:forms prune` and its schedule, and the backup's walk and restore of a disk.

### Dependencies

None new. `github.com/gabriel-vasile/mimetype` v1.4.16 is already a direct dependency (used
by `agents_tools.go`, and by Laravel Go's `web.Upload`); `archive/zip`, `crypto/sha256` and
`unicode` are the standard library.

### Risks, and the test that proves each

| Risk | Defence | Test |
| --- | --- | --- |
| A renamed executable (`cv.pdf` holding a Windows or ELF binary; `cv.exe` holding a PDF; `cv\u202Efdp.exe`) | Type from bytes on the allow-list; name and type must agree; format characters removed | Submit each through the API and the web route: 422 on the field; nothing on the disk; no row |
| A polyglot (a JPEG with a ZIP appended; a PDF that is also HTML; a DOCX with bytes before its first header) | Type from the leading bytes; ZIP types must start at 0 and end at their directory; download as an attachment with the checked type, `nosniff`, `sandbox` CSP and CORP | The JPEG+ZIP is stored as `image/jpeg` and downloads as `.jpg` with those headers; the PDF+HTML downloads with `application/pdf` and the headers; the DOCX with a prefix is refused |
| A ZIP bomb in a DOCX (a nested archive in the style of 42.zip, an entry declaring 4 GiB, 100,000 entries) | Central directory only; declared sizes, ratios and entry counts; nothing decompressed | Each is refused, and a counting `io.ReaderAt` shows the check read under 64 KiB of the file |
| A path in a file name (`../../x.pdf`, `..\\..\\x.pdf`, `/etc/x.pdf`, `C:\x.pdf`, a NUL) | Laravel Go keeps the base name; `cleanFilename`; paths are random and never use the name; the local disk refuses paths outside its root | The file is stored at `submissions/<form>/<uuid>`, its name is `x.pdf`, and nothing exists outside that directory |
| A public disk | Refused at start-up | Start-up fails, naming `forms.Config.Disk`, for `public`, a `LocalDisk{Public: true}`, a `CloudDisk` and an `S3Disk` with `URL`, the media disk, and a read-through disk over `public` |
| A download without `read` on `@submissions` | `AllowSubmissions` on both routes; the file must belong to the submission | 403 for a role without it, for `*`, for a role with another form's subject, and for a token; 404 for another submission's file ID; no audit event for a refusal; one `submission.file_downloaded` for a success |
| A file left after a failed write | Written before the transaction only when no hook looks; deleted on any error | A `BeforeWrite` hook that refuses, a `BeforeCommit` hook that fails, a database error on the files insert, and a disk that fails on the second file: no file and no row left |
| A crash between commit and delete | The sweep in `pannier:forms prune` | Delete a submission with a disk whose `Delete` fails: the file stays; the clock moves a day; the prune removes it and logs a count. A file with no row less than a day old stays |
| Limits per file and per submission | Field limits, `MaxFileSize`, `MaxUpload`, per-form route limits, the daily budget | One byte over `max_size` is a 422 on the field; `max_files + 1` is a 422; over `MaxUpload` is a 413 in the visitor's language on both routes; a form with no file field refuses a 100 KiB multipart body; the budget's 422 |
| The rate limits | Moved into middleware before the body | Over the per-address limit, a multipart request is answered 429 before `ParseInput`: with `TMPDIR` set to the test's own directory, it stays empty |
| Malware the allow-list lets through (a PDF with JavaScript, a macro-free DOCX exploit) | No processing on the server; the admin's warning; attachment downloads; `Event.Files` for a scanner | The ClamAV recipe's hook runs in `app/` against a fake `clamd` (a test listener that answers `FOUND` for the EICAR string), and its refusal is a 422 |
| Personal data leaking through files | Audit events carry no names; no file in emails, webhooks, the jobs table or logs; erasure and retention delete files | The deletion paths each leave no file; the sweep logs no name; the mail and webhook goldens show names only where values are allowed |

### Questions for the owner

1. **The allow-list: PDF, PNG, JPEG, WebP, plain text, DOCX, ODT, as section 10 says?**
   Recommended: yes. Alternatives: add HEIC (phone photos), or XLSX and ODS
   (spreadsheets, checked like DOCX). Or drop DOCX and ODT and ask for PDFs only, which
   removes the ZIP check and most of the risk. CSV, legacy `.doc`, RTF and ZIP stay out:
   CSV runs formulas when opened, and the others are where Office exploits live.
2. **Sizes: 5 MiB per file by default, at most 20 MiB (`MaxFileSize`); 1 file per field by
   default, at most 5; 25 MiB per submission (`MaxUpload`); 1 GiB of files per form per day
   (`FileBytesPerFormDay`)?** Recommended: yes; the daily budget is new and stops a flood
   filling the disk. Alternative: 10 MiB by default and 50 MiB at most for sites that take
   portfolios, with a 100 MiB submission.
3. **Thumbnails of images?** Recommended: no, as section 10 says: making one means decoding a
   stranger's file on the server. Alternative: Later, in a separate process with limits,
   which is its own ADR.
4. **ClamAV: a ready-made hook in core, or a recipe?** Recommended: a recipe in
   docs/forms.md, with the same code in `app/` as a hook its tests run against a fake
   `clamd`, so the recipe cannot rot and core owns no scanner protocol or its outages.
   Alternative: `forms.ClamAV{Address: "unix:/run/clamav/clamd.ctl"}` in `pannier/forms`.
5. **A starter showing an upload?** Recommended: no; the starters' contact forms stay as they
   are, and the reference app `app/` gets a "Job application" form with a file field for the
   tests and the e2e run. Alternative: Studio's contact form gets an optional "Attach a
   brief" field.
6. **Files of spam: not written for the honeypot, kept for hook and "captcha unavailable"
   spam?** Recommended: yes. Alternatives: keep all (simplest, more strangers' files on disk)
   or none (a real person caught by mistake loses the attachment).
7. **Files attached to notification emails?** Recommended: never; the email names the files
   and links to the submission. An attached copy sits in mailboxes, outside retention and
   erasure, and providers cap sizes. Alternative: attach files under 5 MiB when a rule asks.
8. **A person's export (a subject access request): JSON with each file's metadata, and the
   files downloaded one by one from Find a person?** Recommended: yes for phase 4.
   Alternative: one ZIP with the JSON and the files, which needs a streamed archive and a
   size limit.
9. **A small script in `pannier::form` that checks sizes before sending?** Recommended: yes,
   loaded like the captcha's, so a visitor with a 30 MB file learns it before waiting for the
   upload. Without it the server's message still arrives. Alternative: no script.
10. **Build phase 4 after ADR 0054's step 6?** Recommended: yes, as ADR 0054 plans. Built
    before it, every new name would move again in step 6. Alternative: build now in the
    root layout and add its names to step 6's table.
11. **Close the 16 MiB upload ceiling on the submit routes now, in a patch release?**
    Recommended: yes, one line on each route (`Uploads: MaxBody`) and a test; it does not
    wait for phase 4.

### Build plan

Each step is a commit with its tests on SQLite and PostgreSQL. The last step adds
docs/forms.md, ROADMAP and CHANGELOG.

| Step | What | Days |
| --- | --- | --- |
| 0 | (Before, if question 11 is yes) the submit routes' `Uploads` ceiling, in a patch | 0.5 |
| 1 | `internal/forms`: the `file` block, its sub-fields, the form's checks, the locale structure check, the definition's keys, validation of required and count; OpenAPI and TypeScript; goldens | 1.5 |
| 2 | `internal/forms/files.go`: the allow-list, `CheckFile`, the ZIP directory check, the name's format characters and extension, the hash; `cleanFilename` moved; fuzz test and hostile samples | 1.5 |
| 3 | `store`: the migration, `SubmitInput.Files`, the write step, `Event.Files`, the daily budget, `Submission.Files`, file paths in `removeSubmissions`, the sweep in the prune | 2.5 |
| 4 | Root and `pannier/forms`: `Disk`, `MaxFileSize`, `MaxUpload`, `FileBytesPerFormDay`; the start-up refusal; the routes' middleware (limits, rate limits, 413 message); uploads taken out of the answers; the two download routes with audit; `FormsService.OpenFile`; doctor | 2 |
| 5 | Admin: the pane's files and warning, the table's column, exports and Find a person; `t()` strings in every locale | 1.5 |
| 6 | `pannier::form`: enctype, the file input, "Choose the file again", the size script; visitor messages in 14 languages | 1 |
| 7 | Backups: format 2, `--no-form-files`, restore, re-applied deletions with files | 1 |
| 8 | The ClamAV recipe and its hook in `app/` with a fake `clamd`; the reference app's job application form; an e2e test (upload, see the file, download, axe); docs/forms.md, docs/hooks.md, docs/backups.md, docs/security, ARCHITECTURE.md | 1.5 |

**Tests**, beyond the risks table:

- each sub-field's limits in the form's check;
- the structure check across locales;
- a file field's name refused once there are submissions;
- a required file field with no file;
- a JSON submission to a file form;
- an idempotent repeat that stores no second file;
- `Event.Files` read in `BeforeWrite` and refusing one file;
- `Event.Files` nil in `AfterWrite`;
- a sensitive file field masked in the table and left out of exports and emails;
- webhook values with file metadata only;
- formula prefixing of a file name in CSV;
- each deletion path (manual, form deleted, retention, spam, erasure, re-applied after a
  restore) removing files after the commit, and none removed on a rollback;
- a backup with and without `--no-form-files`, and a format 1 archive still restoring;
- an older build's refusal of format 2 (by the number);
- the download headers;
- a download of a file missing from the disk;
- the honeypot's files not written;
- the doctor's lines.

**Estimate:** about 13 working days with step 0, M at its upper end, which matches section
10's "about 2 weeks". The phase starts once ADR 0054's step 6 has landed.

## Owner's decisions, 2026-12-20

The owner accepted every recommendation of the phase 4 note's questions: the allow-list as
listed; the sizes as listed (5 MiB a file by default, at most 20; one file a field by default,
at most 5; 25 MiB a submission; 1 GiB of files a form a day); no thumbnails; ClamAV as a
recipe with a tested hook in `app/`, not in core; no starter with an upload, a job application
form in the reference app; honeypot spam's files never written, the others' kept; no email
attachments; a person's export lists the files; a size check in `pannier::form`; phase 4
built after ADR 0054's step 6; and the upload ceiling on the submit routes fixed at once, in
a patch release (0.5.1).

## Note, 2026-12-22: phase 4, part 1 built

Steps 1 to 4 of the phase 4 build plan are built: the `file` block and its checks, `CheckFile`
(`internal/forms/files.go`), the store's table, write step, `Event.Files`, budget, reads,
deletions and sweep, and the root's settings, start-up refusal, route middleware, downloads,
`FormsService.OpenFile` and doctor. Steps 5 to 8 (the admin's screens, `pannier::form`,
backups, the ClamAV recipe and the reference app's form) are part 2. Until step 7,
`pannier:backup` prints one warning line when the forms disk holds files. Until steps 5 and 6,
the form builder already offers the block (it is in `forms.Blocks()`), the submission pane
shows a file field's answer as its files' IDs, and `pannier::form` has no file input, so a
form with a file field is for a front end or the API.

What differs from the note of 2026-12-20:

- **A ZIP is judged by its directory, not by mimetype's guess.** mimetype guesses a ZIP's
  format from the local headers in its first bytes, and may call a real DOCX
  `application/zip`. Any of `application/zip`, the DOCX type and the ODT type goes to the
  directory check, which decides between DOCX and ODT by their parts. ZIP64 is refused
  outright (no document needs 65,535 entries or 4 GiB), before the directory is read. The
  end record is looked for in the last kilobyte first, so a bomb is refused after reading
  well under 64 KiB, and the central directory must end where the end record starts.
- **`path` is nullable.** A file the honeypot caught has its row but no path. The daily
  budget sums stored files only, so a bot filling the honeypot cannot use up real visitors'
  budget, and a download of such a file is the 404 that says it is not kept.
- **The budget is the 24 hours before the submission**, not a calendar day.
- **A field's own error message replaces only "Choose a file."**, not the reason a file was
  refused (its type, its name, its size), which the visitor needs to fix it.
- **The limits are set before the CSRF check too.** The first middleware of the web and API
  groups (`takesNoFiles`, `uploads.go`) sets the form's own limits on the two submit routes
  and none for every other route and every form without a file field, open and published.
  On the web route it also allows no file to an address over a rate limit (checked without
  counting), so a cross-site request whose body the CSRF check reads never writes a limited
  visitor's file: it gets Laravel Go's 413 rather than the 429. The limits are counted in
  the route's own middleware, after the token or the session and before the body is read.
- **A request with more files than its form's fields take together is a 413**, as Laravel
  Go refuses it while reading; one file over a field's `max_files` within that is the 422.
  The routes' static limits are `MaxUpload + MaxBody + 64 KiB` and 25 files.
- **The 413's language** is the API's `?locale`; on the web route it is the site's default
  locale, since the body that carries `_locale` is the one refused. Step 6 may put the
  locale in the form's action.
- **`OpenFile` returns an `io.ReadCloser` only**; a file's details are in
  `Submission.Files`. A file never written, or missing from the disk, matches
  `fs.ErrNotExist`.
- **Every `Range` that starts at byte 0 is recorded**, and so is a range of another unit
  (served whole). A conditional request answered 304 is recorded too, as the handler cannot
  know before serving.
- **The sweep needs a disk that says when a file last changed**, as Laravel Go's do; with
  one that cannot, it keeps every file.
- **`CleanFilename` removes format characters from media names too**, being the one copy.
- **Store names**: `store.WithSubmissionFiles(disk, name)`, `SubmissionFile`,
  `SubmittedFile`, `StoredFile`, `SubmitInput.Files`, `FileLimits` and `FileBytesPerDay`,
  `SpamHoneypot`, `ErrSubmissionFileMissing`, `ErrNoSubmissionFiles`,
  `SweepSubmissionFiles`. The API's internal `Forms` interface takes `Limits()` in place of
  `MaxBody()`.
- **Tests**: the hostile samples are written by `internal/forms/samples` at test time, and
  the test application fakes the `local` disk as it fakes `public`.
- **Found in review, before merging.** The sweep deleted every old file under `submissions/`
  that no row named, the application's own included; it looks only at
  `submissions/<uuid>/<uuid>` now, and the guide says not to share a disk between sites or
  environments. Cutting a file name to 255 characters counted it again for each character
  dropped, so a long name cost its length squared (about 40 ms for the longest Laravel Go
  lets through, 16 KiB); it is counted once.

## Note, 2026-12-22: phase 4, part 2 built

Steps 5 to 8 of the phase 4 build plan are built: the admin's screens, `pannier::form`'s
file input and script, backups with the forms' files, and the ClamAV recipe with its hook
and the Job application form in the reference app. Phase 4 is complete.

The risks the note of 2026-12-20 left to part 2, and their tests:

| Risk | Test |
| --- | --- |
| Malware the allow-list lets through | `app/tests/feature/clamav_test.go`: the recipe's hook against a fake `clamd` refuses the EICAR file on its field (in English and French) with nothing stored, scans a clean file once, and keeps the submission as spam, with its file, when `clamd` cannot be reached |
| Personal data leaking through files | `TestEmailsNameFilesAndTheirSizes` (names and sizes, no ID, the sensitive field left out); `TestWebhookValuesGiveFilesAsMetadata` (five keys, no link, no bytes, the sensitive field left out); `TestTheAdminShowsFilesAsNamesAndDownloadLinks` (the table, the pane, CSV with a formula defused, JSON and Find a person, sensitive files out of the exports unless chosen); `TestBackupHoldsAndRestoresFormFiles` (no visitor's file name in what the backup prints) |
| A path in a backup | `TestArchiveRefusesFormFilesOutsideTheirPlace`: 13 hostile names under `submissions/`, a symlink, a hard link and a directory are refused before anything is written |
| A public disk, in a real application | `TestAnApplicationWithAPublicFormsDiskDoesNotStart`: `laravel.New` fails naming `Forms.Disk` and `"public"`, and starts with the default |

The note's other tests for these steps: `TestBackupWithoutFormFiles`,
`TestRestoreDeletesAgainTheFilesOfDeletedSubmissions` (a deletion re-applied after a restore
removes the file the restore wrote back), `TestFormatOneArchiveStillRestores`,
`TestOlderBuildRefusesFormatTwoByNumber`, `TestRestoreRefusesFormFilesItCannotPlace`; the
view's `TestTheFormViewDrawsAFileInput`, `TestAFileFieldAsksForTheFileAgainAfterAnError`
and `TestTheWebRoutesTooLargeIsInTheVisitorsLanguage`; and `admin/e2e/form-files.e2e.ts`
(upload, the pane with its warning and no `<img>`, the download's name, Find a person and
erasure, the files script refusing a 5 MB + 1 byte CV, axe on each screen).

What differs from the note of 2026-12-20:

- **The warning is shown once**, above a submission's answers when any of them holds a
  file, not above each list, and above Find a person's results when they hold files.
  The erasure dialog says the files go too, and that copies already downloaded cannot be
  reached, only when the submissions chosen have files.
- **The table's file column** follows the table's rule for every column: the first three
  questions are shown, so a file field further down shows in the pane only.
- **`store.FormRef.Locale`** is new: the language a visitor sent a form in, for a create,
  so a hook's refusal (the ClamAV recipe's) is in their language.
- **The form's address carries its language** (`{Forms.Path}/{slug}?locale=el`) when it
  is not the site's default, for every form: the files' 413 and the rate limit's 429, both
  given before the body and its `_locale` are read, are now in the visitor's language on
  the web route too.
- **"Choose the file again"** comes from a flash, `pannier_form_files`, holding the ids of
  the file inputs that held files in the submit that failed
  (`forms.Control.ChosenBefore`). It shows only on those fields, and not on a field whose
  own error already says why (which tells the visitor to choose again).
- **The files script** reads its limits and messages from `data-` attributes, which the
  view fills in the visitor's language; it checks on change and before sending, in the
  capture phase so a captcha's own submit handler does not run for a form that is not
  sent, writes under the input and in `.pannier-files-status`, and focuses the input.
  Two visitor messages are new: `fileHelp` and `fileHelpMany`, the help under the input.
- **Backups**: the forms' files are listed from the forms disk, as media's are, keeping
  only paths of the form `submissions/<uuid>/<uuid>` (lower-case canonical UUIDs); a
  restore refuses an archive whose form files its manifest does not list, or that a site
  without forms cannot place, before anything is changed. `form_files` is left out of the
  manifest of a site without forms. `backup.created` gains `form_files_included`,
  `form_files` and `form_files_bytes`. The backup prints that the archive holds strangers'
  files and should be encrypted. Part 1's warning line is gone.
- **The ClamAV hook** reads `CLAMD_ADDRESS` when it runs and does nothing without it, so
  the reference app needs no scanner to start. Any error, an `ERROR` reply included (a file
  over clamd's `StreamMaxLength`), keeps the submission as spam.
- **A file field's size is in megabytes.** The note stored bytes and edited MiB, which would
  need a field that converts on save. The form holds a whole number of megabytes instead,
  `max_size_mb` (1 MB is 2²⁰ bytes, as everywhere in forms), so an editor never types bytes;
  the definition still gives a front end `max_size` in bytes. A site whose
  `Forms.MaxFileSize` is not a whole number of megabytes rounds up in the form's check, and
  its own limit still applies to each file.

## Note, 2026-12-22: the security review of 0.6

An independent review of what is new since 0.5.1 found two things here, both fixed:

- **A file could be downloaded without a record.** The download was recorded only when the
  first range asked for began at the first byte, so `bytes=-1000000`, or everything but the
  first byte, left none. A `Range` is ignored now: each answer is the whole file, at most
  `MaxFileSize`, and is recorded.
- **The ClamAV recipe's timeout was per file**, so a submission of 25 files could hold its
  transaction, and SQLite's write lock, for 250 seconds. It is for all of them together.

Left as it is: on PostgreSQL, submissions of one form that commit at the same moment may pass
`FileBytesPerFormDay` by what they hold between them, which the rate limits bound. A lock on
the form would hold every other submission of it while a scanner runs.
