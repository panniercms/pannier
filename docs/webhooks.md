# Webhooks

Webhooks tell other systems that content changed: rebuild a static site or purge a CDN
when an article is published, sync a search index, post to a team chat. Each is an HTTPS
`POST`, signed with [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks)
`v1`, retried for about three days, and logged. The decisions are in
[ADR 0045](adr/0045-webhooks.md); what protects them is in
[security/webhooks.md](security/webhooks.md).

Webhooks are data, set up in the admin: **Settings → Webhooks**, through the
[REST API](#the-rest-api), or [declared in code](#webhooks-declared-in-code). Application code
that needs to react inside Pannier uses [hooks and events](hooks.md) instead.

## Setting one up

**New webhook** asks for:

| Setting | What it does |
| --- | --- |
| Name, URL | The URL must be `https://` on a public address (see [Local development](#local-development)). |
| Events | Whole families (`record.*`, `media.*`, `schedule.*`, `submission.*`, `review.*`, `comment.*`, `mail.*`, `schema.*`) or single events. A plain `*` is not offered, so a family added in a later release never reaches a receiver that did not ask for it. |
| Collections | Every collection the role may read, or a list. |
| Content languages | Every locale, or only changes that touch these. |
| Reads as | The role the webhook reads as, **Public** by default. It receives only what that role may read through the API. You may choose only a role your own role covers. |
| Include the record | Adds the record, as the role reads it. Off by default: messages carry IDs and what changed. |
| Include draft changes | Sends every save of a working copy (`record.created`, `record.updated` in a collection with drafts), when the role may preview. Off by default: they come on almost every keystroke. |
| Include submitted values | Adds a form's answers to `submission.created`, when the role may read the form's submissions and the URL is `https://`. Answers marked **sensitive** are never sent. Off by default. See [Submissions](#submissions). |
| Requests at once | 1 (default) to 8. With 1, a healthy receiver gets events in commit order. |
| Headers | Up to 10 custom headers, such as `Authorization: Bearer …`, stored encrypted and shown as "set". |

The URL is stored encrypted too, since it often carries a token. Lists, and people who may
only read webhooks, see only its scheme and host (`https://hooks.example.com/…`).

After **Create webhook** the page shows the **secret**, `whsec_…`, **once**. Copy it to
the receiver. **Rotate secret** makes a new one (shown once too) and keeps the old one
signing beside it for none, an hour, a day (the default) or a week; **End the old secret
now** stops that early.

**Send test** sends a `webhook.test` event at once and shows the answer: status, time and
the first 1 KB of the response, or what went wrong in a sentence.

A static-site rebuild subscribes to `record.published`, `record.unpublished` and
`record.deleted` as Public.

## Events

| Event | When |
| --- | --- |
| `record.created`, `record.updated`, `record.deleted` | a record's working copy is created, changed (a restore too, with `restored_from`) or deleted |
| `record.published`, `record.unpublished` | a record is published or unpublished, by a person, a token, a schedule or a bulk action |
| `record.scheduled`, `record.unscheduled` | a publish or unpublish is scheduled or cancelled (the role must preview the collection) |
| `schedule.failed` | a due schedule could not run (the role must preview the collection) |
| `media.created`, `media.updated`, `media.deleted` | a file is uploaded, its details or folder change, it is deleted |
| `submission.created` | a visitor sends a form, or an editor takes a submission out of spam (the role must read the form's submissions) |
| `submission.updated` | an editor changes a submission's status, to spam too |
| `submission.deleted` | a submission is deleted by hand, by its form's retention, by an erasure, or with its form |
| `review.requested` | a document moves to a stage that waits for approvals (the role must read the record's history: preview) |
| `review.approved` | a reviewer approves; `approved` says whether the document may now be published |
| `review.changes_requested` | a reviewer asks for changes |
| `comment.created` | a comment or reply is posted (the role must read the record's history, and the field a thread is about) |
| `comment.resolved`, `comment.reopened` | a thread is resolved, or opened again (a reply to a resolved thread opens it) |
| `mail.failed` | an email failed for good, after its last try; never the test email (the role must read `@mail`) |
| `schema.applied` | `pannier:migrate` changed the database |
| `webhook.test` | Send test only |

Bulk actions send one event per record; they share a `changeset_id`, so a receiver that
rebuilds a site can wait a few seconds and rebuild once per changeset. Seeders and imports
that use `event.Muted` send nothing. Spam never sends anything. Account events (sign-ins,
users, tokens, roles, invites) are never sent.

The **Public** role never receives submission, review, comment or mail events: none of them
is readable without signing in.

## The request

```
POST /your/endpoint HTTP/1.1
Content-Type: application/json
webhook-id: msg_0193b5c4-6a10-7f3d-8c22-91a0e6d5f001
webhook-timestamp: 1765359667
webhook-signature: v1,FlAfdptBGCsvTdmE3uOrvQLSqIdLZe0wL61/ccYMWzg=
Pannier-Event: record.published
Pannier-Webhook: 0193…
Pannier-Attempt: 1
User-Agent: Pannier/<version>
```

The body, payload format 1, keys in this order:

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
    "locales": ["en", "fr"],
    "changed_fields": ["title", "body"],
    "restored_from": null,
    "record": { "...": "only with Include the record" }
  }
}
```

- `id` is the **event**; the `webhook-id` header is the **message**, one per event and
  webhook, the same on every retry and on Redeliver. **Deduplicate on `webhook-id`.**
- `occurred_at` is the commit's time, not the sending's. `site` is `APP_URL`.
- `actor.kind` is `user`, `service`, `token`, `system` or `visitor`.
- `data` for records: `collection`, `id`, `version`, `locales` (those whose values
  changed; every locale for a publish, unpublish or delete), `changed_fields` (without
  fields the role may not read), `restored_from`, `schedule` (`{action, at}`) for
  scheduling events, and `record` when included: the same shape as the API's
  single-record response for the role, every locale under `_locales`, relations as IDs.
  For a delete, `record` is the record as it was; for a publish, the published copy.
- `data` for media: `id`, `version`, `changed_fields`, `folder_id`, `record`.
- `data` for `schedule.failed`: `collection`, `id`, `action`, `reason` (a message key),
  `message` (English).
- `data` for submissions, reviews, comments, `mail.failed` and `schema.applied`: see
  [More events](#more-events).
- A body over 256 KB (`Webhooks.MaxBodySize`) is sent without `record`, with
  `"record_omitted": "too_large"`: read the record through the API.
- Receivers must **ignore keys they do not know**: new keys are added in minor releases. A
  breaking change would be payload format 2, chosen per webhook.

The OpenAPI document (`/api/v1/openapi.json`) describes every event under `webhooks`, and
`pannier:generate` writes a `WebhookEvent` TypeScript union. Go receivers decode into
`receiver.Event` and, by its family, `receiver.RecordData`, `MediaData`,
`ScheduleFailedData`, `SubmissionData`, `ReviewData`, `CommentData`, `MailFailedData` or
`SchemaAppliedData` (below).

## More events

### Submissions

```json
{
  "format": 1,
  "type": "submission.created",
  "actor": { "kind": "visitor" },
  "changeset_id": null,
  "data": {
    "form_id": "0193…",
    "form_slug": "contact",
    "form_version": 3,
    "id": "0193…",
    "status": "new",
    "locale": "en",
    "created_at": "2026-12-10T09:41:07.512Z",
    "values": { "name": "Ada", "email": "ada@example.com", "topic": "sales", "message": "Hello" }
  }
}
```

- `status` is `new`, `read`, `done` or `spam`. `submission.updated` adds
  `previous_status`; a `submission.created` for a submission taken out of spam has
  `"previous_status": "spam"`. `submission.deleted` adds `reason`: `manual`,
  `retention`, `erasure` or `form deleted`.
- `values` come **only** on `submission.created`, only with **Include submitted
  values**, only when the role may read the form's submissions, and only to an `https://`
  URL. Answers marked **sensitive** in the form are never sent. A body over the size limit
  is sent without them, with `"values_omitted": "too_large"`.
- A file field's value is its files, each as `{"id", "name", "type", "size", "sha256"}`:
  never the file, never a link. A receiver that needs the bytes downloads one from
  `GET /api/v1/submissions/{id}/files/{file}` with a token that may read the form's
  submissions ([forms.md](forms.md#files)).
- A message with values is **personal data**: its body is dropped from the delivery log as
  soon as it is delivered (so it cannot be redelivered), and **Find a person → Erase**
  deletes the messages about the erased submissions that are still waiting, and the bodies
  of failed ones. What a receiver already got cannot be called back: the erasure screen
  says so.
- Spam never sends anything: not when it comes, not when it is deleted.

### Reviews

```json
"data": {
  "collection": "articles",
  "id": "0193…",
  "version": 7,
  "workflow": "editorial",
  "stage": "approved",
  "review_id": "0193…",
  "verdict": "approve",
  "approved": true
}
```

`version` is the version under review, `workflow` the workflow's name and `stage` the
key of the stage the document is in after the event. `review_id` and `verdict`
(`approve` or `request_changes`) are `null` on `review.requested`. With **Include the
record**, `body` holds the reviewer's comment.

### Comments

```json
"data": {
  "collection": "articles",
  "id": "0193…",
  "thread_id": "0193…",
  "comment_id": "0193…",
  "path": "title",
  "body": "Is the date right?"
}
```

`id` is the record. `comment_id` is the new comment on `comment.created`, the thread's
first comment on `comment.resolved` and `comment.reopened`. `path` is the field the thread
is about (empty for the whole record); a thread about a field the role may not read is not
sent. `body`, on `comment.created`, comes only with **Include the record**. Edits and
deletions of comments are not sent.

### `mail.failed`

```json
"data": { "id": "0193…", "mailable": "pannier.SubmissionNotification", "reason": "refused" }
```

`id` is the email log's row, `reason` a code (`not_set_up`, `sign_in_refused`,
`refused`, `unreachable`, `certificate`, `rejected`, `cap`, `other`). Never an address or
a subject. Sent once, when no try is left.

### `schema.applied`

```json
"data": { "added": ["events"], "changed": ["articles"], "removed": [] }
```

The collections `pannier:migrate` added, changed and no longer declares, by name; only
those the role may read. A run that changed only collections the role may not read sends
nothing; a run that changed only Pannier's own tables sends empty lists.

## Verifying a request

Read the raw body **before** any JSON parsing, then check the signature, the timestamp
(refuse one more than five minutes from your clock) and the `webhook-id` (refuse one you
handled in the last five minutes).

### Go

The `github.com/panniercms/pannier/webhooks/receiver` package imports the standard library only:

```go
import "github.com/panniercms/pannier/webhooks/receiver"

func handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	if err := receiver.Verify(os.Getenv("PANNIER_WEBHOOK_SECRET"), r.Header, body, time.Now()); err != nil {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	if seen(r.Header.Get("webhook-id")) { // your store, kept at least five minutes
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var e receiver.Event
	_ = json.Unmarshal(body, &e)
	if e.Family() == "record" {
		var d receiver.RecordData
		_ = json.Unmarshal(e.Data, &d)
		// d.Collection, d.ID, d.Version …
	}
	w.WriteHeader(http.StatusNoContent)
}
```

Without the package, the same check in the standard library:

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
			return nil
		}
	}
	return errors.New("webhook: no valid signature")
}
```

### JavaScript (Node, Deno, Bun)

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

In Next.js, read the body with `await request.text()` before `JSON.parse`.

### A library

The Standard Webhooks libraries verify Pannier's requests unchanged:

```js
import { Webhook } from "standardwebhooks";

const event = new Webhook(process.env.PANNIER_WEBHOOK_SECRET).verify(rawBody, headers);
```

### Check your code against this example

With the secret `whsec_C2FVsBQIhrscChlQIMV+b5sSYspob7oD`, `webhook-id`
`msg_0193b5c4-6a10-7f3d-8c22-91a0e6d5f001`, `webhook-timestamp` `1765359667` and this
exact body (one line, no trailing newline):

```
{"format":1,"id":"0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44","type":"record.published","occurred_at":"2026-12-10T09:41:07.512Z","site":"https://example.com","actor":{"kind":"user","id":"0193b5c4-0000-7000-8000-000000000001","name":"Ada Lovelace"},"changeset_id":"0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b40","data":{"collection":"articles","id":"0193b5c4-1111-7000-8000-000000000002","version":12,"locales":[],"changed_fields":[],"restored_from":null}}
```

the signature is `v1,FlAfdptBGCsvTdmE3uOrvQLSqIdLZe0wL61/ccYMWzg=`. (Pass a `now` of
`1765359667` seconds when you test, or the five-minute window refuses it.)

## Delivery

- **Success is a 2xx.** Anything else is retried: up to **9 attempts over about three
  days** (at once, then 1 minute, 5 minutes, 30 minutes, 2 hours, 6 hours, 12 hours,
  24 hours, 24 hours, each ±10%). `429` and `503` with `Retry-After` wait that long, at
  most 6 hours.
- **Redirects are not followed**: the log shows the `Location`; update the URL.
- **`410 Gone` turns the webhook off** at once.
- A webhook with **no successful delivery for 72 hours** is turned off when a message fails
  for good. People with `@webhooks` update get a notification, the first failure after a
  success (then at most one a day) and when it is turned off; the home page warns while one
  is off.
- **No ordering guarantee.** One request at a time per webhook (by default), oldest first,
  but a failing message does not block later ones. `data.version` only grows: ignore an
  older version than one you handled.
- **Timeouts.** 10 seconds per request (5 to connect, `Webhooks.Timeout` up to 30); 64 KB
  of the response read, 1 KB kept in the log.
- **When.** With a queue worker, a commit dispatches the `pannier.webhooks.deliver` job,
  which sends at once. The scheduler runs `pannier:webhooks deliver` every minute, which
  makes the retries and is the only sender on `QUEUE_CONNECTION=sync`: there, messages go
  out up to a minute late.

**Pause** stops sending; messages wait. **Resume** asks whether to send the waiting
messages, oldest first, or discard them.

In Activity ([audit.md](audit.md)) each change to a webhook is one line: "paused the
webhook **CDN**", "rotated the secret of…", "stopped the previous secret of… from
signing", "turned … on again", "**CDN** was turned off because its messages kept
failing". A rotation, a turning off and a turning on also record an audit event
(`webhook.secret_rotated`, `webhook.disabled`, `webhook.enabled`); whoever may read the
webhooks sees the change once, as its version. Tests, redeliveries and the log's prune
are audit events only (`webhook.test_sent`, `webhook.redelivered`, `webhooks.pruned`).

## The delivery log

The **Deliveries** tab lists each message with its status (waiting, delivered, failed),
event and attempts, filtered by status, event and date. A message opens on its attempts
(time, duration, status or failure, the response's first 1 KB) and its body.
**Redeliver** sends a delivered or failed message again, with its stored body, the same
`webhook-id` and a fresh signature. **Redeliver failed since…** does it for every failed
message from a date. The log is kept 30 days (`Webhooks.LogRetention`), pruned daily at
03:45.

## Restores and copies of a site

After `pannier:restore` every webhook is paused and the log is empty, so a staging copy
restored from production does not call production's receivers; the restore's entry in
Activity says how many it paused. A webhook remembers the
`APP_URL` it was saved under; if the site's address changes (a database copied to another
environment), it pauses itself. Check the URL, then **Resume**.

## Local development

`PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow` lets webhooks call private and loopback addresses
and `http://`, such as `http://localhost:3000/api/revalidate`. Never set it in production:
`pannier:doctor` warns. Cloud metadata addresses are refused even then.

## Configuration

In Go, `pannier.Config.Webhooks` sets the delivery, with a `webhooks.Config` from package
`github.com/panniercms/pannier/webhooks` (package `webhooks/receiver`
under it is for the program that receives them). The webhooks themselves are made in the admin, or declared in code
(below):

```go
pannier.Config{
	Webhooks: webhooks.Config{
		Concurrency:  16,                  // requests at once, site-wide
		LogRetention: 30 * 24 * time.Hour, // the delivery log
		Timeout:      10 * time.Second,    // per request, at most 30 s
		MaxBodySize:  256 << 10,           // above it, the record is left out
	},
}
```

| Variable | What it does |
| --- | --- |
| `PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow` | Local development: private addresses and `http://`. |
| `PANNIER_WEBHOOKS_PROXY` | Send every request through an egress proxy, such as Smokescreen, which then owns the address policy. |

## Webhooks declared in code

A site that keeps its configuration in code can declare webhooks in `Config.Webhooks.Declared`
(ADR 0045, phase 4). They sit beside the ones made in the admin and are delivered, signed and
logged the same way.

```go
pannier.Config{
	Webhooks: webhooks.Config{
		Declared: []webhooks.Declared{{
			Name:        "CDN purge",                         // identifies it
			URL:         "https://cdn.example.com/hooks/pannier", // or URLEnv: "CDN_WEBHOOK_URL"
			Events:      []string{"record.published", "record.unpublished", "record.deleted"},
			Collections: []string{"articles"},                // empty: every one its role reads
			ReadsAs:     access.Public,                       // the default
			SecretEnv:   "CDN_WEBHOOK_SECRET",                // required
			HeaderEnv:   map[string]string{"Authorization": "CDN_WEBHOOK_AUTH"},
		}},
	},
}
```

- **Secrets never go in code.** `SecretEnv` names the environment variable that holds the
  signing secret; `pannier:webhooks secret` prints a new one to put there and give the
  receiver. Custom headers' values come from the variables `HeaderEnv` names, and a URL
  that carries a token in its path or query from `URLEnv`. A variable that is missing, a
  secret that is not a `whsec_` secret of 24 to 64 bytes, or a URL the site refuses stops
  the application from starting, so a declared webhook never goes out unsigned.
- **The name identifies it.** Renaming a declared webhook makes a new one and deletes the old
  one with its delivery log. Names are unique among declared webhooks; one made in the admin
  may share a name.
- **The database follows the code.** `pannier:migrate` brings the declared webhooks in line on
  every run, and each process does it once before it first reads or delivers webhooks: a
  missing one is added, one whose settings changed is updated (a new URL or role drops the
  bodies of messages not yet sent, as in the admin), and one no longer declared is deleted.
  Each change is a version under `@webhooks` by **Code**. Events written before a process
  got that far still reach declared webhooks. `pannier:doctor` fails when a declared webhook
  is not in the database.
- **Rotation is a new value in the variable.** On the next start or `pannier:migrate`, the new
  secret signs and the old one keeps signing beside it for 24 hours, recorded as
  `webhook.secret_rotated`. Roll the change out to every server: a server restarted with the
  old value would rotate back.
- **In the admin** a declared webhook is marked **In code** and shown read-only. Nobody can
  change, delete or rotate it there, through the API, the command or the local API (each
  answers that it is declared in code), but its log, **Send test**, **Redeliver**, **Pause**
  and **Resume** work as for any other. Pausing is a state, not a setting: the code never
  resumes a webhook someone paused, or one turned off for failing.
- The role ceiling does not apply: the code is trusted as the system is. Validation does: a
  declared webhook whose role does not exist is not added, and the reason is in the
  application's log and in what `pannier:migrate` prints.

## The command line

```
pannier:webhooks list
pannier:webhooks test <id>
pannier:webhooks deliver                       # one delivery pass now
pannier:webhooks redeliver <message>
pannier:webhooks rotate <id> [--overlap 24h]   # prints the new secret once
pannier:webhooks pause <id>
pannier:webhooks resume <id> [--discard]
pannier:webhooks prune
pannier:webhooks secret                        # a new whsec_ secret, for SecretEnv
pannier:doctor --network                       # resolve each URL, check TLS
```

## The local API

`g.Webhooks()` acts as the person signed in to the admin; `g.System("Setup").Webhooks()`
or `g.As(p).Webhooks()` as someone else. The same permissions apply as in the admin.

```go
w, secret, err := cms.System("Setup").Webhooks().Create(ctx, webhooks.Input{
	Name:   "CDN purge",
	URL:    "https://cdn.example.com/hooks/pannier",
	Events: []string{"record.published", "record.unpublished", "record.deleted"},
})
// List, Get, Update, Delete, Pause, Resume, RotateSecret, Test, Redeliver,
// Messages and Attempts.
```

The calls take and return package `webhooks`' types: `webhooks.Input`, `webhooks.Webhook`,
`webhooks.TestResult`, `webhooks.MessageQuery`, `webhooks.Message` and `webhooks.Attempt`.
The allowed events, families and rotation overlaps are `webhooks.Events`,
`webhooks.Families` and `webhooks.RotationOverlaps`.

Applications can listen to `webhooks.Failed{Webhook, Message, Reason, Final}` and
`webhooks.Disabled{Webhook, Reason}`, which carry IDs and codes only.

There are no agent tools for webhooks.

## The REST API

`/api/v1/webhooks` lets infrastructure tools manage webhooks (ADR 0045, phase 4). Webhooks send
the site's data elsewhere, so it answers only a token made for them: one whose permissions
name `@webhooks` itself (`*` does not cover it), with `read` to list and read the log and
`update` to change anything, and whose role allows the same. A token without permissions,
even an administrator's, and an agent's token get a 403.

```
pannier:token ops@example.com --allow @webhooks=read,update
```

| Request | What it does |
| --- | --- |
| `GET /api/v1/webhooks` | Every webhook, by name |
| `POST /api/v1/webhooks` | Creates one; the response holds `secret`, shown this once |
| `GET /api/v1/webhooks/{id}` | One webhook |
| `PATCH /api/v1/webhooks/{id}` | Replaces its settings: send all of them, as for create |
| `DELETE /api/v1/webhooks/{id}` | Deletes it with its delivery log |
| `POST /api/v1/webhooks/{id}/rotate` | `{"overlap_hours": 24}` (0, 1, 24 or 168): the new `secret`, shown this once |
| `GET /api/v1/webhooks/{id}/messages` | The delivery log, newest first, without bodies: `?status=pending,failed&type=&since=&until=&limit=&offset=` |

The body takes the admin form's settings: `name`, `url`, `events`, `collections`, `locales`,
`reads_as`, `include_record`, `include_drafts`, `include_values`, `concurrency` and `headers`
(`[{"name": "Authorization", "value": "Bearer …"}]`; an empty value keeps the saved one, and
leaving `headers` out keeps them all). Unknown keys are refused. The role ceiling applies
to the token's role, a reader sees URLs masked, every change is a version by the token,
and a webhook declared in code answers 409 to `PATCH`, `DELETE` and `rotate`. The
OpenAPI document and the generated TypeScript describe it (`WebhookSubscription`,
`WebhookSubscriptionInput`, `WebhookSecret`, `WebhookMessage`).
