package schema

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/panniercms/pannier/i18n"
)

// Kind is the type of a field. It decides how the value is validated, which
// database column stores it, and which input the admin shows.
type Kind string

// The field kinds. Adding a kind means updating
// the validation in validate.go, the column mapping in package store, the
// OpenAPI and TypeScript generators, and the admin's field components.
const (
	KindText        Kind = "text"        // A single line of text.
	KindLongText    Kind = "longtext"    // Several paragraphs of text.
	KindSlug        Kind = "slug"        // A URL-safe identifier, filled from another field when left empty.
	KindSelect      Kind = "select"      // One value from a fixed list of options.
	KindMultiSelect Kind = "multiselect" // Several values from a fixed list of options, in the options' order, kept in a side table (Select with Many).
	KindBoolean     Kind = "boolean"     // True or false.
	KindInteger     Kind = "integer"     // A whole number.
	KindDecimal     Kind = "decimal"     // An exact number with a fixed number of decimal places, sent as a string.
	KindDate        Kind = "date"        // A calendar date, sent as "2006-01-02".
	KindDateTime    Kind = "datetime"    // An instant, sent in UTC as "2006-01-02T15:04:05Z".
	KindRelation    Kind = "relation"    // The ID of one record in another collection.
	KindRelations   Kind = "relations"   // The IDs of records in another collection, in order, kept in a link table.
	KindRichText    Kind = "richtext"    // A rich text document (see package richtext), stored as JSON.
	KindMedia       Kind = "media"       // The ID of an item in the media library.
	KindJSON        Kind = "json"        // Any JSON value, stored as JSON text.
	KindEmail       Kind = "email"       // An email address.
	KindURL         Kind = "url"         // An absolute http or https address.
	KindColor       Kind = "color"       // A colour, sent and stored as lower-case "#rrggbb".
	KindGroup       Kind = "group"       // A list of items with the same sub-fields, stored as JSON (ADR 0025).
	KindBlocks      Kind = "blocks"      // A list of items that are each one of several block types, stored as JSON.
	KindLink        Kind = "link"        // A record, an address or a file, with a label, stored as JSON (ADR 0040).
	// KindReverse, in reverse.go, is a read-only list of what points at
	// a record; it is never among a registered collection's Fields.
)

// DecimalDigits is the total number of digits a decimal field stores,
// before and after the point.
const DecimalDigits = 18

