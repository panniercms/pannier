# 45. Webhooks

Status: Accepted, 2026-12-10. Builds on the extension points ([ADR 0016](0016-extension-points.md)),
IDs and versions ([ADR 0006](0006-ids-and-time.md), [ADR 0007](0007-versions.md)), the delivery
API and private fields ([ADR 0023](0023-delivery-api.md)), drafts
([ADR 0024](0024-drafts-and-publishing.md)), backups ([ADR 0027](0027-backup-and-restore.md)),
localisation ([ADR 0029](0029-content-localisation.md)), the local API, hooks and the event list
([ADR 0030](0030-local-api-and-hooks.md)), audit, service accounts, comments and reviews
([ADR 0031](0031-releases-reviews-and-audit.md)), forms ([ADR 0034](0034-forms-and-submissions.md)),
mail ([ADR 0035](0035-mail-settings-and-delivery.md)), notifications
([ADR 0042](0042-notifications.md)) and field and record permissions
([ADR 0043](0043-field-and-record-permissions.md)). Takes up the roadmap's Milestone 2 line
"Webhooks, signed with a format-versioned scheme (see docs/security/cryptography.md)", ADR 0030's
phase 4 ("webhooks on the event list, with an outbox (own ADR)"), ADR 0034's phase 5 and the
webhook paragraphs of ADRs 0031 and 0043.

## Context

Sites built on Pannier need to tell other systems that content changed: rebuild a static site or
purge a CDN when an article is published, push a lead to a CRM when a form is submitted, post to
a team chat when a review is waiting, sync a search index. Today an application can do this only
in Go, with `laravel.ListenQueued` on `pannier.Changed`. A site that runs Pannier as a headless CMS
(a Next.js or Astro front end, a mobile app) has no Go code to put a listener in; it needs an HTTP
callback.

Webhooks are public API in four ways at once: the **event names**, the **payload format**, the
**signature scheme** and the **delivery promises** (retries, ordering, idempotency). Receivers
written against them break if any of the four changes, so this record settles all four before
anything is built, and leaves room to change each with a version number.

They are also a way **out** of the site: data leaves Pannier for a URL an administrator typed.
That makes them a permissions question (what may the receiver see?), a privacy question (form
values, names) and a server-side request forgery question (may the URL point at the server's own
network?).

### What exists today

- **The event list** (ADR 0030, `events.go`). `pannier.Changed{Op, Collection, ID, Version,
  ChangesetID, Actor, ChangedFields, Record, Previous, RestoredFrom, Schedule}`,
  `pannier.MediaChanged{…}`, `pannier.ScheduleFailed{…}` and `pannier.Submitted{Form, Submission}`
  each have an `EventName()` (`record.published`, `media.created`, `schedule.failed`,
  `submission.created`). `pannier.EventNames` lists the eleven names fixed by ADR 0030:

  ```
  record.created  record.updated  record.deleted  record.published  record.unpublished
  record.scheduled  record.unscheduled  schedule.failed
  media.created  media.updated  media.deleted
  ```

  ADR 0034 added `submission.created|updated|deleted`; ADR 0031 promised `review.requested`,
  `review.approved` and `release.published`, and noted there is no public event for comments yet.
- **Events run after the outermost commit** and are dropped on rollback. A listener registered
  with `laravel.ListenAtDispatch` runs **inside** the transaction, and its error rolls the write
  back. ADR 0030 decided that webhooks are written to an outbox in that position, so a crash
  between the commit and the HTTP call loses nothing.
- **Mail events** `pannier.MailSent` and `pannier.MailFailed{ID, Mailable, Connection, Err, Final}`
  carry codes, never addresses (ADR 0035).
- **Audit names** in `audit/audit.go`, among them `schema.applied`, `backup.created`,
  `backup.restored`.
- **Bulk actions** (`internal/adminui/bulk.go`) write each record in its own transaction, the
  versions sharing one changeset.
- **Versions** keep a full JSON snapshot of each record after every change (ADR 0007), so "the
  record at version N" can be read at any later time.
- **Permissions** (ADR 0043): the store reads through a view per principal: field rules (hidden,
  read-only), `schema.Private`, own-record rules, per-locale grants. ADR 0043 says webhooks "deliver
  as the subscription's principal through the view".
- **Service accounts** (ADR 0031 phase 2): users of kind `service` that cannot sign in.
- **System subjects** not covered by `*`: `@users`, `@roles`, `@audit`, `@mail`, `@submissions`,
  `@workflows`.
- **The queue.** Pannier's mail jobs use Laravel Go's queue with five tries over about 2.5 hours
  (`mailsettings.JobOptions`). The reference app and the Journal starter run
  `QUEUE_CONNECTION=sync`, where a job runs inside the request that dispatched it, and
  `queue.JobFailed` is never dispatched (ADR 0042 works around this).
- **The scheduler** runs `PublishDue` every minute and the prunes at night, each `OnOneRunner`.
- **An SSRF guard** exists for mail: `mailer/conn.go`'s `guard` is a `net.Dialer` `Control`
  function that checks the resolved address at dial time, refusing loopback, private, link-local
  and cloud metadata addresses unless the environment allows private hosts (ADR 0035, section 8).
- **ADR 0035's alert webhook**: an optional HTTPS URL receiving `{"text": "…"}` for Slack-style
  chat. It is a notification channel, not a subscription, and this record does not replace it
  (question 11).
- **Encrypted settings**: the mail secret, AES-256-GCM with `APP_KEY`, readable after a key change
  through `APP_PREVIOUS_KEYS`, moved by `pannier:reencrypt` (docs/security/cryptography.md).
- **docs/security/cryptography.md**, rule 4: no public-key algorithm without an ADR; "Include a
  format version."

### What others do

From each product's public documentation, read on 2026-12-10 unless marked "from memory".

- **Standard Webhooks** ([spec](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md)),
  a vendor-neutral specification with verification libraries in many languages. Headers
  `webhook-id` (the message ID, the same on every retry: an idempotency key), `webhook-timestamp`
  (Unix seconds), `webhook-signature`. The signature is `v1,` followed by base64 of
  HMAC-SHA256 over `id.timestamp.body`; several signatures are separated by spaces, so two secrets
  can sign during a rotation. Secrets are 24 to 64 random bytes, base64 with a `whsec_` prefix,
  unique per endpoint. `v2a` is Ed25519 (it replaced a deprecated `v1a`). It recommends retries
  over several days with exponential backoff and jitter, only 2xx as success, not following
  redirects, disabling on `410`, honouring `Retry-After`, a 15–30 second timeout, payloads with
  `type`, `timestamp` and `data`, and an egress proxy or isolated network against SSRF.
  **Pannier takes** the `v1` scheme and headers whole, so receivers can use the existing libraries.
  **Rejects** `v2a` for now (public-key, not post-quantum; rule 4).
