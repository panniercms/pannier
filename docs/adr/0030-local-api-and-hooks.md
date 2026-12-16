# 30. The local API and hooks

Status: Accepted, 2026-12-08. Builds on [ADR 0002](0002-library-first-with-a-reference-app.md),
[ADR 0003](0003-collections-are-runtime-values.md),
[ADR 0016](0016-extension-points.md) and [ADR 0023](0023-delivery-api.md).

## Context

Pannier should work two ways:

- **Headless.** A front end in any language reads `/api/v1`. This works today.
- **Monolithic**, as Payload does it: the application that installs Pannier reads and writes
  content in its own process, with no HTTP, for example to render its own pages with
  Laravel Go views. And it adds behaviour with hooks, the way WordPress sites and Payload
  apps do.

What exists for the second way:

- `Pannier.Store()` returns the `*store.Store`. Every method takes an `access.Principal`,
  so in-process code already goes through permissions, validation and versions
  (`List`, `Get`, `Create`, `Update`, `Delete`, `Publish`, `Unpublish`, `SetSchedule`,
  `Restore`, media calls). `ListOptions` and `ReadOptions` carry ADR 0023's filters,
  `expand`, `fields` and `draft`. The reference app's seeders use it.
- `access.SystemPrincipal(name)` skips the roles, and `access.GuestPrincipal()` is the
  anonymous caller.
- `Config.Hooks` with `BeforeWrite` (in the write's transaction, may change values or stop
  the write) and `AfterWrite` (after the commit), for records only, with `Event.Op` telling
  create, update, delete, publish and unpublish apart (ADR 0016, ADR 0024).
- `richtext.HTML` renders a document safely; media items carry `url`, `variants` and
  `focal_point` (ADR 0026).

What is missing for comfortable monolith use:

1. **An entry point people can find.** A handler has to reach a package variable
   (`content.Pannier.Store()`), build a principal by hand and know which store method takes
   which options struct. `store` is documented as Pannier's internals, not as the API an
   application writes against.
2. **A query that reads like the REST API.** `store.Filter{Path, Op, Values []string}`
   takes text, so Go code formats times and numbers itself.
3. **A clear answer to "as whom?"** Today the choice is a role-checked principal or the
   all-powerful system. A site's own pages need a third: read what is published, whatever
   the role matrix says, and nothing else.
4. **Typed records.** Records are `map[string]any` (ADR 0003). Templates cope; Go code
   gets no compile-time field names, and `record["body"].(*richtext.Node)` is easy to get
   wrong.
5. **Rendering helpers** for images (a preset's URL, `srcset`) and rich text with
   variants, callable from views.
6. **Errors that map to statuses** without a switch in every handler.
7. **Hooks with gaps**: none for media, scheduling or sign-in; `AfterWrite` runs before the
   commit when the caller's `ctx` is already in a transaction (documented in
   `store.Hooks`); no way to run code inside the transaction once the record has its ID; no
   names in logs; no events a webhook system or a queue can reuse.

The hook vocabulary is public API the day a site depends on it (ADR 0017), and the event
list will be reused by webhooks (Milestone 2), so both are decided once, here.

### Prior art

From the projects' documentation as I know it; not re-checked for this draft.

**WordPress** has two kinds of hook, both named by strings in one global registry:
*actions* (`do_action('save_post', $id, $post)`; listeners added with
`add_action(name, callback, priority, accepted_args)`) for side effects, and *filters*
(`apply_filters('the_content', $html)`) where each callback returns the changed value.
Priorities are integers (default 10); ties run in the order added; removing a callback
needs the same callback and priority. Any plugin may add new hook names for others. It is
what made the plugin ecosystem possible, and also what makes WordPress hard to reason
about: any plugin can change any output, arguments are untyped, a typo in a name silently
does nothing, and the order between plugins is settled by priority numbers.

**Payload** puts typed hook arrays in the configuration:

