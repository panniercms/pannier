package schema

import "fmt"

// Page trees (ADR 0040, section 2). A collection with Tree holds pages
// under pages: each record may have a parent in the same collection, slugs
// are unique among siblings, and the store keeps every record's path
// ("/about/team") in a table of its own, so moving a parent writes one
// version, not one per descendant. See docs/trees.md.

const (
	// ParentField is the name of the relation a tree collection's records
	// point at their parent with. Tree adds it unless the collection
	// declares it.
	ParentField = "parent"
	// PathKey is the system key that holds a tree record's path, such as
	// "/about/team", in the read's locale and copy, or null when the record
	// is not in the tree there (its slug is empty, or an ancestor is not
	// published). It is also a route placeholder: {_path}.
	PathKey = "_path"
	// BreadcrumbsKey is the computed key that holds a tree record's
	// ancestors and the record itself, root first.
	BreadcrumbsKey = "_breadcrumbs"
	// DefaultTreeDepth is how many levels deep a tree goes unless TreeDepth
	// says otherwise, and MaxTreeDepth the most it may allow.
	DefaultTreeDepth = 5
	MaxTreeDepth     = 10
)

// Depth returns how many levels deep c's tree may go: TreeDepth, or
// DefaultTreeDepth when it is not set. It is 0 for a collection without
// Tree.
func (c *Collection) Depth() int {
	switch {
	case !c.Tree:
		return 0
	case c.TreeDepth == 0:
		return DefaultTreeDepth
	}
	return c.TreeDepth
}

// TreeSlug returns the slug field a tree collection's paths are made of,
// or nil for a collection without Tree.
func (c *Collection) TreeSlug() *Field {
	if !c.Tree {
		return nil
	}
	for _, f := range c.Fields {
		if f.Kind == KindSlug {
			return f
		}
	}
	return nil
}

// addTreeFields adds the parent relation Tree brings when c does not
// declare it, and checks the tree's options. It may run again on the same
// collection, like addSEOFields.
func (c *Collection) addTreeFields() error {
	if !c.Tree {
		if c.TreeDepth != 0 {
			return fmt.Errorf("collection %q: TreeDepth needs Tree", c.Name)
		}
		return nil
	}
	if c.Single {
		return fmt.Errorf("collection %q: a single collection holds one record, so it cannot be a tree", c.Name)
	}
	if c.TreeDepth < 0 || c.TreeDepth > MaxTreeDepth {
		return fmt.Errorf("collection %q: TreeDepth is %d; give 1 to %d, or 0 for %d", c.Name, c.TreeDepth, MaxTreeDepth, DefaultTreeDepth)
	}
	var slugs []*Field
	for _, f := range c.Fields {
		if f != nil && f.Kind == KindSlug {
			slugs = append(slugs, f)
		}
	}
	if len(slugs) != 1 {
		return fmt.Errorf("collection %q: a tree builds its paths from one slug field, and it has %d; declare exactly one", c.Name, len(slugs))
	}
	if slugs[0].Unique {
		return fmt.Errorf("collection %q, field %q: in a tree, slugs are unique among siblings, not across the collection (/about/team and /careers/team may both exist); remove Unique", c.Name, slugs[0].Name)
	}
	if f := c.Field(ParentField); f != nil {
		if f.Kind != KindRelation || f.Target != c.Name {
			return fmt.Errorf("collection %q, field %q: with Tree this name is the relation to the parent page; declare it as Relation(%q, %q) or call it something else", c.Name, f.Name, ParentField, c.Name)
		}
		if f.Localized {
			return fmt.Errorf("collection %q, field %q: a page has the same place in every language, so its parent cannot be localized", c.Name, f.Name)
		}
		return nil
	}
	parent := Relation(ParentField, c.Name, builtinText("server.tree.field.parent"))
	parent.Sidebar, parent.builtin = true, true
	c.Fields = append(c.Fields, parent)
	return nil
}
