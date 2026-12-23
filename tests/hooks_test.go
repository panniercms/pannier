package tests

import (
	"bytes"
	"context"
	"errors"
	"image"
	pngenc "image/png"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/eventtest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover hooks and events inside a Laravel Go application (ADR
// 0030): AfterWrite on Laravel Go's events, muting, the typed events, and
// how hook errors reach the API and the admin.

var system = access.SystemPrincipal("Test")

// rules refuses articles by title, each in one of the ways a hook can.
func rules(cfg *pannier.Config) {
	cfg.Hooks = append(cfg.Hooks, pannier.Hook{
		Name:       "rules",
		Collection: "articles",
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			switch e.Values["title"] {
			case "Locked":
				return store.Deny("Articles are locked during the audit.")
			case "Clash":
				return store.Conflict("An article with this title is being imported.")
			case "Shouting":
				return store.Invalid("title", "The title must not be in capitals.")
			case "Broken":
				return errors.New("the spell checker is down")
			}
			return nil
		},
	})
}

func TestHookErrorsInTheAPI(t *testing.T) {
	client := newClientWith(t, rules)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	api.PostJSON("/api/v1/articles", map[string]any{"title": "Locked"}).
		AssertForbidden().AssertJSONPath("message", "Articles are locked during the audit.")
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Clash"}).
		AssertConflict().AssertJSONPath("message", "An article with this title is being imported.")
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Shouting"}).
		AssertUnprocessable().AssertJSONPath("errors.title.0", "The title must not be in capitals.")
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Broken"}).
		AssertServerError().AssertJSONMissingPath("errors")
	api.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(0))
}

func TestHookErrorsInTheAdmin(t *testing.T) {
	client := newClientWith(t, rules)
	client.Command("pannier:user edith@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").
		PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})

	form := "/admin/collections/articles/new"
	client.From(form).PostJSON("/admin/collections/articles", map[string]any{"title": "Locked"}).
		AssertRedirect(form).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "Articles are locked during the audit.").Etc()
		})
	client.From(form).PostJSON("/admin/collections/articles", map[string]any{"title": "Clash"}).
		AssertRedirect(form).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "An article with this title is being imported.").Etc()
		})
	client.From(form).PostJSON("/admin/collections/articles", map[string]any{"title": "Shouting"}).
		AssertUnprocessable().AssertJSONPath("errors.title.0", "The title must not be in capitals.")
	client.From(form).PostJSON("/admin/collections/articles", map[string]any{"title": "Broken"}).
		AssertRedirect(form).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "The change was not saved: something went wrong on the server.").Etc()
		})
}

func TestAfterWriteRunsAfterTheCallersCommit(t *testing.T) {
	var after []string
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Hooks = []pannier.Hook{{Collection: "authors", AfterWrite: func(_ context.Context, e store.Event) {
			after = append(after, e.Record["name"].(string))
		}}}
	}, nil)
	ctx := client.Context()

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := engine.Store(cms).Create(ctx, system, "authors", map[string]any{"name": "Ada"}); err != nil {
			return err
		}
		if len(after) != 0 {
			t.Errorf("AfterWrite ran before the caller's transaction committed: %v", after)
		}
		return nil
	})
	if err != nil || strings.Join(after, ",") != "Ada" {
		t.Fatalf("after the commit: %v, %v", after, err)
	}

	after = nil
	_ = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := engine.Store(cms).Create(ctx, system, "authors", map[string]any{"name": "Grace"}); err != nil {
			return err
		}
		return errors.New("roll back")
	})
	if len(after) != 0 {
		t.Fatalf("AfterWrite ran for a rolled-back write: %v", after)
	}
}

