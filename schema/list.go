package schema

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/richtext"
)

// Groups and blocks (ADR 0025) are lists of items stored in one JSON column.
// A group's items all have the same sub-fields; a blocks field's items are
// each one of several block types. Every item has a "_key", a short random
// ID Pannier gives it and keeps across saves, and a block also has a "_type".

// Block is one shape a blocks field's items can take, such as a hero or a
// gallery. Declare it once and use it in several fields: it is one type in
// the generated TypeScript, named after it ("HeroBlock").
type Block struct {
	// Name identifies the block type in each item's "_type". It must be
	// snake_case, and two different blocks may not share it.
	Name string
	// Label is what editors see in the menu of block types. It defaults to
	// Name in sentence case.
	Label string
	// Help is an optional sentence shown with the block in the admin.
	Help string
	// Preview is an optional image (PNG, JPEG, WebP or SVG) of what the
	// block looks like, shown to editors in the admin's block picker. It is
	// a URL your application serves: an absolute http(s) URL, a path from the
	// site root ("/previews/hero.svg"), or a relative path, which the admin
	// reads as relative to the site root and never to the admin. A data: URL
	// is refused. Admin only: it is not in the API or the generated code.
	Preview string
	// Fields lists the block's sub-fields, in the order editors see them.
	// A block may have none, such as a divider.
	Fields []*Field
	// RenamedFrom names the block type's previous name, so the migration
	// planner rewrites the stored items rather than dropping them.
	RenamedFrom string
}

// Field returns the block's sub-field with the given name, or nil.
func (b *Block) Field(name string) *Field { return fieldNamed(b.Fields, name) }

// The limits on lists.
const (
	// DefaultMaxItems is how many items a list holds unless MaxItems says
	// otherwise.
	DefaultMaxItems = 100
	// MaxMaxItems is the most MaxItems may allow.
	MaxMaxItems = 1000
	// MaxListBytes is the most JSON one list field may hold: 1 MiB.
	MaxListBytes = 1 << 20
	// KeyField and TypeField are the keys Pannier adds to each item. They
	// start with an underscore, so they never clash with a sub-field.
	KeyField  = "_key"
	TypeField = "_type"
)

// Group returns a repeatable group: a list of items with the same
// sub-fields, such as an FAQ of questions and answers. It holds 100 items
// unless MaxItems says otherwise.
//
//	schema.Group("faq", []*schema.Field{
//		schema.Text("question", schema.Required),
//		schema.RichText("answer"),
//	}, schema.MaxItems(30))
func Group(name string, fields []*Field, options ...Option) *Field {
	f := newField(name, KindGroup, options)
	f.Fields = fields
	return f
}

// Blocks returns a list whose items are each one of the given block types,
// such as the sections of a page. It holds 100 items unless MaxItems says
// otherwise.
func Blocks(name string, blocks []*Block, options ...Option) *Field {
	f := newField(name, KindBlocks, options)
	f.Blocks = blocks
	return f
}

// MinItems makes a group, blocks, multi-select or relations field that has
// items hold at least n. An empty list is governed by Required.
func MinItems(n int) Option { return func(f *Field) { f.MinItems = n } }

// MaxItems lets a group or blocks field hold at most n items, up to 1,000,
// and a multi-select or relations field choose at most n.
func MaxItems(n int) Option { return func(f *Field) { f.MaxItems = n } }

// IsList reports whether f is a group or blocks field, whose value is a
// list of items.
func (f *Field) IsList() bool { return f.Kind == KindGroup || f.Kind == KindBlocks }

// ItemLimit returns how many items a list field may hold.
func (f *Field) ItemLimit() int {
	if f.MaxItems > 0 {
		return f.MaxItems
	}
	return DefaultMaxItems
}

// Block returns the block type of a blocks field with the given name, or nil.
func (f *Field) Block(name string) *Block {
	for _, b := range f.Blocks {
		if b.Name == name {
			return b
		}
	}
	return nil
}

// ItemFieldsOf returns the sub-fields an item of list field f has: the
// group's, or for blocks those of the block type the item names in _type.
// It returns nil and false for a block type f does not have.
func (f *Field) ItemFieldsOf(item map[string]any) ([]*Field, bool) {
	if f.Kind == KindGroup {
		return f.Fields, true
	}
	t, _ := item[TypeField].(string)
	if b := f.Block(t); b != nil {
		return b.Fields, true
	}
	return nil, false
}

