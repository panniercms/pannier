package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	pngenc "image/png"
	"io"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The local API (ADR 0030): reading and writing content in the
// application's own process, as each actor.

// newLocalClient runs Pannier with a small blog whose articles have drafts,
// two image presets, and a route that reports who Viewer acts as.
func newLocalClient(t *testing.T) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	cms := pannier.MustNew(pannier.Config{
		Collections: []*schema.Collection{
			{Name: "authors", Singular: "Author", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
				schema.Email("email", schema.Private),
				schema.Date("born"),
			}},
			{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Slug("slug", "title", schema.Unique),
				schema.Integer("words"),
				schema.Boolean("featured"),
				schema.DateTime("published_at"),
				schema.Relation("author", "authors"),
				schema.Relations("reviewers", "authors"),
				schema.Media("cover", schema.Accept("image/*")),
				schema.RichText("body", schema.AllowImages),
			}},
			{Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("site_name")}},
		},
		ImagePresets: []store.ImagePreset{{Name: "card", Width: 8, Height: 6}, {Name: "card_2x", Width: 16, Height: 12}},
	})

	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	testkit.OnlySite(t)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{cms},
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/viewer", func(r *web.Request) *web.Response {
				p := pannier.From(r).Viewer(r).Principal()
				return web.JSON(map[string]string{"kind": string(p.Kind), "name": p.Name})
			})
			route.Get("/preview/{id}", func(r *web.Request) *web.Response {
				rec, err := pannier.From(r).Viewer(r).Collection("articles").Draft(true).Get(r, r.PathValue("id"))
				if err != nil {
					return web.Fail(err)
				}
				return web.JSON(rec)
			})
		}},
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_CIPHER":        "aes-256-gcm",
			"BCRYPT_ROUNDS":     "4",
			"DATABASE_URL":      url,
			"SESSION_DRIVER":    "memory",
			"CACHE_STORE":       "memory",
			"QUEUE_CONNECTION":  "sync",
			"OTEL_SDK_DISABLED": "true",
		}),
		laraveltest.RefreshDatabase,
		laraveltest.FakeDisk("public"),
	)
	plan, err := store.PlanMigration(client.Context(), cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client, cms
}

// blog holds the IDs of the sample content.
type blog struct {
	ada, grace, live, draft, cover string
}

// seedBlog adds two authors, a published article and a draft through the
// local API, as the system.
func seedBlog(t *testing.T, ctx context.Context, cms *pannier.Pannier) blog {
	t.Helper()
	sys := cms.System("Test seeder")
	must := func(r store.Record, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	var b blog
	b.cover = must(sys.Upload(ctx, pngFile(t, "harbour.png", 40, 30), map[string]any{"alt": "A harbour"}))
	b.ada = must(sys.Collection("authors").Create(ctx, map[string]any{"name": "Ada", "email": "ada@example.com", "born": "1815-12-10"}))
	b.grace = must(sys.Collection("authors").Create(ctx, map[string]any{"name": "Grace", "email": "grace@example.com", "born": "1906-12-09"}))
	b.live = must(sys.Collection("articles").Create(ctx, map[string]any{
		"title": "Engines", "words": 1200, "featured": true, "published_at": "2026-03-01T09:30:00Z",
		"author": b.ada, "reviewers": []any{b.ada, b.grace}, "cover": b.cover, "_publish": true,
		"body": map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Looms."}}},
			map[string]any{"type": "image", "attrs": map[string]any{"media": b.cover, "caption": "The harbour"}},
		}},
	}))
	b.draft = must(sys.Collection("articles").Create(ctx, map[string]any{
		"title": "Moths", "words": 300, "published_at": "2026-04-01T09:30:00Z", "author": b.grace,
	}))
	return b
}

