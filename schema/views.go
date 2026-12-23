package schema

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// Views of a collection beyond the table, and the tones of select options
// (ADR 0050, section 4; docs/applications.md#views). A view shows the same
// records as the table, read through the same list query, so filters,
// field rules, own grants and record authorisers apply unchanged. Each is
// a general building block: a timeline shows bookings by room, events by
// venue or shifts by person alike.

// ViewKind names a view of a collection's records.
type ViewKind string

const (
	// TableView is the table every collection has.
	TableView ViewKind = "table"
	// TimelineView shows records as bars from a start to an end date,
	// in lanes, with days across (Timeline).
	TimelineView ViewKind = "timeline"
)

// View is a way the admin shows a collection's records besides the table.
// Make one with Timeline and list it in Collection.Views.
type View struct {
	// Kind is the view's kind.
	Kind ViewKind
	// Timeline describes a timeline view; nil for other kinds.
	Timeline *TimelineSpec
}

// TimelineSpec is a timeline view's description.
type TimelineSpec struct {
	// Start and End name the fields of each record's range [Start, End):
	// both dates or both date-times. With dates a bar covers the days from
	// Start up to the day before End, the nights of a stay.
	Start, End string
	// Lanes names the relation field whose record is a bar's lane, such
	// as a booking's room. The lanes are the related collection's records
	// the person may read.
	Lanes string
	// LaneSort orders the lanes by a field of the related collection, as
	// the list query's sort does ("position", "-name"); empty orders them
	// by its title.
	LaneSort string
	// LaneNote is a lane's second line, filled from the related record,
	// such as "Sleeps {sleeps}". Translated under
	// "<collection>._timeline.laneNote".
	LaneNote string
	// BarText is what a bar says, filled from the record, such as
	// "{guest_name} · {guests}"; the title follows on a second line.
	// Empty shows the title only. Translated under
	// "<collection>._timeline.bar".
	BarText string
	// ToneBy names a select field whose option colours the bar, with the
	// tones the field declares (Tones).
	ToneBy string
	// Feeds offers iCal feeds of the records (CalendarFeeds); nil offers
	// none.
	Feeds *FeedSpec
	// Imports lets each lane import external calendars, whose events
	// block dates (CalendarImports).
	Imports bool
}

// TimelineOption changes a timeline view.
type TimelineOption func(t *TimelineSpec)

// Timeline returns a timeline view of the records, from the start field to
// the end field, in lanes:
//
//	schema.Timeline("check_in", "check_out", schema.Lanes("room"),
//		schema.BarText("{guest_name} · {guests}"), schema.ToneBy("status"))
//
// The admin draws two weeks at a time with the lanes down the side; a bar
// moves to another day or lane by dragging or with Alt and the arrow keys,
// saved as an ordinary update, so rules such as NoOverlap refuse it with
// their usual message. On a phone it is the day's agenda.
func Timeline(start, end string, options ...TimelineOption) View {
	t := &TimelineSpec{Start: start, End: end}
	for _, o := range options {
		o(t)
	}
	return View{Kind: TimelineView, Timeline: t}
}

// Lanes names the relation field whose records are a timeline's lanes.
func Lanes(field string) TimelineOption { return func(t *TimelineSpec) { t.Lanes = field } }

// LaneSort orders a timeline's lanes by a field of the related collection
// ("position", or "-position" from the highest).
func LaneSort(field string) TimelineOption { return func(t *TimelineSpec) { t.LaneSort = field } }

// LaneNote is a lane's second line, with {field} filled from the lane's
// record: "Sleeps {sleeps}".
func LaneNote(pattern string) TimelineOption { return func(t *TimelineSpec) { t.LaneNote = pattern } }

// BarText is what a timeline's bar says, with {field} filled from the
// record: "{guest_name} · {guests}".
func BarText(pattern string) TimelineOption { return func(t *TimelineSpec) { t.BarText = pattern } }

// ToneBy colours a timeline's bars by a select field's option, with the
// tones the field declares (Tones).
func ToneBy(field string) TimelineOption { return func(t *TimelineSpec) { t.ToneBy = field } }

// View returns the collection's view of the kind, or nil.
func (c *Collection) View(kind ViewKind) *View {
	for i := range c.Views {
		if c.Views[i].Kind == kind {
			return &c.Views[i]
		}
	}
	return nil
}

