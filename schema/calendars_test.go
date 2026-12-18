package schema_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

// Calendar sync (ADR 0050): feeds and imports are options of a timeline,
// checked at start.

func TestCalendarSyncOptions(t *testing.T) {
	locales := schema.LocaleSettings{Default: "en", Locales: []schema.Locale{{Code: "en"}, {Code: "el"}}}
	overlap := schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled")))
	with := func(rules []schema.WriteRule, options ...schema.TimelineOption) []*schema.Collection {
		return timelineCollections(func(_, stays *schema.Collection) {
			stays.Fields = append(stays.Fields, schema.Email("email", schema.Private))
			stays.Rules = rules
			stays.Views = []schema.View{schema.Timeline("check_in", "check_out", append([]schema.TimelineOption{schema.Lanes("room")}, options...)...)}
		})
	}
	reg, err := schema.NewRegistryWith(locales, with([]schema.WriteRule{overlap},
		schema.CalendarFeeds(schema.FeedTitle("{guest}"), schema.FeedDescription("{guests} · {status}")), schema.CalendarImports)...)
	if err != nil {
		t.Fatal(err)
	}
	stays := reg.Collection("stays")
	if !stays.ImportsCalendars() || stays.CalendarFeedsOf().FeedRoleOf() != "viewer" || stays.LaneOverlap() == nil {
		t.Fatalf("stays: %+v", stays.TimelineOf())
	}
	for name, tc := range map[string]struct {
		cs   []*schema.Collection
		want string
	}{
		"private field": {with(nil, schema.CalendarFeeds(schema.FeedTitle("{email}"))), "a private field"},
		"unknown field": {with(nil, schema.CalendarFeeds(schema.FeedDescription("{nope}"))), "not a field"},
		"list field":    {with(nil, schema.CalendarFeeds(schema.FeedTitle("{rooms_too}"))), "one plain value"},
		"bad role":      {with(nil, schema.CalendarFeeds(schema.FeedRole("Front Desk"))), "not a role's name"},
		"no rule":       {with(nil, schema.CalendarImports), "NoOverlap"},
		"other rule": {with([]schema.WriteRule{schema.NoOverlap("guest", "check_in", "check_out")}, schema.CalendarImports),
			"NoOverlap"},
		"reserved name": {append(with(nil), &schema.Collection{Name: "calendars", Fields: []*schema.Field{schema.Text("x")}}), "calendar feeds use that name"},
		// The range and the lane are in every event (review finding 2).
		"private range": {privateField(with(nil, schema.CalendarFeeds()), "check_in"), "{check_in} in every event, but it is a private field"},
		"private lane":  {privateField(with(nil, schema.CalendarFeeds()), "room"), "{room} in every event, but it is a private field"},
	} {
		if _, err := schema.NewRegistryWith(locales, tc.cs...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// privateField makes the stays' field name private.
func privateField(cs []*schema.Collection, name string) []*schema.Collection {
	for _, c := range cs {
		if c.Name == "stays" {
			c.Field(name).Private = true
		}
	}
	return cs
}
