package richtext_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/panniercms/pannier/richtext"
)

func mustParse(t *testing.T, s string) *richtext.Node {
	t.Helper()
	doc, err := richtext.Parse([]byte(s))
	if err != nil {
		t.Fatalf("Parse(%s): %v", s, err)
	}
	return doc
}

func encode(t *testing.T, doc *richtext.Node) string {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNormalizeCleansWhatEditorsSend(t *testing.T) {
	// What Tiptap sends: extra attributes, nulls, split text runs, marks in
	// any order.
	doc := mustParse(t, `{"type":"doc","content":[
		{"type":"heading","attrs":{"level":2,"textAlign":null},"content":[{"type":"text","text":"Hi"}]},
		{"type":"paragraph","content":[
			{"type":"text","text":"Read "},
			{"type":"text","text":"the ","marks":[{"type":"italic"},{"type":"bold"}]},
			{"type":"text","text":"docs","marks":[{"type":"bold"},{"type":"italic"}]},
			{"type":"text","text":""},
			{"type":"text","text":".","marks":[{"type":"link","attrs":{"href":"/docs","target":"_blank","rel":"noopener","class":null}}]}
		]},
		{"type":"orderedList","attrs":{"start":1,"type":null},"content":[
			{"type":"listItem","content":[]}
		]},
		{"type":"codeBlock","attrs":{"language":null},"content":[{"type":"text","text":"x := 1","marks":[{"type":"bold"}]}]}
	]}`)
	want := `{"type":"doc","content":[` +
		`{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Hi"}]},` +
		`{"type":"paragraph","content":[{"type":"text","text":"Read "},{"type":"text","text":"the docs","marks":[{"type":"bold"},{"type":"italic"}]},` +
		`{"type":"text","text":".","marks":[{"type":"link","attrs":{"href":"/docs"}}]}]},` +
		`{"type":"orderedList","content":[{"type":"listItem","content":[{"type":"paragraph"}]}]},` +
		`{"type":"codeBlock","content":[{"type":"text","text":"x := 1"}]}]}`
	if got := encode(t, doc); got != want {
		t.Errorf("normalized\n got %s\nwant %s", got, want)
	}
	// Normalizing twice changes nothing.
	again, err := richtext.Normalize(doc)
	if err != nil || encode(t, again) != want {
		t.Errorf("second Normalize = %s, %v", encode(t, again), err)
	}
}

func TestEmptyDocumentsAreNil(t *testing.T) {
	for _, s := range []string{
		`{"type":"doc"}`,
		`{"type":"doc","content":[{"type":"paragraph"}]}`,
		`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":""}]}]}`,
	} {
		doc, err := richtext.Parse([]byte(s))
		if err != nil || doc != nil {
			t.Errorf("Decode(%s) = %v, %v; want nil, nil", s, doc, err)
		}
	}
	for _, v := range []any{nil, "", " \n "} {
		if doc, err := richtext.Decode(v); doc != nil || err != nil {
			t.Errorf("Decode(%q) = %v, %v", v, doc, err)
		}
	}
}

func TestDecodeTakesAStringAsText(t *testing.T) {
	doc, err := richtext.Decode("<p>Hello</p>")
	if err != nil || string(richtext.HTML(doc)) != "<p>&lt;p&gt;Hello&lt;/p&gt;</p>" {
		t.Errorf("Decode(string) = %s, %v", richtext.HTML(doc), err)
	}
}

func TestDecodeAcceptsAMap(t *testing.T) {
	var input map[string]any
	_ = json.Unmarshal([]byte(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hi"}]}]}`), &input)
	doc, err := richtext.Decode(input)
	if err != nil || richtext.Text(doc) != "Hi" {
		t.Fatalf("Decode(map) = %v, %v", doc, err)
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, c := range []struct{ doc, message string }{
		{`{"type":"paragraph"}`, `must have type "doc"`},
		{`{"type":"doc","content":[{"type":"text","text":"loose"}]}`, `content[0]: "text" must be inside a paragraph or heading`},
		{`{"type":"doc","content":[{"type":"video"}]}`, `content[0]: "video" is not a rich text block`},
		{`{"type":"doc","content":[{"type":"image"}]}`, `content[0]: an image needs the ID of a media library item`},
		{`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"image","attrs":{"media":"0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b"}}]}]}`, `"image" cannot be inside a line of text`},
		{`{"type":"doc","content":[{"type":"heading","attrs":{"level":9}}]}`, `heading needs a level from 1 to 6`},
		{`{"type":"doc","content":[{"type":"bulletList","content":[{"type":"paragraph"}]}]}`, `content[0].content[0]: "paragraph" cannot be inside a list`},
		{`{"type":"doc","content":[{"type":"bulletList"}]}`, `must hold at least one list item`},
		{`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"paragraph"}]}]}`, `cannot be inside a line of text`},
		{`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"highlight"}]}]}]}`, `"highlight" is not a rich text mark`},
		{`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]}]}`, `a link must start with`},
		{`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"//evil.example"}}]}]}]}`, `a link must start with`},
		{`{"type":"doc","content":[{"type":"codeBlock","attrs":{"language":"go\"><script>"}}]}`, `language must be a short name`},
		{`[1, 2]`, `is not a JSON document`},
		{`{"type":"doc","content":[{"type":"image","attrs":{"media":"0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b","decorative":"yes"}}]}`, `decorative must be true, false or null`},
	} {
		_, err := richtext.Parse([]byte(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.message) {
			t.Errorf("Parse(%s) error = %v, want one containing %q", c.doc, err, c.message)
		}
	}
}

func TestNormalizeLimitsDepth(t *testing.T) {
	inner := `{"type":"paragraph","content":[{"type":"text","text":"deep"}]}`
	for range richtext.MaxDepth {
		inner = `{"type":"blockquote","content":[` + inner + `]}`
	}
	_, err := richtext.Parse([]byte(`{"type":"doc","content":[` + inner + `]}`))
	if err == nil || !strings.Contains(err.Error(), "levels deep") {
		t.Errorf("deep document error = %v", err)
	}
}

func TestHTML(t *testing.T) {
	doc := mustParse(t, `{"type":"doc","content":[
		{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Tom & Jerry <3"}]},
		{"type":"paragraph","content":[
			{"type":"text","text":"Hello "},
			{"type":"text","text":"world","marks":[{"type":"link","attrs":{"href":"https://example.com/?a=1&b=\"2\""}},{"type":"bold"}]},
			{"type":"hardBreak"},
			{"type":"text","text":"x","marks":[{"type":"code"},{"type":"strike"},{"type":"underline"},{"type":"italic"}]}
		]},
		{"type":"orderedList","attrs":{"start":3},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"three"}]}]}]},
		{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"dot"}]}]}]},
		{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"quoted"}]}]},
		{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"if a < b {}"}]},
		{"type":"horizontalRule"}
	]}`)
	want := `<h2>Tom &amp; Jerry &lt;3</h2>` +
		`<p>Hello <a href="https://example.com/?a=1&amp;b=&#34;2&#34;"><strong>world</strong></a><br><em><u><s><code>x</code></s></u></em></p>` +
		`<ol start="3"><li><p>three</p></li></ol>` +
		`<ul><li><p>dot</p></li></ul>` +
		`<blockquote><p>quoted</p></blockquote>` +
		`<pre><code class="language-go">if a &lt; b {}</code></pre>` +
		`<hr>`
	if got := string(richtext.HTML(doc)); got != want {
		t.Errorf("HTML\n got %s\nwant %s", got, want)
	}
	if richtext.HTML(nil) != "" {
		t.Error("HTML(nil) should be empty")
	}
}

func TestHTMLSkipsUnsafeLinksItWasHanded(t *testing.T) {
	// A document built in Go without Normalize still cannot inject a script.
	doc := &richtext.Node{Type: "doc", Content: []*richtext.Node{{Type: "paragraph", Content: []*richtext.Node{
		{Type: "text", Text: "<b>click</b>", Marks: []richtext.Mark{{Type: "link", Attrs: map[string]any{"href": "javascript:alert(1)"}}}},
	}}}}
	if got := string(richtext.HTML(doc)); got != `<p>&lt;b&gt;click&lt;/b&gt;</p>` {
		t.Errorf("HTML = %s", got)
	}
}

func TestText(t *testing.T) {
	doc := mustParse(t, `{"type":"doc","content":[
		{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Title"}]},
		{"type":"paragraph","content":[{"type":"text","text":"One"},{"type":"hardBreak"},{"type":"text","text":"two","marks":[{"type":"bold"}]}]},
		{"type":"horizontalRule"},
		{"type":"bulletList","content":[
			{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]},
			{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}
		]}
	]}`)
	if got, want := richtext.Text(doc), "Title\n\nOne\ntwo\n\na\nb"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

func TestSafeURL(t *testing.T) {
	for href, want := range map[string]bool{
		"https://example.com": true, "http://example.com/a": true, "mailto:a@example.com": true,
		"tel:+301234": true, "/about": true, "#top": true,
		"javascript:alert(1)": false, "JaVaScRiPt:alert(1)": false, "data:text/html,x": false,
		"//evil.example": false, "https://": false, "mailto:": false, "ftp://x": false, "about": false,
	} {
		if got := richtext.SafeURL(href); got != want {
			t.Errorf("SafeURL(%q) = %v, want %v", href, got, want)
		}
	}
}

func TestFromText(t *testing.T) {
	doc := richtext.FromText("First line\r\nsecond line\n\n\nNext paragraph\n")
	want := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"First line"},{"type":"hardBreak"},{"type":"text","text":"second line"}]},{"type":"paragraph","content":[{"type":"text","text":"Next paragraph"}]}]}`
	if got := encode(t, doc); got != want {
		t.Errorf("FromText\n got %s\nwant %s", got, want)
	}
	if richtext.FromText(" \n\n ") != nil {
		t.Error("FromText of blank text should be nil")
	}
}

func TestHTMLWithShowsAPresetsVariant(t *testing.T) {
	file := map[string]any{
		"url": "https://cdn.example/m/harbour.jpg", "width": float64(3000), "height": float64(2000), "alt": "A harbour",
		"variants": map[string]any{
			"content":    map[string]any{"url": "https://cdn.example/v/content.jpg", "width": float64(1200), "height": float64(800)},
			"content_2x": map[string]any{"url": "https://cdn.example/v/content_2x.jpg", "width": float64(2400), "height": float64(1600)},
			"tiny":       map[string]any{"url": "javascript:alert(1)", "width": float64(10), "height": float64(7)},
		},
	}
	doc := &richtext.Node{Type: "doc", Content: []*richtext.Node{
		{Type: "image", Attrs: map[string]any{"media": "0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b", "caption": "Quay", "file": file}},
	}}

	got := string(richtext.HTMLWith(doc, richtext.Options{ImagePreset: "content", Srcset: []string{"content", "content_2x", "tiny"}, Sizes: "(min-width: 48rem) 42rem, 100vw"}))
	want := `<figure><img src="https://cdn.example/v/content.jpg"` +
		` srcset="https://cdn.example/v/content.jpg 1200w, https://cdn.example/v/content_2x.jpg 2400w"` +
		` sizes="(min-width: 48rem) 42rem, 100vw" width="1200" height="800" alt="A harbour" loading="lazy">` +
		`<figcaption>Quay</figcaption></figure>`
	if got != want {
		t.Errorf("HTMLWith\n got %s\nwant %s", got, want)
	}

	// Without the preset (an SVG has no variants), the original.
	got = string(richtext.HTMLWith(doc, richtext.Options{ImagePreset: "missing"}))
	if !strings.Contains(got, `src="https://cdn.example/m/harbour.jpg" width="3000" height="2000"`) {
		t.Errorf("HTMLWith of a missing preset = %s", got)
	}
	// An unsafe variant URL is never written.
	if got = string(richtext.HTMLWith(doc, richtext.Options{ImagePreset: "tiny"})); got != "" {
		t.Errorf("HTMLWith of an unsafe variant = %s", got)
	}
	if got, plain := richtext.HTMLWith(doc, richtext.Options{}), richtext.HTML(doc); got != plain {
		t.Errorf("HTMLWith with no options = %s, HTML = %s", got, plain)
	}
}

// decorative: true is written as alt "" (ADR 0033, note of 2026-12-10): a
// request's empty strings arrive as null, so the admin marks a decorative
// image with it, and it is not stored.
func TestNormalizeStoresDecorativeAsEmptyAlt(t *testing.T) {
	for _, c := range []struct {
		attrs string
		alt   any
	}{
		{`"decorative":true,"alt":null`, ""},
		{`"decorative":true,"alt":"Boats"`, ""},
		{`"decorative":false,"alt":"Boats"`, "Boats"},
		{`"decorative":null,"alt":null`, nil},
		{`"alt":""`, ""},
	} {
		doc, err := richtext.Parse([]byte(`{"type":"doc","content":[{"type":"image","attrs":{"media":"0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b",` + c.attrs + `}}]}`))
		if err != nil {
			t.Fatalf("%s: %v", c.attrs, err)
		}
		attrs := doc.Content[0].Attrs
		if attrs["alt"] != c.alt {
			t.Errorf("%s: alt = %#v, want %#v", c.attrs, attrs["alt"], c.alt)
		}
		if _, kept := attrs["decorative"]; kept {
			t.Errorf("%s: decorative is stored: %v", c.attrs, attrs)
		}
	}
}

func TestImageAltReadsDecorative(t *testing.T) {
	for _, c := range []struct {
		attrs map[string]any
		alt   string
		own   bool
	}{
		{map[string]any{"alt": nil}, "", false},
		{map[string]any{"alt": "Boats"}, "Boats", true},
		{map[string]any{"alt": ""}, "", true},
		{map[string]any{"alt": nil, "decorative": true}, "", true},
		{map[string]any{"alt": "Boats", "decorative": false}, "Boats", true},
	} {
		alt, own := richtext.ImageAlt(c.attrs)
		if alt != c.alt || own != c.own {
			t.Errorf("ImageAlt(%v) = %q, %v; want %q, %v", c.attrs, alt, own, c.alt, c.own)
		}
	}
	// Rendered, a decorative image has alt="", not the library's.
	file := map[string]any{"url": "https://cdn.example/m/harbour.jpg", "alt": "A harbour"}
	doc := &richtext.Node{Type: "doc", Content: []*richtext.Node{
		{Type: "image", Attrs: map[string]any{"media": "0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b", "alt": nil, "decorative": true, "file": file}},
	}}
	if got := string(richtext.HTML(doc)); !strings.Contains(got, `alt=""`) {
		t.Errorf("HTML of a decorative image = %s", got)
	}
}
