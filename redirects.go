package pannier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Redirects (ADR 0033, phase 3). The rules are records of a collection
// Pannier provides, so they have versions, history, the table, roles, REST,
// backups and the audit log like any other. A built-in hook checks each
// rule as it is saved; another adds a rule when a published record's
// address changes. redirects_serve.go answers requests with them.

// RedirectsCollection is the name of the collection Redirects returns.
const RedirectsCollection = redirects.Name

// DefaultMaxRegexRedirects is how many redirects may match by regular
// expression unless Site.MaxRegexRedirects says otherwise.
const DefaultMaxRegexRedirects = 200

const (
	// redirectSaveHops is how far a save follows exact rules looking for
	// a loop, and redirectServeHops how far serving follows a chain.
	redirectSaveHops  = 10
	redirectServeHops = 5
	// redirectsActor names the system principal that writes automatic
	// redirects. The changeset still says who published.
	redirectsActor = "Automatic redirects"
)

// provided remembers the collections Redirects returned, so an
// application may rename one and Pannier still knows it.
var provided sync.Map

// Redirects returns the redirects collection (ADR 0033): add it to
// Config.Collections to give the site redirects that editors manage, and
// automatic ones when a published page's address changes.
//
//	Collections: []*schema.Collection{Articles, Pages, Settings, pannier.Redirects()},
//
// Each record is a rule: from (a path, or a pattern), match (exact, prefix
// or regex), to (a path or address) or to_record (a page, "collection:id",
// which the redirect follows when it moves again), status (301, 302, 307,
// 308 or 410), source (manual or automatic), force and note. A site the
// application renders answers with them where it would answer 404; a front
// end elsewhere asks GET /api/v1/seo/redirect. See docs/seo.md.
func Redirects() *schema.Collection {
	c := redirects.Collection()
	c.Icon = "signpost"
	provided.Store(c, true)
	return c
}

// isRedirects reports whether c is a collection Redirects returned.
func isRedirects(c *schema.Collection) bool {
	_, ok := provided.Load(c)
	return ok
}

// skipRedirects is the context key of WithoutAutoRedirects.
type skipRedirects struct{}

// WithoutAutoRedirects returns a context whose publishes (and saves, in a
// collection without drafts) add no automatic redirect, as when an editor
// unticks "Add a redirect" in the publish dialog.
func WithoutAutoRedirects(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipRedirects{}, true)
}

// autoRedirects reports whether publishing at a new address adds a
// redirect.
func (g *Pannier) autoRedirects() bool {
	return g.redirectsName != "" && (g.cfg.Site.AutoRedirects == nil || *g.cfg.Site.AutoRedirects) && len(g.routes) > 0
}

// maxRegexRedirects returns Site.MaxRegexRedirects or the default.
func (g *Pannier) maxRegexRedirects() int {
	if n := g.cfg.Site.MaxRegexRedirects; n > 0 {
		return n
	}
	return DefaultMaxRegexRedirects
}

// redirectHooks returns the built-in hooks of the redirects collection, and
// the one that adds automatic redirects, as store options.
func (g *Pannier) redirectHooks() []store.Option {
	if g.redirectsName == "" {
		return nil
	}
	options := []store.Option{
		store.WithHooks(g.redirectsName, store.Hooks{
			Name: "pannier: check redirects", Ops: []version.Op{version.Created, version.Updated},
			BeforeWrite: g.checkRedirect,
		}),
		store.WithHooks(g.redirectsName, store.Hooks{
			Name: "pannier: reload redirects", AfterWrite: func(ctx context.Context, _ store.Event) { g.redirectsChanged(ctx) },
		}),
	}
	if g.autoRedirects() {
		options = append(options, store.WithHooks("", store.Hooks{
			Name: "pannier: automatic redirects", Ops: []version.Op{version.Published, version.Updated},
			BeforeCommit: g.autoRedirect,
		}))
	}
	return options
}

// --- Checks on save ---------------------------------------------------------

