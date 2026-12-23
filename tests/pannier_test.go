package tests

import (
	"bytes"
	"context"
	"image"
	pngenc "image/png"
	"net/http"
	"net/url"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests run Pannier inside a real Laravel Go application and talk to
// it over HTTP, the way the admin and API clients do.

func newClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return newClientWith(t, nil)
}

func newClientWith(t *testing.T, configure func(*pannier.Config)) *laraveltest.Client {
	t.Helper()
	client, _ := newApp(t, configure, nil)
	return client
}

// newApp is newClientWith that also returns Pannier, and runs the given
// seeders as the application's own.
func newApp(t *testing.T, configure func(*pannier.Config), seeders []laravel.Seeder) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, configure, laravel.Options{Seeders: seeders}, nil)
}

func TestAPIRequiresAToken(t *testing.T) {
	client := newClient(t)
	// Without a token, the Public role decides; it starts with nothing.
	client.GetJSON("/api/v1/articles").AssertForbidden().AssertJSONPath("message", "The Public role may not read articles.")
	client.PostJSON("/api/v1/articles", map[string]any{"title": "Hi"}).AssertUnauthorized()
	client.WithToken("pannier_1_not-a-real-token-at-all-0000000000000000000").GetJSON("/api/v1/articles").AssertUnauthorized()
	client.GetJSON("/api/v1/openapi.json").AssertOK().AssertJSONPath("openapi", "3.1.0")
}

func TestAPICreateUpdateAndHistory(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	api.PostJSON("/api/v1/articles", map[string]any{"title": "", "status": "archived"}).
		AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title field is required.").
		AssertJSONPath("errors.status.0", "The status field must be one of: draft, published.")

	created := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello there"}).
		AssertCreated().
		AssertJSONPath("slug", "hello-there").
		AssertJSONPath("_version", float64(1))
	id := created.JSON[map[string]any]()["id"].(string)

	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"status": "published"}).
		AssertOK().
		AssertJSONPath("_version", float64(2))

	// Rich text goes in and comes out as a document, tidied.
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"body": map[string]any{
		"type": "doc", "content": []any{map[string]any{
			"type": "paragraph", "attrs": map[string]any{"textAlign": nil},
			"content": []any{map[string]any{"type": "text", "text": "Hi", "marks": []any{map[string]any{"type": "bold"}}}},
		}},
	}}).AssertOK().
		AssertJSONPath("body.content.0.type", "paragraph").
		AssertJSONPath("body.content.0.content.0.marks.0.type", "bold")
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"body": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "script"}}}}).
		AssertUnprocessable().
		AssertJSONPath("errors.body.0", `The body field is not a valid rich text document: content[0]: "script" is not a rich text block.`)

	api.GetJSON("/api/v1/articles/"+id+"?version=1").AssertOK().AssertJSONPath("status", "draft")
	api.GetJSON("/api/v1/articles/"+id+"/versions").AssertOK().AssertJSONCount("data", 3)

	api.DeleteJSON("/api/v1/articles/" + id).AssertNoContent()
	api.GetJSON("/api/v1/articles/" + id).AssertNotFound()
	api.GetJSON("/api/v1/articles/"+id+"/versions").AssertOK().AssertJSONPath("data.0.op", string(version.Deleted))
}

