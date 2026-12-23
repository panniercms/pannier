# Cryptography in Pannier

This page lists every place Pannier uses cryptography, what it uses and why, and what
would change if an algorithm had to be replaced. Last reviewed: 2026-12-10.

## Why this page exists now

On 5 December 2026, Anthropic and OpenAI published a
[joint statement](https://www.anthropic.com/news/joint-statement-cryptography) saying
their researchers had separately found weaknesses in some of the cryptography that
protects the internet. The statement says the weaknesses "are in the underlying
mathematics", do not affect NIST's post-quantum standards and are not an immediate
threat. Both companies are moving their own systems to post-quantum cryptography by the
first half of 2027, and they support the US government's call to speed up that move.
A [joint statement by ONCD, NSA and CISA](https://www.cisa.gov/news-events/news/joint-statement-recent-advances-cryptographic-and-cybersecurity-capabilities)
(2 December 2026) says the same: no immediate, widespread threat, and an urgent
upgrade.

Neither statement names the affected algorithms or gives developers a list of
settings. The statement points to steps published by the NSA; we could not read that
page (it refused automated access), so this page does not rely on it. **Check it
before the first public release.**

What we can act on: the advice is to move to post-quantum public-key cryptography
early, and to be able to change algorithms without breaking stored data. Pannier is
designed for both.

## Inventory

| Use | Algorithm | Who implements it | Notes |
| --- | --- | --- | --- |
| Encrypted cookies and cookie sessions | AES-256-GCM with `APP_KEY` | Laravel Go (`crypt`) | The reference app sets `APP_CIPHER=aes-256-gcm` (in `.env.example` and `bootstrap`); an application of your own sets it in its `.env`. Laravel Go's default is AES-256-CBC; GCM is authenticated encryption in one step. |
| Passwords | bcrypt | Laravel Go (`hash`) | Pannier requires 12 characters or more. |
| Mail secrets: the SMTP password and API keys of the main and backup connections, and the alert webhook's address, saved in the Mail tool (ADR 0035) | AES-256-GCM with `APP_KEY` (`crypt.EncryptString`) | Laravel Go (`crypt`), called by Pannier | Stored in `pannier_mail_connections.secret` and `pannier_mail_settings.alert_webhook`, decrypted only inside the transport just before a send. Never sent to the browser, never in versions (`{"set": true}`), in logs or in errors (`mailer.Secret` prints `[hidden]` and refuses JSON). `APP_PREVIOUS_KEYS` keeps them readable after a key change; `pannier:reencrypt` moves them to the current key. Kept as ciphertext in backups. A value no key can read leaves mail not set up, and the Mail page asks for it again. |
| Webhook URLs (ADR 0045, note of 2026-12-11) | AES-256-GCM with `APP_KEY` (`crypt.EncryptString`) | Laravel Go (`crypt`), called by Pannier (`internal/webhooks`) | In `pannier_webhooks.url`, because a URL often carries a token in its path or query. Decrypted on read; people who may change webhooks see it whole, to edit it, people who may only read them see the scheme and host (`https://host/…`), and lists show that form to everyone. Versions keep only that form. A URL no key can read sends nothing (`secret_unreadable`) until it is saved again, and `pannier:doctor` says so. `APP_PREVIOUS_KEYS` and `pannier:reencrypt` cover it. Kept as ciphertext in backups. A 2026-12-11 migration encrypted the URLs saved before it. |
| Webhook secrets and custom headers (ADR 0045) | 256 random bits from `crypto/rand`, shown once as `whsec_<base64>`; stored encrypted with AES-256-GCM and `APP_KEY` (`crypt.EncryptString`) | Pannier (`receiver.NewSecret`, `internal/webhooks`), Laravel Go (`crypt`) | In `pannier_webhooks.secret`, `previous_secret` and `headers`. Encrypted, not hashed, because signing needs the secret. Shown once, when a webhook is created or its secret rotated (a webhook declared in code reads its secret and headers from environment variables, and a new value rotates it); never in versions (`{"set": true}`), props, logs or the delivery log. A rotation keeps the old secret signing beside the new one for 0, 1, 24 (default) or 168 hours. `APP_PREVIOUS_KEYS` and `pannier:reencrypt` cover them; `pannier:doctor` warns while one needs a previous key. Kept as ciphertext in backups. |
| Webhook signatures (ADR 0045) | HMAC-SHA256, [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks) `v1`: base64 of the MAC of `id.timestamp.body` | Pannier (`receiver.Sign`), Go's `crypto/hmac` | Header `webhook-signature: v1,<base64>`; two signatures, space-separated, during a rotation. Each attempt is signed afresh with the time of sending. Receivers check it with `receiver.Verify` (standard library only, constant-time `hmac.Equal`, a five-minute window) or any Standard Webhooks library. The `v1,` prefix is the scheme's format version; the body's `format` versions the payload. No public-key scheme (`v2a`, Ed25519) by rule 4. |
| The mail alert webhook (ADR 0035, phase 3) | Go `crypto/tls` defaults; certificates always checked | Go / Pannier (`internal/mailsettings`) | HTTPS only. The address is checked when saved and at dial time (`internal/netguard`); metadata addresses always refused, private ones unless `PANNIER_MAIL_PRIVATE_HOSTS=allow`. No proxy, no redirects, the response not read. |
| Calendar feed tokens (ADR 0050, calendar sync) | 256 random bits from `crypto/rand`, as `pannier_cal_1_<base64url>` in the feed's address; stored as SHA-256 | Pannier (`internal/calendar`) | In `pannier_calendar_feeds.token_hash`, with the last four characters to tell addresses apart. Shown once, when a feed's address is made or rotated, in the page's flash (not its props, so the browser's history does not keep it); never in versions or Pannier's request log, which shows the last four characters (a proxy's own log must leave `/api/v1/calendars/` out). A rotation stops the old address at once. |
| Imported calendars' addresses (ADR 0050, calendar sync) | AES-256-GCM with `APP_KEY` (`crypt.EncryptString`) | Laravel Go (`crypt`), called by Pannier (`internal/calendar`) | In `pannier_calendar_imports.url`, because booking sites put a token in it; the admin, the versions, a redirect's detail and the logs show only its scheme and host. `pannier:reencrypt` moves it to the current key, and `pannier:doctor` reports one only an old key, or no key, reads; such a calendar fails to fetch with "the address could not be read", keeping the last good copy. Fetched over HTTPS only, checked at dial time (`internal/netguard`), no redirects, no proxy, at most 2 MB in 20 seconds. |
| Webhook connections (ADR 0045) | Go `crypto/tls` defaults; certificates always checked | Go / Pannier (`internal/webhooks`) | HTTPS only, unless `PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow` for local development. No switch skips verification; redirects are not followed. The address is checked at dial time (`internal/netguard`, shared with the mailer). |
| SMTP connections (ADR 0035) | Go `crypto/tls` defaults; certificates always checked against the host typed | Go / Pannier (`mailer`) | `starttls` is required, not opportunistic. No switch skips verification; a private authority is trusted through `MAIL_CA_FILE`. PLAIN and LOGIN are sent only over TLS or to a loopback host; CRAM-MD5 (HMAC-MD5) only where the server offers it. |
| API tokens | 256 random bits from `crypto/rand`; stored as SHA-256 | Pannier | Format `pannier_1_<base64url>`. Lookup by hash, compared in constant time. The plain token is shown once. |
| Live preview tokens (ADR 0032) | HMAC-SHA256 with a key derived from `APP_KEY` by HKDF-SHA256 (info `pannier preview v1`); a 128-bit random ID from `crypto/rand` | Pannier (`internal/preview`), Go's `crypto/hkdf` and `crypto/hmac` | Format `pannier_pv1_<base64url payload>.<base64url MAC>`; the MAC covers the prefix and the payload, compared in constant time. Payload: user, collection, record, locale, issued, expires (one hour), ID. Signed, not encrypted. Nothing stored; the user's rights are checked on every use. Only the current `APP_KEY` signs and checks, so rotating it ends every preview. The format digit allows a later change. |
| First-run setup link | 256 random bits, kept in memory only | Pannier | Valid 30 minutes, used once, compared in constant time. |
| Invite and password reset links (ADR 0038) | 256 random bits from `crypto/rand`, base64url; stored as SHA-256 hex | Pannier (`internal/accounts/links.go`) | In `pannier_account_links.hash`, unique. Looked up by hash, compared again in constant time. Used once (a conditional update), replaced by a newer link, revoked on an email or password change. Invites work 7 days, emailed reset links 60 minutes, copied ones 24 hours. The emailed link rides in Laravel Go's queued mail, encrypted with `APP_KEY`. |
| Passkeys (ADR 0038, phase 2a) | Signatures checked with the public key a user's authenticator made: ES256 (ECDSA P-256 with SHA-256), EdDSA (Ed25519) or RS256 (RSASSA-PKCS1-v1_5 with SHA-256); SHA-256 of the relying party ID and the client data; challenges of 256 random bits | `github.com/go-webauthn/webauthn` v0.18.2 (BSD-3-Clause), on Go's `crypto/ecdsa`, `crypto/ed25519`, `crypto/rsa`; Pannier (`internal/accounts/passkeys.go`) | Pannier **verifies** signatures; the private keys stay on the person's device or password manager, and Pannier owns none. Public keys are stored as they are (COSE, `pannier_passkeys.public_key`): they are not secret, and never in versions or props. Attestation `none`: no certificate chains, no metadata service, no JWT is parsed. A challenge lives 5 minutes in the session, is removed on first use and also claimed once in the cache store. User verification is required. The origin and relying party ID are checked on every answer. Signature counters are checked when non-zero. No post-quantum algorithm exists for WebAuthn authenticators yet (see below). |
| TOTP secrets, two-step sign-in (ADR 0038, phase 2b) | 160 random bits from `crypto/rand`, base32; stored encrypted with AES-256-GCM and `APP_KEY` (`crypt.EncryptString`) | Pannier (`internal/accounts/factors.go`), Laravel Go (`crypt`) | In `pannier_user_factors.totp_secret`. Encrypted, not hashed, because checking a code needs the secret. Shown once, in the setup's response (QR code and text, `Cache-Control: no-store`); never in versions, props, logs or audit data. `APP_PREVIOUS_KEYS` and `pannier:reencrypt` cover them; `pannier:doctor` warns while one needs a previous key. A secret no key reads is reported to its person, who signs in with a recovery code or a passkey and sets it up again. |
| TOTP codes (ADR 0038, phase 2b) | RFC 6238 / RFC 4226: HMAC-SHA1, 6 digits, 30-second steps, one step of drift either side | Pannier (`internal/accounts/totp.go`), Go's `crypto/hmac` and `crypto/sha1` | About 60 lines, tested against RFC 6238's vectors (SHA-1, SHA-256, SHA-512). HMAC-SHA1 is what authenticator apps use by default; HMAC's security does not rest on SHA-1's collision resistance. Candidates compared in constant time. Each step is accepted once (`totp_last_step`, a conditional update). 5 wrong codes per person, then one every 30 seconds. |
| Recovery codes (ADR 0038, phase 2b) | 80 random bits from `crypto/rand`, 16 base32 characters; stored as SHA-256 hex | Pannier (`internal/accounts/factors.go`) | 10 at a time in `pannier_user_factors.recovery_codes`, shown once. Compared in constant time after removing case, spaces and dashes; each used once, under a row lock. New codes replace the old ones. |
| Development admin password | 144 random bits | Pannier | Printed once by `db:seed` in a local environment. |
| CSRF tokens | Laravel Go | Laravel Go | |
| TLS | Go `crypto/tls` defaults, or a proxy | Go / deployment | Go's defaults since 1.24 negotiate the hybrid post-quantum key exchange X25519MLKEM768. Most deployments end TLS at a proxy, whose settings then apply. |
| Record and version IDs | UUIDv7 | `github.com/google/uuid` | Not a security boundary. |

