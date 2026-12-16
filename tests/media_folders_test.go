package tests

import (
	"bytes"
	"image"
	pngenc "image/png"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
)

// Folders in the media library through the REST API (ADR 0044).
func TestAPIMediaFolders(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	reader := client.WithToken(testkit.Token(t, client, "vic@example.com", "viewer"))

	id := func(r *webtest.Response) string { return r.JSON[map[string]any]()["id"].(string) }
	campaigns := id(api.PostJSON("/api/v1/media-folders", map[string]any{"name": "Campaigns"}).AssertCreated().
		AssertJSONPath("parent", nil).AssertJSONPath("_version", float64(1)))
	spring := id(api.PostJSON("/api/v1/media-folders", map[string]any{"name": "Spring", "parent": campaigns}).AssertCreated())
	api.PostJSON("/api/v1/media-folders", map[string]any{"name": "campaigns"}).AssertUnprocessable()
	api.PostJSON("/api/v1/media-folders", map[string]any{"name": "a/b"}).AssertUnprocessable()
	reader.PostJSON("/api/v1/media-folders", map[string]any{"name": "Nope"}).AssertForbidden()

	// The tree, flat, a parent first; keys in order.
	tree := reader.GetJSON("/api/v1/media-folders").AssertOK().AssertJSONCount("data", 2)
	wantKeys(t, "folder", objectAt(t, parseJSON(t, tree.Body), "data", 1),
		"id", "_version", "name", "parent", "path", "_created_at", "_updated_at", "_created_by", "_updated_by")
	second := tree.JSON[map[string]any]()["data"].([]any)[1].(map[string]any)
	if second["parent"] != campaigns || !slices.Equal(stringsIn(second["path"]), []string{"Campaigns", "Spring"}) {
		t.Errorf("second folder = %v", second)
	}

	// Upload into a folder; the item says where it is.
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	item := api.Upload("/api/v1/media", url.Values{"folder": {spring}}, webtest.File{Field: "file", Name: "tulips.png", Content: png.Bytes()}).
		AssertCreated().AssertJSONPath("folder.id", spring).AssertJSONPath("folder.name", "Spring")
	itemID, itemURL := id(item), item.JSON[map[string]any]()["url"]
	api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "top.png", Content: png.Bytes()}).
		AssertCreated().AssertJSONPath("folder", nil)

	reader.GetJSON("/api/v1/media?folder=root").AssertOK().AssertJSONCount("data", 1)
	reader.GetJSON("/api/v1/media?folder="+campaigns).AssertOK().AssertJSONCount("data", 0)
	reader.GetJSON("/api/v1/media?folder="+campaigns+"&deep=1").AssertOK().AssertJSONCount("data", 1)
	reader.GetJSON("/api/v1/media?folder=root&deep=1").AssertOK().AssertJSONCount("data", 2)
	reader.GetJSON("/api/v1/media").AssertOK().AssertJSONCount("data", 2)
	reader.GetJSON("/api/v1/media?folder=0192e2b4-0000-7000-8000-000000000000").AssertUnprocessable()

	// Renaming a folder is one write; the item's path follows, its URL not.
	api.PatchJSON("/api/v1/media-folders/"+spring, map[string]any{"name": "Spring 2027"}).AssertOK().
		AssertJSONPath("_version", float64(2))
	reader.GetJSON("/api/v1/media/"+itemID).AssertOK().
		AssertJSONPath("folder.path", []any{"Campaigns", "Spring 2027"}).AssertJSONPath("url", itemURL)
	api.PatchJSON("/api/v1/media-folders/"+campaigns, map[string]any{"parent": spring}).AssertUnprocessable()
	reader.PatchJSON("/api/v1/media-folders/"+spring, map[string]any{"name": "X"}).AssertForbidden()

	// Moving a file.
	api.PatchJSON("/api/v1/media/"+itemID, map[string]any{"folder": campaigns}).AssertOK().
		AssertJSONPath("folder.id", campaigns).AssertJSONPath("url", itemURL)
	reader.PatchJSON("/api/v1/media/"+itemID, map[string]any{"folder": nil}).AssertForbidden()

	// Deleting a folder that holds something is refused, then allowed with
	// move_contents; no file goes.
	api.DeleteJSON("/api/v1/media-folders/"+campaigns).AssertStatus(http.StatusConflict).
		AssertJSONPath("message", "Campaigns has 1 file and 1 folder. Move or delete them first.")
	api.DeleteJSON("/api/v1/media-folders/" + campaigns + "?move_contents=1").AssertNoContent()
	api.DeleteJSON("/api/v1/media-folders/" + campaigns).AssertNotFound()
	reader.GetJSON("/api/v1/media/"+itemID).AssertOK().AssertJSONPath("folder", nil)
	reader.GetJSON("/api/v1/media-folders").AssertOK().AssertJSONCount("data", 1).
		AssertJSONPath("data.0.parent", nil).AssertJSONPath("data.0.path", []any{"Spring 2027"})

	// Activity: folder changes and file moves are in the media group.
	log := api.GetJSON("/api/v1/audit?group=media&limit=100").AssertOK().JSON[map[string]any]()["data"].([]any)
	var events []string
	for _, e := range log {
		entry := e.(map[string]any)
		if entry["subject"] == "@media-folders" || slices.Contains(stringsIn(entry["changed"]), "folder") {
			events = append(events, entry["event"].(string))
		}
	}
	want := []string{
		"media_folder.deleted", "media.updated", "media_folder.updated", "media.updated",
		"media_folder.updated", "media.created", "media_folder.created", "media_folder.created",
	}
	if !slices.Equal(events, want) {
		t.Errorf("events = %v, want %v", events, want)
	}
}