func TestAPIChecksRoles(t *testing.T) {
	client := newClient(t)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	viewer := client.WithToken(testkit.Token(t, client, "alan@example.com", "viewer"))

	client.Command("pannier:role author --label Author --allow articles=read,create,update --allow authors=read").AssertSuccessful()
	author := client.WithToken(testkit.Token(t, client, "mary@example.com", "author"))

	viewer.PostJSON("/api/v1/authors", map[string]any{"name": "Nope"}).
		AssertForbidden().
		AssertJSONPath("message", "The Viewer role may not create authors.")

	id := editor.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	viewer.GetJSON("/api/v1/authors/" + id).AssertOK()
	author.GetJSON("/api/v1/authors/" + id).AssertOK()
	author.PatchJSON("/api/v1/authors/"+id, map[string]any{"name": "Nope"}).
		AssertForbidden().
		AssertJSONPath("message", "The Author role may not update authors.")

	article := author.PostJSON("/api/v1/articles", map[string]any{"title": "Mine"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	author.DeleteJSON("/api/v1/articles/" + article).AssertForbidden()
	editor.DeleteJSON("/api/v1/articles/" + article).AssertNoContent()
	admin.DeleteJSON("/api/v1/authors/" + id).AssertNoContent()

	// Roles are data: taking delete away from editors applies at once.
	client.Command("pannier:role editor --allow *=read,create,update").AssertSuccessful()
	id = editor.PostJSON("/api/v1/authors", map[string]any{"name": "Grace"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	editor.DeleteJSON("/api/v1/authors/"+id).AssertForbidden().AssertJSONPath("message", "The Editor role may not delete authors.")
}

func TestTokenCannotOutrankItsUser(t *testing.T) {
	client := newClient(t)
	testkit.Token(t, client, "grace@example.com", "editor")
	client.Command("pannier:token grace@example.com --role admin").
		AssertFailed().
		AssertErrorOutputContains("A token cannot do more than its user.")
}

func TestHooksAndAuthorization(t *testing.T) {
	var saved []string
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Hooks = []pannier.Hook{{
			Collection: "articles",
			BeforeWrite: func(_ context.Context, e *store.Event) error {
				if e.Values["title"] == "Forbidden" {
					return store.Invalid("title", "This title is not allowed.")
				}
				return nil
			},
			AfterWrite: func(_ context.Context, e store.Event) { saved = append(saved, e.Record["id"].(string)) },
		}}
		// Nobody but the system may delete published articles' authors:
		// a rule written in code that wraps the roles.
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer {
			return access.AuthorizerFunc(func(ctx context.Context, p access.Principal, action access.Action, subject string) access.Decision {
				if subject == "authors" && action == access.Delete && p.Kind != access.System {
					return access.Decision{Reason: "Authors are never deleted."}
				}
				return roles.Decide(ctx, p, action, subject)
			})
		}
	})
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	admin.PostJSON("/api/v1/articles", map[string]any{"title": "Forbidden"}).
		AssertUnprocessable().
		AssertJSONPath("errors.title.0", "This title is not allowed.")
	id := admin.PostJSON("/api/v1/articles", map[string]any{"title": "Fine"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	if len(saved) != 1 || saved[0] != id {
		t.Fatalf("AfterWrite saw %v, want [%s]", saved, id)
	}

	author := admin.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	admin.DeleteJSON("/api/v1/authors/"+author).AssertForbidden().AssertJSONPath("message", "Authors are never deleted.")
}

func TestAdminSignInAndEdit(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()

	client.Get("/admin/").AssertRedirect("/admin/login")
	client.Get("/admin/login").AssertOK().AssertInertia("Login")

	client.PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "wrong"}).
		AssertUnprocessable()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	client.Get("/admin/").AssertOK().AssertInertia("Home").AssertAuthenticated()

	client.Get("/admin/collections/articles/new").AssertOK().AssertInertia("Document")
	client.PostJSON("/admin/collections/authors", map[string]any{"name": "Ada"}).AssertRedirectContains("/admin/collections/authors/")
	var authorID string
	client.Get("/admin/collections/authors").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(id string) bool { authorID = id; return id != "" }).Etc()
	})
	client.PostJSON("/admin/collections/articles?search=From", map[string]any{"title": "From the admin", "author": authorID, "reviewers": []string{authorID}}).
		AssertRedirectContains("?search=From")

	// The list shows the author's name, not the ID.
	var articleID string
	client.Get("/admin/collections/articles").AssertOK().AssertInertia("Collection").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("list.page.data.0.title", "From the admin").
				Where("list.page.data.0.id", func(id string) bool { articleID = id; return id != "" }).
				Equals("list.titles.author."+authorID, "Ada").
				// The Content menu counts the documents of each collection.
				Equals("collections.0.name", "authors").Equals("collections.0.count", float64(1)).
				Equals("collections.1.name", "articles").Equals("collections.1.count", float64(1)).Etc()
		})

	// The document shows the names of the reviewers it links to.
	client.Get("/admin/collections/articles/" + articleID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.reviewers.0", authorID).
			Equals("document.titles.reviewers."+authorID, "Ada").
			Equals("document.options.reviewers.0.title", "Ada").
			Equals("collections.1.count", float64(1)).Equals("collections.1.canCreate", true).Etc()
	})
	// The author's details list the records that point at it: the article,
	// once, though it names Ada as author and as reviewer.
	client.Get("/admin/collections/authors/" + authorID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.usedBy.total", float64(1)).
			Equals("document.usedBy.records.0.collection", "articles").
			Equals("document.usedBy.records.0.id", articleID).
			Equals("document.usedBy.records.0.title", "From the admin").Etc()
	})
	client.Get("/admin/collections/articles/" + articleID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.usedBy.total", float64(0)).Etc()
	})

	// A save that started from an older version is refused.
	client.From("/admin/collections/articles/"+articleID).
		PatchJSON("/admin/collections/articles/"+articleID, map[string]any{"title": "Stale", "_version": 0}).
		AssertRedirect("/admin/collections/articles/" + articleID)
	client.From("/admin/collections/articles/"+articleID).
		PatchJSON("/admin/collections/articles/"+articleID, map[string]any{"title": "Edited", "_version": 1}).
		AssertRedirect("/admin/collections/articles/" + articleID)

	// Old versions can be viewed and restored.
	client.Get("/admin/collections/articles/" + articleID + "/versions/1").AssertOK().AssertInertia("Document").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("document.record.title", "From the admin").Equals("document.viewing", float64(1)).Etc()
		})
	client.PostJSON("/admin/collections/articles/"+articleID+"/versions/1/restore", nil).
		AssertRedirect("/admin/collections/articles/" + articleID)
	client.Get("/admin/collections/articles/" + articleID).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.record.title", "From the admin").Equals("document.latest", float64(3)).Etc()
	})

	// Deleted records stay reachable through history, and come back.
	client.Delete("/admin/collections/articles/" + articleID).AssertRedirect("/admin/collections/articles")
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.recent.data.activity.0.op", "delete").Etc()
	})
	client.Get("/admin/collections/articles/" + articleID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.deleted", true).Equals("document.viewing", float64(4)).Etc()
	})
	client.PostJSON("/admin/collections/articles/"+articleID+"/versions/4/restore", nil).
		AssertRedirect("/admin/collections/articles/" + articleID)
	client.Get("/admin/collections/articles/" + articleID).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.deleted", false).Etc()
	})

	// Search finds documents in every collection.
	client.GetJSON("/admin/search?q=Ada").AssertOK().AssertJSONPath("results.0.title", "Ada")
	// A picker searches one collection, and lists it when nothing is typed.
	client.GetJSON("/admin/search?collection=authors").AssertOK().
		AssertJSONPath("results.0.collection", "authors").AssertJSONPath("results.0.title", "Ada")
	client.GetJSON("/admin/search?collection=articles&q=Ada").AssertOK().AssertJSONCount("results", 0)

	// Editors cannot manage people by default.
	client.Get("/admin/users").AssertForbidden()
	client.Get("/admin/roles").AssertForbidden()
}

