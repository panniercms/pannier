# Upgrading Pannier

A Pannier site is a Go program that depends on Pannier, as a Laravel app depends on
`laravel/framework`. Upgrading changes which Pannier your code is built against. It never
changes your code, and it keeps your content.

## What lives where

| Part | Where it is | Who changes it | What an upgrade does to it |
| --- | --- | --- | --- |
| Your site: collections, pages, templates, routes, `bootstrap/`, tests | Your repository | You | Nothing. It is compiled against the new Pannier. |
| `go.mod` and `go.sum` | Your repository | `go get` | Records the new version and its checksum. |
| Pannier, with its admin already built | Go's module cache (`go env GOMODCACHE`), outside your project, read-only | Us | The new version is downloaded beside the old one. |
| Laravel Go | Go's module cache | The Laravel team | Moves up if the new Pannier needs a newer one. |
| Your content: records, users, history, media | The database and the media disk | Editors and visitors | `pannier:migrate` adds Pannier's new tables and columns. Your records stay. |

There is no `vendor/` folder to update and nothing to install on the server: the build
puts your code, Pannier, the admin and Laravel Go into one binary.

## A site made from a starter

`pannier-new` copies a starter into your project once. From then on that code is yours,
like a `laravel/laravel` skeleton after `composer create-project`, and an upgrade never
overwrites it. A release's Breaking section covers starter code too, since it uses the
same API as yours. Each release's CHANGELOG also links the diff of `starters/` between
two versions, for anyone who wants to copy an improvement by hand.

## Steps

1. **Read the release notes.** The CHANGELOG lists Breaking changes first, each with what
   to change. Upgrade one minor version at a time while Pannier is on 0.x, so each step's
   notes are short.
2. **Update the dependency** on your machine:

   ```sh
   go get github.com/panniercms/pannier@v0.6.0   # the release you are going to
   go mod tidy
   ```

3. **Build and test**, and fix what the compiler names:

   ```sh
   go build ./... && go test ./...
   ```

   A renamed or changed function, field or type fails the build at the exact line, before
   anything is deployed. The compiler stops after ten; `go build -gcflags=-e ./...` lists
   them all. Commit the upgrade on its own (`go.mod`, `go.sum` and the code it changed), so
   that you can go back in one step.
4. **Try it on a copy of your data.** Restore a recent backup into a local database
   ([backups.md](backups.md)), then run the new build against it:

   ```sh
   go run . migrate
   go run . pannier:migrate --dry-run   # reads the plan, changes nothing
   go run . pannier:migrate
   go run . pannier:doctor
   ```

   A rule that changed and that your site breaks (0.3 reserving the collection name
   `calendars`, for example) stops the application at start-up with a message naming it;
   the Breaking section says what to do.
5. **Deploy.** On the server:
   1. Take a backup: `pannier:backup` (or your PostgreSQL backups).
   2. Stop the site and its worker and scheduler, and replace the binary.
   3. Run `migrate`, then `pannier:migrate`.
   4. Start the site, then `queue:work` and `schedule:work`. A running worker that was not
      stopped needs `queue:restart` so it loads the new code.
   5. Run `pannier:doctor`, and open the admin.

   **Migrate before the new version takes visitors.** From 0.6, a server whose database lacks
   its migrations answers every page with `503` ("Back in a moment"), and its log says what
   to run; it serves as soon as they have run, without a restart. When you replace servers
   one by one, run the new build's `migrate` and `pannier:migrate` first: 0.5.1 keeps serving
   a database migrated for 0.6. A balancer should check a real page, since the health
   address (`Routes.Health`, such as `/up`) is answered before Pannier and stays `200`.

## Moved names

Before 1.0, some of Pannier's names move from the root package into packages of their own
([ADR 0054](adr/0054-split-the-root-package.md)): `pannier.MenuItem` became `menus.Item`
in 0.5, for example. The release that moves a name keeps the old one for one release,
marked deprecated, and the release after removes it. The CHANGELOG lists each move under
Deprecated. Go rewrites your code for you:

**Do not skip a release that moves names.** `go fix` rewrites an old name only while Pannier
still has it. The names of 0.6 are gone in 0.7, so a site on 0.6 runs the commands below on
v0.6.2, and then goes to 0.7: `go fix -inline -diff ./...` exits with 1 while old names are
left.

In the same way, the names of 0.5 are gone in 0.6, so a site on 0.4 goes to v0.5.1 first, runs
the commands below, and then goes to 0.6. Straight from 0.4 to 0.6, the build names each old
name as undefined, and you rewrite them by hand from the table. On 0.5.1, finish there
first too: while `go fix -inline -diff ./...` exits with 1, old names are left.

```sh
go get github.com/panniercms/pannier@v0.5.1
go fix -inline ./...                                   # old names → new, imports too
go run . pannier:generate --go content/types_gen.go    # generated types use the new names
go build ./... && go test ./...
```

`go fix -inline ./...` runs only the fixer that rewrites deprecated names (plain
`go fix ./...` also modernises other code). It leaves two things alone: generated files,
which `pannier:generate --go` writes again, and variables such as `pannier.LocalizedMenus`,
which the CHANGELOG names with what to write instead. Until you regenerate your Go types,
`pannier:generate --go content/types_gen.go --check` fails, though the old file still compiles.
`go fix -inline -diff ./...` prints nothing once no old name is left.
`go fix` adds the new import beside your own packages; if you format with `goimports`, run
it once more so the import joins Pannier's group.

