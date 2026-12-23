package tests

import (
	"bytes"
	"image"
	pngenc "image/png"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/testkit"
)

// The delivery API (ADR 0023): filters, expansion and fields.

func TestAPIFiltersExpandsAndChoosesFields(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	client.Command("pannier:role site --label Site --allow articles=read").AssertSuccessful()
	site := client.WithToken(testkit.Token(t, client, "site@example.com", "site"))

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	cover := api.Upload("/api/v1/media", url.Values{"alt": {"A harbour"}}, webtest.File{Field: "file", Name: "harbour.png", Content: png.Bytes()}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	id := func(path string, input map[string]any) string {
		return api.PostJSON(path, input).AssertCreated().JSON[map[string]any]()["id"].(string)
	}
	ada := id("/api/v1/authors", map[string]any{"name": "Ada Lovelace"})
	grace := id("/api/v1/authors", map[string]any{"name": "Grace Hopper"})
	hello := id("/api/v1/articles", map[string]any{
		"title": "Hello", "status": "published", "author": ada, "reviewers": []string{ada, grace}, "cover": cover,
	})
	id("/api/v1/articles", map[string]any{"title": "Draft", "author": grace})

	get := func(path string, q url.Values) string { return path + "?" + q.Encode() }

	page := api.GetJSON(get("/api/v1/articles", url.Values{
		"filter[status]":                 {"published"},
		"filter[author][in]":             {ada, grace},
		"filter[reviewers.name][starts]": {"grace"},
		"expand":                         {"author,reviewers,cover"},
		"fields":                         {"title,author.name,reviewers.name,cover.url,cover.width"},
		"sort":                           {"title"},
	})).AssertOK().
		AssertJSONPath("total", float64(1)).
		AssertJSONPath("data.0.id", hello).
		AssertJSONPath("data.0.title", "Hello").
		AssertJSONPath("data.0.author.name", "Ada Lovelace").
		AssertJSONPath("data.0.reviewers.1.name", "Grace Hopper").
		AssertJSONPath("data.0.cover.width", float64(4))
	record := page.JSON[map[string]any]()["data"].([]any)[0].(map[string]any)
	if got := keys(record); got != "author,cover,id,reviewers,title" {
		t.Fatalf("keys = %s", got)
	}
	if got := keys(record["author"].(map[string]any)); got != "id,name" {
		t.Fatalf("author keys = %s", got)
	}
	if u, _ := record["cover"].(map[string]any)["url"].(string); !strings.Contains(u, "/storage/media/") {
		t.Fatalf("cover = %v", record["cover"])
	} else if at, err := url.Parse(u); err != nil {
		t.Fatal(err)
	} else {
		// A browser may keep the file for a day (media_cache.go).
		client.Get(at.Path).AssertOK().AssertHeader("Cache-Control", "public, max-age=86400")
	}

	// Many-to-many operators take several values by repeating the parameter.
	api.GetJSON(get("/api/v1/articles", url.Values{"filter[reviewers][all]": {ada, grace}})).
		AssertOK().AssertJSONPath("total", float64(1))
	api.GetJSON(get("/api/v1/articles", url.Values{"filter[reviewers][null]": {"true"}})).
		AssertOK().AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.title", "Draft")

	// One record takes expand and fields too.
	api.GetJSON(get("/api/v1/articles/"+hello, url.Values{"expand": {"author"}, "fields": {"title,author"}})).
		AssertOK().AssertJSONPath("author.name", "Ada Lovelace").AssertJSONPath("author.id", ada)
	api.GetJSON(get("/api/v1/articles/"+hello, url.Values{"version": {"1"}, "expand": {"reviewers"}})).
		AssertOK().AssertJSONPath("reviewers.0.name", "Ada Lovelace")

	// Mistakes are a 422 keyed by the parameter.
	for _, tc := range []struct {
		path string
		q    url.Values
		key  string
		want string
	}{
		{"/api/v1/articles", url.Values{"filter[body]": {"x"}}, "filter[body]", "Records cannot be filtered by body."},
		{"/api/v1/articles", url.Values{"filters[title][$eq]": {"x"}}, "filters[title][$eq]", "Write a filter as filter[field]=value or filter[field][operator]=value, with a field such as title or author.name."},
		{"/api/v1/articles", url.Values{"filter[status][gt]": {"x"}}, "filter[status][gt]", "The gt operator cannot be used on status, a select field. Use one of: eq, ne, in, nin, null."},
		{"/api/v1/articles", url.Values{"filter[author.name][contains]": {strings.Repeat("x", 256)}}, "filter[author.name][contains]", "The value must not be longer than 255 characters."},
		{"/api/v1/articles", url.Values{"expand": {"author.avatar.url.x"}}, "expand", "author.avatar.url.x goes too deep: expand follows at most 3 fields, such as author.avatar."},
		{"/api/v1/articles", url.Values{"fields": {"author.name"}}, "fields", "author.name needs author in expand."},
		{"/api/v1/articles/" + hello, url.Values{"fields": {"nope"}}, "fields", "There is no field nope in articles."},
	} {
		res := api.GetJSON(get(tc.path, tc.q)).AssertUnprocessable()
		errs, _ := res.JSON[map[string]any]()["errors"].(map[string]any)
		if got := errs[tc.key]; !reflect.DeepEqual(got, []any{tc.want}) {
			t.Errorf("%v: errors = %v, want %q under %s", tc.q, errs, tc.want, tc.key)
		}
	}

	// Expanding or filtering through a collection the role may not read is
	// refused with the role's reason; the ID alone and media items are fine.
	site.GetJSON("/api/v1/articles?expand=author").AssertForbidden().
		AssertJSONPath("message", "The Site role may not read authors.")
	site.GetJSON(get("/api/v1/articles", url.Values{"filter[author.name]": {"Ada Lovelace"}})).AssertForbidden().
		AssertJSONPath("message", "The Site role may not read authors.")
	site.GetJSON("/api/v1/articles/" + hello + "?expand=reviewers").AssertForbidden()
	site.GetJSON(get("/api/v1/articles", url.Values{"filter[author]": {ada}, "expand": {"cover"}})).AssertOK().
		AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.cover.alt", "A harbour")
}

func TestGuestFiltersAndExpansionRespectThePublicRole(t *testing.T) {
	client := newClient(t)
	editor := client.WithToken(testkit.Token(t, client, "grace@example.com", "editor"))
	ada := editor.PostJSON("/api/v1/authors", map[string]any{"name": "Ada", "email": "ada@example.com"}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	editor.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "author": ada, "reviewers": []string{ada}}).AssertCreated()
	get := func(path string, q url.Values) string { return path + "?" + q.Encode() }

	// Public reads articles only: expanding or filtering into authors is a
	// 403 with the Public role's reason.
	client.Command("pannier:role public --allow articles=read").AssertSuccessful()
	client.GetJSON("/api/v1/articles?expand=author").AssertForbidden().
		AssertJSONPath("message", "The Public role may not read authors.")
	client.GetJSON(get("/api/v1/articles", url.Values{"filter[reviewers.name]": {"Ada"}})).AssertForbidden().
		AssertJSONPath("message", "The Public role may not read authors.")

	// Once Public reads authors, a guest's expanded author has no email,
	// and a filter on the email fails like one on a field that does not
	// exist. The editor's own role reads authors, so it sees the email.
	client.Command("pannier:role public --allow articles=read --allow authors=read").AssertSuccessful()
	client.GetJSON("/api/v1/articles?expand=author,reviewers").AssertOK().
		AssertJSONPath("data.0.author.name", "Ada").
		AssertJSONMissing("data.0.author.email").
		AssertJSONMissing("data.0.reviewers.0.email")
	editor.GetJSON("/api/v1/articles?expand=author").AssertOK().
		AssertJSONPath("data.0.author.email", "ada@example.com")
	editor.GetJSON(get("/api/v1/articles", url.Values{"filter[author.email]": {"ada@example.com"}})).AssertOK().
		AssertJSONPath("total", float64(1))
	for _, tc := range []struct {
		q    url.Values
		key  string
		want string
	}{
		{url.Values{"filter[author.email]": {"ada@example.com"}}, "filter[author.email]", "There is no field email in authors."},
		{url.Values{"filter[author.nope]": {"x"}}, "filter[author.nope]", "There is no field nope in authors."},
		{url.Values{"expand": {"author"}, "fields": {"author.email"}}, "fields", "There is no field email in authors."},
	} {
		errs, _ := client.GetJSON(get("/api/v1/articles", tc.q)).AssertUnprocessable().JSON[map[string]any]()["errors"].(map[string]any)
		if got := errs[tc.key]; !reflect.DeepEqual(got, []any{tc.want}) {
			t.Errorf("%v: errors = %v, want %q under %s", tc.q, errs, tc.want, tc.key)
		}
	}
	errs, _ := client.GetJSON(get("/api/v1/authors", url.Values{"filter[email]": {"ada@example.com"}})).
		AssertUnprocessable().JSON[map[string]any]()["errors"].(map[string]any)
	if !reflect.DeepEqual(errs["filter[email]"], []any{"There is no field email in authors."}) {
		t.Errorf("errors = %v", errs)
	}
}

func keys(m map[string]any) string {
	return strings.Join(slices.Sorted(maps.Keys(m)), ",")
}
