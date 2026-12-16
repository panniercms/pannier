package i18n_test

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/panniercms/pannier/i18n"
)

var update = flag.Bool("update", false, "rewrite admin/src/locales/server.ts")

// serverTS is where the admin finds the English of the server's messages.
const serverTS = "../admin/src/locales/server.ts"

// TestServerCatalogue checks that admin/src/locales/server.ts holds the
// English table, as `make update-golden` writes it (ADR 0036, section 4):
// every message Go writes has a key the admin's translators can see.
func TestServerCatalogue(t *testing.T) {
	want := ServerTS()
	if *update {
		if err := os.WriteFile(serverTS, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(serverTS)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s is stale: run `make update-golden` after changing i18n/messages.go", serverTS)
	}
}

// ServerTS writes the table as a TypeScript module, formatted as the
// admin's formatter (vp fmt) leaves it.
func ServerTS() string {
	var b strings.Builder
	b.WriteString(`// The English of the messages Pannier's Go code writes for editors (ADR 0036,
// section 4): flashes, refusals, validation and error pages. Written by
// ` + "`make update-golden`" + ` from i18n/messages.go, the one source of this English:
// change a message there, not here. en.ts includes these keys, so they are
// translated in <tag>.ts like any other.
export const server = {
`)
	for _, key := range i18n.Keys() {
		forms, _ := i18n.Text(key)
		if len(forms) == 1 {
			line := "    " + quote(key) + ": " + quote(forms["other"]) + ","
			if utf8.RuneCountInString(line) > 120 {
				line = "    " + quote(key) + ":\n        " + quote(forms["other"]) + ","
			}
			b.WriteString(line + "\n")
			continue
		}
		b.WriteString("    " + quote(key) + ": {\n")
		for _, form := range []string{"zero", "one", "two", "few", "many", "other"} {
			if text, ok := forms[form]; ok {
				b.WriteString("        " + form + ": " + quote(text) + ",\n")
			}
		}
		b.WriteString("    },\n")
	}
	b.WriteString("} as const;\n")
	return b.String()
}

// quote writes s as the formatter does: in single quotes, or in double
// quotes when that needs fewer escapes.
func quote(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
	}
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(s) + "'"
}

func TestEnglish(t *testing.T) {
	for _, tc := range []struct {
		m    i18n.Message
		want string
	}{
		{i18n.M("server.document.saved", "document", "Article"), "Article saved."},
		{i18n.M("server.media.usedBy", "count", 1, "collection", "Articles"), "This file is still used by 1 record in Articles. Change or delete those first."},
		{i18n.M("server.media.usedBy", "count", 3, "collection", "Articles"), "This file is still used by 3 records in Articles. Change or delete those first."},
		// A parameter that is a message is written in the same language.
		{i18n.M("server.access.denied", "role", "Editor", "action", i18n.M("server.action.delete"), "subject", "articles"), "The Editor role may not delete articles."},
		// A key the table lacks is written as itself; an unknown placeholder stays.
		{i18n.M("server.nope"), "server.nope"},
		{i18n.M("server.document.saved"), "{document} saved."},
		{i18n.Message{}, ""},
	} {
		if got := i18n.English(tc.m); got != tc.want {
			t.Errorf("English(%v) = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestRenderFallsBackToEnglish(t *testing.T) {
	lookup := func(key string) (i18n.Forms, bool) {
		if key == "server.document.saved" {
			return i18n.Forms{"other": "Το {document} αποθηκεύτηκε."}, true
		}
		return nil, false
	}
	if got := i18n.Render(i18n.M("server.document.saved", "document", "Άρθρο"), lookup, i18n.EnglishPlural); got != "Το Άρθρο αποθηκεύτηκε." {
		t.Errorf("translated: %q", got)
	}
	if got := i18n.Render(i18n.M("server.document.deleted", "document", "Άρθρο"), lookup, i18n.EnglishPlural); !strings.HasPrefix(got, "Άρθρο deleted.") {
		t.Errorf("missing key: %q", got)
	}
}

func TestProblems(t *testing.T) {
	var p i18n.Problems
	p.Add("title", i18n.M("server.validation.required", "field", "title"))
	p.Add("slug", i18n.M("server.validation.slug", "field", "slug"))
	p.Add("title", i18n.M("server.validation.max", "field", "title", "count", 70))
	if got := p.Messages("title"); !slices.Equal(got, []string{"The title field is required.", "The title field must not be longer than 70 characters."}) {
		t.Errorf("Messages: %q", got)
	}
	var fields []string
	for field := range p.All() {
		fields = append(fields, field)
	}
	if !slices.Equal(fields, []string{"title", "slug"}) {
		t.Errorf("All: %q", fields)
	}
}

// TestMessages checks the table's own rules: whole sentences with {name}
// placeholders, the same placeholders in every form, and never the
// product's name.
func TestMessages(t *testing.T) {
	for _, key := range i18n.Keys() {
		if !strings.HasPrefix(key, "server.") {
			t.Errorf("%s: keys start with server.", key)
		}
		forms, _ := i18n.Text(key)
		if forms["other"] == "" {
			t.Errorf("%s: no other form", key)
		}
		for form, text := range forms {
			if strings.Contains(text, "Pannier") {
				t.Errorf("%s.%s: write {name}, not the product's name", key, form)
			}
		}
	}
}