| Old | New | Moved in |
| --- | --- | --- |
| `pannier.Menus(…)`, `MenusOption`, `LocalizedMenus` | `menus.Collection(…)`, `menus.Option`, `menus.Localized` | 0.5, old name removed in 0.6 |
| `pannier.MenusCollection`, `MenuKey`, `MenuItem`, `MenuLink` | `menus.Name`, `menus.Key`, `menus.Item`, `menus.Link` | 0.5, old name removed in 0.6 |
| `pannier.Redirects()` | `redirects.Collection()` | 0.5, old name removed in 0.6 |
| `pannier.RedirectsCollection` | `redirects.Name` | 0.5, old name removed in 0.6 |
| `pannier.DefaultMaxRegexRedirects` | `redirects.DefaultMaxRegex` | 0.5, old name removed in 0.6 |
| `pannier.WithoutAutoRedirects(ctx)` | `redirects.WithoutAuto(ctx)` | 0.5, old name removed in 0.6 |
| `pannier.Strings(…)` | `sitestrings.Collection(…)` | 0.5, old name removed in 0.6 |
| `pannier.String(name, value, …)` | `sitestrings.String(name, value, …)` | 0.5, old name removed in 0.6 |
| `pannier.SiteString` | `sitestrings.Entry` | 0.5, old name removed in 0.6 |
| `pannier.Long` (a variable) | `sitestrings.Long` | 0.5, old name removed in 0.6 |
| `pannier.StringsCollection` | `sitestrings.Name` | 0.5, old name removed in 0.6 |
| `pannier.CalendarBlock` | `calendars.Block` | 0.5, old name removed in 0.6 |
| `pannier.CalendarFeedPath` | `calendars.FeedPath` | 0.5, old name removed in 0.6 |
| `pannier.CalendarsFetchTask` | `calendars.FetchTask` | 0.5, old name removed in 0.6 |
| `pannier.Agents` (`Config.Agents: &pannier.Agents{…}`) | `agents.Config` (`Config.Agents: &agents.Config{…}`) | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentsPath` | `agents.DefaultPath` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentCallsPerMinute` | `agents.DefaultCallsPerMinute` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentWritesPerMinute` | `agents.DefaultWritesPerMinute` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentWritesPerDay` | `agents.DefaultWritesPerDay` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentMaxUpload` | `agents.DefaultMaxUpload` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentMaxResult` | `agents.DefaultMaxResult` | 0.5, old name removed in 0.6 |
| `pannier.DefaultAgentCallTimeout` | `agents.DefaultCallTimeout` | 0.5, old name removed in 0.6 |
| `pannier.SEO` | `seo.Meta` | 0.6, old name removed in 0.7 |
| `pannier.SiteSEO` | `seo.SiteMeta` | 0.6, old name removed in 0.7 |
| `pannier.SEOMeta` | `seo.MetaTag` | 0.6, old name removed in 0.7 |
| `pannier.SEOPage` (`Site().SEOPage(r, pannier.SEOPage{…})`) | `seo.Page` (`Site().SEOPage(r, seo.Page{…})`) | 0.6, old name removed in 0.7 |
| `pannier.SEOImage`, `SEOAlternate`, `SEOOpenGraph`, `SEOTwitter` | `seo.Image`, `seo.Alternate`, `seo.OpenGraph`, `seo.Twitter` | 0.6, old name removed in 0.7 |
| `pannier.SEOChecks` (a variable) | `seo.Checks` | 0.6, old name removed in 0.7 |
| `pannier.CheckTitle`, `CheckDuplicateTitle`, `CheckDuplicateDescription`, `CheckDescription`, `CheckShareImage`, `CheckAltText`, `CheckHidden`, `CheckCanonical`, `CheckURLChange`, `CheckSameURL` | the same names in `seo` (`seo.CheckTitle` …) | 0.6, old name removed in 0.7 |
| `pannier.WebhooksConfig` (`Config.Webhooks: pannier.WebhooksConfig{…}`) | `webhooks.Config` (`Config.Webhooks: webhooks.Config{…}`) | 0.6, old name removed in 0.7 |
| `pannier.DeclaredWebhook`, `DeclaredSync` | `webhooks.Declared`, `webhooks.DeclaredSync` | 0.6, old name removed in 0.7 |
| `pannier.Webhook`, `WebhookAttempt`, `WebhookMessage`, `WebhookMessageQuery` | `webhooks.Webhook`, `webhooks.Attempt`, `webhooks.Message`, `webhooks.MessageQuery` | 0.6, old name removed in 0.7 |
| `pannier.WebhookInput`, `WebhookHeader`, `WebhookTestResult`, `PassResult` | `webhooks.Input`, `webhooks.Header`, `webhooks.TestResult`, `webhooks.PassResult` | 0.6, old name removed in 0.7 |
| `pannier.WebhookFailed`, `WebhookDisabled` (events) | `webhooks.Failed`, `webhooks.Disabled` (the same events: a listener under either name hears them) | 0.6, old name removed in 0.7 |
| `pannier.WebhookEvents`, `WebhookFamilies`, `RotationOverlaps` (variables) | `webhooks.Events`, `webhooks.Families`, `webhooks.RotationOverlaps` | 0.6, old name removed in 0.7 |
| `pannier.WebhooksDeliverTask`, `WebhooksPruneTask` | `webhooks.DeliverTask`, `webhooks.PruneTask` (same values) | 0.6, old name removed in 0.7 |
| `pannier.MaxWebhookHeaders`, `MaxWebhookConcurrency`, `DefaultRotationOverlap` | `webhooks.MaxHeaders`, `webhooks.MaxConcurrency`, `webhooks.DefaultRotationOverlap` | 0.6, old name removed in 0.7 |
| `pannier.Forms(…)`, `FormsOption`, `LocalizedForms` (a variable) | `forms.Collection(…)`, `forms.CollectionOption`, `forms.Localized` | 0.6, old name removed in 0.7 |
| `pannier.FormsCollection`, `FormDefinition` | `forms.Name`, `forms.Definition` | 0.6, old name removed in 0.7 |
| `pannier.FormsConfig` (`Config.Forms: pannier.FormsConfig{…}`), `FormRateLimits` | `forms.Config` (`Config.Forms: forms.Config{…}`), `forms.RateLimits` | 0.6, old name removed in 0.7 |
| `pannier.Form`, `FormField` | `forms.Form`, `forms.Control` | 0.6, old name removed in 0.7 |
| `pannier.Captcha` (the interface) | `forms.CaptchaProvider` | 0.6, old name removed in 0.7 |
| `pannier.Turnstile`, `HCaptcha`, `ReCAPTCHA`, `CaptchaError`, `TurnstileVerifyURL`, `HCaptchaVerifyURL`, `ReCAPTCHAVerifyURL` | the same names in `forms` (`forms.Turnstile` …) | 0.6, old name removed in 0.7 |
| `pannier.ConfirmationEmail`, `SubmissionEmail`, `SubmissionAnswer` | `forms.ConfirmationEmail`, `forms.SubmissionEmail`, `forms.Answer` | 0.6, old name removed in 0.7 |
| `pannier.PersonExport`, `PersonSubmission` | `forms.PersonExport`, `forms.PersonSubmission` | 0.6, old name removed in 0.7 |
| `pannier.DefaultFormsPath`, `DefaultFormMaxBody`, `FormsPruneTask` | `forms.DefaultPath`, `forms.DefaultMaxBody`, `forms.PruneTask` (same value) | 0.6, old name removed in 0.7 |
| package `github.com/panniercms/pannier/webhook` | `github.com/panniercms/pannier/webhooks/receiver` (`webhook.Verify` → `receiver.Verify` …) | 0.7 |
| `Config.Workflows` | `Config.BackgroundWorkflows` (by hand) | 0.7 |
| `pannier:workflow` | `pannier:workflows` | 0.7 |
| `pannier:tokens notify` | `pannier:token --notify-expiring` | 0.7 |
| `POST /api/v1/releases/{id}/schedule` | `PUT` | 0.7 |
| `Pannier.Store()` | the content API: see [CHANGELOG](../CHANGELOG.md) | gone in 0.7 |

