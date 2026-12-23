package store

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Page trees (ADR 0040, section 2). A record of a collection with Tree has
// a path made of its ancestors' slugs and its own ("/about/team"). Paths
// are derived data, kept in a table of their own like the references
// index: one row per record, copy (working or published) and locale. A
// write that changes a record's slug or parent rewrites the rows of the
// record and all its descendants in the same transaction, for the copy
// that changed; the descendants get no versions, because their content did
// not change. RebuildPaths fills the table again from the records.

// PathsTable holds the paths of the records of tree collections.
var PathsTable = brand.Table("paths")

// PathsMigration creates the paths table.
var PathsMigration = db.Migration{
	Name: "2026_12_09_000010_create_pannier_paths_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, PathsTable, func(table *lschema.Blueprint) {
			table.String("collection").Length(63)
			table.UUID("record_id")
			// Working and published copies apart (ADR 0024). A collection
			// without drafts has working rows only, which are public.
			table.Boolean("published")
			// A locale's code, with the slug resolved with fallback, or ""
			// for a collection without localized fields, which has one path
			// in every locale.
			table.String("locale").Length(35)
			table.UUID("parent_id").Nullable()
			// 1 for a page at the top of the tree.
			table.Integer("depth")
			// The ancestors' IDs, root first, as a JSON array.
			table.Text("ancestors")
			// "/about/team": the slugs, percent-encoded, each after a /.
			table.String("path").Length(1000)
			table.Unique("collection", "published", "locale", "path")
			table.Index("collection", "published", "parent_id")
			table.Index("collection", "record_id")
		})
	},
}

// PathMove is a record of a tree collection whose public paths a write
// changed: the record written, or one of its descendants. Paths are by
// locale code, "" for a collection without localized fields; a locale in
// which the record has no path is left out.
type PathMove struct {
	ID     string
	Before map[string]string
	After  map[string]string
}

// pathRow is one row of the paths table.
type pathRow struct {
	RecordID  string  `db:"record_id"`
	Locale    string  `db:"locale"`
	ParentID  *string `db:"parent_id"`
	Depth     int64   `db:"depth"`
	Ancestors string  `db:"ancestors"`
	Path      string  `db:"path"`
}

func (r pathRow) parent() string {
	if r.ParentID == nil {
		return ""
	}
	return strings.ToLower(*r.ParentID)
}

func (r pathRow) ancestors() []string {
	var ids []string
	_ = json.Unmarshal([]byte(r.Ancestors), &ids)
	return ids
}

// same reports whether two rows say the same thing.
func (r pathRow) same(o pathRow) bool {
	return r.Locale == o.Locale && r.parent() == o.parent() && r.Depth == o.Depth && r.Ancestors == o.Ancestors && r.Path == o.Path
}

// pathLocales returns the locales c's records have paths in: every locale
// for a collection with localized fields, else "" alone.
func (s *Store) pathLocales(c *schema.Collection) []string {
	if c.IsLocalized() && len(s.reg.Locales()) > 0 {
		return s.reg.LocaleCodes()
	}
	return []string{""}
}

// pathLocale returns the locale of the paths a read in code finds.
func (s *Store) pathLocale(c *schema.Collection, code string) string {
	if !c.IsLocalized() || len(s.reg.Locales()) == 0 {
		return ""
	}
	if code == "" {
		return s.reg.DefaultLocale()
	}
	return code
}

// JoinPath appends a slug to a parent's path ("" at the top of the tree),
// as the paths table holds it.
func JoinPath(parent, slug string) string {
	return parent + "/" + url.PathEscape(slug)
}

// NormalizePath returns a path as the paths table holds it: a leading
// slash, no trailing one, each segment percent-encoded once, so
// "/about/caf%C3%A9", "/about/café" and "about/café/" are the same path.
func NormalizePath(path string) string {
	var b strings.Builder
	for _, seg := range strings.Split(path, "/") {
		if seg == "" {
			continue
		}
		if plain, err := url.PathUnescape(seg); err == nil {
			seg = plain
		}
		b.WriteString("/" + url.PathEscape(seg))
	}
	return b.String()
}

// --- Keeping the table up to date -------------------------------------------

// syncTree rewrites the paths of the record a write changed and of its
// descendants, for the copies the write changed, and records on e the
// public paths that moved. It runs in the write's transaction, before the
// BeforeCommit hooks.
func (s *Store) syncTree(ctx context.Context, e *Event) error {
	c := e.Collection
	if c == nil || !c.Tree || e.Schedule != nil || e.ID == "" {
		return nil
	}
	var srcs []source
	switch e.Op {
	case version.Created, version.Updated:
		srcs = []source{working(c)}
	case version.Published, version.Unpublished:
		srcs = []source{published(c)}
	case version.Deleted:
		srcs = copiesOf(c)
	}
	for _, src := range srcs {
		moves, err := s.syncPaths(ctx, src, e.ID)
		if err != nil {
			return err
		}
		if src.published || !c.Drafts {
			e.Moves = append(e.Moves, moves...)
		}
	}
	return nil
}

