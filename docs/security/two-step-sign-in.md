# Two-step sign-in

This page says how Pannier's second factor works: a code from an authenticator app after
the password, recovery codes for a lost phone, and what an administrator can do. Decided
in [ADR 0038](../adr/0038-accounts.md) (section 7 and the note of 2026-12-10, phase 2b).
Last reviewed: 2026-12-11. The algorithms are in [cryptography.md](cryptography.md);
passkeys in [passkeys.md](passkeys.md); sign-in in general in [accounts.md](accounts.md).

## What it is

After a correct password, Pannier asks for a 6-digit code from an authenticator app or a
password manager (Google Authenticator, Microsoft Authenticator, 1Password, Bitwarden and
others). The code is TOTP (RFC 6238): an HMAC-SHA1 of the number of 30-second steps since
1970, with a secret shared once when the app is set up. Someone who learns the password
still needs the phone.

A **passkey** is two factors on its own (the device, and its PIN or biometric), so signing
in with one never asks for a code. Passkeys are also phishing-resistant, which codes are
not: a look-alike site can ask for a code and use it at once. Prefer passkeys; codes are
for browsers and shared computers without them, and for people who keep codes in their
password manager.

## Setting it up

**Account → Two-step sign-in → Set up an authenticator app**, after proving who you are in
the last 5 minutes (your password, a passkey, or having just signed in):

1. Pannier makes a new secret (160 random bits), keeps it encrypted, and shows it as a QR
   code, as text in groups of four with **Copy key**, and as an `otpauth://` link (**Open
   in an app**) for a password manager on the same device.
2. You enter the code the app shows. Only then is two-step sign-in on: a wrong scan never
   locks anyone out. Starting again replaces a secret not confirmed yet.
3. Pannier shows **10 recovery codes**, once, with **Copy codes** and **Download**. Keep them
   apart from the phone, such as in a password manager.

The card then shows since when it is on and how many recovery codes are left.
**New recovery codes** replaces them all (the old ones stop working); **Turn off** removes
the secret and the codes. Both ask who you are first. To move to a new phone, turn it off
and set it up again.

## Signing in

1. Email and password, as always. When they are right, nobody is signed in yet: the
   session holds "password checked for this person" for 5 minutes, and the browser goes to
   **Enter your code** (`/admin/two-factor`).
2. A code from the app, or **Use a recovery code instead**, or **Use a passkey instead**.
   **Continue** signs in, with "Remember me" as chosen on the first step.

| Rule | Value |
| --- | --- |
| Digits, period, hash | 6, 30 seconds, HMAC-SHA1 (what apps use by default) |
| Clock drift | One step either side (about 30 seconds early or late) |
| Replay | Each step is accepted once: the last accepted step is stored with a conditional update, so the same code in two tabs, or seen over a shoulder, works once |
| Wrong codes | 5 per person, then one try every 30 seconds (429 with `Retry-After`); each try is taken before the code is checked, atomically, so parallel requests get no more, and a right code gives it back; the code page is also limited to 30 requests a minute per IP address. A right password clears the password's own limits, the per-email one included ([accounts.md](accounts.md#sign-in-is-throttled)), before the code is asked for |
| Waiting | A checked password waits 5 minutes for its code, then the person signs in again |
| Recovery codes | 10, of 80 random bits, written as 16 characters in groups of four; typed in any case, with or without dashes; each works once |

**A password reset does not skip it.** "Forgot password?" or a reset link sets the new
password, then asks for a code before signing in. Changing the password needs the code's
holder too.

**Accessibility (WCAG 2.2, 3.3.8).** The code field is ordinary text with
`autocomplete="one-time-code"` and a numeric keyboard on phones; it takes paste and a
password manager's filling, and it never submits by itself when six digits are in: the
person presses **Continue**. Someone who cannot copy a code from a phone uses a password
manager that fills it, or a passkey.

## Losing the phone

- **With recovery codes:** sign in with one, then turn two-step sign-in off and set it up
  again, or make new codes.
- **With a passkey:** sign in with it; a passkey needs no code.
- **With neither:** an administrator whose role covers yours removes your two-step sign-in
  on **Users** (**Remove two-step sign-in**), and you sign in with your password alone
  until you set it up again. On the server, `pannier:user ada@example.com
  --remove-second-factor` does the same, so the last administrator is never locked out.

An administrator never sees anyone's secret or codes, and cannot remove their own on
Users (Account does that, after proving who they are).

