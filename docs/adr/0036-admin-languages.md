# 36. Admin languages

Status: Accepted, 2026-12-09, with every recommendation (see "Owner's decision" at the end). Section 6's
review rule is replaced by the note of 2026-12-15: the AI translations are final. Builds on the translation-ready admin
([docs/translating.md](../translating.md), [ideas #14](../ideas.md)), the embedded admin
([ADR 0011](0011-embedded-admin.md)), the admin's identity ([ADR 0022](0022-admin-identity.md)),
the name in one place ([ADR 0013](0013-name-in-one-place.md)), users and roles
([ADR 0010](0010-auth-and-roles.md), [ADR 0015](0015-roles-are-data.md)), content localisation
([ADR 0029](0029-content-localisation.md)) and the audit log
([ADR 0031](0031-releases-reviews-and-audit.md)). Relates to forms
([ADR 0034](0034-forms-and-submissions.md)) and mail ([ADR 0035](0035-mail-settings-and-delivery.md)),
which send text to people. Takes up the "future work" in docs/translating.md: "Choosing the
language … will get an ADR before it is built".

## Context

The owner wants the admin in 14 languages: English, German, French, Italian, Spanish, Polish,
Romanian, Dutch, Russian, Ukrainian, Greek, Portuguese, Hungarian and Czech. Catalogues for the
13 that are not English are being drafted by machine, one `admin/src/locales/<tag>.ts` each;
Russian, Ukrainian, Italian, Spanish and Portuguese are committed, the others are coming.
Nothing switches them on. This record decides how a person chooses the language, how the
catalogues reach the browser, and how the text that comes from Go ends up in the same language.

This is the **interface language**: the words of buttons, menus, messages and Pannier's own
labels. It is not the **content locale** of ADR 0029, the language a record is written in. A
Greek editor may edit English content with a Greek interface. Section 8 says how the two meet.

### What exists today

Found in the code on 2026-12-09:

- **`t()` and one English catalogue.** `admin/src/lib/i18n.ts` has `t`, `template`,
  `setLocale(locale, catalogue)`, `locale()` and `formatNumber`. Nothing calls `setLocale`.
  `admin/src/locales/en.ts` has 906 messages; plural messages are objects keyed by
  `Intl.PluralRules` categories. `Catalogue` is `Partial<…>`, so a missing key falls back to
  English at run time.
- **Checks.** `npm run i18n:check` (`admin/scripts/check-i18n.mjs`) fails on literal text in
  JSX. `src/locales/catalogues.test.ts` finds every `<tag>.ts` with `import.meta.glob` and fails
  on a key English lacks, a changed placeholder or tag, or a missing plural form. Since
  2026-12-09 it does not fail on an untranslated key: that key falls back to English, and
  `npm run i18n:missing` (`admin/scripts/i18n-missing.mjs`) lists the untranslated keys per
  language, without ever failing.
- **The drafts** each open with a comment that says they were machine-drafted and need review,
  and record the form of address and quotation marks chosen: informal "tú" and "tu" for
  Spanish and Italian, polite «вы» and «ви» for Russian and Ukrainian, impersonal or formal
  for European Portuguese, following WordPress and Shopify where they agree.
- **Formats.** Dates, relative times and numbers already go through `Intl` with `locale()`
  (`lib/format.ts`, `RecordTable.tsx`, `DetailsRail.tsx`, `Activity.tsx`, `charts.tsx`). The
  time zone is the browser's (`Intl.DateTimeFormat().resolvedOptions().timeZone`). Date inputs
  are native `<input type="date">` and `datetime-local`. The admin sorts nothing itself: lists
  are sorted by the database.
- **One bundle.** `vite.config.ts` builds `dist/app.js` and `dist/app.css` with fixed names and
  `codeSplitting: false`. `app.js` is 1,112,599 bytes, 330,408 gzipped. Pannier serves `dist/`
  at `/vendor/pannier/` through `app.Assets`, and the root view adds `?id=<hash>`.
- **The root view** (`internal/adminui/views/admin.html`) says `<html lang="en">`. It already
  runs a small script before the page draws, to apply the saved theme without a flash.
- **The theme** is a browser setting in `localStorage` (`pannier.theme`), not on the user.
- **Users** are rows of `pannier_users` (`internal/accounts`): name, email, role, password.
  Updates go through `accounts.UpdateUser` with `version.Append`.
- **Text from Go, all English.** Counted roughly on 2026-12-09, about 150 messages reach an
  editor:
  - 31 flash messages in `internal/adminui` ("Article saved.", "Scheduled.", "Token “CI”
    was revoked. It stops working at once.");
  - 6 `web.Abortf` pages ("This setup link has expired or was already used.");
  - about 40 validation messages built in `schema/validate.go` by `problem.message` from a rule
    name and an extra value ("The Title field must not be longer than 70 characters.");
  - 9 `store.ConflictError` messages ("This file is still used by 3 records in Articles.
    Change or delete those first.");
  - 11 `access.Decision.Reason` sentences ("The Editor role may not delete Articles.");
  - checks in `internal/accounts` (role and user forms), and Laravel Go's own rule messages
    on Pannier's forms (sign-in, setup, account, users, roles, tokens).
- **Text that is already translatable.** The activity page renders audit and version entries
  from event names and codes (`record.published`, `auth.sign_in_failed`) with `activity.*`
  messages. The SEO fields Pannier adds carry `builtin: true`, and `admin/src/lib/seo.ts`
  replaces their English labels with `seo.field.*` messages.
- **Labels a developer writes** in Go: `Collection.Label` and `Singular`, `Field.Label`,
  `Help` and `Section`, block labels, and select options (values only). ADR 0029 left them in
  one language: "translating them belongs with the interface language picker".
- **Content locales** carry a `Label` "shown as written", and ADR 0029 recommends endonyms
  ("Deutsch"). The 2026-12-09 note of ADR 0029 says the interface language does not choose the
  content locale yet.
- **`golang.org/x/text` v0.44.0** is already a direct dependency (`schema/locale.go`,
  `seo.go`). Its `language` package parses and matches `Accept-Language`. Its
  `feature/plural` tables are from CLDR 32 (2017), older than the browsers' rules.

### What Laravel Go v0.3.0 gives

Read in `$(go list -m -f '{{.Dir}}' go.laravel.com)/docs` on 2026-12-09:

- **No translation layer.** No translator, no language files, no `Accept-Language` helper.
  The session docs use `r.Session().Put("locale", "fr")` only as an example of a value.
- **Validation messages are English.** "Every built-in rule has an English message with the
  field's name filled in". `rule.X.Message("…")` replaces a rule's message and `Label("…")`
  the field's name, with placeholders such as `:attribute` and `:max`. `validation.Errors` is
  a list of fields with message strings; the rule name is not kept.
- **Inertia's root view** can receive values that are not props with `inertia.ViewData`, read
  as `.Data` on a full page load only.
- **Package assets** get a content hash in their URL (`view.VendorAsset`), so a file served
  from `/vendor/pannier/` can be cached until it changes.
- ADR 0035 notes that Laravel Go takes no issues, so Pannier cannot wait for a translation
  layer upstream.

### What others do (read 2026-12-09, ideas only)

- **Payload** ([i18n docs](https://payloadcms.com/docs/configuration/i18n)). The language is
  "automatically detected based on the request", including `accept-language`; a user can
  change it in their account settings or preferences; `fallbackLanguage` (default `en`) is
  used for an unsupported language. `supportedLanguages` lists the catalogues to bundle, and
  the docs advise listing only what you need to keep the bundle small. Collection and field
  labels may be objects keyed by language (`label: { en, es }`). `i18n.translations` adds or
  overrides keys; the server has `req.t()`. Arabic, Persian and Hebrew switch the admin to
  right-to-left, following the interface language, not the content locale.
- **Sanity** ([Localizing Studio UI](https://www.sanity.io/docs/studio/localizing-studio-ui)).
  One plugin per language (`@sanity/locale-de-de`), added to `plugins`; strings overridden with
  `defineLocaleResourceBundle`. "Sanity will only translate the core UI of the Studio": schema
  titles stay as written. The page does not say how a person picks among several installed
  languages; from memory, the user menu offers them and the browser's language is the
  default.
- **Strapi** ([locales and translations](https://docs.strapi.io/cms/admin-panel-customization/locales-translations)).
  `config.locales` in `src/admin/app` lists the languages; English "cannot be removed from the
  build" and is the default on first visit; `config.translations` overrides keys; changes
  apply when the admin is rebuilt. From memory: each user picks an "Interface language" on their
  profile, kept in the browser rather than on the user.
- **Directus** ([translations guide](https://directus.com/docs/guides/content/translations)).
  A project default language and a personal language per user. "Translation strings" are
  key-value pairs per language, used in labels, notes, placeholders and dropdown options by
  typing `$t:key`. The page does not say which of the two languages wins; from memory, the
  user's.
- **Umbraco** ([language files](https://docs.umbraco.com/umbraco-cms/extending/language-files),
  [document type localization](https://docs.umbraco.com/umbraco-cms/model-your-content/content-types-and-structure/data/defining-content/document-type-localization)).
  "The Umbraco backoffice is localized to match the user's configured UI Culture." Language
  files can override core text. Document type and property names are translated with keys:
  `#contentTypes_article`, `#properties_title`, `{#properties_title_desc}` for descriptions.
- **WordPress** ([user admin languages, 4.7](https://make.wordpress.org/core/2016/11/07/user-admin-languages-and-locale-switching-in-4-7/)).
  A Language setting on each user's profile, stored as user meta; empty means the site's
  language. The admin uses the user's; the public site uses the site's. `switch_to_locale()`
  sends an email "in the recipient's language". Only languages installed on the site are
  offered. From memory: translations come as language packs from translate.wordpress.org,
  released once a translation passes a completeness threshold, and the toolbar on the public
  site stays in the site's language.

What they agree on: a language per user, the browser's as the starting guess, English as the
fallback, and overrides of single strings. Where they differ: model labels (Payload and
Directus translate them, Umbraco with keys, Sanity not at all) and whether every language ships
in the bundle (Payload and Strapi make the developer choose, to keep it small).

## Decision

Pannier ships all 14 languages in the binary and loads only the one in use. The choice is a
preference on the user, guessed from the browser until it is set. The text Go produces is
translated in Go, at the edge, from the same catalogues the browser uses. Labels a developer
writes can be translated in files next to the application. Five phases; phase 1 is the picker,
the loading and every string the admin writes itself.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | The language registry, catalogues built to JSON and loaded on demand, the user's preference and the Account picker, `Accept-Language`, `AdminLanguage` and `AdminLanguages`, the sign-in and setup pickers, `<html lang>`, `lang` on content inputs, the format locale, the rename of `pt` to `pt-PT` | M, about 1 week |
| 2 | Text from Go: message keys in `schema`, `store`, `access` and `internal/accounts`, a Go translator in `internal/adminui` reading the built catalogues, flashes, refusals, validation and error pages, drafted translations of the new keys | M, about 2 weeks |
| 3 | Labels a developer writes: translation files, `pannier:translations`, `pannier:doctor` coverage, `pannier.Language(ctx)` for hooks, option labels for selects | M, about 1 week |
| 4 | Right-to-left readiness: logical CSS properties, the check, `dir` from the registry, mirrored icons | S, 2–3 days |
| 5 | Review of each language by a fluent speaker, over time | Ongoing, not code |

Costs follow `docs/ideas.md` and include tests, docs and the reference app.

### 1. Choosing the language

**A preference on the user.** `pannier_users` gets a nullable `language varchar(35)` column, a
BCP 47 tag from the registry (section 2). `NULL` means "Automatic". It is written through
`accounts.UpdateUser`, so a change appends a version like any other change to the user (the
snapshot gains `language`; `changed` is `["language"]`). No current password is needed.

Why on the user and not in `localStorage` like the theme: the server needs it. It writes
`<html lang>` and preloads the catalogue before the page draws (section 3), translates the text
Go produces (section 4), and will send email in it (ADR 0035). It also follows the person to
another device. The theme needs none of that.

**The order Pannier tries, first that gives an available language:**

1. The signed-in user's `language`.
2. On pages for guests (sign-in, setup), the `pannier_language` cookie, set by the picker on
   those pages.
3. The browser's `Accept-Language`, matched against the available languages with
   `language.NewMatcher` from `golang.org/x/text` (already a dependency). A match of
   confidence `No` is no match. `pt-BR` matches `pt-PT`, `de-AT` matches `de`.
4. `Config.AdminLanguage`, the site's default.
5. English.

"Available" means listed in `Config.AdminLanguages`, or every language in the registry when it
is empty. English is always available: it is the fallback for every key.

```go
pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	AdminLanguage:  "el",                   // when the browser gives no available language
	AdminLanguages: []string{"el", "en"},   // offer only these; empty offers all 14
})
```

The browser comes before the site default because it is the better guess at what this person
reads. A site that wants every editor in one language lists only that language and English in
`AdminLanguages`. `pannier:doctor` checks that each tag is in the registry.

**Where the picker lives.**

- **Account**, a "Language" card: a select with "Automatic (currently Ελληνικά)" and the
  available languages, each in its own name (section 2). Saving reloads the page (section 3).
  The command palette gets "Change language", which opens this card.
- **The sign-in page**, a small select at the foot of the card, in the languages' own names. It
  sets the `pannier_language` cookie (one year, `SameSite=Lax`, not secret) and reloads. A
  person who picks a language there and has no preference yet gets it saved as their
  preference when they sign in: it was an explicit choice.
- **The setup page** (the first administrator), the same select. The choice is saved on the new
  account.
- **Users** (create and edit), a "Language" select for administrators, default "Automatic", so
  an invitation or password-reset email can be in the person's language before they ever sign
  in (question 11).

The shell's user menu does not get a language switch. A language is chosen once, unlike the
theme, and a second place would be one more thing to keep in step.

**Email and other text sent outside a request** uses the recipient's `language`, then
`AdminLanguage`, then English. `Accept-Language` is not used: a queued job has no browser. This
applies to the email ADR 0035 adds and to ADR 0034's notifications to editors who are Pannier
users (question 10). The setup link printed by `pannier serve` is console output and stays
English.

### 2. The language registry

One file lists the languages: `admin/src/locales/languages.ts`.

```ts
export const languages = [
    { tag: 'en', name: 'English', dir: 'ltr', status: 'reviewed' },
    { tag: 'de', name: 'Deutsch', dir: 'ltr', status: 'draft', source: 'machine' },
    { tag: 'el', name: 'Ελληνικά', dir: 'ltr', status: 'reviewed', reviewedBy: 'github-handle', reviewedAt: '2027-01-15' },
    // fr Français, it Italiano, es Español, pl Polski, ro Română, nl Nederlands,
    // ru Русский, uk Українська, pt-PT Português, hu Magyar, cs Čeština
] as const satisfies readonly Language[];
```

- `name` is the endonym, written by hand. `Intl.DisplayNames` gives "español" in lower case and
  varies by browser; a picker needs a fixed, capitalised name.
- `dir` is `ltr` for all 14. It exists so section 7 needs no new field.
- `status` is `draft` or `reviewed` (section 6). `source: 'machine'` says how a draft was made.
- The build writes `dist/locales/index.json` from it, so Go reads the same list.
- Tags follow BCP 47 in canonical form, as content locales do. The Portuguese draft is
  European Portuguese but is named `pt.ts`, and `Intl` treats a bare `pt` as Brazilian
  (`pt` maximizes to `pt-Latn-BR`; dates come out as "9 de dez. de 2026" rather than
  "09/12/2026"). Phase 1 renames it `pt-PT.ts` (question 6).

### 3. Loading

**Only the language in use is downloaded.** Measured on 2026-12-09, each catalogue written as
JSON:

| Catalogue | Bytes | Gzipped |
| --- | --- | --- |
| en (906 messages) | 45,694 | 12,801 |
| es, it, pt | 51,747–52,295 | 14,084–14,180 |
| ru, uk | 73,829–74,541 | 16,897–16,997 |

Latin-script languages are about 13% longer than English; Cyrillic (and Greek, not yet drafted)
uses two bytes a letter, about 1.6 times English before compression and 1.3 times after. All 13
other catalogues together would be about 0.8 MB raw and 190 KB gzipped (extrapolated), adding
over half to every admin load (`app.js` is 1.1 MB, 330 KB gzipped) for languages nobody on the
site uses. One catalogue on demand is 14–17 KB gzipped.

**How.**

- English stays in `app.js`: it is the fallback for every key and the language with no fetch.
- A small Vite plugin in `admin/` (no new dependency) emits every other catalogue as
  `dist/locales/<tag>.json`, and `index.json` from the registry. `codeSplitting: false` stays:
  JSON is fetched, not imported, so the single-bundle build of ADR 0011 does not change.
- The root view gets the language through `inertia.ViewData`, writes `<html lang="el"
  dir="ltr">`, and adds `<link rel="preload" as="fetch" crossorigin
  href="/vendor/pannier/locales/el.json?id=<hash>">`. The browser fetches the catalogue while it
  fetches `app.js`, so it adds no round trip in practice.
- `app.tsx` reads `document.documentElement.lang`, awaits the catalogue (the preloaded
  response), calls `setLocale`, and only then calls `createInertiaApp`. **Nothing draws in
  English first.** If the fetch fails, the admin starts in English and logs why to the console;
  it never shows a blank page.
- Inertia visits do not change the language. Saving a new language in Account reloads the page,
  so `<html lang>`, the catalogue and the text Go sent all change together. Swapping catalogues
  in place would save one reload a year per person and leave Go's text in the old language.
- Shared props gain `pannier.language` (`{tag, dir, format}`, section 5); the Account, Users,
  sign-in and setup pages also get the list of available languages.

**`lang` on content.** With `<html lang="el">`, the browser spell-checks every input as Greek,
and screen readers read English content with Greek rules. Inputs, rich text and previews of
content carry `lang` (and `dir`) of the content locale being edited. A site without
`Config.Locales` may set `DefaultLocale` alone to name its content language; with neither, those
inputs get `lang=""` (unknown), which is true and better than the interface language. This
ships in phase 1, because phase 1 is what makes the interface language differ from the
content's.

### 4. Text from Go

**Translated in Go, at the edge, from the same catalogues.** Go code that produces a message
for a person produces a key and parameters as well as English. `internal/adminui` translates it
into the request's language just before it becomes a flash, a validation error or an error page.
The English stays for the API and the logs.

- A small core package, `i18n` (Go), with no imports outside the standard library:
  `i18n.Message{Key string; Params map[string]any}`, `English(m)`, and the table of Pannier's
  English server messages in one file, with `{name}` placeholders like the admin's. `schema`,
  `store`, `access` and `internal/accounts` may import it; it imports nothing of HTTP, so the
  architecture test still holds.
- `make update-golden` writes `admin/src/locales/server.ts` from that table, and `en.ts` spreads
  it under `server.*`. Go is the one source of the English; translators translate `server.*`
  keys in `<tag>.ts` like any other; a golden test fails when the file is stale.
- The build's JSON catalogues include `server.*`. `internal/adminui` reads them from the
  embedded `admin.Assets()` (`locales/<tag>.json`), parsed once. When the admin is not built it
  uses English.
- **Plurals in Go** use a small table of integer rules for the registry's languages, tested
  against a golden file written from Node's `Intl.PluralRules` for 0–200 and 1,000,000. Not
  `x/text/feature/plural`: its CLDR 32 rules lack the `many` form that French, Italian, Spanish
  and Portuguese now have, so Go and the browser would disagree.
- **Parameters** that are themselves words are messages (an action such as "delete" is
  `server.action.delete`) or label references (a collection's or field's label, translated as section 4a
  says). Role labels, record titles and file names are data
  and pass as written.

**What changes, by source:**

| Source | Today | After phase 2 |
| --- | --- | --- |
| Flash messages | `Flash("pannier.status", singular(c)+" saved.")` | `h.flash(r, i18n.M("server.document.saved", "collection", label))` |
| `schema/validate.go` | `problem{rule, extra}` → English | the same `problem` gives `server.validation.<rule>` with `field` and the rule's value; `InvalidError` keeps the messages and gains `Problems []i18n.FieldMessage` |
| `store.ConflictError` | `Message string` | `Message` stays (English, API); gains `Text i18n.Message` |
| `access.Decision.Reason` | English sentence | `Reason` stays; gains `Text i18n.Message` |
| `web.Abortf` in adminui | English | translated before `Abortf` |
| Laravel Go rules on Pannier's forms | Laravel's English | each rule chains `.Message("@server.validation.email")`, with `:max`-style placeholders after the key where needed; `adminui` turns `@`-strings in `validation.Errors` into the language before the response |
| Hook refusals (`store.Deny`, `store.Conflict`) written by a developer | as written | as written; `pannier.Language(ctx)` (phase 3) lets a hook write in the person's language |
| Audit and version entries | codes, rendered with `activity.*` | unchanged |
| Pannier's SEO field labels | English from Go, replaced by `lib/seo.ts` | translated in Go with the developer's labels (phase 3), and `lib/seo.ts` goes |

The `@` convention is the one clever part. It exists because Laravel Go keeps only the
message string, and Pannier owns only about six forms; a key that Laravel's placeholder pass
leaves alone (no `:` before the parameters) survives to `adminui`. It is never seen outside
`internal/adminui`.

**Rule: translate when shown, never when stored.** Anything kept (audit events, version notes,
the activity export) keeps codes and data, not translated sentences, so a later reader sees it
in their own language.

**What stays English:**

- **API responses** (`/api/v1/…`): error messages and validation messages for developers, as
  Laravel Go writes them. They are part of the API's contract, and a developer debugging a
  front end should get the same text whoever's browser sent the request. `Accept-Language` is
  ignored there.
- **Logs**, `pannier:doctor`, CLI output and the setup link on the console.
- **The activity export** (CSV): column headers and event names are stable codes for scripts.
- **Visitor messages of forms** (ADR 0034): their own catalogue per content locale, not this
  one.

### 4a. Labels a developer writes

**Translation files keyed by schema path, not per-field options.** An application may pass a
file system of JSON files, one per language:

```go
//go:embed lang/*.json
var lang embed.FS

pannier.Config{
	Collections:       content.Collections,
	AdminTranslations: lang, // lang/el.json, lang/de.json
}
```

```json
{
  "articles": "Άρθρα",
  "articles.singular": "Άρθρο",
  "articles.title": "Τίτλος",
  "articles.cover.help": "Εμφανίζεται στην κορυφή του άρθρου.",
  "articles.section.Search": "Αναζήτηση",
  "articles.status.option.draft": "Πρόχειρο",
  "pages.sections.hero": "Κεντρική εικόνα",
  "pages.sections.hero.heading": "Επικεφαλίδα"
}
```

- Keys are the collection's name, then the field's path (sub-fields and block types by name),
  then `singular`, `help`, `section.<title>`, `option.<value>` or nothing for the label.
- A missing key shows the label as written. So does a site with no files: nothing changes for
  a site in one language.
- `pannier:translations --lang el` writes a file with every key and the English label, or adds
  the missing ones to an existing file, for a translator who does not read Go.
  `pannier:doctor` lists the coverage of each file and keys that no longer match a field.
- `option.<value>` gives a select option a label for the first time, so an editor can see
  "Πρόχειρο" for the value `draft`. The value sent and stored does not change. In English a
  site may use `lang/en.json` for the same purpose.
- `internal/adminui` resolves labels in Go before it shares them, so the sidebar, the table,
  the editor and Go's validation messages ("Το πεδίο Τίτλος …") agree.
- Pannier's own fields (the SEO fields of ADR 0033) are translated from the main catalogue
  unless the application declared the field itself, as today.

Why not `schema.Label("Title", schema.In("el", "Τίτλος"))` or Payload's `{ en, el }` objects:
with 14 languages the model code becomes a phrasebook, translators would have to edit Go, and
a label's change in one language would show as a schema change. Files keep the model readable,
can be handed to a translator, and are checked by a command. Why not leave labels as written,
like Sanity: a Greek interface around English labels is the mix the owner wants to avoid, and
ADR 0029 deferred them to this record.

### 5. Formats

Everything goes through `Intl` with a **format locale**, which is the interface language with
the browser's region when they agree:

- The first of `navigator.languages` whose language subtag equals the interface language's
  gives the region: interface `en` with a browser in `en-GB` formats as `en-GB` (9 Dec 2026,
  Monday first); with no such entry it is the interface tag (`en` alone is US English:
  "Dec 9, 2026", Sunday first). A `pt-BR` browser with the `pt-PT` catalogue formats dates the
  Brazilian way.
- `locale()` in `i18n.ts` keeps returning the interface language (plurals follow the
  catalogue); a new `formatLocale()` is used by every formatter. Shared props carry it as
  `pannier.language.format` so Go and the browser agree.

| What | How |
| --- | --- |
| Dates and times | `Intl.DateTimeFormat(formatLocale())`, as today; `dateStyle` rather than fixed patterns |
| Relative times | `Intl.RelativeTimeFormat`, as today |
| Numbers, sizes | `Intl.NumberFormat`, with `style: 'unit'` for kilobytes and megabytes |
| Plurals | `Intl.PluralRules(locale())`, as today; the catalogue's forms must match (checked) |
| Lists ("title, slug and body") | `Intl.ListFormat`, never `join(', ')` with a translated "and" |
| Sorting in the browser | `Intl.Collator(locale())` for anything the admin sorts itself (palette groups, role and language lists); lists from the database keep the database's collation, which is content, not interface |
| First day of the week | `Intl.Locale(formatLocale()).getWeekInfo()` where the browser has it, else a table by region; needed only when the admin draws its own calendar (the native date inputs follow the browser's own language, from memory) |
| Time zone | the browser's, unchanged and separate; a per-user time zone is a different decision |

Measured in Node 24 on 2026-12-09: the plural categories `Intl` gives are `one, other` for en,
de, nl, el and hu; `one, many, other` for fr, it, es and pt; `one, few, other` for ro; and
`one, few, many, other` for pl, ru, uk and cs. The catalogue test already requires each.

### 6. Quality

*Replaced in part by the note of 2026-12-15: the catalogues are final, with no draft state,
status fields or notice; the glossary, key and contribution rules below still hold.*

**Every catalogue is a draft until a fluent speaker reviews it in the running admin.** Reading
the file is not enough: length, context and tone only show on screen.

- **Status.** `languages.ts` records `status: 'draft' | 'reviewed'`, `reviewedBy` (a GitHub
  handle) and `reviewedAt`. The 13 machine drafts start as `draft`. A review is a pull request
  that may change any message and sets those fields.
- **Drafts are offered and chosen automatically** (question 3). The Account card shows "This
  translation has not been reviewed yet. Corrections are welcome." with a link to
  docs/translating.md. A draft in a person's language is more useful than English for most
  people; hiding drafts would also hide them from the reviewers they need.
- **A glossary per language** in the header comment of each `<tag>.ts`, which already records
  the form of address and quotation marks (question 7). It grows to about 25 terms (record,
  collection, draft, publish, unpublish, schedule, version, media library, role, token, field,
  block, locale, single). Reviewers check messages against it; drafts of later keys are made
  with it.
- **Keys added later** use the mechanism already in place (2026-12-09). The author adds the
  message to `en.ts` only. At run time an untranslated key falls back to English.
  `catalogues.test.ts` fails only on a key English lacks, a changed placeholder or tag, or a
  missing plural form, so adding an English message never breaks the build.
  `npm run i18n:missing` lists, per language, "complete" or the untranslated keys. This record
  adds nothing to it except that the registry's `status` is what says whether a language has
  been reviewed; "complete" only says every key has a value.
- **Changed meaning, new key.** When an English message changes meaning, it gets a new key, so
  every translation shows as untranslated rather than silently wrong. A fix of wording keeps the
  key.
- **Before a release** the release notes list each language's untranslated count from
  `i18n:missing`. Machine drafts of new keys may be added in bulk, and never replace a reviewed
  message without a reviewer.
- **Contribution rules**, in docs/translating.md: one language per pull request; DCO sign-off
  (ADR 0012); keep `{placeholders}` and `<tags>`; never write the product's name, which comes
  from `{name}` (ADR 0013); keep `<kbd>` key names; follow the glossary; mark what you did not
  check in the pull request.

### 7. Right-to-left

None of the 14 is written right to left, so no layout work is needed to ship them. What an
Arabic, Hebrew or Persian catalogue would need:

- `dir="rtl"` on `<html>` from the registry, already written by the root view in phase 1.
- **Logical CSS** everywhere: `ms-`/`me-`, `ps-`/`pe-`, `start-`/`end-`, `text-start`,
  `border-s`, `rounded-s` in Tailwind instead of `ml-`, `pl-`, `left-`, `text-left` and so on.
  A count on 2026-12-09 finds about 90 physical left/right utilities in `admin/src` and no
  logical ones.
- Icons that point a way (back, next, chevrons, the sidebar fold) mirrored under `[dir=rtl]`.
- Charts and the rich text toolbar checked by eye.
- Content direction is separate: content inputs already get `dir` from the content locale in
  phase 1 (section 3), so an Arabic content locale works in an English interface today.

**Prepare now, cheaply (phase 4).** In left-to-right languages logical properties render the
same, so converting the 90 uses changes nothing visible and is a few hours of mechanical work. A
check in `npm run i18n:check` then fails on a new physical left/right class. Mirroring icons and
a real right-to-left review wait for a contributor who reads the language.

### 8. Interface language and content locale

They are independent. The interface language is the person's; the content locale is the
record's and is in the admin's URL (`?locale=`), as ADR 0029 built it.

- A Greek editor of an English-only site sees Greek menus, Greek messages and Greek labels (if
  the application translated them), around English content with `lang="en"` inputs.
- Content locale labels stay as written (endonyms). They are not translated: "Deutsch" is a
  better name for the German content locale than "Γερμανικά" for anyone who edits it.
- **The interface language does not choose the content locale** (question 9). A document opens
  in the content locale the editor last chose in this browser session, else the default
  locale. Many editors work in the site's main language whatever their interface language; an
  automatic switch would open the wrong locale for them more often than the right one. ADR
  0029's first text proposed the opposite; its 2026-12-09 note already deferred it.
- "Copy from English" and other buttons that name a content locale use the content locale's
  label, as written: "Copy from English" becomes "Αντιγραφή από English".

### 9. Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `languages.ts` and `index.json`; the Vite plugin and `dist/locales/<tag>.json`; preload and the awaited `setLocale` in `app.tsx`; `pannier_users.language` and its migration; the Account card and the palette command; the sign-in and setup pickers and the cookie; `AdminLanguage`, `AdminLanguages` and the matcher; `<html lang dir>`; `lang`/`dir` on content inputs; `formatLocale()` and `Intl.ListFormat`; `pt.ts` renamed `pt-PT.ts`; docs/translating.md | Go: the resolution order with each source missing, `Accept-Language` edge cases (`*`, q=0, `pt-BR`), unknown tags refused, the version on a language change, doctor; admin: no English flash (the first render is in the chosen language), a failed fetch falls back, format locale rules; SQLite and PostgreSQL |
| 2 | The `i18n` Go package and its English table; `server.ts` from `make update-golden`; keys in `schema`, `store`, `access`, `internal/accounts`; the translator and plurals in `internal/adminui`; the `@` rule messages; drafts of `server.*` in 13 languages | Each server message has an English entry and a key in en.ts (golden); Go plurals equal `Intl.PluralRules` (golden); a refused save shows the Greek flash and Greek field errors; the API still answers in English; the architecture test |
| 3 | `AdminTranslations`, label resolution in `internal/adminui`, `pannier:translations`, doctor coverage, `pannier.Language(ctx)`, option labels; `lib/seo.ts` removed; the reference app's `lang/el.json` | Labels in the sidebar, table, editor and validation messages; missing keys fall back to the written label; stale keys reported |
| 4 | Logical properties, the check, mirrored icons | The check; a screenshot comparison of a few pages in `ltr` before and after |
| 5 | Reviews | Not code |

Phase 1 is useful alone: every word the admin writes is in the person's language. Messages
from Go stay English until phase 2, so phase 2 should follow closely. Phase 4 can go at any
time, and is cheapest before more screens are written.

## Alternatives considered

- **Every catalogue in `app.js`.** No fetch and no plugin, but about 190 KB more gzipped on
  every load for every person, growing with each language. Payload and Strapi make developers
  choose languages to avoid this; on-demand loading makes the choice unnecessary.
- **Code-split JavaScript chunks** (`import('./locales/el.ts')`). Natural in Vite, but it turns
  on code splitting for the whole build, changes ADR 0011's fixed file names, and Go could not
  read the result. JSON serves both.
- **The catalogue inlined in the root view.** No flash and no request, but 46–75 KB in every full
  page load, never cached.
- **The language in `localStorage`, like the theme.** No migration, but the server could not
  write `<html lang>`, preload, translate its own text or send email in it, and the choice would
  not follow the person.
- **The site default before the browser.** Some agencies want one language for everyone; they
  get it with `AdminLanguages`. As the default order it would show Greek to an English-reading
  editor on a Greek site.
- **Keys sent to the browser, translated there.** One translator (the browser's) instead of two,
  but Inertia's `errors` prop is a string per field, so keys would need their own channel, and
  email and error pages would still need Go. Two readers of one catalogue are simpler than two
  channels.
- **A separate Go catalogue** (`.po` files or Go maps per language). Familiar tools, but
  translators would maintain two files per language in two formats, and the two would drift.
- **`x/text/message` and its catalogues.** Already in the module, but its plural tables are CLDR
  32 and its catalogue format is Go-only; the same drift problem.
- **Per-language labels in the schema** (Payload's objects). Discussed in 4a: model code becomes a
  phrasebook and translators would edit Go.
- **Hide draft catalogues until reviewed.** Safer wording, but most of the 13 would stay hidden
  until a volunteer appears, and no one would find the mistakes.
- **Fail the build on a missing key** (the catalogue test's first rule, relaxed on 2026-12-09).
  Keeps every catalogue complete, but anyone adding a string would have to write 13
  translations or block on translators.

## Consequences

- Public API added: `pannier.Config.AdminLanguage`, `AdminLanguages` and `AdminTranslations`, the
  `i18n` Go package (`Message`, `English`), `Text` on `store.ConflictError` and
  `access.Decision`, `Problems` on `store.InvalidError`, `pannier.Language(ctx)`, the
  `pannier:translations` command, and the translation file format (keys by schema path).
- `pannier_users` gains `language`; backups carry it with the table. User snapshots in versions
  gain a key.
- The admin build emits `dist/locales/*.json`; the binary grows by the 13 catalogues (about
  0.8 MB, estimate) whether a site uses them or not. `admin/dist` stays committed.
- Server messages get a key each and an English table in one place. A new message in Go needs a
  key; the golden test says so.
- Two plural implementations (the browser's `Intl` and Pannier's Go table) must agree; a golden
  test keeps them in step.
- Pannier depends on volunteers to review 13 languages. Until they do, the admin says the
  translation is a draft.
- `lang` on content inputs fixes spell-checking and screen readers for multilingual sites, an
  accessibility gain independent of the picker.
- ADR 0029's "the content locale starts at … the interface language" is replaced by section 8.
  ADR 0034's notifications to editors who are Pannier users would use their language
  (question 10). ADR 0035's emails use section 1's order.
- What stays free: everything here, in core, with no translation service of ours.

## Questions for the owner

1. **A language preference on each user, "Automatic" by default, chosen in Account?**
   Recommended: yes. Alternative: in the browser only, like the theme.
2. **Order: the user's choice, the sign-in page's cookie, the browser, `AdminLanguage`, English;
   `AdminLanguages` to restrict?** Recommended: yes. Alternative: `AdminLanguage` before the
   browser.
3. **Offer the 13 machine drafts now, marked as unreviewed, and choose them automatically from
   the browser?** Recommended: yes. Alternative: offer drafts only when the person picks one, or
   only when `AdminLanguages` lists them.
4. **Text from Go translated in Go at the edge, from the same catalogues, with Go's English as
   the one source of `server.*` keys?** Recommended: yes. Alternative: keys sent to the
   browser.
5. **Labels a developer writes translated in JSON files keyed by schema path, with
   `pannier:translations` to make them?** Recommended: yes. Alternatives: per-language labels in
   the schema (Payload), or labels left as written (Sanity).
6. **Rename the Portuguese draft from `pt` to `pt-PT`, since it is European Portuguese, with
   Brazilian Portuguese as a later contribution?** Recommended: yes; `pt-BR` browsers still match
   it, and dates and numbers follow the browser's region (section 5). Alternative: redraft as
   `pt-BR`, the larger audience worldwide.
7. **Form of address chosen per language, as the drafts already do** (informal for Spanish and
   Italian, polite for Russian and Ukrainian, impersonal or formal for Portuguese, following
   WordPress and Shopify), and recorded in each catalogue's header? Recommended: yes, with the
   reviewer free to change it for their language. Alternative: formal everywhere (Sie, vous,
   usted, Lei), since the admin is used at work by clients' staff.
8. **Convert to logical CSS properties now (phase 4), with no right-to-left language planned?**
   Recommended: yes; it is a few hours, changes nothing visible, and stops the count growing.
9. **The interface language never chooses the content locale?** Recommended: yes; a document
   opens in the locale last chosen in the session, else the default. This replaces a line of
   ADR 0029.
10. **Notifications to editors who are Pannier users (ADR 0034) in each recipient's language
    rather than the site's default content locale?** Recommended: yes; it is interface text for a
    known person. Addresses that are not users keep ADR 0034's rule.
11. **Administrators may set another user's language on the Users form?** Recommended: yes, so
    the first email to a new user is in their language.
12. **The API stays English, ignoring `Accept-Language`?** Recommended: yes; its messages are for
    developers and part of its contract.
13. **Where on the roadmap?** Recommended: Milestone 1, phases 1 and 2 back to back once this is
    accepted, phase 3 after, phase 4 whenever convenient (before more screens are written),
    reviews as speakers are found.

## Owner's decision, 2026-12-09

Accepted with the recommendation of every question above: a per-user language, "Automatic"
by default, in the order of section 1; all 13 drafts offered now and labelled unreviewed;
Go's text translated from the same catalogues; developer labels in JSON files keyed by
schema path; `pt.ts` renamed `pt-PT.ts`; the form of address each draft chose; start/end
CSS now; the interface language never chooses the content locale (replacing that line of
ADR 0029); form notifications in each recipient's language (amending ADR 0034); administrators
may set another user's language; the API stays English; phases 1 and 2 back to back in
Milestone 1.

## Note, 2026-12-09: naming the content language

Section "`lang` on content" says a site without `Config.Locales` may set `DefaultLocale` alone.
Pannier's schema refuses a default without locales, and phase 1 kept that rule: a site names
its one content language by listing a single locale (`Locales: []string{"en"}`), which
changes nothing else for it. With no locales, content inputs get `lang=""` as described.

## Note, 2026-12-09: phase 3 as built

Phase 3 follows section 4a. Details the section left open, decided while building it:

- **Tab titles** have keys like section titles: `<collection>.tab.<title>`, and the
  renamed first tab `<collection>.tab.<FirstTab>` (tabs came with ADR 0041, after this
  record).
- **Labels inside Go's messages** are a parameter type, `i18n.Label` (key, English, and
  whether it sits inside a sentence), produced by `schema` and `store` with
  `Collection.FieldLabel`, `SingularLabel` and `PluralLabel`. `internal/adminui` writes
  them from the files; English and the API write the label as before, in lower case
  inside a sentence. A translation is used as the translator wrote it, since lower case
  is not right in every language. Stored messages (a failed schedule, a notification)
  keep the label's key, so each reader sees it in their language. A permission refusal
  names a collection by its label in other languages ("δεν μπορεί να διαγράψει Άρθρα")
  and by its name in English, as before.
- **Pannier's own labels.** The search engine fields' English moved from `en.ts`
  (`seo.field.*`, `seo.site.*`) to Go as `server.seo.field.*` and `server.seo.site.*`,
  which every catalogue already translated under the old keys; `lib/seo.ts` is gone. The
  collection `pannier.Redirects()` returns is the application's to word: its labels are
  translated in the application's files like any other (the reference app and the
  Journal ship Greek for them), not from the catalogue.
- **Empty values.** A key whose value is `""` counts as missing, so
  `pannier:translations --empty` can write a file whose gaps stand out; the default
  writes the English, as this record says.
- **`pannier:translations --check`** lists missing and stale keys of the embedded files
  and fails, for CI; `pannier:doctor` reports the same as warnings, and a file for a
  language the admin does not offer.
- **`pannier.Language(ctx)`** is set by the admin's middleware on every request and is
  `en` everywhere else, so a hook's message in the API stays English (section 4).
- **Not done:** a `lang="en"` attribute on a label that falls back to English inside a
  page in another language. Labels reach the admin as plain strings; marking each one
  would need a second field per label in every prop. A site that translates every label
  has none; `pannier:doctor` reports the gaps.

## Note, 2026-12-10: sidebar group labels

A collection's sidebar group (`schema.Collection.Group`, ADR 0022 note of 2026-12-10) is
a developer label too. Its key is `_group.<Group>` (`"_group.Site": "Ιστότοπος"`): the
leading underscore keeps it apart from every collection's keys, since a collection's name
starts with a letter. `Collection.Labels` lists it first for each collection in a named
group, and `labels.Keys` keeps the first, so `pannier:translations` writes it once, before
the first collection of the group, and `--check` reports it missing like any label. The
default group, Content, has no key; the admin names it in its own catalogue (`nav.content`).

## Note, 2026-12-10: phase 4 as built

Phase 4 follows section 7. No right-to-left language is offered; nothing changes in the
14 left-to-right ones (a screenshot comparison of 16 pages at 1440 px before and after is
identical but for clock times). Details the section left open, decided while building it:

- **The check** is `admin/scripts/check-direction.mjs`, run by `npm run i18n:check` (so
  by `make lint`) and alone as `npm run direction:check`. Besides Tailwind classes it
  reads `style={{…}}` keys and `.css` files, and counts `translate-x-` as physical. A
  class under `ltr:` or `rtl:` passes; any other exception carries `direction-ok:` and a
  reason. The six at the time of writing: the focal point's marker (two, a place on the
  picture) and the activity chart's tooltip and loading bars (four).
- **Charts keep days running left to right**, the svg with `direction="ltr"`. Section 7
  asked for them to be checked by eye; whether time should run right to left is for the
  first reviewer of a right-to-left language to decide.
- **Icons are mirrored by one rule** in `app.css` on Lucide's class names (arrows and
  chevrons left and right, the panel icons, move-right, corner-down-right, undo, redo,
  log-out and send), in the base layer so an icon can opt out with `rtl:scale-100`. A
  chevron that turns to show it is open turns the other way (`rtl:-rotate-90`).
- **Arrow keys follow the direction** (beyond section 7, which named only icons): in
  toolbars, tabs and radio groups, the page tree and the media folders (opening,
  closing, and moving a page with Alt), the block picker, the media viewer and the
  preview column's resize handle, the left arrow is "next" or "deeper" right to left,
  as the WAI-ARIA patterns ask. The chart's arrows stay physical, like its days.
  Help texts that name arrows are the translator's to write for their language.
- **Also mirrored:** the switches' knob, the phone menu's slide-in, menus fixed to the
  window (lined up with their button's start or end edge), and the rich text's lists
  and quotes, which follow the content's direction.
- **The registry's `dir`** is normalised by Go: anything but `rtl` is `ltr`, since it
  is written into `<html dir>`.
- **Left for a reviewer who reads the language:** keyboard shortcut chips (⌘ K reads
  K ⌘ right to left), slugs and addresses inside right-to-left lines, the rich text
  toolbar's order, and the charts above.
- **The test** is `admin/e2e/rtl.e2e.ts`: it rewrites `dir="ltr"` to `rtl` in every
  admin page, runs axe and checks for sideways scrolling on eleven pages and the sign-in
  page, that the phone menu opens from the right, and that the left arrow opens a row of
  the page tree. `PANNIER_SCREENSHOTS=<dir>` saves each page.

## Note, 2026-12-15: the AI translations are final (accepted)

The owner's decision: "contributions for fixing translations are welcome, but I'm not
going to actively try to find native speakers. LLM-based translations are more than fine."
All 13 catalogues besides English were translated with AI and then reviewed with AI for
wording, terms and typography (each one's header says so). They are final. This replaces
section 6's rule that every catalogue is a draft until a fluent speaker reviews it, and
the parts of question 3 and the owner's decision of 2026-12-09 that label the 13 as
unreviewed:

- **No draft state.** The registry in `languages.ts` keeps `tag`, `name` and `dir`;
  `status`, `source`, `reviewedBy` and `reviewedAt` are gone, from `dist/locales/index.json`
  and from Go's `adminui.Language` too. The pickers no longer get a `draft` flag, and
  `pannier:doctor` no longer counts languages "not yet reviewed".
- **No warning.** The Account card's notice ("This translation has not been reviewed
  yet") and the same notice under the Users form's language are gone. The Account card
  says, under a language other than English, "Translated with AI. Corrections are
  welcome." with a link to docs/translating.md; the Users form says nothing.
- **Corrections** are pull requests that change a catalogue, one language each, under the
  contribution rules of section 6, which still hold, as do the glossary, "changed meaning,
  new key" and the untranslated counts before a release. Nobody is sought out to review a
  language. New keys are translated with AI and the glossary, like the rest.
- **Choosing automatically** from the browser (question 3) is unchanged: every language
  is offered and matched from `Accept-Language`.
- **The rail** names a few areas with a shorter word where the full one is wider than the
  rail (`nav.short.*`): "Antworten" for Einsendungen, "Ιστορικό" for Δραστηριότητα,
  "Параметри" for Налаштування, "Jóváhagyás" and "Te beoordelen" for My reviews. The page
  keeps its full name, which is also the rail item's tooltip. The rail never hyphenates;
  when a name takes two lines, every item's row grows with it.

## Note, 2026-12-20: dates in server messages, from Intl's formats

A server message that names a date (the timeline's refusals, `server.rules.overlap` and
`server.rules.blocked`) used to print it as ISO. Go has no locale date formatting, so
`admin/scripts/formats.mjs` writes `internal/adminui/formats.json` from Node's `Intl` (the
admin's languages and common regions), as `plurals.mjs` already does for plural rules. The
server embeds it (`internal/adminui/formats.go`); `make update-golden` rewrites it, and a unit
test fails when it no longer matches `Intl`. No new dependency.

`i18n.Date` is a new parameter type beside `i18n.Label`, with `i18n.RenderFormatted`. English,
the REST API and the logs write it as given (ISO); the admin writes it in the reader's locale.
A date-time is written in UTC, with "UTC" after it, since the server does not know the
browser's time zone.
