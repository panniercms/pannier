package feature_test

import (
	"encoding/json"
	"image/jpeg"
	"os"
	"strings"
	"testing"
)

// CREDITS.md names every demo photograph with its source, author and
// licence, as seed/media/media.json gives them; pannier:seed checks the
// licences. Each is at most 1600 px on its long edge and under 400 KB.
func TestEveryPhotographIsCredited(t *testing.T) {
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
		wantLicence := "CC0-1.0"
		if m.Source == "generated" {
			wantLicence = "Apache-2.0"
		}
		if m.Licence != wantLicence {
			t.Errorf("%s: got licence %s, want %s", m.File, m.Licence, wantLicence)
		}
		f, err := os.Open("../../seed/media/" + m.File)
		if err != nil {
			t.Error(err)
			continue
		}
		info, _ := f.Stat()
		cfg, err := jpeg.DecodeConfig(f)
		_ = f.Close()
		if err != nil {
			t.Errorf("%s: %v", m.File, err)
			continue
		}
		if max(cfg.Width, cfg.Height) > 1600 || info.Size() > 400*1024 {
			t.Errorf("%s is %d×%d px and %d bytes; at most 1600 px and 400 KB", m.File, cfg.Width, cfg.Height, info.Size())
		}
	}
}