// Field describes one field of a collection. Create fields with the
// constructors below (Text, Slug, Relation and so on) rather than by hand, so
// that kind-specific settings are always filled in.
type Field struct {
	// Name is the field's key in the API and its column in the database. It
	// must be snake_case.
	Name string
	// Kind is the field's type.
	Kind Kind
	// Label is the name shown to editors. It defaults to Name in sentence
	// case ("published_at" becomes "Published at").
	Label string
	// Help is an optional sentence shown under the input in the admin.
	Help string
	// Required rejects writes that leave the field empty.
	Required bool
	// Unique rejects a value that another record in the collection already
	// has. Empty values are never compared.
	Unique bool
	// Indexed asks the migration planner for an index on this field.
	Indexed bool
	// MaxLength limits text fields to this many characters. Zero means the
	// kind's default.
	MaxLength int
	// Options lists the allowed values of a select field.
	Options []string
	// Tones colours a select field's options in the admin, by option
	// (OptionTones). It changes nothing stored or sent.
	Tones map[string]Tone
	// Default is used when a new record leaves the field out.
	Default any
	// ReadDefault is what a read gives the field while it has no value in
	// the locale read, nor in any locale that locale falls back to; the
	// record's _fallback then names "default" for it. Unlike Default it is
	// never written, so changing it changes every record that has no value
	// of its own. sitestrings.String sets it for each string (ADR 0040); a
	// field with one is never a collection's title.
	ReadDefault any
	// Target names the collection a relation field points to.
	Target string
	// Source names the field a slug is generated from when it is left empty.
	Source string
	// Via names the field of Target that a reverse field follows
	// (Reverse, ADR 0041).
	Via string
	// ReverseSort and ReverseLimit order and size a reverse field's first
	// page; set them with the options of the same names.
	ReverseSort  string
	ReverseLimit int
	// Places is the number of digits a decimal field keeps after the point.
	Places int
	// Accept limits a media field to these types, such as "image/*" or
	// "application/pdf". Empty accepts every type the library does.
	Accept []string
	// Targets names the collections a link field's record links may point
	// at (ADR 0040). Left empty, the registry fills it: the collections with
	// a route on the site, or every collection but the data collections
	// (ADR 0050) when none has one.
	Targets []string
	// LinkKinds narrows what a link field may point at: records, addresses
	// or files. Empty allows all three.
	LinkKinds []LinkKind
	// Images lets a rich text field hold images from the media library
	// (ADR 0026). Set it with AllowImages.
	Images bool
	// UploadFolder is the path of the media library's folder that files
	// uploaded from the field go in, such as "Covers" or "Campaigns/Spring"
	// (ADR 0044). The folder is made on the first upload. Set it with
	// UploadFolder; it is for media fields, link fields that allow files and
	// rich text fields with images.
	UploadFolder string
	// Private keeps the field out of every response whose read permission
	// comes only from the Public role: to guests always, and to a signed-in
	// principal whose own role cannot read the collection. Such callers
	// cannot filter or sort by it either. Principals whose own role reads
	// the collection see it as usual.
	Private bool
	// Fields lists the sub-fields of a group's items.
	Fields []*Field
	// Blocks lists the block types a blocks field's items may have.
	Blocks []*Block
	// MinItems and MaxItems limit how many items a group or blocks field
	// holds. MinItems applies to a list that has items; Required makes it
	// have one. MaxItems defaults to 100 and may be at most 1,000. On a
	// multi-select or relations field they count the options or records
	// chosen, without duplicates, and 0 means no limit.
	MinItems int
	MaxItems int
	// RenamedFrom names the field's previous name. It tells the migration
	// planner to rename the column instead of dropping it and adding a new,
	// empty one. Remove it once every environment has migrated.
	RenamedFrom string
	// Localized gives the field a value per locale (ADR 0029). Set it with
	// the Localized option; the locales are the application's
	// (pannier.Config.Locales).
	Localized bool
	// Sequence is the pattern of a sequence field, such as
	// "BK-{yyyy}-{n:4}": Pannier fills the field on create and input may not
	// set it (ADR 0050). Make one with the Sequence constructor.
	Sequence string
	// SetByActions leaves the field to the collection's record actions
	// (ADR 0050), such as a booking's status that Check in and Cancel
	// booking set. Set it with the SetByActions option.
	SetByActions bool
	// SetByCode leaves the field to the application's code, such as a
	// booking's total that a hook works out (ADR 0050). Set it with the
	// SetByCode option.
	SetByCode bool
	// UsedInCode marks a value the site's code asks for, such as a menu's
	// key. Set it with the UsedInCode option.
	UsedInCode bool

	// Section, Sidebar, Collapsed, Tab and Half place the field in the
	// admin's editor (docs/admin-layout.md). They change where the field is
	// drawn, never what is stored or sent. All but Half apply to a
	// collection's own fields, not to the sub-fields of items.
	//
	// Section is the title of the card the field sits in. Fields with the
	// same section share one card, in the order they are declared; fields
	// without one share the first card, which has no title.
	Section string
	// Sidebar draws the field in the editor's right column, for fields that
	// organise a record rather than make up its content, such as its tags.
	Sidebar bool
	// Collapsed shows the field, while it is empty, as a small "+ Label"
	// button under its card; a click opens it. A field with a value always
	// shows. Required fields cannot be collapsed.
	Collapsed bool
	// Tab is the title of the editor's tab the field is in (ADR 0041).
	// Fields without one are in the first tab (Collection.FirstTab). A
	// collection in which no field has a tab has no tab bar.
	Tab string
	// Half draws the field at half the card's width, so two half fields in
	// a row share a line. On a narrow card every field is full width.
	Half bool
	// PageLayout marks the blocks field that is a record's main content
	// (ADR 0032, phase 3): its records open in Preview, with an outline of
	// its blocks or the selected block's fields beside the live preview.
	// Set it with the PageLayout option.
	PageLayout bool

	// When shows the field only while the rule holds (ADR 0041,
	// docs/rules.md): otherwise it is hidden, skipped by validation,
	// cleared on save and refused in input. Set it with the When option.
	When *Rule
	// RequiredWhen makes the field required while the rule holds.
	RequiredWhen *Rule
	// KeepWhenHidden keeps the value of a field When hides.
	KeepWhenHidden bool
	// whenNote and requiredWhenNote are the rules in words, filled in when
	// the registry checks the field.
	whenNote, requiredWhenNote i18n.Message
	// reverseNote is the 422 for input to a reverse field, filled in when
	// the registry checks it.
	reverseNote i18n.Message
	// targetSingular is what one record of a reverse field's collection
	// is called, for FieldNewLabel.
	targetSingular string

	// defaultTargets says the registry filled Targets, so it may fill them
	// again from the site's routes (Registry.RouteLinks).
	defaultTargets bool

	// many records that Many was given, so the registry can refuse it on
	// anything but a select.
	many bool

	// builtin marks a field that Pannier added (SEO, SiteSEO); see Builtin.
	builtin bool
	// builtinKey is the message (package i18n) that translates the label
	// of a field Pannier declares, and with "Help" its help (labels.go).
	builtinKey string
}

