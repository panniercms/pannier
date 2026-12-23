package tests

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// A seed of a site's own content (ADR 0055, section 4): Seed.Own, media
// of the library's types, references to later entries in two passes, a
// redirect to a record by handle, and the shorter report.

func seedFile(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

// seedMP4 is the start of an MP4 file, enough for its type to be read
// from its bytes.
func seedMP4() []byte {
	return append([]byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41"), make([]byte, 512)...)
}

// ownSeed is Fernhallow's own content: a photograph that is all rights
// reserved, a background video, rooms, pages whose buttons link each
// other, and a redirect to a page by handle.
func ownSeed(t *testing.T) fstest.MapFS {
	return fstest.MapFS{
		"seed/seed.json": seedFile(`{"format": 1, "name": "fernhallow", "order": ["redirects", "pages", "rooms"]}`),
		"seed/media/media.json": seedFile(`[
  {"file": "garden.png", "alt": "The garden at dusk", "licence": "All rights reserved", "focal_point": {"x": 0.5, "y": 0.4}},
  {"file": "waves.mp4", "decorative": true}
]`),
		"seed/media/garden.png": &fstest.MapFile{Data: seedPNG(t, color.RGBA{40, 120, 60, 255})},
		"seed/media/waves.mp4":  &fstest.MapFile{Data: seedMP4()},
		"seed/content/redirects.json": seedFile(`[
  {"_handle": "old-stay", "from": "/stay", "to_record": "pages:stay"},
  {"_handle": "old-rooms", "from": "/rooms", "to": "/stay"}
]`),
		"seed/content/pages.json": seedFile(`[
  {"_handle": "stay", "_publish": true, "title": "Stay", "hero": "waves.mp4",
   "button": {"type": "record", "collection": "pages", "id": "garden"},
   "sections": [{"_type": "rooms", "rooms": ["oak", "ash"], "cta": [{"link": {"type": "record", "collection": "pages", "id": "garden"}}]}]},
  {"_handle": "garden", "_publish": true, "title": "The garden", "photo": "garden.png",
   "button": {"type": "record", "collection": "pages", "id": "stay"}}
]`),
		"seed/content/rooms.json": seedFile(`[
  {"_handle": "oak", "name": "Oak", "page": "stay"},
  {"_handle": "ash", "name": "Ash", "page": "garden"}
]`),
	}
}

func ownSeedApp(t *testing.T, files fstest.MapFS, own bool, configure func(*pannier.Config), env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{
			{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
				schema.Text("title", schema.Required),
				schema.Slug("slug", "title"),
				schema.Media("photo", schema.Accept("image/*")),
				schema.Media("hero"),
				schema.Link("button"),
				schema.Blocks("sections", []*schema.Block{
					{Name: "rooms", Fields: []*schema.Field{
						schema.Relations("rooms", "rooms"),
						schema.Group("cta", []*schema.Field{schema.Link("link")}),
					}},
				}),
			}},
			{Name: "rooms", Singular: "Room", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
				schema.Relation("page", "pages"),
			}},
			redirects.Collection(),
		}
		cfg.Site = pannier.Site{Routes: map[string]pannier.Route{"pages": {Path: "/{slug}"}}}
		cfg.Seeds = []pannier.Seed{{Name: "fernhallow", Files: files, Own: own}}
		if configure != nil {
			configure(cfg)
		}
	}, laravel.Options{}, env)
}

