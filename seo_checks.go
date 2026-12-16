package pannier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// The editor's search engine checks (ADR 0033, section 6): a short, fixed
// list of suggestions shown in the Search engines card. None blocks a save
// or a publish, and there is no score. Site.Checks turns any of them off
// by these names.
const (
	// CheckTitle: the page has no title at all.
	CheckTitle = "title"
	// CheckDuplicateTitle and CheckDuplicateDescription: another published
	// record of the collection, in the same locale, has the same title or
	// description.
	CheckDuplicateTitle       = "duplicate_title"
	CheckDuplicateDescription = "duplicate_description"
	// CheckDescription: no description and nothing to fall back to.
	CheckDescription = "description"
	// CheckShareImage: no share image, one smaller than 1200 by 630, or
	// one without alt text.
	CheckShareImage = "share_image"
	// CheckAltText: an image in a media or rich text field has no alt
	// text. Empty alt text marks a decorative image, which passes.
	CheckAltText = "alt_text"
	// CheckHidden: a published page, or one about to be, asks search
	// engines to leave it out.
	CheckHidden = "hidden"
	// CheckCanonical: the canonical URL is another page (information).
	CheckCanonical = "canonical"
	// CheckURLChange: publishing moves the page to a new address.
	CheckURLChange = "url_change"
	// CheckSameURL: another page has the same address, or a redirect
	// leaves from it.
	CheckSameURL = "same_url"
)

// SEOChecks lists the checks' names, in the order the editor shows them.
var SEOChecks = []string{
	CheckTitle, CheckDuplicateTitle, CheckDescription, CheckDuplicateDescription, CheckShareImage,
	CheckAltText, CheckHidden, CheckCanonical, CheckURLChange, CheckSameURL,
}

// The levels of a check.
const (
	checkWarning = "warning"
	checkInfo    = "info"
)

// checkOn reports whether a check runs: Site.Checks may turn it off.
func (g *Pannier) checkOn(name string) bool {
	on, set := g.cfg.Site.Checks[name]
	return !set || on
}

// shareWidth and shareHeight are the size a share image looks best at.
const (
	shareWidth  = 1200
	shareHeight = 630
)

// seoEditor works out what the admin's Search engines card shows for
// record, the saved working copy with the editor's unsaved values on top
// in locale, without the fields the role may not see: the record's _url
// and _seo, what each empty field falls back to, and the checks that
// apply. p reads the other records the checks compare with, so a check
// names only pages the editor may read.
func (g *Pannier) seoEditor(ctx context.Context, p access.Principal, c *schema.Collection, id, locale string, record store.Record, hidden func(string) bool) (adminui.SEOAnswer, error) {
	address, seo, err := g.previewKeys(ctx, p, c, locale, record)
	if err != nil {
		return adminui.SEOAnswer{}, err
	}
	answer := adminui.SEOAnswer{URL: address, SEO: seo, Fallbacks: map[string]adminui.SEOFallback{}}
	if seo == nil {
		return answer, nil
	}
	if locale == "" {
		locale = g.defaultLocale()
	}
	site, err := g.siteSEO(ctx, locale)
	if err != nil {
		return answer, err
	}
	u, _ := address.(string)
	fb := g.fallbackOf(ctx, seoInput{c: c, locale: locale, record: record, url: u}, site)
	answer.Fallbacks = fallbacksFor(c, record, fb)

	e := &seoChecker{g: g, p: p, c: c, id: id, locale: locale, record: record, seo: seo, fb: fb, site: site, url: u, hidden: hidden}
	for _, check := range []func(context.Context) error{
		e.title, e.duplicateTitle, e.description, e.duplicateDescription, e.shareImage,
		e.altText, e.robots, e.canonical, e.urlChange, e.sameURL,
	} {
		if err := check(ctx); err != nil {
			return answer, err
		}
	}
	answer.Checks = e.out
	return answer, nil
}

