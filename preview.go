package pannier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Preview configures live preview (ADR 0032): where the admin's preview
// column opens each collection's records on the site, and the widths it
// offers.
//
//	Preview: pannier.Preview{
//		URLs: map[string]string{
//			"articles": site + "/pannier/preview?token={token}&path=/blog/{slug}",
//		},
//	}
//
// A collection without a template has no preview. An application that
// renders its own routed pages (Site.Routes, with no Site.URL of another
// host) needs no configuration: its routed collections preview at
// /pannier/preview?token={token}&path={path}, a route Pannier serves. See
// docs/preview.md.
type Preview struct {
	// URL is the template of every routed collection (Site.Routes) that
	// URLs does not name. It usually holds {path}, the record's address on
	// the site.
	URL string
	// URLs gives a template per collection, by collection name.
	//
	// A template is an absolute http or https URL, or a path such as
	// "/pannier/preview?…" on the site (Site.URL, else APP_URL), with
	// placeholders: {token} (required), {id}, {collection}, {locale},
	// {path} for a routed collection, and the name of any top-level text,
	// slug, select, integer or date field. Values come from the record as
	// last saved, escaped for where they stand in the URL. Startup refuses
	// a placeholder that names no such field.
	URLs map[string]string
	// Breakpoints are the widths the preview column offers. They default
	// to DefaultBreakpoints.
	Breakpoints []Breakpoint
	// EditBar shows signed-in editors a bar on each routed page the
	// application renders, with Edit, the record's status and a switch to
	// the draft. It defaults to true; set it to new(false) to leave it out.
	EditBar *bool
}

// Breakpoint is a width the preview column offers.
type Breakpoint struct {
	// Name is a short key, such as "mobile". The admin translates mobile,
	// tablet and desktop, and shows any other name as written.
	Name string `json:"name"`
	// Width and Height are in CSS pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
}

// DefaultBreakpoints are the preview column's widths when the application
// sets none.
var DefaultBreakpoints = []Breakpoint{
	{Name: "mobile", Width: 390, Height: 844},
	{Name: "tablet", Width: 820, Height: 1180},
	{Name: "desktop", Width: 1440, Height: 900},
}

// PreviewPath is the route Pannier serves on an application's own site to
// enter the draft view: it checks the token, keeps it in a cookie and
// redirects to ?path= without the token in the address.
const PreviewPath = "/" + brand.Slug + "/preview"

// previewCookie holds a preview token on the site Pannier renders.
const previewCookie = brand.Slug + "_preview"

// previewTemplate is a checked preview URL template.
type previewTemplate struct {
	raw string
	// parts alternate literal text and placeholders; a part is a
	// placeholder when names has it. query marks the parts after the "?".
	parts []string
	names map[string]bool
	query []bool
}

// previewFixed are the placeholders every template may use.
var previewFixed = []string{"token", "id", "collection", "locale"}

// checkPreview checks the preview templates against the collections and
// routes, and returns them by collection. own says the application renders
// the routed pages itself, so they get the default template.
func checkPreview(reg *schema.Registry, p Preview, routes map[string]*route, own bool) (map[string]*previewTemplate, error) {
	for i, b := range p.Breakpoints {
		if b.Name == "" || b.Width < 200 || b.Width > 4000 || b.Height < 0 || b.Height > 4000 {
			return nil, fmt.Errorf("pannier: Preview.Breakpoints[%d] needs a name, a width from 200 to 4000 and a height up to 4000", i)
		}
	}
	shared := p.URL
	if shared == "" && len(p.URLs) == 0 && own {
		shared = PreviewPath + "?token={token}&path={path}"
	}
	out := map[string]*previewTemplate{}
	for _, name := range slices.Sorted(maps.Keys(p.URLs)) {
		c := reg.Collection(name)
		if c == nil {
			return nil, fmt.Errorf("pannier: Preview.URLs names %q, which is not a collection", name)
		}
		if c.IsData() {
			return nil, fmt.Errorf("pannier: Preview.URLs names %q, a data collection (ADR 0050), which has no live preview", name)
		}
		t, err := parsePreviewTemplate(c, p.URLs[name], routes[name] != nil)
		if err != nil {
			return nil, fmt.Errorf("pannier: Preview.URLs[%q]: %w", name, err)
		}
		out[name] = t
	}
	if shared != "" {
		for _, name := range slices.Sorted(maps.Keys(routes)) {
			if out[name] != nil || reg.Collection(name).IsData() {
				// A data collection has no live preview (ADR 0050).
				continue
			}
			t, err := parsePreviewTemplate(reg.Collection(name), shared, true)
			if err != nil {
				return nil, fmt.Errorf("pannier: Preview.URL, for %s: %w", name, err)
			}
			out[name] = t
		}
	}
	return out, nil
}

