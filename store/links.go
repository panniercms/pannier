package store

import (
	"context"
	"maps"
	"slices"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/schema"
)

// Links (ADR 0040, docs/links.md) point at a record, an address or a file.
// The store treats what they point at as it treats IDs inside items: it
// checks the target on every write, lists it in the references table (so a
// linked record or file cannot be deleted, and shows in "used by"), and on
// read resolves each link for the reader: _url, _label and, for readers who
// may preview drafts, _state.

// SiteLinker is what a Computer may also implement so the store can make a
// link to a path absolute: it returns the site's URL, without a trailing
// slash, or "" when it has none.
type SiteLinker interface {
	SiteURL() string
}

// linkRef returns the references table's target (a collection's name, or
// access.Media) and ID of a link value, or ok false for an address or an
// empty value.
func linkRef(v any) (target, id string, ok bool) {
	kind, collection, id, ok := schema.LinkTarget(v)
	if !ok {
		return "", "", false
	}
	if kind == schema.LinkMedia {
		return access.Media, id, true
	}
	return collection, id, true
}

// linkAt is one link in a record or input: the field that holds it, the
// map it is (which resolving changes in place) and its error path.
type linkAt struct {
	f    *schema.Field
	link map[string]any
	at   string
}

// eachLink calls fn for every link in values that fields keeps (nil keeps
// all), at the top level and inside the items of lists.
func eachLink(c *schema.Collection, values map[string]any, fields map[string]bool, fn func(l linkAt)) {
	for _, f := range c.Fields {
		if fields != nil && !fields[f.Name] {
			continue
		}
		switch {
		case f.Kind == schema.KindLink:
			if m, ok := values[f.Name].(map[string]any); ok && len(m) > 0 {
				fn(linkAt{f: f, link: m, at: f.Name})
			}
		case f.IsList():
			schema.WalkItems(f, values[f.Name], f.Name, func(sf *schema.Field, item map[string]any, at, _ string) {
				if sf.Kind != schema.KindLink {
					return
				}
				if m, ok := item[sf.Name].(map[string]any); ok && len(m) > 0 {
					fn(linkAt{f: sf, link: m, at: at})
				}
			})
		}
	}
}

