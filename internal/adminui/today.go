package adminui

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/dashboard"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// The Today widget (ADR 0050, phase 3, note of 2026-12-15): for a
// collection with a timeline, today's day in the server's time zone, as
// the phone's agenda shows it. Who arrives (the range starts today),
// leaves (it ends today) and stays (it started before and ends after),
// and the lanes nothing takes today, such as rooms free tonight. The
// records come from the ordinary list query, so field rules, own grants
// and record authorisers apply as they do to the timeline; a record that
// leaves its lane free (a cancelled stay, the NoOverlap rule's Unless) is
// left out, as the timeline's agenda leaves it out.

const (
	// todayShown is how many rows each of the widget's lists shows; the
	// count says how many there are, and the timeline shows the rest.
	todayShown = 8
	// todayMax is how many records of the day the widget reads at most.
	todayMax = 500
)

// timelineCollection is the collection a Today widget shows, when it has
// a timeline and p may read it, or their own records of it (ADR 0043), as
// the timeline shows them.
func (h *Handlers) timelineCollection(ctx context.Context, p access.Principal, name string) *schema.Collection {
	c := h.Store.Registry().Collection(name)
	if c == nil || c.TimelineOf() == nil {
		return nil
	}
	if d, _, err := h.Store.Reach(ctx, p, access.Read, c.Name); err != nil || !d.Allowed {
		return nil
	}
	return c
}

// todayWidget is the Today widget, placed once per collection with a
// timeline.
func (h *Handlers) todayWidget() dashboard.Widget {
	return dashboard.Widget{
		ID: "today", Title: i18n.M("server.dashboard.widget.today.title"), Description: i18n.M("server.dashboard.widget.today.description"),
		Sizes: []dashboard.Size{dashboard.Medium, dashboard.Wide, dashboard.Full}, Size: dashboard.Full, Multiple: true,
		Settings: []dashboard.Setting{{
			Name: "collection", Label: i18n.M("server.dashboard.setting.collection"), Kind: dashboard.Choice, Required: true,
			Options: func(ctx context.Context, p access.Principal, _ func(i18n.Message) string) []dashboard.Option {
				var out []dashboard.Option
				for _, c := range h.Store.Registry().Collections() {
					if h.timelineCollection(ctx, p, c.Name) != nil {
						out = append(out, dashboard.Option{Value: c.Name, Label: c.Label})
					}
				}
				return out
			},
		}},
		Allowed: func(ctx context.Context, p access.Principal, s dashboard.Settings) bool {
			return h.timelineCollection(ctx, p, s.String("collection")) != nil
		},
		Load: func(ctx context.Context, p access.Principal, s dashboard.Settings) (any, error) {
			return h.today(state(ctx), p, s.String("collection"))
		},
	}
}

// todayPlacements place the Today widget first in the built-in layout for
// each collection that opens in its timeline, such as a guesthouse's
// bookings: the page its people open, so the day is what Home opens on.
func todayPlacements(collections []*schema.Collection) []dashboard.Placement {
	var out []dashboard.Placement
	for _, c := range collections {
		if c.TimelineOf() == nil || c.OpeningView() != schema.TimelineView {
			continue
		}
		id := "today-" + strings.ReplaceAll(c.Name, "_", "-")
		if len(id) > 40 {
			id = id[:40]
		}
		out = append(out, dashboard.Placement{
			ID: id, Widget: "today", Size: dashboard.Full, Settings: dashboard.Settings{"collection": c.Name},
		})
	}
	return out
}

// todaySplit is a day's records by what they do that day, and the lanes
// they take.
type todaySplit struct {
	arriving, leaving, staying []store.Record
	taken                      map[string]bool
}

