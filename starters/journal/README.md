# Journal

A Pannier starter: "Loom & Lever", a magazine-style site in English, in three
themes you pick in Site settings: **Bureau** (the default), **Studio** and **Signal**, each
light and dark. Articles with covers, authors and topics; pages built from blocks, in a
tree; search, an archive, feeds, sitemaps and search engine tags; a contact form and a
newsletter sign-up built with Pannier's forms. No JavaScript, and nothing from other sites:
each theme is two stylesheets and one font, served by the site.

This is your site now. Change anything; nothing ties it to the starter.

## Run it

```sh
make dev
```

That creates `.env` with a key if it is missing, the SQLite database in `storage/`, loads
the demo content, prints a development admin's email and password once, and serves the
site on <http://localhost:8000>. The admin is at <http://localhost:8000/admin>. Without
make:

```sh
go run . migrate && go run . pannier:migrate -n && go run . db:seed
go run .
```

If port 8000 is taken, set `SERVER_PORT` in `.env` to another port, and `APP_URL` to match
(links, feeds and sitemaps use it).

Signed in to the admin, you see an **edit bar** at the bottom left of each article, topic,
author and page: Edit opens it in the admin, and View draft shows unpublished changes,
to you only. Visitors never see it. In the admin, **Preview** on an article shows the site
beside the form, with what you type before you save. Neither needs anything in the
templates; see [docs/preview.md](https://github.com/panniercms/pannier/blob/main/docs/preview.md).

`go run . pannier:seed --users` also makes a demo editor account and prints its password
once.

## What is where

| Path | What |
| --- | --- |
| `content/content.go` | The collections (settings, authors, tags, articles, pages), the page blocks, the site strings with their English defaults, image sizes, languages and where each record lives on the site |
| `content/pages.go` | The pages that are not records, the home page and the lists, for the sitemap and `llms.txt` |
| `content/types_gen.go` | Go types for the collections; `make types` writes it again after a change |
| `handlers/` | The pages (below), the feeds and the 404 page |
| `handlers/messages.go` | The site strings Go reads; dates are written in the page's language by Pannier |
| `routes/web.go` | Each page, once for every language: `/articles`, and `/de/articles` (named `de.articles`) for a language you add |
| `handlers/theme.go` | Which theme a page wears, its font, the sidebar and the article's "On this page" links |
| `resources/views/` | The templates, shared by every theme; `home/` has a home page per theme; `partials/` holds the card, post, picture, byline, topics, authors, chips, pagination, sidebar, search box and newsletter |
| `public/themes/` | `base.css`, the rules every theme shares, and one file per theme: its colours, radii and font for light and dark, and its own sections |
| `public/fonts/` | Manrope (Bureau), Geologica (Studio) and Inter (Signal), with their licences (SIL OFL 1.1) |
| `seed/` | The demo content: JSON, Markdown and images |
| `tests/feature/` | Every page answers, links and images work, seeding again changes nothing |

## The pages

| Page | Address |
| --- | --- |
| Home, arranged by the theme (below) | `/` |
| Articles, with topic links and pages | `/articles` |
| An article: cover with caption and credit, byline, reading time, topics, author, newer and older, related | `/articles/{slug}` |
| Topics, and a topic's articles | `/tags`, `/tags/{slug}` |
| Authors, and an author's page | `/authors`, `/authors/{slug}` |
| Archive, by year and month | `/archive` |
| Search (`?q=`, titles and summaries, on the server) | `/search` |
| Pages built from blocks, in a tree: About, Contact, Newsletter, About › Privacy, About › Image credits | `/pages/about/privacy` |
| Feeds: every article, a topic's, an author's | `/feed.xml`, `/tags/{slug}/feed.xml`, `/authors/{slug}/feed.xml` |

The menus are the `main` menu (header) and the `footer` menu, in the admin under Menus.
Every phrase the templates show is a site string (Site strings in the admin). The newsletter box is the form with the handle `newsletter` (Forms in the
admin); a site without it shows no box. It is at the foot of every page but those with a
form of their own (Contact, Newsletter), and Bureau's and Studio's home pages show it under
the hero too; each box keeps its own errors and thanks.

## The themes

| Theme | Home page | Articles | Article |
| --- | --- | --- | --- |
| **Bureau** | The lead article beside its picture; the newsletter; the archives the pictures come from; numbers; numbered topics; why read, with a picture and a list; the latest three; a timeline of the articles' years; a quotation with a portrait | A feed beside a sidebar (search, topics with counts, newest) | Head beside the picture on a tinted band, "On this page" and a subscribe card to the left |
| **Studio** | A large photograph under the magazine's line, with the lead article; the newsletter; four "Start here" articles as tall cards; a feed beside a sidebar (about, search, topics, newest) | A feed beside the sidebar | Centred head over a wide picture, the sidebar to the right |
| **Signal** | A centred heading on a glow, with the lead article and the numbers; a grid of the five newest; topic tiles; a list of the next; the writers | A grid | Centred head over a wide picture, "On this page" to the left |

**What you change in the admin.** The theme, in **Site settings → Look**. The home page's
words (the headings over each section, the quotation and who said it, the list of reasons,
the archives' names, the labels under the numbers, the sidebar's "about") are site strings,
under **Site strings → Home page** and **Sidebar**. Its pictures and links
are in **Site settings → Home page**: the picture beside "why" and where its button leads,
the quotation's portrait and the story behind it, and Studio's four "Start here" articles
(the newest four when empty). An article's **Year of the story** places it on Bureau's
timeline and in the years covered. The numbers themselves are counted from the published
content. The brand colour, when set, replaces the theme's colour on buttons and bands in the
light scheme.

While developing (`APP_ENV=local`), add `?theme=studio` to any address to see it in another
theme without changing the setting. To make a theme of your own, see "Themes" in Pannier's
[docs/starters.md](https://github.com/panniercms/pannier/blob/main/docs/starters.md).

**Page weight.** A first visit to any page at 390 px stays under 300 KB in every theme,
fonts, stylesheets and the lazy images Chromium fetches ahead all counted. On phones
`partials/picture.html` offers images at most at twice their size, so 2× and 3× screens load
the same files, and lists show their first article large and the others as rows with a small
square picture. Measured with `make journal-themes` (from the repository) in Chromium at
390 px, 1× / 2× / 3×, in KB:

| Page | Bureau | Studio | Signal |
| --- | --- | --- | --- |
| Home | 148 / 166 / 166 | 255 / 293 / 293 | 210 / 262 / 262 |
| An article | 167 / 176 / 176 | 171 / 179 / 179 | 182 / 190 / 190 |
| Articles | 154 / 186 / 186 | 152 / 184 / 184 | 168 / 209 / 209 |
| About | 195 / 248 / 248 | 193 / 247 / 247 | 209 / 263 / 263 |

Each theme is `public/themes/base.css` (33 KB) and its own file (Bureau 10 KB, Studio 8 KB,
Signal 11 KB), 10–11 KB together gzipped, and one font: Manrope 32 KB, Geologica 34 KB, Inter
48 KB.

## What to change first

1. **Settings.** In the admin, open Site settings: the site's name, tagline, footer, theme,
   logo and brand colour, and the home page's pictures and links; then Menus for the header
   and footer. Text on the brand colour is black or white, whichever reads
   better; links keep the theme's colour, which is checked for contrast.
2. **The site's own words.** Site strings in the admin hold what the templates say, such
   as "Latest" and "Page 2 of 5". A string nobody has written shows its
   English default from `Strings` in `content/content.go`; add a string there and use it
   in a template with `{{str "name"}}`.
3. **The demo content.** Write your own, then delete the demo records, or run
   `go run . pannier:seed journal --forget` to keep some as your own. `pannier:doctor` warns
   in production while published demo content remains.
4. **Languages.** The site is in English only. To add a language, list it in `Locales` in
   `content/content.go`, then run `go run . pannier:migrate` and write its site strings in
   the admin. Its pages are served under its code (`/de/articles`), with a language switcher
   and hreflang links, and its dates in its own words.
5. **The seed.** Once your content is in, delete `seed/` and the `Seeds` line in
   `content/content.go`.

After changing a collection, run `go run . pannier:migrate` and `make types`.

## Production

The `Dockerfile` makes an image any host can run, with the server, the scheduler and the
queue's worker in one container and everything that changes in `/data`:
[Putting a site online](https://panniercms.com/guides/deploy). Without it:

Set `APP_ENV=production`, `APP_DEBUG=false` (`.env.example` turns debugging on for your own
computer, and its error pages show code and settings), `APP_URL` to the site's address
(canonical links, hreflang, sitemaps and the feed use it) and `DATABASE_URL`. Search engines may index the site only
in production. See Pannier's documentation for backups, mail and deployment.

## Credits

The demo images are in the public domain or CC0; [CREDITS.md](CREDITS.md) lists the source,
author and licence of each, and the demo's Image credits page repeats them. The three fonts
are under the SIL Open Font License 1.1; `CREDITS.md` gives their versions and copyright,
and their licences are beside them in `public/fonts/`.
