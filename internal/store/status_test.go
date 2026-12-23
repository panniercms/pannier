package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/store"
)

// ListOptions.Status, which the admin's table filters with.

func TestListByStatus(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	ids := map[string]string{}
	for _, title := range []string{"Draft", "Published", "Changed", "Older", "Scheduled"} {
		ids[title] = mustCreate(t, ctx, s, "articles", map[string]any{"title": title})["id"].(string)
	}
	mustPublish(t, ctx, s, "articles", ids["Published"])
	mustPublish(t, ctx, s, "articles", ids["Changed"])
	if _, err := s.Update(ctx, editor, "articles", ids["Changed"], map[string]any{"body": "Edited"}); err != nil {
		t.Fatal(err)
	}
	// An earlier version published while a later save waits: changed.
	if _, err := s.Update(ctx, editor, "articles", ids["Older"], map[string]any{"body": "Edited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, editor, "articles", ids["Older"], store.PublishOptions{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSchedule(ctx, editor, "articles", ids["Scheduled"], store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}

	titles := func(statuses ...string) string {
		t.Helper()
		page, err := s.List(ctx, editor, "articles", store.ListOptions{Draft: true, Sort: "title", Status: statuses})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range page.Items {
			out = append(out, r["title"].(string))
		}
		if page.Total != len(out) {
			t.Errorf("total %d for %d records", page.Total, len(out))
		}
		return strings.Join(out, ",")
	}
	for statuses, want := range map[string]string{
		"draft":           "Draft,Scheduled",
		"published":       "Published",
		"changed":         "Changed,Older",
		"scheduled":       "Scheduled",
		"draft,published": "Draft,Published,Scheduled",
	} {
		if got := titles(strings.Split(statuses, ",")...); got != want {
			t.Errorf("%s: %s, want %s", statuses, got, want)
		}
	}

	_, err := s.List(ctx, editor, "articles", store.ListOptions{Draft: true, Status: []string{"live"}})
	assertInvalid(t, err, "status", `There is no status called "live". Use one of: draft, published, changed, scheduled.`)
	_, err = s.List(ctx, editor, "articles", store.ListOptions{Status: []string{"draft"}})
	assertInvalid(t, err, "status", "Only working copies can be filtered by status; read drafts to filter by it.")
	_, err = s.List(ctx, editor, "tags", store.ListOptions{Draft: true, Status: []string{"draft"}})
	assertInvalid(t, err, "status", "Tags have no drafts, so they cannot be filtered by status.")
}