// checkRedirect checks a rule before it is written, and normalises its
// paths: exactly one of to and to_record unless the status is 410, a path
// or address that is one, a regex that compiles and the limit on them, a
// page that exists in a routed collection, force on exact rules only, and
// no loop through other exact rules.
func (g *Pannier) checkRedirect(ctx context.Context, e *store.Event) error {
	if e.CopyOf != "" {
		// From is unique per language, and the copy's would be the
		// original's: a copy could only ever be refused.
		var problems i18n.Problems
		problems.Add(redirects.FieldFrom, i18n.M("server.redirects.noDuplicate"))
		return store.NewInvalidError(problems)
	}
	rec := map[string]any{}
	maps.Copy(rec, e.Previous)
	maps.Copy(rec, e.Values)
	text := func(key string) string {
		s, _ := rec[key].(string)
		return strings.TrimSpace(s)
	}
	set := func(key string, value any) {
		if _, ok := e.Values[key]; ok {
			e.Values[key] = value
		}
		rec[key] = value
	}
	var problems i18n.Problems
	match := text(redirects.FieldMatch)
	if match == "" {
		match = redirects.Exact
	}
	from := text(redirects.FieldFrom)
	switch {
	case from == "":
		// Required already said so.
	case match == redirects.Regex:
		if _, err := redirects.CompileRegex(from); err != nil {
			problems.Add(redirects.FieldFrom, i18n.M("server.redirects.regex", "error", strings.TrimPrefix(err.Error(), "error parsing regexp: ")))
		}
		set(redirects.FieldFrom, from)
	default:
		path, ok := redirects.NormalizePath(from)
		if !ok {
			problems.Add(redirects.FieldFrom, i18n.M("server.redirects.from"))
		} else {
			from = path
			set(redirects.FieldFrom, path)
		}
	}

	to, ref := text(redirects.FieldTo), text(redirects.FieldToRecord)
	if _, ok := rec[redirects.FieldTo].(string); ok {
		set(redirects.FieldTo, nilIfEmpty(to))
	}
	if _, ok := rec[redirects.FieldToRecord].(string); ok {
		set(redirects.FieldToRecord, nilIfEmpty(ref))
	}
	status := text(redirects.FieldStatus)
	switch {
	case status == "410":
		if to != "" || ref != "" {
			problems.Add(redirects.FieldTo, i18n.M("server.redirects.gone"))
		}
	case (to == "") == (ref == ""):
		problems.Add(redirects.FieldTo, i18n.M("server.redirects.target"))
	}
	if to != "" {
		switch {
		case strings.HasPrefix(to, "/"):
			// A regex's To may hold $1 anywhere, so only its start is checked.
			if _, ok := redirects.NormalizePath(to); !ok && match != redirects.Regex {
				problems.Add(redirects.FieldTo, i18n.M("server.redirects.to"))
			}
		case redirects.IsAbsolute(to):
		case match == redirects.Regex && strings.HasPrefix(to, "$"):
		default:
			problems.Add(redirects.FieldTo, i18n.M("server.redirects.to"))
		}
	}
	if ref != "" {
		collection, id, ok := redirects.ParseRef(ref)
		if !ok || g.routes[collection] == nil {
			problems.Add(redirects.FieldToRecord, i18n.M("server.redirects.ref"))
		} else {
			// A draft counts: the redirect answers once it is published.
			_, err := g.store.Get(ctx, siteReader, collection, id, store.ReadOptions{Draft: true, Fields: []string{"id"}})
			switch {
			case errors.Is(err, store.ErrNotFound):
				problems.Add(redirects.FieldToRecord, i18n.M("server.redirects.refGone"))
			case err != nil:
				return err
			}
		}
	}
	locale := text(redirects.FieldLocale)
	switch {
	case !g.redirectsByLocale():
		// A site without locales has one language: the field is ignored.
		locale = ""
		if _, ok := rec[redirects.FieldLocale]; ok {
			set(redirects.FieldLocale, nil)
		}
	case locale == "":
		if _, ok := rec[redirects.FieldLocale].(string); ok {
			set(redirects.FieldLocale, nil)
		}
	case !slices.Contains(g.Registry().LocaleCodes(), locale):
		problems.Add(redirects.FieldLocale, i18n.M("server.redirects.locale"))
	default:
		set(redirects.FieldLocale, locale)
	}
	if from != "" && problems.Messages(redirects.FieldFrom) == nil {
		// From is unique per language.
		q := db.Table(g.redirectsName).WhereEq(redirects.FieldFrom, from)
		if locale == "" {
			q = q.WhereNull(redirects.FieldLocale)
		} else {
			q = q.WhereEq(redirects.FieldLocale, locale)
		}
		if e.ID != "" {
			q = q.WhereNe("id", e.ID)
		}
		taken, err := q.Exists(ctx)
		if err != nil {
			return err
		}
		switch {
		case !taken:
		case locale == "":
			problems.Add(redirects.FieldFrom, i18n.M("server.store.taken", "field", "from"))
		default:
			problems.Add(redirects.FieldFrom, i18n.M("server.store.takenIn", "field", "from", "locale", g.localeLabel(locale)))
		}
	}
	if force, _ := rec[redirects.FieldForce].(bool); force && match != redirects.Exact {
		problems.Add(redirects.FieldForce, i18n.M("server.redirects.force"))
	}
	if match == redirects.Regex {
		q := db.Table(g.redirectsName).WhereEq(redirects.FieldMatch, redirects.Regex)
		if e.ID != "" {
			q = q.WhereNe("id", e.ID)
		}
		n, err := q.Count(ctx)
		if err != nil {
			return err
		}
		if limit := g.maxRegexRedirects(); n >= limit {
			problems.Add(redirects.FieldMatch, i18n.M("server.redirects.regexLimit", "max", limit))
		}
	}
	if len(problems) > 0 {
		return store.NewInvalidError(problems)
	}

	// Loops: follow To through the exact rules, this one as it will be,
	// from each locale whose requests it applies to.
	if to == "" || status == "410" || match == redirects.Regex {
		return nil
	}
	if _, onSite := g.sitePath(to); !onSite {
		return nil
	}
	starts := []string{locale}
	if locale == "" {
		bare, _, _ := strings.Cut(from, "?")
		starts = g.pathLocales(bare)
	}
	applies := func(at string) bool { return locale == "" || locale == at }
	for _, start := range starts {
		target, at, _ := g.redirectHop(to, start)
		if match == redirects.Prefix {
			bare, _, _ := strings.Cut(target, "?")
			if applies(at) && (bare == from || from == "/" || strings.HasPrefix(bare, from+"/")) {
				return store.NewInvalidError(problemAt(redirects.FieldTo, i18n.M("server.redirects.prefixLoop", "from", from)))
			}
			continue
		}
		loop, err := g.redirectLoop(ctx, e.ID, from, target, at, applies)
		if err != nil {
			return err
		}
		if loop == nil {
			continue
		}
		if len(loop) == 0 {
			return store.NewInvalidError(problemAt(redirects.FieldTo, i18n.M("server.redirects.self", "from", from)))
		}
		return store.NewInvalidError(problemAt(redirects.FieldTo, i18n.M("server.redirects.loop", "from", from, "chain", strings.Join(loop, " to "))))
	}
	return nil
}

