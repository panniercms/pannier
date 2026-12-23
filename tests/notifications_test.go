package tests

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schema"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0042's phase 1a: notifications in the admin for
// failed schedules and for deactivating and reactivating users.

// notificationsApp is an application whose articles have drafts, and
// whose publishes a hook stops while *embargo is true.
func notificationsApp(t *testing.T) (*laraveltest.Client, *pannier.Pannier, *bool) {
	t.Helper()
	embargo := new(bool)
	client, cms := newApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
		cfg.Hooks = []pannier.Hook{{
			Name: "embargo", Collection: "articles", Ops: []version.Op{version.Published},
			BeforeWrite: func(context.Context, *store.Event) error {
				if *embargo {
					return errors.New("the embargo has not lifted")
				}
				return nil
			},
		}}
	}, nil)
	return client, cms, embargo
}

func makeUser(t *testing.T, client *laraveltest.Client, email, name, role string) accounts.User {
	t.Helper()
	client.Command("pannier:user " + email + " --name " + name + " --role " + role + " --password " + testkit.Password).AssertSuccessful()
	return mustUser(t, client, email)
}

func makeRole(t *testing.T, client *laraveltest.Client, name, label string, perms map[string][]access.Action) {
	t.Helper()
	_, err := accounts.CreateRole(client.Context(), system, accounts.RoleInput{Name: name, Label: label, Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
}

func changeRole(t *testing.T, client *laraveltest.Client, name, label string, perms map[string][]access.Action) {
	t.Helper()
	_, err := accounts.UpdateRole(client.Context(), system, name, accounts.RoleInput{Name: name, Label: label, Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
}

// rows returns every notification row of a user, newest first, whatever
// they may see.
func rows(t *testing.T, client *laraveltest.Client, user string) []notifications.Item {
	t.Helper()
	var out []notifications.Item
	err := db.Table(notifications.Table).WhereEq("user_id", user).OrderByDesc("updated_at").OrderByDesc("id").GetInto(client.Context(), &out)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// scheduleArticle creates an article and schedules its publish as p, an
// hour from now.
func scheduleArticle(t *testing.T, client *laraveltest.Client, cms *pannier.Pannier, p access.Principal, title string) string {
	t.Helper()
	ctx := client.Context()
	a, err := engine.Store(cms).Create(ctx, system, "articles", map[string]any{"title": title})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	if _, err := engine.Store(cms).SetSchedule(ctx, p, "articles", id, store.ScheduleInput{PublishAt: new(client.Now().Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	return id
}

func runDue(client *laraveltest.Client) {
	client.Travel(61 * time.Minute)
	client.Command("pannier:publish-due")
}

// A schedule stopped by a hook tells whoever set it, who may still publish
// and so fix it: nobody else. The item names the record and the reason.
func TestFailedScheduleNotifiesItsAuthor(t *testing.T) {
	client, cms, embargo := notificationsApp(t)
	client.FreezeSecond()
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	id := scheduleArticle(t, client, cms, edith.Principal(), "Embargoed")
	*embargo = true
	runDue(client)

	got := rows(t, client, edith.ID)
	if len(got) != 1 || got[0].Kind != notifications.ScheduleFailed || got[0].SubjectRecord() != id || got[0].Count != 1 ||
		got[0].ActorKind != access.System || got[0].Values()["title"] != "Embargoed" {
		t.Fatalf("Edith's notifications = %+v", got)
	}
	if others := rows(t, client, ada.ID); len(others) != 0 {
		t.Fatalf("Ada, who did not set the schedule and need not fix it, got %+v", others)
	}
	// The admin writes it in the reader's language, with the link built
	// from the kind and subject.
	testkit.SignIn(client, "edith@example.com", testkit.Password)
	res := client.GetJSON("/admin/notifications/recent").AssertOK().AssertHeader("Cache-Control", "no-store")
	res.AssertJSONPath("unread", float64(1)).
		AssertJSONPath("items.0.text", `The scheduled publish of Embargoed did not run. The hook "embargo" stopped it: the embargo has not lifted`).
		AssertJSONPath("items.0.href", "/admin/collections/articles/"+id).
		AssertJSONPath("items.0.tone", "danger")
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(1))
	client.Get("/admin/").AssertOK().AssertProp("pannier.notifications.unread", float64(1))
}

// When the author lost the right to publish, everyone who may publish the
// collection is told too, chosen by permission rather than role name;
// never a deactivated user, nor one who may not preview the collection.
func TestFailedScheduleNotifiesPublishersWhenTheAuthorCannotFixIt(t *testing.T) {
	client, cms, _ := notificationsApp(t)
	client.FreezeSecond()
	articles := []access.Action{access.Read, access.Create, access.Update, access.Publish, access.Preview}
	makeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": articles})
	// "Chief" is a renamed publisher: the rule asks about publish, not names.
	makeRole(t, client, "chief", "Chief", map[string][]access.Action{"articles": articles})
	wes := makeUser(t, client, "wes@example.com", "Wes", "writer")
	chief := makeUser(t, client, "chief@example.com", "Cleo", "chief")
	ed := makeUser(t, client, "ed@example.com", "Ed", "editor")
	gone := makeUser(t, client, "gone@example.com", "Gina", "editor")
	viewer := makeUser(t, client, "vic@example.com", "Vic", "viewer")
	if _, err := accounts.DeactivateUser(client.Context(), system, gone.ID); err != nil {
		t.Fatal(err)
	}
	scheduleArticle(t, client, cms, wes.Principal(), "Spring issue")
	// Wes may still preview, but no longer publish.
	changeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": {access.Read, access.Update, access.Preview}})
	runDue(client)

	for _, u := range []accounts.User{wes, chief, ed} {
		if got := rows(t, client, u.ID); len(got) != 1 || got[0].Kind != notifications.ScheduleFailed {
			t.Errorf("%s got %+v, want one failed schedule", u.Name, got)
		}
	}
	for _, u := range []accounts.User{gone, viewer} {
		if got := rows(t, client, u.ID); len(got) != 0 {
			t.Errorf("%s got %+v, want nothing", u.Name, got)
		}
	}
	// The reason names the refusal by the role.
	testkit.SignIn(client, "chief@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.text", "The scheduled publish of Spring issue did not run. Wes may no longer publish. The Writer role may not publish articles.")
}

// Ten failures in one run are one item with a count and no record; read,
// the next failure starts a new item.
func TestFailedSchedulesCoalesce(t *testing.T) {
	client, cms, embargo := notificationsApp(t)
	client.FreezeSecond()
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	for i := range 10 {
		scheduleArticle(t, client, cms, edith.Principal(), "Story "+string(rune('A'+i)))
	}
	*embargo = true
	runDue(client)

	got := rows(t, client, edith.ID)
	if len(got) != 1 || got[0].Count != 10 || got[0].SubjectRecord() != "" || got[0].SubjectName() != "articles" {
		t.Fatalf("got %+v, want one item with count 10 and no record", got)
	}
	testkit.SignIn(client, "edith@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.text", "10 scheduled changes to Articles did not run.").
		AssertJSONPath("items.0.href", "/admin/")

	client.PostJSON("/admin/notifications/"+got[0].ID+"/read", nil).AssertOK().AssertJSONPath("unread", float64(0))
	scheduleArticle(t, client, cms, edith.Principal(), "Late story")
	runDue(client)
	got = rows(t, client, edith.ID)
	if len(got) != 2 || got[0].Count != 1 || got[0].ReadAt != nil || got[1].ReadAt == nil {
		t.Fatalf("got %+v, want a new unread item beside the read one", got)
	}
}

// Deactivating tells the others who may manage the user, not the actor,
// not the user, and not someone whose role does not cover the user's;
// reactivating also tells the user.
func TestDeactivationAndReactivationNotify(t *testing.T) {
	client, _, _ := notificationsApp(t)
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	bea := makeUser(t, client, "bea@example.com", "Bea", "admin")
	makeRole(t, client, "people", "People manager", map[string][]access.Action{access.Users: {access.Read, access.Update}})
	pam := makeUser(t, client, "pam@example.com", "Pam", "people")
	ed := makeUser(t, client, "ed@example.com", "Ed", "editor")
	vic := makeUser(t, client, "vic@example.com", "Vic", "viewer")

	if _, err := accounts.DeactivateUser(client.Context(), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, client, bea.ID); len(got) != 1 || got[0].Kind != notifications.UserDeactivated ||
		got[0].ActorID == nil || *got[0].ActorID != ada.ID || got[0].Values()["name"] != "Ed" {
		t.Fatalf("Bea got %+v", got)
	}
	for _, u := range []accounts.User{ada, pam, ed, vic} {
		if got := rows(t, client, u.ID); len(got) != 0 {
			t.Errorf("%s got %+v, want nothing", u.Name, got)
		}
	}
	testkit.SignIn(client, "bea@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.text", "Ada deactivated Ed.").
		AssertJSONPath("items.0.href", "/admin/users/"+ed.ID)

	if _, err := accounts.ReactivateUser(client.Context(), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, client, ed.ID); len(got) != 1 || got[0].Kind != notifications.UserReactivated || got[0].SubjectName() != notifications.Account {
		t.Fatalf("Ed got %+v", got)
	}
	if got := rows(t, client, bea.ID); len(got) != 2 || got[0].Kind != notifications.UserReactivated {
		t.Fatalf("Bea got %+v", got)
	}
	testkit.SignIn(client.NewBrowser(), "ed@example.com", testkit.Password)
	edClient := client.NewBrowser()
	testkit.SignIn(edClient, "ed@example.com", testkit.Password)
	edClient.GetJSON("/admin/notifications/recent").AssertOK().
		AssertJSONPath("items.0.text", "Ada reactivated your account.").
		AssertJSONPath("items.0.href", "/admin/account")
}

// A deactivation that rolls back notifies nobody; one whose notifier fails
// is saved all the same; muted events notify nobody.
func TestNotificationsNeverBlockTheWrite(t *testing.T) {
	client, _, _ := notificationsApp(t)
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	bea := makeUser(t, client, "bea@example.com", "Bea", "admin")
	ed := makeUser(t, client, "ed@example.com", "Ed", "editor")
	ctx := client.Context()

	rollback := errors.New("roll back")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := accounts.DeactivateUser(ctx, ada.Principal(), ed.ID); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) || !mustUser(t, client, "ed@example.com").Active() {
		t.Fatalf("err = %v", err)
	}
	if got := rows(t, client, bea.ID); len(got) != 0 {
		t.Fatalf("a rolled-back deactivation notified %+v", got)
	}

	if _, err := accounts.DeactivateUser(event.Muted(ctx), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, client, bea.ID); len(got) != 0 {
		t.Fatalf("a muted deactivation notified %+v", got)
	}
	if _, err := accounts.ReactivateUser(event.Muted(ctx), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}

	// Without its table the notifier fails; the deactivation stands.
	if err := schema.Drop(ctx, notifications.Table); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.DeactivateUser(ctx, ada.Principal(), ed.ID); err != nil {
		t.Fatalf("a failing notifier failed the deactivation: %v", err)
	}
	if mustUser(t, client, "ed@example.com").Active() {
		t.Fatal("the deactivation was not saved")
	}
}

// Listing and counting check again what the reader may see: an item
// about a collection the reader lost preview on is neither listed nor
// counted, nor marked by "Mark all read".
func TestNotificationsFollowTheReadersPermissions(t *testing.T) {
	client, cms, embargo := notificationsApp(t)
	client.FreezeSecond()
	articles := []access.Action{access.Read, access.Create, access.Update, access.Publish, access.Preview}
	makeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": articles})
	wes := makeUser(t, client, "wes@example.com", "Wes", "writer")
	scheduleArticle(t, client, cms, wes.Principal(), "Hidden later")
	*embargo = true
	runDue(client)
	if got := rows(t, client, wes.ID); len(got) != 1 {
		t.Fatalf("got %+v", got)
	}

	testkit.SignIn(client, "wes@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(1))
	changeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": {access.Read}})
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(0))
	client.GetJSON("/admin/notifications/recent").AssertOK().AssertJSONPath("items", []any{})
	client.Get("/admin/notifications?filter=all").AssertOK().AssertProp("items", []any{})
	client.PostJSON("/admin/notifications/read-all", nil).AssertOK()
	if got := rows(t, client, wes.ID); got[0].ReadAt != nil {
		t.Fatal("Mark all read marked an item the reader may not see")
	}
	changeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": articles})
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(1))
	client.PostJSON("/admin/notifications/read-all", nil).AssertOK()
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(0))
	client.Get("/admin/notifications").AssertOK().AssertProp("items", []any{}).AssertProp("filter", "unread")
	client.Get("/admin/notifications?filter=all").AssertOK().AssertProp("items.0.kind", notifications.ScheduleFailed)
}

// Each person reads and marks only their own items: someone else's is a
// 404, as is one that does not exist.
func TestNotificationsAreTheirOwnersOnly(t *testing.T) {
	client, _, _ := notificationsApp(t)
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	bea := makeUser(t, client, "bea@example.com", "Bea", "admin")
	makeUser(t, client, "ed@example.com", "Ed", "editor")
	ed := mustUser(t, client, "ed@example.com")
	if _, err := accounts.DeactivateUser(client.Context(), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}
	item := rows(t, client, bea.ID)[0]
	testkit.SignIn(client, "ada@example.com", testkit.Password)
	client.PostJSON("/admin/notifications/"+item.ID+"/read", nil).AssertNotFound()
	client.PostJSON("/admin/notifications/not-an-id/read", nil).AssertNotFound()
	if rows(t, client, bea.ID)[0].ReadAt != nil {
		t.Fatal("Ada marked Bea's item read")
	}
	// An Inertia visit marks it and goes back.
	bee := client.NewBrowser()
	testkit.SignIn(bee, "bea@example.com", testkit.Password)
	bee.WithoutRedirects().From("/admin/notifications").Post("/admin/notifications/"+item.ID+"/read", nil).
		AssertRedirect("/admin/notifications")
	if rows(t, client, bea.ID)[0].ReadAt == nil {
		t.Fatal("Bea could not mark her own item read")
	}
}

// The summary answers 401 to a session whose user was deactivated, as the
// heartbeats do.
func TestNotificationSummaryAfterDeactivation(t *testing.T) {
	client, _, _ := notificationsApp(t)
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	ed := makeUser(t, client, "ed@example.com", "Ed", "editor")
	testkit.SignIn(client, "ed@example.com", testkit.Password)
	client.GetJSON("/admin/notifications/summary").AssertOK().AssertJSONPath("unread", float64(0))
	if _, err := accounts.DeactivateUser(client.Context(), ada.Principal(), ed.ID); err != nil {
		t.Fatal(err)
	}
	client.GetJSON("/admin/notifications/summary").AssertUnauthorized()
}

// A reason given as a key is shown in the reader's language: Home's failed
// list and the notification alike.
func TestFailedScheduleReasonInTheReadersLanguage(t *testing.T) {
	client, cms, _ := notificationsApp(t)
	client.FreezeSecond()
	articles := []access.Action{access.Read, access.Create, access.Update, access.Publish, access.Preview}
	makeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": articles})
	wes := makeUser(t, client, "wes@example.com", "Wes", "writer")
	id := scheduleArticle(t, client, cms, wes.Principal(), "Τεύχος")
	changeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": {access.Read, access.Preview}})
	runDue(client)
	if _, err := db.Table(accounts.User{}.TableName()).WhereEq("id", wes.ID).Update(client.Context(), db.Values{"language": "el"}); err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "wes@example.com", testkit.Password)
	text := client.GetJSON("/admin/notifications/recent").AssertOK().JSON[map[string]any]()["items"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "Τεύχος") || strings.Contains(text, "did not run") || strings.Contains(text, "may not publish") {
		t.Fatalf("text = %q, want Greek", text)
	}
	client.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("widgets.coming-up.data.failed.0.error", func(reason string) bool {
			return strings.Contains(reason, "Wes") && !strings.Contains(reason, "may no longer publish")
		}).Etc()
	})
	// The document's own page, and the list beside it, too.
	greek := func(reason string) bool {
		return strings.Contains(reason, "Wes") && !strings.Contains(reason, "may no longer publish")
	}
	client.Get("/admin/collections/articles/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("document.publication.schedules.0.error", greek).
			Where("list.page.data.0._schedule.error", greek).Etc()
	})
	client.Get("/admin/collections/articles").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0._schedule.error", greek).Etc()
	})
	// The API keeps the English.
	var sc struct {
		Error string `db:"error"`
	}
	if err := db.Table(store.ScheduleTable).FirstInto(client.Context(), &sc); err != nil {
		t.Fatal(err)
	}
	if sc.Error != "Wes may no longer publish. The Writer role may not publish articles." {
		t.Fatalf("error = %q", sc.Error)
	}
}