// treeNode is a record of a tree as the paths are built from it.
type treeNode struct {
	ID     string  `db:"id"`
	Parent *string `db:"parent"`
}

func (n treeNode) parent() string {
	if n.Parent == nil {
		return ""
	}
	return strings.ToLower(*n.Parent)
}

// subtree is a record and its descendants in one copy, in breadth-first
// order, so every record comes after its parent.
type subtree struct {
	order    []string
	parentOf map[string]string
	// height is how many levels it has: 1 for a record without children.
	height int
}

// readSubtree reads the descendants of the records roots in src, level by
// level: one query per level, not per record. A record met twice (a cycle
// written outside Pannier) is not followed again.
func readSubtree(ctx context.Context, src source, roots []string, parentOf map[string]string) (subtree, error) {
	t := subtree{parentOf: parentOf}
	seen := map[string]bool{}
	level := slices.Clone(roots)
	for _, id := range level {
		seen[id] = true
	}
	for len(level) > 0 {
		t.order = append(t.order, level...)
		t.height++
		var next []string
		for chunk := range slices.Chunk(level, 500) {
			var rows []treeNode
			if err := db.Table(src.table).Select("id", schema.ParentField).WhereIn(schema.ParentField, chunk).OrderBy("id").GetInto(ctx, &rows); err != nil {
				return subtree{}, err
			}
			for _, r := range rows {
				id := strings.ToLower(r.ID)
				if seen[id] {
					continue
				}
				seen[id] = true
				t.parentOf[id] = r.parent()
				next = append(next, id)
			}
		}
		level = next
	}
	return t, nil
}

// treeSlugs returns the slugs of the records ids of src in locale code,
// resolved with fallback as a read in that locale resolves them. Records
// not in src, or without a slug there, are left out.
func (s *Store) treeSlugs(ctx context.Context, src source, code string, ids []string) (map[string]string, error) {
	slug := src.c.TreeSlug()
	out := map[string]string{}
	if slug == nil {
		return out, nil
	}
	view, err := s.viewOf(code, true)
	if err != nil {
		return nil, err
	}
	in := src.in(view)
	for chunk := range slices.Chunk(ids, 500) {
		rows, err := valueRows(ctx, in.from().Select("id", slug.Name+" as tree_slug").WhereIn("id", chunk), "tree_slug", "id")
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.value != nil && strings.TrimSpace(*r.value) != "" {
				out[strings.ToLower(r.keys[0])] = strings.TrimSpace(*r.value)
			}
		}
	}
	return out, nil
}

// pathRowsOf returns the rows of the records ids of src, by record.
func pathRowsOf(ctx context.Context, src source, ids []string) (map[string][]pathRow, error) {
	out := map[string][]pathRow{}
	for chunk := range slices.Chunk(ids, 500) {
		var rows []pathRow
		err := db.Table(PathsTable).Select("record_id", "locale", "parent_id", "depth", "ancestors", "path").
			WhereEq("collection", src.c.Name).WhereEq("published", src.published).WhereIn("record_id", chunk).
			OrderBy("locale").GetInto(ctx, &rows)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			id := strings.ToLower(r.RecordID)
			out[id] = append(out[id], r)
		}
	}
	return out, nil
}

// buildRows works out the rows of the records of t, top-down, in every
// locale. A record whose parent is outside t takes the parent's rows from
// outside (by parent, then locale); a record without a parent starts at
// the top. A record without a slug in a locale has no path there, and
// neither have its descendants.
func (s *Store) buildRows(ctx context.Context, src source, t subtree, outside map[string]map[string]pathRow) (map[string][]pathRow, error) {
	out := map[string][]pathRow{}
	for _, code := range s.pathLocales(src.c) {
		slugs, err := s.treeSlugs(ctx, src, code, t.order)
		if err != nil {
			return nil, err
		}
		built := map[string]pathRow{}
		for _, id := range t.order {
			slug, ok := slugs[id]
			if !ok {
				continue
			}
			parent := t.parentOf[id]
			row := pathRow{RecordID: id, Locale: code, Depth: 1, Ancestors: "[]", Path: JoinPath("", slug)}
			if parent != "" {
				up, ok := built[parent]
				if !ok {
					up, ok = outside[parent][code]
				}
				if !ok {
					continue
				}
				ancestors, _ := json.Marshal(append(up.ancestors(), parent))
				p := parent
				row.ParentID, row.Depth, row.Ancestors, row.Path = &p, up.Depth+1, string(ancestors), JoinPath(up.Path, slug)
			}
			built[id] = row
			out[id] = append(out[id], row)
		}
	}
	return out, nil
}

