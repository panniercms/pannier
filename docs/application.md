# Your own application

The starters are the quickest way in ([starters.md](starters.md)). This is the other one:
Pannier in a Laravel Go application you start from nothing, or already have.

The reference app in [`app/`](../app) is a complete example; copy it, or start from
this file. Pannier is a Laravel Go package: list it in `laravel.Options.Packages`.

```go
// main.go
package main

import (
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/schema"
)

var articles = &schema.Collection{
	Name:   "articles",
	Drafts: true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(200)),
		schema.Slug("slug", "title", schema.Unique),
		schema.LongText("body"),
	},
}

func main() {
	laravel.Run(laravel.Options{
		Packages: []laravel.Package{pannier.MustNew(pannier.Config{
			Collections: []*schema.Collection{articles},
		})},
		Drivers: []db.Driver{sqlite.Driver, postgres.Driver},
		// Add Routes and Views for pages of your own; see "Render your own pages" below.
	})
}
```

```sh
go mod init example.com/site
go get github.com/panniercms/pannier@latest
go get go.laravel.com@v0.6.0 && go mod tidy
go run . key:generate          # writes .env with APP_KEY
```

Then add to `.env` what the reference app's `bootstrap` and
[`app/.env.example`](../app/.env.example) set for you: `DATABASE_URL`
(`sqlite:storage/pannier.sqlite`, and create the `storage` directory), `APP_ENV=local`
while you develop, `APP_CIPHER=aes-256-gcm`
([why](security/cryptography.md)), and `MAIL_MAILER=pannier` so email is set up in
the admin's Mail tool rather than written to the log ([docs/mail.md](mail.md)).
`SERVER_PORT` (8000 by default) and `APP_URL` say where it is served.
`go run . pannier:migrate` creates the tables, `go run . pannier:user you@example.com` the
first admin (its password is printed once), `go run .` serves the admin at
<http://localhost:8000/admin/>, and `go run . pannier:doctor` says what is still missing.

## Render your own pages

Pannier is headless (a front end in any language reads `/api/v1`) and can also be the
content layer of a monolith: the application reads content in its own process and
renders it with Laravel Go views, in the same binary as the admin.

```go
func Show(r *web.Request) *web.Response {
	article, err := pannier.From(r).Site().Collection("articles").
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover").
		First(r)
	if err != nil {
		return web.Fail(err) // 404 for an unknown or unpublished slug
	}
	return web.View("articles.show", article)
}
```

```html
<h1>{{.title}}</h1>
{{with .cover}}<img src="{{variant . "card"}}" srcset="{{srcset . "card" "card_2x"}}" alt="{{.alt}}">{{end}}
<div class="prose">{{richtext .body}}</div>
```

The handler gets a route, and the views are embedded in the binary; in `main.go`:

```go
//go:embed views
var files embed.FS // views/articles/show.html is the view "articles.show"

views, _ := fs.Sub(files, "views")
laravel.Run(laravel.Options{
	// Packages and Drivers as above
	Routes: laravel.Routes{Web: func(route *routing.Router, cfg *config.Config) {
		route.Get("/articles/{slug}", Show).Name("articles.show")
	}},
	Views: views,
})
```

Every read names who is acting: `Site()` (published content, whatever the Public role
allows; cannot write or read drafts), `Public()`, `Viewer(r)` (the editor signed in to
the admin, for previews), `As(principal)` or `System(name)`. Queries take the REST API's
filters, expansion and fields and give the same errors. The reference app's `/articles`
and `/pages/about` are built this way. See [docs/local-api.md](local-api.md).

## Behind a proxy

Laravel Go serves plain HTTP, so in production a proxy in front (Caddy, nginx, Traefik in
Coolify or Dokploy, a load balancer) does the TLS. Say which proxy to believe, or the
application takes every request for `http` from the proxy itself: links and share pictures
may be written as `http`, cookies are not `Secure`, and sign-in limits count all visitors
as one address.

```go
laravel.Options{
	Middleware: func(m *laravel.Middleware, cfg *config.Config) {
		m.TrustedProxies = []string{"10.0.0.0/8", "172.16.0.0/12"} // the proxy's network
	},
}
```

Name only networks where nobody but your proxy can reach the application. `"*"` trusts
whoever connects: use it only when the application's port is not open to anyone else.
`pannier:doctor` warns when `APP_URL` is https and no proxy is trusted. The starters read the
networks from `TRUSTED_PROXIES` ([deploy.md](deploy.md#what-to-set)).

Laravel Go does not compress what it sends, so let the proxy do it: `encode zstd gzip` in
Caddy, the `compress` middleware in Traefik, `gzip on` in nginx, or a CDN. A guide-length
page is a quarter of its size compressed.

## Cookies

A visitor gets no cookie from a page that needs none, so a site that only shows content sets
none at all. Laravel Go starts a session for every request and would send two with each page,
`laravel_session` and `XSRF-TOKEN`; on a site Pannier renders (`Site.Routes` or `Site.Pages`),
a page a visitor reads goes without them, and the session is not saved. It sends them when
the page uses the session:

- it has a form with the session's token ([Pannier's forms](forms.md), or `{{csrfField}}`): the
  cookies protect the form and bring its messages back;
- a handler put something in the session, such as a basket or a message for the next page, or
  signed someone in.

A browser that sent a session cookie, the admin, and requests other than GET and HEAD work as
Laravel Go has them. The session's cookies are the only ones this concerns, not those your code
or another company's script sets.

If a script of yours reads the `XSRF-TOKEN` cookie to post from a page without a form, put the
token in the page (`{{csrfToken}}`), or set `Site.VisitorSessions: true`, which sends both with
every page again. On https, browsers since 2023 need neither: they say where a request comes
from, and Laravel Go lets the site's own through.

## Extend it

Pannier is a library: your application imports it and adds behaviour through
`pannier.Config`, so you keep upgrading with `go get`.

```go
pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	Hooks: []pannier.Hook{{
		Name:       "publish-rules", // in logs, errors and pannier:doctor
		Collection: "articles",
		// Runs in the write's transaction, after validation.
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			if e.Op == version.Published && e.Values["body"] == nil {
				return store.Invalid("body", "Write something before publishing.")
			}
			return nil
		},
		// Runs after the outermost commit: cache purges, notifications.
		AfterWrite: func(ctx context.Context, e store.Event) { purgeCache(e.Record["slug"]) },
	}},
	// Add rules in code; the roles decide everything else.
	Authorization: func(roles access.Authorizer) access.Authorizer {
		return access.AuthorizerFunc(func(ctx context.Context, p access.Principal, a access.Action, subject string) access.Decision {
			if subject == "settings" && p.Kind == access.Token {
				return access.Decision{Reason: "Settings cannot be changed with a token."}
			}
			return roles.Decide(ctx, p, a, subject)
		})
	},
})
```

Hooks, their order and transactions, and the events you can listen to are in
[docs/hooks.md](hooks.md). See [ADR 0016](adr/0016-extension-points.md) for
what is planned next (custom field kinds, admin extensions) and
[ADR 0017](adr/0017-versioning-and-releases.md) for how releases and breaking
changes work.
