package tsgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/schema"
)

// Groups and blocks (ADR 0025) become item interfaces. A block is one
// interface wherever it is used, named after it (HeroBlock); a blocks field
// is a union of its blocks named after what holds it (PageSections); a
// group's item is named after what holds it too (ArticleFaqItem). Each has
// an Input twin for writes, where a new item has no _key yet.

// fieldType returns a field's type as it is declared in an interface whose
// type name is owner: in a read, or with input in a write.
func fieldType(owner string, f *schema.Field, input bool) string {
	if f.Kind == schema.KindLink {
		if f.Required && f.When == nil {
			return linkType(f, input)
		}
		return linkType(f, input) + " | null"
	}
	if !f.IsList() {
		return nullable(f)
	}
	t := listItemType(owner, f, input) + "[]"
	if input && (!f.Required || f.When != nil) {
		t += " | null"
	}
	return t
}

// listItemType names the type of a list field's items.
func listItemType(owner string, f *schema.Field, input bool) string {
	name := owner + pascal(f.Name)
	if f.Kind == schema.KindGroup {
		name += "Item"
	}
	if input {
		name += "Input"
	}
	return name
}

// pascal turns "opening_hours" into "OpeningHours".
func pascal(name string) string {
	var out strings.Builder
	for word := range strings.SplitSeq(name, "_") {
		if word != "" {
			out.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return out.String()
}

// writeBlocks declares every block type, once.
func writeBlocks(b *strings.Builder, reg *schema.Registry) {
	inDrafts := map[*schema.Block]bool{}
	for _, c := range reg.Collections() {
		if !c.Drafts {
			continue
		}
		var visit func(fields []*schema.Field)
		visit = func(fields []*schema.Field) {
			for _, f := range fields {
				for _, block := range f.Blocks {
					inDrafts[block] = true
					visit(block.Fields)
				}
				visit(f.Fields)
			}
		}
		visit(c.Fields)
	}
	for _, block := range openapi.Blocks(reg) {
		name := openapi.BlockTypeName(block)
		note := fmt.Sprintf("A %s block.", strings.ToLower(block.Label))
		if block.Help != "" {
			note += " " + block.Help
		}
		writeItem(b, reg, name, note, block.Fields, block.Name, inDrafts[block])
		writeItemTypes(b, reg, name, block.Fields, inDrafts[block])
	}
}

// writeItemTypes declares the item types of the list fields among fields,
// which belong to the type owner, and of the lists inside their items.
// drafts says the items may be in a working copy.
func writeItemTypes(b *strings.Builder, reg *schema.Registry, owner string, fields []*schema.Field, drafts bool) {
	for _, f := range fields {
		switch f.Kind {
		case schema.KindGroup:
			name := listItemType(owner, f, false)
			writeItem(b, reg, name, fmt.Sprintf("An item of %s.", strings.ToLower(f.Label)), f.Fields, "", drafts)
			writeItemTypes(b, reg, name, f.Fields, drafts)
		case schema.KindBlocks:
			for _, input := range []bool{false, true} {
				members := make([]string, len(f.Blocks))
				for i, block := range f.Blocks {
					members[i] = openapi.BlockTypeName(block)
					if input {
						members[i] += "Input"
					}
				}
				if input {
					fmt.Fprintf(b, "\n/** %s, as a write sends it. */\n", listItemType(owner, f, false))
				} else {
					fmt.Fprintf(b, "\n/** One of the blocks of %s: its _type says which. */\n", strings.ToLower(f.Label))
				}
				fmt.Fprintf(b, "export type %s = %s;\n", listItemType(owner, f, input), strings.Join(members, " | "))
			}
		}
	}
}

// writeItem declares an item interface and its Input twin. blockName is
// the block type's name, or "" for a group's item. drafts says the item
// may be in a working copy, where required fields may be empty.
func writeItem(b *strings.Builder, reg *schema.Registry, name, note string, fields []*schema.Field, blockName string, drafts bool) {
	if drafts {
		note += " In a working copy, required fields may still be empty."
	}
	fmt.Fprintf(b, "\n/** %s */\n", note)
	fmt.Fprintf(b, "export interface %s {\n", name)
	b.WriteString("    _key: string;\n")
	if blockName != "" {
		fmt.Fprintf(b, "    _type: %s;\n", strconv.Quote(blockName))
	}
	for _, f := range fields {
		writeComment(b, f, openapi.PointsAtDrafts(reg, f))
		fmt.Fprintf(b, "    %s: %s;\n", f.Name, fieldType(name, openapi.ReadField(reg, f, false), false))
	}
	b.WriteString("}\n")

	fmt.Fprintf(b, "\n/** %s, as a write sends it. Leave _key out of a new item. */\n", name)
	fmt.Fprintf(b, "export interface %sInput {\n", name)
	b.WriteString("    _key?: string;\n")
	if blockName != "" {
		fmt.Fprintf(b, "    _type: %s;\n", strconv.Quote(blockName))
	}
	for _, f := range fields {
		fmt.Fprintf(b, "    %s?: %s;\n", f.Name, fieldType(name, f, true))
	}
	b.WriteString("}\n")
}
