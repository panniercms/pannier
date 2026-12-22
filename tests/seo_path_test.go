package tests

import (
	"context"
	"encoding/xml"
	"strings"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// SEO.Image as a path (ADR 0055, section 5): a room's share image is its
// photograph's image, photo.image, read in one more query per list.

// photoRooms is Fernhallow's rooms, each with a photograph of its own in
// a collection with drafts, whose image is localized.
func photoRooms(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "de", Label: "Deutsch"}}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "photos", Singular: "Photo", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Media("image", schema.Accept("image/*"), schema.Localized),
		}},
		&schema.Collection{Name: "rooms", Singular: "Room", SEO: &schema.SEO{Image: "photo.image"}, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.Relation("photo", "photos"),
		}},
	)
	cfg.Site = pannier.Site{URL: "https://example.com", Index: new(true),
		Routes: map[string]pannier.Route{"rooms": {Path: "/rooms/{slug}"}}}
}

func TestSEOImagePathIsChecked(t *testing.T) {
	for _, c := range []struct {
		image  string
		fields []*schema.Field
		want   string
	}{
		{"photos.image", []*schema.Field{schema.Relations("photos", "photos")}, "a relations field"},
		{"photo.owner.image", []*schema.Field{schema.Relation("photo", "photos")}, "more than one relation"},
		{"photo.title", []*schema.Field{schema.Relation("photo", "photos")}, "it takes a media field"},
		{"photo.nope", []*schema.Field{schema.Relation("photo", "photos")}, `has no field "nope"`},
		{"photo.secret", []*schema.Field{schema.Relation("photo", "photos")}, "a private field"},
		{"photo.image", []*schema.Field{schema.Relation("photo", "photos", schema.Private)}, "a private field"},
		{"title.image", nil, "it takes a relation field"},
	} {
		fields := append([]*schema.Field{schema.Text("title")}, c.fields...)
		_, err := pannier.New(pannier.Config{Collections: []*schema.Collection{
			{Name: "photos", Fields: []*schema.Field{
				schema.Text("title"), schema.Media("image"), schema.Media("secret", schema.Private),
				schema.Relation("owner", "photos"),
			}},
			{Name: "rooms", SEO: &schema.SEO{Image: c.image}, Fields: fields},
		}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.image, err, c.want)
		}
	}
	if _, err := pannier.New(pannier.Config{Collections: []*schema.Collection{
		{Name: "photos", Fields: []*schema.Field{schema.Text("title"), schema.Media("image")}},
		{Name: "rooms", SEO: &schema.SEO{Image: "photo.image"}, Fields: []*schema.Field{schema.Text("title"), schema.Relation("photo", "photos")}},
	}}); err != nil {
		t.Errorf("a path through one relation to a media field: %v", err)
	}
}

// queryCounter counts the queries that name a table, while on, and the
// queries that read the photographs' images.
type queryCounter struct {
	mu     sync.Mutex
	on     bool
	tables map[string]int
}

func (q *queryCounter) listen(_ context.Context, e db.ExecutedQuery) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.on {
		return
	}
	for _, table := range []string{"photos__published", "photos", "rooms", "pannier_media"} {
		if strings.Contains(e.SQL, `"`+table+`"`) {
			q.tables[table]++
			// The photographs' images, which the path reads; the other
			// query on the photographs checks the rooms' relations are
			// published, as every read of a relation does.
			if table == "photos__published" && strings.Contains(e.SQL, `"image"`) {
				q.tables["photo images"]++
			}
			break
		}
	}
}

// count runs fn and returns how many queries named each table.
func (q *queryCounter) count(fn func()) map[string]int {
	q.mu.Lock()
	q.on, q.tables = true, map[string]int{}
	q.mu.Unlock()
	fn()
	q.mu.Lock()
	defer q.mu.Unlock()
	q.on = false
	return q.tables
}

