package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// A field set by actions (schema.SetByActions, ADR 0050): a person's
// write through the admin, the REST API or an agent may not change it; an
// action's run and the application's own code may, and a copy starts at
// the default.
func TestFieldsSetByActions(t *testing.T) {
	cs := dataCollections()
	bookings := cs[1]
	bookings.Rules = nil // a copy keeps its room and nights
	bookings.Fields[4] = schema.Select("status", []string{"held", "confirmed", "cancelled"},
		schema.Default("held"), schema.Required, schema.SetByActions)
	ctx, s := setupWith(t, cs, nil)
	room, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	via := func(v audit.Via) context.Context { return audit.WithOrigin(ctx, audit.Origin{Via: v}) }
	const want = "The status changes only through the actions that set it, such as those beside Save. Run one of them instead."

	for _, v := range []audit.Via{audit.Admin, audit.API, audit.Agent} {
		// A new record takes the default; another value is refused.
		in := booking(room["id"].(string), "2026-05-01", "2026-05-02")
		in["status"] = "confirmed"
		_, err := s.Create(via(v), admin, "bookings", in)
		if got := fieldError(t, err, "status"); got[0] != want {
			t.Fatalf("%s: got %q", v, got[0])
		}
	}
	in := booking(room["id"].(string), "2026-05-01", "2026-05-02")
	in["status"] = "held"
	b, err := s.Create(via(audit.Admin), admin, "bookings", in)
	if err != nil {
		t.Fatal(err)
	}
	id := b["id"].(string)
	// An edit may send it back unchanged, not change it.
	if _, err := s.Update(via(audit.Admin), admin, "bookings", id, map[string]any{"status": "held", "guests": 2}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(via(audit.API), admin, "bookings", id, map[string]any{"status": "cancelled"})
	fieldError(t, err, "status")

	// An action's run, and the application's own code, may.
	acted, err := s.Update(audit.WithOrigin(ctx, audit.Origin{Via: audit.Action, ActionID: "inn.confirm"}), admin, "bookings", id,
		map[string]any{"status": "confirmed"})
	if err != nil || acted["status"] != "confirmed" {
		t.Fatalf("got %v, %v", acted, err)
	}
	if _, err := s.Update(via(audit.Local), admin, "bookings", id, map[string]any{"guests": 1}); err != nil {
		t.Fatal(err)
	}

	// A copy starts where a new booking does.
	copies, err := s.Duplicate(via(audit.Admin), admin, "bookings", id, store.DuplicateOptions{})
	if err != nil {
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			t.Fatalf("%v", invalid.Errors)
		}
		t.Fatal(err)
	}
	if copies[0]["status"] != "held" {
		t.Fatalf("copy has status %v", copies[0]["status"])
	}
	// And a reference of its own: Pannier numbers it, as any new booking.
	if ref, _ := copies[0]["reference"].(string); ref == "" || ref == b["reference"] {
		t.Fatalf("copy has reference %v", copies[0]["reference"])
	}
}

// A field set by the application's code (schema.SetByCode, ADR 0050): a
// person's write through the admin, the REST API or an agent may not set
// it, while a hook fills it in on every write, also on a copy.
func TestFieldsSetByCode(t *testing.T) {
	cs := dataCollections()
	bookings := cs[1]
	bookings.Rules = nil // a copy keeps its room and nights
	bookings.Fields = append(bookings.Fields, schema.Integer("total", schema.SetByCode))
	fill := store.WithHooks("bookings", store.Hooks{BeforeWrite: func(_ context.Context, e *store.Event) error {
		if g, ok := e.Values["guests"].(int64); ok {
			e.Values["total"] = g * 100
		} else if e.Op == "created" {
			e.Values["total"] = int64(100)
		}
		return nil
	}})
	ctx, s := setupWith(t, cs, []store.Option{fill})
	room, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	via := func(v audit.Via) context.Context { return audit.WithOrigin(ctx, audit.Origin{Via: v}) }
	const want = "The total is worked out by the application and cannot be set."

	for _, v := range []audit.Via{audit.Admin, audit.API, audit.Agent} {
		in := booking(room["id"].(string), "2026-05-01", "2026-05-02")
		in["total"] = 5
		_, err := s.Create(via(v), admin, "bookings", in)
		if got := fieldError(t, err, "total"); got[0] != want {
			t.Fatalf("%s: got %q", v, got[0])
		}
	}
	// Left out, or sent empty as a new form sends it, the hook fills it.
	in := booking(room["id"].(string), "2026-05-01", "2026-05-02")
	in["total"], in["guests"] = nil, 2
	b, err := s.Create(via(audit.Admin), admin, "bookings", in)
	if err != nil {
		t.Fatal(err)
	}
	if b["total"] != int64(200) {
		t.Fatalf("total %v (%T)", b["total"], b["total"])
	}
	id := b["id"].(string)
	// An edit may send the stored value back, and the hook still works it
	// out again; another value is refused.
	up, err := s.Update(via(audit.Admin), admin, "bookings", id, map[string]any{"total": 200, "guests": 3})
	if err != nil || up["total"] != int64(300) {
		t.Fatalf("got %v, %v", up["total"], err)
	}
	_, err = s.Update(via(audit.API), admin, "bookings", id, map[string]any{"total": 1})
	fieldError(t, err, "total")
	_, err = s.Update(via(audit.Agent), admin, "bookings", id, map[string]any{"total": nil})
	fieldError(t, err, "total")

	// The application's own code may set it.
	if got, err := s.Update(via(audit.Local), admin, "bookings", id, map[string]any{"total": 1}); err != nil || got["total"] != int64(1) {
		t.Fatalf("got %v, %v", got, err)
	}

	// A copy starts empty, and the hook fills it in.
	copies, err := s.Duplicate(via(audit.Admin), admin, "bookings", id, store.DuplicateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if copies[0]["total"] != int64(300) {
		t.Fatalf("copy has total %v", copies[0]["total"])
	}
}
