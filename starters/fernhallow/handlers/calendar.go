package handlers

import (
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/web"
)

// SampleCalendar is a made-up booking site's calendar for the Riverside
// room, "Moorland Stays", which the demo content imports (seed/seed.json):
// three stays from today, as an iCal file. On a site at a public https://
// address the scheduler fetches it like any booking site's calendar; on
// localhost the fetch is refused, as Pannier fetches calendars only from
// the internet, and the copy the seed stored is kept. Delete it, its
// route and the seed's calendars entry once you import real calendars.
func SampleCalendar(r *web.Request) *web.Response {
	today := date.Now(r).UTC().Truncate(24 * time.Hour)
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\r\n") }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Moorland Stays//Calendar//EN")
	for i, stay := range [][2]int{{2, 5}, {10, 12}, {19, 22}} {
		line("BEGIN:VEVENT")
		line(fmt.Sprintf("UID:moorland-stays-%d@fernhallow.example", i+1))
		line("DTSTAMP:" + today.Format("20060102T150405Z"))
		line("DTSTART;VALUE=DATE:" + today.AddDate(0, 0, stay[0]).Format("20060102"))
		line("DTEND;VALUE=DATE:" + today.AddDate(0, 0, stay[1]).Format("20060102"))
		line("SUMMARY:Reserved")
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	res := web.Text(b.String())
	res.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	return res
}
