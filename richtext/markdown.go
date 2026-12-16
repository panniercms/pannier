package richtext

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FromMarkdown reads a small subset of Markdown into a document, for seed
// files (ADR 0037) and for importing old posts:
//
//   - paragraphs; a single line break inside one is a space
//   - headings ## to #### (the page's title is its only h1)
//   - **bold**, *italic* (or _italic_ and __bold__ between words), `code`
//   - fenced code blocks, with an optional language: ```go
//   - links: [text](https://example.com), to the addresses SafeURL allows
//   - bullet lists (- item) and numbered lists (1. item), not nested
//   - block quotes (> text)
//   - images on a line of their own: ![Alt text](file.jpg "Caption")
//
// Anything else, such as HTML, tables, a heading # or #####, a nested list
// or a horizontal rule, is an *Error whose Path names the line ("line 12"),
// rather than text that renders differently from what was meant. Backslash
// escapes (\*) write the character itself.
//
// image turns an image's source into the ID of a media library item. A nil
// image refuses images, for fields without schema.AllowImages. An empty
// alt text uses the item's own; the title in quotes becomes the caption.
// FromMarkdown returns nil for text with nothing in it.
func FromMarkdown(text string, image func(src string) (string, error)) (*Node, error) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var lines []mdLine
	for i, l := range strings.Split(text, "\n") {
		lines = append(lines, mdLine{num: i + 1, text: strings.ReplaceAll(l, "\t", "    ")})
	}
	p := &mdParser{image: image}
	content, err := p.blocks(lines, false)
	if err != nil {
		return nil, err
	}
	doc, err := Normalize(&Node{Type: "doc", Content: content})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

type mdLine struct {
	num  int
	text string
}

type mdParser struct {
	image func(src string) (string, error)
}

var (
	mdHeading    = regexp.MustCompile(`^(#{1,6})(?:[ ]+(.*?))?[ #]*$`)
	mdBullet     = regexp.MustCompile(`^[-*+][ ]+`)
	mdOrdered    = regexp.MustCompile(`^(\d{1,9})[.)][ ]+`)
	mdRule       = regexp.MustCompile(`^(?:(?:\*[ ]*){3,}|(?:-[ ]*){3,}|(?:_[ ]*){3,})$`)
	mdSetext     = regexp.MustCompile(`^(?:=+|-+)[ ]*$`)
	mdImageLine  = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)\s]+)(?:[ ]+"([^"]*)")?\)$`)
	mdDefinition = regexp.MustCompile(`^\[[^\]]+\]:`)
	mdHTML       = regexp.MustCompile(`<[A-Za-z/!][^>]*>`)
)

func mdErr(line int, format string, args ...any) error {
	return &Error{Path: fmt.Sprintf("line %d", line), Message: fmt.Sprintf(format, args...)}
}