func TestAdminManagesPeople(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role people --label People --allow @users=read,create,update,delete --allow @roles=read").AssertSuccessful()
	client.Command("pannier:user pat@example.com --role people --password long-enough-password").AssertSuccessful()

	signIn := func(email string) {
		client.PostJSON("/admin/logout", nil)
		client.From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"}).
			AssertRedirect("/admin/")
	}

	signIn("ada@example.com")
	// With nothing chosen, selected must reach the page as null, not {}.
	client.Get("/admin/users").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected", nil).Etc()
	})
	client.Get("/admin/roles").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected", nil).Etc()
	})
	client.PostJSON("/admin/roles", map[string]any{
		"name": "author", "label": "Author",
		"permissions": map[string]any{"articles": []string{"read", "create", "update"}},
	}).AssertRedirect("/admin/roles/author")
	client.Get("/admin/roles/author").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.role.permissions.articles.2", "update").Etc()
	})
	client.PostJSON("/admin/users/invites", map[string]any{
		"name": "Mary", "email": "mary@example.com", "role": "author",
	}).AssertRedirectContains("/admin/users/invites/")

	// A people manager may add users, but not give a role that allows more
	// than their own, and may not change roles.
	signIn("pat@example.com")
	client.Get("/admin/users").AssertOK()
	client.From("/admin/users/new").PostJSON("/admin/users/invites", map[string]any{
		"name": "Eve", "email": "eve@example.com", "role": "admin",
	}).AssertRedirect("/admin/users/new").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.error", "The Administrator role allows more than yours, so you cannot give it, change it or change its users.").Etc()
	})
	client.Get("/admin/users?status=invited").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("invites", func(invites []any) bool { return len(invites) == 1 }).Etc()
	})
	client.PostJSON("/admin/users/invites", map[string]any{
		"name": "Ray", "email": "ray@example.com", "role": "people",
	}).AssertRedirectContains("/admin/users/invites/")
	client.From("/admin/roles/author").
		PatchJSON("/admin/roles/author", map[string]any{"label": "Author", "super": true}).
		AssertRedirect("/admin/roles/author").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("selected.role.super", false).Equals("flash.error", "The People role may not update roles.").Etc()
		})

	// Tokens: shown once, then only listed.
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{"name": "CI"}).
		AssertRedirect("/admin/account").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Where("flash.token", func(tok string) bool { return testkit.TokenPattern.MatchString(tok) }).
				Equals("tokens.0.name", "CI").Etc()
		})
	client.Get("/admin/account").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.token", "").Etc()
	})
}

