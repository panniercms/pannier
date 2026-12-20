package schema

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Icons are the line icons a collection may name in Icon: lucide's names
// (https://lucide.dev/icons), in kebab-case, for the kinds of content a site
// holds. The admin ships exactly these (admin/src/lib/collectionIcon.ts, kept
// in step by a test), so its bundle does not carry every lucide icon. The
// list and what each is for are in docs/admin-layout.md#icons.
var Icons = []string{
	// Writing and messages.
	"newspaper", "file", "files", "file-text", "book-open", "pen-line",
	"quote", "megaphone", "message-square", "mail", "bookmark",
	// Media.
	"image", "images", "camera", "video", "film", "music", "mic",
	// People and organisations.
	"users-round", "user-round", "building-2", "briefcase",
	"graduation-cap", "award", "trophy",
	// Organising.
	"tag", "tags", "folder", "folder-kanban", "layers", "library-big",
	"list-tree", "clipboard-list", "layout-template",
	// The site around the content.
	"signpost", "languages", "sliders-horizontal", "settings", "link",
	"globe", "house", "scale",
	// Shops, places and time.
	"shopping-bag", "package", "store", "ticket", "calendar-days", "clock",
	"map-pin", "map", "bed-double",
	// Everything else.
	"star", "heart", "circle-help", "lightbulb", "rocket",
	"utensils-crossed", "leaf", "palette",
}

// WithIcon sets c's Icon and returns c, so a collection a function returns
// can be given an icon where it is listed:
//
//	menus.Collection().InGroup("Site").WithIcon("list-tree")
func (c *Collection) WithIcon(icon string) *Collection {
	c.Icon = icon
	return c
}

var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// checkIcon refuses an Icon that is not in Icons, suggesting the kebab-case
// name when the developer wrote lucide's component name ("MapPin").
func (c *Collection) checkIcon() error {
	if c.Icon == "" || slices.Contains(Icons, c.Icon) {
		return nil
	}
	hint := "see docs/admin-layout.md#icons for the list"
	kebab := strings.ToLower(camelBoundary.ReplaceAllString(strings.ReplaceAll(c.Icon, "_", "-"), "$1-$2"))
	if kebab != c.Icon && slices.Contains(Icons, kebab) {
		hint = fmt.Sprintf("did you mean %q?", kebab)
	}
	return fmt.Errorf("collection %q: Icon %q is not one Pannier supports; %s", c.Name, c.Icon, hint)
}

// ActionIcons are the icons a record action may name besides Icons (ADR
// 0050): lucide's names for things done to a record. The admin ships
// exactly these too (admin/src/lib/actionIcon.ts, kept in step by a test).
var ActionIcons = []string{
	"check", "check-check", "log-in", "log-out", "circle-x", "ban", "send",
	"truck", "undo-2", "refresh-cw", "archive", "flag", "copy", "printer",
	"credit-card", "rotate-ccw",
}

// ActionIcon reports whether a record action may name icon: one of
// ActionIcons or Icons, or none.
func ActionIcon(icon string) bool {
	return icon == "" || slices.Contains(ActionIcons, icon) || slices.Contains(Icons, icon)
}
