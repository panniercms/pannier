package schema_test

import (
	"testing"

	"github.com/panniercms/pannier/schema"
)

func TestBlockPreview(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"/p/hero.svg":            "/p/hero.svg",
		"p/hero.svg":             "/p/hero.svg",
		"https://cdn.test/h.png": "https://cdn.test/h.png",
		"  p/h.webp ":            "/p/h.webp",
	} {
		b := &schema.Block{Name: "a", Preview: in}
		c := &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("s", []*schema.Block{b})}}
		if _, err := schema.NewRegistry(c); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := b.PreviewURL(); got != want {
			t.Errorf("PreviewURL(%q) = %q, want %q", in, got, want)
		}
	}
}
