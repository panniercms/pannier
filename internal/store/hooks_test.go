package store_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover the hook points of ADR 0030: order, Ops, BeforeCommit,
// AfterWrite after the outermost commit, errors, nesting, and the writes
// that gained hooks (media, schedules, restore).

// recorder returns hooks that log "point name op" lines to log.
func recorder(log *[]string, name string, ops ...version.Op) store.Hooks {
	return store.Hooks{
		Name: name, Ops: ops,
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			*log = append(*log, "BeforeWrite "+name+" "+string(e.Op))
			return nil
		},
		BeforeCommit: func(_ context.Context, e store.Event) error {
			*log = append(*log, "BeforeCommit "+name+" "+string(e.Op))
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) {
			*log = append(*log, "AfterWrite "+name+" "+string(e.Op))
		},
	}
}

func TestHooksRunInOrderAndByOp(t *testing.T) {
	var log []string
	ctx, s := setupWith(t, nil, []store.Option{
		store.WithHooks("", recorder(&log, "a")),
		store.WithHooks("articles", recorder(&log, "b")),
		store.WithHooks("", recorder(&log, "c", version.Deleted)),
		store.WithHooks("authors", recorder(&log, "d")),
	})
	a, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	want := "BeforeWrite a create,BeforeWrite b create,BeforeCommit a create,BeforeCommit b create,AfterWrite a create,AfterWrite b create"
	if got := strings.Join(log, ","); got != want {
		t.Fatalf("create ran\n %s\nwant\n %s", got, want)
	}
	log = nil
	if err := s.Delete(ctx, admin, "articles", a["id"].(string)); err != nil {
		t.Fatal(err)
	}
	want = "BeforeWrite a delete,BeforeWrite b delete,BeforeWrite c delete,BeforeCommit a delete,BeforeCommit b delete,BeforeCommit c delete,AfterWrite a delete,AfterWrite b delete,AfterWrite c delete"
	if got := strings.Join(log, ","); got != want {
		t.Fatalf("delete ran\n %s\nwant\n %s", got, want)
	}
	infos := s.Hooks()
	if len(infos) != 4 || infos[2].Name != "c" || infos[2].Ops[0] != version.Deleted || strings.Join(infos[0].Points, " ") != "BeforeWrite BeforeCommit AfterWrite" {
		t.Fatalf("Hooks() = %+v", infos)
	}
}

func TestUnnamedHooksAreNumbered(t *testing.T) {
	_, s := setupWith(t, nil, []store.Option{
		store.WithHooks("", store.Hooks{Name: "named"}),
		store.WithHooks("", store.Hooks{}),
	})
	if infos := s.Hooks(); infos[0].Name != "named" || infos[1].Name != "hook 2" {
		t.Fatalf("Hooks() = %+v", infos)
	}
}

func TestBeforeCommitSeesTheRecordAndCanStopTheWrite(t *testing.T) {
	var seen []store.Event
	var after int
	var s *store.Store
	ctx, s := setupWith(t, nil, []store.Option{
		// Keeps another record in step, in the same transaction.
		store.WithHooks("articles", store.Hooks{Name: "shadow", BeforeCommit: func(ctx context.Context, e store.Event) error {
			seen = append(seen, e)
			_, err := s.Create(ctx, access.SystemPrincipal("shadow"), "authors", map[string]any{"name": "Shadow of " + e.Record["title"].(string)})
			return err
		}}),
		store.WithHooks("articles", store.Hooks{Name: "refuse", BeforeCommit: func(_ context.Context, e store.Event) error {
			if e.Record["title"] == "Refused" {
				return store.Conflict("Articles called Refused clash with the archive.")
			}
			return nil
		}, AfterWrite: func(context.Context, store.Event) { after++ }}),
	})

	a, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Kept"})
	if err != nil {
		t.Fatal(err)
	}
	e := seen[0]
	if e.ID != a["id"] || e.Record["id"] != a["id"] || e.Version != 1 || e.Record["_version"] != int64(1) || e.ChangesetID == "" ||
		strings.Join(e.Changed, ",") != "slug,status,title" {
		t.Fatalf("BeforeCommit saw %+v", e)
	}

	_, err = s.Create(ctx, admin, "articles", map[string]any{"title": "Refused"})
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || conflict.StatusCode() != 409 || conflict.Message != "Articles called Refused clash with the archive." {
		t.Fatalf("err = %v", err)
	}
	id := seen[1].ID
	if _, err := s.Get(ctx, admin, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refused article was kept: %v", err)
	}
	if versions, _ := version.List(ctx, "articles", id); len(versions) != 0 {
		t.Fatalf("the refused article has versions: %+v", versions)
	}
	authors, _ := s.List(ctx, admin, "authors", store.ListOptions{})
	if authors.Total != 1 || authors.Items[0]["name"] != "Shadow of Kept" {
		t.Fatalf("the shadow write was not rolled back with it: %+v", authors.Items)
	}
	if after != 1 {
		t.Fatalf("AfterWrite ran %d times, want once (not for the refused write)", after)
	}
}