// fallbacksFor gives each empty search engine field what it falls back to.
func fallbacksFor(c *schema.Collection, record store.Record, fb seoFallback) map[string]adminui.SEOFallback {
	out := map[string]adminui.SEOFallback{}
	if fb.title != "" {
		out[schema.SEOTitle] = adminui.SEOFallback{Value: fb.title, From: fb.titleFrom, Suggest: true}
		if fb.titleFrom == fromTitle {
			out[schema.SEOTitle] = adminui.SEOFallback{Value: fb.title, From: fromTitle, Field: c.TitleField, Suggest: true}
		}
	}
	if fb.description != "" {
		f := adminui.SEOFallback{Value: fb.description, From: fb.descriptionFrom, Suggest: true}
		if fb.descriptionFrom == fromField {
			f.Field = c.SEO.Description
		}
		out[schema.SEODescription] = f
	}
	if fb.image != "" {
		f := adminui.SEOFallback{Value: fb.image, From: fb.imageFrom, Suggest: fb.imageFrom != fromSite}
		if fb.imageFrom == fromField {
			f.Field = c.SEO.Image
		}
		out[schema.SEOImage] = f
	}
	if c.SEO.Social {
		if t := seoText(record[schema.SEOTitle]); t != "" {
			out[schema.SEOSocialTitle] = adminui.SEOFallback{Value: t, From: "search_title", Field: schema.SEOTitle}
		} else if fb.ogTitle != "" {
			f := out[schema.SEOTitle]
			out[schema.SEOSocialTitle] = adminui.SEOFallback{Value: fb.ogTitle, From: f.From, Field: f.Field}
		}
		if d := seoText(record[schema.SEODescription]); d != "" {
			out[schema.SEOSocialDescription] = adminui.SEOFallback{Value: d, From: "search_description", Field: schema.SEODescription}
		} else if f, ok := out[schema.SEODescription]; ok {
			out[schema.SEOSocialDescription] = adminui.SEOFallback{Value: f.Value, From: f.From, Field: f.Field}
		}
	}
	return out
}

// seoChecker runs the checks on one record.
type seoChecker struct {
	g      *Pannier
	p      access.Principal
	c      *schema.Collection
	id     string
	locale string
	record store.Record
	seo    *SEO
	fb     seoFallback
	site   SiteSEO
	url    string
	hidden func(string) bool
	out    []adminui.SEOCheck
}

func (e *seoChecker) add(name, level, field string, m i18n.Message) {
	e.out = append(e.out, adminui.SEOCheck{Name: name, Level: level, Field: field, Message: m})
}

// sees reports whether the role sees every one of the fields, so a check
// built on them tells it nothing it could not read. An empty name is
// ignored.
func (e *seoChecker) sees(names ...string) bool {
	for _, name := range names {
		if name != "" && e.hidden(name) {
			return false
		}
	}
	return true
}

func (e *seoChecker) on(name string, fields ...string) bool {
	return e.g.checkOn(name) && e.sees(fields...)
}

func (e *seoChecker) title(context.Context) error {
	// Without a title of its own, a page's search title is the site's
	// name alone.
	untitled := seoText(e.record[schema.SEOTitle]) == "" && e.fb.titleFrom == ""
	if e.on(CheckTitle, schema.SEOTitle, e.c.TitleField) && (e.seo.Title == "" || untitled) {
		e.add(CheckTitle, checkWarning, schema.SEOTitle, i18n.M("server.seo.check.noTitle"))
	}
	return nil
}

func (e *seoChecker) description(context.Context) error {
	if e.on(CheckDescription, schema.SEODescription, e.c.SEO.Description) && e.seo.Description == "" {
		e.add(CheckDescription, checkWarning, schema.SEODescription, i18n.M("server.seo.check.noDescription"))
	}
	return nil
}

// duplicateTitle finds other published records of the collection, in the
// same locale, with the same title: one whose search title is written the
// same, or one without a search title whose title gives the same through
// the site's template. Titles a route's Title makes are not compared.
func (e *seoChecker) duplicateTitle(ctx context.Context) error {
	title, tf := e.seo.Title, e.c.TitleField
	if !e.on(CheckDuplicateTitle, schema.SEOTitle, tf) || title == "" {
		return nil
	}
	same, err := e.others(ctx, schema.SEOTitle, title, nil)
	if err != nil {
		return err
	}
	if rt := e.g.routes[e.c.Name]; tf != "" && (rt == nil || rt.title == nil) {
		plain, ok := seoText(e.record[tf]), true
		if seoText(e.record[schema.SEOTitle]) != "" {
			plain, ok = untemplate(e.site.TitleTemplate, title, e.site.Name)
		}
		if ok && plain != "" {
			more, err := e.others(ctx, tf, plain, func(r store.Record) bool { return seoText(r[schema.SEOTitle]) == "" })
			if err != nil {
				return err
			}
			same = appendNew(same, more)
		}
	}
	if len(same) > 0 {
		e.add(CheckDuplicateTitle, checkWarning, schema.SEOTitle, i18n.M("server.seo.check.duplicateTitle", "count", len(same), "page", e.pageTitle(same[0])))
	}
	return nil
}

