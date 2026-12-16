package redirects_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/schema"
)

func TestTheCollectionIsValid(t *testing.T) {
	if _, err := schema.NewRegistry(redirects.Collection()); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizePath(t *testing.T) {
	for in, want := range map[string]string{
		"/blog/old-post":              "/blog/old-post",
		" /blog/old-post/ ":           "/blog/old-post",
		"/":                           "/",
		"//":                          "",
		"/Café":                       "/Caf%C3%A9",
		"/caf%c3%a9":                  "/caf%C3%A9",
		"/a?b=1":                      "/a?b=1",
		"/a/?b=1#top":                 "/a?b=1",
		"https://example.com/a/b/":    "/a/b",
		"https://example.com":         "/",
		"https://example.com/a?x=1":   "/a?x=1",
		"blog":                        "",
		"mailto:someone@example.com":  "",
		"/a b":                        "",
		"/100%":                       "",
		"ftp://example.com/somewhere": "",
	} {
		got, ok := redirects.NormalizePath(in)
		if got != want || ok != (want != "") {
			t.Errorf("NormalizePath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func rule(from, match, to string) redirects.Rule {
	r, ok := redirects.RuleFrom(from, map[string]any{"from": from, "match": match, "to": to, "status": "301"})
	if !ok {
		panic("bad rule " + from)
	}
	return r
}

func TestMatch(t *testing.T) {
	table := redirects.NewTable([]redirects.Rule{
		rule("/old", "exact", "/new"),
		rule("/old?page=2", "exact", "/new/2"),
		rule("/Caf%C3%A9", "exact", "/cafe"),
		rule("/blog", "prefix", "/articles"),
		rule("/blog/2020", "prefix", "https://archive.example/2020/"),
		rule(`/items/(\d+)`, "regex", "/things/$1"),
		rule(`/items/(.*)`, "regex", "/catalogue?q=$1"),
	})
	for _, c := range []struct{ path, query, want string }{
		{"/old", "", "/new"},
		{"/old/", "", "/new"},
		{"/old", "page=2", "/new/2"},
		{"/old", "page=3", "/new"},
		{"/Café", "", "/cafe"},
		{"/blog", "", "/articles"},
		{"/blog/hello", "", "/articles/hello"},
		{"/blog/2020/hello", "", "https://archive.example/2020/hello"},
		{"/blogger", "", ""},
		{"/items/42", "", "/things/42"},
		{"/items/x/y", "", "/catalogue?q=x/y"},
		{"/nothing", "", ""},
	} {
		hit, ok := table.Match(c.path, c.query, "")
		if got := hit.Target; got != c.want || ok != (c.want != "") {
			t.Errorf("Match(%q, %q) = %q, %v; want %q", c.path, c.query, got, ok, c.want)
		}
	}
	ref, _ := redirects.RuleFrom("r", map[string]any{"from": "/docs", "match": "prefix", "to_record": "pages:1"})
	hit, ok := redirects.NewTable([]redirects.Rule{ref}).Match("/docs/install", "", "")
	if !ok || hit.Rest != "/install" || hit.Target != "" {
		t.Errorf("a prefix rule to a page = %+v, %v", hit, ok)
	}
}

func TestChain(t *testing.T) {
	rules := []redirects.Rule{rule("/a", "exact", "/b"), rule("/b", "exact", "https://example.com/c"), rule("/c", "exact", "/a")}
	table := redirects.NewTable(rules)
	site := func(to, locale string) (string, string, bool) {
		to = strings.TrimPrefix(to, "https://example.com")
		return to, locale, strings.HasPrefix(to, "/")
	}
	a := table.Exact("/a", "", "")
	if got := table.Chain(a, "", 10, site); !slices.Equal(got, []string{"/b", "/c"}) {
		t.Errorf("Chain(/a) = %v", got)
	}
}

func localized(from, match, to, locale string) redirects.Rule {
	r := rule(from, match, to)
	r.Locale = locale
	return r
}

// A rule with a locale applies to requests in that locale only, and wins
// over a rule for every locale with the same From.
func TestMatchPerLocale(t *testing.T) {
	table := redirects.NewTable([]redirects.Rule{
		rule("/about", "exact", "/about-us"),
		localized("/about", "exact", "/uber-uns", "de"),
		localized("/french", "exact", "/francais", "fr"),
		rule("/blog", "prefix", "/articles"),
		localized("/blog", "prefix", "/artikel", "de"),
		localized("/news", "prefix", "/actualites", "fr"),
		rule(`/items/(\d+)`, "regex", "/things/$1"),
		localized(`/items/(\d+)`, "regex", "/dinge/$1", "de"),
		localized(`/only/(.*)`, "regex", "/fr/$1", "fr"),
	})
	if table.Len() != 9 {
		t.Errorf("Len = %d", table.Len())
	}
	for _, c := range []struct{ path, locale, want string }{
		{"/about", "en", "/about-us"},
		{"/about", "de", "/uber-uns"},
		{"/about", "", "/about-us"},
		{"/french", "fr", "/francais"},
		{"/french", "en", ""},
		{"/blog/x", "en", "/articles/x"},
		{"/blog/x", "de", "/artikel/x"},
		{"/news/x", "fr", "/actualites/x"},
		{"/news/x", "de", ""},
		{"/items/4", "en", "/things/4"},
		{"/items/4", "de", "/dinge/4"},
		{"/only/x", "fr", "/fr/x"},
		{"/only/x", "en", ""},
	} {
		hit, ok := table.Match(c.path, "", c.locale)
		if got := hit.Target; got != c.want || ok != (c.want != "") {
			t.Errorf("Match(%q) in %q = %q, %v; want %q", c.path, c.locale, got, ok, c.want)
		}
	}
	// The order rules were given in does not matter.
	reversed := redirects.NewTable([]redirects.Rule{localized("/about", "exact", "/uber-uns", "de"), rule("/about", "exact", "/about-us")})
	if r := reversed.Exact("/about", "", "en"); r == nil || r.To != "/about-us" {
		t.Errorf("every-language rule in en = %+v", r)
	}
	if r := reversed.Exact("/about", "", "de"); r == nil || r.To != "/uber-uns" {
		t.Errorf("German rule in de = %+v", r)
	}
}

// A chain follows the rules of the locale each address is in.
func TestChainPerLocale(t *testing.T) {
	table := redirects.NewTable([]redirects.Rule{
		localized("/a", "exact", "/b", "en"),
		localized("/b", "exact", "/a", "de"),
		localized("/b", "exact", "/c", "en"),
	})
	site := func(to, locale string) (string, string, bool) { return to, locale, true }
	if got := table.Chain(table.Exact("/a", "", "en"), "en", 10, site); !slices.Equal(got, []string{"/b"}) {
		t.Errorf("Chain(/a) in en = %v", got)
	}
}

// BenchmarkMatch is ADR 0033's worst case: 100,000 exact rules and 200
// regex rules, looking up a path no rule has, which tries every regex.
func BenchmarkMatch(b *testing.B) {
	rules := make([]redirects.Rule, 0, 100_200)
	for i := range 100_000 {
		rules = append(rules, rule(fmt.Sprintf("/articles/old-post-%d", i), "exact", fmt.Sprintf("/articles/post-%d", i)))
	}
	for i := range 200 {
		rules = append(rules, rule(fmt.Sprintf(`/archive/%d/(\d+)/([a-z-]+)`, i), "regex", "/articles/$2"))
	}
	table := redirects.NewTable(rules)
	b.Run("exact", func(b *testing.B) {
		for b.Loop() {
			if _, ok := table.Match("/articles/old-post-73512", "", ""); !ok {
				b.Fatal("no match")
			}
		}
	})
	b.Run("miss", func(b *testing.B) {
		for b.Loop() {
			if _, ok := table.Match("/nothing/here/at-all", "", ""); ok {
				b.Fatal("a match")
			}
		}
	})
}

// Prefix and regex rules to a path never send a visitor to another host,
// whatever the request's path begins with (security review M2).
func TestMatchStaysOnSite(t *testing.T) {
	table := redirects.NewTable([]redirects.Rule{
		rule("/old", "prefix", "/"),
		rule("/blog", "prefix", "/articles"),
		rule(`/go/(.*)`, "regex", "/$1"),
	})
	for _, c := range []struct{ path, want string }{
		{"/old//evil.example/x", "/evil.example/x"},
		// Prefix rules copy the path escaped: these stay paths.
		{"/old/\\evil.example/x", "/%5Cevil.example/x"},
		{"/old/\t/evil.example/x", "/%09/evil.example/x"},
		{"/old/fine", "/fine"},
		{"/blog//evil.example", "/articles//evil.example"},
		{"/go//evil.example/x", "/evil.example/x"},
		{"/go/\\evil.example", "/evil.example"},
		{"/go/\\/evil.example", "/evil.example"},
		{"/go/fine", "/fine"},
	} {
		hit, ok := table.Match(c.path, "", "")
		if !ok || hit.Target != c.want {
			t.Errorf("Match(%q) = %q, %v; want %q", c.path, hit.Target, ok, c.want)
		}
	}
	for in, want := range map[string]string{
		"/x": "/x", "//evil.example": "/evil.example", "/\\evil.example": "/evil.example",
		"https://example.com//x": "https://example.com//x", "": "",
	} {
		if got := redirects.OnSite(in); got != want {
			t.Errorf("OnSite(%q) = %q, want %q", in, got, want)
		}
	}
}
