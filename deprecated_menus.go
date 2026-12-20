package pannier

import (
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
)

// The menus' names before they moved to package pannier/menus (ADR 0054,
// step 1). They go in the next release. go fix -inline ./... rewrites a
// site's uses of them, but LocalizedMenus, a variable, which it leaves
// alone: write menus.Localized instead. See docs/upgrading.md.

// MenusCollection is the name of the collection Menus returns.
//
// Deprecated: use menus.Name.
//
//go:fix inline
const MenusCollection = menus.Name

// MenuKey is the computed key of a menu record.
//
// Deprecated: use menus.Key.
//
//go:fix inline
const MenuKey = menus.Key

// MenusOption changes the collection Menus returns.
//
// Deprecated: use menus.Option.
//
//go:fix inline
type MenusOption = menus.Option

// LocalizedMenus gives each language its own list of entries.
//
// Deprecated: use menus.Localized. go fix does not rewrite a variable.
var LocalizedMenus = menus.Localized

// Menus returns the menus collection.
//
// Deprecated: use menus.Collection.
//
//go:fix inline
func Menus(options ...menus.Option) *schema.Collection {
	return menus.Collection(options...)
}

// MenuItem is an entry of a menu as a reader sees it.
//
// Deprecated: use menus.Item.
//
//go:fix inline
type MenuItem = menus.Item

// MenuLink is an entry of a menu as the menu view function gives it.
//
// Deprecated: use menus.Link.
//
//go:fix inline
type MenuLink = menus.Link
