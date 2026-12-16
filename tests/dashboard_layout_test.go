package tests

import (
	"encoding/json"
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/webtest"
)

// The customizable dashboard (ADR 0047): each person's layout, the site's
// default, and what a person may see.

// layout is a dashboard layout as the admin sends it.
func layout(widgets ...map[string]any) map[string]any {
	return map[string]any{"version": 1, "widgets": widgets}
}

func placed(id, widget, size string, settings ...map[string]any) map[string]any {
	w := map[string]any{"id": id, "widget": widget, "size": size}
	if len(settings) > 0 {
		w["settings"] = settings[0]
	}
	return w
}

// widgetIDs returns the widgets of the layout a browser's home page shows,
// and where it comes from.
func widgetIDs(t *testing.T, b interface {
	Get(string) *webtest.Response
}, path string) (ids []string, source string) {
	t.Helper()
	b.Get(path).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("layout.widgets", func(ws []any) bool {
			for _, w := range ws {
				ids = append(ids, w.(map[string]any)["widget"].(string))
			}
			return true
		}).Where("layout.source", func(s string) bool { source = s; return true }).Etc()
	})
	return ids, source
}

func TestDashboardLayoutIsSavedPerPerson(t *testing.T) {
	client := newDraftsClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	bob := browser(t, client, "bob@example.com", "editor")

	ids, source := widgetIDs(t, ada, "/admin/")
	if source != "pannier" || len(ids) != 9 || ids[0] != "continue" {
		t.Fatalf("before any change Ada sees %v from %s, want Pannier's nine widgets", ids, source)
	}

	ada.PutJSON("/admin/dashboard", layout(
		placed("note-1", "note", "wide", map[string]any{"title": "Read me", "text": "Style guide is here.", "link": "https://example.com/style"}),
		placed("activity", "activity", "full"),
		placed("latest-1", "latest", "small", map[string]any{"collection": "authors", "count": 3}),
	)).AssertRedirect("/admin/")

	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.source", "user").
			Count("layout.widgets", 3).
			Equals("layout.widgets.0.widget", "note").
			Equals("layout.widgets.0.size", "wide").
			Equals("layout.widgets.0.settings.text", "Style guide is here.").
			Equals("layout.widgets.1.size", "full").
			Equals("layout.widgets.2.settings.collection", "authors").
			Equals("layout.widgets.2.settings.count", float64(3)).
			Equals("widgets.latest-1.data.collection", "authors").
			Has("widgets.activity.data.activity").
			Missing("widgets.pipeline").Etc()
	})

	// Bob still sees the default.
	if ids, source := widgetIDs(t, bob, "/admin/"); source != "pannier" || len(ids) != 9 {
		t.Errorf("Bob sees %v from %s, want Pannier's default", ids, source)
	}

	// Reset to default.
	ada.Delete("/admin/dashboard").AssertRedirect("/admin/")
	if ids, source := widgetIDs(t, ada, "/admin/"); source != "pannier" || len(ids) != 9 {
		t.Errorf("after reset Ada sees %v from %s, want Pannier's default", ids, source)
	}
}

