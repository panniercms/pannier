package store_test

import (
	"testing"

	"github.com/panniercms/pannier/internal/store"
)

func TestMediaSortAndUsage(t *testing.T) {
	ctx, s, _ := setupMedia(t)
	upload := func(name string, w, h int) string {
		t.Helper()
		item, err := s.UploadMedia(ctx, editor, file(name, "image/png", "png", pngBytes(t, w, h)), nil)
		if err != nil {
			t.Fatal(err)
		}
		return item["id"].(string)
	}
	big := upload("Big.png", 40, 30)
	small := upload("apple.png", 2, 2)
	pdf, err := s.UploadMedia(ctx, editor, file("cat.pdf", "application/pdf", "pdf", []byte("%PDF-1.7")), nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := pdf["id"].(string)

	order := func(sort string) []string {
		t.Helper()
		page, err := s.ListMedia(ctx, viewer, store.MediaQuery{Sort: sort})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, item := range page.Items {
			out = append(out, item["id"].(string))
		}
		return out
	}
	for sort, want := range map[string][]string{
		"":          {doc, small, big},
		"filename":  {small, big, doc}, // ignoring case
		"-filename": {doc, big, small},
		"pixels":    {doc, small, big}, // no size first
		"-pixels":   {big, small, doc},
		"nonsense":  {doc, small, big},
	} {
		if got := order(sort); !equalIDs(got, want) {
			t.Errorf("sort %q: %v, want %v", sort, got, want)
		}
	}

	for range 2 {
		if _, err := s.Create(ctx, editor, "posts", map[string]any{"title": "x", "cover": small}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Create(ctx, editor, "posts", map[string]any{"title": "Notes", "cover": big, "attachment": doc}); err != nil {
		t.Fatal(err)
	}
	counts, err := s.MediaUseCounts(ctx, viewer, []string{big, small, doc, "not-an-id"})
	if err != nil {
		t.Fatal(err)
	}
	if counts[small] != 2 || counts[big] != 1 || counts[doc] != 1 || len(counts) != 3 {
		t.Errorf("use counts: %v", counts)
	}
	used, err := s.MediaUsedBy(ctx, viewer, doc, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if used.Total != 1 || len(used.Records) != 1 || used.Records[0].Collection != "posts" || used.Records[0].Title != "Notes" {
		t.Errorf("used by: %+v", used)
	}
	used, err = s.MediaUsedBy(ctx, viewer, small, "", 1)
	if err != nil || used.Total != 2 || len(used.Records) != 1 {
		t.Errorf("used by, limited: %+v %v", used, err)
	}
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestMediaUsageInsideItems(t *testing.T) {
	ctx, s, _ := setupWithMedia(t, listCollections(false))
	image := upload(t, ctx, s, "a.png", "image/png", "png")
	createAs(t, ctx, s, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "hero", "heading": "Hi", "image": image},
		map[string]any{"_type": "hero", "heading": "Again", "image": image},
	}})
	counts, err := s.MediaUseCounts(ctx, viewer, []string{image})
	if err != nil {
		t.Fatal(err)
	}
	// Two blocks of one record are one use.
	if counts[image] != 1 {
		t.Errorf("use counts: %v", counts)
	}
	used, err := s.MediaUsedBy(ctx, viewer, image, "", 10)
	if err != nil || used.Total != 1 || len(used.Records) != 1 || used.Records[0].Collection != "pages" {
		t.Errorf("used by: %+v %v", used, err)
	}
}