func TestAfterWriteWaitsForTheOutermostCommit(t *testing.T) {
	var after []string
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("authors", store.Hooks{
		AfterWrite: func(_ context.Context, e store.Event) { after = append(after, e.Record["name"].(string)) },
	})})

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"}); err != nil {
			return err
		}
		if len(after) != 0 {
			t.Errorf("AfterWrite ran inside the caller's transaction: %v", after)
		}
		_, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Grace"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(after, ",") != "Ada,Grace" {
		t.Fatalf("after the commit, AfterWrite ran for %v", after)
	}

	after = nil
	_ = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Rolled back"}); err != nil {
			return err
		}
		return errors.New("changed my mind")
	})
	if len(after) != 0 {
		t.Fatalf("AfterWrite ran for a write that rolled back: %v", after)
	}
}

func TestHookErrors(t *testing.T) {
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("articles", store.Hooks{
		Name: "rules",
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			switch e.Values["title"] {
			case "Locked":
				return store.Deny("Articles are locked during the audit.")
			case "Broken":
				return errors.New("the spell checker is down")
			case "Panic":
				panic("boom")
			}
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) {
			if e.Record["title"] == "After" {
				panic("a failing side effect")
			}
		},
	})})

	_, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Locked"})
	var denied *store.DeniedError
	if !errors.As(err, &denied) || denied.Decision.Reason != "Articles are locked during the audit." || denied.StatusCode() != 403 {
		t.Fatalf("deny: %v", err)
	}
	_, err = s.Create(ctx, admin, "articles", map[string]any{"title": "Broken"})
	var hookErr *store.HookError
	if !errors.As(err, &hookErr) || hookErr.Hook != "rules" || hookErr.Point != "BeforeWrite" ||
		err.Error() != `store: the BeforeWrite hook "rules" failed: the spell checker is down` {
		t.Fatalf("error: %v", err)
	}
	_, err = s.Create(ctx, admin, "articles", map[string]any{"title": "Panic"})
	if !errors.As(err, &hookErr) || hookErr.Err.Error() != "panic: boom" {
		t.Fatalf("panic: %v", err)
	}
	if page, _ := s.List(ctx, admin, "articles", store.ListOptions{}); page.Total != 0 {
		t.Fatalf("refused writes were saved: %+v", page.Items)
	}
	// A panic after the commit is logged; the write stands.
	if _, err := s.Create(ctx, admin, "articles", map[string]any{"title": "After"}); err != nil {
		t.Fatalf("AfterWrite panic failed the write: %v", err)
	}
}

func TestHooksStopNestingAtTheLimit(t *testing.T) {
	var s *store.Store
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("authors", store.Hooks{
		Name: "echo",
		// A hook that writes to the collection that runs it, without a way
		// to tell its own writes apart: it would never stop.
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			_, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Echo"})
			return err
		},
	})})
	_, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Narcissus"})
	if !errors.Is(err, store.ErrHookDepth) {
		t.Fatalf("err = %v", err)
	}
	if want := strings.Repeat("echo → ", store.MaxHookDepth) + "echo"; !strings.HasSuffix(err.Error(), want) {
		t.Fatalf("err = %v, want it to name the chain %s", err, want)
	}
	if page, _ := s.List(ctx, admin, "authors", store.ListOptions{}); page.Total != 0 {
		t.Fatalf("nested writes were saved: %d", page.Total)
	}
}

func TestRestoreTellsHooksTheVersion(t *testing.T) {
	var events []store.Event
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("authors", store.Hooks{
		AfterWrite: func(_ context.Context, e store.Event) { events = append(events, e) },
	})})
	a, _ := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, admin, "authors", id, map[string]any{"name": "Ada L."}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, admin, "authors", id, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, admin, "authors", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, admin, "authors", id, 3); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		got = append(got, fmt.Sprintf("%s v%d from %d", e.Op, e.Version, e.RestoredFrom))
	}
	if want := "create v1 from 0,update v2 from 0,update v3 from 1,delete v4 from 0,create v5 from 3"; strings.Join(got, ",") != want {
		t.Fatalf("events = %v, want %s", got, want)
	}
}

