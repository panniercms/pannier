package adminui

import (
	"errors"
	"net/http"
	"net/url"

	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/notifications"
)

// Notifications in the admin (ADR 0042): the bell's count as a shared prop,
// a JSON summary the shell polls every minute while the tab is visible,
// the panel's newest items, the Notifications page, and marking read.
// Every route works on the signed-in user's own items only, and every
// listing and count checks again what the reader may see now.

const (
	// panelSize is how many items the bell's panel shows.
	panelSize = 20
	// notificationsPage is how many items a page of Notifications shows.
	notificationsPage = 50
)

// unreadNotifications is the shared prop's count, for the bell. A failure
// to count shows no count rather than failing the page.
func (h *Handlers) unreadNotifications(r *web.Request, u *accounts.User) map[string]any {
	n, err := notifications.Unread(r, u.ID, notifications.Visible(r, h.Store, u.Principal()))
	if err != nil {
		n = 0
	}
	return map[string]any{"unread": n}
}

// notificationItem is an item as the admin shows it: its sentence in the
// reader's language and the link the admin builds from its kind and
// subject, never a stored URL.
func (h *Handlers) notificationItem(r *web.Request, it notifications.Item) map[string]any {
	var readAt any
	if it.ReadAt != nil {
		readAt = it.ReadAt.UTC()
	}
	tone := "neutral"
	if it.Kind == notifications.ScheduleFailed || it.Kind == notifications.MailFailed || it.Kind == notifications.MailAlert || it.Kind == notifications.WebhookDisabled || it.Kind == notifications.WebhookFailing || it.Kind == notifications.CalendarFailing || it.Kind == notifications.ReleaseFailed {
		tone = "danger"
	}
	return map[string]any{
		"id": it.ID, "kind": it.Kind, "text": h.text(r, notifications.Text(it, h.Store.Registry().Collection)),
		"href": h.notificationLink(it), "count": it.Count, "tone": tone,
		"actor":     map[string]any{"name": it.ActorName, "kind": string(it.ActorKind)},
		"createdAt": it.CreatedAt.UTC(), "updatedAt": it.UpdatedAt.UTC(), "readAt": readAt,
	}
}

// notificationLink is where an item leads: the document of a failed
// schedule (Home's Scheduled card for several), the person on Users, the
// Mail tool, or the reader's account.
func (h *Handlers) notificationLink(it notifications.Item) string {
	subject, id := it.SubjectName(), it.SubjectRecord()
	switch it.Kind {
	case notifications.ScheduleFailed:
		if id != "" && it.Count <= 1 {
			return h.Path + "/collections/" + url.PathEscape(subject) + "/" + url.PathEscape(id)
		}
		return h.Path + "/"
	case notifications.MailFailed:
		return h.Path + "/mail"
	case notifications.MailAlert:
		return h.Path + "/mail/alerts"
	case notifications.ReleaseFailed, notifications.ReleasePublished:
		if id != "" {
			return h.Path + "/releases/" + url.PathEscape(id)
		}
		return h.Path + "/releases"
	case notifications.WebhookDisabled, notifications.WebhookFailing:
		if id != "" {
			return h.Path + "/webhooks/" + url.PathEscape(id)
		}
		return h.Path + "/webhooks"
	case notifications.CalendarFailing:
		// The collection's Calendar sync, where the error is shown.
		if collection, _ := it.Values()["collection"].(string); collection != "" {
			return h.Path + "/collections/" + url.PathEscape(collection) + "/calendar-sync"
		}
		return h.Path + "/notifications"
	case notifications.ReviewRequested, notifications.ReviewApproved, notifications.ChangesRequested:
		if id != "" {
			return h.Path + "/collections/" + url.PathEscape(subject) + "/" + url.PathEscape(id)
		}
		return h.Path + "/reviews"
	case notifications.UserDeactivated, notifications.UserReactivated, notifications.InviteAccepted, notifications.ResetLinkUsed:
		if subject == notifications.Account {
			return h.Path + "/account"
		}
		if id != "" {
			return h.Path + "/users/" + url.PathEscape(id)
		}
		return h.Path + "/users"
	}
	if link, ok := h.tokenNotificationLink(it); ok {
		return link
	}
	if link, ok := h.commentLink(it); ok {
		return link
	}
	return h.Path + "/notifications"
}

