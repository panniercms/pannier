package scripts

import (
	"os"
	"path/filepath"
	"testing"
)

// Every starter has the same container image, so a fix to one reaches all,
// and trying one (scripts/check-image.sh) tries them all.
func TestStartersShareTheirImage(t *testing.T) {
	const first = "../starters/journal"
	dirs, err := filepath.Glob("../starters/*/go.mod")
	if err != nil || len(dirs) < 2 {
		t.Fatalf("starters: %v, %v", dirs, err)
	}
	for _, name := range []string{"Dockerfile", ".dockerignore", "docker/site.sh"} {
		want, err := os.ReadFile(filepath.Join(first, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, mod := range dirs {
			path := filepath.Join(filepath.Dir(mod), name)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Error(err)
			} else if string(got) != string(want) {
				t.Errorf("%s is not the same as %s's: copy it", path, first)
			}
		}
	}
}
