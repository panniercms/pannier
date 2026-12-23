package store_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Data collections (ADR 0050, phase 1): a guesthouse's rooms, and its
// bookings with a reference from a sequence and a rule against double
// bookings of a room.

func dataCollections(rules ...schema.WriteRule) []*schema.Collection {
	if rules == nil {
		rules = []schema.WriteRule{schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled")))}
	}
	return []*schema.Collection{
		{Name: "rooms", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{
			Name: "bookings", Singular: "Booking", Kind: schema.Data, TitleField: "reference",
			Fields: []*schema.Field{
				schema.Sequence("reference", "BK-{yyyy}-{n:4}"),
				schema.Relation("room", "rooms", schema.Required),
				schema.Date("check_in", schema.Required, schema.Indexed),
				schema.Date("check_out", schema.Required, schema.Indexed),
				schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("held")),
				schema.Text("guest_name", schema.Required),
				schema.Integer("guests"),
			},
			Rules: rules,
		},
	}
}

func setupData(t *testing.T, options ...store.Option) (context.Context, *store.Store, string) {
	t.Helper()
	ctx, s := setupWith(t, dataCollections(), options)
	room, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	return ctx, s, room["id"].(string)
}

func booking(room, in, out string) map[string]any {
	return map[string]any{"room": room, "check_in": in, "check_out": out, "guest_name": "Ada"}
}

// fieldError returns the messages err holds for field, or fails.
func fieldError(t *testing.T, err error, field string) []string {
	t.Helper()
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v, want a validation error", err)
	}
	got := invalid.Errors.Messages(field)
	if len(got) == 0 {
		t.Fatalf("no error on %s: %v", field, invalid.Errors)
	}
	return got
}

