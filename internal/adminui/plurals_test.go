package adminui

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/panniercms/pannier/i18n"
)

// TestPluralRulesMatchTheBrowser checks i18n.PluralRule against
// testdata/plurals.json, written from Node's Intl.PluralRules by
// admin/scripts/plurals.mjs (ADR 0036, section 4), so a message from Go
// takes the form the admin would give it.
func TestPluralRulesMatchTheBrowser(t *testing.T) {
	data, err := os.ReadFile("testdata/plurals.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]map[string]string
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) < 14 {
		t.Fatalf("testdata/plurals.json has %d languages; run make update-golden", len(golden))
	}
	for tag, counts := range golden {
		rule := i18n.PluralRule(tag)
		for count, want := range counts {
			n, err := strconv.ParseInt(count, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if got := rule(n); got != want {
				t.Errorf("%s: %d is %q in Go, %q in the browser", tag, n, got, want)
			}
		}
	}
}
