# Your first site in 15 minutes

This guide is for someone who knows PHP or JavaScript and has never written Go. You will
make a site from a starter, sign in to the admin, change the home page, add a field, add a
small collection of your own and show it on a page. Every command is written out; copy them
as they are.

If you know Laravel or a Node framework, most of it will feel familiar: a site is an
application with routes, handlers and templates, and Pannier is a package it uses. What is
different is that your content is described in Go, and Pannier makes the database tables,
the admin and the API from that description.

## 1. Install Go (2 minutes)

Pannier needs Go 1.27 or newer. Download the installer for your system from
[go.dev/dl](https://go.dev/dl/) and run it (on macOS with Homebrew, `brew install go` also
works). Then open a new terminal and check:

```sh
go version
```

It prints something like `go version go1.27.4 darwin/arm64`. You also need `make`, which
macOS and Linux have. On Windows, use WSL.

There is nothing else to install: no database server, no Node, no PHP. The site uses SQLite,
a database in a file.

## 2. Make the site (1 minute)

```sh
go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite
```

`go run` downloads the `pannier-new` program and runs it, as `npx` would. It copies the
Studio starter, the site of a small design studio, into a new directory `mysite`, with its
collections, templates, styles and demo content. The first time, Go downloads Pannier and
its dependencies, which can take a minute or two on a slow connection.

The site is yours from now on. Nothing ties it to the starter: change anything you like.

## 3. Run it (1 minute)

```sh
cd mysite
make dev
```

`make dev` creates the database, loads the demo content and starts the site. Among its
output it prints the admin's email and password, **once**:

```
  Created a development admin account. This password is shown only once.
    Email:    admin@example.com
    Password: …

  Lost it? Make a link to set another: go run . pannier:user admin@example.com --reset
```

Copy the password somewhere. The last line says where the site is:

```
Server running at `http://127.0.0.1:8000`. Press Ctrl+C to stop.
```

Open <http://localhost:8000> to see the site, and <http://localhost:8000/admin> for the
admin.

**If port 8000 is taken** (Laravel's `artisan serve` uses it too), `make dev` says so before
it sets anything up, and names a free one. Open the file `.env` in `mysite`, add the line
`SERVER_PORT=8001`, change `APP_URL` to `http://localhost:8001`, and run `make dev` again.
Use 8001 in the addresses below.

**If you lost the password**, run `go run . pannier:user admin@example.com --reset` in
`mysite` while the site runs, and open the link it prints.

## 4. Change the home page (2 minutes)

1. Sign in at <http://localhost:8000/admin> with the email and password.
2. Choose **Content** in the sidebar, then **Home page**, the first icon beside it (a house).
   The page opens with its outline on the left and a live preview on the right.
3. In the outline, choose the first block, **Hero**, and change its **Heading**. The preview
   follows as you type. (Its **Emphasis** field names the words of the heading set in colour;
   change it too if those words are gone.)
4. Click **Save and publish** at the bottom.
5. Open <http://localhost:8000> in another tab: the new heading is on the site.

Until you publish, your changes are a draft that visitors do not see. Every save is kept:
**History** on the right shows each version, and can restore any of them.

## 5. Add a field (3 minutes)

Collections are the kinds of content a site has. Studio's are in `content/content.go`. Open
`mysite` in your editor (VS Code with the Go extension is a good choice) and find `var Team`,
the people of the studio. Add a line for a website, after the `bio` field:

```go
		schema.LongText("bio", schema.Label("Biography"), schema.Max(600), schema.Localized),
		schema.URL("website", schema.Help("Their own site, if they have one.")),
```

Each field is a function call: `schema.URL` makes a field that holds a web address. The
admin, the database and the API all follow from this one line.

Stop the site with Ctrl+C in its terminal, then update the database and start it again:

```sh
go run . pannier:migrate
go run .
```

