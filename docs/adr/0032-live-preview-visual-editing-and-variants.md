# 32. Live preview, visual editing and content variants

Status: Accepted, 2026-12-08. Builds on drafts ([ADR 0024](0024-drafts-and-publishing.md)),
blocks ([ADR 0025](0025-repeatable-groups-and-blocks.md)), the delivery API
([ADR 0023](0023-delivery-api.md)) and the admin layout
([ADR 0022](0022-admin-identity.md)). Touches the extension points of
[ADR 0016](0016-extension-points.md) and the cryptography rules of
[ADR 0014](0014-cryptography.md).

## Context

The owner asked for three things that sit on top of what milestone 1 built:

1. **Live preview.** An editor sees the site render the change they are typing, beside
   the form, before saving. Today they can save a draft and open the site's own draft
   mode with a `preview` token (ADR 0024), which means a token pasted into the site's
   configuration, a save per look, and a second browser tab.
2. **Visual editing, "maybe".** Click a heading in the preview and land on its field;
   arrange a page's blocks by looking at the page. The brief lists "block-based page
   building" and "live preview" for the admin, and "preview with no setup" from Umbraco.
3. **A/B variants.** Two versions of a hero, shown to different visitors, to learn which
   works better. The brief lists "personalisation and A/B tests" under Later.

Each of them adds public API that sites will depend on: a URL template, a token format,
a message protocol between two windows, attributes in the site's HTML, and new keys in
records. So the shapes are decided together, once, even though they are built in phases.

Pannier is not the site. A site may be Next.js on Vercel, Astro, a Laravel or Go monolith
rendering templates, or a mobile app. Whatever we build must work for a page that runs
no JavaScript framework at all, and must not need a hosted service of ours.

### Prior art (read 2026-12-08, ideas only)

- **Payload.** `admin.livePreview` takes a `url` (a string, or a function of the document
  and request), `breakpoints` (label, name, width, height; a "Responsive" one is always
  there) and the collections it applies to. The admin renders the site in an iframe and
  sends the form state with `window.postMessage` on every change. *Client-side* preview:
  a framework-agnostic helper (`subscribe`, `ready`, `mergeData`) merges that state, and
  fills relationships by calling the REST API. *Server-side* preview (React Server
  Components): the admin posts a message after each save (autosave recommended) and the
  site re-renders with `draft: true` data (`RefreshRouteOnSave` calls `router.refresh()`).
  Its docs mention `frame-ancestors` for sites with a CSP; the helper is given the admin's
  `serverURL` to check where messages come from.
- **Sanity Presentation.** An iframe of the site, entered through the site's own
  draft-mode route with a short-lived secret that the site checks against Sanity; reads
  use a drafts perspective. Click-to-edit comes from *Content Source Maps*: the API can
  return, with each result, where every value came from, and the client can *stega*-encode
  that into strings as invisible zero-width characters, which an overlay script finds in
  the DOM. For values that are not strings (images, numbers) a `data-sanity` attribute
  built with `createDataAttribute()` does the same. Overlays support drag and drop to
  reorder arrays. Messages go over a postMessage channel library.
- **Storyblok.** The Visual Editor *is* the editing screen: an iframe of the site with
  `_storyblok` parameters and `_storyblok_tk[space_id|timestamp|token]`, where the token
  is SHA-1 of `space_id:preview_token:timestamp` and the site should refuse one older than
  an hour. The Storyblok Bridge script posts `input` (unsaved changes, the whole story),
  `change` and `published` events. Each block carries an `_editable` value that the SDK
  turns into data attributes for click-to-edit. Device toggles for widths.
- **Contentful + Optimizely.** A *variation container* entry replaces a reference: it
  holds an `experimentKey`, links to every variation's entry and a `meta` map from
  variation key to entry. The API returns all of them; Optimizely's SDK picks one.
  Contentful Personalization (formerly Ninetailed) adds experience entries with variants
  and traffic split to a content type, resolved by an SDK in the browser or at the edge.
- **Storyblok Experiments** (a premium Labs feature). Variants are whole stories mapped to
  the original, each with a `weight` and an `is_control` flag. `cdn/experiments` returns
  every running experiment with weights; the site assigns visitors (a cookie keyed by
  experiment), tracks events with its own analytics and may push results back for display.
- **Payload.** No official A/B feature. A community plugin (`payload-ab`) adds a variant
  copy of a document's fields and reads the split from PostHog feature flags. We have not
  reviewed its code.

What every one of them leaves to the site: choosing a visitor's variant and counting
results. None tracks visitors for the site in the open-source product. That is the line
we keep too.

## Decision

Three features in five phases. Phase 1 is proposed for milestone 2 or 3; the rest are
decided in shape now and built only when the previous phase has been used on a real site.

| Phase | What | Cost | Depends on |
| --- | --- | --- | --- |
| 1 | Live preview: config, preview tokens, unsaved state, the helper script, the preview column, breakpoints, both modes, the reference app's own site | M–L, about 4 weeks | nothing new |
| 2 | Click-to-edit overlays and highlight back | M, about 2 weeks | 1 |
| 3 | Page layout for blocks fields; inserting and reordering from the preview later | L, 4–6 weeks, and the most upkeep | 2 |
| 4 | Content variants inside blocks fields, with delivery parameters | M, about 3 weeks | ADR 0025 only; preview switcher needs 1 |
| 5 | Only if asked: experiments shared across records, variants of top-level fields, whole-document variants | L | 4 |

Costs follow `docs/ideas.md` (S: days, M: one to three weeks, L: a month or more) and
include tests on SQLite and PostgreSQL, the admin, docs and the reference app. Nothing
here is a paid tier, a hosted relay or a service of ours; every part ships in the binary.

