# Translating the admin

Every string the admin writes itself goes through `t()`, so the interface can be
translated without touching the components. The admin speaks 14 languages: English,
Čeština, Deutsch, Ελληνικά, Español, Français, Italiano, Magyar, Nederlands, Polski,
Português, Română, Русский and Українська. The 13 besides English translate every message.
They were translated with AI and reviewed with AI for wording and terms, and they are final;
corrections are welcome (see [Suggesting a correction](#suggesting-a-correction)).
[ADR 0036](adr/0036-admin-languages.md) records the design.

This is the interface only. Content stays in the language its editors write it in
([localisation.md](localisation.md)), and the interface language never chooses the
content locale. Messages from the server (flashes, validation errors, refusals) are in
the interface language too, and so are the labels of your models (collection and field
names, help text, select options) once you translate them in files of your own: see
"Your own labels" below.

## Choosing the language

Each person chooses their language in **Account → Language**: "Automatic", or one of the
languages offered. The command palette's "Change language" opens that card. Saving loads
the page again, in the new language. An administrator may also set a user's language on
the **Users** form, so a new user starts in theirs.

"Automatic", and the pages before signing in, try in this order and take the first
language that is offered:

1. The person's own choice (Account, or the Users form).
2. On the sign-in and setup pages, the language picked at the foot of the page. It is kept
   in the `pannier_language` cookie for a year, and saved as the person's choice when they
   sign in without one.
3. The browser's languages (`Accept-Language`). A region finds its language: `de-AT` gets
   Deutsch, and `pt-BR` gets Português (European Portuguese, the only Portuguese so far).
4. `pannier.Config.AdminLanguage`, the site's default.
5. English.

A site chooses what is offered:

```go
pannier.MustNew(pannier.Config{
	Collections:    content.Collections,
	AdminLanguage:  "de",                 // when the browser asks for none of those offered
	AdminLanguages: []string{"de", "en"}, // offer only these; empty offers all 14
})
```

English is always offered: it is the fallback of every message. A site that wants every
editor in one language lists only that language (and English). `pannier:doctor` reports a
tag Pannier does not have, and an `AdminLanguage` that `AdminLanguages` leaves out. The
REST API ignores `Accept-Language`: its messages are for developers and stay English.

Dates, times and numbers follow the interface language with the browser's region:
English with a browser set to British English writes "9 Dec 2026", with no British
English in the browser "Dec 9, 2026". The time zone is the browser's.

## Where things are

| What | Where |
| --- | --- |
| The translation function, `formatLocale()` and `formatList()` | `admin/src/lib/i18n.ts` |
| Loading the language before the admin draws | `admin/src/lib/language.ts` |
| English messages, the source and the fallback | `admin/src/locales/en.ts` |
| The other languages, one catalogue each | `admin/src/locales/<tag>.ts` |
| The list of languages (the registry) | `admin/src/locales/languages.ts` |
| The build of the catalogues to JSON | `admin/scripts/catalogues.ts` |
| Markup inside a sentence | `admin/src/components/Trans.tsx` |
| The check for strings left in components | `admin/scripts/check-i18n.mjs` |
| The list of untranslated keys | `admin/scripts/i18n-missing.mjs` |
| How the server picks the language | `internal/adminui/languages.go` |
| English of the server's messages (`server.*`), the source | `i18n/messages.go` |
| The same messages for translators (generated, do not edit) | `admin/src/locales/server.ts` |
| How the server writes a message in the editor's language | `internal/adminui/translate.go` |
| Your labels' keys (by schema path) | `schema/labels.go` |
| Reading your translation files, coverage, `pannier:translations` | `internal/labels`, `internal/commands/translations.go` |
| How the admin writes your labels in the editor's language | `internal/adminui/labels.go` |
| The server's plural rules, and their golden file | `i18n/plurals.go`, `internal/adminui/testdata/plurals.json` |
| How the server writes dates and numbers, from Intl | `internal/adminui/formats.go`, `internal/adminui/formats.json` |

## How a catalogue reaches the browser

English is built into `app.js`. The build (`npm run build`) writes every other catalogue
to `admin/dist/locales/<tag>.json` and the registry to `admin/dist/locales/index.json`,
which the server reads, so the browser and the server agree on the list. A catalogue is
about 50–75 KB, 14–17 KB gzipped; only the one in use is downloaded.

The server writes the language in `<html lang dir>` and adds a preload of its catalogue,
so the browser fetches it beside `app.js`. The admin waits for it before it draws
anything, so a page never shows in English first. If the fetch fails, the admin starts in
English and says why in the browser's console. Changing the language always loads the
page again in full; Inertia visits never change it.

## How messages work

```ts
t('document.history')                          // "History"
t('list.range', { from: 1, to: 20, total: 84 }) // "1–20 of 84"
t('items.problems', { count: 3 })              // "3 problems"
```

- Keys are grouped by screen or component: `document.save`, `list.empty`.
- `{name}` is replaced by the parameter of that name.
- A message that depends on a number is an object with the plural categories of
  [`Intl.PluralRules`](https://developer.mozilla.org/docs/Web/JavaScript/Reference/Global_Objects/Intl/PluralRules)
  (`zero`, `one`, `two`, `few`, `many`, `other`) and is picked by the `count`
  parameter. `other` is required. English needs `one` and `other`; a language may
  need more.
- A sentence is one message. Do not build a sentence from several translated pieces,
  because word order differs between languages. Give the whole sentence its own
  message with parameters (`'{count} of {max}'`, not `count + ' of ' + max`).
- When markup has to sit inside a sentence, use tags in the message and render it
  with `<Trans>`: `'Saved as <b>v{base}</b>'`, with
  `values={{ b: (text) => <strong>{text}</strong> }}`.
- Keys are typed. A key that does not exist in `en.ts` is a TypeScript error.
- Dates, relative times, numbers and sizes use `Intl` with `formatLocale()`, not fixed
  formats. Plurals use `locale()`, the interface language.
- A list of names is written with `formatList()` (`Intl.ListFormat`): "title, slug and
  body". Never join with `', '` and a translated "and".
- Inputs that edit content carry the content locale's `lang` and `dir`, not the
  interface's, so the browser spell-checks them and screen readers read them in the
  content's language.

## Adding a language

1. Copy `admin/src/locales/en.ts` to `admin/src/locales/<tag>.ts`, with a
   [BCP 47](https://www.rfc-editor.org/info/bcp47) tag in canonical form: `nl`, or a
   region where the language needs one, such as `pt-BR` (a bare `pt` is Brazilian to
   `Intl`, which is why the European Portuguese catalogue is `pt-PT`). Type it as a
   `Catalogue` (`import type { Catalogue } from './en'`) instead of `as const`, keep
   the keys, and make it the file's default export:
   `const nl: Catalogue = { … }; export default nl;`. Its header comment records the
   form of address, the quotation marks and the glossary of the language.
2. Translate the values. Keep every `{placeholder}` and `<tag>` exactly as written,
   and keep the plural forms your language needs. A key you leave out falls back to
   English.
3. Add a line to `admin/src/locales/languages.ts`: the tag, the language's name in
   itself as a picker shows it ("Nederlands") and its direction. The build fails on a
   catalogue that is not in the list, and on an entry without a catalogue.
4. Run the checks below, and `npm test`: `src/locales/catalogues.test.ts` checks
   every catalogue against English (no keys English lacks, the same
   placeholders and tags, and every plural form `Intl.PluralRules` gives the
   language), and `src/locales/languages.test.ts` checks the registry. A key left
   out falls back to English, so adding an English message never breaks the build;
   `npm run i18n:missing` lists what each language still needs.
5. `npm run build` writes the language's JSON into `admin/dist/locales`, which is
   committed with the rest of the build. Every site offers it from then on, unless its
   `AdminLanguages` leaves it out.

A right-to-left language (Arabic, Hebrew, Persian, Urdu) is added the same way, with
`dir: 'rtl'`; see [Right to left](#right-to-left).

## Right to left

The admin is ready for a right-to-left language (ADR 0036, section 7, phase 4), but none
is offered yet: adding one needs a translator who reads it and a look at every screen.

**What follows from `dir: 'rtl'` by itself.** The server writes `<html dir="rtl">` from
the registry (anything but `rtl` is read as `ltr`), and then:

- The layout mirrors: the sidebar and the phone menu are on the right, the details rail
  and the live preview on the left, text starts at the right. The admin's styles use
  start and end, never left and right (`ms-`/`me-`, `ps-`/`pe-`, `start-`/`end-`,
  `text-start`, `border-s`, `rounded-s` in Tailwind; `padding-inline-start` and
  so on in `app.css`).
- Icons that point a way along the line mirror: back and next arrows, chevrons
  (breadcrumbs, pages, a closed tree row), the sidebar fold, the details rail button,
  reply, undo and redo, send and sign out. The list is one rule in
  `admin/src/app.css`; icons that do not point along the line (up, down, an external
  link, the Enter key) stay as they are.
- The left and right arrow keys swap where they mean "next" or "deeper": in toolbars,
  tab lists and radio groups, the page tree and the media folders (the left arrow
  opens a row, the right one closes it, Alt with them moves a page), the block picker,
  the media viewer and the preview column's resize handle. Write the keyboard help
  texts (`tree.keyboardHelp` and the like) with the arrows your readers press.
- Switches slide the other way, and a menu lines up with the same edge of its button,
  start or end, as the line runs.
- Content keeps its own direction: inputs that edit content carry the content locale's
  `dir`, so English content reads left to right inside an Arabic admin, and Arabic
  content right to left inside an English one.

**What stays left to right on purpose.** The charts' days run left to right, and their
tooltips are placed over the day. A focal point is a place on the picture, which is not
mirrored. These are marked `direction-ok` in the code (below).

**What a reviewer of the language checks by eye**, in the running admin: every screen
at 1440 and 390 px; the rich text toolbar; the charts (whether the days should run the
other way); keyboard shortcut chips such as ⌘K, which read in the line's direction;
addresses and slugs, which are left to right inside a right-to-left line; and numbers
and dates from `Intl`. Then record what was decided in a dated note on ADR 0036.

**Trying it without a translation.** `admin/e2e/rtl.e2e.ts` turns `dir="ltr"` into
`rtl` in every page the server sends and checks a few pages with axe, for sideways
scrolling and for the arrow keys. `PANNIER_SCREENSHOTS=<dir> npm run test:e2e --
rtl.e2e.ts` also saves a screenshot of each page there.

## Suggesting a correction

Found a wrong word, an awkward sentence or a label that does not fit? Open a pull request
that edits the catalogue, `admin/src/locales/<tag>.ts`, and run the checks below with
`npm test` in `admin/`. Look at the change in the running admin if you can (`make
dev-admin` reloads it as you edit): length, context and tone only show on screen.
Contributions follow these rules:

- One language per pull request, signed off (`git commit -s`).
- Keep every `{placeholder}`, `<tag>` and plural form; keep key names inside `<kbd>`.
- Never write the product's name: it comes from `{name}`.
- Follow the glossary in the catalogue's header, and extend it when you settle a term.
- When an English message changes meaning it gets a new key, so its translations show as
  untranslated rather than silently wrong. A fix of wording keeps the key.
- A word too wide for the icon rail (about 64 px at 10 px, such as a 13-letter word) gets
  a shorter rail name in `nav.short.*`; the page keeps the full one. The rail does not
  hyphenate.
- Say in the pull request what you did not check.

## Messages from the server

Flashes, field errors, refusals and the sign-in and setup errors come from Go. Go never
writes them as sentences: it builds an `i18n.Message`, a key with parameters, and the
admin's handlers (`internal/adminui`) write it in the person's language from the same
built catalogue the browser uses, falling back to English (ADR 0036, phase 2).

```go
h.flash(r, i18n.M("server.document.saved", "document", "Article"))
store.NewConflictError(i18n.M("server.store.usedBy", "document", "author", "count", 4, "collection", "Articles"))
```

- The keys start with `server.`. Their English is in `i18n/messages.go`, the one
  source; `make update-golden` writes it to `admin/src/locales/server.ts`, which `en.ts`
  spreads in. Translate them in `<tag>.ts` like any other key.
- A parameter may itself be a message (`i18n.M("server.subject.users")`), which is
  written in the same language.
- A plural is picked by `count`, with the categories of the language. Go has its own
  small rule table (`i18n.PluralRule`, which the forms' visitor messages use too); `npm
  test` and `go test ./internal/adminui` check it against
  `Intl.PluralRules` through `internal/adminui/testdata/plurals.json`.
- A date in a message is a parameter of type `i18n.Date` ("2026-12-18", or an instant
  in UTC). The admin writes it as the browser writes dates in the person's format locale,
  from `internal/adminui/formats.json`, which `admin/scripts/formats.mjs` writes from
  `Intl` (`make update-golden`; `npm test` says when it is stale); the API writes it as
  given.
- Laravel Go's validation rules take a fixed message. Pannier writes `@key|count=:max`
  there (`formKey`), and the handler turns it into the message in the person's language.
- A label your models write (a collection's or field's name) is a parameter of type
  `i18n.Label`, with its key in your translation files: `c.FieldLabel(f)`,
  `c.SingularLabel()`, `c.PluralLabel()`. The admin writes it in the person's language,
  the API as written. Inside a sentence it is `.InSentence()`, lower case in English
  ("The title field …") and as the translator wrote it in other languages.
- What stays English: the REST API and the local API (a developer reads them), logs, the
  audit log, filter and sort errors, and what a hook writes (`Invalid`, `Conflict`,
  `Deny`) unless the hook asks `pannier.Language(ctx)`, below.

## Your own labels

The labels you write in Go (collection and field names, help, section and tab titles,
select options, block types) can be translated into the admin's languages with one JSON
file per language, named by its tag, given to Pannier as `Config.AdminTranslations`
([ADR 0036](adr/0036-admin-languages.md), section 4a):

```go
// lang/lang.go
package lang

import "embed"

//go:embed *.json
var Files embed.FS
```

```go
pannier.MustNew(pannier.Config{
	Collections:       content.Collections,
	AdminTranslations: lang.Files, // lang/fr.json, lang/de.json
})
```

```json
{
  "articles": "Articles",
  "articles.singular": "Article",
  "articles.title": "Titre",
  "articles.cover.help": "Affichée en haut de l’article.",
  "articles.section.Search": "Recherche",
  "articles.tab.Media": "Médias",
  "articles.status.option.draft": "Brouillon",
  "pages.sections.hero": "Bandeau",
  "pages.sections.hero.heading": "Titre principal",
  "_group.Site": "Site"
}
```

- A key is the collection's name, then the field's path (sub-fields of a group and
  block types by name), then `singular`, `help`, `section.<title>`, `tab.<title>`,
  `option.<value>`, `add` (the add button of a relations field), or nothing for the
  label itself. A block used in two collections has keys in each.
- A navigation group (`Collection.Group`, [docs/admin-layout.md](admin-layout.md#groups-in-the-navigation-group))
  has one key, `_group.<Group>`, whichever collections are in it. Content, the default
  group, is the admin's own word and needs none.
- `add` is for languages that cannot fit a label into "Add {label}": French writes
  `"articles.tags.add": "Ajouter des étiquettes"` rather than "Ajouter : étiquettes". Without
  it the button says "Add {label}" in the admin's own words.
- A key a file lacks, or whose value is `""`, shows the label as written. A site without
  files changes nothing.
- `option.<value>` gives a select option a label, a multi-select's too. The value stored
  and sent stays the same. English may have a file too (`lang/en.json`), to give options English labels.
- The admin resolves labels in Go before it sends a page, so the sidebar, the command
  palette, the table and its filters, the editor, Activity, the dashboard, notifications
  and Go's own messages agree (in Greek, whose catalogue translates the server's
  messages: "Το πεδίο «Τίτλος» είναι υποχρεωτικό.").
- The search engine fields Pannier adds are translated with the admin's own messages
  (`server.seo.*`); a file may still give them other text. A field you declare
  yourself, such as your own `seo_title`, is yours to translate.
- The redirects.Collection() collection's labels are written in English by Pannier and are
  translated in your files like your own, so you can word them for your editors.
- The REST API, OpenAPI, the generated TypeScript and Go types, logs and
  `pannier:doctor` keep the labels as written.

For a translator who does not read Go:

```sh
go run . pannier:translations --lang fr            # writes lang/fr.json, every label in English
go run . pannier:translations --lang fr            # again after adding fields: adds the missing keys
go run . pannier:translations --lang fr --empty    # missing labels as "" instead of English
go run . pannier:translations --check              # lists missing and stale keys; fails if any (CI)
```

Nothing a translator wrote is lost: keys that match no label any more stay at the end of
the file. `pannier:doctor` lists each file's coverage, the keys that no longer match a
label (a field renamed or removed), and a file for a language the admin does not offer.

### Hooks

A hook that refuses a write may answer in the editor's language. `pannier.Language(ctx)`
is the admin language of the person the request is for, a tag such as `de`, and `en` for
the REST API (whose messages stay English), jobs, commands and the local API:

```go
if pannier.Language(ctx) == "de" {
	return store.Invalid("isbn", "Das ist keine gültige ISBN.")
}
return store.Invalid("isbn", "This is not a valid ISBN.")
```

## Adding or changing a string in the admin

- Add the message to `en.ts` only, and call `t('your.key')`. Do not put a literal in
  JSX. Until it is translated, other languages show the English message.
- Words that stand for something in the server (a status such as `published`, a
  field name) are data, not interface text; show the server's label.
- Keyboard key names inside `<kbd>` and a few code-like values (a version number
  such as `v3`, an HTTP header) stay literal. Mark them with an `i18n-ignore`
  comment on the same or the previous line, with the reason.

## The checks

```sh
cd admin && npm run i18n:check       # in make lint; runs direction:check too
cd admin && npm run direction:check  # the left/right check alone
cd admin && npm run i18n:missing     # informational: the untranslated keys per language
```

`i18n:check` reads every `.tsx` file and fails on JSX text with letters, on a string
literal inside `{…}` in JSX, and on a literal in `title`, `placeholder`, `aria-label`,
`alt` or `label` attributes. It does not see text in plain `.ts` files or in strings
assigned to variables first, so review those by hand.

`direction:check` (`admin/scripts/check-direction.mjs`) fails on a physical left or right
style in `admin/src`: a Tailwind class such as `ml-2`, `pr-4`, `left-0`, `text-right`,
`rounded-l-md`, `border-r` or `translate-x-1` (with any variant, such as `md:pl-4`), a
`style={{ marginLeft, left, textAlign: 'right' }}` key, or a `margin-left`, `left:` or
`text-align: right` in a `.css` file. Use the start/end form instead. A class under an
`ltr:` or `rtl:` variant is direction-specific on purpose and passes, as in the
switches' `ltr:translate-x-[18px] rtl:-translate-x-[18px]`. What must stay physical
gets a `direction-ok: <why>` comment on the same or the previous line, with the
reason; `node scripts/check-direction.mjs --list` prints them. Code that reads the
arrow keys or a pointer's x uses `inlineArrow` and `isRtl` from `admin/src/lib/direction.ts`.

On the Go side, `go test ./internal/archtest` fails on a literal sentence or an
`fmt.Sprintf` in a flash, a refusal (`Deny`), a field error (`Add`, `Invalid`), a
conflict or an `Abortf` in `schema`, `store`, `access`, `internal/accounts` and
`internal/adminui`, and on a `server.*` key that is used but missing from
`i18n/messages.go`, or listed there but never used. The few places that stay English on
purpose (the filter and sort language) are listed in the test.