func parsePreviewTemplate(c *schema.Collection, raw string, routed bool) (*previewTemplate, error) {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		u, err := url.Parse(placeholder.ReplaceAllString(raw, "x"))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("give an absolute http or https URL, or a path on the site starting with /")
		}
	}
	t := &previewTemplate{raw: raw, names: map[string]bool{}}
	inQuery := false
	last := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(raw, -1) {
		lit := raw[last:m[0]]
		t.parts = append(t.parts, lit)
		t.query = append(t.query, inQuery)
		inQuery = inQuery || strings.Contains(lit, "?")
		name := raw[m[2]:m[3]]
		if err := previewPlaceholder(c, name, routed); err != nil {
			return nil, err
		}
		t.names[name] = true
		t.parts = append(t.parts, name)
		t.query = append(t.query, inQuery)
		last = m[1]
	}
	t.parts = append(t.parts, raw[last:])
	t.query = append(t.query, inQuery)
	if !t.names["token"] {
		return nil, errors.New("the template has no {token}")
	}
	return t, nil
}

func previewPlaceholder(c *schema.Collection, name string, routed bool) error {
	if slices.Contains(previewFixed, name) {
		return nil
	}
	if name == "path" {
		if !routed {
			return errors.New("{path} needs the collection in Site.Routes")
		}
		return nil
	}
	f := c.Field(name)
	if f == nil {
		return fmt.Errorf("{%s} is not a field of %s; use {token}, {id}, {collection}, {locale}, {path} or a text, slug, select, integer or date field", name, c.Name)
	}
	switch f.Kind {
	case schema.KindText, schema.KindSlug, schema.KindSelect, schema.KindInteger, schema.KindDate:
		return nil
	}
	return fmt.Errorf("{%s} is a %s field; a placeholder may name a text, slug, select, integer or date field", name, f.Kind)
}

// expand fills the template in. values holds every placeholder's value.
func (t *previewTemplate) expand(values map[string]string) string {
	var b strings.Builder
	for i, part := range t.parts {
		if i%2 == 0 {
			b.WriteString(part)
			continue
		}
		v := values[part]
		switch {
		case t.query[i]:
			v = url.QueryEscape(v)
		case part == "path":
			v = escapePath(v)
		default:
			v = url.PathEscape(v)
		}
		b.WriteString(v)
	}
	return b.String()
}

// escapePath escapes each segment of a path, keeping its slashes.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// absolute returns the template's URL on the site when it is a path.
func (g *Pannier) absolutePreview(u string) string {
	if strings.HasPrefix(u, "/") {
		return g.siteURL + u
	}
	return u
}