### 1. Live preview

**Configuration lives in `pannier.Config`, not on the collection.** The site's address
differs per environment (a laptop, staging, production), and the model does not.

```go
pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	Preview: pannier.Preview{
		URLs: map[string]string{
			"articles": site + "/pannier/preview?token={token}&path=/blog/{slug}",
			"pages":    site + "/pannier/preview?token={token}&path=/{slug}",
		},
		// Optional; these are the defaults.
		Breakpoints: []pannier.Breakpoint{
			{Name: "mobile", Width: 390, Height: 844},
			{Name: "tablet", Width: 820, Height: 1180},
			{Name: "desktop", Width: 1440, Height: 900},
		},
	},
})
```

- A template is a string with placeholders: `{token}`, `{id}`, `{collection}`, and the name
  of any top-level text, slug, select, integer or date field of the collection. Values are
  taken from the editor's current form, escaped for a URL. Startup refuses a placeholder
  that names no such field, and a template without `{token}`.
- The allowed preview **origins** are the scheme and host of the templates. There is no
  second list to keep in step.
- A collection without a template has no preview. `pannier:doctor` lists the templates and
  checks their placeholders.
- A preview needs a saved record (it has an ID). In a drafts collection that save is a
  private draft; in a collection without drafts the first save is live, as it is today.
- A function form (`URL func(ctx, collection, values) (string, error)`) can be added later
  for logic such as a different host per locale; the string form is enough to start.

**A preview token, never the admin's cookie.** Opening the preview asks the admin's own
route for a token for this one record. The token is the only credential the site sees.

- Format: `pannier_pv1_<payload>.<mac>`, base64url. The payload holds the user ID, the
  collection, the record ID, the time it was issued and expires (one hour), and a random
  128-bit ID. The MAC is HMAC-SHA256 with a key derived from `APP_KEY` (HKDF, label
  `pannier preview v1`). Nothing is stored for it; the format version allows a change
  (ADR 0014's crypto agility, added to the inventory in docs/security/cryptography.md).
- It is sent as `Authorization: Bearer pannier_pv1_…`, so the API knows it from an API
  token by its prefix.
- **Scope: one document, read-only.** With it, a caller may `GET` that one record (with
  `expand` and `fields`), which returns the working copy with the editor's unsaved changes
  (below), and the records and media it expands into, read with the user's own rights. Any
  other route (lists, other records, writes, history) answers 403 "A preview token reads
  one record only." Lists a page shows beside the document (related articles) are read the
  usual way, as published copies.
- **Every use checks the user again**: the account still exists and is active, and still
  may `preview` the collection (or `read` it, for a collection without drafts). Taking the
  permission away ends every open preview at once. Rotating `APP_KEY` ends them all.
- Responses to it are `Cache-Control: private, no-store`, never counted against the guest
  rate limit, and never served from a CDN (`Vary: Authorization` is already there).

**Unsaved changes are kept by Pannier for the length of the token.** As the editor types,
the admin sends the form's values (debounced, about 300 ms) to its own route, which keeps
them in the application's cache store under the token's random ID until the token
expires. A read with the token returns the working copy with those values laid over it,
in exactly the shape of `GET /api/v1/{collection}/{id}?draft=true` with the same `expand`
and `fields`. That one mechanism serves both modes:

- **Client mode** (single-page sites, client components). The route's answer is the
  overlaid record, expanded as the site asked; the admin posts it into the iframe and the
  site re-renders it. The site never fetches relations itself, and gets the types it
  already uses (`ArticleDraft`, `Expanded<…>`).
- **Server mode** (templates, server components, monoliths). The admin posts only "changed"
  into the iframe; the helper reloads the page (keeping its scroll position) or calls the
  site's own refresh, and the site's server reads the record with the token as usual.

Values that do not normalise yet (half a date, a decimal with too many places) are left
at their saved value in the preview, and the preview column says which. `BeforeWrite`
hooks do **not** run for a preview, because a hook may have side effects; a value a hook
fills in appears after the next save. With more than one server, the cache store must be
shared, as it already must be for the rate limit and scheduling.

**The site's side.** The URL template points at a route the site owns. That route checks
the token by reading the record with it (a 401 or 403 means no preview), keeps the token
in its own cookie, and redirects to the page without the token in the address, so the
token does not reach the site's analytics or logs. The docs give this route for Next.js,
Astro, Laravel and Go `net/http`.

Cookies inside the iframe are first-party when the admin and the site are on the same
site (`cms.example.com` and `www.example.com`). When they are on different sites, the
browser treats the site's cookie as third-party: it must be `SameSite=None; Secure;
Partitioned`, and browsers that still refuse it need the token in the URL. As a fallback,
the helper adds the token to same-origin links followed inside the preview. This is the
part most likely to break with browser changes; the build checks it in current Chrome,
Firefox and Safari and documents what each does.

**The helper script.** A small, dependency-free script (aim: under 3 kB gzipped) that the
site includes on preview routes. Pannier serves it from the binary at a versioned path,
`{AdminPath}/preview/v1.js`, as a classic script and as an ES module, so a site needs no
package manager and no CDN. Publishing the same file as an npm package is a later choice
(see the questions).

```html
<script src="https://cms.example.com/admin/preview/v1.js"
        data-pannier-admin="https://cms.example.com" data-pannier-mode="server" defer></script>
```

```js
import { connect } from "https://cms.example.com/admin/preview/v1.mjs";

const preview = connect({ admin: "https://cms.example.com", expand: ["author", "cover"] });
preview.onUpdate((record) => render(record)); // client mode
preview.onRefresh(() => router.refresh());    // server mode, instead of a reload
```

The script does nothing unless it runs inside a frame whose parent answers from the
configured admin origin, so including it on every page is harmless.

**The message protocol** is the public contract between the admin and the helper. Every
message is an object `{"pannier": "preview", "v": 1, "type": …}`; other messages are
ignored. Version 1 has:

| Direction | `type` | Carries |
| --- | --- | --- |
| site → admin | `ready` | helper version, mode, the `expand` and `fields` the page needs |
| admin → site | `init` | collection, record ID, protocol versions the admin speaks |
| admin → site | `update` | the overlaid record (client mode) |
| admin → site | `changed` | nothing; read again (server mode) |
| site → admin | `navigated` | the page's new path, when the editor follows a link in the preview |
| admin → site | `expired` | the token expired; the helper shows a quiet notice |

Phases 2 and 3 add `edit-mode`, `focus`, `highlight` and `move` (below). Types are added in
a minor release and never change meaning; a breaking change is `v: 2`, and the admin
speaks the previous version for at least one minor release (ADR 0017). If no `ready`
arrives within five seconds, the preview column shows a checklist instead of a blank
frame: is the script included, does the site allow framing by this origin, did the
token check pass.

**Security.**

- The admin posts with `targetOrigin` set to the preview's origin, never `"*"`, and
  accepts a message only if `event.source` is its iframe's window and `event.origin` is a
  preview origin. The helper accepts messages only from `window.parent` at the configured
  admin origin, and posts only there.
- The iframe is `sandbox="allow-scripts allow-same-origin allow-forms allow-popups"`: the
  site runs normally but cannot navigate the admin's window. The admin sends
  `Referrer-Policy: no-referrer` for the frame.
- Admin responses gain `Content-Security-Policy: frame-ancestors 'self'; frame-src 'self'
  <preview origins>`. Only these two directives, so nothing else in the admin changes, and
  the admin itself can no longer be framed by another site (clickjacking). Pannier's code
  sends no framing header today; whether Laravel Go adds one is checked when this is built.
- The site must allow the admin to frame its preview routes:
  `Content-Security-Policy: frame-ancestors https://cms.example.com`, on those routes only.
  A site-wide `X-Frame-Options: DENY` blocks the preview; the checklist says so.
- What the token can do is the smallest useful thing: read one record, as the editor sees
  it, for an hour, while the editor still may.

**The preview column.** On the document page a Preview button (shown when the collection
has a template) puts the preview where the details rail is, wider and resizable, with the
breakpoint buttons, a reload, "Open in a new tab" and the current path. It keeps ADR 0022's
shape: two regions plus one optional column, and below the `xl` breakpoint it opens over
the editor with a switch between form and preview. A breakpoint wider than the column is
scaled down with a CSS transform, and the column says "75%". The chosen breakpoint is
remembered per browser. Every string goes through `t()`.

**The reference app gets a small site.** `app/` renders the sample `pages` and `articles`
with Go templates at `/`, includes the helper in server mode, and sets its preview
templates, so `make dev` shows live preview with no setup. It is also the test bed for
server mode.

### 2. Visual editing: click to edit

**Data attributes, not encoded strings.** The site marks the elements that show a field:

```html
<h1 data-pannier="articles:0193…#title">Hello again</h1>
<section data-pannier="pages:0194…#sections.b7Kq2mXa">
  <h2 data-pannier="pages:0194…#sections.b7Kq2mXa.heading">Spring menu</h2>
</section>
```

The path uses an item's `_key`, never its position, so it survives reordering (ADR 0025
made keys stable for this kind of use). The helper exports `pannier.attr(record, "sections",
item._key, "heading")`, and a small Go package does the same for `html/template`. The site
adds the attributes only when it is previewing.

