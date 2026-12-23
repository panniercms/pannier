package pannier

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/api"
	internalredirects "github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/internal/store"
)

// Serving redirects (ADR 0033, phase 3). The rules live in memory: loaded
// on first use, reloaded after a write to the collection, and, with more
// than one server, after another server's write, which a token in the
// cache store announces and each server checks at most once a second. A
// site the application renders answers with them where it would answer
// 404 (live content wins), or before routing for an exact rule with
// force; a front end elsewhere asks the API.

const (
	// redirectsTokenKey is the cache key of the token that changes with
	// every write to the redirects, and redirectsCheck how often a server
	// looks at it.
	redirectsTokenKey = "pannier:redirects:token"
	redirectsCheck    = time.Second
	redirectsTokenTTL = 30 * 24 * time.Hour
	// permanentMaxAge is how long browsers may keep a permanent redirect:
	// a day, so a mistake does not stay for ever.
	permanentMaxAge = 24 * time.Hour
)

// redirectState holds the loaded rules.
type redirectState struct {
	mu    sync.Mutex
	table *internalredirects.Table
	// stale is set by a write in this process; token is the cache store's
	// token when the table was loaded, checked is when it was last looked
	// at.
	stale   atomic.Bool
	token   string
	checked time.Time
}

// redirectsChanged marks the rules for reloading, here and, through the
// cache store, on every other server.
func (g *Pannier) redirectsChanged(ctx context.Context) {
	g.redirectRules.stale.Store(true)
	defer func() { _ = recover() }() // a plain context has no cache store
	if err := cache.Put(ctx, redirectsTokenKey, newToken(), redirectsTokenTTL); err != nil {
		slog.WarnContext(ctx, "pannier: could not tell other servers that the redirects changed", "error", err)
	}
}

func newToken() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// cacheToken reads the cache store's token, or "" without one.
func cacheToken(ctx context.Context) (token string) {
	defer func() {
		if recover() != nil {
			token = ""
		}
	}()
	token, _, _ = cache.Get[string](ctx, redirectsTokenKey)
	return token
}

// redirectTable returns the rules, loading them when they changed.
func (g *Pannier) redirectTable(ctx context.Context) (*internalredirects.Table, error) {
	s := &g.redirectRules
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.table != nil && !s.stale.Load() {
		if time.Since(s.checked) < redirectsCheck {
			return s.table, nil
		}
		s.checked = time.Now()
		if cacheToken(ctx) == s.token {
			return s.table, nil
		}
	}
	token := cacheToken(ctx)
	s.stale.Store(false)
	rules, err := g.loadRedirects(ctx)
	if err != nil {
		s.stale.Store(true)
		return nil, err
	}
	s.table, s.token, s.checked = internalredirects.NewTable(rules), token, time.Now()
	return s.table, nil
}