// Option changes a field. Pass options to the field constructors:
//
//	schema.Text("title", schema.Required, schema.Max(200))
type Option func(f *Field)

// Required makes a field mandatory.
func Required(f *Field) { f.Required = true }

// Unique makes a field's value unique within its collection.
func Unique(f *Field) { f.Unique = true }

// Indexed supports lookups and descending lists ordered by this field,
// with equal values ordered by ID. It does not require distinct values.
// Unique fields, relations and media already have indexes.
//
//	schema.DateTime("date", schema.Indexed)
func Indexed(f *Field) { f.Indexed = true }

// Private keeps a field out of responses to visitors without a token (and
// anyone else who can read the collection only through the Public role),
// such as an author's email address on a public site.
func Private(f *Field) { f.Private = true }

// SetByActions leaves a field to the collection's record actions
// (ADR 0050): the admin shows it read-only (a select as a badge in its
// option's tone), saying the actions beside Save change it, and a person's
// write through the admin, the REST API or an agent may not change it. A
// new record takes the field's Default. An action's Run, the application's
// own code, the seed and commands still write it, as do publishing and
// restoring, which copy a stored record:
//
//	schema.Select("status", statuses, schema.Default("confirmed"), schema.SetByActions)
//
// It is for a collection's own fields; a required one needs a Default.
func SetByActions(f *Field) { f.SetByActions = true }

// SetByCode leaves a field to the application's code (ADR 0050), for a
// value it works out rather than one a person types, such as a booking's
// total that a hook fills in from the room's rate and the nights. The admin
// shows the value read-only, formatted as its table does, and a person's
// write through the admin, the REST API or an agent may not change it: on
// a create any value but the field's Default, on an update any value but
// the stored one. Hooks, actions, the application's own code, the seed and
// commands still write it, as do publishing and restoring, and a copy
// starts at the Default for the hooks to fill in:
//
//	schema.Decimal("total", 2, schema.SetByCode)
//
// It is for a collection's own fields; a required one needs a Default,
// since a person's create cannot give it and validation runs before the
// hooks.
func SetByCode(f *Field) { f.SetByCode = true }

// UsedInCode marks a text or slug field whose value the site's code asks
// for, such as a menu's key or a form's handle, so that changing it breaks
// what asks for the old one. The admin shows a saved value read-only, with
// Copy and a "Change…" button that warns before it unlocks the input; a new
// record types it as usual. It changes nothing stored or sent.
func UsedInCode(f *Field) { f.UsedInCode = true }

// Max limits a text field to n characters.
func Max(n int) Option { return func(f *Field) { f.MaxLength = n } }

// Label sets the name editors see.
func Label(label string) Option { return func(f *Field) { f.Label = label } }

// Help sets a sentence of guidance shown under the input.
func Help(text string) Option { return func(f *Field) { f.Help = text } }

// Default sets the value used when a new record leaves the field out.
func Default(value any) Option { return func(f *Field) { f.Default = value } }

// Accept limits a media field, or a link field's links to files, to files
// of these types: a full type such as "application/pdf", or a family such
// as "image/*".
func Accept(types ...string) Option { return func(f *Field) { f.Accept = types } }