func TestSetupLinkCreatesTheFirstAdmin(t *testing.T) {
	client := newClient(t)
	client.Get("/admin/login").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("needsSetup", true).Etc()
	})
	// A wrong or used setup link gets the page a used reset link gets.
	client.Get("/admin/setup/not-the-token").AssertStatus(http.StatusGone).AssertInertia("LinkExpired")
}

func TestAPIMediaLibrary(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	reader := client.WithToken(testkit.Token(t, client, "vic@example.com", "viewer"))

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))

	// The type comes from the bytes, not the name.
	api.Upload("/api/v1/media", url.Values{"alt": {"A dot"}}, webtest.File{Field: "file", Name: "dot.gif", Content: png.Bytes()}).
		AssertCreated().
		AssertJSONPath("mime_type", "image/png").
		AssertJSONPath("filename", "dot.gif").
		AssertJSONPath("width", float64(3)).
		AssertJSONPath("alt", "A dot")
	page := reader.GetJSON("/api/v1/media?type=image/").AssertOK().AssertJSONCount("data", 1)
	item := page.JSON[map[string]any]()["data"].([]any)[0].(map[string]any)
	_, path, _ := strings.Cut(item["url"].(string), "/storage/")
	id := item["id"].(string)
	client.Disk("public").AssertExists(path)

	// Scripts in an SVG never reach the disk.
	api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "x.svg", Content: []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)}).
		AssertUnprocessable()
	reader.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "dot.png", Content: png.Bytes()}).AssertForbidden()

	api.PatchJSON("/api/v1/media/"+id, map[string]any{"alt": "Two dots"}).AssertOK().AssertJSONPath("_version", float64(2))
	api.PostJSON("/api/v1/articles", map[string]any{"title": "With cover", "cover": id}).AssertCreated()
	api.DeleteJSON("/api/v1/media/" + id).AssertStatus(http.StatusConflict)
	reader.GetJSON("/api/v1/media/"+id+"/versions").AssertOK().AssertJSONCount("data", 2)
}