Why not stega-encoded source maps: they need no template changes, which is their real
strength, but they change the content itself. Every string carries invisible characters
that break equality checks, slugs in URLs, `<title>`, JSON-LD, `maxlength` and search
indexes unless every one is cleaned; they only work on strings, so images and numbers need
attributes anyway; and Pannier would have to compute source maps through expansion. Data
attributes are explicit, cost the site a few template edits, never touch data, and are
the same thing for a string, an image or a block. If sites ask for zero-setup overlays
later, stega can be added as an output option of preview reads without changing the
protocol, because both end in the same `focus` message.

**Overlays.** In edit mode (a toggle in the preview column, or holding Alt), the helper
outlines marked elements under the pointer in its own layer (a shadow root, fixed
position, following scroll and resize), and a click sends `focus` with the document and
path instead of following the link. The admin opens the field: unfolds the block's card,
scrolls to it and focuses the input. A path in another document (the author's name on an
article page) offers to open that document with the preview kept. The other way, focusing
a field in the form sends `highlight`, and the preview scrolls the element into view and
outlines it.

The cost is in the details: positioning outlines over sticky headers, transforms, iframes
and lazy content, and keeping them off the site's own clicks. Phase 2 supports block
elements in normal flow and says so.

### 3. A page layout for blocks fields

For a document whose main content is one blocks field, the document page offers a second
layout, chosen per user: the preview takes the main area at the chosen breakpoint, the
left column shows an outline of the blocks (their type and title, drag or Alt+↑/↓ to
reorder, add between two blocks), and selecting a block, in the outline or by clicking it
in the preview, shows its fields where the rail is. The other fields are under "Page
settings". It is the same form state, save bar, change marks, versions and publishing as
the normal layout; nothing is saved from the preview directly.

The outline works without the site's help. Reordering and inserting **inside the preview**
come after it: the helper finds the marked items of one list, draws drop positions
between them and sends `move {path, key, before}`; the admin applies it to the form and the
preview re-renders. This needs the site to mark each item's root element, and it is only
reliable for lists laid out in one direction; grids and carousels fall back to the
outline. We would build the outline layout first and decide on drag in the preview after
seeing it used. Of everything in this record, this is the most expensive to build and to
keep working across sites, which is why it is last among the preview phases.