// localeLabel returns a locale's label, or its code.
func (g *Pannier) localeLabel(code string) string {
	if l, ok := g.Registry().Locale(code); ok && l.Label != "" {
		return l.Label
	}
	return code
}

func problemAt(field string, m i18n.Message) i18n.Problems {
	var p i18n.Problems
	p.Add(field, m)
	return p
}

// nilIfEmpty returns nil for "", so a column stores NULL, and s otherwise.
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// redirectLoop follows target, an address in locale at, through the
// exact rules other than the one with ID self, which sends from to target
// in the locales applies says. It returns the paths passed on the way
// back to from when there is a loop (empty when target is from itself),
// or nil. Each step takes the rule a request in that address's locale
// gets, so rules for different languages make no loop.
func (g *Pannier) redirectLoop(ctx context.Context, self, from, target, at string, applies func(string) bool) ([]string, error) {
	var through []string
	for range redirectSaveHops {
		if (target == from || strings.SplitN(target, "?", 2)[0] == from) && applies(at) {
			return orNone(through), nil
		}
		through = append(through, target)
		var rows []struct {
			ID     string  `db:"id"`
			To     *string `db:"to"`
			Status *string `db:"status"`
			Locale *string `db:"locale"`
		}
		q := db.Table(g.redirectsName).Select("id", redirects.FieldTo, redirects.FieldStatus, redirects.FieldLocale).
			WhereEq(redirects.FieldFrom, target).WhereEq(redirects.FieldMatch, redirects.Exact)
		if self != "" {
			q = q.WhereNe("id", self)
		}
		if err := q.GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		// The rule for the address's locale, else the one for every locale.
		found := -1
		for i, r := range rows {
			code := deref(r.Locale)
			if !g.redirectsByLocale() {
				code = ""
			}
			if code == at && at != "" {
				found = i
				break
			}
			if code == "" && found < 0 {
				found = i
			}
		}
		if found < 0 || rows[found].To == nil || (rows[found].Status != nil && *rows[found].Status == "410") {
			return nil, nil
		}
		next, nextAt, ok := g.redirectHop(*rows[found].To, at)
		if !ok {
			return nil, nil
		}
		target, at = next, nextAt
	}
	return nil, nil
}

