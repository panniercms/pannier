package pannier

import (
	"context"
	"html/template"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// The view functions every view gets (ADR 0030), rendered through
// html/template as a Laravel Go view would be.

func renderView(t *testing.T, src string, data any) (string, error) {
	t.Helper()
	g, err := New(Config{
		Collections:  []*schema.Collection{{Name: "notes", Fields: []*schema.Field{schema.Text("title")}}},
		ImagePresets: []store.ImagePreset{{Name: "card", Width: 800, Height: 450}, {Name: "card_2x", Width: 1600, Height: 900}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := template.New("view").Funcs(g.viewFuncs(context.Background())).Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	err = tmpl.Execute(&b, data)
	return b.String(), err
}

// cover is an expanded media field as a read returns it.
func cover() store.Record {
	return store.Record{
		"id": "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", "url": "https://cdn.example/m/harbour.jpg",
		"width": int64(3000), "height": int64(2000), "alt": "A harbour", "mime_type": "image/jpeg",
		"focal_point": map[string]any{"x": 0.3, "y": 0.65},
		"variants": map[string]any{
			"card":    map[string]any{"url": "https://cdn.example/v/card.jpg", "width": int64(800), "height": int64(450)},
			"card_2x": map[string]any{"url": "https://cdn.example/v/card_2x.jpg", "width": int64(1600), "height": int64(900)},
		},
	}
}

func TestViewFunctionsRenderMedia(t *testing.T) {
	got, err := renderView(t,
		`{{with .cover}}<img src="{{variant . "card"}}" srcset="{{srcset . "card" "card_2x"}}" style="object-position: {{focal .}}" alt="{{.alt}}">{{end}}`,
		store.Record{"cover": cover()})
	if err != nil {
		t.Fatal(err)
	}
	want := `<img src="https://cdn.example/v/card.jpg" srcset="https://cdn.example/v/card.jpg 800w, https://cdn.example/v/card_2x.jpg 1600w" style="object-position: 30% 65%" alt="A harbour">`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	// An empty field renders nothing, outside a with too.
	got, err = renderView(t, `<img src="{{variant .cover "card"}}">`, store.Record{"cover": nil})
	if err != nil || got != `<img src="">` {
		t.Fatalf("empty cover: %q, %v", got, err)
	}
	// A file Pannier cannot resize shows its original.
	svg := store.Record{"id": "x", "url": "https://cdn.example/m/logo.svg", "variants": nil}
	got, err = renderView(t, `{{variant . "card"}}|{{srcset . "card"}}|{{focal .}}`, svg)
	if err != nil || got != `https://cdn.example/m/logo.svg||50% 50%` {
		t.Fatalf("svg: %q, %v", got, err)
	}
}

func TestViewFunctionsFailOnMistakes(t *testing.T) {
	for src, want := range map[string]string{
		`{{variant .cover "hero"}}`:    `the image preset "hero", which does not exist; the presets are thumbnail, card, card_2x`,
		`{{srcset .cover "card" "x"}}`: `the image preset "x"`,
		`{{variant .id "card"}}`:       "expand the media field",
		`{{focal .title}}`:             "expand the media field",
		`{{richtext .body "nope"}}`:    `the image preset "nope"`,
		`{{richtext .count}}`:          "needs a rich text document, not a int",
	} {
		_, err := renderView(t, src, store.Record{"cover": cover(), "id": "0190a1b2", "title": "Hi", "count": 3})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error containing %q", src, err, want)
		}
	}
}

func TestViewFunctionsRenderRichText(t *testing.T) {
	doc := &richtext.Node{Type: "doc", Content: []*richtext.Node{
		{Type: "paragraph", Content: []*richtext.Node{{Type: "text", Text: "Tom & Jerry"}}},
		{Type: "image", Attrs: map[string]any{"media": "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", "file": cover()}},
	}}
	got, err := renderView(t, `<div>{{richtext .body}}</div>`, store.Record{"body": doc})
	if err != nil {
		t.Fatal(err)
	}
	if want := `<div><p>Tom &amp; Jerry</p><figure><img src="https://cdn.example/m/harbour.jpg" width="3000" height="2000" alt="A harbour" loading="lazy"></figure></div>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	got, err = renderView(t, `{{richtext .body "card" "card_2x"}}`, store.Record{"body": doc})
	if err != nil {
		t.Fatal(err)
	}
	if want := `<img src="https://cdn.example/v/card.jpg" srcset="https://cdn.example/v/card.jpg 800w, https://cdn.example/v/card_2x.jpg 1600w" width="800" height="450"`; !strings.Contains(got, want) {
		t.Fatalf("got %s, want it to contain %s", got, want)
	}

	// The JSON form, as a template that reads a decoded response gets it,
	// keeps its images' files.
	asJSON := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "image", "attrs": map[string]any{"media": "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", "file": cover()}},
	}}
	got, err = renderView(t, `{{richtext .body "card"}}`, store.Record{"body": asJSON})
	if err != nil || !strings.Contains(got, `src="https://cdn.example/v/card.jpg"`) {
		t.Fatalf("JSON form: %s, %v", got, err)
	}
	got, err = renderView(t, `[{{richtext .body}}]`, store.Record{"body": nil})
	if err != nil || got != "[]" {
		t.Fatalf("nil body: %q, %v", got, err)
	}
}

// A media field of a generated type is a Ref[Media]: the view functions
// take it as they take a map, expanded or empty, and ask for an expansion
// when it holds only an ID.
func TestViewFunctionsTakeTypedMedia(t *testing.T) {
	m, ok := MediaOf(cover())
	if !ok {
		t.Fatal("MediaOf(cover) failed")
	}
	type article struct {
		Cover Ref[Media]
		Empty Ref[Media]
		Bare  Ref[Media]
		Ptr   *Ref[Media]
		Body  *richtext.Node
	}
	data := article{Cover: Ref[Media]{ID: m.ID, Value: &m}, Bare: Ref[Media]{ID: "0190a1b2"}}
	got, err := renderView(t, `{{variant .Cover "card"}}|{{srcset .Cover "card"}}|{{focal .Cover}}|{{variant .Empty "card"}}|{{variant .Ptr "card"}}|{{with .Cover.Value}}{{.Alt}}{{end}}|{{richtext .Body}}`, data)
	if err != nil {
		t.Fatal(err)
	}
	if want := `https://cdn.example/v/card.jpg|https://cdn.example/v/card.jpg 800w|30% 65%|||A harbour|`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, err := renderView(t, `{{variant .Bare "card"}}`, data); err == nil || !strings.Contains(err.Error(), "expand the media field") {
		t.Fatalf("a Ref with an ID only: %v", err)
	}
}