// syncPaths rewrites the rows of the record id of src and of its
// descendants there, after a write to it. It refuses a parent that is the
// record itself or one of its descendants, a tree deeper than the
// collection allows, and a path another record has, with an InvalidError
// that rolls the write back. It returns the paths that moved.
func (s *Store) syncPaths(ctx context.Context, src source, id string) ([]PathMove, error) {
	id = strings.ToLower(id)
	var self []treeNode
	if err := db.Table(src.table).Select("id", schema.ParentField).WhereEq("id", id).Limit(1).GetInto(ctx, &self); err != nil {
		return nil, err
	}
	old, err := pathRowsOf(ctx, src, []string{id})
	if err != nil {
		return nil, err
	}
	parent := ""
	if len(self) == 1 {
		parent = self[0].parent()
	}
	outside := map[string]map[string]pathRow{}
	if parent != "" {
		rows, err := pathRowsOf(ctx, src, []string{parent})
		if err != nil {
			return nil, err
		}
		outside[parent] = map[string]pathRow{}
		for _, r := range rows[parent] {
			outside[parent][r.Locale] = r
		}
	}
	moved := len(self) == 1 && parent != "" && (len(old[id]) == 0 || old[id][0].parent() != parent)
	if len(self) == 1 && !moved {
		// A save that leaves the record's own rows as they were leaves its
		// descendants' too: theirs are made of its rows and their slugs.
		rows, err := s.buildRows(ctx, src, subtree{order: []string{id}, parentOf: map[string]string{id: parent}, height: 1}, outside)
		if err != nil {
			return nil, err
		}
		if sameRows(old[id], rows[id]) {
			return nil, nil
		}
	}

	t, err := readSubtree(ctx, src, []string{id}, map[string]string{id: parent})
	if err != nil {
		return nil, err
	}
	if moved {
		if err := s.checkPlace(ctx, src, id, parent, t.height); err != nil {
			return nil, err
		}
	}
	next := map[string][]pathRow{}
	if len(self) == 1 {
		if next, err = s.buildRows(ctx, src, t, outside); err != nil {
			return nil, err
		}
	}
	// Gone from this copy (deleted, unpublished), neither it nor its
	// descendants have a path here any more: next is empty.
	before, err := pathRowsOf(ctx, src, t.order)
	if err != nil {
		return nil, err
	}
	if err := s.checkClashes(ctx, src, t, next); err != nil {
		return nil, err
	}
	var changed []string
	var moves []PathMove
	for _, d := range t.order {
		if sameRows(before[d], next[d]) {
			continue
		}
		changed = append(changed, d)
		if m, ok := pathMove(d, before[d], next[d]); ok {
			moves = append(moves, m)
		}
	}
	if err := deletePathRows(ctx, src, changed); err != nil {
		return nil, err
	}
	var rows []pathRow
	for _, d := range changed {
		rows = append(rows, next[d]...)
	}
	return moves, insertPathRows(ctx, src, rows)
}

// sameRows reports whether two lists of a record's rows, each in order of
// locale, say the same thing.
func sameRows(a, b []pathRow) bool {
	if len(a) != len(b) {
		return false
	}
	slices.SortFunc(a, func(x, y pathRow) int { return strings.Compare(x.Locale, y.Locale) })
	slices.SortFunc(b, func(x, y pathRow) int { return strings.Compare(x.Locale, y.Locale) })
	for i := range a {
		if !a[i].same(b[i]) {
			return false
		}
	}
	return true
}

// pathMove returns the move of a record whose rows were before and are
// after, when a path changed.
func pathMove(id string, before, after []pathRow) (PathMove, bool) {
	m := PathMove{ID: id, Before: map[string]string{}, After: map[string]string{}}
	for _, r := range before {
		m.Before[r.Locale] = r.Path
	}
	for _, r := range after {
		m.After[r.Locale] = r.Path
	}
	return m, !maps.Equal(m.Before, m.After)
}