// blocks parses lines into block nodes. inList refuses a list, since
// lists do not nest.
func (p *mdParser) blocks(lines []mdLine, inList bool) ([]*Node, error) {
	var out []*Node
	for i := 0; i < len(lines); {
		l := lines[i]
		trimmed := strings.TrimSpace(l.text)
		indent := len(l.text) - len(strings.TrimLeft(l.text, " "))
		switch {
		case trimmed == "":
			i++
			continue
		case indent >= 4:
			return nil, mdErr(l.num, "an indented code block is not supported; put the code between ``` lines")
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			node, next, err := p.code(lines, i)
			if err != nil {
				return nil, err
			}
			out, i = append(out, node), next
			continue
		case strings.HasPrefix(trimmed, "#"):
			m := mdHeading.FindStringSubmatch(trimmed)
			if m == nil {
				break // "#hashtag": a paragraph
			}
			level := len(m[1])
			if level < 2 || level > 4 {
				return nil, mdErr(l.num, "use a heading from ## to ####; the title is the page's only top heading")
			}
			content, err := p.inline(m[2], l.num)
			if err != nil {
				return nil, err
			}
			out = append(out, &Node{Type: "heading", Attrs: map[string]any{"level": level}, Content: content})
			i++
			continue
		case strings.HasPrefix(trimmed, ">"):
			var inner []mdLine
			for ; i < len(lines); i++ {
				t := strings.TrimSpace(lines[i].text)
				if !strings.HasPrefix(t, ">") {
					// A lazy line continues the quote's paragraph.
					if t == "" || len(inner) == 0 || strings.TrimSpace(inner[len(inner)-1].text) == "" || startsBlock(t) {
						break
					}
					inner = append(inner, mdLine{lines[i].num, t})
					continue
				}
				t = strings.TrimPrefix(t, ">")
				t = strings.TrimPrefix(t, " ")
				inner = append(inner, mdLine{lines[i].num, t})
			}
			content, err := p.blocks(inner, inList)
			if err != nil {
				return nil, err
			}
			out = append(out, &Node{Type: "blockquote", Content: content})
			continue
		case mdRule.MatchString(trimmed):
			return nil, mdErr(l.num, "a horizontal rule is not supported; use a heading to start a new part")
		case mdBullet.MatchString(trimmed) || mdOrdered.MatchString(trimmed):
			if inList {
				return nil, mdErr(l.num, "lists cannot be nested; write a flat list")
			}
			node, next, err := p.list(lines, i)
			if err != nil {
				return nil, err
			}
			out, i = append(out, node), next
			continue
		case strings.HasPrefix(trimmed, "!["):
			m := mdImageLine.FindStringSubmatch(trimmed)
			if m == nil {
				return nil, mdErr(l.num, `write an image as ![Alt text](file.jpg "Caption") on a line of its own`)
			}
			node, err := p.imageNode(m, l.num)
			if err != nil {
				return nil, err
			}
			out = append(out, node)
			i++
			continue
		case strings.HasPrefix(trimmed, "|"):
			return nil, mdErr(l.num, "tables are not supported")
		case mdDefinition.MatchString(trimmed):
			return nil, mdErr(l.num, "reference links and footnotes are not supported; write [text](https://…)")
		case strings.HasPrefix(trimmed, "<") && mdHTML.MatchString(trimmed):
			return nil, mdErr(l.num, "HTML is not supported; use Markdown")
		}
		// A paragraph: lines up to a blank line or another block.
		start := l.num
		var parts []string
		for ; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i].text)
			if len(parts) > 0 && mdSetext.MatchString(t) {
				return nil, mdErr(lines[i].num, "an underlined heading is not supported; start the line with ## instead")
			}
			if t == "" || (len(parts) > 0 && startsBlock(t)) {
				break
			}
			parts = append(parts, t)
		}
		content, err := p.inline(strings.Join(parts, " "), start)
		if err != nil {
			return nil, err
		}
		out = append(out, &Node{Type: "paragraph", Content: content})
	}
	return out, nil
}

// startsBlock reports whether a trimmed line starts a block other than a
// paragraph, which ends the paragraph before it.
func startsBlock(t string) bool {
	return strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") || strings.HasPrefix(t, ">") ||
		mdHeading.MatchString(t) || mdBullet.MatchString(t) || mdOrdered.MatchString(t) ||
		mdImageLine.MatchString(t) || mdRule.MatchString(t)
}

// code reads a fenced code block starting at lines[i].
func (p *mdParser) code(lines []mdLine, i int) (*Node, int, error) {
	open := strings.TrimSpace(lines[i].text)
	fence := open[:3]
	language, _, _ := strings.Cut(strings.TrimSpace(strings.TrimLeft(open, fence[:1])), " ")
	indent := len(lines[i].text) - len(strings.TrimLeft(lines[i].text, " "))
	var body []string
	for j := i + 1; j < len(lines); j++ {
		if strings.HasPrefix(strings.TrimSpace(lines[j].text), fence) {
			node := &Node{Type: "codeBlock"}
			if language != "" {
				node.Attrs = map[string]any{"language": language}
			}
			if text := strings.Join(body, "\n"); text != "" {
				node.Content = []*Node{{Type: "text", Text: text}}
			}
			return node, j + 1, nil
		}
		line := lines[j].text
		// Remove the fence's own indentation, as Markdown does.
		for k := 0; k < indent && strings.HasPrefix(line, " "); k++ {
			line = line[1:]
		}
		body = append(body, line)
	}
	return nil, 0, mdErr(lines[i].num, "this code block has no closing %s line", fence)
}

