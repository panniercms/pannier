package tests

import (
	"encoding/json"
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/webtest"
)

// A default dashboard per role (ADR 0047, follow-up): what a person starts
// from, who sets it, its audit events, and what happens when the role goes.

func TestDashboardLayoutIsChosenOwnThenRoleThenSiteThenPannier(t *testing.T) {
	client := newDraftsClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	bob := browser(t, client, "bob@example.com", "editor")
	check := func(who string, b interface {
		Get(string) *webtest.Response
	}, wantSource, wantIDs string) {
		t.Helper()
		ids, source := widgetIDs(t, b, "/admin/")
		if source != wantSource || (wantIDs != "" && fmt.Sprint(ids) != wantIDs) {
			t.Errorf("%s sees %v from %s, want %s from %s", who, ids, source, wantIDs, wantSource)
		}
	}

	// Pannier's built-in default.
	check("Bob", bob, "pannier", "")

	// The site's default.
	ada.PutJSON("/admin/dashboard/default", layout(placed("collections", "collections", "small"))).AssertRedirect("/admin/")
	check("Bob", bob, "site", "[collections]")

	// The editor role's default wins over the site's, for editors only.
	ada.PutJSON("/admin/dashboard/default?role=editor", layout(placed("activity", "activity", "wide"))).AssertRedirect("/admin/")
	check("Bob", bob, "role", "[activity]")
	check("Ada", ada, "site", "[collections]")

	// A person's own wins over their role's.
	bob.PutJSON("/admin/dashboard", layout(placed("recent", "recent", "wide"))).AssertRedirect("/admin/")
	check("Bob", bob, "user", "[recent]")

	// Reset to default goes back to the default that applies to them: the
	// role's.
	bob.Delete("/admin/dashboard").AssertRedirect("/admin/")
	check("Bob", bob, "role", "[activity]")

	// Without the role's default, the site's; without that, Pannier's.
	ada.Delete("/admin/dashboard/default?role=editor").AssertRedirect("/admin/")
	check("Bob", bob, "site", "[collections]")
	ada.Delete("/admin/dashboard/default").AssertRedirect("/admin/")
	check("Bob", bob, "pannier", "")

	// A role's default is kept when the site's is reset.
	ada.PutJSON("/admin/dashboard/default?role=editor", layout(placed("activity", "activity", "wide"))).AssertRedirect("/admin/")
	ada.PutJSON("/admin/dashboard/default", layout(placed("collections", "collections", "small"))).AssertRedirect("/admin/")
	ada.Delete("/admin/dashboard/default").AssertRedirect("/admin/")
	check("Bob", bob, "role", "[activity]")
}

