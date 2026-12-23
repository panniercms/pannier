package store_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// blog is a store with authors, tags and articles of every filterable kind,
// and four articles to filter.
type blog struct {
	ctx      context.Context
	s        *store.Store
	articles map[string]string // title → ID
	authors  map[string]string // name → ID
	tags     map[string]string // name → ID
	media    string            // the ID of Ada's avatar and Alpha's cover
}

func blogCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Singular: "Author", Fields: []*schema.Field{
			schema.Text("name", schema.Required), schema.LongText("bio"), schema.Media("avatar"),
			schema.Email("email", schema.Private),
		}},
		{Name: "tags", Singular: "Tag", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title"),
			schema.RichText("body"),
			schema.Select("status", []string{"draft", "published"}, schema.Default("draft")),
			schema.Boolean("featured"),
			schema.Integer("reading"),
			schema.Decimal("price", 2),
			schema.Date("embargo"),
			schema.DateTime("published_at"),
			schema.JSON("meta"),
			schema.Email("contact"),
			schema.Relation("author", "authors"),
			schema.Relations("tags", "tags"),
			schema.Media("cover"),
		}},
	}
}

func setupBlog(t *testing.T, options ...store.Option) blog {
	t.Helper()
	reg, err := schema.NewRegistry(blogCollections()...)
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
	s := store.New(reg, options...)
	b := blog{ctx: ctx, s: s, articles: map[string]string{}, authors: map[string]string{}, tags: map[string]string{}}

	item, err := s.UploadMedia(ctx, admin, file("ada.png", "image/png", "png", pngBytes(t, 16, 9)), map[string]any{"alt": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	b.media = item["id"].(string)

	create := func(collection string, input map[string]any) string {
		t.Helper()
		r, err := s.Create(ctx, admin, collection, input)
		if err != nil {
			t.Fatalf("create %s %v: %v", collection, input, err)
		}
		return r["id"].(string)
	}
	b.authors["Ada"] = create("authors", map[string]any{"name": "Ada", "avatar": b.media, "email": "ada@example.com"})
	b.authors["Grace"] = create("authors", map[string]any{"name": "Grace"})
	for _, name := range []string{"News", "Tech", "Life"} {
		b.tags[name] = create("tags", map[string]any{"name": name})
	}
	b.articles["Alpha 50% off"] = create("articles", map[string]any{
		"title": "Alpha 50% off", "status": "published", "featured": true, "reading": 5, "price": "19.9",
		"embargo": "2026-01-10", "published_at": "2026-01-01T10:00:00Z", "meta": map[string]any{"a": 1},
		"contact": "ada@example.com", "author": b.authors["Ada"], "tags": []any{b.tags["News"], b.tags["Tech"]},
		"cover": b.media,
		"body":  map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph"}}},
	})
	b.articles["Beta"] = create("articles", map[string]any{
		"title": "Beta", "reading": 12, "price": "5", "embargo": "2026-02-01",
		"published_at": "2026-02-01T00:00:00+02:00", "author": b.authors["Grace"], "tags": []any{b.tags["Tech"]},
	})
	b.articles["Gamma"] = create("articles", map[string]any{
		"title": "Gamma", "status": "published", "price": "1234567890123456.78",
	})
	b.articles["Delta"] = create("articles", map[string]any{
		"title": "Delta", "status": "published", "reading": 7, "price": "-2234567890123456.77",
		"author": b.authors["Ada"], "tags": []any{b.tags["Life"], b.tags["News"]},
	})
	return b
}

// titles lists the titles of the articles the filters keep, in title
// order.
func (b blog) titles(t *testing.T, filters ...store.Filter) string {
	t.Helper()
	page, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{Sort: "title", Filters: filters})
	if err != nil {
		t.Fatalf("%v: %v", filters, err)
	}
	if page.Total != len(page.Items) {
		t.Fatalf("%v: total %d for %d items", filters, page.Total, len(page.Items))
	}
	var out []string
	for _, r := range page.Items {
		out = append(out, strings.Fields(r["title"].(string))[0])
	}
	return strings.Join(out, ",")
}

func f(path, op string, values ...string) store.Filter {
	return store.Filter{Path: path, Op: op, Values: values}
}

func TestFilterOperatorsPerKind(t *testing.T) {
	b := setupBlog(t)
	ada, grace := b.authors["Ada"], b.authors["Grace"]
	news, tech, life := b.tags["News"], b.tags["Tech"], b.tags["Life"]

	for _, tc := range []struct {
		name    string
		filters []store.Filter
		want    string
	}{
		{"no filter", nil, "Alpha,Beta,Delta,Gamma"},
		// Equality, with eq as the default.
		{"select eq", []store.Filter{f("status", "", "published")}, "Alpha,Delta,Gamma"},
		{"select ne", []store.Filter{f("status", "ne", "published")}, "Beta"},
		{"text eq", []store.Filter{f("title", "eq", "Beta")}, "Beta"},
		{"slug in", []store.Filter{f("slug", "in", "beta", "gamma")}, "Beta,Gamma"},
		{"boolean true", []store.Filter{f("featured", "", "true")}, "Alpha"},
		{"boolean false", []store.Filter{f("featured", "", "false")}, "Beta,Delta,Gamma"},
		{"email eq", []store.Filter{f("contact", "", "ada@example.com")}, "Alpha"},
		{"relation eq", []store.Filter{f("author", "", ada)}, "Alpha,Delta"},
		{"relation eq in upper case", []store.Filter{f("author", "", strings.ToUpper(ada))}, "Alpha,Delta"},
		{"relation ne keeps empty", []store.Filter{f("author", "ne", ada)}, "Beta,Gamma"},
		{"relation in", []store.Filter{f("author", "in", ada, grace)}, "Alpha,Beta,Delta"},
		{"media eq", []store.Filter{f("cover", "", b.media)}, "Alpha"},
		{"id in", []store.Filter{f("id", "in", b.articles["Beta"], b.articles["Gamma"])}, "Beta,Gamma"},
		{"id nin", []store.Filter{f("id", "nin", b.articles["Beta"], b.articles["Gamma"])}, "Alpha,Delta"},
		// Integers.
		{"integer in", []store.Filter{f("reading", "in", "5", "7")}, "Alpha,Delta"},
		{"integer nin keeps empty", []store.Filter{f("reading", "nin", "5", "7")}, "Beta,Gamma"},
		{"integer gte", []store.Filter{f("reading", "gte", "7")}, "Beta,Delta"},
		{"integer lt", []store.Filter{f("reading", "lt", "7")}, "Alpha"},
		// Decimals, including ones beyond SQLite's 15 exact digits.
		{"decimal eq normalised", []store.Filter{f("price", "", "19.90")}, "Alpha"},
		{"decimal eq long", []store.Filter{f("price", "", "1234567890123456.78")}, "Gamma"},
		{"decimal gt", []store.Filter{f("price", "gt", "10")}, "Alpha,Gamma"},
		{"decimal lt", []store.Filter{f("price", "lt", "0")}, "Delta"},
		{"decimal lte", []store.Filter{f("price", "lte", "5.00")}, "Beta,Delta"},
		{"decimal gte long", []store.Filter{f("price", "gte", "1000000000000000")}, "Gamma"},
		{"decimal in", []store.Filter{f("price", "in", "5", "19.9")}, "Alpha,Beta"},
		// Dates and date-times.
		{"date eq", []store.Filter{f("embargo", "", "2026-02-01")}, "Beta"},
		{"date gte", []store.Filter{f("embargo", "gte", "2026-02-01")}, "Beta"},
		{"date lt", []store.Filter{f("embargo", "lt", "2026-02-01")}, "Alpha"},
		{"datetime lt", []store.Filter{f("published_at", "lt", "2026-01-31T23:00:00Z")}, "Alpha,Beta"},
		{"datetime gte with offset", []store.Filter{f("published_at", "gte", "2026-01-31T23:00:00+01:00")}, "Beta"},
		{"datetime eq in UTC", []store.Filter{f("published_at", "", "2026-01-31T22:00:00Z")}, "Beta"},
		{"datetime in", []store.Filter{f("published_at", "in", "2026-01-01T11:00:00+01:00")}, "Alpha"},
		{"_created_at gte", []store.Filter{f("_created_at", "gte", time.Now().Add(-time.Hour).Format(time.RFC3339))}, "Alpha,Beta,Delta,Gamma"},
		{"_created_at lt", []store.Filter{f("_created_at", "lt", "2020-01-01T00:00:00Z")}, ""},
		{"_updated_at gt", []store.Filter{f("_updated_at", "gt", "2020-01-01T00:00:00Z")}, "Alpha,Beta,Delta,Gamma"},
		// Text matching, ignoring case, with wildcards taken literally.
		{"contains", []store.Filter{f("title", "contains", "LPH")}, "Alpha"},
		{"contains percent", []store.Filter{f("title", "contains", "50%")}, "Alpha"},
		{"contains underscore", []store.Filter{f("title", "contains", "_")}, ""},
		{"starts", []store.Filter{f("title", "starts", "be")}, "Beta"},
		{"starts percent", []store.Filter{f("title", "starts", "%")}, ""},
		// Empty values.
		{"null true", []store.Filter{f("author", "null", "true")}, "Gamma"},
		{"null false", []store.Filter{f("published_at", "null", "false")}, "Alpha,Beta"},
		{"json null false", []store.Filter{f("meta", "null", "false")}, "Alpha"},
		{"many-to-many null", []store.Filter{f("tags", "null", "true")}, "Gamma"},
		{"many-to-many not null", []store.Filter{f("tags", "null", "false")}, "Alpha,Beta,Delta"},
		// Many-to-many.
		{"any", []store.Filter{f("tags", "any", news)}, "Alpha,Delta"},
		{"eq means any", []store.Filter{f("tags", "", tech)}, "Alpha,Beta"},
		{"any of two", []store.Filter{f("tags", "any", life, tech)}, "Alpha,Beta,Delta"},
		{"all", []store.Filter{f("tags", "all", news, tech)}, "Alpha"},
		{"all other", []store.Filter{f("tags", "all", life, news)}, "Delta"},
		{"none", []store.Filter{f("tags", "none", news)}, "Beta,Gamma"},
		{"ne means none", []store.Filter{f("tags", "ne", tech)}, "Delta,Gamma"},
		// Paths through a relation, many-to-many or media field.
		{"relation path", []store.Filter{f("author.name", "", "Ada")}, "Alpha,Delta"},
		{"relation path starts", []store.Filter{f("author.name", "starts", "gr")}, "Beta"},
		{"relation path to media", []store.Filter{f("author.avatar", "null", "false")}, "Alpha,Delta"},
		{"many-to-many path", []store.Filter{f("tags.name", "", "Life")}, "Delta"},
		{"many-to-many path matches any link", []store.Filter{f("tags.name", "in", "News", "Life")}, "Alpha,Delta"},
		{"many-to-many path to id", []store.Filter{f("tags.id", "", tech)}, "Alpha,Beta"},
		{"media path", []store.Filter{f("cover.mime_type", "", "image/png")}, "Alpha"},
		{"media path range", []store.Filter{f("cover.width", "gte", "16")}, "Alpha"},
		// Conditions are joined with AND.
		{"and", []store.Filter{f("status", "", "published"), f("author.name", "", "Ada"), f("reading", "lt", "6")}, "Alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := b.titles(t, tc.filters...); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFilterMistakesAreKeyedByParameter(t *testing.T) {
	b := setupBlog(t)
	many := make([]store.Filter, store.MaxFilters+1)
	for i := range many {
		many[i] = f("title", "ne", fmt.Sprint(i))
	}
	tooMany := make([]string, store.MaxFilterValues+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprint(i)
	}

	for _, tc := range []struct {
		filters []store.Filter
		key     string
		message string
	}{
		{[]store.Filter{f("body", "", "x")}, "filter[body]", "Records cannot be filtered by body."},
		{[]store.Filter{f("nope", "", "x")}, "filter[nope]", "There is no field nope in articles."},
		{[]store.Filter{f("_version", "", "1")}, "filter[_version]", "Records cannot be filtered by _version."},
		{[]store.Filter{f("_created_by", "", "x")}, "filter[_created_by]", "Records cannot be filtered by _created_by."},
		{[]store.Filter{f("title", "like", "x")}, "filter[title][like]", `There is no filter operator called "like".`},
		{[]store.Filter{f("status", "gt", "draft")}, "filter[status][gt]", "The gt operator cannot be used on status, a select field. Use one of: eq, ne, in, nin, null."},
		{[]store.Filter{f("contact", "contains", "x")}, "filter[contact][contains]", "The contains operator cannot be used on contact"},
		{[]store.Filter{f("meta", "", "{}")}, "filter[meta]", "The eq operator cannot be used on meta"},
		{[]store.Filter{f("tags", "in", "x")}, "filter[tags][in]", "Use one of: eq, ne, null, any, all, none."},
		{[]store.Filter{f("title", "any", "x")}, "filter[title][any]", "The any operator cannot be used on title"},
		{[]store.Filter{f("_created_at", "in", "x")}, "filter[_created_at][in]", "a system field"},
		{[]store.Filter{f("reading", "", "five")}, "filter[reading]", "The reading field must be a whole number."},
		{[]store.Filter{f("price", "gt", "1.234")}, "filter[price][gt]", "The price field may have at most 2 digits after the point."},
		{[]store.Filter{f("published_at", "", "yesterday")}, "filter[published_at]", "must be a date and time with a UTC offset"},
		{[]store.Filter{f("_created_at", "gt", "2026-01-01")}, "filter[_created_at][gt]", "must be a date and time with a UTC offset"},
		{[]store.Filter{f("embargo", "", "1 May")}, "filter[embargo]", "must be a date, such as 2026-03-01."},
		{[]store.Filter{f("status", "", "archived")}, "filter[status]", "The status field must be one of: draft, published."},
		{[]store.Filter{f("author", "", "ada")}, "filter[author]", "The author field must be the ID of a record."},
		{[]store.Filter{f("id", "", "1")}, "filter[id]", "The id must be the ID of a record."},
		{[]store.Filter{f("tags", "any", "news")}, "filter[tags][any]", "The tags filter takes IDs of records in tags."},
		{[]store.Filter{f("status", "", "draft", "published")}, "filter[status]", "The eq operator takes one value. Use in or any for several."},
		{[]store.Filter{f("status", "", "")}, "filter[status]", "This filter needs a value."},
		{[]store.Filter{f("title", "null", "yes")}, "filter[title][null]", "The null operator takes true (empty) or false (set)."},
		{[]store.Filter{f("title.name", "", "x")}, "filter[title.name]", "title is a text field. A filter can only go through a relation, many-to-many or media field."},
		{[]store.Filter{f("author.nope", "", "x")}, "filter[author.nope]", "There is no field nope in authors."},
		{[]store.Filter{f("cover.path", "", "x")}, "filter[cover.path]", "There is no field path in the media library."},
		{[]store.Filter{f("author.avatar.alt", "", "x")}, "filter[author.avatar.alt]", "A filter may go through one relation or media field"},
		{[]store.Filter{f("tags.name", "gt", "x")}, "filter[tags.name][gt]", "The gt operator cannot be used on name"},
		{[]store.Filter{f("title", "in", tooMany...)}, "filter[title][in]", "A filter may take at most 100 values, not 101."},
		{many, "filter", "A request may have at most 20 filters, not 21."},
	} {
		t.Run(tc.key, func(t *testing.T) {
			_, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{Filters: tc.filters})
			var invalid *store.InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("got %v, want an InvalidError", err)
			}
			messages := invalid.Errors.Messages(tc.key)
			if len(messages) != 1 || !strings.Contains(messages[0], tc.message) {
				t.Fatalf("errors = %+v, want %q under %s", invalid.Errors, tc.message, tc.key)
			}
		})
	}

	// Every mistake is reported at once, with a wrong sort.
	_, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{
		Sort: "body", Filters: []store.Filter{f("body", "", "x"), f("reading", "", "x")}, Expand: []string{"title"}, Fields: []string{"nope"},
	})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatal(err)
	}
	var keys []string
	for key := range invalid.Errors.All() {
		keys = append(keys, key)
	}
	if got := strings.Join(keys, " "); got != "filter[body] filter[reading] sort expand fields" {
		t.Fatalf("keys = %s", got)
	}
}