func TestDashboardDefaultIsSetByWhoeverMayUpdateIt(t *testing.T) {
	client := newDraftsClient(t)
	ctx := client.Context()
	ada := browser(t, client, "ada@example.com", "admin")
	edi := browser(t, client, "edi@example.com", "editor")

	// The editor role may not set the default.
	edi.Get("/admin/?layout=default").AssertForbidden()
	edi.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("canEditDefault", false).Etc()
	})
	edi.From("/admin/").PutJSON("/admin/dashboard/default", layout(placed("note-1", "note", "small", map[string]any{"text": "Hi"}))).
		AssertRedirect("/admin/")
	if _, source := widgetIDs(t, edi, "/admin/"); source != "pannier" {
		t.Fatalf("an editor changed the default: %s", source)
	}

	// An administrator sets it.
	ada.Get("/admin/?layout=default").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.editing", "default").Equals("canEditDefault", true).Etc()
	})
	ada.PutJSON("/admin/dashboard/default", layout(
		placed("note-1", "note", "full", map[string]any{"text": "Style guide is here."}),
		placed("media", "media", "small"),
		placed("collections", "collections", "medium"),
	)).AssertRedirect("/admin/")

	// It is audited.
	n, err := db.Table("pannier_audit").WhereEq("event", "dashboard.default_saved").Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("audit events: %d, %v", n, err)
	}

	// A new person sees it; Ada, without a layout of her own, too.
	newcomer := browser(t, client, "nia@example.com", "editor")
	if ids, source := widgetIDs(t, newcomer, "/admin/"); source != "site" || fmt.Sprint(ids) != "[note media collections]" {
		t.Errorf("a new person sees %v from %s, want the site's default", ids, source)
	}

	// A role given update on @dashboard may set it too.
	client.Command("pannier:role curator --label Curator --allow *=read --allow @dashboard=update").AssertSuccessful()
	cur := browser(t, client, "cur@example.com", "curator")
	cur.PutJSON("/admin/dashboard/default", layout(placed("collections", "collections", "small"))).AssertRedirect("/admin/")
	if ids, _ := widgetIDs(t, newcomer, "/admin/"); fmt.Sprint(ids) != "[collections]" {
		t.Errorf("after the curator's change: %v", ids)
	}

	// Someone's own layout wins over the default; their reset brings it back.
	newcomer.PutJSON("/admin/dashboard", layout(placed("activity", "activity", "wide"))).AssertRedirect("/admin/")
	if ids, source := widgetIDs(t, newcomer, "/admin/"); source != "user" || fmt.Sprint(ids) != "[activity]" {
		t.Errorf("own layout: %v from %s", ids, source)
	}
	newcomer.Delete("/admin/dashboard").AssertRedirect("/admin/")
	if ids, source := widgetIDs(t, newcomer, "/admin/"); source != "site" || fmt.Sprint(ids) != "[collections]" {
		t.Errorf("after reset: %v from %s", ids, source)
	}

	// Resetting the default brings Pannier's back.
	edi.From("/admin/").Delete("/admin/dashboard/default").AssertRedirect("/admin/")
	if _, source := widgetIDs(t, newcomer, "/admin/"); source != "site" {
		t.Errorf("an editor reset the default")
	}
	ada.Delete("/admin/dashboard/default").AssertRedirect("/admin/")
	if _, source := widgetIDs(t, newcomer, "/admin/"); source != "pannier" {
		t.Errorf("after resetting the default: %s", source)
	}
}

func TestDashboardShowsOnlyWhatOneMaySee(t *testing.T) {
	client := newDraftsClient(t)
	ctx := client.Context()
	client.Command("pannier:role writer --label Writer --allow authors=read --allow @media=read").AssertSuccessful()
	wes := browser(t, client, "wes@example.com", "writer")

	// No drafts to preview: no pipeline, coming up or my drafts, neither
	// on the page nor in the gallery. Articles cannot be listed.
	gallery := map[string]bool{}
	wes.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("widgets.pipeline").Missing("widgets.coming-up").Has("widgets.media").
			Where("gallery", func(ws []any) bool {
				for _, w := range ws {
					gallery[w.(map[string]any)["id"].(string)] = true
				}
				return true
			}).
			Where("gallery", func(ws []any) bool {
				for _, w := range ws {
					w := w.(map[string]any)
					if w["id"] != "latest" {
						continue
					}
					options := w["settings"].([]any)[0].(map[string]any)["options"].([]any)
					return len(options) == 1 && options[0].(map[string]any)["value"] == "authors"
				}
				return false
			}).Etc()
	})
	for _, id := range []string{"pipeline", "coming-up", "my-drafts", "reviews", "quick-create"} {
		if gallery[id] {
			t.Errorf("the gallery offers %s to a reader of authors", id)
		}
	}
	for _, id := range []string{"media", "latest", "note", "activity", "collections"} {
		if !gallery[id] {
			t.Errorf("the gallery does not offer %s", id)
		}
	}

	// A widget one may not see cannot be saved, and is not named.
	wes.PutJSON("/admin/dashboard", layout(placed("pipeline", "pipeline", "small"))).
		AssertInvalid("widgets.0.widget").AssertJSONPath("message", "There is no widget called pipeline.")
	wes.PutJSON("/admin/dashboard", layout(placed("latest-1", "latest", "small", map[string]any{"collection": "articles"}))).
		AssertInvalid("widgets.0.settings.collection")

	// Wes saves the media card and a list of authors, then loses read on
	// the media library: the card is no longer shown, but stays saved, so
	// it comes back with the permission.
	wes.PutJSON("/admin/dashboard", layout(
		placed("media", "media", "small"),
		placed("latest-1", "latest", "medium", map[string]any{"collection": "authors"}),
	)).AssertRedirect("/admin/")
	client.Command("pannier:role writer --label Writer --allow authors=read").AssertSuccessful()
	if ids, _ := widgetIDs(t, wes, "/admin/"); fmt.Sprint(ids) != "[latest]" {
		t.Errorf("after losing media read Wes sees %v", ids)
	}
	var stored []struct {
		Layout string `db:"layout"`
	}
	if err := db.Table("pannier_dashboards").Select("layout").GetInto(ctx, &stored); err != nil || len(stored) != 1 {
		t.Fatalf("stored layouts: %v, %v", stored, err)
	}
	var kept struct{ Widgets []struct{ Widget string } }
	if err := json.Unmarshal([]byte(stored[0].Layout), &kept); err != nil || len(kept.Widgets) != 2 {
		t.Errorf("the stored layout lost the hidden widget: %s", stored[0].Layout)
	}
	// Losing read on authors hides the list too.
	client.Command("pannier:role writer --label Writer --allow articles=read").AssertSuccessful()
	if ids, _ := widgetIDs(t, wes, "/admin/"); len(ids) != 0 {
		t.Errorf("after losing authors Wes sees %v", ids)
	}
	client.Command("pannier:role writer --label Writer --allow authors=read --allow @media=read").AssertSuccessful()
	if ids, _ := widgetIDs(t, wes, "/admin/"); fmt.Sprint(ids) != "[media latest]" {
		t.Errorf("with the permissions back Wes sees %v", ids)
	}

	// Unknown widgets in a stored layout are dropped on read.
	if _, err := db.Table("pannier_dashboards").Update(ctx, db.Values{
		"layout": `{"version":1,"widgets":[{"id":"gone","widget":"retired","size":"small"},{"id":"media","widget":"media","size":"huge"}]}`,
	}); err != nil {
		t.Fatal(err)
	}
	wes.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("layout.widgets", 1).Equals("layout.widgets.0.widget", "media").
			Equals("layout.widgets.0.size", "small").Etc()
	})
}

