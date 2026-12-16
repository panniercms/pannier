// Package richtext is Pannier's rich text format: a JSON document of blocks
// and marks, never HTML. A rich text field stores and sends a Node of type
// "doc"; HTML renders one for a web page and Text flattens it for search or
// a summary.
//
// A document looks like this:
//
//	{"type": "doc", "content": [
//	  {"type": "heading", "attrs": {"level": 2}, "content": [{"type": "text", "text": "Hello"}]},
//	  {"type": "paragraph", "content": [
//	    {"type": "text", "text": "Read the "},
//	    {"type": "text", "text": "docs", "marks": [{"type": "link", "attrs": {"href": "/docs"}}]}
//	  ]}
//	]}
//
// The node and mark types are listed in docs/rich-text.md. The format is part
// of Pannier's public API: a minor release may add a type, only a major
// release changes or removes one (see docs/adr/0020-rich-text-format.md).
package richtext

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Node is one node of a document: the document itself, a block such as a
// paragraph, or an inline node such as a run of text.
type Node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Content []*Node        `json:"content,omitempty"`
	// Text is set on text nodes only.
	Text string `json:"text,omitempty"`
	// Marks style a text node: bold, a link and so on.
	Marks []Mark `json:"marks,omitempty"`
}

// Mark styles a run of text.
type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// Limits keep a single document from exhausting memory or the stack.
const (
	MaxDepth = 20
	MaxNodes = 50_000
)

// What each node holds.
type contentKind int

const (
	holdsNothing contentKind = iota
	holdsInline              // text and hard breaks
	holdsBlocks              // paragraphs, lists and so on
	holdsItems               // list items only
	holdsPlain               // text without marks (code blocks)
)

type nodeSpec struct {
	content contentKind
	attrs   func(in map[string]any) (map[string]any, error)
}

var blocks = map[string]nodeSpec{
	"paragraph":      {content: holdsInline},
	"heading":        {content: holdsInline, attrs: headingAttrs},
	"blockquote":     {content: holdsBlocks},
	"bulletList":     {content: holdsItems},
	"orderedList":    {content: holdsItems, attrs: orderedListAttrs},
	"codeBlock":      {content: holdsPlain, attrs: codeBlockAttrs},
	"horizontalRule": {content: holdsNothing},
	"image":          {content: holdsNothing, attrs: imageAttrs},
}

var marks = map[string]func(in map[string]any) (map[string]any, error){
	"bold":      nil,
	"italic":    nil,
	"underline": nil,
	"strike":    nil,
	"code":      nil,
	"link":      linkAttrs,
}

// NodeTypes lists every node type a document may hold, besides "doc".
var NodeTypes = []string{
	"paragraph", "heading", "blockquote", "bulletList", "orderedList", "listItem",
	"codeBlock", "horizontalRule", "image", "text", "hardBreak",
}

// MarkTypes lists every mark type, in the order marks are kept.
var MarkTypes = markOrder

// markOrder is the order marks are kept in, so that the same styling always
// encodes, compares and renders the same way.
var markOrder = []string{"link", "bold", "italic", "underline", "strike", "code"}

// Error reports what is wrong with a document and where.
type Error struct {
	// Path locates the node, such as "content[2].content[0]".
	Path    string
	Message string
}

func (e *Error) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + ": " + e.Message
}

// Parse reads a document from JSON, as Normalize does.
func Parse(data []byte) (*Node, error) {
	var doc Node
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, &Error{Message: "is not a JSON document"}
	}
	return Normalize(&doc)
}

// Decode turns a value from JSON input (a map) or a *Node into a normalized
// document. A string is plain text, made into paragraphs as FromText does,
// so a client may send "Hello" and a long text field can become rich text
// without losing what it held. It returns nil for an empty document.
func Decode(value any) (*Node, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case *Node:
		if v == nil {
			return nil, nil
		}
		return Normalize(v)
	case Node:
		return Normalize(&v)
	case string:
		return FromText(v), nil
	case []byte:
		return Parse(v)
	case map[string]any:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, &Error{Message: "is not a JSON document"}
		}
		return Parse(data)
	}
	return nil, &Error{Message: "must be a rich text document"}
}

