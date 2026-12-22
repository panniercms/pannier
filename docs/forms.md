# Forms

Editors build forms in the admin, such as a contact form; visitors fill them in on the
site, or on a front end elsewhere; editors read what comes in and get an email when it
does ([ADR 0034](adr/0034-forms-and-submissions.md), phase 1).

A form is content: a record of the collection `forms.Collection()` gives (package
`github.com/panniercms/pannier/forms`), with drafts, versions, history and roles like any
other. A submission is not: it is a row in Pannier's own tables, private by default, never
versioned, deleted on a schedule, and every read of it is recorded in the audit log.

## Turning forms on

```go
Collections: []*schema.Collection{Articles, Pages, forms.Collection()},
```

`forms.Collection(forms.Localized)` gives each language its own title, button, messages
and list of fields (see [Languages](#languages)). The collection is called `forms`; that
name is fixed, and no collection may be called `submissions`. Run `pannier:migrate`
afterwards: it creates the `forms` table and Pannier's `pannier_submissions`,
`pannier_submission_emails`, `pannier_submission_mail` and `pannier_submission_files`.

Its labels are developer labels, translated like your own (ADR 0036):
`go run . pannier:translations --lang fr` adds them to `lang/fr.json`.

## Building a form

A form has:

| Field | |
| --- | --- |
| Title | Its name in the admin; a page may show it as a heading. |
| Handle | The slug code asks for (`contact`). |
| Fields | The questions, as blocks, in order. |
| Button label | Empty for "Send" in the visitor's language. |
| After sending | A message in place of the form, or a redirect to a page or an address. |
| Message when closed | Shown while the form is closed. |
| Email notifications | Private. Rules: who is emailed, a subject with placeholders, whether replies go to the sender, whether the answers are included. |
| Status, Closes at | A closed form is still shown, with its message, and takes no submissions. |
| Spam trap | The honeypot, on by default. |
| Keep submissions for | Private. 180 days by default, 30 to 3,650, or empty to keep them until someone deletes them (pannier:doctor lists those forms). |

Each question is a block. Every block has a **name** (the key its answer is stored
under, snake_case, unique in the form), a label, help, required and an error message
that replaces the default one.

| Block (`_type`) | Definition `type` | Extra | Answer |
| --- | --- | --- | --- |
| `form_text` | `text` | placeholder, most characters (200, at most 1,000), autofill | text |
| `form_email` | `email` | placeholder | an email address |
| `form_textarea` | `textarea` | placeholder, most characters (5,000, at most 20,000) | text |
| `form_number` | `number` | smallest, largest, digits after the point (0 to 4) | a whole number, or a decimal as a string |
| `form_select` | `select` | options (value, label), shown as dropdown, radio buttons or checkboxes | one value; with checkboxes, a list of values |
| `form_checkbox` | `checkbox` | ticked to start with | true or false; required means ticked |
| `form_date` | `date` | earliest, latest, not in the past | `2026-03-01` |
| `form_consent` | `consent` | text (rich text) | `{"given": true, "text": "…as shown…", "at": "…"}` |
| `form_file` | `file` | types, largest file (whole MB), most files | the files' IDs, in the order sent ([Files](#files)) |
| `form_message` | `message` | text (rich text) | none: text between questions |

The blocks are called `form_…` because block names are shared by every collection of a
site, and sites often have a `text` block of their own; the definition and the API use
the short names.

Saving checks the form itself: unique names, a name not changed or reused with another
kind once the form has submissions ("Add a new field instead"), unique option values and
at most 200, at most 100 fields, the smallest not above the largest, a consent never
ticked in advance, at most 5 file fields with at least one type, a largest file of at most
`Forms.MaxFileSize` and 1 to 5 files each, a redirect to a page or an address but not both
(and one of them to publish), recipients that are email addresses.

## Showing a form on your site

A page points at a form with a relation, or a block that holds one:

```go
var FormSection = &schema.Block{Name: "form", Fields: []*schema.Field{schema.Relation("form", "forms", schema.Required)}}
```

and its template renders it with the `form` view function and the `pannier::form` view:

```html
{{else if eq ._type "form"}}
  {{with form .form $.Locale}}<h2>{{.Title}}</h2>{{template "pannier::form" .}}{{end}}
```

`form` takes the form's ID (or slug, or an expanded record) and a locale, and returns a
`*forms.Form`, or nothing when the form is not published. Without a locale it renders the
form in the view's language: on a page, the locale of its address
([localisation.md](localisation.md#the-current-language)). From Go,
`pannier.From(r).Forms().Get(r, "contact", "fr")` does the same.

A page can show the same form more than once, such as a newsletter form in the page and
again in its footer. `form` counts the copies of each form in one render: the first keeps
the ids a form alone on a page has (`pannier-form-newsletter`, `pannier-form-newsletter-email`,
…), the second gets `pannier-form-newsletter--2`, `pannier-form-newsletter--2-email`, and so
on (a slug never holds `--`, so these never clash with another form's). Each copy posts its
own `_form` (its `Bag`), so the errors, what the visitor typed and the confirmation go back
to the copy they sent, not to the others; a page renders its forms in the same order after
the redirect, so each copy finds its own. `Forms().Get` from Go returns the first copy;
call the `form` view function in the view for each place the form appears.

`pannier::form` works without JavaScript. It posts to Pannier's web route,
`POST /forms/{slug}` (`Forms.Path` changes `/forms`), in the `web` group, so Laravel Go's
CSRF check runs; the form carries `{{csrfField}}`, its locale, a random idempotency key and
the honeypot. On an error Pannier sends the visitor back to the page, with what they typed:
a list of the errors links to each field, each field has `aria-invalid` and its message in
`aria-describedby`, and the first field with an error gets the focus. On success it
redirects to the confirmation page, or back to the page, where the confirmation replaces
the form and gets the focus. It uses no CSS framework, only class names:

| Class | |
| --- | --- |
| `pannier-form`, `pannier-form-body` | The whole, and the `<form>` |
| `pannier-field`, `pannier-field-<type>`, `pannier-field-invalid` | Each field |
| `pannier-help`, `pannier-error`, `pannier-required`, `pannier-option` | Help, error text, the "(required)" mark, a radio button or checkbox |
| `pannier-form-errors` | The list of errors |
| `pannier-form-submit` | The button |
| `pannier-form-confirmation`, `pannier-form-closed` | What replaces the form |
| `pannier-form-hp` | The honeypot: hide it (it is hidden inline too, where a Content Security Policy allows inline styles) |
| `pannier-captcha` and its parts | The captcha, see [Captcha](#captcha) |
| `pannier-again` | A file field's "Choose the file again." after an error (with `pannier-error`) |
| `pannier-files-status` | The files script's message for the whole form; empty until it has one, so hide it then without taking it out of the accessibility tree |

The Journal starter's `public/themes/base.css` and the reference app's layout style them. To
change the markup, copy the view: `laravel vendor:publish pannier form` (and `field`)
writes `resources/views/vendor/pannier/form.html`.

### What the views receive

`pannier::form` receives a `*forms.Form`: the definition's fields (`ID`, `Slug`, `Title`,
`Locale`, `Status`, `SubmitLabel`, `Honeypot`, `ClosedMessage`, `Confirmation`) and
`Fields` ([]`forms.Control`), `Action`, `Bag` (the error bag: `{{error .Name .Bag}}`),
`Anchor` (its element's id; every other id of the form starts with it), `Instance` (1 for
the first copy of the form on the page, 2 for the second, …), `Key` (the slug, or
`newsletter--2` for a second copy; the `pannier_form_sent` flash holds it), `Idempotency`,
`Closed`, `Captcha` (nil, or the provider, site key and field), and the methods `Text "key"` (a
visitor message, see below), `Button`, `FieldID`, `FieldLabel`, `FirstError`,
`ProblemCount`, `CaptchaID`, `CaptchaScript` and `CaptchaInvisible`, and for a form with a
file field `HasFiles`, `FilesScript`, `MaxUpload` and `FilesTooLarge`. `pannier::field` receives `(dict "Field" f "First" bool)`; a
`forms.Control` has the field's definition (`Type`, `Name`, `Label`, `Help`,
`Required`, `Placeholder`, `MaxLength`, `Options`, `Display`, …), its `ID`, `HelpID`,
`ErrorID` and `Bag`, and `InputType`, `InputMode`, `AutoComplete`, `DateMin`, `DateMax`,
`Limit`, `Describedby`, `IsChoice`, `IsBox`, `IsLong`, `IsText`, `IsMessage`, `Shown`,
`Checked`, `OptionID` and `TextHTML`; a file field also `IsFile`, `AcceptTypes`,
`MaxFiles`, `FileMaxSize`, `FileHelp`, `FileTooLarge`, `FileTooMany` and
`ChosenBefore` (with the `pannier_form_files` flash).

## A front end elsewhere

```
GET  /api/v1/forms/{id-or-slug}/definition?locale=fr
POST /api/v1/forms/{id-or-slug}/submissions?locale=fr
```

Both are public for a published form, whatever the Public role says, and 404 for a form
never published. The definition has everything needed to render the form and nothing
private (no recipients, no retention); it is cached for 60 seconds with an ETag. Post the
answers by field name as JSON, leave the honeypot (the definition's `honeypot`) empty, send
the captcha's token when the definition has a `captcha` ([Captcha](#captcha)), and send an
`Idempotency-Key` header so a double click sends one submission. See
[api.md](api.md#forms) for the answers. `pannier:generate` writes `FormDefinition`,
`FormField`, `SubmissionResult` and `SubmissionErrors` to the TypeScript types; in Go they
are `forms.Definition`, `forms.Form` and `forms.Control`.

## Spam, limits and size

- **Honeypot.** A text input people never see, named after the form's ID, so it differs
  per form and per site. Filling it keeps the submission as spam. It stops simple bots; it
  is not a defence.
- **Spam is answered like success**: the same 201 and confirmation, so a bot learns
  nothing. Spam is stored with its reason, sends no email, dispatches no
  `pannier.Submitted`, and is deleted after 30 days (`Forms.SpamRetention`), so a real
  message caught by mistake can be found and released ("Not spam", which then sends its
  notifications).
- **Rate limits**, from the cache store: per IP address and form 5 a minute and 30 an hour,
  per form 300 an hour, per IP address 60 an hour (`Forms.RateLimits`), as well as the
  API's 120 a minute for guests. A token with `create` on `@submissions` is not limited by
  them. Production needs a cache store every server shares (`database` or `redis`);
  pannier:doctor says so.
- **Size**: 64 KiB per request (`Forms.MaxBody`, a 413 beyond it), each answer at most its
  field's limit, and keys the form does not have are refused with a 422 naming them.
- **Origins**: `Forms.Origins` refuses a browser submission from a site not listed. It
  stops browsers only.
- **Captcha**, when the site has a provider and the form asks for one (below).

## Files

A `file` field takes files a visitor attaches, such as a CV (ADR 0034, phase 4). The
reference app's Job application form, on its Careers page, takes a CV and up to three
samples of work.

- **Types, from the bytes.** A field takes some of PDF, PNG, JPEG, WebP, plain text, DOCX
  and ODT (`accept`, all of them by default), judged from each file's content, never from
  its name or the browser's type. The name's extension must agree: `cv.exe` holding a PDF
  is refused ("Rename it and choose it again"), and a name without one gets the type's.
  SVG, HTML, executables, archives and old Office files are not on the list. DOCX and ODT
  are ZIP archives: Pannier reads their directory only, never unpacking them, and refuses
  one with bytes before or after it, more than 1,000 entries, a path that climbs out, more
  than 100 MiB declared or a suspicious compression ratio, missing parts, or macros
  (`word/vbaProject.bin`, ActiveX, Basic or scripts).
- **Names** are cleaned: the last part only, without control characters or Unicode format
  characters (so `cv\u202Efdp.exe` cannot pass as `cvexe.pdf`). They are kept for the
  download only, never used as a path.
- **Limits**: a field's largest file (5 MiB by default, at most `Forms.MaxFileSize`, 20
  MiB) and number of files (1 by default, at most 5); all files of a submission at most
  `Forms.MaxUpload` (25 MiB); and the bytes of files one form stores in a day,
  `Forms.RateLimits.FileBytesPerFormDay` (1 GiB), past which the field says "This form is
  not taking files just now". The submit routes set each form's limits and check the rate
  limits before the body is read, so a refused or limited visitor never has a byte written;
  a form without a file field takes no file at all.
- **A private disk.** Files go to `Forms.Disk` (`local` by default, Laravel Go's
  `storage/app/private`) at `submissions/<form id>/<file id>`, with no extension. Pannier
  refuses to start with a disk that could be public: the media disk, a `LocalDisk` with
  `Public`, a `CloudDisk` or `S3Disk` with a `URL`, a read-through disk over one of them,
  or one that is not configured. It cannot see an S3 bucket's policy, so pannier:doctor
  asks you to make sure it is private.
- **Written last.** A file is written only after it passed every check, and deleted again
  if the submission fails. A submission the honeypot caught keeps its files' details but
  never writes them; spam from a hook or an unavailable captcha keeps them, as it may be a
  real person.
- **Nothing is opened on the server**: no image decoder or document parser sees a
  stranger's file, and core does not scan for malware. A `BeforeWrite` hook can, with
  `Event.Files` ([Hooks and events](#hooks-and-events)); pannier:doctor lists the forms
  that take files.

Through the API, send `multipart/form-data`: the answers as form values and each file under
its field's name (once, repeated, or as `photos[0]`, `photos[1]`). A JSON body cannot carry
files, so a required file field answers "Choose a file." The definition gives a file
field's `accept`, `accept_types` (ready for an HTML `accept` attribute), `max_size` in
bytes and `max_files`.

A submission read through the API has `files`: each file's ID, field, name, type, size and
SHA-256. Download one, with `read` on the form's submissions, from
`GET /api/v1/submissions/{id}/files/{file}` with a token, or from the admin's
`/admin/submissions/{id}/files/{file}`. It comes as an attachment with the type judged when
it was sent, `X-Content-Type-Options: nosniff`, a sandbox Content-Security-Policy,
`Cache-Control: private, no-store` and `Cross-Origin-Resource-Policy: same-origin`, and each
download is recorded as `submission.file_downloaded` (its ID and size, never its name). It
is always the whole file: a `Range` is ignored, so no part of one is taken without a
record. In Go, `pannier.From(ctx).Forms().OpenFile(ctx,
submissionID, fileID)` opens a stored file for your own code, with no permission check.

**In `pannier::form`** a form with a file field posts `multipart/form-data`. Each file
field is an `<input type="file">` with `accept` (the types and their extensions) and
`multiple` when it takes more than one file, and its help names the types and the size,
such as "PDF, DOCX, at most 5 MB." or "Up to 3 files: PDF, PNG, JPEG, at most 5 MB each.",
in the visitor's language. A browser cannot put a file back in an input, so after a
submit that came back with errors a field that held files says "Choose the file again."
(`Control.ChosenBefore`, from the session's `pannier_form_files`). The form loads
Pannier's files script, `{Forms.Path}/files/v1.js`, like the captcha's: it checks the
number and size of the files chosen, and the form's total, before the form is sent, and
writes the message under the input and in the form's status line
(`.pannier-files-status`), so a visitor with a 30 MB file learns it before the upload.
The form works without it; the server checks the same limits, and the types, again. A
form in another language than the site's default posts to `{Forms.Path}/{slug}?locale=…`,
so even the message about files too large in all, given before the body is read, is in
the visitor's language.

**In the admin**, a submission's pane lists each file under its question, with its type,
size and **Download**, under a warning that the files come from people outside your
organisation. Nothing of a file is shown in the admin: no preview, no thumbnail. The
table's column gives the file's name, or "3 files"; a sensitive file field gives only how
many. The CSV export gives each file's name and size (a name that starts with `=` is
defused like any answer), the JSON export each file's metadata, and both leave a
sensitive file field out unless chosen. **Find a person** lists each submission's files
with their downloads, its export holds their metadata, and erasing says the files go too
(copies someone already downloaded cannot be reached from Pannier). The text search does
not search file names.

**Emails and webhooks** carry a file field as its files' names and sizes, where answers
are allowed: a notification's answers ("cv.pdf (120 KB)", escaped) with its link to the
submission, and `submission.created`'s `values` as a list of `{id, name, type, size,
sha256}`. Never the file itself, or a link to it: a receiver that needs the bytes
downloads them from the REST API with a token. A sensitive file field is in neither.

Files go with their submission, after the commit: by hand, with the form, by retention or
as spam, by an erasure, and when deletions are re-applied after a restore. The deletion
events count them (`files`). If a delete fails, or a crash leaves a file with no
submission, `pannier:forms prune` (daily at 03:30) removes files no submission names once
they are a day old, and logs how many. It looks only at paths of the form
`submissions/<form id>/<file id>`, so your application's own files on that disk are safe.
**Give each site and each environment its own disk or bucket:** staging that shares
production's would find files its database does not name, and remove them.

### Scanning files with ClamAV

Core does not scan files: a scanner is a daemon with its own updates and outages, which
belong to your site. A `BeforeWrite` hook on `access.Submissions` reads each file of
`Event.Files` before it reaches the forms disk. This one sends it to
[ClamAV](https://www.clamav.net)'s `clamd` with its `INSTREAM` command; the reference app
runs the same code (`app/content/clamav.go`), and its tests run it against a fake `clamd`
that finds the EICAR test file, so the recipe is checked on every change.

```go
var ClamAVHook = pannier.Hook{
	Name: "virus scan", Collection: access.Submissions, Ops: []version.Op{version.Created},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		address := os.Getenv("CLAMD_ADDRESS") // unix:/run/clamav/clamd.ctl or tcp:127.0.0.1:3310
		if address == "" {
			return nil
		}
		// For all the files together: a form may take up to 25.
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for _, f := range e.Files {
			found, err := scanFile(ctx, address, f) // INSTREAM
			if err != nil {
				return store.MarkSpam("scanner unavailable")
			}
			if found {
				locale := cmp.Or(e.Form.Locale, "en")
				return store.Invalid(f.Field, forms.DefaultMessages.Text([]string{locale, "en"}, forms.MsgFileRefused))
			}
		}
		return nil
	},
}
```

`scanFile` dials the address, writes `zINSTREAM\0`, then the file from `f.Open()` in
chunks, each after its length as four big-endian bytes, then four zero bytes, and reads
the answer: `stream: OK` or `stream: <name> FOUND` (the whole function is in the
reference app). Add the hook to `Config.Hooks`. Then:

- **An infected file** is refused on its field with "This file cannot be accepted…", in
  the visitor's language (`Event.Form.Locale`); nothing is stored.
- **When clamd cannot answer** for all of a submission's files in 10 seconds, or cannot be
  reached, the submission is kept
  as spam with the reason "scanner unavailable": it sends no email, its files wait on the
  private disk, and an editor sees why. The hook runs inside the submission's
  transaction, so on SQLite it holds the write lock while it waits: keep the timeout
  short.
- Set clamd's `StreamMaxLength` to at least `Forms.MaxFileSize` (20 MiB by default); a
  larger file is an error, so a spam submission, not a pass.
- On a Unix socket, the user Pannier runs as must be able to write to it (in Docker,
  mount the socket's directory and run clamd as the same user, or use TCP on a private
  network).
- Test it with the [EICAR test file](https://www.eicar.org/download-anti-malware-testfile/)
  saved inside a PDF: the form must refuse it.

A scan after the submission, with files held until they pass, is [ideas #43](ideas.md).

## Captcha

Off by default. A site chooses one provider in code; each form then asks for it with its
**Captcha** box (in the editor's sidebar, shown only when the site has a provider).
Cloudflare Turnstile is the one we recommend; hCaptcha and Google reCAPTCHA (version 2, or
version 3 with a score) are built in, and any other provider implements `forms.CaptchaProvider`.

```go
Forms: forms.Config{
	// Keys from TURNSTILE_SITE_KEY and TURNSTILE_SECRET.
	Captcha: forms.Turnstile{},
	// or forms.HCaptcha{}           HCAPTCHA_SITE_KEY, HCAPTCHA_SECRET
	// or forms.ReCAPTCHA{}          RECAPTCHA_SITE_KEY, RECAPTCHA_SECRET: version 2
	// or forms.ReCAPTCHA{MinScore: 0.5}   version 3 (or RECAPTCHA_MIN_SCORE)
	// or forms.Turnstile{SiteKey: …, Secret: …} to set the keys in code
},
```

A built-in provider's empty site key and secret are read from the environment. With no
keys there is no captcha: forms take submissions without one, and `pannier:doctor` says
why. The secret stays in the environment or the code: it is never stored, never sent to a
browser, and the System page shows only whether it is set. The System page's **Forms**
card names the provider, its site key and the Content Security Policy sources it needs.

**What a visitor sees.** `pannier::form` draws the captcha before the send button, as a group
labelled "Check that you are not a robot", with the provider's widget inside. The widget
needs JavaScript; without it, the form says so. Pannier's own small script,
`/forms/captcha/v1.js` (under `Forms.Path`), loads the provider's script once per page and
only while a form that asks for a captcha is shown: not on pages without one, not in place
of a confirmation, not for a closed form. Each copy of a form on a page gets its own
widget. If the provider's script cannot load, the form says so in its status line
("The check that you are not a robot did not load…") instead of leaving an empty space.

**What the server does.** Before it checks the answers, the submit handler sends the
widget's token and the visitor's IP address to the provider (Laravel Go's HTTP client,
5 seconds per try, one more try after a refused connection, a 5xx or a 429, 8 seconds in
all; Turnstile's tries share an idempotency key).

| Outcome | Answer |
| --- | --- |
| No token | 422 on `_captcha`: "Please confirm you are not a robot.", with the answers' own errors; the provider is not asked |
| The provider refuses the token (or a v3 score is under `MinScore`) | 422 on `_captcha`: "We could not confirm you are not a robot. Please try the check again." Nothing is stored |
| The provider cannot be reached, or says the site's keys are wrong | Stored as spam with the reason "captcha unavailable", answered like success, and logged as a warning, so the message is not lost: release it from spam |

A submission the honeypot caught is spam already; the provider is not asked. A token with
`create` on `@submissions` (imports, tests) passes no captcha. On the site's own route, a
captcha error goes back to the page like any other, linked from the list of errors and
with the focus on the captcha when it is the first. A token is good once: a front end
draws the widget again after any error.

**A front end elsewhere** reads `captcha` in the definition, `{"provider": "turnstile",
"site_key": "0x4AAAA…", "field": "cf-turnstile-response"}`, draws the provider's widget
with the site key, and sends its token under `field` with the answers. `provider` is
`turnstile`, `hcaptcha`, `recaptcha`, `recaptcha-v3`, or the name of the site's own.

**Content Security Policy.** A site with one allows Pannier's script (`'self'`) and the
provider's sources on its pages with forms:

| Provider | Sources |
| --- | --- |
| Turnstile | `script-src https://challenges.cloudflare.com`, `frame-src https://challenges.cloudflare.com` |
| hCaptcha | `https://hcaptcha.com https://*.hcaptcha.com` in `script-src`, `frame-src`, `style-src` and `connect-src` |
| reCAPTCHA | `script-src https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/`, `frame-src https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/` |

These are the sources each provider documents; check its page when you write the policy.

**Privacy.** Every provider receives the visitor's IP address and what its script collects
in the browser. **reCAPTCHA sends visitors' data to Google**: a site that uses it names it in
its privacy notice. Turnstile and hCaptcha say they collect less, but they are third parties
all the same; name the one you use.

**Your own provider.** Implement `forms.CaptchaProvider` (`Provider`, `PublicKey`, `Field`,
`Verify(ctx, token, ip) (bool, error)`; an error means "could not check", which keeps the
submission as spam). Pannier's script draws only the built-in widgets, so copy the
`pannier::captcha` view to `resources/views/vendor/pannier/captcha.html` and draw yours
there, inside the form, so its token is posted under `Field`. `pannier::captcha` receives
`(dict "Form" f "First" bool)`; `Form` has `Captcha` (provider, site key, field),
`CaptchaID`, `CaptchaScript` and `CaptchaInvisible`.

| Class | |
| --- | --- |
| `pannier-captcha` | The captcha's group; `pannier-field-invalid` when it has an error |
| `pannier-captcha-label`, `pannier-captcha-widget`, `pannier-captcha-status` | Its label, the provider's widget, and the line that says when the widget did not load |

## Reading submissions

A form's editor has a **Submissions** tab beside it, and its details say "42 submissions,
3 new". The table shows the first three fields, the status, the date and the language,
with filters kept in the address (status, dates, a choice's answer, text in any answer),
the rows chosen marked as read, done, spam or not spam, or deleted, and **Export** of what
the filters show as CSV (UTF-8 with a byte-order mark; a cell that starts with `=`, `+`,
`-`, `@`, a tab or a carriage return gets a `'` in front, so it cannot run as a formula) or
JSON. A submission opens in a pane: each answer under the label it was asked with (the
version of the form it answered, so renaming a label later changes nothing), answers to
fields since removed under "No longer on the form", the consent record, its details, and
each email with **Send again**. Values are shown as text; links are never made clickable.
Home lists forms with new submissions and notifications that could not be sent, with a
link to the **Submissions** tool: every form whose submissions you may read, with its
new, total and spam counts, and Find a person (below).

A field marked **Sensitive** (a box on every question), such as a health question or an
ID number, is masked in the table (the page never receives its value), left out of CSV
and JSON exports unless you choose **Export … with sensitive answers**, never put in an
email (neither in the answers nor through a placeholder), and shown only when the
submission is opened. The REST API's lists and reads return it to a token that may read
the form's submissions.

### Who may

Submissions have their own subject, `@submissions`, beside `@media` and `@audit`, with
read, create (submitting through the API without the limits), update (status) and delete.
`@submissions/<form id>` covers one form, so "HR reads applications, sales reads the
contact form" is two roles with one grant each; the Roles editor lists "All forms" and
then each form under Submissions. Neither is covered by `*` ("Every collection"):
personal data is granted on purpose. Full-access roles have it; the Public role never can.
Editing forms is the `forms` collection's own permissions.

Deleting a form that has submissions is refused with their count; the admin offers
"Delete the form and its 42 submissions" to someone who may delete them too. Deleting the
form takes its subject out of every role, as a versioned role change.

## Email notifications

Each rule of a form's notifications is one email per submission, to its addresses, from
the site's sender ([mail.md](mail.md)): the subject (default "New submission: {form}";
`{form}`, `{site}`, `{date}` and `{field_name}` are replaced once, never as templates),
Reply-To the form's first email field unless the rule says not, and the answers unless the
rule leaves them out. A recipient who is a Pannier user gets it in their admin language.

The submit writes a row per rule in `pannier_submission_mail` and queues a
`pannier.SendSubmissionMail` job with the row's ID only, which waits for the commit. The
job loads the submission when it runs, so a submission deleted meanwhile sends nothing,
and the jobs table never holds an answer. It tries five times over about 2.5 hours; when
the last fails (or the one attempt on the `sync` queue) the row is marked failed and the
people who may change the mail settings get a `mail.failed` notification. The submission's
pane shows each email's state, with Send again, recorded as `submission.mail_resent`
(Send again from the Mail tool's log is `mail.resent` instead).

The view is `pannier::mails.submission` (a `forms.SubmissionEmail`); every value is
escaped by `html/template`, and subjects lose line breaks and control characters.

### A confirmation to the sender

On the **Notifications** tab, **Email the sender a confirmation** (off by default) sends
one email to the address in the form's email field (the field named in **Email field**,
or the first). It is the one email a form sends to an address a stranger typed, so:

- the subject and message are the editor's; values appear only through placeholders
  (`{name}`, `{form}`, `{site}`, `{date}`), put into the message's text before it is
  rendered, so they are escaped; links in the message are never changed;
- the answers are added below the message only with **Include the answers** (off by
  default), sensitive ones never;
- at most 3 an hour go to one address and 100 an hour from one form
  (`Forms.RateLimits.ConfirmationsPerAddressHour` and `ConfirmationsPerFormHour`); one
  over a limit is kept as **Not sent: limit** in the submission's emails, and the
  cache key holds a hash of the address, not the address;
- none goes for spam, and releasing a submission from spam sends the notifications only;
- it is in the sender's language (the form's text in that locale, Pannier's own sentences
  in the admin language closest to it), through `pannier::mails.confirmation` (a
  `forms.ConfirmationEmail`).

`pannier:doctor` lists the forms that send confirmations without a captcha: with no
provider, every one of them; with one, those whose Captcha box is not ticked. It also lists
forms that ask for a captcha the site does not have.

## Hooks and events

```go
pannier.Hook{
	Name: "crm", Collection: access.Submissions, Ops: []version.Op{version.Created},
	BeforeWrite: func(ctx context.Context, e *store.Event) error {
		if e.Form.Slug == "contact" && looksLikeSpam(e.Values) {
			return store.MarkSpam("keyword list") // stored as spam, answered as success
		}
		return nil
	},
}
```

`Event.Collection` is the form compiled to a collection named `@submissions`,
`Event.Form` its ID, slug and version (and, for a create, the visitor's `Locale`, for a
message in their language), `Event.Values` the answers. `BeforeWrite` may change
them (checked again), refuse with `store.Invalid(field, message)` (a 422 on that field, as
written) or return `store.MarkSpam`. `Event.Files` are the files sent, for `BeforeWrite`
and `BeforeCommit` of a create: each one's field, cleaned name, type, extension, size,
SHA-256 and `Open` on its temporary file, so a hook can scan it or compare its hash; it is
nil in `AfterWrite`, where `Forms().OpenFile` reads a stored file. A scan in `BeforeWrite`
runs inside the transaction: on SQLite it holds the write lock, so give the scanner a short
timeout and `MarkSpam` when it cannot answer, as [the ClamAV recipe](#scanning-files-with-clamav) does. `Event.Submission` is set for `BeforeCommit` and
`AfterWrite`. An editor's change of status runs the `AfterWrite` hooks with
`version.Updated`, `Event.Submission` after the change and `Event.Previous["status"]`
before it. Deletes (by a person, with the form, by retention, by an erasure) run them with
`version.Deleted`, `Event.Submission` as it was without its answers, and `Event.Reason`
(`manual`, `form deleted`, `retention`, `erasure`). `pannier.Submitted{Form,
Submission}` is dispatched after the commit, never for spam: listen with
`laravel.ListenQueued` to push a lead to a CRM.

### Webhooks

A site without Go code sends submissions to a CRM with a [webhook](webhooks.md#submissions):
`submission.created` when a visitor sends a form (or an editor takes one out of spam),
`submission.updated` when an editor changes its status, `submission.deleted` with the
reason. The webhook's role must read the form's submissions, so Public never gets them.
The answers come only with **Include submitted values**, only to an `https://` URL, and
never the answers marked sensitive; a delivered body with answers is dropped from the
delivery log. Spam sends nothing.

## Privacy

Everything a visitor sends is treated as personal data: the answers, the IP address
(truncated by default: IPv4 to /24, IPv6 to /48, `Forms.IPs`), the browser and the page
(without its query string). It lives only in the submission's tables, never in versions,
the jobs table or the application log; audit events carry IDs and counts, never values.
Each submission has `delete_after`, from its form's retention; `pannier:forms prune`, which
the scheduler runs daily at 03:30, deletes those past it and spam past 30 days, and records
`submission.pruned`. Publishing a form with a new retention sets it again for its
submissions.

### Find a person

In the **Submissions** tool, **Find a person** takes an email address and lists, in the
forms you may read:

- the submissions with that address in an email field (an exact match, case apart,
  through `pannier_submission_emails`), chosen to start with;
- apart, the submissions with the address anywhere else in their answers, which may be
  someone else's (a message that mentions it), chosen one by one; at most 100 are
  listed;
- for someone who may read the Mail tool, how many rows of the email log name it.

**Export** downloads the chosen submissions as JSON, with their forms and the email log's
rows, for a subject access request (`submission.exported`). **Erase…** asks why (a ticket
number, "request by email of 2026-12-09") and deletes the chosen submissions, their
emails waiting to be sent, and the email log's rows of those emails and of the address,
in one transaction, with the webhooks' messages about them that are still waiting; it
needs delete on each form's submissions (and on `@mail` for the log's rows found by
address). The audit log records `submission.erased` with who, when,
the note, the IDs and the counts per form, never the address or a hash of it. Emails
already sent and webhooks already delivered cannot be taken back; the screen says so.

The address goes in the request's body, never in a URL. On the command line:

```sh
pannier:forms find   --email ada@example.com
pannier:forms export --email ada@example.com > ada.json
pannier:forms erase  --email ada@example.com --note "request of 2026-12-09"
```

The commands act on the exact matches only; choose text matches in the admin.

### After a restore

A backup made before an erasure still holds the data. `pannier:restore` reads the
`submission.erased`, `submission.deleted` and `submission.pruned` events recorded after
the backup was made, deletes those submissions again with their emails and email log
rows, and says how many (`reapplied_deletions` in `backup.restored`). Log rows found only
by address cannot be found again, since the audit log keeps no address; the log's
30-day retention deletes them.

### IP addresses

`Forms.IPs` is `audit.IPTruncated` (the default), `audit.IPFull` or `audit.IPOff`.

## Languages

With `forms.Localized`, the title, button, messages, redirect address and the list
of fields have a value per language. The list is localized as a whole, so publishing checks
that every language that has its own list asks the same questions: the same names, types,
rules and option values, in the same order ("The Français fields must match the English
ones: privacy is missing."). Only labels, help, placeholders, error messages, option labels
and rich text differ. A language without its own list uses the default's.

The messages visitors see ("This field is required.", "Too many submissions. Try again in
5 minutes.") are not the admin's: `forms.DefaultMessages` has them in every language the
admin has (English, German, French, Italian, Spanish, Polish, Romanian, Dutch, Russian,
Ukrainian, Greek, Portuguese, Hungarian and Czech), polite where the language has a polite
form. Pannier follows the locale's fallbacks (`de-AT`, then `de`), then English. European
Portuguese is under `pt`, so `pt-PT` and `pt-BR` both find it. A message that depends on a
number has a form for each plural category of its language (`.one`, `.few`, `.many`,
`.other`, as `Intl.PluralRules` names them), picked with `i18n.PluralRule`; a form a
language lacks falls back to `.other`, then to the key alone. `Forms.Messages` adds or
overrides a language:

```go
Forms: forms.Config{Messages: forms.Messages{"de": {forms.MsgRequired: "Dieses Feld ist erforderlich."}}},
```

## Conditional questions

Showing a question only when another has an answer is not in phase 1: ADR 0034 leaves it
for later, with ADR 0041's rules (`schema/rules.go` and the admin's `rules.ts`) on a
field's `show_when`.