func TestNoOverlapRefusesADoubleBooking(t *testing.T) {
	ctx, s, room := setupData(t)
	first, err := s.Create(ctx, admin, "bookings", booking(room, "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(ctx, admin, "bookings", booking(room, "2026-05-14", "2026-05-16"))
	want := fmt.Sprintf("Room 3 is already taken from 2026-05-12 to 2026-05-15 by %s.", first["reference"])
	if got := fieldError(t, err, "check_in"); got[0] != want {
		t.Fatalf("got %q, want %q", got[0], want)
	}

	// Ranges end before their end: arriving the day the other leaves is fine.
	if _, err := s.Create(ctx, admin, "bookings", booking(room, "2026-05-15", "2026-05-17")); err != nil {
		t.Fatalf("adjacent stay refused: %v", err)
	}
	// A cancelled booking is left out, both ways.
	cancelled := booking(room, "2026-05-13", "2026-05-14")
	cancelled["status"] = "cancelled"
	if _, err := s.Create(ctx, admin, "bookings", cancelled); err != nil {
		t.Fatalf("cancelled booking refused: %v", err)
	}
	if _, err := s.Update(ctx, admin, "bookings", first["id"].(string), map[string]any{"status": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	again, err := s.Create(ctx, admin, "bookings", booking(room, "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatalf("stay over a cancelled one refused: %v", err)
	}
	// Bringing the cancelled booking back now overlaps.
	_, err = s.Update(ctx, admin, "bookings", first["id"].(string), map[string]any{"status": "confirmed"})
	if got := fieldError(t, err, "check_in"); !strings.Contains(got[0], again["reference"].(string)) {
		t.Fatalf("got %q", got[0])
	}
	// Another room is free.
	other, _ := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 4"})
	if _, err := s.Create(ctx, admin, "bookings", booking(other["id"].(string), "2026-05-12", "2026-05-15")); err != nil {
		t.Fatal(err)
	}
	// An update that does not touch the range or the room is not checked.
	if _, err := s.Update(ctx, admin, "bookings", again["id"].(string), map[string]any{"guest_name": "Grace"}); err != nil {
		t.Fatal(err)
	}
	// An end on or before the start is refused on the end.
	_, err = s.Create(ctx, admin, "bookings", booking(room, "2026-06-02", "2026-06-02"))
	if got := fieldError(t, err, "check_out"); got[0] != "Check out must be after the check in." {
		t.Fatalf("got %q", got[0])
	}
}

// A plain value as the group: the rule locks it with an advisory lock on
// PostgreSQL.
func TestNoOverlapOnAPlainGroup(t *testing.T) {
	shifts := &schema.Collection{
		Name: "shifts", Kind: schema.Data,
		Fields: []*schema.Field{
			schema.Text("person", schema.Required),
			schema.DateTime("starts_at", schema.Required),
			schema.DateTime("ends_at", schema.Required),
		},
		Rules: []schema.WriteRule{schema.NoOverlap("person", "starts_at", "ends_at")},
	}
	ctx, s := setup(t, shifts)
	if _, err := s.Create(ctx, admin, "shifts", map[string]any{"person": "Ada", "starts_at": "2026-05-12T09:00:00Z", "ends_at": "2026-05-12T17:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Create(ctx, admin, "shifts", map[string]any{"person": "Ada", "starts_at": "2026-05-12T16:00:00+02:00", "ends_at": "2026-05-12T20:00:00Z"})
	if got := fieldError(t, err, "starts_at"); got[0] != "Ada is already taken from 2026-05-12T09:00:00Z to 2026-05-12T17:00:00Z by Ada." {
		t.Fatalf("got %q", got[0])
	}
	if _, err := s.Create(ctx, admin, "shifts", map[string]any{"person": "Grace", "starts_at": "2026-05-12T16:00:00Z", "ends_at": "2026-05-12T20:00:00Z"}); err != nil {
		t.Fatal(err)
	}
}

// Two bookings of the same room at the same moment: exactly one commits,
// the others are a field error. A hook holds each write open after its
// insert, so without the lock on the room every write would check before
// another commits. The collection has no sequence, whose counter would
// put the creates in a row by itself.
func TestNoOverlapRefusesConcurrentBookings(t *testing.T) {
	slow := store.WithHooks("bookings", store.Hooks{BeforeCommit: func(ctx context.Context, e store.Event) error {
		time.Sleep(30 * time.Millisecond)
		return nil
	}})
	cs := dataCollections()
	cs[1].Fields = cs[1].Fields[1:]
	cs[1].TitleField = "guest_name"
	ctx, s := setupWith(t, cs, []store.Option{slow})
	r, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	room := r["id"].(string)
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, errs[i] = s.Create(ctx, admin, "bookings", booking(room, "2026-07-01", fmt.Sprintf("2026-07-%02d", 3+i)))
		})
	}
	wg.Wait()
	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		if got := fieldError(t, err, "check_in"); !strings.HasPrefix(got[0], "Room 3 is already taken from 2026-07-01") {
			t.Fatalf("got %q", got[0])
		}
	}
	page, _ := s.List(ctx, admin, "bookings", store.ListOptions{})
	if created != 1 || page.Total != 1 {
		t.Fatalf("created %d, total %d", created, page.Total)
	}
}

// The same for a plain value as the group, which an advisory lock guards
// on PostgreSQL.
func TestNoOverlapOnAPlainGroupAtTheSameMoment(t *testing.T) {
	slow := store.WithHooks("shifts", store.Hooks{BeforeCommit: func(ctx context.Context, e store.Event) error {
		time.Sleep(30 * time.Millisecond)
		return nil
	}})
	ctx, s := setupWith(t, []*schema.Collection{{
		Name: "shifts", Kind: schema.Data,
		Fields: []*schema.Field{
			schema.Text("person", schema.Required),
			schema.Integer("starts", schema.Required),
			schema.Integer("ends", schema.Required),
		},
		Rules: []schema.WriteRule{schema.NoOverlap("person", "starts", "ends")},
	}}, []store.Option{slow})
	const n = 5
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, errs[i] = s.Create(ctx, admin, "shifts", map[string]any{"person": "Ada", "starts": 9, "ends": 12 + i})
		})
	}
	wg.Wait()
	created := 0
	for _, err := range errs {
		if err == nil {
			created++
		} else {
			fieldError(t, err, "starts")
		}
	}
	if created != 1 {
		t.Fatalf("created %d", created)
	}
}

