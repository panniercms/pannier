package tests

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	pngenc "image/png"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Seeds (ADR 0037): demo content as JSON and Markdown files, loaded by
// pannier:seed through the local API and tracked in pannier_seeds.

// seedPNG is a small PNG image of one colour.
func seedPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for x := range 64 {
		for y := range 48 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := pngenc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// demoSeed returns the files of a seed that uses every value kind and seed
// key.
func demoSeed(t *testing.T) fstest.MapFS {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	return fstest.MapFS{
		"seed/seed.json": file(`{
  "format": 1, "name": "demo",
  "order": ["settings", "authors", "tags", "articles", "pages"],
  "users": [
    {"handle": "editor", "name": "Ellen Editor", "email": "editor@example.com", "role": "editor"},
    {"handle": "translator", "name": "Nina", "email": "translator@example.com",
     "role": {"name": "translator-fr", "label": "French translator", "allow": {"articles": ["read", "update"]}, "locales": ["fr"]}}
  ]
}`),
		"seed/media/media.json": file(`[
  {"file": "engine.png", "alt": "The engine", "focal_point": {"x": 0.25, "y": 0.5}, "folder": "Machines / Engines",
   "source": "https://example.com/engine", "author": "A. Engraver", "licence": "PDM", "checked": "2026-12-09"},
  {"file": "loom.png", "alt": "A loom", "source": "https://example.com/loom", "author": "B. Weaver", "licence": "CC0-1.0"}
]`),
		"seed/media/engine.png": &fstest.MapFile{Data: seedPNG(t, color.RGBA{200, 80, 40, 255})},
		"seed/media/loom.png":   &fstest.MapFile{Data: seedPNG(t, color.RGBA{40, 80, 200, 255})},
		"seed/content/settings.json": file(`[
  {"_handle": "settings", "site_name": "Demo", "nav": [{"label": "Articles", "path": "/articles"}],
   "_locales": {"fr": {"nav": [{"label": "Les articles", "path": "/fr/articles"}]}}}
]`),
		"seed/content/authors.json": file(`[
  {"_handle": "ada", "name": "Ada", "photo": "loom.png", "born": "1815-12-10"},
  {"_handle": "grace", "name": "Grace"}
]`),
		"seed/content/tags.json": file(`[
  {"_handle": "history", "name": "History"},
  {"_handle": "machines", "name": "Machines"}
]`),
		"seed/content/articles.json": file(`[
  {
    "_handle": "engine", "_publish": true,
    "title": "Notes on the Analytical Engine", "author": "ada", "tags": ["history", "machines"],
    "cover": "engine.png", "date": "-12d", "views": 42, "body": "@engine.en.md",
    "_locales": {"fr": {"title": "Notes sur la machine", "slug": "notes-sur-la-machine", "body": "@engine.fr.md"}},
    "_history": [{"title": "On the Analytical Engine"}]
  },
  {"_handle": "moth", "title": "What we learned from a moth", "author": "authors/grace", "body": "A *draft*."},
  {"_handle": "next", "title": "Punched cards, again", "author": "ada", "_schedule": "+3d"}
]`),
		"seed/content/articles/engine.en.md": file("## The engine\n\nIt *weaves* patterns.\n\n![](engine.png \"The engine, 1871\")\n"),
		"seed/content/articles/engine.fr.md": file("La machine **tisse** des motifs.\n"),
		"seed/content/pages.json": file(`[
  {"_handle": "about", "_publish": true, "title": "About", "sections": [
    {"_type": "quote", "text": "Hello"},
    {"_type": "image", "image": "loom.png"},
    {"_type": "featured", "articles": ["engine", "moth"]}
  ]}
]`),
	}
}

// newSeedApp returns an application with collections for every value kind
// and the seed in files.
func newSeedApp(t *testing.T, files fstest.MapFS, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
		cfg.Collections = []*schema.Collection{
			{Name: "settings", Single: true, Fields: []*schema.Field{
				schema.Text("site_name", schema.Required),
				schema.Group("nav", []*schema.Field{schema.Text("label"), schema.Text("path")}, schema.Localized),
			}},
			{Name: "authors", Singular: "Author", Fields: []*schema.Field{
				schema.Text("name", schema.Required), schema.Media("photo"), schema.Date("born"),
			}},
			{Name: "tags", Singular: "Tag", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
			{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Localized),
				schema.Slug("slug", "title", schema.Unique, schema.Localized),
				schema.RichText("body", schema.AllowImages, schema.Localized),
				schema.Media("cover", schema.Accept("image/*")),
				schema.DateTime("date"),
				schema.Integer("views"),
				schema.Relation("author", "authors"),
				schema.Relations("tags", "tags"),
			}},
			{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Blocks("sections", []*schema.Block{
					{Name: "quote", Fields: []*schema.Field{schema.LongText("text")}},
					{Name: "image", Fields: []*schema.Field{schema.Media("image")}},
					{Name: "featured", Fields: []*schema.Field{schema.Relations("articles", "articles")}},
				}),
			}},
		}
		cfg.Seeds = []pannier.Seed{{Name: "demo", Files: files}}
	}, laravel.Options{}, env)
}

