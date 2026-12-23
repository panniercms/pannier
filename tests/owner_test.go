package tests

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Own records (ADR 0043, phase 2) over HTTP: the REST API's 404s and 403s,
// _owner in reads, filters and writes, the roles' save checks, and what
// happens to a user's records when they leave.

func TestOwnRecordsOverTheAPI(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	for _, role := range []accounts.RoleInput{
		{Name: "contributor", Label: "Contributor", Permissions: map[string][]access.Action{
			"articles": {access.Read, access.Create, access.Own(access.Update), access.Own(access.Delete)},
		}},
		{Name: "reader", Label: "Reader", Permissions: map[string][]access.Action{
			"articles": {access.Own(access.Read)},
		}},
	} {
		if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), role); err != nil {
			t.Fatal(err)
		}
	}
	mary := client.WithToken(testkit.Token(t, client, "mary@example.com", "contributor"))
	grace := client.WithToken(testkit.Token(t, client, "grace@example.com", "contributor"))
	editor := client.WithToken(testkit.Token(t, client, "edith@example.com", "editor"))
	maryUser, err := accounts.FindUserByEmail(ctx, "mary@example.com")
	if err != nil {
		t.Fatal(err)
	}
	graceUser, _ := accounts.FindUserByEmail(ctx, "grace@example.com")

	// A token's records are its user's.
	mine := mary.PostJSON("/api/v1/articles", map[string]any{"title": "Mary's"}).AssertCreated().
		AssertJSONPath("_owner", "user:"+maryUser.ID).JSON[map[string]any]()["id"].(string)
	theirs := grace.PostJSON("/api/v1/articles", map[string]any{"title": "Grace's"}).AssertCreated().
		JSON[map[string]any]()["id"].(string)

	// Read for every record, update and delete for one's own.
	mary.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(2))
	mary.GetJSON("/api/v1/articles?filter[_owner]=me").AssertOK().AssertJSONPath("total", float64(1)).
		AssertJSONPath("data.0.id", mine)
	mary.PatchJSON("/api/v1/articles/"+theirs, map[string]any{"title": "Taken"}).AssertForbidden().
		AssertJSONPath("message", "The Contributor role may update only articles they own; grace owns this one.")
	mary.DeleteJSON("/api/v1/articles/" + theirs).AssertForbidden()
	mary.PatchJSON("/api/v1/articles/"+mine, map[string]any{"title": "Mine, edited"}).AssertOK()

	// The owner is read-only under own grants; an Editor may hand it on.
	mary.PatchJSON("/api/v1/articles/"+mine, map[string]any{"_owner": "user:" + maryUser.ID}).AssertOK()
	mary.PatchJSON("/api/v1/articles/"+mine, map[string]any{"_owner": graceUser.ID}).AssertForbidden().
		AssertJSONPath("message", "The Contributor role may not change who owns articles: that needs permission to update all of them.")
	editor.PatchJSON("/api/v1/articles/"+mine, map[string]any{"_owner": graceUser.ID}).AssertOK().
		AssertJSONPath("_owner", "user:"+graceUser.ID)
	editor.GetJSON("/api/v1/articles/"+mine+"/versions").AssertOK().AssertJSONPath("data.0.changed.0", "_owner")
	mary.PatchJSON("/api/v1/articles/"+mine, map[string]any{"title": "No longer mine"}).AssertForbidden()
	editor.PatchJSON("/api/v1/articles/"+mine, map[string]any{"_owner": "not-a-user"}).AssertUnprocessable()

	// Read for one's own: someone else's is a 404, and counts leave it out.
	reader := client.WithToken(testkit.Token(t, client, "rita@example.com", "reader"))
	ritaUser, _ := accounts.FindUserByEmail(ctx, "rita@example.com")
	editor.PatchJSON("/api/v1/articles/"+theirs, map[string]any{"_owner": ritaUser.ID}).AssertOK()
	reader.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.id", theirs)
	reader.GetJSON("/api/v1/articles/" + mine).AssertNotFound()
	reader.GetJSON("/api/v1/articles/" + mine + "/versions").AssertNotFound()
	reader.GetJSON("/api/v1/articles?sort=_owner").AssertUnprocessable()

	// Guests never see who owns a record.
	if _, err := accounts.UpdateRole(ctx, access.SystemPrincipal("Test"), "public", accounts.RoleInput{
		Label: "Public", Permissions: map[string][]access.Action{"articles": {access.Read}},
	}); err != nil {
		t.Fatal(err)
	}
	client.GetJSON("/api/v1/articles/" + theirs).AssertOK().AssertJSONMissingPath("_owner")
}

