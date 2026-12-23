package pannier

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"reflect"
	"strings"

	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Click-to-edit (ADR 0032, phase 2): the data-pannier attributes a page puts
// on the elements that show a field, so the admin's preview column can
// outline them and open the field when the editor clicks one.

// Editable returns the attribute that marks an element as showing the
// field at path in record, for the admin's preview column, with a space
// before it:
//
//	data-pannier="articles:0193…#title"
//
// It returns "" except in a draft view framed by the preview column, so
// visitors, the edit bar's draft view and caches never see the marks, and
// get the page byte for byte as without them. In a view, use the editable
// function, which calls it, right after the tag's name or its last
// attribute:
//
//	<h1{{editable .Article "title"}}>{{.Article.Title}}</h1>
//	{{range .Page.sections}}<section class="block"{{editable $.Page "sections" ._key}}>
//	  <h2{{editable $.Page "sections" ._key "heading"}}>{{.heading}}</h2>
//
// record is a typed record (a type pannier:generate wrote, or a pointer to
// one), a record read as a map, whose collection is the one the request
// read it from, or "collection:id". path names a top-level field, then for
// a group or blocks field an item's _key and a sub-field, and so on.
//
// A path the record's collection does not have fails the render, so a typo
// shows up in tests rather than as a dead outline: always for a typed
// record or "collection:id", and for a map whenever its collection is
// known, which is on every page a signed-in editor sees. A nil record, or
// a map the request did not read one at a time (an item of a list), gives
// "".
func (g *Pannier) Editable(ctx context.Context, record any, path ...string) (template.HTMLAttr, error) {
	collection, id, err := markRecord(ctx, record)
	if err != nil || collection == "" {
		return "", err
	}
	c := g.Registry().Collection(collection)
	if c == nil {
		return "", fmt.Errorf("pannier: editable: %q is not a collection", collection)
	}
	if err := checkMarkPath(c, path); err != nil {
		return "", fmt.Errorf("pannier: editable: %w", err)
	}
	notes, _ := ctx.Value(pageKey{}).(*pageNotes)
	if notes == nil || !notes.marks {
		return "", nil
	}
	mark, err := preview.Mark(collection, id, path)
	if err != nil {
		return "", fmt.Errorf("pannier: editable: %w", err)
	}
	return template.HTMLAttr(" " + preview.Attribute + `="` + html.EscapeString(mark) + `"`), nil
}

// editableFunc is the editable view function.
func (g *Pannier) editableFunc(ctx context.Context) func(record any, path ...any) (template.HTMLAttr, error) {
	return func(record any, path ...any) (template.HTMLAttr, error) {
		parts := make([]string, len(path))
		for i, p := range path {
			s, ok := p.(string)
			if !ok {
				return "", fmt.Errorf("pannier: editable: part %d of the path is a %T; give field names and item keys as strings", i+1, p)
			}
			parts[i] = s
		}
		return g.Editable(ctx, record, parts...)
	}
}

// markRecord returns the collection and ID of a record given to Editable,
// or "" for a record it cannot name.
func markRecord(ctx context.Context, record any) (collection, id string, err error) {
	switch r := record.(type) {
	case nil:
		return "", "", nil
	case string:
		c, i, ok := strings.Cut(r, ":")
		if !ok || c == "" || i == "" {
			return "", "", fmt.Errorf("pannier: editable: give a record, or \"collection:id\", not %q", r)
		}
		return c, i, nil
	case store.Record:
		return mapRecord(ctx, r)
	case interface{ CollectionName() string }:
		v := reflect.ValueOf(record)
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return "", "", nil
			}
			v = v.Elem()
		}
		if v.Kind() == reflect.Struct {
			if f := v.FieldByName("ID"); f.IsValid() && f.Kind() == reflect.String {
				if f.String() == "" {
					return "", "", nil
				}
				return r.CollectionName(), f.String(), nil
			}
		}
	}
	if v := reflect.ValueOf(record); v.Kind() == reflect.Pointer && v.IsNil() {
		return "", "", nil
	}
	return "", "", fmt.Errorf("pannier: editable needs a record, not a %T", record)
}

// mapRecord names a record read as a map by the reads the request made one
// at a time; a map has no collection of its own.
func mapRecord(ctx context.Context, r map[string]any) (string, string, error) {
	id, _ := r["id"].(string)
	notes, _ := ctx.Value(pageKey{}).(*pageNotes)
	if id == "" || notes == nil {
		return "", "", nil
	}
	notes.mu.Lock()
	defer notes.mu.Unlock()
	for _, rec := range notes.records {
		if rec.id == id {
			return rec.collection, id, nil
		}
	}
	return "", "", nil
}

// checkMarkPath checks that path names a field of c: a top-level field,
// then for a group or blocks field an item's key and a sub-field, and so
// on.
func checkMarkPath(c *schema.Collection, path []string) error {
	if len(path) == 0 {
		return fmt.Errorf("name the field of %s the element shows", c.Name)
	}
	f := c.Field(path[0])
	if f == nil {
		return fmt.Errorf("%q is not a field of %s", path[0], c.Name)
	}
	for i := 1; i < len(path); i += 2 {
		if !f.IsList() {
			return fmt.Errorf("%s is not a group or blocks field, so %q cannot follow it", f.Name, path[i])
		}
		if path[i] == "" {
			return fmt.Errorf("the item of %s needs its _key", f.Name)
		}
		if i+1 == len(path) {
			break
		}
		subs := f.SubFields(path[i+1])
		if len(subs) == 0 {
			return fmt.Errorf("%q is not a field of the items of %s", path[i+1], f.Name)
		}
		f = subs[0]
		for _, s := range subs {
			if s.IsList() {
				f = s
			}
		}
	}
	return nil
}