func TestAPIImageVariants(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.ImagePresets = []store.ImagePreset{{Name: "card", Width: 8, Height: 4}}
	})
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))

	opaque := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xff
	}
	var png bytes.Buffer
	_ = pngenc.Encode(&png, opaque)
	item := api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "photo.png", Content: png.Bytes()}).
		AssertCreated().
		AssertJSONPath("focal_point", nil).
		AssertJSONPath("variants.card.width", float64(8)).
		AssertJSONPath("variants.thumbnail.width", float64(16)).
		JSON[map[string]any]()
	id := item["id"].(string)
	card := item["variants"].(map[string]any)["card"].(map[string]any)["url"].(string)
	_, path, ok := strings.Cut(card, "/api/v1/")
	if !ok || !strings.HasPrefix(card, "http") || !strings.HasSuffix(card, ".jpg") {
		t.Fatalf("card URL = %s", card)
	}

	// No token needed, and cached for good.
	client.Get("/api/v1/"+path).AssertOK().
		AssertHeader("Content-Type", "image/jpeg").
		AssertHeader("Cache-Control", "public, max-age=31536000, immutable")
	client.Disk("public").AssertExists("media/variants/" + id + "/card-" + strings.TrimPrefix(path, "media/"+id+"/variants/card/"))
	client.Get("/api/v1/media/" + id + "/variants/poster/x.jpg").AssertNotFound()

	// A new focal point is a new version and a new URL; the old one redirects.
	moved := api.PatchJSON("/api/v1/media/"+id, map[string]any{"focal_point": map[string]any{"x": 0.25, "y": 0.75}}).
		AssertOK().
		AssertJSONPath("_version", float64(2)).
		AssertJSONPath("focal_point.x", 0.25).
		JSON[map[string]any]()
	current := moved["variants"].(map[string]any)["card"].(map[string]any)["url"].(string)
	if current == card {
		t.Fatal("the URL did not change")
	}
	client.Get("/api/v1/" + path).AssertRedirect(current)
	api.PatchJSON("/api/v1/media/"+id, map[string]any{"focal_point": map[string]any{"x": 2, "y": 0}}).
		AssertUnprocessable()

	client.Command("pannier:media warm").AssertSuccessful()
	if err := client.Disk("public").Put(client.Context(), "media/variants/"+id+"/card-000000000000.jpg", []byte("old")); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:media prune --dry-run").AssertSuccessful().AssertOutputContains("Would delete variant media/variants/" + id + "/card-000000000000.jpg")
	client.Command("pannier:media prune").AssertSuccessful()
	client.Disk("public").AssertMissing("media/variants/" + id + "/card-000000000000.jpg")
	if pruned, err := audit.List(client.Context(), audit.Query{Events: []string{audit.MediaPruned}}); err != nil ||
		len(pruned) != 1 || pruned[0].Data["variants"] != float64(1) || pruned[0].Data["via"] != "cli" {
		t.Fatalf("the prune was recorded as %+v (%v)", pruned, err)
	}
	client.Command("pannier:media refresh").AssertSuccessful()
	client.Command("pannier:media resize").AssertFailed()
}

func TestRichTextImagesOverHTTP(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections[1].Fields = append(cfg.Collections[1].Fields, schema.RichText("story", schema.AllowImages))
	})
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	id := api.Upload("/api/v1/media", url.Values{"alt": {"Dots"}}, webtest.File{Field: "file", Name: "dots.png", Content: png.Bytes()}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	doc := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "image", "attrs": map[string]any{"media": id, "caption": "Three dots"}},
	}}
	api.PostJSON("/api/v1/articles", map[string]any{"title": "No images here", "body": doc}).
		AssertUnprocessable().
		AssertJSONPath("errors.body.0", "The body field is not a valid rich text document: content[0]: this field does not take images.")
	created := api.PostJSON("/api/v1/articles", map[string]any{"title": "Pictures", "story": doc}).
		AssertCreated().
		AssertJSONPath("story.content.0.attrs.media", id).
		AssertJSONPath("story.content.0.attrs.file.alt", "Dots").
		AssertJSONPath("story.content.0.attrs.file.width", float64(4)).
		JSON[map[string]any]()
	api.GetJSON("/api/v1/articles/"+created["id"].(string)).AssertOK().AssertJSONPath("story.content.0.attrs.caption", "Three dots")
	api.DeleteJSON("/api/v1/media/" + id).AssertStatus(http.StatusConflict)
}