// duplicateDescription finds other published records of the collection,
// in the same locale, with the same description: written the same, or
// without one and with the same start of a text field it falls back to.
// Rich text and a route's Description are not compared.
func (e *seoChecker) duplicateDescription(ctx context.Context) error {
	desc := e.seo.Description
	if !e.on(CheckDuplicateDescription, schema.SEODescription) || desc == "" {
		return nil
	}
	same, err := e.others(ctx, schema.SEODescription, desc, nil)
	if err != nil {
		return err
	}
	name := e.c.SEO.Description
	if rt := e.g.routes[e.c.Name]; name != "" && e.sees(name) && (rt == nil || rt.description == nil) {
		if f := e.c.Field(name); f != nil && (f.Kind == schema.KindText || f.Kind == schema.KindLongText) {
			source := desc
			if seoText(e.record[schema.SEODescription]) == "" {
				source = seoText(e.record[name])
			}
			more, err := e.others(ctx, name, source, func(r store.Record) bool {
				return seoText(r[schema.SEODescription]) == "" && summary(f, r[name]) == desc
			})
			if err != nil {
				return err
			}
			same = appendNew(same, more)
		}
	}
	if len(same) > 0 {
		e.add(CheckDuplicateDescription, checkWarning, schema.SEODescription, i18n.M("server.seo.check.duplicateDescription", "count", len(same), "page", e.pageTitle(same[0])))
	}
	return nil
}

// others returns the published records of the collection, other than this
// one, that have the locale and whose field holds value in it, as the
// editor may read them, and keep says which to count. At most a few are
// read: the message names one and counts them.
func (e *seoChecker) others(ctx context.Context, field, value string, keep func(store.Record) bool) ([]store.Record, error) {
	opts := store.ListOptions{
		Limit:   10,
		Filters: []store.Filter{{Path: field, Op: "eq", Values: []string{value}}},
	}
	if e.c.IsLocalized() {
		opts.Locale, opts.NoFallback = e.locale, true
	}
	page, err := e.g.store.List(ctx, e.p, e.c.Name, opts)
	if err != nil {
		if refused(err) {
			// Records or a field the role may not read: nothing to compare.
			return nil, nil
		}
		return nil, err
	}
	var out []store.Record
	for _, r := range page.Items {
		if id, _ := r["id"].(string); id == e.id && e.id != "" {
			continue
		}
		if has := recordLocales(e.c, r); has != nil && !slices.Contains(has, e.locale) {
			continue
		}
		if keep == nil || keep(r) {
			out = append(out, r)
		}
	}
	return out, nil
}

// refused reports whether a read was refused for the editor's role, or
// asked for what it may not filter by, rather than failed.
func refused(err error) bool {
	var denied *store.DeniedError
	var invalid *store.InvalidError
	return errors.As(err, &denied) || errors.As(err, &invalid)
}

// appendNew adds the records of more that list does not hold yet.
func appendNew(list, more []store.Record) []store.Record {
	for _, r := range more {
		if !slices.ContainsFunc(list, func(o store.Record) bool { return o["id"] == r["id"] }) {
			list = append(list, r)
		}
	}
	return list
}

// pageTitle names a record in a message: its title, or its ID.
func (e *seoChecker) pageTitle(r store.Record) string {
	if t := seoText(r[e.c.TitleField]); t != "" {
		return t
	}
	id, _ := r["id"].(string)
	return id
}

// untemplate returns the page title that the site's template turns into
// title, if it does.
func untemplate(template, title, site string) (string, bool) {
	if site == "" {
		return title, true
	}
	before, after, ok := strings.Cut(template, "{title}")
	if !ok {
		return "", false
	}
	r := strings.NewReplacer("{site}", site)
	before, after = r.Replace(before), r.Replace(after)
	if !strings.HasPrefix(title, before) || !strings.HasSuffix(title, after) || len(title) < len(before)+len(after) {
		return "", false
	}
	return title[len(before) : len(title)-len(after)], true
}

// shareImage checks the image a shared link shows.
func (e *seoChecker) shareImage(context.Context) error {
	if !e.on(CheckShareImage, schema.SEOImage, e.c.SEO.Image) {
		return nil
	}
	img := e.seo.Image
	switch {
	case img == nil:
		e.add(CheckShareImage, checkWarning, schema.SEOImage, i18n.M("server.seo.check.noImage"))
	case img.Width < shareWidth || img.Height < shareHeight:
		e.add(CheckShareImage, checkWarning, schema.SEOImage, i18n.M("server.seo.check.smallImage", "width", img.Width, "height", img.Height))
	}
	if img != nil && img.Alt == "" {
		e.add(CheckShareImage, checkWarning, schema.SEOImage, i18n.M("server.seo.check.imageAlt"))
	}
	return nil
}