// previewOrigins returns the origins (scheme and host) of every preview
// template that names a host: where the admin may frame previews and
// accept messages from, besides its own origin.
func (g *Pannier) previewOrigins() []string {
	var out []string
	for _, t := range g.previews {
		if strings.HasPrefix(t.raw, "/") {
			continue // On the admin's own origin: 'self'.
		}
		u, err := url.Parse(placeholder.ReplaceAllString(t.raw, "x"))
		if err != nil || u.Host == "" {
			continue
		}
		o := u.Scheme + "://" + u.Host
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	slices.Sort(out)
	return out
}

// breakpoints returns the preview column's widths.
func (g *Pannier) breakpoints() []Breakpoint {
	if len(g.cfg.Preview.Breakpoints) > 0 {
		return g.cfg.Preview.Breakpoints
	}
	return DefaultBreakpoints
}

// editBar reports whether routed pages get the edit bar.
func (g *Pannier) editBar() bool {
	return len(g.routes) > 0 && (g.cfg.Preview.EditBar == nil || *g.cfg.Preview.EditBar)
}

// PreviewLink is an opened preview: a token for one record and the URL that
// shows it on the site.
type PreviewLink struct {
	Token   string    `json:"token"`
	URL     string    `json:"url"`
	Origin  string    `json:"origin"`
	Expires time.Time `json:"expires"`
	claims  preview.Claims
}

// openPreview issues a preview token for one record (ADR 0032) to p, a
// signed-in user who may read its working copy, and returns it with the URL
// that shows it on the site. locale is the locale the editor writes in,
// "" for the default. The record must be saved: a preview reads its working
// copy, with unsaved values the admin sends laid over it.
func (g *Pannier) openPreview(ctx context.Context, p access.Principal, collection, id, locale string) (PreviewLink, error) {
	c := g.Registry().Collection(collection)
	if c == nil {
		return PreviewLink{}, store.ErrUnknownCollection
	}
	if p.Kind != access.User {
		return PreviewLink{}, &store.DeniedError{Decision: access.Decision{Reason: "A preview is opened by a signed-in user."}}
	}
	if err := g.mayPreview(ctx, p, c, id); err != nil {
		return PreviewLink{}, err
	}
	saved, err := g.store.Get(ctx, p, collection, id, store.ReadOptions{Draft: c.Drafts, Locale: locale})
	if err != nil {
		return PreviewLink{}, err
	}
	token, claims, err := g.signer.Issue(preview.Claims{User: p.ID, Collection: collection, Record: id, Locale: locale}, time.Now())
	if err != nil {
		return PreviewLink{}, err
	}
	link := PreviewLink{Token: token, Expires: claims.ExpiresAt(), claims: claims}
	if t := g.previews[collection]; t != nil {
		// A template that is a path stays one: the site is the admin's own
		// origin, whatever host name the editor reached it by, and the
		// admin frames it as 'self' (Origin is empty).
		link.URL = t.expand(previewPlaceholders(c, saved, token, locale))
		if u, err := url.Parse(link.URL); err == nil && u.Host != "" {
			link.Origin = u.Scheme + "://" + u.Host
		}
	}
	return link, nil
}

// previewPlaceholders returns the value of every placeholder a template
// may use, from a saved record.
func previewPlaceholders(c *schema.Collection, r store.Record, token, locale string) map[string]string {
	out := map[string]string{"token": token, "collection": c.Name, "locale": locale}
	out["id"], _ = r["id"].(string)
	if u, _ := r[URLKey].(string); u != "" {
		if parsed, err := url.Parse(u); err == nil {
			out["path"] = parsed.EscapedPath()
			if p, err := url.PathUnescape(out["path"]); err == nil {
				out["path"] = p
			}
		}
	}
	for _, f := range c.Fields {
		switch v := r[f.Name].(type) {
		case string:
			out[f.Name] = v
		case int64:
			out[f.Name] = strconv.FormatInt(v, 10)
		case int:
			out[f.Name] = strconv.Itoa(v)
		case float64:
			out[f.Name] = strconv.FormatFloat(v, 'f', -1, 64)
		case time.Time:
			out[f.Name] = v.Format(time.DateOnly)
		}
	}
	return out
}

// mayPreview returns nil when p may read the working copy of record id of
// c: preview in a collection with drafts, read in one without, on every
// record or, for a role that holds it for its own records only (ADR 0043),
// on this one, which otherwise does not exist for p.
func (g *Pannier) mayPreview(ctx context.Context, p access.Principal, c *schema.Collection, id string) error {
	action := access.Read
	if c.Drafts {
		action = access.Preview
	}
	d, owner, err := g.store.Reach(ctx, p, action, c.Name)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	if owner != "" {
		if ok, err := g.store.Reaches(ctx, p, action, c.Name, id); err != nil {
			return err
		} else if !ok {
			return store.ErrNotFound
		}
	}
	return nil
}

// errPreviewToken is the answer to a token that does not check out: one
// message for every reason, so a caller learns nothing more.
var errPreviewToken = &store.DeniedError{Decision: access.Decision{Reason: "The preview token is not valid or has expired. Open the preview again from the admin."}}

// checkPreview returns who a preview token reads as and what it names. It
// checks the signature and the expiry, then the user again (ADR 0032):
// the account still exists and is active, and may still read the
// collection's working copies. A token that fails is a *store.DeniedError.
func (g *Pannier) checkPreview(ctx context.Context, token string) (access.Principal, preview.Claims, error) {
	claims, err := g.signer.Check(token, time.Now())
	if err != nil {
		return access.Principal{}, preview.Claims{}, errPreviewToken
	}
	c := g.Registry().Collection(claims.Collection)
	if c == nil {
		return access.Principal{}, preview.Claims{}, errPreviewToken
	}
	u, err := accounts.FindUser(ctx, claims.User)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return access.Principal{}, preview.Claims{}, errPreviewToken
		}
		return access.Principal{}, preview.Claims{}, err
	}
	p, err := principalOf(&u)
	if err != nil {
		return access.Principal{}, preview.Claims{}, errPreviewToken
	}
	if err := g.mayPreview(ctx, p, c, claims.Record); err != nil {
		return access.Principal{}, preview.Claims{}, err
	}
	return p, claims, nil
}

