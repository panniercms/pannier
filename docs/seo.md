# Search engines

Pannier knows where each record lives on your site, and works out the tags search engines
and shared links read: the title, the description, the share image, the canonical URL and
the links between a page's locales. A site rendered by Pannier's application writes them
with `{{seo .SEO}}`; a front end elsewhere reads them as `_seo` from the API. It also
serves the site's sitemaps, `robots.txt` and `llms.txt`, keeps a site that is not in
production out of search results, and redirects addresses that moved, adding a redirect
itself when a published page's address changes. The design is
[ADR 0033](adr/0033-seo.md); this page covers phases 1 to 3. The editor's checks, the
shared-link preview and structured data come later.

## Where records live: `Config.Site`

```go
var Pannier = pannier.MustNew(pannier.Config{
	Collections: []*schema.Collection{Articles, Pages, Settings},
	Locales:     []schema.Locale{{Code: "en"}, {Code: "fr"}, {Code: "de"}},
	Site: pannier.Site{
		URL: "https://example.com",                     // defaults to APP_URL
		Locales: map[string]string{"de": "https://example.de"}, // optional
		Routes: map[string]pannier.Route{
			"articles": {Path: "/articles/{slug}"},
			"pages":    {Func: pagePath},
		},
	},
})
```

- **`URL`** is the site's address. Left empty, it is `APP_URL`: the site is the
  application that runs Pannier. A front end on another host sets it.
- **Locales.** The default locale lives at `URL`; every other locale under its code
  (`https://example.com/fr/articles/…`), or at the base `Locales` gives it. `XDefault`
  names the locale (or a URL) that `hreflang="x-default"` points to; it defaults to the
  default locale.
- **`Routes`** give a collection's path. A pattern takes `{id}` and top-level text, slug,
  select, integer and date fields; each value is escaped for a path, and a record whose
  placeholder is empty has no URL. A private field is refused, since a URL shows its
  value to everyone. `Func` computes the path in Go when a pattern is not enough; it gets
  the collection, locale, record and a `*pannier.Content` to read other records with, and
  runs once per record read, so keep it cheap. A page tree (`Tree: true`) takes
  `{_path}`, the page's whole path, as its only placeholder (`"{_path}"` or
  `"/docs{_path}"`), and moving a page adds a redirect for each page under it too; see
  [trees.md](trees.md).