// sitePath returns a rule's To as a normalised path on the site: a path,
// or an absolute address on one of the site's hosts. It reports false for
// an address elsewhere.
func (g *Pannier) sitePath(to string) (string, bool) {
	if strings.HasPrefix(to, "/") {
		return redirects.NormalizePath(to)
	}
	u, err := url.Parse(to)
	if err != nil || u.Host == "" {
		return "", false
	}
	for _, base := range g.localeBases() {
		if strings.EqualFold(base.host, u.Host) {
			return redirects.NormalizePath(to)
		}
	}
	return "", false
}

// --- Automatic redirects ----------------------------------------------------

// autoRedirect adds a redirect when a write changes the public address of
// a routed record in a locale: a publish in a collection with drafts
// (only addresses that were published count), a save or restore in one
// without. It runs in the write's transaction, after version.Append.
func (g *Pannier) autoRedirect(ctx context.Context, e store.Event) error {
	c := e.Collection
	if g.routes[c.Name] == nil || c.Name == g.redirectsName || e.ID == "" {
		return nil
	}
	if skip, _ := ctx.Value(skipRedirects{}).(bool); skip {
		return nil
	}
	if rt := g.routes[c.Name]; rt.usesPath() {
		// A tree's addresses are its paths, which the store reports as
		// they move: the page and every descendant.
		return g.treeRedirects(version.JoinChangeset(ctx, e.ChangesetID), rt, e)
	}
	if e.Previous == nil {
		// Nothing was on the site before: nobody has the old address.
		return nil
	}
	var old map[string]string
	switch {
	case c.Drafts && e.Op == version.Published:
		// The published copy before is the last publish's snapshot, which
		// holds every locale. A record published before its collection
		// had drafts has none: then the copy the event has, in the
		// default locale.
		prev, err := version.LatestOf(ctx, c.Name, e.ID, e.Version, version.Published)
		switch {
		case errors.Is(err, version.ErrNotFound):
			if old, err = g.pathsOf(ctx, c, e.Previous); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if old, err = g.publicPaths(ctx, c, e.ID, prev.Number); err != nil {
				return err
			}
		}
	case !c.Drafts && e.Op == version.Updated:
		var err error
		if old, err = g.publicPaths(ctx, c, e.ID, e.Version-1); err != nil {
			return err
		}
	default:
		return nil
	}
	now, err := g.publicPaths(ctx, c, e.ID, e.Version)
	if err != nil {
		return err
	}
	return g.RecordMoved(version.JoinChangeset(ctx, e.ChangesetID), c.Name, e.ID, old, now)
}

