package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// plan returns the migration plan of collections against ctx's database.
func plan(t *testing.T, ctx context.Context, cs ...*schema.Collection) (store.Plan, *schema.Registry) {
	t.Helper()
	reg, err := schema.NewRegistry(cs...)
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	return p, reg
}

func TestPlanRecordsItemShapes(t *testing.T) {
	ctx, _ := setupWith(t, listCollections(false), nil)
	if p, _ := plan(t, ctx, listCollections(false)...); !p.Empty() {
		t.Fatalf("after applying, the plan should be empty:\n%s", p)
	}

	// A new sub-field needs no rewrite, but the planner records it so a
	// later rename or removal is compared with it.
	cs := listCollections(false)
	faq := cs[2].Field("faq")
	faq.Fields = append(faq.Fields, schema.Text("note"))
	p, _ := plan(t, ctx, cs...)
	if len(p.Steps) != 1 || p.Steps[0].Risk != store.Safe ||
		p.Steps[0].Summary != "Record the shapes of pages.faq, for the next plan to compare with" {
		t.Fatalf("plan:\n%s", p)
	}
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if p, _ := plan(t, ctx, cs...); !p.Empty() {
		t.Fatalf("plan:\n%s", p)
	}
}

// pagesV1 is a pages collection before a round of renames and removals.
func pagesV1() []*schema.Collection {
	return []*schema.Collection{{Name: "pages", Drafts: true, Fields: []*schema.Field{
		schema.Text("title"),
		schema.Blocks("sections", []*schema.Block{
			{Name: "hero", Fields: []*schema.Field{schema.Text("title"), schema.Text("subtitle")}},
			{Name: "quote", Fields: []*schema.Field{schema.Text("text")}},
			{Name: "video", Fields: []*schema.Field{schema.URL("url")}},
			{Name: "gallery", Fields: []*schema.Field{schema.Group("images", []*schema.Field{schema.Media("src"), schema.Text("caption")})}},
		}),
		schema.Group("faq", []*schema.Field{schema.Text("question"), schema.Text("note")}),
	}}}
}

// pagesV2 renames and removes sub-fields and block types of pagesV1.
func pagesV2() []*schema.Collection {
	return []*schema.Collection{{Name: "pages", Drafts: true, Fields: []*schema.Field{
		schema.Text("title"),
		schema.Blocks("sections", []*schema.Block{
			{Name: "hero", Fields: []*schema.Field{schema.Text("heading", schema.RenamedFrom("title"))}},
			{Name: "testimonial", RenamedFrom: "quote", Fields: []*schema.Field{schema.Text("text")}},
			{Name: "gallery", Fields: []*schema.Field{schema.Group("images", []*schema.Field{schema.Media("image", schema.RenamedFrom("src")), schema.Text("caption")})}},
		}),
		schema.Group("faq", []*schema.Field{schema.Text("question")}),
	}}}
}