// Normalize checks a document and returns a clean copy: unknown attributes
// are dropped (such as the read-only "file" of an image, so a client may
// send back a document as it read it), marks are sorted, neighbouring text with the same marks is
// joined and empty text is removed. It returns nil, and no error, for a
// document with nothing in it.
func Normalize(doc *Node) (*Node, error) {
	if doc == nil {
		return nil, nil
	}
	if doc.Type != "doc" {
		return nil, &Error{Message: `must have type "doc"`}
	}
	n := &normalizer{}
	content, err := n.children(doc.Content, holdsBlocks, "", 1)
	if err != nil {
		return nil, err
	}
	out := &Node{Type: "doc", Content: content}
	if IsEmpty(out) {
		return nil, nil
	}
	return out, nil
}

// IsEmpty reports whether a document has no text and nothing else to show,
// such as the single empty paragraph an editor starts with.
func IsEmpty(doc *Node) bool {
	if doc == nil {
		return true
	}
	for _, block := range doc.Content {
		if block.Type != "paragraph" || len(block.Content) > 0 {
			return false
		}
	}
	return true
}

type normalizer struct {
	count int
}

func (n *normalizer) children(in []*Node, kind contentKind, path string, depth int) ([]*Node, error) {
	if depth > MaxDepth {
		return nil, &Error{Path: path, Message: fmt.Sprintf("is nested more than %d levels deep", MaxDepth)}
	}
	var out []*Node
	for i, child := range in {
		where := fmt.Sprintf("%scontent[%d]", prefix(path), i)
		if child == nil {
			return nil, &Error{Path: where, Message: "is empty"}
		}
		n.count++
		if n.count > MaxNodes {
			return nil, &Error{Message: fmt.Sprintf("has more than %d nodes", MaxNodes)}
		}
		node, err := n.node(child, kind, where, depth)
		if err != nil {
			return nil, err
		}
		if node == nil {
			continue
		}
		// Join text that is styled the same as the text before it.
		if last := len(out) - 1; node.Type == "text" && last >= 0 && out[last].Type == "text" && sameMarks(out[last].Marks, node.Marks) {
			out[last] = &Node{Type: "text", Text: out[last].Text + node.Text, Marks: out[last].Marks}
			continue
		}
		out = append(out, node)
	}
	switch {
	case kind == holdsItems && len(out) == 0:
		return nil, &Error{Path: path, Message: "must hold at least one list item"}
	case kind == holdsBlocks && len(out) == 0 && depth > 1:
		// A list item or quote always holds a block, as editors expect.
		out = []*Node{{Type: "paragraph"}}
	}
	return out, nil
}

func (n *normalizer) node(in *Node, kind contentKind, path string, depth int) (*Node, error) {
	switch kind {
	case holdsInline, holdsPlain:
		switch in.Type {
		case "text":
			if in.Text == "" {
				return nil, nil
			}
			if kind == holdsPlain {
				return &Node{Type: "text", Text: in.Text}, nil
			}
			ms, err := normalizeMarks(in.Marks, path)
			if err != nil {
				return nil, err
			}
			return &Node{Type: "text", Text: in.Text, Marks: ms}, nil
		case "hardBreak":
			if kind == holdsPlain {
				return &Node{Type: "text", Text: "\n"}, nil
			}
			return &Node{Type: "hardBreak"}, nil
		}
		return nil, &Error{Path: path, Message: fmt.Sprintf("%s cannot be inside a line of text", describe(in.Type))}
	case holdsItems:
		if in.Type != "listItem" {
			return nil, &Error{Path: path, Message: fmt.Sprintf("%s cannot be inside a list; use a listItem", describe(in.Type))}
		}
		content, err := n.children(in.Content, holdsBlocks, path, depth+1)
		if err != nil {
			return nil, err
		}
		return &Node{Type: "listItem", Content: content}, nil
	}

	spec, ok := blocks[in.Type]
	if !ok {
		if in.Type == "text" || in.Type == "hardBreak" || in.Type == "listItem" {
			return nil, &Error{Path: path, Message: fmt.Sprintf("%s must be inside a %s", describe(in.Type), parentOf(in.Type))}
		}
		return nil, &Error{Path: path, Message: fmt.Sprintf("%s is not a rich text block", describe(in.Type))}
	}
	out := &Node{Type: in.Type}
	if spec.attrs != nil {
		attrs, err := spec.attrs(in.Attrs)
		if err != nil {
			return nil, &Error{Path: path, Message: err.Error()}
		}
		out.Attrs = attrs
	}
	if spec.content != holdsNothing {
		content, err := n.children(in.Content, spec.content, path, depth+1)
		if err != nil {
			return nil, err
		}
		out.Content = content
	}
	return out, nil
}

