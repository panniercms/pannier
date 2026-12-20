package tests

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// Search engines, phase 4 (ADR 0033): the editor's checks, the fallbacks
// "Use suggestion" copies, the route's generators and the social fields.

// withChecks is a site with posts in three locales, with drafts, social
// fields and a long text summary as the description's fallback, and
// redirects.
func withChecks(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{
		{Code: "en", Label: "English"},
		{Code: "fr", Label: "Français"},
		{Code: "de", Label: "Deutsch"},
	}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "posts", Singular: "Post", Drafts: true, SEO: &schema.SEO{Description: "summary", Image: "cover", Social: true}, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
			schema.LongText("summary", schema.Localized),
			schema.RichText("body", schema.Localized, schema.AllowImages),
			schema.Media("cover", schema.Accept("image/*")),
		}},
		&schema.Collection{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Name: "site_name"}, Fields: []*schema.Field{
			schema.Text("site_name", schema.Localized),
		}},
		redirects.Collection(),
	)
	cfg.Site = pannier.Site{
		URL:     "https://example.com",
		Locales: map[string]string{"de": "https://example.de"},
		Routes:  map[string]pannier.Route{"posts": {Path: "/posts/{slug}"}},
		Index:   new(true),
	}
}

// seoAsk posts the editor's form to the Search engines card's route and
// returns its answer.
func seoAsk(t *testing.T, b *laraveltest.Client, collection string, body map[string]any) map[string]any {
	t.Helper()
	return b.PostJSON("/admin/collections/"+collection+"/seo", body).AssertOK().JSON[map[string]any]()
}

// checkNames returns the names of the checks in an answer, with each
// message in a second list.
func checkNames(answer map[string]any) (names, messages []string) {
	list, _ := answer["checks"].([]any)
	for _, c := range list {
		m := c.(map[string]any)
		names = append(names, m["name"].(string))
		messages = append(messages, m["message"].(string))
	}
	return names, messages
}

// hasCheck reports whether the answer holds the check, with a message
// containing every one of words.
func hasCheck(answer map[string]any, name string, words ...string) bool {
	list, _ := answer["checks"].([]any)
	for _, c := range list {
		m := c.(map[string]any)
		if m["name"] != name {
			continue
		}
		msg := m["message"].(string)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(msg, w) }) {
			return true
		}
	}
	return false
}