func TestSEOImagePath(t *testing.T) {
	queries := &queryCounter{}
	client, cms := testkit.NewAppWith(t, photoRooms, laravel.Options{QueryListener: queries.listen}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	upload := func(name string) string {
		r, err := sys.Upload(ctx, pngFile(t, name, 40, 20), map[string]any{"alt": name})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	photos, rooms := sys.Collection("photos"), sys.Collection("rooms")
	photo := func(title, image string, publish bool) string {
		values := map[string]any{"title": title}
		if image != "" {
			values["image"] = image
		}
		r, err := photos.Create(ctx, values)
		if err != nil {
			t.Fatal(err)
		}
		id := r["id"].(string)
		if publish {
			if _, err := photos.Publish(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	room := func(title string, values map[string]any) string {
		values["title"] = title
		r, err := rooms.Create(ctx, values)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}

	oak, oakDE, birch, own := upload("oak.png"), upload("eiche.png"), upload("birch.png"), upload("own.png")
	oakPhoto := photo("Oak", oak, true)
	if _, err := photos.Locale("de").Update(ctx, oakPhoto, map[string]any{"image": oakDE}); err != nil {
		t.Fatal(err)
	}
	if _, err := photos.Publish(ctx, oakPhoto); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{
		"oak":     room("Oak", map[string]any{"photo": oakPhoto, "slug": "oak"}),
		"bare":    room("Bare", map[string]any{"photo": photo("No image", "", true)}),
		"draft":   room("Draft", map[string]any{"photo": photo("Unpublished", birch, false)}),
		"none":    room("None", map[string]any{}),
		"written": room("Written", map[string]any{"photo": oakPhoto, "seo_image": own}),
	}
	if _, err := rooms.Locale("de").Update(ctx, ids["oak"], map[string]any{"title": "Eiche", "slug": "oak"}); err != nil {
		t.Fatal(err)
	}
	shareOf := func(locale string) map[string]*seo.Image {
		page, err := rooms.Locale(locale).Limit(100).Fields("id", pannier.SEOKey).List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*seo.Image{}
		for _, r := range page.Items {
			out[r["id"].(string)] = r[pannier.SEOKey].(*seo.Meta).Image
		}
		return out
	}
	en := shareOf("en")
	for name, want := range map[string]string{"oak": oak, "bare": "", "draft": "", "none": "", "written": own} {
		img := en[ids[name]]
		switch {
		case want == "" && img != nil:
			t.Errorf("%s: share image %+v, want none", name, img)
		case want != "" && (img == nil || !strings.Contains(img.URL, want+"/variants/share/")):
			t.Errorf("%s: share image %+v, want %s's share variant", name, img, want)
		}
	}
	// The photograph's alt text comes with it.
	if img := en[ids["oak"]]; img == nil || img.Alt != "oak.png" {
		t.Errorf("oak's alt text = %+v", img)
	}
	// The German page shares the photograph's German image.
	if img := shareOf("de")[ids["oak"]]; img == nil || !strings.Contains(img.URL, oakDE) {
		t.Errorf("de: oak's share image = %+v, want %s", img, oakDE)
	}

	// One read of the photographs per list, however many rooms it holds.
	list := func() map[string]int { return queries.count(func() { shareOf("en") }) }
	five := list()
	for i := range 10 {
		room("Room "+string(rune('a'+i)), map[string]any{"photo": photo("Photo", upload("p.png"), true)})
	}
	fifteen := list()
	if five["photo images"] != 1 || fifteen["photo images"] != 1 || five["pannier_media"] != fifteen["pannier_media"] {
		t.Errorf("queries for 5 rooms %v, for 15 %v; want one read of the photographs' images for each", five, fifteen)
	}
	t.Logf("a list of 15 rooms: %v", fifteen)

	// The sitemap lists the photograph's image, in each locale, with the
	// same number of queries for 5 rooms as for 15.
	var doc urlsetDoc
	sitemap := queries.count(func() {
		if err := xml.Unmarshal([]byte(client.Get("/sitemaps/rooms.xml").AssertOK().Body), &doc); err != nil {
			t.Fatal(err)
		}
	})
	images := map[string][]string{}
	for _, u := range doc.URLs {
		for _, img := range u.Images {
			images[u.Loc] = append(images[u.Loc], img.Loc)
		}
	}
	if got := images["https://example.com/rooms/oak"]; len(got) != 1 || !strings.Contains(got[0], oak+"/variants/share/") {
		t.Errorf("sitemap, oak: %v", got)
	}
	if got := images["https://example.com/de/rooms/oak"]; len(got) != 1 || !strings.Contains(got[0], oakDE) {
		t.Errorf("sitemap, oak in German: %v", got)
	}
	for _, name := range []string{"bare", "draft", "none"} {
		if got := images["https://example.com/rooms/"+name]; len(got) != 0 {
			t.Errorf("sitemap, %s: %v, want none", name, got)
		}
	}
	if sitemap["photo images"] != 1 {
		t.Errorf("the sitemap read the photographs' images in %d queries, want 1 (%v)", sitemap["photo images"], sitemap)
	}
	t.Logf("the sitemap of 15 rooms in two locales: %v", sitemap)

	// The editor's hint says where the suggestion comes from, and the
	// share image check follows the path.
	b := browser(t, client, "ada@example.com", "admin")
	answer := seoAsk(t, b, "rooms", map[string]any{"id": ids["oak"], "values": map[string]any{"title": "Oak", "photo": oakPhoto}})
	fb, _ := answer["fallbacks"].(map[string]any)[schema.SEOImage].(map[string]any)
	if fb["value"] != oak || fb["from"] != "field" || fb["field"] != "Photo → Image" || fb["suggest"] != true {
		t.Errorf("share image fallback = %v", fb)
	}
	answer = seoAsk(t, b, "rooms", map[string]any{"id": ids["bare"], "values": map[string]any{"title": "Bare", "photo": mustPhotoOf(t, ctx, rooms, ids["bare"])}})
	if !hasCheck(answer, seo.CheckShareImage) {
		t.Errorf("a photograph without an image: no share image check in %v", answer["checks"])
	}
	if hasCheck(seoAsk(t, b, "rooms", map[string]any{"id": ids["oak"], "values": map[string]any{"title": "Oak", "photo": oakPhoto}}), seo.CheckShareImage, "no image") {
		t.Error("oak has a share image through its photograph")
	}
}

func mustPhotoOf(t *testing.T, ctx context.Context, rooms *pannier.Query, id string) string {
	t.Helper()
	r, err := rooms.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return r["photo"].(string)
}

// Route.Image still wins over a path.
func TestSEOImagePathRouteImageWins(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		photoRooms(cfg)
		cfg.Site.Routes["rooms"] = pannier.Route{Path: "/rooms/{slug}", Image: func(_ context.Context, in pannier.RouteInput) string {
			id, _ := in.Record["route_image"].(string)
			return id
		}}
		rooms := cfg.Collections[len(cfg.Collections)-1]
		rooms.Fields = append(rooms.Fields, schema.Media("route_image"))
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	up := func(name string) string {
		r, err := sys.Upload(ctx, pngFile(t, name, 40, 20), nil)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	oak, chosen := up("oak.png"), up("chosen.png")
	p, err := sys.Collection("photos").Create(ctx, map[string]any{"title": "Oak", "image": oak})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("photos").Publish(ctx, p["id"].(string)); err != nil {
		t.Fatal(err)
	}
	r, err := sys.Collection("rooms").Create(ctx, map[string]any{"title": "Oak", "photo": p["id"], "route_image": chosen})
	if err != nil {
		t.Fatal(err)
	}
	got, err := sys.Collection("rooms").Get(ctx, r["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if img := got[pannier.SEOKey].(*seo.Meta).Image; img == nil || !strings.Contains(img.URL, chosen) {
		t.Errorf("share image = %+v, want the route's %s", img, chosen)
	}
}