func normalizeMarks(in []Mark, path string) ([]Mark, error) {
	if len(in) == 0 {
		return nil, nil
	}
	found := map[string]Mark{}
	for _, m := range in {
		attrs, known := marks[m.Type]
		if !known {
			return nil, &Error{Path: path, Message: fmt.Sprintf("%s is not a rich text mark", describe(m.Type))}
		}
		out := Mark{Type: m.Type}
		if attrs != nil {
			a, err := attrs(m.Attrs)
			if err != nil {
				return nil, &Error{Path: path, Message: err.Error()}
			}
			out.Attrs = a
		}
		found[m.Type] = out
	}
	out := make([]Mark, 0, len(found))
	for _, name := range markOrder {
		if m, ok := found[name]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func sameMarks(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || fmt.Sprint(a[i].Attrs) != fmt.Sprint(b[i].Attrs) {
			return false
		}
	}
	return true
}

func headingAttrs(in map[string]any) (map[string]any, error) {
	level, ok := whole(in["level"])
	if !ok || level < 1 || level > 6 {
		return nil, fmt.Errorf("a heading needs a level from 1 to 6")
	}
	return map[string]any{"level": level}, nil
}

func orderedListAttrs(in map[string]any) (map[string]any, error) {
	v, present := in["start"]
	if !present || v == nil {
		return nil, nil
	}
	start, ok := whole(v)
	if !ok || start < 0 {
		return nil, fmt.Errorf("a list's start must be a whole number of 0 or more")
	}
	if start == 1 {
		return nil, nil
	}
	return map[string]any{"start": start}, nil
}

func codeBlockAttrs(in map[string]any) (map[string]any, error) {
	v, present := in["language"]
	if !present || v == nil || v == "" {
		return nil, nil
	}
	language, ok := v.(string)
	if !ok || len(language) > 40 || strings.ContainsAny(language, " \t\n\"'<>&") {
		return nil, fmt.Errorf("a code block's language must be a short name such as \"go\"")
	}
	return map[string]any{"language": language}, nil
}

// MaxCaption is the longest caption, and the longest alt text, an image
// node may have, in characters.
const MaxCaption = 500

// imageAttrs checks an image node: the ID of a media library item, and an
// optional alt text and caption. An alt of null uses the item's own; an
// empty alt marks the image as decorative. Every key is always present.
//
// decorative: true is taken on write as another way to write alt "" (ADR
// 0033, note of 2026-12-10): a request's empty strings arrive as null, so
// the admin and the HTTP API mark an image decorative with it. It is not
// stored; the stored form stays alt "".
func imageAttrs(in map[string]any) (map[string]any, error) {
	media, _ := in["media"].(string)
	media = strings.ToLower(strings.TrimSpace(media))
	if !looksLikeID(media) {
		return nil, fmt.Errorf("an image needs the ID of a media library item in media")
	}
	out := map[string]any{"media": media, "alt": nil, "caption": nil}
	decorative, err := decorativeAttr(in)
	if err != nil {
		return nil, err
	}
	if decorative {
		out["alt"] = ""
	} else if v, ok := in["alt"]; ok && v != nil {
		alt, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("an image's alt must be text or null")
		}
		alt = strings.TrimSpace(alt)
		if utf8.RuneCountInString(alt) > MaxCaption {
			return nil, fmt.Errorf("an image's alt must not be longer than %d characters", MaxCaption)
		}
		out["alt"] = alt
	}
	if v, ok := in["caption"]; ok && v != nil {
		caption, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("an image's caption must be text or null")
		}
		caption = strings.TrimSpace(caption)
		if utf8.RuneCountInString(caption) > MaxCaption {
			return nil, fmt.Errorf("an image's caption must not be longer than %d characters", MaxCaption)
		}
		if caption != "" {
			out["caption"] = caption
		}
	}
	return out, nil
}

