package feature_test

import (
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"

	"github.com/panniercms/pannier/starters/journal/content"
	"github.com/panniercms/pannier/starters/journal/tests"
)

// "The Journal at a glance" (content/widgets.go, ADR 0047) counts the
// published articles and the authors of the sample content, with its
// labels in English for an admin language it has none for.
func TestTheJournalAtAGlance(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	system := pannier.From(ctx).System("test")
	w := content.Widgets[0]
	if !w.Allowed(ctx, system, nil) || w.Allowed(ctx, pannier.From(ctx).Public(), nil) {
		t.Errorf("Allowed: the system may see it, a visitor may not")
	}
	view, err := w.Load(i18n.WithLanguage(ctx, "de"), system, nil)
	if err != nil {
		t.Fatal(err)
	}
	figures, ok := view.(pannier.WidgetFigures)
	if !ok || len(figures) != 3 || figures[0].Label != "Published articles" {
		t.Fatalf("view: %#v", view)
	}
	if n, _ := figures[0].Value.(int); n == 0 {
		t.Errorf("no published articles counted: %#v", figures[0])
	}
	if n, _ := figures[2].Value.(int); n == 0 {
		t.Errorf("no authors counted: %#v", figures[2])
	}
}
