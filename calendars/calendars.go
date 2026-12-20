// Package calendars is calendar sync's public names (ADR 0050, note of
// 2026-12-15): the iCal feeds of collections with a timeline, served at
// private addresses under the API, and the calendars their lanes import,
// whose dates are then blocked. A timeline turns them on with
// schema.CalendarFeeds and schema.CalendarImports. See docs/calendar-sync.md.
//
// A site's own availability, such as a booking page's free rooms, reads the
// blocked ranges with pannier's Pannier.CalendarBlocks, which gives Blocks.
// The scheduler fetches the imported calendars with Pannier.FetchCalendars,
// as the task FetchTask.
package calendars

import (
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/store"
)

// FetchTask names the scheduled task that fetches the imported calendars,
// every five minutes while a collection offers calendar sync.
const FetchTask = brand.Slug + ":calendars fetch"

// FeedPath is where the feeds are served, under the API:
// /api/v1/calendars/{token}.ics.
const FeedPath = "/calendars/{token}"

// Block is a range a lane's imported calendar blocks: its dates, in the
// form of the collection's start and end fields, and the calendar's name.
type Block = store.Block
