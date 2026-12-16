package feature_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CREDITS.md names every demo image with its source, author and licence,
// as seed/media/media.json gives them; pannier:seed checks the licences.
func TestEveryImageIsCredited(t *testing.T) {
	data, err := os.ReadFile("../../seed/media/media.json")
	if err != nil {
		t.Skip("no demo content in seed/")
	}
	var media []struct{ File, Source, Author, Licence string }
	if err := json.Unmarshal(data, &media); err != nil {
		t.Fatal(err)
	}
	credits, err := os.ReadFile("../../CREDITS.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range media {
		for _, want := range []string{m.File, m.Source, m.Author, m.Licence} {
			if want == "" || !strings.Contains(string(credits), want) {
				t.Errorf("CREDITS.md does not give %q for %s", want, m.File)
			}
		}
		if m.Source != "generated" || m.Licence != "Apache-2.0" {
			t.Errorf("%s: expected generated artwork under Apache-2.0", m.File)
		}
		if _, err := os.Stat("../../seed/media/" + m.File); err != nil {
			t.Error(err)
		}
	}
}

// CREDITS.md names every font in public/fonts, and each font has its
// licence beside it (SIL OFL 1.1 asks for the text to travel with it).
func TestEveryFontIsCreditedWithItsLicence(t *testing.T) {
	credits, err := os.ReadFile("../../CREDITS.md")
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := filepath.Glob("../../public/fonts/*.woff2")
	if err != nil || len(fonts) == 0 {
		t.Fatalf("no fonts in public/fonts: %v", err)
	}
	for _, f := range fonts {
		name := filepath.Base(f)
		if !strings.Contains(string(credits), name) {
			t.Errorf("CREDITS.md does not name %s", name)
		}
		family, _, _ := strings.Cut(name, "-")
		licence, err := os.ReadFile("../../public/fonts/" + family + "-OFL.txt")
		if err != nil || !strings.Contains(string(licence), "SIL Open Font License, Version 1.1") {
			t.Errorf("%s has no OFL text beside it (%s-OFL.txt): %v", name, family, err)
		}
	}
}
