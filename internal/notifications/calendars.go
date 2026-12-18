package notifications

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
)

// Calendar sync (ADR 0050): an imported calendar that has failed to fetch
// for a day, told once until it is fetched again, to every active user
// who may manage it as Calendar sync lists it (update on calendar sync,
// read on the collection and on the calendar's lane), which the calendar
// service decides. The notice names no calendar, lane or address: it is
// shown later to whoever may read calendar sync, who may since have lost
// sight of that lane, and Calendar sync says which calendar fails and why.

// CalendarFailing tells that the imported calendar id, of collection,
// keeps failing, to the active users for whom may is true, and returns
// how many it was written for: none when no one may manage the calendar
// today, so the caller does not mark the outage told.
func (n *Notifier) CalendarFailing(ctx context.Context, id, collection string, may func(access.Principal) bool) (int, error) {
	recipients, err := n.candidates(ctx, func(u accounts.User) bool { return may(u.Principal()) })
	if err != nil || len(recipients) == 0 {
		return 0, err
	}
	o := Occurrence{
		Kind: CalendarFailing, Subject: access.Calendars, SubjectID: id, Actor: access.SystemPrincipal("Calendar sync"),
		Data: map[string]any{"collection": collection},
	}
	ids := n.cap(ctx, o.Kind, recipients)
	if err := Write(ctx, o, ids, n.now(ctx)); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func calendarText(it Item) (i18n.Message, bool) {
	if it.Kind != CalendarFailing {
		return i18n.Message{}, false
	}
	return i18n.M("server.notification.calendarFailing"), true
}
