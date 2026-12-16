# Forms: public writes and strangers' personal data

Forms ([forms.md](../forms.md), [ADR 0034](../adr/0034-forms-and-submissions.md)) are the
one place Pannier accepts writes from people who are not signed in. This page says what
protects them, and what an operator must set up.

## What a submission may do

- It writes only to `pannier_submissions` and its side tables, never to a collection; the
  Public role stays read-only, and can never be given `@submissions`.
- The submit endpoint reads no session cookie: it acts as a guest or the token sent, so a
  forged cross-site request has nothing to borrow. The site's own route,
  `POST /forms/{slug}`, is in the `web` group and checks CSRF.
- Answers are checked against the published version of the form with Pannier's own
  validation: kinds, limits, options, required; unknown keys are refused; the body is at
  most 64 KiB.

## Floods and spam

- Rate limits per IP address and form (5 a minute, 30 an hour), per form (300 an hour) and
  per IP address (60 an hour), in the cache store, before any work. **With several
  servers, use a shared cache store** (`CACHE_STORE=database` or `redis`); pannier:doctor
  warns in production about `memory`.
- A honeypot per form, named from its ID. Spam is stored for 30 days, answered like
  success, sends nothing.
- `Forms.Origins` stops browsers on other sites; a script can send any Origin.
- An optional captcha (Turnstile, hCaptcha, reCAPTCHA, or the site's own), checked on the
  server before the answers, with a 5-second timeout per try and one retry. A failed check
  stores nothing. A provider that cannot be reached, or that refuses the site's keys,
  stores the submission as spam ("captcha unavailable") rather than lose it or let it
  through: it sends no email until someone releases it. The secret is read from the
  environment or the code, never stored, never sent to a browser, and the System page
  shows only whether it is set. The provider's script loads only on pages that show a
  form asking for it. Every provider receives the visitor's IP address; reCAPTCHA sends
  visitors' data to Google, which the site's privacy notice must say.

## Mail

- Mail goes from the site's sender only; a form cannot set From.
- Addresses come only from the form's settings (checked when saved) and its email fields
  (checked with `net/mail`). Subjects and names lose line breaks and control characters;
  Laravel Go refuses them again and encodes the subject.
- The body escapes every value (`html/template`); placeholders are replaced once and are
  never templates.
- Jobs carry a row's ID, never an answer. pannier:doctor warns in production when the
  mailer is `log` (which writes answers to the log) and when the queue is `sync` (no retry).
- The confirmation to the sender is the one email to an address a stranger typed, so a
  way to mail a victim. It is off by default; its text is the editor's, values only
  through placeholders put into the text before it is escaped; at most 3 an hour to one
  address (the rate-limit key holds a hash of it) and 100 an hour per form; none for
  spam; pannier:doctor lists forms that send one without a captcha. The site's
  cap on all email (`Config.Mail.MaxPerHour`, ADR 0035) applies too.
- Sensitive answers are never in an email, neither listed nor through a placeholder.
- The email log keeps no body, and its rows go after 30 days and with an erasure.

## Personal data

- Everything sent is personal data: answers, the IP address (truncated to /24 or /48 by
  default, `Forms.IPs`), the browser and the page without its query string.
- It is never versioned, logged or queued. Audit events hold IDs and counts only.
- Retention per form (180 days by default) and 30 days for spam, applied daily by
  `pannier:forms prune`. A form kept "until deleted" is listed by pannier:doctor.
- Reading needs `@submissions` or the form's own subject, which `*` does not cover; every
  list, view and export is recorded.
- The admin shows answers as text and never makes their links clickable; the CSV export
  defuses formulas.
- Backups hold submissions like any table: encrypt them at rest ([backups.md](../backups.md)).
- Sensitive fields are masked in the table (the page never receives the value) and left
  out of exports unless chosen.
- **Find a person** looks an address up only in the forms the reader may read; the
  address travels in a request body, never a URL. Erasing needs delete on each form's
  submissions and a note; it deletes the submissions, their emails and the email log's
  rows in one transaction. `submission.erased` keeps the IDs, counts and note, **never
  the address or a hash of it** (a hash can be reversed by guessing).
- A restore deletes again what was erased, deleted or pruned after the backup was made,
  from the audit events since. Log rows found only by address fall to the log's 30-day
  retention.
