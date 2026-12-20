package calendars

import "testing"

// The task and the feeds' address keep the names they had in the root:
// the scheduler's lock and the addresses given out depend on them.
func TestNamesKeepTheirValues(t *testing.T) {
	if FetchTask != "pannier:calendars fetch" || FeedPath != "/calendars/{token}" {
		t.Errorf("FetchTask, FeedPath = %q, %q", FetchTask, FeedPath)
	}
}