func stringsIn(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s, ok := s.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Moving many files from the admin's library (ADR 0044, phase 2): one
// request, one changeset, one line on the Activity page.
func TestAdminMoveMedia(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role librarian --label Librarian --allow @media=read,create").AssertSuccessful()
	client.Command("pannier:user lib@example.com --role librarian --password long-enough-password").AssertSuccessful()
	signIn := func(email string) {
		client.PostJSON("/admin/logout", nil)
		client.From("/admin/login").
			PostJSON("/admin/login", map[string]any{"email": email, "password": "long-enough-password"}).
			AssertRedirect("/admin/")
	}
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))

	signIn("edith@example.com")
	client.From("/admin/media").PostJSON("/admin/media/folders", map[string]any{"name": "Spring"}).
		AssertRedirectContains("/admin/media?folder=")
	var spring string
	client.Get("/admin/media").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("folders.list.0.id", func(id string) bool { spring = id; return id != "" }).Etc()
	})
	var ids []string
	for _, name := range []string{"a.png", "b.png", "c.png"} {
		r := client.Upload("/admin/media", nil, webtest.File{Field: "file", Name: name, Content: png.Bytes()}).AssertCreated()
		ids = append(ids, r.JSON[map[string]any]()["id"].(string))
	}

	client.From("/admin/media").PostJSON("/admin/media/move", map[string]any{"ids": ids[:2], "folder": spring}).
		AssertRedirect("/admin/media").AssertInertiaMatches(func(props *webtest.JSON) {
		// The top level lists every file, in whatever folder, and counts
		// them all; a folder narrows it to its own.
		props.Equals("flash.status", "2 files moved to Spring.").
			Equals("library.page.total", float64(3)).Equals("library.deep", true).
			Equals("folders.list.0.files", float64(2)).Equals("folders.rootFiles", float64(1)).
			Equals("folders.total", float64(3)).Etc()
	})
	client.Get("/admin/media?folder=" + spring).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("library.page.total", float64(2)).Equals("library.deep", false).Etc()
	})
	client.From("/admin/media").PostJSON("/admin/media/move", map[string]any{"ids": ids[:2], "folder": spring}).
		AssertRedirect("/admin/media").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.status", "The files are in that folder already.").Etc()
	})
	client.PostJSON("/admin/media/move", map[string]any{"ids": []string{}, "folder": spring}).AssertUnprocessable().
		AssertJSONPath("errors.ids.0", "Choose the files to move.")

	// One line on the Activity page, with both files in it.
	client.Get("/admin/activity?group=media").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("groups.0.entries.0.event", "media.updated").
			Equals("groups.0.entries.1.event", "media.updated").
			Where("groups.0.entries", func(e []any) bool { return len(e) == 2 }).Etc()
	})

	// Back to the top level.
	client.From("/admin/media").PostJSON("/admin/media/move", map[string]any{"ids": ids, "folder": nil}).
		AssertRedirect("/admin/media").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.status", "2 files moved to the library's top level.").
			Equals("library.page.total", float64(3)).Etc()
	})

	// A role without update moves nothing.
	signIn("lib@example.com")
	client.From("/admin/media").PostJSON("/admin/media/move", map[string]any{"ids": ids, "folder": spring}).
		AssertRedirect("/admin/media").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("flash.error", "The Librarian role may not update the media library.").
			Equals("library.page.total", float64(3)).Etc()
	})
}