Pannier refuses to start on a placeholder that names no field or the wrong kind, a path
without a leading `/`, a path that ends with `/` (other than `/` itself: set
[`TrailingSlash`](#trailing-slashes) instead), a brace without its pair, a route with both
or neither of `Path` and `Func`, a URL that is not absolute, and a `Locales` key that is
not a locale.

### `_url`

A routed collection's records carry `_url`, the absolute URL in the locale read:

```json
{ "id": "…", "_locale": "fr", "_url": "https://example.com/fr/articles/bonjour", "title": "…" }
```

It is computed on read, from the values read, for `GET /{collection}` and
`GET /{collection}/{id}` and the local API's `Get`, `List` and `First`. Lists include it
unless `fields` leaves it out; ask for it with `fields=title,_url`. Expanded records of a
routed collection carry it too, in the locale read: `expand=author` gives each author its
`_url`, `fields=author.name` leaves it out and `fields=author.name,author._url` asks for
it. A record a read in published copies cannot see is not expanded at all; a draft read
gives working copies the URL their values make. It is not on write responses, on old
versions (nor their expanded records) or on `locale=*` reads, and `_seo` is never on
expanded records. A collection that is not localized has one URL, at the default
locale's address.

**Preview.** ADR 0032's preview templates will gain a `{path}` placeholder: the record's
path from these routes, computed on the unsaved form. Preview is not built yet; the
editor's search-result preview already works out the unsaved form's URL the same way.

## Trailing slashes

A site has one form for its pages' addresses: without a trailing slash, `/our-story`, as
Pannier writes them by default, or with one, `/our-story/`, as WordPress does:

```go
Site: pannier.Site{
	URL: os.Getenv("SITE_URL"),
	// TrailingSlash ends every page's path with a slash, /our-story/. Without it,
	// paths have none, /our-story. Either way, a request for a page in the other
	// form is sent to this one with a 301.
	TrailingSlash: true,
}
```

**What it changes: every address Pannier writes for a page.** `_url` (REST, the local API,
generated types), tree pages and `_breadcrumbs`, `_seo.canonical` and the `hreflang`
alternates, Open Graph's `og:url`, `SEOPage`'s canonical and alternates (the slash goes
before the query: `/articles/?page=2`, so a view that passes `r.URL.RequestURI()` needs no
change), JSON-LD, sitemap entries, `llms.txt`, menu links to records, the targets of
redirects, preview's `{path}` and the edit bar's links. A locale's home under a path is
`https://example.com/el/`; the root of a host is `https://example.com/` in either form.
Templates' `{{route "rooms.show" .slug}}` and `{{url "/rooms"}}` give `/rooms/orchard/` and
`/rooms/`: Pannier's `route` and `url` replace Laravel Go's while the option is on, and
leave Pannier's own routes (named `pannier.…`) and other sites' addresses alone.

**What does not change:** the API (`/api/…`), the admin, media and `/storage` files,
Pannier's own routes (`/pannier/preview`, form posts, calendar feeds, the payments
webhook), `robots.txt`, the sitemap and `llms.txt` files, and **any path whose last segment
has a dot**, which is a file: `/feed.xml`, `/files/menu.pdf`. A slug cannot hold a dot, so
no page made from a slug is taken for a file; a text placeholder holding one is. Redirect
rules keep their stored form, `from` and a path `to` without the slash, and
`GET /api/v1/seo/redirects` lists them so; they match either form.

**The other form, with a 301.** In both modes, a `GET` or `HEAD` of a page in the other
form (`/our-story` with the option, `/our-story/` without it, `/our-story//` in either) is
answered with a `301` to the site's form, the query kept as sent, cached for a day like a
permanent redirect. Only an HTML page that answered `200` is redirected: a JSON route, a
feed, a file, a redirect, a `304` (which carries no type) or a 404 is left alone, so an
application's own routes that are not pages need no list of exceptions. A 404 goes on to
the [redirects](#redirects), which match either form and answer in the site's form, so an
old address costs one hop. Pannier decides from the answer's status and
`Content-Type`, after the application answered, without reading its body: a stream or a
file in the site's form is passed on untouched, and one in the other form is replaced
without being made. The page in the other form is rendered and thrown away, which after a
move is only old links and crawlers; the session's flash data (a form's errors after a
post that redirected to it) is kept for the page in the site's form.

Never off the site: a path a browser reads as another host (`//host/`, `/\host/`, or
their percent-encoded forms) is not redirected. A directory of static files keeps its
slash, as Laravel Go serves it. A **signed link** (`urls.SignedRoute`) is left as it was
sent, in either form: it is a private address rather than a page, its signature stays out
of shared caches, and it verifies either way, since Laravel Go checks the path without the
slash.

**Switching the option on an existing site** changes every `_url`, canonical, sitemap
entry and the ETags of API answers and sitemaps at once, with no write: no publish
happens, so no automatic redirects are added, and none are needed, since the 301 sends the
old form to the new one. A later publish compares paths without the slash, so the change
of form is not taken for a move.

Choose the form before the site opens if you can. Browsers and caches keep the `301` for a
day, so for a day after switching, someone who had followed the other form may be sent back
and forth between the two until their copy expires. Purge a CDN's cache when you switch.

**What an application with its own routes does:**

- Write its own links in the site's form, or build them with `route`, `url` or a record's
  `_url`, which give it. In Go, `pannier.From(r).Site().PagePath("/rooms?guests=2")` gives a
  path the site's form (`/rooms/?guests=2` with the option); the starters' templates use it
  through their layout, `{{$.Path "/rooms"}}`. A link written by hand (`href="/rooms"`)
  still works but costs the visitor a 301, and so does an address an editor types in a menu,
  which is kept as written: link menus to records where you can.
- Build a file's address under a page without doubling the slash:
  `strings.TrimSuffix(path, "/") + "/feed.xml"`.
- Give links that do something once, such as a confirmation link with its own token, in the
  site's form, or sign them (`urls.SignedRoute`). In the other form the page runs, is thrown
  away with any cookie it set, and runs again after the `301`.
- Redirect after a form post to the site's form (`web.Redirect("/book/stay/" + ref + "/")`),
  or accept the extra hop.
- Leave alone what is not a page: its JSON routes, files and feeds are not touched.
- A route `Path` never ends with `/`; the option adds it.
- A headless front end reads `_url` with the slash and sets its own router to match
  (Next.js `trailingSlash: true`, Astro `trailingSlash: "always"`); Pannier cannot
  redirect for it.

`pannier:doctor` says which form the site has.

## Search engine fields: `Collection.SEO`

```go
var Articles = &schema.Collection{
	Name:   "articles",
	Fields: []*schema.Field{ /* … */ },
	SEO:    &schema.SEO{Description: "body", Image: "cover"},
}
```

`SEO` adds these fields, in a collapsed "Search engines" card at the end of the editor:

| Field | Kind | Localized in a localized collection | For |
| --- | --- | --- | --- |
| `seo_title` | text, at most 200 | yes | the `<title>`, exactly as written |
| `seo_description` | long text, at most 500 | yes | the description |
| `seo_image` | image | no | the share image |
| `seo_canonical` | URL | yes | a canonical URL elsewhere; empty means this page |
| `seo_noindex` | boolean | no | "Hide from search engines" |
| `seo_nofollow` | boolean | no | "Search engines should not follow its links" |

`SEO.Social` adds two more, for a link shared on a social network or in a chat that should
read differently from a search result:

| Field | Kind | Localized | For |
| --- | --- | --- | --- |
| `seo_social_title` | text, at most 200 | yes | `og:title`; empty uses the search title without the template |
| `seo_social_description` | long text, at most 500 | yes | `og:description`; empty uses the description |

```go
SEO: &schema.SEO{Description: "standfirst", Image: "cover", Social: true},
```

A field you declared yourself with one of these names is kept as you declared it, with its
values: `pannier:migrate` adds only the missing ones, as safe steps. A field of the same
name and another kind is refused at startup. `Description` names a text, long text or
rich text field to fall back on; `Image` an image field. Neither may be private.

`Image` may also be a path of one relation and a media field of its target, when a
record's picture lives on another record, such as a room's photograph:

```go
SEO: &schema.SEO{Image: "photo.image"}, // photo is a relation to photos
```

The target is read as the site reads it: a photograph that is not published, or has no
image, gives no share image and no error. Its image follows the page's locale when the
field is localized, and brings its alt text. A share image is public: naming one says that image
is, even when the target's collection is not one visitors can read. Pannier reads every target of a list, or of
a sitemap file, in one more query, not one per record. The path goes through one
relation field (not a relations field), and neither the relation nor the target's field
may be private; the application refuses to start otherwise. `seo_image` and the route's
`Image` still win, and the editor's hint under an empty share image says where the
suggestion comes from ("From Photo → Image").

## Site defaults: `SiteSEO`

```go
var Settings = &schema.Collection{
	Name:    "settings",
	Single:  true,
	Fields:  []*schema.Field{schema.Text("site_name"), schema.Media("logo") /* … */},
	SiteSEO: &schema.SiteSEO{Name: "site_name", Logo: "logo", SameAs: []string{"mastodon"}},
}
```

One single collection may hold the site's defaults. `SiteSEO` adds
`seo_title_template` (default `{title} · {site}`), `seo_description` (for pages that are
not records), `seo_image` (the last fallback share image), `seo_social_handle`
(`twitter:site`) and `seo_verification` (name and content pairs written on every page).
Pannier reads the published values, as the site does.

## `_seo`, resolved on read

A collection with `SEO` gives `_seo` on a single record's read (`GET /{collection}/{id}`,
the local API's `Get` and `First`). Lists give it when `fields` names it, since it costs a
read of the site defaults and the share images per page:
`GET /api/v1/articles?fields=title,_url,_seo`.

```json
"_seo": {
  "title": "Notes sur la machine analytique · The Pannier Gazette",
  "description": "La machine tisse des motifs algébriques, comme le métier de Jacquard…",
  "image": { "url": "https://…/variants/share/….jpg", "width": 1200, "height": 630, "alt": "" },
  "canonical": "https://example.com/fr/articles/notes-sur-la-machine-analytique",
  "robots": "index, follow",
  "locale": "fr",
  "alternates": [
    { "hreflang": "en", "url": "https://example.com/articles/notes-on-the-analytical-engine" },
    { "hreflang": "fr", "url": "https://example.com/fr/articles/notes-sur-la-machine-analytique" },
    { "hreflang": "x-default", "url": "https://example.com/articles/notes-on-the-analytical-engine" }
  ],
  "og": { "type": "article", "title": "Notes sur la machine analytique",
          "description": "…", "site_name": "The Pannier Gazette", "locale": "fr_FR" },
  "twitter": { "card": "summary_large_image" }
}
```

| Key | The first that has a value |
| --- | --- |
| `title` | `seo_title` as written; the route's `Title`, as written; the site's title template applied to the record's title |
| `description` | `seo_description`; the route's `Description`; the plain text of `SEO.Description`, cut at a word to at most 155 characters with "…"; otherwise `null` |
| `image` | `seo_image`; the route's `Image`; `SEO.Image`; the site's `seo_image`. The `share` variant: 1200×630, cropped round the focal point |
| `canonical` | `seo_canonical`; for a locale the record does not have, the URL of the locale its values come from; `_url` |
| `robots` | `noindex, nofollow` when the site is not indexed ([below](#not-indexed-outside-production)); else `noindex` and `nofollow` from the flags, else `index, follow` |
| `alternates` | the record's URL in each locale it has, and `x-default`, when it has more than one |
| `og`, `twitter` | `seo_social_title`, else the title without the template (or `seo_title`, or the route's `Title`); `seo_social_description`, else the description; `article` (`website` for a single), the site's name, the locale as `el_GR`; `summary_large_image` with an image |

A record read in a locale it was not written in shows the values it falls back to, at
that locale's address, and names the page it falls back to as canonical, so search
engines index the text once.

The `share` image preset is always there, beside your own `ImagePresets`.

### Suggestions from Go: `Route.Title`, `Description` and `Image`

When a collection has no one field to fall back to, or the fallback needs more than the
start of a field, the route suggests the value itself:

```go
"pages": {
	Path:        "/pages{_path}",
	Description: content.PageDescription, // the first hero's text
	Image:       content.PageImage,       // a media item's ID
},
"products": {
	Path: "/shop/{slug}",
	Title: func(ctx context.Context, in pannier.RouteInput) string {
		return fmt.Sprintf("%s – %s", in.Record["name"], in.Record["brand_name"])
	},
},
```

Each gets the `RouteInput` a route function gets and returns `""` to fall back to what
Pannier does without one. A `Title` is used as written, without the site's title template.
They run whenever `_seo` is resolved, so once per record of a list that asks for `_seo`:
keep them to the record they are given and do not query. The admin shows what they give
under the empty field, with "Use suggestion" (below). A collection needs `SEO` for them;
Pannier refuses them at startup otherwise.

## In Go views: `{{seo}}`

```html
<html lang="{{.SEO.Locale}}">
<head>
    <meta charset="utf-8">
    {{seo .SEO}}
</head>
```

`{{seo}}` writes the title, description, robots (when not the default), canonical and
`hreflang` links, Open Graph and Twitter tags, the site's verification tags and the
structured data (below).
`html/template` escapes each value for where it goes. It takes a record's `_seo` (a
`*seo.Meta` from the local API, or a map from JSON); nil writes nothing. The metadata's
types are in package `seo` (`github.com/panniercms/pannier/seo`): `seo.Meta`, the site's
`seo.SiteMeta`, and `seo.Page` for the pages below.

A typed read fills `SEO` and `URL` on the generated struct:

```go
article, err := pannier.Of[content.Article](cms.Site()).Locale(locale).
	Where("slug", pannier.Eq, slug).First(r)
layout.SEO = article.SEO
```

A page that is not a record, such as a list, gets the site's defaults with `SEOPage`:

```go
meta, err := pannier.From(r).Site().SEOPage(r, seo.Page{
	Title:   "Articles",
	Path:    "/articles?page=2", // within the locale; makes the canonical URL
	Locale:  "fr",
	Locales: []string{"en", "fr"}, // the locales it exists in, for hreflang
})
```

The sample app in `app/` does all of this, in four languages.

## Structured data (JSON-LD)

Search engines also read what a page *is* from structured data, a JSON-LD document in a
`<script type="application/ld+json">`. Pannier fills the common cases and gives you the
types for the rest. What to describe stays with you, because rich-result rules change
and most types belong to your domain.

**From a record.** `SEO.Type` describes each record of a collection as an `Article`,
`BlogPosting`, `NewsArticle` or `WebPage`, in `_seo.jsonld`:

```go
SEO: &schema.SEO{
	Description: "standfirst", Image: "cover",
	Type:      seo.TypeBlogPosting,
	Published: "date",   // a date or date-time field: datePublished
	Author:    "author", // a relation or relations field: the authors
},
```

| Key | From |
| --- | --- |
| `headline` | `seo_title` as written, else the title without the site's title template |
| `description`, `image`, `url` | `_seo.description`, the share image and `_seo.canonical` |
| `datePublished` | the field `Published` names; while it is empty, when the record was first published |
| `dateModified` | when it was last published, or saved in a collection without drafts |
| `author` | each record `Author` points to, as a `Person`: its title field and its `_url` |
| `publisher` | the site's `Organization` (below) |
| `inLanguage` | the locale the values were read in (the fallback's for an untranslated page) |

The authors are read as whoever reads the record: the API's token or visitor (the Public
role), the site's own pages as the site. A reader that may not read the authors gets no
`author`.

Dates are in RFC 3339 and every address is absolute (media paths are made absolute on
`Site.URL`'s host). Startup refuses an unknown `Type`, a `Published` field that is not a
date and an `Author` field that is not a relation.

**The home page.** A record whose `_url` is the site's address in its locale (a route
`"/"`), a `seo.Page` with `Path: "/"`, and `GET /api/v1/seo/site` get the site's `WebSite`
and the `Organization` behind it, from the settings single: `SiteSEO.Name`, its logo at
its own size, and `SameAs`. They are in one `@graph`, the site pointing at the
organisation by `@id`.

```json
{"@context":"https://schema.org","@graph":[
  {"@type":"WebSite","@id":"https://example.com/#website","name":"Loom & Lever","url":"https://example.com/","inLanguage":"en","publisher":{"@id":"https://example.com/#organization"}},
  {"@type":"Organization","@id":"https://example.com/#organization","name":"Loom & Lever","url":"https://example.com/","sameAs":["https://github.com/panniercms/pannier"]}]}
```

**Anything else** is built with package `seo`, which imports only the standard library:
`seo.Article`, `seo.Person`, `seo.Organization`, `seo.WebSite`, `seo.BreadcrumbList` and
`seo.Thing`, a map for any other type (an Event, a Product, a ProfilePage). Give them to
`SEOPage`, or print them in a view:

```go
meta, err := pannier.From(r).Site().SEOPage(r, seo.Page{
	Title: name, Path: path,
	JSONLD: []any{seo.Thing{"@type": "ProfilePage", "mainEntity": seo.Person{Name: name, URL: url}}},
})
```

```html
{{jsonld .Trail}}  {{/* a seo.BreadcrumbList, or any of package seo's types, or several */}}
```

`{{seo}}` prints `_seo.jsonld` after the other head tags. In Go outside a view,
`seo.JSONLD(things...)` returns the `<script>` as `template.HTML`, and `seo.Document`
the JSON alone.

**Escaping.** JSON-LD sits inside a `<script>`, where HTML escaping does not apply, so
`</script>` or `<!--` in a headline would end it. Pannier writes `<`, `>`, `&` and the
line separators in every string as `\u003c`, `\u003e`, `\u0026`, `\u2028` and
`\u2029`, which is the same JSON. A front end elsewhere that prints `_seo.jsonld` must do
the same: in JavaScript, `JSON.stringify(jsonld).replace(/</g, '\\u003c')`.

## For a front end elsewhere: `GET /api/v1/seo/site`

```
GET /api/v1/seo/site?locale=fr
```

returns the site's defaults for pages that are not records, public like the site:

```json
{
  "url": "https://example.com/fr/", "locale": "fr",
  "locales": [{ "hreflang": "en", "url": "https://example.com/" }, { "hreflang": "fr", "url": "https://example.com/fr/" }],
  "name": "The Pannier Gazette", "title_template": "{title} · {site}",
  "description": null, "image": null, "logo": null,
  "same_as": ["https://github.com/panniercms/pannier"],
  "social_handle": null, "verification": [],
  "jsonld": {"@context": "https://schema.org", "@graph": [{"@type": "WebSite", "…": "…"}, {"@type": "Organization", "…": "…"}]}
}
```

OpenAPI describes it (`getSiteSEO`), with the `SEO` and `SiteSEO` schemas, and
`pannier:generate` writes the matching TypeScript types and Go fields.

## Sitemaps

`/sitemap.xml` is always an index, so the site never changes its address as it grows. It
lists one or more files for each routed collection:

```
/sitemap.xml                                   the index, with when each file last changed
/sitemaps/articles.xml                         the first articles
/sitemaps/articles.xml?after=0193f1c2-…        the next file, starting after that ID
```

- **Which records.** The published copy of each record, in each locale it has, that has
  a URL, is not hidden from search engines (`seo_noindex`) and names no other page as
  canonical (`seo_canonical`). A draft, a record read in a locale it falls back for, and a
  collection whose route says `NoSitemap: true` are left out.
- **Each entry** has the URL, `<lastmod>`, an `xhtml:link` for each locale the record
  has and `x-default` (the same list as `_seo.alternates`, so every version lists every
  other), and its share image (`seo_image`, else the field or path `SEO.Image` names) as an
  `image:image`. With `Site.SitemapImages`, the images of its media and rich text fields
  follow. There is no `priority` or `changefreq`: search engines ignore them.
- **`<lastmod>`** is when visitors last saw a change: `_published_at` in a collection with
  drafts, so saving a draft changes nothing, and `_updated_at` otherwise.
- **Files** hold at most 10,000 records, fewer with many locales (each record is an entry
  per locale, each listing every alternate): 2,000 for ten. `Site.SitemapSize` lowers it.
  A file starts after an ID; IDs grow with time, so a new record changes only the last
  file. The index finds where files start with one query.
- **For a person who opens one**, the index and the files link to a small stylesheet,
  `/sitemaps/style.css`, that puts each address on a line. Search engines pass over it.
- **Caching.** Each file has an ETag made from its records' count and latest change and
  the site's configuration, so an unchanged file is a 304, and a file under 4 MB is kept
  in the application's cache store under its ETag. Larger files are streamed every time.
  Files, the index and `robots.txt` are `Cache-Control: public, max-age=3600`
  (`Site.SitemapMaxAge`). A route function that reads another record (a parent's slug)
  is not part of the ETag: its children's file follows within the max-age.

```go
Site: pannier.Site{
	Routes: map[string]pannier.Route{
		"articles": {Path: "/articles/{slug}"},
		"tags":     {Path: "/tags/{slug}", NoSitemap: true},
	},
	SitemapImages: true,
	Robots:        []string{"Disallow: /search", "", "User-agent: GPTBot", "Disallow: /"},
},
```

### Pages that are not records

A list at `/articles`, or a guide read from a file, is a route in Go and no record. `Site.Pages`
lists such pages, for the sitemap and for `llms.txt`:

```go
Site: pannier.Site{
	Pages: func(ctx context.Context) ([]seo.Page, error) {
		return []seo.Page{
			{Path: "/articles", Title: "Articles", Description: "Everything we have published."},
			{Path: "/guides/forms", Title: "Forms", Section: "Guides", Updated: changed},
		}, nil
	},
}
```

- **`seo.Page` is what the page's handler gives `SEOPage`** for its search tags, so both can use
  one. `Path` is required. `Updated` is its `<lastmod>`, and `Section` its heading in `llms.txt`,
  "Pages" by default; a collection's label puts it in that collection's section. A page with
  `NoIndex` is left out.
- **Languages.** `Path` is the page's path without a language, as in `LocalizedRoutes`.
  `Locales` lists the languages it exists in, which its entries link to each other. Without a
  `Locale` it is listed in each of them; to give each its own title, list the page once per
  `Locale`, as the Journal starter does (`content/pages.go`).
- **They have a file of their own**, `/sitemaps/site-pages.xml`, which the index links to, and
  `site-pages` is its name in the API.
- **The function runs each time** the sitemap's index, that file or `llms.txt` is asked for, so
  keep it cheap. If it gives an error or a path or language that cannot be right, those
  documents answer with an error rather than leave pages out, and `pannier:doctor` says why.

## `robots.txt`

```
User-agent: *
Disallow:
Disallow: /search

User-agent: GPTBot
Disallow: /

Sitemap: https://example.com/sitemap.xml
```

`Site.Robots` lines follow Pannier's two, so a `Disallow` adds to the rule for every
crawler and a `User-agent` line starts a rule of its own. Editors do not edit it: one
wrong line can take a site out of search results, and each record has its own "Hide from
search engines".

## `llms.txt`

AI tools look for `/llms.txt` ([llmstxt.org](https://llmstxt.org)) the way search engines
look for `sitemap.xml`. Pannier writes it from the sitemap: the same pages, read the same
way, as Markdown a model can read whole.

```
# Harbour Notes

> Stories from the coast.

## Articles

- [The harbour at dawn](https://example.com/articles/the-harbour-at-dawn): Fishing boats leave before the light.
- [Winter tides](https://example.com/articles/winter-tides)

## Articles (Français)

- [Le port à l'aube](https://example.com/fr/articles/le-port-a-l-aube): Les bateaux partent avant le jour.
```

- **The heading** is the site's name (the `SiteSEO` name field, else `APP_NAME`), and the
  quote its search description, when it has one.
- **A section per collection** the sitemap lists, labelled with the collection's `Label`,
  holds exactly the pages its sitemap does: published, indexable, not canonical elsewhere,
  not in a `NoSitemap` route. A collection with no such page has no section.
- **Pages that are not records** ([above](#pages-that-are-not-records)) come after them, under
  the heading each names.
- **Locales.** The sitemap lists a page once per locale it has; `llms.txt` lists the
  default locale's pages under the collection's label, then each other locale's under the
  label and the locale's name, so each section is in one language.
- **Each page** is a link titled with its title field (else its search title), then its
  search description (`seo_description`, else the start of the field `SEO.Description`
  names), when it has one.
- **Size.** A section lists about 500 pages, fewer in a localized collection (500 shared
  between its locales), oldest first as in the sitemap, so the file stays small enough
  for a model to read. A section with more says so and links to the sitemap.
- **When.** Only while the site is indexed ([below](#not-indexed-outside-production)):
  otherwise `/llms.txt` is a 404. `Site.NoLLMsTxt: true` turns it off. `robots.txt` does
  not name it, since it is not a robots directive.
- **Caching** follows the sitemap: `text/plain; charset=utf-8`, an ETag made from its
  records' count and latest change, the site's name and description and the site's
  configuration, `Cache-Control: public, max-age=3600` (`Site.SitemapMaxAge`), and the
  document kept in the cache store under its ETag.

## On the site and for a front end elsewhere

When the site has an address (`Site.URL`, or `APP_URL`) and at least one route, or
`Site.Pages`, Pannier
serves `GET /robots.txt`, `/llms.txt`, `/sitemap.xml` and `/sitemaps/{collection}.xml` on
the application, read as the site reads (`Site()`). A route of the application's own at
one of these paths, or a file there in `public/`, wins; `pannier:doctor` says which is
served by whom. Register it in `Routes.Web`: a route in `Routes.Bare` at one of these paths
stops the start with a conflict, as Laravel Go adds an application's bare routes after
Pannier's. A file of your own beside Pannier's, such as `/sitemaps/guides.xml`, takes only
its own path; a pattern, such as `/sitemaps/{name}`, takes them all.

A front end on another host proxies its `/robots.txt`, `/llms.txt`, `/sitemap.xml` and
`/sitemaps/*` to the same documents in the API, which keep the site's URLs, or renders its
own from the JSON form:

```
GET /api/v1/seo/robots.txt
GET /api/v1/seo/llms.txt
GET /api/v1/seo/sitemap.xml
GET /api/v1/seo/sitemaps/articles.xml?after=…
GET /api/v1/seo/sitemaps/style.css
GET /api/v1/seo/sitemap?collection=articles&after=…   {"data": [{loc, lastmod, alternates, images}], "next": …}
```

The API's sitemaps and `llms.txt` list what the caller may read, as any API read: a guest
sees the collections the Public role may read. See [api.md](api.md#search-engines).

## Not indexed outside production

`Site.Index` defaults to true only when `APP_ENV` is `production`, so a staging site does
not end up in search results. When it is false:

- `robots.txt` is `User-agent: *` and `Disallow: /`, with no sitemap;
- `/llms.txt` is a 404;
- every `_seo.robots` is `noindex, nofollow`, and so is `{{seo}}`'s robots tag;
- the pages the application renders send `X-Robots-Tag: noindex`;
- the editor's search-result preview says "This site asks search engines not to index
  it".

Set `Index: new(true)` to index a site that runs under another `APP_ENV`, or
`new(false)` to keep a production site out. Whatever it says, the admin and the API
send `X-Robots-Tag: noindex, nofollow`, except image variants, which the site's pages
show.

## Redirects

Add the redirects collection Pannier provides to your collections:

```go
import "github.com/panniercms/pannier/redirects"

Collections: []*schema.Collection{Articles, Pages, Settings, redirects.Collection()},
```

Each record is a rule, so redirects have versions, history and restore, the table with
its filters and bulk delete, the roles matrix ("may edit redirects"), REST, backups and
the audit log like any collection. Run `pannier:migrate` to create its table.

| Field | What it holds |
| --- | --- |
| `from` | The address that moved, as a path: `/blog/old-post`. Pannier stores it without a host, a fragment or a trailing slash (except `/`), percent-encoded one way, with its query string only if you wrote one. For `regex`, a pattern. |
| `match` | `exact` (the default): the path alone. `prefix`: the path and every path under it, keeping the rest (`/blog` → `/articles` sends `/blog/2024/hello` to `/articles/2024/hello`). `regex`: a Go (RE2) regular expression the whole decoded path must match, with `$1` in `to` for its first group. |
| `to` | A path on the site or an absolute address. |
| `to_record` | A page, as `collection:id`, picked in the admin from the collections with routes. The redirect follows its current address, so it never goes stale. |
| `locale` | **Language** in the admin: empty for every language (the default), or one of the content locales' codes, for a rule that applies only to requests in that locale. See [Languages](#languages). Ignored, and hidden in the admin, on a site with one language or none. |
| `status` | `301` (the default) or `308`, permanent; `302` or `307`, temporary; `410`, gone for good, with no target. |
| `source` | `manual`, or `automatic` for the ones Pannier adds. Read-only in the admin. |
| `force` | Apply even where the site has a page (exact rules only), to move a route the application owns. |
| `note` | Why the redirect exists. |

**When a rule is saved**, Pannier refuses one with neither or both of `to` and
`to_record` (unless it is a 410), a `from` or `to` that is not a path or address, a
`from` another rule already has for the same language (one rule for every language and
one per locale may share a `from`), a `locale` that is not one of the site's, a
regex Go cannot read, more regex rules than `Site.MaxRegexRedirects` (200: each is tried
on every missing page), `force` on a rule that is not exact, a prefix rule whose `to` is
under its `from`, and a loop: it follows `to` through the exact rules for up to ten hops
and refuses one that comes back ("This would send /c to /a to /b and back to /c."),
taking at each address the rule a visitor in that address's language would get, so two
rules for different languages are no loop. A
chain, a rule whose `to` is another rule's `from`, is allowed; the editor and
`pannier:doctor` point it out.

### Automatic redirects

When a record of a routed collection is published at a new address, Pannier adds a 301
from the old path to the record (`to_record`), in the publish's transaction and
changeset; in a collection without drafts, a save or a restore that changes the address
does the same. It compares the published copies, so a draft's slug may change as often
as it likes before it is published. Because the target is the record, renaming it three
times gives three redirects straight to the current page, never a chain, and an
automatic redirect from the record's new path is deleted, so renaming back leaves no
redirect over a page.

- **Locales.** Each locale the record has is compared on its own, and its redirect has
  that locale as its Language, so it never applies to another language's page at the
  same path: a French slug that changes adds a redirect from `/fr/articles/le-port` for
  French, and with German on a host of its own, a German page that moves from
  `/articles/hafen` gets a German redirect beside any English one from the same path. A
  collection that is the same in every language lives at the default locale's address,
  so its redirects are for the default locale. A locale the record has no translation
  in, whose page falls back to another language's text, is not a page of the record's
  (it is in no sitemap) and gets no redirect.
- **Redirects made before the Language field** were for every language. The
  `pannier:migrate` that adds the field gives each automatic one the locale of its
  address where that is certain: the default locale for a collection that is the same
  in every language, and otherwise the one locale whose site the path can be on, which
  is the case when the locales are under paths of one host (`/fr/...` is French, any
  other path the default locale). Where locales have hosts of their own, a path could
  be on any of them, so those redirects stay for every language, as they were; set
  their Language by hand if one should apply to one language only. Manual redirects
  are not changed.
- **The publish dialog** says "Publishing moves this page from /a to /b." in each locale
  that moves, with **Add a redirect from the old address** ticked; untick it to publish
  without one. In code, publish with `redirects.WithoutAuto(ctx)`.
- **Off.** `Site.AutoRedirects: new(false)` adds none; editors still add rules by hand.
- **Limits.** Only the record published moves. A route function that builds a path from
  another record (a parent's slug) moves that record's children too, and Pannier does not
  redirect them; code that moves records itself calls `pannier.RecordMoved` with each
  record's old and new paths, in the transaction of the move. Unpublishing or deleting a
  record adds nothing, and a redirect to a record that is not published answers 404
  until it is back.

### Languages

A request is in the locale whose host and path prefix fit it best, the same way the site
and a `to_record` target decide it: on a site with French under `/fr`, `/fr/shop` is
French and `/shop` English; with German on `https://example.de`, every path on that host
is German. A host that is none of the locales' (a local address, a proxy) counts as the
site's own.

- A rule with a Language is only considered for requests in that locale. Set one when
  the same path means different pages in different languages, as on a site with a
  domain per language: `/shop` → `/laden` for German beside `/shop` → `/store` for
  every language.
- Among rules that match equally (the same `from`, at the same step of the order
  below), the one for the request's locale wins over the one for every language.
- A `to_record` target is sent to the page's address in the request's locale.
- A chain is followed with the rules of the locale each address in it is in.

### On the site

A site the application renders answers with the rules **only where it would answer
404**: live content always wins, so a redirect never hides a published page and a broad
regex catches only addresses that were missing anyway. An exact rule with `force`
applies before the application's routes. The admin (`/admin`), the API (`/api`) and the
media files (`/storage`) are never redirected.

- Exact rules are looked up first (with the query string, then without), then the
  longest prefix rule, then the regex rules in the order they were made.
- A chain of exact rules is followed for up to five hops, so a visitor and a crawler get
  one redirect, to the end.
- A request's query string is kept unless the rule has one of its own.
- A redirect to a path never leaves the site: a `Location` never starts with `//` or
  `/\`, which browsers read as another host. A prefix or regex rule copies the request's
  path into its target, so `/old//evil.example` or `/old/%2Fevil.example` under a prefix
  rule `/old` → `/` is sent to `/evil.example`, on the site.
- 301 and 308 send `Cache-Control: public, max-age=86400`, so a mistake does not stay in
  browsers for ever; 302 and 307 send `no-cache`. A 410 shows the application's own 404
  page with the status 410.
- The rules are kept in memory: an exact rule is a map lookup, and 200 regex rules cost
  a few microseconds, only on a 404. They are reloaded after a write to the collection;
  with more than one server, a token in the cache store tells the others, which check
  it at most once a second, so production needs a shared cache store.

### For a front end elsewhere

```
GET /api/v1/seo/redirect?path=/blog/old-post        {"to": "https://example.com/articles/new", "status": 301, "force": false}, or 404
GET /api/v1/seo/redirect?path=/old&locale=de        the rule for German, or for every language; a page's address in German
GET /api/v1/seo/redirects                           {"data": [{from, match, to, to_record, status, force, locale}]}, with an ETag
```

The first is for a front end's not-found handler or edge middleware (apply a `force`
answer before your own routes); cache its answers. Without `locale`, the path is taken
as on the site's own host, so its prefix names the locale; a front end with a host per
language passes the locale of the host it serves. In the list, `locale` is `null` for a
rule for every language; apply a rule with one only on that locale's site, ahead of a
rule for every language from the same path. The second is for loading every
rule into a CDN or framework configuration at build time, refreshed by a webhook on the
redirects collection's `record.*` events. Both need read permission on the redirects
collection, which the Public role does not have unless you give it. See
[api.md](api.md#search-engines).

## Missing pages

After a move, the old addresses people and search engines still ask for are what needs
redirects. Pannier keeps a log of them beside the redirects: each path of the site that
answered **404 with no redirect**, how often, when it was first and last asked for, and where
from. Open it from the **Missing pages** button of the redirects' table, which shows how
many were asked for in the last seven days. **Create redirect** opens a new redirect with
the address and its language filled in; **Ignore** keeps a path out of the list (so it is
not listed again), and **Remove** deletes it, one at a time or for the rows you choose.
A row a prefix or regex rule now matches says **Redirected**, with a link to the rule.

```go
Site: pannier.Site{
	URL: os.Getenv("SITE_URL"),
	// NoMissingPages turns the log off.
	NoMissingPages: true,
}
```

It is kept **while the site is indexed** (production, or `Site.Index`), as `llms.txt` is, so
development and staging log nothing; the page says so. It needs `redirects.Collection()`,
whose table it stands beside: `pannier_missing_pages`, created by `pannier:migrate`.

**What is logged.** `GET` and `HEAD` requests the application answered 404 when no rule
matched, outside the admin, `/api`, `/storage`, Pannier's own routes (preview, form posts,
the agents' endpoint) and the Vite build directory (`/build`). A rule whose page is not
published still answers 404 and is logged; a 410 is not. Files are logged
(`/wp-content/uploads/2024/05/pool.jpg` is what a moved WordPress site most needs to find),
except the probes bots send every site: a `.php` file other than `/index.php`,
`/wp-admin/…`, `/wp-includes/…`, `/.env`, `/.git/…` and `/cgi-bin/…`. A path is stored as
redirects store `from`: without the trailing slash, percent-encoded, at most 512 bytes; a
longer one is not logged. The language is the request's, as redirects work it out.

**What is never stored.** No query string (it can hold an email address or a token), no IP
address, user agent, cookie or time of each hit. Of the referrer, only another site's host
(`www.google.com`) or the path of a page of this site ("Your page /our-rooms", a broken
link to fix), without its query. A path that looks like it holds something personal is not
logged at all: one with an `@` (an email address, a handle), or with a run of 20 or more
letters and digits that has both, as a token or a hash has (`/reset/3f9a0c…`), or with a
UUID, as a guest's own link to a booking has. Slugs and dates are logged. The table is left out of backups, since traffic fills it
again.

**What it costs.** A 404 writes nothing: each server adds hits up in memory and writes them
once a minute in one transaction, and once more when it stops, so a flood on one path is
one write a minute. Paths already in the log always count; new ones are limited, so a scan
cannot fill the database:

| Limit | Value (`pannier/redirects`) |
| --- | --- |
| New paths a minute, for the site | 60 (`MissingPagesPerMinute`) |
| New paths a minute, from one client address | 10 (`MissingPagesPerAddress`) |
| Rows | 5,000 (`MissingPagesMaxRows`); past it new paths are dropped and `pannier:doctor` says the log is full |
| Kept after a path was last asked for | 90 days (`MissingPagesRetention`) |

Each server applies the per-minute limits in memory as requests come, and the writes ask
the rate-limit store the forms use, shared by every server, before adding a path: the
client address's key holds a hash of it, never the address. The memory a server uses is
bounded too: the log's paths, a minute's new ones and a minute's addresses. With several
servers, two that count the same path add both counts. While a scan lasts, a real missing
page can be dropped for that minute; it is logged on its next hit. A cache or CDN in front
of the site answers repeated 404s itself, so counts are lower than the traffic, and a
headless site's 404s happen in its front end, which Pannier does not see.

**Pruning.** `pannier:missing-pages prune`, which the
scheduler runs daily at 03:55, deletes the rows not asked for in 90 days; while the log
holds more than 4,000 rows, those asked for once and not in the last week; and the rows a
redirect now matches. A row goes at once, in the same transaction, when a redirect is saved
for its exact path (by hand, through **Create redirect**, or by an automatic redirect or
`RecordMoved`), and when a page is published at it.

**Who may see it.** The redirects collection's permissions: read opens the page, create is
needed for **Create redirect** (the editor checks it again), delete for **Ignore** and
**Remove**. Removing rows records `missing_pages.removed`, with the count, in the audit log.
There is no API for it.

## In the admin

- The **Search engines** card sits at the end of the editor's main column. At its top, two
  previews as tabs. **Search result**: the site's name, the URL as
  `example.com › articles › slug`, the title and the description, at a desktop or a
  phone's width. **Shared link**: a generic card with the share image at 1.91:1, the
  host, and the title and description a shared link uses. The server works both out
  from the unsaved form with the same resolver as `_seo`, half a second after the last
  change and only while the card is on screen. It uses the locale in the address
  (`?locale=fr`), else the default.
- The title is measured against about 600 pixels and the description against about 920,
  with the characters counted beside them. Text past the width is shown faded. These are
  guidance, never validation: search engines set no limit and rewrite titles.
- The search title, description and share image are always open in the card. Under an
  empty one, what the page uses instead, and where it comes from ("From Title: …",
  "Suggested by the site" for a route's generator), with **Use suggestion**, which copies
  it into the field as an unsaved change you can undo. The shared-link fields show the
  same for theirs. A suggestion is offered only for a field your role may change.
- **Checks** under the previews: a short, fixed list of suggestions, each a sentence
  with what to do and a button to its field. None blocks a save or a publish, and there
  is no score. See [Checks](#checks).
- The **details rail** says **Search: n suggestions** (on its Details view, under
  Document). It counts the card's checks, and opens the Search engines card, in its tab,
  with the cursor on them.
- The **live preview column** ([docs/preview.md](preview.md)) shows the search result and
  the shared link too: choose **Search result** or **Shared link** beside its widths, and
  **The page** to go back to the site, which stays loaded underneath.
- The card, the rail and the column share one answer from the server: it is asked for
  while any of them is on screen, half a second after the last change.
- **Open on site** under More actions opens the published page, in the locale edited.
- When the site is not indexed, the preview says "This site asks search engines not to
  index it" in place of the record's own setting.
- **Publish** on a published page whose address changes first says where it moves, with
  a box for the redirect (see [Automatic redirects](#automatic-redirects)).
- A **redirect** picks its page from the collections with routes, shows its source
  without letting it change, and says when its target redirects again. Its
  **Language** is "Every language" or one of the content locales by name; the
  redirects table has a Language column and filter. Both are hidden on a site with one
  language or none.
- `pannier:doctor` lists each route: its pattern, or "a function", and what it suggests.

### Checks

| Check (`Site.Checks` name) | When |
| --- | --- |
| `title` | the page has no title of its own and no search title |
| `duplicate_title` | another published record of the collection, in this locale, has the same search title: written the same, or without one and with a title the template gives the same. Titles from a route's `Title` are not compared |
| `description` | no description and nothing to fall back to: search engines pick text from the page |
| `duplicate_description` | another published record, in this locale, has the same description: written the same, or falling back to a text field with the same start. Rich text and a route's `Description` are not compared |
| `share_image` | no share image after every fallback; one smaller than 1200×630; one without alt text |
| `alt_text` | an image in a media or rich text field without alt text. A rich text image marked **Decorative image** (stored as `alt: ""`, see [Decorative images](rich-text.md#images)) passes; the library keeps no empty alt text, so an image in a media field needs the library's |
| `hidden` | "Hide from search engines" on a page that is published, or will be once published |
| `canonical` | the canonical URL is another page (a note) |
| `url_change` | publishing (saving, in a collection without drafts) moves the page, and whether a redirect is added (a note) |
| `same_url` | another page with a pattern route has the same address, or a redirect leaves from it. Routes made by a function or from a tree's paths are not compared |

Turn any check off by name. Package `seo` names them (`seo.CheckTitle` …
`seo.CheckSameURL`), and `seo.Checks` lists them in the editor's order:

```go
Site: pannier.Site{Checks: map[string]bool{seo.CheckDuplicateDescription: false}},
```

An unknown name is refused at startup; `pannier:doctor` lists the checks turned off. The
checks read other records as you, so they only name pages you may read, and they leave
out fields your role may not see (ADR 0043).