func countRows(t *testing.T, client *laraveltest.Client, table string) int {
	t.Helper()
	n, err := db.Table(table).Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func mediaFiles(t *testing.T, client *laraveltest.Client) []string {
	t.Helper()
	var files []string
	for f, err := range storage.Use("public").AllFiles(client.Context(), "media") {
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

func TestSeedLoadsEveryKindOfValue(t *testing.T) {
	client, cms := newSeedApp(t, demoSeed(t), nil)
	ctx := client.Context()
	client.Command("pannier:seed").AssertSuccessful().
		AssertErrorOutputContains("Seeded demo. created: 2 media items, settings, 2 authors, 2 tags, 3 articles, 1 page.")

	sys := cms.System("Test")
	engine, err := sys.Collection("articles").Where("slug", pannier.Eq, "notes-on-the-analytical-engine").
		Expand("author", "tags", "cover").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Handles became IDs, a file name a media item with its alt text and
	// focal point.
	if got := engine["author"].(store.Record)["name"]; got != "Ada" {
		t.Errorf("author = %v", got)
	}
	tags := engine["tags"].([]store.Record)
	if len(tags) != 2 || tags[0]["name"] != "History" || tags[1]["name"] != "Machines" {
		t.Errorf("tags = %v", tags)
	}
	cover := engine["cover"].(store.Record)
	if cover["alt"] != "The engine" || cover["focal_point"].(map[string]any)["x"] != 0.25 {
		t.Errorf("cover = %v", cover)
	}
	// The seed's folder is made, and the file is in it (ADR 0044).
	inFolder, err := db.Table(store.MediaTable).Join(store.MediaFolderTable, store.MediaFolderTable+".id", "=", store.MediaTable+".folder_id").
		Pluck[string](ctx, store.MediaFolderTable+".name")
	if err != nil || len(inFolder) != 1 || inFolder[0] != "Engines" {
		t.Errorf("files in folders = %v, %v", inFolder, err)
	}
	if n, _ := db.Table(store.MediaFolderTable).Count(ctx); n != 2 {
		t.Errorf("%d folders, want 2", n)
	}
	if engine["views"] != int64(42) {
		t.Errorf("views = %#v", engine["views"])
	}
	// A relative date is relative to the run.
	date, err := time.Parse(time.RFC3339, engine["date"].(string))
	if err != nil || time.Since(date) < 12*24*time.Hour-2*time.Minute || time.Since(date) > 12*24*time.Hour+2*time.Minute {
		t.Errorf("date = %v, want 12 days ago", engine["date"])
	}
	// Markdown from a file, with an image from the seed's media.
	body := engine["body"].(*richtext.Node)
	if len(body.Content) != 3 || body.Content[0].Type != "heading" || body.Content[2].Type != "image" ||
		body.Content[2].Attrs["media"] != cover["id"] || body.Content[2].Attrs["caption"] != "The engine, 1871" {
		t.Errorf("body = %s", richtext.HTML(body))
	}
	if !strings.Contains(string(richtext.HTML(body)), "<em>weaves</em>") {
		t.Errorf("body = %s", richtext.HTML(body))
	}
	// _locales: the French values.
	fr, err := sys.Collection("articles").Locale("fr").Get(ctx, engine["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if fr["title"] != "Notes sur la machine" || fr["slug"] != "notes-sur-la-machine" ||
		!strings.Contains(string(richtext.HTML(fr["body"].(*richtext.Node))), "<strong>tisse</strong>") {
		t.Errorf("French = %v %v", fr["title"], fr["slug"])
	}
	// _history: an earlier title first, by the seed.
	versions, err := version.List(ctx, "articles", engine["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	first := versions[len(versions)-1]
	if first.Number != 1 {
		first = versions[0]
	}
	if title, _ := first.Snapshot["title"].(map[string]any); title["en"] != "On the Analytical Engine" || first.ActorName != "Demo starter content" {
		t.Errorf("first version = %v by %s", first.Snapshot["title"], first.ActorName)
	}
	// _publish published the first; the draft and the scheduled one are not.
	site := cms.Site().Collection("articles")
	if page, err := site.List(ctx); err != nil || page.Total != 1 {
		t.Errorf("published = %d, %v; want 1", page.Total, err)
	}
	next, err := sys.Collection("articles").Where("title", pannier.Eq, "Punched cards, again").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := db.Table(store.ScheduleTable).WhereEq("subject_id", next["id"]).WhereEq("action", "publish").Count(ctx)
	if err != nil || n != 1 {
		t.Errorf("schedules of the scheduled article = %d, %v", n, err)
	}
	// Blocks, with media and handles inside.
	about, err := sys.Collection("pages").Where("title", pannier.Eq, "About").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sections := about["sections"].([]map[string]any)
	if len(sections) != 3 || sections[1]["image"] == nil || len(sections[2]["articles"].([]string)) != 2 {
		t.Errorf("sections = %v", sections)
	}
	settings, err := sys.Single("settings").Locale("fr").Get(ctx)
	if err != nil || settings["nav"].([]map[string]any)[0]["label"] != "Les articles" {
		t.Errorf("settings = %v, %v", settings, err)
	}
	author, err := sys.Collection("authors").Where("name", pannier.Eq, "Ada").First(ctx)
	if err != nil || author["born"] != "1815-12-10" || author["photo"] == nil {
		t.Errorf("ada = %v, %v", author, err)
	}
}

func TestSeedRunsAgainWithoutWriting(t *testing.T) {
	client, _ := newSeedApp(t, demoSeed(t), nil)
	client.Command("pannier:seed demo").AssertSuccessful()
	versions, media := countRows(t, client, version.Table), len(mediaFiles(t, client))
	client.Command("pannier:seed demo").AssertSuccessful().
		AssertErrorOutputContains("unchanged: 2 media items, settings, 2 authors, 2 tags, 3 articles, 1 page").
		AssertErrorOutputMissing("created:")
	if got := countRows(t, client, version.Table); got != versions {
		t.Errorf("versions = %d after the second run, want %d", got, versions)
	}
	if got := len(mediaFiles(t, client)); got != media {
		t.Errorf("media files = %d, want %d", got, media)
	}
}

// The files an entry's translations name go into its checksum, which must
// not depend on the order Go visits the languages in.
func TestSeedRunsAgainWithoutWritingInSeveralLanguages(t *testing.T) {
	files := fstest.MapFS{
		"seed/seed.json": {Data: []byte(`{"format": 1, "name": "demo", "order": ["notes"]}`)},
	}
	var entries []string
	for i := range 6 {
		var locales []string
		for _, code := range []string{"de", "el", "es", "fr"} {
			name := fmt.Sprintf("n%d.%s.md", i, code)
			files["seed/content/notes/"+name] = &fstest.MapFile{Data: []byte("In " + code + ".\n")}
			locales = append(locales, fmt.Sprintf(`"%s": {"body": "@%s"}`, code, name))
		}
		entries = append(entries, fmt.Sprintf(`{"_handle": "n%d", "body": "In English.", "_locales": {%s}}`, i, strings.Join(locales, ", ")))
	}
	files["seed/content/notes.json"] = &fstest.MapFile{Data: []byte("[" + strings.Join(entries, ",\n") + "]")}
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Locales = []schema.Locale{
			{Code: "en", Label: "English"}, {Code: "de", Label: "Deutsch"}, {Code: "el", Label: "Ελληνικά"},
			{Code: "es", Label: "Español"}, {Code: "fr", Label: "Français"},
		}
		cfg.Collections = []*schema.Collection{
			{Name: "notes", Singular: "Note", Fields: []*schema.Field{schema.RichText("body", schema.Localized)}},
		}
		cfg.Seeds = []pannier.Seed{{Name: "demo", Files: files}}
	}, laravel.Options{}, nil)
	client.Command("pannier:seed demo").AssertSuccessful().AssertErrorOutputContains("created: 6 notes")
	client.Command("pannier:seed demo").AssertSuccessful().
		AssertErrorOutputContains("unchanged: 6 notes").AssertErrorOutputMissing("updated:")
}

func TestSeedKeepsEditedRecordsAndDoesNotBringBackDeletedOnes(t *testing.T) {
	files := demoSeed(t)
	client, cms := newSeedApp(t, files, nil)
	ctx := client.Context()
	client.Command("pannier:seed").AssertSuccessful()

	editor := cms.System("Maria")
	moth, err := editor.Collection("articles").Where("title", pannier.Eq, "What we learned from a moth").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := editor.Collection("articles").Update(ctx, moth["id"].(string), map[string]any{"title": "A moth, by Maria"}); err != nil {
		t.Fatal(err)
	}
	next, err := editor.Collection("articles").Where("title", pannier.Eq, "Punched cards, again").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.Collection("articles").Delete(ctx, next["id"].(string)); err != nil {
		t.Fatal(err)
	}
	// The starter's content improves: untouched records follow it.
	files["seed/content/authors.json"].Data = []byte(`[{"_handle": "ada", "name": "Ada", "photo": "loom.png", "born": "1815-12-10"}, {"_handle": "grace", "name": "Grace Hopper"}]`)
	files["seed/content/articles.json"].Data = bytes.ReplaceAll(files["seed/content/articles.json"].Data, []byte("A *draft*."), []byte("A *draft*, improved."))

	client.Command("pannier:seed").AssertSuccessful().
		AssertErrorOutputContains("updated: 1 author").
		AssertErrorOutputContains("kept as they are: 2 articles").
		AssertOutputContains("articles/moth is kept as it is: edited by Maria on ").
		AssertOutputContains("articles/next was deleted since it was seeded; it is not made again.")
	if _, err := cms.System("Test").Collection("authors").Where("name", pannier.Eq, "Grace Hopper").First(ctx); err != nil {
		t.Errorf("the untouched author was not updated: %v", err)
	}
	got, err := cms.System("Test").Collection("articles").Draft(true).Get(ctx, moth["id"].(string))
	if err != nil || got["title"] != "A moth, by Maria" {
		t.Errorf("edited article = %v, %v", got["title"], err)
	}
	if _, err := cms.System("Test").Collection("articles").Where("title", pannier.Eq, "Punched cards, again").Draft(true).First(ctx); err == nil {
		t.Error("the deleted article came back")
	}
}

func TestSeedFreshRemovesOnlyWhatTheSeedMade(t *testing.T) {
	client, cms := newSeedApp(t, demoSeed(t), nil)
	ctx := client.Context()
	client.Command("pannier:seed").AssertSuccessful()
	sys := cms.System("Maria")
	grace, err := sys.Collection("authors").Where("name", pannier.Eq, "Grace").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A record of the site's own, which points to a seeded author.
	own, err := sys.Collection("articles").Create(ctx, map[string]any{"title": "Our own article", "author": grace["id"]})
	if err != nil {
		t.Fatal(err)
	}
	engine, err := sys.Collection("articles").Where("slug", pannier.Eq, "notes-on-the-analytical-engine").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("articles").Update(ctx, engine["id"].(string), map[string]any{"title": "Edited"}); err != nil {
		t.Fatal(err)
	}

	// Without --force, the edited records are listed and the question asked.
	client.Command("pannier:seed --fresh", laraveltest.Answer("Delete them and seed again? Each delete can be restored from History.", "no")).
		AssertExitCode(1).AssertOutputContains("articles/engine, edited by Maria")

	client.Command("pannier:seed --fresh --force").AssertSuccessful().
		AssertErrorOutputContains("removed: 2 media items, settings, 1 author, 2 tags, 3 articles, 1 page").
		AssertOutputContains("authors/grace is kept:")
	if _, err := sys.Collection("articles").Draft(true).Get(ctx, own["id"].(string)); err != nil {
		t.Errorf("the site's own article: %v", err)
	}
	if _, err := sys.Collection("articles").Draft(true).Get(ctx, engine["id"].(string)); err == nil {
		t.Error("the seeded article was not removed")
	}
	page, err := sys.Collection("articles").Draft(true).List(ctx)
	if err != nil || page.Total != 4 {
		t.Errorf("articles = %d, %v; want the 3 seeded again and our own", page.Total, err)
	}
	// The deletes are versions, which History can restore.
	if v, err := version.List(ctx, "articles", engine["id"].(string)); err != nil || v[0].Op != version.Deleted {
		t.Errorf("versions of the removed article: %v, %v", v, err)
	}
	// Running again changes nothing.
	client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputMissing("created:")
}

// A seed's records may point to records earlier in the same file, such as
// a page to its parent. One run gives them all the same time, so --fresh
// deletes them in the reverse of the files' order: a page goes before its
// parent, and nothing is kept for pointing to itself.
func TestSeedFreshDeletesInTheReverseOfTheFilesOrder(t *testing.T) {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	files := fstest.MapFS{
		"seed/seed.json":        file(`{"format": 1, "name": "tree", "order": ["pages"]}`),
		"seed/media/media.json": file(`[]`),
		"seed/content/pages.json": file(`[
  {"_handle": "a", "title": "A", "slug": "a"},
  {"_handle": "b", "title": "B", "slug": "b", "parent": "a"},
  {"_handle": "c", "title": "C", "slug": "c", "parent": "b"},
  {"_handle": "d", "title": "D", "slug": "d", "parent": "c"},
  {"_handle": "e", "title": "E", "slug": "e", "parent": "d"},
  {"_handle": "b2", "title": "B2", "slug": "b2", "parent": "a"},
  {"_handle": "c2", "title": "C2", "slug": "c2", "parent": "b2"}
]`),
	}
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{{Name: "pages", Singular: "Page", Tree: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Slug("slug", "title"),
		}}}
		cfg.Seeds = []pannier.Seed{{Name: "tree", Files: files}}
	}, laravel.Options{}, nil)
	client.Command("pannier:seed").AssertSuccessful()
	for range 5 {
		client.Command("pannier:seed --fresh --force").AssertSuccessful().
			AssertErrorOutputContains("removed: 7 pages; created: 7 pages").AssertOutputMissing("is kept")
	}
}

// A record may point to one after it in its file too, as a page links to
// the next: --fresh tries it again once the page that links to it is gone.
func TestSeedFreshRemovesRecordsThatEarlierOnesPointTo(t *testing.T) {
	files := fstest.MapFS{
		"seed/seed.json": {Data: []byte(`{"format": 1, "name": "chain", "order": ["pages"]}`)},
		"seed/content/pages.json": {Data: []byte(`[
  {"_handle": "a", "title": "A", "next": "b"},
  {"_handle": "b", "title": "B", "next": "c"},
  {"_handle": "c", "title": "C"}
]`)},
	}
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{{Name: "pages", Singular: "Page", Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Relation("next", "pages"),
		}}}
		cfg.Seeds = []pannier.Seed{{Name: "chain", Files: files}}
	}, laravel.Options{}, nil)
	client.Command("pannier:seed").AssertSuccessful()
	for range 2 {
		client.Command("pannier:seed --fresh --force").AssertSuccessful().
			AssertErrorOutputContains("removed: 3 pages; created: 3 pages").AssertOutputMissing("is kept")
	}
}

