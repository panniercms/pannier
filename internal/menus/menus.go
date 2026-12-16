// Package menus holds what the menus of ADR 0040 (phase 3) are made of
// without a database or HTTP: the collection pannier.Menus returns, and the
// names of its fields. The root package resolves a menu for a reader
// (_menu) and gives templates the menu view function.
package menus

import "github.com/panniercms/pannier/schema"

// Name is the collection's name, unless the application renames it.
const Name = "menus"

// Key is the computed key that holds a menu as visitors should see it:
// its entries with links resolved for the reader, those that do not
// resolve left out with their children.
const Key = "_menu"

// The fields of the collection and of its items, by name.
const (
	FieldTitle    = "title"
	FieldKey      = "key"
	FieldItems    = "items"
	FieldLink     = "link"
	FieldChildren = "children"
)

// The most entries a menu, and an entry's children, may hold.
const (
	MaxItems    = 50
	MaxChildren = 30
)

// Collection returns a new menus collection: one menu per record, two
// levels deep, each entry a link. With localized, each language has its own
// list of entries; otherwise every language shares one, and an entry
// without a label reads its page's title in the language read.
func Collection(localized bool) *schema.Collection {
	// An entry is a link, whose own label is the entry's: one label to
	// write, which an empty one leaves to the page's title.
	item := func(children []*schema.Field) []*schema.Field {
		return append([]*schema.Field{
			schema.Link(FieldLink, schema.Required, schema.Label("Link"),
				schema.Help("Leave the label empty to show the page's title, in each language.")),
		}, children...)
	}
	itemOptions := []schema.Option{schema.Label("Entries"), schema.MaxItems(MaxItems),
		schema.Help("The menu's entries, in order, each linking to content, an address or a file. An entry whose content is not published stays off the site until it is.")}
	if localized {
		itemOptions = append(itemOptions, schema.Localized)
	}
	return &schema.Collection{
		Name:       Name,
		Label:      "Menus",
		Singular:   "Menu",
		TitleField: FieldTitle,
		Fields: []*schema.Field{
			schema.Text(FieldTitle, schema.Required, schema.Max(120), schema.Label("Title"),
				schema.Help("What editors call the menu, such as Main menu.")),
			schema.Slug(FieldKey, FieldTitle, schema.Required, schema.Unique, schema.Max(63), schema.Label("Key"), schema.Sidebar, schema.UsedInCode,
				schema.Help("What the site's templates ask for, such as main or footer. Changing it takes the menu off the site until the templates ask for the new key.")),
			schema.Group(FieldItems, item([]*schema.Field{
				schema.Group(FieldChildren, item(nil), schema.Label("Submenu"), schema.MaxItems(MaxChildren),
					schema.Help("Entries shown under this one, one level down.")),
			}), itemOptions...),
		},
		Columns: []string{FieldKey},
	}
}
