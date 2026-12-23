package calendars

import "testing"

// The feeds' address keeps the name it had in the root: the addresses given
// out depend on it.
func TestNamesKeepTheirValues(t *testing.T) {
	if FeedPath != "/calendars/{token}" {
		t.Errorf("FeedPath = %q", FeedPath)
	}
}