func TestRolesRefuseOwnGrantsWhereThereIsNoOwner(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{
			Name: "settings", Label: "Site settings", Single: true, Fields: []*schema.Field{schema.Text("tagline")},
		})
	})
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")

	client.PostJSON("/admin/roles", map[string]any{
		"name": "clerk", "label": "Clerk",
		"permissions": map[string]any{"@media": []string{"read:own"}},
	}).AssertUnprocessable().AssertJSONPath("errors.permissions.0", "Only collections have owners, so the media library can be given for all or none, not for own records only.")
	client.PostJSON("/admin/roles", map[string]any{
		"name": "clerk", "label": "Clerk",
		"permissions": map[string]any{"settings": []string{"read", "update:own"}},
	}).AssertUnprocessable().AssertJSONPath("errors.permissions.0", "Site settings hold one record, which nobody owns, so they can be given for all records or none, not own records only.")
	client.PostJSON("/admin/roles", map[string]any{
		"name": "author", "label": "Author",
		"permissions": map[string]any{"articles": []string{"read", "create", "update:own", "delete:own"}},
	}).AssertRedirect("/admin/roles/author")
	role, err := accounts.FindRole(client.Context(), "author")
	if err != nil || role.Def().Reaches(access.Update, "articles") != access.ReachOwn {
		t.Fatalf("stored %v, %v", role.Def().Permissions, err)
	}
	// The matrix offers own records on collections, not on a single one.
	client.Get("/admin/roles/author").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("subjects.0.owned", true).Equals("selected.role.permissions.articles.2", "update:own").Etc()
	})
}

func TestTransferAndDeleteAskWhereRecordsGo(t *testing.T) {
	client, g := newApp(t, nil, nil)
	ctx := client.Context()
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	mary := client.WithToken(testkit.Token(t, client, "mary@example.com", "editor"))
	client.Command("pannier:user grace@example.com --name Grace --role editor --password long-enough-password").AssertSuccessful()
	maryUser, _ := accounts.FindUserByEmail(ctx, "mary@example.com")
	graceUser, _ := accounts.FindUserByEmail(ctx, "grace@example.com")
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		ids = append(ids, mary.PostJSON("/api/v1/articles", map[string]any{"title": title}).AssertCreated().JSON[map[string]any]()["id"].(string))
	}
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")

	// Her menu offers Transfer records…, with what she owns.
	client.Get("/admin/users/" + maryUser.ID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.user.owned.0.name", "articles").Equals("selected.user.owned.0.count", float64(3)).Etc()
	})
	client.From("/admin/users/"+maryUser.ID).PostJSON("/admin/users/"+maryUser.ID+"/transfer-records", map[string]any{"to": graceUser.ID}).
		AssertRedirect("/admin/users/" + maryUser.ID)
	owned, err := engine.Store(g).OwnedRecords(ctx, graceUser.ID)
	if err != nil || owned["articles"] != 3 {
		t.Fatalf("Grace owns %v, %v", owned, err)
	}
	events, err := audit.List(ctx, audit.Query{Events: []string{audit.RecordsTransferred}})
	if err != nil || len(events) != 1 || events[0].SubjectID != maryUser.ID || events[0].Data["count"] != float64(3) {
		t.Fatalf("audit: %+v, %v", events, err)
	}

	// Deleting Grace asks first.
	client.From("/admin/users/"+graceUser.ID).DeleteJSON("/admin/users/"+graceUser.ID).AssertUnprocessable().
		AssertJSONPath("errors.records.0", "Grace owns records. Choose who gets them, or leave them without an owner, before removing Grace.")
	client.From("/admin/users/"+graceUser.ID).DeleteJSON("/admin/users/"+graceUser.ID, map[string]any{"records": "none"}).
		AssertRedirect("/admin/users")
	r, err := engine.Store(g).Get(ctx, access.SystemPrincipal("Test"), "articles", ids[0])
	if err != nil || r["_owner"] != nil {
		t.Fatalf("after the delete: owner %v, %v", r["_owner"], err)
	}

	// pannier:user --transfer-records does it from scripts.
	if _, err := engine.Store(g).Update(ctx, access.SystemPrincipal("Test"), "articles", ids[1], map[string]any{"_owner": maryUser.ID}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user mary@example.com --transfer-records ada@example.com").AssertSuccessful().
		AssertErrorOutputContains("Gave 1 record(s) of mary@example.com")
	ada, _ := accounts.FindUserByEmail(ctx, "ada@example.com")
	if r, _ := engine.Store(g).Get(ctx, access.SystemPrincipal("Test"), "articles", ids[1]); r["_owner"] != access.OwnerRef(ada.ID) {
		t.Errorf("after the command: owner %v", r["_owner"])
	}
}

