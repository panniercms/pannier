package api

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/store"
)

func TestParseFilters(t *testing.T) {
	q, err := url.ParseQuery("filter[status]=published&filter[published_at][gte]=2026-01-01T00:00:00Z" +
		"&filter[tags.name]=News&filter[author][in]=a&filter[author][in]=b,c&filter[title][contains]=" +
		"&limit=10&sort=-title&expand=author")
	if err != nil {
		t.Fatal(err)
	}
	filters, errs := ParseFilters(q)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := []store.Filter{
		{Path: "author", Op: "in", Values: []string{"a", "b,c"}},
		{Path: "published_at", Op: "gte", Values: []string{"2026-01-01T00:00:00Z"}},
		{Path: "status", Values: []string{"published"}},
		{Path: "tags.name", Values: []string{"News"}},
		{Path: "title", Op: "contains", Values: []string{""}},
	}
	if !reflect.DeepEqual(filters, want) {
		t.Fatalf("got %+v\nwant %+v", filters, want)
	}
}

func TestParseFiltersRefusesOtherShapes(t *testing.T) {
	for _, key := range []string{
		"filter",
		"filter[]",
		"filters[title]",
		"filter[Title]",
		"filter[1title]",
		"filter[title-x]",
		"filter[title][$eq]",
		"filter[title][EQ]",
		"filter[title][eq][x]",
		"filter[title][]",
		"filter[a.b.c]",
		"filter[a.]",
		"filter[.a]",
		"filter[title]x",
		"filter[title] ",
		"filter[title][e q]",
		"filter[author.name;drop table]",
	} {
		t.Run(key, func(t *testing.T) {
			filters, errs := ParseFilters(url.Values{key: {"x"}})
			if len(filters) != 0 || len(errs.Messages(key)) != 1 {
				t.Fatalf("filters %+v, errors %+v", filters, errs)
			}
			if !strings.HasPrefix(errs.Messages(key)[0], "Write a filter as filter[field]=value") {
				t.Fatalf("message %q", errs.Messages(key)[0])
			}
		})
	}
}

func TestParseListOptions(t *testing.T) {
	q, _ := url.ParseQuery("limit=10&offset=20&sort=-title&search=hi&filter[status]=draft" +
		"&expand=author,%20tags&expand=cover&fields=title,author.name")
	opts, errs := ParseListOptions(q)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := store.ListOptions{
		Limit: 10, Offset: 20, Sort: "-title", Search: "hi",
		Filters: []store.Filter{{Path: "status", Values: []string{"draft"}}},
		Expand:  []string{"author", "tags", "cover"},
		Fields:  []string{"title", "author.name"},
	}
	if !reflect.DeepEqual(opts, want) {
		t.Fatalf("got %+v\nwant %+v", opts, want)
	}

	for _, raw := range []string{"expand=author,,tags", "expand=author,", "fields=,title"} {
		q, _ := url.ParseQuery(raw)
		key, _, _ := strings.Cut(raw, "=")
		if _, errs := ParseListOptions(q); len(errs.Messages(key)) != 1 {
			t.Errorf("%s: errors %+v", raw, errs)
		}
	}

	// An empty parameter means none.
	q, _ = url.ParseQuery("expand=&fields=")
	if opts, errs := ParseListOptions(q); len(errs) > 0 || opts.Expand != nil || opts.Fields != nil {
		t.Fatalf("%+v %+v", opts, errs)
	}
}