Pannier owns **no public-key cryptography of its own**: no RSA, ECDSA or Ed25519 private
keys, and it makes no signatures or certificates. Since ADR 0038 phase 2a it **checks**
passkey signatures (ES256, EdDSA, RS256) made with keys people's devices hold; ADR 0038
is the ADR rule 4 asks for. Authenticators offer no hybrid or post-quantum algorithm
today, so rule 4's preference cannot apply yet: when browsers and authenticators ship
one (go-webauthn v0.18.2 can already verify ML-DSA-44, -65 and -87 when built with Go
1.27, as Pannier is), adding it to the algorithms Pannier offers is
a one-line change in `internal/accounts/passkeys.go`, and existing passkeys keep
working beside new ones. Symmetric algorithms and hashes with 256-bit keys or outputs
(AES-256, SHA-256) are the ones current guidance treats as safe against known quantum
attacks. bcrypt has no public-key component.

## Crypto agility

- **Tokens** start with a format version (`pannier_1_`). A new hash or token format
  becomes `pannier_2_`, and both are accepted during a migration window.
- **Encrypted data** uses Laravel Go's key rotation: set a new `APP_KEY` and list old
  ones in `APP_PREVIOUS_KEYS`. Changing the *cipher* makes old ciphertext unreadable,
  so it needs a re-encryption step. The encrypted fields Pannier stores are the mail
  secrets and the mail alert webhook's address (ADR 0035) and the webhooks' URLs, secrets and custom headers (ADR 0045):
  `pannier:reencrypt` re-encrypts them with the current key and says how many values it
  moved, and `pannier:doctor` warns while one still needs a previous key.
