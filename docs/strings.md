# Site strings

Site strings are the short texts a site's templates say themselves: "Read more", "Page 2 of
5", "Skip to content", the line in the footer. They are not content anyone writes per
article, but editors still need to change and translate them. Pannier keeps them in a
localized single it provides, with each string and its English default declared in Go. See
[ADR 0040](adr/0040-site-structure.md) for why it works this way.

```go
import "github.com/panniercms/pannier/sitestrings"

var Strings = sitestrings.Collection(
	sitestrings.String("read_more", "Read more"),
	sitestrings.String("by_author", "By {author}", schema.Label("Byline")),
	sitestrings.String("cookie_notice", "We use one cookie to remember your language.", sitestrings.Long),
)

Collections: []*schema.Collection{Articles, Pages, Strings},
```

Then run `go run . pannier:migrate`, which creates the `strings` table. Templates show a
string with `str`:

```html
<a href="{{._url}}">{{str "read_more"}}</a>
<p class="meta">{{str "by_author" "author" .author.name}}</p>
```

## How a string reads

A string reads, in the language asked for:

1. what an editor wrote in that language;
2. else what is written in the languages it falls back to ([localisation.md](localisation.md));
3. else its default from Go.

So a string a developer adds works at once, in every language, until a translator writes
it, and changing a default in Go changes every language that has no text of its own. A
read in one language names `"default"` in `_fallback` for a string that reads as its
default:

```json
GET /api/v1/strings?locale=fr
{"data": [{"id": "0193…", "read_more": "Lire la suite", "by_author": "By {author}",
  "_locale": "fr", "_locales": ["en", "fr"], "_fallback": {"by_author": "default"}}]}
```

A read with `fallback=false` or `locale=*` shows only what is written, with `null` where
nothing is, as for any localized field. On a site without locales the strings are plain
text fields, and an empty one reads as its default.

## Declaring strings

`sitestrings.String(name, default, options...)` takes the options of a field:

| Option | What it does |
| --- | --- |
| `sitestrings.Long` | Several lines, a long text field without the 255 characters' limit. |
| `schema.Label("Byline")` | What editors see. Without it, the name in sentence case ("Read more"). |
| `schema.Help("…")` | A line under the input: where the string shows, what `{author}` is. |
| `schema.Section("Footer")` | Puts strings in cards. |

A string cannot be required or unique: an empty string reads as its default. Each name is
a field name (lowercase letters, digits and `_`). A site has one
`sitestrings.Collection(...)`, and it has no route: strings are not pages.

Labels, help and section titles go through the admin's translation files like any other
([ADR 0036](adr/0036-admin-languages.md)): `go run . pannier:translations --lang fr` adds
`strings.read_more`, `strings.read_more.help` and `strings.section.Footer` to
`lang/fr.json` for a translator.

## Placeholders

A string may hold placeholders in braces, which a template fills with a name and a value
each: `{{str "page_of" "page" .CurrentPage "pages" .LastPage}}` for "Page {page} of
{pages}". A placeholder without a value stays as written, so a translator's typo shows on
the page rather than breaking it. Give translators a help line that names each
placeholder.

## In Go

```go
title, err := pannier.From(r).Site().String(r, "tag_title", "tag", name)
french, err := pannier.From(r).Site().StringIn(ctx, "read_more", "fr")
```

`String` reads in the current language: on a page, the locale of its address; in a job or
a queued email, the language it was dispatched in (`lang.WithLocale`); the default locale
when that is none of the site's ([localisation.md](localisation.md#the-current-language)).
`StringIn` names the language. A name that is not declared is an error, so a typo
fails a test rather than showing an empty space.

**One read per request.** With `sitestrings.Collection()` among the collections, Pannier
adds web middleware that keeps the strings a request has read, by reader and language: a
page that shows twenty strings reads the single once. A change saved during a request shows from the
next one.

## The admin

**Site strings** in the navigation opens the string translation screen, `/admin/strings`
([ADR 0046](adr/0046-string-translation.md)): a table with one row per string, grouped under
its section, edited in place.

| Column | What it shows |
| --- | --- |
| String | Its label, its name and its help line. |
| Source | What a translation is made from: the default language's text, or the default from Go when nothing is written ("Default; nothing is written in English"). In the default language, and on a site without locales, the default from Go. |
| The language chosen | Its text, in an input (a text area for `sitestrings.Long`). Empty reads as the source. |

Above the table: the **language** picker, with how many strings each language has
("Français 34 of 52"), a **search** over name, label, source and text, and the filters
**All**, **Not translated**, **Translated** and **Source changed**. A string's source has
changed when the default language's text, or its default in Go, changed after its
translation was saved; the screen remembers, for each language and string, which source a
translation was saved against (a hash of it, in `pannier_string_sources`, kept by a hook on
every save of the strings, whichever way it is made). A translation saved before that table
existed counts as translated.

Each row has small actions: **Copy the source** (or **Copy the default**) into an empty cell,
**Use the default** (or **Use English**) to empty it again, **Still correct** for a translation
whose source changed but which still holds, and **Undo**. A translation that drops a
`{placeholder}` of its source, or names one the source does not have, shows a warning; it is
saved anyway, as `str` leaves an unknown placeholder as written.

Edited cells are marked. **Save** (⌘S, Ctrl+S elsewhere) writes every one as **one** save of
the strings record in that language: one version, one entry in History and Activity, refused
if someone saved since the page loaded. Activity names it by the strings' name ("edited
**Site strings**"), as it does any collection that is a single record. Confirming that a
translation is still current after its source changed is recorded as `strings.confirmed`
(who, the language and which strings). **Recent saves** sums each save up ("3 strings in
Deutsch") and opens its version, read-only, where it can be compared and restored. The
strings record's old form is not used any more: its address opens the screen.

### Files

**Export** downloads the language shown as a JSON object, `strings-de.json`:

```json
{
  "read_more": "Weiterlesen",
  "by_author": "Von {author}",
  "footer": ""
}
```

Every string the user may see is in it, in the order Go declares them; one with no text in
the language has an empty text, so the file shows what is left to translate.

**Import** reads such a file for the language shown and first shows what it would do: the
strings it changes (from what, to what, with placeholder warnings), those it leaves
unchanged, empty texts (left as they are: an empty text never clears a translation), names
that are not strings (ignored), values that are not text (ignored), strings the user may not
change (skipped) and texts longer than a string allows (skipped). Nothing is saved until
**Import N strings** is pressed, which saves the changes as one save, like the table's Save.
Files over 1 MB are refused.

### Permissions

The screen reads and writes as the user. A role that may update `strings` and is limited to
Spanish ([localisation.md](localisation.md)) translates the strings into Spanish and sees the
other languages without editors; a role that may only read sees the table without editors.
Strings a role's field rules hide ([permissions.md](permissions.md)) are left out of the
table, the export and the import, which lists a name of one with the unknown ones;
read-only strings show locked. Import needs what editing the language needs.

## Adding and removing strings

Adding a string adds a column: a safe step of `pannier:migrate`, and the string reads as its
default before anyone saves. Removing one drops its column and every translation of it, a
destructive step that `pannier:migrate` lists before it runs. Renaming one is a removal
and an addition; copy the translations across first if they matter.

## Headless front ends

`GET /api/v1/strings?locale=fr` returns the record with every string, defaults filled in,
under the strings collection's permissions: the Public role needs read on `strings` for a
front end that reads without a token. The OpenAPI document gives each string's default as
its schema's `default`, and the generated TypeScript widens `_fallback` to
`Locale | 'default'`. `pannier:generate --go` writes a `SiteStrings` type for typed reads.
