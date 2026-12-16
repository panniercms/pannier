# Live preview: security

Live preview ([ADR 0032](../adr/0032-live-preview-visual-editing-and-variants.md),
[docs/preview.md](../preview.md)) loads a page of the site inside the admin, and gives
the site a credential to read a draft. This page says what each part may do.

## The admin's Content-Security-Policy

Admin pages send a strict policy with a nonce per response; the whole policy, and why each
directive is there, is in [csp.md](csp.md). The parts that concern live preview:

```
Content-Security-Policy: … frame-src 'self' <preview origins>; … frame-ancestors 'self'; …
Referrer-Policy: same-origin
```

`frame-ancestors 'self'` means no other site can frame the admin (clickjacking); Laravel
Go's `X-Frame-Options: SAMEORIGIN` already said the same to older browsers. `frame-src`
lists the origins of the preview templates, so the admin frames nothing else.
`pannier:doctor` lists them. `Referrer-Policy: same-origin` keeps the admin's URLs, which
name records, forms and filters, out of every other site's `Referer`;
`strict-origin-when-cross-origin` would still tell them where the admin is. The column
talks to the frame with `postMessage`, which the policy does not govern, so `connect-src`
stays `'self'`.

The edit bar and the helper work on a site with a strict policy of its own: see
[csp.md](csp.md#the-site-the-edit-bar-and-the-preview-helper).

## The frame

The preview frame is `sandbox="allow-scripts allow-same-origin allow-forms
allow-popups"` and loads with `referrerpolicy="no-referrer"`. Without
`allow-top-navigation` a page in the frame cannot navigate the admin's window by itself.
**The sandbox is no boundary when the preview is on the admin's own origin** (the
`'self'` preview, a site Pannier renders on the same host): with `allow-scripts` and
`allow-same-origin` together, a script in the frame can reach `window.parent`, read the
admin's page and its cookie-bearing requests, or remove the frame's `sandbox` attribute and
reload itself. What protects the admin there is that the framed page is the site's own
template, code the site's developers wrote and deploy with the admin, not content an editor
or a visitor controls: rich text is a document, not HTML, and `richtext.HTML` escapes
every piece of text ([docs/rich-text.md](../rich-text.md)), so what an editor types runs no
script as long as the template prints fields escaped. A preview template on
another origin is isolated by the browser's same-origin policy rather than by the sandbox.
Treat a same-origin preview template as part of the admin; put templates you trust less on
another origin, listed in `frame-src`. The admin posts messages with `targetOrigin`
set to the preview's origin, never `"*"`, and accepts a message only when it comes from
its own frame's window at a preview origin. The helper does the same the other way.

## Preview tokens

A preview token (`pannier_pv1_…`) is the only credential the site sees; the admin's cookie
never reaches it. It is signed, not encrypted: anyone who holds it can read which user,
collection and record it names. It can:

- read **one record**, the working copy, with the editor's unsaved values and the records
  and media it expands into, with the editor's own rights;
- for **an hour**, and only while the editor's account is active and may still read the
  collection's drafts (checked on every use).

It cannot list, read another record, read history, or write. Every refusal of a bad token
says the same thing, so a caller learns nothing from it. Responses are `private,
no-store`. Nothing is stored for a token, so one cannot be revoked by itself: take away the
editor's "Read drafts", deactivate them, or rotate `APP_KEY` (which ends every preview).

On a site Pannier renders, the token lives in an `HttpOnly`, `SameSite=Lax` cookie set by
`/pannier/preview`, which redirects only to a path on the same site. Someone the editor
gives the draft view's link to sees that one draft until the token expires, like a shared
preview link; the edit bar's **View draft** link is only on pages shown to the editor.

## The edit bar

Only a request with a signed-in, active user gets the bar. Every response to a signed-in
user or a draft view is `Cache-Control: private, no-store` with `Vary: Cookie`, so a shared
cache never serves a page with the bar, or with a draft, to a visitor. A visitor's request
passes through untouched.

## Click-to-edit

The `data-pannier` marks name records and fields, which is no secret (the API names them
too), but they are written only where they are used: `editable` writes them only in a draft
view (a valid preview token) that the browser says is framed (`Sec-Fetch-Dest: iframe`), so
a visitor, a shared draft link opened in a tab and a cache never get them. The helper draws
outlines and takes clicks only while the admin, from its origin, has turned edit mode on,
or while Alt is held in a page that the admin frames; a page outside the admin's frame
never connects. In edit mode, a click on a mark is turned into a `focus` message to the
admin instead of reaching the site; the admin acts on it only for a path of field names and
item keys, and opens another record only through its own route, with the editor's rights.