func TestChangesOnlyHistory(t *testing.T) {
	ctx, s, room := setupData(t)
	b, err := s.Create(ctx, admin, "bookings", booking(room, "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	id := b["id"].(string)
	if _, err := s.Update(ctx, editor, "bookings", id, map[string]any{"status": "confirmed", "guests": 2}); err != nil {
		t.Fatal(err)
	}
	history, err := s.History(ctx, admin, "bookings", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("got %d versions", len(history))
	}
	latest := history[0]
	if latest.Snapshot != nil || strings.Join(latest.Changed, ",") != "guests,status" || latest.ActorName != "Grace" || latest.Op != version.Updated {
		t.Fatalf("got %+v", latest)
	}
	if created := history[1]; created.Snapshot != nil || !strings.Contains(strings.Join(created.Changed, ","), "reference") {
		t.Fatalf("got %+v", created)
	}

	_, err = s.Restore(ctx, admin, "bookings", id, 1)
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || conflict.Message != "Version 1 keeps who changed which fields and when, not their values, so it cannot be opened, compared or restored." {
		t.Fatalf("got %v", err)
	}
	if _, err := s.GetVersion(ctx, admin, "bookings", id, 1); !errors.As(err, &conflict) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.GetAt(ctx, admin, "bookings", id, time.Now()); !errors.As(err, &conflict) {
		t.Fatalf("got %v", err)
	}

	// A delete is recorded too, without the values; it cannot be undone.
	if err := s.Delete(ctx, admin, "bookings", id); err != nil {
		t.Fatal(err)
	}
	history, _ = s.History(ctx, admin, "bookings", id)
	if history[0].Op != version.Deleted || history[0].Snapshot != nil {
		t.Fatalf("got %+v", history[0])
	}
	if _, err := s.Restore(ctx, admin, "bookings", id, 2); !errors.As(err, &conflict) {
		t.Fatalf("got %v", err)
	}
	// The row in the table holds JSON null, not the values.
	var rows []struct {
		Snapshot *string `db:"snapshot"`
	}
	if err := db.Table(version.Table).Select("snapshot").WhereEq("subject_id", id).GetInto(ctx, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Snapshot != nil && *r.Snapshot != "null" {
			t.Fatalf("a version holds %s", *r.Snapshot)
		}
	}
}

func TestDataCollectionWithFullHistory(t *testing.T) {
	cs := dataCollections()
	cs[1].History = schema.FullHistory
	ctx, s := setup(t, cs...)
	room, _ := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	b, err := s.Create(ctx, admin, "bookings", booking(room["id"].(string), "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	id := b["id"].(string)
	if _, err := s.Update(ctx, admin, "bookings", id, map[string]any{"guests": 3}); err != nil {
		t.Fatal(err)
	}
	restored, err := s.Restore(ctx, admin, "bookings", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if restored["guests"] != nil || restored["reference"] != b["reference"] {
		t.Fatalf("got %v", restored)
	}
	// A deleted booking comes back with its reference.
	if err := s.Delete(ctx, admin, "bookings", id); err != nil {
		t.Fatal(err)
	}
	back, err := s.Restore(ctx, admin, "bookings", id, 3)
	if err != nil {
		t.Fatal(err)
	}
	if back["reference"] != b["reference"] {
		t.Fatalf("got %v, want %v", back["reference"], b["reference"])
	}
}

func TestSequenceNumbersRecords(t *testing.T) {
	ctx, s, room := setupData(t)
	year := strconv.Itoa(time.Now().UTC().Year())
	var refs []string
	for i := range 3 {
		b, err := s.Create(ctx, admin, "bookings", booking(room, fmt.Sprintf("2026-08-%02d", 1+2*i), fmt.Sprintf("2026-08-%02d", 2+2*i)))
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, b["reference"].(string))
	}
	if strings.Join(refs, " ") != fmt.Sprintf("BK-%[1]s-0001 BK-%[1]s-0002 BK-%[1]s-0003", year) {
		t.Fatalf("got %v", refs)
	}
	// A refused create gives its number back.
	if _, err := s.Create(ctx, admin, "bookings", booking(room, "2026-08-01", "2026-08-02")); err == nil {
		t.Fatal("overlap allowed")
	}
	// A deleted record keeps its number: the next is not reused.
	page, _ := s.List(ctx, admin, "bookings", store.ListOptions{Sort: "reference"})
	if err := s.Delete(ctx, admin, "bookings", page.Items[2]["id"].(string)); err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(ctx, admin, "bookings", booking(room, "2026-09-01", "2026-09-02"))
	if err != nil {
		t.Fatal(err)
	}
	if b["reference"] != fmt.Sprintf("BK-%s-0004", year) {
		t.Fatalf("got %v", b["reference"])
	}

	// Input may not set it, nor change it.
	in := booking(room, "2026-10-01", "2026-10-02")
	in["reference"] = "BK-1"
	_, err = s.Create(ctx, admin, "bookings", in)
	if got := fieldError(t, err, "reference"); got[0] != "The reference is filled in automatically and cannot be set." {
		t.Fatalf("got %q", got[0])
	}
	_, err = s.Update(ctx, admin, "bookings", b["id"].(string), map[string]any{"reference": "BK-1"})
	fieldError(t, err, "reference")
	// Sending it back unchanged, or empty on a create, is fine.
	if _, err := s.Update(ctx, admin, "bookings", b["id"].(string), map[string]any{"reference": b["reference"], "guests": 1}); err != nil {
		t.Fatal(err)
	}
	in["reference"] = ""
	if _, err := s.Create(ctx, admin, "bookings", in); err != nil {
		t.Fatal(err)
	}
}

// Sequence values stay unique when creates run at the same moment; a
// refused one may leave a gap.
func TestSequenceUnderConcurrency(t *testing.T) {
	ctx, s := setup(t, &schema.Collection{
		Name: "orders", Kind: schema.Data,
		Fields: []*schema.Field{schema.Sequence("number", "{n}"), schema.Text("note")},
		Rules: []schema.WriteRule{schema.CheckFunc("refuse some", func(ctx context.Context, row schema.Row) error {
			if row.Values["note"] == "refuse" {
				return store.Invalid("note", "No.")
			}
			return nil
		})},
	})
	const n = 12
	numbers := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			note := "ok"
			if i%4 == 3 {
				note = "refuse"
			}
			r, err := s.Create(ctx, admin, "orders", map[string]any{"note": note})
			errs[i] = err
			if err == nil {
				numbers[i] = r["number"].(string)
			}
		})
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, num := range numbers {
		if i%4 == 3 {
			if errs[i] == nil {
				t.Fatalf("create %d was not refused", i)
			}
			continue
		}
		if errs[i] != nil {
			t.Fatalf("create %d: %v", i, errs[i])
		}
		if seen[num] {
			t.Fatalf("number %s given twice: %v", num, numbers)
		}
		seen[num] = true
		if v, err := strconv.Atoi(num); err != nil || v < 1 || v > n {
			t.Fatalf("number %q", num)
		}
	}
	if len(seen) != n-n/4 {
		t.Fatalf("got %d numbers", len(seen))
	}
}

func TestCheckFuncRule(t *testing.T) {
	var saw schema.Row
	ctx, s := setup(t, dataCollections(schema.CheckFunc("guests fit the room", func(ctx context.Context, row schema.Row) error {
		saw = row
		// Queries join the write's transaction: the record's room exists.
		n, err := db.Table("rooms").WhereEq("id", row.Values["room"]).Count(ctx)
		if err != nil || n != 1 {
			return fmt.Errorf("room not found: %w", err)
		}
		if g, _ := row.Values["guests"].(int64); g > 2 {
			return store.Invalid("guests", "Room 3 sleeps two.")
		}
		if row.Values["guest_name"] == "boom" {
			return errors.New("boom")
		}
		return nil
	}))...)
	room, _ := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	b, err := s.Create(ctx, admin, "bookings", booking(room["id"].(string), "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	if saw.Mode != schema.Create || saw.ID != "" || saw.Previous != nil {
		t.Fatalf("got %+v", saw)
	}
	// An update sees the stored values with the change applied.
	_, err = s.Update(ctx, admin, "bookings", b["id"].(string), map[string]any{"guests": 3})
	if got := fieldError(t, err, "guests"); got[0] != "Room 3 sleeps two." {
		t.Fatalf("got %q", got[0])
	}
	if saw.Mode != schema.Update || saw.ID != b["id"] || saw.Values["guest_name"] != "Ada" || strings.Join(saw.Changed, ",") != "guests" || saw.Previous["guests"] != nil {
		t.Fatalf("got %+v", saw)
	}
	_, err = s.Update(ctx, admin, "bookings", b["id"].(string), map[string]any{"guest_name": "boom"})
	var ruleErr *store.RuleError
	if !errors.As(err, &ruleErr) || ruleErr.Rule != "guests fit the room" {
		t.Fatalf("got %v", err)
	}
}

func TestIdempotentCreates(t *testing.T) {
	ctx, s, room := setupData(t)
	system := access.SystemPrincipal("Booking page")
	opts := store.CreateOptions{IdempotencyKey: "form-7f3c"}
	first, err := s.CreateWith(ctx, system, "bookings", "", booking(room, "2026-05-12", "2026-05-15"), opts)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.CreateWith(ctx, system, "bookings", "", booking(room, "2026-05-12", "2026-05-15"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if again["id"] != first["id"] || again["reference"] != first["reference"] {
		t.Fatalf("got %v, want %v", again["id"], first["id"])
	}
	// The same key with other values is refused, so it reads nothing.
	_, err = s.CreateWith(ctx, system, "bookings", "", booking(room, "2026-06-12", "2026-06-15"), opts)
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("got %v", err)
	}
	page, _ := s.List(ctx, admin, "bookings", store.ListOptions{})
	if page.Total != 1 {
		t.Fatalf("got %d bookings", page.Total)
	}
	// Once the record is deleted, the key makes a new one.
	if err := s.Delete(ctx, admin, "bookings", first["id"].(string)); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.CreateWith(ctx, system, "bookings", "", booking(room, "2026-05-12", "2026-05-15"), opts)
	if err != nil || fresh["id"] == first["id"] {
		t.Fatalf("got %v, %v", fresh, err)
	}
	if n, err := store.PruneIdempotency(ctx); err != nil || n != 0 {
		t.Fatalf("pruned %d, %v", n, err)
	}
}

// The same form sent several times at once makes one booking, which every
// send gets back.
func TestIdempotentCreatesAtTheSameMoment(t *testing.T) {
	slow := store.WithHooks("bookings", store.Hooks{BeforeWrite: func(ctx context.Context, e *store.Event) error {
		time.Sleep(20 * time.Millisecond)
		return nil
	}})
	ctx, s, room := setupData(t, slow)
	system := access.SystemPrincipal("Booking page")
	const n = 5
	ids := make([]any, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			r, err := s.CreateWith(ctx, system, "bookings", "", booking(room, "2026-05-12", "2026-05-15"), store.CreateOptions{IdempotencyKey: "same"})
			errs[i] = err
			if err == nil {
				ids[i] = r["id"]
			}
		})
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("send %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("got ids %v", ids)
		}
	}
	page, _ := s.List(ctx, admin, "bookings", store.ListOptions{})
	if page.Total != 1 {
		t.Fatalf("got %d bookings", page.Total)
	}
}

func TestOwnerOnSystemCreates(t *testing.T) {
	ctx, s, room := setupData(t)
	guest := "0190c3f2-6f2b-7c3e-9a51-3b2f1c0d4e5f"
	b, err := s.CreateWith(ctx, access.SystemPrincipal("Booking page"), "bookings", "", booking(room, "2026-05-12", "2026-05-15"), store.CreateOptions{Owner: guest})
	if err != nil {
		t.Fatal(err)
	}
	if b[schema.OwnerKey] != access.OwnerRef(guest) {
		t.Fatalf("got owner %v", b[schema.OwnerKey])
	}
	// Without it the system owns nothing.
	other, err := s.CreateWith(ctx, access.SystemPrincipal("Booking page"), "bookings", "", booking(room, "2026-06-12", "2026-06-15"), store.CreateOptions{})
	if err != nil || other[schema.OwnerKey] != nil {
		t.Fatalf("got %v, %v", other[schema.OwnerKey], err)
	}
	// Naming the owner twice is a mistake.
	in := booking(room, "2026-07-12", "2026-07-15")
	in[schema.OwnerKey] = guest
	_, err = s.CreateWith(ctx, access.SystemPrincipal("Booking page"), "bookings", "", in, store.CreateOptions{Owner: guest})
	fieldError(t, err, schema.OwnerKey)
}

func TestDataCollectionsHaveNoComments(t *testing.T) {
	ctx, s, _ := setupData(t)
	if d := s.CommentDecision(ctx, admin, "bookings"); d.Allowed {
		t.Fatal("comments allowed on a data collection")
	}
	if d := s.CommentDecision(ctx, admin, "rooms"); !d.Allowed {
		t.Fatalf("comments refused on content: %v", d.Reason)
	}
}

func TestWebhookViewOfAChangesOnlyVersion(t *testing.T) {
	ctx, s, room := setupData(t)
	b, err := s.Create(ctx, admin, "bookings", booking(room, "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.ViewForWebhook(ctx, access.SystemPrincipal("Webhook"), "bookings", b["id"].(string), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if view.Record["reference"] != b["reference"] || view.Record["guest_name"] != "Ada" {
		t.Fatalf("got %v", view.Record)
	}
}

// A NoOverlap refusal names the record in the way and the group only to a
// writer who may read them; anyone else learns that the room is taken.
func TestNoOverlapNamesOnlyWhatTheWriterReads(t *testing.T) {
	perms := func(bookings ...access.Action) map[string][]access.Action {
		return map[string][]access.Action{"bookings": bookings, "rooms": {access.Read}}
	}
	roles := append(access.DefaultRoles(),
		access.RoleDef{Name: "desk", Label: "Desk", Permissions: perms(access.Read, access.Create, access.Update)},
		access.RoleDef{Name: "own", Label: "Own", Permissions: perms(access.Create, access.Own(access.Read), access.Own(access.Update))},
		access.RoleDef{Name: "noref", Label: "No reference", Permissions: perms(access.Read, access.Create, access.Update),
			Fields: map[string]access.FieldRules{"bookings": {"reference": access.FieldHidden}}},
		access.RoleDef{Name: "norooms", Label: "No rooms", Permissions: map[string][]access.Action{"bookings": {access.Read, access.Create}}},
	)
	ctx, s := setupWith(t, dataCollections(), []store.Option{store.WithAuthorizer(access.NewPolicy(roles...))})
	room, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Create(ctx, admin, "bookings", booking(room["id"].(string), "2026-05-12", "2026-05-15"))
	if err != nil {
		t.Fatal(err)
	}
	named := fmt.Sprintf("Room 3 is already taken from 2026-05-12 to 2026-05-15 by %s.", first["reference"])
	const neutral = "Room is already taken for these dates."
	for _, tc := range []struct{ role, want string }{
		{"desk", named}, {"own", neutral}, {"noref", neutral}, {"norooms", neutral},
	} {
		p := access.Principal{Kind: access.User, ID: "01938a00-0000-7000-8000-0000000000d1", Name: "Desk", Role: access.Role(tc.role)}
		_, err := s.Create(ctx, p, "bookings", booking(room["id"].(string), "2026-05-14", "2026-05-16"))
		if got := fieldError(t, err, "check_in"); got[0] != tc.want {
			t.Errorf("%s: got %q, want %q", tc.role, got[0], tc.want)
		}
	}
}

// LockRecord makes transactions that read a record and decide on what
// they read (an action's When) run one after the other: of four that each
// move a confirmed booking on, exactly one finds it confirmed. Without the
// lock every one would read it before another commits, on PostgreSQL.
func TestLockRecordPutsDecisionsInARow(t *testing.T) {
	cs := dataCollections()
	cs[1].Fields = cs[1].Fields[1:] // no sequence, whose counter would order the writes
	cs[1].TitleField = "guest_name"
	ctx, s := setupWith(t, cs, nil)
	r, err := s.Create(ctx, admin, "rooms", map[string]any{"name": "Room 3"})
	if err != nil {
		t.Fatal(err)
	}
	b := booking(r["id"].(string), "2026-07-01", "2026-07-03")
	b["status"] = "confirmed"
	rec, err := s.Create(ctx, admin, "bookings", b)
	if err != nil {
		t.Fatal(err)
	}
	id := rec["id"].(string)
	const n = 4
	moved := make([]bool, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			errs[i] = db.Transaction(ctx, func(ctx context.Context) error {
				if err := s.LockRecord(ctx, "bookings", id); err != nil {
					return err
				}
				got, err := s.Get(ctx, admin, "bookings", id)
				if err != nil || got["status"] != "confirmed" {
					return err
				}
				time.Sleep(30 * time.Millisecond) // the others read meanwhile, unless locked out
				moved[i] = true
				_, err = s.Update(ctx, admin, "bookings", id, map[string]any{"status": "held"})
				return err
			})
		})
	}
	wg.Wait()
	count := 0
	for i := range n {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if moved[i] {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d transactions found the booking confirmed, want 1", count)
	}
	if err := s.LockRecord(ctx, "nothing", id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown collection: %v", err)
	}
}
