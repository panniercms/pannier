package schema

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// Reverse fields (ADR 0041, docs/api.md "Reverse fields") list the records of another
// collection whose field points at this record: an author's articles, a
// tag's articles. They are read-only and computed on read, never stored:
// no column, no planner step, no version. A read gives an object, not an
// array, so it is never mistaken for a writable list:
//
//	"articles": {"total": 23, "items": ["0193…", …], "more": "/api/v1/articles?filter[author]=0193…&sort=-date"}
//
// The registry takes reverse fields out of Collection.Fields when it checks
// a collection, so everything that stores, validates or plans fields never
// meets one; ReverseFields lists them.

// KindReverse is the kind of a reverse field (Reverse). Such a field is
// never among a registered collection's Fields; see ReverseFields.
const KindReverse Kind = "reverse"

// The keys of a reverse field's value.
const (
	ReverseTotalKey = "total"
	ReverseItemsKey = "items"
	ReverseMoreKey  = "more"
)

// The limits of a reverse field's first page (ReverseLimit).
const (
	DefaultReverseLimit = 10
	MaxReverseLimit     = 50
)

// defaultReverseSort is the order of a reverse field without ReverseSort:
// the newest records first, as a list's default.
const defaultReverseSort = "-" + CreatedAtKey

// Reverse returns a read-only field that lists the records of collection
// whose field via points at this record (ADR 0041):
//
//	schema.Reverse("articles", "articles", "author", schema.ReverseSort("-date"))
//
// via is a top-level relation, many-to-many or link field of collection
// that may point at this one. A localized one is read in the read's locale,
// with fallback, as a list filtered by it is. The field gives the total,
// the IDs of the first records (ReverseLimit, in ReverseSort's order) and
// the address of the full list, which is collection's ordinary list
// filtered by via. Label, Help, Sidebar and Tab place it in the admin.
func Reverse(name, collection, via string, options ...Option) *Field {
	f := newField(name, KindReverse, options)
	f.Target, f.Via = collection, via
	return f
}

// ReverseSort orders a reverse field's records by a field of their
// collection, or a system field, with a leading "-" for descending order;
// "-_created_at" unless set.
func ReverseSort(sort string) Option { return func(f *Field) { f.ReverseSort = sort } }

// ReverseLimit sets how many records a reverse field holds: 1 to
// MaxReverseLimit, DefaultReverseLimit unless set.
func ReverseLimit(n int) Option { return func(f *Field) { f.ReverseLimit = n } }

// ReverseFields returns c's reverse fields (Reverse), in the order they
// were declared.
func (c *Collection) ReverseFields() []*Field { return slices.Clone(c.reverse) }

