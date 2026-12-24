package pannier

import (
	"bytes"
	"context"
	"net/http"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// No cookie for a visitor who needs none (ADR 0058, section 1). Laravel
// Go's web group starts a session for everyone and sends its cookie and
// XSRF-TOKEN with every page. A visitor who only reads needs neither, so a
// page of the site goes without them unless something on it uses the
// session. Three parts do it, for a GET or HEAD from a browser that sent no
// session cookie:
//
//   - noIdleCookies, outermost, drops the two cookies;
//   - idleSession, right inside StartSession, decides, once the page is
//     rendered and before the session is saved;
//   - quietStore, StartSession's store, does not save such a session: with
//     no cookie to find it again, each page view would leave another.

// xsrfCookie is the cookie Laravel Go gives scripts the session's token in.
const xsrfCookie = "XSRF-TOKEN"

// visitorKey is the context key of a request's *visitor.
type visitorKey struct{}

// visitor is a request for a page by a browser that sent no session cookie.
type visitor struct {
	// idle is set when nothing uses the session the request started.
	idle bool
}

// isIdle reports whether ctx is a visitor's whose session nothing uses.
func isIdle(ctx context.Context) bool {
	v, _ := ctx.Value(visitorKey{}).(*visitor)
	return v != nil && v.idle
}

// visitorCookies sets the three up in the application's web group.
func (g *Pannier) visitorCookies(m *laravel.Middleware) {
	for i, mw := range m.Web {
		start, ok := mw.(middleware.StartSession)
		if !ok {
			continue
		}
		if start.Store != nil {
			start.Store = quietStore{start.Store}
			m.Web[i] = start
		}
		m.Web = slices.Insert(m.Web, i+1, web.Middleware(idleSession{}))
		m.Web.Prepend(noIdleCookies{g})
		return
	}
}

type noIdleCookies struct{ g *Pannier }

func (m noIdleCookies) Handle(r *web.Request, next web.Next) *web.Response {
	name := config.From(r).Session.Cookie
	sent := func(c *http.Cookie) bool { return c.Name == name }
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || m.g.notAPage(r.URL.Path) || slices.ContainsFunc(r.Cookies(), sent) {
		return next(r)
	}
	v := &visitor{}
	res := next(r.WithContext(context.WithValue(r.Context(), visitorKey{}, v)))
	if res == nil || !v.idle {
		return res
	}
	// Response.Cookies may be changed in place, and one without a name is
	// not sent.
	for i, c := range res.Cookies() {
		if c.Name == name || c.Name == xsrfCookie {
			res.Cookies()[i] = &http.Cookie{}
		}
	}
	return res
}

type idleSession struct{}

func (idleSession) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if v, _ := r.Context().Value(visitorKey{}).(*visitor); v != nil && r.HasSession() {
		v.idle = !usesSession(r.Session(), res)
	}
	return res
}

// usesSession reports whether a new session is worth keeping: it holds
// something, such as a sign-in, a message for the next page or a value of
// the application's, or the page has its token, as one with a form does. A
// page streamed as HTML may have it too: nobody can tell before it is sent.
func usesSession(s *session.Session, res *web.Response) bool {
	if len(s.All()) > 0 || len(s.Destroyed()) > 0 || s.OthersDestroyed() != "" {
		return true
	}
	if res == nil {
		return false
	}
	if len(res.Body) == 0 {
		return isHTMLPage(res) && res.Header.Get("X-Accel-Buffering") != ""
	}
	return bytes.Contains(res.Body, []byte(s.Token()))
}

// quietStore is a session store that does not save an idle visitor's.
type quietStore struct{ session.Store }

func (q quietStore) Write(ctx context.Context, id string, payload []byte, write session.Write) error {
	if isIdle(ctx) {
		return nil
	}
	return q.Store.Write(ctx, id, payload, write)
}

// DestroyOthers and CollectGarbage pass on what the store may offer besides;
// without it they do nothing, as Laravel Go does.
func (q quietStore) DestroyOthers(ctx context.Context, userID, except string) error {
	if s, ok := q.Store.(session.UserSessions); ok {
		return s.DestroyOthers(ctx, userID, except)
	}
	return nil
}

func (q quietStore) CollectGarbage(ctx context.Context) error {
	if s, ok := q.Store.(session.GarbageCollector); ok {
		return s.CollectGarbage(ctx)
	}
	return nil
}
