package tests

import (
	"bytes"
	"context"
	"errors"
	"image"
	pngenc "image/png"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/fixture"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// These tests cover reading the API without a token: the Public role,
// private fields, caching and the guest rate limit (ADR 0023).

func TestGuestsReadWhatThePublicRoleAllows(t *testing.T) {
	client := newClient(t)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)

	// Nothing is public until the Public role says so.
	client.GetJSON("/api/v1/articles").AssertForbidden().AssertJSONPath("message", "The Public role may not read articles.")
	client.GetJSON("/api/v1/articles/" + id).AssertForbidden()
	client.GetJSON("/api/v1/media").AssertForbidden()

	client.Command("pannier:role public --allow articles=read --allow @media=read").AssertSuccessful()
	client.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(1))
	client.GetJSON("/api/v1/articles/"+id).AssertOK().AssertJSONPath("title", "Hello")
	client.GetJSON("/api/v1/media").AssertOK()
	client.GetJSON("/api/v1/authors").AssertForbidden().AssertJSONPath("message", "The Public role may not read authors.")

	// A wrong token is a 401, never a fall back to guest.
	client.WithToken("pannier_1_not-a-real-token-at-all-0000000000000000000").GetJSON("/api/v1/articles").AssertUnauthorized()
	client.WithHeader("Authorization", "Basic YWRhOnNlY3JldA==").GetJSON("/api/v1/articles").AssertUnauthorized()

	// Guests never write, and earlier versions need a token.
	client.PostJSON("/api/v1/articles", map[string]any{"title": "Spam"}).AssertUnauthorized()
	client.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Spam"}).AssertUnauthorized()
	client.DeleteJSON("/api/v1/articles/" + id).AssertUnauthorized()
	client.Upload("/api/v1/media", nil).AssertUnauthorized()
	client.GetJSON("/api/v1/articles/" + id + "/versions").AssertUnauthorized()
	client.GetJSON("/api/v1/articles/" + id + "?version=1").AssertUnauthorized()
	client.GetJSON("/api/v1/articles/" + id + "?at=2026-12-08T00:00:00Z").AssertUnauthorized()
}

func TestGuestsNeverWriteThroughTheStore(t *testing.T) {
	// Even an authorizer that allows everything cannot let a guest write.
	anything := access.AuthorizerFunc(func(context.Context, access.Principal, access.Action, string) access.Decision {
		return access.Decision{Allowed: true, Reason: "Anything goes."}
	})
	cms := store.New(fixture.Registry(), store.WithAuthorizer(anything))
	_, err := cms.Create(context.Background(), access.GuestPrincipal(), "articles", map[string]any{"title": "Spam"})
	var denied *store.DeniedError
	if !errors.As(err, &denied) || !strings.Contains(denied.Decision.Reason, "may only read") {
		t.Fatalf("got %v, want a guest write to be denied", err)
	}
}

func TestPublicRoleLimits(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()

	public, err := accounts.FindRole(ctx, "public")
	if err != nil || public.Label != "Public" || len(public.Def().Permissions) != 0 {
		t.Fatalf("got %+v, %v; want an empty Public role", public, err)
	}

	client.Command("pannier:role public --allow articles=read,update").AssertFailed().
		AssertErrorOutputContains("The Public role may only read.")
	client.Command("pannier:role public --allow *=read").AssertFailed().
		AssertErrorOutputContains("names collections one by one")
	client.Command("pannier:role public --allow @users=read").AssertFailed()
	client.Command("pannier:role public --super").AssertFailed()
	client.Command("pannier:role public --label Everyone").AssertFailed()

	client.Command("pannier:user bo@example.com --role public --password long-enough-password").AssertFailed().
		AssertErrorOutputContains("The Public role is for visitors without a token.")
	testkit.Token(t, client, "grace@example.com", "editor")
	client.Command("pannier:token grace@example.com --role public").AssertFailed().
		AssertErrorOutputContains("The Public role is for visitors without a token.")

	var conflict *store.ConflictError
	if err := accounts.DeleteRole(ctx, console, "public"); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want the Public role to be undeletable", err)
	}
}

