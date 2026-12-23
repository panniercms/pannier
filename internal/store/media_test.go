package store_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// memoryDisk keeps files in memory and serves them from a fake CDN.
type memoryDisk struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (d *memoryDisk) WriteStream(_ context.Context, path string, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[path] = data
	return nil
}

func (d *memoryDisk) Delete(_ context.Context, path string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.files, path)
	return nil
}

func (d *memoryDisk) URL(_ context.Context, path string) (string, error) {
	return "https://cdn.test/" + path, nil
}

func (d *memoryDisk) ReadStream(_ context.Context, path string) (io.ReadCloser, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	data, ok := d.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (d *memoryDisk) Exists(_ context.Context, path string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.files[path]
	return ok, nil
}

func (d *memoryDisk) Files(_ context.Context, directory string) iter.Seq2[string, error] {
	d.mu.Lock()
	var paths []string
	for p := range d.files {
		if strings.HasPrefix(p, directory+"/") {
			paths = append(paths, p)
		}
	}
	d.mu.Unlock()
	slices.Sort(paths)
	return func(yield func(string, error) bool) {
		for _, p := range paths {
			if !yield(p, nil) {
				return
			}
		}
	}
}

func (d *memoryDisk) DeleteDirectory(_ context.Context, directory string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for p := range d.files {
		if strings.HasPrefix(p, directory+"/") {
			delete(d.files, p)
		}
	}
	return nil
}

// has reports whether the disk holds a file.
func (d *memoryDisk) has(path string) bool {
	ok, _ := d.Exists(context.Background(), path)
	return ok
}

// under lists the files in a directory.
func (d *memoryDisk) under(directory string) []string {
	var out []string
	for p, err := range d.Files(context.Background(), directory) {
		if err != nil {
			panic(err)
		}
		out = append(out, p)
	}
	return out
}

func (d *memoryDisk) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.files)
}

type readSeekNopCloser struct{ *bytes.Reader }

func (readSeekNopCloser) Close() error { return nil }

func file(name, contentType, ext string, data []byte) store.MediaFile {
	return store.MediaFile{
		Name: name, ContentType: contentType, Extension: ext, Size: int64(len(data)),
		Open: func() (io.ReadSeekCloser, error) { return readSeekNopCloser{bytes.NewReader(data)}, nil },
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func setupMedia(t *testing.T, options ...store.Option) (context.Context, *store.Store, *memoryDisk) {
	t.Helper()
	reg, err := schema.NewRegistry(&schema.Collection{Name: "posts", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Media("cover", schema.Accept("image/*")),
		schema.Media("attachment"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.MediaMigration, store.MediaLocalesMigration, store.MediaFocalMigration, store.MediaFoldersMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	disk := &memoryDisk{files: map[string][]byte{}}
	options = append([]store.Option{store.WithMedia(store.MediaOptions{Disk: disk, DiskName: "memory", MaxSize: 1 << 20})}, options...)
	return ctx, store.New(reg, options...), disk
}

func TestMediaUploadAndDetails(t *testing.T) {
	ctx, s, disk := setupMedia(t)

	item, err := s.UploadMedia(ctx, editor, file(`C:\Users\ada\Holiday photo.PNG`, "image/png", "png", pngBytes(t, 40, 30)), map[string]any{"alt": "  A beach  "})
	if err != nil {
		t.Fatal(err)
	}
	id := item["id"].(string)
	for field, want := range map[string]any{
		"filename": "Holiday photo.PNG", "mime_type": "image/png",
		"alt": "A beach", "_version": int64(1), "url": "https://cdn.test/media/" + id + ".png",
	} {
		if got := item[field]; got != want {
			t.Errorf("%s = %#v, want %#v", field, got, want)
		}
	}
	if toInt(item["width"]) != 40 || toInt(item["height"]) != 30 {
		t.Errorf("size = %v×%v, want 40×30", item["width"], item["height"])
	}
	if disk.count() != 1 {
		t.Fatalf("disk holds %d files", disk.count())
	}

	updated, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "", "filename": "beach.png"})
	if err != nil || updated["alt"] != nil || updated["filename"] != "beach.png" || updated["_version"] != int64(2) {
		t.Fatalf("update: %v %v", updated, err)
	}
	if same, err := s.UpdateMedia(ctx, editor, id, map[string]any{"filename": "beach.png"}); err != nil || same["_version"] != int64(2) {
		t.Fatalf("a no-op update should not bump the version: %v %v", same["_version"], err)
	}
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"filename": "../etc/passwd"}); !isInvalid(err, "filename") {
		t.Errorf("a file name with slashes: %v", err)
	}
	history, err := s.MediaHistory(ctx, viewer, id)
	if err != nil || len(history) != 2 || history[0].Op != version.Updated {
		t.Fatalf("history: %v %v", history, err)
	}

	page, err := s.ListMedia(ctx, viewer, store.MediaQuery{Search: "beach", Type: "image/"})
	if err != nil || page.Total != 1 {
		t.Fatalf("list: %v %v", page, err)
	}
	if page, _ := s.ListMedia(ctx, viewer, store.MediaQuery{Type: "video/"}); page.Total != 0 {
		t.Errorf("type filter found %d", page.Total)
	}
}

func toInt(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	}
	return -1
}

