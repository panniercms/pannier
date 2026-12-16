package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Field rules (ADR 0043, phase 1) over HTTP: hidden fields absent from the
// REST API, filters and sorts on them answered byte for byte like unknown
// fields, writes refused with the reason, and the roles' save checks.

func TestFieldRulesOverTheAPI(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "website": "https://secret.example"}).
		AssertCreated().JSON[map[string]any]()["id"].(string)

	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{"articles": {access.Read, access.Update}},
		Fields:      map[string]access.FieldRules{"articles": {"website": access.FieldHidden, "slug": access.FieldReadOnly}},
	}); err != nil {
		t.Fatal(err)
	}
	author := client.WithToken(testkit.Token(t, client, "mary@example.com", "author"))

	author.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello").AssertJSONMissingPath("website")
	author.GetJSON("/api/v1/articles").AssertOK().AssertJSONMissingPath("data.0.website")
	author.GetJSON("/api/v1/articles/" + id + "/versions").AssertOK().AssertJSONMissingPath("data.0.snapshot.website")
	author.GetJSON("/api/v1/articles/" + id + "?version=1").AssertOK().AssertJSONMissingPath("website")
	editor.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("website", "https://secret.example")

	// Asking about a hidden field answers exactly like asking about one
	// that does not exist: same status, same body but for the name (the
	// error renderer's key order varies, so the bodies are compared
	// decoded).
	decoded := func(body string) any {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, query := range []string{"filter[%s]=x", "filter[%s][null]=true", "sort=%s", "fields=title,%s", "search=x&sort=-%s"} {
		hidden := author.GetJSON("/api/v1/articles?" + strings.ReplaceAll(query, "%s", "website"))
		unknown := author.GetJSON("/api/v1/articles?" + strings.ReplaceAll(query, "%s", "nopenop"))
		if hidden.Status != http.StatusUnprocessableEntity || hidden.Status != unknown.Status ||
			!reflect.DeepEqual(decoded(hidden.Body), decoded(strings.ReplaceAll(unknown.Body, "nopenop", "website"))) {
			t.Errorf("%s:\n hidden  %d %s\n unknown %d %s", query, hidden.Status, hidden.Body, unknown.Status, unknown.Body)
		}
	}

	// Writes: a read-only field may be sent back as it is, not changed;
	// a hidden one not at all.
	slug := author.GetJSON("/api/v1/articles/" + id).JSON[map[string]any]()["slug"]
	author.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Hello again", "slug": slug}).AssertOK().AssertJSONMissingPath("website")
	author.PatchJSON("/api/v1/articles/"+id, map[string]any{"slug": "other"}).AssertForbidden().
		AssertJSONPath("message", "The Author role may read Slug but not change it.")
	author.PatchJSON("/api/v1/articles/"+id, map[string]any{"website": nil}).AssertForbidden().
		AssertJSONPath("message", "The Author role may not change Website.")
	editor.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("website", "https://secret.example").AssertJSONPath("title", "Hello again")
}

