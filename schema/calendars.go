package schema

import (
	"fmt"
	"regexp"
)

// Calendar sync (ADR 0050, note of 2026-12-15; docs/calendar-sync.md): a
// collection with a timeline view may offer iCal feeds of its records, one
// per lane and one for the whole collection, and its lanes may import
// other calendars, whose events become blocked ranges that its NoOverlap
// rule treats like records in the way. Both are general building blocks:
// rooms, venues and staff rotas alike.

// FeedSpec describes the iCal feeds a timeline offers (CalendarFeeds).
type FeedSpec struct {
	// Title is an event's SUMMARY, filled from the record as BarText is,
	// such as "{reference}"; empty uses the record's title.
	Title string
	// Description is an event's DESCRIPTION, filled the same way; empty
	// leaves it out.
	Description string
	// Role is the role a new feed reads as, which an administrator may
	// change when they make the feed's address: it sees only what that
	// role may read through the API. Empty is "viewer".
	Role string
}

// FeedOption changes a timeline's feeds.
type FeedOption func(*FeedSpec)

// CalendarFeeds lets administrators give the timeline's records iCal
// feeds (RFC 5545), so a calendar app or a booking site can subscribe:
// one per lane and one for the whole collection, each at a private
// address that can be rotated or revoked.
//
//	schema.Timeline("check_in", "check_out", schema.Lanes("room"),
//		schema.CalendarFeeds(schema.FeedTitle("{reference}")))
//
// Records that the lane's NoOverlap rule leaves out (Unless, a cancelled
// booking) are left out of the feeds. The fields an event names may not
// be private (Private).
func CalendarFeeds(options ...FeedOption) TimelineOption {
	return func(t *TimelineSpec) {
		f := &FeedSpec{}
		for _, o := range options {
			o(f)
		}
		t.Feeds = f
	}
}

// FeedTitle is what each event of a feed is called, with {field} filled
// from the record: "{reference}".
func FeedTitle(pattern string) FeedOption { return func(f *FeedSpec) { f.Title = pattern } }

// FeedDescription is each event's description, with {field} filled from
// the record: "{guests} guests".
func FeedDescription(pattern string) FeedOption {
	return func(f *FeedSpec) { f.Description = pattern }
}

// FeedRole is the role a new feed reads as by default.
func FeedRole(role string) FeedOption { return func(f *FeedSpec) { f.Role = role } }

// CalendarImports lets administrators give each lane external iCal feeds
// to import, such as a booking site's calendar for a room. A scheduled
// task fetches them; their events are blocked ranges that the
// collection's NoOverlap rule on the lanes and range refuses like records
// in the way, and the timeline shows them as "Blocked: <source>".
//
//	schema.Timeline("check_in", "check_out", schema.Lanes("room"),
//		schema.CalendarImports)
func CalendarImports(t *TimelineSpec) { t.Imports = true }

// DefaultFeedRole is the role a feed reads as when the collection names
// none.
const DefaultFeedRole = "viewer"

// FeedRoleOf returns the role new feeds read as.
func (f *FeedSpec) FeedRoleOf() string {
	if f == nil || f.Role == "" {
		return DefaultFeedRole
	}
	return f.Role
}

// CalendarsName is the name the calendar feeds are served under in the
// API (/api/v1/calendars, ADR 0050), which no collection may use.
const CalendarsName = "calendars"

var roleName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// checkCalendars checks a timeline's feeds and imports.
func (c *Collection) checkCalendars(t *TimelineSpec, where string) error {
	if f := t.Feeds; f != nil {
		for _, p := range []struct{ what, pattern string }{{"title (schema.FeedTitle)", f.Title}, {"description (schema.FeedDescription)", f.Description}} {
			for _, name := range PatternFields(p.pattern) {
				fd := c.Field(name)
				switch {
				case fd == nil:
					return fmt.Errorf("%s: its feeds' %s names {%s}, which is not a field of the collection", where, p.what, name)
				case !fd.Columnable() || fd.Kind == KindRelations || fd.Kind == KindMultiSelect || fd.Kind == KindMedia:
					return fmt.Errorf("%s: its feeds' %s names {%s}, a %s field; use fields that hold one plain value", where, p.what, name, fd.Kind)
				case fd.Private:
					return fmt.Errorf("%s: its feeds' %s names {%s}, a private field; a feed is read by calendar apps and booking sites, so it may not show private fields", where, p.what, name)
				}
			}
		}
		// The range and the lane are in every event, whatever the
		// patterns say.
		for _, name := range []string{t.Start, t.End, t.Lanes} {
			if fd := c.Field(name); fd != nil && fd.Private {
				return fmt.Errorf("%s: its feeds show {%s} in every event, but it is a private field; a feed is read by calendar apps and booking sites, so make it not private or leave schema.CalendarFeeds out", where, name)
			}
		}
		if f.Role != "" && !roleName.MatchString(f.Role) {
			return fmt.Errorf("%s: its feeds' role %q is not a role's name", where, f.Role)
		}
	}
	if t.Imports && laneRule(c, t) == nil {
		return fmt.Errorf("%s: imported calendars block dates through a NoOverlap rule on its lanes and range; add schema.NoOverlap(%q, %q, %q) to Rules", where, t.Lanes, t.Start, t.End)
	}
	return nil
}

// LaneOverlap returns the collection's NoOverlap rule on its timeline's
// lanes and range, which decides which records leave a lane free (Unless,
// a cancelled booking) and refuses blocked ranges, or nil.
func (c *Collection) LaneOverlap() *Overlap {
	t := c.TimelineOf()
	if t == nil {
		return nil
	}
	return laneRule(c, t)
}

func laneRule(c *Collection, t *TimelineSpec) *Overlap {
	for _, r := range c.Rules {
		if o := r.Overlap(); o != nil && o.Group == t.Lanes && o.Start == t.Start && o.End == t.End {
			return o
		}
	}
	return nil
}

// ImportsCalendars reports whether the collection's lanes may import
// calendars (CalendarImports).
func (c *Collection) ImportsCalendars() bool {
	t := c.TimelineOf()
	return t != nil && t.Imports
}

// CalendarFeedsOf returns the collection's feeds, or nil.
func (c *Collection) CalendarFeedsOf() *FeedSpec {
	if t := c.TimelineOf(); t != nil {
		return t.Feeds
	}
	return nil
}