func TestSignedInPrincipalsAlsoReadWhatIsPublic(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:role people --label People --allow @users=read").AssertSuccessful()
	people := client.WithToken(testkit.Token(t, client, "mary@example.com", "people"))

	people.GetJSON("/api/v1/articles").AssertForbidden().AssertJSONPath("message", "The People role may not read articles.")
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	people.GetJSON("/api/v1/articles").AssertOK()
	people.PostJSON("/api/v1/articles", map[string]any{"title": "Nope"}).
		AssertForbidden().
		AssertJSONPath("message", "The People role may not create articles.")
}

func TestPrivateFieldsAreHiddenFromGuests(t *testing.T) {
	client := newClient(t)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	id := editor.PostJSON("/api/v1/authors", map[string]any{"name": "Ada", "email": "ada@example.com"}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	client.Command("pannier:role public --allow authors=read").AssertSuccessful()

	client.GetJSON("/api/v1/authors/"+id).AssertOK().AssertJSONPath("name", "Ada").AssertJSONMissingPath("email")
	client.GetJSON("/api/v1/authors").AssertOK().AssertJSONPath("data.0.name", "Ada").AssertJSONMissingPath("data.0.email")
	client.GetJSON("/api/v1/authors?sort=email").AssertUnprocessable().
		AssertJSONPath("errors.sort.0", "Records cannot be sorted by email.")

	// People whose own role reads authors see it as usual.
	editor.GetJSON("/api/v1/authors/"+id).AssertOK().AssertJSONPath("email", "ada@example.com")
	editor.GetJSON("/api/v1/authors?sort=email").AssertOK().AssertJSONPath("data.0.email", "ada@example.com")
	editor.GetJSON("/api/v1/authors/"+id+"/versions").AssertOK().AssertJSONPath("data.0.snapshot.email", "ada@example.com").
		AssertJSONPath("data.0.snapshot._version", float64(1)).AssertJSONMissingPath("data.0.snapshot.version")

	// A token that reads authors only through the Public role does not.
	client.Command("pannier:role people --label People --allow @users=read").AssertSuccessful()
	people := client.WithToken(testkit.Token(t, client, "mary@example.com", "people"))
	people.GetJSON("/api/v1/authors/" + id).AssertOK().AssertJSONMissingPath("email")
	people.GetJSON("/api/v1/authors/"+id+"/versions").AssertOK().AssertJSONMissingPath("data.0.snapshot.email").
		AssertJSONMissingPath("data.0.snapshot._created_by").AssertJSONPath("data.0.snapshot._version", float64(1))
	people.GetJSON("/api/v1/authors/" + id + "?version=1").AssertOK().AssertJSONMissingPath("email")
}

// _created_by and _updated_by are left out wherever private fields are:
// for guests, and for each collection a principal reads only through the
// Public role (ADR 0023, note of 2026-12-08).
func TestWhoMadeARecordIsHiddenFromVisitors(t *testing.T) {
	client, cms := newApp(t, nil, nil)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	cover := editor.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "dot.png", Content: png.Bytes()}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	created := editor.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()
	author, by := created["id"].(string), created["_created_by"]
	if s, _ := by.(string); !strings.HasPrefix(s, "token:") {
		t.Fatalf("_created_by = %v", by)
	}
	article := editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "author": author, "cover": cover}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	client.Command("pannier:role public --allow articles=read --allow authors=read --allow @media=read").AssertSuccessful()

	// Guests get neither key, in records, expanded records and media items,
	// and cannot sort, filter or choose by them.
	client.GetJSON("/api/v1/articles/"+article+"?expand=author").AssertOK().
		AssertJSONPath("_version", float64(1)).AssertJSONMissingPath("_created_by").AssertJSONMissingPath("_updated_by").
		AssertJSONPath("author.name", "Ada").AssertJSONMissingPath("author._created_by").AssertJSONMissingPath("author._updated_by")
	client.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("data.0.title", "Hello").AssertJSONMissingPath("data.0._created_by")
	client.GetJSON("/api/v1/media/"+cover).AssertOK().AssertJSONPath("_version", float64(1)).AssertJSONMissingPath("_created_by")
	client.GetJSON("/api/v1/media").AssertOK().AssertJSONMissingPath("data.0._updated_by")
	client.GetJSON("/api/v1/articles?sort=_created_by").AssertUnprocessable().
		AssertJSONPath("errors.sort.0", "Records cannot be sorted by _created_by.")
	client.GetJSON("/api/v1/articles?fields=_updated_by").AssertUnprocessable().
		AssertJSONPath("errors.fields.0", "There is no field _updated_by in articles.")
	filtered := client.GetJSON("/api/v1/articles?filter[_created_by]=x").AssertUnprocessable().JSON[map[string]any]()
	if got := filtered["errors"].(map[string]any)["filter[_created_by]"]; !reflect.DeepEqual(got, []any{"There is no field _created_by in articles."}) {
		t.Errorf("filter[_created_by]: %v", filtered)
	}

	// A token whose own role reads articles gets them on articles, but not
	// on the authors it reads only through the Public role.
	client.Command("pannier:role site --label Site --allow articles=read").AssertSuccessful()
	site := client.WithToken(testkit.Token(t, client, "site@example.com", "site"))
	site.GetJSON("/api/v1/articles/"+article+"?expand=author").AssertOK().
		AssertJSONPath("_created_by", by).AssertJSONPath("_updated_by", by).
		AssertJSONPath("author.name", "Ada").AssertJSONMissingPath("author._created_by")
	site.GetJSON("/api/v1/authors/" + author).AssertOK().AssertJSONMissingPath("_created_by")
	site.GetJSON("/api/v1/media/" + cover).AssertOK().AssertJSONMissingPath("_created_by")

	// Signed-in users and tokens whose own role reads see them everywhere.
	editor.GetJSON("/api/v1/articles/"+article+"?expand=author&fields=title,_created_by,author.name,author._updated_by").AssertOK().
		AssertJSONPath("_created_by", by).AssertJSONMissingPath("_updated_by").AssertJSONPath("author._updated_by", by)
	editor.GetJSON("/api/v1/media/"+cover).AssertOK().AssertJSONPath("_created_by", by)
	editor.GetJSON("/api/v1/articles?sort=-_created_by").AssertOK().AssertJSONPath("total", float64(1))
	viewer := client.WithToken(testkit.Token(t, client, "vera@example.com", "viewer"))
	viewer.GetJSON("/api/v1/authors/"+author).AssertOK().AssertJSONPath("_created_by", by)

	// The local API: Public reads as a guest; Site and System see them.
	ctx := client.Context()
	if r, err := cms.Public().Collection("articles").Expand("author").Get(ctx, article); err != nil || r[schema.CreatedByKey] != nil || r["author"].(store.Record)[schema.UpdatedByKey] != nil {
		t.Fatalf("Public: %v %v", r, err)
	}
	if r, err := cms.Site().Collection("articles").Get(ctx, article); err != nil || r[schema.CreatedByKey] != by {
		t.Fatalf("Site: %v %v", r, err)
	}
	if r, err := cms.System("test").Collection("articles").Get(ctx, article); err != nil || r[schema.UpdatedByKey] != by {
		t.Fatalf("System: %v %v", r, err)
	}
}