// altText counts, per field, the images of media and rich text fields
// without alt text: a rich text image with none of its own (null) whose
// library item has none either. A rich text image's empty alt text marks
// it as decorative, which passes (as does decorative: true in values not
// yet saved, which saving stores as alt ""). The library keeps no empty alt text, so
// an image in a media field passes only with the library's. The share
// image has a check of its own.
func (e *seoChecker) altText(ctx context.Context) error {
	if !e.g.checkOn(CheckAltText) {
		return nil
	}
	type use struct {
		field string
		id    string
		// own is the rich text image's own alt text: nil to use the
		// library's.
		own *string
	}
	var uses []use
	for _, f := range e.c.Fields {
		if f.Name == schema.SEOImage || e.hidden(f.Name) {
			continue
		}
		switch f.Kind {
		case schema.KindMedia:
			for _, id := range mediaIDs(e.record[f.Name]) {
				uses = append(uses, use{field: f.Name, id: id})
			}
		case schema.KindRichText:
			doc, err := richtext.Decode(e.record[f.Name])
			if err != nil {
				continue
			}
			for _, img := range richtext.Images(doc) {
				u := use{field: f.Name, id: img.Media()}
				if alt, ok := img.Alt(); ok {
					u.own = &alt
				}
				uses = append(uses, u)
			}
		}
	}
	var ids []string
	for _, u := range uses {
		if u.own == nil && u.id != "" {
			ids = append(ids, u.id)
		}
	}
	items := map[string]store.Record{}
	if len(ids) > 0 {
		var err error
		items, err = e.g.store.GetMediaItems(ctx, e.p, ids)
		if errors.Is(err, store.ErrNoMedia) || refused(err) {
			// The editor may not read the library: nothing to say.
			return nil
		}
		if err != nil {
			return err
		}
	}
	missing := map[string]int{}
	var order []string
	kinds := map[string]schema.Kind{}
	for _, u := range uses {
		if u.own != nil {
			continue // its own alt text, or "" for a decorative image
		}
		item, ok := items[u.id]
		if !ok {
			continue
		}
		if alt, _ := item["alt"].(string); alt != "" {
			continue // the library's alt text
		}
		if missing[u.field] == 0 {
			order = append(order, u.field)
			kinds[u.field] = e.c.Field(u.field).Kind
		}
		missing[u.field]++
	}
	for _, field := range order {
		key := "server.seo.check.altText"
		if kinds[field] == schema.KindMedia {
			// A media field has no alt text of its own: the library's it is.
			key = "server.seo.check.altTextMedia"
		}
		e.add(CheckAltText, checkWarning, field, i18n.M(key, "count", missing[field]))
	}
	return nil
}

// mediaIDs returns the library items a media field holds.
func mediaIDs(v any) []string {
	switch v := v.(type) {
	case []any:
		var out []string
		for _, item := range v {
			if id := mediaID(item); id != "" {
				out = append(out, id)
			}
		}
		return out
	case []string:
		return v
	}
	if id := mediaID(v); id != "" {
		return []string{id}
	}
	return nil
}

// robots says when a published page, or one about to be, asks search
// engines to leave it out.
func (e *seoChecker) robots(context.Context) error {
	if !e.on(CheckHidden, schema.SEONoIndex) {
		return nil
	}
	if noindex, _ := e.record[schema.SEONoIndex].(bool); !noindex {
		return nil
	}
	key := "server.seo.check.hiddenDraft"
	if !e.c.Drafts || e.record[store.PublishedAtKey] != nil {
		key = "server.seo.check.hidden"
	}
	e.add(CheckHidden, checkWarning, schema.SEONoIndex, i18n.M(key))
	return nil
}

// canonical says when the canonical URL is another page.
func (e *seoChecker) canonical(context.Context) error {
	if !e.on(CheckCanonical, schema.SEOCanonical) {
		return nil
	}
	written := seoText(e.record[schema.SEOCanonical])
	if written == "" || written == e.url {
		return nil
	}
	e.add(CheckCanonical, checkInfo, schema.SEOCanonical, i18n.M("server.seo.check.canonical", "url", written))
	return nil
}

// urlChange says when publishing (saving, without drafts) moves the page
// from its published address, and whether that adds a redirect.
func (e *seoChecker) urlChange(ctx context.Context) error {
	if !e.g.checkOn(CheckURLChange) || e.id == "" {
		return nil
	}
	moves, err := e.g.moves(ctx, e.c, e.id, e.locale, e.record)
	if err != nil || len(moves) == 0 {
		return err
	}
	verb := "publish"
	if !e.c.Drafts {
		verb = "save"
	}
	auto := e.g.redirectsName != "" && e.g.autoRedirects()
	for _, m := range moves {
		if m.Locale != "" && m.Locale != e.locale {
			continue
		}
		key := "server.seo.check.urlChange." + verb
		if !auto {
			key += "NoRedirect"
		}
		e.add(CheckURLChange, checkInfo, "", i18n.M(key, "from", m.From, "to", m.To))
	}
	return nil
}