// A field's upload folder (ADR 0044, phase 3): the editor learns its
// path, an upload from the field names it and makes it, and the picker
// lists a folder, searches below it or the whole library, and reads the
// tree.
func TestAdminUploadFolderAndPicker(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			for _, f := range c.Fields {
				if f.Name == "cover" {
					f.UploadFolder = "Covers"
				}
			}
		}
	})
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"}).
		AssertRedirect("/admin/")

	client.Get("/admin/collections/articles/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("collection.fields", func(fields []any) bool {
			for _, raw := range fields {
				f := raw.(map[string]any)
				if f["name"] == "cover" {
					return f["uploadFolder"] == "Covers"
				}
				if _, ok := f["uploadFolder"]; ok {
					return false // Sent only when set.
				}
			}
			return false
		}).Etc()
	})

	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	upload := func(name string, form url.Values) map[string]any {
		return client.Upload("/admin/media", form, webtest.File{Field: "file", Name: name, Content: png.Bytes()}).
			AssertCreated().JSON[map[string]any]()
	}
	cover := upload("harbour.png", url.Values{"folder_path": {"Covers"}})
	covers := cover["folder"].(map[string]any)["id"].(string)
	if again := upload("harbour-2.png", url.Values{"folder_path": {"covers"}}); again["folder"].(map[string]any)["id"] != covers {
		t.Errorf("second upload went to %v", again["folder"])
	}
	upload("top.png", nil)
	client.Upload("/admin/media", url.Values{"folder_path": {"a//b"}}, webtest.File{Field: "file", Name: "x.png", Content: png.Bytes()}).
		AssertUnprocessable().AssertJSONPath("errors.folder_path.0", "A folder's path is folder names with / between them, at most 8 folders deep, each 1 to 100 characters without control characters.")

	// The tree, for the picker.
	client.GetJSON("/admin/media/folders").AssertOK().
		AssertJSONPath("list.0.name", "Covers").AssertJSONPath("list.0.files", float64(2)).
		AssertJSONPath("rootFiles", float64(1)).AssertJSONPath("total", float64(3))

	// The picker: a folder's own files; a search there and below; the top
	// level's own files, and a search there covers everything; all=1 too.
	search := func(query string) int {
		return len(client.GetJSON("/admin/media/search?" + query).AssertOK().JSON[map[string]any]()["data"].([]any))
	}
	for query, want := range map[string]int{
		"folder=" + covers:                    2,
		"folder=root":                         1,
		"":                                    3,
		"folder=root&q=png":                   3,
		"folder=" + covers + "&q=top":         0,
		"folder=" + covers + "&q=top&all=1":   1,
		"folder=" + covers + "&q=harbour":     2,
		"folder=" + covers + "&type=image%2F": 2,
	} {
		if got := search(query); got != want {
			t.Errorf("search?%s: %d items, want %d", query, got, want)
		}
	}
}