func pngFile(t *testing.T, name string, w, h int) store.MediaFile {
	t.Helper()
	var buf bytes.Buffer
	if err := pngenc.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	return store.MediaFile{
		Name: name, ContentType: "image/png", Extension: "png", Size: int64(len(data)),
		Open: func() (io.ReadSeekCloser, error) { return nopCloser{bytes.NewReader(data)}, nil },
	}
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

// ids returns the IDs of a page's records, or the error, so a comparison
// with the IDs wanted shows it.
func ids(page pannier.Page, err error) []string {
	if err != nil {
		return []string{"error: " + err.Error()}
	}
	out := []string{}
	for _, r := range page.Items {
		out = append(out, r["id"].(string))
	}
	return out
}

func denied(t *testing.T, err error, reason string) {
	t.Helper()
	var d *store.DeniedError
	if !errors.As(err, &d) || !strings.Contains(d.Decision.Reason, reason) {
		t.Fatalf("got %v, want a DeniedError saying %q", err, reason)
	}
}

func TestFromFindsTheInstalledPannier(t *testing.T) {
	client, cms := newLocalClient(t)
	if pannier.From(client.Context()) != cms {
		t.Fatal("From did not return the installed Pannier")
	}
}

func TestSiteReadsWhatIsPublishedOnly(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	site := cms.Site().Collection("articles")

	// The Public role allows nothing, and the site still reads.
	if got := ids(site.List(ctx)); !reflect.DeepEqual(got, []string{b.live}) {
		t.Fatalf("site lists %v, want only the published article", got)
	}
	if _, err := site.Get(ctx, b.draft); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("site reads a draft: %v", err)
	}
	// Private fields are the application's to show or not.
	author, err := site.Expand("author").Get(ctx, b.live)
	if err != nil || author["author"].(store.Record)["email"] != "ada@example.com" {
		t.Fatalf("got %v, %v", author, err)
	}

	// No drafts, and no writes of any kind.
	_, err = site.Draft(true).List(ctx)
	denied(t, err, "published content only")
	_, err = site.Draft(true).Get(ctx, b.draft)
	denied(t, err, "published content only")
	_, err = cms.Site().Single("settings").Draft(true).Get(ctx)
	denied(t, err, "published content only")
	_, err = site.Create(ctx, map[string]any{"title": "Spam"})
	denied(t, err, "cannot write")
	_, err = site.Update(ctx, b.live, map[string]any{"title": "Spam"})
	denied(t, err, "cannot write")
	denied(t, site.Delete(ctx, b.live), "cannot write")
	_, err = site.Publish(ctx, b.draft)
	denied(t, err, "cannot write")
	_, err = site.Unpublish(ctx, b.live)
	denied(t, err, "cannot write")
	_, err = site.Restore(ctx, b.live, 1)
	denied(t, err, "cannot write")
	_, err = cms.Site().Upload(ctx, pngFile(t, "x.png", 2, 2), nil)
	denied(t, err, "cannot write")
	if p := cms.Site().Principal(); p.Kind != access.System || p.Name != "Site" {
		t.Fatalf("site reads as %+v", p)
	}
}

func TestPublicSeesWhatTheAPIShowsAVisitor(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	public := cms.Public().Collection("articles")

	_, err := public.List(ctx)
	denied(t, err, "The Public role may not read articles.")

	client.Command("pannier:role public --allow articles=read --allow authors=read").AssertSuccessful()
	if got := ids(public.List(ctx)); !reflect.DeepEqual(got, []string{b.live}) {
		t.Fatalf("public lists %v", got)
	}
	rec, err := public.Expand("author").Get(ctx, b.live)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := rec["author"].(store.Record)["email"]; has {
		t.Fatal("public sees a private field")
	}
	// A private field cannot be probed with a filter either.
	_, err = cms.Public().Collection("authors").Where("email", pannier.Eq, "ada@example.com").List(ctx)
	invalidAt(t, err, "filter[email]", "There is no field email in authors.")

	_, err = public.Draft(true).List(ctx)
	denied(t, err, "")
	_, err = public.Create(ctx, map[string]any{"title": "Spam"})
	denied(t, err, "may only read")
	_, err = cms.Public().Upload(ctx, pngFile(t, "x.png", 2, 2), nil)
	denied(t, err, "may only read")
}

func TestAsObeysTheRole(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	client.Command("pannier:role reader --label Reader --allow articles=read").AssertSuccessful()
	reader := cms.As(access.Principal{Kind: access.Token, ID: "t1", Name: "Feed token", Role: "reader"})

	if got := ids(reader.Collection("articles").List(ctx)); !reflect.DeepEqual(got, []string{b.live}) {
		t.Fatalf("reader lists %v", got)
	}
	_, err := reader.Collection("authors").List(ctx)
	denied(t, err, "The Reader role may not read authors.")
	_, err = reader.Collection("articles").Expand("author").List(ctx)
	denied(t, err, "The Reader role may not read authors.")
	_, err = reader.Collection("articles").Draft(true).List(ctx)
	denied(t, err, "The Reader role may not preview articles.")
	_, err = reader.Collection("articles").Create(ctx, map[string]any{"title": "Mine"})
	denied(t, err, "The Reader role may not create articles.")

	editor := cms.As(access.Principal{Kind: access.Token, ID: "t2", Name: "Editor token", Role: "editor"})
	if got := ids(editor.Collection("articles").Draft(true).Sort("title").List(ctx)); !reflect.DeepEqual(got, []string{b.live, b.draft}) {
		t.Fatalf("editor previews %v", got)
	}
}