func TestDashboardRoleDefaultIsEditedAuditedAndGoesWithTheRole(t *testing.T) {
	client := newDraftsClient(t)
	ctx := client.Context()
	client.Command("pannier:role writer --label Writer --allow authors=read").AssertSuccessful()
	ada := browser(t, client, "ada@example.com", "admin")
	edi := browser(t, client, "edi@example.com", "editor")

	// The editor opens a role's default with the roles to pick from, but
	// not the Public role, whose visitors do not sign in.
	ada.Get("/admin/?layout=default&role=writer").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.editing", "default").Equals("layout.role", "writer").
			Equals("layout.source", "pannier").
			Where("roles", func(roles []any) bool {
				names := map[string]bool{}
				for _, r := range roles {
					names[r.(map[string]any)["name"].(string)] = true
				}
				return names["admin"] && names["editor"] && names["writer"] && !names["public"]
			}).Etc()
	})
	ada.Get("/admin/?layout=default&role=nobody").AssertNotFound()
	ada.Get("/admin/?layout=default&role=public").AssertNotFound()
	// Someone's own page has no role picker.
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.role", "").Count("roles", 0).Etc()
	})

	// Saving: needs update on @dashboard, a role that exists, and a layout
	// that passes.
	edi.From("/admin/").PutJSON("/admin/dashboard/default?role=writer", layout(placed("collections", "collections", "small"))).
		AssertRedirect("/admin/")
	ada.PutJSON("/admin/dashboard/default?role=nobody", layout(placed("collections", "collections", "small"))).AssertInvalid("role")
	ada.PutJSON("/admin/dashboard/default?role=public", layout(placed("collections", "collections", "small"))).AssertInvalid("role")
	ada.PutJSON("/admin/dashboard/default?role=writer", layout(placed("collections", "collections", "huge"))).
		AssertInvalid("widgets.0.size")
	if n, _ := db.Table("pannier_dashboards").WhereEq("id", "role:writer").Count(ctx); n != 0 {
		t.Fatalf("a refused save was written")
	}

	ada.PutJSON("/admin/dashboard/default?role=writer", layout(
		placed("note-1", "note", "full", map[string]any{"text": "Writers: read the guide."}),
		placed("collections", "collections", "small"),
	)).AssertRedirect("/admin/")
	ada.Get("/admin/?layout=default&role=writer").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.source", "role").Count("layout.widgets", 2).Etc()
	})
	wes := browser(t, client, "wes@example.com", "writer")
	if ids, source := widgetIDs(t, wes, "/admin/"); source != "role" || fmt.Sprint(ids) != "[note collections]" {
		t.Errorf("a writer sees %v from %s", ids, source)
	}

	type event struct {
		Event     string `db:"event"`
		SubjectID string `db:"subject_id"`
		Data      string `db:"data"`
	}
	// data is an event's data without "via", as a string to compare.
	data := func(e event) string {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(e.Data), &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "via")
		out, _ := json.Marshal(m)
		return string(out)
	}
	audited := func() []event {
		t.Helper()
		var rows []event
		if err := db.Table("pannier_audit").Select("event", "subject_id", "data").
			WhereIn("event", []any{"dashboard.default_saved", "dashboard.default_reset"}).OrderBy("id").GetInto(ctx, &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if got := audited(); len(got) != 1 || got[0].Event != "dashboard.default_saved" || got[0].SubjectID != "role:writer" ||
		data(got[0]) != `{"role":"writer","widgets":["note","collections"]}` {
		t.Fatalf("audit after saving: %+v", got)
	}

	// A reset is audited; one with nothing to reset is not.
	ada.Delete("/admin/dashboard/default?role=writer").AssertRedirect("/admin/")
	ada.Delete("/admin/dashboard/default?role=writer").AssertRedirect("/admin/")
	if got := audited(); len(got) != 2 || got[1].Event != "dashboard.default_reset" || got[1].SubjectID != "role:writer" {
		t.Fatalf("audit after resetting: %+v", got)
	}

	// Deleting the role drops its default, audited, in the same
	// transaction as the deletion.
	ada.PutJSON("/admin/dashboard/default?role=writer", layout(placed("collections", "collections", "small"))).AssertRedirect("/admin/")
	setRole := func(role string) {
		t.Helper()
		if _, err := db.Table("pannier_users").WhereEq("email", "wes@example.com").Update(ctx, db.Values{"role": role}); err != nil {
			t.Fatal(err)
		}
	}
	setRole("editor")
	ada.From("/admin/roles").Delete("/admin/roles/writer").AssertRedirect("/admin/roles")
	if n, _ := db.Table("pannier_roles").WhereEq("name", "writer").Count(ctx); n != 0 {
		t.Fatalf("the role was not deleted")
	}
	if n, _ := db.Table("pannier_dashboards").WhereEq("id", "role:writer").Count(ctx); n != 0 {
		t.Errorf("the deleted role's default is still stored")
	}
	got := audited()
	if last := got[len(got)-1]; last.Event != "dashboard.default_reset" || last.SubjectID != "role:writer" ||
		data(last) != `{"role":"writer","roleDeleted":true}` {
		t.Errorf("audit after deleting the role: %+v", last)
	}
	// A role made again with the same name starts from the site's default.
	client.Command("pannier:role writer --label Writer --allow authors=read").AssertSuccessful()
	setRole("writer")
	if _, source := widgetIDs(t, wes, "/admin/"); source != "pannier" {
		t.Errorf("a new role of the same name sees the old default: %s", source)
	}
}
