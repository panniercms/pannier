package pannier_test

import (
	"bytes"
	"errors"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// A seed's imported calendar without an address (ADR 0055, section 4): a
// site's own seed cannot hold a booking site's address, whose token is a
// secret. It is made with none, keeps its seeded events, is never fetched,
// and Calendar sync offers to give it its address.
func TestSeededCalendarWithoutAddress(t *testing.T) {
	files := fstest.MapFS{
		"seed.json": {Data: []byte(`{"format": 1, "name": "harbour", "order": ["cabins"],
  "calendars": [{"handle": "seaways", "collection": "sailings", "lane": "fore", "name": "Seaways",
                 "events": [{"start": "+2d", "end": "+4d"}]}]}`)},
		"content/cabins.json": {Data: []byte(`[{"_handle": "fore", "name": "Fore"}]`)},
	}
	client, g := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Seeds = []pannier.Seed{{Name: "harbour", Files: files, Own: true}}
	}, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputContains("1 imported calendar")

	ov, err := g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	if err != nil || len(ov.Imports) != 1 {
		t.Fatalf("imports = %+v, %v", ov.Imports, err)
	}
	im := ov.Imports[0]
	if im.HasAddress() || im.URLMasked != "" || im.Events != 1 {
		t.Fatalf("seeded = %+v", im)
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 {
		t.Fatalf("blocks = %+v, want the seeded event", got)
	}

	// Never fetched: not by the scheduler, even when due, nor by hand.
	if err := g.CalendarService().FetchAll(f.ctx); err != nil {
		t.Fatal(err)
	}
	_, err = g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", im.ID)
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || len(invalid.Errors.Messages("url")) == 0 {
		t.Fatalf("fetch now = %v, want a refusal on url", err)
	}
	ov, _ = g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	// The seed's copy is as it was: no fetch claimed it.
	if r := ov.Imports[0]; !r.FetchedAt.Equal(*im.FetchedAt) || r.Generation != im.Generation || r.Error != nil || r.FailingSince != nil || r.Events != 1 || srv.calls.Load() != 0 {
		t.Fatalf("after the fetches = %+v, %d calls", r, srv.calls.Load())
	}

	// Calendar sync shows its state; doctor counts it, and warns in
	// production; its empty address is not an unreadable one.
	f.admin.Get(f.base).AssertOK().AssertProp("imports.0.hasAddress", false).AssertProp("imports.0.name", "Seaways")
	doctorSays(t, g, f.ctx, "calendar addresses: 1 imported calendar has no address yet, so it is not fetched: Seaways")
	prod := &config.Config{}
	prod.App.Env = config.Production
	var warned bool
	for _, r := range g.CheckCalendars(&doctor.Env{Ctx: f.ctx, DB: db.From(f.ctx), Wait: 5 * time.Second, Config: prod}) {
		if r.Name == "calendar addresses" && r.Status == doctor.StatusWarn {
			warned = true
		}
		if r.Status == doctor.StatusFail {
			t.Errorf("doctor fails: %+v", r)
		}
	}
	if !warned {
		t.Error("doctor does not warn in production")
	}

	// A second run keeps it.
	client.Command("pannier:seed").AssertSuccessful().AssertErrorOutputContains("kept as they are: 1 imported calendar")

	// Give its address: saved, a version, and fetched once.
	f.admin.From(f.base).PatchJSON(f.base+"/imports/"+im.ID, map[string]any{"name": "Seaways", "url": ""}).
		AssertStatus(http.StatusUnprocessableEntity)
	if srv.calls.Load() != 0 {
		t.Fatal("fetched without an address")
	}
	f.admin.From(f.base).PatchJSON(f.base+"/imports/"+im.ID, map[string]any{"name": "Seaways", "url": "https://example.com/seaways.ics"}).
		AssertRedirect(f.base)
	ov, _ = g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	if r := ov.Imports[0]; !r.HasAddress() || r.URLMasked != "https://example.com/…" || r.Error != nil || srv.calls.Load() != 1 {
		t.Fatalf("after giving its address = %+v, %d calls", r, srv.calls.Load())
	}
	vs, err := version.List(f.ctx, access.CalendarImports, im.ID)
	if err != nil || len(vs) != 2 || vs[0].Op != version.Updated || vs[0].Snapshot["url"] != "https://example.com/…" {
		t.Fatalf("versions = %+v, %v", vs, err)
	}
	if names, err := calendar.WithoutAddress(f.ctx); err != nil || len(names) != 0 {
		t.Fatalf("without an address = %v, %v", names, err)
	}

	// Seeding again keeps the address someone gave, even once the seed's
	// own entry has changed.
	check := func(when string) {
		t.Helper()
		client.Command("pannier:seed").AssertSuccessful()
		ov, err := g.CalendarService().Overview(f.ctx, f.sys, "sailings")
		if err != nil || len(ov.Imports) != 1 || !ov.Imports[0].HasAddress() || ov.Imports[0].URLMasked != "https://example.com/…" {
			t.Fatalf("%s: imports = %+v, %v", when, ov.Imports, err)
		}
	}
	check("the same seed")
	files["seed.json"].Data = bytes.Replace(files["seed.json"].Data, []byte(`"end": "+4d"`), []byte(`"end": "+5d"`), 1)
	check("a changed seed")
}

// An own seed's --forget keeps its imported calendars, which are the
// site's, with its other records; a starter's removes them.
func TestOwnSeedForgetKeepsItsCalendars(t *testing.T) {
	files := fstest.MapFS{
		"seed.json": {Data: []byte(`{"format": 1, "name": "harbour", "order": ["cabins"],
  "calendars": [{"handle": "seaways", "collection": "sailings", "lane": "fore", "name": "Seaways"}]}`)},
		"content/cabins.json": {Data: []byte(`[{"_handle": "fore", "name": "Fore"}]`)},
	}
	client, _ := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Seeds = []pannier.Seed{{Name: "harbour", Files: files, Own: true}}
	}, laravel.Options{}, nil)
	client.Command("pannier:seed").AssertSuccessful()
	client.Command("pannier:seed --forget").AssertSuccessful().
		AssertErrorOutputContains("Forgot 2 records of the harbour seed.").AssertErrorOutputMissing("Removed")
	if names, err := calendar.WithoutAddress(client.Context()); err != nil || len(names) != 1 {
		t.Fatalf("calendars after --forget = %v, %v", names, err)
	}
}