func TestSearchTakesWildcardsLiterally(t *testing.T) {
	b := setupBlog(t)
	for search, want := range map[string]int{"50%": 1, "%": 1, "_": 0, "a": 4} {
		page, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{Search: search})
		if err != nil || page.Total != want {
			t.Errorf("search %q: %d records, %v; want %d", search, page.Total, err, want)
		}
	}
}

func TestExpand(t *testing.T) {
	b := setupBlog(t)
	page, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{
		Sort: "title", Expand: []string{"author", "tags", "cover", "author.avatar"},
	})
	if err != nil {
		t.Fatal(err)
	}
	alpha, gamma := page.Items[0], page.Items[3]

	author, ok := alpha["author"].(store.Record)
	if !ok || author["name"] != "Ada" || author["id"] != b.authors["Ada"] {
		t.Fatalf("author = %#v", alpha["author"])
	}
	avatar, ok := author["avatar"].(store.Record)
	if !ok || avatar["url"] != "https://cdn.test/media/"+b.media+".png" {
		t.Fatalf("avatar = %#v", author["avatar"])
	}
	tags, ok := alpha["tags"].([]store.Record)
	if !ok || len(tags) != 2 || tags[0]["name"] != "News" || tags[1]["name"] != "Tech" {
		t.Fatalf("tags = %#v", alpha["tags"])
	}
	cover, ok := alpha["cover"].(store.Record)
	if !ok {
		t.Fatalf("cover = %#v", alpha["cover"])
	}
	if got := strings.Join(slices.Sorted(maps.Keys(cover)), ","); got != "alt,caption,filename,focal_point,height,id,mime_type,size,url,variants,width" {
		t.Fatalf("cover keys = %s", got)
	}
	if cover["width"] != int64(16) || cover["alt"] != "Ada" || cover["mime_type"] != "image/png" {
		t.Fatalf("cover = %#v", cover)
	}
	if gamma["author"] != nil || gamma["cover"] != nil {
		t.Fatalf("empty relations expand to nil: %#v", gamma)
	}
	if tags, ok := gamma["tags"].([]store.Record); !ok || len(tags) != 0 {
		t.Fatalf("no links expand to an empty list: %#v", gamma["tags"])
	}

	// One record, and an old version of it, expand the same way.
	one, err := b.s.Get(b.ctx, admin, "articles", b.articles["Delta"], store.ReadOptions{Expand: []string{"author", "tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if one["author"].(store.Record)["name"] != "Ada" || one["tags"].([]store.Record)[0]["name"] != "Life" {
		t.Fatalf("get = %#v", one)
	}
	old, err := b.s.GetVersion(b.ctx, admin, "articles", b.articles["Delta"], 1, store.ReadOptions{Expand: []string{"tags"}, Fields: []string{"tags.name"}})
	if err != nil {
		t.Fatal(err)
	}
	if tags := old["tags"].([]store.Record); len(tags) != 2 || tags[1]["name"] != "News" || len(tags[1]) != 2 || len(old) != 2 {
		t.Fatalf("version = %#v", old)
	}
}

func TestExpandMistakes(t *testing.T) {
	b := setupBlog(t)
	paths := make([]string, store.MaxExpand+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("x%d", i)
	}
	for _, tc := range []struct {
		opts    store.ReadOptions
		key     string
		message string
	}{
		{store.ReadOptions{Expand: []string{"author.avatar.url.x"}}, "expand", "author.avatar.url.x goes too deep: expand follows at most 3 fields"},
		{store.ReadOptions{Expand: []string{"author.avatar.url"}}, "expand", "author.avatar.url goes through a media item, which has nothing to expand."},
		{store.ReadOptions{Expand: paths}, "expand", "A request may expand at most 10 paths, not 11."},
		{store.ReadOptions{Expand: []string{"title"}}, "expand", "title is a text field. Only relation, many-to-many, media and link fields can be expanded."},
		{store.ReadOptions{Expand: []string{"nope"}}, "expand", "There is no field nope in articles."},
		{store.ReadOptions{Expand: []string{"cover.alt"}}, "expand", "cover.alt goes through a media item, which has nothing to expand."},
		{store.ReadOptions{Expand: []string{"author.name"}}, "expand", "name is a text field."},
		{store.ReadOptions{Fields: []string{"author.name"}}, "fields", "author.name needs author in expand."},
		{store.ReadOptions{Expand: []string{"author"}, Fields: []string{"author.avatar.url"}}, "fields", "author.avatar.url needs author.avatar in expand."},
		{store.ReadOptions{Fields: []string{"nope"}}, "fields", "There is no field nope in articles."},
		{store.ReadOptions{Expand: []string{"author"}, Fields: []string{"author.nope"}}, "fields", "There is no field nope in authors."},
		{store.ReadOptions{Expand: []string{"cover"}, Fields: []string{"cover.path"}}, "fields", "An expanded media item has no field path."},
	} {
		t.Run(tc.message, func(t *testing.T) {
			_, err := b.s.Get(b.ctx, admin, "articles", b.articles["Beta"], tc.opts)
			var invalid *store.InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("got %v, want an InvalidError", err)
			}
			if messages := invalid.Errors.Messages(tc.key); len(messages) == 0 || !strings.Contains(messages[0], tc.message) {
				t.Fatalf("errors = %+v, want %q under %s", invalid.Errors, tc.message, tc.key)
			}
		})
	}
}