// looksLikeID reports whether s is a lower-case UUID, as Pannier's IDs are.
func looksLikeID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if r != '-' {
				return false
			}
		case (r < '0' || r > '9') && (r < 'a' || r > 'f'):
			return false
		}
	}
	return true
}

// decorativeAttr reads an image's decorative attribute: true, false or
// null (or missing, which is false).
func decorativeAttr(in map[string]any) (bool, error) {
	switch v := in["decorative"].(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	}
	return false, fmt.Errorf("an image's decorative must be true, false or null")
}

// ImageAlt returns an image node's own alt text, and whether it has one:
// false to use the library item's. "" marks a decorative image, written
// as alt "" or, before the node is normalized, decorative: true.
func ImageAlt(attrs map[string]any) (string, bool) {
	if d, _ := attrs["decorative"].(bool); d {
		return "", true
	}
	alt, ok := attrs["alt"].(string)
	return alt, ok
}

// Image is an image node in a document, with where it is.
type Image struct {
	// Path locates the node, as Error.Path does: "content[2]".
	Path string
	Node *Node
}

// Media returns the ID of the media library item the image shows.
func (i Image) Media() string {
	id, _ := i.Node.Attrs["media"].(string)
	return id
}

// Alt returns the image's own alt text, and whether it has one (ImageAlt).
func (i Image) Alt() (string, bool) {
	return ImageAlt(i.Node.Attrs)
}

// Images returns the image nodes of a document, in order, at any depth.
func Images(doc *Node) []Image {
	if doc == nil {
		return nil
	}
	var out []Image
	var walk func(n *Node, path string)
	walk = func(n *Node, path string) {
		for i, child := range n.Content {
			if child == nil {
				continue
			}
			where := fmt.Sprintf("%scontent[%d]", prefix(path), i)
			if child.Type == "image" {
				out = append(out, Image{Path: where, Node: child})
				continue
			}
			walk(child, where)
		}
	}
	walk(doc, "")
	return out
}

func linkAttrs(in map[string]any) (map[string]any, error) {
	href, _ := in["href"].(string)
	href = strings.TrimSpace(href)
	if href == "" {
		return nil, fmt.Errorf("a link needs an href")
	}
	if !SafeURL(href) {
		return nil, fmt.Errorf("a link must start with https:, http:, mailto:, tel:, / or #, not %q", href)
	}
	return map[string]any{"href": href}, nil
}

// SafeURL reports whether a link target is one Pannier allows: a web, mail or
// phone address, or a path or fragment on the same site. It rules out
// javascript: and data: links.
func SafeURL(href string) bool {
	if strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") || strings.HasPrefix(href, "#") {
		return true
	}
	u, err := url.Parse(href)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
		return u.Host != ""
	case "mailto", "tel":
		return u.Opaque != ""
	}
	return false
}

// whole reads a whole number from JSON input, where numbers are float64.
func whole(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func prefix(path string) string {
	if path == "" {
		return ""
	}
	return path + "."
}

func describe(t string) string {
	if t == "" {
		return "a node without a type"
	}
	return fmt.Sprintf("%q", t)
}

func parentOf(t string) string {
	switch t {
	case "listItem":
		return "bulletList or orderedList"
	}
	return "paragraph or heading"
}

// FromText makes a document from plain text: a blank line starts a new
// paragraph and a single line break stays a line break. It returns nil for
// text with nothing in it.
func FromText(text string) *Node {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	doc := &Node{Type: "doc"}
	for _, block := range strings.Split(text, "\n\n") {
		block = strings.Trim(block, "\n")
		if strings.TrimSpace(block) == "" {
			continue
		}
		p := &Node{Type: "paragraph"}
		for i, line := range strings.Split(block, "\n") {
			if i > 0 {
				p.Content = append(p.Content, &Node{Type: "hardBreak"})
			}
			if line != "" {
				p.Content = append(p.Content, &Node{Type: "text", Text: line})
			}
		}
		doc.Content = append(doc.Content, p)
	}
	if len(doc.Content) == 0 {
		return nil
	}
	return doc
}