// publicPaths returns a record's path in each locale it has, as it was at
// version n (a publish, or a save in a collection without drafts), by
// locale code ("" in a site without locales). A locale without a path is
// left out.
func (g *Pannier) publicPaths(ctx context.Context, c *schema.Collection, id string, n int64) (map[string]string, error) {
	out := map[string]string{}
	codes := []string{""}
	if c.IsLocalized() {
		codes = g.Registry().LocaleCodes()
	}
	var has []string
	for _, code := range codes {
		if has != nil && !slices.Contains(has, code) {
			continue
		}
		rec, err := g.store.GetVersion(ctx, siteReader, c.Name, id, n, store.ReadOptions{Locale: code})
		if errors.Is(err, store.ErrNotFound) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if locales, ok := rec[store.LocalesKey].([]string); ok && has == nil {
			has = locales
			if !slices.Contains(has, code) {
				continue
			}
		}
		address, err := g.recordURL(ctx, c.Name, code, rec)
		if err != nil {
			return nil, err
		}
		if path := addressPath(address); path != "" {
			out[code] = path
		}
	}
	return out, nil
}

// pathsOf returns the path of a record as the default locale reads it, by
// locale code, for a record with no version to read the others from.
func (g *Pannier) pathsOf(ctx context.Context, c *schema.Collection, record store.Record) (map[string]string, error) {
	code := ""
	if c.IsLocalized() {
		code = g.defaultLocale()
	}
	address, err := g.recordURL(ctx, c.Name, code, record)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if path := addressPath(address); path != "" {
		out[code] = path
	}
	return out, nil
}

// addressPath returns the normalised path (and query) of an absolute
// address, or "".
func addressPath(address string) string {
	if address == "" {
		return ""
	}
	path, ok := redirects.NormalizePath(address)
	if !ok {
		return ""
	}
	return path
}

// RecordMoved records that a record's public paths changed, from before
// to after, each by locale code ("" in a site without locales, or for a
// collection that is the same in every language), as an automatic redirect
// from each old path to the record (ADR 0033). The redirect's Language is
// the locale whose path changed (the default locale for ""), so it never
// applies to another language's page at the same path. It is what a
// publish at a new address runs; code that moves records itself, such as
// a page tree moving a page's descendants (ADR 0040), calls it for each
// record whose paths changed. Run it in the transaction of the move.
//
// A path the record still has in the same locale gets no redirect, and an
// automatic redirect from a path the record now has, for that locale or
// for every locale, is deleted, so renaming back and forth never leaves a
// redirect over a page. A rule already at an old path for the same locale
// is turned into this one: until now that path was this record's page
// there, so the rule was never served.
func (g *Pannier) RecordMoved(ctx context.Context, collection, id string, before, after map[string]string) error {
	if g.redirectsName == "" {
		return nil
	}
	now := map[string]string{} // the redirect's locale → the path there
	for code, path := range after {
		if path != "" {
			now[g.redirectLocale(code)] = path
		}
	}
	if len(now) == 0 {
		// The record has no page any more: a redirect would lead nowhere.
		return nil
	}
	ref := collection + ":" + id
	writer := access.SystemPrincipal(redirectsActor)
	for _, locale := range slices.Sorted(maps.Keys(now)) {
		rows, err := g.redirectsAt(ctx, now[locale])
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Source == redirects.Automatic && (r.Locale == "" || r.Locale == locale) {
				if err := g.store.Delete(ctx, writer, g.redirectsName, r.ID); err != nil {
					return err
				}
			}
		}
	}
	for _, code := range slices.Sorted(maps.Keys(before)) {
		from, locale := before[code], g.redirectLocale(code)
		if from == "" || now[locale] == from {
			continue
		}
		values := map[string]any{
			redirects.FieldMatch: redirects.Exact, redirects.FieldTo: nil, redirects.FieldToRecord: ref,
			redirects.FieldStatus: "301", redirects.FieldSource: redirects.Automatic, redirects.FieldForce: false,
			redirects.FieldLocale: nilIfEmpty(locale),
		}
		rows, err := g.redirectsAt(ctx, from)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rows, func(r storedRedirect) bool { return r.Locale == locale })
		if i >= 0 {
			r := rows[i]
			if r.Ref == ref && r.Match == redirects.Exact && r.Status == "301" && r.To == "" && !r.Force {
				continue
			}
			if _, err := g.store.Update(ctx, writer, g.redirectsName, r.ID, values); err != nil {
				return err
			}
			continue
		}
		values[redirects.FieldFrom] = from
		if _, err := g.store.Create(ctx, writer, g.redirectsName, values); err != nil {
			return err
		}
	}
	return nil
}

