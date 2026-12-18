package pannier

import (
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/calendar"
)

// Feed tokens are taken out of a path only where they are tokens: on the
// feed's route whatever follows the prefix, elsewhere the token's exact
// shape. Any other request keeps its path and query (the fourth review).
func TestRedactPathTouchesOnlyTokens(t *testing.T) {
	token := calendar.TokenPrefix + strings.Repeat("Q", 39) + "Ab3x"
	for _, c := range []struct{ in, want string }{
		{"/api/v1/calendars/" + token + ".ics?x=1", "/api/v1/calendars/" + calendar.Redact(token) + ".ics"},
		{"/api/v1/calendars/" + calendar.TokenPrefix + "cut.ics", "/api/v1/calendars/" + calendar.Redact(calendar.TokenPrefix+"cut") + ".ics"},
		{"/api/v1/legacy_" + calendar.TokenPrefix + "events?limit=1", "/api/v1/legacy_" + calendar.TokenPrefix + "events?limit=1"},
		{"/api/v1/x" + calendar.TokenPrefix + strings.Repeat("a", 44) + "?q=2", "/api/v1/x" + calendar.TokenPrefix + strings.Repeat("a", 44) + "?q=2"},
		{"/somewhere/" + token + "/else?q=2", "/somewhere/" + calendar.Redact(token) + "/else?q=2"},
		{"/articles?limit=1", "/articles?limit=1"},
	} {
		r := &web.Request{Request: httptest.NewRequest("GET", c.in, nil)}
		redactPath(r)
		got := r.URL.Path
		if r.URL.RawQuery != "" {
			got += "?" + r.URL.RawQuery
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.in, got, c.want)
		}
	}
}
