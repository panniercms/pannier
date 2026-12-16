package content

import (
	"context"
	"fmt"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// Widgets are this application's own widgets for the admin's Home
// dashboard (ADR 0047, phase 2). The admin's tests place them.
var Widgets = []pannier.Widget{recentlyPublished}

// recentlyPublished lists the newest published articles, for people who
// may read articles: what readers of the site see, not the drafts. Its
// title, description and setting are translated in lang/<tag>.json
// ("_widget.app.published.title").
var recentlyPublished = pannier.Widget{
	ID:          "app.published",
	Title:       "Recently published",
	Description: "The newest articles readers of the site can see, with when they were published.",
	Sizes:       []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium, pannier.WidgetWide},
	Settings: []pannier.WidgetSetting{
		{Name: "count", Label: "How many", Kind: pannier.SettingNumber, Default: 5, Min: 1, Max: 10},
	},
	Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
		return c.Can(ctx, access.Read, Articles.Name)
	},
	Load: func(ctx context.Context, c *pannier.Content, s pannier.WidgetSettings) (pannier.WidgetView, error) {
		// Read as the reader, published copies only.
		page, err := c.Collection(Articles.Name).Sort("-" + schema.CreatedAtKey).Limit(s.Int("count")).List(ctx)
		if err != nil {
			return nil, err
		}
		list := pannier.WidgetList{
			Empty: "Nothing is published yet.",
			More:  fmt.Sprintf("All articles (%d)", page.Total), MoreLink: "/admin/collections/articles",
		}
		for _, a := range page.Items {
			item := pannier.WidgetItem{Title: fmt.Sprint(a["title"]), Link: fmt.Sprintf("/admin/collections/articles/%v", a["id"])}
			if at, ok := moment(a[store.FirstPublishedAtKey]); ok {
				item.Meta = "First published " + at.UTC().Format("2 January 2006")
			}
			list.Items = append(list.Items, item)
		}
		return list, nil
	},
}

// moment reads a timestamp of a record: a time, or RFC 3339 text.
func moment(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, true
	case string:
		at, err := time.Parse(time.RFC3339Nano, t)
		return at, err == nil
	}
	return time.Time{}, false
}