// previewState is what the cache keeps for an open preview: the editor's
// unsaved values.
type previewState struct {
	Values map[string]any `json:"values"`
}

func previewCacheKey(id string) string { return brand.Slug + ":preview:" + id }

// savePreviewValues keeps an editor's unsaved values for the preview the
// token names, until the token expires, so reads with the token lay them
// over the working copy. p must be the token's user. It returns the fields
// whose value does not normalise yet, which the preview shows as saved.
func (g *Pannier) savePreviewValues(ctx context.Context, p access.Principal, token string, values map[string]any) ([]string, error) {
	tp, claims, err := g.checkPreview(ctx, token)
	if err != nil {
		return nil, err
	}
	if tp.ID != p.ID || p.Kind != access.User {
		return nil, errPreviewToken
	}
	ttl := time.Until(claims.ExpiresAt())
	if ttl <= 0 {
		return nil, errPreviewToken
	}
	if err := cache.Put(ctx, previewCacheKey(claims.ID), previewState{Values: values}, ttl); err != nil {
		return nil, err
	}
	var skipped []string
	c := g.Registry().Collection(claims.Collection)
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if f := c.Field(name); f != nil && f.Kind != schema.KindReverse {
			if _, err := f.Normalize(values[name]); err != nil {
				skipped = append(skipped, name)
			}
		}
	}
	return skipped, nil
}

// previewValues returns the unsaved values kept for a preview, or nil.
func previewValues(ctx context.Context, claims preview.Claims) (map[string]any, error) {
	st, ok, err := cache.Get[previewState](ctx, previewCacheKey(claims.ID))
	if err != nil || !ok {
		return nil, err
	}
	return st.Values, nil
}

