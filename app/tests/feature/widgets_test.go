package feature_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier"

	"app/content"
)

// The application's own dashboard widget (content/widgets.go, ADR 0047)
// lists published articles as the reader sees them, newest first.
func TestRecentlyPublishedListsWhatReadersSee(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	system := pannier.From(ctx).System("test")
	articles := system.Collection(content.Articles.Name)
	for _, title := range []string{"First", "Second"} {
		a, err := articles.Create(ctx, map[string]any{"title": title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := articles.Publish(ctx, a["id"].(string)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := articles.Create(ctx, map[string]any{"title": "A draft"}); err != nil {
		t.Fatal(err)
	}

	w := content.Widgets[0]
	if !w.Allowed(ctx, system, nil) || w.Allowed(ctx, pannier.From(ctx).Public(), nil) {
		t.Errorf("Allowed: the system may see it, a visitor may not (Public has no articles=read)")
	}
	view, err := w.Load(ctx, system, pannier.WidgetSettings{"count": 5})
	if err != nil {
		t.Fatal(err)
	}
	list, ok := view.(pannier.WidgetList)
	if !ok || len(list.Items) != 2 || list.Items[0].Title != "Second" || list.More != "All articles (2)" {
		t.Fatalf("view: %#v", view)
	}
	if !strings.HasPrefix(list.Items[0].Meta, "First published ") || !strings.HasPrefix(list.Items[0].Link, "/admin/collections/articles/") {
		t.Errorf("item: %#v", list.Items[0])
	}
}