// checkPlace refuses to put the record id under parent when parent is the
// record itself or one of its descendants, or when its subtree, height
// levels deep, would go deeper than the collection allows. It walks up
// from parent, one query per level.
func (s *Store) checkPlace(ctx context.Context, src source, id, parent string, height int) error {
	c := src.c
	if parent == id {
		return invalidField(schema.ParentField, i18n.M("server.tree.self", "document", c.SingularLabel().InSentence()))
	}
	depth := 1
	for at, steps := parent, 0; at != "" && steps <= schema.MaxTreeDepth+1; steps++ {
		if at == id {
			titles, err := s.titles(ctx, c, []string{id, parent})
			if err != nil {
				return err
			}
			return invalidField(schema.ParentField, i18n.M("server.tree.cycle", "title", titles[id], "parent", titles[parent]))
		}
		var rows []treeNode
		if err := db.Table(src.table).Select("id", schema.ParentField).WhereEq("id", at).Limit(1).GetInto(ctx, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			// Not in this copy: the record has no path here, whatever
			// its depth.
			return nil
		}
		depth++
		at = rows[0].parent()
	}
	if depth+height-1 > c.Depth() {
		return invalidField(schema.ParentField, i18n.M("server.tree.depth", "collection", c.PluralLabel(), "count", c.Depth()))
	}
	return nil
}

// checkClashes refuses rows that would give a path another record has, in
// either copy, as unique values are checked (so publishing never meets a
// clash it could have been told about on save), or that the subtree itself
// would hold twice.
func (s *Store) checkClashes(ctx context.Context, src source, t subtree, next map[string][]pathRow) error {
	c := src.c
	inTree := map[string]bool{}
	for _, id := range t.order {
		inTree[id] = true
	}
	byLocale := map[string]map[string]string{} // locale → path → record
	for _, id := range t.order {
		for _, r := range next[id] {
			if byLocale[r.Locale] == nil {
				byLocale[r.Locale] = map[string]string{}
			}
			if other, ok := byLocale[r.Locale][r.Path]; ok && other != id {
				return s.clash(ctx, c, r, other)
			}
			byLocale[r.Locale][r.Path] = id
		}
	}
	for _, code := range slices.Sorted(maps.Keys(byLocale)) {
		paths := slices.Sorted(maps.Keys(byLocale[code]))
		for chunk := range slices.Chunk(paths, 500) {
			var rows []pathRow
			err := db.Table(PathsTable).Select("record_id", "locale", "parent_id", "depth", "ancestors", "path").
				WhereEq("collection", c.Name).WhereEq("locale", code).WhereIn("path", chunk).
				OrderBy("path").GetInto(ctx, &rows)
			if err != nil {
				return err
			}
			for _, r := range rows {
				if other := strings.ToLower(r.RecordID); !inTree[other] {
					return s.clash(ctx, c, r, other)
				}
			}
		}
	}
	return nil
}

// clash returns the InvalidError for a path, in r's locale, that the record
// other has.
func (s *Store) clash(ctx context.Context, c *schema.Collection, r pathRow, other string) error {
	titles, err := s.titles(ctx, c, []string{other})
	if err != nil {
		return err
	}
	field := schema.ParentField
	if slug := c.TreeSlug(); slug != nil {
		field = slug.Name
	}
	path, _ := url.PathUnescape(r.Path)
	if r.Locale != "" && len(s.reg.Locales()) > 1 {
		return invalidField(field, i18n.M("server.tree.takenIn", "path", path, "title", titles[other], "locale", s.reg.LocaleLabel(r.Locale)))
	}
	return invalidField(field, i18n.M("server.tree.taken", "path", path, "title", titles[other]))
}

// titles returns the titles of the working copies of records of c, in the
// default locale, by ID; a record without one is called by its ID.
func (s *Store) titles(ctx context.Context, c *schema.Collection, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = id
	}
	if c.TitleField == "" {
		return out, nil
	}
	rows, err := valueRows(ctx, db.Table(c.Name).Select("id", c.TitleField+" as tree_title").WhereIn("id", ids), "tree_title", "id")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.value != nil && *r.value != "" {
			out[strings.ToLower(r.keys[0])] = *r.value
		}
	}
	return out, nil
}

func deletePathRows(ctx context.Context, src source, ids []string) error {
	for chunk := range slices.Chunk(ids, 500) {
		_, err := db.Table(PathsTable).WhereEq("collection", src.c.Name).WhereEq("published", src.published).
			WhereIn("record_id", chunk).Delete(ctx)
		if err != nil {
			return err
		}
	}
	return nil
}

func insertPathRows(ctx context.Context, src source, rows []pathRow) error {
	values := make([]db.Values, len(rows))
	for i, r := range rows {
		var parent any
		if r.ParentID != nil {
			parent = *r.ParentID
		}
		values[i] = db.Values{
			"collection": src.c.Name, "record_id": r.RecordID, "published": src.published, "locale": r.Locale,
			"parent_id": parent, "depth": r.Depth, "ancestors": r.Ancestors, "path": r.Path,
		}
	}
	for chunk := range slices.Chunk(values, 200) {
		if err := db.Table(PathsTable).Insert(ctx, chunk...); err != nil {
			return err
		}
	}
	return nil
}