func TestSEOChecks(t *testing.T) {
	client, cms := newApp(t, withChecks, nil)
	ctx := client.Context()
	sys := cms.System("test")
	if _, err := sys.Collection("settings").Locale(schema.AllLocales).Create(ctx, map[string]any{
		"site_name": map[string]any{"en": "Gazette"},
	}); err != nil {
		t.Fatal(err)
	}
	posts := sys.Collection("posts")
	big, err := sys.Upload(ctx, pngFile(t, "big.png", 1600, 1000), map[string]any{"alt": "A harbour"})
	if err != nil {
		t.Fatal(err)
	}
	small, err := sys.Upload(ctx, pngFile(t, "small.png", 400, 300), map[string]any{"alt": "A gull"})
	if err != nil {
		t.Fatal(err)
	}
	noAlt, err := sys.Upload(ctx, pngFile(t, "plain.png", 1600, 1000), nil)
	if err != nil {
		t.Fatal(err)
	}
	hello := publishPost(t, ctx, posts, "", map[string]any{
		"title": "Hello", "summary": "A short summary.", "seo_description": "The same words.", "cover": big["id"],
	})
	if _, err := posts.Locale("de").Update(ctx, hello, map[string]any{"title": "Hallo", "slug": "hallo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := posts.Publish(ctx, hello); err != nil {
		t.Fatal(err)
	}
	publishPost(t, ctx, posts, "", map[string]any{"title": "Second", "seo_title": "Written by hand", "summary": "Shared words."})

	b := browser(t, client, "ada@example.com", "admin")
	fresh := func(values map[string]any) map[string]any {
		return seoAsk(t, b, "posts", map[string]any{"values": values})
	}
	in := func(locale string, values map[string]any) map[string]any {
		return seoAsk(t, b, "posts", map[string]any{"locale": locale, "values": values})
	}
	good := map[string]any{"title": "Unique", "summary": "Something else.", "cover": big["id"]}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range good {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}

	// A page with everything gives no checks at all.
	if names, msgs := checkNames(fresh(good)); len(names) != 0 {
		t.Fatalf("a good page has checks %v: %v", names, msgs)
	}

	t.Run("title", func(t *testing.T) {
		if a := fresh(with(map[string]any{"title": ""})); !hasCheck(a, pannier.CheckTitle) {
			t.Errorf("no title: %v", a["checks"])
		}
	})

	t.Run("duplicate titles per locale", func(t *testing.T) {
		if a := fresh(with(map[string]any{"title": "Hello"})); !hasCheck(a, pannier.CheckDuplicateTitle, "Hello") {
			t.Errorf("the same title: %v", a["checks"])
		}
		// A title written to give what the template gives another page.
		if a := fresh(with(map[string]any{"seo_title": "Hello · Gazette"})); !hasCheck(a, pannier.CheckDuplicateTitle, "Hello") {
			t.Errorf("the template's title written by hand: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"seo_title": "Written by hand"})); !hasCheck(a, pannier.CheckDuplicateTitle, "Second") {
			t.Errorf("the same written title: %v", a["checks"])
		}
		// German has Hallo, not Hello; French has no translation of it.
		if a := in("de", with(map[string]any{"title": "Hallo"})); !hasCheck(a, pannier.CheckDuplicateTitle, "Hallo") {
			t.Errorf("the same German title: %v", a["checks"])
		}
		for _, c := range []struct{ locale, title string }{{"de", "Hello"}, {"fr", "Hello"}, {"en", "Hallo"}} {
			if a := in(c.locale, with(map[string]any{"title": c.title})); hasCheck(a, pannier.CheckDuplicateTitle) {
				t.Errorf("%s %q is not a duplicate there: %v", c.locale, c.title, a["checks"])
			}
		}
		// The page itself is not its own duplicate.
		if a := seoAsk(t, b, "posts", map[string]any{"id": hello, "values": map[string]any{}}); hasCheck(a, pannier.CheckDuplicateTitle) {
			t.Errorf("the page against itself: %v", a["checks"])
		}
	})

	t.Run("description", func(t *testing.T) {
		if a := fresh(with(map[string]any{"summary": ""})); !hasCheck(a, pannier.CheckDescription, "Search description") {
			t.Errorf("no description: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"summary": "", "seo_description": "Written."})); hasCheck(a, pannier.CheckDescription) {
			t.Errorf("a written description: %v", a["checks"])
		}
	})

	t.Run("duplicate descriptions", func(t *testing.T) {
		if a := fresh(with(map[string]any{"seo_description": "The same words."})); !hasCheck(a, pannier.CheckDuplicateDescription, "Hello") {
			t.Errorf("the same description: %v", a["checks"])
		}
		// From the summary another page falls back to.
		if a := fresh(with(map[string]any{"summary": "Shared words."})); !hasCheck(a, pannier.CheckDuplicateDescription, "Second") {
			t.Errorf("the same summary: %v", a["checks"])
		}
		if a := in("de", with(map[string]any{"seo_description": "The same words."})); hasCheck(a, pannier.CheckDuplicateDescription) {
			t.Errorf("an English description is not a German duplicate: %v", a["checks"])
		}
	})

	t.Run("share image", func(t *testing.T) {
		for _, c := range []struct {
			cover any
			words []string
		}{
			{nil, []string{"no share image"}},
			{small["id"], []string{"400 by"}},
			{noAlt["id"], []string{"alt text"}},
		} {
			if a := fresh(with(map[string]any{"cover": c.cover})); !hasCheck(a, pannier.CheckShareImage, c.words...) {
				t.Errorf("cover %v: %v", c.cover, a["checks"])
			}
		}
	})

	t.Run("images without alt text; decorative images pass", func(t *testing.T) {
		image := func(id any, alt any) map[string]any {
			attrs := map[string]any{"media": id, "caption": nil}
			if alt != "-" {
				attrs["alt"] = alt
			}
			return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": attrs}}}
		}
		// The admin's way (ADR 0033, note of 2026-12-10): decorative: true,
		// since a request's "" arrives as null. Saving stores alt "".
		decorative := func(id any) map[string]any {
			return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"media": id, "alt": nil, "decorative": true}}}}
		}
		// Saved from code, as the request's empty strings would be null.
		n := 0
		saved := func(body map[string]any) map[string]any {
			n++
			r, err := posts.Create(ctx, with(map[string]any{"title": "Images " + strings.Repeat("i", n), "body": body}))
			if err != nil {
				t.Fatal(err)
			}
			return seoAsk(t, b, "posts", map[string]any{"id": r["id"], "values": map[string]any{}})
		}
		if a := saved(image(noAlt["id"], nil)); !hasCheck(a, pannier.CheckAltText, "Body", "decorative") {
			t.Errorf("an image without alt text: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"cover": noAlt["id"]})); !hasCheck(a, pannier.CheckAltText, "Cover", "media library") {
			t.Errorf("a media field's image without alt text: %v", a["checks"])
		}
		for _, c := range []struct {
			name string
			body map[string]any
		}{
			{"its own alt text", image(noAlt["id"], "Boats")},
			{"marked decorative", image(noAlt["id"], "")},
			{"marked decorative in the admin", decorative(noAlt["id"])},
			{"the library's alt text", image(big["id"], nil)},
		} {
			if a := saved(c.body); hasCheck(a, pannier.CheckAltText) {
				t.Errorf("%s: %v", c.name, a["checks"])
			}
		}

		// Through the admin's requests, which turn "" into null: the
		// unsaved values pass with decorative: true, and a save through the
		// admin stores alt "", so the saved page passes too.
		if a := fresh(with(map[string]any{"body": decorative(noAlt["id"])})); hasCheck(a, pannier.CheckAltText) {
			t.Errorf("unsaved decorative image: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"body": image(noAlt["id"], "")})); !hasCheck(a, pannier.CheckAltText) {
			t.Errorf("an empty alt sent by the admin should arrive as null: %v", a["checks"])
		}
		r, err := posts.Create(ctx, with(map[string]any{"title": "Images by the admin"}))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r["id"].(string)
		b.From("/admin/collections/posts/"+id).WithHeader("X-Inertia", "true").
			PatchJSON("/admin/collections/posts/"+id, map[string]any{"body": decorative(noAlt["id"]), "_version": r["_version"]})
		got, err := posts.Draft(true).Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(got["body"])
		if !strings.Contains(string(body), `"alt":""`) || strings.Contains(string(body), "decorative") {
			t.Errorf("saved through the admin: %s", body)
		}
		if a := seoAsk(t, b, "posts", map[string]any{"id": id, "values": map[string]any{}}); hasCheck(a, pannier.CheckAltText) {
			t.Errorf("saved decorative image: %v", a["checks"])
		}

		// The REST API: "" arrives as null there too, and decorative: true
		// is how a request says it.
		api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
		for _, c := range []struct {
			name string
			body map[string]any
			want string
		}{
			{"an empty alt", image(noAlt["id"], ""), `"alt":null`},
			{"decorative", decorative(noAlt["id"]), `"alt":""`},
		} {
			res := api.PatchJSON("/api/v1/posts/"+id, map[string]any{"body": c.body}).AssertOK()
			got, _ := json.Marshal(res.JSON[map[string]any]()["body"])
			if !strings.Contains(string(got), c.want) || strings.Contains(string(got), "decorative") {
				t.Errorf("API, %s: %s", c.name, got)
			}
		}
	})

	t.Run("hidden", func(t *testing.T) {
		if a := fresh(with(map[string]any{"seo_noindex": true})); !hasCheck(a, pannier.CheckHidden, "Once published", "Hide from search engines") {
			t.Errorf("a draft that will be hidden: %v", a["checks"])
		}
		if a := seoAsk(t, b, "posts", map[string]any{"id": hello, "values": map[string]any{"seo_noindex": true}}); !hasCheck(a, pannier.CheckHidden, "is published") {
			t.Errorf("a published page hidden: %v", a["checks"])
		}
	})

	t.Run("canonical", func(t *testing.T) {
		if a := fresh(with(map[string]any{"seo_canonical": "https://elsewhere.example/a"})); !hasCheck(a, pannier.CheckCanonical, "https://elsewhere.example/a") {
			t.Errorf("canonical elsewhere: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"slug": "unique", "seo_canonical": "https://example.com/posts/unique"})); hasCheck(a, pannier.CheckCanonical) {
			t.Errorf("canonical at itself: %v", a["checks"])
		}
	})

	t.Run("url change", func(t *testing.T) {
		a := seoAsk(t, b, "posts", map[string]any{"id": hello, "values": map[string]any{"slug": "moved"}})
		if !hasCheck(a, pannier.CheckURLChange, "/posts/hello", "/posts/moved", "adds a redirect") {
			t.Errorf("a moved page: %v", a["checks"])
		}
		if a := seoAsk(t, b, "posts", map[string]any{"id": hello, "values": map[string]any{"title": "Hello again"}}); hasCheck(a, pannier.CheckURLChange) {
			t.Errorf("a page that stays: %v", a["checks"])
		}
	})

	t.Run("same url", func(t *testing.T) {
		if a := fresh(with(map[string]any{"slug": "hello"})); !hasCheck(a, pannier.CheckSameURL, "Hello", "/posts/hello") {
			t.Errorf("another page's address: %v", a["checks"])
		}
		if _, err := sys.Collection("redirects").Create(ctx, map[string]any{"from": "/posts/old", "to": "/elsewhere"}); err != nil {
			t.Fatal(err)
		}
		if a := fresh(with(map[string]any{"slug": "old"})); !hasCheck(a, pannier.CheckSameURL, "/posts/old") {
			t.Errorf("a redirect's address: %v", a["checks"])
		}
		if a := fresh(with(map[string]any{"slug": "unique"})); hasCheck(a, pannier.CheckSameURL) {
			t.Errorf("a free address: %v", a["checks"])
		}
	})
}

// publishPost creates a post with values in locale and publishes it.
func publishPost(t *testing.T, ctx context.Context, posts *pannier.Query, locale string, values map[string]any) string {
	t.Helper()
	q := posts
	if locale != "" {
		q = q.Locale(locale)
	}
	r, err := q.Create(ctx, values)
	if err != nil {
		t.Fatal(err)
	}
	id := r["id"].(string)
	if _, err := posts.Publish(ctx, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Site.Checks turns checks off by name, and refuses a name that is not one.
func TestSiteChecksTurnChecksOff(t *testing.T) {
	client, _ := newApp(t, func(cfg *pannier.Config) {
		withChecks(cfg)
		cfg.Site.Checks = map[string]bool{pannier.CheckDescription: false, pannier.CheckShareImage: true}
	}, nil)
	b := browser(t, client, "ada@example.com", "admin")
	a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{"title": "Bare"}})
	if hasCheck(a, pannier.CheckDescription) || !hasCheck(a, pannier.CheckShareImage) {
		t.Fatalf("with description off: %v", a["checks"])
	}

	cfg := pannier.Config{}
	withChecks(&cfg)
	cfg.Site.Checks = map[string]bool{"keyphrase": false}
	if _, err := pannier.New(cfg); err == nil || !strings.Contains(err.Error(), `"keyphrase"`) {
		t.Fatalf("an unknown check: %v", err)
	}
	cfg = pannier.Config{}
	withChecks(&cfg)
	cfg.Site.Routes["settings"] = pannier.Route{Path: "/", Title: func(context.Context, pannier.RouteInput) string { return "" }}
	if _, err := pannier.New(cfg); err == nil || !strings.Contains(err.Error(), "has no SEO") {
		t.Fatalf("a generator without SEO: %v", err)
	}
}

// What an empty field falls back to is what "Use suggestion" copies: from
// the route's generators when it has them, else the title, the summary and
// the cover. A shared link has a title and description of its own.
func TestSEOSuggestionsAndSocialFields(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withChecks(cfg)
		cfg.Site.Routes["posts"] = pannier.Route{
			Path: "/posts/{slug}",
			Description: func(_ context.Context, in pannier.RouteInput) string {
				if s, _ := in.Record["summary"].(string); s != "" {
					return "In short: " + s
				}
				return ""
			},
		}
	}, nil)
	ctx := client.Context()
	sys := cms.System("test")
	if _, err := sys.Collection("settings").Create(ctx, map[string]any{"site_name": "Gazette"}); err != nil {
		t.Fatal(err)
	}
	cover, err := sys.Upload(ctx, pngFile(t, "cover.png", 1600, 1000), map[string]any{"alt": "Boats"})
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, client, "ada@example.com", "admin")
	a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{"title": "Hello", "summary": "Boats at dawn.", "cover": cover["id"]}})
	fallbacks := a["fallbacks"].(map[string]any)
	want := map[string]map[string]any{
		"seo_title":              {"value": "Hello · Gazette", "from": "title", "suggest": true, "field": "Title"},
		"seo_description":        {"value": "In short: Boats at dawn.", "from": "generator", "suggest": true},
		"seo_image":              {"value": cover["id"], "from": "field", "suggest": true, "field": "Cover"},
		"seo_social_title":       {"value": "Hello", "from": "title", "suggest": false, "field": "Title"},
		"seo_social_description": {"value": "In short: Boats at dawn.", "from": "generator", "suggest": false},
	}
	for name, w := range want {
		if got := fallbacks[name]; !reflect.DeepEqual(got, w) {
			t.Errorf("%s: got %v, want %v", name, got, w)
		}
	}
	if media := a["media"].(map[string]any); media[cover["id"].(string)] == nil {
		t.Errorf("the suggested image's item is not in media: %v", media)
	}
	if a["seo"].(map[string]any)["description"] != "In short: Boats at dawn." {
		t.Errorf("the generator's description is not _seo's: %v", a["seo"])
	}

	// The social fields change only the shared link.
	posts := sys.Collection("posts")
	id := publishPost(t, ctx, posts, "", map[string]any{
		"title": "Hello", "summary": "Boats.", "seo_social_title": "Look at this", "seo_social_description": "Boats, again.",
	})
	r, err := sys.Collection("posts").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s := r[pannier.SEOKey].(*pannier.SEO)
	if s.Title != "Hello · Gazette" || s.Description != "In short: Boats." || s.OG.Title != "Look at this" || s.OG.Description != "Boats, again." {
		t.Fatalf("with social fields: %+v", s)
	}
}