func TestSystemWritesAreVersionedAsTheSystem(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	articles := cms.System("Nightly import").Collection("articles")

	if _, err := articles.Update(ctx, b.draft, map[string]any{"title": "Moths, again"}); err != nil {
		t.Fatal(err)
	}
	if _, err := articles.Publish(ctx, b.draft); err != nil {
		t.Fatal(err)
	}
	if got := ids(cms.Site().Collection("articles").Sort("title").List(ctx)); !reflect.DeepEqual(got, []string{b.live, b.draft}) {
		t.Fatalf("after publishing, the site lists %v", got)
	}
	history, err := engine.Store(cms).History(ctx, access.SystemPrincipal("test"), "articles", b.draft)
	if err != nil {
		t.Fatal(err)
	}
	last := history[0] // newest first
	if last.Op != version.Published || last.ActorKind != access.System || last.ActorName != "Nightly import" {
		t.Fatalf("last version = %+v, want a publish by the system as Nightly import", last)
	}
	if _, err := articles.Unpublish(ctx, b.draft); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Hour)
	schedules, err := articles.Schedule(ctx, b.draft, store.ScheduleInput{PublishAt: &at})
	if err != nil || len(schedules) != 1 {
		t.Fatalf("schedules = %v, %v", schedules, err)
	}
	if err := articles.CancelSchedule(ctx, b.draft, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := articles.Restore(ctx, b.draft, 1); err != nil {
		t.Fatal(err)
	}
	// Deleting an author an article points to is a conflict, as in the API.
	err = cms.System("Nightly import").Collection("authors").Delete(ctx, b.ada)
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || web.StatusOf(err) != 409 {
		t.Fatalf("got %v, want a 409 conflict", err)
	}
}

func TestViewerIsTheSignedInUser(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)

	// No request, or a request from nobody: a visitor.
	if p := cms.Viewer(context.Background()).Principal(); p.Kind != access.Guest {
		t.Fatalf("Viewer without a request = %+v", p)
	}
	client.GetJSON("/viewer").AssertOK().AssertJSONPath("kind", "guest")
	client.GetJSON("/preview/" + b.draft).AssertForbidden()

	// auth.WithUser, as a job would attach one.
	user := &accounts.User{ID: "u1", Name: "Edith", Role: "editor"}
	if p := cms.Viewer(auth.WithUser(ctx, user)).Principal(); p.Kind != access.User || p.Name != "Edith" || p.Role != "editor" {
		t.Fatalf("Viewer with a user = %+v", p)
	}

	// Signed in to the admin: the user, with their role, on any route.
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	client.GetJSON("/viewer").AssertOK().AssertJSONPath("kind", "user").AssertJSONPath("name", "Edith")
	client.GetJSON("/preview/"+b.draft).AssertOK().AssertJSONPath("title", "Moths")
}

// A role that requires a second factor gives its rights on the site's own
// pages only once one is set up: until then the person is a visitor there,
// as the admin sends them to set one up.
func TestViewerWithoutARequiredSecondFactorIsAVisitor(t *testing.T) {
	client, cms := newLocalClient(t)
	b := seedBlog(t, client.Context(), cms)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role editor --require-second-factor --allow *=read,create,update,publish,preview").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	client.Get("/admin/").AssertRedirect("/admin/two-factor/required")
	client.GetJSON("/viewer").AssertOK().AssertJSONPath("kind", "guest")
	client.GetJSON("/preview/" + b.draft).AssertForbidden()
}