func TestDashboardRefusesInvalidLayouts(t *testing.T) {
	client := newDraftsClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	save := func(l map[string]any) *webtest.Response { return ada.PutJSON("/admin/dashboard", l) }

	save(layout(placed("activity", "activity", "small"))).AssertInvalid("widgets.0.size")
	save(layout(placed("activity", "activity", "huge"))).AssertInvalid("widgets.0.size")
	save(layout(placed("x", "no-such-widget", "small"))).AssertInvalid("widgets.0.widget")
	save(layout(placed("a", "activity", "wide"), placed("b", "activity", "wide"))).AssertInvalid("widgets.1.widget")
	save(layout(placed("a", "note", "small", map[string]any{"text": "x"}), placed("a", "note", "small", map[string]any{"text": "y"}))).
		AssertInvalid("widgets.1.id")
	save(layout(placed("Bad ID", "activity", "wide"))).AssertInvalid("widgets.0.id")
	save(layout(placed("n", "note", "small"))).AssertInvalid("widgets.0.settings.text")
	save(layout(placed("n", "note", "small", map[string]any{"text": "x", "link": "javascript:alert(1)"}))).
		AssertInvalid("widgets.0.settings.link")
	save(layout(placed("l", "latest", "small", map[string]any{"collection": "authors", "count": 99}))).
		AssertInvalid("widgets.0.settings.count")
	save(layout(placed("l", "latest", "small"))).AssertInvalid("widgets.0.settings.collection")
	save(map[string]any{"version": 2, "widgets": []any{}}).AssertInvalid("version")

	many := []map[string]any{}
	for i := range 25 {
		many = append(many, placed(fmt.Sprintf("n%d", i), "note", "small", map[string]any{"text": "x"}))
	}
	save(layout(many...)).AssertInvalid("widgets")
	save(layout(many[:24]...)).AssertRedirect("/admin/")

	// An empty dashboard is a layout too.
	save(layout()).AssertRedirect("/admin/")
	if ids, source := widgetIDs(t, ada, "/admin/"); source != "user" || len(ids) != 0 {
		t.Errorf("an empty layout shows %v from %s", ids, source)
	}
}

func TestDashboardNewWidgetsLoadTheirData(t *testing.T) {
	client := newDraftsClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	mine := newArticle(t, ada, "My draft")
	newArticle(t, ada, "Another draft")

	ada.PutJSON("/admin/dashboard", layout(
		placed("my-drafts", "my-drafts", "small"),
		placed("quick-create", "quick-create", "medium"),
		placed("latest-1", "latest", "small", map[string]any{"collection": "articles", "count": 1}),
	)).AssertRedirect("/admin/")
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.my-drafts.data.total", float64(2)).
			Count("widgets.my-drafts.data.items", 2).
			Equals("widgets.my-drafts.data.items.1.id", mine).
			Equals("widgets.my-drafts.data.items.1.status", "draft").
			Count("widgets.quick-create.data.collections", 2).
			Equals("widgets.latest-1.data.total", float64(2)).
			Count("widgets.latest-1.data.items", 1).
			Equals("widgets.latest-1.data.items.0.title", "Another draft").Etc()
	})

	// Someone else's drafts are not theirs.
	bob := browser(t, client, "bob@example.com", "admin")
	bob.PutJSON("/admin/dashboard", layout(placed("my-drafts", "my-drafts", "small"))).AssertRedirect("/admin/")
	bob.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.my-drafts.data.total", float64(0)).Etc()
	})
}