// list reads a bullet or numbered list starting at lines[i].
func (p *mdParser) list(lines []mdLine, i int) (*Node, int, error) {
	first := strings.TrimSpace(lines[i].text)
	ordered := mdOrdered.MatchString(first)
	marker := func(t string) (string, bool) {
		if ordered {
			if m := mdOrdered.FindString(t); m != "" {
				return m, true
			}
			return "", false
		}
		if m := mdBullet.FindString(t); m != "" {
			return m, true
		}
		return "", false
	}
	node := &Node{Type: "bulletList"}
	if ordered {
		node.Type = "orderedList"
		start, _ := strconv.Atoi(mdOrdered.FindStringSubmatch(first)[1])
		if start != 1 {
			node.Attrs = map[string]any{"start": start}
		}
	}
	var item []mdLine
	flush := func() error {
		if item == nil {
			return nil
		}
		content, err := p.blocks(item, true)
		if err != nil {
			return err
		}
		node.Content = append(node.Content, &Node{Type: "listItem", Content: content})
		item = nil
		return nil
	}
	j := i
	for ; j < len(lines); j++ {
		raw := lines[j].text
		t := strings.TrimSpace(raw)
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		if m, ok := marker(t); ok && indent < 2 {
			if err := flush(); err != nil {
				return nil, 0, err
			}
			item = []mdLine{{lines[j].num, strings.TrimPrefix(t, m)}}
			continue
		}
		if t == "" {
			// A blank line ends the list unless an item or an indented
			// line follows.
			k := j + 1
			for k < len(lines) && strings.TrimSpace(lines[k].text) == "" {
				k++
			}
			if k == len(lines) {
				break
			}
			next := lines[k].text
			nextIndent := len(next) - len(strings.TrimLeft(next, " "))
			if _, ok := marker(strings.TrimSpace(next)); ok && nextIndent < 2 {
				continue
			}
			if nextIndent >= 2 {
				item = append(item, mdLine{lines[j].num, ""})
				continue
			}
			break
		}
		if indent >= 2 {
			if mdBullet.MatchString(t) || mdOrdered.MatchString(t) {
				return nil, 0, mdErr(lines[j].num, "lists cannot be nested; write a flat list")
			}
			item = append(item, mdLine{lines[j].num, t})
			continue
		}
		if mdBullet.MatchString(t) || mdOrdered.MatchString(t) {
			break // the other kind of list starts
		}
		if startsBlock(t) || strings.TrimSpace(item[len(item)-1].text) == "" {
			break
		}
		item = append(item, mdLine{lines[j].num, t}) // a lazy continuation line
	}
	if err := flush(); err != nil {
		return nil, 0, err
	}
	return node, j, nil
}

// imageNode makes an image block from a match of mdImageLine.
func (p *mdParser) imageNode(m []string, line int) (*Node, error) {
	if p.image == nil {
		return nil, mdErr(line, "images are not allowed here")
	}
	id, err := p.image(m[2])
	if err != nil {
		return nil, mdErr(line, "image %s: %v", m[2], err)
	}
	attrs := map[string]any{"media": id, "alt": nil, "caption": nil}
	if alt := strings.TrimSpace(m[1]); alt != "" {
		attrs["alt"] = alt
	}
	if caption := strings.TrimSpace(m[3]); caption != "" {
		attrs["caption"] = caption
	}
	return &Node{Type: "image", Attrs: attrs}, nil
}

// inline parses a line of text into text nodes with marks.
func (p *mdParser) inline(s string, line int) ([]*Node, error) {
	return p.spans(s, nil, line)
}