func TestGuestResponsesAreCacheable(t *testing.T) {
	client := newClient(t)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated()
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()

	first := client.GetJSON("/api/v1/articles").AssertOK().
		AssertHeader("Cache-Control", "public, no-cache").
		AssertHeaderPresent("ETag")
	assertVaries(t, first)
	client.WithHeader("If-None-Match", first.Header.Get("ETag")).GetJSON("/api/v1/articles").AssertNotModified()

	assertVaries(t, editor.GetJSON("/api/v1/articles").AssertOK().
		AssertHeader("Cache-Control", "private, no-store").
		AssertHeaderPresent("ETag"))

	// A change gives a new ETag.
	editor.PostJSON("/api/v1/articles", map[string]any{"title": "Again"}).AssertCreated()
	client.WithHeader("If-None-Match", first.Header.Get("ETag")).GetJSON("/api/v1/articles").AssertOK()

	// Errors are not cached.
	client.GetJSON("/api/v1/authors").AssertForbidden().AssertHeaderMissing("Cache-Control")
}

// Each test has one client: on PostgreSQL, a second one would wait for the
// first one's transaction.
func TestPublicMaxAgeLetsCachesReuseGuestResponses(t *testing.T) {
	fresh := newClientWith(t, func(cfg *pannier.Config) { cfg.PublicMaxAge = time.Minute })
	fresh.Command("pannier:role public --allow articles=read").AssertSuccessful()
	fresh.GetJSON("/api/v1/articles").AssertOK().AssertHeader("Cache-Control", "public, max-age=60")
}

