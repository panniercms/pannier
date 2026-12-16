package schema

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/richtext"
)

// A link (ADR 0040, docs/links.md) is one JSON value that points at a
// record, an address or a file in the media library, with an optional
// label and "open in a new tab":
//
//	{"type": "record", "collection": "pages", "id": "0193…", "fragment": "team", "label": "Meet us"}
//	{"type": "url", "url": "https://example.org/tickets", "label": "Tickets", "new_tab": true}
//	{"type": "media", "id": "0193…", "label": "Price list (PDF)"}
//
// Validation gives it as a map[string]any holding only the keys that are
// set: false and empty strings are dropped, so equal links are stored
// alike. An empty link is nil.

// LinkKind is what a link points at.
type LinkKind string

// The link kinds.
const (
	LinkRecord LinkKind = "record" // A record of one of the field's Targets.
	LinkURL    LinkKind = "url"    // An address: http, https, mailto, tel, a path or a fragment.
	LinkMedia  LinkKind = "media"  // An item of the media library.
)

// AllLinkKinds lists the link kinds in the order the admin offers them.
var AllLinkKinds = []LinkKind{LinkRecord, LinkURL, LinkMedia}

// The limits of a link's parts.
const (
	MaxLinkLabel    = 200
	MaxLinkURL      = 2048
	MaxLinkFragment = 200
)

// The keys a read adds to a link beside what was stored (ADR 0040). They
// start with an underscore, so input that sends a link back as it was read
// has them dropped rather than refused.
const (
	// LinkURLKey is where the link goes for this reader: the target's
	// URL, or null when the target is not there for them.
	LinkURLKey = "_url"
	// LinkLabelKey is the label, else the target's title in the read's
	// locale, else the media item's title, else the address.
	LinkLabelKey = "_label"
	// LinkStateKey says why a link to a record does not resolve, for
	// readers who may preview drafts: "draft" or "missing".
	LinkStateKey = "_state"
	// LinkRecordKey holds the target record when the read expands the link.
	LinkRecordKey = "_record"
)

// The values of LinkStateKey.
const (
	LinkDraft   = "draft"
	LinkMissing = "missing"
)

// linkKeys are the keys each kind of link stores.
var linkKeys = map[LinkKind][]string{
	LinkRecord: {"type", "collection", "id", "fragment", "label", "new_tab"},
	LinkURL:    {"type", "url", "label", "new_tab"},
	LinkMedia:  {"type", "id", "label", "new_tab"},
}

// Kinds returns the kinds a link field allows: LinkKinds, or all of them.
func (f *Field) Kinds() []LinkKind {
	if len(f.LinkKinds) == 0 {
		return AllLinkKinds
	}
	return f.LinkKinds
}

// AllowsLink reports whether link field f may point at kind.
func (f *Field) AllowsLink(kind LinkKind) bool { return slices.Contains(f.Kinds(), kind) }

// LinkFields returns the link fields of c, at the top level (with a nil
// List) and inside the items of lists. The store lists what they point at
// in its references table, as it does for ItemReferences.
func (c *Collection) LinkFields() []ItemField {
	var out []ItemField
	for _, f := range c.Fields {
		if f.Kind == KindLink {
			out = append(out, ItemField{Path: f.Name, Field: f})
		}
	}
	for _, it := range c.ItemFields() {
		if it.Field.Kind == KindLink {
			out = append(out, it)
		}
	}
	return out
}

// LinkTarget returns what a link value points at: its kind, the
// collection of a record link, and the ID of a record or media link. ok is
// false for an empty value, a link to an address, and anything that is not
// a link.
func LinkTarget(v any) (kind LinkKind, collection, id string, ok bool) {
	m := ReadLink(v)
	if m == nil {
		return "", "", "", false
	}
	kind = LinkKind(str(m["type"]))
	id = strings.ToLower(str(m["id"]))
	switch kind {
	case LinkRecord:
		collection = str(m["collection"])
		return kind, collection, id, collection != "" && looksLikeID(id)
	case LinkMedia:
		return kind, "", id, looksLikeID(id)
	}
	return kind, "", "", false
}

// LinkRef returns what a filter or rule compares a link with:
// "collection:id" for a record link, "media:id" for a media link, and ""
// for anything else.
func LinkRef(v any) string {
	kind, collection, id, ok := LinkTarget(v)
	switch {
	case !ok:
		return ""
	case kind == LinkMedia:
		return MediaName + ":" + id
	}
	return collection + ":" + id
}

// ParseLinkRef reads a value written as LinkRef writes it. collection is
// "" for a media link. ok is false for anything else.
func ParseLinkRef(s string) (collection, id string, ok bool) {
	collection, id, ok = strings.Cut(strings.TrimSpace(s), ":")
	id = strings.ToLower(id)
	if !ok || collection == "" || !looksLikeID(id) {
		return "", "", false
	}
	if collection == MediaName {
		collection = ""
	}
	return collection, id, true
}

// ReadLink returns a stored link as a map: JSON text from the database, or
// what JSON decoding made of a version snapshot or an item. It returns nil
// for an empty value or one that is not an object.
func ReadLink(v any) map[string]any {
	switch s := v.(type) {
	case nil:
		return nil
	case map[string]any:
		if len(s) == 0 {
			return nil
		}
		return s
	case string:
		v = decodeJSON([]byte(s))
	case []byte:
		v = decodeJSON(s)
	case json.RawMessage:
		v = decodeJSON(s)
	}
	if m, ok := v.(map[string]any); ok && len(m) > 0 {
		return m
	}
	return nil
}