// readPreview reads the record a preview token names, as p (the token's
// user): the working copy, with the editor's unsaved values laid over it
// when opts reads the locale they are writing in, shaped by opts' Expand
// and Fields like any read.
func (g *Pannier) readPreview(ctx context.Context, p access.Principal, claims preview.Claims, opts store.ReadOptions) (store.Record, error) {
	c := g.Registry().Collection(claims.Collection)
	if c == nil {
		return nil, store.ErrUnknownCollection
	}
	opts.Draft = c.Drafts
	var values map[string]any
	if sameLocale(g, opts.Locale, claims.Locale) {
		var err error
		if values, err = previewValues(ctx, claims); err != nil {
			return nil, err
		}
	}
	r, _, err := g.store.GetPreview(ctx, p, claims.Collection, claims.Record, values, opts)
	return r, err
}

// sameLocale reports whether two locale codes read the same locale, ""
// being the default.
func sameLocale(g *Pannier, a, b string) bool {
	def := g.defaultLocale()
	if a == "" {
		a = def
	}
	if b == "" {
		b = def
	}
	return a == b
}

// adminPreview is what the admin needs for the preview column.
func (g *Pannier) adminPreview() *adminui.Preview {
	names := map[string]bool{}
	for name := range g.previews {
		names[name] = true
	}
	return &adminui.Preview{
		Collections: names,
		Breakpoints: g.breakpoints(),
		Origins:     g.previewOrigins(),
		Open: func(ctx context.Context, p access.Principal, collection, id, locale string) (any, error) {
			return g.openPreview(ctx, p, collection, id, locale)
		},
		Save: g.savePreviewValues,
		Read: func(ctx context.Context, token string, opts store.ReadOptions) (store.Record, *schema.Collection, error) {
			p, claims, err := g.checkPreview(ctx, token)
			if err != nil {
				return nil, nil, err
			}
			r, err := g.readPreview(ctx, p, claims, opts)
			return r, g.Registry().Collection(claims.Collection), err
		},
		Helper: preview.Script(),
		Hash:   preview.Hash,
		Module: preview.Module(),
	}
}

// apiPreview lets the API check and read with preview tokens.
type apiPreview struct{ g *Pannier }

func (a apiPreview) CheckPreview(ctx context.Context, token string) (access.Principal, preview.Claims, error) {
	return a.g.checkPreview(ctx, token)
}

func (a apiPreview) ReadPreview(ctx context.Context, p access.Principal, claims preview.Claims, opts store.ReadOptions) (store.Record, error) {
	return a.g.readPreview(ctx, p, claims, opts)
}

// checkPreviewDoctor is pannier:doctor's live preview section (ADR 0032): each
// collection's template (startup already checked their placeholders), the
// origins the admin frames, and whether tokens can be signed.
func (g *Pannier) checkPreviewDoctor(e *doctor.Env) []doctor.Result {
	if len(g.previews) == 0 {
		return []doctor.Result{doctor.OK("live preview", "off: no collection has a preview template (Config.Preview)")}
	}
	var results []doctor.Result
	for _, name := range slices.Sorted(maps.Keys(g.previews)) {
		results = append(results, doctor.OK("preview "+name, "%s", g.absolutePreview(g.previews[name].raw)))
	}
	results = append(results, doctor.OK("preview origins", "the admin frames itself%s", strings.TrimRight(", "+strings.Join(g.previewOrigins(), ", "), ", ")))
	if _, err := preview.NewSigner(e.Config.App.Key); err != nil {
		results = append(results, doctor.Fail("preview tokens", "APP_KEY is not set, so preview tokens cannot be signed and every preview fails",
			"generate one with `key:generate --show` and set it as APP_KEY"))
	} else {
		results = append(results, doctor.OK("preview tokens", "signed with a key derived from APP_KEY; rotating it ends every open preview"))
	}
	if g.editBar() {
		results = append(results, doctor.OK("edit bar", "on: signed-in editors see it on routed pages the application renders"))
	}
	return results
}