// sameURL says when another page has this page's address: a record of a
// collection whose route is a pattern, as the editor may read it, or a
// redirect, which the page would then hide. Routes made by a function or
// from a tree's paths are not compared.
func (e *seoChecker) sameURL(ctx context.Context) error {
	if !e.g.checkOn(CheckSameURL) || e.url == "" {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(e.g.routes)) {
		rt := e.g.routes[name]
		if rt.fn != nil || rt.usesPath() || rt.collection.Single {
			continue
		}
		code := e.locale
		if !rt.collection.IsLocalized() {
			code = e.g.defaultLocale()
		}
		values, ok := e.g.matchRoute(rt, code, e.url)
		if !ok {
			continue
		}
		opts := store.ListOptions{Limit: 2}
		for key, v := range values {
			opts.Filters = append(opts.Filters, store.Filter{Path: key, Op: "eq", Values: []string{v}})
		}
		if rt.collection.IsLocalized() {
			opts.Locale, opts.NoFallback = code, true
		}
		page, err := e.g.store.List(ctx, e.p, name, opts)
		if err != nil {
			if refused(err) {
				continue
			}
			return err
		}
		for _, r := range page.Items {
			if id, _ := r["id"].(string); name == e.c.Name && id == e.id {
				continue
			}
			if has := recordLocales(rt.collection, r); has != nil && !slices.Contains(has, code) {
				continue
			}
			title := seoText(r[rt.collection.TitleField])
			if title == "" {
				title, _ = r["id"].(string)
			}
			e.add(CheckSameURL, checkWarning, "", i18n.M("server.seo.check.sameURL", "page", title, "path", addressPath(e.url)))
			return nil
		}
	}
	if e.g.redirectsName == "" {
		return nil
	}
	t, err := e.g.redirectTable(ctx)
	if err != nil || t.Len() == 0 {
		return err
	}
	path := addressPath(e.url)
	rule := t.Exact(path, "", e.g.redirectLocale(e.locale))
	if rule == nil || (rule.Ref == e.c.Name+":"+e.id && e.id != "") {
		return nil
	}
	e.add(CheckSameURL, checkInfo, "", i18n.M("server.seo.check.redirectFrom", "path", path))
	return nil
}

// matchRoute reads the placeholders' values out of an address, when the
// pattern route of locale gives it: {"slug": "hello"} for
// https://example.com/posts/hello and /posts/{slug}.
func (g *Pannier) matchRoute(rt *route, locale, address string) (map[string]string, bool) {
	base := g.localeBase(locale)
	if base == "" {
		return nil, false
	}
	rest, ok := strings.CutPrefix(address, base)
	if !ok {
		return nil, false
	}
	if rest == "" {
		rest = "/"
	}
	values := map[string]string{}
	for i, part := range rt.parts {
		key, isName := strings.CutPrefix(part, "{")
		if !isName {
			if rest, ok = strings.CutPrefix(rest, part); !ok {
				return nil, false
			}
			continue
		}
		key = strings.TrimSuffix(key, "}")
		// A placeholder runs to the next literal text, within one segment.
		end := strings.IndexByte(rest, '/')
		if i+1 < len(rt.parts) && rt.parts[i+1] != "" {
			end = strings.Index(rest, rt.parts[i+1])
		}
		if end < 0 {
			end = len(rest)
		}
		raw := rest[:end]
		v, err := url.PathUnescape(raw)
		if err != nil || v == "" || strings.Contains(raw, "/") {
			return nil, false
		}
		if prev, seen := values[key]; seen && prev != v {
			return nil, false
		}
		values[key] = v
		rest = rest[end:]
	}
	return values, rest == ""
}

// adminSEO is what the admin's Search engines card asks.
func (g *Pannier) adminSEO(ctx context.Context, p access.Principal, c *schema.Collection, id, locale string, record store.Record, hidden func(string) bool) (adminui.SEOAnswer, error) {
	if hidden == nil {
		hidden = func(string) bool { return false }
	}
	answer, err := g.seoEditor(ctx, p, c, id, locale, record, hidden)
	if err != nil {
		return answer, fmt.Errorf("pannier: the search engine preview of %s: %w", c.Name, err)
	}
	return answer, nil
}
