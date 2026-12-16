package feature_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The bookings' record actions (content/actions.go, ADR 0050): Check in
// while a booking is confirmed, Check out while the guest stays, Cancel
// booking before they arrive, and Resend confirmation. The front desk may
// run all but Cancel booking, as the seeded role says.

var tokenText = regexp.MustCompile(`pannier_1_[A-Za-z0-9_-]{43}`)

// frontDesk makes the Front desk role as seed/seed.json gives it to the
// demo's front desk account, which the tests' seed does not make.
func frontDesk(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	raw, err := os.ReadFile("../../seed/seed.json")
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		Users []struct {
			Role struct {
				Name  string              `json:"name"`
				Allow map[string][]string `json:"allow"`
			} `json:"role"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &seed); err != nil || len(seed.Users) == 0 {
		t.Fatalf("seed.json: %v", err)
	}
	role := seed.Users[0].Role
	cmd := "pannier:role " + role.Name
	for subject, actions := range role.Allow {
		cmd += " --allow " + subject + "=" + strings.Join(actions, ",")
	}
	client.Command(cmd).AssertSuccessful()
}

// apiAs makes a user with role and returns a client with a token of theirs.
func apiAs(t *testing.T, client *laraveltest.Client, email, role string) *laraveltest.Client {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:token " + email).AssertSuccessful()
	return client.WithToken(tokenText.FindString(out.Stdout))
}

// bookingWith returns a seeded booking with this status.
func bookingWith(t *testing.T, client *laraveltest.Client, status string) store.Record {
	t.Helper()
	ctx := client.Context()
	b, err := pannier.From(ctx).System("Feature test").Collection(content.Bookings.Name).
		Where("status", pannier.Eq, status).Sort("reference").First(ctx)
	if err != nil {
		t.Fatalf("a %s booking: %v", status, err)
	}
	return b
}

func run(c *laraveltest.Client, b store.Record, action string, input map[string]any) *webtest.Response {
	return c.PostJSON("/api/v1/bookings/"+b["id"].(string)+"/actions/"+action, map[string]any{"input": input})
}

func TestTheFrontDeskChecksGuestsInAndOut(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	desk := apiAs(t, client, "desk@example.com", "front-desk")
	b := bookingWith(t, client, "confirmed")

	// Check out does not apply before the guest is in.
	run(desk, b, content.CheckOut, nil).AssertStatus(409)
	run(desk, b, content.CheckIn, nil).AssertOK().AssertJSONPath("data.status", "checked_in")
	// Nor Check in twice, nor Cancel once they are in.
	run(desk, b, content.CheckIn, nil).AssertStatus(409)
	run(desk, b, content.CheckOut, nil).AssertOK().AssertJSONPath("data.status", "checked_out")

	// The booking's history names the action and who ran it.
	var sets []struct {
		Via    string  `db:"via"`
		Action *string `db:"action"`
	}
	if err := db.Table("pannier_changesets").Select("via", "action").WhereEq("via", "action").
		OrderBy("created_at").GetInto(client.Context(), &sets); err != nil || len(sets) != 2 {
		t.Fatalf("changesets %v, %v", sets, err)
	}
	if *sets[0].Action != content.CheckIn || *sets[1].Action != content.CheckOut {
		t.Errorf("the changesets name %s and %s", *sets[0].Action, *sets[1].Action)
	}
}

func TestOnlyTheOwnerCancelsABooking(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	desk := apiAs(t, client, "desk@example.com", "front-desk")
	owner := apiAs(t, client, "owner@example.com", "admin")
	b := bookingWith(t, client, "confirmed")

	// Not the front desk's: refused, and the booking stays.
	run(desk, b, content.CancelBooking, nil).AssertForbidden()
	// The owner, with a reason, which the history keeps.
	run(owner, b, content.CancelBooking, map[string]any{"reason": "The guest phoned: a family illness."}).
		AssertOK().AssertJSONPath("message", "").AssertJSONPath("data.status", "cancelled")
	var notes []struct {
		Note *string `db:"note"`
	}
	if err := db.Table("pannier_changesets").Select("note").WhereEq("action", content.CancelBooking).
		GetInto(client.Context(), &notes); err != nil || len(notes) != 1 || notes[0].Note == nil || *notes[0].Note != "The guest phoned: a family illness." {
		t.Fatalf("notes %v, %v", notes, err)
	}
	// Too long a reason is the form's error.
	other := bookingWith(t, client, "confirmed")
	long := make([]byte, 301)
	for i := range long {
		long[i] = 'x'
	}
	run(owner, other, content.CancelBooking, map[string]any{"reason": string(long)}).AssertInvalid("reason")
	// Not once the guest is in.
	in := bookingWith(t, client, "checked_in")
	run(owner, in, content.CancelBooking, nil).AssertStatus(409)
}

func TestResendConfirmationQueuesTheEmail(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	desk := apiAs(t, client, "desk@example.com", "front-desk")
	b := bookingWith(t, client, "confirmed")
	jobs := queuetest.New(client, queuetest.Only(content.SendConfirmation{}))
	run(desk, b, content.ResendMail, nil).AssertOK()
	jobs.AssertPushedTimes[content.SendConfirmation](1)
	jobs.AssertPushed(func(j queuetest.Job[content.SendConfirmation]) bool { return j.Job.BookingID == b["id"] })
	// Not for a cancelled booking.
	run(desk, bookingWith(t, client, "cancelled"), content.ResendMail, nil).AssertStatus(409)
	jobs.AssertPushedTimes[content.SendConfirmation](1)
}

func TestTheAdminOffersTheActionsThatApply(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	client.Command("pannier:user desk@example.com --role front-desk --password long-enough-password").AssertSuccessful()
	desk := client.NewBrowser()
	desk.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "desk@example.com", "password": "long-enough-password"})
	b := bookingWith(t, client, "confirmed")

	// Check in takes the main button; Resend is in its menu; Cancel is
	// not the front desk's.
	desk.Get("/admin/collections/bookings/" + b["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("document.actions", 2).
			Equals("document.actions.0.id", content.CheckIn).Equals("document.actions.0.tone", "primary").
			Equals("document.actions.1.id", content.ResendMail).Etc()
	})
	// The table's row menus and selection bar.
	desk.Get("/admin/collections/bookings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.actions", 3).Equals("list.actions.0.bulk", true).Etc()
	})
}

// Only the actions set a booking's status (schema.SetByActions): a role
// that may edit bookings cannot cancel one by setting its status, through
// the API or in the admin, nor bring a cancelled one back, and the editor
// shows the status read-only. Check in and Check out still set it.
// byActions is the refusal of an edit of a field the actions set.
const byActions = "The status changes only through the actions that set it, such as those beside Save. Run one of them instead."

func TestTheFrontDeskCannotCancelByEditing(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	desk := apiAs(t, client, "desk@example.com", "front-desk")
	owner := apiAs(t, client, "owner@example.com", "admin")
	b := bookingWith(t, client, "confirmed")
	id := b["id"].(string)

	desk.PatchJSON("/api/v1/bookings/"+id, map[string]any{"status": "cancelled"}).AssertInvalid("status").
		AssertJSONPath("errors.status.0", byActions)
	// Nor the owner, by editing: the action records why.
	owner.PatchJSON("/api/v1/bookings/"+id, map[string]any{"status": "cancelled"}).AssertInvalid("status")

	client.Command("pannier:user desk2@example.com --role front-desk --password long-enough-password").AssertSuccessful()
	browser := client.NewBrowser()
	browser.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "desk2@example.com", "password": "long-enough-password"})
	browser.From("/admin/collections/bookings/"+id).PatchJSON("/admin/collections/bookings/"+id, map[string]any{"status": "cancelled"}).
		AssertUnprocessable().AssertJSONPath("errors.status.0", byActions)
	browser.Get("/admin/collections/bookings/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("collection.fields", func(fields []any) bool {
			for _, f := range fields {
				if m := f.(map[string]any); m["name"] == "status" {
					return m["setByActions"] == true && m["locked"] == true
				}
			}
			return false
		}).Etc()
	})
	// Nor by checking in early by hand: the field is the actions'.
	desk.PatchJSON("/api/v1/bookings/"+id, map[string]any{"status": "checked_in"}).AssertInvalid("status")
	if got := bookingWith(t, client, "confirmed")["id"]; got != id {
		t.Fatalf("the booking is no longer the first confirmed one")
	}

	// A cancelled booking stays cancelled.
	cancelled := bookingWith(t, client, "cancelled")
	owner.PatchJSON("/api/v1/bookings/"+cancelled["id"].(string), map[string]any{"status": "confirmed"}).AssertInvalid("status").
		AssertJSONPath("errors.status.0", byActions)

	// The actions still work: Check in for the desk, Cancel for the owner.
	run(desk, b, content.CheckIn, nil).AssertOK().AssertJSONPath("data.status", "checked_in")
	run(owner, bookingWith(t, client, "confirmed"), content.CancelBooking, nil).AssertOK().AssertJSONPath("data.status", "cancelled")
	// Other edits are untouched.
	desk.PatchJSON("/api/v1/bookings/"+id, map[string]any{"arrival_note": "Late arrival"}).AssertOK()
}

// Check in asks first on any day but the stay's first (pannier.Action's
// Ask): "This stay starts on 19 December. Check in now?". On the day it
// runs at once.
func TestCheckInAsksOnAnotherDay(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	client.Command("pannier:user owner2@example.com --role admin --password long-enough-password").AssertSuccessful()
	browser := client.NewBrowser()
	browser.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "owner2@example.com", "password": "long-enough-password"})
	question := func(b store.Record) (asks bool, text string) {
		browser.Get("/admin/collections/bookings/" + b["id"].(string)).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
			props.Where("document.actions", func(actions []any) bool {
				for _, a := range actions {
					if m := a.(map[string]any); m["id"] == content.CheckIn {
						asks, _ = m["confirm"].(bool)
						text, _ = m["confirmText"].(string)
						return true
					}
				}
				return false
			}).Etc()
		})
		return asks, text
	}
	set := func(b store.Record, in time.Time) store.Record {
		t.Helper()
		nights := content.Nights(content.ToDate(b["check_in"]), content.ToDate(b["check_out"]))
		out, err := pannier.From(ctx).System("Feature test").Collection(content.Bookings.Name).Update(ctx, b["id"].(string), map[string]any{
			"check_in": in.Format(time.DateOnly), "check_out": in.AddDate(0, 0, nights).Format(time.DateOnly),
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	now := date.Now(ctx)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	b := bookingWith(t, client, "confirmed")

	// Far ahead, clear of the seeded stays: asked, with the day.
	later := today.AddDate(1, 2, 0)
	b = set(b, later)
	if asks, text := question(b); !asks || text != "This stay starts on "+later.Format("2 January 2006")+". Check in now?" {
		t.Fatalf("got %v %q", asks, text)
	}
	// A late arrival: asked too.
	earlier := today.AddDate(-1, -2, 0)
	b = set(b, earlier)
	if asks, text := question(b); !asks || text != "This stay started on "+earlier.Format("2 January 2006")+". Check in now?" {
		t.Fatalf("got %v %q", asks, text)
	}
}

// The total is the application's (schema.SetByCode): the "booking total"
// hook works it out, the editor shows it as a value, and neither the API
// nor the admin may type one, while the hook still fills it in. Bookings
// have no owners to show: no role reaches a booking as its owner, so the
// editor has no Owner row and the table no Mine.
func TestTheTotalIsWorkedOutAndBookingsHaveNoOwners(t *testing.T) {
	client := tests.Seeded(t)
	owner := apiAs(t, client, "owner@example.com", "admin")
	b := bookingWith(t, client, "confirmed")
	id := b["id"].(string)
	const byCode = "The total (£) is worked out by the application and cannot be set."

	owner.PatchJSON("/api/v1/bookings/"+id, map[string]any{"total": "1.00"}).AssertInvalid("total").
		AssertJSONPath("errors.total.0", byCode)
	// Sent back unchanged with another change, as a form does, it is fine.
	owner.PatchJSON("/api/v1/bookings/"+id, map[string]any{"total": b["total"], "arrival_note": "By train"}).AssertOK().
		AssertJSONPath("total", b["total"])

	client.Command("pannier:user owner2@example.com --role admin --password long-enough-password").AssertSuccessful()
	browser := client.NewBrowser()
	browser.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "owner2@example.com", "password": "long-enough-password"})
	browser.From("/admin/collections/bookings/"+id).PatchJSON("/admin/collections/bookings/"+id, map[string]any{"total": "1.00"}).
		AssertUnprocessable().AssertJSONPath("errors.total.0", byCode)
	browser.Get("/admin/collections/bookings/" + id).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("collection.fields", func(fields []any) bool {
			for _, f := range fields {
				if m := f.(map[string]any); m["name"] == "total" {
					return m["setByCode"] == true && m["locked"] == true
				}
			}
			return false
		}).Missing("collection.owned").Missing("document.owner").Etc()
	})
	browser.Get("/admin/collections/bookings?view=table").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("collection.owned").Etc()
	})
	// The rooms have drafts, which My drafts lists by owner: theirs show.
	browser.Get("/admin/collections/rooms").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.owned", true).Etc()
	})
}
