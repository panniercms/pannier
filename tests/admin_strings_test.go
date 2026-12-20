package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// The string translation screen (ADR 0046): the site strings as a table,
// saved as one save, with "Source changed" and JSON files in and out.

// translationSite has English and French, and five strings: two in a
// section, one long, one with a placeholder.
func translationSite(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
	cfg.Collections = append(cfg.Collections, sitestrings.Collection(
		sitestrings.String("read_more", "Read more"),
		sitestrings.String("by_author", "By {author}", schema.Help("{author} is the author's name.")),
		sitestrings.String("footer", "Made with care.", sitestrings.Long, schema.Section("Footer")),
		sitestrings.String("credits", "Photos by our readers.", schema.Section("Footer")),
		sitestrings.String("search", "Search"),
	))
}

// stringRows reads the screen's rows by name.
func stringRows(t *testing.T, b *laraveltest.Client, path string) (map[string]map[string]any, map[string]any) {
	t.Helper()
	props, _ := inertiaProps(t, b, path)
	rows := map[string]map[string]any{}
	for _, row := range props["strings"].([]any) {
		m := row.(map[string]any)
		rows[m["name"].(string)] = m
	}
	return rows, props
}

// stringVersions counts the strings record's versions over the API.
func stringVersions(t *testing.T, api *laraveltest.Client, id string) []any {
	t.Helper()
	return api.GetJSON("/api/v1/strings/" + id + "/versions").AssertOK().JSON[map[string]any]()["data"].([]any)
}

func TestStringScreenSavesEveryCellAsOneSave(t *testing.T) {
	client, _ := newApp(t, translationSite, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))

	// The strings' own pages open the screen.
	ada.Get("/admin/collections/strings").AssertRedirect("/admin/strings")
	ada.Get("/admin/collections/strings?locale=fr").AssertRedirect("/admin/strings?locale=fr")

	// It opens on French, the first language besides the default, before
	// the record exists.
	ada.Get("/admin/strings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("locale", "fr").Equals("id", nil).Equals("can.edit", true).
			Equals("source.code", "en").
			Equals("progress.translated", float64(0)).Equals("progress.total", float64(5)).
			Equals("strings.0.name", "read_more").Equals("strings.0.source", "Read more").
			Equals("strings.0.sourceIsDefault", true).Equals("strings.0.status", "missing").
			Equals("strings.2.section", "Footer").Equals("strings.2.long", true).
			Equals("strings.1.help", "{author} is the author's name.").
			Equals("locales.1.code", "fr").Equals("locales.1.translated", float64(0)).Etc()
	})

	// Two cells, one save: the record is created with one version.
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "values": map[string]any{"read_more": "Lire la suite", "by_author": "Par {author}"},
	}).AssertRedirect("/admin/strings?locale=fr")
	rows, props := stringRows(t, ada, "/admin/strings?locale=fr")
	id, _ := props["id"].(string)
	if id == "" || rows["read_more"]["text"] != "Lire la suite" || rows["read_more"]["status"] != "translated" {
		t.Fatalf("after the first save: id %q, %v", id, rows["read_more"])
	}
	if n := len(stringVersions(t, api, id)); n != 1 {
		t.Fatalf("versions after the first save = %d, want 1", n)
	}

	// Three more, one of them emptied back to its source: one more version,
	// naming each string in French.
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "_version": props["version"],
		"values": map[string]any{"footer": "Avec soin.", "search": "Recherche", "read_more": ""},
	}).AssertRedirect("/admin/strings?locale=fr")
	versions := stringVersions(t, api, id)
	if len(versions) != 2 {
		t.Fatalf("versions after the second save = %d, want 2", len(versions))
	}
	changed := versions[0].(map[string]any)["changed"].([]any)
	slices.SortFunc(changed, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	if got, _ := json.Marshal(changed); string(got) != `["footer.fr","read_more.fr","search.fr"]` {
		t.Errorf("changed = %s", got)
	}
	api.GetJSON("/api/v1/strings?locale=fr").AssertOK().
		AssertJSONPath("data.0.read_more", "Read more").AssertJSONPath("data.0.search", "Recherche")

	ada.Get("/admin/strings?locale=fr").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("progress.translated", float64(3)).
			Equals("history.0.number", float64(2)).
			Equals("history.0.changes.0.locale", "fr").Equals("history.0.changes.0.count", float64(3)).
			Equals("history.0.changes.0.label", "Français").Etc()
	})

	// A stale save is refused: someone saved since.
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "_version": 1, "values": map[string]any{"credits": "Photos"},
	}).AssertRedirect("/admin/strings?locale=fr")
	if n := len(stringVersions(t, api, id)); n != 2 {
		t.Errorf("a stale save wrote a version: %d", n)
	}

	// The record's form gives way to the screen; its versions still open.
	ada.Get("/admin/collections/strings/" + id).AssertRedirect("/admin/strings")
	ada.Get("/admin/collections/strings/" + id + "/versions/1").AssertOK()
}