| Level | Hooks |
| --- | --- |
| Collection | `beforeOperation`, `beforeValidate`, `beforeChange`, `afterChange`, `beforeRead`, `afterRead`, `beforeDelete`, `afterDelete`, `afterOperation`, `afterError` |
| Auth collection | `beforeLogin`, `afterLogin`, `afterLogout`, `afterMe`, `afterRefresh`, `afterForgotPassword`, `me`, `refresh` |
| Field | `beforeValidate`, `beforeChange`, `afterChange`, `afterRead`, `beforeDuplicate` |
| Global (single document) | `beforeValidate`, `beforeChange`, `afterChange`, `beforeRead`, `afterRead` |

Hooks run in array order, receive the request (and with it the transaction), and pass a
shared `context` object to break loops. Its local API (`payload.find({collection, where})`)
skips access control unless the caller passes `overrideAccess: false`, which is convenient
and a known source of leaks when user input reaches a query.

**Laravel Go** (v0.2.0, `docs/models.md`, `docs/events.md`) already has the same split this
ADR proposes: model hooks (`Creating`, `Updating`, `Deleting`) run in the write's
transaction and may change values or abort; model events (`model.Created[M]` …) are
dispatched after the outermost commit and discarded on rollback; listeners may be queued
(`laravel.ListenQueued`, with retries and debouncing) and muted (`event.Muted(ctx)`).

## Decision

### 1. The local API

#### One entry point

`Register` adds the `*Pannier` to Laravel Go's services (`app.Services(g)`), so any code with
a request, a job's or a command's `ctx` finds it:

```go
cms := pannier.From(ctx) // laravel.ServicesOf[*pannier.Pannier](ctx)
```

A program that holds the value already (`content.Pannier`) may use it directly. Tests that
build a Pannier without an application use the value too.

#### As whom: readers, and no default

Every read or write names who is acting. There is no implicit default, because each default
is wrong somewhere: Payload's (skip access) leaks, and a guest default breaks a site whose
admin has not made a collection public. These constructors return a `*pannier.Content`,
a view of the content as one principal sees it:

| Call | Acts as | Permissions | Drafts | Writes | For |
| --- | --- | --- | --- | --- | --- |
| `cms.Site()` | the site | none checked: reads anything published | no | refused | the application's own public pages |
| `cms.Public()` | `access.GuestPrincipal()` | the Public role, private fields hidden | no | refused | "exactly what the public API shows" |
| `cms.Viewer(ctx)` | the signed-in Pannier user (admin session), else the guest | their role, as REST | with `preview` | as their role allows | previews, pages for signed-in users |
| `cms.As(p)` / `cms.System(name)` | any principal / the system | as `p` / none | opt-in | allowed | jobs, imports, hooks, commands |

`Site()` is the monolith's normal reader. It skips the matrix, as Payload's local API does,
so unticking "Public: read articles" in the admin changes the REST API but cannot take the
application's pages down. Unlike `System`, it cannot write and cannot read working copies,
so a template bug can neither change content nor show a draft. It is a flag on `Content`,
not a new `access.PrincipalKind`; reads are made as `System` with the actor name "Site".

#### Queries

`Content.Collection(name)` returns a `*pannier.Query`. Every method returns a new query, so a
base query can be kept in a variable and shared between goroutines.

```go
q := cms.Site().Collection("articles").
	Where("tags.name", pannier.Eq, "News").
	Where("published_at", pannier.Gte, time.Now().AddDate(0, -1, 0)). // a time.Time, not text
	Expand("author", "cover", "tags").
	Fields("title", "slug", "cover", "author.name", "tags.name").
	Sort("-published_at").
	Limit(10)

page, err := q.List(ctx)      // pannier.Page: Items []store.Record, Total, Limit, Offset
one, err := q.First(ctx)      // the first match, or an error that is store.ErrNotFound
rec, err := q.Get(ctx, id)    // by ID, with Expand and Fields
for rec, err := range q.All(ctx) { … } // every match, a page of 100 at a time (sitemaps, feeds)
settings, err := cms.Site().Single("settings").Get(ctx)
```

