package tests

import (
	"bytes"
	"image"
	pngenc "image/png"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/testkit"
)

// The home page's dashboard (ADR 0022, ADR 0047): aggregates over versions, working
// copies, schedules and the media library, each limited to what the user
// may see.

func TestDashboardCountsActivityPerDay(t *testing.T) {
	client := newDraftsClient(t)
	client.FreezeSecond()
	ctx := client.Context()
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")

	author := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/authors/"+author, map[string]any{"name": "Ada L."}).AssertOK()
	article := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PostJSON("/api/v1/articles/"+article+"/publish", nil).AssertOK()

	// The author's first save happened three days ago, its second forty.
	now := client.Now().UTC()
	backdate := func(id string, number int, at time.Time) {
		t.Helper()
		if _, err := db.Table("pannier_versions").WhereEq("subject_id", id).WhereEq("number", number).
			Update(ctx, db.Values{"created_at": at}); err != nil {
			t.Fatal(err)
		}
	}
	backdate(author, 1, now.AddDate(0, 0, -3))
	backdate(author, 2, now.AddDate(0, 0, -40))

	day := func(back int) string { return now.AddDate(0, 0, -back).Format(time.DateOnly) }
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.activity.data.days", float64(30)).
			Count("widgets.activity.data.activity.series", 30).
			Equals("widgets.activity.data.activity.series.29.day", day(0)).
			Equals("widgets.activity.data.activity.series.29.saves", float64(1)).
			Equals("widgets.activity.data.activity.series.29.publishes", float64(1)).
			Equals("widgets.activity.data.activity.series.26.day", day(3)).
			Equals("widgets.activity.data.activity.series.26.saves", float64(1)).
			Equals("widgets.activity.data.activity.series.0.day", day(29)).
			Equals("widgets.activity.data.activity.saves", float64(2)).
			Equals("widgets.activity.data.activity.publishes", float64(1)).
			Equals("widgets.contributors.data.contributors.0.name", "API token").
			Equals("widgets.contributors.data.contributors.0.saves", float64(2)).Etc()
	})
	ada.Get("/admin/?days=7").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.activity.data.days", float64(7)).Count("widgets.activity.data.activity.series", 7).
			Equals("widgets.activity.data.activity.saves", float64(2)).Etc()
	})
	ada.Get("/admin/?days=90").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("widgets.activity.data.activity.series", 90).
			Equals("widgets.activity.data.activity.series.49.day", day(40)).
			Equals("widgets.activity.data.activity.series.49.saves", float64(1)).
			Equals("widgets.activity.data.activity.saves", float64(3)).Etc()
	})
	// Any other period is the default.
	ada.Get("/admin/?days=5").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.activity.data.days", float64(30)).Etc()
	})

	// Someone who may read authors only counts authors.
	client.Command("pannier:role authors --label Authors --allow authors=read").AssertSuccessful()
	reader := browser(t, client, "rhea@example.com", "authors")
	reader.Get("/admin/?days=90").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.activity.data.activity.saves", float64(2)).
			Equals("widgets.activity.data.activity.publishes", float64(0)).
			Equals("widgets.contributors.data.contributors.0.saves", float64(2)).Etc()
	})
}

func TestDashboardShowsThePublishingPipelineToThoseWhoMayPreview(t *testing.T) {
	client := newDraftsClient(t)
	client.FreezeSecond()
	ctx := client.Context()
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	ada := browser(t, client, "ada@example.com", "admin")
	create := func(title string) string {
		return api.PostJSON("/api/v1/articles", map[string]any{"title": title}).AssertCreated().JSON[map[string]any]()["id"].(string)
	}

	// Two drafts, one of them stale and scheduled; one published and changed
	// since; one published as it is.
	fresh := create("Fresh draft")
	stale := create("Old draft")
	changed := create("Changed")
	api.PostJSON("/api/v1/articles/"+changed+"/publish", nil).AssertOK()
	api.PatchJSON("/api/v1/articles/"+changed, map[string]any{"title": "Changed again"}).AssertOK()
	live := create("Live")
	api.PostJSON("/api/v1/articles/"+live+"/publish", nil).AssertOK()
	if _, err := db.Table("articles").WhereEq("id", stale).
		Update(ctx, db.Values{"updated_at": client.Now().AddDate(0, 0, -31)}); err != nil {
		t.Fatal(err)
	}
	publishAt := client.Now().Add(2 * time.Hour).UTC()
	api.PutJSON("/api/v1/articles/"+stale+"/schedule", map[string]any{"publish_at": publishAt.Format(time.RFC3339)}).AssertOK()
	api.PutJSON("/api/v1/articles/"+live+"/schedule", map[string]any{"unpublish_at": client.Now().Add(time.Hour).UTC().Format(time.RFC3339)}).AssertOK()
	// A schedule that failed.
	api.PutJSON("/api/v1/articles/"+fresh+"/schedule", map[string]any{"publish_at": client.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)}).AssertOK()
	if _, err := db.Table("pannier_schedules").WhereEq("subject_id", fresh).
		Update(ctx, db.Values{"failed_at": client.Now(), "error": "The title is required."}); err != nil {
		t.Fatal(err)
	}

	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("widgets.pipeline.data.pipeline", 1).
			Equals("widgets.pipeline.data.pipeline.0.collection", "articles").
			Equals("widgets.pipeline.data.pipeline.0.drafts", float64(2)).
			Equals("widgets.pipeline.data.pipeline.0.changed", float64(1)).
			Equals("widgets.pipeline.data.pipeline.0.scheduled", float64(2)).
			Equals("widgets.pipeline.data.pipeline.0.stale", float64(1)).
			Count("widgets.coming-up.data.upcoming", 2).
			Equals("widgets.coming-up.data.upcoming.0.title", "Live").
			Equals("widgets.coming-up.data.upcoming.0.action", "unpublish").
			Equals("widgets.coming-up.data.upcoming.0.actor", "API token").
			Equals("widgets.coming-up.data.upcoming.1.title", "Old draft").
			Equals("widgets.coming-up.data.upcoming.1.action", "publish").
			Count("widgets.coming-up.data.failed", 1).
			Equals("widgets.coming-up.data.failed.0.title", "Fresh draft").
			Equals("widgets.coming-up.data.failed.0.error", "The title is required.").Etc()
	})

	// Someone who may read but not preview sees none of it.
	client.Command("pannier:role reader --label Reader --allow *=read").AssertSuccessful()
	reader := browser(t, client, "rhea@example.com", "reader")
	reader.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("widgets.pipeline").
			Missing("widgets.coming-up").
			Equals("widgets.activity.data.activity.saves", float64(0)).Etc()
	})
}

func TestDashboardSumsTheMediaLibrary(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	api.Upload("/api/v1/media", url.Values{"alt": {"A dot"}}, webtest.File{Field: "file", Name: "a.png", Content: png.Bytes()}).AssertCreated()
	api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "b.png", Content: png.Bytes()}).AssertCreated()

	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.media.data.files", float64(2)).
			Equals("widgets.media.data.bytes", float64(2*png.Len())).
			Equals("widgets.media.data.missingAlt", float64(1)).Etc()
	})

	// Without read access to the library, no media figures.
	client.Command("pannier:role writer --label Writer --allow articles=read").AssertSuccessful()
	writer := browser(t, client, "wes@example.com", "writer")
	writer.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("widgets.media").Equals("widgets.attention.data.missingAlt", float64(0)).Etc()
	})
}
