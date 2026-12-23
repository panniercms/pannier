package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/validation"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// ReadOptions shape the records a read returns (ADR 0023). List takes the
// same options in ListOptions.
type ReadOptions struct {
	// Expand lists relation, many-to-many and media fields whose IDs are
	// replaced, in place, with the records or media items they point to.
	// "room.photo.image" follows three hops, which is the limit; a request may
	// expand at most MaxExpand paths. The principal must be allowed to read
	// each collection expanded into. A related record that no longer exists
	// expands to nil, or is left out of a list. A path may go through a
	// group or blocks field to a field inside its items ("sections.image");
	// the list itself is not a hop.
	Expand []string
	// Fields lists the fields to return; id is always returned. "author.name"
	// returns only the name (and id) of the expanded author, and needs
	// "author" in Expand. Empty returns every field. Fields narrows what is
	// read; it is not a permission. The system fields are chosen like the
	// others ("_updated_at"); the keys that drafts and locales add
	// (_status and the others starting with an underscore) are always
	// returned.
	Fields []string
	// Draft reads the working copies of collections with drafts, records
	// never published included, rather than their published copies. It
	// needs the preview action on each such collection the read reaches,
	// expanded and filtered ones too. Each working copy carries its _status,
	// _published_version, _published_at, _first_published_at and _schedule;
	// a published copy carries _published_at and _first_published_at.
	// Collections without drafts read the same either way.
	Draft bool
	// Locale reads localized fields in this locale (ADR 0029): a locale's
	// code, falling back along its chain where a field is not translated,
	// or schema.AllLocales for objects keyed by locale. Empty reads the
	// default locale. It applies to expanded records too. Records of a
	// localized collection carry _locale, _locales and, unless Locale is
	// schema.AllLocales, _fallback. Collections without localized fields
	// read the same either way.
	Locale string
	// NoFallback reads an untranslated field as null instead of falling
	// back.
	NoFallback bool
	// Release reads published copies with this release laid over them
	// (ADR 0031): what the site shows once it is published. It needs read
	// on access.Releases and the preview action on each collection with
	// drafts the read reaches; it is ignored with Draft.
	Release string
}

// MediaSummaryFields are what an expanded media item holds.
var MediaSummaryFields = []string{"id", "url", "mime_type", "width", "height", "alt", "caption", "filename", "size", "focal_point", "variants"}

// shape is a checked ReadOptions: which fields to keep and which to
// expand, at each level.
type shape struct {
	// c is the collection, or nil for a media item.
	c *schema.Collection
	// p is the principal the read is for, which computed keys read as.
	p access.Principal
	// src is the table c's records are read from.
	src source
	// draft says the read is of working copies (ReadOptions.Draft).
	draft bool
	// expand maps a field to the shape of what it expands to.
	expand map[string]*shape
	// fields lists the fields to keep. Nil keeps every field.
	fields map[string]bool
	// fv leaves c's private fields out, as the principal's read
	// decision on c says (HidesPrivate).
	fv *fieldView
	// computed lists the computed keys to set (computed.go), and extra the
	// fields read only to compute them, removed afterwards.
	computed []string
	extra    []string
	// link marks the shape of an expanded link field (ADR 0040), whose
	// targets are records of several collections or media items: targets
	// holds the shape of each collection the principal may read, and
	// fields the names asked for across them.
	link    bool
	targets map[string]*shape
	// reverse lists the reverse fields (ADR 0041, reverse.go) a top-level
	// read computes.
	reverse []*reverseShape
	// overlay, when set, lays values over the records just read, before
	// they are expanded and computed: a live preview's unsaved changes
	// (ADR 0032, preview.go).
	overlay func(records []Record)
	// fetched is how long fetch took to query the rows and their links,
	// for index suggestions (list_stats.go).
	fetched time.Duration
}

// plain reports whether the shape changes nothing.
func (sh *shape) plain() bool { return len(sh.expand) == 0 && sh.fields == nil }

