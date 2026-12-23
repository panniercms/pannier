# The local API

Pannier works two ways, and an application may use both at once.

- **Headless.** A front end in any language reads the REST API under `/api/v1`
  ([docs/api.md](api.md)). The front end is its own program, deployed on its own.
- **Monolithic.** The application that installs Pannier reads and writes content in its
  own process, with no HTTP, and renders its pages with Laravel Go views. One binary
  serves the admin, the API and the site.

This guide is about the second way. The local API is decided in
[ADR 0030](adr/0030-local-api-and-hooks.md); it is public API under
[ADR 0017](adr/0017-versioning-and-releases.md).

## One entry point

Pannier registers itself with Laravel Go's services, so any code with a request, or a
job's, listener's or command's `ctx`, finds it:

```go
cms := pannier.From(r) // or pannier.From(ctx)
```

`From` panics when the application does not list Pannier in `laravel.Options.Packages`,
because that is a mistake in the application's setup. Code that holds the value already
(`content.Pannier` in the reference app) may use it directly, as tests that build a
Pannier without an application do.

## As whom

Every read or write names who is acting. There is no default: Payload's (skip access)
leaks private fields and drafts through queries built from user input, and a guest
default would turn a site into 403s the day someone unticks "Public: read articles".

| Call | Acts as | Permissions | Drafts | Writes | For |
| --- | --- | --- | --- | --- | --- |
| `cms.Site()` | the site | none checked: reads anything published | no | refused | the application's own public pages |
| `cms.Public()` | a visitor without a token | the Public role, private fields and `_created_by`/`_updated_by` hidden | no | refused | "exactly what the public API shows" |
| `cms.Viewer(r)` | the user signed in to the admin, else a visitor | their role, as in REST | with "Read drafts" | as their role allows | previews, pages for signed-in users |
| `cms.As(p)` | any principal | `p`'s role | if the role may | if the role may | jobs that act for a known user |
| `cms.System(name)` | Pannier itself | none | yes | yes | commands, imports, seeders, hooks |

- **`Site`** is a monolith's normal reader. It reads as the system under the actor name
  "Site", so private fields are included: the application's own templates decide what a
  page shows. It cannot read working copies and cannot write, so a template bug can
  neither show a draft nor change content.
- **`Viewer`** reads the admin's session itself; pass the request. A route needs no
  extra middleware. In a job, attach a user with `auth.WithUser` or use `As`.
- **`System`** writes are recorded in the version history as made by the system, under
  the name you give (`System("Nightly import")`).

## Queries

`Collection(name)` returns a query. Every method returns a new query and leaves the one
it was called on unchanged, so a base query may be kept in a variable and shared.

```go
q := cms.Site().Collection("articles").
	Where("tags.name", pannier.Eq, "News").
	Where("date", pannier.Gte, time.Now().AddDate(0, -1, 0)). // a time.Time, not text
	Expand("author", "cover", "tags").
	Fields("title", "slug", "date", "cover", "author.name", "tags.name").
	Sort("-_first_published_at"). // newest first; system keys start with "_"
	Limit(10)

page, err := q.List(ctx)   // pannier.Page: Items, Total, Limit, Offset; Pages(), HasMore()
one, err := q.First(ctx)   // the first match, or an error that is store.ErrNotFound
rec, err := q.Get(ctx, id) // by ID, with Expand, Fields and Draft
for rec, err := range q.All(ctx) { … } // every match, 100 at a time: sitemaps, feeds

settings, err := cms.Site().Single("settings").Get(ctx)
settings, err = cms.System("Import").Single("settings").Locale("de").Update(ctx, values)
```

The options are the REST API's, and go to the same store code:

| Query | REST |
| --- | --- |
| `Where("slug", pannier.Eq, v)` | `filter[slug]=v` |
| `Where("date", pannier.Gte, t)` | `filter[date][gte]=…` |
| `Where("_updated_at", pannier.Gte, t)` | `filter[_updated_at][gte]=…` |
| `Where("_first_published_at", pannier.Null, true)` | `filter[_first_published_at][null]=true` |
| `Expand("author", "cover")` | `expand=author,cover` |
| `Fields("title", "author.name")` | `fields=title,author.name` |
| `Sort("-_first_published_at")` | `sort=-_first_published_at` |
| `Limit(10)`, `Offset(20)` | `limit=10&offset=20` |
| `Search("engine")` | `search=engine` |
| `Draft(true)` | `draft=true` |