## Storage and keys

`pannier_user_factors`, one row per person who started setting it up:

| Column | Holds |
| --- | --- |
| `totp_secret` | The secret, encrypted with `APP_KEY` (`crypt.EncryptString`) |
| `totp_last_step` | The last step a code was accepted for |
| `confirmed_at` | When it was turned on; NULL while setting up, and then never asked for |
| `recovery_codes` | JSON of SHA-256 hashes, each with when it was used |

The secret must be read back to check codes, so it is encrypted, not hashed. It is shown
in one response, the setup's, which is not cached, and never again: not in versions,
page props, logs, audit data or exports. Recovery codes are only compared, so only their
hashes are kept.

**Changing `APP_KEY`.** With the old key in `APP_PREVIOUS_KEYS`, codes keep working and
`pannier:reencrypt` moves the secrets to the new key; `pannier:doctor` says when one needs
it. A backup restored under another key, or an old key removed too soon, leaves secrets
no key reads: those people are told that codes cannot be checked, sign in with a
recovery code or a passkey, and set it up again (or an administrator removes it).

## What is recorded

- Turning it on or off, and new recovery codes, are **versions** on the user naming
  `second_factor` or `recovery_codes`, with `"second_factor": true|false` in the snapshot
  and no secret. Activity reads "Edith turned on two-step sign-in for Edith", "Ada removed
  two-step sign-in of Edith", "Edith made new recovery codes for Edith".
- A sign-in is `auth.signed_in` with `"second_factor": "totp"` or `"recovery_code"` (and
  `"reset": true` after a reset). A wrong code is `auth.sign_in_failed` with the reason
  `second_factor`, the kind, and `refused`: `invalid`, `reused`, `unreadable` or
  `recovery`; a pause after too many is recorded once, with `throttled` and the outcome
  `denied`. Each person sees these among their own sign-ins on Account.
- No email or notification is sent for these changes: ADR 0042 lists none, and a password
  change still sends "Your password was changed".

## What it does not change

- **API tokens** are for programs and never asked for a code. Revoke them on Account if a
  password leaked.
- **Sessions** started before it was turned on stay signed in; use **Sign out everywhere
  else** for that. Signing out everywhere, deactivation and the session epoch work as
  before; deactivating someone also ends a sign-in waiting for its code.
- **"View as"** shows only whether a person has it on (on Users), never a secret or code,
  and every change is refused while viewing.
- **Requiring** a second factor is off for every role unless someone turns it on: see
  below.

## Requiring it for a role

Two-step sign-in is never enforced by default (ADR 0038, note of 2026-12-11). Each role
has **Require two-step sign-in**, off for every role, administrators included, in every
starter and in the reference app. Turn it on in **Roles** (Pannier asks first, and says how
many people of the role have no second factor yet), or from the server:

```bash
go run . pannier:role editor --require-second-factor --allow '*=read,create,update'
go run . pannier:role editor --require-second-factor=false --allow '*=read,create,update'
```

`pannier:role` replaces a role's permissions, so pass them again; leaving the flag out
keeps the setting as it is.

When it is on for someone's role and they have neither an authenticator app nor a
passkey:

- After their password, and on their next request if they were signed in already, they
  are sent to **Set up two-step sign-in** (`/admin/two-factor/required`). Until they set up
  an app or add a passkey, only that page, "Confirm it's you", and **Sign out** work; other
  pages send them back, and the admin's background requests get 403 with the reason.
  Their recovery codes are shown once on that page.
- The site's own pages (`Pannier.Viewer`) treat them as a visitor until they set one up:
  no drafts, and none of their role's rights.
- Turning it on for your own role does not lock you out, even as the last administrator:
  you are sent to set one up with the session you have.
- They cannot remove their own last second factor while the role requires one; Account
  says why. An administrator can still remove it on Users (or
  `pannier:user … --remove-second-factor`) after a lost phone: the person sets one up
  again at their next visit.
- Users shows "No two-step sign-in" under them until they do.
- **API tokens are a separate credential** and are not affected: a token keeps working
  for a person who has not set up a second factor. Revoke tokens on Account or Users if
  that matters.
- A person who has only a passkey still signs in with their password alone if they have
  one: the requirement is that a factor is set up, not that every sign-in uses it. Remove
  the password (Account, with two passkeys) to sign in with passkeys only.

Turning it on or off is a version of the role, shown in Activity.