// RebuildPaths fills the paths table again from the records of every tree
// collection, working and published copies, and returns how many paths it
// holds. Pannier keeps the table up to date by itself; run this
// (pannier:doctor --fix does) after writing to collection tables outside
// Pannier.
func RebuildPaths(ctx context.Context, reg *schema.Registry) (int, error) {
	s := New(reg)
	total := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Table(PathsTable).Delete(ctx); err != nil {
			return err
		}
		for _, c := range reg.Collections() {
			n, err := s.rebuildTree(ctx, c)
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	})
	return total, err
}

// rebuildTree fills the paths of c's records again, and returns how many
// there are.
func (s *Store) rebuildTree(ctx context.Context, c *schema.Collection) (int, error) {
	if _, err := db.Table(PathsTable).WhereEq("collection", c.Name).Delete(ctx); err != nil {
		return 0, err
	}
	if !c.Tree {
		return 0, nil
	}
	total := 0
	for _, src := range copiesOf(c) {
		if ok, err := lschema.HasTable(ctx, src.table); err != nil || !ok {
			if err != nil {
				return 0, err
			}
			continue
		}
		roots, err := db.Table(src.table).WhereNull(schema.ParentField).OrderBy("id").Pluck[string](ctx, "id")
		if err != nil {
			return 0, err
		}
		parentOf := map[string]string{}
		for i, id := range roots {
			roots[i] = strings.ToLower(id)
			parentOf[roots[i]] = ""
		}
		t, err := readSubtree(ctx, src, roots, parentOf)
		if err != nil {
			return 0, err
		}
		built, err := s.buildRows(ctx, src, t, nil)
		if err != nil {
			return 0, err
		}
		var rows []pathRow
		seen := map[[2]string]bool{}
		for _, id := range t.order {
			for _, r := range built[id] {
				// Two records at one path (written outside Pannier): the
				// first in the tree's order keeps it.
				if key := [2]string{r.Locale, r.Path}; !seen[key] {
					seen[key] = true
					rows = append(rows, r)
				}
			}
		}
		if err := insertPathRows(ctx, src, rows); err != nil {
			return 0, err
		}
		total += len(rows)
	}
	return total, nil
}

// rebuildPathsStep is the plan step that fills the paths of c again, after
// steps that changed its tables or made it a tree.
func rebuildPathsStep(reg *schema.Registry, c *schema.Collection) Step {
	summary := "Update the paths of the pages in " + c.Name
	if !c.Tree {
		summary = "Remove the paths of " + c.Name + ", which is no longer a tree"
	}
	return Step{
		Risk:    Safe,
		Summary: summary,
		apply: func(ctx context.Context) error {
			_, err := New(reg).rebuildTree(ctx, c)
			return err
		},
	}
}

// --- Reading -----------------------------------------------------------------

// withPaths sets _path on records of a tree collection, read through sh:
// the path in the read's copy and locale, or nil; with every locale
// (locale=*), an object by locale. One query for the page of records.
func (s *Store) withPaths(ctx context.Context, sh *shape, records []Record) error {
	c := sh.c
	if c == nil || !c.Tree || len(records) == 0 || (sh.fields != nil && !sh.fields[schema.PathKey]) {
		return nil
	}
	ids := make([]string, 0, len(records))
	for _, r := range records {
		if id, ok := r["id"].(string); ok {
			ids = append(ids, strings.ToLower(id))
		}
	}
	rows, err := pathRowsOf(ctx, sh.src, ids)
	if err != nil {
		return err
	}
	all := sh.src.view.all()
	code := s.pathLocale(c, s.viewCode(sh.src.view))
	for _, r := range records {
		id, _ := r["id"].(string)
		mine := rows[strings.ToLower(id)]
		if all {
			byLocale := map[string]any{}
			for _, l := range s.pathLocales(c) {
				byLocale[cmpOr(l, s.reg.DefaultLocale())] = nil
			}
			for _, row := range mine {
				byLocale[cmpOr(row.Locale, s.reg.DefaultLocale())] = row.Path
			}
			r[schema.PathKey] = byLocale
			continue
		}
		r[schema.PathKey] = nil
		for _, row := range mine {
			if row.Locale == code {
				r[schema.PathKey] = row.Path
			}
		}
	}
	return nil
}

// TreePath is a record's place in a tree, as Ancestors returns it.
type TreePath struct {
	// Path is the record's path, "" when it has none.
	Path string
	// Ancestors are the IDs of the records above it, root first.
	Ancestors []string
}

