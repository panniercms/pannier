package tests

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/fixture"
	typed "github.com/panniercms/pannier/internal/fixture/blog"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// Typed records (ADR 0030, phase 3): the fixture's collections, read into
// the types pannier:generate --go wrote for them (internal/fixture/blog).

func newTypedClient(t *testing.T) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	// The fixture's forms collection is what forms.Collection() gives; Pannier
	// takes it only from forms.Collection() itself.
	collections := fixture.Registry().Collections()
	for i, c := range collections {
		if c.Name == forms.Name {
			collections[i] = forms.Collection()
		}
	}
	cms := pannier.MustNew(pannier.Config{
		Collections:  collections,
		ImagePresets: []store.ImagePreset{{Name: "card", Width: 8, Height: 6}},
		Site: pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{
			"articles": {Path: "/articles/{slug}"},
			"docs":     {Path: "/handbook{_path}"},
		}},
	})
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	testkit.OnlySite(t)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{cms},
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver},
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_CIPHER":        "aes-256-gcm",
			"BCRYPT_ROUNDS":     "4",
			"DATABASE_URL":      url,
			"SESSION_DRIVER":    "memory",
			"CACHE_STORE":       "memory",
			"QUEUE_CONNECTION":  "sync",
			"OTEL_SDK_DISABLED": "true",
		}),
		laraveltest.RefreshDatabase,
		laraveltest.FakeDisk("public"),
	)
	plan, err := store.PlanMigration(client.Context(), cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client, cms
}

// typedBlog holds the IDs of the sample content.
type typedBlog struct {
	cover, ada, grace, hidden, article, page, settings string
}

// seedTyped fills every field of an article, a page with each block type
// and its FAQ, and the site settings, with a schedule.
func seedTyped(t *testing.T, ctx context.Context, cms *pannier.Pannier) typedBlog {
	t.Helper()
	sys := cms.System("Typed test")
	must := func(r store.Record, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	var b typedBlog
	// Media.Alt and Media.Caption are strings, "" for none, so a typed read
	// writes what REST does when the item has both.
	b.cover = must(sys.Upload(ctx, pngFile(t, "harbour.png", 40, 30), map[string]any{"alt": "A harbour", "caption": "The harbour at dawn"}))
	b.ada = must(sys.Collection("authors").Create(ctx, map[string]any{"name": "Ada", "email": "ada@example.com", "website": "https://ada.example.com", "_publish": true}))
	b.grace = must(sys.Collection("authors").Create(ctx, map[string]any{"name": "Grace", "email": "grace@example.com", "website": "https://grace.example.com", "_publish": true}))
	b.hidden = must(sys.Collection("authors").Create(ctx, map[string]any{"name": "Not yet", "website": "https://x.example.com"}))
	b.article = must(sys.Collection("articles").Create(ctx, map[string]any{
		"title": "Engines", "body": "Plain text.", "status": "published", "featured": true, "featured_note": "On the home page.", "reading_minutes": 7,
		"rating": "4.7", "embargo_until": "2026-05-01", "published_at": "2026-03-01T09:30:00Z", "accent": "#3b5bdb",
		"metadata": map[string]any{"source": "feed", "n": []any{1, 2.5}},
		"summary": map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Looms."}}},
		}},
		"author": b.ada, "reviewers": []any{b.ada, b.grace}, "cover": b.cover,
		"seo_title": "Engines and looms", "seo_description": "How engines learned to weave.",
		"seo_canonical": "https://elsewhere.example.com/engines", "seo_noindex": true,
	}))
	b.page = must(sys.Collection("pages").Create(ctx, map[string]any{
		"title": "About",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Hello", "image": b.cover},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": b.cover, "caption": "One", "link": "https://example.com/one"}}},
			map[string]any{"_type": "featured", "articles": []any{b.article}, "author": b.ada},
		},
		"faq": []any{map[string]any{"question": "Why?", "answer": "Because."}},
	}))
	b.settings = must(sys.Collection("settings").Create(ctx, map[string]any{
		"site_name": "Gazette", "logo": b.cover, "seo_description": "News.", "seo_social_handle": "@gazette",
		"seo_verification": []any{map[string]any{"name": "google-site-verification", "content": "abc"}}, "_publish": true,
	}))
	later := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	if _, err := sys.Collection("settings").Schedule(ctx, b.settings, store.ScheduleInput{UnpublishAt: &later}); err != nil {
		t.Fatal(err)
	}
	return b
}

