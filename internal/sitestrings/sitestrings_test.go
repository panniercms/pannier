package sitestrings

import (
	"slices"
	"testing"
)

func TestPlaceholders(t *testing.T) {
	if got := Placeholders("Page {page} of {pages}, {page} again, {not a name} and {}"); !slices.Equal(got, []string{"page", "pages"}) {
		t.Errorf("Placeholders = %v", got)
	}
	for _, c := range []struct {
		source, translation string
		missing, unknown    []string
	}{
		{"By {author}", "Par {author}", nil, nil},
		{"By {author}", "Par {writer}", []string{"author"}, []string{"writer"}},
		{"Page {page} of {pages}", "Page {page}", []string{"pages"}, nil},
		{"Read more", "Lire la suite {count}", nil, []string{"count"}},
		{"By {author}", "", nil, nil},
	} {
		missing, unknown := PlaceholderProblems(c.source, c.translation)
		if !slices.Equal(missing, c.missing) || !slices.Equal(unknown, c.unknown) {
			t.Errorf("%q → %q: missing %v, unknown %v", c.source, c.translation, missing, unknown)
		}
	}
	if Hash("a") == Hash("b") || len(Hash("")) != 64 {
		t.Error("Hash")
	}
}
