# Live preview and the edit bar

An editor sees the site render what they are typing, beside the form, before they save.
On a site the application renders itself, a signed-in editor also sees a small **edit
bar** on each page that shows a record. This guide covers both. The decisions behind them
are in [ADR 0032](adr/0032-live-preview-visual-editing-and-variants.md).

- [On a site Pannier renders (monolith)](#on-a-site-pannier-renders)
- [The edit bar](#the-edit-bar)
- [Click to edit](#click-to-edit)
- [Preview for a page: the outline](#preview-for-a-page-the-outline)
- [On a headless site](#on-a-headless-site)
- [The helper script](#the-helper-script)
- [The message protocol](#the-message-protocol)
- [Preview tokens](#preview-tokens)
- [Security](#security)
- [When the preview stays blank](#when-the-preview-stays-blank)

## On a site Pannier renders

An application that renders its own pages with Laravel Go views, and lists them in
`Config.Site.Routes` without a `Site.URL` of another host, needs no configuration. Its
routed collections preview at:

```
/pannier/preview?token={token}&path={path}
```

Pannier serves that route. It checks the token, keeps it in an `HttpOnly`, `SameSite=Lax`
cookie and redirects to `path`, so the token never shows in the address, the site's logs
or its analytics. `/pannier/preview/exit?path=…` forgets it.

A page reads its record with `pannier.Reader`, which tells it whether to show working
copies:

```go
func Article(r *web.Request) *web.Response {
	c, draft := pannier.From(r).Reader(r)
	article, err := c.Collection("articles").
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("author", "cover").
		Draft(draft).
		First(r)
	…
}
```

`Reader` returns:

- with a preview token (the admin's preview column, or the edit bar's **View draft**):
  the token's user, reading **the token's one record** as its working copy, with the
  editor's unsaved changes laid over it. Every other record, and every list, is read as
  published, so the page shows the record being edited among what visitors see. Following
  a link to another article inside the preview shows that article as published;
- with `?preview`, the user signed in to the admin, reading every working copy, if their
  role may read drafts (anyone else gets a 403). This is how it worked before;
- otherwise `Site()`, the site's own reader, which sees what is published.

Inside the admin's preview column, the framed draft view gets the [helper
script](#the-helper-script) from Pannier, so the page reloads as the editor types, keeping
its scroll position. The views need no change. The Journal starter (`starters/journal`)
and the reference app (`app/`) work this way.

### Preview in the editor

**Preview**, in the editor's header, is one mode for every record. It shows the **edit
pane** beside the **live preview**: a record's form, or, for a page built from blocks, its
outline and one block's fields ([below](#preview-for-a-page-the-outline)). The button
closes it again. Whether Preview is open is each person's choice per collection, kept in
their browser; a collection with a `schema.PageLayout` field opens in Preview until they
choose otherwise.

- **Desktop by default.** The preview shows the site's desktop breakpoint (the widest one
  when none is called desktop) scaled to fit, and always says how big: "57%", which a
  screen reader hears as "Shown at 57% of its real size". The width buttons read Desktop,
  Tablet, Mobile and **Fit the column**, where the site lays itself out for the column's
  width; the choice is kept in the browser. On a phone, where the preview opens over the
  form, it starts on the widest breakpoint shown at full size (the phone layout), and a
  choice made there lasts while it is open; a toolbar narrower than 600 px puts the search
  views, Fit the column, Reload and Open in a new tab in its **More** menu.
- **The handle** between the two panes sizes the edit pane: drag it, or focus it and use ←
  and → (Shift for bigger steps). The arrow toward the preview widens the pane; right to
  left, the panes and the arrows are mirrored. Home folds the pane to a strip, End makes it
  as wide as it goes, Enter and a double-click fold and unfold it. The pane is at least
  320 px and the preview at least 400 px; the width and the fold are kept per collection.
  A page's outline starts at 320 px and a form at 440 px, so the page shows at about 64%
  on a 1440-wide screen.
- **Details** (and History and Comments) open as a column of their own beside the preview,
  so the edit pane stays; with too little room for the three, the column lies over the end
  of the preview, and Escape or its close button closes it.
- **On a laptop-width window** (under 1,536 px), opening Preview folds the navigation's
  list column, if it is shown, and shows it again when Preview closes.

### Focus

**Focus** (the last button of the preview's toolbar, or **F** when no field has the
cursor) gives the preview the whole editor area: the edit pane and the page header fold
away, the record's title and status move into the toolbar, and the navigation rail and
the save bar stay, so ⌘S and Publish work as before. A screen reader hears "The preview
fills the editor. Press Escape to go back."

With **Click to edit** on, a click on a part of the page opens its fields in a **drawer**
over the end of the preview, with the cursor in the field clicked: the block's fields for
a page, the form for any other record. The drawer is the edit pane itself, so nothing is
edited twice. **Esc** closes the drawer and puts the cursor back on the page; a second Esc
leaves Focus, and the cursor goes back where it was (the Focus button otherwise). The
title is in the header, so a click on it leaves Focus with the cursor in the title.

### Over the form, on a small screen

With less room than the two panes need (about 740 px of editor), as on a tablet or a phone,
the preview opens over the edit pane, as tall as the editor, with the navigation still in
view. **Back to the form** (or Esc) hides it with the page kept as it was, and **Preview**
shows it again; the close button closes it. In click-to-edit, clicking a part of the page
goes back to the form with that field. The page goes on following what is typed while it
is hidden. Focus is not offered there.

### Search result and shared link

In a collection with search previews ([docs/seo.md](seo.md)), the toolbar has three
buttons before the widths: **The page**, **Search result** and **Shared link**. The last
two show the Search engines card's previews in the column, from the same answer as the
card, following what is typed; the page stays loaded underneath, and the widths and
Click to edit come back with **The page**. The column opens on the page each time.

## The edit bar

A signed-in editor sees a small bar at the bottom left of each page that shows a record:

- **Edit** opens the record in the admin;
- its status: Published, Draft (not published), Published with unpublished changes, or
  Viewing the draft;
- **View draft** when the working copy differs from what visitors see. It opens the draft
  view through a preview token, which works for an hour and only for this editor.
  **View published** leaves it.

The mark at its left folds it away. It is in the editor's admin language. The
bar is drawn in a [declarative shadow root](https://developer.mozilla.org/docs/Web/HTML/Element/template#shadowrootmode),
so the site's styles cannot reach it and it needs no script. Its colours are the
admin's (`admin/src/app.css`), and it passes axe (WCAG 2.2 AA) and keyboard checks on
each of the Journal's three themes (`make journal-themes`).

How Pannier knows which record a page is about: when a page reads a record one at a time
(`Get`, `First`, `AtPath`), Pannier notes it, and the record whose `_url` is the page's
address is the page's record. A page that shows no record, such as a list, gets no bar.
Pannier adds the bar before `</body>`.

**Visitors never get the bar or its script.** A request without a signed-in user (and
without a preview token) passes through untouched: same body, same headers. Every
response to a signed-in user or to a draft view is `Cache-Control: private, no-store`
with `Vary: Cookie`, whether or not it shows the bar, so a CDN or proxy never keeps a page
with the bar or with a draft.

Turn the bar off with:

```go
Preview: pannier.Preview{EditBar: new(false)},
```

## Click to edit

In the preview column, **Click to edit** (the pointer button in its toolbar) turns on edit
mode. Hovering a part of the page that shows a field outlines it, with the field's label;
clicking it opens that field in the form: its tab, the collapsed field, the card of the
block or item it is in, and puts the cursor in it. Holding **Alt** in the page does the
same for as long as it is held. Press **Esc** in the page to leave edit mode.

- **Keyboard.** In edit mode the marked parts of the page take focus with Tab, and Enter
  or Space opens the field. A screen reader hears the field's label and "Press Enter to
  edit it".
- **The site's own clicks.** Outside edit mode the page is left alone: links, buttons,
  menus and forms work as on the site. In edit mode, a click on a marked part goes to the
  editor instead (no link followed, no form sent, no `<details>` opened); unmarked parts
  still work.
- **Highlight back.** Focusing a field in the form outlines it in the preview, and scrolls
  the page to it when it is out of view. A field the page does not mark highlights the
  nearest marked part around it, such as its block.
- **Another record.** A part of the page that shows another record (an article's author)
  offers to open that record, with the preview open and the field focused.
- **The language.** The preview shows the record in the language the form is editing, so
  the field opens in that language.

The outlines are drawn in the helper's own layer (a shadow root, fixed over the page) and
follow scrolling, resizing and content that loads late. They support elements in normal
flow; an element inside a transformed or scrolling container, or under a sticky header,
may be outlined slightly off.

### Marking the fields

A page marks each element that shows a field with a `data-pannier` attribute:

```html
<h1 data-pannier="articles:0193…#title">Hello again</h1>
<section data-pannier="pages:0194…#sections.b7Kq2mXa">
  <h2 data-pannier="pages:0194…#sections.b7Kq2mXa.heading">Spring menu</h2>
</section>
```

The value is `collection:id#path`. The path is a top-level field's name, then for a group or
blocks field an item's `_key` (never its position, so it survives reordering) and a
sub-field, and so on. Mark a block's root element with the item's path, and its fields
inside with theirs; a click opens the innermost.

**In a Laravel Go view**, `editable` writes the attribute, with a space before it, right
after a tag's name or its last attribute:

```html
<h1{{editable .Article "title"}}>{{.Article.Title}}</h1>
{{range .Page.sections}}
<section class="block"{{editable $.Page "sections" ._key}}>
  <h2{{editable $.Page "sections" ._key "heading"}}>{{.heading}}</h2>
</section>
{{end}}
{{with .Article.Author.Value}}<p{{editable . "name"}}>{{.Name}}</p>{{end}}
```

The record is a typed record (a type `pannier:generate --go` wrote), a record read as a map
(its collection is the one the page read it from, one at a time), or `"collection:id"`.
`editable` writes nothing except in a draft view inside the preview column: visitors, the
edit bar's draft view and caches get the page byte for byte as without it. A path the
collection does not have fails the render (always for a typed record, and for a map on
every page a signed-in editor sees), so a typo shows in tests. Go code outside a view calls
`pannier.From(r).Editable(r, record, "sections", key, "heading")`.

The Journal starter marks its articles (title, standfirst, author, date, cover and caption,
text, tags, and the author's name and bio, which are the author's record) and its pages
(title and every section and its fields), in all three themes; the reference app marks its
articles and pages the same way.

**On a headless site**, add the attributes only while previewing. The helper builds them:

```jsx
import { attr, connect } from "https://cms.example.com/admin/preview/v1.mjs";

const preview = connect({ admin: "https://cms.example.com", mode: "client" });
// The previewed record's collection comes from the admin.
const mark = (...path) => (preview.active ? preview.attr(record, ...path) : undefined);
<h2 data-pannier={mark("sections", item._key, "heading")}>{item.heading}</h2>
// Another record: name its collection.
<p data-pannier={preview.active ? attr("authors", author, "name") : undefined}>{author.name}</p>
```

`attr(collection, recordOrId, ...path)` and `preview.attr(record, ...path)` return the
value; the classic script has them as `PannierPreview.attr` and
`PannierPreview.current.attr`. Any language can build the value itself: it is only the
three parts joined by `:` and `#`.

## Preview for a page: the outline

For a record whose main content is one blocks field, such as a page built from sections,
Preview's edit pane shows an outline of the blocks instead of the whole form. Mark the field
with `schema.PageLayout`:

```go
schema.Blocks("sections", []*schema.Block{Hero, Text, Gallery}, schema.PageLayout)
```

Where the collection has a live preview, its records open in Preview until each person
chooses otherwise (closing Preview is remembered per collection, in their browser). The
edit pane shows one of two things:

- **The outline**: **Page settings**, then each block with its type and what it says (its
  first text, a picture's name, how many articles), a mark while it is new or changed, and
  how many problems it has after a save or publish is refused.
- **One entry's fields**, after choosing it: the block's fields, or under **Page settings**
  every other field of the record (the title stays in the header). Its heading row has
  **Outline** to go back, the block's place ("2 of 5") and **‹ ›** to step to the block
  before or after, and the button that folds the pane.

Folded, the pane is a strip with Page settings and the blocks by number, each unfolding it
at that entry.

Working in it:

- **Selecting.** A click or Enter on a block in the outline shows its fields and puts the
  cursor on their heading; Tab goes on into them, and **Outline** returns to the block. The
  preview outlines the selected block, Click to edit on or off. With **Click to edit** on, a
  click on a block in the preview shows its fields with the cursor in the field clicked; a
  click on another field shows the page settings with it. The previous and next buttons
  keep the cursor, and a screen reader hears the block's name.
- **Reordering.** Drag a block by its grip, or press Alt+↑ or Alt+↓ on it; a screen reader
  hears "Hero moved to position 2 of 3." Its menu (**⋯**) has Move up, Move down,
  Duplicate and Remove (with Undo in the toast).
- **Adding.** **Add block** at the end, or the line before any block (a **+** on hover, a
  button named "Add a block before Hero 2" to the keyboard), opens the same block chooser
  as the blocks input. The new block's fields show, with the cursor in its first field.
- **Saving.** It is the same form as without Preview: the save bar, change marks,
  unsaved-changes warning, versions, review and publishing. Nothing is saved from the
  preview. A refused save or publish shows the block with the first error. The block shown
  stays after a save.

Closing Preview shows the normal form again, with the blocks input. Outline and fields side
by side when the pane is dragged wide, and reordering and inserting inside the preview
itself, are not built.

## On a headless site

Give each collection a URL template that points at a route the site owns:

```go
pannier.MustNew(pannier.Config{
	Collections: content.Collections,
	Site: pannier.Site{URL: "https://www.example.com", Routes: …},
	Preview: pannier.Preview{
		// Every routed collection, by its _url path:
		URL: "https://www.example.com/api/preview?token={token}&path={path}",
		// Or one per collection:
		URLs: map[string]string{
			"products": "https://shop.example.com/preview/{slug}?token={token}",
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

Placeholders: `{token}` (required), `{id}`, `{collection}`, `{locale}`, `{path}` (a
routed collection's address, from `_url`), and the name of any top-level text, slug,
select, integer or date field. Values come from the record **as last saved**, so the
address always exists on the site; an unsaved change to the slug shows after a save.
Startup refuses a placeholder that names no such field, and a template without
`{token}`. The admin frames only the origins (scheme and host) of the templates.

The site's route checks the token by reading the record with it, keeps it in its own
cookie, and redirects to the page without the token in the address.

**Next.js** (App Router, `app/api/preview/route.ts`):

```ts
import { cookies, draftMode } from 'next/headers';
import { redirect } from 'next/navigation';

export async function GET(request: Request) {
    const url = new URL(request.url);
    const token = url.searchParams.get('token') ?? '';
    const path = url.searchParams.get('path') ?? '/';
    // The token names its record; reading anything with it checks it.
    const [, collection, id] = (await whoIs(token)) ?? [];
    const res = await fetch(`${process.env.PANNIER_URL}/api/v1/${collection}/${id}?fields=id`, {
        headers: { Authorization: `Bearer ${token}` },
        cache: 'no-store',
    });
    if (!res.ok) return new Response('This preview link is not valid.', { status: 401 });
    (await draftMode()).enable();
    (await cookies()).set('pannier_preview', token, {
        httpOnly: true, secure: true, sameSite: 'none', partitioned: true, path: '/',
    });
    redirect(path.startsWith('/') && !path.startsWith('//') ? path : '/');
}
```

The page then reads its record with `Authorization: Bearer <the cookie's token>`. A token
reads **one record**, by ID: `GET /api/v1/{collection}/{id}` with `expand` and `fields`.
Its payload is not encrypted, only signed: the site may decode the base64url part
between `pannier_pv1_` and the `.` to find `c` (collection) and `r` (record ID), which is
what `whoIs` above does. Lists and other records are read the usual way, as published
copies.

**Astro**, **Laravel** and **Go `net/http`** follow the same three steps: read the record
with the token (a 401 or 403 means no preview), set the cookie, redirect to `path`. In Go:

```go
http.HandleFunc("/preview", func(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if !pannierAccepts(r.Context(), token) { // GET one record with Authorization: Bearer token
		http.Error(w, "This preview link is not valid.", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "pannier_preview", Value: token, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, Partitioned: true})
	http.Redirect(w, r, safePath(r.URL.Query().Get("path")), http.StatusFound)
})
```

**Cookies inside the frame.** When the admin and the site are on the same site
(`cms.example.com` and `www.example.com`), the cookie is first-party. When they are on
different sites, the browser treats it as third-party: it must be `SameSite=None; Secure;
Partitioned`, and a browser that refuses third-party cookies anyway shows no preview.
Putting the admin and the site under one registrable domain avoids the question.

**Framing.** The site must let the admin frame its preview routes, on those routes only:

```
Content-Security-Policy: frame-ancestors https://cms.example.com
```

A site-wide `X-Frame-Options: DENY` blocks the preview; Laravel and Laravel Go send
`X-Frame-Options: SAMEORIGIN` by default, which blocks an admin on another origin.

## The helper script

Pannier serves a small helper, with no dependencies, from the binary, at a versioned path:
`{AdminPath}/preview/v1.js` (a classic script) and `/preview/v1.mjs` (an ES module). Any
site may load it. It does nothing unless the page runs in a frame whose parent is the
admin, so including it on every page is harmless.

`v1` is the protocol, not the script, which gains features between releases. The plain
path is served with an `ETag` and `Cache-Control: no-cache`, so a browser checks it on each
use (a `304` costs no body) and never keeps running an older copy after an upgrade. The
tag Pannier writes into a draft view asks for `v1.js?v=<hash of the script>`, which may be
kept for good.

**Server mode** (templates, server components): the admin says "changed" after each
pause in typing, and the helper reloads the page, keeping its scroll position, or calls
your own refresh:

```html
<script src="https://cms.example.com/admin/preview/v1.js"
        data-pannier-admin="https://cms.example.com" data-pannier-mode="server" defer></script>
```

```js
import { connect } from "https://cms.example.com/admin/preview/v1.mjs";
connect({ admin: "https://cms.example.com" }).onRefresh(() => router.refresh());
```

**Client mode** (single-page sites, client components): the admin posts the record, with
the unsaved changes, in exactly the shape of `GET /api/v1/{collection}/{id}?draft=true`,
expanded as the page asked:

```js
const preview = connect({ admin: "https://cms.example.com", mode: "client", expand: ["author", "cover"] });
preview.onUpdate((record) => render(record));
```

## The message protocol

Every message is an object `{"pannier": "preview", "v": 1, "type": …}`; others are ignored.
The admin posts only to the preview's origin and reads messages only from its own frame
at that origin; the helper posts only to, and reads only from, `window.parent` at the
admin's origin.

| Direction | `type` | Carries |
| --- | --- | --- |
| site → admin | `ready` | `version`, `mode`, the `expand` and `fields` the page needs, its `locale` and `path`; from 1.1.0, `marks`: how many marked elements the page had when it loaded |
| admin → site | `init` | `collection`, `id`, `versions` (the protocol versions the admin speaks) |
| admin → site | `update` | `record`: the overlaid record (client mode) |
| admin → site | `changed` | nothing: read again (server mode) |
| site → admin | `navigated` | `path`: the page's address, on every page load |
| admin → site | `expired` | `message`: what the helper shows in a quiet notice |
| admin → site | `edit-mode` | `on`; `labels`, each field path's label; `other`, the label of another record's mark; `hint`, what a screen reader hears after a label. Sent after `ready` and whenever one changes |
| site → admin | `edit-mode` | `on: false`, when the editor pressed Esc in the page |
| site → admin | `escape` | nothing; from 1.2.0, on every Esc in the page, which leaves the admin's Focus |
| site → admin | `focus` | `collection`, `id` and `path` of the mark the editor clicked |
| admin → site | `highlight` | `path` of the field the cursor is in (`""` for none), and `scroll`: whether to bring it into view |

Types are added in a minor release and never change meaning; a breaking change is `v: 2`.

## Preview tokens

A token looks like `pannier_pv1_<payload>.<signature>`. It names the user, the collection,
the record and the locale they write in, and works for an hour. It is signed with
HMAC-SHA256 under a key derived from `APP_KEY`; nothing is stored for it
([cryptography](security/cryptography.md)).

With it, a caller may read that one record: `GET /api/v1/{collection}/{id}` with
`expand` and `fields`, which returns the working copy with the editor's unsaved changes.
Every other route answers 403 "A preview token reads one record only." Each use checks the
user again: the account still exists and is active, and may still read the collection's
drafts. Taking the permission away ends every open preview at once; rotating `APP_KEY`
ends them all. Responses are `private, no-store` and are not counted against the guest
rate limit.

Unsaved values are sent by the admin, about 300 ms after the editor stops typing, to its
own route, which keeps them in the application's cache under the token until it expires.
With more than one server, the cache store must be shared, as it already must be for rate
limits and scheduling. A value that does not normalise yet (half a date) stays at its
saved value, and the column says which. `BeforeWrite` hooks do not run for a preview; a
value a hook fills in appears after the next save.

## Security

See [security/preview.md](security/preview.md): the admin's Content-Security-Policy, the
frame's sandbox, and what a token can and cannot do.

## When the preview stays blank

If the site does not answer within five seconds, the column lists what to check:

- the page includes the helper script (on a site Pannier renders, it is added for you);
- the site lets the admin frame its preview pages (`frame-ancestors`, no
  `X-Frame-Options: DENY`);
- the site's preview route accepts the token.

**Click to edit outlines nothing.** The column says why, in place of its usual hint: "older
than click-to-edit" when the page's helper does not say `marks` in `ready` (a helper from
before 1.1.0, such as an old copy a site bundles), and "Nothing on this page is marked"
when a page rendered on the server has no `data-pannier` attributes (a list, or a view
without `editable`).

On a site Pannier renders, the framed page gets the helper only when the browser says the
page is in a frame (`Sec-Fetch-Dest: iframe`). Browsers send that header to secure
origins only: `https`, `localhost` and `127.0.0.1`. On a plain `http` address of another
name the framed page shows the edit bar instead, and does not reload as you type; use
Reload in the column.
