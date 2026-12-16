package feature_test

import (
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"

	"github.com/panniercms/pannier/starters/studio/content"
	"github.com/panniercms/pannier/starters/studio/tests"
)

// "The studio at a glance" (content/widgets.go, ADR 0047) counts the
// published services, the team and the testimonials of the demo content,
// with its labels in English for an admin language it has none for.
func TestTheStudioAtAGlance(t *testing.T) {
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
	if !ok || len(figures) != 3 || figures[0].Label != "Published services" {
		t.Fatalf("view: %#v", view)
	}
	for i, want := range []int{5, 4, 6} {
		if n, _ := figures[i].Value.(int); n != want {
			t.Errorf("figure %d: %#v, want %d", i, figures[i], want)
		}
	}
}
