package pannier

import (
	"testing"

	"github.com/panniercms/pannier/schema"
)

// A sitemap file holds fewer records the more locales a record is listed
// in, and Site.SitemapSize only lowers the number.
func TestSitemapSize(t *testing.T) {
	locales := func(n int) []schema.Locale {
		var out []schema.Locale
		for _, code := range []string{"en", "el", "de", "fr", "it", "es", "pt", "nl", "sv", "fi"}[:n] {
			out = append(out, schema.Locale{Code: code})
		}
		return out
	}
	collections := func(localized bool) []*schema.Collection {
		var options []schema.Option
		if localized {
			options = append(options, schema.Localized)
		}
		return []*schema.Collection{
			{Name: "posts", Fields: []*schema.Field{schema.Text("title", options...)}},
			{Name: "notes", Fields: []*schema.Field{schema.Text("title")}},
		}
	}
	for _, c := range []struct {
		locales, size, posts, notes int
	}{
		{0, 0, 10_000, 10_000},
		{2, 0, 10_000, 10_000},
		{10, 0, 2_000, 10_000},
		{10, 500, 500, 500},
		{1, 50_000, 10_000, 10_000},
	} {
		g, err := New(Config{Collections: collections(c.locales > 0), Locales: locales(c.locales), Site: Site{SitemapSize: c.size}})
		if err != nil {
			t.Fatal(err)
		}
		reg := g.Registry()
		if got := g.sitemapSize(reg.Collection("posts")); got != c.posts {
			t.Errorf("%d locales, size %d: localized files hold %d records, want %d", c.locales, c.size, got, c.posts)
		}
		if got := g.sitemapSize(reg.Collection("notes")); got != c.notes {
			t.Errorf("%d locales, size %d: other files hold %d records, want %d", c.locales, c.size, got, c.notes)
		}
	}
	if _, err := New(Config{Collections: collections(false), Site: Site{SitemapSize: -1}}); err == nil {
		t.Error("a negative SitemapSize is refused")
	}
	if _, err := New(Config{Collections: collections(false), Site: Site{Robots: []string{"Disallow: /a\nSitemap: https://evil.example"}}}); err == nil {
		t.Error("a Robots line with a line break is refused")
	}
}