// Paths returns the places of records of a tree collection in one copy
// (published unless draft) and locale (as a read in it; "" for the
// default), by ID: one query. A record without a path there is left out.
// It does not check permissions: the caller has read the records.
func (s *Store) Paths(ctx context.Context, collection string, draft bool, locale string, ids []string) (map[string]TreePath, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, ErrUnknownCollection
	}
	out := map[string]TreePath{}
	if !c.Tree || len(ids) == 0 {
		return out, nil
	}
	lower := make([]string, len(ids))
	for i, id := range ids {
		lower[i] = strings.ToLower(id)
	}
	rows, err := pathRowsOf(ctx, readSource(c, draft), lower)
	if err != nil {
		return nil, err
	}
	code := s.pathLocale(c, locale)
	for _, id := range ids {
		for _, r := range rows[strings.ToLower(id)] {
			if r.Locale == code {
				out[id] = TreePath{Path: r.Path, Ancestors: r.ancestors()}
			}
		}
	}
	return out, nil
}

// AtPath returns the record of a tree collection at path, read as Get reads
// it with opts: in their copy (published unless Draft) and locale. The path
// is normalised (NormalizePath), so a router's decoded path works as well
// as an encoded one. A path no record has is ErrNotFound.
func (s *Store) AtPath(ctx context.Context, p access.Principal, collection, path string, opts ...ReadOptions) (Record, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, ErrUnknownCollection
	}
	var o ReadOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	dec := s.decisions(p, o.Draft)
	if _, err := dec.allowRead(ctx, c.Name); err != nil {
		return nil, err
	}
	if !c.Tree {
		return nil, ErrNotFound
	}
	if _, err := s.viewOf(o.Locale, true); err != nil {
		return nil, err
	}
	ids, err := db.Table(PathsTable).WhereEq("collection", c.Name).WhereEq("published", readSource(c, o.Draft).published).
		WhereEq("locale", s.pathLocale(c, o.Locale)).WhereEq("path", NormalizePath(path)).Limit(1).Pluck[string](ctx, "record_id")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, ErrNotFound
	}
	return s.Get(ctx, p, collection, strings.ToLower(ids[0]), opts...)
}

// pathFilter answers filter[_path][eq|starts|null] from the paths table.
func (s *Store) pathFilter(src source, q *db.Query, op string, values []string) (*db.Query, string) {
	c := src.c
	rows := func() *db.Query {
		return db.Table(PathsTable).Select("record_id").WhereEq("collection", c.Name).
			WhereEq("published", src.published).WhereEq("locale", s.pathLocale(c, s.viewCode(src.view)))
	}
	switch op {
	case "eq", "starts":
		if len(values) != 1 {
			return nil, "This filter takes one value."
		}
		if op == "eq" {
			return q.WhereIn("id", rows().WhereEq("path", NormalizePath(values[0]))), ""
		}
		prefix := NormalizePath(values[0])
		if strings.HasSuffix(values[0], "/") {
			prefix += "/"
		}
		return q.WhereIn("id", whereLike(rows(), escapeLike(prefix)+"%", "path")), ""
	case "null":
		if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			return nil, "This filter takes true or false."
		}
		if values[0] == "true" {
			return q.WhereNotIn("id", rows()), ""
		}
		return q.WhereIn("id", rows()), ""
	}
	return nil, "The " + op + " operator cannot be used on _path. Use one of: eq, starts, null."
}

// --- What the admin shows -----------------------------------------------------

// TreeNode is a record as the admin's tree view lists it.
type TreeNode struct {
	ID     string `json:"id"`
	Title  any    `json:"title"`
	Path   any    `json:"path"`
	Status string `json:"status,omitempty"`
	// Children counts the records directly under it that the reader sees:
	// those it reaches, and placeholders.
	Children int `json:"children"`
	// Unreachable marks a placeholder (ADR 0043): a record the reader
	// cannot open, shown with no title, path or status only because records
	// the reader may open are under it, so they keep their place.
	Unreachable bool `json:"unreachable,omitempty"`
}