func TestOwnSeedLoadsTheSitesOwnContent(t *testing.T) {
	client, cms := ownSeedApp(t, ownSeed(t), true, nil, nil)
	ctx := client.Context()
	client.Command("pannier:seed").AssertSuccessful().
		AssertErrorOutputContains("created: 2 media items, 2 redirects, 2 pages, 2 rooms")
	sys := cms.System("Test")

	// The photograph with any licence, and a video.
	var media []struct {
		Filename string `db:"filename"`
		MimeType string `db:"mime_type"`
		Path     string `db:"path"`
	}
	if err := db.Table(store.MediaTable).OrderBy("filename").GetInto(ctx, &media); err != nil {
		t.Fatal(err)
	}
	if len(media) != 2 || media[0].MimeType != "image/png" || media[1].MimeType != "video/mp4" || !strings.HasSuffix(media[1].Path, ".mp4") {
		t.Fatalf("media = %+v", media)
	}

	// Two pages whose buttons link each other, and a block pointing to
	// rooms later in the files.
	stay, err := sys.Collection("pages").Where("title", pannier.Eq, "Stay").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	garden, err := sys.Collection("pages").Where("title", pannier.Eq, "The garden").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := schema.LinkRef(stay["button"]); !strings.Contains(got, garden["id"].(string)) {
		t.Errorf("Stay's button = %v, want The garden", stay["button"])
	}
	if got := schema.LinkRef(garden["button"]); !strings.Contains(got, stay["id"].(string)) {
		t.Errorf("The garden's button = %v, want Stay", garden["button"])
	}
	sections := stay["sections"].([]map[string]any)
	if len(sections) != 1 || len(sections[0]["rooms"].([]string)) != 2 {
		t.Errorf("sections = %v", sections)
	}
	cta := sections[0]["cta"].([]map[string]any)
	if len(cta) != 1 || !strings.Contains(schema.LinkRef(cta[0]["link"]), garden["id"].(string)) {
		t.Errorf("cta = %v", cta)
	}
	// The published copy has them too.
	live, err := cms.Site().Collection("pages").Get(ctx, stay["id"].(string))
	if err != nil || !strings.Contains(schema.LinkRef(live["button"]), garden["id"].(string)) {
		t.Errorf("published Stay = %v, %v", live["button"], err)
	}

	// The redirect names the page by its ID, and one with an ID keeps it.
	rules, err := sys.Collection("redirects").List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, r := range rules.Items {
		got[r["from"].(string)] = r["to_record"]
	}
	if got["/stay"] != "pages:"+stay["id"].(string) || got["/rooms"] != nil {
		t.Errorf("to_record = %v", got)
	}

	// Stay was written twice in the run, each write with its versions by
	// the seed, "Fernhallow content".
	versions, err := version.List(ctx, "pages", stay["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if v.ActorName != "Fernhallow content" {
			t.Errorf("version %d by %q", v.Number, v.ActorName)
		}
	}
	recorded, err := db.Table("pannier_seeds").WhereEq("subject", "pages").WhereEq("handle", "stay").Pluck[int64](ctx, "version")
	if err != nil {
		t.Fatal(err)
	}
	// The seed records its last save (as for any entry, a publish after
	// it is not an edit): the second pass's update.
	if len(versions) != 4 || versions[1].Op != version.Updated || len(recorded) != 1 || recorded[0] != versions[1].Number {
		t.Errorf("versions of Stay = %d (want create, publish, update, publish), recorded %v", len(versions), recorded)
	}

	// A second run finds the targets in the seeds table and writes nothing.
	n := countRows(t, client, version.Table)
	client.Command("pannier:seed").AssertSuccessful().
		AssertErrorOutputContains("unchanged: 2 media items, 2 redirects, 2 pages, 2 rooms").AssertErrorOutputMissing("updated:")
	if got := countRows(t, client, version.Table); got != n {
		t.Errorf("versions = %d after the second run, want %d", got, n)
	}
}

// The same files as a starter's seed: the licence rule holds.
func TestStarterSeedKeepsTheLicenceRule(t *testing.T) {
	client, _ := ownSeedApp(t, ownSeed(t), false, nil, nil)
	client.Command("pannier:seed").AssertExitCode(1).
		AssertErrorOutputContains(`media/media.json:2: garden.png has the licence "All rights reserved"`)
	if n := countRows(t, client, "pannier_media"); n != 0 {
		t.Errorf("%d media items after a refused seed", n)
	}
}

func TestOwnSeedNamesAndProduction(t *testing.T) {
	if got := (pannier.Seed{Name: "fernhallow", Own: true}).ActorName(); got != "Fernhallow content" {
		t.Errorf("own = %q", got)
	}
	if got := (pannier.Seed{Name: "fernhallow"}).ActorName(); got != "Fernhallow starter content" {
		t.Errorf("starter = %q", got)
	}
	client, _ := ownSeedApp(t, ownSeed(t), true, nil, map[string]string{"APP_ENV": "production"})
	client.Command("pannier:seed", laraveltest.Answer("Are you sure you want to run this command?", "no")).
		AssertExitCode(1).AssertErrorOutputContains("seeding loads the site's own content").AssertErrorOutputMissing("demo content")
	client.Command("pannier:seed --force").AssertSuccessful()
	// pannier:doctor's demo content check leaves an own seed out.
	client.Command("pannier:doctor").AssertOutputMissing("demo content from the fernhallow seed")
}

