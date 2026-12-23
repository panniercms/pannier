package adminui

import (
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Views of a collection beyond the table (ADR 0050, section 4): the
// timeline. The collection page is the same page, with a Timeline | Table
// switch; the view is part of its address (view=timeline&from=2027-05-17),
// with the table's search and filters. The timeline's records come from
// the ordinary list query with the range added as two filters, so field
// rules, own grants and record authorisers apply as they do to the table,
// and a move is an ordinary update, refused by NoOverlap like any other.

const (
	// timelineDays is how many days the timeline shows.
	timelineDays = 14
	// timelineMax is how many records one range shows at most; more are
	// left out, and the page says so.
	timelineMax = 1000
	// laneMax is how many lanes the timeline shows at most.
	laneMax = 300
)

// viewOf is the view the page shows: the address's view, when the
// collection has it, else its opening view.
func viewOf(r *web.Request, c *schema.Collection) schema.ViewKind {
	switch v := schema.ViewKind(r.URL.Query().Get("view")); {
	case v == schema.TableView:
		return v
	case v != "" && c.View(v) != nil:
		return v
	}
	return c.OpeningView()
}

// describeViews adds the collection's views to its description: the kinds
// on offer, the one it opens in, and what the timeline reads.
func describeViews(lb labeller, reg *schema.Registry, c *schema.Collection, d map[string]any) {
	if len(c.Views) == 0 {
		return
	}
	kinds := []string{string(schema.TableView)}
	for _, v := range c.Views {
		kinds = append(kinds, string(v.Kind))
	}
	d["views"], d["defaultView"] = kinds, string(c.OpeningView())
	if t := c.TimelineOf(); t != nil {
		lanes := reg.Collection(c.Field(t.Lanes).Target)
		d["timeline"] = map[string]any{
			"start": t.Start, "end": t.End, "lanes": t.Lanes, "toneBy": t.ToneBy,
			"dateTime":  c.Field(t.Start).Kind == schema.KindDateTime,
			"laneLabel": lb.singular(lanes),
		}
	}
}

// timelineFrom is the first day the timeline shows: the address's from,
// or the Monday of this week.
func timelineFrom(r *web.Request) time.Time {
	if from, err := time.Parse(time.DateOnly, r.URL.Query().Get("from")); err == nil {
		return from
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
}

// timeline reads the records the timeline shows, with the page's search
// and filters (opts) and the range as two more filters, and the lanes.
func (h *Handlers) timeline(r *web.Request, c *schema.Collection, opts store.ListOptions) map[string]any {
	t := c.TimelineOf()
	lb := h.labels(r)
	from := timelineFrom(r)
	to := from.AddDate(0, 0, timelineDays)
	// Date-times are placed in the browser's zone, whose days are not
	// UTC's: the query takes a day more on each side, which covers every
	// zone, and the timeline leaves out what falls outside its days.
	dateTime := c.Field(t.Start).Kind == schema.KindDateTime
	bound := func(day time.Time, pad int) string {
		if dateTime {
			return day.AddDate(0, 0, pad).Format(time.RFC3339)
		}
		return day.Format(time.DateOnly)
	}
	// A record shows when it starts before the range ends and ends after
	// it starts, as NoOverlap compares ranges.
	opts.Filters = append(slices.Clone(opts.Filters),
		store.Filter{Path: t.Start, Op: "lt", Values: []string{bound(to, 1)}},
		store.Filter{Path: t.End, Op: "gt", Values: []string{bound(from, -1)}})
	opts.Sort = t.Start
	opts.Limit, opts.Offset = 100, 0
	var items []store.Record
	total := 0
	for {
		page, err := h.Store.List(r, principal(r), c.Name, opts)
		if err != nil {
			break
		}
		total = page.Total
		items = append(items, page.Items...)
		if len(page.Items) < opts.Limit || len(items) >= timelineMax || len(items) >= page.Total {
			break
		}
		opts.Offset += opts.Limit
	}
	if len(items) > timelineMax {
		items = items[:timelineMax]
	}
	h.fillTitles(r, c, items, opts.Locale)

	overlap := laneOverlap(c, t)
	card := cardFields(c, t)
	var titles map[string]map[string]any
	if slices.ContainsFunc(card, func(f *schema.Field) bool {
		return f.Kind == schema.KindRelation || f.Kind == schema.KindRelations
	}) {
		titles, _ = h.relationTitles(r, c, items)
	}
	bars := make([]map[string]any, 0, len(items))
	for _, item := range items {
		bar := map[string]any{
			"id": item["id"], "title": item[c.TitleField],
			"start": item[t.Start], "end": item[t.End], "lane": idOf(item[t.Lanes]),
			"blocks": overlap == nil || overlap.Unless == nil || !overlap.Unless.Holds(c.Fields, item, nil, nil),
		}
		if pattern := lb.text(c.TimelineBarLabel()); pattern != "" {
			bar["text"] = fillValues(lb, c, item, pattern)
		}
		if t.ToneBy != "" {
			bar["tone"] = item[t.ToneBy]
		}
		bar["card"] = barCard(lb, c, card, item, titles)
		bars = append(bars, bar)
	}
	update, owner, err := h.Store.Reach(r, principal(r), access.Update, c.Name)
	lanes := h.lanes(r, c, t, opts.Filters, bars)
	out := map[string]any{
		"from": from.Format(time.DateOnly), "days": timelineDays,
		"bars": bars, "total": total, "truncated": total > len(bars),
		"lanes":   lanes,
		"canMove": err == nil && (update.Allowed || owner != ""),
		// Free days start a new record (ideas #41), as the table's New
		// button does.
		"canCreate": h.Store.Can(r, principal(r), access.Create, c.Name).Allowed,
	}
	// The empty timeline offers a new lane to whoever may add one.
	if target := h.Store.Registry().Collection(c.Field(t.Lanes).Target); target != nil && !target.Single {
		out["laneCollection"] = target.Name
		out["canCreateLane"] = h.Store.Can(r, principal(r), access.Create, target.Name).Allowed
	}
	// Dates the lanes' imported calendars block (ADR 0050, calendar sync).
	h.timelineBlocks(r, c, bound(from, -1), bound(to, 1), lanes, out)
	return out
}

// cardFields are the fields a bar's card shows when it is pointed at or
// has focus: the table's columns, less the title, the lane, the start, the
// end and the tone, which the bar shows already.
func cardFields(c *schema.Collection, t *schema.TimelineSpec) []*schema.Field {
	var out []*schema.Field
	for _, name := range c.DefaultColumns() {
		f := c.Field(name)
		if f == nil || f.Kind == schema.KindMedia || slices.Contains([]string{c.TitleField, t.Lanes, t.Start, t.End, t.ToneBy}, name) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// barCard is a bar's card: each field of fields that has a value the
// person may read, by its label, written as the table writes it. The
// list query leaves out what the person may not read (private fields,
// field rules), so neither its label nor its value reaches them. A select
// sends its option, which the admin shows as a badge, and a date-time its
// instant, which the admin writes in the browser's time zone.
func barCard(lb labeller, c *schema.Collection, fields []*schema.Field, item store.Record, titles map[string]map[string]any) []map[string]any {
	out := []map[string]any{}
	format := formatFor(cmpOr(lb.format, lb.tag))
	for _, f := range fields {
		v, ok := item[f.Name]
		if !ok || v == nil || v == "" {
			continue
		}
		entry := map[string]any{"field": f.Name, "label": lb.text(c.FieldLabel(f))}
		switch f.Kind {
		case schema.KindSelect:
			s, _ := v.(string)
			entry["option"], entry["value"] = s, s
			if label, ok := lb.options(c, f)[s]; ok {
				entry["value"] = label
			}
		case schema.KindMultiSelect:
			var names []string
			labels := lb.options(c, f)
			for _, s := range linkedIDs(v) {
				names = append(names, cmpOr(labels[s], s))
			}
			if len(names) == 0 {
				continue
			}
			entry["value"] = strings.Join(names, ", ")
		case schema.KindBoolean:
			entry["value"] = fillValues(lb, c, item, "{"+f.Name+"}")
		case schema.KindInteger, schema.KindDecimal:
			digits := fillValues(lb, c, item, "{"+f.Name+"}")
			places := 0
			if f.Kind == schema.KindDecimal {
				places = f.Places
			}
			entry["value"] = format.Number(digits, places)
		case schema.KindDate:
			s, _ := v.(string)
			entry["value"] = format.Day(s)
		case schema.KindDateTime:
			entry["instant"], entry["value"] = rangeValue(v), rangeValue(v)
		case schema.KindRelation, schema.KindRelations:
			var names []string
			for _, id := range linkedIDs(v) {
				if title, ok := titles[f.Name][id]; ok && title != nil {
					names = append(names, fmt.Sprint(title))
				}
			}
			if len(names) == 0 {
				continue
			}
			entry["value"] = strings.Join(names, ", ")
		default:
			entry["value"] = fillValues(lb, c, item, "{"+f.Name+"}")
		}
		out = append(out, entry)
	}
	return out
}

// rangeValue is a date-time as the API sends it, in UTC.
func rangeValue(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339)
	}
	return fmt.Sprint(v)
}

// laneOverlap is the collection's NoOverlap rule on the timeline's lanes
// and range, whose Unless says which records leave a lane free (a
// cancelled booking), or nil.
func laneOverlap(c *schema.Collection, t *schema.TimelineSpec) *schema.Overlap {
	for _, rule := range c.Rules {
		if o := rule.Overlap(); o != nil && o.Group == t.Lanes && o.Start == t.Start && o.End == t.End {
			return o
		}
	}
	return nil
}

// lanes are the timeline's lanes: the records of the lanes' collection the
// person may read, in LaneSort's order, each with its note; only those a
// filter on the lanes field names; and any lane a bar is in that the list
// left out. A person who may not read the lanes' collection sees the lanes
// of the bars, by title.
func (h *Handlers) lanes(r *web.Request, c *schema.Collection, t *schema.TimelineSpec, filters []store.Filter, bars []map[string]any) []map[string]any {
	out, _ := h.lanesMatching(r, c, t, filters, bars, "")
	return out
}

// lanesMatching is lanes, of those whose title search matches when it is
// not "", and whether the list stopped at laneMax.
func (h *Handlers) lanesMatching(r *web.Request, c *schema.Collection, t *schema.TimelineSpec, filters []store.Filter, bars []map[string]any, search string) ([]map[string]any, bool) {
	lb := h.labels(r)
	target := h.Store.Registry().Collection(c.Field(t.Lanes).Target)
	locale := h.contentLocale(r)
	only := map[string]bool{}
	for _, f := range filters {
		if f.Path == t.Lanes && (f.Op == "" || f.Op == "eq" || f.Op == "in") {
			for _, v := range f.Values {
				only[v] = true
			}
		}
	}
	note := lb.text(c.TimelineLaneLabel())
	out := []map[string]any{}
	seen := map[string]bool{}
	add := func(rec store.Record) {
		id := idOf(rec["id"])
		if id == "" || seen[id] || (len(only) > 0 && !only[id]) {
			return
		}
		seen[id] = true
		lane := map[string]any{"id": id, "title": rec[target.TitleField]}
		if note != "" {
			lane["note"] = fillValues(lb, target, rec, note)
		}
		out = append(out, lane)
	}
	opts := store.ListOptions{Limit: 100, Sort: cmpOr(t.LaneSort, target.TitleField), Draft: h.draft(r, target), Locale: locale, Search: search}
	cut := false
	for {
		if len(out) >= laneMax {
			cut = true
			break
		}
		page, err := h.Store.List(r, principal(r), target.Name, opts)
		if err != nil {
			// Never a short list that looks whole: the page says the lanes
			// were cut, and the cause is in the server's log.
			laravel.Report(r, err)
			cut = true
			break
		}
		h.fillTitles(r, target, page.Items, locale)
		for _, rec := range page.Items {
			add(rec)
		}
		if len(page.Items) < opts.Limit {
			break
		}
		opts.Offset += opts.Limit
	}
	for _, bar := range bars {
		id, _ := bar["lane"].(string)
		if id == "" || seen[id] {
			continue
		}
		if rec, err := h.Store.Get(r, principal(r), target.Name, id, store.ReadOptions{Draft: h.draftOf(r, target, id), Locale: locale}); err == nil {
			add(rec)
			continue
		}
		seen[id] = true
		out = append(out, map[string]any{"id": id, "title": nil})
	}
	return out, cut
}

// fillValues fills a pattern's {field} from rec: a select's option by its
// label, a boolean as yes or no, and other values as they are stored.
func fillValues(lb labeller, c *schema.Collection, rec store.Record, pattern string) string {
	return schema.FillPattern(pattern, func(name string) string {
		f, v := c.Field(name), rec[name]
		if f == nil || v == nil {
			return ""
		}
		switch f.Kind {
		case schema.KindSelect:
			if s, ok := v.(string); ok {
				if label, ok := lb.options(c, f)[s]; ok {
					return label
				}
			}
		case schema.KindBoolean:
			if v == true {
				return lb.message(i18n.M("server.forms.yes"))
			}
			return lb.message(i18n.M("server.forms.no"))
		}
		switch v := v.(type) {
		case string:
			return v
		case int64:
			return strconv.FormatInt(v, 10)
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case *big.Rat:
			return v.FloatString(f.Places)
		case fmt.Stringer:
			return v.String()
		}
		return fmt.Sprint(v)
	})
}

// idOf is a relation's ID, as stored or expanded.
func idOf(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		id, _ := v["id"].(string)
		return id
	}
	return ""
}

// timelineInput is a move of a timeline's bar: its new start, end and
// lane, each left empty when it does not change.
type timelineInput struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Lane  string `json:"lane"`
}

// timelineMove moves a record on the timeline: an ordinary update of its
// start, end and lane fields and nothing else, so permissions, field
// rules, validation, rules such as NoOverlap and history apply. It answers
// as a record action does: a message, or the refusal with field errors.
func (h *Handlers) timelineMove(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || c.TimelineOf() == nil {
		return web.Abort(http.StatusNotFound)
	}
	t := c.TimelineOf()
	in, err := jsonbody.Decode[timelineInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	values := map[string]any{}
	for field, v := range map[string]string{t.Start: in.Start, t.End: in.End, t.Lanes: in.Lane} {
		if v = strings.TrimSpace(v); v != "" {
			values[field] = v
		}
	}
	if len(values) == 0 {
		return web.Abort(http.StatusBadRequest)
	}
	rec, err := h.Store.Update(r, principal(r), c.Name, r.PathValue("id"), values)
	if err != nil {
		return h.actionRefused(r, err)
	}
	return web.JSON(map[string]any{
		"message": h.text(r, i18n.M("server.timeline.moved", "title", fmt.Sprint(rec[c.TitleField]))),
		"record": map[string]any{
			"id": rec["id"], "start": rec[t.Start], "end": rec[t.End], "lane": idOf(rec[t.Lanes]),
		},
	})
}