// The admin's route and the API resolve _seo with the same code: one
// record, read both ways, gives the same _seo.
func TestTheEditorAndTheAPIAgree(t *testing.T) {
	client, cms := newApp(t, withChecks, nil)
	ctx := client.Context()
	sys := cms.System("test")
	if _, err := sys.Collection("settings").Create(ctx, map[string]any{"site_name": "Gazette"}); err != nil {
		t.Fatal(err)
	}
	cover, err := sys.Upload(ctx, pngFile(t, "cover.png", 1600, 1000), map[string]any{"alt": "Boats"})
	if err != nil {
		t.Fatal(err)
	}
	posts := sys.Collection("posts")
	id := publishPost(t, ctx, posts, "", map[string]any{"title": "Hello", "summary": "Boats at dawn.", "cover": cover["id"], "seo_social_title": "Look"})
	if _, err := posts.Locale("de").Update(ctx, id, map[string]any{"title": "Hallo", "slug": "hallo", "summary": "Boote."}); err != nil {
		t.Fatal(err)
	}
	if _, err := posts.Publish(ctx, id); err != nil {
		t.Fatal(err)
	}
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "admin"))
	b := browser(t, client, "ada@example.com", "admin")
	// In a locale the record has. In one it does not, the editor's
	// preview shows the page as it will be once written in it, so the two
	// differ by design.
	for _, locale := range []string{"en", "de"} {
		fromAPI := api.GetJSON("/api/v1/posts/" + id + "?locale=" + locale).AssertOK().JSON[map[string]any]()
		fromAdmin := seoAsk(t, b, "posts", map[string]any{"id": id, "locale": locale, "values": map[string]any{}})
		if !reflect.DeepEqual(asJSON(t, fromAPI["_seo"]), asJSON(t, fromAdmin["seo"])) || fromAPI["_url"] != fromAdmin["url"] {
			t.Errorf("%s:\n api   %v %v\n admin %v %v", locale, fromAPI["_url"], fromAPI["_seo"], fromAdmin["url"], fromAdmin["seo"])
		}
	}
}

