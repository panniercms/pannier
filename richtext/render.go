package richtext

import (
	"fmt"
	"html"
	"html/template"
	"strings"
)

// HTML renders a document as HTML. Every piece of text is escaped and only
// safe links are written, so the result can go straight into a page:
//
//	<div class="prose">{{ richtext.HTML .Body }}</div>
//
// A nil document renders as nothing. HTML assumes doc came from Pannier (or
// from Normalize); it skips anything it does not know.
//
// An image renders as a <figure> with an <img> and, when it has one, a
// <figcaption>. The file comes from the image's "file" attribute, which
// Pannier adds when it reads a record; an image without one (a document that
// was not read through Pannier, or whose file was deleted) renders as
// nothing. HTML shows the original file; HTMLWith shows a preset's variant.
func HTML(doc *Node) template.HTML {
	return HTMLWith(doc, Options{})
}

// Options change how HTMLWith writes a document.
type Options struct {
	// ImagePreset names the image preset (ADR 0026) whose variant an inline
	// image shows, with that variant's width and height. An image Pannier
	// cannot resize, such as an SVG, has no variants and shows its original.
	// Empty shows every original, as HTML does.
	ImagePreset string
	// Srcset lists presets whose variants go in the image's srcset, by
	// width ("…/content.jpg 1200w, …/content_2x.jpg 2400w"), so a browser
	// may pick a larger one for a high-density screen.
	Srcset []string
	// Sizes is the image's sizes attribute, which tells the browser how wide
	// the image is shown, such as "(min-width: 48rem) 42rem, 100vw". It is
	// written only with a srcset; empty leaves it out, which browsers read
	// as the full width of the window.
	Sizes string
}

// HTMLWith renders a document as HTML, as HTML does, with inline images
// taken from a preset's variants:
//
//	richtext.HTMLWith(doc, richtext.Options{ImagePreset: "content", Srcset: []string{"content", "content_2x"}})
func HTMLWith(doc *Node, opts Options) template.HTML {
	if doc == nil {
		return ""
	}
	r := renderer{opts: opts}
	for _, n := range doc.Content {
		r.node(n)
	}
	// #nosec G203 -- every value written above is escaped.
	return template.HTML(r.b.String())
}

// renderer writes one document.
type renderer struct {
	b    strings.Builder
	opts Options
}

func (r *renderer) node(n *Node) {
	b := &r.b
	switch n.Type {
	case "paragraph":
		r.wrap("p", n)
	case "heading":
		level, _ := whole(n.Attrs["level"])
		level = min(max(level, 1), 6)
		r.wrap(fmt.Sprintf("h%d", level), n)
	case "blockquote":
		r.wrap("blockquote", n)
	case "bulletList":
		r.wrap("ul", n)
	case "orderedList":
		if start, ok := whole(n.Attrs["start"]); ok && start != 1 {
			fmt.Fprintf(b, `<ol start="%d">`, start)
			r.children(n)
			b.WriteString("</ol>")
			return
		}
		r.wrap("ol", n)
	case "listItem":
		r.wrap("li", n)
	case "codeBlock":
		b.WriteString("<pre><code")
		if language, _ := n.Attrs["language"].(string); language != "" {
			b.WriteString(` class="language-`)
			b.WriteString(html.EscapeString(language))
			b.WriteString(`"`)
		}
		b.WriteString(">")
		r.children(n)
		b.WriteString("</code></pre>")
	case "horizontalRule":
		b.WriteString("<hr>")
	case "image":
		r.image(n)
	case "hardBreak":
		b.WriteString("<br>")
	case "text":
		writeText(b, n)
	}
}