func TestQueriesMatchTheRESTAPI(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	sys := cms.System("Parity").Collection("articles")
	march := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name  string
		rest  url.Values
		local *pannier.Query
	}{
		{"plain", url.Values{"sort": {"title"}}, sys.Sort("title")},
		{"drafts", url.Values{"draft": {"true"}, "sort": {"-title"}}, sys.Draft(true).Sort("-title")},
		{"text", url.Values{"filter[title][starts]": {"eng"}}, sys.Where("title", pannier.Starts, "eng")},
		{"integer", url.Values{"draft": {"true"}, "filter[words][gte]": {"500"}}, sys.Draft(true).Where("words", pannier.Gte, 500)},
		{"boolean", url.Values{"filter[featured]": {"true"}}, sys.Where("featured", pannier.Eq, true)},
		{"datetime", url.Values{"draft": {"true"}, "filter[published_at][gt]": {"2026-03-15T00:00:00Z"}}, sys.Draft(true).Where("published_at", pannier.Gt, march)},
		{"timestamp", url.Values{"filter[_created_at][lte]": {time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}, sys.Where("_created_at", pannier.Lte, time.Now().Add(time.Hour))},
		{"date through a relation", url.Values{"draft": {"true"}, "filter[author.born][lt]": {"1900-01-01"}}, sys.Draft(true).Where("author.born", pannier.Lt, time.Date(1900, 1, 1, 12, 0, 0, 0, time.UTC))},
		{"in", url.Values{"draft": {"true"}, "filter[author][in]": {b.ada, b.grace}, "sort": {"title"}}, sys.Draft(true).Where("author", pannier.In, []string{b.ada, b.grace}).Sort("title")},
		{"all", url.Values{"filter[reviewers][all]": {b.ada, b.grace}}, sys.Where("reviewers", pannier.All, b.ada, b.grace)},
		{"null", url.Values{"draft": {"true"}, "filter[reviewers][null]": {"true"}}, sys.Draft(true).Where("reviewers", pannier.Null, true)},
		{"first published", url.Values{"sort": {"-_first_published_at"}, "filter[_first_published_at][lte]": {time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}, sys.Sort("-_first_published_at").Where("_first_published_at", pannier.Lte, time.Now().Add(time.Hour))},
		{"never published", url.Values{"draft": {"true"}, "filter[_first_published_at][null]": {"true"}}, sys.Draft(true).Where("_first_published_at", pannier.Null, true)},
		{"search", url.Values{"search": {"ngin"}}, sys.Search("ngin")},
		{"expand and fields", url.Values{"expand": {"author,reviewers"}, "fields": {"title,author.name,reviewers.name"}}, sys.Expand("author", "reviewers").Fields("title", "author.name", "reviewers.name")},
		{"limit and offset", url.Values{"draft": {"true"}, "sort": {"title"}, "limit": {"1"}, "offset": {"1"}}, sys.Draft(true).Sort("title").Limit(1).Offset(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := api.GetJSON("/api/v1/articles?" + tc.rest.Encode()).AssertOK().JSON[map[string]any]()
			page, err := tc.local.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got := asREST(t, page)
			for _, key := range []string{"data", "total", "limit", "offset"} {
				if !reflect.DeepEqual(got[key], want[key]) {
					t.Errorf("%s differs: %s", key, strings.Join(differences(key, got[key], want[key]), "; "))
				}
			}
			if page.Total == 0 {
				t.Error("the case matches nothing, so it compares nothing")
			}
		})
	}

	// The same mistakes give the same errors, keyed by the same parameter.
	for _, tc := range []struct {
		rest  url.Values
		local *pannier.Query
	}{
		{url.Values{"filter[words]": {"many"}}, sys.Where("words", pannier.Eq, "many")},
		{url.Values{"filter[title][gt]": {"a"}}, sys.Where("title", pannier.Gt, "a")},
		{url.Values{"filter[nope]": {"a"}}, sys.Where("nope", pannier.Eq, "a")},
		{url.Values{"filter[body][null]": {"true"}}, sys.Where("body", pannier.Null, true)},
		{url.Values{"sort": {"body"}}, sys.Sort("body")},
		{url.Values{"expand": {"title"}}, sys.Expand("title")},
		{url.Values{"fields": {"author.name"}}, sys.Fields("author.name")},
	} {
		want := api.GetJSON("/api/v1/articles?" + tc.rest.Encode()).AssertUnprocessable().JSON[map[string]any]()["errors"]
		_, err := tc.local.List(ctx)
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("%v: got %v, want an InvalidError", tc.rest, err)
		}
		if got := roundTrip(t, map[string]any{"errors": invalid.Errors})["errors"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%v:\n local %v\n  REST %v", tc.rest, got, want)
		}
	}

	// One record, by ID, with expand and fields.
	want := api.GetJSON("/api/v1/articles/" + b.live + "?expand=author&fields=title,author").AssertOK().JSON[map[string]any]()
	rec, err := sys.Expand("author").Fields("title", "author").Get(ctx, b.live)
	if err != nil {
		t.Fatal(err)
	}
	if got := asREST(t, rec); !reflect.DeepEqual(got, want) {
		t.Errorf("Get differs: %s", strings.Join(differences("", got, want), "; "))
	}
}