func TestStringScreenSaysWhenTheSourceChanged(t *testing.T) {
	client, cms := newApp(t, translationSite, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))

	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "values": map[string]any{"read_more": "Lire la suite", "by_author": "Par {author}", "search": "Recherche"},
	}).AssertRedirect("/admin/strings?locale=fr")
	rows, props := stringRows(t, ada, "/admin/strings?locale=fr")
	id := props["id"].(string)
	for _, name := range []string{"read_more", "by_author", "search"} {
		if rows[name]["status"] != "translated" {
			t.Fatalf("%s: %v", name, rows[name]["status"])
		}
	}

	// English is written, over the API: French's read_more now stands on an
	// old source.
	api.PatchJSON("/api/v1/strings/"+id, map[string]any{"read_more": "Continue reading"}).AssertOK()
	rows, props = stringRows(t, ada, "/admin/strings?locale=fr")
	if rows["read_more"]["status"] != "changed" || rows["read_more"]["source"] != "Continue reading" || rows["read_more"]["sourceIsDefault"] != false {
		t.Fatalf("read_more after English changed: %v", rows["read_more"])
	}
	if rows["by_author"]["status"] != "translated" {
		t.Errorf("by_author: %v", rows["by_author"]["status"])
	}
	if p := props["progress"].(map[string]any); p["changed"] != float64(1) || p["translated"] != float64(3) {
		t.Errorf("progress = %v", p)
	}

	// A default changes in Go, as after a deploy: French's by_author, made
	// from it, is out of date too; search, whose default did not change,
	// is not.
	c := cms.Registry().Collection("strings")
	c.Field("by_author").ReadDefault = "Written by {author}"
	rows, _ = stringRows(t, ada, "/admin/strings?locale=fr")
	if rows["by_author"]["status"] != "changed" || rows["search"]["status"] != "translated" {
		t.Fatalf("after the default changed: by_author %v, search %v", rows["by_author"]["status"], rows["search"]["status"])
	}
	// In English, the written read_more stands on its default, which did
	// not change; an English text written before its default changes is
	// out of date once it does.
	c.Field("read_more").ReadDefault = "Read on"
	rows, _ = stringRows(t, ada, "/admin/strings?locale=en")
	if rows["read_more"]["status"] != "changed" || rows["read_more"]["source"] != "Read on" {
		t.Fatalf("English read_more after its default changed: %v", rows["read_more"])
	}

	// Marked as still correct, read_more is up to date without a version;
	// a new text for by_author is up to date too.
	before := len(stringVersions(t, api, id))
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "confirm": []string{"read_more"},
	}).AssertRedirect("/admin/strings?locale=fr")
	if n := len(stringVersions(t, api, id)); n != before {
		t.Errorf("marking as still correct wrote a version: %d, was %d", n, before)
	}
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "_version": before, "values": map[string]any{"by_author": "Écrit par {author}"},
	}).AssertRedirect("/admin/strings?locale=fr")
	rows, _ = stringRows(t, ada, "/admin/strings?locale=fr")
	if rows["read_more"]["status"] != "translated" || rows["by_author"]["status"] != "translated" {
		t.Errorf("after confirming and saving: read_more %v, by_author %v", rows["read_more"]["status"], rows["by_author"]["status"])
	}
}

