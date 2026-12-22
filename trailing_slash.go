package pannier

import (
	"context"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/view"
	"go.laravel.com/web"
)

// Trailing slashes (ADR 0033, note of 2026-12-20, section 1). A site has
// one form, with Site.TrailingSlash (/our-story/) or without (/our-story):
// every address Pannier writes for a page is in it (pagePath), and a page
// asked for in the other form answers with a 301 to it (siteForm).

// pagePath returns a page's path in the site's form: with Site.TrailingSlash
// it ends with a slash, otherwise it has none. Its query and fragment are
// kept after it. The root, a path that is not a page's (the admin, the
// API, the media files, Pannier's own routes) and a file, whose last
// segment has a dot (/feed.xml), are returned as they are.
func (g *Pannier) pagePath(p string) string {
	path, after := p, ""
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		path, after = p[:i], p[i:]
	}
	if !strings.HasPrefix(path, "/") || strings.TrimRight(path, "/") == "" || g.notAPage(path) {
		return p
	}
	bare := strings.TrimRight(path, "/")
	if isFile(bare) {
		return p
	}
	if g.cfg.Site.TrailingSlash {
		return bare + "/" + after
	}
	return bare + after
}

// pageAddress is pagePath for an address that may be absolute, such as
// https://example.com/rooms, which Laravel Go's route and url give. An
// address with no path after its host is kept.
func (g *Pannier) pageAddress(address string) string {
	i := strings.Index(address, "://")
	if i < 0 {
		return g.pagePath(address)
	}
	rest := address[i+3:]
	j := strings.IndexAny(rest, "/?#")
	if j < 0 || rest[j] != '/' {
		return address
	}
	return address[:i+3+j] + g.pagePath(rest[j:])
}

// PagePath returns a path of the site, such as "/articles", in the form the
// site has its pages in: "/articles/" with Site.TrailingSlash, "/articles"
// without. Use it for a link or a redirect written in Go or passed to a
// template by hand, so that it does not cost the visitor a 301:
//
//	web.Redirect(pannier.From(r).Site().PagePath("/book/rooms?guests=2"))
//
// A query and a fragment are kept after the path, and a full address keeps
// its scheme and host. The root, a file (/feed.xml), and the admin's, the
// API's, the media files' and Pannier's own paths are returned as they are.
// A record's _url, and the route and url view functions, are in the site's
// form already.
func (c *Content) PagePath(path string) string { return c.g.pageAddress(path) }

// isFile reports whether a path without a trailing slash is a file's: its
// last segment has a dot, as in /feed.xml. A slug cannot hold one.
func isFile(path string) bool {
	last := path[strings.LastIndexByte(path, '/')+1:]
	if d, err := url.PathUnescape(last); err == nil {
		last = d
	}
	return strings.Contains(last, ".")
}

// notAPage reports whether a path is one that is never a page of the site:
// the admin's, the API's, the media disk's, or one of Pannier's own routes
// (the draft view, form posts).
func (g *Pannier) notAPage(path string) bool {
	if g.notForRedirects(path) {
		return true
	}
	prefixes := []string{PreviewPath}
	if g.hasForms {
		prefixes = append(prefixes, g.formsCfg.Path)
	}
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// --- The other form, with a 301 -------------------------------------------------

// siteForm is the global middleware that sends a page asked for in the
// other form to the site's, with a 301: /our-story/ to /our-story, or the
// other way round with Site.TrailingSlash. It runs for GET and HEAD
// outside the admin, the API and the media files; it decides from the
// request before the application answers, and from the answer's status
// and Content-Type after, so it never reads, buffers or starts a body: a
// stream or a file is passed on untouched. Only an HTML page that
// answered 200 is redirected; a JSON route, a feed, a file, a redirect, a
// 304 (which says nothing of its type) or a 404 is left alone, and a 404
// goes on to the redirects as before.
type siteForm struct{ g *Pannier }

func (m siteForm) Handle(r *web.Request, next web.Next) *web.Response {
	location, ok := m.g.otherForm(r)
	if !ok {
		return next(r)
	}
	res := next(r)
	if !isHTMLPage(res) {
		return res
	}
	return web.Redirect(location).WithStatus(http.StatusMovedPermanently).
		WithHeader("Cache-Control", "public, max-age="+strconv.Itoa(int(permanentMaxAge.Seconds())))
}

// keepFlash is the web middleware that keeps the session's flash data for
// the page siteForm sends the visitor to. A page in the other form is
// rendered, which reads the flash data (a form's errors and old values
// after a post that redirected to it), and then replaced by the 301, so
// without it the page in the site's form would show none. It runs inside
// Laravel Go's StartSession, before the session is saved.
type keepFlash struct{ g *Pannier }

func (m keepFlash) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if r.HasSession() && isHTMLPage(res) {
		if _, redirected := m.g.otherForm(r); redirected {
			r.Session().Reflash()
		}
	}
	return res
}

