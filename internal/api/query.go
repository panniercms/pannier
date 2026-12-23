package api

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/validation"

	"github.com/panniercms/pannier/internal/store"
)

// The query string of a list or show request (ADR 0023):
//
//	filter[<path>][<op>]=<value>   filter[<path>]=<value> means eq
//	filter[_locales][any]=de,el    records with values in a locale
//	locale=de  locale=*  fallback=false
//	expand=author,tags,cover
//	fields=title,slug,author.name
//
// This file only reads the syntax. The store checks each path against the
// collections, each operator against the field's kind and each value
// against the field's type, so the admin and other callers get the same
// checks.

// filterKey is the one pattern a filter parameter must match: a field or
// system field (_created_at), or a relation or media field and a field of
// what it points to, then an optional operator. The store decides which
// names exist.
var filterKey = regexp.MustCompile(`^filter\[(_?[a-z][a-z0-9_]*(?:\._?[a-z][a-z0-9_]*)?)\](?:\[([a-z]+)\])?$`)

// ParseFilters reads the filter parameters of a query string, in the order
// of their keys. A parameter that starts with "filter" but does not match
// the pattern is an error keyed by the parameter.
func ParseFilters(q url.Values) ([]store.Filter, validation.Errors) {
	var (
		filters []store.Filter
		errs    validation.Errors
	)
	keys := make([]string, 0, len(q))
	for key := range q {
		if strings.HasPrefix(key, "filter") {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		m := filterKey.FindStringSubmatch(key)
		if m == nil {
			errs.Add(key, "Write a filter as filter[field]=value or filter[field][operator]=value, with a field such as title or author.name.")
			continue
		}
		filters = append(filters, store.Filter{Path: m[1], Op: m[2], Values: q[key]})
	}
	return filters, errs
}

// ParseList reads a comma-separated list parameter such as expand or
// fields. The parameter may also be repeated. Spaces around names are
// ignored; an empty name is an error.
func ParseList(q url.Values, name string) ([]string, validation.Errors) {
	var (
		names []string
		errs  validation.Errors
	)
	for _, value := range q[name] {
		if value == "" {
			continue
		}
		for item := range strings.SplitSeq(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				errs.Add(name, fmt.Sprintf("The %s parameter has an empty name; separate names with single commas, such as author,tags.", name))
				return nil, errs
			}
			names = append(names, item)
		}
	}
	return names, errs
}

// ParseRead reads the expand, fields, draft, locale, fallback and release
// parameters. The store checks the locale against the configured ones, and
// the release.
func ParseRead(q url.Values) (store.ReadOptions, validation.Errors) {
	expand, errs := ParseList(q, "expand")
	fields, more := ParseList(q, "fields")
	errs = append(errs, more...)
	draft, ok := parseBool(q.Get("draft"))
	if !ok {
		errs.Add("draft", "The draft parameter must be true or false.")
	}
	fallback := true
	if q.Has("fallback") {
		fallback, ok = parseBool(q.Get("fallback"))
		if !ok || q.Get("fallback") == "" {
			errs.Add("fallback", "The fallback parameter must be true or false.")
		}
	}
	return store.ReadOptions{Expand: expand, Fields: fields, Draft: draft, Locale: q.Get("locale"), NoFallback: !fallback, Release: q.Get("release")}, errs
}

// parseBool reads a true-or-false query parameter, which may be empty.
func parseBool(v string) (bool, bool) {
	switch v {
	case "true", "1":
		return true, true
	case "", "false", "0":
		return false, true
	}
	return false, false
}

// ParseListOptions reads a list request's query string.
func ParseListOptions(q url.Values) (store.ListOptions, validation.Errors) {
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	filters, errs := ParseFilters(q)
	read, more := ParseRead(q)
	return store.ListOptions{
		Limit: limit, Offset: offset, Sort: q.Get("sort"), Search: q.Get("search"),
		Filters: filters, Expand: read.Expand, Fields: read.Fields, Draft: read.Draft,
		Locale: read.Locale, NoFallback: read.NoFallback, Release: read.Release,
	}, append(errs, more...)
}
