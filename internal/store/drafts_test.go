package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover drafts and publishing (ADR 0024).

func draftCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Singular: "Author", Drafts: true, Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "tags", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title", schema.Unique),
			schema.LongText("body"),
			schema.Relation("author", "authors"),
			schema.Relations("coauthors", "authors"),
			schema.Relations("tags", "tags"),
		}},
		{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.Relation("article", "articles")}},
		{Name: "settings", Label: "Site settings", Single: true, Drafts: true, Fields: []*schema.Field{schema.Text("site_name", schema.Required)}},
	}
}

// writer may save articles but neither publish nor read drafts.
var writer = access.Principal{Kind: access.User, ID: "u3", Name: "Wren", Role: "writer"}

func setupDrafts(t *testing.T, options ...store.Option) (context.Context, *store.Store) {
	t.Helper()
	roles := append(access.DefaultRoles(), access.RoleDef{Name: "writer", Label: "Writer", Permissions: map[string][]access.Action{
		access.AllCollections: {access.Read, access.Create, access.Update, access.Delete},
	}})
	return setupWith(t, draftCollections(), append([]store.Option{store.WithAuthorizer(access.NewPolicy(roles...))}, options...))
}

func mustCreate(t *testing.T, ctx context.Context, s *store.Store, collection string, input map[string]any) store.Record {
	t.Helper()
	r, err := s.Create(ctx, editor, collection, input)
	if err != nil {
		t.Fatalf("create %s: %v", collection, err)
	}
	return r
}

func mustPublish(t *testing.T, ctx context.Context, s *store.Store, collection, id string) store.Record {
	t.Helper()
	r, err := s.Publish(ctx, editor, collection, id, store.PublishOptions{})
	if err != nil {
		t.Fatalf("publish %s: %v", collection, err)
	}
	return r
}

func draft(t *testing.T, ctx context.Context, s *store.Store, collection, id string) store.Record {
	t.Helper()
	r, err := s.Get(ctx, editor, collection, id, store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatalf("read draft: %v", err)
	}
	return r
}

func assertInvalid(t *testing.T, err error, field, message string) {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want a validation error on %s", err, field)
	}
	if got := invalid.Errors.Messages(field); !slices.Contains(got, message) {
		t.Fatalf("errors on %s = %v, want %q", field, got, message)
	}
}

func TestDraftsSkipRequiredUntilPublished(t *testing.T) {
	ctx, s := setupDrafts(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"body": "Half written"})
	id := a["id"].(string)
	if a[store.StatusKey] != store.StatusDraft || a[store.PublishedVersionKey] != nil || a[store.ScheduleKey] != nil {
		t.Fatalf("a new record is a draft: %v", a)
	}

	if _, err := s.Get(ctx, editor, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a draft is not published: %v", err)
	}
	if page, err := s.List(ctx, editor, "articles", store.ListOptions{}); err != nil || page.Total != 0 {
		t.Fatalf("published list = %+v, %v", page, err)
	}

	_, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{})
	assertInvalid(t, err, "title", "The title field is required.")

	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Hello"}); err != nil {
		t.Fatal(err)
	}
	pub := mustPublish(t, ctx, s, "articles", id)
	if pub["title"] != "Hello" || pub["_version"] != int64(2) || pub[store.PublishedAtKey] == nil {
		t.Fatalf("published copy = %v", pub)
	}
	// Each read returns the published copy now.
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got["title"] != "Hello" || got[store.StatusKey] != nil {
		t.Fatalf("published read = %v, %v", got, err)
	}
	w := draft(t, ctx, s, "articles", id)
	if w[store.StatusKey] != store.StatusPublished || w[store.PublishedVersionKey] != int64(2) || w["_version"] != int64(3) || w[store.PublishedAtKey] == nil {
		t.Fatalf("working copy = %v", w)
	}

	history, _ := s.History(ctx, admin, "articles", id)
	if history[0].Op != version.Published || history[0].Snapshot["title"] != "Hello" || history[0].Snapshot[store.PublishedAtKey] != nil {
		t.Fatalf("history = %+v", history[0])
	}
	if got := strings.Join(history[0].Changed, ","); got != "author,body,coauthors,slug,tags,title" {
		t.Fatalf("a first publish lists every field: %s", got)
	}
}