// Pruning keeps read items 30 days, unread ones 90, and a user's newest
// 500, and records notifications.pruned.
func TestNotificationsPrune(t *testing.T) {
	client, _, _ := notificationsApp(t)
	ed := makeUser(t, client, "ed@example.com", "Ed", "editor")
	ctx := client.Context()
	now := client.Now().UTC()
	at := func(age time.Duration) time.Time { return now.Add(-age) }
	occ := func(subject string) notifications.Occurrence {
		return notifications.Occurrence{Kind: notifications.UserDeactivated, Subject: access.Users, SubjectID: subject, Actor: system}
	}
	write := func(when time.Time, subject string) {
		if err := notifications.Write(ctx, occ(subject), []string{ed.ID}, when); err != nil {
			t.Fatal(err)
		}
	}
	write(at(100*24*time.Hour), "old-unread")
	write(at(80*24*time.Hour), "young-unread")
	write(at(40*24*time.Hour), "old-read")
	write(at(20*24*time.Hour), "young-read")
	for _, r := range rows(t, client, ed.ID) {
		switch r.SubjectRecord() {
		case "old-read":
			if _, err := notifications.MarkRead(ctx, ed.ID, r.ID, at(31*24*time.Hour)); err != nil {
				t.Fatal(err)
			}
		case "young-read":
			if _, err := notifications.MarkRead(ctx, ed.ID, r.ID, at(10*24*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
	}
	client.Command("pannier:notifications prune").AssertSuccessful().AssertErrorOutputContains("Deleted 2 notifications.")
	var left []string
	for _, r := range rows(t, client, ed.ID) {
		left = append(left, r.SubjectRecord())
	}
	slices.Sort(left)
	if strings.Join(left, ",") != "young-read,young-unread" {
		t.Fatalf("left %v", left)
	}

	for i := range notifications.PerUser + 3 {
		write(at(time.Duration(i)*time.Minute), "many")
	}
	client.Command("pannier:notifications prune").AssertSuccessful().AssertErrorOutputContains("Deleted 5 notifications.")
	if got := rows(t, client, ed.ID); len(got) != notifications.PerUser || got[len(got)-1].SubjectRecord() != "many" {
		t.Fatalf("kept %d, the oldest %q", len(got), got[len(got)-1].SubjectRecord())
	}
	pruned := events(t, client, audit.NotificationsPruned)
	if len(pruned) != 2 || pruned[0].Data["deleted"] == nil {
		t.Fatalf("audit = %+v", pruned)
	}
	if !slices.Contains(audit.Events, audit.NotificationsPruned) {
		t.Fatal("notifications.pruned is not in audit.Events")
	}
}