// otherForm returns where a request in the other form than the site's
// goes: the same path in the site's form, with the query as it was sent.
// It reports false when the request is in the site's form already, or is
// not one siteForm looks at.
//
// Whether the request came with a trailing slash is read from
// r.RequestURI, which Laravel Go's kernel leaves as it was sent, while it
// trims the slash from r.URL (web.Kernel.trimTrailingSlashes).
func (g *Pannier) otherForm(r *web.Request) (string, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	routed := r.URL.EscapedPath()
	if routed == "/" || g.notAPage(r.URL.Path) || isFile(routed) {
		// The root, the admin, the API, the media files, Pannier's own
		// routes, and files, which have one form.
		return "", false
	}
	if strings.HasSuffix(routed, "/") {
		// The kernel kept the slash: a directory of static files, which
		// the file server answers with the slash, so changing it would loop.
		return "", false
	}
	sent, query, _ := strings.Cut(r.RequestURI, "?")
	if !strings.HasPrefix(sent, "/") {
		// The absolute form a proxy may send: http://host/path.
		u, err := url.ParseRequestURI(r.RequestURI)
		if err != nil {
			return "", false
		}
		sent, query = u.EscapedPath(), u.RawQuery
	}
	want := g.pagePath(routed)
	if sent == want || strings.TrimRight(sent, "/") != strings.TrimRight(routed, "/") {
		// In the site's form, or the kernel changed more than the slash.
		return "", false
	}
	if !onSite(sent) || !onSite(want) {
		// Never a Location a browser reads as another host.
		return "", false
	}
	if query != "" {
		if strings.Contains(query, "signature") && r.URL.Query().Has("signature") {
			// A signed link (urls.SignedRoute) is a private address, not
			// a page search engines see: it is left as it was sent.
			return "", false
		}
		want += "?" + query
	}
	return want, true
}

// onSite reports whether a path, as sent and decoded, is one browsers read
// as a path on this host: not //host or /\host, plain or percent-encoded,
// and with no tab or line break, which browsers drop.
func onSite(p string) bool {
	if !isLocalPath(p) {
		return false
	}
	d, err := url.PathUnescape(p)
	return err == nil && isLocalPath(d) && !strings.Contains(d, `\`)
}

func isLocalPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `/\`) &&
		!strings.ContainsAny(p, "\t\r\n")
}

// isHTMLPage reports whether an answer is a page: HTML that answered 200.
func isHTMLPage(res *web.Response) bool {
	if res == nil || (res.Status != 0 && res.Status != http.StatusOK) {
		return false
	}
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return err == nil && media == "text/html"
}

// --- Laravel Go's route and url --------------------------------------------------

// slashFuncs returns Pannier's route and url view functions, which replace
// Laravel Go's while Site.TrailingSlash is on, so that a template's
// {{route "rooms.show" .slug}} gives /rooms/orchard/ without a 301. They
// call Laravel Go's and give the address the site's form; Pannier's own
// routes (named pannier.…) are left as they are.
func (g *Pannier) slashFuncs(ctx context.Context) template.FuncMap {
	if !g.cfg.Site.TrailingSlash {
		return nil
	}
	builtin := view.Funcs(ctx)
	routeFunc, okRoute := builtin["route"].(func(string, ...any) (string, error))
	urlFunc, okURL := builtin["url"].(func(string) string)
	out := template.FuncMap{}
	if okRoute {
		out["route"] = func(name string, params ...any) (string, error) {
			address, err := routeFunc(name, params...)
			if err != nil || strings.HasPrefix(name, pannierRoutes) {
				return address, err
			}
			return g.pageAddress(address), nil
		}
	}
	if okURL {
		out["url"] = func(path string) string {
			if u, err := url.Parse(path); err != nil || u.Scheme != "" || u.Host != "" {
				// Another site's address, kept as Laravel Go keeps it.
				return urlFunc(path)
			}
			if !strings.HasPrefix(path, "/") && path != "" && !strings.HasPrefix(path, "#") && !strings.HasPrefix(path, "?") {
				path = "/" + path // url "rooms" is /rooms, as Laravel Go has it
			}
			return urlFunc(g.pagePath(path))
		}
	}
	return out
}

// pannierRoutes starts the name of every route Pannier adds.
const pannierRoutes = "pannier."