// checkLinks adds an error for every link in values to a record that does
// not exist, or to a file that is not in the library or is of a type its
// field does not accept. It costs one query per target collection, and one
// for the media library.
func (s *Store) checkLinks(ctx context.Context, c *schema.Collection, values schema.Values, errs *i18n.Problems) error {
	byTarget := map[string][]linkAt{}
	eachLink(c, values, nil, func(l linkAt) {
		if target, _, ok := linkRef(l.link); ok && errs.Messages(l.at) == nil {
			byTarget[target] = append(byTarget[target], l)
		}
	})
	for _, target := range slices.Sorted(maps.Keys(byTarget)) {
		links := byTarget[target]
		ids := make([]string, 0, len(links))
		for _, l := range links {
			_, id, _ := linkRef(l.link)
			ids = append(ids, id)
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if target == access.Media {
			types := map[string]string{}
			for chunk := range slices.Chunk(ids, 500) {
				var rows []struct {
					ID       string `db:"id"`
					MimeType string `db:"mime_type"`
				}
				if err := db.Table(MediaTable).Select("id", "mime_type").WhereIn("id", chunk).GetInto(ctx, &rows); err != nil {
					return err
				}
				for _, r := range rows {
					types[r.ID] = r.MimeType
				}
			}
			for _, l := range links {
				_, id, _ := linkRef(l.link)
				label := strings.ToLower(l.f.Label)
				mime, ok := types[id]
				switch {
				case !ok:
					errs.Add(l.at, i18n.M("server.store.mediaGone", "field", label))
				case !l.f.Accepts(mime):
					errs.Add(l.at, i18n.M("server.store.mediaType", "field", label, "types", describeTypes(l.f.Accept), "type", mime))
				}
			}
			continue
		}
		tc := s.reg.Collection(target)
		found := map[string]bool{}
		if tc != nil {
			for chunk := range slices.Chunk(ids, 500) {
				some, err := existingIDs(ctx, tc.Name, chunk)
				if err != nil {
					return err
				}
				maps.Copy(found, some)
			}
		}
		for _, l := range links {
			_, id, _ := linkRef(l.link)
			if found[id] {
				continue
			}
			name := target
			if tc != nil {
				name = strings.ToLower(tc.Label)
			}
			errs.Add(l.at, i18n.M("server.store.linkGone", "field", strings.ToLower(l.f.Label), "collection", name))
		}
	}
	return nil
}

// resolveLinks sets _url and _label on every link in records, the records
// of sh read for dec's principal, and _state where the principal may know
// why a link does not resolve. It costs one read per target collection
// (with the route's own cost), and one for the media library.
func (s *Store) resolveLinks(ctx context.Context, dec *decisions, sh *shape, records []Record) error {
	if sh.c == nil || sh.src.view.all() || len(records) == 0 || len(sh.c.LinkFields()) == 0 {
		return nil
	}
	var links []map[string]any
	byTarget := map[string][]string{}
	for _, r := range records {
		eachLink(sh.c, r, sh.fields, func(l linkAt) {
			links = append(links, l.link)
			if target, id, ok := linkRef(l.link); ok && !slices.Contains(byTarget[target], id) {
				byTarget[target] = append(byTarget[target], id)
			}
		})
	}
	if len(links) == 0 {
		return nil
	}
	resolved := map[string]map[string]linkEnd{}
	for _, target := range slices.Sorted(maps.Keys(byTarget)) {
		var (
			ends map[string]linkEnd
			err  error
		)
		if target == access.Media {
			ends, err = s.mediaEnds(ctx, dec, byTarget[target], sh.src.view)
		} else {
			ends, err = s.recordEnds(ctx, dec, target, byTarget[target])
		}
		if err != nil {
			return err
		}
		resolved[target] = ends
	}
	site := ""
	if sl, ok := s.computer.(SiteLinker); ok {
		site = strings.TrimRight(sl.SiteURL(), "/")
	}
	for _, link := range links {
		label, _ := link["label"].(string)
		if schema.LinkKind(str(link["type"])) == schema.LinkURL {
			stored, _ := link["url"].(string)
			u := stored
			if strings.HasPrefix(u, "/") && site != "" {
				u = site + u
			}
			link[schema.LinkURLKey], link[schema.LinkLabelKey] = u, cmpOr(label, stored)
			continue
		}
		target, id, ok := linkRef(link)
		end := resolved[target][id]
		if !ok || !end.ok {
			link[schema.LinkURLKey], link[schema.LinkLabelKey] = nil, nil
			if end.state != "" {
				link[schema.LinkStateKey] = end.state
			}
			continue
		}
		var u any
		if end.url != "" {
			full := end.url
			if fragment, _ := link["fragment"].(string); fragment != "" {
				full += "#" + fragment
			}
			u = full
		}
		var l any
		switch {
		case label != "":
			l = label
		case end.title != "":
			l = end.title
		case u != nil:
			l = u
		}
		link[schema.LinkURLKey], link[schema.LinkLabelKey] = u, l
		if end.state != "" {
			link[schema.LinkStateKey] = end.state
		}
	}
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// linkEnd is what a link's target resolves to for one reader.
type linkEnd struct {
	ok         bool
	url, title string
	// state is "draft" or "missing" for a reader who may know.
	state string
}

// recordEnds resolves links to records of collection target with these
// IDs for dec's principal: in a read of drafts from the working copies
// when the principal may preview them, else from the published copies.
func (s *Store) recordEnds(ctx context.Context, dec *decisions, target string, ids []string) (map[string]linkEnd, error) {
	out := map[string]linkEnd{}
	c := s.reg.Collection(target)
	if c == nil {
		return out, nil
	}
	read, rule, err := dec.reach(ctx, access.Read, c.Name)
	if err != nil {
		return nil, err
	}
	if !read.Allowed {
		return out, nil // Nothing about it, not even a reason.
	}
	// A reader learns why a link does not resolve only when they may
	// preview the target's drafts, or, without drafts, read it with their
	// own role.
	explain := !HidesPrivate(dec.p, read)
	draft := false
	if c.Drafts {
		preview, previewRule, err := dec.reach(ctx, access.Preview, c.Name)
		if err != nil {
			return nil, err
		}
		explain = preview.Allowed
		draft = dec.draft && preview.Allowed
		if draft {
			rule = previewRule
		}
	}
	// A record the reader does not reach (ADR 0043) resolves to nothing,
	// with no reason: it is someone else's.
	explain = explain && rule == nil
	fv, err := s.viewOfDecision(ctx, dec.p, read, c, !draft || !c.Drafts)
	if err != nil {
		return nil, err
	}
	sh := &shape{c: c, p: dec.p, src: readSource(c, draft).in(dec.view).reaching(rule), draft: draft, fields: map[string]bool{}, fv: fv}
	if title := c.Field(c.TitleField); title != nil && fv.usable(title) {
		sh.fields[title.Name] = true
	}
	if s.computer != nil && slices.Contains(s.computedKeys(c, true), schema.LinkURLKey) {
		sh.computed = []string{schema.LinkURLKey}
		s.planShape(sh, false)
	}
	records, err := s.fetch(ctx, sh, sh.src.from().WhereIn("id", ids))
	if err != nil {
		return nil, err
	}
	if err := s.compute(ctx, sh, records); err != nil {
		return nil, err
	}
	for _, r := range records {
		id, _ := r["id"].(string)
		end := linkEnd{ok: true}
		end.url, _ = r[schema.LinkURLKey].(string)
		end.title = titleText(r[c.TitleField])
		if draft && r[StatusKey] == StatusDraft {
			end.state = schema.LinkDraft
		}
		out[id] = end
	}
	if !explain {
		return out, nil
	}
	var missing []string
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return out, nil
	}
	// Not in what the reader reads: a draft when it has a working copy.
	working := map[string]bool{}
	if c.Drafts && !draft {
		if working, err = existingIDs(ctx, c.Name, missing); err != nil {
			return nil, err
		}
	}
	for _, id := range missing {
		if working[id] {
			out[id] = linkEnd{state: schema.LinkDraft}
		} else {
			out[id] = linkEnd{state: schema.LinkMissing}
		}
	}
	return out, nil
}

// titleText is a record's title as a link's label: text, or "" for none.
func titleText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// mediaEnds resolves links to media items: the file's URL, and its alt
// text in the read's locale, or its filename, as the title. A file that is
// gone is "missing" for a reader who may change the library.
func (s *Store) mediaEnds(ctx context.Context, dec *decisions, ids []string, view *localeView) (map[string]linkEnd, error) {
	out := map[string]linkEnd{}
	var rows []mediaRow
	for chunk := range slices.Chunk(ids, 500) {
		var some []mediaRow
		if err := db.Table(MediaTable).WhereIn("id", chunk).GetInto(ctx, &some); err != nil {
			return nil, err
		}
		rows = append(rows, some...)
	}
	texts, err := s.textsOf(ctx, rows, view)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		item := s.mediaBase(ctx, r)
		s.localizeMedia(item, r, texts, view)
		end := linkEnd{ok: true, title: r.Filename}
		end.url, _ = item["url"].(string)
		if alt, _ := item["alt"].(string); strings.TrimSpace(alt) != "" {
			end.title = strings.TrimSpace(alt)
		}
		out[r.ID] = end
	}
	if len(out) < len(ids) && dec.decide(ctx, access.Update, access.Media).Allowed {
		for _, id := range ids {
			if _, ok := out[id]; !ok {
				out[id] = linkEnd{state: schema.LinkMissing}
			}
		}
	}
	return out, nil
}