func TestSeedMediaAreCheckedAsUploads(t *testing.T) {
	for _, tt := range []struct {
		name      string
		edit      func(fstest.MapFS)
		configure func(*pannier.Config)
		want      string
	}{
		{"focal point on a video", func(f fstest.MapFS) {
			f["seed/media/media.json"] = seedFile(`[{"file": "garden.png", "alt": "x"}, {"file": "waves.mp4", "decorative": true, "focal_point": {"x": 0.5, "y": 0.5}}]`)
		}, nil, "media/media.json:1: waves.mp4 is video/mp4; only an image has a focal point"},
		{"too large", nil, func(cfg *pannier.Config) { cfg.MediaMaxSize = 256 }, "the media library takes files up to 256 bytes (Config.MediaMaxSize)"},
		{"a type the library refuses", nil, func(cfg *pannier.Config) { cfg.MediaTypes = []string{"image/png"} }, "waves.mp4 is video/mp4; the media library takes image/png (Config.MediaTypes)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := ownSeed(t)
			if tt.edit != nil {
				tt.edit(files)
			}
			client, _ := ownSeedApp(t, files, true, tt.configure, nil)
			client.Command("pannier:seed").AssertExitCode(1).AssertErrorOutputContains(tt.want)
			if n := countRows(t, client, "pannier_media"); n != 0 {
				t.Errorf("%d media items after a refused seed", n)
			}
		})
	}
}

// A required relation still needs its target earlier: the first write
// must be valid.
func TestSeedRequiredRelationCannotPointForward(t *testing.T) {
	files := fstest.MapFS{
		"seed/seed.json": seedFile(`{"format": 1, "name": "fernhallow", "order": ["bookings", "rooms"]}`),
		"seed/content/bookings.json": seedFile(`[
  {"_handle": "first", "guest": "Ada", "room": "oak"}
]`),
		"seed/content/rooms.json": seedFile(`[{"_handle": "oak", "name": "Oak"}]`),
	}
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{
			{Name: "rooms", Singular: "Room", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
			{Name: "bookings", Singular: "Booking", Fields: []*schema.Field{
				schema.Text("guest", schema.Required), schema.Relation("room", "rooms", schema.Required),
			}},
		}
		cfg.Seeds = []pannier.Seed{{Name: "fernhallow", Files: files, Own: true}}
	}, laravel.Options{}, nil)
	client.Command("pannier:seed").AssertExitCode(1).
		AssertErrorOutputContains(`content/bookings.json:2: room: "oak" is later in the files; a required field's record must come before the entry`)
	if n := countRows(t, client, "rooms"); n != 0 {
		t.Errorf("%d rooms after a refused seed", n)
	}
}

// A redirect may come after its page too, and one that names a record by
// its ID keeps it.
func TestSeedRedirectToRecordAfterItsPage(t *testing.T) {
	files := ownSeed(t)
	files["seed/seed.json"] = seedFile(`{"format": 1, "name": "fernhallow", "order": ["pages", "rooms", "redirects"]}`)
	client, cms := ownSeedApp(t, files, true, nil, nil)
	ctx := client.Context()
	terms, err := cms.System("Maria").Collection("pages").Create(ctx, map[string]any{"title": "Terms"})
	if err != nil {
		t.Fatal(err)
	}
	byID := "pages:" + terms["id"].(string)
	files["seed/content/redirects.json"] = seedFile(`[
  {"_handle": "old-stay", "from": "/stay", "to_record": "pages:stay"},
  {"_handle": "old-terms", "from": "/terms", "to_record": "` + byID + `"}
]`)
	client.Command("pannier:seed").AssertSuccessful()
	if rule, err := cms.System("Test").Collection("redirects").Where("from", pannier.Eq, "/terms").First(ctx); err != nil || rule["to_record"] != byID {
		t.Errorf("to_record by ID = %v, %v", rule["to_record"], err)
	}
	stay, err := cms.System("Test").Collection("pages").Where("title", pannier.Eq, "Stay").Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := cms.System("Test").Collection("redirects").Where("from", pannier.Eq, "/stay").First(ctx)
	if err != nil || rule["to_record"] != "pages:"+stay["id"].(string) {
		t.Fatalf("to_record = %v, %v", rule["to_record"], err)
	}
	// Written once: the page was made before it.
	if v, _ := version.List(ctx, "redirects", rule["id"].(string)); len(v) != 1 {
		t.Errorf("%d versions of the redirect, want 1", len(v))
	}
}

