package tests

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
)

// Widgets an application registers in Go (ADR 0047, phase 2): checked at
// start, shown only to who may see them, each loading alone, drawn by the
// admin from a few views.

func load(v pannier.WidgetView, err error) func(context.Context, *pannier.Content, pannier.WidgetSettings) (pannier.WidgetView, error) {
	return func(context.Context, *pannier.Content, pannier.WidgetSettings) (pannier.WidgetView, error) {
		return v, err
	}
}

var someSizes = []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium}

func TestWidgetsAreCheckedAtStart(t *testing.T) {
	ok := pannier.Widget{ID: "shop.orders", Title: "Orders", Sizes: someSizes, Load: load(pannier.WidgetText{Text: "x"}, nil)}
	with := func(change func(w *pannier.Widget)) pannier.Widget {
		w := ok
		change(&w)
		return w
	}
	cases := []struct {
		name    string
		widgets []pannier.Widget
		want    string
	}{
		{"registered twice", []pannier.Widget{ok, ok}, `"shop.orders" is registered twice`},
		{"no prefix", []pannier.Widget{with(func(w *pannier.Widget) { w.ID = "orders" })}, "needs a prefix and a dot"},
		{"malformed ID", []pannier.Widget{with(func(w *pannier.Widget) { w.ID = "Shop.Orders" })}, "lowercase letters"},
		{"no title", []pannier.Widget{with(func(w *pannier.Widget) { w.Title = " " })}, "has no Title"},
		{"no sizes", []pannier.Widget{with(func(w *pannier.Widget) { w.Sizes = nil })}, "must list its sizes"},
		{"unknown size", []pannier.Widget{with(func(w *pannier.Widget) { w.Sizes = []pannier.WidgetSize{"huge"} })}, `unknown size "huge"`},
		{"default size not taken", []pannier.Widget{with(func(w *pannier.Widget) { w.Size = pannier.WidgetFull })}, "its default among them"},
		{"no Load", []pannier.Widget{with(func(w *pannier.Widget) { w.Load = nil })}, "has no Load"},
		{"choice without options", []pannier.Widget{with(func(w *pannier.Widget) {
			w.Settings = []pannier.WidgetSetting{{Name: "kind", Label: "Kind", Kind: pannier.SettingChoice}}
		})}, "has no Options"},
		{"setting named twice", []pannier.Widget{with(func(w *pannier.Widget) {
			w.Settings = []pannier.WidgetSetting{{Name: "n", Label: "N", Kind: pannier.SettingText}, {Name: "n", Label: "N", Kind: pannier.SettingText}}
		})}, `setting named "n"`},
		{"default out of range", []pannier.Widget{with(func(w *pannier.Widget) {
			w.Settings = []pannier.WidgetSetting{{Name: "count", Label: "Count", Kind: pannier.SettingNumber, Min: 1, Max: 5, Default: 9}}
		})}, "must be an int from Min to Max"},
		{"unknown kind", []pannier.Widget{with(func(w *pannier.Widget) {
			w.Settings = []pannier.WidgetSetting{{Name: "x", Label: "X", Kind: "colour"}}
		})}, `unknown Kind "colour"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := pannier.New(pannier.Config{Widgets: c.widgets})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one that says %q", err, c.want)
			}
		})
	}
	if _, err := pannier.New(pannier.Config{Widgets: []pannier.Widget{ok, with(func(w *pannier.Widget) { w.ID = "shop.stock" })}}); err != nil {
		t.Errorf("two good widgets: %v", err)
	}
}

// appWidgets are the widgets of the tests below.
func appWidgets(cfg *pannier.Config) {
	cfg.Widgets = []pannier.Widget{
		{
			ID: "test.authors", Title: "Authors now", Description: "How many authors there are.", Sizes: someSizes,
			Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
				return c.Can(ctx, access.Read, "authors")
			},
			Load: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) (pannier.WidgetView, error) {
				page, err := c.Collection("authors").Limit(1).List(ctx)
				if err != nil {
					return nil, err
				}
				return pannier.WidgetFigures{
					{Label: "Authors", Value: page.Total, Link: "/admin/collections/authors"},
					{Label: "Revenue", Value: "€1,204", Note: "made up"},
				}, nil
			},
		},
		{
			// Only for people who may read articles.
			ID: "test.secret", Title: "Secret", Sizes: someSizes,
			Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
				return c.Can(ctx, access.Read, "articles")
			},
			Load: load(pannier.WidgetText{Text: "Only for article readers."}, nil),
		},
		{
			ID: "test.list", Title: "A list", Sizes: someSizes, Multiple: true,
			Settings: []pannier.WidgetSetting{{
				Name: "kind", Label: "Kind", Kind: pannier.SettingChoice, Default: "a",
				Options: []pannier.WidgetOption{{Value: "a", Label: "First kind"}, {Value: "b", Label: "Second kind"}},
			}},
			Load: func(_ context.Context, _ *pannier.Content, s pannier.WidgetSettings) (pannier.WidgetView, error) {
				return pannier.WidgetList{Items: []pannier.WidgetItem{{Title: "Kind " + s.String("kind"), Meta: "today", Link: "https://example.com/x"}}}, nil
			},
		},
		{ID: "test.links", Title: "Links", Sizes: someSizes, Load: load(pannier.WidgetLinks{{Label: "Docs", Link: "/docs"}}, nil)},
		{ID: "test.broken", Title: "Broken", Sizes: someSizes, Load: load(nil, errors.New("the shop is down"))},
		{ID: "test.nothing", Title: "Nothing", Sizes: someSizes, Load: load(nil, nil)},
		{ID: "test.unsafe", Title: "Unsafe", Sizes: someSizes, Load: load(pannier.WidgetText{Text: "x", Link: "javascript:alert(1)"}, nil)},
		{ID: "test.panics", Title: "Panics", Sizes: someSizes, Load: func(context.Context, *pannier.Content, pannier.WidgetSettings) (pannier.WidgetView, error) {
			panic("oops")
		}},
	}
	cfg.AdminTranslations = fstest.MapFS{"el.json": {Data: []byte(`{
  "_widget.test.authors.title": "Συγγραφείς τώρα",
  "_widget.test.list.setting.kind": "Είδος",
  "_widget.test.list.setting.kind.option.b": "Δεύτερο είδος"
}`)}}
}

func galleryOf(t *testing.T, b interface {
	Get(string) *webtest.Response
}) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	b.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("gallery", func(ws []any) bool {
			for _, w := range ws {
				w := w.(map[string]any)
				out[w["id"].(string)] = w
			}
			return true
		}).Etc()
	})
	return out
}

func TestWidgetsFromGoLoadAloneAndShowTheirViews(t *testing.T) {
	client := newClientWith(t, appWidgets)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.PostJSON("/admin/collections/authors", map[string]any{"name": "Ada"})

	gallery := galleryOf(t, ada)
	if gallery["test.authors"]["title"] != "Authors now" || gallery["test.authors"]["description"] != "How many authors there are." {
		t.Errorf("the gallery shows %v", gallery["test.authors"])
	}

	ada.PutJSON("/admin/dashboard", layout(
		placed("test-authors", "test.authors", "medium"),
		placed("test-broken", "test.broken", "small"),
		placed("activity", "activity", "wide"),
		placed("test-list-1", "test.list", "small", map[string]any{"kind": "b"}),
		placed("test-links", "test.links", "small"),
		placed("test-nothing", "test.nothing", "small"),
		placed("test-unsafe", "test.unsafe", "small"),
		placed("test-panics", "test.panics", "small"),
		placed("test-secret", "test.secret", "small"),
	)).AssertRedirect("/admin/")

	failed := "This widget could not be loaded."
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.test-authors.data.view", "figures").
			Equals("widgets.test-authors.data.figures.0.label", "Authors").
			Equals("widgets.test-authors.data.figures.0.value", float64(1)).
			Equals("widgets.test-authors.data.figures.0.link", "/admin/collections/authors").
			Equals("widgets.test-authors.data.figures.1.value", "€1,204").
			Equals("widgets.test-list-1.data.view", "list").
			Equals("widgets.test-list-1.data.items.0.title", "Kind b").
			Equals("widgets.test-links.data.links.0.link", "/docs").
			Equals("widgets.test-secret.data.text", "Only for article readers.").
			// Each failure stays in its own card; the error the
			// application returned is reported, not shown.
			Equals("widgets.test-broken.error", failed).Missing("widgets.test-broken.data").
			Equals("widgets.test-nothing.error", failed).
			Equals("widgets.test-unsafe.error", failed).
			Equals("widgets.test-panics.error", failed).
			Has("widgets.activity.data.activity").Etc()
	})

	// Settings are checked as Pannier's own are.
	ada.PutJSON("/admin/dashboard", layout(placed("test-list-1", "test.list", "small", map[string]any{"kind": "c"}))).
		AssertInvalid("widgets.0.settings.kind")
	ada.PutJSON("/admin/dashboard", layout(placed("test-authors", "test.authors", "full"))).AssertInvalid("widgets.0.size")
}

func TestWidgetsFromGoShowOnlyToWhoMaySeeThem(t *testing.T) {
	client := newClientWith(t, appWidgets)
	client.Command("pannier:role writer --label Writer --allow authors=read").AssertSuccessful()
	ada := browser(t, client, "ada@example.com", "admin")
	wes := browser(t, client, "wes@example.com", "writer")

	// Not offered, and refused as if it did not exist.
	gallery := galleryOf(t, wes)
	if gallery["test.secret"] != nil || gallery["test.authors"] == nil {
		t.Errorf("the writer's gallery: secret %v, authors %v", gallery["test.secret"] != nil, gallery["test.authors"] != nil)
	}
	wes.PutJSON("/admin/dashboard", layout(placed("test-secret", "test.secret", "small"))).
		AssertInvalid("widgets.0.widget").AssertJSONPath("message", "There is no widget called test.secret.")

	// A default that holds it leaves it out for them, and does not load it.
	ada.PutJSON("/admin/dashboard/default?role=writer", layout(
		placed("test-secret", "test.secret", "small"),
		placed("test-authors", "test.authors", "small"),
	)).AssertRedirect("/admin/")
	wes.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.source", "role").Count("layout.widgets", 1).
			Equals("layout.widgets.0.widget", "test.authors").
			Missing("widgets.test-secret").Has("widgets.test-authors.data").Etc()
	})

	// Labels in the reader's language, from the application's files; a
	// label a file lacks is shown as written.
	wes.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	gallery = galleryOf(t, wes)
	if gallery["test.authors"]["title"] != "Συγγραφείς τώρα" || gallery["test.links"]["title"] != "Links" {
		t.Errorf("Greek titles: %v, %v", gallery["test.authors"]["title"], gallery["test.links"]["title"])
	}
	setting := gallery["test.list"]["settings"].([]any)[0].(map[string]any)
	options := setting["options"].([]any)
	if setting["label"] != "Είδος" || options[0].(map[string]any)["label"] != "First kind" || options[1].(map[string]any)["label"] != "Δεύτερο είδος" {
		t.Errorf("Greek setting: %v", setting)
	}
}