// sameAsREST fails unless typed, written as JSON, is what REST sent.
func sameAsREST(t *testing.T, name string, typed any, rest map[string]any) {
	t.Helper()
	if got := asREST(t, typed); !reflect.DeepEqual(got, rest) {
		t.Errorf("%s differs from REST: %s", name, strings.Join(differences("", got, rest), "; "))
	}
}

func TestTypedRecordsRoundTripTheRESTAPI(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	b := seedTyped(t, ctx, cms)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	sys := cms.System("Typed test")

	for _, expand := range []string{"", "author,reviewers,cover"} {
		rest := api.GetJSON("/api/v1/articles/" + b.article + "?expand=" + expand).AssertOK().JSON[map[string]any]()
		q := pannier.Of[typed.Article](sys)
		if expand != "" {
			q = q.Expand(strings.Split(expand, ",")...)
		}
		article, err := q.Get(ctx, b.article)
		if err != nil {
			t.Fatal(err)
		}
		sameAsREST(t, "article?expand="+expand, article, rest)
	}

	pageExpand := "sections.image,sections.images.image,sections.articles,sections.author"
	rest := api.GetJSON("/api/v1/pages/" + b.page + "?expand=" + pageExpand).AssertOK().JSON[map[string]any]()
	page, err := pannier.Of[typed.Page](sys).Expand(strings.Split(pageExpand, ",")...).Get(ctx, b.page)
	if err != nil {
		t.Fatal(err)
	}
	sameAsREST(t, "page", page, rest)

	// A working copy, with what drafts add, and a published copy.
	rest = api.GetJSON("/api/v1/settings/" + b.settings + "?draft=true").AssertOK().JSON[map[string]any]()
	draft, err := pannier.Of[typed.SiteSettings](sys).Draft(true).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sameAsREST(t, "settings working copy", draft, rest)
	if draft.Status != store.StatusPublished || draft.PublishedVersion == nil || draft.FirstPublishedAt == nil || draft.Schedule == nil || draft.Schedule.UnpublishAt == nil {
		t.Errorf("Drafted = %+v, want published with an unpublish planned", draft.Drafted)
	}
	rest = api.GetJSON("/api/v1/settings/" + b.settings).AssertOK().JSON[map[string]any]()
	published, err := pannier.Of[typed.SiteSettings](cms.Site()).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sameAsREST(t, "settings", published, rest)
	if published.SiteName != "Gazette" || published.PublishedAt == nil || published.FirstPublishedAt == nil ||
		!published.FirstPublishedAt.Equal(*draft.FirstPublishedAt) || published.Status != "" {
		t.Errorf("settings = %+v", published)
	}
}

