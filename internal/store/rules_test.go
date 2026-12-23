package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover what rules do to writes (ADR 0041, phase 2).

func talks(rules bool, drafts bool) []*schema.Collection {
	videoURL := schema.URL("video_url", schema.Required)
	if rules {
		videoURL = schema.URL("video_url", schema.Required, schema.When(schema.Eq("type", "video")))
	}
	return []*schema.Collection{{Name: "talks", Singular: "Talk", Drafts: drafts, Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Select("type", []string{"article", "video"}, schema.Required),
		videoURL,
		schema.Decimal("price", 2),
		schema.Text("offer_code", schema.RequiredWhen(schema.Gt("price", "0"))),
	}}}
}

func invalidOn(t *testing.T, err error, field string) string {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || invalid.StatusCode() != 422 {
		t.Fatalf("err = %v, want a 422", err)
	}
	msgs := invalid.Problems.Messages(field)
	if len(msgs) == 0 {
		t.Fatalf("no error on %s: %v", field, invalid.Problems)
	}
	return msgs[0]
}

func TestRulesClearAHiddenFieldOnSave(t *testing.T) {
	var seen []any
	ctx, s := setupWith(t, talks(true, false), []store.Option{store.WithHooks("talks", store.Hooks{
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			v, ok := e.Values["video_url"]
			if ok {
				seen = append(seen, v)
			}
			return nil
		},
	})})
	talk := mustCreate(t, ctx, s, "talks", map[string]any{"title": "Go", "type": "video", "video_url": "https://example.com/v"})
	id := talk["id"].(string)
	seen = nil

	// A PATCH that changes the type clears the field it hides.
	updated, err := s.Update(ctx, editor, "talks", id, map[string]any{"type": "article"})
	if err != nil {
		t.Fatal(err)
	}
	if updated["video_url"] != nil {
		t.Fatalf("video_url = %v, want cleared", updated["video_url"])
	}
	if len(seen) != 1 || seen[0] != nil {
		t.Fatalf("BeforeWrite saw %v, want the cleared value", seen)
	}
	history, err := s.History(ctx, editor, "talks", id)
	if err != nil {
		t.Fatal(err)
	}
	last := history[0] // Newest first.
	if !slices.Equal(last.Changed, []string{"type", "video_url"}) {
		t.Fatalf("changed = %v", last.Changed)
	}
	// The version before keeps the value.
	old, err := s.GetVersion(ctx, editor, "talks", id, 1)
	if err != nil || old["video_url"] != "https://example.com/v" {
		t.Fatalf("version 1 = %v, %v", old, err)
	}
}

func TestRulesRefuseInputToAHiddenField(t *testing.T) {
	ctx, s := setup(t, talks(true, false)...)
	_, err := s.Create(ctx, editor, "talks", map[string]any{"title": "Go", "type": "article", "video_url": "https://example.com/v"})
	if got := invalidOn(t, err, "video_url"); !strings.Contains(got, "only used when type is video") {
		t.Fatalf("message = %q", got)
	}
	// Null is fine, and a hidden required field passes.
	if _, err := s.Create(ctx, editor, "talks", map[string]any{"title": "Go", "type": "article", "video_url": nil}); err != nil {
		t.Fatal(err)
	}
	// Required when.
	_, err = s.Create(ctx, editor, "talks", map[string]any{"title": "Go", "type": "article", "price": "12"})
	invalidOn(t, err, "offer_code")
	if _, err := s.Create(ctx, editor, "talks", map[string]any{"title": "Go", "type": "article", "price": "12", "offer_code": "GO"}); err != nil {
		t.Fatal(err)
	}
}