// TimelineOf returns the collection's timeline view, or nil.
func (c *Collection) TimelineOf() *TimelineSpec {
	if v := c.View(TimelineView); v != nil {
		return v.Timeline
	}
	return nil
}

// OpeningView returns the view the admin opens the collection in:
// DefaultView, or the table.
func (c *Collection) OpeningView() ViewKind {
	if c.DefaultView != "" {
		return c.DefaultView
	}
	return TableView
}

// patternFields returns the field names a pattern such as
// "{guest_name} · {guests}" fills in, in order.
func patternFields(pattern string) []string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(pattern, -1) {
		out = append(out, m[1])
	}
	return out
}

// FillPattern replaces each {field} of pattern with value(field).
func FillPattern(pattern string, value func(field string) string) string {
	return placeholder.ReplaceAllStringFunc(pattern, func(m string) string {
		return value(m[1 : len(m)-1])
	})
}

var placeholder = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// TimelineBarLabel is a timeline's BarText, keyed for translation.
func (c *Collection) TimelineBarLabel() i18n.Label {
	t := c.TimelineOf()
	if t == nil || t.BarText == "" {
		return i18n.Label{}
	}
	return i18n.Label{Key: c.Name + "._timeline.bar", Text: t.BarText}
}

// TimelineLaneLabel is a timeline's LaneNote, keyed for translation.
func (c *Collection) TimelineLaneLabel() i18n.Label {
	t := c.TimelineOf()
	if t == nil || t.LaneNote == "" {
		return i18n.Label{}
	}
	return i18n.Label{Key: c.Name + "._timeline.laneNote", Text: t.LaneNote}
}

// checkViews reports the first problem with Views and DefaultView. It runs
// after the fields are checked; the lanes' collection is checked by the
// registry (checkViewTargets).
func (c *Collection) checkViews() error {
	seen := map[ViewKind]bool{}
	for i, v := range c.Views {
		where := fmt.Sprintf("collection %q, view %d", c.Name, i+1)
		switch {
		case v.Kind == TimelineView && v.Timeline != nil:
		case v.Kind == TableView:
			return fmt.Errorf("%s: every collection has the table; list only the views it has besides", where)
		default:
			return fmt.Errorf("%s: make views with schema.Timeline", where)
		}
		if seen[v.Kind] {
			return fmt.Errorf("%s: a collection has one %s view", where, v.Kind)
		}
		seen[v.Kind] = true
		if c.Single {
			return fmt.Errorf("%s: a single collection holds one record, so it has no views of its records", where)
		}
		if err := c.checkTimeline(v.Timeline, where); err != nil {
			return err
		}
	}
	switch {
	case c.DefaultView == "", c.DefaultView == TableView:
	case c.View(c.DefaultView) == nil:
		return fmt.Errorf("collection %q: DefaultView %q is not one of its views; add it to Views or use schema.TableView", c.Name, c.DefaultView)
	}
	return nil
}

// checkTimeline checks a timeline's fields.
func (c *Collection) checkTimeline(t *TimelineSpec, where string) error {
	field := func(role, name string) (*Field, error) {
		f := c.Field(name)
		switch {
		case name == "":
			return nil, fmt.Errorf("%s: a timeline needs its %s", where, role)
		case f == nil:
			return nil, fmt.Errorf("%s: its %s %q is not a field of the collection", where, role, name)
		case f.Localized:
			return nil, fmt.Errorf("%s: its %s %q is localized; a timeline reads one value for every locale", where, role, name)
		}
		return f, nil
	}
	start, err := field("start", t.Start)
	if err != nil {
		return err
	}
	end, err := field("end", t.End)
	if err != nil {
		return err
	}
	if t.Start == t.End || !slices.Contains([]Kind{KindDate, KindDateTime}, start.Kind) || start.Kind != end.Kind {
		return fmt.Errorf("%s: its start %q and end %q must be two fields, both date or both date and time", where, t.Start, t.End)
	}
	lanes, err := field("lanes (schema.Lanes)", t.Lanes)
	if err != nil {
		return err
	}
	if lanes.Kind != KindRelation {
		return fmt.Errorf("%s: its lanes %q is a %s field; use a relation to one record, such as a booking's room", where, t.Lanes, lanes.Kind)
	}
	if t.ToneBy != "" {
		tone, err := field("tone (schema.ToneBy)", t.ToneBy)
		if err != nil {
			return err
		}
		if tone.Kind != KindSelect {
			return fmt.Errorf("%s: its tone %q is a %s field; use a select field that holds one option", where, t.ToneBy, tone.Kind)
		}
	}
	for _, name := range patternFields(t.BarText) {
		f := c.Field(name)
		if f == nil {
			return fmt.Errorf("%s: its bar text names {%s}, which is not a field of the collection", where, name)
		}
		if !f.Columnable() || f.Kind == KindRelations || f.Kind == KindMultiSelect || f.Kind == KindMedia {
			return fmt.Errorf("%s: its bar text names {%s}, a %s field; use fields that hold one plain value", where, name, f.Kind)
		}
	}
	if strings.Contains(t.LaneSort, " ") {
		return fmt.Errorf("%s: its lane sort %q names one field, such as \"position\" or \"-position\"", where, t.LaneSort)
	}
	return c.checkCalendars(t, where)
}