func TestMediaHooksSeeTheUploadBeforeItIsStored(t *testing.T) {
	var log []string
	var disk *memoryDisk
	ctx, s, disk := setupMedia(t, store.WithHooks(access.Media, store.Hooks{
		Name: "scan",
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			log = append(log, "BeforeWrite "+string(e.Op))
			if e.Op != version.Created {
				return nil
			}
			if e.File == nil || disk.count() != 0 {
				return fmt.Errorf("file = %v, stored already: %d", e.File, disk.count())
			}
			f, err := e.File.Open()
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			data, err := io.ReadAll(f)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), "EICAR") {
				return store.Invalid("file", "The file holds a virus.")
			}
			if e.Values["alt"] == nil {
				e.Values["alt"] = "Filled in by a hook"
			}
			return nil
		},
		BeforeCommit: func(_ context.Context, e store.Event) error {
			log = append(log, fmt.Sprintf("BeforeCommit %s v%d file:%v", e.Op, e.Version, e.File != nil))
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) {
			log = append(log, fmt.Sprintf("AfterWrite %s %s file:%v", e.Op, e.Collection.Name, e.File != nil))
		},
	}), store.WithHooks("", store.Hooks{Name: "collections only", BeforeWrite: func(context.Context, *store.Event) error {
		return errors.New("a hook for every collection ran for the media library")
	}}))

	_, err := s.UploadMedia(ctx, editor, file("virus.pdf", "application/pdf", "pdf", []byte("%PDF EICAR")), nil)
	assertInvalid(t, err, "file", "The file holds a virus.")
	if disk.count() != 0 {
		t.Fatalf("a refused file was stored: %v", disk.under("media"))
	}

	item, err := s.UploadMedia(ctx, editor, file("ok.png", "image/png", "png", pngBytes(t, 4, 3)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if item["alt"] != "Filled in by a hook" || disk.count() != 1 {
		t.Fatalf("item = %v, files = %d", item, disk.count())
	}
	id := item["id"].(string)
	if _, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "A pixel"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMedia(ctx, editor, id); err != nil {
		t.Fatal(err)
	}
	want := "BeforeWrite create,BeforeWrite create,BeforeCommit create v1 file:true,AfterWrite create @media file:false," +
		"BeforeWrite update,BeforeCommit update v2 file:false,AfterWrite update @media file:false," +
		"BeforeWrite delete,BeforeCommit delete v3 file:false,AfterWrite delete @media file:false"
	if got := strings.Join(log, ","); got != want {
		t.Fatalf("hooks ran\n %s\nwant\n %s", got, want)
	}
}

func TestMediaHooksMayChangeDetails(t *testing.T) {
	ctx, s, _ := setupMedia(t, store.WithHooks(access.Media, store.Hooks{
		Ops: []version.Op{version.Updated},
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			if alt, _ := e.Values["alt"].(string); alt != "" {
				e.Values["alt"] = strings.ToUpper(alt)
			}
			if e.Values["alt"] == "TOO LONG" {
				e.Values["alt"] = strings.Repeat("x", 501)
			}
			return nil
		},
	}))
	item, err := s.UploadMedia(ctx, editor, file("a.png", "image/png", "png", pngBytes(t, 4, 3)), map[string]any{"alt": "kept as sent"})
	if err != nil || item["alt"] != "kept as sent" {
		t.Fatalf("upload: %v %v", item, err)
	}
	id := item["id"].(string)
	got, err := s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "a beach", "focal_point": map[string]any{"x": 0.25, "y": 0.75}})
	if err != nil || got["alt"] != "A BEACH" || got["focal_point"] == nil {
		t.Fatalf("update: %v %v", got, err)
	}
	_, err = s.UpdateMedia(ctx, editor, id, map[string]any{"alt": "too long"})
	assertInvalid(t, err, "alt", "The alt text must not be longer than 500 characters.")
}

func TestScheduleHooks(t *testing.T) {
	var log []string
	ctx, s, c := setupSchedules(t, store.WithHooks("articles", store.Hooks{
		Name: "embargo",
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			if e.Op == version.Published && e.Values["title"] == "Embargoed" {
				return errors.New("the embargo has not lifted")
			}
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) {
			if e.Schedule != nil {
				log = append(log, fmt.Sprintf("%s %s %s v%d", e.Op, e.Schedule.Action, strings.Join(e.Changed, ""), e.Version))
				return
			}
			log = append(log, string(e.Op))
		},
	}))
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Embargoed"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour), UnpublishAt: at(c, 2*time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelSchedule(ctx, editor, "articles", id, store.ScheduleUnpublish); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(time.Hour)
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Failed) != 1 || result.Failed[0].Error != `The hook "embargo" stopped it: the embargo has not lifted` {
		t.Fatalf("result = %+v, %v", result, err)
	}
	want := "create,schedule publish publish v1,schedule unpublish unpublish v1,unschedule unpublish unpublish v1"
	if got := strings.Join(log, ","); got != want {
		t.Fatalf("hooks ran\n %s\nwant\n %s", got, want)
	}
}