// Targets names the collections a link field's record links may point at:
//
//	schema.Link("cta", schema.Targets("pages", "articles"))
//
// Without it a link may point at any collection with a route on the site
// (pannier.Site.Routes), or at any collection when none has a route.
func Targets(collections ...string) Option {
	return func(f *Field) { f.Targets, f.defaultTargets = collections, false }
}

// LinkKinds narrows what a link field may point at:
//
//	schema.Link("brochure", schema.LinkKinds(schema.LinkMedia), schema.Accept("application/pdf"))
func LinkKinds(kinds ...LinkKind) Option { return func(f *Field) { f.LinkKinds = kinds } }

// AllowImages lets a rich text field hold images from the media library,
// wherever it holds a paragraph:
//
//	schema.RichText("body", schema.AllowImages)
//
// Turning it on later is safe; turning it off makes documents that hold
// images invalid on their next save.
func AllowImages(f *Field) { f.Images = true }

// UploadFolder names the media library's folder that files uploaded from
// the field go in, by its path from the top level, with "/" between
// folders:
//
//	schema.Media("cover", schema.Accept("image/*"), schema.UploadFolder("Covers"))
//
// The folder is made on the first upload when it is missing, and the
// editor's picker opens in it. It does not limit which files the field
// takes: the picker can browse and search the whole library. A folder is
// found by its path, compared without case, so after an editor renames it
// uploads make a new one under the old name. It suits media fields, link
// fields that allow files and rich text fields with images (ADR 0044).
func UploadFolder(path string) Option { return func(f *Field) { f.UploadFolder = path } }

// Media folders' limits (ADR 0044): a name is 1 to MediaFolderNameMax
// characters without "/" or control characters, and folders nest at most
// MediaFolderMaxDepth deep.
const (
	MediaFolderNameMax  = 100
	MediaFolderMaxDepth = 8
)

// SplitFolderPath splits a media folder's path, such as
// "Campaigns / Spring", into its folders' names, trimmed, and checks each
// against the library's rules.
func SplitFolderPath(path string) ([]string, error) {
	parts := strings.Split(path, "/")
	if len(parts) > MediaFolderMaxDepth {
		return nil, fmt.Errorf("folder path %q is more than %d folders deep", path, MediaFolderMaxDepth)
	}
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		switch {
		case name == "":
			return nil, fmt.Errorf("folder path %q has an empty folder name", path)
		case utf8.RuneCountInString(name) > MediaFolderNameMax:
			return nil, fmt.Errorf("folder path %q has a name longer than %d characters", path, MediaFolderNameMax)
		case strings.ContainsFunc(name, unicode.IsControl):
			return nil, fmt.Errorf("folder path %q has a control character", path)
		}
		names = append(names, name)
	}
	return names, nil
}

// Section puts a field in the editor's card with this title. Fields with
// the same section share a card, in the order they are declared:
//
//	schema.Decimal("price", 2, schema.Section("Pricing"))
//
// It changes the admin only, not storage or the API.
func Section(title string) Option { return func(f *Field) { f.Section = title } }

// Sidebar draws a field in the editor's right column, beside the content,
// for fields that organise a record, such as its tags, author or date. On
// screens too narrow for that column it goes at the end of the form. It
// changes the admin only.
func Sidebar(f *Field) { f.Sidebar = true }

// Collapsed shows an optional field, while it is empty, as a small
// "+ Label" button under its card, so rarely used fields stay out of the
// way. A click opens the field; a field with a value always shows. It
// changes the admin only, and a required field cannot be collapsed.
func Collapsed(f *Field) { f.Collapsed = true }

// PageLayout marks a blocks field as the record's main content (ADR 0032,
// phase 3). Where the collection has a live preview, the editor then
// offers each user a second layout: an outline of the field's blocks, the
// site's page in the middle, and the selected block's fields beside it,
// with the record's other fields under "Page settings":
//
//	schema.Blocks("sections", []*schema.Block{Hero, Text}, schema.PageLayout)
//
// It changes the admin only. One field of a collection may have it, a
// collection's own blocks field, not in the sidebar, collapsed or shown
// by a rule.
func PageLayout(f *Field) { f.PageLayout = true }