func (h *Handlers) notificationItems(r *web.Request, items []notifications.Item) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, h.notificationItem(r, it))
	}
	return out
}

// noStore keeps a JSON answer about the reader's items out of caches.
func noStore(res *web.Response) *web.Response {
	return res.WithHeader("Cache-Control", "no-store")
}

// notificationSummary is the poll: the unread count and when the newest
// unread item last happened.
func (h *Handlers) notificationSummary(r *web.Request) *web.Response {
	u := accounts.Current(r)
	visible := notifications.Visible(r, h.Store, u.Principal())
	n, err := notifications.Unread(r, u.ID, visible)
	if err != nil {
		return web.Fail(err)
	}
	var latest any
	if n > 0 {
		items, _, err := notifications.List(r, u.ID, notifications.ListQuery{Unread: true, Limit: 1}, visible)
		if err != nil {
			return web.Fail(err)
		}
		if len(items) > 0 {
			latest = items[0].UpdatedAt.UTC()
		}
	}
	return noStore(web.JSON(map[string]any{"unread": n, "latest": latest}))
}

// recentNotifications is the panel: the newest items, read or not.
func (h *Handlers) recentNotifications(r *web.Request) *web.Response {
	u := accounts.Current(r)
	visible := notifications.Visible(r, h.Store, u.Principal())
	items, next, err := notifications.List(r, u.ID, notifications.ListQuery{Limit: panelSize}, visible)
	if err != nil {
		return web.Fail(err)
	}
	n, err := notifications.Unread(r, u.ID, visible)
	if err != nil {
		return web.Fail(err)
	}
	return noStore(web.JSON(map[string]any{"items": h.notificationItems(r, items), "unread": n, "more": next != ""}))
}

// notificationsPage is the Notifications page: Unread or All, 50 a page,
// newest first, with a cursor in the URL.
func (h *Handlers) notificationsPage(r *web.Request) *web.Response {
	u := accounts.Current(r)
	filter := r.URL.Query().Get("filter")
	if filter != "all" {
		filter = "unread"
	}
	visible := notifications.Visible(r, h.Store, u.Principal())
	cursor := r.URL.Query().Get("cursor")
	items, next, err := notifications.List(r, u.ID, notifications.ListQuery{
		Unread: filter == "unread", Cursor: cursor, Limit: notificationsPage,
	}, visible)
	if errors.Is(err, notifications.ErrCursor) {
		// A bad link shows the first page rather than an error.
		cursor = ""
		items, next, err = notifications.List(r, u.ID, notifications.ListQuery{Unread: filter == "unread", Limit: notificationsPage}, visible)
	}
	if err != nil {
		return h.fail(r, err)
	}
	n, err := notifications.Unread(r, u.ID, visible)
	if err != nil {
		return h.fail(r, err)
	}
	return inertia.Render("Notifications", inertia.Props{
		"filter": filter, "items": h.notificationItems(r, items), "next": next,
		"first": cursor == "", "unread": n,
	})
}

// readNotification marks one of the reader's items read: the panel asks
// with JSON before it follows the item's link, the page with an Inertia
// visit. Someone else's item, or one that does not exist, is a 404.
func (h *Handlers) readNotification(r *web.Request) *web.Response {
	u := accounts.Current(r)
	it, err := notifications.MarkRead(r, u.ID, r.PathValue("id"), date.Now(r))
	if errors.Is(err, notifications.ErrNotFound) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	if r.ExpectsJSON() {
		n, err := notifications.Unread(r, u.ID, notifications.Visible(r, h.Store, u.Principal()))
		if err != nil {
			return web.Fail(err)
		}
		return noStore(web.JSON(map[string]any{"unread": n, "href": h.notificationLink(it)}))
	}
	return web.Back()
}

// readAllNotifications marks every unread item the reader may see read.
func (h *Handlers) readAllNotifications(r *web.Request) *web.Response {
	u := accounts.Current(r)
	visible := notifications.Visible(r, h.Store, u.Principal())
	if _, err := notifications.MarkAllRead(r, u.ID, visible, date.Now(r)); err != nil {
		return web.Fail(err)
	}
	if r.ExpectsJSON() {
		return noStore(web.JSON(map[string]any{"unread": 0}))
	}
	return web.Back()
}
