package pannier_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/store"
)

// The 0.3 final review, medium 4: a feed's role must read the fields its
// list filters and sorts on (the timeline's start and end, and a lane
// feed's lane). Making or rotating a feed for a role that may not is
// refused with a field error; a feed whose role lost them since answers
// 404, never 500. A hidden text field, such as the title, stays blank.
func TestCalendarFeedRoleMustReadItsFields(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	read := map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}
	hide := func(field string) map[string]access.FieldRules {
		return map[string]access.FieldRules{"sailings": {field: access.FieldHidden}}
	}
	f.role("purser", read, nil)
	f.role("nostart", read, hide("boards"))
	f.role("noend", read, hide("leaves"))
	f.role("nocabin", read, hide("cabin"))
	f.role("noref", read, hide("ref"))
	fore := f.cabin("Fore")
	f.sailing("Bo", fore, 3, 5, "confirmed")
	svc := g.CalendarService()

	for _, role := range []string{"nostart", "noend", "nocabin"} {
		_, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{Lane: fore, ReadsAs: role})
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || len(invalid.Errors.Messages("reads_as")) == 0 {
			t.Errorf("a lane feed reading as %s: %v; want a field error on reads_as", role, err)
		}
	}
	if n, err := countFeeds(f, fore); err != nil || n != 0 {
		t.Fatalf("Fore's feeds: %d %v; want none", n, err)
	}
	// The whole collection's feed does not filter on the lane.
	_, address := f.feed("", "nocabin")
	client.NewBrowser().Get(path(t, address)).AssertOK()
	// A hidden title is left blank, not refused.
	_, address = f.feed(fore, "noref")
	client.NewBrowser().Get(path(t, address)).AssertOK()
	if err := svc.RevokeFeed(f.ctx, f.sys, "sailings", mustFeedOf(t, f, fore)); err != nil {
		t.Fatal(err)
	}

	// A feed whose role is then made to hide the start: 404, and Rotate
	// refuses it.
	id, address := f.feed(fore, "purser")
	client.NewBrowser().Get(path(t, address)).AssertOK()
	if _, err := accounts.UpdateRole(f.ctx, f.sys, "purser", accounts.RoleInput{Label: "Purser", Permissions: read, Fields: hide("boards")}); err != nil {
		t.Fatal(err)
	}
	client.NewBrowser().Get(path(t, address)).AssertStatus(http.StatusNotFound)
	var conflict *store.ConflictError
	if _, err := svc.RotateFeed(f.ctx, f.sys, "sailings", id); !errors.As(err, &conflict) {
		t.Fatalf("rotating a feed whose role hides the start: %v; want a conflict", err)
	}
	// Given the field again, the same address works.
	if _, err := accounts.UpdateRole(f.ctx, f.sys, "purser", accounts.RoleInput{Label: "Purser", Permissions: read, Fields: map[string]access.FieldRules{}}); err != nil {
		t.Fatal(err)
	}
	client.NewBrowser().Get(path(t, address)).AssertOK()
}

func countFeeds(f *fixture, lane string) (int64, error) {
	rows, err := f.g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	if err != nil {
		return 0, err
	}
	var n int64
	for _, r := range rows.Feeds {
		if r.Lane == lane {
			n++
		}
	}
	return n, nil
}

func mustFeedOf(t *testing.T, f *fixture, lane string) string {
	t.Helper()
	rows, err := f.g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows.Feeds {
		if r.Lane == lane {
			return r.ID
		}
	}
	t.Fatalf("no feed of %s", lane)
	return ""
}

// The 0.3 final review, high 2: Calendar sync lists every lane with a feed
// or an imported calendar, however many lanes sort before it, so Rotate,
// Revoke, Fetch now and Remove stay within reach; and when the list of
// lanes is cut, it says so, and a search finds the others.
func TestCalendarSyncListsEveryConnectedLane(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	stern := f.cabin("Zz Stern")
	f.feed(stern, "purser")
	imp := f.importOn(stern, "Moorland", "https://calendar.example/stern.ics")
	for i := range 300 {
		f.cabin(fmt.Sprintf("A%03d", i))
	}
	lanes := func(page *webtest.Response) map[string]bool {
		out := map[string]bool{}
		for _, l := range page.Prop[[]any]("lanes") {
			if m, ok := l.(map[string]any); ok {
				out[m["id"].(string)] = true
			}
		}
		return out
	}
	page := f.admin.Get(f.base).AssertOK()
	if got := lanes(page); !got[stern] || len(got) != 301 {
		t.Fatalf("lanes: %d, Stern %v; want the first 300 and Stern", len(got), got[stern])
	}
	if !page.Prop[bool]("lanesCut") {
		t.Error("lanesCut: false; want the list said to be cut")
	}
	if page.Prop[string]("feeds.0.lane") != stern || page.Prop[string]("imports.0.id") != imp {
		t.Errorf("feeds %v, imports %v", page.Prop[any]("feeds"), page.Prop[any]("imports"))
	}
	// A search finds a lane past the first 300, and keeps Stern.
	page = f.admin.Get(f.base+"?q=A299").AssertOK().AssertProp("search", "A299")
	if got := lanes(page); len(got) != 2 || !got[stern] {
		t.Fatalf("lanes found by A299: %v; want A299 and Stern", got)
	}
}