// asREST returns v as an API response holds it. Media URLs are absolute:
// a request makes them at its own host, and code outside a request at
// APP_URL, which is the only difference.
func asREST(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte(`"http://localhost/`), []byte(`"http://example.com/`))
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// differences lists where two decoded JSON values differ, by path.
func differences(path string, local, rest any) []string {
	switch l := local.(type) {
	case map[string]any:
		r, ok := rest.(map[string]any)
		if !ok {
			break
		}
		var out []string
		for k := range l {
			out = append(out, differences(path+"."+k, l[k], r[k])...)
		}
		for k := range r {
			if _, has := l[k]; !has {
				out = append(out, fmt.Sprintf("%s.%s: missing locally, REST has %v", path, k, r[k]))
			}
		}
		return out
	case []any:
		r, ok := rest.([]any)
		if !ok || len(r) != len(l) {
			break
		}
		var out []string
		for i := range l {
			out = append(out, differences(fmt.Sprintf("%s.%d", path, i), l[i], r[i])...)
		}
		return out
	}
	if reflect.DeepEqual(local, rest) {
		return nil
	}
	return []string{fmt.Sprintf("%s: local %v, REST %v", path, local, rest)}
}

// roundTrip returns v as the JSON decoder sees it, to compare with an API
// response.
func roundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func invalidAt(t *testing.T, err error, key, message string) {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want an InvalidError", err)
	}
	if got := invalid.Errors.Messages(key); !reflect.DeepEqual(got, []string{message}) {
		t.Fatalf("errors = %v, want %q under %s", invalid.Errors, message, key)
	}
}

func TestWhereRefusesValuesItCannotWrite(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	articles := cms.System("Test").Collection("articles")

	_, err := articles.Where("title", pannier.Eq, nil).List(ctx)
	invalidAt(t, err, "filter[title]", "A filter value cannot be nil. Use pannier.Null with true to find empty values.")
	_, err = articles.Where("words", pannier.In, struct{}{}).List(ctx)
	invalidAt(t, err, "filter[words][in]", "A filter value cannot be a struct {}.")
	// A query is unchanged by the queries made from it.
	base := articles.Where("featured", pannier.Eq, true)
	_ = base.Where("title", pannier.Eq, nil)
	if _, err := base.List(ctx); err != nil {
		t.Fatalf("the base query picked up a problem: %v", err)
	}
	for _, op := range store.FilterOperators {
		if !slices.Contains(operatorConstants(), op) {
			t.Errorf("the operator %s has no pannier.Op constant", op)
		}
	}
}

func operatorConstants() []string {
	var out []string
	for _, op := range []pannier.Op{pannier.Eq, pannier.Ne, pannier.In, pannier.Nin, pannier.Lt, pannier.Lte, pannier.Gt, pannier.Gte,
		pannier.Contains, pannier.Starts, pannier.Null, pannier.Any, pannier.All, pannier.None} {
		out = append(out, string(op))
	}
	return out
}

func TestErrorsCarryTheirStatus(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	articles := cms.Site().Collection("articles")

	_, err := articles.Where("slug", pannier.Eq, "nothing-here").First(ctx)
	if !errors.Is(err, store.ErrNotFound) || web.StatusOf(err) != 404 {
		t.Fatalf("First of nothing = %v (%d)", err, web.StatusOf(err))
	}
	_, err = articles.Where("words", pannier.Eq, "many").List(ctx)
	if web.StatusOf(err) != 422 {
		t.Fatalf("a bad filter is a %d", web.StatusOf(err))
	}
	_, err = articles.Draft(true).List(ctx)
	if web.StatusOf(err) != 403 {
		t.Fatalf("a refused draft read is a %d", web.StatusOf(err))
	}
	if got := web.StatusOf(&store.ConflictError{Message: "x"}); got != 409 {
		t.Fatalf("a conflict is a %d", got)
	}
	wrapped := errors.Join(errors.New("context"), store.ErrNotFound)
	if !errors.Is(wrapped, store.ErrNotFound) || web.StatusOf(wrapped) != 404 {
		t.Fatal("a wrapped ErrNotFound lost its status")
	}
	_, err = cms.Site().Single("articles").Get(ctx)
	if err == nil || !strings.Contains(err.Error(), "not a single collection") {
		t.Fatalf("Single of a collection = %v", err)
	}
	_, err = cms.Site().Single("settings").Get(ctx)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Single without a record = %v", err)
	}
	if _, err := cms.System("Test").Collection("settings").Create(ctx, map[string]any{"site_name": "Gazette"}); err != nil {
		t.Fatal(err)
	}
	settings, err := cms.Site().Single("settings").Get(ctx)
	if err != nil || settings["site_name"] != "Gazette" {
		t.Fatalf("settings = %v, %v", settings, err)
	}
	_, err = cms.Site().Collection("nope").List(ctx)
	if !errors.Is(err, store.ErrUnknownCollection) {
		t.Fatalf("an unknown collection = %v", err)
	}
}

