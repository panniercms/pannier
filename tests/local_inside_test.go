package tests

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// What sites used Pannier.Store() for (ADR 0056): the media library, a
// record's versions and a submission from code.

func TestTheMediaLibraryInTheLocalAPI(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	sys := cms.System("Gallery")
	item, err := sys.Upload(ctx, pngFile(t, "engine.png", 40, 30), map[string]any{"alt": "The engine"})
	if err != nil {
		t.Fatal(err)
	}
	id := item["id"].(string)
	page, err := sys.Media().List(ctx, store.MediaQuery{Type: "image/", Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0]["id"] != id {
		t.Fatalf("list: %+v, %v", page, err)
	}
	if _, err := sys.Media().Update(ctx, id, map[string]any{"alt": "The Analytical Engine"}); err != nil {
		t.Fatal(err)
	}
	if got, err := sys.Media().Get(ctx, id); err != nil || got["alt"] != "The Analytical Engine" {
		t.Fatalf("get: %v, %v", got["alt"], err)
	}
	versions, err := sys.Media().Versions(ctx, id)
	if err != nil || len(versions) != 2 || versions[0].ActorName != "Gallery" {
		t.Fatalf("versions: %+v, %v", versions, err)
	}
	// The site reader changes nothing, and a guest reads by the Public role.
	var denied *store.DeniedError
	if err := cms.Site().Media().Delete(ctx, id); !errors.As(err, &denied) {
		t.Errorf("the site reader deleted: %v", err)
	}
	if _, err := cms.Site().Media().Versions(ctx, id); !errors.As(err, &denied) {
		t.Errorf("the site reader read versions: %v", err)
	}
	if _, err := cms.As(access.GuestPrincipal()).Media().Update(ctx, id, map[string]any{"alt": "x"}); !errors.As(err, &denied) {
		t.Errorf("a guest changed the library: %v", err)
	}
	if err := sys.Media().Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Media().Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after the delete: %v", err)
	}
}

func TestVersionsInTheLocalAPI(t *testing.T) {
	client, cms := newLocalClient(t)
	ctx := client.Context()
	articles := cms.System("Import").Collection("articles")
	rec, err := articles.Create(ctx, map[string]any{"title": "Engines"})
	if err != nil {
		t.Fatal(err)
	}
	id := rec["id"].(string)
	if _, err := articles.Publish(ctx, id); err != nil {
		t.Fatal(err)
	}
	versions, err := articles.Versions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var ops []version.Op
	for _, v := range versions {
		ops = append(ops, v.Op)
	}
	if !slices.Equal(ops, []version.Op{version.Published, version.Created}) {
		t.Errorf("ops = %v", ops)
	}
	var denied *store.DeniedError
	if _, err := cms.Site().Collection("articles").Versions(ctx, id); !errors.As(err, &denied) {
		t.Errorf("the site reader read versions: %v", err)
	}
	if _, err := cms.As(access.GuestPrincipal()).Collection("articles").Versions(ctx, id); !errors.As(err, &denied) {
		t.Errorf("a guest read versions: %v", err)
	}
}

func TestSubmittingAFormFromCode(t *testing.T) {
	client, cms := newApp(t, formSite(false), nil)
	ctx := client.Context()
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
	sys := cms.System("Import")
	sub, err := sys.Submit(ctx, "contact", validAnswers())
	if err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub.ID, "status": "new"})
	var refused *store.FormError
	if _, err := sys.Submit(ctx, "contact", map[string]any{}); !errors.As(err, &refused) || refused.StatusCode() != 422 {
		t.Errorf("empty answers: %v", err)
	}
	if _, err := sys.Submit(ctx, "nothing", validAnswers()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such form: %v", err)
	}
	var denied *store.DeniedError
	for name, submit := range map[string]func(context.Context, string, map[string]any) (store.Submission, error){
		"the site reader": cms.Site().Submit, "a guest": cms.As(access.GuestPrincipal()).Submit,
	} {
		if _, err := submit(ctx, "contact", validAnswers()); !errors.As(err, &denied) {
			t.Errorf("%s submitted: %v", name, err)
		}
	}
}
