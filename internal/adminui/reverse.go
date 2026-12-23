package adminui

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Reverse fields (ADR 0041) in the editor: a card per field with the
// first records that point at the open one, their total, "See all" (the
// target collection's table with the field's filter) and "New … with this
// …", which opens a new record with the field filled in (prefill below).

// describeReverse describes c's reverse fields for the editor, with their
// labels in the editor's language.
func describeReverse(lb labeller, reg *schema.Registry, c *schema.Collection) []map[string]any {
	out := []map[string]any{}
	for _, f := range c.ReverseFields() {
		target := reg.Collection(f.Target)
		via := reg.ReverseVia(f)
		if target == nil || via == nil {
			continue
		}
		out = append(out, map[string]any{
			"name": f.Name, "label": lb.text(c.FieldLabel(f)), "help": lb.text(c.FieldHelp(f)),
			"target": target.Name, "targetLabel": lb.plural(target), "targetSingular": lb.singular(target),
			"via": via.Name, "sidebar": f.Sidebar, "tab": lb.text(c.TabLabel(f.Tab)),
			"newLabel": lb.text(c.FieldNewLabel(f)),
		})
	}
	return out
}

// reverseProps returns, for each reverse field of c the reader may see,
// the first records that point at the record id (ID, title and, in a
// collection with drafts, status), their total, the query of the target
// table that lists them all, and of the new record that would point here.
// The working copies count for a reader who may preview them, as the
// table shows them.
func (h *Handlers) reverseProps(r *web.Request, c *schema.Collection, id, locale string) (map[string]any, error) {
	out := map[string]any{}
	reg := h.Store.Registry()
	p := principal(r)
	for _, f := range c.ReverseFields() {
		target, via := reg.Collection(f.Target), reg.ReverseVia(f)
		if target == nil || via == nil {
			continue
		}
		// A role that reads only its own records there sees the card with
		// those (ADR 0043): the store lists only the records it reaches, so
		// the card never shows one the reader cannot open.
		if d, _, err := h.Store.Reach(r, p, access.Read, target.Name); err != nil {
			return nil, err
		} else if !d.Allowed {
			continue
		}
		opts := store.ReadOptions{
			Draft:  h.draft(r, target) && (!c.Drafts || h.draft(r, c)),
			Locale: locale, Expand: []string{f.Name}, Fields: []string{f.Name},
		}
		if target.TitleField != "" {
			opts.Fields = append(opts.Fields, f.Name+"."+target.TitleField)
		}
		record, err := h.Store.Get(r, p, c.Name, id, opts)
		var invalid *store.InvalidError
		var denied *store.DeniedError
		if errors.As(err, &invalid) || errors.As(err, &denied) {
			continue // A private field, or a collection the reader cannot read.
		}
		if err != nil {
			return nil, err
		}
		value, ok := record[f.Name].(map[string]any)
		if !ok {
			continue
		}
		items := []map[string]any{}
		list, _ := value[schema.ReverseItemsKey].([]any)
		for _, item := range list {
			rec, ok := item.(store.Record)
			if !ok {
				continue
			}
			entry := map[string]any{"id": rec["id"], "title": nil}
			if target.TitleField != "" {
				entry["title"] = rec[target.TitleField]
			}
			if status, ok := rec[store.StatusKey]; ok {
				entry["status"] = status
			}
			items = append(items, entry)
		}
		out[f.Name] = map[string]any{
			"total": value[schema.ReverseTotalKey],
			"items": items,
			// The admin's table reads working copies itself, and keeps the
			// content locale.
			"query":     store.ReverseQuery(c, f, via, id, store.ReverseOptions{}),
			"newQuery":  prefillParam(via.Name) + "=" + prefillValue(c, via, id),
			"canCreate": !target.Single && h.Store.Can(r, p, access.Create, target.Name).Allowed,
		}
	}
	return out, nil
}

// prefillParam is the query parameter of a new record's editor that fills
// field in: prefill[author]=<id>.
func prefillParam(field string) string { return "prefill[" + field + "]" }

// prefillValue is what prefill holds for a field that points at the record
// id of c: the ID, or for a link "<collection>:<id>".
func prefillValue(c *schema.Collection, via *schema.Field, id string) string {
	if via.Kind == schema.KindLink {
		return c.Name + ":" + id
	}
	return id
}

// prefill reads the prefill[<field>] parameters of a new record's editor
// into the values its form starts with: a relation's ID, a many-to-many
// field's list of one, a link to a record, a date ("2026-12-18") and an
// instant (RFC 3339, written back in UTC), each only when it has that
// shape. Anything else is ignored, and the save validates what is sent as
// always. The timeline fills a lane and two dates in this way.
//
// A text field is filled only when text names it: the redirects' from and
// language, which Create redirect on Missing pages fills (ADR 0033). Other
// text is ignored, so a link cannot put words in an editor's form.
func prefill(r *web.Request, c *schema.Collection, text ...string) map[string]any {
	out := map[string]any{}
	for key, values := range r.URL.Query() {
		name, prefixed := strings.CutPrefix(key, "prefill[")
		name, closed := strings.CutSuffix(name, "]")
		if !prefixed || !closed || len(values) != 1 {
			continue
		}
		f := c.Field(name)
		if f == nil {
			continue
		}
		value := values[0]
		switch f.Kind {
		case schema.KindRelation:
			if looksLikeID(value) {
				out[f.Name] = value
			}
		case schema.KindRelations:
			if looksLikeID(value) {
				out[f.Name] = []string{value}
			}
		case schema.KindLink:
			collection, id, ok := strings.Cut(value, ":")
			if ok && looksLikeID(id) && f.AllowsLink(schema.LinkRecord) && slices.Contains(f.Targets, collection) {
				out[f.Name] = map[string]any{"type": string(schema.LinkRecord), "collection": collection, "id": id}
			}
		case schema.KindDate:
			if day, err := time.Parse(time.DateOnly, value); err == nil {
				out[f.Name] = day.Format(time.DateOnly)
			}
		case schema.KindDateTime:
			if at, err := time.Parse(time.RFC3339, value); err == nil {
				out[f.Name] = at.UTC().Format(time.RFC3339)
			}
		case schema.KindText:
			// One line of text, as the input shows it: Create redirect on
			// Missing pages fills a redirect's from and language (ADR 0033).
			if slices.Contains(text, f.Name) && plainLine(value, f.MaxLength) {
				out[f.Name] = value
			}
		}
	}
	return out
}

// plainLine reports whether s is one line of text a text input may start
// with: valid UTF-8, not empty, at most max characters (when max is set)
// and 1,000 bytes, without control or bidirectional formatting characters.
func plainLine(s string, max int) bool {
	if s == "" || len(s) > 1000 || !utf8.ValidString(s) {
		return false
	}
	if max > 0 && utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

// looksLikeID reports whether s has the shape of a record's ID (a UUID).
func looksLikeID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, ch := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if ch != '-' {
				return false
			}
		case ch >= '0' && ch <= '9', ch >= 'a' && ch <= 'f', ch >= 'A' && ch <= 'F':
		default:
			return false
		}
	}
	return true
}