func TestEditsStayOffTheSiteUntilPublished(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "First"})["id"].(string)
	mustPublish(t, ctx, s, "articles", id)

	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Second", "slug": "second"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, viewer, "articles", id); got["title"] != "First" || got["slug"] != "first" {
		t.Fatalf("the site still shows the published copy: %v", got)
	}
	if w := draft(t, ctx, s, "articles", id); w["title"] != "Second" || w[store.StatusKey] != store.StatusChanged {
		t.Fatalf("working copy = %v", w)
	}
	// Filters and search run on the published table.
	page, _ := s.List(ctx, viewer, "articles", store.ListOptions{Filters: []store.Filter{{Path: "slug", Values: []string{"first"}}}})
	if page.Total != 1 {
		t.Fatalf("filter on the published copy: %+v", page)
	}
	page, _ = s.List(ctx, editor, "articles", store.ListOptions{Search: "Second", Draft: true})
	if page.Total != 1 {
		t.Fatalf("search on working copies: %+v", page)
	}

	pub := mustPublish(t, ctx, s, "articles", id)
	if pub["title"] != "Second" {
		t.Fatalf("republished = %v", pub)
	}
	history, _ := s.History(ctx, admin, "articles", id)
	if strings.Join(history[0].Changed, ",") != "slug,title" {
		t.Fatalf("a publish lists what changed on the site: %v", history[0].Changed)
	}

	// Publishing what is published writes nothing.
	before := len(history)
	mustPublish(t, ctx, s, "articles", id)
	if again, _ := s.History(ctx, admin, "articles", id); len(again) != before {
		t.Fatalf("a second publish wrote a version")
	}
}

func TestPublishingDoesNotMakeAnOpenCopyStale(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Draft"})["id"].(string)
	// An editor opens version 1; someone publishes and unpublishes.
	mustPublish(t, ctx, s, "articles", id)
	if _, err := s.Unpublish(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Mine", "_version": 1})
	if err != nil {
		t.Fatalf("publish versions must not make the copy stale: %v", err)
	}
	if saved["_version"] != int64(4) {
		t.Fatalf("version = %v", saved["_version"])
	}
	// A newer save does.
	var conflict *store.ConflictError
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Theirs", "_version": 3}); !errors.As(err, &conflict) {
		t.Fatalf("a newer save makes it stale: %v", err)
	}
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Too new", "_version": 99}); !errors.As(err, &conflict) {
		t.Fatalf("a version that does not exist yet is stale too: %v", err)
	}

	// Publish checks _version the same way.
	if _, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{Expect: 3}); !errors.As(err, &conflict) {
		t.Fatalf("publishing an older version than the latest save: %v", err)
	}
	if _, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{Expect: 4}); err != nil {
		t.Fatal(err)
	}
}

func TestPublishAnOlderVersion(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "One"})["id"].(string)
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Two", "slug": "two"}); err != nil {
		t.Fatal(err)
	}
	pub, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if pub["title"] != "One" || pub["slug"] != "one" || pub["_version"] != int64(1) {
		t.Fatalf("published = %v", pub)
	}
	if w := draft(t, ctx, s, "articles", id); w["title"] != "Two" || w[store.StatusKey] != store.StatusChanged || w[store.PublishedVersionKey] != int64(1) {
		t.Fatalf("the working copy stays: %v", w)
	}
	_, err = s.Publish(ctx, editor, "articles", id, store.PublishOptions{Version: 3})
	assertInvalid(t, err, "version", "Version 3 records a publish, not a save. Choose a version that was saved.")
	_, err = s.Publish(ctx, editor, "articles", id, store.PublishOptions{Version: 40})
	assertInvalid(t, err, "version", "This article has no version 40 to publish.")
}