// The Contributor pattern (ADR 0043): everyone's posts readable, one's own
// drafts and changes. The editor opens one's own working copy, and someone
// else's published copy read-only, saying why.
func TestContributorInTheAdmin(t *testing.T) {
	client, g := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{
			Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{schema.Text("title", schema.Required)},
		})
	}, laravel.Options{}, nil)
	ctx := client.Context()
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "contributor", Label: "Contributor", Permissions: map[string][]access.Action{
			"posts": {access.Read, access.Create, access.Own(access.Update), access.Own(access.Preview), access.Own(access.Publish)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:user mary@example.com --name Mary --role contributor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user grace@example.com --name Grace --role editor --password long-enough-password").AssertSuccessful()
	mary, _ := accounts.FindUserByEmail(ctx, "mary@example.com")
	grace, _ := accounts.FindUserByEmail(ctx, "grace@example.com")
	mine, err := engine.Store(g).Create(ctx, accountPrincipal(mary), "posts", map[string]any{"title": "Mary's draft"})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := engine.Store(g).Create(ctx, accountPrincipal(grace), "posts", map[string]any{"title": "Grace's", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "mary@example.com", "long-enough-password").AssertRedirect("/admin/")

	// Her table lists her working copies.
	client.Get("/admin/collections/posts?filter[_owner]=me").AssertOK()
	client.Get("/admin/collections/posts/" + mine["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Mary's draft").Equals("document.can.update.allowed", true).
			Equals("document.can.preview.allowed", true).Equals("document.owner.name", "Mary").
			Equals("document.owner.change", false).Etc()
	})
	client.Get("/admin/collections/posts/" + theirs["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "Grace's").
			Equals("document.can.update.allowed", false).
			Equals("document.can.update.reason", "The Contributor role may update only posts they own; Grace owns this one.").
			Equals("document.can.preview.allowed", false).Etc()
	})
	// A save is refused, and goes back to the page with the reason.
	client.PatchJSON("/admin/collections/posts/"+theirs["id"].(string), map[string]any{"title": "Mine now"}).AssertOK()
	if r, _ := engine.Store(g).Get(ctx, access.SystemPrincipal("Test"), "posts", theirs["id"].(string)); r["title"] != "Grace's" {
		t.Errorf("someone else's post changed: %v", r["title"])
	}
}

func accountPrincipal(u accounts.User) access.Principal { return u.Principal() }

// Owner controls show only where owners mean something (ADR 0043): on a
// collection with drafts, which My drafts lists by owner, and on one a role
// reaches only as its records' owner. A collection without drafts that no
// role holds own grants on, such as bookings, has no Owner row and no Mine
// until a role is given its own records.
func TestOwnerControlsWhereOwnersAreUsed(t *testing.T) {
	client, g := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections,
			&schema.Collection{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{schema.Text("title", schema.Required)}},
			&schema.Collection{Name: "stays", Singular: "Stay", Kind: schema.Data, Fields: []*schema.Field{schema.Text("guest", schema.Required)}},
		)
	}, laravel.Options{}, nil)
	ctx := client.Context()
	client.Command("pannier:user grace@example.com --name Grace --role admin --password long-enough-password").AssertSuccessful()
	grace, _ := accounts.FindUserByEmail(ctx, "grace@example.com")
	post, err := engine.Store(g).Create(ctx, accountPrincipal(grace), "posts", map[string]any{"title": "A draft"})
	if err != nil {
		t.Fatal(err)
	}
	stay, err := engine.Store(g).Create(ctx, accountPrincipal(grace), "stays", map[string]any{"guest": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	testkit.SignIn(client, "grace@example.com", "long-enough-password").AssertRedirect("/admin/")

	client.Get("/admin/collections/posts/" + post["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.owned", true).Equals("document.owner.name", "Grace").Etc()
	})
	client.Get("/admin/collections/stays").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("collection.owned").Etc()
	})
	client.Get("/admin/collections/stays/" + stay["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("collection.owned").Missing("document.owner").Etc()
	})
	// The store kept the owner all along: an own grant shows it.
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "host", Label: "Host", Permissions: map[string][]access.Action{
			"stays": {access.Read, access.Create, access.Own(access.Update)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	client.Get("/admin/collections/stays/" + stay["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.owned", true).Equals("document.owner.name", "Grace").Etc()
	})
}
