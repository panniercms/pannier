package schema_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

// Views beyond the table (ADR 0050, section 4) and option tones are
// checked at start, naming the collection and what is wrong.

func timelineCollections(change func(rooms, stays *schema.Collection)) []*schema.Collection {
	rooms := &schema.Collection{Name: "rooms", Fields: []*schema.Field{
		schema.Text("name", schema.Required),
		schema.Integer("sleeps"),
		schema.Integer("position"),
		schema.LongText("notes"),
		schema.RichText("about"),
	}}
	stays := &schema.Collection{Name: "stays", Kind: schema.Data, Fields: []*schema.Field{
		schema.Text("guest", schema.Required),
		schema.Relation("room", "rooms"),
		schema.Relations("rooms_too", "rooms"),
		schema.Date("check_in"),
		schema.Date("check_out"),
		schema.DateTime("starts_at"),
		schema.DateTime("ends_at"),
		schema.Integer("guests"),
		schema.Select("status", []string{"held", "confirmed", "checked_in", "cancelled"},
			schema.OptionTones(map[string]schema.Tone{"held": schema.ToneWarning, "checked_in": schema.ToneStrong})),
		schema.Select("tags", []string{"a", "b"}, schema.Many),
		schema.Text("label", schema.Localized),
		schema.JSON("meta"),
	}}
	stays.Views = []schema.View{schema.Timeline("check_in", "check_out", schema.Lanes("room"),
		schema.LaneSort("position"), schema.LaneNote("Sleeps {sleeps}"),
		schema.BarText("{guest} · {guests}"), schema.ToneBy("status"))}
	if change != nil {
		change(rooms, stays)
	}
	return []*schema.Collection{rooms, stays}
}

func TestTimelineIsValid(t *testing.T) {
	cs := timelineCollections(func(_, stays *schema.Collection) { stays.DefaultView = schema.TimelineView })
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Default: "en", Locales: []schema.Locale{{Code: "en"}, {Code: "el"}}}, cs...)
	if err != nil {
		t.Fatal(err)
	}
	stays := reg.Collection("stays")
	if tl := stays.TimelineOf(); tl == nil || tl.Lanes != "room" || tl.BarText != "{guest} · {guests}" {
		t.Fatalf("timeline = %+v", tl)
	}
	if stays.OpeningView() != schema.TimelineView || reg.Collection("rooms").OpeningView() != schema.TableView {
		t.Fatal("the opening views are wrong")
	}
	// Its texts are translated like the collection's labels.
	var keys []string
	for _, l := range stays.Labels() {
		keys = append(keys, l.Key)
	}
	for _, want := range []string{"stays._timeline.bar", "stays._timeline.laneNote"} {
		if !strings.Contains(strings.Join(keys, " "), want) {
			t.Errorf("labels lack %s: %v", want, keys)
		}
	}
	got := schema.FillPattern("{guest} · {guests} {nope}", func(f string) string { return strings.ToUpper(f) })
	if got != "GUEST · GUESTS NOPE" {
		t.Fatalf("FillPattern = %q", got)
	}
}

func TestTimelineIsChecked(t *testing.T) {
	cases := []struct {
		name   string
		change func(rooms, stays *schema.Collection)
		want   string
	}{
		{"no start", func(_, s *schema.Collection) { s.Views[0].Timeline.Start = "" }, "a timeline needs its start"},
		{"missing end", func(_, s *schema.Collection) { s.Views[0].Timeline.End = "nope" }, `its end "nope" is not a field`},
		{"mixed kinds", func(_, s *schema.Collection) { s.Views[0].Timeline.End = "ends_at" }, "both date or both date and time"},
		{"integers", func(_, s *schema.Collection) {
			s.Views[0].Timeline.Start, s.Views[0].Timeline.End = "guests", "guests"
		}, "both date or both date and time"},
		{"localized", func(_, s *schema.Collection) { s.Views[0].Timeline.Start = "label" }, "is localized"},
		{"no lanes", func(_, s *schema.Collection) { s.Views[0].Timeline.Lanes = "" }, "needs its lanes"},
		{"lanes not a relation", func(_, s *schema.Collection) { s.Views[0].Timeline.Lanes = "guest" }, "use a relation to one record"},
		{"lanes many", func(_, s *schema.Collection) { s.Views[0].Timeline.Lanes = "rooms_too" }, "use a relation to one record"},
		{"tone not a select", func(_, s *schema.Collection) { s.Views[0].Timeline.ToneBy = "guest" }, "use a select field"},
		{"tone a multi-select", func(_, s *schema.Collection) { s.Views[0].Timeline.ToneBy = "tags" }, "use a select field"},
		{"bar text unknown", func(_, s *schema.Collection) { s.Views[0].Timeline.BarText = "{nobody}" }, "{nobody}, which is not a field"},
		{"bar text a document", func(_, s *schema.Collection) { s.Views[0].Timeline.BarText = "{meta}" }, "one plain value"},
		{"lane sort unknown", func(_, s *schema.Collection) { s.Views[0].Timeline.LaneSort = "-floor" }, `lane sort "-floor" is not a field of "rooms"`},
		{"lane sort rich text", func(_, s *schema.Collection) { s.Views[0].Timeline.LaneSort = "about" }, "lanes can be ordered by"},
		{"lane note unknown", func(_, s *schema.Collection) { s.Views[0].Timeline.LaneNote = "{beds}" }, "lane note names {beds}"},
		{"two timelines", func(_, s *schema.Collection) { s.Views = append(s.Views, s.Views[0]) }, "has one timeline view"},
		{"the table", func(_, s *schema.Collection) { s.Views = append(s.Views, schema.View{Kind: schema.TableView}) }, "every collection has the table"},
		{"an unknown view", func(_, s *schema.Collection) { s.Views = []schema.View{{Kind: "board"}} }, "make views with schema.Timeline"},
		{"default not a view", func(_, s *schema.Collection) { s.Views, s.DefaultView = nil, schema.TimelineView }, `DefaultView "timeline" is not one of its views`},
		{"single", func(_, s *schema.Collection) { s.Kind, s.Single = schema.Content, true }, "a single collection holds one record"},
		{"tones on text", func(r, _ *schema.Collection) {
			r.Fields[0].Tones = map[string]schema.Tone{"x": schema.ToneDanger}
		}, "colours a select field's options, not a text field's"},
		{"tone of no option", func(_, s *schema.Collection) {
			s.Field("status").Tones = map[string]schema.Tone{"gone": schema.ToneDanger}
		}, `names "gone", which is not one of its options`},
		{"unknown tone", func(_, s *schema.Collection) {
			s.Field("status").Tones = map[string]schema.Tone{"held": "blue"}
		}, `has the tone "blue"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs := timelineCollections(c.change)
			_, err := schema.NewRegistryWith(schema.LocaleSettings{Default: "en", Locales: []schema.Locale{{Code: "en"}, {Code: "el"}}}, cs...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one that says %q", err, c.want)
			}
		})
	}
}
