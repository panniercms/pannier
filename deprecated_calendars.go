package pannier

import "github.com/panniercms/pannier/calendars"

// Calendar sync's names before they moved to package pannier/calendars
// (ADR 0054, step 3). They go in the next release. go fix -inline ./...
// rewrites a site's uses of them. See docs/upgrading.md.

// CalendarsFetchTask names the scheduled task that fetches the imported
// calendars.
//
// Deprecated: use calendars.FetchTask.
//
//go:fix inline
const CalendarsFetchTask = calendars.FetchTask

// CalendarFeedPath is where the feeds are served, under the API.
//
// Deprecated: use calendars.FeedPath.
//
//go:fix inline
const CalendarFeedPath = calendars.FeedPath

// CalendarBlock is a range a lane's imported calendar blocks.
//
// Deprecated: use calendars.Block.
//
//go:fix inline
type CalendarBlock = calendars.Block