// Tab puts a field in the editor's tab with this title (ADR 0041). Tabs
// hold sections, and follow the order of their first field; fields without
// a tab are in the first tab, "Content" unless Collection.FirstTab renames
// it:
//
//	schema.Decimal("price", 2, schema.Tab("Pricing"), schema.Section("Regular"))
//
// It changes the admin only. A sidebar field cannot have a tab: the right
// column is outside the tabs.
func Tab(title string) Option { return func(f *Field) { f.Tab = title } }

// Half draws a field at half the card's width; two half fields in a row
// share a line, such as a first and a last name, or a price and its
// currency. On a narrow card (a phone, or the editor beside a preview)
// every field is full width. Unlike the other layout options it is allowed
// on the sub-fields of groups and blocks. Rich text, JSON, groups and
// blocks are always full width. It changes the admin only.
func Half(f *Field) { f.Half = true }

// RenamedFrom records the field's previous name so the migration planner
// renames the column and keeps its data.
func RenamedFrom(old string) Option { return func(f *Field) { f.RenamedFrom = old } }

// Text returns a single-line text field. It holds 255 characters unless Max
// says otherwise.
func Text(name string, options ...Option) *Field {
	return newField(name, KindText, options)
}

// LongText returns a multi-line text field with no length limit unless Max
// sets one.
func LongText(name string, options ...Option) *Field {
	return newField(name, KindLongText, options)
}

// Slug returns a URL-safe identifier field. When a write leaves it empty, it
// is generated from the source field ("Hello, World!" becomes "hello-world").
func Slug(name, source string, options ...Option) *Field {
	f := newField(name, KindSlug, options)
	f.Source = source
	return f
}

// Select returns a field whose value must be one of options. With Many it
// holds several of them (a multi-select).
func Select(name string, options []string, more ...Option) *Field {
	f := newField(name, KindSelect, more)
	f.Options = options
	return f
}

// Many turns a select into a multi-select (ADR 0041): its value is a list
// of options, sent and received as an array in the order of the options,
// without duplicates; [] is empty, and null is read as []. MinItems,
// MaxItems and Required apply as they do to lists:
//
//	schema.Select("topics", []string{"news", "events", "jobs"}, schema.Many, schema.MaxItems(2))
//
// A collection's own multi-select keeps its values in a side table, like a
// many-to-many field's links, so filters (any, all, none, null) use plain
// indexes; inside the items of a group or blocks field it is stored in the
// item, as every value there is. Many on anything but a select is refused
// at startup.
func Many(f *Field) {
	f.many = true
	if f.Kind == KindSelect {
		f.Kind = KindMultiSelect
	}
}

// Boolean returns a true-or-false field. A new record that leaves it out
// gets false unless Default says otherwise.
func Boolean(name string, options ...Option) *Field {
	f := newField(name, KindBoolean, append([]Option{Default(false)}, options...))
	return f
}

// Integer returns a whole-number field.
func Integer(name string, options ...Option) *Field {
	return newField(name, KindInteger, options)
}

// Decimal returns an exact number with places digits after the point, such
// as a price with 2. The API sends it as a string ("19.90") so that no client
// rounds it. It holds 18 digits in all.
func Decimal(name string, places int, options ...Option) *Field {
	f := newField(name, KindDecimal, options)
	f.Places = places
	return f
}

// Date returns a calendar date without a time, such as a birthday. The API
// sends it as "2006-01-02".
func Date(name string, options ...Option) *Field {
	return newField(name, KindDate, options)
}

// DateTime returns an instant, such as when an article was published. Input
// may use any UTC offset ("2026-03-01T09:30:00+02:00"); the API sends it back
// in UTC ("2026-03-01T07:30:00Z"), to the second.
func DateTime(name string, options ...Option) *Field {
	return newField(name, KindDateTime, options)
}

// Relation returns a field that holds the ID of one record in the target
// collection.
func Relation(name, target string, options ...Option) *Field {
	f := newField(name, KindRelation, options)
	f.Target = target
	return f
}

// Relations returns a many-to-many field: an ordered list of IDs of records
// in the target collection, such as an article's tags. The API sends it as an
// array, and the links are kept in their own table (see LinkTable), where
// the database checks that every ID exists.
//
// MinItems and MaxItems limit how many records it links to, without
// duplicates; there is no limit unless they say so:
//
//	schema.Relations("featured", "rooms", schema.MaxItems(3))
func Relations(name, target string, options ...Option) *Field {
	f := newField(name, KindRelations, options)
	f.Target = target
	return f
}