func TestAdminRoleFieldRules(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")

	// The matrix unfolds each collection into its fields.
	client.Get("/admin/roles").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("subjects.1.name", "authors").Equals("subjects.1.fields.0.path", "name").
			Equals("subjects.2.fields.0.neverHidden", true).Etc()
	})

	// A role that creates articles may not lock their required title,
	// nor hide it, nor name a field that does not exist.
	client.PostJSON("/admin/roles", map[string]any{
		"name": "clerk", "label": "Clerk",
		"permissions": map[string]any{"articles": []string{"read", "create"}},
		"fields":      map[string]any{"articles": map[string]any{"title": "read", "nope": "hidden"}},
	}).AssertUnprocessable().AssertJSONPath("errors.fields.0", "Articles have no field \"nope\".").
		AssertJSONPath("errors.fields.1", "Clerk may create articles but cannot set Title, which is required and has no default. Give Title a default, let Clerk change it, or take away create.")
	if _, err := accounts.FindRole(ctx, "clerk"); err == nil {
		t.Fatal("the role was created")
	}

	client.PostJSON("/admin/roles", map[string]any{
		"name": "author", "label": "Author",
		"permissions": map[string]any{"articles": []string{"read", "update"}},
		"fields":      map[string]any{"articles": map[string]any{"slug": "read", "website": "hidden"}},
	}).AssertRedirect("/admin/roles/author")
	role, err := accounts.FindRole(ctx, "author")
	if err != nil || role.Def().Fields["articles"]["website"] != access.FieldHidden {
		t.Fatalf("stored: %+v, %v", role.Def().Fields, err)
	}
	// A save without fields keeps them; the role's history names them.
	client.PatchJSON("/admin/roles/author", map[string]any{"label": "Authors", "permissions": map[string]any{"articles": []string{"read", "update"}}}).
		AssertRedirect("/admin/roles/author")
	if role, _ := accounts.FindRole(ctx, "author"); role.Def().Fields["articles"]["slug"] != access.FieldReadOnly {
		t.Errorf("fields after a save without them: %+v", role.Def().Fields)
	}
	client.Command("pannier:user mary@example.com --role author --password long-enough-password").AssertSuccessful()

	// The editor leaves the hidden field out and locks the read-only one,
	// with its reason.
	client.PostJSON("/admin/logout", nil)
	testkit.SignIn(client, "mary@example.com", "long-enough-password").AssertRedirect("/admin/")
	page := client.Get("/admin/collections/articles/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.0.name", "title").Equals("collection.fields.1.name", "slug").
			Equals("collection.fields.1.locked", true).
			Equals("collection.fields.1.lockedReason", "The Authors role may read Slug but not change it.").Etc()
	})
	if strings.Contains(page.Body, "website") {
		t.Error("the editor names the hidden field")
	}
}

// describe_content leaves out what the token's role hides and marks what it
// may not change (ADR 0039, note of 2026-12-10); reads leave hidden fields
// out.
func TestAgentToolsFollowFieldRules(t *testing.T) {
	client, _ := agentApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "products" {
				c.Fields = append(c.Fields, schema.Integer("cost"), schema.Text("code"))
			}
		}
	})
	if _, err := accounts.CreateRole(client.Context(), access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{"products": {access.Read, access.Update, access.Publish}, access.Media: {access.Read, access.Create}},
		Fields:      map[string]access.FieldRules{"products": {"cost": access.FieldHidden, "code": access.FieldReadOnly}},
	}); err != nil {
		t.Fatal(err)
	}
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := editor.PostJSON("/api/v1/products", map[string]any{"name": "Kettle", "cost": 12, "code": "K1"}).
		AssertCreated().JSON[map[string]any]()["id"]
	s := testkit.Connect(t, client, testkit.AgentToken(t, client, "mary@example.com", "author", "--allow products=read,update,publish"), "")

	out := testkit.MustCall(t, s, "describe_content", map[string]any{"collection": "products"})
	fields := out["collections"].([]any)[0].(map[string]any)["fields"].([]any)
	if len(fields) != 2 {
		t.Errorf("fields = %v", fields)
	}
	for _, raw := range fields {
		f := raw.(map[string]any)
		switch f["name"] {
		case "cost":
			t.Error("describe_content lists a hidden field")
		case "code":
			if f["readOnly"] != true || f["readOnly_text"] != "You may read but not change this." {
				t.Errorf("code = %v", f)
			}
		}
	}
	got := testkit.MustCall(t, s, "get_record", map[string]any{"collection": "products", "id": id})["data"].(map[string]any)
	if _, ok := got["cost"]; ok || got["code"] != "K1" {
		t.Errorf("get_record = %v", got)
	}
	if out, isErr := testkit.Call(t, s, "update_record", map[string]any{"collection": "products", "id": id, "version": 1, "values": map[string]any{"code": "K2"}}); !isErr ||
		!strings.Contains(fmt.Sprint(out), "The Author role may read Code but not change it.") {
		t.Errorf("an agent changed a read-only field: %v", out)
	}
	if out, isErr := testkit.Call(t, s, "update_record", map[string]any{"collection": "products", "id": id, "version": 1, "values": map[string]any{"name": "Kettle 2"}}); isErr {
		t.Errorf("an agent could not change an editable field: %v", out)
	}
}

