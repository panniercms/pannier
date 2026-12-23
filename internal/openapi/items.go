package openapi

import (
	"strings"

	"github.com/panniercms/pannier/schema"
)

// Blocks returns every block type the collections use, each once, in the
// order they first appear. Block names are unique across the registry, so
// each is one schema and one TypeScript type.
func Blocks(reg *schema.Registry) []*schema.Block {
	var out []*schema.Block
	seen := map[*schema.Block]bool{}
	var visit func(fields []*schema.Field)
	visit = func(fields []*schema.Field) {
		for _, f := range fields {
			for _, b := range f.Blocks {
				if !seen[b] {
					seen[b] = true
					out = append(out, b)
				}
				visit(b.Fields)
			}
			visit(f.Fields)
		}
	}
	for _, c := range reg.Collections() {
		visit(c.Fields)
	}
	return out
}

// BlockTypeName returns the type name of a block in generated code: its
// name in PascalCase and "Block", such as "HeroBlock".
func BlockTypeName(b *schema.Block) string { return pascal(b.Name) + "Block" }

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

// keyNote describes an item's _key.
const keyNote = "Identifies the item across saves. Leave it out of a new item, which gets one."

// itemSchema describes an item of a group (block nil) or of one block
// type. A read's item has a _key and every sub-field, empty or not; an
// input item may leave any of them out. Required sub-fields are checked on
// write (and, with drafts, when publishing), so the input schema does not
// list them.
func itemSchema(reg *schema.Registry, fields []*schema.Field, block *schema.Block, input bool) Object {
	props := Object{schema.KeyField: Object{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,32}$", "description": keyNote}}
	var required []string
	if !input {
		required = append(required, schema.KeyField)
	}
	s := Object{"type": "object", "properties": props}
	if block != nil {
		props[schema.TypeField] = Object{"const": block.Name}
		required = append(required, schema.TypeField)
		s["title"] = block.Label
		if block.Help != "" {
			s["description"] = block.Help
		}
	}
	for _, sf := range fields {
		if input {
			props[sf.Name] = fieldSchema(reg, sf, true)
			continue
		}
		rf := sf
		if reg != nil {
			rf = ReadField(reg, sf, false)
		}
		props[sf.Name] = fieldSchema(reg, rf, false)
		if reg != nil && PointsAtDrafts(reg, sf) {
			s := props[sf.Name].(Object)
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + HiddenNote)
		}
		required = append(required, sf.Name)
	}
	if required != nil {
		s["required"] = required
	}
	if input {
		s["additionalProperties"] = false
	}
	return s
}
