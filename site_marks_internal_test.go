package pannier

import (
	"testing"

	"github.com/panniercms/pannier/schema"
)

func TestCheckMarkPath(t *testing.T) {
	image := &schema.Block{Name: "gallery", Fields: []*schema.Field{
		schema.Text("heading"),
		schema.Group("images", []*schema.Field{schema.Text("caption")}),
	}}
	hero := &schema.Block{Name: "hero", Fields: []*schema.Field{schema.Text("heading")}}
	c := &schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title"),
		schema.Blocks("sections", []*schema.Block{hero, image}),
	}}
	for _, path := range [][]string{
		{"title"},
		{"sections"},
		{"sections", "k1"},
		{"sections", "k1", "heading"},
		{"sections", "k1", "images", "k2"},
		{"sections", "k1", "images", "k2", "caption"},
	} {
		if err := checkMarkPath(c, path); err != nil {
			t.Errorf("%v: %v", path, err)
		}
	}
	for _, path := range [][]string{
		{},
		{"titel"},
		{"title", "k1"},
		{"sections", "k1", "nope"},
		{"sections", "k1", "heading", "k2"},
		{"sections", "k1", "images", "k2", "nope"},
	} {
		if err := checkMarkPath(c, path); err == nil {
			t.Errorf("%v passed", path)
		}
	}
}
