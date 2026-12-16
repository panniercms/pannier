package pannier

import (
	"context"
	"encoding/json"
	"html/template"
	"strings"
	"testing"
)

func TestBreadcrumbsViewFunction(t *testing.T) {
	g := &Pannier{}
	// As a template sees a record decoded from JSON.
	var page map[string]any
	if err := json.Unmarshal([]byte(`{"_breadcrumbs": [
		{"id": "a", "title": "About & us", "url": "https://example.com/about-us"},
		{"id": "b", "title": "Drafts", "url": null},
		{"id": "c", "title": "Team", "url": "https://example.com/about-us/drafts/team"}]}`), &page); err != nil {
		t.Fatal(err)
	}
	tmpl := template.Must(template.New("t").Funcs(g.viewFuncs(context.Background())).
		Parse(`{{breadcrumbs ._breadcrumbs}}|{{breadcrumbs .missing}}|{{breadcrumbs ._breadcrumbs "Chemin"}}`))
	var b strings.Builder
	if err := tmpl.Execute(&b, page); err != nil {
		t.Fatal(err)
	}
	list := `<ol><li><a href="https://example.com/about-us">About &amp; us</a></li><li><span>Drafts</span></li><li><a href="https://example.com/about-us/drafts/team" aria-current="page">Team</a></li></ol></nav>`
	want := `<nav aria-label="Breadcrumb">` + list + `||<nav aria-label="Chemin">` + list
	if b.String() != want {
		t.Fatalf("got  %s\nwant %s", b.String(), want)
	}
}