func TestPagesAndAll(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	authors := cms.System("Test").Collection("authors")
	for i := range 105 {
		if _, err := authors.Create(ctx, map[string]any{"name": "Author " + string(rune('A'+i%26)) + string(rune('a'+i/26))}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := authors.Sort("name").Limit(10).Offset(100).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 5 || page.Total != 105 || page.Pages() != 11 || page.HasMore() {
		t.Fatalf("page = %d items of %d, %d pages, more %v", len(page.Items), page.Total, page.Pages(), page.HasMore())
	}
	first, _ := authors.Limit(10).List(ctx)
	if !first.HasMore() {
		t.Fatal("the first page should have more")
	}

	// Laravel Go's paginator is one line away.
	paginator := pagination.New(page.Items, page.Total, pagination.Page{Number: 11, Size: 10})
	if paginator.LastPage() != 11 || paginator.CurrentPage() != 11 || len(paginator.Items()) != 5 {
		t.Fatalf("paginator: page %d of %d", paginator.CurrentPage(), paginator.LastPage())
	}

	seen := map[string]bool{}
	for rec, err := range authors.Sort("name").All(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		seen[rec["id"].(string)] = true
	}
	if len(seen) != 105 {
		t.Fatalf("All read %d records, want 105", len(seen))
	}
	// Stopping early stops reading.
	n := 0
	for _, err := range authors.All(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		if n == 3 {
			break
		}
	}
	for _, err := range authors.Where("name", pannier.Gt, "x").All(ctx) {
		invalidAt(t, err, "filter[name][gt]", "The gt operator cannot be used on name, a text field. Use one of: eq, ne, in, nin, contains, starts, null.")
	}
}

func TestMediaHelpersReadARecord(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	b := seedBlog(t, ctx, cms)
	if _, err := engine.Store(cms).UpdateMedia(ctx, access.SystemPrincipal("Test"), b.cover, map[string]any{"focal_point": map[string]any{"x": 0.25, "y": 0.75}}); err != nil {
		t.Fatal(err)
	}
	rec, err := cms.Site().Collection("articles").Expand("cover").Get(ctx, b.live)
	if err != nil {
		t.Fatal(err)
	}
	cover, ok := pannier.MediaOf(rec["cover"])
	if !ok || cover.Alt != "A harbour" || cover.Width != 40 {
		t.Fatalf("cover = %+v", cover)
	}
	card := cover.Variant("card")
	if card.Width != 8 || card.Height != 6 || !strings.Contains(card.URL, "/media/"+b.cover+"/variants/card/") {
		t.Fatalf("card = %+v", card)
	}
	if got, want := cover.Srcset("card", "card_2x"), card.URL+" 8w, "+cover.Variant("card_2x").URL+" 16w"; got != want {
		t.Fatalf("srcset = %q, want %q", got, want)
	}
	if got := cover.ObjectPosition(); got != "25% 75%" {
		t.Fatalf("object position = %q", got)
	}
	// An unknown preset gives the original.
	if got := cover.Variant("nope"); got.URL != cover.URL || got.Width != 40 {
		t.Fatalf("unknown preset = %+v", got)
	}
	// The JSON form reads the same.
	again, _ := pannier.MediaOf(roundTrip(t, rec)["cover"])
	if !reflect.DeepEqual(again, cover) {
		t.Fatalf("from JSON %+v, want %+v", again, cover)
	}
	if _, ok := pannier.MediaOf(b.cover); ok {
		t.Fatal("an ID is not a media item")
	}
}
