// Package schema describes content models: collections and their fields.
//
// A collection is a plain Go value. Pannier reads it at startup to plan the
// database schema, serve the REST API, generate OpenAPI and TypeScript types,
// and draw the admin's forms. This package has no database or HTTP code; it
// only describes data and validates input against that description.
package schema

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Collection is a named set of records that share the same fields, such as
// articles, products or bookings.
type Collection struct {
	// Name identifies the collection in URLs (/api/v1/articles) and is the
	// name of its database table. It must be plural and snake_case.
	Name string
	// Label is the plural name editors see. It defaults to Name in sentence
	// case.
	Label string
	// Singular is the name of one record ("Article"). It defaults to Label.
	Singular string
	// Group puts the collection under a heading of the admin's sidebar,
	// such as "Site", with the other collections of the same group. Empty
	// is the default group, "Content". The sidebar shows the groups in the
	// order their first collection appears in Config.Collections, and the
	// collections of a group in that order too. The label is translated
	// like the collection's own (key "_group.<Group>", ADR 0036). It changes
	// nothing stored or sent but the admin's navigation (docs/admin-layout.md).
	Group string
	// Icon names the collection's line icon in the admin's navigation, the
	// command palette and Home: one of Icons, lucide's names in kebab-case
	// ("newspaper", "map-pin"). Empty lets the admin choose one from Name
	// (docs/admin-layout.md#icons). Another name is refused at startup. It
	// changes nothing stored or sent but the admin's navigation.
	Icon string
	// Single makes the collection hold at most one record, for things such
	// as site settings or a home page. Creating a second record is refused;
	// otherwise it is an ordinary collection with the same table, API and
	// history. The admin opens its record directly and calls it by Label.
	Single bool
	// Drafts keeps edits apart from what the site shows (ADR 0024). Each
	// save changes the working copy only; publishing copies a record to the
	// published table (PublishedTable), which is what reads return by
	// default. A collection without it publishes every save.
	Drafts bool
	// TitleField names the field that identifies a record in lists and
	// relation pickers. It defaults to the first text field.
	TitleField string
	// Fields lists the collection's fields in the order editors see them.
	Fields []*Field
	// Columns names the fields the admin's table of records shows by
	// default, in this order, after the title (docs/admin-layout.md). Each
	// editor can still show, hide and reorder columns for themselves. Empty
	// means up to three short fields (select, boolean, number, date,
	// relation, many-to-many) in declaration order. It changes nothing
	// stored or sent.
	Columns []string
	// FirstTab renames the editor's first tab, which holds the fields
	// without a Tab. It is "Content" (in the editor's language) unless set,
	// and is only used by a collection in which some field has a tab.
	FirstTab string
	// SEO makes the records pages that search engines index (ADR 0033): it
	// adds the seo_* fields and, on read, _seo. See docs/seo.md.
	SEO *SEO
	// SiteSEO makes a single collection hold the site's defaults for search
	// engines. At most one collection has it.
	SiteSEO *SiteSEO
	// Tree makes the records pages under pages (ADR 0040, docs/trees.md):
	// it adds a parent relation to the collection itself, makes slugs
	// unique among siblings rather than across the collection, and gives
	// records a path (_path, the {_path} route placeholder) and
	// breadcrumbs. It needs exactly one slug field, which must not be
	// Unique.
	Tree bool
	// TreeDepth limits how many levels deep a tree goes: 1 to
	// MaxTreeDepth, or 0 for DefaultTreeDepth.
	TreeDepth int
	// Kind says what the collection holds: Content (the default) or Data,
	// records that are not content, such as bookings or orders (ADR 0050,
	// docs/applications.md). A data collection cannot have Drafts, SEO,
	// SiteSEO, Tree or Single, and its History defaults to ChangesOnly.
	Kind CollectionKind
	// History says what each version keeps: FullHistory, a snapshot of the
	// record, or ChangesOnly, who changed which fields and when, without
	// their values. Empty is the default of Kind: ChangesOnly for data,
	// FullHistory for content. A collection with drafts keeps full history.
	History HistoryMode
	// Rules are checked in each write's transaction, after the BeforeWrite
	// hooks and the database checks, on create, update and restore, for
	// every caller: NoOverlap and CheckFunc. A collection with drafts
	// cannot have them.
	Rules []WriteRule
	// Views are the ways the admin shows the records besides the table,
	// such as a timeline (ADR 0050, section 4): schema.Timeline. Each reads
	// the records through the ordinary list query.
	Views []View
	// DefaultView is the view the admin opens the collection in: empty or
	// schema.TableView for the table, or the kind of one of Views. Each
	// editor can switch, and the view is part of the page's address.
	DefaultView ViewKind

	// reverse holds the reverse fields (reverse.go), which check takes out
	// of Fields.
	reverse []*Field

	// fieldKeys and blockKeys name each field and block type in the
	// translation files of labels (labels.go), filled in by check.
	fieldKeys map[*Field]string
	blockKeys map[*Block]string
}

