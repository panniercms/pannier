package schema_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

// A collection may name one of the icons Pannier supports; another name is
// refused when the collection is registered, with a hint when it is
// lucide's component name rather than its kebab-case one.
func TestCollectionIcon(t *testing.T) {
	ok := (&schema.Collection{Name: "episodes", Fields: []*schema.Field{schema.Text("title")}}).WithIcon("mic")
	if _, err := schema.NewRegistry(ok); err != nil {
		t.Fatalf("a supported icon: %v", err)
	}
	if ok.Icon != "mic" {
		t.Fatalf("WithIcon: Icon = %q", ok.Icon)
	}
	for icon, want := range map[string]string{
		"spaceship": `collection "episodes": Icon "spaceship" is not one Pannier supports; see docs/admin-layout.md#icons for the list`,
		"MapPin":    `Icon "MapPin" is not one Pannier supports; did you mean "map-pin"?`,
		"map_pin":   `did you mean "map-pin"?`,
		"calendar":  `did you mean "calendar-days"?`,
		"user":      `did you mean "user-round"?`,
		"Tickets":   `did you mean "ticket"?`,
		"home":      `did you mean "house"?`,
	} {
		c := &schema.Collection{Name: "episodes", Icon: icon, Fields: []*schema.Field{schema.Text("title")}}
		if _, err := schema.NewRegistry(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Icon %q: got %v, want %q", icon, err, want)
		}
	}
}

// The admin ships exactly the icons schema.Icons lists, so every name a
// developer may choose draws, and the bundle carries no icon nobody can.
func TestIconsMatchTheAdmin(t *testing.T) {
	src, err := os.ReadFile("../admin/src/lib/collectionIcon.ts")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)export const icons[^{]*\{(.*?)\n\};`).FindSubmatch(src)
	if block == nil {
		t.Fatal("collectionIcon.ts: no `export const icons = {…};`")
	}
	var admin []string
	for _, m := range regexp.MustCompile(`(?m)^\s+'?([a-z0-9-]+)'?:`).FindAllSubmatch(block[1], -1) {
		admin = append(admin, string(m[1]))
	}
	want := slices.Clone(schema.Icons)
	slices.Sort(want)
	slices.Sort(admin)
	if !slices.Equal(admin, want) {
		t.Fatalf("admin icons %v\nschema.Icons %v", admin, want)
	}
	if len(slices.Compact(slices.Clone(want))) != len(want) {
		t.Fatal("schema.Icons names an icon twice")
	}
}

// The admin ships exactly the icons schema.ActionIcons lists.
func TestActionIconsMatchTheAdmin(t *testing.T) {
	src, err := os.ReadFile("../admin/src/lib/actionIcon.ts")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)export const actionIcons[^{]*\{(.*?)\n\};`).FindSubmatch(src)
	if block == nil {
		t.Fatal("actionIcon.ts: no `export const actionIcons = {…};`")
	}
	var admin []string
	for _, m := range regexp.MustCompile(`(?m)^\s+'?([a-z0-9-]+)'?:`).FindAllSubmatch(block[1], -1) {
		admin = append(admin, string(m[1]))
	}
	want := slices.Clone(schema.ActionIcons)
	slices.Sort(want)
	slices.Sort(admin)
	if !slices.Equal(admin, want) {
		t.Fatalf("admin action icons %v\nschema.ActionIcons %v", admin, want)
	}
}