func TestGuestsAreRateLimited(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) { cfg.PublicRateLimit = 3 })
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))

	for range 3 {
		client.GetJSON("/api/v1/articles").AssertOK().AssertHeaderPresent("X-RateLimit-Remaining")
	}
	client.GetJSON("/api/v1/articles").AssertTooManyRequests().AssertHeaderPresent("Retry-After")
	// Another address has its own count, and tokens are not counted.
	client.WithIP("203.0.113.7").GetJSON("/api/v1/articles").AssertOK()
	editor.GetJSON("/api/v1/articles").AssertOK().AssertHeaderMissing("X-RateLimit-Remaining")
}

func TestGuestRateLimitCanBeTurnedOff(t *testing.T) {
	unlimited := newClientWith(t, func(cfg *pannier.Config) { cfg.PublicRateLimit = -1 })
	unlimited.Command("pannier:role public --allow articles=read").AssertSuccessful()
	for range 130 {
		unlimited.GetJSON("/api/v1/articles").AssertStatus(http.StatusOK)
	}
}

func TestAdminShowsThePublicRoleButNeverAssignsIt(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"}).
		AssertRedirect("/admin/")

	noPublic := func(roles []any) bool {
		return !slices.ContainsFunc(roles, func(r any) bool { return r.(map[string]any)["name"] == "public" })
	}
	client.Get("/admin/users").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("roles", noPublic).Etc()
	})
	client.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("roles", noPublic).Etc()
	})
	client.Get("/admin/roles/public").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.role.public", true).Equals("selected.role.label", "Public").Etc()
	})

	client.From("/admin/roles/public").
		PatchJSON("/admin/roles/public", map[string]any{
			"label": "Public", "permissions": map[string]any{"articles": []string{"read", "update"}},
		}).
		AssertUnprocessable().
		AssertJSONPath("errors.permissions.0", "The Public role may only read. Visitors without a token never change anything.")
	client.From("/admin/roles/public").
		PatchJSON("/admin/roles/public", map[string]any{
			"label": "Public", "permissions": map[string]any{"articles": []string{"read"}},
		}).
		AssertRedirect("/admin/roles/public")
	client.GetJSON("/api/v1/articles").AssertOK()

	client.Get("/admin/collections/authors/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.1.private", true).Etc()
	})
}

func assertVaries(t *testing.T, res *webtest.Response) {
	t.Helper()
	if !slices.Contains(res.Header.Values("Vary"), "Authorization") {
		t.Errorf("Vary is %q, want it to include Authorization", res.Header.Values("Vary"))
	}
}
