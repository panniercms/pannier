package tests

import (
	"bytes"
	"encoding/json"
	"image"
	pngenc "image/png"
	"slices"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/testkit"
)

// JSON objects as they were written: their keys in order, and their values.
type jsonObject struct {
	keys []string
	vals map[string]any
}

// parseJSON reads body with a token decoder, which sees keys in the order
// they were written. Objects become *jsonObject, arrays []any, and every
// other value nil.
func parseJSON(t *testing.T, body string) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	v, err := parseValue(dec)
	if err != nil {
		t.Fatalf("parsing %s: %v", body, err)
	}
	return v
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		obj := &jsonObject{vals: map[string]any{}}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			obj.keys = append(obj.keys, k.(string))
			obj.vals[k.(string)] = v
		}
		_, err := dec.Token()
		return obj, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	return nil, nil
}

func objectAt(t *testing.T, v any, path ...any) *jsonObject {
	t.Helper()
	for _, step := range path {
		switch s := step.(type) {
		case string:
			o, ok := v.(*jsonObject)
			if !ok {
				t.Fatalf("no object before %q", s)
			}
			v = o.vals[s]
		case int:
			list, ok := v.([]any)
			if !ok || s >= len(list) {
				t.Fatalf("no item %d", s)
			}
			v = list[s]
		}
	}
	o, ok := v.(*jsonObject)
	if !ok {
		t.Fatalf("%v is not an object", path)
	}
	return o
}

func wantKeys(t *testing.T, what string, o *jsonObject, want ...string) {
	t.Helper()
	if !slices.Equal(o.keys, want) {
		t.Errorf("%s keys = %v, want %v", what, o.keys, want)
	}
}

func TestAPIWritesFieldsInDeclaredOrder(t *testing.T) {
	c := newListsClient(t)
	api := c.WithToken(testkit.Token(t, c, "ada@example.com", "admin"))

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	imageID := api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "dot.png", Content: png.Bytes()}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	authorID := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada", "email": "ada@example.com"}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	articleID := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "author": authorID, "reviewers": []string{authorID}}).
		AssertCreated().JSON[map[string]any]()["id"].(string)
	pageID := api.PostJSON("/api/v1/pages", map[string]any{"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Spring menu", "image": imageID},
			map[string]any{"_type": "featured", "articles": []any{articleID}},
		},
		"faq": []any{map[string]any{"answer": "Daily.", "question": "Open?"}},
	}).AssertCreated().JSON[map[string]any]()["id"].(string)

	system := []string{"id", "_version", "_created_at", "_updated_at", "_created_by", "_updated_by", "_owner"}
	with := func(keys ...string) []string { return append(slices.Clone(system), keys...) }

	// One record, with a block that expands a media item and a relation list.
	body := api.GetJSON("/api/v1/pages/" + pageID + "?expand=sections.image,sections.articles").AssertOK().Body
	page := parseJSON(t, body)
	wantKeys(t, "page", objectAt(t, page), with("title", "sections", "faq")...)
	wantKeys(t, "hero block", objectAt(t, page, "sections", 0), "_key", "_type", "heading", "image")
	wantKeys(t, "expanded media", objectAt(t, page, "sections", 0, "image"),
		"id", "filename", "mime_type", "size", "width", "height", "alt", "caption", "focal_point", "url", "variants")
	wantKeys(t, "featured block", objectAt(t, page, "sections", 1), "_key", "_type", "articles")
	wantKeys(t, "expanded article", objectAt(t, page, "sections", 1, "articles", 0),
		with("title", "slug", "status", "author", "reviewers", "body", "meta", "contact", "website", "accent", "cover")...)
	wantKeys(t, "group item", objectAt(t, page, "faq", 0), "_key", "question", "answer")

	// The same record again, so the order is not luck.
	for range 5 {
		if again := api.GetJSON("/api/v1/pages/" + pageID + "?expand=sections.image,sections.articles").AssertOK().Body; again != body {
			t.Fatalf("the body changed between requests:\n%s\n%s", body, again)
		}
	}

	// A list, with a relation expanded in its own collection's order and
	// fields narrowing what is there.
	list := parseJSON(t, api.GetJSON("/api/v1/articles?expand=author,reviewers").AssertOK().Body)
	wantKeys(t, "list", objectAt(t, list), "data", "total", "limit", "offset")
	wantKeys(t, "author", objectAt(t, list, "data", 0, "author"), with("name", "email")...)
	wantKeys(t, "reviewer", objectAt(t, list, "data", 0, "reviewers", 0), with("name", "email")...)
	narrow := parseJSON(t, api.GetJSON("/api/v1/articles?expand=author&fields=title,author.name").AssertOK().Body)
	wantKeys(t, "narrowed article", objectAt(t, narrow, "data", 0), "id", "title", "author")
	wantKeys(t, "narrowed author", objectAt(t, narrow, "data", 0, "author"), "id", "name")

	// History: the version's own keys, and its snapshot in record order.
	versions := parseJSON(t, api.GetJSON("/api/v1/pages/"+pageID+"/versions").AssertOK().Body)
	wantKeys(t, "versions", objectAt(t, versions), "data")
	wantKeys(t, "version", objectAt(t, versions, "data", 0),
		"id", "subject", "subject_id", "number", "op", "actor_kind", "actor_id", "actor_name",
		"changeset_id", "changed", "snapshot", "created_at")
	wantKeys(t, "snapshot", objectAt(t, versions, "data", 0, "snapshot"), with("title", "sections", "faq")...)
	wantKeys(t, "snapshot block", objectAt(t, versions, "data", 0, "snapshot", "sections", 0), "_key", "_type", "heading", "image")

	// Media.
	media := parseJSON(t, api.GetJSON("/api/v1/media/"+imageID).AssertOK().Body)
	wantKeys(t, "media", objectAt(t, media),
		"id", "_version", "filename", "mime_type", "size", "width", "height", "alt", "caption", "focal_point", "folder", "url",
		"variants", "_created_at", "_updated_at", "_created_by", "_updated_by")
}
