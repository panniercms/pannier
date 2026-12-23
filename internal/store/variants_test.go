package store_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// countingDisk counts the variants written to it.
type countingDisk struct {
	*memoryDisk
	variants atomic.Int32
}

func (d *countingDisk) WriteStream(ctx context.Context, path string, r io.Reader) error {
	if strings.HasPrefix(path, "media/variants/") {
		d.variants.Add(1)
	}
	return d.memoryDisk.WriteStream(ctx, path, r)
}

var testPresets = []store.ImagePreset{
	{Name: "card", Width: 80, Height: 45},
	{Name: "big", Width: 1000, Height: 1000, Fit: store.FitWithin},
}

// setupImages has a library with presets and pages whose body and FAQ
// answers hold images, and whose intro does not.
func setupImages(t *testing.T, o store.MediaOptions) (context.Context, *store.Store, *countingDisk) {
	t.Helper()
	reg, err := schema.NewRegistry(&schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.RichText("intro"),
		schema.RichText("body", schema.AllowImages),
		schema.Group("faq", []*schema.Field{
			schema.Text("question"),
			schema.RichText("answer", schema.AllowImages),
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.MediaFocalMigration, store.MediaFoldersMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	disk := &countingDisk{memoryDisk: &memoryDisk{files: map[string][]byte{}}}
	o.Disk, o.DiskName, o.MaxSize = disk, "memory", 4<<20
	if o.Presets == nil {
		o.Presets = testPresets
	}
	o.VariantURL = func(_ context.Context, p string) string { return "https://site.test/api/v1/" + p }
	return ctx, store.New(reg, store.WithMedia(o)), disk
}

// photo returns an opaque w×h image, light grey with a dark left half.
func photo(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8(0xe0)
			if x < w/2 {
				v = 0x20
			}
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 0xff})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func uploadImage(t *testing.T, ctx context.Context, s *store.Store, name string, data []byte) store.Record {
	t.Helper()
	contentType, ext := "image/png", "png"
	if strings.HasSuffix(name, ".jpg") {
		contentType, ext = "image/jpeg", "jpg"
	}
	item, err := s.UploadMedia(ctx, editor, file(name, contentType, ext, data), nil)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// variantOf returns a preset's URL, width and height from an item.
func variantOf(t *testing.T, item store.Record, preset string) (string, int64, int64) {
	t.Helper()
	variants, ok := item["variants"].(map[string]any)
	if !ok {
		t.Fatalf("variants = %#v", item["variants"])
	}
	v, ok := variants[preset].(map[string]any)
	if !ok {
		t.Fatalf("variants[%s] = %#v", preset, variants[preset])
	}
	return v["url"].(string), v["width"].(int64), v["height"].(int64)
}

// fileOf splits a variant URL into what the route reads.
func fileOf(url string) (id, preset, name string) {
	parts := strings.Split(strings.TrimPrefix(url, "https://site.test/api/v1/media/"), "/")
	return parts[0], parts[2], parts[3]
}

func TestVariantsAreMadeOnceOnDemand(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{})
	item := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := item["id"].(string)

	url, w, h := variantOf(t, item, "card")
	if w != 80 || h != 45 || !strings.HasPrefix(url, "https://site.test/api/v1/media/"+id+"/variants/card/") || !strings.HasSuffix(url, ".jpg") {
		t.Fatalf("card = %s %d×%d; an opaque PNG gives a JPEG", url, w, h)
	}
	if _, w, h := variantOf(t, item, "thumbnail"); w != 160 || h != 120 {
		t.Errorf("thumbnail = %d×%d; a variant is never larger than its original", w, h)
	}
	if disk.variants.Load() != 0 {
		t.Fatal("variants are made on demand, not on upload")
	}

	_, preset, name := fileOf(url)
	var wg sync.WaitGroup
	results := make([]store.VariantFile, 8)
	errs := make([]error, 8)
	for i := range results {
		wg.Go(func() { results[i], errs[i] = s.MediaVariant(ctx, id, preset, name) })
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i].Path != "media/variants/"+id+"/card-"+name || results[i].ContentType != "image/jpeg" {
			t.Fatalf("request %d: %+v %v", i, results[i], errs[i])
		}
	}
	if n := disk.variants.Load(); n != 1 {
		t.Fatalf("concurrent requests made the variant %d times", n)
	}
	img, err := jpeg.Decode(bytes.NewReader(disk.files[results[0].Path]))
	if err != nil || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 45 {
		t.Fatalf("the card is not an 80×45 JPEG: %v %v", img.Bounds(), err)
	}
	if _, err := s.MediaVariant(ctx, id, preset, name); err != nil || disk.variants.Load() != 1 {
		t.Errorf("a second request makes it again: %v", err)
	}
	for _, bad := range []struct{ id, preset string }{{id, "nope"}, {"0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b", "card"}, {"x", "card"}} {
		if _, err := s.MediaVariant(ctx, bad.id, bad.preset, name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s/%s: %v, want ErrNotFound", bad.id, bad.preset, err)
		}
	}
}

func TestTransparentImagesStayPNG(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{})
	img := photo(40, 40)
	img.SetNRGBA(3, 3, color.NRGBA{})
	item := uploadImage(t, ctx, s, "logo.png", encodePNG(t, img))
	url, _, _ := variantOf(t, item, "thumbnail")
	if !strings.HasSuffix(url, ".png") {
		t.Fatalf("a PNG with transparent pixels gives a PNG: %s", url)
	}
	id, preset, name := fileOf(url)
	v, err := s.MediaVariant(ctx, id, preset, name)
	if err != nil || v.ContentType != "image/png" {
		t.Fatalf("%+v %v", v, err)
	}
	out, err := png.Decode(bytes.NewReader(disk.files[v.Path]))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := out.At(3, 3).RGBA(); a == 0xffff {
		t.Error("the transparent pixel became opaque")
	}
}