// The keys of the system fields that every record has, besides id. Every
// key Pannier adds to a record starts with "_", except id, so a model's own
// fields (whose names start with a letter) never collide with one (ADR 0023).
const (
	// VersionKey counts the record's changes from 1.
	VersionKey = "_version"
	// CreatedAtKey and UpdatedAtKey are when the record was created and
	// last changed, in UTC.
	CreatedAtKey = "_created_at"
	UpdatedAtKey = "_updated_at"
	// CreatedByKey and UpdatedByKey name who created and last changed the
	// record, as "user:<id>", "token:<id>" or "system". They are left out
	// for visitors and for principals that read only through the Public
	// role.
	CreatedByKey = "_created_by"
	UpdatedByKey = "_updated_by"
	// OwnerKey names the user who owns the record (ADR 0043), as
	// "user:<id>", or holds nil for a record nobody owns. Unlike
	// _created_by it is a user, never a token or the system, and it can be
	// transferred. Its column has the same name, so it never clashes with a
	// field.
	OwnerKey = "_owner"
)

// SystemFields are the keys of the fields present on every record and
// managed by Pannier. Input that sets them is rejected.
var SystemFields = []string{"id", VersionKey, CreatedAtKey, UpdatedAtKey, CreatedByKey, UpdatedByKey, OwnerKey}

// SystemColumns are the database columns that hold the system fields, in
// the same order as SystemFields. A field cannot have one of these names.
var SystemColumns = []string{"id", "version", "created_at", "updated_at", "created_by", "updated_by", OwnerKey}

// SystemColumn returns the column that holds the system field key, and
// whether key is a system field.
func SystemColumn(key string) (string, bool) {
	if i := slices.Index(SystemFields, key); i >= 0 {
		return SystemColumns[i], true
	}
	return "", false
}

// AuthorKeys are the system fields that name who made or owns a record.
// They are left out for visitors and for principals that read only through
// the Public role.
var AuthorKeys = []string{CreatedByKey, UpdatedByKey, OwnerKey}

// PublishedTable returns the table that holds a drafts collection's
// published copies: the collection's name and "__published".
func PublishedTable(c *Collection) string { return c.Name + publishedSuffix }

const publishedSuffix = "__published"

// ReleaseTable returns the table that holds a drafts collection's release
// copies (ADR 0031, section 3): the version of each record a release pins,
// one row per record and release, so a release can be previewed with
// filters, sorting and paging. The collection's name and "__release".
func ReleaseTable(c *Collection) string { return c.Name + releaseSuffix }

const releaseSuffix = "__release"

// CollectionKey is the key of a validation error about the collection as a
// whole rather than one field, such as creating a second record in a single
// collection. No field can have this name.
const CollectionKey = "_collection"

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// InGroup puts c in the sidebar group named group (see Group) and returns
// c, so a collection a function returns can be given a group where it is
// listed:
//
//	Collections: []*schema.Collection{Pages, menus.Collection().InGroup("Site")},
func (c *Collection) InGroup(group string) *Collection {
	c.Group = group
	return c
}

