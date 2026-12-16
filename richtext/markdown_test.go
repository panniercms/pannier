package richtext_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/panniercms/pannier/richtext"
)

// mediaID turns an image's file name into a made-up media ID.
func mediaID(src string) (string, error) {
	if src == "missing.jpg" {
		return "", errors.New("is not in seed/media")
	}
	return fmt.Sprintf("00000000-0000-7000-8000-%012d", len(src)), nil
}

func markdownJSON(t *testing.T, md string) string {
	t.Helper()
	doc, err := richtext.FromMarkdown(md, mediaID)
	if err != nil {
		t.Fatalf("FromMarkdown(%q): %v", md, err)
	}
	if doc == nil {
		return "null"
	}
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc.Content); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func TestFromMarkdownReadsTheSubset(t *testing.T) {
	text := func(s string, marks ...string) string {
		if len(marks) == 0 {
			return fmt.Sprintf(`{"type":"text","text":%q}`, s)
		}
		ms := make([]string, len(marks))
		for i, m := range marks {
			ms[i] = m
			if !strings.HasPrefix(m, "{") {
				ms[i] = fmt.Sprintf(`{"type":%q}`, m)
			}
		}
		return fmt.Sprintf(`{"type":"text","text":%q,"marks":[%s]}`, s, strings.Join(ms, ","))
	}
	para := func(content ...string) string {
		return `{"type":"paragraph","content":[` + strings.Join(content, ",") + `]}`
	}
	item := func(content ...string) string {
		return `{"type":"listItem","content":[` + strings.Join(content, ",") + `]}`
	}
	link := func(href string) string { return fmt.Sprintf(`{"type":"link","attrs":{"href":%q}}`, href) }

	for _, tt := range []struct{ name, md, want string }{
		{"empty", "  \n\n", "null"},
		{"paragraphs", "One line\nand the next.\n\nA second paragraph.", "[" + para(text("One line and the next.")) + "," + para(text("A second paragraph.")) + "]"},
		{"headings", "## Two\n\n### Three ###\n#### Four", `[{"type":"heading","attrs":{"level":2},"content":[` + text("Two") + `]},{"type":"heading","attrs":{"level":3},"content":[` + text("Three") + `]},{"type":"heading","attrs":{"level":4},"content":[` + text("Four") + `]}]`},
		{"emphasis", "Some **bold**, *italic*, ***both*** and `code`.", "[" + para(text("Some "), text("bold", "bold"), text(", "), text("italic", "italic"), text(", "), text("both", "bold", "italic"), text(" and "), text("code", "code"), text(".")) + "]"},
		{"nested emphasis", "**bold *and italic* bold**", "[" + para(text("bold ", "bold"), text("and italic", "bold", "italic"), text(" bold", "bold")) + "]"},
		{"underscores", "__bold__ and _italic_ but snake_case_name stays", "[" + para(text("bold", "bold"), text(" and "), text("italic", "italic"), text(" but snake_case_name stays")) + "]"},
		{"unmatched", "2 * 3 = 6 and a lone **", "[" + para(text("2 * 3 = 6 and a lone **")) + "]"},
		{"escapes", `\*not italic\* and \[not a link\]`, "[" + para(text("*not italic* and [not a link]")) + "]"},
		{"stars in code", "`a * b * c`", "[" + para(text("a * b * c", "code")) + "]"},
		{"links", "See [the **docs**](https://example.com/docs \"Docs\") or [mail](mailto:ada@example.com).", "[" + para(text("See "), text("the ", link("https://example.com/docs")), text("docs", link("https://example.com/docs"), "bold"), text(" or "), text("mail", link("mailto:ada@example.com")), text(".")) + "]"},
		{"code block", "```go\nfunc main() {\n\tprintln(1)\n}\n```", `[{"type":"codeBlock","attrs":{"language":"go"},"content":[` + text("func main() {\n    println(1)\n}") + `]}]`},
		{"code block keeps markdown", "```\n## not a heading\n**not bold**\n```", `[{"type":"codeBlock","content":[` + text("## not a heading\n**not bold**") + `]}]`},
		{"bullets", "- One\n- Two\n  continued\n* Three", `[{"type":"bulletList","content":[` + item(para(text("One"))) + "," + item(para(text("Two continued"))) + "," + item(para(text("Three"))) + `]}]`},
		{"numbers", "3. Three\n4. Four\n\n5. Five", `[{"type":"orderedList","attrs":{"start":3},"content":[` + item(para(text("Three"))) + "," + item(para(text("Four"))) + "," + item(para(text("Five"))) + `]}]`},
		{"list then paragraph", "- One\n\nAfter.", `[{"type":"bulletList","content":[` + item(para(text("One"))) + `]},` + para(text("After.")) + "]"},
		{"quote", "> To err is human.\n> So is a bug.\n>\n> - a list", `[{"type":"blockquote","content":[` + para(text("To err is human. So is a bug.")) + `,{"type":"bulletList","content":[` + item(para(text("a list"))) + `]}]}]`},
		{"image", `![The engine](engine.jpg "Built in 1871")`, `[{"type":"image","attrs":{"alt":"The engine","caption":"Built in 1871","media":"00000000-0000-7000-8000-000000000010"}}]`},
		{"image without alt", `![](engine.jpg)`, `[{"type":"image","attrs":{"alt":null,"caption":null,"media":"00000000-0000-7000-8000-000000000010"}}]`},
		{"greek", "Η **Αναλυτική Μηχανή** του _Babbage_.", "[" + para(text("Η "), text("Αναλυτική Μηχανή", "bold"), text(" του "), text("Babbage", "italic"), text(".")) + "]"},
		{"hashtag", "#history is a paragraph", "[" + para(text("#history is a paragraph")) + "]"},
		{"less than", "1 < 2 and `<br>` in code", "[" + para(text("1 < 2 and "), text("<br>", "code"), text(" in code")) + "]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := markdownJSON(t, tt.md); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestFromMarkdownRefusesWhatItDoesNotRead(t *testing.T) {
	for _, tt := range []struct{ name, md, want string }{
		{"h1", "Intro\n\n# Title", `line 3: use a heading from ## to ####`},
		{"h5", "##### Small", `line 1: use a heading from ## to ####`},
		{"setext", "Title\n=====", `line 2: an underlined heading is not supported`},
		{"rule", "One\n\n---\n\nTwo", `line 3: a horizontal rule is not supported`},
		{"html block", "<div>hello</div>", `line 1: HTML is not supported`},
		{"inline html", "Some <b>bold</b>", `line 1: HTML and <links> are not supported`},
		{"autolink", "See <https://example.com>", `line 1: HTML and <links> are not supported`},
		{"table", "| a | b |\n| - | - |", `line 1: tables are not supported`},
		{"nested list", "- One\n  - Two", `line 2: lists cannot be nested`},
		{"indented code", "    code()", `line 1: an indented code block is not supported`},
		{"unclosed fence", "Text\n\n```go\nx := 1", "line 3: this code block has no closing ``` line"},
		{"inline image", "See ![x](a.jpg) here", `line 1: an image must be on a line of its own`},
		{"missing image", "![x](missing.jpg)", `line 1: image missing.jpg: is not in seed/media`},
		{"unsafe link", "[x](javascript:alert(1))", `line 1: a link must start with https:`},
		{"reference link", "[x][ref]", `line 1: reference links are not supported`},
		{"definition", "[ref]: https://example.com", `line 1: reference links and footnotes are not supported`},
		{"footnote", "Text[^1](x)", `line 1: footnotes are not supported`},
		{"link in link", "[a [b](/b)](/a)", `line 1: a link cannot hold another link`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := richtext.FromMarkdown(tt.md, mediaID)
			var rerr *richtext.Error
			if !errors.As(err, &rerr) {
				t.Fatalf("got %v, want a *richtext.Error", err)
			}
			if !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("got %q, want it to start with %q", err, tt.want)
			}
		})
	}
	if _, err := richtext.FromMarkdown("![x](a.jpg)", nil); err == nil || !strings.Contains(err.Error(), "images are not allowed here") {
		t.Errorf("an image without an image function: %v", err)
	}
}

// A document read from Markdown renders as the HTML its Markdown means.
func TestFromMarkdownRendersAsExpected(t *testing.T) {
	doc, err := richtext.FromMarkdown("## Notes\n\nThe *engine* [weaves](https://example.com).\n\n> A quote.", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<h2>Notes</h2><p>The <em>engine</em> <a href="https://example.com">weaves</a>.</p><blockquote><p>A quote.</p></blockquote>`
	if got := string(richtext.HTML(doc)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
