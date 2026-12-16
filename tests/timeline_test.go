package tests

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// The timeline view (ADR 0050, section 4): the collection page's other
// view, part of its address, reading the records through the ordinary
// list query with the page's search and filters, and moving a record as
// an ordinary update that NoOverlap may refuse.

// cabinsApp has cabins and their sailings, shown on a timeline by cabin,
// which is the sailings' opening view.
func cabinsApp(t *testing.T) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{
			{Name: "cabins", Singular: "Cabin", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
				schema.Integer("berths"),
				schema.Integer("position"),
			}},
			{Name: "sailings", Singular: "Sailing", Kind: schema.Data, TitleField: "guest", Fields: []*schema.Field{
				schema.Text("guest", schema.Required),
				schema.Relation("cabin", "cabins", schema.Required),
				schema.Date("boards", schema.Required, schema.Indexed),
				schema.Date("leaves", schema.Required, schema.Indexed),
				schema.Integer("party"),
				schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("confirmed"),
					schema.OptionTones(map[string]schema.Tone{"confirmed": schema.ToneSuccess, "cancelled": schema.ToneDanger})),
			}, Rules: []schema.WriteRule{
				schema.NoOverlap("cabin", "boards", "leaves", schema.Unless(schema.Eq("status", "cancelled"))),
			}, Views: []schema.View{
				schema.Timeline("boards", "leaves", schema.Lanes("cabin"), schema.LaneSort("position"),
					schema.LaneNote("{berths} berths"), schema.BarText("{guest} · {party}"), schema.ToneBy("status")),
			}, DefaultView: schema.TimelineView},
		}
	}, laravel.Options{}, nil)
}

