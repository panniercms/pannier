package richtext

import (
	"encoding/json"
	"testing"
)

// Markdown writes what FromMarkdown reads, so an agent can read a document
// as Markdown and write it back unchanged (ADR 0039).
func TestMarkdownRoundTrips(t *testing.T) {
	const id = "0193a000-0000-7000-8000-000000000001"
	text := "## Starters\n\n" +
		"Asparagus with **brown butter**, *lemon* and `salt`; see [the menu](https://example.com/menu).\n\n" +
		"- One\n- Two\n\n" +
		"1. First\n2. Second\n\n" +
		"> A quote\n\n" +
		"```go\nfmt.Println(\"hi\")\n```\n\n" +
		"![A plate](media:" + id + " \"Spring\")\n\n" +
		"Stars \\* and \\_underscores\\_ stay text."
	image := func(src string) (string, error) { return src[len("media:"):], nil }
	doc, err := FromMarkdown(text, image)
	if err != nil {
		t.Fatal(err)
	}
	out := Markdown(doc)
	if out != text {
		t.Fatalf("Markdown wrote\n%s\nwant\n%s", out, text)
	}
	again, err := FromMarkdown(out, image)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(doc)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatalf("read back as %s, want %s", b, a)
	}
}

func TestMarkdownOfNothing(t *testing.T) {
	if Markdown(nil) != "" {
		t.Fatal("a nil document is not empty Markdown")
	}
}