// todayBounds are the two filters that find the records of day: those
// that start by its end and end after it starts. With dates, a range that
// ends on day is a departure, so it counts; with date-times, day runs
// from midnight to midnight in loc.
func todayBounds(t *schema.TimelineSpec, dateTime bool, day string, loc *time.Location) []store.Filter {
	if !dateTime {
		return []store.Filter{
			{Path: t.Start, Op: "lte", Values: []string{day}},
			{Path: t.End, Op: "gte", Values: []string{day}},
		}
	}
	start, _ := time.ParseInLocation(time.DateOnly, day, loc)
	next := time.Date(start.Year(), start.Month(), start.Day()+1, 0, 0, 0, 0, loc)
	return []store.Filter{
		{Path: t.Start, Op: "lt", Values: []string{next.Format(time.RFC3339)}},
		{Path: t.End, Op: "gt", Values: []string{start.Format(time.RFC3339)}},
	}
}

// splitToday sorts the records of day into arriving, leaving and staying,
// as the timeline's agenda does, and notes the lanes they take that day.
// frees reports a record that leaves its lane free (a cancelled stay); it
// is left out. With dates a range [start, end) takes its lane the nights
// from start to the day before end; with date-times, the days it touches
// in loc, an end at midnight belonging to the day before.
func splitToday(t *schema.TimelineSpec, dateTime bool, day string, loc *time.Location, records []store.Record, frees func(store.Record) bool) todaySplit {
	out := todaySplit{taken: map[string]bool{}}
	for _, rec := range records {
		if frees != nil && frees(rec) {
			continue
		}
		first := dayOfValue(rec[t.Start], dateTime, loc, false)
		last := dayOfValue(rec[t.End], dateTime, loc, true)
		if first == "" || last == "" {
			continue
		}
		// The days it takes its lane: [first, after).
		after := last
		if dateTime {
			after = nextDay(last)
		}
		if first <= day && day < after {
			out.taken[idOf(rec[t.Lanes])] = true
		}
		switch {
		case first == day:
			out.arriving = append(out.arriving, rec)
			if last == day {
				out.leaving = append(out.leaving, rec)
			}
		case last == day:
			out.leaving = append(out.leaving, rec)
		case first < day && day < last:
			out.staying = append(out.staying, rec)
		}
	}
	return out
}

// dayOfValue is the day ("2006-01-02") of a date, or of a date-time in
// loc; with before, the day of the instant just before it, so a range
// that ends at midnight ends the day before.
func dayOfValue(v any, dateTime bool, loc *time.Location, before bool) string {
	var at time.Time
	switch x := v.(type) {
	case time.Time:
		at = x
	case *time.Time:
		if x == nil {
			return ""
		}
		at = *x
	case string:
		if !dateTime {
			if len(x) >= 10 {
				if _, err := time.Parse(time.DateOnly, x[:10]); err == nil {
					return x[:10]
				}
			}
			return ""
		}
		t, err := time.Parse(time.RFC3339Nano, x)
		if err != nil {
			return ""
		}
		at = t
	default:
		return ""
	}
	if !dateTime {
		return at.Format(time.DateOnly)
	}
	if before {
		at = at.Add(-time.Nanosecond)
	}
	return at.In(loc).Format(time.DateOnly)
}

func nextDay(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

// mondayOf is the Monday of day's week, where the timeline starts it.
func mondayOf(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)).Format(time.DateOnly)
}

