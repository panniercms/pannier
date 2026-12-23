package pannier

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
)

// Live preview on a site the application renders itself (ADR 0032): the
// draft view a preview token opens, and the edit bar signed-in editors see
// on each routed page.

// Reader returns who a page of the application's own site reads content
// as, and whether it shows working copies:
//
//   - with a preview token, which the edit bar's "View draft" and the
//     admin's preview column keep in a cookie through PreviewPath: the
//     token's user, reading the working copy of the token's one record,
//     with the editor's unsaved changes, and everything else as published;
//   - with ?preview, the user signed in to the admin, as Viewer, if their
//     role may read drafts (anyone else gets a 403);
//   - with ?release=<id>, the user signed in to the admin, reading the
//     site as it will be once the release is published (ADR 0031): reads
//     of published copies see the release laid over them, which needs
//     read on releases and preview on each collection;
//   - otherwise the site's own reader, Site.
//
// A page passes the second result to Draft:
//
//	c, draft := pannier.From(r).Reader(r)
//	article, err := c.Collection("articles").Where("slug", pannier.Eq, slug).Draft(draft).First(r)
func (g *Pannier) Reader(r *web.Request) (*Content, bool) {
	if token := r.CookieValue(previewCookie); token != "" {
		if p, claims, err := g.checkPreview(r, token); err == nil {
			return &Content{g: g, p: p, pv: &claims}, true
		}
	}
	if r.URL.Query().Has("preview") {
		return g.Viewer(r), true
	}
	if id := r.URL.Query().Get("release"); id != "" {
		c := g.Viewer(r)
		c.release = id
		return c, false
	}
	return g.Site(), false
}

// sitePath returns p when it is a path on this site, else "/": never
// another host, so the preview route cannot send anyone elsewhere.
func sitePath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsAny(p, "\r\n") {
		return "/"
	}
	u, err := url.Parse(p)
	if err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return u.RequestURI()
}

// enterPreview answers PreviewPath: it checks the token, keeps it in a
// cookie and redirects to ?path=, so the token stays out of the address,
// the site's logs and its analytics.
func (g *Pannier) enterPreview(r *web.Request) *web.Response {
	q := r.URL.Query()
	_, claims, err := g.checkPreview(r, q.Get("token"))
	if err != nil {
		return web.Fail(err).WithHeader("Cache-Control", "no-store")
	}
	c := &http.Cookie{
		Name: previewCookie, Value: q.Get("token"), Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.IsSecure(),
		Expires: claims.ExpiresAt(), MaxAge: int(time.Until(claims.ExpiresAt()).Seconds()),
	}
	return web.Redirect(sitePath(q.Get("path"))).WithCookie(c).
		WithHeader("Cache-Control", "no-store").
		WithHeader("Referrer-Policy", "no-referrer")
}

// leavePreview answers PreviewPath + "/exit": it forgets the token and
// redirects to ?path=, the published page.
func (g *Pannier) leavePreview(r *web.Request) *web.Response {
	return web.Redirect(sitePath(r.URL.Query().Get("path"))).
		WithCookie(&http.Cookie{Name: previewCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.IsSecure()}).
		WithHeader("Cache-Control", "no-store")
}

// --- The page's record ---------------------------------------------------------

// pageKey carries a request's pageNotes.
type pageKey struct{}

// pageNotes are the records a request read one at a time, so the edit bar
// can tell which of them the page is about: the one at the page's address.
type pageNotes struct {
	mu      sync.Mutex
	records []pageRecord
	// marks says the page is a draft view framed by the admin's preview
	// column, so editable writes its data-pannier attributes.
	marks bool
}

type pageRecord struct {
	collection, id, url string
	draft               bool
	status              string
}

// notePage notes a record read one at a time in a request with the edit
// bar, and passes the read's result on.
func notePage(ctx context.Context, collection string, draft bool) func(store.Record, error) (store.Record, error) {
	return func(r store.Record, err error) (store.Record, error) {
		if err != nil || r == nil {
			return r, err
		}
		notes, _ := ctx.Value(pageKey{}).(*pageNotes)
		if notes == nil {
			return r, err
		}
		id, _ := r["id"].(string)
		u, _ := r[URLKey].(string)
		status, _ := r[store.StatusKey].(string)
		notes.mu.Lock()
		notes.records = append(notes.records, pageRecord{collection: collection, id: id, url: u, draft: draft, status: status})
		notes.mu.Unlock()
		return r, err
	}
}