// loadRedirects reads every rule. In a site without locales a rule's
// Language is ignored.
func (g *Pannier) loadRedirects(ctx context.Context) ([]internalredirects.Rule, error) {
	var rows []struct {
		ID     string  `db:"id"`
		From   *string `db:"from"`
		Match  *string `db:"match"`
		To     *string `db:"to"`
		Ref    *string `db:"to_record"`
		Status *string `db:"status"`
		Force  *bool   `db:"force"`
		Locale *string `db:"locale"`
	}
	err := db.Table(g.redirectsName).
		Select("id", internalredirects.FieldFrom, internalredirects.FieldMatch, internalredirects.FieldTo, internalredirects.FieldToRecord, internalredirects.FieldStatus, internalredirects.FieldForce, internalredirects.FieldLocale).
		OrderBy("id").
		GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	rules := make([]internalredirects.Rule, 0, len(rows))
	for _, r := range rows {
		values := map[string]any{
			internalredirects.FieldFrom: deref(r.From), internalredirects.FieldMatch: deref(r.Match), internalredirects.FieldTo: deref(r.To),
			internalredirects.FieldToRecord: deref(r.Ref), internalredirects.FieldStatus: deref(r.Status), internalredirects.FieldForce: deref(r.Force),
			internalredirects.FieldLocale: deref(r.Locale),
		}
		if rule, ok := g.ruleFrom(r.ID, values); ok {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

// ruleFrom is internalredirects.RuleFrom, without the rule's locale in a site
// without locales.
func (g *Pannier) ruleFrom(id string, values map[string]any) (internalredirects.Rule, bool) {
	rule, ok := internalredirects.RuleFrom(id, values)
	if !g.redirectsByLocale() {
		rule.Locale = ""
	}
	return rule, ok
}

// redirectsByLocale reports whether a redirect's Language counts: the site
// has locales.
func (g *Pannier) redirectsByLocale() bool { return len(g.Registry().LocaleCodes()) > 0 }

// redirectsTable builds a table from rules.
func redirectsTable(rules []internalredirects.Rule) *internalredirects.Table {
	return internalredirects.NewTable(rules)
}

// --- Where a request is --------------------------------------------------------

// localeBase is where a locale's site lives: its host, and the path its
// pages are under ("" for the root of the host).
type localeBase struct {
	code   string
	scheme string
	host   string
	prefix string
}

// localeBases lists each locale's site, the default locale's first; one
// entry with no code in a site without locales. It is empty without a
// site address.
func (g *Pannier) localeBases() []localeBase {
	codes := g.Registry().LocaleCodes()
	if len(codes) == 0 {
		codes = []string{""}
	}
	var out []localeBase
	for _, code := range codes {
		u, err := url.Parse(g.localeBase(code))
		if err != nil || u.Host == "" {
			continue
		}
		out = append(out, localeBase{code: code, scheme: u.Scheme, host: u.Host, prefix: strings.TrimRight(u.EscapedPath(), "/")})
	}
	return out
}

// requestLocale returns the locale whose site a request is on: the one
// whose host and path prefix fit it best. A host that is none of the
// locales' (a local address, a proxy) counts as the site's own host. It
// is "" in a site without locales. Redirects with a Language apply to the
// requests it says are in that language.
func (g *Pannier) requestLocale(host, path string) string {
	bases := g.localeBases()
	if len(bases) == 0 {
		return g.defaultLocale()
	}
	if !slices.ContainsFunc(bases, func(b localeBase) bool { return strings.EqualFold(b.host, host) }) {
		host = bases[0].host
	}
	if code, ok := localeOnHost(bases, host, path); ok {
		return code
	}
	return g.defaultLocale()
}

// localeOnHost returns the locale of bases on host whose path prefix fits
// path best, or false when none does.
func localeOnHost(bases []localeBase, host, path string) (string, bool) {
	best, length := "", -1
	for _, b := range bases {
		if !strings.EqualFold(b.host, host) {
			continue
		}
		if b.prefix == "" || path == b.prefix || strings.HasPrefix(path, b.prefix+"/") {
			if len(b.prefix) > length {
				best, length = b.code, len(b.prefix)
			}
		}
	}
	return best, length >= 0
}

// pathLocales returns the locales a path may be in, one per host of the
// site that has a locale for it: one locale on a site whose locales are
// under paths of one host, several when they have hosts of their own. It
// is [""] in a site without locales, and the default locale alone without
// a site address.
func (g *Pannier) pathLocales(path string) []string {
	bases := g.localeBases()
	if len(bases) == 0 {
		return []string{g.defaultLocale()}
	}
	var out []string
	for _, b := range bases {
		if code, ok := localeOnHost(bases, b.host, path); ok && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}

// localeHost returns the host of a locale's site, or "" (which
// requestLocale reads as the site's own host).
func (g *Pannier) localeHost(locale string) string {
	for _, b := range g.localeBases() {
		if b.code == locale {
			return b.host
		}
	}
	return ""
}

// redirectHop is where a redirect's target leads from a page in locale:
// the target as a path on the site, and the locale of that address (on
// locale's host for a path, on its own for an address). It reports false
// for an address elsewhere.
func (g *Pannier) redirectHop(to, locale string) (string, string, bool) {
	path, ok := g.sitePath(to)
	if !ok {
		return "", "", false
	}
	host := g.localeHost(locale)
	if !strings.HasPrefix(to, "/") {
		if u, err := url.Parse(to); err == nil {
			host = u.Host
		}
	}
	bare, _, _ := strings.Cut(path, "?")
	return path, g.requestLocale(host, bare), true
}

// origin returns the scheme and host of a locale's site, or "".
func (g *Pannier) origin(locale string) string {
	for _, b := range g.localeBases() {
		if b.code == locale || b.code == "" {
			return b.scheme + "://" + b.host
		}
	}
	return ""
}

// --- Answering --------------------------------------------------------------

// redirectAnswer is what a request gets: a status, and where to go unless
// the status is 410.
type redirectAnswer struct {
	Status   int
	Location string
	Force    bool
}

// answerRedirect looks a request's path up, in locale, or in the locale
// whose site the host and path are on when locale is "": the exact rules
// with force alone when forced, every rule otherwise. A rule whose page is
// not published, or a chain of rules, are worked out here: a chain of
// exact rules is followed for up to five hops, so a visitor gets one
// redirect. It returns nil when no rule applies.
func (g *Pannier) answerRedirect(ctx context.Context, host, path, rawQuery, locale string, forced bool) (*redirectAnswer, error) {
	t, err := g.redirectTable(ctx)
	if err != nil || t.Len() == 0 {
		return nil, err
	}
	if locale == "" {
		locale = g.requestLocale(host, internalredirects.CanonicalPath(path))
	}
	var hit internalredirects.Hit
	if forced {
		r := t.Exact(path, rawQuery, locale)
		if r == nil || !r.Force {
			return nil, nil
		}
		hit = internalredirects.Hit{Rule: r, Target: r.To}
	} else {
		var ok bool
		if hit, ok = t.Match(path, rawQuery, locale); !ok {
			return nil, nil
		}
	}
	rule := hit.Rule
	answer := &redirectAnswer{Status: rule.Status, Force: rule.Force}
	if rule.Status == internalredirects.Gone {
		return answer, nil
	}
	target := hit.Target
	if rule.Ref != "" {
		address, err := g.refURL(ctx, rule.Ref, locale)
		if err != nil || address == "" {
			// Not published (or gone): the page stays a 404 until it is back.
			return nil, err
		}
		// The page's address with a prefix rule's kept rest, in the
		// site's form.
		target = g.pageAddress(joinRest(address, hit.Rest))
	}
	// Follow a chain of exact rules, so the answer is the last address.
	seen := map[*internalredirects.Rule]bool{rule: true}
	at := locale
	for range redirectServeHops {
		onSite, next, ok := g.redirectHop(target, at)
		if !ok {
			break
		}
		p, q, _ := strings.Cut(onSite, "?")
		decoded, err := url.PathUnescape(p)
		if err != nil {
			break
		}
		following := t.Exact(decoded, q, next)
		if following == nil || seen[following] || following.Status == internalredirects.Gone {
			break
		}
		seen[following] = true
		at = next
		if following.Ref != "" {
			address, err := g.refURL(ctx, following.Ref, at)
			if err != nil || address == "" {
				break
			}
			target = address
			break
		}
		target = following.To
	}
	if strings.HasPrefix(target, "/") {
		// A path on the site is in the site's form (Site.TrailingSlash),
		// so the visitor gets one hop, not two. An address is kept as
		// written; a page's (to_record) is its _url, in the form already.
		target = g.pagePath(target)
	}
	if rawQuery != "" && !strings.Contains(rule.From, "?") && !strings.Contains(target, "?") {
		target += "?" + rawQuery
	}
	// Never another host by way of a path: a page's address with the
	// rest of a prefix rule's path is checked here too.
	answer.Location = internalredirects.OnSite(target)
	return answer, nil
}

// joinRest adds what a prefix rule keeps of the path to a page's address.
func joinRest(address, rest string) string {
	if rest == "" {
		return address
	}
	return strings.TrimRight(address, "/") + rest
}

// refURL returns the address of a rule's page, "collection:id", in locale,
// as the site reads it: "" when it is not published or no longer exists.
func (g *Pannier) refURL(ctx context.Context, ref, locale string) (string, error) {
	collection, id, ok := internalredirects.ParseRef(ref)
	rt := g.routes[collection]
	if !ok || rt == nil {
		return "", nil
	}
	opts := store.ReadOptions{Fields: []string{URLKey}}
	if rt.collection.IsLocalized() {
		opts.Locale = locale
	}
	rec, err := g.store.Get(ctx, siteReader, collection, id, opts)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	address, _ := rec[URLKey].(string)
	return address, nil
}

// --- The monolith ---------------------------------------------------------------

// serveRedirects is the global middleware that answers a site's pages with
// redirects: an exact rule with force before routing, any other rule when
// the page is a 404. The admin, the API and the media files are left
// alone.
type serveRedirects struct{ g *Pannier }

func (m serveRedirects) Handle(r *web.Request, next web.Next) *web.Response {
	g := m.g
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || g.notForRedirects(r.URL.Path) {
		return next(r)
	}
	if res := g.redirectResponse(r, true, nil); res != nil {
		return res
	}
	res := next(r)
	if res.Status != http.StatusNotFound {
		return res
	}
	if answered := g.redirectResponse(r, false, res); answered != nil {
		return answered
	}
	// No rule: a missing page, counted for the log (missing_pages.go).
	g.noteMissing(r)
	return res
}

// notForRedirects reports whether a path is Pannier's or the media disk's,
// which redirects never touch.
func (g *Pannier) notForRedirects(path string) bool {
	for _, prefix := range []string{g.cfg.AdminPath, "/api", "/storage"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// redirectResponse answers a request with a redirect, or returns nil. A
// 410 keeps notFound, the application's own 404 page, with the status
// changed.
func (g *Pannier) redirectResponse(r *web.Request, forced bool, notFound *web.Response) *web.Response {
	answer, err := g.answerRedirect(r, r.Host, r.URL.Path, r.URL.RawQuery, "", forced)
	if err != nil {
		// A redirect is a courtesy: the page the application gave stays.
		slog.ErrorContext(r, "pannier: could not look the redirects up", "path", r.URL.Path, "error", err)
		return nil
	}
	if answer == nil {
		return nil
	}
	if answer.Status == internalredirects.Gone {
		if notFound == nil {
			return web.Abort(http.StatusGone)
		}
		notFound.Status = http.StatusGone
		return notFound
	}
	res := web.Redirect(answer.Location).WithStatus(answer.Status)
	if answer.Status == http.StatusMovedPermanently || answer.Status == http.StatusPermanentRedirect {
		res.Header.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(permanentMaxAge.Seconds())))
	} else {
		res.Header.Set("Cache-Control", "no-cache")
	}
	return res
}

// --- The API --------------------------------------------------------------------

// redirectsAPI answers GET /api/v1/seo/redirect and /seo/redirects
// (api.Redirects).
type redirectsAPI struct{ g *Pannier }

// allowed checks that p may read the redirects collection.
func (a redirectsAPI) allowed(r *web.Request, p access.Principal) *web.Response {
	if d := a.g.store.Can(r, p, access.Read, a.g.redirectsName); !d.Allowed {
		return api.Fail(&store.DeniedError{Decision: d})
	}
	return nil
}

func (a redirectsAPI) Redirect(r *web.Request, p access.Principal, path, locale string) *web.Response {
	g := a.g
	if res := a.allowed(r, p); res != nil {
		return res
	}
	if locale != "" {
		if _, ok := g.Registry().Locale(locale); !ok {
			return web.Invalid("locale", "Give one of the site's locales: "+strings.Join(g.Registry().LocaleCodes(), ", ")+".")
		}
	}
	normal, ok := internalredirects.NormalizePath(path)
	if !ok {
		return web.Invalid("path", "Give a path that starts with /, such as /blog/old-post.")
	}
	bare, query, _ := strings.Cut(normal, "?")
	decoded, _ := url.PathUnescape(bare)
	// The path is on the locale's site; without one, on the site the
	// path's prefix names, and the rules for that locale apply.
	host := g.localeHost(locale)
	answer, err := g.answerRedirect(r, host, decoded, query, locale, false)
	if err != nil {
		return api.Fail(err)
	}
	if answer == nil {
		return web.JSON(map[string]string{"message": "No redirect for this path."}).WithStatus(http.StatusNotFound)
	}
	out := map[string]any{"to": nil, "status": answer.Status, "force": answer.Force}
	if answer.Status != internalredirects.Gone {
		out["to"] = g.absoluteFor(answer.Location, cmpOr(locale, g.requestLocale(host, decoded)))
	}
	return web.JSON(out)
}

// absoluteFor returns a target as an absolute address on the site of
// locale, keeping one that is absolute already.
func (g *Pannier) absoluteFor(target, locale string) string {
	if !strings.HasPrefix(target, "/") {
		return target
	}
	if origin := g.origin(locale); origin != "" {
		return origin + target
	}
	return target
}

// redirectRule is a rule as GET /seo/redirects lists it.
type redirectRule struct {
	From     string  `json:"from"`
	Match    string  `json:"match"`
	To       *string `json:"to"`
	ToRecord *string `json:"to_record"`
	Status   int     `json:"status"`
	Force    bool    `json:"force"`
	Locale   *string `json:"locale"`
}

func (a redirectsAPI) Redirects(r *web.Request, p access.Principal) *web.Response {
	g := a.g
	if res := a.allowed(r, p); res != nil {
		return res
	}
	rules, err := g.loadRedirects(r)
	if err != nil {
		return api.Fail(err)
	}
	slices.SortStableFunc(rules, func(x, y internalredirects.Rule) int {
		return cmp.Or(strings.Compare(x.From, y.From), strings.Compare(x.Locale, y.Locale))
	})
	resolved, err := g.resolveRefs(r, rules)
	if err != nil {
		return api.Fail(err)
	}
	out := make([]redirectRule, 0, len(rules))
	for _, rule := range rules {
		item := redirectRule{From: rule.From, Match: rule.Match, Status: rule.Status, Force: rule.Force}
		if rule.Locale != "" {
			locale := rule.Locale
			item.Locale = &locale
		}
		switch {
		case rule.Status == internalredirects.Gone:
		case rule.Ref != "":
			ref := rule.Ref
			item.ToRecord = &ref
			if address := resolved[rule.ID]; address != "" {
				item.To = &address
			}
		default:
			to := rule.To
			if rule.Match != internalredirects.Regex {
				to = g.absoluteFor(to, g.ruleLocale(rule))
			}
			item.To = &to
		}
		out = append(out, item)
	}
	body, err := json.Marshal(map[string]any{"data": out})
	if err != nil {
		return api.Fail(err)
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	if res := g.notModified(r, false, etag); res != nil {
		return res
	}
	return g.withCacheHeaders(web.Text(string(body)).WithHeader("Content-Type", "application/json"), false, etag)
}

// ruleLocale returns the locale of a rule's Language, or for a rule for
// every language the locale whose site its From is on, judged by its path
// on the site's own host.
func (g *Pannier) ruleLocale(rule internalredirects.Rule) string {
	if rule.Locale != "" {
		return rule.Locale
	}
	if rule.Match == internalredirects.Regex {
		return g.defaultLocale()
	}
	bases := g.localeBases()
	if len(bases) == 0 {
		return g.defaultLocale()
	}
	path, _, _ := strings.Cut(rule.From, "?")
	return g.requestLocale(bases[0].host, path)
}

// resolveRefs returns the address of each rule's page, by rule ID, reading
// the pages of a collection and locale a hundred at a time. A page that
// is not published has none.
func (g *Pannier) resolveRefs(ctx context.Context, rules []internalredirects.Rule) (map[string]string, error) {
	type key struct{ collection, locale string }
	wanted := map[key]map[string][]string{} // record ID → rule IDs
	for _, rule := range rules {
		collection, id, ok := internalredirects.ParseRef(rule.Ref)
		rt := g.routes[collection]
		if rule.Ref == "" || rule.Status == internalredirects.Gone || !ok || rt == nil {
			continue
		}
		k := key{collection: collection}
		if rt.collection.IsLocalized() {
			k.locale = g.ruleLocale(rule)
		}
		if wanted[k] == nil {
			wanted[k] = map[string][]string{}
		}
		wanted[k][id] = append(wanted[k][id], rule.ID)
	}
	out := map[string]string{}
	for k, byRecord := range wanted {
		ids := slices.Sorted(maps.Keys(byRecord))
		for chunk := range slices.Chunk(ids, 100) {
			page, err := g.store.List(ctx, siteReader, k.collection, store.ListOptions{
				Limit: len(chunk), Locale: k.locale, Fields: []string{URLKey},
				Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}},
			})
			if err != nil {
				return nil, err
			}
			for _, rec := range page.Items {
				address, _ := rec[URLKey].(string)
				for _, ruleID := range byRecord[rec["id"].(string)] {
					out[ruleID] = address
				}
			}
		}
	}
	return out, nil
}