func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Checks and suggestions never show or offer a field the role may not
// see, and offer no suggestion for a field it may not change (ADR 0043).
func TestSEOChecksFollowFieldRules(t *testing.T) {
	client, cms := newApp(t, withChecks, nil)
	ctx := client.Context()
	sys := cms.System("test")
	posts := sys.Collection("posts")
	publishPost(t, ctx, posts, "", map[string]any{"title": "Hello", "summary": "A secret summary.", "seo_description": "Secret words."})
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "writer", Label: "Writer",
		Permissions: map[string][]access.Action{"posts": {access.Read, access.Create, access.Update}},
		Fields: map[string]access.FieldRules{"posts": {
			"summary": access.FieldHidden, "seo_description": access.FieldHidden, "seo_title": access.FieldReadOnly,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	b := browser(t, client, "mary@example.com", "writer")
	a := seoAsk(t, b, "posts", map[string]any{"values": map[string]any{
		"title": "Other", "summary": "A secret summary.", "seo_description": "Secret words.", "seo_title": "Forced",
	}})
	fallbacks := a["fallbacks"].(map[string]any)
	if _, ok := fallbacks["seo_description"]; ok {
		t.Errorf("a hidden field's fallback: %v", fallbacks)
	}
	if f, _ := fallbacks["seo_title"].(map[string]any); f == nil || f["suggest"] != false {
		t.Errorf("a read-only field is offered a suggestion: %v", fallbacks["seo_title"])
	}
	seo := a["seo"].(map[string]any)
	if strings.Contains(roundTripString(t, a), "secret") || strings.Contains(roundTripString(t, a), "Secret") {
		t.Errorf("hidden values reach the answer: %v", a)
	}
	if seo["title"] == "Forced" {
		t.Errorf("a read-only field took the posted value: %v", seo)
	}
	if hasCheck(a, pannier.CheckDescription) || hasCheck(a, pannier.CheckDuplicateDescription) {
		t.Errorf("checks on hidden fields: %v", a["checks"])
	}
}

func roundTripString(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// pannier:doctor lists the site's routes, what they suggest and the checks
// turned off.
func TestDoctorListsRoutes(t *testing.T) {
	client, _ := newApp(t, func(cfg *pannier.Config) {
		withChecks(cfg)
		cfg.Site.Routes["posts"] = pannier.Route{Path: "/posts/{slug}", Title: func(context.Context, pannier.RouteInput) string { return "" }}
		cfg.Site.Checks = map[string]bool{pannier.CheckSameURL: false}
	}, nil)
	client.Command("pannier:doctor").
		AssertOutputContains("route posts").
		AssertOutputContains("/posts/{slug}; suggests the title").
		AssertOutputContains("turned off: same_url")
}