### 4. Content variants (A/B)

**Variants live inside the record, in blocks fields that allow them.** An application
opts a field in; nothing changes for other fields:

```go
schema.Blocks("sections", []*schema.Block{Hero, Text, Featured}, schema.Variants)
```

Two keys join an item, both reserved by ADR 0025's leading underscore: `_experiment` (a
snake_case name, unique within the record) and `_variant` (a short key such as `a`, `b`).
Items of one experiment sit next to each other in the list. A variant may be one item or
several, or none (a variant that shows nothing is listed only in the weights). The
weights live in a new JSON column on the record, `_experiments`, added by the planner for a
collection with such a field:

```json
{"sections": [
   {"_key": "k1", "_type": "hero", "_experiment": "spring_hero", "_variant": "a", "heading": "Spring menu"},
   {"_key": "k2", "_type": "hero", "_experiment": "spring_hero", "_variant": "b", "heading": "Taste spring"},
   {"_key": "k3", "_type": "text", "body": {"type": "doc", "…": "…"}}],
 "_experiments": {"spring_hero": {"label": "Spring hero", "control": "a",
                                  "variants": {"a": 50, "b": 50}}}}
```

Validation checks that every tagged item names an experiment in `_experiments` and one of
its variants, that the items of one experiment are adjacent, and that weights are whole
numbers that sum to 100. Each item is validated and reference-checked like any other.