func TestPublishedCopiesSortByWhenTheyWerePublished(t *testing.T) {
	ctx, s := setupDrafts(t)
	first := mustCreate(t, ctx, s, "articles", map[string]any{"title": "First"})["id"].(string)
	second := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Second"})["id"].(string)
	for _, id := range []string{first, second} {
		if _, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(ctx, editor, "articles", store.ListOptions{Sort: "-" + store.PublishedAtKey})
	if err != nil || len(page.Items) != 2 || page.Items[0]["id"] != second {
		t.Fatalf("newest published first: %v %v", page.Items, err)
	}
	// Working copies have no such column.
	_, err = s.List(ctx, editor, "articles", store.ListOptions{Sort: store.PublishedAtKey, Draft: true})
	assertInvalid(t, err, "sort", "Records cannot be sorted by _published_at.")
}

func TestUnpublishTakesARecordOffTheSite(t *testing.T) {
	var ops []version.Op
	ctx, s := setupDrafts(t, store.WithHooks("articles", store.Hooks{
		AfterWrite: func(_ context.Context, e store.Event) { ops = append(ops, e.Op) },
	}))
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	mustPublish(t, ctx, s, "articles", id)
	w, err := s.Unpublish(ctx, editor, "articles", id)
	if err != nil || w[store.StatusKey] != store.StatusDraft || w["title"] != "Hello" || w[store.PublishedAtKey] != nil {
		t.Fatalf("unpublish = %v, %v", w, err)
	}
	if _, err := s.Get(ctx, viewer, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an unpublished record is not found: %v", err)
	}
	history, _ := s.History(ctx, admin, "articles", id)
	if history[0].Op != version.Unpublished || history[0].Snapshot["title"] != "Hello" {
		t.Fatalf("history = %+v", history[0])
	}
	// Unpublishing again writes nothing.
	if _, err := s.Unpublish(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.History(ctx, admin, "articles", id); len(again) != len(history) {
		t.Fatal("a second unpublish wrote a version")
	}
	if !slices.Equal(ops, []version.Op{version.Created, version.Published, version.Unpublished}) {
		t.Fatalf("hooks saw %v", ops)
	}
	// A collection without drafts has nothing to publish.
	if _, err := s.Publish(ctx, editor, "tags", id, store.PublishOptions{}); !errors.Is(err, store.ErrNoDrafts) {
		t.Fatalf("publishing a collection without drafts: %v", err)
	}
}

func TestPublishHooksChangeOnlyThePublishedCopy(t *testing.T) {
	var events []store.Event
	ctx, s := setupDrafts(t, store.WithHooks("articles", store.Hooks{
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			if e.Op == version.Published {
				e.Values["body"] = "Stamped on publish"
				if e.Values["title"] == "Refuse" {
					return store.Invalid("title", "Not this title.")
				}
			}
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) { events = append(events, e) },
	}))
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	pub := mustPublish(t, ctx, s, "articles", id)
	if pub["body"] != "Stamped on publish" {
		t.Fatalf("published = %v", pub)
	}
	if w := draft(t, ctx, s, "articles", id); w["body"] != nil {
		t.Fatalf("the hook changed the working copy: %v", w)
	}
	last := events[len(events)-1]
	if last.Op != version.Published || last.Record["body"] != "Stamped on publish" || last.Previous != nil {
		t.Fatalf("after hook got %+v", last)
	}

	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Refuse"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{})
	assertInvalid(t, err, "title", "Not this title.")
}

func TestSaveAndPublishInOneChangeset(t *testing.T) {
	ctx, s := setupDrafts(t)
	a, err := s.Create(ctx, editor, "articles", map[string]any{"title": "Live", "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	if a[store.StatusKey] != store.StatusPublished || a["_version"] != int64(2) {
		t.Fatalf("created = %v", a)
	}
	id := a["id"].(string)
	history, _ := s.History(ctx, admin, "articles", id)
	if len(history) != 2 || history[0].ChangesetID != history[1].ChangesetID {
		t.Fatalf("one changeset: %+v", history)
	}

	// Publishing enforces Required, and nothing is saved when it fails.
	_, err = s.Create(ctx, editor, "articles", map[string]any{"body": "No title", "_publish": true})
	assertInvalid(t, err, "title", "The title field is required.")
	if page, _ := s.List(ctx, editor, "articles", store.ListOptions{Draft: true}); page.Total != 1 {
		t.Fatalf("the failed create was kept: %+v", page)
	}

	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Changed", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, viewer, "articles", id); got["title"] != "Changed" {
		t.Fatalf("published = %v", got)
	}
	_, err = s.Update(ctx, editor, "articles", id, map[string]any{"_publish": "yes"})
	assertInvalid(t, err, "_publish", "The _publish field must be true or false.")
	// A collection without drafts takes it and publishes as always.
	if _, err := s.Create(ctx, editor, "tags", map[string]any{"name": "News", "_publish": true}); err != nil {
		t.Fatal(err)
	}
}

func TestDraftPermissions(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	var denied *store.DeniedError

	// A role without preview reads published copies only.
	if _, err := s.List(ctx, writer, "articles", store.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(ctx, writer, "articles", store.ListOptions{Draft: true}); !errors.As(err, &denied) || denied.Decision.Reason != "The Writer role may not preview articles." {
		t.Fatalf("drafts need preview: %v", err)
	}
	if _, err := s.Get(ctx, writer, "articles", id, store.ReadOptions{Draft: true}); !errors.As(err, &denied) {
		t.Fatalf("drafts need preview: %v", err)
	}
	if _, err := s.History(ctx, writer, "articles", id); !errors.As(err, &denied) {
		t.Fatalf("history needs preview: %v", err)
	}
	if _, err := s.GetVersion(ctx, writer, "articles", id, 1); !errors.As(err, &denied) {
		t.Fatalf("versions need preview: %v", err)
	}
	if _, err := s.Restore(ctx, writer, "articles", id, 1); !errors.As(err, &denied) {
		t.Fatalf("restore needs preview: %v", err)
	}
	// It saves, but cannot publish.
	if _, err := s.Update(ctx, writer, "articles", id, map[string]any{"body": "More"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, writer, "articles", id, store.PublishOptions{}); !errors.As(err, &denied) {
		t.Fatalf("publishing needs publish: %v", err)
	}
	if _, err := s.Update(ctx, writer, "articles", id, map[string]any{"_publish": true}); !errors.As(err, &denied) {
		t.Fatalf("_publish needs publish: %v", err)
	}
	// Deleting a draft is a delete; deleting a published record also needs publish.
	draftID := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Draft"})["id"].(string)
	if err := s.Delete(ctx, writer, "articles", draftID); err != nil {
		t.Fatal(err)
	}
	mustPublish(t, ctx, s, "articles", id)
	if err := s.Delete(ctx, writer, "articles", id); !errors.As(err, &denied) ||
		denied.Decision.Reason != "Deleting a published article takes it off the site, which needs permission to publish. The Writer role may not publish articles." {
		t.Fatalf("deleting a published record: %v", err)
	}
	// Activity leaves out what it may not preview.
	if versions, _ := s.Activity(ctx, writer, 50); slices.ContainsFunc(versions, func(v version.Version) bool { return v.Subject == "articles" }) {
		t.Fatal("activity shows drafts to a role without preview")
	}
	// Guests never see drafts, whatever an authorizer says.
	if _, err := s.List(ctx, access.GuestPrincipal(), "articles", store.ListOptions{Draft: true}); !errors.As(err, &denied) {
		t.Fatalf("a guest read drafts: %v", err)
	}
}

func TestUniqueValuesAcrossWorkingAndPublishedCopies(t *testing.T) {
	ctx, s := setupDrafts(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})["id"].(string)
	mustPublish(t, ctx, s, "articles", a)
	if _, err := s.Update(ctx, editor, "articles", a, map[string]any{"slug": "renamed"}); err != nil {
		t.Fatal(err)
	}
	// The site still shows "hello", so nobody else may take it...
	_, err := s.Create(ctx, editor, "articles", map[string]any{"title": "Hello"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	// ...and "renamed" is taken by the working copy.
	_, err = s.Create(ctx, editor, "articles", map[string]any{"title": "Other", "slug": "renamed"})
	assertInvalid(t, err, "slug", "The slug has already been taken.")
	// The record itself may go back to its published slug.
	if _, err := s.Update(ctx, editor, "articles", a, map[string]any{"slug": "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, editor, "articles", a, map[string]any{"slug": "renamed"}); err != nil {
		t.Fatal(err)
	}
	mustPublish(t, ctx, s, "articles", a)
	if _, err := s.Create(ctx, editor, "articles", map[string]any{"title": "Hello"}); err != nil {
		t.Fatalf("the slug is free once the record is published again: %v", err)
	}
}

func TestRelationsToUnpublishedRecordsAreHidden(t *testing.T) {
	ctx, s := setupDrafts(t)
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	grace := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Grace"})["id"].(string)
	mustPublish(t, ctx, s, "authors", grace)
	news := mustCreate(t, ctx, s, "tags", map[string]any{"name": "News"})["id"].(string)
	id := mustCreate(t, ctx, s, "articles", map[string]any{
		"title": "Hello", "author": ada, "coauthors": []any{ada, grace}, "tags": []any{news},
	})["id"].(string)
	mustPublish(t, ctx, s, "articles", id)
	page := mustCreate(t, ctx, s, "pages", map[string]any{"title": "Home", "article": id})["id"].(string)

	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil {
		t.Fatal(err)
	}
	if got["author"] != nil || !slices.Equal(got["coauthors"].([]string), []string{grace}) || len(got["tags"].([]string)) != 1 {
		t.Fatalf("an unpublished author must not show: %v", got)
	}
	expanded, _ := s.Get(ctx, viewer, "articles", id, store.ReadOptions{Expand: []string{"author", "coauthors"}})
	if expanded["author"] != nil || len(expanded["coauthors"].([]store.Record)) != 1 {
		t.Fatalf("expanded = %v", expanded)
	}
	count := func(filters ...store.Filter) int {
		t.Helper()
		page, err := s.List(ctx, viewer, "articles", store.ListOptions{Filters: filters})
		if err != nil {
			t.Fatal(err)
		}
		return page.Total
	}
	if n := count(store.Filter{Path: "author.name", Values: []string{"Ada"}}); n != 0 {
		t.Fatalf("filter through an unpublished author matched %d", n)
	}
	if n := count(store.Filter{Path: "coauthors.name", Values: []string{"Grace"}}); n != 1 {
		t.Fatalf("filter through a published coauthor matched %d", n)
	}
	if n := count(store.Filter{Path: "author", Op: "null", Values: []string{"true"}}); n != 1 {
		t.Fatalf("an unpublished author counts as empty: %d", n)
	}
	if n := count(store.Filter{Path: "author", Values: []string{ada}}); n != 0 {
		t.Fatalf("eq an unpublished author matched %d", n)
	}
	if n := count(store.Filter{Path: "coauthors", Op: "any", Values: []string{ada}}); n != 0 {
		t.Fatalf("any of an unpublished author matched %d", n)
	}
	if n := count(store.Filter{Path: "author", Op: "ne", Values: []string{ada}}); n != 1 {
		t.Fatalf("ne an unpublished author matched %d", n)
	}
	// A collection without drafts that points at drafts hides them too.
	if p, _ := s.Get(ctx, viewer, "pages", page); p["article"] != id {
		t.Fatalf("a published article shows: %v", p)
	}

	// Drafts show everything.
	w := draft(t, ctx, s, "articles", id)
	if w["author"] != ada || len(w["coauthors"].([]string)) != 2 {
		t.Fatalf("working copy = %v", w)
	}
	links, err := s.UnpublishedLinks(ctx, editor, "articles", id)
	if err != nil || len(links) != 2 || links[0].ID != ada || links[0].Field != "author" || links[0].Title != "Ada" {
		t.Fatalf("unpublished links = %+v, %v", links, err)
	}

	// Publish the author with it, in one changeset.
	if _, err := s.PublishAll(ctx, editor, []store.PublishItem{{Collection: "articles", ID: id}, {Collection: "authors", ID: ada}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, viewer, "articles", id); got["author"] != ada {
		t.Fatalf("a published author shows: %v", got)
	}
	if n := count(store.Filter{Path: "author.name", Values: []string{"Ada"}}); n != 1 {
		t.Fatalf("filter through a published author matched %d", n)
	}

	// Unpublishing the article hides it from pages.
	if _, err := s.Unpublish(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get(ctx, viewer, "pages", page); p["article"] != nil {
		t.Fatalf("an unpublished article must not show: %v", p)
	}
	if p, _ := s.Get(ctx, editor, "pages", page, store.ReadOptions{Draft: true}); p["article"] != id {
		t.Fatalf("a draft read shows it: %v", p)
	}
}

func TestDeletingAPublishedRecord(t *testing.T) {
	ctx, s := setupDrafts(t)
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello", "coauthors": []any{ada}})["id"].(string)
	mustPublish(t, ctx, s, "articles", id)
	mustPublish(t, ctx, s, "authors", ada)

	// Only working copies keep a record from being deleted.
	var conflict *store.ConflictError
	if err := s.Delete(ctx, editor, "authors", ada); !errors.As(err, &conflict) {
		t.Fatalf("a working copy still links to the author: %v", err)
	}
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"coauthors": []any{}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, editor, "authors", ada); err != nil {
		t.Fatalf("a published copy does not stop a delete: %v", err)
	}
	if got, _ := s.Get(ctx, viewer, "articles", id); len(got["coauthors"].([]string)) != 0 {
		t.Fatalf("a deleted author must not show: %v", got)
	}

	if err := s.Delete(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, viewer, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	history, _ := s.History(ctx, admin, "articles", id)
	restored, err := s.Restore(ctx, editor, "articles", id, history[0].Number)
	if err != nil {
		t.Fatal(err)
	}
	if restored[store.StatusKey] != store.StatusDraft {
		t.Fatalf("a deleted record comes back as a draft: %v", restored)
	}
}

func TestHistoryShowsWorkingCopies(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "One"})["id"].(string)
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{Version: 1}); err != nil {
		t.Fatal(err)
	}
	// The latest version is a publish of "One"; the working copy at this
	// moment is "Two".
	at, err := s.GetAt(ctx, editor, "articles", id, time.Now().Add(time.Second))
	if err != nil || at["title"] != "Two" {
		t.Fatalf("at = %v, %v", at, err)
	}
	v3, err := s.GetVersion(ctx, editor, "articles", id, 3)
	if err != nil || v3["title"] != "One" {
		t.Fatalf("the publish version holds what was published: %v, %v", v3, err)
	}
}

func TestSingleCollectionWithDrafts(t *testing.T) {
	ctx, s := setupDrafts(t)
	id := mustCreate(t, ctx, s, "settings", map[string]any{})["id"].(string)
	page, _ := s.List(ctx, viewer, "settings", store.ListOptions{})
	if page.Total != 0 {
		t.Fatalf("a draft single is not published: %+v", page)
	}
	_, err := s.Create(ctx, editor, "settings", map[string]any{})
	assertSecondRefused(t, err)
	if _, err := s.Update(ctx, editor, "settings", id, map[string]any{"site_name": "Pannier", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	page, _ = s.List(ctx, viewer, "settings", store.ListOptions{})
	if page.Total != 1 || page.Items[0]["site_name"] != "Pannier" {
		t.Fatalf("its published copy is its one record: %+v", page)
	}
}

func TestPlanDraftsCollections(t *testing.T) {
	ctx, _ := setupDrafts(t)
	tables := tableNames(t, ctx)
	for _, want := range []string{"articles__published", "articles__published__coauthors", "articles__published__tags", "authors__published", "settings__published"} {
		if !slices.Contains(tables, want) {
			t.Errorf("missing table %s in %v", want, tables)
		}
	}
	if slices.Contains(tables, "tags__published") || slices.Contains(tables, "pages__published") {
		t.Errorf("collections without drafts get no published table: %v", tables)
	}

	// A new field goes into both tables, and a new many-to-many field gets
	// both link tables.
	cs := draftCollections()
	cs[2].Fields = append(cs[2].Fields, schema.Text("subtitle"), schema.Relations("reviewers", "authors"))
	plan := mustPlan(t, ctx, cs...)
	for _, want := range []string{
		"Add column articles.subtitle", "Add column articles__published.subtitle",
		"Create link table articles__reviewers", "Create link table articles__published__reviewers",
	} {
		if !strings.Contains(plan.String(), want) {
			t.Errorf("plan is missing %q:\n%s", want, plan)
		}
	}
	if plan.Destructive() {
		t.Errorf("adding fields is not destructive:\n%s", plan)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if again := mustPlan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}
}

func TestPlanTurningDraftsOnPublishesExistingRecords(t *testing.T) {
	cs := draftCollections()
	cs[2].Drafts = false
	ctx, s := setupWith(t, cs, nil)
	ada := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})["id"].(string)
	tag := mustCreate(t, ctx, s, "tags", map[string]any{"name": "News"})["id"].(string)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Live", "author": ada, "tags": []any{tag}})["id"].(string)
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"body": "Text"}); err != nil {
		t.Fatal(err)
	}

	on := draftCollections()
	plan := mustPlan(t, ctx, on...)
	if !strings.Contains(plan.String(), "[risky] Turn on drafts for articles: publish its 1 existing record(s)") || plan.Destructive() {
		t.Fatalf("plan:\n%s", plan)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	s = newStore(t, on...)
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got["title"] != "Live" || got["body"] != "Text" || got["_version"] != int64(2) || len(got["tags"].([]string)) != 1 {
		t.Fatalf("existing records are published as they were: %v, %v", got, err)
	}
	if w := draft(t, ctx, s, "articles", id); w[store.StatusKey] != store.StatusPublished || w[store.PublishedVersionKey] != int64(2) {
		t.Fatalf("working copy = %v", w)
	}
	if again := mustPlan(t, ctx, on...); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}

	// Turning it off again is destructive and counts the drafts.
	mustCreate(t, ctx, s, "articles", map[string]any{"title": "Never published"})
	off := mustPlan(t, ctx, cs...)
	if !off.Destructive() || !strings.Contains(off.String(), "Turn off drafts for articles: drop articles__published (1 published copies) and its link tables; every working copy goes live as it is, including 1 never published") {
		t.Fatalf("plan:\n%s", off)
	}
	if err := off.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if tables := tableNames(t, ctx); slices.Contains(tables, "articles__published") || slices.Contains(tables, "articles__published__tags") {
		t.Fatalf("published tables left: %v", tables)
	}
	if again := mustPlan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}
	s = newStore(t, cs...)
	if page, _ := s.List(ctx, viewer, "articles", store.ListOptions{}); page.Total != 2 {
		t.Fatalf("every working copy is live: %+v", page)
	}
}

func TestRegistryChecksDrafts(t *testing.T) {
	cases := map[string]*schema.Collection{
		"published table": {Name: "articles", Drafts: true, Fields: []*schema.Field{schema.Text("title"), schema.Relations("published", "articles")}},
		"long name":       {Name: strings.Repeat("a", 55), Drafts: true, Fields: []*schema.Field{schema.Text("title")}},
		"long link":       {Name: strings.Repeat("a", 30), Drafts: true, Fields: []*schema.Field{schema.Text("title"), schema.Relations(strings.Repeat("b", 25), strings.Repeat("a", 30))}},
	}
	for name, c := range cases {
		if _, err := schema.NewRegistry(c); err == nil {
			t.Errorf("%s: the registry accepted %s", name, c.Name)
		}
	}
	ok := &schema.Collection{Name: "articles", Fields: []*schema.Field{schema.Text("title"), schema.Relations("published", "articles")}}
	if _, err := schema.NewRegistry(ok); err != nil {
		t.Errorf("without drafts a field may be called published: %v", err)
	}
}

func tableNames(t *testing.T, ctx context.Context) []string {
	t.Helper()
	tables, err := lschema.Tables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, table := range tables {
		names = append(names, table.Name)
	}
	return names
}

func registry(t *testing.T, cs ...*schema.Collection) *schema.Registry {
	t.Helper()
	reg, err := schema.NewRegistry(cs...)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func mustPlan(t *testing.T, ctx context.Context, cs ...*schema.Collection) store.Plan {
	t.Helper()
	plan, err := store.PlanMigration(ctx, registry(t, cs...))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func newStore(t *testing.T, cs ...*schema.Collection) *store.Store {
	t.Helper()
	return store.New(registry(t, cs...))
}