func isInvalid(err error, field string) bool {
	var invalid *store.InvalidError
	return errors.As(err, &invalid) && invalid.Errors.Messages(field) != nil
}

func TestMediaRefusesUnsafeTypesAndLargeFiles(t *testing.T) {
	ctx, s, disk := setupMedia(t)
	for _, f := range []store.MediaFile{
		file("logo.svg", "image/svg+xml", "svg", []byte(`<svg onload="alert(1)"/>`)),
		file("page.html", "text/html", "html", []byte(`<script>alert(1)</script>`)),
		file("big.png", "image/png", "png", make([]byte, 2<<20)),
	} {
		_, err := s.UploadMedia(ctx, editor, f, nil)
		if !isInvalid(err, "file") {
			t.Errorf("%s: %v", f.Name, err)
		}
	}
	if _, err := s.UploadMedia(ctx, viewer, file("a.png", "image/png", "png", pngBytes(t, 1, 1)), nil); err == nil {
		t.Error("a viewer should not upload")
	}
	if disk.count() != 0 {
		t.Errorf("refused uploads left %d files", disk.count())
	}
}

func TestMediaFieldsAndDelete(t *testing.T) {
	ctx, s, disk := setupMedia(t)
	image, err := s.UploadMedia(ctx, editor, file("a.png", "image/png", "png", pngBytes(t, 2, 2)), nil)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := s.UploadMedia(ctx, editor, file("a.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil)
	if err != nil {
		t.Fatal(err)
	}
	imageID, pdfID := image["id"].(string), pdf["id"].(string)

	if _, err := s.Create(ctx, editor, "posts", map[string]any{"title": "x", "cover": pdfID}); !isInvalid(err, "cover") ||
		!strings.Contains(errorText(err, "cover"), "takes images") {
		t.Errorf("a PDF as cover: %v", errorText(err, "cover"))
	}
	if _, err := s.Create(ctx, editor, "posts", map[string]any{"title": "x", "cover": "0192e2b4-0000-7000-8000-000000000000"}); !isInvalid(err, "cover") {
		t.Errorf("a missing item: %v", err)
	}
	post, err := s.Create(ctx, editor, "posts", map[string]any{"title": "x", "cover": imageID, "attachment": pdfID})
	if err != nil {
		t.Fatal(err)
	}

	var conflict *store.ConflictError
	if err := s.DeleteMedia(ctx, editor, imageID); !errors.As(err, &conflict) {
		t.Fatalf("deleting an item in use: %v", err)
	}
	if _, err := s.Update(ctx, editor, "posts", post["id"].(string), map[string]any{"cover": nil}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMedia(ctx, editor, imageID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMedia(ctx, viewer, imageID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted item: %v", err)
	}
	if disk.count() != 1 {
		t.Errorf("the deleted item's file is still there: %d files", disk.count())
	}
	if history, err := s.MediaHistory(ctx, viewer, imageID); err != nil || history[0].Op != version.Deleted {
		t.Errorf("history after delete: %v %v", history, err)
	}
}

func errorText(err error, field string) string {
	var invalid *store.InvalidError
	if errors.As(err, &invalid) {
		return strings.Join(invalid.Errors.Messages(field), " ")
	}
	if err == nil {
		return ""
	}
	return err.Error()
}