So the operator table, path rules, limits (20 conditions, 10 expansions, 3 hops),
permission checks and error messages are the API's (ADR 0023). A mistake is the same
`*store.InvalidError`, keyed by the parameter the API would have used, such as
`filter[tags.name]`.

- **Operators** are constants: `Eq`, `Ne`, `In`, `Nin`, `Lt`, `Lte`, `Gt`, `Gte`,
  `Contains`, `Starts`, `Null`, `Any`, `All`, `None`. Conditions are joined with AND;
  there is no OR, as in the API.
- **Values are Go values**: strings, integers, floats, booleans, `time.Time` (sent as
  UTC RFC 3339, or `2006-01-02` for a date field), anything with a `String` method, and
  slices of these for `In`, `Nin`, `Any`, `All` and `None`. `Null` takes `true` (empty)
  or `false` (set).
- **Get** uses `Expand`, `Fields` and `Draft`; `Where`, `Sort`, `Limit` and `Offset` do
  not apply. **All** ignores `Limit` and `Offset`.
- **Records are maps** (`store.Record`), exactly what REST returns: times are RFC 3339
  text, rich text is a `*richtext.Node`, expanded fields hold records. Templates read
  them as `{{.title}}`.

### Pagination

Offset-based, as the store is. Laravel Go's paginator is one line away; Pannier's API
carries no framework type:

```go
page := r.Page(10)
list, err := q.Limit(page.Size).Offset(page.Offset()).List(r)
paginator := pagination.New(list.Items, list.Total, page)
```

### Writes