func (p *mdParser) spans(s string, marks []Mark, line int) ([]*Node, error) {
	var out []*Node
	var buf strings.Builder
	emit := func() {
		if buf.Len() > 0 {
			out = append(out, &Node{Type: "text", Text: buf.String(), Marks: append([]Mark(nil), marks...)})
			buf.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			buf.WriteByte(s[i+1])
			i += 2
			continue
		case c == '`':
			n := run(s, i, '`')
			if end := strings.Index(s[i+n:], s[i:i+n]); end >= 0 {
				emit()
				code := s[i+n : i+n+end]
				if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' {
					code = code[1 : len(code)-1]
				}
				out = append(out, &Node{Type: "text", Text: code, Marks: append(append([]Mark(nil), marks...), Mark{Type: "code"})})
				i += n + end + n
				continue
			}
			buf.WriteString(s[i : i+n])
			i += n
			continue
		case c == '<':
			if m := mdHTML.FindStringIndex(s[i:]); m != nil && m[0] == 0 {
				return nil, mdErr(line, "HTML and <links> are not supported; write links as [text](https://…), not %s", s[i:i+m[1]])
			}
		case c == '!' && strings.HasPrefix(s[i:], "!["):
			return nil, mdErr(line, "an image must be on a line of its own")
		case c == '[':
			if label, href, next, ok := link(s, i); ok {
				if strings.HasPrefix(label, "^") {
					return nil, mdErr(line, "footnotes are not supported")
				}
				if !SafeURL(href) {
					return nil, mdErr(line, "a link must start with https:, http:, mailto:, tel:, / or #, not %q", href)
				}
				for _, mk := range marks {
					if mk.Type == "link" {
						return nil, mdErr(line, "a link cannot hold another link")
					}
				}
				emit()
				inner, err := p.spans(label, append(append([]Mark(nil), marks...), Mark{Type: "link", Attrs: map[string]any{"href": href}}), line)
				if err != nil {
					return nil, err
				}
				out = append(out, inner...)
				i = next
				continue
			}
			if close := strings.IndexByte(s[i:], ']'); close > 0 && i+close+1 < len(s) && s[i+close+1] == '[' {
				return nil, mdErr(line, "reference links are not supported; write [text](https://…)")
			}
		case c == '*' || c == '_':
			n := run(s, i, c)
			if n <= 3 && opens(s, i, n, c) {
				if end := closing(s, i+n, n, c); end >= 0 {
					emit()
					added := marks
					switch n {
					case 1:
						added = append(append([]Mark(nil), marks...), Mark{Type: "italic"})
					case 2:
						added = append(append([]Mark(nil), marks...), Mark{Type: "bold"})
					case 3:
						added = append(append([]Mark(nil), marks...), Mark{Type: "bold"}, Mark{Type: "italic"})
					}
					inner, err := p.spans(s[i+n:end], added, line)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
					i = end + n
					continue
				}
			}
			buf.WriteString(s[i : i+n])
			i += n
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		buf.WriteString(s[i : i+size])
		i += size
	}
	emit()
	return out, nil
}

// run returns how many times c repeats from s[i].
func run(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// opens reports whether the run of n c at s[i] can open emphasis: it is
// followed by a non-space, and an underscore is not inside a word.
func opens(s string, i, n int, c byte) bool {
	if i+n >= len(s) || s[i+n] == ' ' {
		return false
	}
	if c == '_' && i > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:i])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// closing finds the run of exactly n c that closes emphasis opened before
// from, skipping code spans, or returns -1.
func closing(s string, from, n int, c byte) int {
	for i := from; i < len(s); {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case '`':
			k := run(s, i, '`')
			if end := strings.Index(s[i+k:], s[i:i+k]); end >= 0 {
				i += k + end + k
				continue
			}
			i += k
			continue
		case c:
			k := run(s, i, c)
			if k == n && i > from && s[i-1] != ' ' {
				after := i + k
				if c != '_' || after == len(s) {
					return i
				}
				if r, _ := utf8.DecodeRuneInString(s[after:]); !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					return i
				}
			}
			i += k
			continue
		}
		i++
	}
	return -1
}

// link reads [label](href) at s[i], with an optional "title", which is
// ignored.
func link(s string, i int) (label, href string, next int, ok bool) {
	depth := 0
	j := i
	for ; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(s) || j+1 >= len(s) || s[j+1] != '(' {
		return "", "", 0, false
	}
	end := strings.IndexByte(s[j+2:], ')')
	if end < 0 {
		return "", "", 0, false
	}
	target := strings.TrimSpace(s[j+2 : j+2+end])
	if sp := strings.IndexAny(target, " \t"); sp >= 0 {
		target = target[:sp] // drop a "title"
	}
	target = strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
	return s[i+1 : j], target, j + 2 + end + 1, target != ""
}

func isASCIIPunct(c byte) bool {
	return c < utf8.RuneSelf && unicode.IsPunct(rune(c)) || strings.IndexByte("$+<=>^`|~", c) >= 0
}
