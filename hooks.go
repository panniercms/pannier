package pannier

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/event"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Hook runs code around writes to a collection or the media library (ADR
// 0016, ADR 0030). See docs/hooks.md and store.Hooks.
//
// A write runs: permission check; in one transaction, validation,
// BeforeWrite, database checks, the write, the version, BeforeCommit; after
// the outermost commit, AfterWrite and the Changed or MediaChanged event.
// Hooks run in the order of Config.Hooks.
type Hook struct {
	// Name says which hook this is in logs, errors and pannier:doctor. It
	// defaults to "hook N", N being its place in Config.Hooks from 1.
	Name string
	// Collection names the collection, "" for every collection,
	// access.Media for the media library or access.Submissions for the
	// forms' submissions (ADR 0034), which "" does not include.
	Collection string
	// Ops limits the hook to these operations, such as version.Published
	// and version.Unpublished. Empty means every operation.
	Ops []version.Op
	// BeforeWrite runs in the write's transaction, after validation. It
	// may change e.Values, which are validated again, or return an error
	// to stop the write: store.Invalid for a field error, store.Deny for a
	// refusal, store.Conflict for a clash with other records.
	BeforeWrite func(ctx context.Context, e *store.Event) error
	// BeforeCommit runs in the write's transaction once the record is
	// written and versioned, so e.Record has its ID and version. It may
	// write more with ctx, or stop the write with an error. Keep it fast:
	// the transaction waits for it.
	BeforeCommit func(ctx context.Context, e store.Event) error
	// AfterWrite runs after the outermost transaction commits, and not at
	// all when it rolls back. It cannot stop the write. event.Muted(ctx)
	// silences it, as in a seeder with WithoutEvents.
	AfterWrite func(ctx context.Context, e store.Event)
}

// hookOptions checks the hooks and returns them as store options.
func hookOptions(reg *schema.Registry, hooks []Hook) ([]store.Option, error) {
	options := make([]store.Option, 0, len(hooks))
	for i, h := range hooks {
		if h.Collection != "" && h.Collection != access.Media && h.Collection != access.Submissions && reg.Collection(h.Collection) == nil {
			return nil, fmt.Errorf("pannier: hook %d (%q) names the collection %q, which does not exist", i+1, h.Name, h.Collection)
		}
		options = append(options, store.WithHooks(h.Collection, store.Hooks{
			Name: h.Name, Ops: h.Ops,
			BeforeWrite: h.BeforeWrite, BeforeCommit: h.BeforeCommit, AfterWrite: h.AfterWrite,
		}))
	}
	return options, nil
}

// written carries a write to the listener that runs the AfterWrite hooks.
type written struct{ store.Event }

// afterWrites returns Pannier's own dispatcher for the AfterWrite hooks.
// Being Laravel Go's event dispatcher, it holds them until the outermost
// transaction commits, drops them on rollback, and is silenced by
// event.Muted; being Pannier's own, it works whether or not ctx carries an
// application, as when a program or a test calls the store directly.
func (g *Pannier) afterWrites() *event.Dispatcher {
	return event.New([]event.Listener{
		event.Listen(func(ctx context.Context, w written) error {
			g.store.RunAfterWrite(ctx, w.Event)
			return nil
		}),
		// A write to submissions goes to the webhooks' outbox inside its
		// transaction (ADR 0045).
		event.ListenAtDispatch(func(ctx context.Context, w written) error {
			return g.hooks.OutboxSubmission(ctx, w.Event)
		}),
	})
}

// dispatch is the store's dispatch function (store.WithDispatch). It runs
// inside the write's transaction, after the BeforeCommit hooks.
func (g *Pannier) dispatch(ctx context.Context, e store.Event) error {
	if err := g.after.Dispatch(ctx, written{e}); err != nil {
		return err
	}
	if !hasApp(ctx) {
		return nil
	}
	if e.Collection.Name == access.Submissions {
		return dispatchSubmitted(ctx, e)
	}
	if e.Collection.Name == access.Media {
		return event.Dispatch(ctx, MediaChanged{
			Op: e.Op, ID: e.ID, Version: e.Version, ChangesetID: e.ChangesetID, Actor: e.Principal,
			ChangedFields: e.Changed, Item: e.Record, Previous: e.Previous,
		})
	}
	return event.Dispatch(ctx, Changed{
		Op: e.Op, Collection: e.Collection.Name, ID: e.ID, Version: e.Version, ChangesetID: e.ChangesetID,
		Actor: e.Principal, ChangedFields: e.Changed, Record: e.Record, Previous: e.Previous,
		RestoredFrom: e.RestoredFrom, Schedule: e.Schedule, Release: e.Release,
	})
}

// dispatchFailures dispatches ScheduleFailed for each schedule that could
// not be carried out. A listener's error is reported, not returned: the
// schedules are already marked as failed.
func dispatchFailures(ctx context.Context, failed []store.Schedule) {
	if !hasApp(ctx) {
		return
	}
	for _, sc := range failed {
		if sc.Collection == store.ReleaseTable {
			continue // A release's failure is told through its own change (notifications.go).
		}
		e := ScheduleFailed{
			Collection: sc.Collection, ID: sc.RecordID, Action: sc.Action, Reason: sc.Error, Text: sc.Text,
			SetBy: access.Principal{Kind: sc.ActorKind, ID: sc.ActorID, Name: sc.ActorName},
		}
		if err := event.Dispatch(ctx, e); err != nil {
			laravel.Report(ctx, err)
		}
	}
}

// hasApp reports whether ctx carries a Laravel Go application, whose
// listeners Pannier's events go to. A program or test that calls the store
// with a plain database context has none.
func hasApp(ctx context.Context) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_ = config.From(ctx)
	return true
}

// Language returns the admin language of the person ctx acts for, a BCP 47
// tag such as "el" or "pt-PT" (ADR 0036): the language the admin shows
// them. A hook may use it to refuse in their language:
//
//	if pannier.Language(ctx) == "el" {
//		return store.Invalid("isbn", "Ο αριθμός ISBN δεν είναι έγκυρος.")
//	}
//	return store.Invalid("isbn", "This is not a valid ISBN.")
//
// It is "en" outside the admin: for the REST API, whose messages stay
// English, and for jobs, commands and the local API.
func Language(ctx context.Context) string {
	return i18n.LanguageOf(ctx)
}