func TestSeedForgetKeepsTheRecords(t *testing.T) {
	client, cms := newSeedApp(t, demoSeed(t), nil)
	client.Command("pannier:seed").AssertSuccessful()
	client.Command("pannier:seed --forget").AssertSuccessful().AssertErrorOutputContains("Forgot 11 records of the demo seed.")
	if n := countRows(t, client, "pannier_seeds"); n != 0 {
		t.Errorf("pannier_seeds has %d rows", n)
	}
	page, err := cms.System("Test").Collection("articles").Draft(true).List(client.Context())
	if err != nil || page.Total != 3 {
		t.Errorf("articles = %d, %v", page.Total, err)
	}
}

func TestSeedAsksInProduction(t *testing.T) {
	client, _ := newSeedApp(t, demoSeed(t), map[string]string{"APP_ENV": "production"})
	client.Command("pannier:seed", laraveltest.Answer("Are you sure you want to run this command?", "no")).
		AssertExitCode(1).AssertErrorOutputContains("Command cancelled.")
	if n := countRows(t, client, "articles"); n != 0 {
		t.Fatalf("%d articles written after the refusal", n)
	}
	client.Command("pannier:seed --force").AssertSuccessful()
	if n := countRows(t, client, "articles"); n != 3 {
		t.Fatalf("%d articles with --force, want 3", n)
	}
}

