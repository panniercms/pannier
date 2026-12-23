package schema

import (
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// Labels in the editor's language (ADR 0036, section 4a).
//
// The labels a developer writes (a collection's names, a field's label and
// help, section and tab titles, select options, block types) are named by
// keys, so an application's translation files can give them in other
// languages: the collection's name, then the field's path (sub-fields and
// block types by name), then "singular", "help", "section.<title>",
// "tab.<title>", "option.<value>" or nothing for the label:
//
//	articles                      the collection's label
//	_group.Site                   the sidebar group it is in (Group)
//	articles.singular             one record
//	articles.title                a field
//	articles.cover.help           a field's help
//	articles.section.Search       a section's title
//	articles.tab.SEO              a tab's title
//	articles.status.option.draft  a select option
//	pages.sections.hero           a block type
//	pages.sections.hero.heading   a block's sub-field
//
// The labels carry these keys as i18n.Label values, which the admin writes
// in the person's language and everything else in English, as written.

// LabelText is one label a collection has: its key and its English.
type LabelText struct {
	Key  string
	Text string
	// Builtin marks a label of a field Pannier added (the search engine
	// fields), which Pannier translates itself; a translation file may
	// still give it another text.
	Builtin bool
}

// labelKeys gives each field and block type of c its key. It runs when the
// registry checks c, after its fields are checked. A field or block used
// twice in one collection keeps its first key; one shared by two
// collections has a key in each.
func (c *Collection) assignLabelKeys() {
	c.fieldKeys = map[*Field]string{}
	c.blockKeys = map[*Block]string{}
	var walk func(prefix string, fields []*Field)
	walk = func(prefix string, fields []*Field) {
		for _, f := range fields {
			key := prefix + "." + f.Name
			if _, seen := c.fieldKeys[f]; !seen {
				c.fieldKeys[f] = key
			}
			walk(key, f.Fields)
			for _, b := range f.Blocks {
				bk := key + "." + b.Name
				if _, seen := c.blockKeys[b]; !seen {
					c.blockKeys[b] = bk
				}
				walk(bk, b.Fields)
			}
		}
	}
	walk(c.Name, c.Fields)
	walk(c.Name, c.reverse)
}

// PluralLabel is the collection's label ("Articles").
func (c *Collection) PluralLabel() i18n.Label {
	return i18n.Label{Key: c.Name, Text: c.Label}
}

// GroupLabel is the label of the sidebar group c is in ("Site"), or the
// zero Label for the default group, which the admin names itself. Its key
// starts with an underscore, which no collection's name does, so groups
// and collections never share a key.
func (c *Collection) GroupLabel() i18n.Label {
	if c.Group == "" {
		return i18n.Label{}
	}
	return i18n.Label{Key: groupKey(c.Group), Text: c.Group}
}

// groupKey is the key of the sidebar group called group in translation
// files.
func groupKey(group string) string { return "_group." + group }

// SingularLabel is what one record is called ("Article"). A single
// collection's record is the collection itself, so it goes by the label.
func (c *Collection) SingularLabel() i18n.Label {
	if c.Single {
		return c.PluralLabel()
	}
	return i18n.Label{Key: c.Name + ".singular", Text: c.Singular}
}

// FieldLabel is f's label in c. f may be a sub-field of an item.
func (c *Collection) FieldLabel(f *Field) i18n.Label {
	l := i18n.Label{Text: f.Label, Builtin: f.builtinKey}
	if c != nil {
		l.Key = c.fieldKeys[f]
	}
	return l
}

// FieldAddLabel is the text of the button that adds to f, a relations
// field ("Add tags"), or the zero Label for other kinds. Its English is
// built from the label; a translation file may give its own under
// "<field>.add", because some languages cannot fit a field's label into a
// fixed "Add {label}" (Greek wants "Προσθήκη ετικετών", not "Προσθήκη:
// ετικέτες").
func (c *Collection) FieldAddLabel(f *Field) i18n.Label {
	if f.Kind != KindRelations {
		return i18n.Label{}
	}
	l := i18n.Label{Text: "Add " + strings.ToLower(f.Label)}
	if c != nil && c.fieldKeys[f] != "" {
		l.Key = c.fieldKeys[f] + ".add"
	}
	return l
}

// FieldHelp is f's help in c, or the zero Label when it has none.
func (c *Collection) FieldHelp(f *Field) i18n.Label {
	if f.Help == "" {
		return i18n.Label{}
	}
	l := i18n.Label{Text: f.Help}
	if f.builtinKey != "" {
		l.Builtin = f.builtinKey + "Help"
	}
	if c != nil && c.fieldKeys[f] != "" {
		l.Key = c.fieldKeys[f] + ".help"
	}
	return l
}

// OptionLabel is the label of one of a select field's options. In English
// it is the value itself unless a translation file gives it one.
func (c *Collection) OptionLabel(f *Field, value string) i18n.Label {
	l := i18n.Label{Text: value}
	if c != nil && c.fieldKeys[f] != "" {
		l.Key = c.fieldKeys[f] + ".option." + value
	}
	return l
}

// BlockLabel is a block type's label in c.
func (c *Collection) BlockLabel(b *Block) i18n.Label {
	return i18n.Label{Key: c.blockKeys[b], Text: b.Label}
}

// BlockHelp is a block type's help in c, or the zero Label.
func (c *Collection) BlockHelp(b *Block) i18n.Label {
	if b.Help == "" {
		return i18n.Label{}
	}
	l := i18n.Label{Text: b.Help}
	if k := c.blockKeys[b]; k != "" {
		l.Key = k + ".help"
	}
	return l
}

// SectionLabel is the title of the editor's card called title.
func (c *Collection) SectionLabel(title string) i18n.Label {
	if title == "" {
		return i18n.Label{}
	}
	if title == SEOSection {
		// Pannier's own card, which the admin titles itself.
		return i18n.Label{Text: title}
	}
	return i18n.Label{Key: c.Name + ".section." + title, Text: title}
}

// TabLabel is the title of the editor's tab called title.
func (c *Collection) TabLabel(title string) i18n.Label {
	if title == "" {
		return i18n.Label{}
	}
	return i18n.Label{Key: c.Name + ".tab." + title, Text: title}
}

// Labels lists every label c has, with its key and English, in the order
// an editor meets them: the collection's names, then each field with its
// help, options and sub-fields, then the titles of the sections and tabs.
// The sidebar group's label, when c has one, comes first; collections of
// one group share it.
func (c *Collection) Labels() []LabelText {
	var out []LabelText
	seen := map[string]bool{}
	add := func(l i18n.Label, builtin bool) {
		if l.Key == "" || seen[l.Key] {
			return
		}
		seen[l.Key] = true
		out = append(out, LabelText{Key: l.Key, Text: l.Text, Builtin: builtin})
	}
	add(c.GroupLabel(), false)
	add(c.PluralLabel(), false)
	if !c.Single {
		add(c.SingularLabel(), false)
	}
	var walk func(fields []*Field, builtin bool)
	walk = func(fields []*Field, builtin bool) {
		for _, f := range fields {
			own := builtin || f.builtinKey != ""
			add(c.FieldLabel(f), own)
			add(c.FieldHelp(f), own)
			add(c.FieldAddLabel(f), own)
			for _, o := range f.Options {
				add(c.OptionLabel(f, o), own)
			}
			walk(f.Fields, own)
			for _, b := range f.Blocks {
				add(c.BlockLabel(b), own)
				add(c.BlockHelp(b), own)
				walk(b.Fields, own)
			}
		}
	}
	walk(c.Fields, false)
	for _, f := range c.reverse {
		add(c.FieldLabel(f), false)
		add(c.FieldHelp(f), false)
		add(c.FieldNewLabel(f), false)
	}
	if c.UsesTabs() && c.FirstTab != "" {
		add(c.TabLabel(c.FirstTab), false)
	}
	for _, f := range c.Fields {
		add(c.SectionLabel(f.Section), false)
		add(c.TabLabel(f.Tab), false)
	}
	add(c.TimelineBarLabel(), false)
	add(c.TimelineLaneLabel(), false)
	return out
}

// Form returns fields that are not stored as a checked collection, such
// as a record action's small form (ADR 0050, section 3), so they are
// validated and labelled as a collection's are: Validate checks values
// against them, and their labels are keyed under key ("_action.<id>"), as
// FieldLabel and the translation files have them.
func Form(key string, fields []*Field) (*Collection, error) {
	c := &Collection{Name: "form", Fields: fields}
	if _, err := NewRegistry(c); err != nil {
		return nil, err
	}
	c.Name = key
	c.assignLabelKeys()
	return c, nil
}
