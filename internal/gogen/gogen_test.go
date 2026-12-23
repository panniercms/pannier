package gogen_test

import (
	"bytes"
	"go/format"
	"testing"

	"github.com/panniercms/pannier/internal/fixture"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/schema"
)

// The fixture's types are generated into internal/fixture/blog, where tests
// of the local API compile and use them; this test keeps the file in step with
// the generator. After an intended change: make update-golden.
func TestTypesMatchGolden(t *testing.T) {
	out, err := gogen.Generate(fixture.Registry(), gogen.Options{Package: "blog", Routed: fixture.Routed, Menus: fixture.Menus})
	if err != nil {
		t.Fatal(err)
	}
	golden.AssertFile(t, "../fixture/blog/types_gen.go", out)
}

func TestOutputIsFormattedAndDeterministic(t *testing.T) {
	first, err := gogen.Generate(fixture.Registry(), gogen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	formatted, err := format.Source(first)
	if err != nil || !bytes.Equal(formatted, first) {
		t.Fatalf("the output is not gofmt'd (%v)", err)
	}
	if !bytes.HasPrefix(first, []byte(gogen.Header+"\n")) {
		t.Fatalf("the output does not start with %q", gogen.Header)
	}
	if !bytes.Contains(first, []byte("\npackage content\n")) {
		t.Fatal(`the package should default to "content"`)
	}
	for range 5 {
		again, _ := gogen.Generate(fixture.Registry(), gogen.Options{})
		if !bytes.Equal(again, first) {
			t.Fatal("two runs gave different output")
		}
	}
}

func TestNamesThatClashAreRenamed(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{
		Name: "things", Singular: "Thing",
		Fields: []*schema.Field{
			schema.Text("meta"),
			schema.Text("collection_name"),
			schema.URL("image_url"),
			schema.Select("size", []string{"x-large", "x large", "2"}),
			schema.Group("parts", []*schema.Field{schema.Text("key")}),
			schema.Blocks("body", []*schema.Block{{Name: "type", Fields: []*schema.Field{schema.Text("text")}}}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := gogen.Generate(reg, gogen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"MetaField string `json:\"meta\"`",
		"CollectionNameField string `json:\"collection_name\"`",
		"ImageURL string `json:\"image_url\"`",
		`ThingSizeXLarge ThingSize = "x-large"`,
		`ThingSizeXLargeField ThingSize = "x large"`,
		`ThingSize2 ThingSize = "2"`,
		"KeyField string `json:\"key\"`",
		"TypeField *TypeBlock `json:\"-\"`",
	} {
		if !bytes.Contains(squeeze(out), squeeze([]byte(want))) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
}

// squeeze collapses runs of spaces and tabs, which gofmt uses to align.
func squeeze(b []byte) []byte {
	return bytes.Join(bytes.Fields(b), []byte(" "))
}