// RichText returns a field of formatted text: headings, lists, links and so
// on. It holds a JSON document in Pannier's rich text format, never HTML;
// render it with richtext.HTML.
func RichText(name string, options ...Option) *Field {
	return newField(name, KindRichText, options)
}

// Media returns a field that holds the ID of an item in the media library,
// such as an article's cover image. Limit it with Accept.
func Media(name string, options ...Option) *Field {
	return newField(name, KindMedia, options)
}

// JSON returns a field that holds any JSON value: an object, an array, a
// number, a string, true or false. The API sends and receives it as that
// value, not as a string, and it is stored as JSON text like rich text.
func JSON(name string, options ...Option) *Field {
	return newField(name, KindJSON, options)
}

// Email returns a field that holds an email address such as
// "ada@example.com". Spaces around it are trimmed and its case is kept;
// a name in front of the address ("Ada <ada@example.com>") is not accepted.
func Email(name string, options ...Option) *Field {
	return newField(name, KindEmail, options)
}

// URL returns a field that holds a full web address starting with http://
// or https://. It holds 2048 characters unless Max says otherwise.
func URL(name string, options ...Option) *Field {
	return newField(name, KindURL, options)
}

// Color returns a field that holds a colour. Input may be "#RGB" or
// "#RRGGBB" in any case; it is stored and sent as lower-case "#rrggbb".
func Color(name string, options ...Option) *Field {
	return newField(name, KindColor, options)
}

// Link returns a field that points at a record, an address or a file in
// the media library, with an optional label and "open in a new tab"
// (ADR 0040, docs/links.md). A link to a record follows the record's URL,
// so it never breaks when the record's slug changes, and it reads as null
// for visitors while the record is not published. Narrow it with Targets,
// LinkKinds and Accept.
func Link(name string, options ...Option) *Field {
	return newField(name, KindLink, options)
}

// Accepts reports whether a media field takes a file of this type.
func (f *Field) Accepts(mimeType string) bool {
	if len(f.Accept) == 0 {
		return true
	}
	for _, pattern := range f.Accept {
		if family, ok := strings.CutSuffix(pattern, "/*"); ok {
			if strings.HasPrefix(mimeType, family+"/") {
				return true
			}
		} else if pattern == mimeType {
			return true
		}
	}
	return false
}

// HasColumn reports whether the field is stored in a column of its
// collection's table. Many-to-many fields and multi-selects are stored in a
// link table, except inside the items of a group or blocks field, which are
// stored whole in their list's column.
func (f *Field) HasColumn() bool { return f.Kind != KindRelations && f.Kind != KindMultiSelect }

// Sortable reports whether records can be ordered by the field. A rich
// text or JSON document, a link and a list have no order, and a many-to-many field
// has no column.
func (f *Field) Sortable() bool {
	return f.HasColumn() && f.Kind != KindRichText && f.Kind != KindJSON && f.Kind != KindLink && !f.IsList()
}

// LinkTable returns the name of the table that holds a many-to-many field's
// links, or a multi-select's values: the collection and field names joined
// by two underscores.
func LinkTable(c *Collection, f *Field) string { return LinkTableOf(c.Name, f) }

// LinkTableOf returns the name of the link table of a many-to-many field
// for the records in table: the table and field names joined by two
// underscores. A drafts collection's published copies keep their links in
// LinkTableOf(PublishedTable(c), f), such as articles__published__tags.
func LinkTableOf(table string, f *Field) string { return table + "__" + f.Name }

func newField(name string, kind Kind, options []Option) *Field {
	f := &Field{Name: name, Kind: kind}
	for _, option := range options {
		option(f)
	}
	if f.Label == "" {
		f.Label = humanize(name)
	}
	return f
}

// MaxLen returns the field's effective length limit, or zero for none.
func (f *Field) MaxLen() int {
	if f.MaxLength > 0 {
		return f.MaxLength
	}
	switch f.Kind {
	case KindText, KindSlug, KindSelect, KindMultiSelect, KindEmail:
		return 255
	case KindURL, KindLink:
		return 2048
	case KindColor:
		return 7
	}
	return 0
}