func TestRefIsAnIDOrTheRecord(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	b := seedTyped(t, ctx, cms)
	articles := pannier.Of[typed.Article](cms.Site())

	plain, err := articles.Get(ctx, b.article)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Author.ID != b.ada || plain.Author.Expanded() || plain.Cover.ID != b.cover || plain.Cover.Value != nil {
		t.Errorf("not expanded: author %+v, cover %+v", plain.Author, plain.Cover)
	}
	if got := plain.Reviewers.IDs(); !reflect.DeepEqual(got, []string{b.ada, b.grace}) || plain.Reviewers.Values() != nil {
		t.Errorf("reviewers = %v", got)
	}

	full, err := articles.Expand("author", "reviewers", "cover").Get(ctx, b.article)
	if err != nil {
		t.Fatal(err)
	}
	if full.Author.ID != b.ada || full.Author.Value == nil || full.Author.Value.Name != "Ada" || full.Author.Value.ID != b.ada {
		t.Errorf("expanded author = %+v", full.Author)
	}
	var names []string
	for _, a := range full.Reviewers.Values() {
		names = append(names, a.Name)
	}
	if !reflect.DeepEqual(names, []string{"Ada", "Grace"}) || !reflect.DeepEqual(full.Reviewers.IDs(), []string{b.ada, b.grace}) {
		t.Errorf("expanded reviewers = %v", names)
	}
	cover, ok := pannier.MediaOf(full.Cover)
	if !ok || cover.Alt != "A harbour" || cover.Variant("card").Width != 8 {
		t.Errorf("MediaOf(cover) = %+v, %v", cover, ok)
	}
	if _, ok := pannier.MediaOf(plain.Cover); ok {
		t.Error("MediaOf should report false for a media field that was not expanded")
	}

	// A reverse field (ADR 0041) decodes too: the author's articles, as
	// IDs, and as records with expand.
	ada, err := pannier.Of[typed.Author](cms.Site()).Expand("articles").Get(ctx, b.ada)
	if err != nil {
		t.Fatal(err)
	}
	if ada.Articles == nil || ada.Articles.Total < 1 || !slices.Contains(ada.Articles.Items.IDs(), b.article) ||
		len(ada.Articles.Items.Values()) != len(ada.Articles.Items) || !strings.HasPrefix(ada.Articles.More, "/api/v1/articles?filter[author]="+b.ada) {
		t.Errorf("ada's articles = %+v", ada.Articles)
	}
	listed, err := pannier.Of[typed.Author](cms.Site()).List(ctx)
	if err != nil || len(listed.Items) == 0 || listed.Items[0].Articles != nil {
		t.Errorf("a list computed a reverse field nobody asked for: %v", err)
	}

	// A Ref is a Where value: its ID.
	same, err := articles.Where("author", pannier.Eq, full.Author).First(ctx)
	if err != nil || same.ID != b.article {
		t.Errorf("Where(author, Ref) = %v, %v", same.ID, err)
	}

	// A link to an author that is not published reads as empty.
	if _, err := cms.System("Typed test").Collection("articles").Update(ctx, b.article, map[string]any{"author": b.hidden}); err != nil {
		t.Fatal(err)
	}
	hidden, err := articles.Expand("author").Get(ctx, b.article)
	if err != nil {
		t.Fatal(err)
	}
	if !hidden.Author.IsZero() {
		t.Errorf("author = %+v, want empty", hidden.Author)
	}
	if data, _ := json.Marshal(hidden.Author); string(data) != "null" {
		t.Errorf("an empty Ref writes %s, want null", data)
	}
}

