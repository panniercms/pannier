package adminui

import (
	"slices"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Field rules in the editor (ADR 0043, section 1, "The editor"): the
// fields the signed-in user's role hides are left out of what the admin
// is told about a collection, so the form, the table's columns and its
// filter menu never offer them; read-only fields are sent with
// "locked" and the reason, and the form shows them with their value but
// does not let them change, nor sends them when it saves.

// applyFieldRules changes d, a collection as describe made it, for the
// field rules of the user's role.
func (h *Handlers) applyFieldRules(r *web.Request, c *schema.Collection, d map[string]any) {
	view, err := h.Store.View(r.Context(), principal(r), c.Name)
	rules := view.Rules()
	if err != nil || len(rules) == 0 {
		return
	}
	// The reason names the role, or the site's own rules when an
	// application's FieldAuthorizer locks the field (ADR 0043).
	reason := func(path string) string { return h.text(r, view.Reason(path)) }
	fields, _ := d["fields"].([]map[string]any)
	d["fields"] = lockFields(c, rules, "", c.Fields, fields, reason)
	if columns, ok := d["columns"].([]string); ok {
		d["columns"] = slices.DeleteFunc(slices.Clone(columns), func(name string) bool { return rules.State(name) == access.FieldHidden })
	}
	if seo, ok := d["seo"].(map[string]any); ok {
		if names, ok := seo["fields"].([]string); ok {
			seo["fields"] = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return rules.State(name) == access.FieldHidden })
		}
	}
	if reverse, ok := d["reverse"].([]map[string]any); ok {
		d["reverse"] = slices.DeleteFunc(reverse, func(rf map[string]any) bool {
			name, _ := rf["name"].(string)
			return rules.State(name) == access.FieldHidden
		})
	}
	// What a copy leaves at its default (the duplicate dialog says so):
	// the read-only fields; hidden ones are not named.
	var notCopied []string
	for _, f := range c.Fields {
		if rules.State(f.Name) == access.FieldReadOnly {
			notCopied = append(notCopied, h.labels(r).text(c.FieldLabel(f)))
		}
	}
	if len(notCopied) > 0 {
		d["notCopied"] = notCopied
	}
}

// lockFields applies rules to the descriptions of fields (describeFields'
// output for list) whose rule paths start with prefix: a hidden field is
// left out, a read-only one gets "locked" and "lockedReason". Sub-fields of
// groups and blocks follow, by their paths.
func lockFields(c *schema.Collection, rules access.FieldRules, prefix string, list []*schema.Field, described []map[string]any, reason func(path string) string) []map[string]any {
	out := make([]map[string]any, 0, len(described))
	for _, d := range described {
		name, _ := d["name"].(string)
		i := slices.IndexFunc(list, func(f *schema.Field) bool { return f.Name == name })
		if i < 0 {
			out = append(out, d)
			continue
		}
		f := list[i]
		path := prefix + f.Name
		switch rules.State(path) {
		case access.FieldHidden:
			continue
		case access.FieldReadOnly:
			d["locked"], d["lockedReason"] = true, reason(path)
		}
		if subs, ok := d["fields"].([]map[string]any); ok && f.Kind == schema.KindGroup {
			d["fields"] = lockFields(c, rules, path+".", f.Fields, subs, reason)
		}
		if blocks, ok := d["blocks"].([]map[string]any); ok && f.Kind == schema.KindBlocks {
			for _, b := range blocks {
				bi := slices.IndexFunc(f.Blocks, func(x *schema.Block) bool { return x.Name == b["name"] })
				if subs, ok := b["fields"].([]map[string]any); ok && bi >= 0 {
					b["fields"] = lockFields(c, rules, path+"."+f.Blocks[bi].Name+".", f.Blocks[bi].Fields, subs, reason)
				}
			}
		}
		out = append(out, d)
	}
	return out
}

// fieldNames is fieldNames without the fields the user's role hides, whose
// labels a page about changes never shows.
func (h *Handlers) fieldNames(r *web.Request, lb labeller, c *schema.Collection) map[string]any {
	d := fieldNames(lb, c)
	rules, _, err := h.Store.FieldRulesFor(r.Context(), principal(r), c.Name)
	if err != nil || len(rules) == 0 {
		return d
	}
	fields, _ := d["fields"].([]map[string]any)
	d["fields"] = slices.DeleteFunc(fields, func(f map[string]any) bool {
		name, _ := f["name"].(string)
		return rules.State(name) == access.FieldHidden
	})
	return d
}

// matrixFields lists the fields of c as the roles matrix unfolds them
// (ADR 0043, section 5), in form order: each top-level field, then the
// sub-fields of a group, or of each block type, indented under it. Each
// has its rule path, its label, its depth, whether it may never be
// hidden (the title, a slug's source, a tree's parent), whether it is
// required without a default (a role that creates may not lock it), and
// the labels of the fields whose When rule names it.
func (h *Handlers) matrixFields(lb labeller, c *schema.Collection) []map[string]any {
	namedBy := map[string][]string{}
	for _, f := range c.Fields {
		if f.When == nil {
			continue
		}
		for _, name := range ruleNames(f.When) {
			namedBy[name] = append(namedBy[name], f.Name)
		}
	}
	out := []map[string]any{}
	add := func(path, label string, depth int, f *schema.Field) {
		row := map[string]any{"path": path, "label": label, "depth": depth}
		if depth == 0 && store.NeverHidden(c, f) {
			row["neverHidden"] = true
		}
		if store.RequiredWithoutDefault(f) {
			row["required"] = true
		}
		if names := namedBy[path]; len(names) > 0 {
			row["namedBy"] = names
		}
		out = append(out, row)
	}
	for _, f := range c.Fields {
		add(f.Name, lb.text(c.FieldLabel(f)), 0, f)
		switch f.Kind {
		case schema.KindGroup:
			for _, sf := range f.Fields {
				add(f.Name+"."+sf.Name, lb.text(c.FieldLabel(sf)), 1, sf)
			}
		case schema.KindBlocks:
			for _, b := range f.Blocks {
				for _, sf := range b.Fields {
					add(f.Name+"."+b.Name+"."+sf.Name, lb.text(c.BlockLabel(b))+" › "+lb.text(c.FieldLabel(sf)), 1, sf)
				}
			}
		}
	}
	return out
}

// ruleNames lists the top-level fields a rule compares.
func ruleNames(r *schema.Rule) []string {
	if r == nil {
		return nil
	}
	var out []string
	if r.Field != "" {
		out = append(out, strings.TrimPrefix(r.Field, "/"))
	}
	for _, sub := range append(append([]*schema.Rule{}, r.And...), r.Or...) {
		out = append(out, ruleNames(sub)...)
	}
	return append(out, ruleNames(r.Not)...)
}
