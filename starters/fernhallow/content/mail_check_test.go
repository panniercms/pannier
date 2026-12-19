package content_test

import (
	"errors"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// A guest's email is checked again where it is claimed, just before it
// goes (pannier.MailDelivery.Check; payments re-review 2): it goes only
// while the booking still wants it, for the guest and the basis the job
// read. A booking cancelled, or a guest's address corrected, after the job
// read it refuses the claim, and the job, tried again, reads it afresh.
func TestAGuestEmailIsCheckedWhereItIsClaimed(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:seed fernhallow").AssertSuccessful()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Test")
	b, err := sys.Collection(content.Bookings.Name).Where("status", pannier.Eq, "confirmed").Expand("room").Sort("reference").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := b["id"].(string)
	settings, err := sys.Single(content.Settings.Name).Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	confirmed := func(b store.Record) bool { return b["status"] == "confirmed" }
	check := content.StillWanted(sys, id, confirmed, content.Guest(b), content.BasisOf(b, settings))
	claim := func() error { return db.Transaction(ctx, check) }
	set := func(values db.Values) {
		t.Helper()
		if _, err := db.Table(content.Bookings.Name).WhereEq("id", id).Update(ctx, values); err != nil {
			t.Fatal(err)
		}
	}

	if err := claim(); err != nil {
		t.Fatalf("the booking as the job read it: %v", err)
	}
	set(db.Values{"guest_email": "corrected@example.org"})
	if err := claim(); !errors.Is(err, content.ErrBookingChanged) {
		t.Errorf("the guest's address corrected since: %v; want ErrBookingChanged", err)
	}
	set(db.Values{"guest_email": b["guest_email"], "status": "cancelled"})
	if err := claim(); !errors.Is(err, content.ErrBookingChanged) {
		t.Errorf("the booking cancelled since: %v; want ErrBookingChanged", err)
	}
	set(db.Values{"status": "confirmed", "total": "1.00"})
	if err := claim(); !errors.Is(err, content.ErrBookingChanged) {
		t.Errorf("the price changed since (the basis): %v; want ErrBookingChanged", err)
	}
}