`pannier:migrate` compares the collections with the database, says what it does ("Add
column team.website") and does it. A change that could lose data, such as removing a field,
is never made unless you ask for it.

In the admin, open **Content**, then **Team** (the icon with two people), choose a person,
fill in **Website**, and click **Save**.

Now show it on the site. Templates are in `resources/views`, written in Go's template
language: `{{.name}}` prints a field, as `{{ $name }}` would in Blade. Open
`resources/views/partials/blocks.html`, find the line `<h3>{{.name}}</h3>` in the team block,
and replace it with:

```html
          <h3>{{if .website}}<a href="{{.website}}">{{.name}}</a>{{else}}{{.name}}{{end}}</h3>
```

Save the file and reload <http://localhost:8000/about>: the name is a link. Templates are
read from disk while you develop, so a change to one needs no restart; a change to Go code
does.

## 6. Add a collection (3 minutes)

Now a kind of content of your own: events, with a title, a date, a place and a few words.
In `content/content.go`, add this after `var Testimonials = …` (after its closing `}`):

```go
// Events are what the studio is doing, listed at /events.
var Events = &schema.Collection{
	Name:     "events",
	Icon:     "calendar-days",
	Singular: "Event",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Max(120)),
		schema.Date("date", schema.Required, schema.Indexed),
		schema.Text("place", schema.Max(120)),
		schema.LongText("summary", schema.Max(300)),
	},
}
```

and add `Events` to the list of collections further down, in `pannier.MustNew`:

```go
	Collections: []*schema.Collection{
		Home, Pages, Services, Team, Testimonials, Events,
```

Stop the site, then:

```sh
go run . pannier:migrate
go run .
```

Under **Content**, the admin now has **Events** (a calendar), with a table, an editor,
drafts and history. Click **New**, write the event's title in the heading at the top, fill in
the date and place, and click **Create and publish**. Add one or two.

`Icon` is one of the [icons the admin has](admin-layout.md#icons); a name it does not have
stops the site at startup with a message saying so.

## 7. Show it on a page (3 minutes)

A page needs a route, a handler and a template, as in Laravel or Express.

**The handler** reads the events and renders a template. Create the file
`handlers/events.go`:

```go
package handlers

import (
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// EventsPage is what the events template reads.
type EventsPage struct {
	Layout
	Events []store.Record
}

// Events lists the published events, the soonest first.
func Events(r *web.Request) *web.Response {
	site := pannier.From(r).Site()
	list, err := site.Collection("events").Sort("date").Limit(50).List(r)
	if err != nil {
		return web.Fail(err)
	}
	meta, err := site.SEOPage(r, seo.Page{Title: "Events", Path: r.URL.RequestURI(), Locale: pannier.LocaleOf(r)})
	if err != nil {
		return web.Fail(err)
	}
	data := EventsPage{Events: list.Items}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	return web.View("events", data)
}
```

`pannier.From(r).Site()` reads content as a visitor sees it: published records only. Go
reports errors as values rather than exceptions, so each call that can fail is followed by
`if err != nil`.

**The route.** In `routes/web.go`, add a line beside the others:

```go
		route.Get("/services/{slug}", handlers.Service).Name("service")
		route.Get("/events", handlers.Events).Name("events")
```

**The template.** Create `resources/views/events.html`:

```html
{{template "layout" .}}

{{- define "content" -}}
<section class="block">
  <div class="wrap">
    <h1>Events</h1>
    <ul>
      {{range .Events}}
      <li>
        <strong>{{.title}}</strong>, {{localdate .date "long"}}{{with .place}}, {{.}}{{end}}
        {{with .summary}}<p>{{.}}</p>{{end}}
      </li>
      {{else}}
      <li>Nothing planned yet.</li>
      {{end}}
    </ul>
  </div>
</section>
{{- end -}}
```

It fills the `content` part of the site's layout, so the page has the header, footer and
styles of every other. Stop the site, run `go run .` again, and open
<http://localhost:8000/events>.

To link to it, choose **Site** in the admin's sidebar, then **Menus** and **Main menu**.
Click **Add item**, choose **Address**, write `/events` as the address and `Events` as the
label, and click **Save**. The header shows it at once: menus have no drafts.

## What to read next

You have used most of what a site is made of. From here:

- [Collections](collections.md): every field kind, blocks, single documents and laying out
  the editor.
- [The local API](local-api.md): reading and writing content in Go, filters, and typed
  records (`make types`).
- [Starter sites](starters.md): the other starters, Journal and Fernhallow, and seeding
  content.
- [Search engines](seo.md) and [Menus](menus.md): titles, sitemaps, redirects and menus.
- [Putting a site online](deploy.md), then [Backups](backups.md) and
  [Upgrading Pannier](upgrading.md).

`go run . pannier:doctor` checks the site and names anything that needs attention, such as
email that is not set up yet.