// page returns the record whose address is path, or the token's record
// in a draft view (its unsaved slug may differ from the address).
func (n *pageNotes) page(path string, pv *preview.Claims) (pageRecord, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, rec := range n.records {
		if pv != nil && rec.collection == pv.Collection && rec.id == pv.Record {
			return rec, true
		}
	}
	want := strings.TrimSuffix(path, "/")
	for _, rec := range n.records {
		if rec.url == "" {
			continue
		}
		if u, err := url.Parse(rec.url); err == nil && strings.TrimSuffix(u.Path, "/") == want {
			return rec, true
		}
	}
	return pageRecord{}, false
}

// --- The edit bar --------------------------------------------------------------

// editBar is the web middleware that adds the edit bar to the routed pages
// a signed-in editor sees. A visitor's request passes through untouched:
// no bar, no script, no change of headers. Every response to an editor,
// or to a draft view, is private and never stored by a cache, so a page
// with the bar cannot reach a visitor.
type editBar struct{ g *Pannier }

func (m editBar) Handle(r *web.Request, next web.Next) *web.Response {
	g := m.g
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
		strings.HasPrefix(r.URL.Path, g.cfg.AdminPath+"/") || r.URL.Path == g.cfg.AdminPath ||
		strings.HasPrefix(r.URL.Path, PreviewPath) {
		return next(r)
	}
	token := r.CookieValue(previewCookie)
	var user *accounts.User
	if r.HasSession() {
		user, _ = viewerUser(r)
	}
	if user == nil && token == "" {
		return next(r)
	}
	var pv *preview.Claims
	if token != "" {
		if _, claims, err := g.checkPreview(r, token); err == nil {
			pv = &claims
		}
	}
	framed := r.Header.Get("Sec-Fetch-Dest") == "iframe"
	// Click-to-edit marks are for the admin's preview column only: a draft
	// view in its frame, which also gets the helper below.
	notes := &pageNotes{marks: framed && pv != nil && g.admin.Preview != nil}
	res := next(r.WithContext(context.WithValue(r.Context(), pageKey{}, notes)))
	if res == nil {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("Cache-Control", "private, no-store")
	res.Header.Add("Vary", "Cookie")
	if code := res.Status; code != 0 && code != http.StatusOK {
		return res
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || len(res.Body) == 0 {
		return res
	}
	// A page with a Content-Security-Policy nonce gets it on the helper and
	// the bar too, so a site with a strict policy still shows them.
	nonce := policyNonce(res.Header)
	// The admin's preview column frames the page: it has its own tools,
	// and the page needs the helper, which reloads it as the editor types.
	// Only a draft view gets it, so a visitor never does.
	if framed {
		if notes.marks {
			// ?v= names this Pannier's copy of the script, so a browser
			// never runs one it cached from an older release.
			attr := ""
			if nonce != "" {
				attr = ` nonce="` + template.HTMLEscapeString(nonce) + `"`
			}
			res.Body = injectBeforeBodyEnd(res.Body, []byte(`<script src="`+template.HTMLEscapeString(g.cfg.AdminPath)+`/preview/v1.js?v=`+preview.Hash+`" data-pannier-admin="/" data-pannier-mode="server" defer`+attr+`></script>`))
			res.Header.Del("Content-Length")
			res.Header.Del("ETag")
		}
		return res
	}
	if user == nil || !user.Active() || !g.editBar() {
		return res
	}
	rec, ok := notes.page(r.URL.Path, pv)
	if !ok {
		return res
	}
	bar, err := g.renderEditBar(r, user, rec, pv, nonce)
	if err != nil || bar == "" {
		return res
	}
	res.Body = injectBeforeBodyEnd(res.Body, []byte(bar))
	res.Header.Del("Content-Length")
	res.Header.Del("ETag")
	return res
}

// policyNonce returns the nonce a response's Content-Security-Policy
// allows ('nonce-…'), or "" without one.
func policyNonce(h http.Header) string {
	for _, policy := range h.Values("Content-Security-Policy") {
		for _, field := range strings.Fields(policy) {
			field = strings.TrimSuffix(field, ";")
			if v, ok := strings.CutPrefix(field, "'nonce-"); ok && strings.HasSuffix(v, "'") && len(v) > 1 {
				return strings.TrimSuffix(v, "'")
			}
		}
	}
	return ""
}

// injectBeforeBodyEnd puts bar before the page's last </body>, or at the
// end of a page without one.
func injectBeforeBodyEnd(page, bar []byte) []byte {
	i := bytes.LastIndex(bytes.ToLower(page), []byte("</body"))
	if i < 0 {
		return append(page, bar...)
	}
	out := make([]byte, 0, len(page)+len(bar))
	out = append(out, page[:i]...)
	out = append(out, bar...)
	return append(out, page[i:]...)
}

// editBarData is what the bar's template shows.
type editBarData struct {
	Lang, Label, Toggle string
	Status, StatusKind  string
	// Stage is the record's stage in its review workflow (ADR 0031), for
	// people who read its working copy; empty without one.
	Stage, StageLabel string
	Edit, EditURL     string
	Switch, SwitchURL string
	SwitchHint        string
	// Nonce is the page's Content-Security-Policy nonce, or "".
	Nonce string
}

// renderEditBar returns the bar for user on the page of rec, or "" when
// they may not even read its collection. nonce is the page's
// Content-Security-Policy nonce, or "".
func (g *Pannier) renderEditBar(r *web.Request, user *accounts.User, rec pageRecord, pv *preview.Claims, nonce string) (string, error) {
	c := g.Registry().Collection(rec.collection)
	if c == nil || rec.id == "" {
		return "", nil
	}
	p := user.Principal()
	// Every record, or this one for a role that reads its own only (ADR
	// 0043).
	if ok, err := g.store.Reaches(r, p, access.Read, c.Name, rec.id); err != nil || !ok {
		return "", err
	}
	text := func(key string, pairs ...any) string {
		return g.admin.UserText(r, user, i18n.M(key, pairs...))
	}
	data := editBarData{
		Nonce:   nonce,
		Lang:    g.admin.UserLanguage(r, user),
		Label:   text("server.editBar.label"),
		Toggle:  text("server.editBar.toggle"),
		Edit:    text("server.editBar.edit"),
		EditURL: g.cfg.AdminPath + "/collections/" + url.PathEscape(c.Name) + "/" + url.PathEscape(rec.id),
	}
	viewing := pv != nil && pv.Collection == rec.collection && pv.Record == rec.id
	status := rec.status
	if c.Drafts && status == "" && g.mayPreview(r, p, c, rec.id) == nil {
		// The page read the published copy: ask how the working copy
		// stands.
		if w, err := g.store.Get(r, p, c.Name, rec.id, store.ReadOptions{Draft: true, Fields: []string{"id"}}); err == nil {
			status, _ = w[store.StatusKey].(string)
		}
	}
	switch {
	case !c.Drafts:
		data.Status, data.StatusKind = text("server.editBar.live"), "published"
	case viewing:
		data.Status, data.StatusKind = text("server.editBar.viewingDraft"), "draft"
	case status == store.StatusDraft:
		data.Status, data.StatusKind = text("server.editBar.draft"), "draft"
	case status == store.StatusChanged:
		data.Status, data.StatusKind = text("server.editBar.changed"), "changed"
	default:
		data.Status, data.StatusKind = text("server.editBar.published"), "published"
	}
	if c.Drafts && g.mayPreview(r, p, c, rec.id) == nil {
		if stages, err := g.store.Stages(r, c.Name, []string{rec.id}); err == nil {
			if st, ok := stages[rec.id]; ok {
				data.Stage, data.StageLabel = st.Label, text("server.editBar.stage", "stage", st.Label)
			}
		}
	}
	// The page's path in the site's form: the kernel trimmed the slash.
	path := g.pagePath(r.URL.RequestURI())
	switch {
	case viewing:
		data.Switch = text("server.editBar.viewPublished")
		data.SwitchURL = PreviewPath + "/exit?path=" + url.QueryEscape(path)
	case c.Drafts && (status == store.StatusChanged || status == store.StatusDraft) && g.signer != nil:
		link, err := g.openPreview(r, p, c.Name, rec.id, g.requestLocale(r.Host, r.URL.Path))
		if err == nil {
			data.Switch = text("server.editBar.viewDraft")
			data.SwitchURL = PreviewPath + "?token=" + url.QueryEscape(link.Token) + "&path=" + url.QueryEscape(path)
			data.SwitchHint = text("server.editBar.viewDraftHint")
		}
	}
	var b strings.Builder
	if err := editBarTemplate.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// editBarTemplate is the bar: a custom element with a declarative shadow
// root, so the site's styles cannot reach it and its own cannot leak out,
// and it needs no script. Its colours are the admin's dark tokens
// (admin/src/app.css), so it reads as Pannier on any site.
var editBarTemplate = template.Must(template.New("bar").Parse(`<pannier-edit-bar lang="{{.Lang}}"><template shadowrootmode="open"><style{{with .Nonce}} nonce="{{.}}"{{end}}>
:host{all:initial;position:fixed;left:16px;bottom:16px;z-index:2147483647;font:500 13px/1.25 ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif;color:oklch(0.96 0 0)}
*{box-sizing:border-box}
nav{display:block}
details{display:block;position:relative;min-height:40px;padding-left:40px;padding-right:6px;background:oklch(0.23 0 0);border-radius:12px;box-shadow:0 0 0 1px oklch(1 0 0 / 0.08),0 1px 2px oklch(0 0 0 / 0.4),0 8px 24px oklch(0 0 0 / 0.35)}
details:not([open]){width:40px;padding:0}
summary{position:absolute;left:0;top:0;display:flex;align-items:center;justify-content:center;list-style:none;cursor:pointer;width:40px;height:40px;border-radius:12px}
summary::-webkit-details-marker{display:none}
summary:hover{background:oklch(0.275 0 0)}
.mark{width:22px;height:22px;display:block}
.row{display:flex;align-items:center;gap:4px;height:40px}
.status{display:inline-flex;align-items:center;gap:6px;padding:0 8px;color:oklch(0.78 0 0);white-space:nowrap}
.dot{width:8px;height:8px;border-radius:50%;background:oklch(0.75 0.13 155)}
.draft .dot{background:oklch(0.82 0.13 80)}
.changed .dot{background:oklch(0.82 0.13 80);box-shadow:0 0 0 2px oklch(0.23 0 0),0 0 0 3px oklch(0.82 0.13 80)}
a{display:inline-flex;align-items:center;height:28px;padding:0 10px;border-radius:8px;color:oklch(0.96 0 0);text-decoration:none;white-space:nowrap}
a:hover{background:oklch(0.33 0 0)}
a.primary{background:oklch(0.96 0 0);color:oklch(0.2 0 0)}
a.primary:hover{background:oklch(0.84 0 0)}
.sep{width:1px;height:20px;background:oklch(0.37 0 0)}
.stage{padding:0 8px;height:22px;border-radius:6px;background:oklch(0.3 0 0);color:oklch(0.9 0 0)}
.sr{position:absolute;width:1px;height:1px;margin:-1px;overflow:hidden;clip:rect(0 0 0 0);white-space:nowrap}
summary:focus-visible,a:focus-visible{outline:2px solid oklch(0.96 0 0);outline-offset:2px}
@media (forced-colors:active){details{border:1px solid CanvasText}.dot{forced-color-adjust:none}}
@media print{:host{display:none}}
</style><nav aria-label="{{.Label}}"><details open><summary><svg class="mark" viewBox="0 0 24 24" aria-hidden="true"><rect width="24" height="24" rx="6" fill="oklch(0.96 0 0)"/><rect x="6" y="6.5" width="12" height="2" rx="1" fill="oklch(0.2 0 0)"/><rect x="6" y="11" width="9" height="2" rx="1" fill="oklch(0.2 0 0)" opacity="0.8"/><rect x="6" y="15.5" width="6" height="2" rx="1" fill="oklch(0.2 0 0)" opacity="0.6"/></svg><span class="sr">{{.Toggle}}</span></summary><span class="row"><span class="status {{.StatusKind}}"><span class="dot" aria-hidden="true"></span>{{.Status}}</span>{{if .Stage}}<span class="status stage" title="{{.StageLabel}}"><span class="sr">{{.StageLabel}}</span><span aria-hidden="true">{{.Stage}}</span></span>{{end}}<span class="sep" aria-hidden="true"></span><a class="primary" href="{{.EditURL}}">{{.Edit}}</a>{{if .SwitchURL}}<a href="{{.SwitchURL}}" rel="nofollow"{{if .SwitchHint}} title="{{.SwitchHint}}"{{end}}>{{.Switch}}</a>{{end}}</span></details></nav></template></pannier-edit-bar>`))
