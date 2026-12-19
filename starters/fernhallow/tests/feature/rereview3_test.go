package feature_test

import (
	"strings"
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The fixes after the payments re-review of 2026-12-19.

// Re-review 1: a deposit the site's payments did not take, such as the demo
// content's, is not refunded from the site: Refund deposit says to refund
// it at the provider, decides nothing, and the provider is not asked.
func TestADepositTheSiteDidNotTakeIsNotRefundedHere(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	owner := apiAs(t, client, "owner@example.com", "admin")
	b := booking(t, client, referenceWithPayment(t, client, "fp_demo0013"))
	run(owner, b, content.RefundDeposit, nil).AssertUnprocessable().AssertSee("nothing was refunded").AssertSee("check that the payment is this booking")
	if n, err := db.Table("pannier_payments").WhereEq("id", "fp_demo0013").Count(ctx); err != nil || n != 0 {
		t.Errorf("the demo deposit was entered in the ledger: %d, %v", n, err)
	}
	if b = booking(t, client, b["reference"].(string)); b["refund_ref"] != nil {
		t.Errorf("the demo deposit has a refund: %v", b["refund_ref"])
	}
}

// referenceWithPayment is the reference of the seeded booking with this
// payment reference.
func referenceWithPayment(t *testing.T, client *laraveltest.Client, payment string) string {
	t.Helper()
	var ref string
	if err := db.Table(content.Bookings.Name).Select("reference").WhereEq("payment_ref", payment).FirstInto(client.Context(), &ref); err != nil {
		t.Fatalf("the booking with %s: %v", payment, err)
	}
	return ref
}

// The payments recheck of 2026-12-19, finding 1: another booking's payment
// reference refunds nothing, and Refund deposit does not tell the house to
// refund it at the provider as if it were this booking's.
func TestAnotherBookingsPaymentIsNotRefundedHere(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	ref, _ := book(t, client, details("garden", day(140), day(142), "2", "pay-recheck-key-000001"))
	first := booking(t, client, ref)
	b := booking(t, client, referenceWithPayment(t, client, "fp_demo0013"))
	if _, err := db.Table(content.Bookings.Name).WhereEq("id", b["id"]).Update(ctx, db.Values{"payment_ref": first["payment_ref"]}); err != nil {
		t.Fatal(err)
	}
	b = booking(t, client, b["reference"].(string))
	run(apiAs(t, client, "owner@example.com", "admin"), b, content.RefundDeposit, nil).
		AssertUnprocessable().AssertSee("nothing was refunded").AssertSee("may be another booking").AssertDontSee("Refund it in the payment provider")
	if first = booking(t, client, ref); first["refund_ref"] != nil {
		t.Errorf("the other booking's payment was refunded: %v", first["refund_ref"])
	}
}

// The payments recheck, finding 2: a payment page known to be paid whose
// payment could not be recorded (an amount written "135.0") leaves the
// booking's page waiting, on its own address and on the one a failed
// attempt returned to: it neither offers Pay nor says nothing was taken.
func TestAPaymentNotYetRecordedKeepsThePageWaiting(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	ref, page := hold(t, client, details("garden", day(140), day(142), "2", "pay-recheck-key-000002"))
	b := booking(t, client, ref)
	failed := payOn(t, client, page, false)
	p := providerPaid(t, client, b, "135.00", date.Now(ctx))
	if _, err := db.Table("fakepay_payments").WhereEq("id", p).Update(ctx, db.Values{"amount": "135.0"}); err != nil {
		t.Fatal(err)
	}
	sendEvent(t, client, p).AssertBadRequest()
	if s, err := content.BookingPayments.State(ctx, b); err != nil || !s.Unresolved() {
		t.Fatalf("state %+v, %v; want unresolved", s, err)
	}
	for name, address := range map[string]string{"the page": page, "the failed attempt's page": failed} {
		body := client.Get(address).AssertOK().Body
		if !strings.Contains(body, `data-state="paying"`) {
			t.Errorf("%s is not waiting", name)
		}
		if strings.Contains(body, `data-state="pay"`) || strings.Contains(body, "Nothing was taken.") {
			t.Errorf("%s offers Pay or says nothing was taken", name)
		}
	}
}
