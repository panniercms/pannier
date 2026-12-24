# Studio

A Pannier starter: "Tidewell Studio", the site of a small design studio in a harbour town,
in English, in three themes you pick in Site settings: **Warm** (the default), **Bold** and
**Calm**. A home page and pages built from blocks, services with a page each, the team,
testimonials, a contact form that emails each message, opening hours and contact details,
search engine tags and sitemaps. No JavaScript, and nothing from other sites.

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

`go run . pannier:seed --users` also makes a demo account, Alex Editor, with the **Site
editor** role: they may write and publish the home page, pages and services, edit the team,
testimonials, menus and site strings, and read the messages, but not change Site settings.
Their password is printed once.

Messages sent through the contact form are kept under **Forms → Start a project →
Submissions**, and each is emailed to the addresses in the form's notifications
(`hello@tidewell.example` in the demo, the address in Site settings). While developing, Pannier's mailer writes the email to
the log instead of sending it; set up mail in the admin's Mail settings for a real site.

## What is where

| Path | What |
| --- | --- |
| `content/content.go` | The collections (settings, home, pages, services, team, testimonials), the twelve blocks, image sizes, languages and where each record lives on the site |
| `content/strings.go` | Every phrase the templates say, with its English default (Site strings in the admin) |
| `content/types_gen.go` | Go types for the collections; `make types` writes it again after a change |
| `content/seo.go`, `content/widgets.go` | A page's search description and share image from its blocks; "The studio at a glance" for the admin's dashboard |
| `handlers/` | The home page, pages, a service's page and the 404 page; `theme.go` picks the theme, the colour scheme and the font |
| `routes/web.go` | `/` and `/services/{slug}`; pages are the fallback, at their own path (`/about`) |
| `resources/views/` | `layout.html`, `page.html` (and `home.html`), `service.html`, `notfound.html`; `partials/blocks.html` renders every block, `partials/hero-<theme>.html` each theme's hero |
| `public/themes/` | `base.css`, the rules every theme shares, and one file per theme: its colours, radii and font, light and dark, and its own arrangement |
| `public/fonts/` | Inter (Warm) and Manrope (Bold), with their licences (SIL OFL 1.1); Calm uses the system's fonts |
| `public/previews/` | The pictures of the blocks in the admin's block picker |
| `seed/` | The demo content: JSON, Markdown and pictures |
| `tests/feature/` | Every page answers in each theme, links and images work, the form works, seeding again changes nothing |

## The pages

| Page | Address |
| --- | --- |
| Home, built from blocks (Home page in the admin) | `/` |
| Pages built from blocks: Services, Work, About, How we work, Contact, Privacy | `/services`, `/about`, … |
| A service: summary, price and duration, text, what is included, its testimonials, the other services | `/services/{slug}` |

The site is in English only. To add a language, list it in `Locales` in
`content/content.go`, run `go run . pannier:migrate`, and write its site strings in the
admin; its pages are served under its code (`/de/services/websites`), with a language
switcher and hreflang links.

The blocks are hero, text, features, services, picture and text, testimonials, gallery,
questions, call to action, contact (a form beside the details of Site settings), clients
and team. A services, testimonials or team block that picks nothing shows every service, the
first three testimonials or everyone, in their **Position** order.

## The themes

| Theme | Look | Font |
| --- | --- | --- |
| **Warm** (default) | Cream and terracotta. A pill menu; the hero beside a painted panel with two figures on it; the clients in a row; services as a grid of cards with the one marked "Set large" first and dark; a testimonial on a soft card; a terracotta call to action. Light and dark, following the visitor's device. | Inter |
| **Bold** | Dark with a lime accent. Oversized type with the hero's emphasis outlined; every figure in a strip; services as numbered rows; work as tiles with the caption on them; a lime call to action. Dark unless Site settings choose light (or the device). | Manrope |
| **Calm** | Serif headings and sage green. The name centred between the menu and the button; the hero beside an arch with the first opening hours on it; services in two columns beside their heading; a testimonial on a full-width band; round portraits; a footer in columns. Light and dark, following the visitor's device. | The system's serif and sans |

**What you change in the admin.** The theme, the colour scheme, the logo, the brand colour
and the header button in **Site settings → Look**; the address, phone, email and opening
hours in **Site settings → Contact** and **Opening hours**. Every word on the pages is in
the blocks or a site string. The hero's **Emphasis** is a word or words of its heading set
apart: in colour (Warm), outlined (Bold) or in italics (Calm). Without a picture, a hero
and a service show the theme's own drawing, in its colours.

While developing (`APP_ENV=local`), add `?theme=bold` or `?scheme=light` to any address to
see it another way without changing the settings. To make a theme of your own, see
"Themes" in Pannier's
[docs/starters.md](https://github.com/panniercms/pannier/blob/main/docs/starters.md).

**Page weight.** A first visit to any page at 390 px stays well under 300 KB in every theme,
fonts, stylesheets and pictures included. Measured with `make studio-themes` (from the
repository) in Chromium at 390 px, 1× / 2× / 3×, in KB:

| Page | Warm | Bold | Calm |
| --- | --- | --- | --- |
| Home | 98 / 103 / 103 | 85 / 90 / 90 | 52 / 57 / 57 |
| A service | 87 / 87 / 87 | 73 / 73 / 73 | 41 / 41 / 41 |
| About | 88 / 91 / 91 | 75 / 77 / 77 | 43 / 45 / 45 |
| Work | 103 / 113 / 113 | 89 / 99 / 99 | 57 / 67 / 67 |
| Contact | 82 / 82 / 82 | 69 / 69 / 69 | 36 / 36 / 36 |

The stylesheets are `base.css` (20 KB, 5 KB gzipped) and the theme's file (4–6 KB).

## What to change first

1. **Settings.** In the admin, open Site settings: the name, tagline, contact details,
   opening hours, theme, logo and brand colour; then Menus for the header and footer.
2. **The home page and pages.** Open Home page and Pages and rearrange the blocks; each
   page shows a preview beside the form.
3. **Services, team and testimonials.** Your own, with a **Position** each.
4. **The contact form.** Under Forms: its questions, its thanks, and who is notified. Its
   Notifications tab sends each message to the demo's `hello@tidewell.example`: change it
   to your own address, as the form does not follow Site settings.
5. **The demo content.** Delete the demo records, or run `go run . pannier:seed studio
   --forget` to keep some as your own. Then delete `seed/` and the `Seeds` line in
   `content/content.go`. `pannier:doctor` warns in production while published demo
   content remains.

After changing a collection, run `go run . pannier:migrate` and `make types`.

## Production

The `Dockerfile` makes an image any host can run, with the server, the scheduler and the
queue's worker in one container and everything that changes in `/data`:
[Putting a site online](https://panniercms.com/guides/deploy). Without it:

Set `APP_ENV=production`, `APP_DEBUG=false` (`.env.example` turns debugging on for your own
computer, and its error pages show code and settings), `APP_URL` to the site's address
(canonical links, hreflang and sitemaps use it) and `DATABASE_URL`. Search engines may index the site only in
production. Set up mail in the admin so the contact form's notifications are sent. See
Pannier's documentation for backups and deployment.

## Credits

The demo pictures were generated for this starter (Apache-2.0); the fonts are under the
SIL Open Font License 1.1. [CREDITS.md](CREDITS.md) lists both.
