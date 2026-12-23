package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
)

// publicPolicy is the default roles plus a Public role that reads these
// collections.
func publicPolicy(subjects ...string) store.Option {
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{}
	for _, s := range subjects {
		public.Permissions[s] = []access.Action{access.Read}
	}
	return store.WithAuthorizer(access.NewPolicy(append(access.DefaultRoles(), public)...))
}

func TestPrivateFieldsInFiltersFieldsAndExpansion(t *testing.T) {
	b := setupBlog(t, publicPolicy("articles", "authors", "tags"))
	guest := access.GuestPrincipal()

	// A guest cannot filter, choose or expand a private field: it fails
	// exactly like a field that does not exist.
	for _, tc := range []struct {
		collection string
		opts       store.ListOptions
		key        string
		message    string
	}{
		{"authors", store.ListOptions{Filters: []store.Filter{f("email", "", "ada@example.com")}}, "filter[email]", "There is no field email in authors."},
		{"authors", store.ListOptions{Filters: []store.Filter{f("nope", "", "x")}}, "filter[nope]", "There is no field nope in authors."},
		{"articles", store.ListOptions{Filters: []store.Filter{f("author.email", "null", "false")}}, "filter[author.email][null]", "There is no field email in authors."},
		{"authors", store.ListOptions{Fields: []string{"email"}}, "fields", "There is no field email in authors."},
		{"articles", store.ListOptions{Expand: []string{"author"}, Fields: []string{"author.email"}}, "fields", "There is no field email in authors."},
		{"authors", store.ListOptions{Sort: "email"}, "sort", "Records cannot be sorted by email."},
	} {
		_, err := b.s.List(b.ctx, guest, tc.collection, tc.opts)
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || !slices.Equal(invalid.Errors.Messages(tc.key), []string{tc.message}) {
			t.Errorf("%+v: got %v, want %q under %s", tc.opts, err, tc.message, tc.key)
		}
	}

	// Expanded records leave private fields out for a guest, and keep them
	// for a principal whose own role reads authors.
	for _, tc := range []struct {
		p         access.Principal
		wantEmail bool
	}{{guest, false}, {viewer, true}, {editor, true}} {
		page, err := b.s.List(b.ctx, tc.p, "articles", store.ListOptions{Sort: "title", Expand: []string{"author"}})
		if err != nil {
			t.Fatal(err)
		}
		author := page.Items[0]["author"].(store.Record)
		if _, has := author["email"]; has != tc.wantEmail || author["name"] != "Ada" {
			t.Errorf("%s: author = %v", tc.p.Name, author)
		}
		one, err := b.s.Get(b.ctx, tc.p, "articles", b.articles["Delta"], store.ReadOptions{Expand: []string{"author"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, has := one["author"].(store.Record)["email"]; has != tc.wantEmail {
			t.Errorf("%s: get author = %v", tc.p.Name, one["author"])
		}
	}
	if got := b.titles(t, f("author.email", "", "ada@example.com")); got != "Alpha,Delta" {
		t.Errorf("an admin filters by a private field: %q", got)
	}

	// A media item expands for a guest without @media.
	page, err := b.s.List(b.ctx, guest, "articles", store.ListOptions{Sort: "title", Expand: []string{"cover", "author.avatar"}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0]["cover"].(store.Record)["url"] == nil {
		t.Fatalf("cover = %v", page.Items[0]["cover"])
	}
}

func TestGuestExpansionNeedsThePublicRole(t *testing.T) {
	b := setupBlog(t, publicPolicy("articles"))
	guest := access.GuestPrincipal()
	var denied *store.DeniedError
	for _, opts := range []store.ListOptions{
		{Expand: []string{"author"}},
		{Filters: []store.Filter{f("tags.name", "", "News")}},
	} {
		_, err := b.s.List(b.ctx, guest, "articles", opts)
		if !errors.As(err, &denied) || !strings.HasPrefix(denied.Decision.Reason, "The Public role may not read ") {
			t.Errorf("%+v: got %v", opts, err)
		}
	}
	if _, err := b.s.List(b.ctx, guest, "articles", store.ListOptions{
		Filters: []store.Filter{f("author", "", b.authors["Ada"])}, Expand: []string{"cover"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMediaSearchTakesWildcardsLiterally(t *testing.T) {
	b := setupBlog(t)
	if _, err := b.s.UploadMedia(b.ctx, admin, file("50% off.png", "image/png", "png", pngBytes(t, 2, 2)), map[string]any{"alt": "under_score"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.UploadMedia(b.ctx, admin, file("été.png", "image/png", "png", pngBytes(t, 2, 2)), map[string]any{"alt": "Ένας σκύλος"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    store.MediaQuery
		want int
	}{
		{store.MediaQuery{Search: "50%"}, 1},
		{store.MediaQuery{Search: "%"}, 1},
		{store.MediaQuery{Search: "under_"}, 1},
		{store.MediaQuery{Search: "_"}, 1},
		{store.MediaQuery{Search: "ADA"}, 1},
		{store.MediaQuery{Search: "x_y"}, 0},
		// Case apart in every script, accents kept (see tests/search_test.go).
		{store.MediaQuery{Search: "ΣΚΎΛΟΣ"}, 1},
		{store.MediaQuery{Search: "σκύλος"}, 1},
		{store.MediaQuery{Search: "ÉTÉ"}, 1},
		{store.MediaQuery{Search: "ete"}, 0},
		{store.MediaQuery{Type: "image/"}, 3},
		{store.MediaQuery{Type: "image/_"}, 0},
		{store.MediaQuery{Type: "video/"}, 0},
	} {
		page, err := b.s.ListMedia(b.ctx, admin, tc.q)
		if err != nil || page.Total != tc.want {
			t.Errorf("%+v: %d items, %v; want %d", tc.q, page.Total, err, tc.want)
		}
	}
}
