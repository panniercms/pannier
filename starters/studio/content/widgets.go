package content

import (
	"context"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
)

// Widgets are Studio's own widgets for the admin's Home dashboard (ADR
// 0047, phase 2): "The studio at a glance" counts what visitors can see.
// Add it from Edit dashboard, Add widget. The figures' labels are written
// here for each admin language, since Load writes them at run time; one
// missing for a language shows in English.
var Widgets = []pannier.Widget{glance}

var glance = pannier.Widget{
	ID:          "studio.glance",
	Title:       "The studio at a glance",
	Description: "Published services, the team and the testimonials.",
	Sizes:       []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium, pannier.WidgetWide},
	Size:        pannier.WidgetMedium,
	Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
		return c.Can(ctx, access.Read, Services.Name) && c.Can(ctx, access.Read, Team.Name) && c.Can(ctx, access.Read, Testimonials.Name)
	},
	Load: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) (pannier.WidgetView, error) {
		l := glanceLabels[i18n.LanguageOf(ctx)]
		if l == nil {
			l = glanceLabels["en"]
		}
		var figures pannier.WidgetFigures
		for _, name := range []string{Services.Name, Team.Name, Testimonials.Name} {
			// Limit(1): only the total is needed. Reads are the reader's
			// own, so the figures never count what they may not see.
			page, err := c.Collection(name).Limit(1).List(ctx)
			if err != nil {
				return nil, err
			}
			figures = append(figures, pannier.WidgetFigure{Label: l[name], Value: page.Total, Link: "/admin/collections/" + name})
		}
		return figures, nil
	},
}

// glanceLabels are the figures' labels, by admin language.
var glanceLabels = map[string]map[string]string{
	"en": {"services": "Published services", "team": "People", "testimonials": "Testimonials"},
}