func TestSeedDryRunWritesNothing(t *testing.T) {
	client, _ := newSeedApp(t, demoSeed(t), nil)
	versions := countRows(t, client, version.Table)
	client.Command("pannier:seed --dry-run").AssertSuccessful().
		AssertErrorOutputContains("Dry run of demo: nothing was written. created: 2 media items")
	for _, table := range []string{"articles", "authors", "pannier_media", "pannier_seeds"} {
		if n := countRows(t, client, table); n != 0 {
			t.Errorf("%s has %d rows after a dry run", table, n)
		}
	}
	if n := countRows(t, client, version.Table); n != versions {
		t.Errorf("%d versions after a dry run, want %d", n, versions)
	}
	if files := mediaFiles(t, client); len(files) != 0 {
		t.Errorf("media files after a dry run: %v", files)
	}
}

func TestSeedUsers(t *testing.T) {
	client, _ := newSeedApp(t, demoSeed(t), nil)
	out := client.Command("pannier:seed --users").AssertSuccessful().
		AssertErrorOutputContains("created: 1 role, 2 users").
		AssertOutputContains("These passwords are shown only once")
	if !strings.Contains(out.Stdout, "editor@example.com") || !strings.Contains(out.Stdout, "translator@example.com") {
		t.Errorf("output lacks the accounts:\n%s", out.Stdout)
	}
	if n, _ := db.Table("pannier_roles").WhereEq("name", "translator-fr").Count(client.Context()); n != 1 {
		t.Error("the translator's role was not made")
	}
	client.Command("pannier:seed --users").AssertSuccessful().
		AssertErrorOutputContains("unchanged: 1 role, 2 users").AssertOutputMissing("shown only once")
	client.Command("pannier:seed --fresh --force").AssertSuccessful().AssertErrorOutputContains("removed:").AssertErrorOutputContains("removed: 1 role, 2 users,")
}