func TestStringScreenPermissions(t *testing.T) {
	client, _ := newApp(t, translationSite, nil)
	ctx := context.WithoutCancel(client.Context())
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "en", "values": map[string]any{"read_more": "Continue"},
	}).AssertRedirect("/admin/strings?locale=en")
	for _, role := range []accounts.RoleInput{
		{Name: "french", Label: "French translators", Locales: []string{"fr"},
			Permissions: map[string][]access.Action{"strings": {access.Read, access.Update}},
			Fields:      map[string]access.FieldRules{"strings": {"credits": access.FieldHidden, "search": access.FieldReadOnly}}},
		{Name: "readers", Label: "Readers", Permissions: map[string][]access.Action{"strings": {access.Read}}},
		{Name: "outsiders", Label: "Outsiders", Permissions: map[string][]access.Action{"articles": {access.Read}}},
	} {
		if _, err := accounts.CreateRole(ctx, system, role); err != nil {
			t.Fatal(err)
		}
	}
	french := browser(t, client, "nina@example.com", "french")
	reader := browser(t, client, "rita@example.com", "readers")

	// The French translator sees four strings, search locked, and may edit
	// French only.
	rows, props := stringRows(t, french, "/admin/strings")
	if props["locale"] != "fr" || len(rows) != 4 || rows["credits"] != nil || rows["search"]["locked"] != true {
		t.Fatalf("translator's screen: locale %v, rows %v", props["locale"], rows)
	}
	if can := props["can"].(map[string]any); can["edit"] != true {
		t.Errorf("translator may not edit French: %v", can)
	}
	french.Get("/admin/strings?locale=en").AssertOK().AssertInertiaMatches(func(p *webtest.JSON) {
		p.Equals("can.edit", false).Equals("locales.0.canEdit", false).Equals("locales.1.canEdit", true).Etc()
	})
	french.From("/admin/strings?locale=en").PutJSON("/admin/strings", map[string]any{
		"locale": "en", "_version": 1, "values": map[string]any{"read_more": "Nope"},
	}).AssertRedirect("/admin/strings?locale=en")
	api.GetJSON("/api/v1/strings?locale=en").AssertOK().AssertJSONPath("data.0.read_more", "Continue")
	// A locked or hidden string is refused, even in French.
	for _, name := range []string{"search", "credits"} {
		french.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
			"locale": "fr", "_version": 1, "values": map[string]any{name: "Non"},
		})
		api.GetJSON("/api/v1/strings?locale=fr&fallback=false").AssertOK().AssertJSONPath("data.0."+name, nil)
	}
	french.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "_version": 1, "values": map[string]any{"read_more": "La suite"},
	}).AssertRedirect("/admin/strings?locale=fr")
	api.GetJSON("/api/v1/strings?locale=fr").AssertOK().AssertJSONPath("data.0.read_more", "La suite")

	// Hidden strings are in neither the export nor the import's matching.
	export := french.Get("/admin/strings/export?locale=fr").AssertOK()
	if !strings.Contains(export.Header.Get("Content-Disposition"), "strings-fr.json") {
		t.Errorf("Content-Disposition = %q", export.Header.Get("Content-Disposition"))
	}
	var file map[string]string
	if err := json.Unmarshal([]byte(export.Body), &file); err != nil {
		t.Fatalf("export: %v\n%s", err, export.Body)
	}
	if _, ok := file["credits"]; ok || file["read_more"] != "La suite" || len(file) != 4 {
		t.Errorf("export = %v", file)
	}
	plan := french.PostJSON("/admin/strings/import/preview", map[string]any{
		"locale": "fr", "file": `{"credits": "Photos", "search": "Cherche", "footer": "Avec soin."}`,
	}).AssertOK().JSON[map[string]any]()["plan"].(map[string]any)
	if got, _ := json.Marshal(plan["unknown"]); string(got) != `["credits"]` {
		t.Errorf("unknown = %s", got)
	}
	if locked := plan["locked"].([]any); len(locked) != 1 || locked[0].(map[string]any)["name"] != "search" {
		t.Errorf("locked = %v", locked)
	}
	if changes := plan["changes"].([]any); len(changes) != 1 {
		t.Errorf("changes = %v", changes)
	}
	// Importing English is refused, like editing it.
	french.PostJSON("/admin/strings/import/preview", map[string]any{"locale": "en", "file": `{}`}).AssertStatus(http.StatusForbidden)

	// A reader sees the table without editors, and may not save.
	reader.Get("/admin/strings").AssertOK().AssertInertiaMatches(func(p *webtest.JSON) {
		p.Equals("can.edit", false).Etc()
	})
	reader.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "_version": 3, "values": map[string]any{"footer": "Non"},
	}).AssertRedirect("/admin/strings?locale=fr")
	api.GetJSON("/api/v1/strings?locale=fr&fallback=false").AssertOK().AssertJSONPath("data.0.footer", nil)
	reader.PostJSON("/admin/strings/import/preview", map[string]any{"locale": "fr", "file": `{}`}).AssertStatus(http.StatusForbidden)
	// Someone who may not read the strings may not open the screen.
	browser(t, client, "nobody@example.com", "outsiders").Get("/admin/strings").AssertStatus(http.StatusForbidden)
}