// Records kept because someone changed them are summed per collection and
// who changed them; -v lists each.
// A later version of a seed may point a redirect it made before at a page
// it adds, later in the files: the redirect waits for its page.
func TestSeedRedirectChangedToAPageAddedLater(t *testing.T) {
	files := ownSeed(t)
	client, cms := ownSeedApp(t, files, true, nil, nil)
	client.Command("pannier:seed").AssertSuccessful()
	files["seed/content/redirects.json"] = seedFile(`[
  {"_handle": "old-stay", "from": "/stay", "to_record": "pages:stay"},
  {"_handle": "old-rooms", "from": "/rooms", "to": null, "to_record": "pages:rooms"}
]`)
	files["seed/content/pages.json"] = seedFile(strings.TrimSuffix(string(files["seed/content/pages.json"].Data), "\n]") + `,
  {"_handle": "rooms", "_publish": true, "title": "Our rooms"}
]`)
	client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputContains("updated: 1 redirect")
	ctx := client.Context()
	page, err := cms.System("test").Collection("pages").Where("title", pannier.Eq, "Our rooms").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := cms.System("test").Collection("redirects").Where("from", pannier.Eq, "/rooms").First(ctx)
	if err != nil || rule["to_record"] != "pages:"+page["id"].(string) || rule["to"] != nil {
		t.Errorf("the redirect = %v, %v", rule, err)
	}
	client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputMissing("updated:")
}

func TestSeedReportSumsKeptRecords(t *testing.T) {
	var rooms []string
	for i := range 12 {
		rooms = append(rooms, fmt.Sprintf(`{"_handle": "room-%d", "name": "Room %d"}`, i, i))
	}
	files := fstest.MapFS{
		"seed/seed.json":          seedFile(`{"format": 1, "name": "fernhallow", "order": ["rooms"]}`),
		"seed/content/rooms.json": seedFile("[" + strings.Join(rooms, ",\n") + "]"),
	}
	client, cms := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{{Name: "rooms", Singular: "Room", Fields: []*schema.Field{schema.Text("name", schema.Required)}}}
		cfg.Seeds = []pannier.Seed{{Name: "fernhallow", Files: files, Own: true}}
	}, laravel.Options{}, nil)
	ctx := client.Context()
	client.Command("pannier:seed").AssertSuccessful()
	importer := cms.System("Room import")
	page, err := importer.Collection("rooms").Limit(20).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Items {
		if _, err := importer.Collection("rooms").Update(ctx, r["id"].(string), map[string]any{"name": r["name"].(string) + " (imported)"}); err != nil {
			t.Fatal(err)
		}
	}
	out := client.Command("pannier:seed").AssertSuccessful().
		AssertErrorOutputContains("kept as they are: 12 rooms").
		AssertOutputContains("rooms: 12 kept as they are, changed since by Room import.")
	if n := strings.Count(out.Stdout, "is kept as it is"); n != 0 {
		t.Errorf("%d lines for each record without -v:\n%s", n, out.Stdout)
	}
	out = client.Command("pannier:seed -v").AssertSuccessful()
	if n := strings.Count(out.Stdout, "is kept as it is: edited by Room import on "); n != 12 {
		t.Errorf("%d lines with -v, want 12:\n%s", n, out.Stdout)
	}
	if strings.Contains(out.Stdout, "rooms: 12 kept") {
		t.Errorf("-v still sums:\n%s", out.Stdout)
	}
}