// TreeChildren lists the working copies of the records of a tree
// collection directly under parent ("" for the top of the tree), by
// title, at most limit from offset, and how many there are. Titles and
// paths are in locale. It needs the preview action (read for a collection
// without drafts).
//
// A reader who reaches only their own records there (ADR 0043) sees those,
// and a placeholder for each record they cannot open that has some of
// theirs under it, so a page keeps its place under a parent that is
// someone else's. Placeholders come first under their parent.
func (s *Store) TreeChildren(ctx context.Context, p access.Principal, collection, parent, locale string, limit, offset int) ([]TreeNode, int, error) {
	filter := Filter{Path: schema.ParentField, Op: "null", Values: []string{"true"}}
	if parent != "" {
		filter = Filter{Path: schema.ParentField, Values: []string{parent}}
	}
	c := s.reg.Collection(collection)
	if c == nil || !c.Tree {
		return nil, 0, ErrUnknownCollection
	}
	_, rule, err := s.reach(ctx, p, historyAction(c), c.Name)
	if err != nil {
		return nil, 0, err
	}
	placeholders := map[string]string{}
	if rule != nil {
		if placeholders, err = treePlaceholders(ctx, c, rule); err != nil {
			return nil, 0, err
		}
	}
	var here []string
	for id, under := range placeholders {
		if under == strings.ToLower(parent) {
			here = append(here, id)
		}
	}
	slices.Sort(here)
	offset, limit = max(offset, 0), max(limit, 1)
	nodes := []TreeNode{}
	for _, id := range here[min(offset, len(here)):min(offset+limit, len(here))] {
		nodes = append(nodes, TreeNode{ID: id, Unreachable: true})
	}

	fields := []string{"id", schema.PathKey}
	sort := "id"
	if c.TitleField != "" {
		fields, sort = append(fields, c.TitleField), c.TitleField
	}
	// The reader's records follow the placeholders: the list's own offset
	// and limit are what is left of the page.
	room := limit - len(nodes)
	page, err := s.List(ctx, p, collection, ListOptions{
		Filters: []Filter{filter}, Draft: true, Locale: locale, Fields: fields, Sort: sort,
		Limit: max(room, 1), Offset: max(offset-len(here), 0),
	})
	if err != nil {
		return nil, 0, err
	}
	items := page.Items
	if room <= 0 {
		items = nil
	}
	for _, r := range items {
		n := TreeNode{ID: r["id"].(string), Path: r[schema.PathKey]}
		if c.TitleField != "" {
			n.Title = r[c.TitleField]
		}
		if st, ok := r[StatusKey].(string); ok {
			n.Status = st
		}
		nodes = append(nodes, n)
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.ID
	}
	counts := map[string]int{}
	for chunk := range slices.Chunk(ids, 500) {
		parents, err := rule.where(db.Table(c.Name), c.Name).WhereIn(schema.ParentField, chunk).Pluck[string](ctx, schema.ParentField)
		if err != nil {
			return nil, 0, err
		}
		for _, id := range parents {
			counts[strings.ToLower(id)]++
		}
	}
	for _, under := range placeholders {
		counts[under]++
	}
	for i := range nodes {
		nodes[i].Children = counts[strings.ToLower(nodes[i].ID)]
	}
	return nodes, page.Total + len(here), nil
}

// treePlaceholders returns the records of a tree collection that rule does
// not reach but that have records it reaches somewhere under them, each
// with its parent ("" at the top): what the tree view shows as
// placeholders (ADR 0043). It walks up from the parents of the reached
// records, one query per level.
func treePlaceholders(ctx context.Context, c *schema.Collection, rule *recordRule) (map[string]string, error) {
	out := map[string]string{}
	parents, err := rule.where(db.Table(c.Name), c.Name).WhereNotNull(schema.ParentField).Distinct().
		Pluck[string](ctx, schema.ParentField)
	if err != nil {
		return nil, err
	}
	frontier := make([]string, 0, len(parents))
	for _, id := range parents {
		frontier = append(frontier, strings.ToLower(id))
	}
	for steps := 0; len(frontier) > 0 && steps <= schema.MaxTreeDepth+1; steps++ {
		var next []string
		for chunk := range slices.Chunk(frontier, 500) {
			var rows []struct {
				ID     string  `db:"id"`
				Parent *string `db:"parent"`
			}
			if err := db.Table(c.Name).Select("id", schema.ParentField).WhereIn("id", chunk).GetInto(ctx, &rows); err != nil {
				return nil, err
			}
			// The rule decides in SQL, as for the list itself, so an
			// application's rule on any field agrees (ADR 0043).
			reachedIDs, err := rule.where(db.Table(c.Name), c.Name).WhereIn(c.Name+".id", chunk).Pluck[string](ctx, "id")
			if err != nil {
				return nil, err
			}
			reached := map[string]bool{}
			for _, id := range reachedIDs {
				reached[strings.ToLower(id)] = true
			}
			for _, row := range rows {
				id := strings.ToLower(row.ID)
				// A record the rule reaches is listed as itself; its own
				// parent is among parents already.
				if _, seen := out[id]; seen || reached[id] {
					continue
				}
				up := treeNode{Parent: row.Parent}.parent()
				out[id] = up
				if up != "" {
					next = append(next, up)
				}
			}
		}
		frontier = next
	}
	return out, nil
}