**Site strings need `gofmt -r` first (on 0.5).** `go fix` cannot rewrite a call inside another call
it rewrites, as in `pannier.Strings(pannier.String(…), …)`. While a package has one, it
writes nothing in that package, though it says it updated files, and rewriting the outer
call would put every string on one line. Rewrite the three names with `gofmt`, which keeps
your layout, add the import, then run `go fix` for the rest:

```sh
gofmt -w -r 'pannier.Strings -> sitestrings.Collection' .
gofmt -w -r 'pannier.String -> sitestrings.String' .
gofmt -w -r 'pannier.Long -> sitestrings.Long' .
goimports -w .        # or add "github.com/panniercms/pannier/sitestrings" by hand
go fix -inline ./...
```

`go fix -inline -diff ./...` exits with 1 while anything is left, even where it can show
no diff.

**A variable named `seo`.** Code that keeps a page's metadata in a variable called `seo`,
as in `seo, err := cms.Site().SEOPage(r, pannier.SEOPage{…})`, hides package `seo`.
Where that matters, `go fix` imports the package a second time as `seo0`. Rename the
variable (to `meta`, say) and drop the `seo0` import. `pannier.SEOChecks` is a variable,
so `go fix` leaves it alone: `gofmt -w -r 'pannier.SEOChecks -> seo.Checks' .`, then
`goimports -w .`.

**After any `gofmt -r`** the imports are yours to put right, since it rewrites names only:
`goimports -w .` (`go install golang.org/x/tools/cmd/goimports@latest`), or add the new
package and remove `github.com/panniercms/pannier` where nothing uses it any more.

**Webhooks.** The senders' names are in `pannier/webhooks`; package `pannier/webhooks/receiver`, for
receivers, does not change. `go fix` leaves the three variables alone:

```sh
gofmt -w -r 'pannier.WebhookEvents -> webhooks.Events' .
gofmt -w -r 'pannier.WebhookFamilies -> webhooks.Families' .
gofmt -w -r 'pannier.RotationOverlaps -> webhooks.RotationOverlaps' .
goimports -w .        # or add "github.com/panniercms/pannier/webhooks" by hand
```

A variable named `webhooks` hides the package, as one named `seo` does; rename it first.

**Forms.** The forms' names are in `pannier/forms`, the package that already held
`forms.Definition`, `forms.Check`, `forms.Messages` and `forms.DefaultMessages`; those keep
their names. `go fix` leaves the variable alone:

```sh
gofmt -w -r 'pannier.LocalizedForms -> forms.Localized' .
```