// planRead checks opts against the registry. Problems are added to errs,
// keyed "expand" or "fields". Expanding into a collection the principal may
// not read is an error: asking to expand is asking to read. fv
// comes from the principal's read decision on c.
func (s *Store) planRead(ctx context.Context, dec *decisions, src source, fv *fieldView, opts ReadOptions, errs *validation.Errors) (*shape, error) {
	root := &shape{c: src.c, p: dec.p, src: src, draft: dec.draft, fv: fv}

	var paths []string
	for _, p := range opts.Expand {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if len(paths) > MaxExpand {
		errs.Add("expand", fmt.Sprintf("A request may expand at most %d paths, not %d.", MaxExpand, len(paths)))
		paths = nil
	}
	for _, path := range paths {
		segments := strings.Split(path, ".")
		if s.expandHops(root.c, segments) > MaxExpandDepth {
			errs.Add("expand", fmt.Sprintf("%s goes too deep: expand follows at most %d fields, such as author.avatar.", path, MaxExpandDepth))
			continue
		}
		node := root
		for i := 0; i < len(segments); i++ {
			name := segments[i]
			if node.link {
				errs.Add("expand", fmt.Sprintf("%s goes through a link, which expands no further.", path))
				break
			}
			if node.c == nil {
				errs.Add("expand", fmt.Sprintf("%s goes through a media item, which has nothing to expand.", path))
				break
			}
			if rf := node.c.ReverseField(name); node == root && rf != nil {
				// A reverse field's first records (ADR 0041).
				rs, err := s.planReverse(ctx, dec, root, rf, "expand", false, errs)
				if err != nil {
					return nil, err
				}
				if rs == nil {
					break
				}
				if rs.child == nil {
					rs.child = &shape{c: rs.src.c, p: dec.p, src: rs.src, draft: dec.draft, fv: rs.fv}
				}
				node = rs.child
				continue
			}
			f := visible(node.c, name, node.fv)
			if f == nil {
				errs.Add("expand", noField(node.c, name))
				break
			}
			// A path goes through the items of groups and blocks without
			// counting them as a hop: sections.image expands the image of
			// every section. The shape keys the expansion by that path.
			// Block types may each have a sub-field of a name: the path
			// follows all of them (ADR 0055), so sections.items.image
			// expands the images of the blocks whose items have one.
			key, problem := name, ""
			top, candidates := f, []*schema.Field{f}
			for problem == "" && f.IsList() {
				if i++; i == len(segments) {
					problem = fmt.Sprintf("%s is a list of items. Name a field inside them, such as %s.%s.", key, key, exampleItemField(f))
					break
				}
				if f == top && node.fv.hidesSub(f, segments[i], true) {
					// A hidden sub-field reads like one that is not there.
					problem = fmt.Sprintf("There is no field %s in the items of %s.", segments[i], key)
					break
				}
				candidates, problem = itemFields(candidates, key, segments[i])
				if problem == "" {
					f = candidates[0]
				}
				key += "." + segments[i]
			}
			if problem != "" {
				errs.Add("expand", problem)
				break
			}
			if f.Kind != schema.KindRelation && f.Kind != schema.KindRelations && f.Kind != schema.KindMedia && f.Kind != schema.KindLink {
				errs.Add("expand", fmt.Sprintf("%s is a %s field. Only relation, many-to-many, media and link fields can be expanded.", key, f.Kind))
				break
			}
			if top := node.c.Field(strings.Split(key, ".")[0]); top != nil && top.Localized && dec.view.all() {
				errs.Add("expand", fmt.Sprintf("%s is localized, so it cannot be expanded with locale=*. Ask for one locale.", key))
				break
			}
			name = key
			child := node.expand[name]
			if child == nil {
				// A media item's texts follow the read's locale.
				child = &shape{p: dec.p, draft: dec.draft, src: source{view: dec.view}}
				if f.Kind == schema.KindLink {
					child.link, child.targets = true, s.linkTargetShapes(ctx, dec, f)
				} else if f.Kind != schema.KindMedia {
					child.c = s.reg.Collection(f.Target)
					fv, err := dec.allowRead(ctx, child.c.Name)
					if err != nil {
						return nil, err
					}
					// After allowRead, which decides the records it reaches.
					child.src = dec.source(child.c)
					child.fv = fv
				}
				if node.expand == nil {
					node.expand = map[string]*shape{}
				}
				node.expand[name] = child
			}
			node = child
		}
	}

	if len(opts.Fields) == 0 {
		return root, nil
	}
	defer s.finishLinks(root)
	root.fields = map[string]bool{}
	for _, path := range opts.Fields {
		segments := strings.Split(path, ".")
		node := root
		valid := true
		for i, name := range segments[:len(segments)-1] {
			if node.c != nil {
				if f := visible(node.c, name, node.fv); f != nil && f.IsList() {
					errs.Add("fields", fmt.Sprintf("%s is a list of items: fields chooses the whole list, not parts of its items. Use %s.", strings.Join(segments[:i+1], "."), strings.Join(segments[:i+1], ".")))
					valid = false
					break
				}
			}
			child := node.expand[name]
			if rs := root.reverseNamed(name); node == root && rs != nil {
				child = rs.child
			}
			if child == nil {
				errs.Add("fields", fmt.Sprintf("%s needs %s in expand.", path, strings.Join(segments[:i+1], ".")))
				valid = false
				break
			}
			node.fields[name] = true
			if child.fields == nil {
				child.fields = map[string]bool{}
			}
			node = child
		}
		if !valid {
			continue
		}
		name := segments[len(segments)-1]
		switch {
		case node.link:
			if !s.linkHas(node, name) {
				errs.Add("fields", fmt.Sprintf("No record or file %s links to has a field %s.", strings.Join(segments[:len(segments)-1], "."), name))
				break
			}
			node.fields[name] = true
		case node.c == nil && !slices.Contains(MediaSummaryFields, name):
			errs.Add("fields", fmt.Sprintf("An expanded media item has no field %s. It has %s.", name, strings.Join(MediaSummaryFields, ", ")))
		case node == root && node.c.ReverseField(name) != nil:
			if _, err := s.planReverse(ctx, dec, root, node.c.ReverseField(name), "fields", false, errs); err != nil {
				return nil, err
			}
		case node.c != nil && node.c.Tree && name == schema.PathKey:
			node.fields[name] = true
		case node.c != nil && slices.Contains(s.computedKeys(node.c, node != root), name):
			if !slices.Contains(node.computed, name) {
				node.computed = append(node.computed, name)
			}
		case node.c != nil && visible(node.c, name, node.fv) == nil &&
			(!slices.Contains(schema.SystemFields, name) || !systemUsable(name, node.fv)):
			errs.Add("fields", noField(node.c, name))
		default:
			node.fields[name] = true
		}
	}
	return root, nil
}

// fetch reads the records q selects, with the shape's fields and
// expansions.
//
// In a read of published copies, relations to records that are not
// published are emptied; in a read of drafts, working copies get their
// status.
func (s *Store) fetch(ctx context.Context, sh *shape, q *db.Query) ([]Record, error) {
	started := time.Now()
	records, err := s.queryFields(ctx, sh.src, q, sh.fields)
	if err != nil {
		return nil, err
	}
	sh.fetched = time.Since(started)
	if err := s.hideUnpublished(ctx, sh, records); err != nil {
		return nil, err
	}
	if !sh.src.published {
		if err := s.withStatus(ctx, sh.c, records); err != nil {
			return nil, err
		}
	}
	if err := s.withLocales(ctx, sh, records); err != nil {
		return nil, err
	}
	if err := s.layRelease(ctx, sh, records); err != nil {
		return nil, err
	}
	if sh.overlay != nil {
		sh.overlay(records)
	}
	if err := s.withPaths(ctx, sh, records); err != nil {
		return nil, err
	}
	if err := s.reshape(ctx, sh, records); err != nil {
		return nil, err
	}
	return records, s.withImageFiles(ctx, sh.c, records, sh.src.view)
}

// reshape expands and narrows records, which hold every field the shape
// keeps. It also works on version snapshots.
func (s *Store) reshape(ctx context.Context, sh *shape, records []Record) error {
	for _, name := range slices.Sorted(maps.Keys(sh.expand)) {
		head, _, inItems := strings.Cut(name, ".")
		if sh.fields != nil && !sh.fields[head] {
			continue
		}
		child := sh.expand[name]
		if child.link {
			var links []map[string]any
			for _, r := range records {
				if !inItems {
					if m, ok := r[name].(map[string]any); ok && len(m) > 0 {
						links = append(links, m)
					}
					continue
				}
				schema.WalkItems(sh.c.Field(head), r[head], head, func(sf *schema.Field, item map[string]any, _, at string) {
					if m, ok := item[sf.Name].(map[string]any); ok && at == name && len(m) > 0 {
						links = append(links, m)
					}
				})
			}
			if err := s.expandLinks(ctx, child, links); err != nil {
				return err
			}
			continue
		}
		if inItems {
			if err := s.expandInItems(ctx, sh.c.Field(head), name, child, records); err != nil {
				return err
			}
			continue
		}
		many := sh.c.Field(name).Kind == schema.KindRelations
		var ids []string
		for _, r := range records {
			for _, id := range linkedIDs(r[name]) {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		found, err := s.expandTargets(ctx, child, ids)
		if err != nil {
			return err
		}
		hidden, err := s.unreachable(ctx, child, ids, found)
		if err != nil {
			return err
		}
		for _, r := range records {
			if !many {
				id, _ := r[name].(string)
				r[name] = expandedOne(found, hidden, id)
				continue
			}
			r[name] = expandedList(found, hidden, linkedIDs(r[name]))
		}
	}
	for _, r := range records {
		sh.fv.omit(r)
	}
	if sh.fields != nil {
		for _, r := range records {
			for key := range r {
				if !kept(key) && !sh.fields[key] {
					delete(r, key)
				}
			}
		}
	}
	return nil
}

// linkHas reports whether a name may be asked for of what a link expands
// to: a field, system field or computed key of a collection it may point
// at, or what an expanded media item holds.
func (s *Store) linkHas(link *shape, name string) bool {
	if slices.Contains(MediaSummaryFields, name) {
		return true
	}
	for _, t := range link.targets {
		if visible(t.c, name, t.fv) != nil || slices.Contains(s.computedKeys(t.c, true), name) ||
			slices.Contains(schema.SystemFields, name) && systemUsable(name, t.fv) {
			return true
		}
	}
	return false
}

// finishLinks gives the target shapes of every expanded link under sh the
// fields asked for of the link that their collection has.
func (s *Store) finishLinks(sh *shape) {
	for _, child := range sh.expand {
		if !child.link {
			s.finishLinks(child)
			continue
		}
		if child.fields == nil {
			continue
		}
		for _, t := range child.targets {
			t.fields = linkFieldsOf(t.c, child.fields, t.fv)
			for name := range child.fields {
				if slices.Contains(s.computedKeys(t.c, true), name) && !slices.Contains(t.computed, name) {
					t.computed = append(t.computed, name)
				}
			}
		}
	}
}

// kept reports whether a record always keeps key when fields narrow it:
// id, and the keys that drafts and locales add.
func kept(key string) bool {
	return key == "id" || (strings.HasPrefix(key, "_") && !slices.Contains(schema.SystemFields, key))
}

// expandTargets reads what the IDs expand to, by ID: records of child's
// collection, or media items.
func (s *Store) expandTargets(ctx context.Context, child *shape, ids []string) (map[string]Record, error) {
	found := map[string]Record{}
	if len(ids) == 0 {
		return found, nil
	}
	if child.c == nil {
		return s.mediaSummaries(ctx, ids, child.fields, child.src.view)
	}
	targets, err := s.fetch(ctx, child, child.src.from().WhereIn("id", ids))
	if err != nil {
		return nil, err
	}
	if err := s.compute(ctx, child, targets); err != nil {
		return nil, err
	}
	for _, t := range targets {
		found[t["id"].(string)] = t
	}
	return found, nil
}

// expandInItems expands the values at path, such as sections.image, inside
// the items of list field f, in place: with one query for every record and
// item.
func (s *Store) expandInItems(ctx context.Context, f *schema.Field, path string, child *shape, records []Record) error {
	type hit struct {
		item map[string]any
		key  string
	}
	var (
		hits []hit
		ids  []string
	)
	for _, r := range records {
		schema.WalkItems(f, r[f.Name], f.Name, func(sf *schema.Field, item map[string]any, _, at string) {
			if at != path {
				return
			}
			hits = append(hits, hit{item: item, key: sf.Name})
			for _, id := range linkedIDs(item[sf.Name]) {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		})
	}
	found, err := s.expandTargets(ctx, child, ids)
	if err != nil {
		return err
	}
	hidden, err := s.unreachable(ctx, child, ids, found)
	if err != nil {
		return err
	}
	for _, h := range hits {
		switch v := h.item[h.key].(type) {
		case string:
			h.item[h.key] = expandedOne(found, hidden, v)
		case []string, []any:
			h.item[h.key] = expandedList(found, hidden, linkedIDs(v))
		}
	}
	return nil
}

// unreachable returns the IDs among ids that expand to nothing because the
// reader reaches only some records of child's collection (ADR 0043) and
// not these, which exist. Their IDs stay in the relation, unexpanded: the
// relation's value is part of a record the reader may read.
func (s *Store) unreachable(ctx context.Context, child *shape, ids []string, found map[string]Record) (map[string]bool, error) {
	if child.c == nil || child.src.rule == nil || len(found) == len(ids) {
		return nil, nil
	}
	var missing []string
	for _, id := range ids {
		if _, ok := found[id]; !ok {
			missing = append(missing, id)
		}
	}
	out := map[string]bool{}
	for chunk := range slices.Chunk(missing, 500) {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(child.src.table).Select("id").WhereIn("id", chunk).GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.ID] = true
		}
	}
	return out, nil
}

// expandedOne is what a relation to id expands to: the record, its ID
// when the reader does not reach it, or nil when it is gone.
func expandedOne(found map[string]Record, hidden map[string]bool, id string) any {
	if target, ok := found[id]; ok {
		return target
	}
	if hidden[id] {
		return id
	}
	return nil
}

// expandedList is what a many-to-many field expands to: the records, in
// order, with the IDs of those the reader does not reach left as they are
// (a list of records and IDs then) and those that are gone left out.
func expandedList(found map[string]Record, hidden map[string]bool, ids []string) any {
	records := []Record{}
	var mixed []any
	for _, id := range ids {
		target, ok := found[id]
		switch {
		case ok && mixed == nil:
			records = append(records, target)
		case ok:
			mixed = append(mixed, target)
		case hidden[id]:
			if mixed == nil {
				mixed = make([]any, 0, len(ids))
				for _, r := range records {
					mixed = append(mixed, r)
				}
			}
			mixed = append(mixed, id)
		}
	}
	if mixed != nil {
		return mixed
	}
	return records
}

// expandHops counts the hops an expand path follows: every name but those
// of groups and blocks, through which a path goes without a hop. Names it
// cannot resolve count too; the path is checked properly afterwards.
func (s *Store) expandHops(c *schema.Collection, segments []string) int {
	hops := 0
	// lists are the list fields the path is inside: one for each block
	// type with a sub-field of the name, as planRead follows them all.
	var lists []*schema.Field
	for _, name := range segments {
		var fields []*schema.Field
		switch {
		case len(lists) > 0:
			for _, l := range lists {
				fields = append(fields, l.SubFields(name)...)
			}
		case c != nil:
			if f := c.Field(name); f != nil {
				fields = []*schema.Field{f}
			}
		}
		lists = nil
		for _, f := range fields {
			if f.IsList() {
				lists = append(lists, f)
			}
		}
		if len(lists) > 0 {
			continue
		}
		hops++
		c = nil
		for _, f := range fields {
			if f.Kind == schema.KindRelation || f.Kind == schema.KindRelations {
				c = s.reg.Collection(f.Target)
				break
			}
		}
	}
	return hops
}

// itemFields returns the sub-fields named name inside the items of the list
// fields lists, whose path is at: every block type's that has one. The
// problem says when no item has it, or when block types give the name to
// fields that point at different things.
func itemFields(lists []*schema.Field, at, name string) ([]*schema.Field, string) {
	var fields []*schema.Field
	for _, l := range lists {
		fields = append(fields, l.SubFields(name)...)
	}
	if len(fields) == 0 {
		return nil, fmt.Sprintf("There is no field %s in the items of %s.", name, at)
	}
	first := fields[0]
	for _, other := range fields[1:] {
		if other.IsList() != first.IsList() || refTarget(other) != refTarget(first) || (other.IsList() && other.Kind != first.Kind) {
			return nil, fmt.Sprintf("%s.%s means different things in different block types, so it cannot be expanded. Rename one of them.", at, name)
		}
	}
	return fields, ""
}

// exampleItemField names a field inside the items of list field f that
// could be expanded, for an error message.
func exampleItemField(f *schema.Field) string {
	var fields []*schema.Field
	if f.Kind == schema.KindGroup {
		fields = f.Fields
	}
	for _, b := range f.Blocks {
		fields = append(fields, b.Fields...)
	}
	for _, sf := range fields {
		switch sf.Kind {
		case schema.KindRelation, schema.KindRelations, schema.KindMedia:
			return sf.Name
		}
	}
	return "image"
}

// linkedIDs returns the IDs a relation, many-to-many or media value holds.
// A version snapshot holds a many-to-many value as a list of any.
func linkedIDs(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	case []any:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			if id, ok := item.(string); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	return nil
}

// mediaSummaries returns the media items with these IDs as an expanded
// media field shows them, by ID, with their alt text and caption as a read
// through view gives them.
func (s *Store) mediaSummaries(ctx context.Context, ids []string, fields map[string]bool, view *localeView) (map[string]Record, error) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	out := map[string]Record{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []mediaRow
	if err := db.Table(MediaTable).WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	texts, err := s.textsOf(ctx, rows, view)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		item := s.mediaBase(ctx, r)
		s.localizeMedia(item, r, texts, view)
		summary := Record{}
		for _, key := range MediaSummaryFields {
			if fields == nil || fields[key] || key == "id" {
				summary[key] = item[key]
			}
		}
		out[r.ID] = summary
	}
	return out, nil
}