// Field returns the field with the given name, or nil.
func (c *Collection) Field(name string) *Field {
	for _, f := range c.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// check fills defaults and reports the first problem with the definition.
func (c *Collection) check() error {
	if !namePattern.MatchString(c.Name) || strings.Contains(c.Name, "__") {
		return fmt.Errorf("collection %q: name must be snake_case without double underscores, start with a letter and be at most 63 characters", c.Name)
	}
	if strings.HasPrefix(c.Name, "pannier_") {
		return fmt.Errorf("collection %q: names starting with pannier_ are reserved", c.Name)
	}
	if err := c.checkKind(); err != nil {
		return err
	}
	if c.Drafts && len(PublishedTable(c)) > 63 {
		return fmt.Errorf("collection %q: with drafts, its published table %q would be longer than 63 characters; shorten the name", c.Name, PublishedTable(c))
	}
	if c.Group != "" && (strings.TrimSpace(c.Group) != c.Group || strings.ContainsAny(c.Group, "\n\t")) {
		return fmt.Errorf("collection %q: Group %q must be a label without leading or trailing spaces", c.Name, c.Group)
	}
	if err := c.checkIcon(); err != nil {
		return err
	}
	if c.Label == "" {
		c.Label = humanize(c.Name)
	}
	if c.Singular == "" {
		c.Singular = c.Label
	}
	if err := c.takeReverse(); err != nil {
		return err
	}
	if len(c.Fields) == 0 {
		return fmt.Errorf("collection %q: needs at least one field", c.Name)
	}
	if err := c.addSEOFields(); err != nil {
		return err
	}
	if err := c.addTreeFields(); err != nil {
		return err
	}

	seen := map[string]bool{}
	pageLayout := ""
	for _, f := range c.Fields {
		if f != nil && f.PageLayout {
			if pageLayout != "" {
				return fmt.Errorf("collection %q: fields %q and %q both have PageLayout; one blocks field is a page's main content", c.Name, pageLayout, f.Name)
			}
			pageLayout = f.Name
		}
		if f == nil {
			return fmt.Errorf("collection %q: has a nil field", c.Name)
		}
		if !namePattern.MatchString(f.Name) {
			return fmt.Errorf("collection %q, field %q: name must be snake_case and start with a letter", c.Name, f.Name)
		}
		if slices.Contains(SystemColumns, f.Name) {
			return fmt.Errorf("collection %q, field %q: this name is reserved for a system field", c.Name, f.Name)
		}
		if seen[f.Name] {
			return fmt.Errorf("collection %q: field %q is defined twice", c.Name, f.Name)
		}
		if c.Single && f.Unique && f.Sequence == "" {
			return fmt.Errorf("collection %q, field %q: a single collection holds one record, so its fields cannot be unique", c.Name, f.Name)
		}
		seen[f.Name] = true
		if err := c.checkField(f); err != nil {
			return err
		}
	}

	c.assignLabelKeys()

	if c.TitleField == "" {
		for _, f := range c.Fields {
			if f.Kind == KindText && f.ReadDefault == nil {
				c.TitleField = f.Name
				break
			}
		}
	}
	if c.TitleField != "" {
		f := c.Field(c.TitleField)
		if f == nil {
			return fmt.Errorf("collection %q: title field %q does not exist", c.Name, c.TitleField)
		}
		if !f.Sortable() {
			return fmt.Errorf("collection %q: title field %q is a %s field; choose a field that holds one plain value", c.Name, c.TitleField, f.Kind)
		}
		// A text title is the editor's heading, so it stays at the top.
		if f.Kind == KindText && (f.Sidebar || f.Collapsed) {
			return fmt.Errorf("collection %q, field %q: the title field is the editor's heading, so it cannot be in the sidebar or collapsed", c.Name, f.Name)
		}
	}
	if err := c.checkSEO(); err != nil {
		return err
	}
	if err := c.checkTabs(); err != nil {
		return err
	}
	if err := c.checkRules(); err != nil {
		return err
	}
	if err := c.checkWriteRules(); err != nil {
		return err
	}
	if err := c.checkViews(); err != nil {
		return err
	}
	return c.checkColumns()
}

// UsesTabs reports whether the editor shows a tab bar for the collection:
// whether any of its fields has a tab (ADR 0041).
func (c *Collection) UsesTabs() bool {
	return slices.ContainsFunc(c.Fields, func(f *Field) bool { return f.Tab != "" })
}

// checkTabs reports the first problem with FirstTab and the fields' tabs.
func (c *Collection) checkTabs() error {
	if c.FirstTab != "" && strings.TrimSpace(c.FirstTab) == "" {
		return fmt.Errorf("collection %q: FirstTab needs a title", c.Name)
	}
	if c.FirstTab != "" && !c.UsesTabs() {
		return fmt.Errorf("collection %q: FirstTab names the first tab, but no field has a tab", c.Name)
	}
	for _, f := range c.Fields {
		if f.Tab != "" && isSEOField(c, f.Name) {
			return fmt.Errorf("collection %q, field %q: the search engine fields have a tab of their own in a collection with tabs, so this field cannot have a tab", c.Name, f.Name)
		}
	}
	return nil
}

// checkColumns reports the first problem with Columns.
func (c *Collection) checkColumns() error {
	seen := map[string]bool{}
	for _, name := range c.Columns {
		f := c.Field(name)
		switch {
		case f == nil:
			return fmt.Errorf("collection %q: column %q is not a field of the collection", c.Name, name)
		case seen[name]:
			return fmt.Errorf("collection %q: column %q is listed twice", c.Name, name)
		case name == c.TitleField:
			return fmt.Errorf("collection %q: column %q is the title field, which is always the first column", c.Name, name)
		case !f.Columnable():
			return fmt.Errorf("collection %q: column %q is a %s field, which a table cell cannot show", c.Name, name, f.Kind)
		}
		seen[name] = true
	}
	return nil
}

// Columnable reports whether the admin's table can show the field in a
// cell: rich text, JSON, links and lists of items it cannot.
func (f *Field) Columnable() bool {
	return f.Kind != KindRichText && f.Kind != KindJSON && f.Kind != KindLink && !f.IsList()
}

// DefaultColumns returns the columns the admin's table shows until an
// editor chooses others: Columns, or else up to three short fields in
// declaration order.
func (c *Collection) DefaultColumns() []string {
	if len(c.Columns) > 0 {
		return c.Columns
	}
	out := []string{}
	for _, f := range c.Fields {
		if len(out) == 3 {
			break
		}
		switch f.Kind {
		case KindSelect, KindMultiSelect, KindBoolean, KindInteger, KindDecimal, KindDate, KindDateTime, KindRelation, KindRelations:
			if f.Name != c.TitleField {
				out = append(out, f.Name)
			}
		}
	}
	return out
}

func (c *Collection) checkField(f *Field) error {
	return c.checkFieldIn(f, fmt.Sprintf("collection %q, field %q", c.Name, f.Name), c.Fields, 0)
}

// checkLayout checks a field's admin layout options (Section, Sidebar,
// Collapsed, Tab and Half). depth is the number of lists around the field.
func checkLayout(f *Field, where string, depth int) error {
	if f.Half {
		switch {
		case f.Kind == KindRichText, f.Kind == KindJSON, f.IsList():
			return fmt.Errorf("%s: a %s field is always full width, so it cannot be half width", where, f.Kind)
		case f.Sidebar:
			return fmt.Errorf("%s: a sidebar field is always full width in the right column, so it cannot be half width", where)
		}
	}
	if f.PageLayout {
		switch {
		case depth > 0:
			return fmt.Errorf("%s: PageLayout marks a collection's own blocks field; a sub-field of an item cannot have it", where)
		case f.Kind != KindBlocks:
			return fmt.Errorf("%s: PageLayout marks a blocks field, not a %s field", where, f.Kind)
		case f.Sidebar, f.Collapsed:
			return fmt.Errorf("%s: the page layout's field is the page's main content, so it cannot be in the sidebar or collapsed", where)
		case f.When != nil:
			return fmt.Errorf("%s: the page layout's field is the page's main content, so a rule cannot hide it", where)
		}
	}
	if f.Section == "" && !f.Sidebar && !f.Collapsed && f.Tab == "" {
		return nil
	}
	if depth > 0 {
		return fmt.Errorf("%s: Section, Sidebar, Collapsed and Tab place a collection's own fields; a sub-field of an item cannot have them", where)
	}
	if f.Section != "" && strings.TrimSpace(f.Section) == "" {
		return fmt.Errorf("%s: a section needs a title", where)
	}
	if f.Tab != "" && strings.TrimSpace(f.Tab) == "" {
		return fmt.Errorf("%s: a tab needs a title", where)
	}
	if f.Tab != "" && f.Sidebar {
		return fmt.Errorf("%s: a sidebar field cannot have a tab; the right column is outside the tabs", where)
	}
	if f.Collapsed && f.Required {
		return fmt.Errorf("%s: a required field cannot be collapsed; editors would have to open it to fill it in", where)
	}
	if f.Collapsed && f.Sidebar {
		return fmt.Errorf("%s: a sidebar field cannot be collapsed; only fields in the main column collapse", where)
	}
	return nil
}

// CanIndex reports whether f, one of c's own fields, accepts Indexed
// (ADR 0048): a sortable column of bounded size, not localized, in a
// collection that can hold multiple records.
func (c *Collection) CanIndex(f *Field) bool {
	return !c.Single && !f.Localized && f.Sortable() && f.Kind != KindLongText
}

// checkFieldIn checks a field among its siblings: the collection's fields,
// or an item's sub-fields when depth (the number of lists around it) is
// more than zero.
func (c *Collection) checkFieldIn(f *Field, where string, siblings []*Field, depth int) error {
	if f.Indexed {
		switch {
		case depth > 0:
			return fmt.Errorf("%s: Indexed needs a column of its own, so it cannot apply to a sub-field", where)
		case c.Single:
			return fmt.Errorf("%s: Indexed needs a collection that can hold multiple records", where)
		case f.Localized:
			return fmt.Errorf("%s: Indexed does not cover localized values and their fallbacks", where)
		case !f.Sortable() || f.Kind == KindLongText:
			return fmt.Errorf("%s: Indexed needs a sortable column of bounded size, got %s", where, f.Kind)
		}
	}
	if err := checkLayout(f, where, depth); err != nil {
		return err
	}
	if f.Sequence != "" {
		if err := c.checkSequence(f, where, depth); err != nil {
			return err
		}
	}
	if err := c.checkOwnership(f, where, depth); err != nil {
		return err
	}
	if err := checkTones(f, where); err != nil {
		return err
	}
	if f.many && f.Kind != KindMultiSelect {
		return fmt.Errorf("%s: Many applies to a select field, not a %s field", where, f.Kind)
	}
	if (f.MinItems != 0 || f.MaxItems != 0) && !f.IsList() && f.Kind != KindMultiSelect && f.Kind != KindRelations {
		return fmt.Errorf("%s: only a group, blocks, multi-select or relations field has a number of items", where)
	}
	if (len(f.Fields) > 0 || len(f.Blocks) > 0) && !f.IsList() {
		return fmt.Errorf("%s: only a group or blocks field has sub-fields", where)
	}
	if f.ReadDefault != nil {
		// Strings (ADR 0040): a text a read gives in place of nothing.
		if _, ok := f.ReadDefault.(string); !ok || (f.Kind != KindText && f.Kind != KindLongText) || depth > 0 {
			return fmt.Errorf("%s: ReadDefault is a text for a collection's own text or long text field", where)
		}
	}
	switch f.Kind {
	case KindGroup, KindBlocks:
		if err := c.checkList(f, where, depth); err != nil {
			return err
		}
	case KindText, KindLongText, KindBoolean, KindInteger, KindDate, KindDateTime:
	case KindDecimal:
		if f.Places < 0 || f.Places > 10 {
			return fmt.Errorf("%s: a decimal field keeps 0 to 10 places, not %d", where, f.Places)
		}
	case KindSlug:
		if f.Source != "" {
			source := fieldNamed(siblings, f.Source)
			if source == nil || (source.Kind != KindText && source.Kind != KindLongText) {
				if depth > 0 {
					return fmt.Errorf("%s: slug source %q must be a text field of the same item", where, f.Source)
				}
				return fmt.Errorf("%s: slug source %q must be a text field of the same collection", where, f.Source)
			}
		}
	case KindSelect:
		if len(f.Options) == 0 {
			return fmt.Errorf("%s: a select field needs at least one option", where)
		}
	case KindRelation:
		if f.Target == "" {
			return fmt.Errorf("%s: a relation field needs a target collection", where)
		}
	case KindMedia:
		if f.Unique {
			return fmt.Errorf("%s: a media field cannot be unique", where)
		}
		if f.Default != nil {
			return fmt.Errorf("%s: a media field cannot have a default", where)
		}
		for _, t := range f.Accept {
			if !strings.Contains(t, "/") || strings.HasPrefix(t, "*") {
				return fmt.Errorf("%s: accepted type %q must look like \"image/*\" or \"application/pdf\"", where, t)
			}
		}
	case KindLink:
		if err := checkLink(f, where); err != nil {
			return err
		}
	case KindEmail, KindURL:
	case KindColor:
		if f.MaxLength != 0 {
			return fmt.Errorf("%s: a colour field is always 7 characters long and cannot have a maximum length", where)
		}
	case KindJSON:
		if f.Unique {
			return fmt.Errorf("%s: a JSON field cannot be unique", where)
		}
	case KindRichText:
		if f.Unique {
			return fmt.Errorf("%s: a rich text field cannot be unique", where)
		}
		if f.Default != nil {
			return fmt.Errorf("%s: a rich text field cannot have a default", where)
		}
	case KindMultiSelect:
		if err := checkMany(f, where); err != nil {
			return err
		}
		if depth > 0 {
			break // Stored in its item, not in a side table.
		}
		if err := c.checkLinkTable(f, where); err != nil {
			return err
		}
	case KindRelations:
		if f.Target == "" {
			return fmt.Errorf("%s: a relations field needs a target collection", where)
		}
		if f.Unique {
			return fmt.Errorf("%s: a relations field cannot be unique", where)
		}
		if f.Default != nil {
			return fmt.Errorf("%s: a relations field cannot have a default", where)
		}
		if f.MaxItems < 0 || f.MinItems < 0 || (f.MaxItems > 0 && f.MinItems > f.MaxItems) {
			return fmt.Errorf("%s: MinItems must be 0 to MaxItems, and MaxItems at least 0", where)
		}
		if depth > 0 {
			break // Stored in its item, not in a link table.
		}
		if err := c.checkLinkTable(f, where); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s: unknown kind %q", where, f.Kind)
	}
	if len(f.Accept) > 0 && f.Kind != KindMedia && f.Kind != KindLink {
		return fmt.Errorf("%s: only a media or link field accepts file types", where)
	}
	if (len(f.Targets) > 0 && !f.defaultTargets || len(f.LinkKinds) > 0) && f.Kind != KindLink {
		return fmt.Errorf("%s: only a link field has Targets and LinkKinds", where)
	}
	if f.Images && f.Kind != KindRichText {
		return fmt.Errorf("%s: only a rich text field can allow images", where)
	}
	if f.UploadFolder != "" {
		uploads := f.Kind == KindMedia || f.Kind == KindRichText && f.Images || f.Kind == KindLink && f.AllowsLink(LinkMedia)
		if !uploads {
			return fmt.Errorf("%s: only a media field, a link field that allows files or a rich text field with images has an upload folder", where)
		}
		if _, err := SplitFolderPath(f.UploadFolder); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	if f.Default != nil {
		if _, problem := f.normalize(f.Default); problem != nil {
			return fmt.Errorf("%s: default value %v is not valid: %s", where, f.Default, problem.rule)
		}
	}
	return nil
}

// checkLink checks a link field's options.
func checkLink(f *Field, where string) error {
	if f.Unique {
		return fmt.Errorf("%s: a link field cannot be unique", where)
	}
	if f.Default != nil {
		return fmt.Errorf("%s: a link field cannot have a default", where)
	}
	if f.MaxLength != 0 {
		return fmt.Errorf("%s: a link's parts have fixed limits, so a link field cannot have a maximum length", where)
	}
	seen := map[LinkKind]bool{}
	for _, k := range f.LinkKinds {
		if !slices.Contains(AllLinkKinds, k) {
			return fmt.Errorf("%s: unknown link kind %q; use schema.LinkRecord, schema.LinkURL or schema.LinkMedia", where, k)
		}
		if seen[k] {
			return fmt.Errorf("%s: link kind %q is listed twice", where, k)
		}
		seen[k] = true
	}
	if len(f.Accept) > 0 && !f.AllowsLink(LinkMedia) {
		return fmt.Errorf("%s: Accept limits links to files, but the field does not allow them", where)
	}
	for _, t := range f.Accept {
		if !strings.Contains(t, "/") || strings.HasPrefix(t, "*") {
			return fmt.Errorf("%s: accepted type %q must look like \"image/*\" or \"application/pdf\"", where, t)
		}
	}
	if !f.defaultTargets && len(f.Targets) > 0 && !f.AllowsLink(LinkRecord) {
		return fmt.Errorf("%s: Targets names collections for links to records, but the field does not allow them", where)
	}
	return nil
}

// humanize turns "published_at" into "Published at".
func humanize(name string) string {
	words := strings.ReplaceAll(name, "_", " ")
	runes := []rune(words)
	if len(runes) > 0 {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return string(runes)
}

// checkLinkTable checks the names of the link tables a many-to-many
// field's links, or a multi-select's values, are kept in.
func (c *Collection) checkLinkTable(f *Field, where string) error {
	if table := LinkTable(c, f); len(table) > 63 {
		return fmt.Errorf("%s: its link table name %q is longer than 63 characters; shorten the collection or field name", where, table)
	}
	if c.Drafts && (f.Name == "published" || strings.HasPrefix(f.Name, "published__")) {
		return fmt.Errorf("%s: in a collection with drafts, %s is the published table's name; call the field something else", where, LinkTable(c, f))
	}
	if table := LinkTableOf(PublishedTable(c), f); c.Drafts && len(table) > 63 {
		return fmt.Errorf("%s: its published link table name %q is longer than 63 characters; shorten the collection or field name", where, table)
	}
	return nil
}

// checkMany checks a multi-select (ADR 0041): options without duplicates,
// limits that fit them, and a default that is a list of them.
func checkMany(f *Field, where string) error {
	if len(f.Options) == 0 {
		return fmt.Errorf("%s: a select field needs at least one option", where)
	}
	for i, o := range f.Options {
		if strings.TrimSpace(o) == "" || strings.TrimSpace(o) != o {
			return fmt.Errorf("%s: option %q is empty or has spaces around it", where, o)
		}
		if slices.Contains(f.Options[:i], o) {
			return fmt.Errorf("%s: option %q is listed twice", where, o)
		}
		if utf8.RuneCountInString(o) > f.MaxLen() {
			return fmt.Errorf("%s: option %q is longer than %d characters", where, o, f.MaxLen())
		}
	}
	if f.Unique {
		return fmt.Errorf("%s: a multi-select field cannot be unique", where)
	}
	if f.MaxItems < 0 || f.MinItems < 0 || (f.MaxItems > 0 && f.MinItems > f.MaxItems) || f.MinItems > len(f.Options) {
		return fmt.Errorf("%s: MinItems must be 0 to MaxItems and to the number of options, and MaxItems at least 0", where)
	}
	if f.Default != nil {
		if _, problem := f.normalize(f.Default); problem != nil {
			return fmt.Errorf("%s: its default must be a list of its options", where)
		}
	}
	return nil
}