func TestFields(t *testing.T) {
	b := setupBlog(t)
	page, err := b.s.List(b.ctx, admin, "articles", store.ListOptions{
		Sort: "title", Expand: []string{"author", "tags", "cover"},
		Fields: []string{"title", "_created_at", "author.name", "tags", "cover.url"},
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := func(r store.Record) string { return strings.Join(slices.Sorted(maps.Keys(r)), ",") }
	alpha := page.Items[0]
	if got := keys(alpha); got != "_created_at,author,cover,id,tags,title" {
		t.Fatalf("keys = %s", got)
	}
	if got := keys(alpha["author"].(store.Record)); got != "id,name" {
		t.Fatalf("author keys = %s", got)
	}
	if got := keys(alpha["tags"].([]store.Record)[0]); got != "_created_at,_created_by,_owner,_updated_at,_updated_by,_version,id,name" {
		t.Fatalf("a field named without a dot is returned whole: %s", got)
	}
	if got := keys(alpha["cover"].(store.Record)); got != "id,url" {
		t.Fatalf("cover keys = %s", got)
	}

	// An expanded field left out of fields is neither read nor returned.
	one, err := b.s.Get(b.ctx, admin, "articles", b.articles["Beta"], store.ReadOptions{Expand: []string{"author"}, Fields: []string{"slug"}})
	if err != nil || keys(one) != "id,slug" || one["slug"] != "beta" {
		t.Fatalf("get = %#v, %v", one, err)
	}
}

func TestExpandAndFilterNeedReadPermission(t *testing.T) {
	var asked []string
	roles := append(access.DefaultRoles(), access.RoleDef{
		Name: "reader", Label: "Reader", Permissions: map[string][]access.Action{"articles": {access.Read}, "tags": {access.Read}},
	})
	policy := access.NewPolicy(roles...)
	counting := access.AuthorizerFunc(func(ctx context.Context, p access.Principal, action access.Action, subject string) access.Decision {
		asked = append(asked, subject)
		return policy.Decide(ctx, p, action, subject)
	})
	b := setupBlog(t, store.WithAuthorizer(counting))
	reader := access.Principal{Kind: access.Token, ID: "t9", Name: "Site", Role: "reader"}

	var denied *store.DeniedError
	_, err := b.s.List(b.ctx, reader, "articles", store.ListOptions{Expand: []string{"author"}})
	if !errors.As(err, &denied) || denied.Decision.Reason != "The Reader role may not read authors." {
		t.Fatalf("expand: %v", err)
	}
	_, err = b.s.List(b.ctx, reader, "articles", store.ListOptions{Filters: []store.Filter{f("author.name", "", "Ada")}})
	if !errors.As(err, &denied) || denied.Decision.Reason != "The Reader role may not read authors." {
		t.Fatalf("filter: %v", err)
	}
	_, err = b.s.Get(b.ctx, reader, "articles", b.articles["Beta"], store.ReadOptions{Expand: []string{"author"}})
	if !errors.As(err, &denied) {
		t.Fatalf("get: %v", err)
	}

	// Filtering by the ID needs no read on authors, and a media item needs
	// only that the record holding it is readable.
	if _, err := b.s.List(b.ctx, reader, "articles", store.ListOptions{
		Filters: []store.Filter{f("author", "", b.authors["Ada"]), f("cover.mime_type", "starts", "image/")},
		Expand:  []string{"cover"},
	}); err != nil {
		t.Fatal(err)
	}

	// Each subject is decided once per call, however often it is reached.
	asked = nil
	page, err := b.s.List(b.ctx, reader, "articles", store.ListOptions{
		Filters: []store.Filter{f("tags.name", "", "News"), f("tags.name", "", "Tech")},
		Expand:  []string{"tags"},
	})
	if err != nil || page.Total != 1 {
		t.Fatalf("list: %v %v", page, err)
	}
	if got := strings.Join(asked, ","); got != "articles,tags" {
		t.Fatalf("decisions asked for %s", got)
	}
}