func TestAdminMediaLibrary(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	// A role may be given the media library alone.
	client.Command("pannier:role librarian --label Librarian --allow @media=read,create").AssertSuccessful()
	client.Command("pannier:user lib@example.com --role librarian --password long-enough-password").AssertSuccessful()

	signIn := func(email string) {
		client.PostJSON("/admin/logout", nil)
		client.From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"}).
			AssertRedirect("/admin/")
	}

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 4, 4)))

	signIn("lib@example.com")
	client.Get("/admin/media").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.tools.media", true).
			Equals("library.page.total", float64(0)).
			Equals("can.create.allowed", true).
			Equals("can.delete.allowed", false).
			Etc()
	})
	upload := client.Upload("/admin/media", nil, webtest.File{Field: "file", Name: "square.png", Content: png.Bytes()}).
		AssertCreated().AssertJSONPath("mime_type", "image/png")
	id := upload.JSON[map[string]any]()["id"].(string)
	client.Upload("/admin/media", nil, webtest.File{Field: "file", Name: "x.html", Content: []byte("<script>alert(1)</script>")}).
		AssertUnprocessable().AssertJSONPath("message", "Files of this type (text/html) cannot be uploaded. Allowed: JPEG, PNG, GIF, WEBP, AVIF, PDF, MP4, WEBM and MP3.")
	client.GetJSON("/admin/media/search?q=square").AssertOK().AssertJSONCount("data", 1)
	// Librarians may not delete: the page gets the reason back.
	client.From("/admin/media/" + id).Delete("/admin/media/" + id).AssertRedirect("/admin/media/" + id)
	client.Get("/admin/media/" + id).AssertOK()

	signIn("edith@example.com")
	client.Get("/admin/media/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.item.filename", "square.png").Equals("selected.history.0.op", "create").Etc()
	})
	client.From("/admin/media/"+id).
		PatchJSON("/admin/media/"+id, map[string]any{"alt": "A grey square"}).
		AssertRedirect("/admin/media/" + id)
	client.PostJSON("/admin/collections/articles", map[string]any{"title": "Squares", "cover": id}).
		AssertRedirectContains("/admin/collections/articles/")
	client.Get("/admin/collections/articles/new").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.library.canUpload", true).Etc()
	})
	// The article uses it, so it stays.
	client.From("/admin/media/" + id).Delete("/admin/media/" + id).AssertRedirect("/admin/media/" + id)
	client.Get("/admin/media/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.item.alt", "A grey square").Etc()
	})
}

func TestAPIJSONEmailURLAndColorFields(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	// JSON goes in and comes out as a value, not a string.
	created := api.PostJSON("/api/v1/articles", map[string]any{
		"title":   "Fields",
		"meta":    map[string]any{"tags": []any{"a", "b"}, "count": 3, "off": nil},
		"contact": " Ada@Example.com ",
		"website": "https://example.com/about",
		"accent":  "#FA0",
	}).AssertCreated().
		AssertJSONPath("meta.tags.1", "b").
		AssertJSONPath("meta.count", float64(3)).
		AssertJSONPath("contact", "Ada@Example.com").
		AssertJSONPath("accent", "#ffaa00")
	id := created.JSON[map[string]any]()["id"].(string)
	api.GetJSON("/api/v1/articles/"+id).AssertOK().
		AssertJSONPath("meta.tags.0", "a").
		AssertJSONPath("website", "https://example.com/about").
		AssertJSONPath("accent", "#ffaa00")

	for _, value := range []any{[]any{1, "two", nil}, float64(7), "text", true} {
		api.PatchJSON("/api/v1/articles/"+id, map[string]any{"meta": value}).AssertOK().AssertJSONPath("meta", value)
	}
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"meta": nil}).AssertOK().AssertJSONPath("meta", nil)

	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"contact": "ada", "website": "example.com", "accent": "red"}).
		AssertUnprocessable().
		AssertJSONPath("errors.contact.0", "The contact field must be an email address, such as ada@example.com.").
		AssertJSONPath("errors.website.0", "The website field must be a full address starting with http:// or https://.").
		AssertJSONPath("errors.accent.0", "The accent field must be a colour such as #1a2b3c.")
}

