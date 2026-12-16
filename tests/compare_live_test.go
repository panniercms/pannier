package tests

import (
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/testkit"
)

// "Compare with live" (ADR 0024, note of 2026-12-11): the editor asks for
// the published version's values, which it shows beside the draft. They
// are read as History reads them: only by a role that reads drafts, and
// without the fields the role hides.
func TestAdminVersionValues(t *testing.T) {
	client := newDraftsClient(t)
	ctx := client.Context()
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")

	client.PostJSON("/admin/collections/articles", map[string]any{"title": "First", "website": "https://secret.example"}).
		AssertRedirectContains("/admin/collections/articles/")
	var id string
	client.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { id = v; return v != "" }).Etc()
	})
	page := "/admin/collections/articles/" + id
	client.From(page).PostJSON(page+"/publish", map[string]any{"_version": 1}).AssertRedirect(page)
	client.From(page).PatchJSON(page, map[string]any{"title": "Second", "website": "https://other.example", "_version": 1}).
		AssertRedirect(page)

	// The live version is v1; the draft moved on.
	client.Get(page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record._status", "changed").
			Equals("document.record._published_version", float64(1)).Etc()
	})
	client.GetJSON(page+"/versions/1/values").AssertOK().
		AssertHeader("Cache-Control", "no-store").
		AssertJSONPath("number", float64(1)).
		AssertJSONPath("values.title", "First").
		AssertJSONPath("values.website", "https://secret.example")
	client.GetJSON(page + "/versions/99/values").AssertNotFound()
	client.GetJSON(page + "/versions/nope/values").AssertNotFound()

	// A role that hides Website reads the version without it, as its
	// History does.
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{"articles": {access.Read, access.Update, access.Preview}},
		Fields:      map[string]access.FieldRules{"articles": {"website": access.FieldHidden}},
	}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user mary@example.com --role author --password long-enough-password").AssertSuccessful()
	mary := client.NewBrowser()
	testkit.SignIn(mary, "mary@example.com", "long-enough-password")
	mary.GetJSON(page+"/versions/1/values").AssertOK().
		AssertJSONPath("values.title", "First").
		AssertJSONMissingPath("values.website")

	// A role that may not read drafts has no history to compare with.
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "reader", Label: "Reader",
		Permissions: map[string][]access.Action{"articles": {access.Read}},
	}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user rita@example.com --role reader --password long-enough-password").AssertSuccessful()
	rita := client.NewBrowser()
	testkit.SignIn(rita, "rita@example.com", "long-enough-password")
	rita.GetJSON(page + "/versions/1/values").AssertForbidden()
}