func TestBlocksHaveOnePointerSet(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	b := seedTyped(t, ctx, cms)

	page, err := pannier.Of[typed.Page](cms.Site()).
		Expand("sections.image", "sections.images.image", "sections.articles").
		Get(ctx, b.page)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sections) != 3 {
		t.Fatalf("sections = %+v", page.Sections)
	}
	for i, want := range []string{"hero", "gallery", "featured"} {
		s := page.Sections[i]
		set := 0
		for _, p := range []bool{s.Hero != nil, s.Gallery != nil, s.Featured != nil} {
			if p {
				set++
			}
		}
		if s.Type != want || s.Key == "" || set != 1 {
			t.Errorf("section %d = %+v, want one %s block", i, s, want)
		}
	}
	hero, gallery, featured := page.Sections[0].Hero, page.Sections[1].Gallery, page.Sections[2].Featured
	if hero == nil || hero.Heading != "Hello" || hero.Image.Value == nil || hero.Image.Value.Alt != "A harbour" {
		t.Errorf("hero = %+v", hero)
	}
	if gallery == nil || len(gallery.Images) != 1 || gallery.Images[0].Caption != "One" || gallery.Images[0].Key == "" || gallery.Images[0].Image.Value == nil {
		t.Errorf("gallery = %+v", gallery)
	}
	if featured == nil || len(featured.Articles.Values()) != 1 || featured.Articles.Values()[0].Title != "Engines" || featured.Author.ID != b.ada {
		t.Errorf("featured = %+v", featured)
	}
	if len(page.Faq) != 1 || page.Faq[0].Question != "Why?" || page.Faq[0].Answer == nil {
		t.Errorf("faq = %+v", page.Faq)
	}

	// An item built in Go writes its _type from the block that is set,
	// and a new item has no _key.
	data, err := json.Marshal(typed.PageSectionsItem{Hero: &typed.HeroBlock{Heading: "Hi"}})
	if err != nil || string(data) != `{"_type":"hero","heading":"Hi","image":null,"button":null}` {
		t.Errorf("new item = %s, %v", data, err)
	}
	// A block type that no longer exists keeps its key and type only.
	var old typed.PageSectionsItem
	if err := json.Unmarshal([]byte(`{"_key":"k1","_type":"quote","text":"x"}`), &old); err != nil || old.Key != "k1" || old.Type != "quote" || old.Hero != nil {
		t.Errorf("unknown block = %+v, %v", old, err)
	}

	// Typed writes take values as REST does, generated types among them
	// (an expanded Ref is sent as its ID), and return the typed record.
	created, err := pannier.Of[typed.Page](cms.System("Typed test")).Create(ctx, map[string]any{
		"title": "Contact",
		"sections": []typed.PageSectionsItem{
			{Hero: &typed.HeroBlock{Heading: "Write to us", Image: hero.Image}},
			page.Sections[2],
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || len(created.Sections) != 2 || created.Sections[0].Hero == nil || created.Sections[0].Hero.Heading != "Write to us" ||
		created.Sections[0].Key == "" || created.Sections[0].Hero.Image.ID != b.cover ||
		created.Sections[1].Featured == nil || !reflect.DeepEqual(created.Sections[1].Featured.Articles.IDs(), []string{b.article}) {
		t.Errorf("created = %+v", created)
	}
	updated, err := pannier.Of[typed.Page](cms.System("Typed test")).Update(ctx, created.ID, map[string]any{"title": "Contact us"})
	if err != nil || updated.Title != "Contact us" || updated.Version != created.Version+1 {
		t.Errorf("updated = %+v, %v", updated, err)
	}
}

func TestDecimalsAndDatesAreExact(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	b := seedTyped(t, ctx, cms)
	articles := pannier.Of[typed.Article](cms.Site())

	article, err := articles.Get(ctx, b.article)
	if err != nil {
		t.Fatal(err)
	}
	if article.Rating != "4.7" {
		t.Errorf("rating = %q, want 4.7", article.Rating)
	}
	if r, ok := article.Rating.Rat(); !ok || r.Cmp(big.NewRat(47, 10)) != 0 {
		t.Errorf("rating as a number = %v, %v", r, ok)
	}
	if article.EmbargoUntil == nil || *article.EmbargoUntil != (pannier.Date{Year: 2026, Month: time.May, Day: 1}) {
		t.Errorf("embargo_until = %v", article.EmbargoUntil)
	}
	if article.PublishedAt == nil || !article.PublishedAt.Equal(time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("published_at = %v", article.PublishedAt)
	}
	if article.ReadingMinutes == nil || *article.ReadingMinutes != 7 || article.Featured == nil || !*article.Featured {
		t.Errorf("reading_minutes, featured = %v, %v", article.ReadingMinutes, article.Featured)
	}
	if article.Status != typed.ArticleStatusPublished {
		t.Errorf("status = %q", article.Status)
	}
	var meta map[string]any
	if err := json.Unmarshal(article.Metadata, &meta); err != nil || meta["source"] != "feed" {
		t.Errorf("metadata = %s", article.Metadata)
	}

	// Both are Where values.
	for _, q := range []*pannier.TypedQuery[typed.Article]{
		articles.Where("rating", pannier.Eq, article.Rating),
		articles.Where("embargo_until", pannier.Gte, pannier.Date{Year: 2026, Month: time.April, Day: 30}),
		articles.Where("status", pannier.Eq, typed.ArticleStatusPublished),
	} {
		if found, err := q.First(ctx); err != nil || found.ID != b.article {
			t.Errorf("Where found %q, %v", found.ID, err)
		}
	}

	// A decimal never goes through a float.
	var d pannier.Decimal
	for in, want := range map[string]pannier.Decimal{`"0.10"`: "0.10", `0.1`: "0.1", `12345678901234567890.12`: "12345678901234567890.12", `null`: ""} {
		if err := json.Unmarshal([]byte(in), &d); err != nil || d != want {
			t.Errorf("Unmarshal(%s) = %q, %v; want %q", in, d, err, want)
		}
	}
	if data, _ := json.Marshal(struct{ D pannier.Decimal }{}); string(data) != `{"D":null}` {
		t.Errorf("an empty decimal writes %s", data)
	}
	if _, err := pannier.ParseDate("1 May 2026"); err == nil {
		t.Error("ParseDate accepted a date that is not 2006-01-02")
	}
}

func TestTypedListsAndSingles(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	b := seedTyped(t, ctx, cms)
	authors := pannier.Of[typed.Author](cms.Site())

	page, err := authors.Sort("name").Limit(1).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Name != "Ada" || page.Total != 2 || page.Pages() != 2 || !page.HasMore() {
		t.Errorf("page = %+v", page)
	}
	var names []string
	for a, err := range authors.Sort("name").All(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, a.Name)
	}
	if !reflect.DeepEqual(names, []string{"Ada", "Grace"}) {
		t.Errorf("All = %v", names)
	}
	// The site reader still reads published copies only.
	if _, err := authors.Get(ctx, b.hidden); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(unpublished) = %v, want ErrNotFound", err)
	}
	if _, err := authors.Draft(true).First(ctx); err == nil {
		t.Error("the site reader read a working copy")
	}
	settings, err := pannier.Of[typed.SiteSettings](cms.Site()).Expand("logo").First(ctx)
	if err != nil || settings.SiteName != "Gazette" || settings.Logo.Value == nil {
		t.Errorf("settings = %+v, %v", settings, err)
	}
	// A pointer type names its collection too.
	if a, err := pannier.Of[*typed.Author](cms.Site()).Sort("name").First(ctx); err != nil || a == nil || a.Name != "Ada" {
		t.Errorf("Of[*Author] = %v, %v", a, err)
	}
}