- **Webhook signatures** carry their scheme in the header (`v1,`). A later scheme, such
  as an ML-DSA one with its own ADR, is a new prefix sent beside `v1` during a
  migration, so receivers move one at a time.
- **Passkeys** record their algorithm in the stored COSE key, so passkeys of different
  algorithms live side by side; the list Pannier offers when a passkey is made can change
  at any time without touching existing ones. A person moves to a new algorithm by adding
  a new passkey and removing the old one.
- **Keys** come from `APP_KEY`, or from `PANNIER_KEY_FILE` (created on first start with
  mode 0600) in the Docker image. Keys are never written to the image or the repository.

## Rules for contributors

1. Use `crypto/rand` for secrets, never `math/rand`.
2. Compare secrets with `crypto/subtle.ConstantTimeCompare`, or compare hashes.
3. Store a hash of a secret, not the secret, unless it must be decrypted.
4. Don't add a public-key algorithm without an ADR. When one is needed (webhook
   signatures, signed exports, SSO), prefer a hybrid or post-quantum scheme: Go 1.27
   ships `crypto/mlkem` and `crypto/mldsa`. Include a format version.
5. Don't configure TLS cipher suites or curves; Go's defaults are maintained for us.
6. Add any new use to the inventory above in the same pull request.

## Open items

- Read the NSA guidance the statement links to and update this page.
- Follow Laravel Go for any change to its defaults (cipher, password hashing).
- Decide whether to move passwords from bcrypt to Argon2id when Laravel Go supports
  it. bcrypt is not affected by the statement; this is a hardening question.
