# The admin's Content-Security-Policy

Every response under the admin's path (pages, the sign-in page, error pages and the JSON the
admin's scripts fetch) sends a strict Content-Security-Policy with a nonce of its own. If
markup slips into an admin page (a field shown unescaped, a library bug), the browser
refuses to run its scripts or load them from elsewhere.

## The policy

In production, over HTTPS (`<nonce>` is new for every response):

```
Content-Security-Policy: default-src 'self';
  script-src 'self' 'nonce-<nonce>';
  style-src 'self' 'nonce-<nonce>';
  img-src 'self' data: blob: <media origin>;
  media-src 'self' blob: <media origin>;
  font-src 'self';
  connect-src 'self';
  frame-src 'self' <preview origins>;
  worker-src 'none'; manifest-src 'none';
  form-action 'self'; frame-ancestors 'self'; object-src 'none'; base-uri 'self';
  upgrade-insecure-requests
Referrer-Policy: same-origin
```

(One line in the header; broken up here.) `upgrade-insecure-requests` is only sent over
HTTPS, so a local admin on plain HTTP keeps working.

| Directive | Why |
| --- | --- |
| `script-src 'self' 'nonce-…'` | The admin's own bundle and the root view's theme script, which carry the nonce. No `'unsafe-inline'`, no `'unsafe-eval'`, so inline event handlers and `javascript:` URLs never run. `'strict-dynamic'` is left out: the admin adds no scripts at run time, and without it the policy also limits scripts by origin. |
| `style-src 'self' 'nonce-…'` | `app.css`, and the `<style>` elements that carry the nonce: Inertia's progress bar and the rich text editor's base styles (both given it from `<meta property="csp-nonce">`), and Laravel Go's error pages. No `'unsafe-inline'`: React sets `style={…}` through the CSSOM, which the policy does not govern, and nothing in the admin writes a `style` attribute into HTML. |
| `img-src 'self' data: blob: <media origin>` | Images and variants served by Pannier, `data:` URLs (Tailwind's icons in CSS), `blob:` URLs (a file picked for upload), and the media disk's origin when files are on S3 or a CDN. |
| `media-src 'self' blob: <media origin>` | Video and audio in the media library, from the same places. |
| `connect-src 'self'` | Inertia's visits and the admin's `fetch` calls go to the admin only. The live preview talks to the frame with `postMessage`, which the policy does not govern. |
| `frame-src 'self' <preview origins>` | The live preview column (ADR 0032): the admin's own origin, and the origin of each preview template. `pannier:doctor` lists them. |
| `worker-src 'none'`, `manifest-src 'none'` | The admin uses neither. |
| `form-action 'self'` | Forms, and the redirects after them, stay on the admin. |
| `frame-ancestors 'self'` | No other site frames the admin (clickjacking). |
| `object-src 'none'`, `base-uri 'self'` | No plugins, and no `<base>` that moves the admin's relative URLs. |

Passkeys (WebAuthn) and the QR code of two-step sign-in (an inline `<svg>` drawn by
React) need nothing from the policy.

### The media origin

Pannier asks the media disk (`Config.MediaDisk`) once, on the first admin request, for the
URL of a file, and allows that URL's origin. On S3 that is the bucket's URL or the `url`
the disk is configured with (a CDN); on the default `public` disk it is the admin's own
origin. A disk without public URLs adds nothing. A read-through disk is asked which of its
disks holds the file, so with a probe file in neither it gives the fallback disk's origin;
if its two disks serve from different origins, images from the primary are blocked. Tell
us if you need that.

## Reporting

Off by default: without `PANNIER_CSP_REPORT_URL`, the headers are exactly as above. Set it
to have browsers report what the policy blocks:

| `PANNIER_CSP_REPORT_URL` | Reports go to |
| --- | --- |
| unset or empty | nowhere (the default) |
| `https://csp.example.com/report` | that address, such as a report collector's; `http://` only on `localhost`, `*.localhost` or a loopback address |
| `log` | Pannier's own receiver at `<admin path>/csp-reports`, which writes each violation to the log as a warning |

With an address, every admin response adds two directives at the end of the policy and one
header:

```
Content-Security-Policy: … base-uri 'self'; report-uri https://csp.example.com/report; report-to pannier-csp
Reporting-Endpoints: pannier-csp="https://csp.example.com/report"
```

`report-to` (with `Reporting-Endpoints`) is the Reporting API, which Chromium uses; Firefox
and older Safari know only `report-uri`. A browser that knows `report-to` ignores
`report-uri`, so nothing is reported twice. With `log` the address is the path alone
(`/admin/csp-reports`), which browsers resolve against the admin's origin. The Reporting
API sends reports only from a secure origin (HTTPS or localhost).

The address must be `https://` (or `http://` on localhost), absolute, and without a user
name, password, fragment, or a `;`, `,`, quote, backslash or space, which would break the
header. A value that fails the check turns reporting off and logs a warning at start;
`pannier:doctor` reports it as a failure, and says where reports go when they do.

Reports name the admin's URLs (records, filters, forms), the blocked URL and the first 40
characters of a blocked script. Point them only at a collector you would trust with those.

### The built-in receiver (`log`)

`POST <admin path>/csp-reports` takes both formats (`application/csp-report` from
`report-uri`, `application/reports+json` from `report-to`) and answers `204` whatever it is
sent. It logs one warning per body, `pannier: the admin's Content-Security-Policy
blocked something`, with `reports` (how many the body holds) and the first report's `page`,
`directive`, `blocked`, `source`, `line`, `sample` and `disposition`. It stores nothing.

Browsers send reports without a CSRF token and, across origins, without cookies, so the route is public: anyone can post to it. It
is kept small:

- 30 bodies a minute from one IP address and 300 a minute for everyone (in Laravel Go's
  cache, so production needs a shared store, as for the other limits); the rest get a
  `429`, which browsers drop.
- At most 16 KiB a body, and one log line for each.
- Each value is cut short and its control characters removed, so a report cannot forge
  log lines; URLs lose their query string, fragment and credentials, and any path segment
  of 32 characters or more (such as the setup link's token) becomes `redacted`.
- It is only there with `log`; with an address or unset, Pannier has no route there.

For more than a log line (grouping, alerts, history), use a collector's address instead.

## Development (`make dev-admin`)

With `PANNIER_ADMIN_DEV_URL` set, the admin loads from Vite's dev server, and only these
are added:

```
script-src … http://localhost:5173
style-src … http://localhost:5173
img-src … http://localhost:5173
font-src … http://localhost:5173
connect-src 'self' http://localhost:5173 ws://localhost:5173
```

(`https`/`wss` when the dev server is on HTTPS.) The React Refresh preamble carries the
nonce, and Vite's client reads `<meta property="csp-nonce">` and puts the nonce on the
`<style>` elements it injects for hot reload, so development needs no `'unsafe-inline'`
either.

## How the nonce gets around

`internal/adminui/csp.go` runs before Inertia's middleware: it makes a nonce with
`crypto/rand`, puts it in the request's context with `vite.WithCSPNonce`, and sets the
header on the response. The root view (`internal/adminui/views/admin.html`) and Laravel
Go's error pages read it with `cspNonce`; the root view also writes it on
`<meta property="csp-nonce">`, where `admin/src/lib/nonce.ts` reads it (the browser hides a
nonce from `getAttribute`, so it reads the `nonce` property) for Inertia (`nonce`) and
TipTap (`injectNonce`).

A response that already has a `Content-Security-Policy` keeps it.

## The site: the edit bar and the preview helper

The site's pages are the site's: Pannier sets no policy on them. What Pannier adds to them
works under a strict policy of the site's own:

- The **edit bar** and the **helper script tag** Pannier adds to a framed draft view carry
  the nonce of the page's own `Content-Security-Policy` header, when it has one
  (`'nonce-…'`). They read it from the response on its way out, so set the policy inside
  Pannier's middleware, with `m.Web.Append` in `laravel.Options.Middleware`: an edit bar
  under a policy added further out (`m.Web.Prepend`, `m.Global`) has no nonce and is blocked.
- The **preview helper** (`/admin/preview/v1.js`, `v1.mjs`) styles its click-to-edit
  outlines and notices with constructed style sheets (`adoptedStyleSheets`), which a policy
  does not govern; in a browser without them it adds a `<style>` with the nonce of the
  script that loaded it. A site that loads the helper from the admin's origin needs that
  origin in its `script-src` (or a nonce on the tag), and its `frame-ancestors` must allow
  the admin (see [preview.md](preview.md)).

## How it is checked

- `tests/admin_csp_test.go` checks the header on the sign-in page, admin pages and error pages,
  a fresh nonce per response, and that every `<script>` and `<style>` on the page carries
  it; `internal/adminui/csp_test.go` checks the policy in development and over HTTPS and
  the media origin.
- `tests/admin_csp_reports_test.go` checks that without `PANNIER_CSP_REPORT_URL` the policy is
  the one above and there is no `Reporting-Endpoints`; that an address only adds the two
  directives and the header; that a refused address sends none and `pannier:doctor` says
  why; and the receiver's formats, body cap and rate limit.
  `internal/adminui/csp_reports_test.go` checks the address rules and what a logged report
  keeps.
- Every browser test fails on a violation (`admin/e2e/fixtures.ts`): the fixture listens
  for `securitypolicyviolation` events and for the console's reports in every page and
  frame of the test, including contexts the test opens itself, so the whole suite checks
  that the policy allows what the admin does. `admin/e2e/csp.e2e.ts` checks that injected
  markup is blocked and that the fixture notices.

## Not done yet

- **404s for paths the admin does not have.** A URL under the admin's path that matches no
  route is answered by Laravel Go's router, before the admin's middleware, so it gets
  Laravel Go's plain 404 page without the admin's policy. It shows no content and runs no
  script.
