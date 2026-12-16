# Passkeys

This page says how Pannier's passkeys work, what they protect against, what they do not,
and how a person who loses their devices gets back in. Decided in
[ADR 0038](../adr/0038-accounts.md) (section 7 and the note of 2026-12-10). Last reviewed:
2026-12-10. The algorithms are in [cryptography.md](cryptography.md); sign-in in general
is in [accounts.md](accounts.md).

## What a passkey is here

A passkey is a key pair that a person's authenticator (a phone, a laptop, a password
manager, a security key) makes for this site. Pannier keeps the public key; the private
key never leaves the device. Signing in means the device signs a fresh challenge from
Pannier after the person unlocks it (a fingerprint, a face, a PIN). That is two factors in
one step, so a passkey needs no password beside it.

- **Phishing-resistant.** The browser only lets a page use a passkey on the site it was
  made for (the relying party ID), and Pannier checks the page's origin in every answer.
  A look-alike site gets nothing it can replay.
- **Nothing to leak.** A database copy holds public keys only. They let nobody sign in.

## Where they live

Every signed-in person can add passkeys on **Account → Passkeys**, after proving who they
are in the last 5 minutes (their password, or one of their passkeys; signing in counts).
Pannier suggests a name from the authenticator's model when it knows it ("iCloud Keychain",
"1Password") and asks the person to name it. Each passkey shows when it was added and
last used, and can be renamed or removed.

**On the sign-in page**, a **Sign in with a passkey** button opens the browser's dialog,
and browsers that support it also offer passkeys in the email field's autofill
(`autocomplete="username webauthn"`, conditional mediation): the person picks one and is
signed in without typing an address.

## The settings Pannier uses

| Setting | Value | Why |
| --- | --- | --- |
| Discoverable credentials | required (`residentKey: required`) | The passkey carries the account, so no address is typed |
| User verification | required | A PIN or biometric every time: the second factor |
| Attestation | `none` | Pannier does not vet devices, so no metadata service, certificate chains or JWT parsing |
| Algorithms | ES256, EdDSA, RS256 | What authenticators offer today |
| Relying party ID | the host of `APP_URL`, or `Config.Passkeys.RPID` | See below |
| Origins checked | `APP_URL`'s origin, or `Config.Passkeys.Origins` | An answer from any other page is refused |
| Challenge | 256 random bits, 5 minutes, once | Kept in the session, removed on first use, and also claimed in the cache store, so a saved cookie session cannot bring it back |
| Signature counter | checked when non-zero | A counter that does not go up may mean a copied key: refused and recorded. Synced passkeys report 0, which is accepted |

The WebAuthn checks are made by `github.com/go-webauthn/webauthn` (BSD-3-Clause), the
maintained Go library most projects use; Pannier keeps the table, the rules below, the
session state and the audit.

### The relying party ID

A passkey belongs to one domain. Pannier uses the host of `APP_URL` (`example.com` for
`https://example.com`). When the admin is served from another host, set:

```go
pannier.Config{
    Passkeys: pannier.Passkeys{
        RPID:    "example.com",                         // a parent domain of the admin's host
        Origins: []string{"https://admin.example.com"}, // where the admin is served
    },
}
```

**Changing the relying party ID later makes every passkey stop working**, because the
browser offers a passkey only on its own domain. People then sign in with their password,
or with a reset link if they removed it, and add new passkeys. An IP address cannot be a
relying party ID: with `APP_URL=http://127.0.0.1:8000` passkeys are off, and the sign-in
page does not offer them. Use `http://localhost:8000` locally. `pannier:doctor` says which
ID and origins are used, warns when the ID does not fit `APP_URL`'s host, and when
passkeys are off.

## Keeping a way in

- **Removing the password** is allowed with **two passkeys or more**, after proving who
  you are. Like any password change it signs out every other browser; this one stays.
- **Removing a passkey** is refused when it would leave someone with no password and
  fewer than two passkeys, whoever asks. One lost phone must not lock anyone out.
- Why two and not "one synced passkey": the backup flag that says a passkey is synced
  is reported by the authenticator, and syncing can be turned off later. "Two" is a rule a
  person can understand (ADR 0038, question 13).
- Someone without a password proves who they are with a passkey to change their email
  address or set a password again on Account.

## Recovery

A person without a password who lost their devices can still:

- use **Forgot password?** (when mail is set up), or
- ask an administrator for a **reset link** on Users, or run `pannier:user … --reset`.

Either sets a password again. **This makes the mailbox as strong as the account**: anyone
who can read the person's email can reset their password, as for any account with a
password. Protect the mailbox with a passkey or a second factor of its own.

**Administrators** whose role covers the person's role can remove a passkey on **Users**
(a lost or stolen device), recorded with the administrator as actor. The two-passkey rule
applies to them too: to remove a passkey from someone with no password and only two,
send them a reset link first. To stop a stolen device at once, **deactivate** the person;
that ends every session and refuses every passkey until they are reactivated.

## What is recorded

- Adding, renaming and removing a passkey are **versions** of `pannier_passkeys`
  (`passkey.added`, `passkey.renamed`, `passkey.removed` on Activity), with the name, the
  authenticator's model (AAGUID) and the creation date. **Never the public key** or the
  credential ID. Removing the password is a version on the user naming `password`, with
  `"password": false` in the snapshot.
- Signing in is `auth.signed_in` with `"method": "passkey"`. A refused passkey is
  `auth.sign_in_failed` with the reason `passkey` and why: `invalid` (origin, relying
  party, user verification or signature), `unknown` (no such passkey here), `expired`
  (the challenge was used or too old) or `counter` (a copied key, recorded as denied).
  A deactivated person's passkey is refused with the reason `deactivated`.
- Each passkey keeps when and from which address (as `Config.AuditIPs` allows) it was
  last used.
- Removing your password sends "Your password was changed" to your address.

Failed passkey sign-ins count towards the per-address sign-in limit (20 a minute), and
the passkey routes take 30 requests a minute per address. Proving who you are on Account
takes 5 wrong attempts a minute per person.

## What passkeys do not cover

- **API tokens** are unchanged: programs use tokens, not passkeys.
- **A stolen, unlocked device** with its passkey is a stolen key, as with any factor.
  Remove the passkey on Users or deactivate the person.
- **The recovery email** (above).
- **TOTP** as a second factor for people who keep their password comes in ADR 0038's
  phase 2b.