// image writes an image node's figure, from the file Pannier added to it on
// read.
func (r *renderer) image(n *Node) {
	b := &r.b
	file := imageFile(n.Attrs["file"])
	src, _ := file["url"].(string)
	width, wok := whole(file["width"])
	height, hok := whole(file["height"])
	if v, ok := variantOf(file, r.opts.ImagePreset); ok {
		src, width, height, wok, hok = v.url, v.width, v.height, true, true
	}
	if src == "" || !SafeURL(src) {
		return
	}
	alt, ok := ImageAlt(n.Attrs)
	if !ok {
		alt, _ = file["alt"].(string)
	}
	b.WriteString(`<figure><img src="`)
	b.WriteString(html.EscapeString(src))
	b.WriteString(`"`)
	if srcset := srcsetOf(file, r.opts.Srcset); srcset != "" {
		b.WriteString(` srcset="`)
		b.WriteString(html.EscapeString(srcset))
		b.WriteString(`"`)
		if r.opts.Sizes != "" {
			b.WriteString(` sizes="`)
			b.WriteString(html.EscapeString(r.opts.Sizes))
			b.WriteString(`"`)
		}
	}
	if wok && hok && width > 0 && height > 0 {
		fmt.Fprintf(b, ` width="%d" height="%d"`, width, height)
	}
	b.WriteString(` alt="`)
	b.WriteString(html.EscapeString(alt))
	b.WriteString(`" loading="lazy">`)
	if caption, _ := n.Attrs["caption"].(string); caption != "" {
		b.WriteString("<figcaption>")
		b.WriteString(html.EscapeString(caption))
		b.WriteString("</figcaption>")
	}
	b.WriteString("</figure>")
}

// imageFile reads an image's file attribute, a map as Pannier adds it or as
// JSON decoding makes it.
func imageFile(v any) map[string]any {
	f, _ := v.(map[string]any)
	return f
}

// variant is one preset's variant of an image file.
type variant struct {
	url           string
	width, height int
}

// variantOf returns the variant of file in preset, as the file's
// "variants" attribute lists it.
func variantOf(file map[string]any, preset string) (variant, bool) {
	if preset == "" {
		return variant{}, false
	}
	variants, _ := file["variants"].(map[string]any)
	v, _ := variants[preset].(map[string]any)
	url, _ := v["url"].(string)
	width, wok := whole(v["width"])
	height, hok := whole(v["height"])
	if url == "" || !wok || !hok {
		return variant{}, false
	}
	return variant{url: url, width: width, height: height}, true
}

// srcsetOf returns a srcset of file's variants in presets, by width, each
// width once.
func srcsetOf(file map[string]any, presets []string) string {
	var (
		parts []string
		seen  = map[int]bool{}
	)
	for _, p := range presets {
		v, ok := variantOf(file, p)
		if !ok || seen[v.width] || !SafeURL(v.url) {
			continue
		}
		seen[v.width] = true
		parts = append(parts, fmt.Sprintf("%s %dw", v.url, v.width))
	}
	return strings.Join(parts, ", ")
}

func (r *renderer) wrap(tag string, n *Node) {
	r.b.WriteString("<" + tag + ">")
	r.children(n)
	r.b.WriteString("</" + tag + ">")
}

func (r *renderer) children(n *Node) {
	for _, child := range n.Content {
		r.node(child)
	}
}

var markTags = map[string]string{
	"bold":      "strong",
	"italic":    "em",
	"underline": "u",
	"strike":    "s",
	"code":      "code",
}

func writeText(b *strings.Builder, n *Node) {
	var closing []string
	for _, m := range n.Marks {
		if m.Type == "link" {
			href, _ := m.Attrs["href"].(string)
			if !SafeURL(href) {
				continue
			}
			b.WriteString(`<a href="`)
			b.WriteString(html.EscapeString(href))
			b.WriteString(`">`)
			closing = append(closing, "</a>")
			continue
		}
		if tag, ok := markTags[m.Type]; ok {
			b.WriteString("<" + tag + ">")
			closing = append(closing, "</"+tag+">")
		}
	}
	b.WriteString(html.EscapeString(n.Text))
	for i := len(closing) - 1; i >= 0; i-- {
		b.WriteString(closing[i])
	}
}

// Text returns a document's words without markup: blocks are separated by
// blank lines and list items start on their own line. Use it for search
// indexes, summaries and plain-text email.
func Text(doc *Node) string {
	if doc == nil {
		return ""
	}
	var blocks []string
	for _, n := range doc.Content {
		if s := blockText(n); s != "" {
			blocks = append(blocks, s)
		}
	}
	return strings.Join(blocks, "\n\n")
}

func blockText(n *Node) string {
	switch n.Type {
	case "bulletList", "orderedList", "blockquote", "listItem":
		var parts []string
		for _, child := range n.Content {
			if s := blockText(child); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case "horizontalRule":
		return ""
	case "image":
		caption, _ := n.Attrs["caption"].(string)
		return caption
	}
	var b strings.Builder
	for _, child := range n.Content {
		switch child.Type {
		case "text":
			b.WriteString(child.Text)
		case "hardBreak":
			b.WriteString("\n")
		}
	}
	return b.String()
}