// A role that hides a field covers no role that shows it, even one that
// holds only own grants (security review M3): no token, assignment,
// invite or new role gets round the hidden field that way.
func TestFieldRulesBoundOwnOnlyRoles(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "website": "https://secret.example"}).AssertCreated()

	if _, err := accounts.CreateRole(ctx, console, accounts.RoleInput{
		Name: "mine", Label: "Mine",
		Permissions: map[string][]access.Action{"articles": {access.Own(access.Read), access.Own(access.Update)}},
	}); err != nil {
		t.Fatal(err)
	}
	manager := accounts.RoleInput{
		Name: "manager", Label: "Manager",
		Permissions: map[string][]access.Action{
			"articles":   {access.Read, access.Update},
			access.Users: {access.Read, access.Create, access.Update}, access.Roles: {access.Read, access.Create},
		},
	}
	if _, err := accounts.CreateRole(ctx, console, manager); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user mary@example.com --role manager --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:token mary@example.com --role mine").AssertSuccessful()
	mine := client.WithToken(testkit.TokenPattern.FindString(out.Stdout))
	mine.GetJSON("/api/v1/articles").AssertOK()

	// Hiding the field from Mary's role stops the token she made before.
	manager.Name = ""
	manager.Fields = map[string]access.FieldRules{"articles": {"website": access.FieldHidden}}
	if _, err := accounts.UpdateRole(ctx, console, "manager", manager); err != nil {
		t.Fatal(err)
	}
	mine.GetJSON("/api/v1/articles").AssertForbidden()

	// And she cannot make a new one.
	mary, err := accounts.FindUserByEmail(ctx, "mary@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.CreateToken(ctx, mary.Principal(), mary, accounts.TokenInput{Name: "Own", Role: "mine"}); err == nil {
		t.Fatal("a token with an own-only role that shows a field the user's role hides")
	}

	// In the admin she may not give the role, invite with it, nor make a
	// role like it.
	client.Command("pannier:user eve@example.com --role manager --password long-enough-password").AssertSuccessful()
	eve, _ := accounts.FindUserByEmail(ctx, "eve@example.com")
	testkit.SignIn(client, "mary@example.com", "long-enough-password").AssertRedirect("/admin/")
	refused := "The Mine role allows more than yours, so you cannot give it, change it or change its users."
	client.From("/admin/users/"+eve.ID).PatchJSON("/admin/users/"+eve.ID, map[string]any{
		"name": "Eve", "email": "eve@example.com", "role": "mine",
	}).AssertInertiaMatches(func(props *webtest.JSON) { props.Equals("flash.error", refused).Etc() })
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{
		"name": "Ray", "email": "ray@example.com", "role": "mine",
	}).AssertInertiaMatches(func(props *webtest.JSON) { props.Equals("flash.error", refused).Etc() })
	client.From("/admin/roles").PostJSON("/admin/roles", map[string]any{
		"name": "mine2", "label": "Mine too",
		"permissions": map[string]any{"articles": []string{"read:own"}},
	}).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.error", "The Mine too role allows more than yours, so you cannot give it, change it or change its users.").Etc()
	})
	if u, _ := accounts.FindUserByEmail(ctx, "eve@example.com"); u.Role != "manager" {
		t.Errorf("Eve's role = %s", u.Role)
	}
	if _, err := accounts.FindRole(ctx, "mine2"); err == nil {
		t.Error("the role was created")
	}
}