// withSettings adds a single collection, which articles may point to.
func withSettings(cfg *pannier.Config) {
	cfg.Collections = append(cfg.Collections, &schema.Collection{
		Name: "settings", Label: "Site settings", Single: true,
		Fields: []*schema.Field{schema.Text("site_name", schema.Required), schema.Media("logo", schema.Accept("image/*"))},
	})
	cfg.Collections[1].Fields = append(cfg.Collections[1].Fields, schema.Relation("site", "settings"))
}

func TestAPISingleCollection(t *testing.T) {
	client := newClientWith(t, withSettings)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	created := api.PostJSON("/api/v1/settings", map[string]any{"site_name": "Pannier"}).AssertCreated()
	id := created.JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/settings", map[string]any{"site_name": "Another"}).
		AssertUnprocessable().
		AssertJSONPath("errors._collection.0", "Site settings already exists. Change it instead.")

	// Everything else works as for any collection.
	api.GetJSON("/api/v1/settings").AssertOK().AssertJSONCount("data", 1).
		AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.id", id)
	api.GetJSON("/api/v1/settings?filter[site_name]=Pannier&fields=site_name").AssertOK().
		AssertJSONPath("data.0.site_name", "Pannier").AssertJSONMissingPath("data.0.logo")
	api.PatchJSON("/api/v1/settings/"+id, map[string]any{"site_name": "Pannier CMS"}).AssertOK().
		AssertJSONPath("_version", float64(2))
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Linked", "site": id}).AssertCreated()
	api.GetJSON("/api/v1/articles?expand=site").AssertOK().AssertJSONPath("data.0.site.site_name", "Pannier CMS")

	api.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPath("components.schemas.SiteSettings.x-pannier-single", true)
}

func TestAdminSingleCollection(t *testing.T) {
	client := newClientWith(t, withSettings)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"})

	// Before it exists, opening the collection shows the editor that
	// creates it, with no document list beside it.
	client.Get("/admin/collections/settings").AssertOK().AssertInertia("Document").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("collection.single", true).Equals("collection.singular", "Site settings").
				Equals("document.record", nil).Missing("list").Missing("document.restorable").
				Equals("collections.2.name", "settings").Equals("collections.2.single", true).
				Equals("collections.2.count", float64(0)).Equals("pannier.collections.2.single", true).Etc()
		})
	client.Get("/admin/collections/settings/new").AssertRedirect("/admin/collections/settings")

	client.PostJSON("/admin/collections/settings", map[string]any{"site_name": "Pannier"}).
		AssertRedirectContains("/admin/collections/settings/")
	var id string
	client.Get("/admin/collections/settings").AssertRedirectContains("/admin/collections/settings/").
		AssertInertia("Document").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("document.record.id", func(v string) bool { id = v; return v != "" }).
			Equals("document.record.site_name", "Pannier").Missing("list").Etc()
	})
	client.PostJSON("/admin/collections/settings", map[string]any{"site_name": "Another"}).AssertUnprocessable()

	// After a delete, the editor offers the deleted record to restore.
	client.Delete("/admin/collections/settings/" + id).AssertRedirect("/admin/collections/settings")
	client.Get("/admin/collections/settings").AssertOK().AssertInertia("Document").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("document.record", nil).Equals("document.restorable.id", id).
				Equals("document.restorable.number", float64(2)).Etc()
		})
}

func TestAdminSingleCollectionReadOnly(t *testing.T) {
	client := newClientWith(t, withSettings)
	client.Command("pannier:user alan@example.com --role viewer --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "alan@example.com", "password": "long-enough-password"})

	// Someone who may not create it is told it does not exist yet.
	client.Get("/admin/collections/settings").AssertOK().AssertInertia("Collection").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("collection.single", true).Missing("list").Etc()
		})
}
