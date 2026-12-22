# 54. Split the root package

Status: Accepted, 2026-12-20 (proposed the same day; the owner accepted every recommendation in "Questions for the owner"). Planned for 0.5 (ROADMAP.md, "Before 1.0", first item).
Builds on the library-first design ([ADR 0002](0002-library-first-with-a-reference-app.md)),
the local API and hooks ([ADR 0030](0030-local-api-and-hooks.md)), search engines
([ADR 0033](0033-seo.md)), forms ([ADR 0034](0034-forms-and-submissions.md)), agent tools
([ADR 0039](0039-agent-tools.md)), site structure ([ADR 0040](0040-site-structure.md)),
webhooks ([ADR 0045](0045-webhooks.md)) and the payments package
([ADR 0050](0050-applications.md#note-2026-12-18-pannierpayments-built)).

## Context

`github.com/panniercms/pannier` is the public API and the glue that wires `internal/`
(ARCHITECTURE.md). It has grown a feature at a time. Forms, search engines, menus, redirects,
site strings, calendars, webhooks, agents and the rest sit beside `Config`, `Content` and the
hooks, in one package with one godoc page. After 1.0 a minor release never breaks a site's
code, so any move that changes an import path has to happen before 1.0. This record
measures the package, proposes where each part goes, and orders the moves.

### How it was measured

Three throwaway programs in `~/.t3/scratch/pannier/root-split/` (the README there has the
commands). Each type-checks with `golang.org/x/tools/go/packages` (v0.52.0, already in
Pannier's `go.sum`) and reads `types.Info.Uses`, so a use is counted only where the
compiler resolves it to a root declaration. Grep is used only for documentation.

- `graph`: every declaration in the root's 57 non-test files; every use of one root file's
  declarations from another root file (fields and methods included); and every use of a root
  name from any other package of the five modules (root, `app/`, the three starters), tests
  included, one line per use.
- `refs`: for each exported name, the root types and module packages its *type* mentions
  (struct fields, function signatures).
- `declrefs`: for each declaration, the declarations its *body* uses, closed transitively, so
  "does this name need the running core?" has a measured answer.

`groups.tsv` maps each file to a feature group; the group tables below come from it. To check
a step, run the programs again: the group's names should no longer be declared in the root.

### What the root holds

57 non-test files, 21,717 lines. **230 exported package-level names** (121 types, 19
functions, 80 constants, 10 variables) and **248 exported methods**. `go doc -short .` prints
183 lines, because grouped constants print once; the roadmap's "165" was an earlier count.

| Group | Files | Lines | Exported names | Methods it adds to `Pannier`/`Content` | Used outside the root (files) |
|---|---|---|---|---|---|
| core | pannier.go, local.go, query.go, typed.go, hooks.go, events.go, rendering.go, local_releases.go, local_workflows.go, payments.go, tasks.go, accountlinks.go, computed.go, background.go, cachetables.go, doctor.go, notifications.go, system.go | 5,446 | 69 | (the local API) | tests 68, fernhallow 22, app 14, journal 12, studio 9, payments 8, root tests 8, testkit 2, fixture 1 |
| site | site.go, tree.go | 767 | 8: `Site`, `Route`, `RouteInput`, `URLKey`, `SEOKey`, `PathKey`, `BreadcrumbsKey`, `Breadcrumb` | | tests 14, app 4, journal 4, studio 4, fernhallow 2, fixture 1 |
| preview | preview.go, site_marks.go, site_preview.go | 1,123 | 5: `Preview`, `Breakpoint`, `DefaultBreakpoints`, `PreviewPath`, `PreviewLink` | `Reader`, `Editable`, `OpenPreview`, `ReadPreview`, `CheckPreview`, `SavePreviewValues` | every starter and app 1 each (`Reader`), tests 1 |
| seo | seo.go, seo_checks.go, seo_head.go, seo_jsonld.go | 1,873 | 20: `SEO`, `SEOImage`, `SEOAlternate`, `SEOOpenGraph`, `SEOTwitter`, `SiteSEO`, `SEOMeta`, `SEOPage`, `SharePreset`, `SEOChecks`, ten `Check…` | `Content.SEOPage`, `Pannier.SiteSEO` | app 4, tests 4, each starter 3, fixture 1 |
| sitemap | sitemap.go | 729 | 0 | | none |
| llms | llms.go | 248 | 0 | | none |
| redirects | redirects.go, redirects_serve.go | 1,518 | 4: `Redirects`, `RedirectsCollection`, `DefaultMaxRegexRedirects`, `WithoutAutoRedirects` | `RecordMoved` | tests 3, app 1, each starter 1 |
| menus | menus.go | 353 | 7: `Menus`, `MenusOption`, `LocalizedMenus`, `MenusCollection`, `MenuKey`, `MenuItem`, `MenuLink` | `Content.Menu`, `Content.MenuIn` | app 4, each starter 2, tests 2, fixture 1 |
| strings | strings.go | 266 | 5: `Strings`, `String`, `SiteString`, `Long`, `StringsCollection` | `Content.String`, `Content.StringIn` | fernhallow 4, app 2, journal 2, studio 2, tests 2 |
| forms | forms.go, forms_captcha.go, forms_confirm.go, forms_doctor.go, forms_mail.go, forms_privacy.go, forms_prune.go, forms_submit.go | 2,586 | 27 (listed in section 4) | `Forms`, `PruneSubmissions` | tests 6, app 3, journal 1, studio 1 |
| mail | mail.go, mail_alerts.go, mail_log.go, mail_once.go, local_mail.go | 1,046 | 20: `MailConfig`, `MailSent`, `MailFailed`, `MailError`, `MailPruneTask`, `MailService`, `MailStatus`, `MailTestResult`, `MailLog…` (8), `MailDelivery`, `SendMailOnce`, `GiveUpMail`, `GiveUpMailAbout` | `Content.Mail`, `Pannier.Mail`, `PruneMailLog` | fernhallow 2, tests 2 |
| webhooks | webhooks.go, local_webhooks.go | 584 | 23 (listed in section 4) | `Content.Webhooks`, `Pannier.Webhooks`, `DeliverWebhooks`, `PruneWebhooks`, `SyncDeclaredWebhooks` | tests 8, testkit 1, root tests 1 |
| calendars | calendars.go | 310 | 3: `CalendarBlock`, `CalendarFeedPath`, `CalendarsFetchTask` | `CalendarBlocks`, `FetchCalendars` | root tests 4, fernhallow 2 (the method) |
| seeds | seed.go, seed_command.go, seed_files.go | 1,883 | 1: `Seed` | | fernhallow 2, journal 1, studio 1, tests 1 |
| agents | agents.go, agents_tools.go | 1,808 | 8: `Agents`, `DefaultAgentsPath`, six `DefaultAgent…` limits | `ServeStdio` | app 1, root tests 1, tests 1 |
| ai | ai.go | 108 | 1: `AIConfig` | | tests 1 |
| actions | actions.go | 575 | 7: `Action`, `ActionInput`, `ActionResult`, `ActionTone` and its three values | `RunAction`, `Content.System` | tests 3, app 2, fernhallow 1 |
| widgets | widgets.go | 494 | 22: `Widget` and its settings, sizes and views | `Content.Can` | app 2, journal 2, studio 2, tests 1 |

No admin handler uses the root: `internal/adminui` and `internal/api` get values from it, and
the architecture test (`TestInternalPackagesDoNotImportTheRoot`) keeps it so. Inside
Pannier's module, the only packages besides `tests` that import the root are `payments`
(26 core names), `internal/testkit` and the generated `internal/fixture/blog`.

### How the groups depend on each other

From `edges.tsv`, grouped. The core uses every group: `New` and `Register` call each
feature's checks, hooks, routes, admin pages, doctor checks, scheduled tasks and view
functions, and every group uses the core's private state (`g.store`, `g.cfg`, `g.routes`,
`g.siteURL`, `Content.origin`). So, counted with the core, the whole package is one cycle.
Without the core, two cycles remain, both in unexported glue:

- **site ↔ seo ↔ redirects ↔ sitemap ↔ llms.** Seo works out URLs from routes; routes call
  the SEO checks and record moves; redirects read routes and SEO's site reader; sitemaps
  and `llms.txt` serve each other and read SEO. Between 1 and 26 names cross in each
  direction.
- **forms ↔ mail.** Forms log and erase their mail (`personMailLog`, `eraseMailLog`); the
  admin's mail log resends a submission's mail (`resendSubmissionMail`).

The other feature-to-feature edges are small helpers in the wrong file (`cmpOr`, `deref`,
`appURLOf`, `nopCloser`, `contextLocale`, `defaultLocale`).

### What can leave the root

The cycles above are in the glue. The exported names are another matter. `declrefs` follows
each exported name's methods and the declarations they use until it reaches the core or
runs out. Of the 161 exported names outside the core group, **150 reach no core declaration
at all**. They are configuration, values, constants and collection constructors. Only 11 do:

| Name | Why it needs the core |
|---|---|
| `Action`, `Widget`, `Route`, `RouteInput`, `Site` | their callbacks take a `*Content` |
| `FormsService`, `MailService`, `MailLogQuery`, `WebhookService` | local-API services that hold the `*Pannier` |
| `SendSubmissionMail`, `DeliverWebhooks` | queued jobs whose `Handle` calls `pannier.From` |

Only one movable name uses a declaration from another group (`SendSubmissionMail` uses
mail's `failedMailSource`), and it stays anyway. Where the movable names can go is limited by
three facts about packages that already exist:

- `pannier/seo` (the JSON-LD types) is imported by `schema` and must use only the standard
  library (`TestSEOUsesOnlyTheStandardLibrary`). Of the root's SEO names, only `SharePreset` (a
  `store.ImagePreset`) needs more than that.
- `pannier/forms` (form definitions, below the store) is imported by `store`, `internal/adminui`,
  `internal/webhooksvc` and the fixture. It is a "core" package in the architecture test, so it may
  not use Laravel Go's mail or HTTP client. The root's form names need the store
  (`PersonExport`, `PersonSubmission`, `FormsConfig`'s defaults), `go.laravel.com/mail`
  (the two emails) and `go.laravel.com/httpclient` (captcha checks). Three names would also
  clash: `Captcha` (an interface in the root, a struct in `forms`), `FormsOption` vs
  `forms.Option`, and `Forms(…)` vs `forms.Collection(bool)`.
- `pannier/webhook` (signature checks for receivers, standard library only) is imported by
  `internal/webhooks`, and the root's `Webhook`, `WebhookAttempt` and `WebhookMessage` are
  aliases of `internal/webhooks` types. Putting them into `webhook` would make a cycle.

## Decision

### 1. The rule: feature packages below the root

A feature's public names move to a package of its own **that the root imports**. The
feature package never imports the root. It holds the feature's configuration types, values,
constants, collection constructors and pure functions. What runs the feature stays where it
is now: the root's unexported glue (`menus.go`, `seo*.go`, …) and the `internal/` engines
(`internal/menus`, `internal/redirects`, `internal/sitestrings`, `internal/calendar`,
`internal/webhooks`, `internal/mcp`). Those already get their dependencies as values,
never by importing the root.

Three things stay in the root on purpose:

- **The local API**: `Content`, `Query`, `SingleQuery` and the services they return
  (`FormsService`, `MailService`, `WebhookService`, `ReleaseService`, `WorkflowService`). Go does
  not let another package add methods to `Content`. So `Content.Menu`, `Content.StringIn`,
  `Content.SEOPage`, `Pannier.Forms`, `Pannier.Reader` and the rest keep their names, and only the
  types in their signatures move.
- **The extension points that take a `*Content`**: `Hook`, `Action`, `Widget`, `Site`,
  `Route`, `RouteInput`. A package below the root cannot name `Content`.
- **Queued jobs**: `SendSubmissionMail`, `DeliverWebhooks`. They call `pannier.From`. Laravel
  Go names a job after its package path unless it has a `JobName` method (`queue/job.go`). A
  job type that moved would leave jobs already in the queue with no type to run them.

`payments` keeps the other direction: it imports the root and plugs in through
`Config.Payments`. That suits an add-on that is off unless the site sets it, has its own
tables and uses only the public local API. The features below are on in every install, or
take part in every read (`_url`, `_seo`, `_menu`), so the root has to call them without
the site naming them. A package that imports the root cannot be called that way.

### 2. Target layout

| Package | New or existing | Takes from the root | Stays in the root |
|---|---|---|---|
| `pannier/menus` | new | all 7 names | `Content.Menu`, `MenuIn`; the glue |
| `pannier/sitestrings` | new | all 5 names | `Content.String`, `StringIn` |
| `pannier/redirects` | new | all 4 names | `RecordMoved`; the glue in redirects*.go |
| `pannier/calendars` | new | all 3 names | `CalendarBlocks`, `FetchCalendars` |
| `pannier/agents` | new | all 8 names | `ServeStdio`; agents_tools.go |
| `pannier/seo` | existing (JSON-LD) | 19 names | `SharePreset` (needs `store`), `Content.SEOPage`, `Pannier.SiteSEO`, head rendering |
| `pannier/webhooks` | new, beside the receivers' `pannier/webhook` | 21 names | `WebhookService`, `DeliverWebhooks`, the methods |
| `pannier/forms` | existing; today's contents move to `internal/forms` | 25 names | `FormsService`, `SendSubmissionMail`, `Pannier.Forms`, `PruneSubmissions` |

That is 92 of the 230 names. **The root keeps 138:** the core (69), widgets (22), mail (20),
site (8), actions (7), preview (5), and seven more (`SharePreset`, `AIConfig`, `Seed`,
`FormsService`, `SendSubmissionMail`, `WebhookService`, `DeliverWebhooks`).

Why the rest stays:

- **site, preview**: every site renders through them (`Pannier.Reader`, routes, `_url`,
  breadcrumbs). Three of the eight site names take a `*Content`.
- **mail**: the core sends mail itself (invites, password reset, notifications), and
  `MailConfig` sits on `Config` beside `Passkeys`. A `pannier/mail` package would clash with
  `go.laravel.com/mail`, which the two Fernhallow files that use `SendMailOnce` also import.
  Question 4.
- **widgets, actions**: `Widget` and `Action` take a `*Content`. Their 27 helper names could
  move to a `pannier/dashboard` while `Widget` stays, which splits one API across two
  packages. Question 5.
- **sitemap, llms, seeds, ai**: no public names or one each. Their code (2,968 lines) can move
  into `internal/` whenever it helps, with no change a site can see, also after 1.0.
- **forms' existing package**: today's `pannier/forms` (definitions, blocks, checks, messages)
  moves to `internal/forms`, which the store and the admin import. `pannier/forms` then sits
  above the store. It may import the store, mail and the HTTP client, and it keeps aliases
  for the names sites use today (`forms.Definition`, `forms.Check`, `forms.DefaultMessages`,
  `forms.Messages`). `internal/forms` replaces `forms` in the architecture test's core list.

### 3. How each package and the core reach each other

| Package | How the core reaches it | How it reaches the core |
|---|---|---|
| menus, sitestrings, redirects | The root imports it. The site lists `menus.Collection()` (etc.) in `Config.Collections`. The root finds the collection by its name, as it does today | It does not. Its constructors build a `*schema.Collection` with `internal/menus`, `internal/sitestrings` or `internal/redirects` |
| calendars, agents | The root imports it. `Config.Agents` becomes `*agents.Config`; calendar constants are read by the glue | It does not |
| seo | The root imports it, as it already does for JSON-LD. `_seo` reads return `*seo.Meta` | It does not. It stays standard library only |
| webhooks | The root imports it. `Config.Webhooks` becomes `webhooks.Config` | It does not. It uses `access`, `internal/webhooks`, `internal/brand` |
| forms | The root imports it. `Config.Forms` becomes `forms.Config` | It does not. It uses `internal/forms`, `schema`, `store`, `audit`, `i18n` |

No cycle is possible. Every new edge points from the root down. The targets (`schema`,
`store`, `access`, `audit`, `i18n`, `internal/…`) do not import the root: the architecture
test enforces it for `internal/`, and the core packages cannot import the root's HTTP
layer. No moved name uses another moved group's declarations (measured above), so the new
packages do not import each other. Since the root imports each new package, Go itself
refuses the build if a later change makes one import the root. Each step proves this just by
compiling. After the split:

```
pannier (root) ──► menus ─────► schema, internal/menus
               ├─► sitestrings ► schema, internal/sitestrings
               ├─► redirects ──► schema, internal/redirects
               ├─► calendars ──► store, internal/brand
               ├─► agents ─────► (standard library)
               ├─► seo ────────► (standard library)        ◄── schema
               ├─► webhooks ───► access, internal/webhooks ──► webhook
               ├─► forms ──────► internal/forms, schema, store, audit, i18n
               └─► (everything it imports today)
payments ──► pannier (root)      unchanged
```

### 4. What a site's code sees

Package-level names change; methods on `Content` and `Pannier` keep their names; struct
fields, JSON field names and view functions (`{{menu}}`, `{{str}}`, `{{seo}}`, `{{form}}`,
`{{jsonld}}`) do not change. Names follow Go's habit of not repeating the package name.

**`pannier/menus`**

| Old | New |
|---|---|
| `pannier.Menus(opts...)` | `menus.Collection(opts...)` |
| `pannier.MenusOption` | `menus.Option` |
| `pannier.LocalizedMenus` (var) | `menus.Localized` |
| `pannier.MenusCollection` | `menus.Name` |
| `pannier.MenuKey` | `menus.Key` |
| `pannier.MenuItem` | `menus.Item` |
| `pannier.MenuLink` | `menus.Link` |

**`pannier/sitestrings`**

| Old | New |
|---|---|
| `pannier.Strings(list...)` | `sitestrings.Collection(list...)` |
| `pannier.String(name, value, opts...)` | `sitestrings.String(name, value, opts...)` |
| `pannier.SiteString` | `sitestrings.Entry` |
| `pannier.Long` (var) | `sitestrings.Long` |
| `pannier.StringsCollection` | `sitestrings.Name` |

**`pannier/redirects`**

| Old | New |
|---|---|
| `pannier.Redirects()` | `redirects.Collection()` |
| `pannier.RedirectsCollection` | `redirects.Name` |
| `pannier.DefaultMaxRegexRedirects` | `redirects.DefaultMaxRegex` |
| `pannier.WithoutAutoRedirects(ctx)` | `redirects.WithoutAuto(ctx)` |

**`pannier/calendars`**: `CalendarBlock` → `calendars.Block`, `CalendarFeedPath` →
`calendars.FeedPath`, `CalendarsFetchTask` → `calendars.FetchTask`.

**`pannier/agents`**: `Agents` → `agents.Config` (so `Config.Agents: &agents.Config{}`),
`DefaultAgentsPath` → `agents.DefaultPath`, `DefaultAgentCallsPerMinute` →
`agents.DefaultCallsPerMinute`, and so on for `WritesPerMinute`, `WritesPerDay`, `MaxUpload`,
`MaxResult` and `CallTimeout`.

**`pannier/seo`**

| Old | New |
|---|---|
| `pannier.SEO` | `seo.Meta` |
| `pannier.SEOMeta` | `seo.MetaTag` |
| `pannier.SiteSEO` | `seo.SiteMeta` |
| `pannier.SEOPage` | `seo.Page` |
| `pannier.SEOImage`, `SEOAlternate`, `SEOOpenGraph`, `SEOTwitter` | `seo.Image`, `seo.Alternate`, `seo.OpenGraph`, `seo.Twitter` |
| `pannier.SEOChecks` (var) | `seo.Checks` |
| `pannier.CheckTitle` … `CheckURLChange` (10) | `seo.CheckTitle` … `seo.CheckURLChange` |

`Content.SEOPage(ctx, seo.Page) (*seo.Meta, error)` and `Pannier.SiteSEO(…) (seo.SiteMeta,
error)` keep their names.

**`pannier/webhooks`**

| Old | New |
|---|---|
| `pannier.WebhooksConfig` | `webhooks.Config` |
| `pannier.DeclaredWebhook`, `DeclaredSync` | `webhooks.Declared`, `webhooks.DeclaredSync` |
| `pannier.Webhook`, `WebhookAttempt`, `WebhookMessage`, `WebhookMessageQuery` | `webhooks.Webhook`, `webhooks.Attempt`, `webhooks.Message`, `webhooks.MessageQuery` |
| `pannier.WebhookInput`, `WebhookHeader`, `WebhookTestResult`, `PassResult` | `webhooks.Input`, `webhooks.Header`, `webhooks.TestResult`, `webhooks.PassResult` |
| `pannier.WebhookFailed`, `WebhookDisabled` (events) | `webhooks.Failed`, `webhooks.Disabled` |
| `pannier.WebhookEvents`, `WebhookFamilies`, `RotationOverlaps` (vars) | `webhooks.Events`, `webhooks.Families`, `webhooks.RotationOverlaps` |
| `pannier.WebhooksDeliverTask`, `WebhooksPruneTask` | `webhooks.DeliverTask`, `webhooks.PruneTask` |
| `pannier.MaxWebhookHeaders`, `MaxWebhookConcurrency`, `DefaultRotationOverlap` | `webhooks.MaxHeaders`, `webhooks.MaxConcurrency`, `webhooks.DefaultRotationOverlap` |

**`pannier/forms`** (names chosen around the existing package's `Captcha`, `Option` and
`Field`)

| Old | New |
|---|---|
| `pannier.Forms(opts...)` | `forms.Collection(opts...)` (today's `forms.Collection(bool)` moves to `internal/forms`) |
| `pannier.FormsOption`, `LocalizedForms` (var) | `forms.CollectionOption`, `forms.Localized` |
| `pannier.FormsCollection` | `forms.Name` (exists) |
| `pannier.FormDefinition` | `forms.Definition` (exists) |
| `pannier.FormsConfig`, `FormRateLimits` | `forms.Config`, `forms.RateLimits` |
| `pannier.Form`, `FormField` | `forms.Form`, `forms.Control` |
| `pannier.Captcha` (interface) | `forms.CaptchaProvider` |
| `pannier.Turnstile`, `HCaptcha`, `ReCAPTCHA`, `CaptchaError`, the three `…VerifyURL` | the same names in `forms` |
| `pannier.ConfirmationEmail`, `SubmissionEmail`, `SubmissionAnswer` | `forms.ConfirmationEmail`, `forms.SubmissionEmail`, `forms.Answer` |
| `pannier.PersonExport`, `PersonSubmission` | `forms.PersonExport`, `forms.PersonSubmission` |
| `pannier.DefaultFormsPath`, `DefaultFormMaxBody`, `FormsPruneTask` | `forms.DefaultPath`, `forms.DefaultMaxBody`, `forms.PruneTask` |

**Generated Go types.** `pannier:generate --go` writes `pannier.MenuItem` and `pannier.SEO`
today (`gogen/gogen.go`). After the menus and SEO steps it writes `menus.Item` and
`seo.Meta`. A site regenerates `content/types_gen.go`. Until it does, `--check` fails, and
the old file still compiles while the aliases last.

### 5. Deprecated aliases for one release, rewritten by `go fix`

**Recommended.** In the release that moves a package, the root keeps each old name, marked
`// Deprecated:` with `//go:fix inline`: a type alias, a constant, or a wrapper function.
The release after removes them. A site upgrades one minor at a time, as
[docs/upgrading.md](../upgrading.md) already advises:

```bash
go get github.com/panniercms/pannier@v0.N.0
go fix -inline ./...                              # old names → new, imports added and removed
go run . pannier:generate --go content/types_gen.go
go build ./... && go test ./...
```

Tested on Go 1.27.4 (the version in `go.mod`), in a scratch module that depends on a library
module through `replace`, as a site depends on Pannier:

| Old name is | `go fix -inline` rewrites it |
|---|---|
| a type alias, also generic (`type Item[T any] = feat.Item[T]`), also in composite literals | yes |
| a constant | yes |
| a wrapper function | yes, and adds the new import and drops an unused old one |
| a wrapper method that uses its receiver (`func (c *Content) Menu(k) { return feat.Menu(c, k) }`) | yes |
| a wrapper method that ignores its receiver | no |
| a variable | no, silently |
| a use inside a file marked `// Code generated … DO NOT EDIT.` | no (regenerate it) |

`go fix -inline` runs only that fixer. Plain `go fix ./...` also applies Go's modernisers
(`interface{}` → `any`, loops → `range`), which a site may not want in the same commit.
`go fix -inline -diff ./...` exits 1 while an old name remains, so CI can check that nothing
is left.

Seven moved names are variables (`LocalizedMenus`, `Long`, `SEOChecks`, `WebhookEvents`,
`WebhookFamilies`, `RotationOverlaps`, `LocalizedForms`). The root keeps them as deprecated
variables that point at the new values. The upgrade notes give a one-line rewrite for the
three that sites use (`gofmt -r 'pannier.Long -> sitestrings.Long' -w .`). They appear in 8
files across `app/` and the starters.

Against a clean break: aliases cost one file per step in the root (`deprecated_<feature>.go`),
and the godoc shows the old names for one release (pkg.go.dev folds deprecated names). In
return, a site never meets a release where its code stops compiling with no tool to fix it.
And the tool is Go's own: no Pannier codemod to write or maintain. Aliases are only possible
because the root imports the new packages (section 1). With the payments pattern, the root
could not even name the new types.

### 6. Steps

Each step is one pull request and can ship alone: new package, aliases, the root's glue on
the new names, gogen if it applies, `app/`, the three starters, tests, the guides,
ARCHITECTURE.md, and CHANGELOG.md under Breaking. The release after a step removes its
aliases, under Breaking too. Call sites are uses of a moved package-level name, measured
(`occ.tsv`); doc mentions are by grep.

| Step | Package(s) | Names (vars) | Root files | Call sites: app / starters / tests | Docs | Notes |
|---|---|---|---|---|---|---|
| 1 | menus | 7 (1) | menus.go, gogen.go | 5 / 8 / 9 | 11 in 5 files | The pilot: it has every kind of change (alias, var, gogen, golden, starters) at the smallest size |
| 2 | redirects, sitestrings | 4 + 5 (1) | redirects.go, strings.go | 18 / 394 / 29 | 19 | 391 of the starter call sites are site strings in three files (Fernhallow's `content/strings.go` has 230), all rewritten by `go fix` but `Long` |
| 3 | calendars, agents | 3 + 8 | calendars.go, agents.go, pannier.go | 1 / 0 / 2 | 1 | Configuration only |
| 4 | seo | 19 (1) | seo*.go, site.go, computed.go, gogen.go | 6 / 33 / 52 | 4 | Into an existing package with a standard-library-only rule; `SharePreset` stays |
| 5 | webhooks | 21 (3) | webhooks.go, local_webhooks.go | 0 / 0 / 68 | 7 | Almost all in Pannier's own tests |
| 6 | forms | 25 (1) | forms*.go (8) + today's `forms/` → `internal/forms` (8 importing files) | 8 / 4 / 16 | 27 in 5 files | **The riskiest** |

**Forms is the riskiest and goes last.** It is the only step that also has to move an
existing package (`pannier/forms`, imported by the store, the admin and webhooks) down into
`internal/`. It has three name clashes to resolve. It sits in the forms ↔ mail cycle of the
glue, the privacy export and the backup restore (`releaseSubmissions`, `reapplyDeletions`).
Its captcha providers reach two outside services. And it has the most documentation. By then,
five steps will have tested the pattern.

Steps 1 to 5 can each land in any 0.x release. A release may carry several steps.

### 7. What does not change, and how each step proves it

| What | Why it holds | Proof in each step |
|---|---|---|
| Database tables, columns, migrations | No migration is added or changed; the glue that writes stays | `go test ./...`, `make test-postgres` |
| Routes, the admin's behaviour, `admin/dist` | Routes and admin pages are registered by the root's glue; `internal/adminui` does not import the root | `make test-e2e` passes; `git diff --stat admin/` is empty |
| OpenAPI, TypeScript, SQL, the SEO head, the MCP tool list | Built from the registry and the glue, not from Go type names | `make update-golden` then `git diff --exit-code`. The one expected diff is `internal/fixture/blog/types_gen.go` in steps 1 and 4 (type names only) |
| JSON field names (`_seo`, `_menu`, webhook payloads) | Struct tags move unchanged; `MarshalJSON` moves with its type | The REST and webhook tests in `tests/` |
| Config and environment names (`PANNIER_*`, `Config` field names) | Only the field *types* change, for `Forms`, `Webhooks` and `Agents` | `make lint`; the app and starters compile |
| Scheduled task names, job names, event names | Task constants keep their values; the jobs stay in the root; `EventName` strings are explicit | Any job type that ever moves gets a `JobName` returning its old name (and `jobs.Protect` keeps its key) |
| Starters | Each starter moves in the same step | `scripts/check-starter.sh journal`, `studio`, `fernhallow` (build, vet, tests, `--check` of generated types, migrate, seed twice, serve) |
| No old name left in Pannier's code | | `go fix -inline -diff ./...` prints nothing in the root module, `app/` and each starter |
| The aliases work | | A `tests/deprecated_test.go` uses every alias of the release, and is deleted with them |
| The names left the root | | The measuring programs run again (question 6) |

## Alternatives considered

- **(a) Move code into `internal/`, keep the whole API in the root.** No breaking change, and
  it could happen after 1.0. It shrinks the root's files, not its API: still 230 names and
  248 methods on one godoc page, and the guides still point at one package. It also costs
  more than it looks. The glue uses the `*Pannier`'s private state throughout, so every
  internal package needs a struct of dependencies, and the site/SEO/redirects/sitemap/llms
  cycle has to be cut first. It is worth doing later for sitemap, llms and seeds, which have
  no API or one name.
- **(b) Feature packages below the root, with public APIs (this record).** 92 names leave in
  six steps. Sites upgrade with `go fix`. The glue and internal engines stay as they are,
  so the steps are mostly renames and the risk is small. What remains: the root keeps 138
  names, because the local API and the extension points that take `*Content` belong with
  `Content`.
- **(b′) Every feature like payments (importing the root, plugged in through `Config`).**
  Rejected for these features. Most are on in every install or take part in every read, and
  a package that imports the root cannot be called by it unless the site installs it. The
  root cannot alias names from a package that imports it, so every step would be a clean
  break with no `go fix`. And the features use private state the public API does not offer
  (`g.store`, `g.routes`, `g.siteURL`, `Content.origin`). It stays the right pattern for
  opt-in add-ons such as payments.
- **(c) Leave it.** Costs nothing now. After 1.0, any move needs a `/v2` import path, or
  aliases kept for good. The roadmap counted 55 files; there are 57 now, and each feature
  adds to the one godoc page and to `Config`.
- **(d) Split the core too (`pannier/content` for `Content` and `Query`).** Every site would
  rewrite most of its Pannier code, and the local API is what every application uses, which
  is what the roadmap keeps in the root. Rejected.

## Consequences

- A site's imports grow by one line per feature it uses. Its `Config` literals change only in
  type names (`forms.Config{…}` for `pannier.FormsConfig{…}`).
- Each feature gets its own godoc page, and its guide shows one package.
- The root's godoc goes from 230 names to 138 after the last step, plus the deprecated
  names for one release at a time.
- ARCHITECTURE.md's package list gains the new packages. The architecture test gains
  `internal/forms` and drops `forms` from its core list.
- New features follow section 1: public names in their own package below the root, unless
  they are an opt-in add-on like payments.

## Questions for the owner

1. **Feature packages below the root, imported by it, with the local API and the
   `*Content` extension points staying in the root (section 1)?** Recommended: yes.
2. **Deprecated aliases with `//go:fix inline` for one release, removed in the next (section
   5)?** Recommended: yes. Alternatives: keep them until the last 0.x before 1.0 (kinder to
   sites that skip releases, more names on the godoc meanwhile), or a clean break per step
   (simpler for Pannier, and each site edits by hand).
3. **The package names: `sitestrings`, `webhooks` beside `webhook`, and the new names in
   section 4** (`seo.Meta`, `seo.SiteMeta`, `forms.Control`, `forms.CaptchaProvider`,
   `sitestrings.Entry`)? Recommended: as listed. `strings` would clash with the standard
   library. `webhook` cannot take the sending side without a cycle (it would mean moving
   signing into `internal/` and changing the receivers' import). If one name for both sides
   matters more, the receivers' package could become `webhooks/verify` in step 5.
4. **Mail stays in the root?** Recommended: yes for now. The core sends mail itself, and a
   `pannier/mail` would clash with `go.laravel.com/mail` in the files that use both. If it
   should move, `pannier/mailing` (18 names) as a seventh step.
5. **Widgets and actions stay in the root?** Recommended: yes. `Widget` and `Action` take a
   `*Content`, and splitting their helper types into `pannier/dashboard` would leave one
   API in two packages.
6. **Commit the measuring programs** as their own small module under `scripts/rootsplit/`,
   so that every step re-measures, and they add no dependency to Pannier's module?
   Recommended: yes, in step 1.
7. **Order: menus first as the pilot, forms last?** Recommended: yes. Steps 1 to 3 fit in
   0.5. Seo, webhooks and forms can follow in 0.5 or later, one or two per release.

## Note, 2026-12-20: step 1 (menus) built

`pannier/menus` holds the seven names; the root keeps them in `deprecated_menus.go` for one
release. Where the code differed from this record:

- **More moved than section 1 expected.** `menus.Item` has a private field that marks an entry
  leading to a page of a page tree, which only its own package can set. So building `_menu`
  and the `Current`/`Active` helpers moved to `pannier/menus` with it. The root reaches the
  builder through a function value in `internal/menus` (`Build`) that `pannier/menus` sets when
  it loads, and `internal/menus` records which collections `menus.Collection` returned
  (`Provide`, `Provided`). The root imports `pannier/menus`, so both are always set.
- **`tests/deprecated_test.go` uses the old names on purpose**, so `go fix -inline -diff ./...`
  lists that one file in the root module, and `.golangci.yml` excludes it from the inline and
  deprecation checks only. App and the starters print nothing.
- **`go fix` puts the new import in the site's own group**; `goimports` users format once more
  (docs/upgrading.md says so).
- The CHANGELOG lists a move under **Deprecated**, not Breaking, since old code still
  compiles; the release that removes the names lists that under Breaking.
- The measuring programs are a module of their own under `scripts/rootsplit/`.

## Note, 2026-12-20: step 2 (redirects and site strings) built

`pannier/redirects` and `pannier/sitestrings` hold the nine names; the root keeps them in
`deprecated_redirects.go` and `deprecated_strings.go` for one release. As in step 1,
`internal/redirects` and `internal/sitestrings` record which collections the new packages
returned (`Provide`, `Provided`), and `internal/redirects` holds the context key of
`redirects.WithoutAuto` (`SkipAuto`, `AutoSkipped`), which the root's automatic redirects
read. Nothing generated changed. Where the code differed from this record:

- **`go fix` does not rewrite the site strings.** Section 6 says the 391 starter call sites
  are "all rewritten by `go fix` but `Long`". With Go 1.27.4 they are not. A call to
  `pannier.String` inside a call to `pannier.Strings` is two fixes that overlap, and while a
  package has one, `go fix -inline` writes nothing in that package, though it reports files
  updated, and asks to be run again for ever. Had it written the outer call, it would have
  put the whole argument list on one line (Fernhallow's 186 strings on one line). So
  Pannier's code and the starters were rewritten with `gofmt -r` on the three names, which
  keeps the layout, then `goimports`; `go fix -inline -diff ./...` now prints nothing in
  `app/` and each starter, and lists only `tests/deprecated_test.go` in the root module.
  docs/upgrading.md gives sites the same commands. `pannier.Redirects()`,
  `WithoutAutoRedirects` and the constants rewrite with `go fix` as section 5 says.
- **Nothing in the root needed to stay** beyond the glue section 2 names: `isRedirects`,
  `isStrings`, `prepareStrings`, the strings' hook and cache, and all of `redirects*.go` but
  the four names.
- **Section 3's diagram shows direct imports only.** `internal/sitestrings` keeps the
  translation sources, so it imports `store`, `access` and `go.laravel.com/db`, and
  `pannier/sitestrings` brings them in with it. None of them imports the root or the HTTP
  layer.

## Note, 2026-12-20: step 3 (calendars and agents) built

`pannier/calendars` holds `Block`, `FeedPath` and `FetchTask`; `pannier/agents` holds
`Config`, `DefaultPath` and the six limits' defaults. The root keeps the eleven old names in
`deprecated_calendars.go` and `deprecated_agents.go` for one release, and `Config.Agents` is
a `*agents.Config`, so `Config{Agents: &pannier.Agents{…}}` still compiles. `FetchTask` keeps
its value (`pannier:calendars fetch`). `go fix -inline` rewrote `app/` and one root test;
`tests/agents_test.go` was moved by hand, since `go fix` writes nothing in the `tests`
package while `tests/deprecated_test.go` holds an overlapping fix (step 2's finding, seen
here with types alone). Nothing generated changed. The architecture test's core list gains
`agents` and `calendars`. Where the code differed from this record:

- **Filling in the defaults stays in the root.** `Agents.withDefaults` was a method; a
  method on `agents.Config` would have to be exported to be called from the root, which adds
  a name section 4 does not list. It is the root's `agentsWithDefaults` now, with
  `agentMaxBody`, which no site sets.
- **Section 6's row says the root files are calendars.go, agents.go and pannier.go**, and
  `agents_internal_test.go` and `cachetables_test.go` too, as the "root tests" in the
  group table say. Starters had no call site, as measured.

## Note, 2026-12-20: 0.5 released

Steps 1 to 3 shipped in v0.5.0. Their old names go in 0.6; steps 4 to 6 come later.

## Note, 2026-12-20: step 4 (seo) built

`pannier/seo` holds the nineteen names beside the JSON-LD types: `Meta`, `SiteMeta`,
`MetaTag`, `Page`, `Image`, `Alternate`, `OpenGraph`, `Twitter`, `Checks` and the ten
`Check…` constants. It still imports only the standard library: the moved types are plain
structs with their `MarshalJSON`, and the checks' names are strings. The root keeps the old
names in `deprecated_seo.go` until 0.7, and `SharePreset`, `Content.SEOPage`,
`Pannier.SiteSEO`, the head, the checks and the JSON-LD glue. `pannier:generate --go`
writes `SEO *seo.Meta`; the only golden change is `internal/fixture/blog/types_gen.go`, as
section 7 expected. `_seo`, `GET /api/v1/seo/site`, the OpenAPI and TypeScript goldens and
the checks' ids and messages do not change. Where the code differed from this record:

- **`SiteSEO` had private fields.** It carried the media IDs of the share image and the logo
  (`image`, `logo`) until they were resolved. A package below the root cannot keep fields
  the root sets, so the root wraps the moved type in an unexported `siteDefaults`
  (`seo.SiteMeta` embedded, with the two IDs), and `Pannier.SiteSEO` returns its
  `SiteMeta`. No hook was needed, unlike step 1.
- **A variable named `seo` hides the package.** Handlers in `app/`, the starters and one
  test kept a page's metadata in a variable called `seo`. Where it hid the package,
  `go fix` imported it a second time as `seo0` (Journal's `hasLanguage`,
  `tests/seo_checks_test.go`); elsewhere the code compiled with the variable shadowing the
  package. Those variables are `meta` now, renamed with a type-checked program rather than
  by hand. docs/upgrading.md tells sites to do the same.
- **The `tests` package.** As in steps 2 and 3, `go fix -inline` wrote nothing there while
  `tests/deprecated_test.go` held its fixes. Setting that one file aside for the run let
  `go fix` rewrite the four other test files; the file then came back. With it back,
  `go fix -inline -diff ./...` exits 1 and prints only "1 of 64 fixes skipped" for
  `tests`, no diff: it does not list `deprecated_test.go` by name, as step 1's note says.
  The measuring programs show the old names are used only there.
- **Section 6's row** names seo*.go, site.go, computed.go and gogen.go. `sitemap.go` and
  `llms.go` changed too (types in their signatures), and the root test
  `seo_head_test.go`. The starters had 36 call sites, not 33. `SEOChecks` is the only
  variable, as counted; the ten `Check…` names are constants, not functions.
- **One message changed:** `{{seo}}` given the wrong type now says it needs "a record's
  _seo or a *seo.Meta" instead of "a *pannier.SEO". The checks' messages do not change.

## Note, 2026-12-21: step 5 (webhooks) built

`pannier/webhooks`, beside the receivers' `pannier/webhook` (which does not change), holds
the twenty-one names of section 4: `Config`, `Declared`, `DeclaredSync`, `Webhook`,
`Attempt`, `Message`, `MessageQuery`, `Input`, `Header`, `TestResult`, `PassResult`, the
events `Failed` and `Disabled`, `Events`, `Families`, `RotationOverlaps`, `DeliverTask`,
`PruneTask`, `MaxHeaders`, `MaxConcurrency` and `DefaultRotationOverlap`. The root keeps
the old names in `deprecated_webhooks.go` until 0.7, and `WebhookService`,
`DeliverWebhooks`, `SyncDeclaredWebhooks`, `PruneWebhooks` and the `Webhooks()` methods;
`Config.Webhooks` is a `webhooks.Config`. The tasks keep their values, so the scheduler's
locks do not change. Nothing generated changed, and `make update-golden` changed nothing.
`go fix -inline` rewrote `internal/testkit`, one root test and the tests; only the three
variables in one test were moved by hand. Where the code differed from this record:

- **The clash was an import, not a variable.** No variable was called `webhooks`, but the
  root (`pannier.go`, `local_webhooks.go`) and six test files imported `internal/webhooks`
  under its own name. They import it as `hooklog` now, before `go fix` ran, so it did not
  add a `webhooks0`.
- **Section 3's row is the direct imports.** `internal/webhooks` brings `internal/netguard`
  and the store's packages (`schema`, `audit`, `version`, `go.laravel.com/db`), none of which
  imports the root or the HTTP layer. The architecture test's core list gains `webhooks` and
  `internal/webhooks`, and its allowed internal packages `internal/webhooks` and
  `internal/netguard`.
- **The events are the same events.** Laravel Go keys listeners by the event's type, and an
  alias is the same type, so a listener of `pannier.WebhookFailed` hears `webhooks.Failed`
  (`tests/deprecated_test.go` checks both events). Queued listeners turn the event into the
  site's own job before it is queued, so nothing stored names the event's type. Only Laravel
  Go's listing of listeners shows the new path (`…/pannier/webhooks.Failed`).
- **`PassResult` had no use.** The service returns its own; the public type moved as listed.
  Three unexported limits in `webhooks.go` (`maxWebhookName`, `maxWebhookURL`,
  `maxHeaderValue`) were unused copies of `internal/webhooksvc`'s and are gone.
- **`Webhook`, `Message` and `Attempt` stay aliases of `internal/webhooks`' types**, as they
  were in the root, so their fields are documented there, not on the package's page.
- **One message changed:** a declared webhook with an unknown event now says it is "not one
  of webhooks.Events or webhooks.Families" instead of naming the root's variables.
- **The tests package.** As in step 4, `tests/deprecated_test.go` was set aside for the run;
  with it back, `go fix -inline -diff ./...` prints only "1 of 83 fixes skipped" for `tests`.
  The measuring programs show the twenty-one names declared only in `deprecated_webhooks.go`
  and used only by that test. Section 6's counts held: 68 call sites (63 in `tests/`, 3 in a
  root test, 2 in `internal/testkit`) and 7 mentions in the guides.

## Note, 2026-12-21: step 6 (forms) built

What `pannier/forms` held (definitions, blocks, checks, messages) is `internal/forms` now,
which the store, the admin, webhooks and the fixture import, and which replaces `forms` in
the architecture test's core list. `pannier/forms` holds the twenty-five names of section
4: `Collection`, `CollectionOption`, `Localized`, `Name`, `Definition`, `Config`,
`RateLimits`, `Form`, `Control`, `CaptchaProvider`, `Turnstile`, `HCaptcha`, `ReCAPTCHA`,
`CaptchaError`, the three `…VerifyURL`, `ConfirmationEmail`, `SubmissionEmail`, `Answer`,
`PersonExport`, `PersonSubmission`, `DefaultPath`, `DefaultMaxBody` and `PruneTask`. Beside
them it keeps aliases of what sites used: `Definition` and the types its fields name
(`Field`, `Option`, `Captcha`, `Confirmation`, `ConfirmEmail`, `Notification`, `RichText`),
`Check`, `Errors`, `Problem`, `Messages`, `DefaultMessages`, and the message keys, field
types, statuses and displays as constants. The root keeps the old names in
`deprecated_forms.go` until 0.7, and `FormsService`, `SendSubmissionMail`, `Pannier.Forms`,
`PruneSubmissions`, the local API and the forms ↔ mail glue; `Config.Forms` is a
`forms.Config`. The captcha providers moved with their checks and call the same URLs with
the same requests; the root still reads their keys from the environment and tells
`pannier:doctor` about them. `FormsPruneTask` keeps its value (`pannier:forms prune`), and
the mail log's kinds (`pannier.ConfirmationEmail`, `pannier.SubmissionNotification`) are
stored strings and do not change. Nothing generated changed, and `make update-golden`
changed nothing. `go fix -inline` rewrote the root, `app/`, Journal, Studio and the tests;
`LocalizedForms` was moved with `gofmt -r`. Where the code differed from this record:

- **The clashes.** As section 4 says: the root's `Captcha` interface is
  `forms.CaptchaProvider`, since `forms.Captcha` is the definition's struct; `FormsOption` is
  `forms.CollectionOption`, since `forms.Option` is a select's choice. Today's
  `forms.Collection(bool)` could not stay compatible: `forms.Collection(opts...)` takes its
  name. Only the generators' fixture called it, and it calls `internal/forms` now; the
  CHANGELOG lists it under Breaking with the one-line fix. So do the old package's helpers
  for Pannier's own use (`Blocks`, `CheckForm`, `Parse`, the `Field…`, `Sub…` and `Rule…`
  names, the limits), which no site, starter or guide used and which stay internal.
- **`Form` had private fields.** Its messages, the visitor's locale chain and the captcha
  script's path, and each `Control`'s link to its `Form`, are set by the root. As in step
  1, `internal/forms` holds a function value (`Attach`) that `pannier/forms` sets when it
  loads, with a `View` struct for the three values; the root builds the `Form` from its
  exported fields and calls `Attach`. `internal/forms` also records which collections
  `forms.Collection` returned (`Provide`, `Provided`), and holds the captcha's error key.
- **A struct field changed.** `Form` embedded `FormDefinition`, an alias, so its embedded
  field was called `FormDefinition`; it embeds `forms.Definition` now, and the field is
  `Definition`. Promoted fields and methods (`form.Slug`, `form.Field(name)`) do not change,
  and nothing measured used the field by name. Keeping it would have meant a twenty-sixth
  name in `pannier/forms`.
- **Section 3's row is the direct imports, and it is short.** `pannier/forms` also imports
  `go.laravel.com/mail` (the emails' `Build`), `go.laravel.com/httpclient` and
  `github.com/google/uuid` (the providers' checks), `go.laravel.com/validation` (`Form`'s
  methods take `validation.Errors`) and `internal/brand` (the views' and the task's names),
  as section 2 allowed. It is not a core package; `TestFormsSitsBelowTheHTTPLayer` keeps it
  off Laravel Go's HTTP layer and the admin and API packages.
- **Import aliases.** The root's forms files import `internal/forms` as `internalforms`, as
  steps 1 and 2 did, before `go fix` ran, so it did not add a `forms0`. No variable was
  called `forms` where an old name was used.
- **Three developer messages changed:** the errors for a misnamed or repeated forms
  collection, the `pannier:doctor` line without forms and its captcha advice, and
  `pannier:forms` without forms name `forms.Collection()` and `forms.Turnstile{}` instead
  of the root's names. Messages visitors see do not change.
- **The tests package.** As in steps 4 and 5, `tests/deprecated_test.go` was set aside for
  the run; with it back, `go fix -inline -diff ./...` prints only "1 of 115 fixes skipped"
  for `tests`. The measuring programs show the twenty-five names declared only in
  `deprecated_forms.go` and used only by that test. A test in `tests/forms_test.go` keeps a
  0.5-style `forms.Definition{…}` checked with `forms.Check` working; it stays after 0.7.
- **Section 6's counts held** for `app/` (8: `FormsCollection` four times in the seeders,
  `Forms`, `FormsConfig`, `Captcha`, `Turnstile`) and the starters (4: `pannier.Forms` and
  `LocalizedForms` in Journal and Studio). The guides' mentions were in the five files
  counted, 20 of them in docs/forms.md; the `pannier.ConfirmationEmail` in docs/mail.md
  names the mail log's kind and stays.

## Note, 2026-12-22: 0.5's names removed

The names of steps 1 to 3 left the root for 0.6, as section 5 decided: `deprecated_menus.go`,
`deprecated_redirects.go`, `deprecated_strings.go`, `deprecated_calendars.go` and
`deprecated_agents.go`, with their tests in `tests/deprecated_test.go`. Section 5 did not say
what this means for a site that skips a release: `go fix` rewrites a name only while it
exists, so a site on 0.4 has to stop at v0.5.1 on its way to 0.6. docs/upgrading.md says so.
The names of steps 4 to 6 go in 0.7 the same way.

## Note, 2026-12-22: 0.6 released

Steps 4 to 6 are released, and the names of steps 1 to 3 are gone. The split is done but for
removing the names of steps 4 to 6, in 0.7.
