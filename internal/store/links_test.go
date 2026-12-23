package store_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Links (ADR 0040).

func linkCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Singular: "Author", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title"),
		}},
		{Name: "menus", Singular: "Menu", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Link("cta", schema.Targets("pages", "authors")),
			schema.Link("brochure", schema.LinkKinds(schema.LinkMedia), schema.Accept("application/pdf")),
			schema.Link("website", schema.LinkKinds(schema.LinkURL)),
			schema.Group("items", []*schema.Field{schema.Text("label"), schema.Link("link", schema.Required)}),
		}},
	}
}

// pageURLs is a Computer that gives pages a _url from their slug, as the
// root package's routes do, in the read's locale.
type pageURLs struct{}

func (pageURLs) Keys(c *schema.Collection, _ bool) ([]string, []string) {
	if c.Name == "pages" {
		return []string{"_url"}, []string{"_url"}
	}
	return nil, nil
}

func (pageURLs) Needs(*schema.Collection, string) ([]string, bool) { return []string{"slug"}, false }

func (pageURLs) Compute(_ context.Context, in store.ComputeInput, records []store.Record) error {
	prefix := ""
	if in.Locale != "" && in.Locale != "en" {
		prefix = "/" + in.Locale
	}
	for _, r := range records {
		slug, _ := r["slug"].(string)
		r["_url"] = "https://example.com" + prefix + "/" + slug
	}
	return nil
}

func (pageURLs) SiteURL() string { return "https://example.com/" }

type linkSite struct {
	ctx     context.Context
	s       *store.Store
	queries *atomic.Int64
	// counting makes the listener count queries.
	counting *atomic.Bool
	tables   map[string]int
}

func setupLinks(t *testing.T) *linkSite {
	t.Helper()
	reg, err := schema.NewRegistryWith(localeSettings(), linkCollections()...)
	if err != nil {
		t.Fatal(err)
	}
	ls := &linkSite{queries: &atomic.Int64{}, counting: &atomic.Bool{}, tables: map[string]int{}}
	ctx := testdb.OpenListening(t, func(_ context.Context, q db.ExecutedQuery) {
		if !ls.counting.Load() {
			return
		}
		ls.queries.Add(1)
		for _, table := range []string{"pages__published", "pages", "authors", "pannier_media"} {
			if strings.Contains(q.SQL, `"`+table+`"`) || strings.Contains(q.SQL, "`"+table+"`") {
				ls.tables[table]++
				break
			}
		}
	}, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"pages": {access.Read}, "menus": {access.Read}}
	disk := &memoryDisk{files: map[string][]byte{}}
	ls.ctx = ctx
	ls.s = store.New(reg,
		store.WithAuthorizer(access.NewPolicy(append(access.DefaultRoles(), public)...)),
		store.WithMedia(store.MediaOptions{Disk: disk, DiskName: "memory", MaxSize: 1 << 20}),
		store.WithComputed(pageURLs{}),
	)
	return ls
}