// SubFields returns the sub-fields named name in the items of list field
// f: one for a group, and one per block type that has it.
func (f *Field) SubFields(name string) []*Field {
	if f.Kind == KindGroup {
		if sf := fieldNamed(f.Fields, name); sf != nil {
			return []*Field{sf}
		}
		return nil
	}
	var out []*Field
	for _, b := range f.Blocks {
		if sf := b.Field(name); sf != nil {
			out = append(out, sf)
		}
	}
	return out
}

func fieldNamed(fields []*Field, name string) *Field {
	for _, f := range fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// ItemField is a field inside the items of a list field, at any depth.
type ItemField struct {
	// List is the collection's top-level group or blocks field.
	List *Field
	// Path joins the names from the list field down to the sub-field with
	// dots, without item positions or block types: "sections.image".
	Path string
	// Field is the sub-field.
	Field *Field
}

// ItemFields returns every field inside the items of c's lists, at every
// depth, in declaration order. A name that several block types share
// appears once per block type, with the same path.
func (c *Collection) ItemFields() []ItemField {
	var out []ItemField
	for _, f := range c.Fields {
		if f.IsList() {
			out = appendItemFields(out, f, f, f.Name)
		}
	}
	return out
}

func appendItemFields(out []ItemField, top, list *Field, path string) []ItemField {
	add := func(fields []*Field) {
		for _, sf := range fields {
			out = append(out, ItemField{List: top, Path: path + "." + sf.Name, Field: sf})
			if sf.IsList() {
				out = appendItemFields(out, top, sf, path+"."+sf.Name)
			}
		}
	}
	if list.Kind == KindGroup {
		add(list.Fields)
	}
	for _, b := range list.Blocks {
		add(b.Fields)
	}
	return out
}

// ItemReferences returns the relation, many-to-many and media fields
// inside the items of c's lists. The database cannot check the IDs they
// hold, so the store does, and lists them in its reference table.
func (c *Collection) ItemReferences() []ItemField {
	var out []ItemField
	for _, it := range c.ItemFields() {
		switch it.Field.Kind {
		case KindRelation, KindRelations, KindMedia:
			out = append(out, it)
		}
	}
	return out
}

// ImageFields returns the rich text fields of c that allow images, at the
// top level (with a nil List) and inside the items of lists. Their images
// point at the media library, so the store checks and indexes them as it
// does ItemReferences.
func (c *Collection) ImageFields() []ItemField {
	var out []ItemField
	for _, f := range c.Fields {
		if f.Kind == KindRichText && f.Images {
			out = append(out, ItemField{Path: f.Name, Field: f})
		}
	}
	for _, it := range c.ItemFields() {
		if it.Field.Kind == KindRichText && it.Field.Images {
			out = append(out, it)
		}
	}
	return out
}

// WalkItems calls fn for every sub-field value in the items of list field
// f, whose value is v, at every depth, depth first. fn gets the sub-field,
// the item that holds it (which fn may change), the error path with item
// positions ("sections.0.image") and the plain path ("sections.image").
// prefix is f's own path, usually its name. Items of a block type f does not
// have are skipped.
func WalkItems(f *Field, v any, prefix string, fn func(sf *Field, item map[string]any, at, path string)) {
	walkItems(f, v, prefix, prefix, fn)
}

func walkItems(f *Field, v any, at, path string, fn func(sf *Field, item map[string]any, at, path string)) {
	for i, item := range itemMaps(v) {
		fields, ok := f.ItemFieldsOf(item)
		if !ok {
			continue
		}
		itemAt := at + "." + strconv.Itoa(i)
		for _, sf := range fields {
			fn(sf, item, itemAt+"."+sf.Name, path+"."+sf.Name)
			if sf.IsList() {
				walkItems(sf, item[sf.Name], itemAt+"."+sf.Name, path+"."+sf.Name, fn)
			}
		}
	}
}

// itemMaps returns the items of a list value: the []map[string]any that
// validation and reads produce, or the []any that JSON decoding produces.
// Anything that is not an object is left out.
func itemMaps(v any) []map[string]any {
	switch v := v.(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// --- Declaring ---------------------------------------------------------------

// checkList checks a group or blocks field and its sub-fields. depth is
// the number of lists around f: a list may hold one more list, whose items
// hold none.
func (c *Collection) checkList(f *Field, where string, depth int) error {
	if depth > 1 {
		return fmt.Errorf("%s: a list inside a list cannot hold another list; use a collection for deeper content", where)
	}
	if f.Unique || f.Default != nil {
		return fmt.Errorf("%s: a %s field cannot be unique or have a default", where, f.Kind)
	}
	if f.MaxItems < 0 || f.MaxItems > MaxMaxItems {
		return fmt.Errorf("%s: MaxItems must be 1 to %d, not %d", where, MaxMaxItems, f.MaxItems)
	}
	if f.MinItems < 0 || f.MinItems > f.ItemLimit() {
		return fmt.Errorf("%s: MinItems must be 0 to %d, not %d", where, f.ItemLimit(), f.MinItems)
	}
	if f.Kind == KindGroup {
		if len(f.Blocks) > 0 {
			return fmt.Errorf("%s: a group has sub-fields, not blocks", where)
		}
		if len(f.Fields) == 0 {
			return fmt.Errorf("%s: a group needs at least one sub-field", where)
		}
		return c.checkSubFields(f.Fields, where, depth+1)
	}
	if len(f.Fields) > 0 {
		return fmt.Errorf("%s: a blocks field has block types, not sub-fields; put the fields in a schema.Block", where)
	}
	if len(f.Blocks) == 0 {
		return fmt.Errorf("%s: a blocks field needs at least one block type", where)
	}
	seen := map[string]bool{}
	for _, b := range f.Blocks {
		if b == nil {
			return fmt.Errorf("%s: has a nil block", where)
		}
		if !namePattern.MatchString(b.Name) {
			return fmt.Errorf("%s, block %q: name must be snake_case and start with a letter", where, b.Name)
		}
		if seen[b.Name] {
			return fmt.Errorf("%s: block %q is used twice", where, b.Name)
		}
		seen[b.Name] = true
		if b.Label == "" {
			b.Label = humanize(b.Name)
		}
		if err := checkPreview(b.Preview); err != nil {
			return fmt.Errorf("%s, block %q: %w", where, b.Name, err)
		}
		if err := c.checkSubFields(b.Fields, fmt.Sprintf("%s, block %q", where, b.Name), depth+1); err != nil {
			return err
		}
	}
	return nil
}

// checkSubFields checks the sub-fields of an item. depth is the number of
// lists around them.
func (c *Collection) checkSubFields(fields []*Field, where string, depth int) error {
	seen := map[string]bool{}
	for _, sf := range fields {
		if sf == nil {
			return fmt.Errorf("%s: has a nil sub-field", where)
		}
		at := fmt.Sprintf("%s, sub-field %q", where, sf.Name)
		if !namePattern.MatchString(sf.Name) {
			return fmt.Errorf("%s: name must be snake_case and start with a letter", at)
		}
		if seen[sf.Name] {
			return fmt.Errorf("%s: sub-field %q is defined twice", where, sf.Name)
		}
		seen[sf.Name] = true
		if sf.Unique {
			return fmt.Errorf("%s: a sub-field cannot be unique (unique within what?); use a collection for values that must be unique", at)
		}
		if sf.Private {
			return fmt.Errorf("%s: a sub-field cannot be private; make the whole list field private, or move the value to a field of its own", at)
		}
		if err := c.checkFieldIn(sf, at, fields, depth); err != nil {
			return err
		}
	}
	return nil
}

// checkBlockNames refuses two different blocks with the same name: a
// block is one type in the generated code.
func checkBlockNames(collections []*Collection) error {
	seen := map[string]*Block{}
	var visit func(fields []*Field) error
	visit = func(fields []*Field) error {
		for _, f := range fields {
			for _, b := range f.Blocks {
				if other, ok := seen[b.Name]; ok && other != b {
					return fmt.Errorf("two different blocks are called %q; give one another name, or use the same *schema.Block value in both fields", b.Name)
				}
				seen[b.Name] = b
				if err := visit(b.Fields); err != nil {
					return err
				}
			}
			if err := visit(f.Fields); err != nil {
				return err
			}
		}
		return nil
	}
	for _, c := range collections {
		if err := visit(c.Fields); err != nil {
			return err
		}
	}
	return nil
}

// --- Validating --------------------------------------------------------------

// listCheck validates list values, adding every problem to errs under its
// dotted path, such as "sections.0.heading".
type listCheck struct {
	c        *Collection
	required bool
	errs     *i18n.Problems
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// list validates the value of list field f at path. It returns the items
// as stored: nil for an empty top-level list, an empty list for an empty
// nested one. Items with problems are still returned, as far as they could
// be read, so the store can report missing related records at the same
// time.
func (lc *listCheck) list(f *Field, raw any, path string, top bool) any {
	empty := func() any {
		if top {
			return nil
		}
		return []map[string]any{}
	}
	if raw == nil {
		return empty()
	}
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case []map[string]any:
		for _, m := range v {
			items = append(items, m)
		}
	default:
		lc.errs.Add(path, i18n.M("server.list.notList", "field", lc.c.fieldName(f)))
		return empty()
	}
	if len(items) > f.ItemLimit() {
		lc.errs.Add(path, i18n.M("server.list.max", "field", lc.c.fieldName(f), "count", f.ItemLimit()))
		return empty()
	}
	if len(items) == 0 {
		return empty()
	}
	if f.MinItems > 0 && len(items) < f.MinItems {
		lc.errs.Add(path, i18n.M("server.list.min", "field", lc.c.fieldName(f), "count", f.MinItems))
	}

	// Keys sent by the client are kept; new items get one no other item has.
	taken := map[string]bool{}
	for _, raw := range items {
		if m, ok := raw.(map[string]any); ok {
			if key, ok := m[KeyField].(string); ok {
				taken[key] = true
			}
		}
	}
	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(items))
	for i, raw := range items {
		at := path + "." + strconv.Itoa(i)
		m, ok := raw.(map[string]any)
		if !ok {
			lc.errs.Add(at, i18n.M("server.list.notObject", "field", lc.c.fieldName(f)))
			continue
		}
		item := map[string]any{}
		isNew := false
		switch key := m[KeyField].(type) {
		case nil:
			isNew = true
			item[KeyField] = newKey(taken)
		case string:
			switch {
			case !keyPattern.MatchString(key):
				lc.errs.Add(at+"."+KeyField, i18n.M("server.list.keyFormat"))
			case seen[key]:
				lc.errs.Add(at+"."+KeyField, i18n.M("server.list.keyTwice", "field", lc.c.fieldName(f), "key", key))
			}
			seen[key] = true
			item[KeyField] = key
		default:
			lc.errs.Add(at+"."+KeyField, i18n.M("server.list.keyText"))
		}

		fields := f.Fields
		unknown := func(key string) i18n.Message {
			return i18n.M("server.list.unknownItemField", "field", key, "list", lc.c.fieldName(f))
		}
		if f.Kind == KindBlocks {
			t, _ := m[TypeField].(string)
			b := f.Block(t)
			if b == nil {
				names := make([]string, len(f.Blocks))
				for i, b := range f.Blocks {
					names[i] = b.Name
				}
				lc.errs.Add(at+"."+TypeField, i18n.M("server.list.type", "field", lc.c.fieldName(f), "types", strings.Join(names, ", ")))
				continue
			}
			item[TypeField] = b.Name
			fields = b.Fields
			unknown = func(key string) i18n.Message {
				return i18n.M("server.list.unknownBlockField", "field", key, "block", lc.c.BlockLabel(b).InSentence())
			}
		}

		keys := make([]string, 0, len(m))
		for key := range m {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			if key == KeyField || (key == TypeField && f.Kind == KindBlocks) || fieldNamed(fields, key) != nil {
				continue
			}
			lc.errs.Add(at+"."+key, unknown(key))
		}

		for _, sf := range fields {
			raw, present := m[sf.Name]
			if !present && isNew && sf.Default != nil {
				raw = sf.Default
			}
			sp := at + "." + sf.Name
			if sf.IsList() {
				item[sf.Name] = lc.list(sf, raw, sp, false)
				continue
			}
			value, problem := sf.normalize(raw)
			if problem != nil {
				lc.errs.Add(sp, problem.message(lc.c, sf))
				value = nil
			}
			item[sf.Name] = itemValue(sf, value)
		}
		for _, sf := range fields {
			if sf.Kind != KindSlug || sf.Source == "" || item[sf.Name] != nil {
				continue
			}
			if source, ok := item[sf.Source].(string); ok {
				if slug := Slugify(source); slug != "" {
					item[sf.Name] = slug
				}
			}
		}
		if lc.required {
			for _, sf := range fields {
				sp := at + "." + sf.Name
				// Rules check their sub-fields' Required themselves.
				if sf.Required && !sf.HasRules() && isEmpty(item[sf.Name]) && lc.errs.Messages(sp) == nil {
					lc.errs.Add(sp, lc.c.requiredMessage(sf))
				}
			}
		}
		out = append(out, item)
	}
	if top {
		if data, err := json.Marshal(out); err == nil && len(data) > MaxListBytes {
			lc.errs.Add(path, i18n.M("server.list.tooLarge", "field", lc.c.fieldName(f)))
		}
	}
	return out
}

// itemValue is a sub-field's value as an item holds it: as a read returns
// it, so that a stored item and the same item sent again compare equal. A
// many-to-many value is a list, never nil.
func itemValue(f *Field, v any) any {
	if (f.Kind == KindRelations || f.Kind == KindMultiSelect) && v == nil {
		return []string{}
	}
	return v
}

// isEmpty reports whether an item's value counts as left out.
func isEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case []string:
		return len(v) == 0
	case []map[string]any:
		return len(v) == 0
	}
	return false
}

const keyAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// newKey returns a random 8-character item key that taken does not hold,
// and adds it.
func newKey(taken map[string]bool) string {
	for {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		for i := range b {
			b[i] = keyAlphabet[int(b[i])%len(keyAlphabet)]
		}
		if key := string(b); !taken[key] {
			taken[key] = true
			return key
		}
	}
}

// --- Reading -----------------------------------------------------------------

// ReadItems turns a stored list into its items as reads return them: JSON
// text from the database, or what JSON decoding made of a version snapshot.
// It never returns nil.
//
// Stored items follow the schema as it is now: a sub-field or block type
// that says RenamedFrom is read from its old name too, and sub-fields and
// block types that were removed are left out (ADR 0025). Every sub-field
// is present, empty when the item has no value for it. Values are
// converted to the Go types validation gives them: integers as int64, rich
// text as a document, many-to-many as a list of IDs.
func (f *Field) ReadItems(v any) []map[string]any {
	switch s := v.(type) {
	case string:
		v = decodeJSON([]byte(s))
	case []byte:
		v = decodeJSON(s)
	}
	out := []map[string]any{}
	for _, m := range itemMaps(v) {
		item := map[string]any{}
		if key, ok := m[KeyField]; ok {
			item[KeyField] = key
		}
		fields := f.Fields
		if f.Kind == KindBlocks {
			t, _ := m[TypeField].(string)
			b := f.Block(t)
			if b == nil {
				for _, candidate := range f.Blocks {
					if candidate.RenamedFrom != "" && candidate.RenamedFrom == t {
						b = candidate
					}
				}
			}
			if b == nil {
				continue // A block type that was removed.
			}
			item[TypeField] = b.Name
			fields = b.Fields
		}
		for _, sf := range fields {
			value, ok := m[sf.Name]
			if !ok && sf.RenamedFrom != "" {
				value = m[sf.RenamedFrom]
			}
			item[sf.Name] = sf.readValue(value)
		}
		out = append(out, item)
	}
	return out
}

func decodeJSON(data []byte) any {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return v
}

// readValue converts a stored sub-field value to its Go type. A value it
// cannot convert is kept as it is rather than lost.
func (f *Field) readValue(v any) any {
	if f.IsList() {
		return f.ReadItems(v)
	}
	if v == nil {
		return itemValue(f, nil)
	}
	switch f.Kind {
	case KindInteger:
		switch n := v.(type) {
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return i
			}
		case float64:
			if i := int64(n); float64(i) == n {
				return i
			}
		}
	case KindDecimal:
		if n, ok := v.(json.Number); ok {
			return n.String()
		}
	case KindRichText:
		doc, err := richtext.Decode(v)
		if err == nil {
			if doc == nil {
				return nil
			}
			return doc
		}
	case KindRelations, KindMultiSelect:
		if list, ok := v.([]any); ok {
			ids := make([]string, 0, len(list))
			for _, id := range list {
				if s, ok := id.(string); ok {
					ids = append(ids, s)
				}
			}
			return ids
		}
	case KindJSON:
		if data, err := json.Marshal(v); err == nil {
			return json.RawMessage(data)
		}
	case KindLink:
		if m := ReadLink(v); m != nil {
			return m
		}
		return nil
	}
	return v
}
