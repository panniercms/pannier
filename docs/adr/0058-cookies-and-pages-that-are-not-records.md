# 58. Cookies, and pages that are not records

Status: accepted, 2026-12-24, and built for 0.7.

## Context

Building panniercms.com found two things a site cannot do with Pannier, and had to write by
hand (about 150 lines). Both add to what 1.0 promises, so they are settled before it.

**Cookies.** Laravel Go's web group sets two cookies on every page: the session's and
`XSRF-TOKEN`. A visitor who only reads needs neither. They make a site owner wonder about a
cookie notice, and stop a CDN from keeping the page. Measured on the starters' pages in their
sitemaps, by whether a page has a form that carries the session's token:

| Starter | Pages with such a form | Pages without |
| --- | --- | --- |
| Studio | 1 | 11 |
| Fernhallow | 0 | 36 |
| Journal | 24 (a newsletter form on each) | 0 |

**Pages that are not records.** `/articles`, `/search` or a guide read from a file are routes
in Go. The sitemap and `llms.txt` list records only, so a site with such pages replaces both
files with its own.

## Decision

### 1. No cookie for a visitor who needs none

A page answers without the two cookies when all of these are true:

- it is a GET or HEAD of the site's own pages, not of the admin;
- the browser sent no session cookie;
- the session holds nothing: no sign-in, no message for the next page, nothing the site put
  there;
- the page does not contain the session's token, as a page with a form does.

So sites need no change: a page that uses the session still sets its cookies, and one that
does not, no longer does. Nor is such a visitor's session saved: with no cookie to find it
again, each page view would leave another in the database. It is **on for every site** Pannier
renders (`Site.Routes` or `Site.Pages`). `Site.VisitorSessions: true` brings the
old behaviour back, for a site whose own scripts read the `XSRF-TOKEN` cookie to post. (On
https, browsers since 2023 are let through without it.)

A form's page keeps its cookies. They are what protects the form and carries its errors back.

### 2. `Site.Pages`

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

- `seo.Page` is what a handler already gives `SEOPage` for such a page's search tags, so a
  site describes it once. It gains `Section`, the heading it is under in `llms.txt` ("Pages"
  by default), and `Updated`, for `<lastmod>`.
- They are listed in `/sitemaps/site-pages.xml`, which the index links to; no collection can have
  that name. `Locales` gives a page's versions in other languages, and `NoIndex` leaves it
  out.
- The function runs each time one of the files is asked for: only the site knows when its pages
  change. A wrong path or language is an error, not a page left out.
- The Journal lists its own: the home page, articles, topics, authors, archive. In Studio and
  Fernhallow every page a search engine should list is a record.

## Alternatives

- **Cookies off only when a site asks.** Safer for sites that exist, but new ones would go on
  setting them until someone finds the option. Before 1.0 is the time to change a default.
- **No session at all for visitors.** Forms would lose their protection in older browsers and
  their error messages.
- **A list of paths instead of a function.** Enough for `/articles`, not for guides read from
  files.

## Consequences

- A site that reads the `XSRF-TOKEN` cookie in its own script, on a page without a form, must
  set the option or put the token in the page. The CHANGELOG says so under Breaking.
- panniercms.com drops its own cookie middleware, sitemap and `llms.txt`.