// today is the Today widget's data for the collection named, as p sees it.
func (h *Handlers) today(s *homeState, p access.Principal, name string) (any, error) {
	r, lb := s.r, s.lb
	c := h.timelineCollection(r, p, name)
	if c == nil {
		return nil, store.ErrUnknownCollection
	}
	t := c.TimelineOf()
	dateTime := c.Field(t.Start).Kind == schema.KindDateTime
	now := date.Now(r)
	loc := now.Location()
	day := now.Format(time.DateOnly)

	locale := h.contentLocale(r)
	opts := store.ListOptions{
		Filters: todayBounds(t, dateTime, day, loc), Sort: t.Start, Limit: 100,
		Draft: h.draft(r, c), Locale: locale,
	}
	var records []store.Record
	for {
		page, err := h.Store.List(r, p, c.Name, opts)
		if err != nil {
			return nil, err
		}
		records = append(records, page.Items...)
		if len(page.Items) < opts.Limit || len(records) >= todayMax || len(records) >= page.Total {
			break
		}
		opts.Offset += opts.Limit
	}
	h.fillTitles(r, c, records, locale)

	var frees func(store.Record) bool
	if o := laneOverlap(c, t); o != nil && o.Unless != nil {
		frees = func(rec store.Record) bool { return o.Unless.Holds(c.Fields, rec, nil, nil) }
	}
	split := splitToday(t, dateTime, day, loc, records, frees)

	// The lanes as the timeline has them, in its order, with the lanes of
	// the day's records it would add.
	var bars []map[string]any
	for _, rec := range records {
		bars = append(bars, map[string]any{"lane": idOf(rec[t.Lanes])})
	}
	lanes := h.lanes(r, c, t, nil, bars)
	order := map[string]int{}
	laneTitles := map[string]any{}
	for i, l := range lanes {
		id, _ := l["id"].(string)
		order[id] = i
		laneTitles[id] = l["title"]
	}
	pattern := lb.text(c.TimelineBarLabel())
	rows := func(list []store.Record) map[string]any {
		slices.SortStableFunc(list, func(a, b store.Record) int {
			return laneRank(order, idOf(a[t.Lanes])) - laneRank(order, idOf(b[t.Lanes]))
		})
		items := []map[string]any{}
		for _, rec := range list[:min(len(list), todayShown)] {
			lane := idOf(rec[t.Lanes])
			item := map[string]any{"id": rec["id"], "title": rec[c.TitleField], "lane": lane, "laneTitle": laneTitles[lane]}
			if pattern != "" {
				item["text"] = fillValues(lb, c, rec, pattern)
			}
			// A sequence field (a booking's reference, whether or not it is the
			// title) is the row's code, beside the bar's text.
			for _, f := range c.SequenceFields() {
				if rec[f.Name] != nil {
					item["code"] = rec[f.Name]
					break
				}
			}
			items = append(items, item)
		}
		return map[string]any{"count": len(list), "items": items}
	}
	// A lane whose imported calendar blocks tonight is not free either
	// (ADR 0050, calendar sync).
	blocked := map[string]bool{}
	if c.ImportsCalendars() {
		first, _ := time.ParseInLocation(time.DateOnly, day, loc)
		from, to := day, first.AddDate(0, 0, 1).Format(time.DateOnly)
		if dateTime {
			from, to = first.UTC().Format(time.RFC3339), first.AddDate(0, 0, 1).UTC().Format(time.RFC3339)
		}
		found, err := store.Blocks(r, c.Name, nil, from, to)
		if err != nil {
			return nil, err
		}
		for _, b := range found {
			blocked[b.Lane] = true
		}
	}
	free := []map[string]any{}
	freeCount := 0
	for _, l := range lanes {
		id, _ := l["id"].(string)
		if id == "" || split.taken[id] || blocked[id] || l["title"] == nil {
			continue
		}
		freeCount++
		if len(free) < todayShown {
			free = append(free, l)
		}
	}
	target := h.Store.Registry().Collection(c.Field(t.Lanes).Target)
	return map[string]any{
		"collection": c.Name, "label": lb.plural(c), "singular": lb.singular(c),
		"laneCollection": target.Name, "laneLabel": lb.singular(target),
		"day": day, "from": mondayOf(day), "dateTime": dateTime,
		"arriving": rows(split.arriving), "leaving": rows(split.leaving), "staying": rows(split.staying),
		"free": map[string]any{"count": freeCount, "items": free},
	}, nil
}

// laneRank is a lane's place in the timeline's order; a record without a
// lane comes last.
func laneRank(order map[string]int, lane string) int {
	if i, ok := order[lane]; ok {
		return i
	}
	return len(order)
}