// linkTargetShapes returns, for an expanded link field, the shape of the
// records of each collection it may point at that the principal may read.
func (s *Store) linkTargetShapes(ctx context.Context, dec *decisions, f *schema.Field) map[string]*shape {
	out := map[string]*shape{}
	if !f.AllowsLink(schema.LinkRecord) {
		return out
	}
	for _, name := range f.Targets {
		c := s.reg.Collection(name)
		if c == nil {
			continue
		}
		fv, err := dec.allowRead(ctx, c.Name)
		if err != nil {
			continue // A collection the principal may not read: no _record.
		}
		out[name] = &shape{c: c, p: dec.p, src: dec.source(c), draft: dec.draft, fv: fv}
	}
	return out
}

// expandLinks sets _record on the links that the link shape child is for,
// found by find in records: the target record read as the caller, a media
// item's summary, or nil.
func (s *Store) expandLinks(ctx context.Context, child *shape, links []map[string]any) error {
	byTarget := map[string][]string{}
	for _, link := range links {
		if target, id, ok := linkRef(link); ok && !slices.Contains(byTarget[target], id) {
			byTarget[target] = append(byTarget[target], id)
		}
	}
	found := map[string]map[string]Record{}
	for _, target := range slices.Sorted(maps.Keys(byTarget)) {
		if target == access.Media {
			items, err := s.mediaSummaries(ctx, byTarget[target], child.fields, child.src.view)
			if err != nil {
				return err
			}
			found[target] = items
			continue
		}
		tsh := child.targets[target]
		if tsh == nil {
			continue
		}
		records, err := s.expandTargets(ctx, tsh, byTarget[target])
		if err != nil {
			return err
		}
		found[target] = records
	}
	for _, link := range links {
		target, id, ok := linkRef(link)
		if r, hit := found[target][id]; ok && hit {
			link[schema.LinkRecordKey] = r
		} else {
			link[schema.LinkRecordKey] = nil
		}
	}
	return nil
}

// linkFieldsOf returns the fields of child's shapes for one target
// collection: the names that collection has.
func linkFieldsOf(c *schema.Collection, fields map[string]bool, fv *fieldView) map[string]bool {
	if fields == nil {
		return nil
	}
	out := map[string]bool{}
	for name := range fields {
		if visible(c, name, fv) != nil || slices.Contains(schema.SystemFields, name) && systemUsable(name, fv) {
			out[name] = true
		}
	}
	return out
}
