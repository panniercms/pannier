package richtext

import (
	"strconv"
	"strings"
)

// Markdown writes a document as Markdown, for agents (ADR 0039), which read
// and write it better than Pannier's JSON. It writes the subset
// FromMarkdown reads, so a document read and written back keeps its
// content, with these exceptions that Markdown has no way to say:
// underlined text is written plain, a hard break as a backslash at the end
// of a line, nested lists as indented items, and a horizontal rule as ---.
// An image is ![alt](media:<id> "caption").
func Markdown(doc *Node) string {
	if doc == nil {
		return ""
	}
	var blocks []string
	for _, n := range doc.Content {
		if s := mdBlock(n, ""); s != "" {
			blocks = append(blocks, s)
		}
	}
	return strings.Join(blocks, "\n\n")
}

// mdBlock writes one block, each line after the first starting with
// indent.
func mdBlock(n *Node, indent string) string {
	switch n.Type {
	case "paragraph":
		return mdInline(n.Content, indent)
	case "heading":
		level := 2
		if l, ok := n.Attrs["level"].(float64); ok {
			level = int(l)
		} else if l, ok := n.Attrs["level"].(int); ok {
			level = l
		}
		level = min(max(level, 2), 4)
		return strings.Repeat("#", level) + " " + mdInline(n.Content, indent)
	case "blockquote":
		var parts []string
		for _, c := range n.Content {
			parts = append(parts, mdBlock(c, ""))
		}
		lines := strings.Split(strings.Join(parts, "\n\n"), "\n")
		for i, l := range lines {
			if l == "" {
				lines[i] = ">"
			} else {
				lines[i] = "> " + l
			}
		}
		return strings.Join(lines, "\n"+indent)
	case "bulletList", "orderedList":
		start := 1
		if s, ok := n.Attrs["start"].(float64); ok && s >= 0 {
			start = int(s)
		}
		var items []string
		for i, item := range n.Content {
			marker := "- "
			if n.Type == "orderedList" {
				marker = strconv.Itoa(start+i) + ". "
			}
			inner := indent + strings.Repeat(" ", len(marker))
			var parts []string
			for _, c := range item.Content {
				parts = append(parts, mdBlock(c, inner))
			}
			items = append(items, marker+strings.Join(parts, "\n"+inner))
		}
		return strings.Join(items, "\n"+indent)
	case "codeBlock":
		lang, _ := n.Attrs["language"].(string)
		var text strings.Builder
		for _, c := range n.Content {
			text.WriteString(c.Text)
		}
		fence := "```"
		for strings.Contains(text.String(), fence) {
			fence += "`"
		}
		body := strings.ReplaceAll(strings.TrimRight(text.String(), "\n"), "\n", "\n"+indent)
		return fence + lang + "\n" + indent + body + "\n" + indent + fence
	case "horizontalRule":
		return "---"
	case "image":
		id, _ := n.Attrs["media"].(string)
		alt, _ := n.Attrs["alt"].(string)
		out := "![" + mdEscape(alt) + "](media:" + id
		if caption, _ := n.Attrs["caption"].(string); caption != "" {
			out += ` "` + strings.ReplaceAll(caption, `"`, `\"`) + `"`
		}
		return out + ")"
	}
	return mdInline(n.Content, indent)
}

// mdInline writes text and hard breaks with their marks.
func mdInline(nodes []*Node, indent string) string {
	var b strings.Builder
	for _, n := range nodes {
		if n.Type == "hardBreak" {
			b.WriteString("\\\n" + indent)
			continue
		}
		text := n.Text
		code := false
		var link string
		for _, m := range n.Marks {
			switch m.Type {
			case "code":
				code = true
			case "link":
				link, _ = m.Attrs["href"].(string)
			}
		}
		if code {
			fence := "`"
			for strings.Contains(text, fence) {
				fence += "`"
			}
			text = fence + text + fence
		} else {
			text = mdEscape(text)
		}
		for _, m := range n.Marks {
			switch m.Type {
			case "bold":
				text = "**" + text + "**"
			case "italic":
				text = "*" + text + "*"
			case "strike":
				text = "~~" + text + "~~"
			}
		}
		if link != "" {
			text = "[" + text + "](" + strings.ReplaceAll(link, ")", "%29") + ")"
		}
		b.WriteString(text)
	}
	return b.String()
}

// mdEscape escapes the characters Markdown would read as formatting.
func mdEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_[]", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