func TestLinkValuesAreValidatedAndStoredAlike(t *testing.T) {
	ls := setupLinks(t)
	ctx, s := ls.ctx, ls.s
	page := mustCreate(t, ctx, s, "pages", map[string]any{"title": "About"})["id"].(string)

	menu := mustCreate(t, ctx, s, "menus", map[string]any{
		"title": "Main",
		// Read-only keys are dropped, false and empty strings too, and
		// the ID's case and the fragment's # are normalised.
		"cta": map[string]any{"type": "record", "collection": "pages", "id": strings.ToUpper(page), "fragment": "#team",
			"label": " ", "new_tab": false, "_url": "https://old.example", "_label": "Old", "_state": "draft"},
		"website": map[string]any{"type": "url", "url": " /search ", "new_tab": true, "label": "Search"},
	})
	want := map[string]any{"type": "record", "collection": "pages", "id": page, "fragment": "team"}
	if got := schema.StoredLink(menu["cta"]); !reflect.DeepEqual(got, want) {
		t.Fatalf("cta = %#v, want %#v", got, want)
	}
	stored, err := db.Table("menus").WhereEq("id", menu["id"]).Pluck[string](ctx, "cta")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"collection":"pages","fragment":"team","id":"` + page + `","type":"record"}`; len(stored) != 1 || stored[0] != want {
		t.Fatalf("stored %s, want %s", stored, want)
	}
	// The same link written again in another form is no change.
	again, err := s.Update(ctx, editor, "menus", menu["id"].(string), map[string]any{
		"cta": map[string]any{"fragment": "team", "id": page, "collection": "pages", "type": "record", "label": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if again["_version"] != menu["_version"] {
		t.Fatalf("an equal link wrote version %v", again["_version"])
	}
	// An empty link is null.
	cleared, err := s.Update(ctx, editor, "menus", menu["id"].(string), map[string]any{"cta": map[string]any{}, "website": map[string]any{"type": "url", "url": ""}})
	if err != nil || cleared["cta"] != nil || cleared["website"] != nil {
		t.Fatalf("cleared: %v %v %v", cleared["cta"], cleared["website"], err)
	}

	pdf := upload(t, ctx, s, "prices.pdf", "application/pdf", "pdf")
	png := upload(t, ctx, s, "photo.png", "image/png", "png")
	for name, tc := range map[string]struct {
		field string
		value any
		want  string
	}{
		"javascript":      {"website", map[string]any{"type": "url", "url": "javascript:alert(1)"}, "must start with https:, http:, mailto:, tel:, / or #"},
		"data":            {"website", map[string]any{"type": "url", "url": "data:text/html,hi"}, "must start with"},
		"no type":         {"cta", map[string]any{"id": page}, "needs a link type"},
		"unknown type":    {"cta", map[string]any{"type": "page"}, "needs a link type"},
		"unknown key":     {"cta", map[string]any{"type": "url", "url": "/", "target": "_blank"}, "cannot have target"},
		"fragment on url": {"cta", map[string]any{"type": "url", "url": "/", "fragment": "x"}, "cannot have fragment"},
		"kind":            {"website", map[string]any{"type": "record", "collection": "pages", "id": page}, "can only link to: url"},
		"collection":      {"cta", map[string]any{"type": "record", "collection": "menus", "id": page}, "only link to records in: pages, authors"},
		"bad id":          {"cta", map[string]any{"type": "record", "collection": "pages", "id": "42"}, "ID of a record or file"},
		"gone":            {"cta", map[string]any{"type": "record", "collection": "authors", "id": page}, "does not exist in authors"},
		"label":           {"cta", map[string]any{"type": "url", "url": "/", "label": strings.Repeat("a", 201)}, "longer than 200 characters"},
		"fragment":        {"cta", map[string]any{"type": "record", "collection": "pages", "id": page, "fragment": "a b"}, "no spaces"},
		"new tab":         {"cta", map[string]any{"type": "url", "url": "/", "new_tab": "yes"}, "true or false"},
		"label only":      {"cta", map[string]any{"type": "url", "label": "Tickets"}, "needs content, an address or a file"},
		"not an object":   {"cta", "https://example.com", "must be a link"},
		"file type":       {"brochure", map[string]any{"type": "media", "id": png}, "takes PDF"},
		"file gone":       {"brochure", map[string]any{"type": "media", "id": page}, "not in the media library"},
	} {
		_, err := s.Create(ctx, editor, "menus", map[string]any{"title": name, tc.field: tc.value})
		if got := invalidAt(t, err)[tc.field]; !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	for _, u := range []string{"https://example.org/a?b=c", "http://example.org", "mailto:ada@example.com", "tel:+302101234567", "/search", "#top"} {
		if _, err := s.Create(ctx, editor, "menus", map[string]any{"title": u, "website": map[string]any{"type": "url", "url": u}}); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := s.Create(ctx, editor, "menus", map[string]any{"title": "PDF", "brochure": map[string]any{"type": "media", "id": pdf}}); err != nil {
		t.Fatal(err)
	}
	// Inside items, errors are keyed by the item's path.
	_, err = s.Create(ctx, editor, "menus", map[string]any{"title": "Items", "items": []any{
		map[string]any{"label": "Home", "link": map[string]any{"type": "url", "url": "/"}},
		map[string]any{"label": "Gone", "link": map[string]any{"type": "record", "collection": "pages", "id": png}},
	}})
	if got := invalidAt(t, err)["items.1.link"]; !strings.Contains(got, "does not exist in pages") {
		t.Fatalf("items.1.link: %q", got)
	}
}

// referenceRows lists the references table's rows of a record as
// "published locale path target".
func referenceRows(t *testing.T, ctx context.Context, id string) []string {
	t.Helper()
	var rows []struct {
		Published bool   `db:"published"`
		Locale    string `db:"locale"`
		Path      string `db:"path"`
		Target    string `db:"target"`
	}
	if err := db.Table(store.ReferencesTable).WhereEq("record_id", id).OrderBy("published").OrderBy("locale").OrderBy("path").GetInto(ctx, &rows); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		copy := "working"
		if r.Published {
			copy = "published"
		}
		out = append(out, strings.Join(strings.Fields(copy+" "+r.Locale+" "+r.Path+" "+r.Target), " "))
	}
	return out
}

func TestLinksAreReferences(t *testing.T) {
	ls := setupLinks(t)
	ctx, s := ls.ctx, ls.s
	about := mustCreate(t, ctx, s, "pages", map[string]any{"title": "About"})["id"].(string)
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	pdf := upload(t, ctx, s, "prices.pdf", "application/pdf", "pdf")
	menu := mustCreate(t, ctx, s, "menus", map[string]any{
		"title":    "Main",
		"cta":      map[string]any{"type": "record", "collection": "pages", "id": about},
		"brochure": map[string]any{"type": "media", "id": pdf},
		"items": []any{
			map[string]any{"label": "Ada", "link": map[string]any{"type": "record", "collection": "authors", "id": ada}},
			map[string]any{"label": "Web", "link": map[string]any{"type": "url", "url": "https://example.org"}},
		},
	})["id"].(string)
	want := []string{"working brochure @media", "working cta pages", "working items.link authors"}
	if got := referenceRows(t, ctx, menu); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
	mustPublish(t, ctx, s, "menus", menu)
	want = append(want, "published brochure @media", "published cta pages", "published items.link authors")
	if got := referenceRows(t, ctx, menu); !reflect.DeepEqual(got, want) {
		t.Fatalf("after publishing: %v, want %v", got, want)
	}

	// Deletes are refused while linked, with the usual reason.
	var conflict *store.ConflictError
	if err := s.Delete(ctx, editor, "pages", about); !errors.As(err, &conflict) || !strings.Contains(err.Error(), "Menus") {
		t.Fatalf("deleting a linked page: %v", err)
	}
	if err := s.Delete(ctx, editor, "authors", ada); !errors.As(err, &conflict) {
		t.Fatalf("deleting a linked author: %v", err)
	}
	if err := s.DeleteMedia(ctx, editor, pdf); !errors.As(err, &conflict) {
		t.Fatalf("deleting a linked file: %v", err)
	}
	// And "used by" lists them.
	used, err := s.UsedBy(ctx, editor, "pages", about, 10)
	if err != nil || used.Total != 1 || used.Records[0].ID != menu || used.Records[0].Title != "Main" {
		t.Fatalf("used by %+v %v", used, err)
	}
	used, err = s.UsedBy(ctx, editor, "authors", ada, 10)
	if err != nil || used.Total != 1 {
		t.Fatalf("author used by %+v %v", used, err)
	}

	// A localized link has rows per locale.
	reg, err := schema.NewRegistryWith(localeSettings(), &schema.Collection{Name: "banners", Fields: []*schema.Field{
		schema.Text("title"), schema.Link("link", schema.Localized),
	}}, &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	ctx2 := testdb.Open(t, version.Migration, version.CauseMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration)
	plan, err := store.PlanMigration(ctx2, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx2, false); err != nil {
		t.Fatal(err)
	}
	s2 := store.New(reg)
	en, _ := s2.Create(ctx2, admin, "pages", map[string]any{"title": "Hello"})
	es, _ := s2.Create(ctx2, admin, "pages", map[string]any{"title": "Hola"})
	banner, err := s2.Create(ctx2, admin, "banners", map[string]any{"title": "B", "link": map[string]any{"type": "record", "collection": "pages", "id": en["id"]}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.UpdateIn(ctx2, admin, "banners", banner["id"].(string), "es", map[string]any{"link": map[string]any{"type": "record", "collection": "pages", "id": es["id"]}}); err != nil {
		t.Fatal(err)
	}
	if got, want := referenceRows(t, ctx2, banner["id"].(string)), []string{"working link pages", "working es link pages"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("localized rows %v, want %v", got, want)
	}
	// Rebuilding gives the same rows.
	if _, err := store.RebuildReferences(ctx2, reg); err != nil {
		t.Fatal(err)
	}
	if got, want := referenceRows(t, ctx2, banner["id"].(string)), []string{"working link pages", "working es link pages"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rebuilt rows %v, want %v", got, want)
	}
}

func TestLinksResolveForTheReader(t *testing.T) {
	ls := setupLinks(t)
	ctx, s := ls.ctx, ls.s
	about := mustCreate(t, ctx, s, "pages", map[string]any{"title": "About us", "slug": "about"})["id"].(string)
	if _, err := s.UpdateIn(ctx, editor, "pages", about, "es", map[string]any{"title": "Acerca de"}); err != nil {
		t.Fatal(err)
	}
	draftPage := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Soon", "slug": "soon"})["id"].(string)
	mustPublish(t, ctx, s, "pages", about)
	pdf := upload(t, ctx, s, "prices.pdf", "application/pdf", "pdf")
	menu := mustCreate(t, ctx, s, "menus", map[string]any{
		"title":    "Main",
		"cta":      map[string]any{"type": "record", "collection": "pages", "id": about, "fragment": "team"},
		"brochure": map[string]any{"type": "media", "id": pdf, "label": "Prices"},
		"website":  map[string]any{"type": "url", "url": "/search"},
		"items": []any{
			map[string]any{"label": "Soon", "link": map[string]any{"type": "record", "collection": "pages", "id": draftPage, "label": "Coming"}},
			map[string]any{"label": "About", "link": map[string]any{"type": "record", "collection": "pages", "id": about}},
		},
	})["id"].(string)
	mustPublish(t, ctx, s, "menus", menu)

	read := func(p access.Principal, opts store.ReadOptions) store.Record {
		t.Helper()
		r, err := s.Get(ctx, p, "menus", menu, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	link := func(r store.Record, path string) map[string]any {
		if name, rest, ok := strings.Cut(path, "."); ok {
			return r[name].([]map[string]any)[map[string]int{"0": 0, "1": 1}[rest]]["link"].(map[string]any)
		}
		return r[path].(map[string]any)
	}
	resolved := func(l map[string]any) [3]any { return [3]any{l["_url"], l["_label"], l["_state"]} }

	guest := read(access.GuestPrincipal(), store.ReadOptions{})
	for path, want := range map[string][3]any{
		"cta":      {"https://example.com/about#team", "About us", nil},
		"brochure": {"https://cdn.test/media/" + pdf + ".pdf", "Prices", nil},
		"website":  {"https://example.com/search", "/search", nil},
		// Unpublished: nothing, and no reason, for a guest.
		"items.0": {nil, nil, nil},
		"items.1": {"https://example.com/about", "About us", nil},
	} {
		if got := resolved(link(guest, path)); got != want {
			t.Errorf("guest %s = %v, want %v", path, got, want)
		}
	}
	if _, ok := link(guest, "items.0")["_state"]; ok {
		t.Error("a guest learned why a link does not resolve")
	}
	// The stored part stays, so editors see which page it was.
	if link(guest, "items.0")["id"] != draftPage {
		t.Error("the stored link was lost")
	}

	// An editor reading what the site shows learns why.
	if got := resolved(link(read(editor, store.ReadOptions{}), "items.0")); got != [3]any{nil, nil, "draft"} {
		t.Errorf("editor, published read: %v", got)
	}
	// In a read of drafts the draft resolves, marked.
	if got := resolved(link(read(editor, store.ReadOptions{Draft: true}), "items.0")); got != [3]any{"https://example.com/soon", "Coming", "draft"} {
		t.Errorf("editor, draft read: %v", got)
	}

	// Labels come from the title in the read's locale, with its fallback.
	es := read(access.GuestPrincipal(), store.ReadOptions{Locale: "es"})
	if got := resolved(link(es, "cta")); got != [3]any{"https://example.com/es/about#team", "Acerca de", nil} {
		t.Errorf("es cta = %v", got)
	}
	de := read(access.GuestPrincipal(), store.ReadOptions{Locale: "de"})
	if got := link(de, "cta")["_label"]; got != "About us" {
		t.Errorf("de (falls back to English) label = %v", got)
	}

	// A record restored with a link to a page that is gone reads as
	// missing for an editor.
	if _, err := db.Table("pages").WhereEq("id", draftPage).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resolved(link(read(editor, store.ReadOptions{Draft: true}), "items.0")); got != [3]any{nil, nil, "missing"} {
		t.Errorf("missing: %v", got)
	}

	// One query per target collection, however many links point there.
	for i := range 5 {
		mustCreate(t, ctx, s, "menus", map[string]any{"title": "Menu " + string(rune('a'+i)), "items": []any{
			map[string]any{"link": map[string]any{"type": "record", "collection": "pages", "id": about}},
			map[string]any{"link": map[string]any{"type": "record", "collection": "pages", "id": about}},
		}})
	}
	ls.counting.Store(true)
	if _, err := s.List(ctx, editor, "menus", store.ListOptions{Draft: true, Limit: 100}); err != nil {
		t.Fatal(err)
	}
	ls.counting.Store(false)
	if n := ls.tables["pages"]; n != 1 {
		t.Errorf("%d queries read pages for links, want 1", n)
	}
}

func TestLinksExpandAndFilter(t *testing.T) {
	ls := setupLinks(t)
	ctx, s := ls.ctx, ls.s
	about := mustCreate(t, ctx, s, "pages", map[string]any{"title": "About", "slug": "about"})["id"].(string)
	soon := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Soon", "slug": "soon"})["id"].(string)
	mustPublish(t, ctx, s, "pages", about)
	pdf := upload(t, ctx, s, "prices.pdf", "application/pdf", "pdf")
	a := mustCreate(t, ctx, s, "menus", map[string]any{"title": "A", "cta": map[string]any{"type": "record", "collection": "pages", "id": about},
		"items": []any{map[string]any{"link": map[string]any{"type": "media", "id": pdf}}}})["id"].(string)
	b := mustCreate(t, ctx, s, "menus", map[string]any{"title": "B", "cta": map[string]any{"type": "record", "collection": "pages", "id": soon}})["id"].(string)
	c := mustCreate(t, ctx, s, "menus", map[string]any{"title": "C"})["id"].(string)
	for _, id := range []string{a, b, c} {
		mustPublish(t, ctx, s, "menus", id)
	}

	r, err := s.Get(ctx, editor, "menus", a, store.ReadOptions{Expand: []string{"cta", "items.link"}, Fields: []string{"cta.slug", "cta._url", "items"}})
	if err != nil {
		t.Fatal(err)
	}
	target := r["cta"].(map[string]any)["_record"].(store.Record)
	if target["slug"] != "about" || target["_url"] != "https://example.com/about" || target["title"] != nil {
		t.Fatalf("expanded cta = %v", target)
	}
	if file := r["items"].([]map[string]any)[0]["link"].(map[string]any)["_record"]; file == nil {
		t.Fatal("the item's file was not expanded")
	}
	// A target that is not published expands to null.
	r, err = s.Get(ctx, editor, "menus", b, store.ReadOptions{Expand: []string{"cta"}})
	if err != nil || r["cta"].(map[string]any)["_record"] != nil {
		t.Fatalf("unpublished target: %v %v", r["cta"], err)
	}
	if _, err := s.Get(ctx, editor, "menus", a, store.ReadOptions{Expand: []string{"cta"}, Fields: []string{"cta.nothing"}}); err == nil {
		t.Fatal("a field no target has was accepted")
	}

	ids := func(filters ...store.Filter) []string {
		t.Helper()
		page, err := s.List(ctx, editor, "menus", store.ListOptions{Filters: filters, Sort: "title"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range page.Items {
			out = append(out, r["title"].(string))
		}
		return out
	}
	if got := ids(store.Filter{Path: "cta", Op: "eq", Values: []string{"pages:" + about}}); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("eq about: %v", got)
	}
	// What the site shows: a link to an unpublished page matches nothing.
	if got := ids(store.Filter{Path: "cta", Op: "eq", Values: []string{"pages:" + soon}}); got != nil {
		t.Errorf("eq soon: %v", got)
	}
	if got := ids(store.Filter{Path: "cta", Op: "null", Values: []string{"true"}}); !reflect.DeepEqual(got, []string{"C"}) {
		t.Errorf("null: %v", got)
	}
	for _, bad := range []store.Filter{
		{Path: "cta", Op: "eq", Values: []string{about}},
		{Path: "cta", Op: "eq", Values: []string{"menus:" + about}},
		{Path: "cta", Op: "contains", Values: []string{"x"}},
	} {
		if _, err := s.List(ctx, editor, "menus", store.ListOptions{Filters: []store.Filter{bad}}); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if _, err := s.List(ctx, editor, "menus", store.ListOptions{Sort: "cta"}); err == nil {
		t.Error("sorting by a link was accepted")
	}
}

func TestPlanConvertsKindsToAndFromLinks(t *testing.T) {
	before := func() []*schema.Collection {
		return []*schema.Collection{
			{Name: "pages", Fields: []*schema.Field{schema.Text("title")}},
			{Name: "notes", Fields: []*schema.Field{
				schema.Text("title"),
				schema.Text("website", schema.Max(2048)),
				schema.Relation("page", "pages"),
				schema.Group("nav", []*schema.Field{schema.Text("label"), schema.URL("url")}),
			}},
		}
	}
	ctx, s := setup(t, before()...)
	page := createAs(t, ctx, s, "pages", map[string]any{"title": "About"})["id"].(string)
	good := createAs(t, ctx, s, "notes", map[string]any{"title": "Good", "website": "https://example.org", "page": page,
		"nav": []any{map[string]any{"label": "Home", "url": "https://example.com/"}}})["id"].(string)
	createAs(t, ctx, s, "notes", map[string]any{"title": "Bad", "website": "ftp://example.org"})

	after := func() []*schema.Collection {
		return []*schema.Collection{
			{Name: "pages", Fields: []*schema.Field{schema.Text("title")}},
			{Name: "notes", Fields: []*schema.Field{
				schema.Text("title"),
				schema.Link("website"),
				schema.Link("page", schema.Targets("pages")),
				schema.Group("nav", []*schema.Field{schema.Text("label"), schema.Link("url")}),
			}},
		}
	}
	p, reg := plan(t, ctx, after()...)
	got := summaries(p)
	for _, want := range []string{
		"[destructive] Change notes.website from text (2048 characters) to link: 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as \"ftp://example.org\"",
		"[risky] Change notes.page from relation to pages to link: all 1 stored value(s) convert",
		"[risky] Change sub-field url in the items of notes.nav from url (2048 characters) to link (rewrites stored items): all 1 stored value(s) convert",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("plan:\n%s\nlacks %s", got, want)
		}
	}
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	forgetStatements(ctx)
	s = store.New(reg)
	r, err := s.Get(ctx, admin, "notes", good)
	if err != nil {
		t.Fatal(err)
	}
	if got := schema.StoredLink(r["website"]); !reflect.DeepEqual(got, map[string]any{"type": "url", "url": "https://example.org"}) {
		t.Errorf("website = %v", got)
	}
	if got := schema.StoredLink(r["page"]); !reflect.DeepEqual(got, map[string]any{"type": "record", "collection": "pages", "id": page}) {
		t.Errorf("page = %v", got)
	}
	if got := schema.StoredLink(r["nav"].([]map[string]any)[0]["url"]); !reflect.DeepEqual(got, map[string]any{"type": "url", "url": "https://example.com/"}) {
		t.Errorf("nav.url = %v", got)
	}
	// The page is now linked: its delete is refused.
	if err := s.Delete(ctx, admin, "pages", page); err == nil {
		t.Fatal("deleting a page a converted link points at was allowed")
	}

	// Back: address links keep their address, others are cleared and
	// counted. Anything else is refused.
	createAs(t, ctx, s, "notes", map[string]any{"title": "Path", "website": map[string]any{"type": "url", "url": "/search"}})
	back := after()
	back[1].Fields[1] = schema.URL("website")
	back[1].Fields[2] = schema.Integer("page")
	p, _ = plan(t, ctx, back...)
	got = summaries(p)
	for _, want := range []string{
		"[destructive] Change notes.website from link to url (2048 characters): 1 of 2 stored value(s) cannot be converted and are cleared",
		"[refused] Cannot change notes.page from link to integer",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("plan:\n%s\nlacks %s", got, want)
		}
	}
}
