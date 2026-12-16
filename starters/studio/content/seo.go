package content

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Search engine suggestions for the home page and pages (ADR 0033,
// Route.Description and Route.Image). A page is built from blocks, so it
// has no one field to fall back to: these pick the first hero's text, or
// the first text block's opening, and the first picture of a hero or a
// "picture and text" block. They read only the record they are given, as a
// generator should, since a list of pages runs them once per page.

// PageDescription suggests a page's search description.
func PageDescription(_ context.Context, in pannier.RouteInput) string {
	for _, item := range sectionsOf(in.Record) {
		switch item[schema.TypeField] {
		case Hero.Name:
			if s, _ := item["text"].(string); strings.TrimSpace(s) != "" {
				return shorten(s, 155)
			}
		case Text.Name, Split.Name:
			if doc, err := richtext.Decode(item["body"]); err == nil && doc != nil {
				if s := richtext.Text(doc); strings.TrimSpace(s) != "" {
					return shorten(s, 155)
				}
			}
		}
	}
	return ""
}

// PageImage suggests a page's share image: the first hero's or "picture
// and text" block's.
func PageImage(_ context.Context, in pannier.RouteInput) string {
	for _, item := range sectionsOf(in.Record) {
		if item[schema.TypeField] == Hero.Name || item[schema.TypeField] == Split.Name {
			if id := mediaID(item["image"]); id != "" {
				return id
			}
		}
	}
	return ""
}

// sectionsOf returns a page's blocks, however the read gave them.
func sectionsOf(record map[string]any) []map[string]any {
	switch v := record["sections"].(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func mediaID(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		id, _ := v["id"].(string)
		return id
	}
	return ""
}

// shorten cuts text at a word to at most n characters, with "…".
func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	cut := string([]rune(s)[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}
