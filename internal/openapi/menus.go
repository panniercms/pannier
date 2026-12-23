package openapi

// Menus (ADR 0040, phase 3): a menu record has _menu, its entries as the
// reader should see them.

const menuNote = "The menu as the reader should see it: entries whose link does not resolve for the reader " +
	"(an unpublished page, for a visitor) are left out with the entries under them, and an entry without a label " +
	"reads its page's title in the locale read. In reads of one record; a list returns it only when fields names _menu."

// menuProperty adds _menu to the record schema of the menus collection.
func menuProperty(s Object) {
	s["properties"].(Object)["_menu"] = Object{"type": "array", "items": ref("MenuItem"), "readOnly": true, "description": menuNote}
}

// menuItemSchema returns the MenuItem schema: an entry of _menu.
func menuItemSchema() Object {
	return Object{
		"type":     "object",
		"required": []string{"label", "url", "new_tab"},
		"properties": Object{
			"label":    Object{"type": "string", "description": "The entry's link's label, else the page's title in the locale read."},
			"url":      Object{"type": "string", "description": "Where the entry leads: an absolute URL, or an address as written (mailto:, tel:)."},
			"new_tab":  Object{"type": "boolean"},
			"children": Object{"type": "array", "items": ref("MenuItem"), "description": "The entries under it, one level down; left out when there are none."},
		},
	}
}