For an actor that may write, a query also writes, with the store's names and rules:
`Create`, `Update`, `Delete`, `Publish`, `Unpublish`, `Schedule`, `CancelSchedule`,
`Restore` and `Duplicate` ([docs/duplicating.md](duplicating.md)); `Content.Upload` adds a file to the media library (`pannier.UploadedFile`
turns a request's upload into one), and `Content.Media()` has `List`, `Get`, `Update`,
`Delete` and `Versions` for its items. `Versions` on a query lists a record's versions.
`Content.Submit(ctx, "contact", answers)` stores a submission to a form, for an import or a
form of your own. Comments have `Comments`, `Comment`, `Reply`,
`EditComment`, `DeleteComment`, `ResolveThread` and `ReopenThread`
([docs/comments.md](comments.md)). Review workflows have `Review`, `MoveStage`, `Approve`,
`RequestChanges` and `WithdrawReview` on a query, and `Content.Workflows()` with `List`,
`Get`, `Create`, `Update`, `Delete` and `Waiting` ([docs/workflows.md](workflows.md)). Every write goes through the same path as the API's:
permission, validation, database checks, the write and its version, in one transaction.
Several writes in one transaction use Laravel Go's `db.Transaction(ctx, …)`; each call
joins it.

```go
imported, err := cms.System("Nightly import").Collection("articles").
	Create(ctx, map[string]any{"title": "From the feed", "_publish": true})
```

`Create` takes `store.CreateOptions` for writes an application makes for a visitor
([applications.md](applications.md#writes-from-the-site)): `IdempotencyKey`, so a form sent
twice returns the first record rather than making a second, and `Owner`, the user who
owns the new record, which `System` may set for anyone:

```go
booking, err := cms.System("Booking page").Collection("bookings").
	Create(r, values, store.CreateOptions{IdempotencyKey: in.Key, Owner: guestID})
```

## Typed records

Records are maps, and need no generation step. An application that wants the
compiler to check field names asks for Go types next to its collections:

```bash
go run . pannier:generate --go content/types_gen.go          # writes the file
go run . pannier:generate --go content/types_gen.go --check  # CI: fails when it is missing or out of date
```

`--go` writes only the Go file (without it the command writes the OpenAPI document
and the TypeScript types, as before). The package is that of the other Go files in
the file's directory; `--go-package name` sets it. Commit the file and run the
`--check` line in CI or a test; `pannier:doctor` also warns when a generated file under
the directory it runs in no longer matches the collections. The file depends only on
`pannier`, `richtext` and the standard library, so a stale one still compiles.

```go
// Code generated by pannier:generate. DO NOT EDIT.

type Article struct {
	pannier.Meta    // ID, Version, CreatedAt, UpdatedAt, CreatedBy, UpdatedBy (JSON: id, _version, …)
	pannier.Drafted // Status, PublishedVersion, PublishedAt, FirstPublishedAt, Schedule (collections with drafts)
	Title       string                   `json:"title"`
	Slug        string                   `json:"slug"`
	Cover       pannier.Ref[pannier.Media] `json:"cover"`
	Body        *richtext.Node           `json:"body"`
	Date        *time.Time               `json:"date"`
	Author      pannier.Ref[Author]       `json:"author"`
	Tags        pannier.Refs[Tag]         `json:"tags"`
}

func (Article) CollectionName() string { return "articles" }
```

Read them with `pannier.Of[T]`, which takes a reader and has the query's methods. Its
reads return `T` (`List` returns a `pannier.TypedPage[T]`):

```go
article, err := pannier.Of[content.Article](cms.Site()).
	Where("slug", pannier.Eq, slug).
	Expand("author", "cover").
	First(ctx)
// article.Title is a string; article.Author.Value is a *content.Author

settings, err := pannier.Of[content.SiteSettings](cms.Site()).First(ctx) // a single collection
```

Each record is decoded through its JSON form, so a typed record holds exactly what
REST returns. Written back as JSON it gives REST's JSON again for every field that is
set; an empty text field is written as `""` rather than `null`, and `_status`,
`_published_version`, `_schedule`, `_created_by` and `_updated_by` are left out when
empty. A read as a visitor (`Public`, or `Viewer` with nobody signed in) has no
`_created_by` or `_updated_by`, so `CreatedBy` and `UpdatedBy` are nil there. A field added after the
file was generated is ignored; a field whose kind changed is an error that says to
generate the file again.

| Field kind | Go type |
| --- | --- |
| text, long text, slug, email, URL, colour | `string` |
| select | a string type with a constant per option (`ArticleStatusDraft`) |
| integer | `*int64` |
| decimal | `pannier.Decimal`: exact text such as `"19.90"`, never a float; `Rat()` to calculate |
| boolean | `*bool` |
| date | `*pannier.Date` (`Year`, `Month`, `Day`; written `2006-01-02`) |
| date and time | `*time.Time` |
| rich text | `*richtext.Node` |
| JSON | `json.RawMessage` |
| relation, media | `pannier.Ref[T]`: `ID`, and `Value *T` when the read expanded it |
| many-to-many | `pannier.Refs[T]`, with `IDs()` and `Values()` |
| group | a slice of an item struct (`PageFaqItem`, with `Key`) |
| blocks | a slice of an item struct with `Key`, `Type` and one pointer per block type (`PageSectionsItem`) |

A media field is a `pannier.Ref[pannier.Media]`; the view functions take it, expanded,
as they take a map. A block is one struct wherever it is used (`HeroBlock`). In a blocks
item exactly one pointer is set, the one `Type` names, so a view picks the template
with `{{with .Hero}}`. Names follow Go style (`image_url` is `ImageURL`); a field whose
Go name is taken (`meta`, `key` in an item) gets `Field` added (`MetaField`).

In a view, a `Ref` is a struct, which a template's `with` always enters, so test what
it holds: `{{with .Author.Value}}{{.Name}}{{end}}`,
`{{with .Cover.Value}}<img src="{{variant . "card"}}">{{end}}`,
`{{range .Tags.Values}}{{.Name}}{{end}}`.

Writes take a map, as REST does, so a write names only the fields it changes; values
may be generated types, and are sent as their JSON form, with an expanded `Ref` as its
ID. They return the typed record:

```go
page, err := pannier.Of[content.Page](cms.System("Import")).Create(ctx, map[string]any{
	"title":    "Contact",
	"sections": []content.PageSectionsItem{{Hero: &content.HeroBlock{Heading: "Write to us"}}},
})
```

`Date`, `Decimal`, a `Ref` (its ID) and a select's type are also `Where` values.

## Errors

`store.ErrNotFound`, `*store.InvalidError`, `*store.DeniedError` and
`*store.ConflictError` have a `StatusCode` method (404, 422, 403 and 409), so a handler
needs no mapping:

```go
article, err := q.First(r)
if err != nil {
	return web.Fail(err) // 404 for an unknown slug, 403 without "Read drafts"
}
```

## Rendering on the server

### View functions

Pannier adds these functions to every view. Their names and behaviour are public API.

| Function | Gives |
| --- | --- |
| `{{richtext .body}}` | rich text as HTML, safely escaped; inline images at their original size |
| `{{richtext .body "content" "content_2x"}}` | inline images from the first preset's variant, with a `srcset` of all |
| `{{variant .cover "card"}}` | the URL of a media item's variant in a preset |
| `{{srcset .cover "card" "card_2x"}}` | a `srcset` of its variants, by width |
| `{{focal .cover}}` | its focal point as a CSS `object-position`, such as `30% 65%` |
| `{{seo .SEO}}` | the head tags for search engines and shared links, from a record's `_seo` or `Content.SEOPage`; see [seo.md](seo.md) |
| `{{range menu "main"}}` | the entries of the menu with that key, in the view's language, with `Current` and `Active` for the page being rendered; see [menus.md](menus.md) |
| `{{str "read_more"}}` | a site string in the view's language, its placeholders filled from name and value pairs: `{{str "by_author" "author" .name}}`; see [strings.md](strings.md) |
| `{{localdate .arrival "day"}}` | a date in the view's language, in one of seven styles; see [localisation.md](localisation.md#dates-in-each-language) |
| `{{localroute "room" "slug" .slug}}` | `route`, to the route `LocalizedRoutes` registered for the view's language; see [localisation.md](localisation.md#routes-in-each-language) |

The view's language is `pannier.LocaleOf(ctx)`: on a page, the locale of its address; in a
job or an email, Laravel Go's current language
([localisation.md](localisation.md#the-current-language)).

A media field must be expanded. An empty one gives `""`, so a view may use the functions
outside a `{{with}}`. A file Pannier cannot resize (an SVG, a PDF) has no variants and
gives its original. A preset name that does not exist fails the render, so a typo shows
up in a test rather than as a broken image.

### In Go

- `cms.Site().Menu(r, "main")` returns a menu's entries (`[]menus.Item`, from
  `pannier/menus`) in the current language (`pannier.LocaleOf`), and `MenuIn(ctx, key, locale)` in another; `item.Active(r.Request)`
  says whether the entry or one under it is the current page ([menus.md](menus.md)).
- `cms.Site().String(r, "read_more")` returns a site string in the current language,
  `StringIn(ctx, name, locale)` in another, read once per request ([strings.md](strings.md)).
- `pannier.LocaleOf(ctx)` is the site's locale of the current language,
  `pannier.RouteName(ctx, locale, name)` a route's name in a locale, and `i18n.FormatDate`
  writes a date in one ([localisation.md](localisation.md#pages-in-each-language)).
- `pannier.MediaOf(record["cover"])` returns a `pannier.Media` with `Variant(preset)`
  (`URL`, `Width`, `Height`), `Srcset(presets...)` and `ObjectPosition()`.
- `richtext.HTMLWith(doc, richtext.Options{ImagePreset: "content", Srcset: []string{"content",
  "content_2x"}, Sizes: "(min-width: 48rem) 42rem, 100vw"})` writes inline images from a
  preset's variant. `richtext.HTML` is unchanged.
- `cms.Mail().Status(r)`, `Test(ctx, to)` and `Log().Status(pannier.MailLogFailed).Get(ctx)`
  read how the site sends email, send a test and query the email log, checking the Mail
  permission as the admin does; `cms.As(p).Mail()` or `cms.System(name).Mail()` for
  another principal ([mail.md](mail.md#events-and-the-local-api)).
- `cms.Webhooks()` (as the person signed in) or `cms.System(name).Webhooks()` lists,
  creates (returning the secret once), changes, pauses, resumes and deletes webhooks,
  rotates secrets, sends tests, redelivers and reads the delivery log, checking
  `@webhooks` as the admin does ([webhooks.md](webhooks.md#the-local-api)).

## A worked example

The reference app in `app/` renders a small site this way: `/articles`, `/articles/{slug}`
and `/pages/{slug}`. The routes:

```go
// app/routes/web.go
func Web(route *routing.Router, cfg *config.Config) {
	route.Get("/articles", articles.Index).Name("articles.index")
	route.Get("/articles/{slug}", articles.Show).Name("articles.show")
	route.Get("/pages/{slug}", pages.Show).Name("pages.show")
}
```

The list, newest first, ten to a page, optionally by tag. `_first_published_at` does not
move when an article is published again, so fixing a typo does not bring it to the top:

```go
// app/handlers/articles/articles.go
func Index(r *web.Request) *web.Response {
	page := r.Page(10)
	q := pannier.From(r).Site().Collection("articles").
		Expand("cover", "author", "tags").
		Sort("-_first_published_at").
		Limit(page.Size).Offset(page.Offset())
	if tag := r.URL.Query().Get("tag"); tag != "" {
		q = q.Where("tags.name", pannier.Eq, tag)
	}
	list, err := q.List(r)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("articles.index", pagination.New(list.Items, list.Total, page))
}
```

The reference app goes one step further: each article shows its `date`, or else
`_first_published_at`, and the list is in the order of that shown date. A sort takes one
key, so `newestFirst` reads every article's ID and two dates with `All`, orders them in Go
(ties by ID, newest created first), and reads the page's articles by ID.

One article, with a preview of the working copy for a signed-in editor:

```go
func Show(r *web.Request) *web.Response {
	reader := pannier.From(r).Site()
	preview := r.URL.Query().Has("preview")
	if preview {
		reader = pannier.From(r).Viewer(r) // their role must have "Read drafts"
	}
	article, err := reader.Collection("articles").
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover", "tags").
		Draft(preview).
		First(r)
	if err != nil {
		return web.Fail(err) // 404 for an unknown or unpublished slug, 403 without "Read drafts"
	}
	return web.View("articles.show", article)
}
```

```html
{{/* resources/views/articles/show.html */}}
<article>
    <h1>{{.title}}</h1>
    {{with .cover}}
        <img src="{{variant . "card"}}" srcset="{{srcset . "card" "card_2x"}}"
             style="object-position: {{focal .}}" alt="{{.alt}}" width="800" height="450">
    {{end}}
    {{with .author}}<p class="byline">By {{.name}}</p>{{end}}
    <div class="prose">{{richtext .body "content"}}</div>
    {{range .tags}}<a href="{{route "articles.index" "tag" .name}}">{{.name}}</a>{{end}}
</article>
```

A page built from blocks expands what is inside its sections in the same read, and the
view picks a template by each item's `_type`:

```go
page, err := reader.Collection("pages").
	Where("slug", pannier.Eq, r.PathValue("slug")).
	Expand("sections.image", "sections.images.image", "sections.articles", "sections.articles.cover").
	First(r)
```

```html
{{range .sections}}
    {{if eq ._type "hero"}}{{template "hero" .}}
    {{else if eq ._type "text"}}<section class="prose">{{richtext .body "content"}}</section>
    {{end}}
{{end}}
```

`/articles/{slug}` reads the article with `pannier.Of[content.Article](reader)` into the
type in `app/content/types_gen.go`, and its view reads `{{.Title}}`,
`{{with .Author.Value}}{{.Name}}{{end}}` and `{{richtext .Body "content"}}`; the other
pages read maps. `TestTheGoTypesAreUpToDate` runs `pannier:generate --go … --check`.

The full handlers, views and their feature tests are in `app/handlers`,
`app/resources/views` and `app/tests/feature/site_test.go`.

## Headless or monolithic?

| | Headless (REST) | Monolithic (local API) |
| --- | --- | --- |
| Front end | any language, deployed on its own | Go templates in the same binary |
| Reads | HTTP, cached by a CDN | function calls, no network |
| Who reads | a token's role or the Public role | `Site`, `Public`, `Viewer`, `As` or `System` |
| Unticking "Public: read" in the admin | the front end loses access | `Site` pages keep working |
| Preview | the front end sends a token with "Read drafts" | `?preview` and the editor's admin session |

Both read through the same store with the same options, so a site may start monolithic
and move a part to a separate front end later, query by query.

## See also

- **Hooks** around writes, with names, `Ops` filters, `BeforeCommit` and events:
  [hooks.md](hooks.md).
- **Applications**: data collections, rules, sequences and repeat-safe creates
  ([applications.md](applications.md)).
- **Localisation**: `Locale(code)`, `Fallback(false)` and `DeleteLocale`
  ([localisation.md](localisation.md)). Localized many-to-many fields are not
  supported yet.
