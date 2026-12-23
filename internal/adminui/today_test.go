package adminui

import (
	"slices"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// The Today widget's day (ADR 0050, phase 3): who arrives, leaves and
// stays, and which lanes are taken, at the day's edges and in time zones.

var todaySpec = &schema.TimelineSpec{Start: "in", End: "out", Lanes: "room"}

func stay(id, room string, in, out any, status ...string) store.Record {
	rec := store.Record{"id": id, "room": room, "in": in, "out": out, "status": "confirmed"}
	if len(status) > 0 {
		rec["status"] = status[0]
	}
	return rec
}

func ids(list []store.Record) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, r["id"].(string))
	}
	return out
}

func checkSplit(t *testing.T, got todaySplit, arriving, leaving, staying, taken []string) {
	t.Helper()
	if !slices.Equal(ids(got.arriving), arriving) {
		t.Errorf("arriving %v, want %v", ids(got.arriving), arriving)
	}
	if !slices.Equal(ids(got.leaving), leaving) {
		t.Errorf("leaving %v, want %v", ids(got.leaving), leaving)
	}
	if !slices.Equal(ids(got.staying), staying) {
		t.Errorf("staying %v, want %v", ids(got.staying), staying)
	}
	var lanes []string
	for lane := range got.taken {
		lanes = append(lanes, lane)
	}
	slices.Sort(lanes)
	if !slices.Equal(lanes, taken) {
		t.Errorf("taken %v, want %v", lanes, taken)
	}
}

func TestTodayWithDates(t *testing.T) {
	records := []store.Record{
		stay("arrives", "a", "2027-05-18", "2027-05-20"),
		stay("leaves", "b", "2027-05-15", "2027-05-18"),
		stay("stays", "c", "2027-05-16", "2027-05-21"),
		// Leaves room d in the morning and another guest takes it tonight.
		stay("out-of-d", "d", "2027-05-17", "2027-05-18"),
		stay("into-d", "d", "2027-05-18", "2027-05-19"),
		// Yesterday's and tomorrow's are not today's.
		stay("yesterday", "e", "2027-05-16", "2027-05-17"),
		stay("tomorrow", "e", "2027-05-19", "2027-05-22"),
		// A cancelled stay leaves its room free and is not listed.
		stay("cancelled", "f", "2027-05-18", "2027-05-20", "cancelled"),
	}
	frees := func(r store.Record) bool { return r["status"] == "cancelled" }
	got := splitToday(todaySpec, false, "2027-05-18", time.UTC, records, frees)
	checkSplit(t, got,
		[]string{"arrives", "into-d"},
		[]string{"leaves", "out-of-d"},
		[]string{"stays"},
		[]string{"a", "c", "d"})

	// Without a rule that frees a lane, the cancelled stay counts.
	got = splitToday(todaySpec, false, "2027-05-18", time.UTC, records, nil)
	if !slices.Contains(ids(got.arriving), "cancelled") || !got.taken["f"] {
		t.Errorf("without frees: arriving %v, taken %v", ids(got.arriving), got.taken)
	}

	// A date's day does not depend on the zone: a stay from the 18th is
	// today on the 18th in Auckland and in Honolulu alike.
	for _, zone := range []string{"Pacific/Auckland", "Pacific/Honolulu"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		got = splitToday(todaySpec, false, "2027-05-18", loc, records[:1], nil)
		checkSplit(t, got, []string{"arrives"}, []string{}, []string{}, []string{"a"})
	}
}

func TestTodayWithDateTimesFollowsTheZone(t *testing.T) {
	athens, err := time.LoadLocation("Europe/Athens") // UTC+3 in May
	if err != nil {
		t.Fatal(err)
	}
	records := []store.Record{
		// 22:30 UTC on the 17th is 01:30 on the 18th in Athens.
		stay("late", "a", "2027-05-17T22:30:00Z", "2027-05-18T02:00:00Z"),
		// Ends at Athens midnight (21:00 UTC on the 18th): it leaves on
		// the 18th, not the 19th.
		stay("to-midnight", "b", "2027-05-16T12:00:00Z", "2027-05-18T21:00:00Z"),
		// Runs through the 18th.
		stay("through", "c", "2027-05-17T08:00:00Z", "2027-05-19T08:00:00Z"),
		// 21:00 UTC on the 18th is the 19th in Athens: tomorrow.
		stay("next", "d", "2027-05-18T21:00:00Z", "2027-05-19T05:00:00Z"),
	}
	got := splitToday(todaySpec, true, "2027-05-18", athens, records, nil)
	checkSplit(t, got,
		[]string{"late"},
		[]string{"late", "to-midnight"},
		[]string{"through"},
		[]string{"a", "b", "c"})

	// In UTC the same records fall on other days.
	got = splitToday(todaySpec, true, "2027-05-18", time.UTC, records, nil)
	checkSplit(t, got,
		[]string{"next"},
		[]string{"late", "to-midnight"},
		[]string{"through"},
		[]string{"a", "b", "c", "d"})
}

func TestTodayBounds(t *testing.T) {
	got := todayBounds(todaySpec, false, "2027-05-18", time.UTC)
	if got[0].Op != "lte" || got[0].Values[0] != "2027-05-18" || got[1].Op != "gte" || got[1].Values[0] != "2027-05-18" {
		t.Errorf("dates: %+v", got)
	}
	athens, _ := time.LoadLocation("Europe/Athens")
	got = todayBounds(todaySpec, true, "2027-05-18", athens)
	if got[0].Op != "lt" || got[0].Values[0] != "2027-05-19T00:00:00+03:00" ||
		got[1].Op != "gt" || got[1].Values[0] != "2027-05-18T00:00:00+03:00" {
		t.Errorf("date-times: %+v", got)
	}
}

func TestTodayPlacements(t *testing.T) {
	timeline := schema.Timeline("in", "out", schema.Lanes("room"))
	got := todayPlacements([]*schema.Collection{
		{Name: "room_bookings", Views: []schema.View{timeline}, DefaultView: schema.TimelineView},
		// Has a timeline but opens in its table: not placed.
		{Name: "shifts", Views: []schema.View{timeline}},
		{Name: "pages"},
	})
	if len(got) != 1 || got[0].ID != "today-room-bookings" || got[0].Widget != "today" || got[0].Settings.String("collection") != "room_bookings" {
		t.Errorf("placements: %+v", got)
	}
	if mondayOf("2027-05-23") != "2027-05-17" || mondayOf("2027-05-17") != "2027-05-17" {
		t.Errorf("mondayOf: %s, %s", mondayOf("2027-05-23"), mondayOf("2027-05-17"))
	}
}