func TestEventMutedSilencesAfterWriteAndEvents(t *testing.T) {
	var after []string
	var cms *pannier.Pannier
	seed := func(name string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := engine.Store(cms).Create(ctx, system, "authors", map[string]any{"name": name})
			return err
		}
	}
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Hooks = []pannier.Hook{{Collection: "authors", AfterWrite: func(_ context.Context, e store.Event) {
			after = append(after, e.Record["name"].(string))
		}}}
	}, []laravel.Seeder{
		{Name: "quiet", WithoutEvents: true, Run: seed("Quiet")},
		{Name: "loud", Run: seed("Loud")},
	})
	dispatched := eventtest.New(client, eventtest.Only(pannier.Changed{}))

	if _, err := engine.Store(cms).Create(event.Muted(client.Context()), system, "authors", map[string]any{"name": "Muted"}); err != nil {
		t.Fatal(err)
	}
	client.Seed("quiet")
	if len(after) != 0 {
		t.Fatalf("muted writes ran AfterWrite: %v", after)
	}
	dispatched.AssertNothingDispatched()

	client.Seed("loud")
	if strings.Join(after, ",") != "Loud" {
		t.Fatalf("AfterWrite ran for %v, want the seeder with events", after)
	}
	dispatched.AssertDispatchedTimes[pannier.Changed](1)
}

func TestChangedAndMediaChangedEvents(t *testing.T) {
	client := newDraftsClient(t)
	dispatched := eventtest.New(client, eventtest.Only(pannier.Changed{}, pannier.MediaChanged{}))
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))

	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello", "_publish": true}).AssertCreated().
		JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Hello again"}).AssertOK()
	var png bytes.Buffer
	_ = pngenc.Encode(&png, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	media := api.Upload("/api/v1/media", nil, webtest.File{Field: "file", Name: "dot.png", Content: png.Bytes()}).AssertCreated().
		JSON[map[string]any]()["id"].(string)

	changed := dispatched.Dispatched[pannier.Changed]()
	var names []string
	for _, e := range changed {
		names = append(names, e.EventName())
	}
	if strings.Join(names, ",") != "record.created,record.published,record.updated" {
		t.Fatalf("events = %v", names)
	}
	created, published := changed[0], changed[1]
	if created.Collection != "articles" || created.ID != id || created.Version != 1 || created.Actor.Kind != access.Token ||
		created.ChangesetID == "" || created.ChangesetID != published.ChangesetID || published.Version != 2 ||
		published.Record["title"] != "Hello" || !slices.Contains(created.ChangedFields, "title") {
		t.Fatalf("created = %+v\npublished = %+v", created, published)
	}
	dispatched.AssertDispatched(func(e pannier.MediaChanged) bool {
		return e.Op == version.Created && e.ID == media && e.Item["filename"] == "dot.png" && e.EventName() == "media.created"
	})
	for _, name := range names {
		if !slices.Contains(pannier.EventNames, name) {
			t.Fatalf("%s is not in EventNames", name)
		}
	}
}

func TestScheduleFailedIsDispatched(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
		cfg.Hooks = []pannier.Hook{{
			Name: "embargo", Collection: "articles", Ops: []version.Op{version.Published},
			BeforeWrite: func(context.Context, *store.Event) error { return errors.New("the embargo has not lifted") },
		}}
	}, nil)
	dispatched := eventtest.New(client, eventtest.Only(pannier.ScheduleFailed{}))
	ctx := client.Context()
	a, err := engine.Store(cms).Create(ctx, system, "articles", map[string]any{"title": "Embargoed"})
	if err != nil {
		t.Fatal(err)
	}
	id := a["id"].(string)
	client.FreezeSecond()
	if _, err := engine.Store(cms).SetSchedule(ctx, system, "articles", id, store.ScheduleInput{PublishAt: new(client.Now().Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	client.Travel(61 * time.Minute)
	client.Command("pannier:publish-due").AssertFailed().AssertErrorOutputContains(`The hook "embargo" stopped it: the embargo has not lifted`)
	dispatched.AssertDispatched(func(e pannier.ScheduleFailed) bool {
		return e.ID == id && e.Action == store.SchedulePublish && e.Reason == `The hook "embargo" stopped it: the embargo has not lifted`
	})
}