// TreeRecord is a record of a tree as the admin names it.
type TreeRecord struct {
	ID    string `json:"id"`
	Title any    `json:"title"`
	// Published says whether it has a published copy.
	Published bool `json:"published"`
}

// TreePlace is what the admin's editor shows about a record's place in a
// tree: its ancestors (for the breadcrumbs, and the publish dialog's
// warning about those not published), its descendants (which the parent
// picker leaves out), and how many of them are published (which the
// unpublish dialog warns about).
type TreePlace struct {
	Ancestors   []TreeRecord `json:"ancestors"`
	Descendants []string     `json:"descendants"`
	// PublishedBelow counts the published records under it whose published
	// path goes through it: unpublishing it takes them off the site.
	PublishedBelow int `json:"published_below"`
}

// Place returns where the working copy of a record of a tree collection
// sits. Titles are in locale. It needs the preview action.
func (s *Store) Place(ctx context.Context, p access.Principal, collection, id, locale string) (TreePlace, error) {
	dec := s.decisions(p, true)
	c, _, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return TreePlace{}, err
	}
	if looksLikeUUID(id) {
		if err := s.reachesRecord(ctx, c, dec.rules[c.Name], strings.ToLower(id)); err != nil {
			return TreePlace{}, err
		}
	}
	place := TreePlace{Ancestors: []TreeRecord{}, Descendants: []string{}}
	if !c.Tree {
		return place, nil
	}
	id = strings.ToLower(id)
	// Walk up the working copies: a record without a path (no slug yet)
	// still has ancestors.
	var up []string
	at := id
	for steps := 0; steps <= schema.MaxTreeDepth+1; steps++ {
		var rows []treeNode
		if err := db.Table(c.Name).Select("id", schema.ParentField).WhereEq("id", at).Limit(1).GetInto(ctx, &rows); err != nil {
			return TreePlace{}, err
		}
		if len(rows) == 0 || rows[0].parent() == "" || slices.Contains(up, rows[0].parent()) || rows[0].parent() == id {
			break
		}
		at = rows[0].parent()
		up = append(up, at)
	}
	slices.Reverse(up)
	if len(up) > 0 {
		fields := []string{"id"}
		if c.TitleField != "" {
			fields = append(fields, c.TitleField)
		}
		page, err := s.List(ctx, p, collection, ListOptions{Filters: []Filter{{Path: "id", Op: "in", Values: up}}, Draft: true, Locale: locale, Fields: fields, Limit: 100})
		if err != nil {
			return TreePlace{}, err
		}
		byID := map[string]Record{}
		for _, r := range page.Items {
			byID[strings.ToLower(r["id"].(string))] = r
		}
		for _, a := range up {
			r := byID[a]
			if r == nil {
				continue
			}
			tr := TreeRecord{ID: a, Published: !c.Drafts || r[PublishedVersionKey] != nil}
			if st, ok := r[StatusKey].(string); ok {
				tr.Published = st != StatusDraft
			}
			if c.TitleField != "" {
				tr.Title = r[c.TitleField]
			}
			place.Ancestors = append(place.Ancestors, tr)
		}
	}
	below, err := readSubtree(ctx, working(c), []string{id}, map[string]string{id: ""})
	if err != nil {
		return TreePlace{}, err
	}
	place.Descendants = append(place.Descendants, below.order[1:]...)
	if c.Drafts {
		pub, err := readSubtree(ctx, published(c), []string{id}, map[string]string{id: ""})
		if err != nil {
			return TreePlace{}, err
		}
		// Those with a published path now; the record's own row says
		// whether there is one.
		rows, err := pathRowsOf(ctx, published(c), pub.order)
		if err != nil {
			return TreePlace{}, err
		}
		for _, d := range pub.order[1:] {
			if len(rows[d]) > 0 {
				place.PublishedBelow++
			}
		}
	}
	return place, nil
}

// pathsStep returns the step that fills c's paths again, or nil: after
// changes to c's tables (changed), when c became a tree and has records but
// no paths yet, or when c is no longer a tree and still has paths.
func pathsStep(ctx context.Context, reg *schema.Registry, c *schema.Collection, changed bool, have map[string]bool) (*Step, error) {
	indexed, err := db.Table(PathsTable).WhereEq("collection", c.Name).Exists(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case !c.Tree && !indexed:
		return nil, nil
	case c.Tree && !changed && !indexed && have[c.Name]:
		any, err := db.Table(c.Name).Exists(ctx)
		if err != nil || !any {
			return nil, err
		}
	case c.Tree && !changed:
		return nil, nil
	}
	step := rebuildPathsStep(reg, c)
	return &step, nil
}