**Why in the record, and not a table of experiments.** Because the variants then travel
with the content through everything Pannier already does: a save is a version and history
shows the variant being added; a draft holds variants that nobody sees; publishing is what
starts a test, scheduling a publish starts it at a time, and scheduling the next version
(one variant left) ends it; restore brings it back; a release (ideas #8) can start tests on
several pages at once. A separate experiments table would need its own drafts, versions
and publishing, and the two could disagree ("the experiment is running but the page with
its variant is not published"). Its strength, one test across many records with one
switch, is phase 5, if real sites ask.

Why not a variant container block (Contentful's shape): it adds a nesting level, and ADR
0025 allows only two, so a gallery inside a tested section would not fit. Why not
whole-document copies (Storyblok's shape): two records to keep in step, two slugs, and
relations that point at one of them. A whole-page test is a blocks field whose every item
belongs to one experiment.

**Delivery: the site decides, Pannier never sees the visitor.** Three ways to read:

```
GET /api/v1/pages/{id}                               → the control of each experiment
GET /api/v1/pages/{id}?variants=all                  → every variant, tagged, and _experiments
GET /api/v1/pages/{id}?variant[spring_hero]=b        → variant b; others get their control
```

- The default returns each experiment's control and drops the other variants, so a site
  that knows nothing of experiments shows the page as it was, and old clients do not
  break. `_experiments` is left out.
- `variants=all` is for an edge function or server that assigns visitors itself: one
  cacheable response holds everything it needs.
- `variant[…]=…` lets a site that already knows the visitor's variant (from its cookie or a
  feature flag service) ask for exactly that page, which caches as one entry per variant.
  An unknown experiment or variant falls back to the control rather than failing, because
  visitors keep cookies from tests that have ended.
- Pannier does **not** take a visitor ID or seed and does not pick at random. For sites that
  want a stable split without a flag service, the docs specify one assignment function
  (the first 4 bytes of SHA-256 of `seed + ":" + experiment`, as a number modulo 100,
  walked through the weights in declared order) that the helper exports and any language can
  write in a few lines. The seed is the site's own first-party ID, set after consent where
  the law asks for it.
- `expand` and `fields` apply after the choice, so a dropped variant costs no queries.
- In lists, the same parameters apply to every record.

**No tracking by Pannier.** Pannier sets no cookie on visitors, has no event endpoint and
stores no visitor data. Counting views and conversions is the site's analytics (Plausible,
Umami, PostHog, GA), with the experiment and variant keys from the response. `AfterWrite`
hooks already see a publish that changes `_experiments`, which is enough to create or stop
the matching experiment in a flag service; the docs show it. Showing results in the admin
is phase 5 at the earliest, as numbers the site sends in, never as numbers Pannier counts.

**In the admin.** A block card's menu gets "Test a variant", which duplicates the item as
variant B and tags both. The items of one experiment show as one card with tabs (A, B, and
"Add variant"), the weights and "End test, keep B", which removes the other variants and
the experiment as an ordinary change to save and publish. The preview column gets a
variant switcher, passed as `variant[…]` on preview reads.

**Generated types.** Items gain optional `_experiment` and `_variant`; records with such a
field gain an optional `_experiments`. OpenAPI documents the parameters.

**Core, not an extension.** ADR 0016 offers collections, hooks and authorization today. An
experiments extension would need two extension points that do not exist: a way to rewrite
records on every read (a promise about the read path's shape and cost that we do not want
to make for one feature) and admin extensions inside a field input (planned, not built). The
reserved item keys and the delivery parameters also only make sense if every site can rely
on them. So variants are in core, off unless a field opts in, in their own file in `store`
and their own admin component, so they can be read, and removed, as one piece. If admin
extensions land first, the admin part could move there; the data and delivery part stays.

## Alternatives considered

- **Post the raw form state, as Payload's client mode does.** Simple on our side, but every
  site would have to fill relations and media itself and would see write shapes, not read
  shapes. Sending the overlaid, expanded record costs one request per pause in typing and
  gives the site what it already renders.
- **Autosave instead of a preview store** (Payload's server mode). Every pause would be a
  version, and in a collection without drafts it would be live. The cache entry is
  invisible to everyone else and gone after an hour.
- **Share the admin's session with the iframe.** Works only on one origin, gives the site's
  code a full editing session, and breaks the rule that sites read with tokens.
- **Stored random preview tokens** (like API tokens). Revocable one by one, but a write per
  preview opened; the per-use permission check and the one-hour life already cover what
  revocation would.
- **Preview settings on `schema.Collection`.** Keeps them beside the model, but mixes
  deployment addresses into the model, and `pages` on staging and in production would need
  different builds.
- **Stega-encoded source maps** for click-to-edit. See phase 2.
- **Server-side assignment by seed or cookie.** Pannier would hold visitor identifiers and
  every response would be uncacheable.

## Consequences

- Public API added: the `Preview` config, the `pannier_pv1_` token and its scope, the
  message protocol, the helper's functions and the `data-pannier` attribute format, the
  `_experiment`, `_variant` and `_experiments` keys, and the `variants` and `variant[…]`
  parameters. The attribute prefix and message namespace come from the name's one place
  (ADR 0013), but they bind sites once released.
- Preview reads add a code path that lays unsaved values over a working copy. It reuses
  the normalisation of a write and the expansion of a read; it must never write.
- The admin gains its first CSP directives, and loading a third-party page inside the
  admin. Both go in docs/security.
- Variants make "the record" depend on read parameters. Caches key on the query string
  already; `AfterWrite` purges must purge every variant URL a site uses.
- A variant inside a blocks field is invisible to filters (lists cannot be filtered inside
  items, ADR 0025), which is acceptable for presentation content and a reason to keep
  variants out of fields sites filter on.
- Not covered: personalisation by audience (rules about visitors are the site's), variants
  of a locale, and tests across records. The `_experiment` tag could carry them later.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **Preview token: signed and stateless, or stored?** Recommended: signed
   (HMAC-SHA256 from `APP_KEY`, one hour, one record, read-only, with the user's
   permission checked on every use). Stored tokens add a write per preview for a
   revocation that the per-use check already gives.
2. **Where does preview configuration live?** Recommended: `pannier.Config.Preview`, one
   URL template per collection with origins taken from the templates. Not on
   `schema.Collection`, because addresses change per environment and the model does not.
3. **Click-to-edit: data attributes or stega-encoded source maps?** Recommended: data
   attributes, built with a helper in JS and Go. They never alter content and work for
   images and blocks; stega can be added later behind the same protocol.
4. **How far to commit on visual editing now?** Recommended: commit to phases 1 and 2;
   build phase 3's outline layout next, and decide on drag and insert inside the preview
   only after phase 2 has been used on a real site.
5. **A/B variants: in core, inside the record, with the site choosing?** Recommended: yes.
   Opt in per blocks field, store variants as tagged items with weights in
   `_experiments`, serve the control by default with `variants=all` and `variant[…]` for
   sites that choose, never track visitors. A shared experiments table only if asked.
6. **How is the helper distributed?** Recommended: served by Pannier from the binary at a
   versioned path now; publish it to npm when the project starts publishing packages,
   which needs your yes as a new remote resource.

## Note, 2026-12-08: record URLs come from ADR 0033

[ADR 0033](0033-seo.md) (search engines, accepted) defines a record's URL once per
collection, in `Config.Site.Routes`, as a pattern or a Go function, and adds `_url` to
routed records. Preview URL templates gain a `{path}` placeholder that expands to that URL,
and one shared `Preview.URL` replaces a template per collection where the site's paths are
already routed, so sitemaps, canonical URLs, the search-result preview and live preview
never disagree about where a record lives. Nothing here is built yet, so nothing changes in
code.

## Note, 2026-12-09: first in Milestone 2, with an edit bar on the site

After the comparison with Tenon (another CMS) the owner agreed to put phase 1 at the
top of Milestone 2, with click-to-edit (phase 2) right after. Phase 1 gains an **edit bar**:
on a monolith site, a signed-in editor sees a small bar on each routed page with Edit
(opening the record in the admin), Draft or Published, and a switch to the draft view
through a preview token. Pannier renders monolith pages itself, so it knows who is signed in
without the helper script; a headless site gets the bar from the helper. Visitors never get
the bar or its script, and a page with the bar is never cached for visitors.

## Note, 2026-12-10: phase 1 built, with the edit bar

Phase 1 and the edit bar are built ([docs/preview.md](../preview.md),
[security/preview.md](../security/preview.md)). Where this record left a choice open, or the
build showed a reason to differ, it went as below; the owner reviews these.

1. **Monoliths need no configuration.** An application that renders its routed pages
   (`Site.Routes` without a `Site.URL` of another host) gets
   `Preview.URL = "/pannier/preview?token={token}&path={path}"`, and Pannier serves that
   route: it checks the token, keeps it in an `HttpOnly`, `SameSite=Lax` cookie and
   redirects to `path` (on the same site only); `/pannier/preview/exit` forgets it. A
   template may be a path on the site, and `{locale}` joins the placeholders, beside the
   `{path}` and shared `Preview.URL` of the 2026-12-08 note.
2. **Placeholders come from the record as last saved**, not from the form as typed. A
   server-rendered site looks the record up by its slug, so an unsaved slug would be a
   404. The address follows on the next save.
3. **`pannier.Reader(r)` (new public API)** is what a monolith's page reads with. With a
   preview token, drafts are the token's one record with the unsaved values, and every
   other record and every list is read as published, so following a link inside the
   preview shows the other page as visitors see it instead of failing. The REST API keeps
   the stricter scope decided here: 403 on any other route. `?preview` (the admin's
   session) works as before.
4. **The edit bar is added by Pannier**, before `</body>`, with no template change. The
   page's record is the record read one at a time whose `_url` is the page's address, or
   the draft view's record. It is a custom element with a declarative shadow root (no
   script, no styles in or out), in the admin's dark tokens and the editor's admin
   language (`server.editBar.*`), folded with `<details>`. `Preview.EditBar` (default on)
   turns it off. Every response to a signed-in user or a draft view, with a bar or not,
   is `private, no-store` with `Vary: Cookie`; a visitor's is untouched.
5. **A framed draft view gets the helper from Pannier**, not the bar, when the browser sends
   `Sec-Fetch-Dest: iframe` (secure origins only: https and localhost). The reference app
   and the Journal include no script themselves. On plain http under another name the
   column still shows the page but does not reload as the editor types.
6. **Unsaved values travel by `PUT {AdminPath}/preview`** with the token, the values, and
   for client mode the `expand`, `fields` and `locale` from the helper's `ready`; the
   answer holds the fields that do not normalise and, for client mode, the overlaid
   record, so the column needs one request per pause. They apply to reads in the locale
   the editor writes in, which the token now carries (`l`).
7. **The store's overlay** (`store.GetPreview`) lays normalised values over the working
   copy after it is read and before it is expanded and computed, so `_url`, `_seo`,
   expansion and `fields` work as for a draft read; a test checks that the saved values
   give exactly the draft read.
8. **Protocol v1, additive details:** `ready` also carries `locale` and `path`; the helper
   posts `navigated` on every page load; `expired` carries the admin's translated
   `message`. Every bad token gets one 403 message. The column takes a new token five
   minutes before the old one expires (the frame reloads), and remembers the chosen width
   and breakpoint per browser.

Not built in phase 1, for a later step: the helper adding the token to same-origin links
as a fallback for refused third-party cookies; checks in Firefox and Safari (the build
checks Chromium only); a home page at `/` in the reference app (it still redirects to the
admin); the preview token in the OpenAPI document.

The owner accepted these decisions on 2026-12-10, including the two that differ from the
ADR or add public API: the preview URL filled from the record as last saved (2), and
`pannier.Reader(r)` reading only the previewed record as a draft (3).

## Note, 2026-12-10: phase 2 built, click-to-edit

Click-to-edit and highlight back are built ([docs/preview.md](../preview.md#click-to-edit)).
Where this record left a choice open, it went as below; the owner reviews these.

1. **The Go helper is a view function, `editable`, and `Pannier.Editable` (new public
   API)**, not a separate package: `<h1{{editable .Article "title"}}>`. It takes a typed
   record, a map record (named by the reads the request made one at a time) or
   `"collection:id"`, then the path's parts. It writes the attribute **with a space before
   it**, so a template writes it right after the tag's name and a visitor's HTML is byte for
   byte what it was. A path the collection does not have fails the render (always for a
   typed record; for a map when its collection is known, which is on every page a
   signed-in editor sees).
2. **Marks only in the framed draft view.** "The site adds the attributes only when it is
   previewing" became: only a draft view (a valid preview token) that the browser says is
   framed (`Sec-Fetch-Dest: iframe`), the same condition as the helper. The edit bar's
   draft view in a tab gets no marks.
3. **The JS helper's `attr` takes the collection**: `attr(collection, recordOrId, ...path)`,
   because a record from the API does not carry its collection; `preview.attr(record,
   ...path)` on a connection fills in the previewed record's collection. This differs from
   the sketch `pannier.attr(record, "sections", …)`.
4. **Protocol v1, additive:** admin → site `edit-mode` carries `on`, the `labels` of every
   field path the form holds (items included, so the helper needs no schema), `other` (the
   label of another record's mark) and `hint` (what a screen reader hears); site → admin
   `edit-mode {on: false}` when the editor presses Esc in the page; site → admin `focus
   {collection, id, path}`; admin → site `highlight {path, scroll}`, where `path: ""` clears
   it, a path the page does not mark highlights the nearest marked element around it, and
   `scroll` is false when the frame reloads. Every string the helper shows comes from the
   admin, translated.
5. **Keyboard:** in edit mode the helper gives marked elements `tabindex="0"` (only those
   not focusable already, removed when edit mode ends), and Enter or Space opens the field;
   a polite live region in the overlay says the label. Alt held in the page is edit mode
   for as long as it is held, without the tab stops.
6. **In edit mode a press on a mark is the editor's**: `click`, `auxclick`, `dblclick`,
   `mousedown`, `pointerdown` and `submit` inside a mark are stopped in the capture phase.
   Unmarked parts of the page still work, and nothing is stopped outside edit mode.
7. **Another record's field** (an article's author) shows "That part of the page belongs to
   another record" with **Open that record**, which opens it with the preview open and the
   field focused (the hand-off goes through `sessionStorage`, in the form's locale).
8. **Locale:** the preview always shows the locale the form edits (the token carries it),
   so a field opens in that locale; marks carry no locale.
9. **The helper is about 4.3 kB gzipped** with the overlays (1.6 kB before), over this
   record's aim of 3 kB. Pannier serves it without its comment lines; a minifier would be a
   new build step for one file.

Not built in phase 2: positioning over transformed or scrolling containers and under sticky
headers is best effort, as the record said; checks in Firefox and Safari (Chromium only, as
in phase 1); marks on list cards (the home pages and lists of the Journal), which would
open other records.

The owner accepted these decisions on 2026-12-10, including the helper at about 4.3 kB
gzipped with no minifier (6) and the `editable` view function as public API that fails
the render on an unknown path (1).

## Note, 2026-12-10: beside the form or over it, and a helper that cannot go stale

The owner found three things after phase 2.

1. **Beside or over the form.** The column was meant to sit beside the form from the `xl`
   breakpoint and open over it below. `xl` is the window's width (1280 px), but the sidebar
   takes about 240 px of it, so a laptop at 1280 px had about 1,040 px of editor: the column
   (560 px by default) left the form about 400 px, where the search-engine card wrapped and
   the form looked cramped. The decision is now the editor's own width (measured, less the
   page's gutters): the column sits beside the form when there is room for a form of at
   least **560 px** and a column of at least **400 px** with the 24 px gap between (984 px);
   resizing never takes the form below 560 px. With less, the column opens **over the
   form**, the editor's whole height with the sidebar still in view, and the form under it
   is `inert`. **Back to the form** (or Esc) hides it with the page kept loaded, the Preview
   button shows it again, and a click in click-to-edit goes back to the form with that
   field. Folding the sidebar on a laptop makes room beside the form. The other way, a
   resizable column with no switch, would still have left a 400 px form on a laptop.
2. **The helper went stale in the browser.** Click to edit could turn on (the page said
   `ready`) and outline nothing. The helper was served at `/preview/v1.js` with
   `Cache-Control: public, max-age=86400` and no validator, and phase 2 changed the script
   at the same path, 46 minutes after phase 1. A browser that had loaded phase 1's helper
   kept running it for a day: it says `ready` but ignores `edit-mode`. Now the plain path
   has an `ETag` (a hash of the script) and `no-cache`, so it is checked on each use, and
   the tag Pannier writes into a draft view asks for `v1.js?v=<hash>`, kept for good. `v1`
   stays the protocol's version.
3. **The admin says why nothing is outlined.** The helper is 1.1.0 and its `ready` says
   `marks`, how many marked elements the page had. Without it (an older helper, such as a
   copy a site bundles) the column says the script is older than click-to-edit; with 0 on
   a page rendered on the server, that nothing on the page is marked. The protocol stays
   v1: the field is additive.

`make journal-themes` now runs click-to-edit against the Journal itself (About, beside the
form at 1440 px and over it at 1280), not only the reference app.

## Note, 2026-12-10: highlight back only in edit mode

The owner found that after turning Click to edit off, the field last chosen stayed outlined in
the preview. Highlight back now follows edit mode: while it is on, the field the cursor is in is
outlined; turning it off clears the outline, so the preview shows the page as visitors see it.
The owner also accepted the decisions of the "preview over the form" note above (a form under
560 px wide puts the preview over it).

## Note, 2026-12-10: the sandbox, Referrer-Policy and more of the CSP (security review)

A security review pointed out that [docs/security/preview.md](../security/preview.md) said
the preview frame "cannot navigate the admin's window". With `allow-scripts` and
`allow-same-origin` on the admin's own origin the sandbox is no boundary: a script in the
frame can reach the parent or lift its own sandbox. The page now says so, and that what
protects the admin there is that a same-origin preview template is the site's own code.
Admin responses also send `Referrer-Policy: same-origin` and add `object-src 'none';
base-uri 'self'` to the policy. A full policy (`script-src` with nonces, `style-src`,
`img-src` for storage origins) is a follow-up: the editor's inline styles, storage origins a
site chooses and Vite's development server each need care, and it should run report-only
first.

## Note, 2026-12-11: the admin's full Content-Security-Policy (security review follow-up)

The follow-up of the note above is built ([docs/security/csp.md](../security/csp.md)).
Every admin response sends `default-src 'self'`, `script-src` and `style-src` with a fresh
nonce and no `'unsafe-inline'`, `img-src`/`media-src` with `data:`, `blob:` and the media
disk's origin, `connect-src 'self'`, `form-action 'self'`, `worker-src 'none'`, and the
`frame-src`, `frame-ancestors`, `object-src` and `base-uri` of before;
`upgrade-insecure-requests` over HTTPS. Development with Vite adds the dev server's origin
and its WebSocket only. Styles needed no `'unsafe-inline'`: React writes `style={…}`
through the CSSOM, and the two libraries that add `<style>` elements (Inertia's progress
bar, TipTap) take a nonce. Instead of a report-only period, every browser test fails on a
violation, so the suite checks the policy on every page it visits. The preview helper
styles its shadow roots with constructed style sheets, and the edit bar carries the page's
own nonce, so both work on a site with a strict policy. A `report-to` endpoint is left for
later.

## Note, 2026-12-11: CSP violation reports (accepted)

The owner agreed on 2026-12-11 to optional reporting, off by default. It is built
([docs/security/csp.md](../security/csp.md#reporting)):

1. **An environment variable, `PANNIER_CSP_REPORT_URL`, not a site setting or a `Config`
   field.** Where reports go is a matter of the deployment (a collector per environment,
   often with a project key in the URL), as `PANNIER_ADMIN_DEV_URL` and
   `PANNIER_WEBHOOKS_PROXY` are. Reports carry the admin's URLs, which name records and
   filters, so the address is the operator's to choose, not something any administrator
   can redirect from Settings. It needs no admin screen and no migration either.
2. **Both `report-to` (with `Reporting-Endpoints`) and `report-uri`.** Firefox and older
   Safari know only `report-uri`; a browser that knows `report-to` ignores it.
3. **`https://`, or `http://` on localhost only**, with no credentials, fragment or
   character that would break the header. A value that fails the check turns reporting
   off with a warning in the log, rather than stopping the site over an optional feature;
   `pannier:doctor` reports it as a failure.
4. **A built-in receiver, `PANNIER_CSP_REPORT_URL=log`**, at `<admin path>/csp-reports`: a
   bare route (no session or CSRF, which browsers do not send with reports), 30 bodies a
   minute per IP address and 300 for everyone, 16 KiB a body, ten reports a body, each
   logged as one warning with its values cut short, control characters removed, and URLs
   without query, credentials or path segments long enough to be a token. It stores
   nothing; anyone may post to it, which the limits keep to a few lines in the log.

## Note, 2026-12-11: phase 3 built, the page layout (accepted)

The outline layout of section 3 is built ([docs/preview.md](../preview.md#preview-for-a-page-the-outline));
dragging and inserting inside the preview are not. Where this record left a choice open,
it went as below.

1. **The main field is named, not guessed: `schema.PageLayout` (new public API).** "The only
   top-level blocks field" would have offered the layout for articles, whose one blocks
   field is a few optional callouts beside the body, and for forms, whose blocks are a
   form's fields. A field option says what the developer means, costs one word, and leaves
   room for a collection with two blocks fields. Startup refuses it on anything but a
   collection's own blocks field, on two fields of one collection, and with `Sidebar`,
   `Collapsed` or `When`. The layout is offered only where the collection also has a live
   preview. The Journal's and the reference app's `pages` set it.
2. **The choice is per user and per collection, kept in the browser**
   (`pannier.pageLayout.<user id>` in `localStorage`), as the admin keeps its other choices
   (the rail, the preview's width, the recent documents per user). It does not follow the
   user to another browser; a server-side preference would be a new table for one switch.
3. **The selected block is outlined in the preview whether or not Click to edit is on.** The
   note of 2026-12-10 made highlight back follow edit mode; in the page layout a selection
   is the editor's explicit state, so its outline stays. With Click to edit on, the field
   the cursor is in is outlined instead, as before.
4. **Focus:** choosing a block (click or Enter) puts the cursor on the fields' heading;
   **Back to the outline** returns it to the block; Alt+↑/↓ on a block moves it and keeps
   the cursor on it; a block added is selected with the cursor in its first field.
5. **Narrow screens:** the three columns need about 1,030 px of editor (outline 232 px,
   preview at least 360, fields 340, two 16 px gaps); with less, the outline and the fields
   share the page and Preview opens over them, as in the normal layout. The layout is
   still offered at 320 px, where it is a list of blocks above one block's fields.
6. **`Field.Normalize` reads lists (a fix of phase 1).** The preview overlay skipped every
   group and blocks field ("Shown as saved until complete: Sections"), so no reordered or
   edited block showed before a save. Lists are now normalised as a write reads them,
   Required aside; a list with a problem (a block type that does not exist, half a date in
   an item, too many items) still shows as saved.
7. **Details in the layout** takes the fields' column while open, and choosing a block
   closes it; the layout starts with it closed, whatever the normal layout remembers.

Not built in phase 3: dragging and inserting inside the preview (the `move` message); a
test of pointer drag in the outline (Alt+↑/↓ is tested, drag uses the blocks input's
code); the layout for a group field.

The owner accepted these decisions on 2026-12-11: `schema.PageLayout` as the explicit option, the selected block outlined whether or not Click to edit is on, and the choice remembered per browser.

## Note, 2026-12-15: one Preview mode, with Focus (accepted)

Using the Studio starter, the owner found the preview too small to judge a page (the column
showed the site's phone layout) and Preview and Page layout too alike. Mock-ups from the real
admin compared three variants (three folding columns; panels floating over the preview; two
panes with a handle); the owner chose the third.

- **One Preview button** replaces Preview and Page layout. A record with a
  `schema.PageLayout` blocks field shows an **edit pane** (the outline, or one block's fields
  with "‹ 1 of 5 ›" to step through blocks) beside the preview; any other record shows its
  form beside the preview. The header's Page layout toggle goes.
- **A handle** between the edit pane and the preview sizes them, by pointer or arrow keys,
  remembered per collection in the browser; double-click folds the edit pane.
- **Desktop by default.** The preview shows the site's desktop breakpoint scaled to fit, with
  the percentage shown; tablet, phone and "fit the column" stay one click away.
- **Focus** (button, or **F** when no input has focus): the preview fills the editor area,
  the navigation rail and save bar stay. Click to edit opens the clicked block's fields in a
  drawer over the preview; Esc closes the drawer, a second Esc leaves Focus, and focus
  returns where it was.
- On a laptop-width window, opening Preview folds the list column.
- Records with a page-layout field open in Preview by default; after that each user's last
  choice is remembered per collection.
- Not in 0.1: the edit pane showing outline and fields side by side when dragged wide.

The owner accepted these decisions on 2026-12-15, to ship in 0.1.

## Note, 2026-12-15: after the UX review, room for the page

A fresh-eyes review of the admin found the preview too small at 1280 and 1440 (48% and 59%
of the desktop layout), the outline's rows about 70 px tall with Add block cut off at
1280×800, Details swapping the edit pane for the rail, and on phones a 27% desktop preview
with a clipped toolbar. Built within the decisions above:

- **Details is a column of its own** at the far end, beside the preview, so the edit pane
  stays; with too little room for the three, it lies over the end of the preview (Escape
  closes it). It lines up with the preview's top.
- **The outline is compact**: an entry every 48 px (40 px rows and 8 px between them;
  the "insert here" line is a 24 px target over that gap and the rows' edges, so each row
  keeps 24 px of its own, as WCAG 2.5.8 and axe want), and Add block with the count
  pinned under the entries, which scroll. A page's edit pane starts at 320 px and a form's
  at 440 px; the editor's gutters in Preview are narrower. The page shows at 64% at 1440
  and 53% at 1280 (the default desktop breakpoint is 1440 wide; Focus gives about 89%).
- **Phones**: the Preview button is pressed only while the preview shows; over the form it
  starts on the widest breakpoint shown at full size (the phone layout on a phone), and a
  choice made there is not kept for wider screens; a toolbar narrower than 600 px keeps the
  breakpoints, Click to edit and closing, and puts the search views, fit, reload and new tab
  in a More menu.
