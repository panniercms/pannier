package tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// "View as" (ADR 0043, phase 4): a full-access administrator sees a user's
// access with its reasons, then the admin as the user sees it, read-only,
// recorded in the audit log.

// viewAsSite has a Writer who reads articles, creates them, changes only
// their own, and may read but not change the slug; Writers cannot read
// authors.
func viewAsSite(t *testing.T) (*laraveltest.Client, accounts.User, accounts.User, string, string) {
	t.Helper()
	client, g := newApp(t, nil, nil)
	_, err := accounts.CreateRole(client.Context(), system, accounts.RoleInput{
		Name: "writer", Label: "Writer",
		Permissions: map[string][]access.Action{"articles": {access.Read, access.Create, access.Own(access.Update)}},
		Fields:      map[string]access.FieldRules{"articles": {"slug": access.FieldReadOnly}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	mary := makeUser(t, client, "mary@example.com", "Mary", "writer")
	mine, err := engine.Store(g).Create(client.Context(), mary.Principal(), "articles", map[string]any{"title": "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := engine.Store(g).Create(client.Context(), ada.Principal(), "articles", map[string]any{"title": "Ada's"})
	if err != nil {
		t.Fatal(err)
	}
	return client, ada, mary, mine["id"].(string), theirs["id"].(string)
}

// adminProps is the Inertia props of an admin page, read from its
// data-page script as the Inertia client reads them.
func adminProps(t *testing.T, client *laraveltest.Client, path string) map[string]any {
	t.Helper()
	res := client.Get(path).AssertOK()
	m := pageScript.FindStringSubmatch(res.Body)
	if m == nil {
		t.Fatalf("%s: no page", path)
	}
	var page struct {
		Props map[string]any `json:"props"`
	}
	if err := json.Unmarshal([]byte(m[1]), &page); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return page.Props
}

var pageScript = regexp.MustCompile(`(?is)<script\s(?:[^>]*\s)?data-page(?:[\s=][^>]*)?>(.*?)</script>`)

func TestViewAsShowsTheUsersAdminReadOnly(t *testing.T) {
	client, ada, mary, mine, theirs := viewAsSite(t)

	// What Mary sees when she signs in herself, to compare with.
	testkit.SignIn(client, "mary@example.com", testkit.Password).AssertOK()
	own := adminProps(t, client, "/admin/collections/articles/"+theirs)
	client.Post("/admin/logout", nil)

	testkit.SignIn(client, "ada@example.com", testkit.Password).AssertOK()
	access := client.Get("/admin/view-as/" + mary.ID).AssertOK()
	access.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("person.name", "Mary").Equals("person.roleLabel", "Writer").Equals("canOpen", true).Etc()
	})
	if !strings.Contains(access.Body, "The Writer role may read Slug but not change it.") ||
		!strings.Contains(access.Body, "The Writer role may update only articles they own.") ||
		!strings.Contains(access.Body, "The Writer role may not read authors.") {
		t.Fatalf("the reasons are missing: %s", access.Body)
	}
	// Nobody views as themselves.
	client.From("/admin/users").Post("/admin/view-as/"+ada.ID, nil).AssertRedirect("/admin/users")

	client.Post("/admin/view-as/"+mary.ID, nil).AssertRedirect("/admin/")
	got := events(t, client, audit.AccessSimulated)
	if len(got) != 1 || got[0].ActorID != ada.ID || got[0].SubjectID != mary.ID || got[0].Data["title"] != "Mary" {
		t.Fatalf("access.simulated: %+v", got)
	}

	home := adminProps(t, client, "/admin/")
	pannier := home["pannier"].(map[string]any)
	viewing, _ := pannier["viewingAs"].(map[string]any)
	if viewing["name"] != "Mary" || viewing["by"] != "Ada" || viewing["roleLabel"] != "Writer" {
		t.Fatalf("banner: %v", pannier["viewingAs"])
	}
	if user := home["auth"].(map[string]any)["user"].(map[string]any); user["id"] != mary.ID {
		t.Fatalf("the admin is shown as %v", user)
	}
	var names []string
	for _, c := range pannier["collections"].([]any) {
		names = append(names, c.(map[string]any)["name"].(string))
	}
	if !slices.Equal(names, []string{"articles"}) || pannier["tools"].(map[string]any)["users"] != false || pannier["notifications"] != nil {
		t.Fatalf("the sidebar is not Mary's: %v %v", names, pannier["tools"])
	}

	// The reasons next to locked things are those Mary sees herself.
	shown := adminProps(t, client, "/admin/collections/articles/"+theirs)
	for _, path := range []string{"document.can.update.reason", "document.can.update.allowed", "document.can.delete.reason"} {
		if a, b := lookup(own, path), lookup(shown, path); a != b || a == nil {
			t.Errorf("%s: Mary sees %v, viewing as Mary shows %v", path, a, b)
		}
	}
	if reason := lookup(shown, "document.can.update.reason"); reason != "The Writer role may update only articles they own; Ada owns this one." {
		t.Errorf("the locked record's reason: %v", reason)
	}
	if !strings.Contains(client.Get("/admin/collections/articles/"+mine).AssertOK().Body, "The Writer role may read Slug but not change it.") {
		t.Error("the read-only slug has no reason")
	}
	// What Mary may not read is not there.
	client.Get("/admin/collections/authors").AssertForbidden()

	// Her own account, tokens and passkeys are not shown.
	client.Get("/admin/account").AssertRedirect("/admin/")
	client.WithHeader("Accept", "application/json").Get("/admin/notifications/summary").AssertForbidden()

	// A write is refused, with the reason, and nothing changes.
	client.From("/admin/collections/articles/"+mine).WithHeader("X-Inertia", "true").Patch("/admin/collections/articles/"+mine, url.Values{"title": {"Changed"}}).
		AssertRedirect("/admin/collections/articles/" + mine)
	if flash := adminProps(t, client, "/admin/")["flash"].(map[string]any)["error"]; flash != "You are viewing the admin as Mary, so nothing can be changed. Stop viewing as Mary to make changes." {
		t.Fatalf("flash: %v", flash)
	}
	client.PatchJSON("/admin/collections/articles/"+mine, map[string]any{"title": "Changed"}).AssertForbidden()
	client.AssertDatabaseHas("articles", map[string]any{"id": mine, "title": "Mine"})

	// Stopping goes back to Mary's access, as Ada.
	client.Post("/admin/view-as/stop", nil).AssertRedirect("/admin/view-as/" + mary.ID)
	home = adminProps(t, client, "/admin/")
	if home["pannier"].(map[string]any)["viewingAs"] != nil || home["auth"].(map[string]any)["user"].(map[string]any)["id"] != ada.ID {
		t.Fatal("still viewing as Mary")
	}
	client.From("/admin/collections/articles/"+mine).WithHeader("X-Inertia", "true").PatchJSON("/admin/collections/articles/"+mine, map[string]any{"title": "Changed"})
	client.AssertDatabaseHas("articles", map[string]any{"id": mine, "title": "Changed"})
}

func TestViewAsRefusesEveryWriteRoute(t *testing.T) {
	client, _, mary, _, _ := viewAsSite(t)
	testkit.SignIn(client, "ada@example.com", testkit.Password).AssertOK()
	client.Post("/admin/view-as/"+mary.ID, nil).AssertRedirect("/admin/")

	var routes []struct {
		Methods []string `json:"methods"`
		URI     string   `json:"uri"`
		Name    string   `json:"name"`
	}
	out := client.Command("route:list --json --path /admin").AssertSuccessful()
	if err := json.Unmarshal([]byte(out.Stdout), &routes); err != nil {
		t.Fatal(err)
	}
	// Signing out, stopping, the three that only work something out for
	// the form, and the live preview, which reads; the routes before
	// signing in are for guests.
	allowed := []string{"logout", "viewAs.stop", "seo", "tree.path", "moves", "preview.open", "preview.save"}
	guest := regexp.MustCompile(`^pannier\.admin\.(login|language|setup|password|passkeys\.(options|signIn)|invite)`)
	param := regexp.MustCompile(`\{[^}]+\}`)
	checked := 0
	for _, r := range routes {
		name := strings.TrimPrefix(r.Name, "pannier.admin.")
		if slices.Contains(allowed, name) || guest.MatchString(r.Name) || !strings.HasPrefix(r.Name, "pannier.admin.") {
			continue
		}
		for _, method := range r.Methods {
			if method == http.MethodGet || method == http.MethodHead {
				continue
			}
			path := param.ReplaceAllStringFunc(r.URI, func(p string) string {
				if p == "{collection}" {
					return "articles"
				}
				return "01938a00-0000-7000-8000-000000000001"
			})
			var res *webtest.Response
			switch method {
			case http.MethodPost:
				res = client.PostJSON(path, map[string]any{})
			case http.MethodPut:
				res = client.PutJSON(path, map[string]any{})
			case http.MethodPatch:
				res = client.PatchJSON(path, map[string]any{})
			case http.MethodDelete:
				res = client.DeleteJSON(path)
			default:
				t.Errorf("%s %s: a method the test does not send", method, path)
				continue
			}
			if res.Status != http.StatusForbidden || !strings.Contains(res.Body, "nothing can be changed") {
				t.Errorf("%s %s (%s) answered %d: %.120s", method, path, name, res.Status, res.Body)
			}
			checked++
		}
	}
	if checked < 60 {
		t.Fatalf("only %d write routes checked", checked)
	}
	// Starting again while viewing is a write too.
	client.PostJSON("/admin/view-as/"+mary.ID, nil).AssertForbidden()
}

func TestOnlyFullAccessMayViewAs(t *testing.T) {
	client, _, mary, _, _ := viewAsSite(t)
	makeUser(t, client, "edith@example.com", "Edith", "editor")
	testkit.SignIn(client, "edith@example.com", testkit.Password).AssertOK()
	client.Get("/admin/view-as/" + mary.ID).AssertForbidden()
	client.From("/admin/users").Post("/admin/view-as/"+mary.ID, nil).AssertRedirect("/admin/users")
	if props := adminProps(t, client, "/admin/"); props["pannier"].(map[string]any)["viewingAs"] != nil {
		t.Fatalf("an editor views as someone: %v", props["pannier"].(map[string]any)["viewingAs"])
	}
	if len(events(t, client, audit.AccessSimulated)) != 0 {
		t.Fatal("a refused start was recorded")
	}
}

// lookup reads a dotted path from props.
func lookup(props map[string]any, path string) any {
	var cur any = props
	for _, key := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[key]
	}
	return cur
}

// A role that changes only its own records of a localized collection may
// edit its own record in each locale: the locale panel asked whether the
// role may update every record, and locked the whole form.
func TestOwnUpdateEditsEveryLocale(t *testing.T) {
	client, g := newApp(t, func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Fields[0].Localized = true
			}
		}
	}, nil)
	makeRole(t, client, "writer", "Writer", map[string][]access.Action{"articles": {access.Read, access.Create, access.Own(access.Update)}})
	mary := makeUser(t, client, "mary@example.com", "Mary", "writer")
	mine, err := engine.Store(g).Create(client.Context(), mary.Principal(), "articles", map[string]any{"title": "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "mary@example.com", testkit.Password).AssertOK()
	props := adminProps(t, client, "/admin/collections/articles/"+mine["id"].(string))
	for _, code := range []string{"en", "fr"} {
		if lookup(props, "document.locale.locales."+code+".canEdit") != true {
			t.Errorf("%s: %v", code, lookup(props, "document.locale.locales."+code))
		}
	}
}

// While viewing as a user, what the admin records is the administrator's
// doing: reading a form's submissions as Mary is recorded as Ada, viewing
// as Mary, never as Mary, who read nothing.
func TestViewAsRecordsTheAdministratorNotTheUser(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	form := publishContact(t, api, nil)
	sub := client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated().JSON[map[string]any]()["id"].(string)
	if _, err := accounts.CreateRole(client.Context(), system, accounts.RoleInput{
		Name: "leads", Label: "Leads",
		Permissions: map[string][]access.Action{access.SubmissionsOf(form): {access.Read}},
	}); err != nil {
		t.Fatal(err)
	}
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	mary := makeUser(t, client, "mary@example.com", "Mary", "leads")
	testkit.SignIn(client, "ada@example.com", testkit.Password).AssertOK()
	client.Post("/admin/view-as/"+mary.ID, nil).AssertRedirect("/admin/")

	client.Get("/admin/forms/" + form + "/submissions").AssertOK()
	client.Get("/admin/forms/" + form + "/submissions?open=" + sub).AssertOK()
	for _, name := range []string{"submission.listed", "submission.viewed"} {
		got := events(t, client, name)
		if len(got) == 0 {
			t.Errorf("%s was not recorded", name)
			continue
		}
		for _, e := range got {
			if e.ActorID != ada.ID || e.Data["viewing_as"] != "Mary" || e.Data["viewing_as_id"] != mary.ID {
				t.Errorf("%s recorded as %s (%s) with %v, want Ada viewing as Mary", name, e.ActorName, e.ActorID, e.Data)
			}
		}
	}
	// Opened again within the hour, it is not recorded twice.
	client.Get("/admin/forms/" + form + "/submissions?open=" + sub).AssertOK()
	if n := len(events(t, client, "submission.viewed")); n != 1 {
		t.Fatalf("submission.viewed recorded %d times", n)
	}
	// Nothing at all is recorded as Mary.
	if list, _ := audit.List(client.Context(), audit.Query{ActorKind: access.User, ActorID: mary.ID, Limit: 50}); len(list) != 0 {
		t.Fatalf("events recorded as Mary: %+v", list)
	}
}