// ReverseField returns c's reverse field called name, or nil.
func (c *Collection) ReverseField(name string) *Field {
	for _, f := range c.reverse {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// Limit returns how many records a reverse field's first page holds.
func (f *Field) Limit() int {
	if f.ReverseLimit == 0 {
		return DefaultReverseLimit
	}
	return f.ReverseLimit
}

// SortOrder returns a reverse field's order, as a list's sort parameter.
func (f *Field) SortOrder() string {
	if f.ReverseSort == "" {
		return defaultReverseSort
	}
	return f.ReverseSort
}

// takeReverse moves the reverse fields out of c.Fields into c.reverse and
// checks what a reverse field can be on its own. It runs first when the
// registry checks c, and again harmlessly when a test registers c twice.
func (c *Collection) takeReverse() error {
	if !slices.ContainsFunc(c.Fields, func(f *Field) bool { return f != nil && f.Kind == KindReverse }) {
		return nil
	}
	fields := make([]*Field, 0, len(c.Fields))
	for _, f := range c.Fields {
		if f == nil || f.Kind != KindReverse {
			fields = append(fields, f)
			continue
		}
		where := fmt.Sprintf("collection %q, field %q", c.Name, f.Name)
		if !namePattern.MatchString(f.Name) {
			return fmt.Errorf("%s: name must be snake_case and start with a letter", where)
		}
		if slices.Contains(SystemColumns, f.Name) {
			return fmt.Errorf("%s: this name is reserved for a system field", where)
		}
		if c.ReverseField(f.Name) != nil || slices.ContainsFunc(fields, func(o *Field) bool { return o != nil && o.Name == f.Name }) {
			return fmt.Errorf("collection %q: field %q is defined twice", c.Name, f.Name)
		}
		switch {
		case f.Target == "" || f.Via == "":
			return fmt.Errorf("%s: a reverse field names a collection and its field that points here", where)
		case strings.Contains(f.Via, "."):
			return fmt.Errorf("%s: %q is a path inside items; a reverse field follows a collection's own relation, many-to-many or link field, because the full list is the collection's list filtered by that field, and filters do not reach inside items", where, f.Via)
		case f.Required, f.Unique, f.Indexed, f.Default != nil, f.Localized, f.Private, f.Collapsed, f.Half, f.Section != "",
			f.When != nil, f.RequiredWhen != nil, f.KeepWhenHidden, f.MaxLength != 0, f.RenamedFrom != "":
			return fmt.Errorf("%s: a reverse field is read-only and stores nothing; it takes Label, Help, Sidebar, Tab, ReverseSort and ReverseLimit only", where)
		case f.ReverseLimit < 0 || f.ReverseLimit > MaxReverseLimit:
			return fmt.Errorf("%s: ReverseLimit must be 1 to %d, not %d", where, MaxReverseLimit, f.ReverseLimit)
		case f.Tab != "" && f.Sidebar:
			return fmt.Errorf("%s: a sidebar field cannot have a tab; the right column is outside the tabs", where)
		case f.Tab != "" && strings.TrimSpace(f.Tab) == "":
			return fmt.Errorf("%s: a tab needs a title", where)
		}
		c.reverse = append(c.reverse, f)
	}
	c.Fields = fields
	return nil
}

// checkReverse checks c's reverse fields against the registry: the
// collection and field they follow, and their order. It runs once every
// collection is registered.
func (r *Registry) checkReverse(c *Collection) error {
	for _, f := range c.reverse {
		where := fmt.Sprintf("collection %q, field %q", c.Name, f.Name)
		if c.Field(f.Name) != nil {
			return fmt.Errorf("collection %q: field %q is defined twice", c.Name, f.Name)
		}
		if f.Tab != "" && !slices.ContainsFunc(c.Fields, func(o *Field) bool { return o.Tab == f.Tab }) {
			return fmt.Errorf("%s: tab %q has no other field; give it to a field that is stored, or leave the reverse field in the first tab", where, f.Tab)
		}
		target := r.Collection(f.Target)
		if target == nil {
			return fmt.Errorf("%s: collection %q does not exist", where, f.Target)
		}
		via := target.Field(f.Via)
		if via == nil {
			return fmt.Errorf("%s: collection %q has no field %q", where, f.Target, f.Via)
		}
		switch via.Kind {
		case KindRelation, KindRelations:
			if via.Target != c.Name {
				return fmt.Errorf("%s: %s.%s points at %q, not at %q", where, f.Target, f.Via, via.Target, c.Name)
			}
		case KindLink:
			if !via.AllowsLink(LinkRecord) || !slices.Contains(via.Targets, c.Name) {
				return fmt.Errorf("%s: %s.%s cannot link to records of %q", where, f.Target, f.Via, c.Name)
			}
		default:
			return fmt.Errorf("%s: %s.%s is a %s field; a reverse field follows a relation, many-to-many or link field", where, f.Target, f.Via, via.Kind)
		}
		f.reverseNote, f.targetSingular = reverseNote(c, f, target, via), target.Singular
		sort := strings.TrimPrefix(f.SortOrder(), "-")
		if sf := target.Field(sort); sf != nil {
			if !sf.Sortable() {
				return fmt.Errorf("%s: %s cannot be sorted by %s, a %s field", where, f.Target, sort, sf.Kind)
			}
		} else if _, system := SystemColumn(sort); !system {
			return fmt.Errorf("%s: ReverseSort %q is not a field of %q", where, f.SortOrder(), f.Target)
		}
	}
	return nil
}

// ReverseVia returns the field a reverse field follows, in the registry.
func (r *Registry) ReverseVia(f *Field) *Field {
	if c := r.Collection(f.Target); c != nil {
		return c.Field(f.Via)
	}
	return nil
}

// FieldNewLabel is the text of the button on a reverse field's card that
// opens a new record pointing here ("New article with this author"). Its
// English is built from the labels; a translation file may give its own
// under "<field>.new", since few languages can build it from parts.
func (c *Collection) FieldNewLabel(f *Field) i18n.Label {
	if f.Kind != KindReverse {
		return i18n.Label{}
	}
	singular := cmp.Or(f.targetSingular, f.Target)
	l := i18n.Label{Text: "New " + strings.ToLower(singular) + " with this " + strings.ToLower(c.Singular)}
	if c.fieldKeys[f] != "" {
		l.Key = c.fieldKeys[f] + ".new"
	}
	return l
}

// reverseNote is the 422 for input to a reverse field, which says where
// to write instead.
func reverseNote(c *Collection, f *Field, target *Collection, via *Field) i18n.Message {
	return i18n.M("server.validation.reverse", "field", c.fieldName(f),
		"via", target.FieldLabel(via).InSentence(), "record", target.SingularLabel().InSentence())
}