func TestStringScreenImport(t *testing.T) {
	client, _ := newApp(t, translationSite, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada.From("/admin/strings?locale=fr").PutJSON("/admin/strings", map[string]any{
		"locale": "fr", "values": map[string]any{"search": "Recherche", "credits": "Photos"},
	}).AssertRedirect("/admin/strings?locale=fr")

	file := `{
  "read_more": "Lire la suite",
  "by_author": "Par {writer}",
  "search": "Recherche",
  "credits": "",
  "footer": 42,
  "nope": "Rien",
  "search_box": "` + strings.Repeat("é", 10) + `"
}`
	preview := ada.PostJSON("/admin/strings/import/preview", map[string]any{"locale": "fr", "file": file}).AssertOK().JSON[map[string]any]()
	plan := preview["plan"].(map[string]any)
	names := func(key string) string {
		var out []string
		for _, item := range plan[key].([]any) {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m["name"].(string))
			} else {
				out = append(out, item.(string))
			}
		}
		return strings.Join(out, ",")
	}
	for key, want := range map[string]string{
		"changes": "read_more,by_author", "unchanged": "search", "empty": "credits",
		"invalid": "footer", "unknown": "nope,search_box", "tooLong": "", "locked": "",
	} {
		if got := names(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	byAuthor := plan["changes"].([]any)[1].(map[string]any)
	if got, _ := json.Marshal([]any{byAuthor["missing"], byAuthor["unknown"]}); string(got) != `[["author"],["writer"]]` {
		t.Errorf("by_author's placeholders = %s", got)
	}
	// Nothing is saved by the preview.
	id := api.GetJSON("/api/v1/strings").AssertOK().JSON[map[string]any]()["data"].([]any)[0].(map[string]any)["id"].(string)
	if n := len(stringVersions(t, api, id)); n != 1 {
		t.Fatalf("versions after the preview = %d", n)
	}

	// Too long, for a short string's 255 characters.
	long := ada.PostJSON("/admin/strings/import/preview", map[string]any{
		"locale": "fr", "file": `{"read_more": "` + strings.Repeat("é", 256) + `"}`,
	}).AssertOK().JSON[map[string]any]()["plan"].(map[string]any)["tooLong"].([]any)
	if len(long) != 1 || long[0].(map[string]any)["length"] != float64(256) || long[0].(map[string]any)["max"] != float64(255) {
		t.Errorf("tooLong = %v", long)
	}
	// Not a JSON object.
	for _, bad := range []string{`["read_more"]`, `{"read_more": "x"`, `{} {}`, ``} {
		ada.PostJSON("/admin/strings/import/preview", map[string]any{"locale": "fr", "file": bad}).
			AssertStatus(http.StatusUnprocessableEntity)
	}

	// Confirming saves the changes, placeholder warning and all, as one
	// save.
	ada.From("/admin/strings?locale=fr").PostJSON("/admin/strings/import", map[string]any{
		"locale": "fr", "file": file, "_version": preview["version"],
	}).AssertRedirect("/admin/strings?locale=fr").AssertProp("flash.status", "2 strings imported.")
	versions := stringVersions(t, api, id)
	if len(versions) != 2 {
		t.Fatalf("versions after the import = %d, want 2", len(versions))
	}
	api.GetJSON("/api/v1/strings?locale=fr").AssertOK().
		AssertJSONPath("data.0.read_more", "Lire la suite").AssertJSONPath("data.0.by_author", "Par {writer}").
		AssertJSONPath("data.0.credits", "Photos")
	rows, _ := stringRows(t, ada, "/admin/strings?locale=fr")
	if rows["read_more"]["status"] != "translated" {
		t.Errorf("after the import: %v", rows["read_more"]["status"])
	}
	// The same file again changes nothing, and saves nothing.
	ada.From("/admin/strings?locale=fr").PostJSON("/admin/strings/import", map[string]any{
		"locale": "fr", "file": file, "_version": 2,
	}).AssertRedirect("/admin/strings?locale=fr")
	if n := len(stringVersions(t, api, id)); n != 2 {
		t.Errorf("an import without changes wrote a version: %d", n)
	}
}

func TestStringScreenWithoutLocales(t *testing.T) {
	client, _ := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, sitestrings.Collection(
			sitestrings.String("read_more", "Read more"),
			sitestrings.String("search", "Search"),
		))
	}, nil)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/strings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("locale", "").Equals("locales", []any{}).Equals("strings.0.source", "Read more").
			Equals("strings.0.sourceIsDefault", true).Equals("can.edit", true).Etc()
	})
	ada.From("/admin/strings").PutJSON("/admin/strings", map[string]any{
		"values": map[string]any{"read_more": "Continue"},
	}).AssertRedirect("/admin/strings")
	rows, _ := stringRows(t, ada, "/admin/strings")
	if rows["read_more"]["text"] != "Continue" || rows["read_more"]["status"] != "translated" || rows["search"]["status"] != "missing" {
		t.Fatalf("rows = %v", rows)
	}
	export := ada.Get("/admin/strings/export").AssertOK()
	if !strings.Contains(export.Header.Get("Content-Disposition"), "strings.json") ||
		export.Body != "{\n  \"read_more\": \"Continue\",\n  \"search\": \"\"\n}\n" {
		t.Errorf("export: %q %q", export.Header.Get("Content-Disposition"), export.Body)
	}
}