// redirectLocale returns the Language of an automatic redirect for a path
// of locale code: code, the default locale for "" (a collection the same
// in every language lives at the default locale's address), and "" in a
// site without locales.
func (g *Pannier) redirectLocale(code string) string {
	if !g.redirectsByLocale() {
		return ""
	}
	if code == "" {
		return g.defaultLocale()
	}
	return code
}

// --- Existing automatic redirects --------------------------------------------

// redirectsNeedLocales reports whether the redirects table is about to get
// its locale column: pannier:migrate then gives the automatic redirects
// made before it their Language (fillRedirectLocales).
func (g *Pannier) redirectsNeedLocales(ctx context.Context) (bool, error) {
	if g.redirectsName == "" || !g.redirectsByLocale() {
		return false, nil
	}
	exists, err := lschema.HasTable(ctx, g.redirectsName)
	if err != nil || !exists {
		return false, err
	}
	has, err := lschema.HasColumn(ctx, g.redirectsName, redirects.FieldLocale)
	return !has, err
}

// fillRedirectLocales gives each automatic redirect for every language
// the Language its address was in, where that is certain: the default
// locale for a page of a collection that is the same in every language,
// and otherwise the one locale whose site the path can be on (a site whose
// locales are under paths of one host). On a site where locales have
// hosts of their own a path is on every host, so such a redirect stays
// for every language, as it was. It returns how many it changed.
func (g *Pannier) fillRedirectLocales(ctx context.Context) (int, error) {
	var rows []struct {
		ID   string  `db:"id"`
		From *string `db:"from"`
		Ref  *string `db:"to_record"`
	}
	err := db.Table(g.redirectsName).Select("id", redirects.FieldFrom, redirects.FieldToRecord).
		WhereEq(redirects.FieldSource, redirects.Automatic).WhereEq(redirects.FieldMatch, redirects.Exact).
		WhereNull(redirects.FieldLocale).OrderBy("id").GetInto(ctx, &rows)
	if err != nil {
		return 0, err
	}
	writer := access.SystemPrincipal(redirectsActor)
	n := 0
	for _, r := range rows {
		locale := ""
		collection, _, _ := redirects.ParseRef(deref(r.Ref))
		if rt := g.routes[collection]; rt != nil && !rt.collection.IsLocalized() {
			locale = g.defaultLocale()
		} else {
			bare, _, _ := strings.Cut(deref(r.From), "?")
			if locales := g.pathLocales(bare); len(locales) == 1 {
				locale = locales[0]
			}
		}
		if locale == "" {
			continue
		}
		_, err := g.store.Update(ctx, writer, g.redirectsName, r.ID, map[string]any{redirects.FieldLocale: locale})
		var invalid *store.InvalidError
		switch {
		case errors.As(err, &invalid):
			continue
		case err != nil:
			return n, err
		}
		n++
	}
	return n, nil
}

// storedRedirect is a rule as RecordMoved reads it.
type storedRedirect struct {
	ID     string
	Match  string
	To     string
	Ref    string
	Status string
	Source string
	Force  bool
	// Locale is the rule's Language, "" for every language (and always in
	// a site without locales).
	Locale string
}

// redirectsAt returns the rules whose from is path, in every language.
func (g *Pannier) redirectsAt(ctx context.Context, path string) ([]storedRedirect, error) {
	var rows []struct {
		ID     string  `db:"id"`
		Match  *string `db:"match"`
		To     *string `db:"to"`
		Ref    *string `db:"to_record"`
		Status *string `db:"status"`
		Source *string `db:"source"`
		Force  *bool   `db:"force"`
		Locale *string `db:"locale"`
	}
	err := db.Table(g.redirectsName).
		Select("id", redirects.FieldMatch, redirects.FieldTo, redirects.FieldToRecord, redirects.FieldStatus, redirects.FieldSource, redirects.FieldForce, redirects.FieldLocale).
		WhereEq(redirects.FieldFrom, path).
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("pannier: read the redirects from %s: %w", path, err)
	}
	out := make([]storedRedirect, len(rows))
	for i, r := range rows {
		out[i] = storedRedirect{ID: r.ID, Match: deref(r.Match), To: deref(r.To), Ref: deref(r.Ref), Status: deref(r.Status), Source: deref(r.Source), Locale: deref(r.Locale)}
		if !g.redirectsByLocale() {
			out[i].Locale = ""
		}
		if r.Force != nil {
			out[i].Force = *r.Force
		}
	}
	return out, nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// --- The admin ----------------------------------------------------------------