- **Stripe** (from memory). `Stripe-Signature: t=…,v1=…`, HMAC-SHA256 over `t.body`, a five-minute
  tolerance in its libraries; retries for up to three days with backoff; no ordering guarantee,
  and it tells receivers to fetch the object if order matters; an endpoint failing for days is
  disabled with an email; rolling a secret keeps the old one signing for up to 24 hours. **Takes**
  the three-day retry window, the overlap on rotation, "no ordering" and disabling. **Rejects** its
  own header format, since Standard Webhooks is the same idea with libraries everywhere.
- **GitHub** ([failed deliveries](https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries)).
  A 10-second timeout; **no automatic retries**; a delivery log with manual Redeliver.
  `X-Hub-Signature-256` (HMAC-SHA256, hex; from memory). **Takes** the 10-second timeout, the log
  and Redeliver. **Rejects** having no retries.
- **Contentful** ([overview](https://www.contentful.com/developers/docs/webhooks/overview/),
  [verification](https://www.contentful.com/developers/docs/webhooks/request-verification/)).
  Topics per entity and action (`Entry.publish`, `Asset.delete`), filters by environment, entity
  and content type; delete and unpublish send a "tombstone" with `sys` only; up to 3 attempts in
  about a minute on 429 and 5xx; 30-second timeout, a timeout not retried;
  `X-Contentful-Idempotency-Key`. Signing is optional and space-wide: HMAC-SHA256 (hex) over a
  canonical request (method, path, chosen headers, body), with a timestamp and a 30–60 second
  TTL. Rotation is done by the receiver accepting two secrets. **Takes** filters by collection, and
  thin payloads for deletes. **Rejects** canonical-request signing (harder to verify, for little
  gain when the body carries everything), a site-wide secret, and a one-minute retry window.
- **Sanity** ([webhooks](https://www.sanity.io/docs/webhooks)). A GROQ filter chooses documents
  and a GROQ projection shapes the body; drafts are off by default, with a warning that they fire
  on almost every keystroke; 30-second timeout; two retries 30 seconds apart; 4xx except 429 is
  undeliverable; one request at a time per webhook; at-least-once; an `idempotency-key` header; an
  attempts log; optional secret, "modelled on Stripe". **Takes** drafts off by default, one request
  at a time per webhook, and the attempts log. **Rejects** a query language in the admin for now
  (Pannier's filters are collection, event and locale; projections are Later).
- **Strapi** (5, [webhooks](https://docs.strapi.io/cms/backend-customization/webhooks)).
  `entry.create|update|delete|publish|unpublish|draft-discard`, `media.create|update|delete`,
  `review-workflows.updateEntryStage` and `releases.publish` on paid plans; events chosen per content type
  in recent 5.x releases; the payload is the whole entry with relations populated, **private fields left out**;
  **no signing** (the docs suggest a custom header with a token, and show how a receiver *could*
  check an HMAC that Strapi does not send); no retries documented; `defaultHeaders` in config; never
  fires for users. **Takes** the event split (and keeping users out), private fields left out.
  **Rejects** unsigned delivery and full payloads by default.
- **Directus** (from memory). Version 10 deprecated its webhooks in favour of **Flows**, an
  automation builder whose triggers include item events and whose operations include an HTTP
  request; legacy webhooks were moved into Flows. **Rejects** an automation engine in core: Pannier
  sends signed events, and the receiver (or the application's Go code) decides what to do.
- **Payload** (from memory). No webhooks in core: applications write `afterChange` hooks that
  call `fetch`. Pannier has the same today (`AfterWrite`, `ListenQueued`) and finds it is not enough
  for headless sites, nor safe against crashes between commit and call.

Three lessons. Signing is uneven (Strapi none, Contentful optional and site-wide), and the one
shared specification has libraries a receiver can use in five minutes. Retry windows range from
none (GitHub) to three days (Stripe); content systems sit at the short end, which loses events
whenever a front end is redeployed. And the products that send whole records all needed a rule
for private fields, which in Pannier is the view ADR 0043 already built.

## Decision

### 1. Events

A webhook subscribes to events by name. Names are dotted, lower case, past tense for things that
happened, and **public API**: added in minor releases, never renamed (ADR 0030). Account events
(sign-ins, users, tokens, roles, invites) are **never** webhook events: they are personal data and
security events, and the audit log covers them (ADR 0030).

| Event | Fired when | Phase |
| --- | --- | --- |
| `record.created`, `record.updated`, `record.deleted` | a record's working copy is created, changed (including a restore, with `restored_from`) or deleted | 1 |
| `record.published`, `record.unpublished` | a record is published or unpublished, by a person, a token, a schedule or a bulk action | 1 |
| `record.scheduled`, `record.unscheduled` | a publish or unpublish is scheduled or cancelled | 1 |
| `schedule.failed` | a due schedule could not run | 1 |
| `media.created`, `media.updated`, `media.deleted` | a file is uploaded, its details or folder change, it is deleted | 1 |
| `webhook.test` | **Send test** in the admin or `pannier:webhooks test`; never matched by filters | 1 |
| `submission.created`, `submission.updated`, `submission.deleted` | ADR 0034, section 6; never for spam | 3 |
| `review.requested`, `review.approved`, `review.changes_requested` | ADR 0031: a record enters a stage that needs approval; an approval; a "Request changes" | 3 |
| `comment.created`, `comment.resolved`, `comment.reopened` | a comment or reply is posted; a thread is resolved or reopened | 3 |
| `mail.failed` | an email fails **for good** (`MailFailed` with `Final`), never the test email | 3 |
| `schema.applied` | `pannier:migrate` applies a plan (the audit event of the same name) | 3 |
| `release.published` | a release is published (ADR 0031 phase 4, not built); its records' own events carry the release ID | with releases |

`review.changes_requested` is new (ADR 0031 named only `requested` and `approved`, before "Request
changes" was built). A subscription chooses events from this list, or a whole family with
`record.*`, `media.*` and so on; `*` alone is not offered, so a new family added in a later
release never starts flowing to a receiver that did not ask for it.

**Drafts.** In a collection with drafts, `record.created` and `record.updated` describe the working
copy, which changes on every save. They are delivered only to subscriptions that tick **Include
draft changes** (off by default, as in Sanity) **and** whose role may `preview` the collection. A
static-site rebuild subscribes to `record.published`, `record.unpublished` and `record.deleted`.

**Bulk actions** send one event per record, as they write one version per record; the events share
a `changeset_id`, so a receiver that rebuilds a site can wait a few seconds and rebuild once per
changeset. Pannier does not batch payloads in phase 1 (Later: a debounce per subscription).
`event.Muted(ctx)` (seeders, imports) mutes webhooks too: no outbox row is written.

### 2. The payload, format 1

Every request is a `POST` with `Content-Type: application/json` and a body of this shape, with keys
in this order (ideas #22):

```json
{
  "format": 1,
  "id": "0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44",
  "type": "record.published",
  "occurred_at": "2026-12-10T09:41:07.512Z",
  "site": "https://example.com",
  "actor": { "kind": "user", "id": "0193…", "name": "Ada Lovelace" },
  "changeset_id": "0193…",
  "data": {
    "collection": "articles",
    "id": "0193…",
    "version": 12,
    "locales": ["en", "el"],
    "changed_fields": ["title", "body"],
    "restored_from": null,
    "record": { "...": "only when the subscription includes records (below)" }
  }
}
```

- **`format`** is this payload format. A change that would break receivers (a key removed or its
  meaning changed) makes format 2, chosen per subscription; format 1 is then kept for at least one
  minor release cycle (ADR 0017) and the admin shows which subscriptions still use it. Adding keys
  is not a breaking change, and receivers must ignore keys they do not know.
- **`id`** is the **event's** ID (UUIDv7, ADR 0006), the same for every subscription that
  receives it. The `webhook-id` header (section 4) is the **message's** ID, one per event and
  subscription, the same on every retry and on Redeliver: receivers deduplicate on it.
- **`occurred_at`** is the version's time (the commit), in UTC with milliseconds, not the time of
  sending.
- **`site`** is `APP_URL`, so one receiver can serve several sites, and section 7's address check
  has something to compare.
- **`actor`**: kind (`user`, `service`, `token`, `system`, `visitor`), ID and name, as on versions.
  For a visitor's submission, only `{"kind": "visitor"}`.
- **`data`** depends on the family. Records: collection, ID, version, `locales` (those whose values
  changed; every locale for publish, unpublish and delete), `changed_fields`, `restored_from`,
  `schedule` (`{action, at}`) for scheduling events, `release_id` when a release did it. Media: ID,
  version, `changed_fields`, `folder_id` (ADR 0044). `schedule.failed`: collection, ID, action and
  the reason code and English sentence. Submissions: as ADR 0034 section 6. Reviews: collection,
  ID, version, workflow and stage keys, verdict. Comments: collection, ID, thread ID, comment ID.
  `mail.failed`: the log row ID, the mailable and the reason code, never an address or subject.
  `schema.applied`: the collections added, changed and removed, by name.
- **`record`** (records and media only) is included only when the subscription ticks **Include
  the record** (section 3). For a delete it is the record as it was, for publish the published
  copy. It has the same shape as the REST API's single-record response (ADR 0023) for the
  subscription's role, with every locale it may read under `_locales`, relations as IDs (no
  expansion), and media fields as the API returns them.
- **Size.** A body over 256 KB is sent without `record`, with `"record_omitted": "too_large"`, and
  the receiver reads the record through the API. Thin bodies are small by construction.

The OpenAPI document gains a `webhooks` section (OpenAPI 3.1 has one) describing every event's
body, so the TypeScript and Go generators emit types for receivers (`WebhookEvent` as a union on
`type`).

### 3. A webhook reads as a role, through the view

A subscription has a **Reads as** role. Everything it receives is what that role may read through
the REST API, computed by the same view (ADR 0043), never more:

- **No event without read access.** An event about a record, media item, comment or submission is
  delivered only if the role may `read` it now: the collection (or `@media`, `@submissions` or
  `SubmissionsOf(form)`), its own-record rule (the webhook's principal owns nothing, so an
  `:own`-only grant sees no records), and, for draft events, `preview`. Otherwise the message is
  not created at all, so a receiver cannot even learn that a hidden record changed.
- **Fields.** Hidden fields (field rules) and `schema.Private` fields are left out of `record`
  **and** of `changed_fields`. An update whose changed fields are all hidden from the role is not
  delivered: nothing it can see changed. Locales the role may not read are left out of `record` and
  `locales`.
- **Submissions** (phase 3, ADR 0034): values only when the subscription ticks **Include submitted
  values**, its role may read the form's submissions, and its URL is HTTPS. Fields marked sensitive
  are never included. Spam never sends anything.
- **Comments** (phase 3): the text only with **Include the record**, following the record's read
  rule, since comments are about a record.
- **The default role is Public**: a new webhook sees published content and public fields only,
  which is what a static-site rebuild needs. Choosing a stronger role is a deliberate step.
- **Ceiling.** A person may choose only a role their own role covers, the rule `people.go` uses
  when assigning roles to people. Someone who cannot read submissions cannot make a webhook that
  sends them.
- **When.** Permissions are checked, and the body rendered, when the message is created (section
  5), shortly after the commit, from the version's snapshot (ADR 0007): the record **as it was at
  that version**, filtered by the role **as it is now**. A role changed later affects messages not
  yet created; a body already rendered is sent as it is, since retries must send the same bytes.

Why a role and not a service account: a webhook writes nothing, so it needs no identity in history,
and choosing a role is one dropdown where a service account is a user to create first. Question 2
offers the service account instead.

### 4. Signing: Standard Webhooks `v1`

Every request carries:

```
webhook-id: msg_0193b5c4-6a10-7f3d-8c22-91a0e6d5f001
webhook-timestamp: 1765359667
webhook-signature: v1,K5oZfzN95Z9UVu1EsfQmfVNQhnkZ2pj9o9NDN/H/pI4=
Pannier-Event: record.published
Pannier-Webhook: 0193…                (the subscription's ID)
Pannier-Attempt: 1
User-Agent: Pannier/<version>
```

- **The scheme** is [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks)
  `v1`: base64 of **HMAC-SHA256** over `webhook-id + "." + webhook-timestamp + "." + body`, the
  body as exact bytes. The `v1,` prefix is the **scheme's format version** that
  docs/security/cryptography.md asks for; a later scheme is a new prefix sent beside `v1` during a
  migration, so receivers move one at a time. The body's own `format` (section 2) versions the
  payload separately.
- **Secrets** are 32 bytes from `crypto/rand`, shown as `whsec_<base64>`, one per subscription.
  They must be readable to sign, so they are stored **encrypted** with `APP_KEY` (AES-256-GCM, like
  the mail secret), never hashed; `APP_PREVIOUS_KEYS` and `pannier:reencrypt` cover them. A secret is
  shown **once**, when the webhook is created or its secret rotated (like API tokens), never in
  versions (`{"set": true}`), logs, props or backups' plain text.
- **Rotation without downtime.** **Rotate secret** makes a new current secret and keeps the old one
  signing beside it for 24 hours (choosable: now, 1 hour, 24 hours, 7 days). During the overlap
  `webhook-signature` carries two signatures separated by a space, and a receiver that knows either
  secret accepts the request. **End the old secret now** stops the overlap early.
- **Replay.** Each attempt is signed afresh with the time of sending, so retries over three days
  still verify. Receivers should refuse a timestamp more than **5 minutes** from their clock and
  remember `webhook-id`s for at least that long. The docs say so, and both snippets do it.
- **No public-key signatures.** Standard Webhooks' `v2a` (Ed25519) would let a receiver verify
  without a shared secret, but it is public-key cryptography without a post-quantum option, which
  rule 4 asks to avoid. If receivers ask for it, an ML-DSA scheme gets its own ADR and a new prefix.
  HMAC-SHA256 with a 256-bit key is what current guidance treats as safe against known quantum
  attacks.

**Verifying, in Go** (standard library only; Pannier also ships it as `webhook.Verify` in a small
package with no Laravel Go import, so Go receivers can import it alone):

```go
func Verify(secret string, h http.Header, body []byte, now time.Time) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return errors.New("webhook: bad secret")
	}
	id, ts := h.Get("webhook-id"), h.Get("webhook-timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errors.New("webhook: bad timestamp")
	}
	if d := now.Sub(time.Unix(sec, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return errors.New("webhook: timestamp outside the five-minute window")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, sig := range strings.Fields(h.Get("webhook-signature")) {
		version, value, ok := strings.Cut(sig, ",")
		got, err := base64.StdEncoding.DecodeString(value)
		if ok && version == "v1" && err == nil && hmac.Equal(got, want) {
			return nil // then skip it if id was seen in the last five minutes
		}
	}
	return errors.New("webhook: no valid signature")
}
```

**Verifying, in JavaScript** (Node, Deno, Bun; read the raw body before any JSON parsing):

```js
import { createHmac, timingSafeEqual } from "node:crypto";

export function verify(secret, headers, rawBody, now = Date.now()) {
  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64");
  const id = headers["webhook-id"];
  const ts = headers["webhook-timestamp"];
  if (!/^\d+$/.test(ts ?? "") || Math.abs(now / 1000 - Number(ts)) > 300) return false;
  const want = createHmac("sha256", key).update(`${id}.${ts}.`).update(rawBody).digest();
  return (headers["webhook-signature"] ?? "").split(" ").some((part) => {
    const [version, value] = part.split(",");
    if (version !== "v1" || !value) return false;
    const got = Buffer.from(value, "base64");
    return got.length === want.length && timingSafeEqual(got, want);
  });
}
```

The Standard Webhooks libraries (`standardwebhooks` for JavaScript, Python, Go, PHP, Ruby and
others) verify Pannier's requests unchanged. docs/webhooks.md shows both snippets, a library example,
and a test request with a fixed secret, timestamp and signature that receivers can check their code
against.

### 5. Delivery

**The outbox, in the transaction.** A listener registered with `laravel.ListenAtDispatch` on
Pannier's events writes one row to **`pannier_webhook_events`** (ID, type, subject, subject ID,
version, changeset, actor, locales, changed fields, time) inside the write's transaction, so it
commits or rolls back with the write. It writes only when an enabled subscription's event and
collection filters could match (a cached list, refreshed when subscriptions change), so a site
without webhooks pays nothing. Permissions are not checked here, to keep the transaction short.

**Messages, after the commit.** A fan-out step reads new events, matches each against the
subscriptions (event, collection, locale, drafts, role read access), renders the body (section 3)
and inserts one **`pannier_webhook_messages`** row per match: message ID, event ID, subscription,
body, status `pending`, attempts, `next_attempt_at`. The event row is then marked done. Events with
no match are deleted.

**Who sends.** The messages table is the queue, so that retries, the log, Redeliver and pausing are
all rows Pannier can show, which Laravel Go's queue does not expose (ideas #34):

- **With a queue worker**, the commit dispatches a `pannier.webhooks.deliver` job (`AfterCommit`)
  that fans out the event and makes each message's first attempt at once.
- **A scheduled task, `pannier:webhooks deliver`, every minute** (`OnOneRunner`, without
  overlapping) fans out any event not yet done and attempts every message due. It is the safety net
  after a crash, and it makes the retries.
- **On `QUEUE_CONNECTION=sync`** no job is dispatched, since a sync job would make the editor's
  Save wait for a stranger's server: deliveries go out from the every-minute task, up to a minute
  late. `pannier:doctor` says so, and the Webhooks page shows "Sent within a minute; run a queue
  worker to send at once."

Rows are claimed with a conditional update (`locked_until`), so two runners never send the same
attempt.

**An attempt.**

- `POST` with a **10-second** total timeout (5 seconds to connect), TLS certificates always
  checked, Go's defaults (docs/security/cryptography.md rule 5), no option to skip verification.
- **Success is a 2xx.** Anything else is a failure with its code: `timeout`, `refused`, `dns`,
  `tls`, `redirect`, `status_4xx`, `status_5xx`, `too_large`, `blocked_address`.
- **Redirects are not followed**: a 3xx is a failure that shows its `Location`, so an
  administrator can update the URL.
- **`410 Gone` disables the subscription** at once (the receiver said it no longer exists).
- **`429` and `503` with `Retry-After`**: the next attempt waits that long, at most 6 hours.
- **The response** is read up to 64 KB, then the connection is closed; the first 1 KB is kept in
  the log as text with control characters removed, shown only to `@webhooks` readers.

**Retries.** Up to **9 attempts over about three days**: at once, then 1 minute, 5 minutes, 30
minutes, 2 hours, 6 hours, 12 hours, 24 hours, 24 hours later, each with ±10% jitter. All failures
are retried (a 401 or 404 is usually a receiver being redeployed), except `410` and
`blocked_address`. After the last attempt the message is `failed`: the log row **is** the dead
letter, and **Redeliver** sends it again.

**Ordering is not guaranteed.** Receivers must not rely on it, as with Stripe and Sanity. Pannier
sends **one request at a time per subscription** by default (choosable up to 8), oldest message
first, so a healthy receiver sees events in commit order. But a failing message does not block
later ones, and a retry may arrive after newer events. `data.version` increases with every change
to a record, so a receiver can ignore an older version than one it already handled. Site-wide, at
most `Webhooks.Concurrency` requests (default 16) are in flight.

**Idempotency.** `webhook-id` is the same on every attempt and on Redeliver; receivers deduplicate
on it. The event `id` lets a receiver with several subscriptions see that two messages are the same
event.

**Disabling after repeated failure.** When a message fails for good and the subscription has had no
successful delivery for **72 hours**, it is **disabled** (`disabled_reason: failing`). Its pending
messages stay, paused. Enabling it again asks: **Send the N waiting** or **Discard them**. A
disabled webhook raises a notification (section 7).

**Paused** is the same state set by hand (**Pause**), and by section 6's safety rules.

**Send test** sends a `webhook.test` event to the URL right away and shows the result in the dialog
(status, time, the response's first 1 KB, or the failure in a sentence). It is a message like any
other, in the log, never retried. At most 10 a minute per person.

**Redeliver** sends a delivered or failed message again with its stored body, the same `webhook-id`
and a fresh signature. **Redeliver failed since…** does it for every failed message of a
subscription in a time range, oldest first.

**The delivery log.** Each message lists its attempts (`pannier_webhook_attempts`: time, duration,
status code or failure code, response excerpt). Filters: status, event, time. Kept for
**30 days** (`Webhooks.LogRetention`), pruned by `pannier:webhooks prune` daily at 03:45; message
bodies that carried submission values are dropped as soon as they are delivered, and Find a
person's erasure (ADR 0034) deletes pending messages that carry the person's values. Bodies of other
messages are kept with the row, for Redeliver, until the prune.

**SSRF protection.** The URL must be `https://` on a public address. The check runs at **dial
time**, after DNS resolution, with the `Control` function the mailer already has (moved to a shared
`internal/netguard` package), so DNS rebinding does not help:

- Refused always: the cloud metadata addresses (`169.254.169.254`, `fd00:ec2::254`), unspecified
  and multicast addresses.
- Refused unless `PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow`: loopback, private (RFC 1918, unique local),
  link-local and shared (100.64.0.0/10) addresses. With it set, `http://` is accepted too, for
  local development (`http://localhost:3000/api/revalidate`). `pannier:doctor` warns when it is set
  with `APP_ENV=production`.
- The URL is checked when saved (scheme, no credentials in it, a host), and again at every dial.
- `PANNIER_WEBHOOKS_PROXY` sends every request through an egress proxy (such as Smokescreen, as
  Standard Webhooks recommends); the proxy then owns the address policy.

**Custom headers.** Up to 10 per subscription (for a receiver that wants `Authorization: Bearer …`
on top of the signature), stored encrypted like the secret and shown as "set". They cannot replace
`webhook-*`, `Pannier-*`, `Host`, `Content-*` or `User-Agent`.

### 6. Transactions, backups and copies of a site

- **After commit only.** The outbox row is written in the transaction; nothing is sent until it
  commits, and a rollback leaves nothing behind. A delivery never runs inside a write.
- **Restore** (ADR 0027): subscriptions are in the backup (secrets as ciphertext); events, messages
  and attempts are not. After a restore every subscription is **paused**, with "This site was
  restored from a backup on {date}; check the URL before resuming", so a staging copy restored from
  production does not call production's receivers.
- **A changed address.** Each subscription remembers the `APP_URL` it was saved under. If they
  differ at delivery time (a database copied to another environment), the subscription is paused
  with "This site's address changed from {old} to {new}."

### 7. Configuration, permissions, audit, notifications

**In the admin, as data.** **Settings → Webhooks** (ideas #38 reserved the place) lists
subscriptions with their status, last delivery and failure count. A webhook has:

```
name, url, enabled / paused / disabled (+ reason)
events             record.published, record.deleted, media.*, …
collections        all the role can read, or a list
locales            all, or a list (matches when the event touches any of them)
reads as           a role, default Public
include            the record; draft changes; submitted values (phase 3)
concurrency        1 (1–8)
headers            custom headers (secret)
secret             whsec_… (shown once) + previous secret until {time}
```

with tabs **Settings** and **Deliveries** (the log). Every string through `t()`; the primitives of
`ui.tsx`. Subscriptions are versioned under `@webhooks` like workflows.

**In Go**, `Config.Webhooks` holds the site-wide settings (`Concurrency`, `LogRetention`,
`Timeout` up to 30 seconds, `MaxBodySize`) and, in phase 4, **declared subscriptions**
(`pannier.Webhook{Name, URL, Events, Collections, ReadsAs, SecretEnv: "CDN_WEBHOOK_SECRET"}`) for
sites that keep configuration in code. Declared webhooks are shown read-only in the admin, with
their log, Send test and Redeliver.

**Permissions.** A new system subject, **`@webhooks`**, not covered by `*` and never held by
Public: `read` opens the tool and the log (including response excerpts), `update` creates, changes,
deletes, pauses, rotates secrets, sends tests and redelivers. It decides where the site's data goes,
like `@mail`. The role ceiling of section 3 applies on every save.

**Audit** (`pannier_audit`, ADR 0031): changes to subscriptions are versions under `@webhooks`, with
the secret as `{"set": true}`; new audit events `webhook.secret_rotated`, `webhook.test_sent`,
`webhook.redelivered`, `webhook.disabled` (system, with the reason), `webhook.enabled` and
`webhooks.pruned`. Deliveries are not audited: the log is their record.

**Notifications** (ADR 0042): `webhook.disabled` ("The webhook {name} was turned off after 3 days
of failed deliveries.") and `webhook.failing` (the first message to fail for good after a success,
then at most one a day per webhook, "{count} deliveries to {name} failed. The latest: {reason}") to
every active user with `@webhooks` `update`; a warning on the home page while any webhook is
disabled. Events for applications: `pannier.WebhookFailed{Webhook, Message, Reason, Final}` and
`pannier.WebhookDisabled{Webhook, Reason}`, IDs and codes only.

**`pannier:doctor`** checks: private hosts allowed in production; `http://` URLs; `sync` queue
(deliveries up to a minute late); a backlog (more than 1,000 pending messages, or the oldest
pending older than an hour); disabled or paused webhooks; secrets or headers readable only with a
previous key (run `pannier:reencrypt`); a role that no longer exists; a webhook whose role can read
nothing it subscribes to. `pannier:doctor --network` resolves each URL and says whether it is public
and answers TLS. The System page (ideas #38) gains a Webhooks card.

**Command line.** `pannier:webhooks list | test <id> | deliver | redeliver <message> | rotate <id> |
pause <id> | resume <id> | prune`.

**Local API.** `g.Webhooks()`: `List`, `Get`, `Create`, `Update`, `Delete`, `RotateSecret`,
`Test`, `Redeliver`, `Messages`, under the same permission checks as the admin.

**REST** (phase 4): `/api/v1/webhooks` and `…/{id}/messages` for tokens whose scopes include
`@webhooks`, so infrastructure tools can manage them. The secret is returned only by create and
rotate.

**Agent tools** (ADR 0039): none. Webhooks send data off the site; an agent may not create one.

## Phases and cost

S = days, M = 1–2 weeks, L = more. Each phase is one or more feature commits with ROADMAP,
CHANGELOG, docs and tests, and updates the inventory in docs/security/cryptography.md.

| Phase | What | Cost |
| --- | --- | --- |
| 1. Delivery | Tables and migrations; the outbox listener; fan-out with role checks and rendering from versions; Standard Webhooks `v1` signing with rotation; attempts, retries, `Retry-After`, `410`, disabling; the every-minute task and the job; `internal/netguard` shared with the mailer; `record.*`, `media.*`, `schedule.failed`, `webhook.test`; `@webhooks`; audit; `pannier:webhooks`; local API; the `webhook` verify package; OpenAPI `webhooks` and generated types; doctor checks; restore and address pauses; docs/webhooks.md with the Go and JS snippets | M |
| 2. Admin | Settings → Webhooks: list, editor with filters and role, secret shown once, rotation, pause and resume, Send test, the Deliveries log with Redeliver; notifications and the home warning; the System page card; browser tests with axe | M |
| 3. More events | `submission.*` (ADR 0034 phase 5) with values opt-in and erasure; `review.*`; `comment.*`; `mail.failed`; `schema.applied` | S |
| 4. As code | Declared subscriptions in `Config.Webhooks`; REST `/api/v1/webhooks` | S |
| Later | `release.published` (with releases); a debounce per subscription; payload projections (Sanity-style) or a Slack-shaped format replacing ADR 0035's alert webhook; static egress addresses; an ML-DSA scheme if receivers ask (own ADR); a Jobs tool (ideas #34) | — |

Phases 1 and 2 are needed together before a release; phase 3 is independent of phase 2.

## Alternatives considered

- **Send from an `AfterWrite` listener, with Laravel Go's queue retries** (Payload's way). Little
  code, but a crash between commit and dispatch loses the event, the `sync` queue blocks saves on a
  stranger's server, and the queue gives no log, Redeliver or pause. ADR 0030 already chose an
  outbox.
- **A Pannier-named scheme** (`Pannier-Signature: v1,t=…,s=…`, as ADR 0034 sketched, or Stripe's).
  As safe, but every receiver writes its own check; Standard Webhooks has libraries in most
  languages and is the same HMAC.
- **Contentful's canonical-request signing.** Covers the method and path too, which a body-signed
  POST to a fixed URL does not need, and is easy to get wrong in receivers.
- **Ed25519 (`v2a`).** Receivers would hold no secret, but it adds public-key cryptography without
  a post-quantum option (rule 4).
- **Full records always** (Strapi). Convenient, but every receiver gets every field its role
  allows, forever stored in someone's logs. Thin by default with an opt-in costs one checkbox.
- **Thin payloads only** (no record). Safest, but every receiver then needs an API token to read
  what changed, which is a second secret to manage.
- **Read the record at send time** instead of from the version. A retry two days later would send
  a different record under the same `webhook-id`, and a deleted record could not be sent at all.
- **Reads as the person who made the webhook.** Breaks when they leave or change role, and gives a
  receiver whatever an administrator sees.
- **An automation builder** (Directus Flows). A product of its own; Pannier sends events, and Go code
  or the receiver decides what follows.
- **Ordered delivery per subscription** (head-of-line blocking). One bad message would stop every
  later one for three days.

## Consequences

- Headless sites get published, deleted and media events without Go code, signed in a way their
  language already has a library for.
- Event names, the payload format 1, the header names and the retry promise become public API
  (ADR 0017). The `format` field and the `v1,` prefix are the two ways to change them later.
- Two new long-lived tables grow with traffic (`pannier_webhook_messages`, `pannier_webhook_attempts`);
  the 30-day prune bounds them. The outbox table is empty in steady state.
- Every write gains one cached check, and one insert when a subscription matches, inside the
  transaction; on SQLite this lengthens a write slightly.
- The SSRF guard moves from `mailer` to a shared package; mail keeps its own port rules.
- The reference app and starters, on `sync`, deliver up to a minute late; the docs suggest a worker
  for production.
- docs/security/cryptography.md gains two rows (webhook secrets encrypted with `APP_KEY`; HMAC-SHA256
  signatures, Standard Webhooks `v1`) in phase 1.
- ADR 0034's sketched header (`Pannier-Signature`) is replaced by this record's; its other webhook
  rules (values opt-in, HTTPS, no sensitive fields, no spam, erasure) are kept.

## Questions for the owner

1. **Sign with Standard Webhooks `v1` (`webhook-id`, `webhook-timestamp`, `webhook-signature`,
   `whsec_` secrets), rather than a Pannier-named header?** Recommended: yes. Receivers get
   libraries in most languages, and the `v1,` prefix is the format version cryptography.md asks
   for.
2. **A webhook reads as a role (default Public), not as a service account?** Recommended: a role.
   Alternative: a service account chosen per webhook, which groups a token and a webhook under one
   integration and is stopped by deactivating it; it can be added later without changing payloads.
3. **Thin payloads by default, the record opt-in, rendered from the version's snapshot through the
   role's view (hidden and private fields left out of `record` and `changed_fields`; no message at
   all when the role cannot read the record)?** Recommended: yes.
4. **Draft changes (`record.created`/`updated` of a working copy) only with "Include draft
   changes" and a role that may preview?** Recommended: yes, off by default as in Sanity.
5. **Pannier's own messages table as the delivery queue, sent by a job when a worker runs and by an
   every-minute task otherwise (up to a minute late on `sync`)?** Recommended: yes. Alternative:
   only Laravel Go's queue, which cannot show, pause or redeliver.
6. **Retries: 9 attempts over about three days; disable after 72 hours without a success, or at
   once on `410`; a notification when disabled?** Recommended: yes. Alternative: Contentful's and
   Sanity's one-minute window, which loses events during a front end's redeploy.
7. **No ordering guarantee, one request at a time per webhook by default, `data.version` for
   receivers to ignore stale events?** Recommended: yes.
8. **HTTPS and public addresses only, checked at dial time; private addresses and `http://` only
   with `PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow`; metadata addresses never; redirects not followed;
   10-second timeout; 64 KB of response read?** Recommended: yes.
9. **Secrets shown once (like tokens), stored encrypted, a 24-hour overlap on rotation by
   default?** Recommended: yes. Alternative: a Reveal button for `@webhooks` `update`, as Stripe
   and Svix offer.
10. **Pause every webhook after a restore and when `APP_URL` changes?** Recommended: yes; it keeps
    staging copies from calling production receivers.
11. **The event list of section 1, with account events never sent, `schema.applied` and
    `mail.failed` in phase 3, and `*` not offered (families like `record.*` only)?** Recommended:
    yes. And keep ADR 0035's Slack-style alert webhook separate until a later "chat format" can
    replace it? Recommended: yes.
12. **A 30-day delivery log, bodies kept for Redeliver, except bodies with submission values,
    which are dropped once delivered?** Recommended: yes.
13. **`@webhooks` as a system subject not covered by `*`, and no agent tools for webhooks?**
    Recommended: yes.
14. **Order: phases 1 and 2 together in Milestone 2, phase 3 right after (it unblocks ADR 0034
    phase 5), phase 4 when a site asks?** Recommended: yes.

## Owner's decision, 2026-12-10

Accepted with the recommendation of every question above. Phases 1 and 2 (the delivery
engine and signing, then the admin tool) start now; phase 3 follows.

## Note of 2026-12-10: phases 1 and 2 built

Phases 1 and 2 are built as decided. Where the record left a detail open, the build chose
what it leaned towards; the owner should review these:

1. **Storage.** Four tables, `pannier_webhooks`, `pannier_webhook_events` (the outbox),
   `pannier_webhook_messages` and `pannier_webhook_attempts`, in one migration
   (`2026_12_10_000900`). An outbox row is **deleted** once fanned out, matched or not,
   rather than marked done, so the table is empty in steady state. The webhook row keeps
   `retry_base` on messages (a Redeliver starts the schedule again), a `personal` column
   for phase 3's submission bodies, and `sending_until`, a lease that keeps two runners
   within one webhook's concurrency.
2. **Versions** of a webhook are under the subject `@webhooks` (as the mail settings are
   under `@mail`), so Activity shows them to `@webhooks` readers. Pausing, resuming,
   disabling and rotating are versions too (`status`, `secret` changed).
3. **The outbox's cache** of enabled webhooks' filters is per database and trusted for 5
   seconds: a webhook created in one process is seen by the others within that time.
4. **Reading as a role.** Public reads as a guest. Any other role reads as a principal of
   that role that owns nothing, so, like a token, it also gets what Public may read.
5. **Schedules.** `record.scheduled`, `record.unscheduled` and `schedule.failed` in a
   collection with drafts need a role that may preview it (a schedule is about a working
   copy), and never carry `record`. `schedule.failed`'s `reason` is the message key
   without its `server.` prefix.
6. **Deletes with drafts.** A deleted record that was on the site (its newest publish is
   newer than its newest unpublish) is not a draft event, and its `record` is the last
   published snapshot; one that never was is a draft event.
7. **Locales.** A change to a shared field touches every locale; a site without locales
   sends `[]`.
8. **Go types for receivers** are in the `webhook` package (`Event`, `RecordData`,
   `MediaData`, `ScheduleFailedData`) rather than generated by `pannier:generate`, since
   the payload does not depend on a site's collections. TypeScript gets the
   `WebhookEvent` union from `pannier:generate`, and OpenAPI the `webhooks` section.
9. **Redeliver** queues the message again with a fresh retry schedule and makes the first
   attempt at once when the webhook is on; a test message is still tried once only.
   **Redeliver failed since…** queues them for the next pass.
10. **Restores.** Backups are whole database copies, so the delivery tables are emptied
    after a restore rather than left out of the archive; every webhook is then paused.
    **Resume** after an address change saves the new `APP_URL` on the webhook.
11. **The egress proxy** (`PANNIER_WEBHOOKS_PROXY`) is dialled without the address guard,
    since it owns the policy.
12. **The shared guard** (`internal/netguard`) refuses the shared address space
    `100.64.0.0/10` unless private hosts are allowed, for mail too.
13. **`pannier:doctor --network`** is a new flag: without it, doctor reaches no other host.
14. **Send test**'s limit of 10 a minute per person is counted in the process's memory,
    not the cache store.
15. **Custom header names** are stored in canonical form (`Authorization`,
    `X-Api-Key`); an empty value in the form keeps the saved one.

Not built, as decided: phase 3's events (`submission.*`, `review.*`, `comment.*`,
`mail.failed`, `schema.applied`) and their erasure rules, and phase 4 (declared webhooks
in `Config.Webhooks`, `/api/v1/webhooks`).

The owner accepted the phases 1 and 2 decisions above on 2026-12-10, including the shared
address guard refusing `100.64.0.0/10` for mail too, and emptying the delivery tables after a
restore. Phase 3 starts next.

## Note of 2026-12-10: phase 3 built

Phase 3 is built as decided. Where the record left a detail open, the build chose what it
leaned towards; the owner should review these:

1. **Storage.** One column, `pannier_webhooks.include_values` (migration
   `2026_12_10_001000`), for **Include submitted values**. Outbox rows of the new events
   use the existing columns: subject `@submissions`, `@mail`, a collection, or empty for
   `schema.applied`.
2. **Submission payload.** `data` is `form_id`, `form_slug`, `form_version`, `id`,
   `status`, `locale`, `created_at`, then `previous_status` (on `submission.updated`),
   `reason` (on `submission.deleted`), `values` (on `submission.created` only). The slug
   is read from the form's version the submission answered, so a deleted form's slug is
   empty. Values are read from the submission when the message is made, never written to
   the outbox, so an erased submission's event goes out without them. A body over the size
   limit drops the values with `"values_omitted": "too_large"`.
3. **Which submission writes are events.** `submission.updated` is an editor's change of
   status, one per submission, including a change **to** spam (the receiver already had
   it; it carries no values). A submission **released from** spam is
   `submission.created`, with `"previous_status": "spam"`, since no receiver heard of it.
   Spam that is deleted sends nothing. Deletes by retention (the prune) send
   `submission.deleted` too, which needed the store to dispatch prunes; with that, prunes
   and status changes now run the `AfterWrite` hooks of `access.Submissions`, as ADR 0034
   section 6 promised (`update` for status changes, `delete` for retention).
4. **Values need https.** A webhook may tick **Include submitted values** with an
   `http://` URL (local development); its messages then carry no values. The admin's help
   says so. Saving is not refused.
5. **Erasure** deletes, in the erasure's transaction, the pending messages about the
   erased submissions (with their attempts) and nulls the bodies of the others marked
   personal (failed ones, kept for Redeliver). It is a store option,
   `store.WithSubmissionsErased`, so the admin, `pannier:forms erase` and the local API
   all reach it. Manual deletes and retention do not delete waiting messages (the record
   names erasure only).
6. **Reviews.** `review.approved` is sent for **every approval**, with `approved: true`
   when it completed the approvals the stage needs (the document may be published), and
   `false` otherwise; the store reports approvals that did not complete one with the new
   kind `store.Approval`, which notifications ignore. `data` is `collection`, `id`,
   `version` (the version under review), `workflow` (the workflow's name), `stage` (the
   stage the document is in after the event), `review_id` and `verdict` (null on
   `review.requested`), `approved`, and `body` (the reviewer's comment) only with
   **Include the record**, as for comments.
7. **Who hears of reviews and comments.** What reading the record's history needs
   through the API (`allowComments`, `allowReview`): preview in a collection with drafts,
   read otherwise; no own-record rule (a webhook owns nothing); never a guest; and for a
   thread about a field, that field (a thread on a hidden field is left out, as
   `Threads` leaves it out). The collection filter applies; the locale filter does not
   (these events touch no locale).
8. **Comments.** `comment.created` for a new thread and for each reply; a reply to a
   resolved thread sends `comment.reopened` and then `comment.created`. Edits and
   deletions of comments send nothing (not in the list). `data` adds `path`; `comment_id`
   on resolve and reopen is the thread's first comment. Mentions are not sent (names of
   people).
9. **`mail.failed`** needs a role that may read `@mail`, so Public never gets it. `data`
   is the log row's `id`, `mailable` and `reason`; the actor is `system` "Mail".
10. **`schema.applied`** is sent whenever `pannier:migrate` records the audit event of that
    name (in the same transaction). `data` lists the collections added (no table before),
    changed (any plan step, or a recorded field shape that changed) and removed (shapes
    recorded but no longer declared; their tables stay), each filtered to those the role
    may read or preview and to the webhook's collections. A run that changed collections,
    none of them visible to the role, sends nothing; a run of Pannier's own migrations
    alone sends empty lists. `store.Plan` gained `Collections`.
11. **Locale filter for submissions**: a webhook limited to locales hears of submissions
    made in those locales only (the submission's locale is the event's).
12. **`pannier.EventNames`** lists the phase 3 names too.

Not built, as decided: phase 4 (declared webhooks in `Config.Webhooks`,
`/api/v1/webhooks`) and `release.published`.

The owner accepted the phase 3 decisions above on 2026-12-10, including submission status
changes and the retention prune running AfterWrite hooks.

## Note, 2026-12-10: application rules in webhooks (ADR 0043)

A webhook reads as its role through the store, so the rules an application adds with
`access.FieldAuthorizer` and `access.RecordAuthorizer` ([ADR 0043](0043-field-and-record-permissions.md),
phase 3) apply to it as to any reader with that role: a field the application hides is left
out of the record and of `changed_fields`, and a change to a record outside the
application's read rule sends nothing. The rule is checked on the version the event is
about. An own grant still reaches nothing (a webhook owns nothing).

## Note, 2026-12-10: the log keeps each body's role (security review)

An independent security review found that the role ceiling held only for the role typed
into the form. A stored body keeps what the webhook's role could read when it was rendered,
so (a) someone with read on `@webhooks` saw, on the Deliveries tab, what an Admin-reading
webhook sent (an author's private field, a visitor's answers), and (b) someone with update
lowered the role to Public, pointed the URL at their own receiver and pressed Redeliver on
an Admin-rendered body.

Each message now stores `reads_as`, the role its body was rendered as (a migration adds the
column and fills it from each webhook's current role, the closest record there is). A body
is shown, by the admin and the local API, and sent again by Redeliver, only to a person
whose role covers that role, by the rule the ceiling uses (every role covers Public, the
system covers every role); Redeliver failed skips the others. Changing a webhook's URL or its
role drops the bodies of its messages not yet delivered, pending or failed: the pending
ones fail with `no_body`, the rows stay in the log. Re-rendering them under the new role was
the alternative, but the event is gone once fanned out, and a body re-rendered later would
no longer be what happened then; dropping is simpler and never sends more than the new
settings allow. A delivered body may still be sent to a new URL, but only by someone whose
role covers it, who could read it anyway.

The address guard (section 6, shared with ADR 0035) also refuses more ranges that are not
on the public internet, checks NAT64, 6to4 and Teredo addresses by the IPv4 address they
reach, and treats the ECS and EKS credential endpoints as metadata: see
[docs/security/webhooks.md](../security/webhooks.md#server-side-request-forgery).

Left for the owner, from the same review: whether to encrypt webhook URLs at rest, as the
custom headers are (a URL often carries a token in its path or query).

## Note, 2026-12-11: URLs encrypted at rest

The owner accepted encrypting webhook URLs on 2026-12-11. `pannier_webhooks.url` holds the
URL sealed with `APP_KEY` (`crypt.EncryptString`), as `secret`, `previous_secret` and
`headers` are; it is decrypted when a webhook is read, and nothing queries webhooks by URL
in SQL. A migration widens the column to text (a sealed URL is longer than the 2000
characters allowed) and encrypts each URL still in the clear; a sealed value never starts
with `http`, so running it again changes nothing.

The URL was also in the clear in two other places, both closed: the versions, whose
snapshot now keeps `https://host/…` (the scheme and host, the rest hidden; the migration
masks the snapshots already kept), with a change of path or query still named as a change
of `url`; and the readers. Following the headers' precedent as far as editing allows,
someone with only read on `@webhooks` sees the masked form, in the admin and the local
API, and lists and headings show it to everyone; someone with update sees the URL whole,
since the form edits it. The headers are write-only because they are never needed to edit
the rest; a URL is, so it is masked rather than hidden.

`pannier:reencrypt` re-encrypts URLs with the other secrets, and `pannier:doctor` warns when
one needs a key of `APP_PREVIOUS_KEYS` and fails when no key reads it. A webhook whose URL
no key reads sends nothing: each attempt fails with `secret_unreadable`, whose message now
names the URL, secret or headers, until someone enters the URL again (saving with an
unreadable URL left empty keeps the stored one, so resuming such a webhook never writes an
empty URL).

## Note, 2026-12-11: phase 4 built

The owner approved phase 4 on 2026-12-11, and it is built: webhooks declared in code and
the REST API. Where the record left a detail open, the build chose the simplest safe option;
the owner should review these:

1. **The type is `pannier.DeclaredWebhook`**, in `Config.Webhooks.Declared`, not
   `pannier.Webhook` as section 7 sketched: `pannier.Webhook` already names a stored webhook
   (the local API's type). Its fields are the admin form's settings, `URL` or `URLEnv`,
   `SecretEnv` (required) and `HeaderEnv` (header name to variable).
2. **Identity.** A declared webhook is a row of `pannier_webhooks` like any other, marked by
   a new unique column `declared_key` (migration `2026_12_11_000300`) holding its name in
   code. The name identifies it: renaming makes a new webhook and deletes the old one with
   its log. Names are unique among declared webhooks; one made in the admin may share a
   name. Its ID is a UUIDv7 made when it is first added, so it differs between databases.
3. **Secrets from the environment.** `SecretEnv` names the variable holding a `whsec_`
   secret of 24 to 64 bytes (`pannier:webhooks secret` prints one; `webhook.CheckSecret`
   checks one). Custom headers' values (`HeaderEnv`) and a URL that carries a token
   (`URLEnv`) come from variables too. A missing or malformed variable, or a URL the site
   refuses, is an error from `Register`, so the application does not start; New refuses
   names, events, collections and header names that would never do. The secret is
   sealed into the row as for any webhook, so signing, rotation and `pannier:reencrypt` are
   unchanged.
4. **Reconciling.** `pannier:migrate` brings the rows in line on every run, and each
   process does it once per database before it first lists, reads or delivers webhooks
   (there is no start hook in Laravel Go that has a migrated database). A missing webhook
   is added, a changed one updated (a new URL or role drops unsent bodies, as in the admin),
   one no longer declared deleted with its log; webhooks made in the admin are left alone.
   Two servers adding the same one at once are kept apart by the unique column. The
   outbox treats declared webhooks as enabled before their rows exist, so a write made
   before the first reconcile still reaches them. A problem (such as a role that does not
   exist) is reported and that webhook skipped; `pannier:doctor` fails while a declared
   webhook has no row.
5. **Rotation by the environment.** A new value in the secret's variable rotates the
   secret at the next reconcile, keeping the old one signing for 24 hours
   (`webhook.secret_rotated` with `declared: true`); one this server's keys cannot read is
   replaced at once. A server restarted with the old value would rotate back, so the docs
   ask to roll the change out everywhere.
6. **Versions and audit.** Each change is a version under `@webhooks` by the system
   principal "Code"; the snapshot gains `declared`. The role ceiling does not apply to
   declared webhooks (the code is trusted as the system is); validation does.
7. **Read-only means settings.** Changing, deleting, rotating and ending the previous
   secret are refused (409) in the admin, the API, the command and the local API. Pause and
   Resume stay allowed, as do Send test and Redeliver: pausing is a state the failing and
   restore rules also set, and the code never resumes a webhook someone paused or one
   turned off for failing.
8. **The REST API** is `GET`/`POST /webhooks`, `GET`/`PATCH`/`DELETE /webhooks/{id}`,
   `POST /webhooks/{id}/rotate` (the new secret, with `overlap_hours`) and
   `GET /webhooks/{id}/messages` (the log, without bodies, filtered by status, type and
   time). "Tokens whose scopes include `@webhooks`" is read literally: the token must have
   permissions naming `@webhooks` with the action, on top of its role; a token without
   permissions, even an administrator's, and an agent's token get a 403. Pause, resume,
   Send test and Redeliver are not in the API yet. `PATCH` replaces every setting, as the
   workflows' does; unknown keys are refused. No collection may now be called `webhooks`.
9. **OpenAPI and TypeScript** name the API's types `WebhookSubscription`,
   `WebhookSubscriptionInput`, `WebhookSecret`, `WebhookMessage` and `WebhookMessagePage`,
   so they do not collide with the payload types (`WebhookEvent` and its parts).
10. **No example in the reference app**, since this record does not ask for one;
    docs/webhooks.md has one.

The owner accepted the choices above on 2026-12-11.