// staleArticle is what a generated type looks like after a field's kind
// changed: title was a number.
type staleArticle struct {
	pannier.Meta
	Title int64 `json:"title"`
}

func (staleArticle) CollectionName() string { return "articles" }

func TestATypeThatNoLongerFitsSaysToGenerateAgain(t *testing.T) {
	client, cms := newTypedClient(t)
	ctx := client.Context()
	seedTyped(t, ctx, cms)
	_, err := pannier.Of[staleArticle](cms.Site()).First(ctx)
	if err == nil || !strings.Contains(err.Error(), "pannier:generate --go") {
		t.Fatalf("err = %v, want one that says to generate the types again", err)
	}
}

func TestGenerateGoAndCheck(t *testing.T) {
	client, cms := newTypedClient(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "content", "types_gen.go")

	client.Command("pannier:generate --go " + path + " --check").AssertFailed().AssertErrorOutputContains("is missing")
	client.Command("pannier:generate --go " + path).AssertSuccessful().AssertErrorOutputContains("Wrote " + path)
	want, err := gogen.Generate(cms.Registry(), gogen.Options{Package: "content", Routed: fixture.Routed})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(want) {
		t.Fatalf("wrote:\n%s", got)
	}
	client.Command("pannier:generate --go " + path + " --check").AssertSuccessful().AssertErrorOutputContains("is up to date")

	// A file changed by hand, or by an older schema, is stale.
	if err := os.WriteFile(path, append(want, []byte("\n// edited\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:generate --go " + path + " --check").AssertFailed().AssertErrorOutputContains("is out of date")

	// The package comes from the directory's other files, or the flag.
	other := filepath.Join(dir, "site", "types_gen.go")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "site", "site.go"), []byte("package pages\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:generate --go " + other).AssertSuccessful()
	client.Command("pannier:generate --go " + filepath.Join(dir, "x", "types_gen.go") + " --go-package things").AssertSuccessful()
	for file, pkg := range map[string]string{other: "pages", filepath.Join(dir, "x", "types_gen.go"): "things"} {
		if got, _ := os.ReadFile(file); !strings.Contains(string(got), "\npackage "+pkg+"\n") {
			t.Errorf("%s is not in package %s", file, pkg)
		}
	}
}
