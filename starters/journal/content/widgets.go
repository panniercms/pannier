package content

import (
	"context"
	"time"

	"go.laravel.com/date"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
)

// Widgets are the Journal's own widgets for the admin's Home dashboard
// (ADR 0047, phase 2): "The Journal at a glance" counts what readers can
// see. Add it from Edit dashboard, Add widget. The figures' labels are
// written here for each admin language, since Load writes them at run
// time; one missing for a language shows in English.
var Widgets = []pannier.Widget{glance}

var glance = pannier.Widget{
	ID:          "journal.glance",
	Title:       "The Journal at a glance",
	Description: "Published articles, how many are dated this month, and the authors.",
	Sizes:       []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium, pannier.WidgetWide},
	Size:        pannier.WidgetMedium,
	Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
		return c.Can(ctx, access.Read, Articles.Name) && c.Can(ctx, access.Read, Authors.Name)
	},
	Load: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) (pannier.WidgetView, error) {
		now := date.Now(ctx).UTC()
		month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		// Limit(1): only the totals are needed. Reads are the reader's
		// own, so the figures never count what they may not see.
		published, err := c.Collection(Articles.Name).Limit(1).List(ctx)
		if err != nil {
			return nil, err
		}
		recent, err := c.Collection(Articles.Name).Where("date", pannier.Gte, month.Format(time.RFC3339)).Limit(1).List(ctx)
		if err != nil {
			return nil, err
		}
		authors, err := c.Collection(Authors.Name).Limit(1).List(ctx)
		if err != nil {
			return nil, err
		}
		l := glanceLabels[i18n.LanguageOf(ctx)]
		if l == nil {
			l = glanceLabels["en"]
		}
		return pannier.WidgetFigures{
			{Label: l["published"], Value: published.Total, Link: "/admin/collections/articles"},
			{Label: l["month"], Value: recent.Total, Note: l["monthNote"]},
			{Label: l["authors"], Value: authors.Total, Link: "/admin/collections/authors"},
		}, nil
	},
}

// glanceLabels are the figures' labels, by admin language.
var glanceLabels = map[string]map[string]string{
	"en": {"published": "Published articles", "month": "This month", "monthNote": "dated this month", "authors": "Authors"},
}
