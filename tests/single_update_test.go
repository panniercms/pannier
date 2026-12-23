package tests

import (
	"errors"
	"strings"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// SingleQuery.Update writes a single's record as Query.Update does (ADR
// 0055, section 5).
func TestSingleQueryUpdate(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withLocales(cfg)
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "site", Single: true, Drafts: true, Fields: []*schema.Field{
			schema.Text("name", schema.Required),
			schema.Text("tagline", schema.Localized),
			schema.Integer("rooms"),
		}})
	}, nil)
	ctx := client.Context()
	system := cms.System("Test")

	// Before the record exists.
	if _, err := system.Single("site").Update(ctx, map[string]any{"name": "Kea"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("before the record exists: %v", err)
	}
	created, err := system.Collection("site").Create(ctx, map[string]any{"name": "Kea", "tagline": "Islands"})
	if err != nil {
		t.Fatal(err)
	}
	id := created["id"].(string)

	// The default locale, on a working copy never published.
	rec, err := system.Single("site").Update(ctx, map[string]any{"tagline": "Islands and sea"})
	if err != nil || rec["id"] != id || rec["tagline"] != "Islands and sea" || rec["_version"] != int64(2) {
		t.Fatalf("default locale: %v, %v", rec, err)
	}
	// Another locale.
	rec, err = system.Single("site").Locale("de").Update(ctx, map[string]any{"tagline": "Inseln"})
	if err != nil || rec["tagline"] != "Inseln" || rec["_locale"] != "de" {
		t.Fatalf("de: %v, %v", rec, err)
	}
	draft, err := system.Single("site").Draft(true).Get(ctx)
	if err != nil || draft["tagline"] != "Islands and sea" {
		t.Fatalf("the default locale after de: %v, %v", draft, err)
	}

	// Each update is a version.
	history, err := engine.Store(cms).History(ctx, access.SystemPrincipal("test"), "site", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || history[0].Op != version.Updated || history[0].ActorName != "Test" {
		t.Fatalf("history = %+v", history)
	}

	// Validation, as Query.Update.
	_, err = system.Single("site").Update(ctx, map[string]any{"rooms": "many"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || invalid.Errors.Messages("rooms") == nil {
		t.Fatalf("invalid: %v", err)
	}

	// A reader that may not write gets Query.Update's error.
	_, err = cms.Site().Single("site").Update(ctx, map[string]any{"name": "Spam"})
	denied(t, err, "cannot write")
	client.Command("pannier:role reader --label Reader --allow *=read,preview").AssertSuccessful()
	reader := cms.As(access.Principal{Kind: access.Token, ID: "t1", Name: "Feed token", Role: "reader"})
	_, want := reader.Collection("site").Update(ctx, id, map[string]any{"name": "Spam"})
	_, err = reader.Single("site").Update(ctx, map[string]any{"name": "Spam"})
	if err == nil || want == nil || err.Error() != want.Error() {
		t.Fatalf("reader: %v, want %v", err, want)
	}

	// A collection that is not single.
	_, err = system.Single("pages").Update(ctx, map[string]any{"rank": 2})
	if err == nil || !strings.Contains(err.Error(), "not a single collection") {
		t.Fatalf("not single: %v", err)
	}
}
