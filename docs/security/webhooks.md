# Webhooks: data that leaves the site

Webhooks ([webhooks.md](../webhooks.md), [ADR 0045](../adr/0045-webhooks.md)) send
signed requests to URLs an administrator typed. That makes them a permissions question
(what may a receiver see?), a privacy question and a server-side request forgery question
(may a URL point at the server's own network?). This page says what protects each, and
what an operator must set up.

## Who may set them up

- A new system subject, **`@webhooks`**: `read` opens Settings → Webhooks and its
  delivery log (including the receivers' response excerpts), `update` creates, changes,
  deletes, pauses, rotates secrets, sends tests and redelivers. `*` does not cover it and
  the Public role can never hold it: it decides where the site's data goes, like `@mail`.
- Every change is a version under `@webhooks` (Activity shows them to `@webhooks`
  readers) with the secret as `{"set": true}`. Rotations, tests, redeliveries, enabling
  and disabling are audit events (`webhook.*`, `webhooks.pruned`).
- Agents have no webhook tools (ADR 0039): an agent may not send data off the site.
- The REST API (`/api/v1/webhooks`, ADR 0045 phase 4) answers only a token whose
  permissions name `@webhooks` with the action, on top of its role: a token without
  permissions, even an administrator's, gets a 403, and so does an agent's token. A token
  that only reads sees URLs masked and message logs without bodies.
- Webhooks declared in code (`Config.Webhooks.Declared`) are trusted as the system is (no
  role ceiling), but nobody can change, delete or rotate them in the admin, the API, the
  command or the local API. Their changes are versions by "Code".

## What a receiver sees

- A webhook **reads as a role**, Public by default. It is sent only what that role may
  read through the REST API, computed by the same view (ADR 0043): no message at all
  about a record, collection or media item the role may not read (a receiver cannot learn
  that a hidden record changed); hidden and `schema.Private` fields left out of `record`
  **and** of `changed_fields`; an update whose changed fields are all hidden sends
  nothing. A role whose grant reaches only its own records reaches nothing: a webhook
  owns nothing.
- **Draft changes** (each save of a working copy) go only to webhooks that tick
  *Include draft changes* and whose role may preview.
- **The ceiling.** A person may choose only a role their own role covers, the rule used
  when giving people roles. Someone who cannot read a collection cannot make a webhook
  that sends it.
- **The log keeps the ceiling.** Each message keeps the role its body was rendered as. The
  Deliveries tab and the local API show a body, and Redeliver sends it, only to a person
  whose role covers that role; Redeliver failed skips the others. Changing a webhook's URL
  or its role drops the bodies of its messages not yet delivered (pending ones fail with
  `no_body`), so a body rendered as the old role, for the old receiver, never goes to the
  new URL. A delivered body can be sent again to a new URL only by someone who could read
  it anyway.
- **Thin by default.** A message carries IDs, the version and the changed fields' names;
  the record comes only with *Include the record*, rendered once from the version's
  snapshot, so retries send the same bytes.
- **Submissions, reviews, comments, mail** follow the same rule. A submission event
  needs read on the form's submissions (never Public); a review or comment event needs
  what reading the record's history needs (preview in a collection with drafts), no
  own-record rule, and for a thread about a field, that field; `mail.failed` needs read on
  `@mail`. A comment's or review's text comes only with *Include the record*.
  `schema.applied` names only the collections the role may read.
- **A visitor's values** come only on `submission.created`, only with *Include submitted
  values*, only to an `https://` URL, and never the answers marked sensitive. The ceiling
  keeps someone who cannot read submissions from making a webhook that sends them.
  `mail.failed` never carries an address or a subject.

## Signatures and secrets

- Standard Webhooks `v1`: HMAC-SHA256 over `webhook-id.webhook-timestamp.body`, base64,
  `v1,` prefix (see [cryptography.md](cryptography.md)). Each attempt is signed afresh.
- Secrets are 32 bytes from `crypto/rand`, shown once (`whsec_…`), stored encrypted with
  `APP_KEY`, never in versions, props, logs or the delivery log. Rotation keeps the old
  secret signing for up to a week, so receivers switch without losing a request.
- Receivers must check the signature, refuse a timestamp more than five minutes off, and
  remember `webhook-id`s for at least five minutes. `receiver.Verify` and the snippets in
  [webhooks.md](../webhooks.md#verifying-a-request) do the first two.
- A declared webhook's secret, custom headers' values and a token-bearing URL come from
  environment variables, never from code; a missing or malformed one stops the
  application from starting. They are stored encrypted like the others, and a new value in
  the variable rotates the secret with the usual 24-hour overlap.
- Custom headers (an `Authorization` a receiver wants on top) are stored encrypted, shown
  as "set", and may not replace `webhook-*`, `Pannier-*`, `Host`, `Content-*` or
  `User-Agent`.
- URLs are stored encrypted too (since 2026-12-11), since many receivers (Slack, chat
  tools, CI triggers) put a token in the path or query. People who may change webhooks see
  the URL whole; people who may only read them, and every list, see `https://host/…`;
  versions keep only that form. `APP_PREVIOUS_KEYS`, `pannier:reencrypt` and
  `pannier:doctor` cover them as they cover secrets.

## Server-side request forgery

- The URL must be `https://`, with no credentials and no fragment, checked when saved.
- The **address** is checked at **dial time**, after DNS resolution, by a `net.Dialer`
  `Control` function (`internal/netguard`, shared with the mailer), so a host name that
  resolves to a private address, or changes to one (DNS rebinding), is refused all the
  same:
  - always refused: the cloud metadata and credential addresses (`169.254.169.254` and
    `fd00:ec2::254`; the ECS task credentials `169.254.170.2`; the EKS Pod Identity agent
    `169.254.170.23` and `fd00:ec2::23`), unspecified, multicast and reserved addresses
    (`0.0.0.0/8`, `240.0.0.0/4` with `255.255.255.255`, IPv4-compatible `::a.b.c.d`);
  - refused unless `PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow`: loopback, private (RFC 1918,
    unique local), link-local, shared (`100.64.0.0/10`), IETF protocol (`192.0.0.0/24`),
    benchmarking (`198.18.0.0/15`), site-local (`fec0::/10`) and local-use NAT64
    (`64:ff9b:1::/48`) addresses;
  - a NAT64 (`64:ff9b::/96`), 6to4 (`2002::/16`) or Teredo (`2001::/32`) address is
    checked by the IPv4 address it reaches, by the rules above. With it set,
    `http://` is accepted too, for local development. **Never set it in production**;
    `pannier:doctor` warns when it is set with `APP_ENV=production`.
- **Redirects are not followed**: a 3xx is a failure that shows its `Location`.
- 10-second timeout (5 to connect), at most 64 KB of a response read, 1 KB kept as text
  with control characters removed.
- `PANNIER_WEBHOOKS_PROXY=http://smokescreen.internal:4750` sends every request through an
  egress proxy, which then owns the address policy, as Standard Webhooks recommends. The
  proxy is dialled without the guard: choose it with care.

## Copies of a site

- A **restore** empties the outbox and the delivery log, and **pauses every webhook**
  ("restored from a backup on …"), so a staging copy restored from production does not
  call production's receivers.
- Each webhook remembers the `APP_URL` it was saved under; when they differ at delivery
  time (a database copied to another environment), it is **paused** ("this site's address
  changed from … to …"). Resuming confirms the URL for the new address.

## Retention

- The delivery log keeps messages, their bodies (for Redeliver) and their attempts for
  30 days (`Webhooks.LogRetention`), pruned daily at 03:45. The outbox is empty in steady
  state.
- A body with a visitor's values is dropped as soon as it is delivered (so it cannot be
  redelivered). **Find a person → Erase** (ADR 0034) deletes, in the erasure's
  transaction, the messages about the erased submissions that are still waiting, and the
  bodies kept of failed ones. An event not yet fanned out carries no values: they are read
  from the submission when the message is made, and an erased submission has none.
  What a receiver already got cannot be called back.

## What the operator sets up

- A queue worker for prompt delivery (`QUEUE_CONNECTION=database` and `queue:work`);
  without one, the every-minute task sends, up to a minute late.
- The scheduler (`schedule:work`), which makes the retries and prunes the log.
- `PANNIER_WEBHOOKS_PROXY` where the network policy calls for an egress proxy.
- `pannier:doctor --network` resolves each webhook's URL and checks its TLS.