// checkViewTargets checks what a timeline reads of its lanes' collection:
// LaneSort and the fields LaneNote fills in.
func (r *Registry) checkViewTargets(c *Collection) error {
	t := c.TimelineOf()
	if t == nil {
		return nil
	}
	target := r.Collection(c.Field(t.Lanes).Target)
	if target == nil {
		return nil // the relation's own check names it
	}
	where := fmt.Sprintf("collection %q, timeline", c.Name)
	if t.LaneSort != "" {
		name := strings.TrimPrefix(t.LaneSort, "-")
		f := target.Field(name)
		if f == nil || !f.Sortable() || f.Localized {
			return fmt.Errorf("%s: its lane sort %q is not a field of %q that lanes can be ordered by", where, t.LaneSort, target.Name)
		}
	}
	for _, name := range patternFields(t.LaneNote) {
		f := target.Field(name)
		if f == nil || !f.Columnable() || f.Kind == KindRelation || f.Kind == KindRelations || f.Kind == KindMultiSelect || f.Kind == KindMedia {
			return fmt.Errorf("%s: its lane note names {%s}, which is not a field of %q that holds one plain value", where, name, target.Name)
		}
	}
	return nil
}

// --- Tones -----------------------------------------------------------------------

// Tone is the colour the admin gives a select option wherever it shows it
// as a badge: in the table, on a timeline's bars and in its legend.
type Tone string

const (
	// ToneNeutral is grey: a state that needs nothing, such as
	// checked out.
	ToneNeutral Tone = "neutral"
	// ToneStrong is the identity's dark, inverted: a state that matters
	// now, such as checked in.
	ToneStrong Tone = "strong"
	// ToneAccent is the identity's soft accent.
	ToneAccent Tone = "accent"
	// ToneSuccess is green: confirmed, done, paid.
	ToneSuccess Tone = "success"
	// ToneWarning is amber: held, pending, waiting.
	ToneWarning Tone = "warning"
	// ToneDanger is red: cancelled, refused, failed.
	ToneDanger Tone = "danger"
)

// Tones lists the tones a field may give its options.
var Tones = []Tone{ToneNeutral, ToneStrong, ToneAccent, ToneSuccess, ToneWarning, ToneDanger}

// OptionTones gives a select field's options their colours in the admin:
//
//	schema.Select("status", []string{"confirmed", "checked_in", "cancelled"},
//		schema.OptionTones(map[string]schema.Tone{
//			"confirmed": schema.ToneSuccess, "checked_in": schema.ToneStrong,
//			"cancelled": schema.ToneDanger,
//		}))
//
// An option left out is coloured by the admin's guess from its word
// ("published" green, "draft" amber …), or grey. It changes nothing stored
// or sent.
func OptionTones(tones map[string]Tone) Option {
	return func(f *Field) { f.Tones = tones }
}

// checkTones reports the first problem with a field's Tones.
func checkTones(f *Field, where string) error {
	if len(f.Tones) == 0 {
		return nil
	}
	if f.Kind != KindSelect && f.Kind != KindMultiSelect {
		return fmt.Errorf("%s: OptionTones colours a select field's options, not a %s field's", where, f.Kind)
	}
	for _, o := range slices.Sorted(maps.Keys(f.Tones)) {
		if !slices.Contains(f.Options, o) {
			return fmt.Errorf("%s: OptionTones names %q, which is not one of its options", where, o)
		}
		if !slices.Contains(Tones, f.Tones[o]) {
			return fmt.Errorf("%s: option %q has the tone %q; use one of schema.Tones", where, o, f.Tones[o])
		}
	}
	return nil
}