// StoredLink returns the part of a link that is stored, without the keys a
// read adds (LinkURLKey and the others).
func StoredLink(v any) map[string]any {
	m := ReadLink(v)
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, x := range m {
		if !strings.HasPrefix(k, "_") {
			out[k] = x
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// normalizeLink validates a link value and returns it as stored.
func (f *Field) normalizeLink(raw any) (any, *problem) {
	m, ok := raw.(map[string]any)
	if !ok {
		if s, isString := raw.(string); isString && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		return nil, &problem{rule: "link"}
	}
	in := map[string]any{}
	for k, v := range m {
		switch k {
		case LinkURLKey, LinkLabelKey, LinkStateKey, LinkRecordKey:
			// What a read adds: input that sends a link back keeps working.
		default:
			in[k] = v
		}
	}
	text := func(key string) (string, *problem) {
		switch v := in[key].(type) {
		case nil:
			return "", nil
		case string:
			return strings.TrimSpace(v), nil
		}
		return "", &problem{rule: "linkText", params: []any{"key", key}}
	}
	kind := LinkKind(str(in["type"]))
	if _, isString := in["type"].(string); in["type"] != nil && !isString {
		return nil, &problem{rule: "linkType", params: []any{"kinds", kindList(f)}}
	}
	if kind == "" {
		// No type: empty when nothing else is set either.
		for _, k := range slices.Sorted(maps.Keys(in)) {
			if v := in[k]; v != nil && v != "" && v != false {
				return nil, &problem{rule: "linkType", params: []any{"kinds", kindList(f)}}
			}
		}
		return nil, nil
	}
	keys, known := linkKeys[kind]
	if !known {
		return nil, &problem{rule: "linkType", params: []any{"kinds", kindList(f)}}
	}
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if !slices.Contains(keys, k) {
			return nil, &problem{rule: "linkKey", params: []any{"key", k, "type", string(kind)}}
		}
	}
	out := map[string]any{"type": string(kind)}
	label, p := text("label")
	if p != nil {
		return nil, p
	}
	if n := utf8.RuneCountInString(label); n > MaxLinkLabel {
		return nil, &problem{rule: "linkLabel", count: MaxLinkLabel}
	}
	if label != "" {
		out["label"] = label
	}
	switch v := in["new_tab"].(type) {
	case nil:
	case bool:
		if v {
			out["new_tab"] = true
		}
	default:
		return nil, &problem{rule: "linkNewTab"}
	}

	empty := false
	switch kind {
	case LinkRecord:
		collection, p := text("collection")
		if p != nil {
			return nil, p
		}
		id, p := text("id")
		if p != nil {
			return nil, p
		}
		fragment, p := text("fragment")
		if p != nil {
			return nil, p
		}
		fragment = strings.TrimPrefix(fragment, "#")
		if collection == "" && id == "" {
			empty = true
			break
		}
		if len(f.Targets) > 0 && !slices.Contains(f.Targets, collection) {
			return nil, &problem{rule: "linkCollection", params: []any{"targets", strings.Join(f.Targets, ", ")}}
		}
		if collection == "" || !looksLikeID(id) {
			return nil, &problem{rule: "linkID"}
		}
		if utf8.RuneCountInString(fragment) > MaxLinkFragment || strings.ContainsFunc(fragment, unicode.IsSpace) {
			return nil, &problem{rule: "linkFragment", count: MaxLinkFragment}
		}
		out["collection"], out["id"] = collection, strings.ToLower(id)
		if fragment != "" {
			out["fragment"] = fragment
		}
	case LinkURL:
		u, p := text("url")
		if p != nil {
			return nil, p
		}
		if u == "" {
			empty = true
			break
		}
		if utf8.RuneCountInString(u) > MaxLinkURL {
			return nil, &problem{rule: "linkURLMax", count: MaxLinkURL}
		}
		if !richtext.SafeURL(u) {
			return nil, &problem{rule: "linkURL"}
		}
		out["url"] = u
	case LinkMedia:
		id, p := text("id")
		if p != nil {
			return nil, p
		}
		if id == "" {
			empty = true
			break
		}
		if !looksLikeID(id) {
			return nil, &problem{rule: "linkID"}
		}
		out["id"] = strings.ToLower(id)
	}
	if !f.AllowsLink(kind) {
		if empty && len(out) == 1 {
			return nil, nil
		}
		return nil, &problem{rule: "linkKind", params: []any{"kinds", kindList(f)}}
	}
	if empty {
		if len(out) == 1 {
			return nil, nil // Only a type: no link.
		}
		return nil, &problem{rule: "linkEmpty"}
	}
	return out, nil
}

// kindList names the kinds f allows, for a message.
func kindList(f *Field) string {
	names := make([]string, len(f.Kinds()))
	for i, k := range f.Kinds() {
		names[i] = string(k)
	}
	return strings.Join(names, ", ")
}

// linkMessage is the message of a link problem.
func linkMessage(c *Collection, f *Field, p *problem) i18n.Message {
	params := append([]any{"field", c.fieldName(f)}, p.params...)
	switch p.rule {
	case "linkLabel", "linkURLMax", "linkFragment":
		params = append(params, "count", p.count)
	}
	return i18n.M("server.validation."+p.rule, params...)
}