func TestSeedErrorsNameTheFileAndLineAndWriteNothing(t *testing.T) {
	for _, tt := range []struct {
		name, file, data, want string
	}{
		{"unknown handle", "seed/content/articles.json", `[
  {"_handle": "a", "title": "A", "author": "ada"},
  {"_handle": "b", "title": "B", "author": "nobody"}
]`, `content/articles.json:3: author: no authors entry has the handle "nobody"`},
		{"unknown field", "seed/content/authors.json", `[{"_handle": "ada", "nom": "Ada"}]`, `content/authors.json:1: nom is not a field of authors`},
		{"no handle", "seed/content/tags.json", "[\n\n  {\"name\": \"x\"}]", `content/tags.json:3: give the entry a _handle`},
		{"markdown", "seed/content/articles/engine.en.md", "Fine.\n\n<div>no</div>\n", `content/articles/engine.en.md: line 3: HTML is not supported`},
		{"licence", "seed/media/media.json", `[{"file": "engine.png", "alt": "x", "source": "s", "author": "a", "licence": "CC-BY-4.0"}, {"file": "loom.png", "alt": "y", "source": "s", "author": "a", "licence": "PDM"}]`, `media/media.json:1: engine.png has the licence "CC-BY-4.0"`},
		{"folder", "seed/media/media.json", `[{"file": "engine.png", "alt": "x", "folder": "a//b", "source": "s", "author": "a", "licence": "PDM"}, {"file": "loom.png", "alt": "y", "source": "s", "author": "a", "licence": "PDM"}]`, `media/media.json:1: folder "a//b" must be folder names`},
		{"alt text", "seed/media/media.json", `[{"file": "engine.png", "source": "s", "author": "a", "licence": "PDM"}, {"file": "loom.png", "alt": "y", "source": "s", "author": "a", "licence": "PDM"}]`, `engine.png needs alt text`},
		{"invalid value", "seed/content/tags.json", `[{"_handle": "history", "name": ""}]`, `content/tags.json:1: tags "history": name: The name field is required.`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := demoSeed(t)
			files[tt.file] = &fstest.MapFile{Data: []byte(tt.data)}
			client, _ := newSeedApp(t, files, nil)
			client.Command("pannier:seed").AssertExitCode(1).AssertErrorOutputContains(tt.want)
			for _, table := range []string{"authors", "pannier_media", "pannier_seeds"} {
				if n := countRows(t, client, table); n != 0 {
					t.Errorf("%s has %d rows after a failed run", table, n)
				}
			}
			// The files stored before the failure are removed again.
			if files := mediaFiles(t, client); len(files) != 0 {
				t.Errorf("media files after a failed run: %v", files)
			}
		})
	}
}

func TestSeedNamesAreChecked(t *testing.T) {
	for _, s := range []pannier.Seed{{Name: "Demo", Files: fstest.MapFS{}}, {Name: "demo"}} {
		if _, err := pannier.New(pannier.Config{Seeds: []pannier.Seed{s}}); err == nil {
			t.Errorf("%+v: no error", s)
		}
	}
}