- **Same options, same code.** The query builds `store.ListOptions`/`store.ReadOptions`
  and calls the store, so ADR 0023's operator table, path rules, limits (20 conditions,
  10 expansions, 2 hops), permission checks and error messages are the REST API's, from
  `store/filter.go` and `store/expand.go`. A mistake is the same `*store.InvalidError`
  keyed by `filter[tags.name]`.
- **Typed values.** `Where(path, op, values ...any)` accepts strings, integers, `bool`,
  `time.Time` (sent as UTC RFC 3339, or `2006-01-02` for a date field), and slices for `In`,
  `Nin`, `Any`, `All`, `None`. It formats them to the text the store parses, so a value is
  normalised exactly once, in one place. The operators are constants of type `pannier.Op`
  matching `store.FilterOperators`; an operator added to the table gets a constant.
- **No OR**, as in REST (ADR 0023, question 4). When REST gains it, the query gains it.
- **Draft.** `.Draft(true)` reads working copies; it needs `preview` (always allowed for
  `System`, refused for `Site` and `Public`).
- **Locale.** There is none yet: localisation is in "Later" on the roadmap. When it lands,
  REST and the query get it together, as one option, because both build the same
  `store.ListOptions`.
- **Pagination** is offset-based, as the store is. `Page` adds `Pages()` and `HasMore()`.
  Laravel Go's paginator stays in the application, one line away
  (`pagination.New(page.Items, page.Total, r.Page(10))`), so Pannier's public API carries no
  framework type (the brief's rule). Cursor pagination waits for the store to have it.

Writes are thin wrappers with the same names and semantics as the store:
`Create`, `Update`, `Delete`, `Publish`, `Unpublish`, `Schedule`, `Restore`, `Upload`.
Several writes in one transaction use Laravel Go's `db.Transaction(ctx, …)`; store calls
already join a transaction in `ctx` (one changeset each; `version.InChangeset` for one).

#### Typed records: `pannier:generate go`

ADR 0003 keeps records as maps inside Pannier. The application may ask for Go types next to
the TypeScript ones, generated from the same registry by a new `gogen` package beside
`tsgen`:

```bash
go run . pannier:generate --go content/types_gen.go --go-package content
go run . pannier:generate --check   # CI: fails when any generated file is out of date
```

```go
// Code generated by pannier:generate. DO NOT EDIT.

type Article struct {
	pannier.Meta                                  // ID, Version, CreatedAt, UpdatedAt, CreatedBy, UpdatedBy
	pannier.Drafted                               // Status, PublishedVersion, PublishedAt (collections with drafts)
	Title       string                           `json:"title"`
	Slug        string                           `json:"slug"`
	Cover       pannier.Ref[pannier.Media]         `json:"cover"`  // an ID, or the item when expanded
	Body        *richtext.Node                   `json:"body"`
	PublishedAt *time.Time                       `json:"published_at"`
	Author      pannier.Ref[Author]               `json:"author"`
	Tags        pannier.Refs[Tag]                 `json:"tags"`
}

func (Article) CollectionName() string { return "articles" }

type PageSection struct { // one blocks item: exactly one pointer is set
	Key      string           `json:"_key"`
	Type     string           `json:"_type"`
	Hero     *PageSectionHero `json:"-"`
	Text     *PageSectionText `json:"-"`
	…
}
```

- Mapping: text-like kinds → `string`; integer → `*int64`; decimal → `string` (exact, as REST
  sends it); boolean → `*bool`; date → `*pannier.Date`; date-time → `*time.Time`; rich text →
  `*richtext.Node`; JSON → `json.RawMessage`; relation and media → `pannier.Ref[T]`
  (`ID string`, `Value *T` when expanded); many-to-many → `pannier.Refs[T]`; group → a slice of
  a generated struct; blocks → a slice of a struct with one pointer per block type, which
  templates can use with `{{with .Hero}}` (Go templates cannot pick a template by a value).
  Pointers mark nullable scalars where the zero value means something.
- Typed reads start from a generic function, because Go methods cannot take type
  parameters. `pannier.Of[T](reader)` returns a `*pannier.TypedQuery[T]` with the same methods
  as `Query`, whose reads return `T`; `T` names its collection with `CollectionName()`:

  ```go
  article, err := pannier.Of[content.Article](cms.Site()).Where("slug", pannier.Eq, slug).Expand("author").First(ctx)
  // article.Title is a string; article.Author.Value is a *content.Author when expanded
  ```

  The first version decodes through the record's JSON encoding, so a typed record is
  exactly what REST returns; a direct decoder can replace it later without changing the API.
- The generated file depends only on `pannier`, `richtext` and the standard library, so a
  stale file still compiles after a schema change, and regeneration never breaks the build
  it runs in. `pannier:doctor` warns when it is out of date.
- Maps stay first-class: templates read `{{.title}}` from a `store.Record` with no
  generation step, and the admin, REST and hooks keep using maps.

#### Rendering on the server

- **Media.** `pannier.Media` (the typed media item) has `Variant(preset) pannier.Variant`
  (`URL`, `Width`, `Height`), `Srcset(presets ...string) string` and `ObjectPosition()`
  (from the focal point). For maps, the same functions take a `store.Record`.
- **Rich text.** `richtext.HTML` stays as it is. `richtext.HTMLWith(doc, richtext.Options{
  ImagePreset: "content", Srcset: []string{"content", "content_2x"}})` writes inline images
  from a preset's variant with a `srcset`, instead of the original.
- **View functions.** `Register` adds four functions with `app.ViewFuncs`, so every view can
  call them: `richtext` (renders a `*richtext.Node` or the map form, `template.HTML`),
  `variant` (a preset's URL), `srcset` and `focal`. Their names and behaviour are public API.

#### Errors

`store.ErrNotFound`, `*store.DeniedError`, `*store.InvalidError` and `*store.ConflictError`
gain a `StatusCode() int` method (404, 403, 422, 409). Laravel Go's `web.Fail(err)` then
answers with the right status in an application handler, with no mapping code, and the
store still imports nothing from the HTTP layer (the method is a plain `int`). The sentinel
`ErrNotFound` becomes a value of an unexported type, so `errors.Is` keeps working.

#### An application route and view

```go
// app/routes/web.go
func Web(route *routing.Router, cfg *config.Config) {
	route.Get("/articles", articles.Index).Name("articles.index")
	route.Get("/articles/{slug}", articles.Show).Name("articles.show")
}
```

```go
// app/handlers/articles/articles.go
package articles

import (
	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
)

// Index lists published articles, newest first, ten to a page, optionally by tag.
func Index(r *web.Request) *web.Response {
	page := r.Page(10)
	q := pannier.From(r).Site().Collection("articles").
		Expand("cover", "author").
		Sort("-published_at").
		Limit(page.Size).Offset(page.Offset())
	if tag := r.URL.Query().Get("tag"); tag != "" {
		q = q.Where("tags.name", pannier.Eq, tag)
	}
	list, err := q.List(r)
	if err != nil {
		return web.Fail(err) // a bad tag value is a 422, a database error a 500
	}
	return web.View("articles.index", pagination.New(list.Items, list.Total, page))
}

// Show renders one article. An editor signed in to the admin may add
// ?preview to see the working copy; everyone else gets the published one.
func Show(r *web.Request) *web.Response {
	reader := pannier.From(r).Site()
	if r.URL.Query().Has("preview") {
		reader = pannier.From(r).Viewer(r) // their role must have "Read drafts"
	}
	article, err := reader.Collection("articles").
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover", "tags").
		Draft(r.URL.Query().Has("preview")).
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
             alt="{{.alt}}" width="800" height="450">
    {{end}}
    {{with .author}}<p class="byline">By {{.name}}</p>{{end}}
    <div class="prose">{{richtext .body}}</div>
    {{range .tags}}<a href="{{route "articles.index" "tag" .name}}">{{.name}}</a>{{end}}
</article>
```

With generated types the handler calls `pannier.Of[content.Article](reader)` and the view
reads `{{.Title}}`, `{{with .Author.Value}}{{.Name}}{{end}}` and `{{richtext .Body}}`.

The reference app gets these two pages (and a `/pages/{slug}` page that renders blocks), so
the monolith path is tested end to end, as ADR 0016 requires of every extension point.

#### What is public, and the promise

Public API under ADR 0017, from the release that ships each phase: `pannier.From`, the
`Content` constructors and their rules (the table above), `Query` and its methods, `Op`
constants, `Page`, `Ref`, `Refs`, `Media`, `Variant`, `Date`, `Meta`, `Drafted`,
`pannier.Of[T]` and `TypedQuery[T]`, the shape of generated Go code (names, the kind mapping, the blocks
struct), the four view function names, and the `StatusCode` of store errors. `store` stays
exported and usable, but the documentation points applications at `pannier`; `store` may grow
options faster. While Pannier is 0.x a minor release may break any of this with a CHANGELOG
entry and, where possible, one minor release of deprecation; from 1.0 only a major release
may. Generated code is regenerated, not edited, so a change to its shape is announced as a
breaking change and `--check` catches a stale file in CI.

### 2. Hooks

#### No string-named filter registry

Pannier does not add a WordPress-style `AddFilter("the_content", fn, 10)` registry. Hooks
stay typed Go values in `Config`:

- **The compiler checks them.** A hook's signature says what it receives; a misspelt name
  in a string registry does nothing, silently.
- **They are few and listed.** Every hook point is in godoc and in one place in the
  application's code. WordPress's strength (any plugin adds any hook point) is its
  weakness for an application: behaviour that nobody can find by reading the code.
- **Order is a list, not a number.** Hooks run in the order the application lists them; an
  extension's hooks run where the application puts them. Priority numbers become a contest
  between plugins.
- **Applications that want named events of their own already have them**: Laravel Go's
  event package dispatches typed structs, with queued and debounced listeners. Pannier's
  events (below) are such structs, so an extension can listen to Pannier and dispatch its
  own without a second mechanism.
- **Output filters belong in code the application owns.** With the local API the
  application renders its own pages; there is no Pannier-rendered "content" to filter.

#### Where hooks run

The write path keeps its rule, "permission → validate → database checks → write →
`version.Append`, in one transaction", and names the places code may join it:

```
Authorization (Config.Authorization)          ── may refuse, before anything else
transaction {
    validate input
    BeforeWrite hooks        may change Values (validated again) or stop the write
    database checks          unique values, related records exist
    write the row, links, references
    version.Append
    BeforeCommit hooks       new: the record has its ID and version; may write more, or stop
}                            ── rolled back on any error
events dispatched            new: after the outermost commit (Laravel Go), dropped on rollback
AfterWrite hooks             run from that dispatch; cannot fail the write
```

- `BeforeWrite` is unchanged. It is the hook for values: fill, normalise, refuse.
- `BeforeCommit(ctx, store.Event) error` is new. It sees `Event.Record` with its ID and
  version, so it can keep another record in step in the same transaction (a counter, a
  denormalised title, a search row) or refuse after all. It must not do slow I/O: the
  transaction, and on SQLite the whole database, is held while it runs.
- `AfterWrite` keeps its signature. It moves onto Laravel Go's event dispatch, which runs it
  after the **outermost** commit, so the documented caveat (it runs before the commit when
  the caller's `ctx` is in a transaction) goes away, and `event.Muted(ctx)` silences it in
  seeders as it silences model events.

#### The `Hook` value grows, additively

```go
pannier.Hook{
	Name:       "purge-cdn",                                  // new: logs, errors, pannier:doctor
	Collection: "articles",                                   // "" every collection; access.Media the library (new)
	Ops:        []version.Op{version.Published, version.Unpublished}, // new: empty means every op
	BeforeWrite:  func(ctx context.Context, e *store.Event) error { … },
	BeforeCommit: func(ctx context.Context, e store.Event) error { … }, // new
	AfterWrite:   func(ctx context.Context, e store.Event) { … },
}
```

- **Per collection and global.** `Collection: ""` runs for every collection; single
  collections (Payload's "globals") are collections, so they need nothing separate.
  Payload's `beforeDelete`/`afterDelete`/publish hooks are `Ops` filters on the same three
  hooks, so the vocabulary stays at three verbs.
- **Order.** The order of `Config.Hooks`, global and per-collection hooks interleaved as
  listed. No priorities.
- **Nesting.** A hook that writes through the local API with the same `ctx` joins the
  transaction and runs hooks for that write too. Pannier stops at a depth of 8 with an
  error naming the chain of hook names, rather than offering Payload's shared `context`
  bag; a hook that needs to mark its own writes puts a value in `ctx`.
- **Who.** `Event.Principal` is who made the change; a scheduled publish runs as the
  person who set the schedule (ADR 0024). A hook that must act beyond that person's
  rights uses `pannier.From(ctx).System("hook name")`, which the version history records.

#### Operations that gain hooks

| Write | `Event.Op` | Today | Proposed |
| --- | --- | --- | --- |
| create, update, delete | `create`, `update`, `delete` | yes | unchanged |
| restore a version | `update` or `create` | yes | adds `Event.RestoredFrom` (the version number) |
| publish, unpublish (also when scheduled) | `publish`, `unpublish` | yes | unchanged; a `BeforeWrite` error fails the schedule with its message (ADR 0024) |
| set or cancel a schedule | `schedule`, `unschedule` (new ops) | no | hooks run; `Event.Schedule` holds it |
| upload, update, delete a media item | `create`, `update`, `delete` on `access.Media` | no | hooks run; `Event.File` gives a read-only view of an upload's bytes to `BeforeWrite` (virus scan, refuse by content, fill `alt`) before the file is stored |

Sign-in and account events are not write hooks. `internal/accounts` dispatches them as
events (below), after the fact; refusing a sign-in (IP lists, SSO) is middleware or its own
ADR, not a hook.

#### Read hooks: not now

Payload's `beforeRead` and `afterRead` (and field `afterRead`) run for every document of
every read: each record of a list, each expanded record, each admin table row, each version
read. A hook with a query in it turns a ten-record page with two expansions into thirty
extra queries, and responses can no longer be reasoned about from the data and the role.
The needs behind them are met elsewhere:

- *Hide records or fields from someone*: `Config.Authorization`, `schema.Private`, and
  per-record and per-field permissions as data (Milestone 2), which become query conditions
  instead of post-filters.
- *Computed values for a page*: the application computes them after a local API read, where
  it can batch.
- *Computed values in the REST API*: a later ADR for computed fields, declared in the schema
  so OpenAPI, TypeScript and Go types know them.

If real use asks for it anyway, the shape is fixed now so it stays cheap: one
`AfterRead(ctx, []store.Record)` per page (batched, never per record), per collection,
recorded in the ADR that adds it.

#### Field-level hooks: not separate

A field hook is a `BeforeWrite` that looks at one key. Reusable per-field behaviour (a
normaliser, a derived value) belongs to custom field kinds (ADR 0016's planned extension
point), which bring validation, column type, OpenAPI, TypeScript and Go output together.
Adding field hooks too would give two places for the same rule.

#### How errors surface

| A hook returns | REST | Admin |
| --- | --- | --- |
| `store.Invalid(field, msg)` | 422, under `errors.<field>` | the message on the field |
| `store.Invalid(schema.CollectionKey, msg)` | 422, under `errors._collection` | the message above the form |
| `store.Deny(reason)` (new, a `*DeniedError`) | 403 with the reason | the refusal with its reason |
| `store.Conflict(msg)` (new, a `*ConflictError`) | 409 | the conflict message |
| any other error | 500, "Server Error" unless debug; logged with the hook's `Name` | "The change was not saved: something went wrong on the server." |
| a panic in `BeforeWrite` or `BeforeCommit` | as any other error, after rollback | as above |
| an error or panic in `AfterWrite` | none; logged with the hook's `Name` | none: the change is saved |

The local API returns the same errors, so a handler's `web.Fail(err)` gives the same status.

#### Events, and the list webhooks reuse

The root package dispatches typed Laravel Go events, from inside the transaction, so they
run after the outermost commit and are dropped on rollback:

```go
pannier.Changed{Op, Collection, ID, Version, ChangesetID, Actor, ChangedFields, Record, Previous}
pannier.MediaChanged{Op, ID, Version, Actor, ChangedFields, Item}
pannier.ScheduleFailed{Collection, ID, Action, Reason}
pannier.SignedIn{User}, pannier.SignInFailed{Email, IP}, pannier.SignedOut{User},
pannier.TokenCreated{Token}, pannier.TokenRevoked{Token}, pannier.UserChanged{Op, User, ChangedFields}
```

Applications listen with `laravel.Listen`, or `laravel.ListenQueued` for slow work with
retries. The store stays free of the event package: it takes a `store.WithDispatch(func(ctx,
store.Event))` option, and the root package passes a function that calls `event.Dispatch`.

Webhooks (Milestone 2, their own ADR) reuse this list, named for subscribers:

```
record.created  record.updated  record.deleted  record.published  record.unpublished
record.scheduled  record.unscheduled  schedule.failed
media.created  media.updated  media.deleted
```

Each delivery carries the event name, collection, ID, version, changeset ID, actor (kind,
ID, name), changed field names and time, and the record only if the subscription asks for
it. Account events are not webhook events: they are personal data, and the audit views
(Milestone 2) cover them. A webhook must survive a crash between commit and delivery, so it
is written to an outbox table in `BeforeCommit` position, not from a listener; that is the
webhooks ADR's decision, noted here so the event list is designed for it. Event names are
public API: added in a minor release, never renamed.

### 3. Admin extensions (outline only)

ADR 0016 plans them; their design is its own ADR. The outline, so the local API and hooks
leave room for them:

- **Declared in Go**, in `Config.Admin`: an ES module URL the application serves, a name,
  and the permissions the extension needs (the brief's rule), shown to administrators.
- **Loaded after the admin's bundle**; the module calls one registration function with
  what it adds. The admin's primitives (`ui.tsx`) and `t()` are offered to it so extensions
  look like Pannier and can be translated.
- **Tools**: top-level panes beside Content, Users and Roles (`TopBar` in `Studio.tsx`).
- **Document actions**: buttons in the document's menu. An action may be client-only, or
  call a Go handler declared next to it (`pannier.Action{Name, Run func(ctx, pannier.Content,
  store.Record) error}`) that runs as the signed-in user through the local API, so
  permissions, validation, hooks and versions apply.
- **Field inputs**: entries in the existing `fieldInputs` registry, paired with custom field
  kinds.
- **Block previews**: the monolith's advantage. A block type may name a Laravel Go view; the
  admin shows the block rendered by the application's own template, from a Pannier route
  that calls the local API with the editor as `Viewer`.

## Phases and cost

S = days, M = 1–2 weeks, L = more. Each phase is one or more feature commits with ROADMAP,
CHANGELOG, docs and tests.

| Phase | What | Cost |
| --- | --- | --- |
| 1. Local API | `pannier.From`, `Content` and its constructors, `Query` (`List`, `First`, `Get`, `All`, `Single`, writes), typed `Where` values, `Page`, `StatusCode` on store errors, view functions, `Media` helpers, `richtext.HTMLWith`; `docs/local-api.md`; article and page routes in the reference app | M |
| 2. Hooks | `Hook.Name` and `Ops`, `BeforeCommit`, `AfterWrite` after the outermost commit via events, `pannier.Changed`/`MediaChanged`/`ScheduleFailed`, media and schedule hooks, nesting limit, `store.Deny`/`Conflict`, `pannier:doctor` lists hooks; `docs/hooks.md` | M |
| 3. Generated Go types | `gogen`, `pannier:generate --go` and `--check`, `Ref`, `Refs`, `Date`, blocks structs, `pannier.Of[T]`, golden files | M |
| 4. With Milestone 2 | account events; webhooks on the event list, with an outbox (own ADR) | S here, M for webhooks |
| Later, each with its own ADR | admin extensions (L), custom field kinds (M), batched `AfterRead` and computed fields if asked (S–M) | — |

Phases 1 and 2 are independent and could run in parallel; phase 3 builds on phase 1.

## Alternatives considered

- **Document `store` as the local API.** No new code, but every caller builds principals
  and option structs by hand, and `store`'s exported surface would freeze as the
  application-facing API.
- **Skip permissions by default, as Payload does.** Convenient; the known way to leak
  private fields and drafts through a query built from user input. `Site()` gives the
  convenience for reads only.
- **Guest by default.** Safe, but couples a monolith's pages to the role matrix: unticking
  a box in the admin would turn the site into 403s.
- **Generated structs as the only record type** (rewriting ADR 0003). A generation step for
  every app, and no gain for the admin, REST or hooks, which are schema-driven anyway.
- **Hooks only as Laravel Go events.** Events cannot change values or stop a write, and run
  after commit; `BeforeWrite` and `BeforeCommit` are needed for that.
- **Payload's full hook list.** Twenty-odd names for what three hooks, an `Ops` filter and
  events express; each name is a promise.

## Consequences

- Applications get one documented way in, and the reference app shows a site rendered by
  Pannier's host application, not only an API.
- Every new public name above is a compatibility promise (ADR 0017); the store keeps its
  methods, so nothing breaks.
- `AfterWrite` timing changes for callers that wrap store calls in their own transaction:
  it now runs after their commit. This is a fix, listed in the CHANGELOG.
- `BeforeCommit` hooks lengthen transactions; on SQLite they block other writers. The
  docs say so, and `pannier:doctor` may later warn on slow hooks.
- The store gains one option (`WithDispatch`) and no new Laravel Go import; the
  architecture test is unchanged.
- A second generator (`gogen`) must follow every new field kind, beside `openapi` and
  `tsgen`.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **What do a site's own pages read as?** Recommended: a read-only `Site()` reader that
   skips the role matrix but cannot write or read drafts, and no implicit default
   (`Public()`, `Viewer(ctx)`, `As(p)` and `System(name)` beside it). Alternatives: Payload's
   "skip access" default, or guest by default.
2. **Generated Go types: build them (phase 3), or stay with maps?** Recommended: build
   them, opt-in through `pannier:generate --go`, with maps staying first-class. The typed
   path is what makes a Go monolith pleasant, and it reuses the registry the TypeScript
   generator already walks.
3. **Bridge hooks onto Laravel Go's events?** Recommended: yes. `AfterWrite` then runs after
   the outermost commit, can be muted in seeders, and applications get queued, retried
   listeners (`pannier.Changed`) for free; the store stays framework-free through one
   option.
4. **Read hooks?** Recommended: no for now. Hiding belongs to permissions (Milestone 2),
   computed values to the application or a later computed-fields ADR; if they come, they
   are batched per page.
5. **Order of work?** Recommended: phase 1 (local API) first, phase 2 (hooks) next or in
   parallel, then phase 3 (Go types), all before Milestone 2's webhooks, which reuse the
   event list.