func TestPlanRenamesAndRemovesInsideItems(t *testing.T) {
	ctx, s1, _ := setupWithMedia(t, pagesV1())
	image := upload(t, ctx, s1, "a.png", "image/png", "png")
	page, err := s1.Create(ctx, admin, "pages", map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "title": "Old title", "subtitle": "Gone soon"},
			map[string]any{"_type": "quote", "text": "Lovely"},
			map[string]any{"_type": "video", "url": "https://example.com/v"},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"src": image, "caption": "Asparagus"}}},
		},
		"faq":      []any{map[string]any{"question": "Open?", "note": "Internal"}},
		"_publish": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := page["id"].(string)

	p, reg := plan(t, ctx, pagesV2()...)
	var summaries []string
	for _, step := range p.Steps {
		summaries = append(summaries, "["+step.Risk.String()+"] "+step.Summary)
	}
	want := []string{
		"[risky] Rename sub-field title to heading in the hero blocks of pages.sections (rewrites stored items)",
		"[risky] Rename block type quote to testimonial in pages.sections (rewrites stored items)",
		"[risky] Rename sub-field src to image in the items of pages.sections.images (rewrites stored items)",
		`[destructive] Remove sub-field subtitle from the hero blocks of pages.sections and the values 2 item(s) hold (if it was renamed, add schema.RenamedFrom("subtitle") to the new sub-field)`,
		`[destructive] Remove block type video from pages.sections and the 2 item(s) of that type (if it was renamed, add RenamedFrom: "video" to the new block)`,
		`[destructive] Remove sub-field note from the items of pages.faq and the values 2 item(s) hold (if it was renamed, add schema.RenamedFrom("note") to the new sub-field)`,
		"[safe] Update the index of references inside the items of pages",
		"[safe] Record the shapes of pages.faq, pages.sections, for the next plan to compare with",
	}
	if got := strings.Join(summaries, "\n"); !sameLines(got, want) {
		t.Fatalf("plan:\n%s\nwant (in any order):\n%s", got, strings.Join(want, "\n"))
	}
	if err := p.Apply(ctx, false); !errors.Is(err, store.ErrDestructive) {
		t.Fatalf("got %v, want the destructive plan refused", err)
	}
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	// Running the same steps again changes nothing.
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := plan(t, ctx, pagesV2()...); !p.Empty() {
		t.Fatalf("plan after applying:\n%s", p)
	}

	// Both copies hold the new shape, in the stored JSON itself.
	for _, table := range []string{"pages", "pages__published"} {
		raw, err := db.Table(table).WhereEq("id", id).Value[string](ctx, "sections")
		if err != nil {
			t.Fatal(err)
		}
		for _, gone := range []string{`"title"`, "subtitle", "quote", "video", `"src"`} {
			if strings.Contains(raw, gone) {
				t.Errorf("%s.sections still holds %s: %s", table, gone, raw)
			}
		}
		for _, kept := range []string{`"heading":"Old title"`, `"_type":"testimonial"`, `"image":"` + image} {
			if !strings.Contains(raw, kept) {
				t.Errorf("%s.sections lacks %s: %s", table, kept, raw)
			}
		}
	}
	paths, err := db.Table(store.ReferencesTable).WhereEq("record_id", id).OrderBy("published").Pluck[string](ctx, "path")
	if err != nil || strings.Join(paths, ",") != "sections.images.image,sections.images.image" {
		t.Fatalf("references = %v, %v", paths, err)
	}

	s2 := store.New(reg)
	record, err := s2.Get(ctx, admin, "pages", id, store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	sections := items(t, record["sections"])
	if len(sections) != 3 || sections[0]["heading"] != "Old title" || sections[1]["_type"] != "testimonial" {
		t.Fatalf("sections = %v", sections)
	}

	// Version 1 was written before the renames. Restoring it maps the old
	// names while the models say RenamedFrom, and leaves out what was removed.
	restored, err := s2.Restore(ctx, admin, "pages", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if record["_version"] != restored["_version"] {
		t.Fatalf("restoring the same content wrote version %v (was %v): %v", restored["_version"], record["_version"], restored["sections"])
	}
}

func TestReadsFollowRenamesBeforeTheyAreApplied(t *testing.T) {
	ctx, s1, _ := setupWithMedia(t, pagesV1())
	page, err := s1.Create(ctx, admin, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero", "title": "Old title"},
		map[string]any{"_type": "video", "url": "https://example.com/v"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := schema.NewRegistry(pagesV2()...)
	if err != nil {
		t.Fatal(err)
	}
	// New code, plan not applied yet: reads show the new names and leave
	// removed types out.
	record, err := store.New(reg).Get(ctx, admin, "pages", page["id"].(string), store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	sections := items(t, record["sections"])
	if len(sections) != 1 || sections[0]["heading"] != "Old title" {
		t.Fatalf("sections = %v", sections)
	}
}

func TestPlanTurningDraftsOnIndexesPublishedReferences(t *testing.T) {
	cs := listCollections(false)
	ctx, s, _ := setupWithMedia(t, cs)
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{map[string]any{"_type": "hero", "heading": "Hi", "image": image}}})

	cs = listCollections(false)
	cs[2].Drafts = true
	p, _ := plan(t, ctx, cs...)
	if !strings.Contains(p.String(), "[safe] Update the index of references inside the items of pages") {
		t.Fatalf("plan:\n%s", p)
	}
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	n, err := db.Table(store.ReferencesTable).WhereEq("published", true).Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("published references: %d %v", n, err)
	}
}

// setupWithMedia is setupWith with a media library.
func setupWithMedia(t *testing.T, cs []*schema.Collection) (context.Context, *store.Store, *memoryDisk) {
	t.Helper()
	disk := &memoryDisk{files: map[string][]byte{}}
	ctx, s := setupWith(t, cs, []store.Option{store.WithMedia(store.MediaOptions{Disk: disk, DiskName: "memory", MaxSize: 1 << 20})})
	return ctx, s, disk
}

// sameLines reports whether got holds exactly the lines of want, in any
// order.
func sameLines(got string, want []string) bool {
	lines := strings.Split(got, "\n")
	if len(lines) != len(want) {
		return false
	}
	seen := map[string]int{}
	for _, l := range lines {
		seen[l]++
	}
	for _, w := range want {
		if seen[w] == 0 {
			return false
		}
		seen[w]--
	}
	return true
}