func TestStaleTokenRedirects(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{})
	item := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := item["id"].(string)
	old, _, _ := variantOf(t, item, "card")
	_, preset, name := fileOf(old)
	if _, err := s.MediaVariant(ctx, id, preset, name); err != nil {
		t.Fatal(err)
	}

	updated, err := s.UpdateMedia(ctx, editor, id, map[string]any{"focal_point": map[string]any{"x": 0.25, "y": 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	current, _, _ := variantOf(t, updated, "card")
	if current == old {
		t.Fatal("a new focal point keeps the URL")
	}
	if got := disk.under("media/variants/" + id); len(got) != 0 {
		t.Errorf("a new focal point leaves the old variants: %v", got)
	}
	v, err := s.MediaVariant(ctx, id, preset, name)
	if err != nil || v.Redirect != current || v.Path != "" {
		t.Fatalf("an old token: %+v %v, want a redirect to %s", v, err, current)
	}
	if v, err := s.MediaVariant(ctx, id, preset, "anything.jpg"); err != nil || v.Redirect != current {
		t.Errorf("any other name: %+v %v", v, err)
	}
	if disk.variants.Load() != 1 {
		t.Errorf("a redirect made a variant")
	}
}

func TestImageSizeLimits(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{MaxPixels: 1000})
	big := uploadImage(t, ctx, s, "big.png", encodePNG(t, photo(40, 30)))
	if big["variants"] != nil {
		t.Errorf("an image over the pixel limit has variants: %v", big["variants"])
	}
	small := uploadImage(t, ctx, s, "small.png", encodePNG(t, photo(30, 30)))
	if small["variants"] == nil {
		t.Error("an image under the limit has no variants")
	}
	if _, err := s.MediaVariant(ctx, big["id"].(string), "thumbnail", "x.jpg"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a variant of an image over the limit: %v", err)
	}
	pdf, err := s.UploadMedia(ctx, editor, file("a.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil)
	if err != nil || pdf["variants"] != nil || pdf["focal_point"] != nil {
		t.Errorf("a PDF: %v %v", pdf, err)
	}

	// A file whose header says it fits but which cannot be read is a 404,
	// not an error.
	broken := uploadImage(t, ctx, s, "broken.png", encodePNG(t, photo(20, 20)))
	id := broken["id"].(string)
	disk.files["media/"+id+".png"] = disk.files["media/"+id+".png"][:40]
	url, _, _ := variantOf(t, broken, "card")
	_, preset, name := fileOf(url)
	if _, err := s.MediaVariant(ctx, id, preset, name); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a broken file: %v", err)
	}
}

func TestFocalPointIsVersioned(t *testing.T) {
	ctx, s, _ := setupImages(t, store.MediaOptions{})
	item := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := item["id"].(string)
	if item["focal_point"] != nil {
		t.Fatalf("a new item's focal point is the centre: %v", item["focal_point"])
	}

	updated, err := s.UpdateMedia(ctx, editor, id, map[string]any{"focal_point": map[string]any{"x": 0.623456, "y": 0.35}, "alt": "Boats"})
	if err != nil {
		t.Fatal(err)
	}
	focal, _ := updated["focal_point"].(map[string]any)
	if updated["_version"] != int64(2) || focal["x"] != 0.6235 || focal["y"] != 0.35 {
		t.Fatalf("updated = %v", updated)
	}
	history, err := s.MediaHistory(ctx, viewer, id)
	if err != nil || len(history) != 2 || strings.Join(history[0].Changed, ",") != "alt,focal_point" {
		t.Fatalf("history: %+v %v", history, err)
	}
	if snap, _ := history[0].Snapshot["focal_point"].(map[string]any); snap["x"] != 0.6235 {
		t.Errorf("the version holds the focal point: %v", history[0].Snapshot)
	}
	if _, ok := history[0].Snapshot["variants"]; ok {
		t.Error("a version holds the variants, which are derived")
	}

	same, err := s.UpdateMedia(ctx, editor, id, map[string]any{"focal_point": map[string]any{"x": 0.6235, "y": 0.35}})
	if err != nil || same["_version"] != int64(2) {
		t.Errorf("the same point again writes nothing: %v %v", same["_version"], err)
	}
	reset, err := s.UpdateMedia(ctx, editor, id, map[string]any{"focal_point": nil})
	if err != nil || reset["focal_point"] != nil || reset["_version"] != int64(3) {
		t.Errorf("reset: %v %v", reset, err)
	}

	for _, bad := range []any{map[string]any{"x": 1.5, "y": 0}, map[string]any{"x": 0.5}, "centre", map[string]any{"x": "0.5", "y": 0.5}} {
		if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"focal_point": bad}); !isInvalid(err, "focal_point") {
			t.Errorf("focal point %v: %v", bad, err)
		}
	}
	pdf, err := s.UploadMedia(ctx, editor, file("a.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateMedia(ctx, editor, pdf["id"].(string), map[string]any{"focal_point": map[string]any{"x": 0.5, "y": 0.5}}); !isInvalid(err, "focal_point") {
		t.Errorf("a PDF takes a focal point: %v", err)
	}
	if _, err := s.UpdateMedia(ctx, viewer, id, map[string]any{"focal_point": nil}); err == nil {
		t.Error("a viewer set the focal point")
	}
}

func TestDeletingAnItemDeletesItsVariants(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{})
	item := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := item["id"].(string)
	if err := s.WarmVariants(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := disk.under("media/variants/" + id); len(got) != 3 {
		t.Fatalf("warm made %v", got)
	}
	if err := s.DeleteMedia(ctx, editor, id); err != nil {
		t.Fatal(err)
	}
	if got := disk.under("media"); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
}

func TestWarmAndPrune(t *testing.T) {
	ctx, s, disk := setupImages(t, store.MediaOptions{})
	a := uploadImage(t, ctx, s, "a.png", encodePNG(t, photo(160, 120)))
	uploadImage(t, ctx, s, "b.png", encodePNG(t, photo(90, 90)))
	if _, err := s.UploadMedia(ctx, editor, file("a.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil); err != nil {
		t.Fatal(err)
	}

	var made []string
	if err := s.WarmVariants(ctx, "card", func(p store.WarmProgress) { made = append(made, p.Preset) }); err != nil {
		t.Fatal(err)
	}
	if len(made) != 2 || disk.variants.Load() != 2 {
		t.Fatalf("warm --preset card made %v", made)
	}
	if err := s.WarmVariants(ctx, "nope", nil); err == nil {
		t.Error("warming an unknown preset")
	}
	made = nil
	if err := s.WarmVariants(ctx, "", func(p store.WarmProgress) { made = append(made, p.Preset) }); err != nil || len(made) != 4 {
		t.Fatalf("warm made %v %v; the cards existed already", made, err)
	}

	// Files that nothing names: a variant of a preset since changed, a
	// variant of a deleted item, a file left by a failed upload, and one
	// being uploaded right now.
	aID := a["id"].(string)
	old := uuid.Must(uuid.NewV7()).String()
	stale := []string{
		"media/variants/" + aID + "/card-000000000000.jpg",
		"media/variants/" + old + "/card-111111111111.jpg",
		"media/orphan.png",
	}
	for _, p := range stale {
		disk.files[p] = []byte("x")
	}
	fresh := "media/" + uuid.Must(uuid.NewV7()).String() + ".png"
	disk.files[fresh] = []byte("x")
	before := len(disk.files)

	dry, err := s.PruneMedia(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(dry.Variants, " ") != stale[0]+" "+stale[1] || strings.Join(dry.Orphans, " ") != stale[2] {
		t.Fatalf("prune --dry-run = %+v", dry)
	}
	if len(disk.files) != before {
		t.Fatal("a dry run deleted files")
	}
	if _, err := s.PruneMedia(ctx, false); err != nil {
		t.Fatal(err)
	}
	for _, p := range stale {
		if disk.has(p) {
			t.Errorf("prune left %s", p)
		}
	}
	if !disk.has(fresh) {
		t.Error("prune deleted a file being uploaded")
	}
	if len(disk.files) != before-len(stale) {
		t.Errorf("prune deleted %d files, want %d", before-len(disk.files), len(stale))
	}
	if again, _ := s.PruneMedia(ctx, true); len(again.Variants)+len(again.Orphans) != 0 {
		t.Errorf("a second prune finds %+v", again)
	}
}

func TestRefreshCorrectsSizes(t *testing.T) {
	ctx, s, _ := setupImages(t, store.MediaOptions{})
	item := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := item["id"].(string)
	// As stored before Pannier read EXIF orientation, or by hand.
	if _, err := db.Table(store.MediaTable).WhereEq("id", id).Update(ctx, db.Values{"width": 120, "height": 160, "transparent": nil}); err != nil {
		t.Fatal(err)
	}
	var fixed []store.RefreshProgress
	if err := s.RefreshMedia(ctx, func(p store.RefreshProgress) { fixed = append(fixed, p) }); err != nil {
		t.Fatal(err)
	}
	if len(fixed) != 1 || strings.Join(fixed[0].Changed, ",") != "height,transparent,width" {
		t.Fatalf("refresh = %+v", fixed)
	}
	got, err := s.GetMedia(ctx, viewer, id)
	if err != nil || toInt(got["width"]) != 160 || toInt(got["height"]) != 120 || got["_version"] != int64(2) {
		t.Fatalf("after refresh: %v %v", got, err)
	}
	if history, _ := s.MediaHistory(ctx, viewer, id); history[0].ActorKind != access.System {
		t.Errorf("the correction is versioned by the system: %+v", history[0])
	}
	fixed = nil
	if err := s.RefreshMedia(ctx, func(p store.RefreshProgress) { fixed = append(fixed, p) }); err != nil || len(fixed) != 0 {
		t.Errorf("a second refresh changed %v %v", fixed, err)
	}
}

// imageDoc is a rich text document with a paragraph and an image.
func imageDoc(id string, attrs map[string]any) map[string]any {
	image := map[string]any{"media": id}
	for k, v := range attrs {
		image[k] = v
	}
	return map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Hello"}}},
		map[string]any{"type": "image", "attrs": image},
	}}
}

func TestImagesInRichText(t *testing.T) {
	ctx, s, _ := setupImages(t, store.MediaOptions{})
	photoItem := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(160, 120)))
	id := photoItem["id"].(string)
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "Boats at sunrise"}); err != nil {
		t.Fatal(err)
	}
	pdf, err := s.UploadMedia(ctx, editor, file("a.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Where images are allowed, and that they point at images.
	if _, err := s.Create(ctx, editor, "pages", map[string]any{"title": "x", "intro": imageDoc(id, nil)}); !isInvalid(err, "intro") ||
		!strings.Contains(errorText(err, "intro"), "content[1]: this field does not take images") {
		t.Errorf("an image in a field without AllowImages: %v", errorText(err, "intro"))
	}
	missing := "0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b"
	if _, err := s.Create(ctx, editor, "pages", map[string]any{"title": "x", "body": imageDoc(missing, nil)}); !strings.Contains(errorText(err, "body"), "The image at content[1] is not in the media library.") {
		t.Errorf("a missing image: %v", errorText(err, "body"))
	}
	faq := []any{map[string]any{"question": "Q", "answer": imageDoc(pdf["id"].(string), nil)}}
	if _, err := s.Create(ctx, editor, "pages", map[string]any{"title": "x", "faq": faq}); !strings.Contains(errorText(err, "faq.0.answer"), "is application/pdf, not an image") {
		t.Errorf("a PDF as an image: %v", errorText(err, "faq.0.answer"))
	}

	page, err := s.Create(ctx, editor, "pages", map[string]any{
		"title": "Harbour",
		"body":  imageDoc(id, map[string]any{"caption": " The harbour at dawn ", "file": map[string]any{"url": "https://evil.test/x.png"}}),
		"faq":   []any{map[string]any{"question": "Q", "answer": imageDoc(id, map[string]any{"alt": ""})}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pageID := page["id"].(string)

	// Every read adds the file; the stored document holds only the ID.
	got, err := s.Get(ctx, viewer, "pages", pageID)
	if err != nil {
		t.Fatal(err)
	}
	doc := got["body"].(*richtext.Node)
	img := doc.Content[1]
	fileAttr, ok := img.Attrs["file"].(store.Record)
	if !ok || fileAttr["id"] != id || fileAttr["alt"] != "Boats at sunrise" || fileAttr["url"] != "https://cdn.test/media/"+id+".png" || fileAttr["variants"] == nil {
		t.Fatalf("file = %#v", img.Attrs["file"])
	}
	if img.Attrs["caption"] != "The harbour at dawn" || img.Attrs["alt"] != nil {
		t.Errorf("attrs = %#v", img.Attrs)
	}
	html := string(richtext.HTML(doc))
	want := `<p>Hello</p><figure><img src="https://cdn.test/media/` + id + `.png" width="160" height="120" alt="Boats at sunrise" loading="lazy"><figcaption>The harbour at dawn</figcaption></figure>`
	if html != want {
		t.Errorf("HTML = %s\nwant   %s", html, want)
	}
	answer := got["faq"].([]map[string]any)[0]["answer"].(*richtext.Node)
	if f, _ := answer.Content[1].Attrs["file"].(store.Record); f["id"] != id || answer.Content[1].Attrs["alt"] != "" {
		t.Errorf("an image inside an item: %#v", answer.Content[1].Attrs)
	}
	history, err := s.History(ctx, editor, "pages", pageID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stringify(history[0].Snapshot["body"]), "file") {
		t.Errorf("the version holds the file: %s", stringify(history[0].Snapshot["body"]))
	}
	list, err := s.List(ctx, viewer, "pages", store.ListOptions{})
	if err != nil || list.Items[0]["body"].(*richtext.Node).Content[1].Attrs["file"] == nil {
		t.Errorf("a list adds the file too: %v", err)
	}

	// Sending the document back as it was read changes nothing.
	same, err := s.Update(ctx, editor, "pages", pageID, map[string]any{"body": got["body"], "faq": got["faq"]})
	if err != nil || same["_version"] != int64(1) {
		t.Errorf("sending back what was read: %v %v", same["_version"], err)
	}

	// The file cannot be deleted while a document shows it.
	var conflict *store.ConflictError
	if err := s.DeleteMedia(ctx, editor, id); !errors.As(err, &conflict) || !strings.Contains(conflict.Message, "used by 1 record in Pages") {
		t.Fatalf("deleting an image a document shows: %v", err)
	}
	if _, err := s.Update(ctx, editor, "pages", pageID, map[string]any{"body": nil}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMedia(ctx, editor, id); !errors.As(err, &conflict) {
		t.Fatalf("the FAQ answer still shows it: %v", err)
	}
	if _, err := s.Update(ctx, editor, "pages", pageID, map[string]any{"faq": nil}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMedia(ctx, editor, id); err != nil {
		t.Fatalf("deleting an image no document shows: %v", err)
	}
}

func TestRebuildReferencesFindsImages(t *testing.T) {
	ctx, s, _ := setupImages(t, store.MediaOptions{})
	id := uploadImage(t, ctx, s, "photo.png", encodePNG(t, photo(16, 16)))["id"].(string)
	if _, err := s.Create(ctx, editor, "pages", map[string]any{
		"title": "x", "body": imageDoc(id, nil),
		"faq": []any{map[string]any{"question": "Q", "answer": imageDoc(id, nil)}},
	}); err != nil {
		t.Fatal(err)
	}
	n, err := store.RebuildReferences(ctx, s.Registry())
	if err != nil || n != 2 {
		t.Fatalf("rebuild found %d references, want body and faq.answer: %v", n, err)
	}
	var conflict *store.ConflictError
	if err := s.DeleteMedia(ctx, editor, id); !errors.As(err, &conflict) {
		t.Errorf("after a rebuild: %v", err)
	}
}

func stringify(v any) string {
	var b strings.Builder
	switch d := v.(type) {
	case *richtext.Node:
		for _, img := range richtext.Images(d) {
			for k := range img.Node.Attrs {
				b.WriteString(k + " ")
			}
		}
	case map[string]any:
		for k, v := range d {
			b.WriteString(k + " " + stringify(v) + " ")
		}
	case []any:
		for _, v := range d {
			b.WriteString(stringify(v) + " ")
		}
	}
	return b.String()
}
