package schema_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

func TestIndexedRequiresACollectionColumn(t *testing.T) {
	for _, tc := range []struct {
		field *schema.Field
		want  string
	}{
		{schema.LongText("body", schema.Indexed), "bounded size"},
		{schema.RichText("body", schema.Indexed), "sortable"},
		{schema.JSON("data", schema.Indexed), "sortable"},
		{schema.Link("link", schema.Indexed), "sortable"},
		{schema.Relations("tags", "tags", schema.Indexed), "sortable"},
		{schema.Select("choices", []string{"a"}, schema.Many, schema.Indexed), "sortable"},
		{schema.Text("translation", schema.Localized, schema.Indexed), "localized"},
		{schema.Group("items", []*schema.Field{schema.Integer("size", schema.Indexed)}), "sub-field"},
		{schema.Group("items", []*schema.Field{schema.Integer("size")}, schema.Indexed), "sortable"},
		{schema.Reverse("posts", "posts", "author", schema.Indexed), "read-only"},
	} {
		c := &schema.Collection{Name: "authors", Fields: []*schema.Field{schema.Text("name"), tc.field}}
		if _, err := schema.NewRegistry(c); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want %q, got %v", tc.field.Name, tc.want, err)
		}
	}
	single := &schema.Collection{Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("name", schema.Indexed)}}
	if _, err := schema.NewRegistry(single); err == nil || !strings.Contains(err.Error(), "multiple records") {
		t.Errorf("single: %v", err)
	}
}

// CanIndex agrees with what Indexed accepts on a collection's own field.
func TestCanIndexMatchesIndexed(t *testing.T) {
	fields := []func(...schema.Option) *schema.Field{
		func(o ...schema.Option) *schema.Field { return schema.Text("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.LongText("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.RichText("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.Integer("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.Decimal("f", 2, o...) },
		func(o ...schema.Option) *schema.Field { return schema.Boolean("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.DateTime("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.JSON("f", o...) },
		func(o ...schema.Option) *schema.Field { return schema.Email("f", o...) },
		func(o ...schema.Option) *schema.Field {
			return schema.Text("f", append([]schema.Option{schema.Localized}, o...)...)
		},
	}
	for _, single := range []bool{false, true} {
		for i, field := range fields {
			plain := &schema.Collection{Name: "things", Single: single, Fields: []*schema.Field{field()}}
			indexed := &schema.Collection{Name: "things", Single: single, Fields: []*schema.Field{field(schema.Indexed)}}
			_, err := schema.NewRegistry(indexed)
			if can := plain.CanIndex(plain.Fields[0]); can != (err == nil) {
				t.Errorf("field %d, single %t: CanIndex %t, Indexed: %v", i, single, can, err)
			}
		}
	}
}