func TestRulesAddedLaterLeaveValuesUntilSavedAndPublishClearsThem(t *testing.T) {
	ctx, before := setup(t, talks(false, true)...)
	talk := mustCreate(t, ctx, before, "talks", map[string]any{"title": "Go", "type": "article", "video_url": "https://example.com/v"})
	id := talk["id"].(string)

	reg, err := schema.NewRegistry(talks(true, true)...)
	if err != nil {
		t.Fatal(err)
	}
	s := store.New(reg)
	counts, err := s.HiddenValueCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].Collection != "talks" || counts[0].Records != 1 {
		t.Fatalf("counts = %+v", counts)
	}

	// Saving another field sends nothing to video_url, and clears it.
	if _, err := s.Update(ctx, editor, "talks", id, map[string]any{"title": "Go!"}); err != nil {
		t.Fatal(err)
	}
	// Publishing copies the working copy without it.
	published, err := s.Publish(ctx, admin, "talks", id, store.PublishOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if published["video_url"] != nil {
		t.Fatalf("published video_url = %v", published["video_url"])
	}
	if counts, _ := s.HiddenValueCounts(ctx); len(counts) != 0 {
		t.Fatalf("counts after saving = %+v", counts)
	}
}

func TestRulesRestoreAnOldVersion(t *testing.T) {
	ctx, s := setup(t, talks(true, false)...)
	talk := mustCreate(t, ctx, s, "talks", map[string]any{"title": "Go", "type": "video", "video_url": "https://example.com/v"})
	id := talk["id"].(string)
	if _, err := s.Update(ctx, editor, "talks", id, map[string]any{"type": "article"}); err != nil {
		t.Fatal(err)
	}
	restored, err := s.Restore(ctx, editor, "talks", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if restored["video_url"] != "https://example.com/v" || restored["type"] != "video" {
		t.Fatalf("restored = %v", restored)
	}
}

func TestRulesPerLocale(t *testing.T) {
	cs := []*schema.Collection{{Name: "talks", Singular: "Talk", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Select("format", []string{"article", "video"}, schema.Localized),
		// Shared: shown in the locales whose format is video.
		schema.URL("video_url", schema.When(schema.Eq("format", "video"))),
		// Localized: shown in a locale whose format is video.
		schema.Text("caption", schema.Localized, schema.When(schema.Eq("format", "video"))),
	}}}
	ctx, s := setupLocales(t, cs)
	talk := mustCreate(t, ctx, s, "talks", map[string]any{"title": "Go", "format": "article"})
	id := talk["id"].(string)

	// In English the talk is an article: the caption is refused there.
	_, err := s.UpdateIn(ctx, editor, "talks", id, "en", map[string]any{"caption": "Watch"})
	invalidOn(t, err, "caption")

	// In Spanish it is a video: its caption is accepted there, and the shared
	// URL, hidden in English, is shown in Spanish, so it is kept.
	mustUpdateIn(t, ctx, s, "talks", id, "es", map[string]any{"format": "video", "caption": "Mire"})
	r := mustUpdateIn(t, ctx, s, "talks", id, "en", map[string]any{"video_url": "https://example.com/v"})
	if r["video_url"] != "https://example.com/v" {
		t.Fatalf("video_url = %v", r["video_url"])
	}
	es := readIn(t, ctx, s, "talks", id, store.ReadOptions{Locale: "es"})
	if es["caption"] != "Mire" || es["video_url"] != "https://example.com/v" {
		t.Fatalf("es = %v", es)
	}

	// Once Spanish is an article too, the URL is hidden everywhere and
	// cleared, and so is the Spanish caption.
	mustUpdateIn(t, ctx, s, "talks", id, "es", map[string]any{"format": "article"})
	es = readIn(t, ctx, s, "talks", id, store.ReadOptions{Locale: "es"})
	if es["video_url"] != nil || es["caption"] != nil {
		t.Fatalf("es after = %v", es)
	}
	history, _ := s.History(ctx, editor, "talks", id)
	if last := history[0]; !slices.Contains(last.Changed, "video_url") || last.Op != version.Updated {
		t.Fatalf("last version changed %v", last.Changed)
	}
}