Run it after `go fix`, which adds the import when it rewrites `pannier.Forms(…)`. Two
things in `pannier/forms` changed with no old name to fall back on: `forms.Collection` takes
`forms.Localized` instead of a bool (write `forms.Collection(forms.Localized)` for
`forms.Collection(true)`, `forms.Collection()` for `false`), and the helpers Pannier used
itself (`forms.Blocks`, `forms.CheckForm`, `forms.Parse`, the `Field…`, `Sub…` and `Rule…`
names, the limits and the like) are internal now. A `Form`'s embedded definition is the
field `Definition` (it was `FormDefinition`); `form.Slug` and the other promoted fields read
as before.

## Trailing slashes (0.6)

From 0.6 a page asked for in the other form than the site's is sent to the site's with a
`301` ([seo.md](seo.md#trailing-slashes)). A site without `Site.TrailingSlash` keeps its
addresses, `/our-story`, but `/our-story/` no longer answers `200` with the same page: it
redirects to `/our-story`. Most sites have nothing to do. Check three things:

- **Links your templates write by hand** with a trailing slash (`href="/rooms/"`) still
  work, at the cost of a hop; write them without it, or build them with `route`, `url`, a
  record's `_url` or `Site().PagePath`. A site made from a starter before 0.6 has a few such
  links in its handlers (the language switcher's, for one), which matter only with
  `Site.TrailingSlash`; the starters' own now use `PagePath`. The test client follows
  redirects, so a test that asks for `/x/` still passes, on `/x`; `WithoutRedirects()`
  shows the `301`.
- **A route `Path` that ends with `/`** (other than `/`) stops the site at start-up with a
  message; write it without the slash, and set `Site.TrailingSlash` if your site's
  addresses end with one. The option is for the whole site, so if only some routes ended
  with `/`, choose which addresses change: without it, those routes' pages lose the slash;
  with it, every other page gains one. The ones that change do so everywhere at once
  (`_url`, canonical, `hreflang`, sitemap, menus), and their old form answers with a `301`,
  so links and search results keep working either way. Fewer changed addresses is better.
- **A site moved from WordPress**, whose old addresses end with `/`: set
  `Site.TrailingSlash: true` to keep them. Every `_url`, canonical and sitemap entry then
  ends with a slash, with no write and no redirect to add.

Only HTML pages that answer `200` are redirected; JSON routes, feeds, files, the API, the
admin and media files are not.

## A private disk for forms (0.6)

Forms can take files from 0.6 ([forms.md](forms.md)), and Pannier keeps them on a private
disk. A site with the forms collection checks that disk at start-up, even when no form asks
for a file, since an editor can add a file field at any time. Laravel Go's own `local` disk
(`storage/app/private`) is the default and needs nothing. The site stops with a message
naming `Forms.Disk` when that disk is missing, public, or your media disk; name another:

```go
Forms: forms.Config{Disk: "private"}, // a disk in config.Filesystems.Disks
```

Do not share the disk between sites, or between staging and production.

A site that copied `pannier::form` or `pannier::field` into
`resources/views/vendor/pannier/` keeps its copies, which have no file input: copy them
again (`laravel vendor:publish pannier form` and `field`) before an editor adds a file
field, or add the `enctype`, the file input and the files script from Pannier's own.
Backups are format 2 from 0.6 and hold the forms' files; keep a 0.5 binary's backups,
which 0.6 restores, but a 0.5 binary cannot restore a backup made by 0.6.

## Emails take the context (0.6)

Pannier 0.6 needs Laravel Go v0.5.0, where an email's `Build` and a notification's
`Messages` take the context first. The build names each one:

```go
func (c Confirmation) Build(ctx context.Context) mail.Message { … }
```

Add the argument and the `context` import; a test that calls `Build` itself passes
`client.Context()`. Laravel Go's
[upgrade guide](https://github.com/laravel/go-framework/blob/v0.5.0/docs/upgrade.md) lists its
other changes, among them: a query outside a transaction is run once more when the database
connection drops, so a write of your own that must not happen twice needs a transaction or a
unique index.

## Languages, dates and routes (0.6)

From 0.6 Pannier's language is Laravel Go's current language
([localisation.md](localisation.md#pages-in-each-language)). A site that does nothing gets
the same pages, with two differences on a site with locales: a page's `{{htmlLang}}` and
Laravel Go's own messages are in the page's language rather than `APP_LOCALE`'s, and
`{{form .form}}` without a locale renders the page's language's form rather than the
default's.

**If you set `APP_LOCALE`**, check that it is your site's default locale. A job, a workflow or
a command that sets no language is in `APP_LOCALE`'s, where 0.5 read the default locale, so
a site in Greek first with `APP_LOCALE=en` would write its jobs' emails in English. Without
`APP_LOCALE` it is the default locale, as before. `pannier:doctor` says which it is, under
"default language".

**What a site can delete:**

- **Its own language from the path.** A `locale(r)` that looks at `/el/…` is
  `pannier.LocaleOf(r)`.
- **Its own `{{tr .Locale "name"}}`** over `Site().StringIn` in emails: send the email with
  `mail.To(guest).Locale(booking.Locale)`, or from a job under `lang.WithLocale`, and the mail
  view's `{{str}}`, `{{menu}}` and `{{form}}` read that language.
- **Tables of month and day names**: `{{localdate .arrival "day"}}` or
  `i18n.FormatDate(locale, t, i18n.DateLong)`.
- **Routes registered once per locale** (`route.Prefix("/el").Name("el.")`, or a loop over
  `LocaleCodes`): one `content.Pannier.LocalizedRoutes(route, func(route *routing.Router) {
  … })`. Its routes in other locales are named with the code first (`el.room`); link to them
  with `{{localroute "room" "slug" .slug}}` or `pannier.RouteName(ctx, locale, "room")`. A
  site made from the Journal or Studio before 0.6 named them `article.de`; its copy keeps
  working until it moves, and then `route "article.de"` becomes `localroute "article"`. A
  route registered both ways stops the site at start-up, naming it.

## Laravel Go v0.6.0 (0.7)

Pannier 0.7 needs Laravel Go v0.6.0. Two of its changes can reach a site:

- **`Middleware.Proxies` is `TrustedProxies`.** A site made from a starter sets it in
  `bootstrap/app.go`; rename `m.Proxies` to `m.TrustedProxies`. The build names the line.
- **Some default table names changed**, and the build says nothing: a model of your own
  called `Feedback` now reads `feedback` where it read `feedbacks`. Only models without a
  `TableName` method are concerned. To keep the table, name it:

  ```go
  func (Feedback) TableName() string { return "feedbacks" }
  ```

Pannier's own tables and your collections' keep their names. If your site has a sign-in of its
own, `auth.Attempt` and `auth.Validate` now refuse a sixth try within a minute. Laravel Go's
[upgrade guide](https://github.com/laravel/go-framework/blob/v0.6.0/docs/upgrade.md) lists the
rest.

## Rolling back

Keep the previous binary until you are sure. To go back, stop the site, put the previous
binary back, and restore the backup taken in step 5 with `pannier:restore`. A newer
Pannier's migrations are not undone by the older binary: the backup is how you go back.
In your repository, revert the upgrade's whole commit: `go.mod` and `go.sum` with the code
that changed with them, since that code does not build against the old version.

## Versions

- **0.x (now):** any minor release (0.3 → 0.4) may break the public API, and its notes
  say how. Patch releases (0.4.0 → 0.4.1) never do.
- **1.x:** a minor or patch release never breaks your code. Something public is removed
  only after a release that marks it deprecated and names its replacement.
- **v2 and later:** Go puts the major version in the import path, so v2 is
  `github.com/panniercms/pannier/v2` and every import in your site changes (one search
  and replace). A site moves to v2 only when you change those imports; v1 and v2 can sit
  side by side while you do.

The policy is [ADR 0017](adr/0017-versioning-and-releases.md).

## Patching Pannier yourself

If you need a fix before it is released, clone Pannier, change it, and point your site at
your copy with a `replace` line in `go.mod`:

```sh
go mod edit -replace=github.com/panniercms/pannier=../pannier
```

Remove the line (`go mod edit -dropreplace=github.com/panniercms/pannier`) once the fix is
in a release. Please send the fix as a pull request too ([CONTRIBUTING.md](../CONTRIBUTING.md)).