func TestTimelineInTheAdmin(t *testing.T) {
	client, g := cabinsApp(t)
	ctx := client.Context()
	sys := g.System("Test")
	cabin := func(name string, position int) string {
		t.Helper()
		r, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": name, "berths": 2, "position": position})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	sailing := func(guest, cabin, boards, leaves, status string) string {
		t.Helper()
		r, err := sys.Collection("sailings").Create(ctx, map[string]any{
			"guest": guest, "cabin": cabin, "boards": boards, "leaves": leaves, "party": 2, "status": status,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	aft, fore := cabin("Aft", 2), cabin("Fore", 1)
	ada := sailing("Ada", fore, "2027-05-18", "2027-05-20", "confirmed")
	gone := sailing("Gone", fore, "2027-05-19", "2027-05-21", "cancelled")
	// Runs into the range from before it, and out of it after.
	long := sailing("Long", aft, "2027-05-10", "2027-06-04", "confirmed")
	sailing("Later", aft, "2027-06-10", "2027-06-12", "confirmed")
	sailing("Ended", fore, "2027-05-12", "2027-05-17", "confirmed") // leaves the morning the range starts
	admin := browser(t, client, "ada@example.com", "admin")

	// The timeline is the opening view: the records whose range meets the
	// two weeks, by start, with their text, tone and whether they hold
	// their lane; the lanes in their order, with their notes.
	admin.Get("/admin/collections/sailings?from=2027-05-17").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.views", []any{"table", "timeline"}).
			Equals("collection.defaultView", "timeline").
			Equals("collection.timeline.lanes", "cabin").Equals("collection.timeline.laneLabel", "Cabin").
			Equals("collection.fields.5.tones.cancelled", "danger").
			Equals("list.view", "timeline").
			Equals("list.timeline.from", "2027-05-17").Equals("list.timeline.days", float64(14)).
			Equals("list.timeline.total", float64(3)).Equals("list.timeline.canMove", true).
			Count("list.timeline.bars", 3).
			Equals("list.timeline.bars.0.id", long).Equals("list.timeline.bars.1.id", ada).
			Equals("list.timeline.bars.1.text", "Ada · 2").Equals("list.timeline.bars.1.tone", "confirmed").
			Equals("list.timeline.bars.1.lane", fore).Equals("list.timeline.bars.1.blocks", true).
			Equals("list.timeline.bars.2.id", gone).Equals("list.timeline.bars.2.blocks", false).
			Count("list.timeline.lanes", 2).
			Equals("list.timeline.lanes.0.id", fore).Equals("list.timeline.lanes.0.title", "Fore").
			Equals("list.timeline.lanes.0.note", "2 berths").Equals("list.timeline.lanes.1.id", aft).Etc()
	})
	// The page's search and filters apply to it too; a filter on the lanes
	// keeps only those lanes.
	admin.Get("/admin/collections/sailings?from=2027-05-17&search=Ada").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.timeline.bars", 1).Equals("list.timeline.bars.0.id", ada).Etc()
	})
	admin.Get("/admin/collections/sailings?from=2027-05-17&filter[cabin]=" + aft).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.timeline.bars", 1).Count("list.timeline.lanes", 1).Equals("list.timeline.lanes.0.id", aft).Etc()
	})
	// The table is a click away, in the address.
	admin.Get("/admin/collections/sailings?view=table").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.view", "table").Missing("list.timeline").Etc()
	})
	// A collection without views has no switch.
	admin.Get("/admin/collections/cabins").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("collection.views").Equals("list.view", "table").Missing("list.timeline").Etc()
	})

	// A move is an ordinary update of the range and the lane.
	admin.PostJSON("/admin/collections/sailings/"+ada+"/timeline", map[string]any{
		"start": "2027-05-22", "end": "2027-05-24", "lane": aft,
	}).AssertStatus(422).AssertJSONPath("errors.boards.0",
		"Aft is already taken from 2027-05-10 to 2027-06-04 by Long.")
	admin.PostJSON("/admin/collections/sailings/"+ada+"/timeline", map[string]any{
		"start": "2027-05-19", "end": "2027-05-21",
	}).AssertOK().AssertJSONPath("message", "Moved Ada.").AssertJSONPath("record.start", "2027-05-19")
	rec, err := sys.Collection("sailings").Get(ctx, ada)
	if err != nil || rec["boards"] != "2027-05-19" || rec["leaves"] != "2027-05-21" || rec["cabin"] != fore {
		t.Fatalf("after the move: %v, %v", rec, err)
	}
	// Nothing else can be written this way.
	admin.PostJSON("/admin/collections/sailings/"+ada+"/timeline", map[string]any{"guest": "Eve"}).AssertStatus(400)
	admin.PostJSON("/admin/collections/cabins/"+aft+"/timeline", map[string]any{"start": "2027-05-19"}).AssertNotFound()
}

// The timeline reads through the list query, so a role that reads only
// its own records sees only their bars, and may move only those.
func TestTimelineKeepsOwnGrants(t *testing.T) {
	client, g := cabinsApp(t)
	ctx := client.Context()
	own := []access.Action{access.Own(access.Read), access.Own(access.Update)}
	makeRole(t, client, "steward", "Steward", map[string][]access.Action{"sailings": own, "cabins": {access.Read}})
	mary := makeUser(t, client, "mary@example.com", "Mary", "steward")
	sys := g.System("Test")
	c, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": "Fore", "berths": 2})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := sys.Collection("sailings").Create(ctx, map[string]any{
		"guest": "Mine", "cabin": c["id"], "boards": "2027-05-18", "leaves": "2027-05-20",
	}, store.CreateOptions{Owner: mary.ID})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := sys.Collection("sailings").Create(ctx, map[string]any{
		"guest": "Theirs", "cabin": c["id"], "boards": "2027-05-22", "leaves": "2027-05-24",
	})
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "mary@example.com", testkit.Password)
	client.Get("/admin/collections/sailings?from=2027-05-17").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.timeline.bars", 1).Equals("list.timeline.bars.0.id", mine["id"]).
			Equals("list.timeline.total", float64(1)).Equals("list.timeline.canMove", true).Etc()
	})
	client.PostJSON("/admin/collections/sailings/"+theirs["id"].(string)+"/timeline", map[string]any{"start": "2027-05-23"}).
		AssertNotFound()
}
