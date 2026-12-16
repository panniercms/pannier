package tsgen

import "strings"

// Menus (ADR 0040, phase 3): a menu record has _menu, its entries as the
// reader should see them.

// writeMenuItem writes the MenuItem type.
func writeMenuItem(b *strings.Builder) {
	b.WriteString(`
/** An entry of a menu as the reader should see it (_menu). */
export interface MenuItem {
    /** The entry's link's label, else the page's title in the locale read. */
    label: string;
    /** Where the entry leads: an absolute URL, or an address as written (mailto:, tel:). */
    url: string;
    new_tab: boolean;
    /** The entries under it, one level down; left out when there are none. */
    children?: MenuItem[];
}
`)
}

// writeMenuKey writes a menu record's _menu.
func writeMenuKey(b *strings.Builder) {
	b.WriteString("    /** The menu as the reader should see it: entries whose link does not resolve are left out with the entries under them. In reads of one record; a list has it only when fields names _menu. */\n    _menu?: MenuItem[];\n")
}