// adminRedirects is what the admin needs of the redirects
// (adminui.Redirects).
type adminRedirects struct{ g *Pannier }

func (a adminRedirects) Collection() string { return a.g.redirectsName }

func (a adminRedirects) Skip(ctx context.Context) context.Context { return WithoutAutoRedirects(ctx) }

func (a adminRedirects) Chain(ctx context.Context, record store.Record) ([]string, error) {
	id, _ := record["id"].(string)
	rule, ok := a.g.ruleFrom(id, record)
	if !ok || rule.Match != redirects.Exact || rule.To == "" {
		return nil, nil
	}
	t, err := a.g.redirectTable(ctx)
	if err != nil {
		return nil, err
	}
	return t.Chain(&rule, a.g.ruleLocale(rule), redirectServeHops, a.g.redirectHop), nil
}

// Moves compares the published record's path in each locale it has with
// the path its working copy, with values on top, would publish.
func (a adminRedirects) Moves(ctx context.Context, c *schema.Collection, id, locale string, values map[string]any) ([]adminui.Move, error) {
	if !a.g.autoRedirects() {
		return nil, nil
	}
	return a.g.moves(ctx, c, id, locale, values)
}

// moves lists the addresses publishing a record's working copy, with
// values on top in locale, would change, whether or not that adds
// redirects.
func (g *Pannier) moves(ctx context.Context, c *schema.Collection, id, locale string, values map[string]any) ([]adminui.Move, error) {
	if g.routes[c.Name] == nil || id == "" {
		return nil, nil
	}
	codes := []string{""}
	if c.IsLocalized() {
		codes = g.Registry().LocaleCodes()
		if locale == "" {
			locale = g.defaultLocale()
		}
	}
	old, now := map[string]string{}, map[string]string{}
	for _, code := range codes {
		published, err := g.store.Get(ctx, siteReader, c.Name, id, store.ReadOptions{Locale: code})
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if has, ok := published[store.LocalesKey].([]string); ok && !slices.Contains(has, code) {
			continue
		}
		working, err := g.store.Get(ctx, siteReader, c.Name, id, store.ReadOptions{Locale: code, Draft: true})
		if err != nil {
			return nil, err
		}
		for _, f := range c.Fields {
			if v, ok := values[f.Name]; ok && (!f.Localized || code == locale) {
				working[f.Name] = v
			}
		}
		// A slug left empty is made from its source when it is saved.
		for _, f := range c.Fields {
			if f.Kind == schema.KindSlug && f.Source != "" {
				if s, _ := working[f.Name].(string); s == "" {
					if source, _ := working[f.Source].(string); source != "" {
						working[f.Name] = schema.Slugify(source)
					}
				}
			}
		}
		if c.Tree {
			// Publishing puts the page under its parent's published path.
			if working[PathKey], err = g.pathFor(ctx, c, code, false, working); err != nil {
				return nil, err
			}
		}
		before, err := g.recordURL(ctx, c.Name, code, published)
		if err != nil {
			return nil, err
		}
		after, err := g.recordURL(ctx, c.Name, code, working)
		if err != nil {
			return nil, err
		}
		old[code], now[code] = addressPath(before), addressPath(after)
	}
	kept := map[string]bool{}
	for _, path := range now {
		kept[path] = true
	}
	var moves []adminui.Move
	for _, code := range slices.Sorted(maps.Keys(old)) {
		from, to := old[code], now[code]
		if from == "" || to == "" || kept[from] {
			continue
		}
		moves = append(moves, adminui.Move{Locale: code, From: from, To: to})
	}
	return moves, nil
}
