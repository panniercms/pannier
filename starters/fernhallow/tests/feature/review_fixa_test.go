package feature_test

import (
	"strings"
	"testing"

	"go.laravel.com/mailtest"

	"github.com/panniercms/pannier"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The fixes after the payments review of 2026-12-19, part A.

// Finding 8: a guest's email kept for a retry is made again once the
// money it speaks of has changed. The confirmation, kept unsent while the
// deposit was refunded, goes as a new email, with an ID of its own, that
// credits no deposit and asks for the whole price.
func TestAKeptEmailFollowsARefund(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sent := mailtest.New(client)
	ref, _ := book(t, client, details("garden", day(170), day(172), "2", "kept-refund-key-0000001"))
	b := booking(t, client, ref)
	id := b["id"].(string)
	first := sent.Sent[content.Confirmation]()
	if len(first) != 1 || first[0].Mailable.Deposit != "135.00" {
		t.Fatalf("the confirmation: %d emails", len(first))
	}
	keepUnsent(t, client, first[0].Email)
	owner := apiAs(t, client, "owner@example.com", "admin")
	run(owner, b, content.RefundDeposit, nil).AssertOK()
	if b = booking(t, client, ref); b["refund_ref"] == nil {
		t.Fatalf("the refund: %v", b)
	}
	if _, err := pannier.From(ctx).System("Feature test").Collection(content.Bookings.Name).Update(ctx, id, map[string]any{"confirmation_sent": nil}); err != nil {
		t.Fatal(err)
	}
	n := len(sent.Emails())
	client.Attempt(content.SendConfirmation{BookingID: id}).AssertSucceeded()
	if len(sent.Emails()) != n+1 {
		t.Fatalf("%d emails sent on the retry; want 1", len(sent.Emails())-n)
	}
	again := sent.Emails()[n]
	if again.ID == first[0].ID {
		t.Errorf("the retry sent the kept email %s, made before the refund", again.ID)
	}
	if strings.Contains(again.HTML, "−£135") || !strings.Contains(again.HTML, "£270") {
		t.Errorf("the retry still credits the refunded deposit:\n%s", again.HTML)
	}
}
