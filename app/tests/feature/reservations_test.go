package feature_test

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/store"

	"app/content"
)

// Reservations are a data collection (content/guesthouse.go, ADR 0050):
// a reference from a sequence, no double booking of a room, guests that
// fit it, a history of changes only, and creates from the site that are
// safe to repeat.
func TestReservations(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	g := pannier.From(ctx)
	sys := g.System("Booking page")
	room, err := sys.Collection(content.Rooms.Name).Create(ctx, map[string]any{"name": "Garden room", "sleeps": 2})
	if err != nil {
		t.Fatal(err)
	}
	reservations := sys.Collection(content.Reservations.Name)
	stay := func(in, out string, guests int) map[string]any {
		return map[string]any{
			"room": room["id"], "check_in": in, "check_out": out, "guests": guests,
			"guest_name": "Ada Lovelace", "guest_email": "ada@example.com",
		}
	}
	// The guest who owns the reservation: a user (members, who sign in to
	// the site only, are ADR 0050's phase 5).
	client.Command("pannier:user guest@example.com --name Guest --role viewer --password long-enough-password").AssertSuccessful()
	var users []struct {
		ID string `db:"id"`
	}
	if err := db.Table("pannier_users").Select("id").WhereEq("email", "guest@example.com").GetInto(ctx, &users); err != nil || len(users) != 1 {
		t.Fatalf("got %v, %v", users, err)
	}
	guest := users[0].ID
	first, err := reservations.Create(ctx, stay("2026-05-12", "2026-05-15", 2), store.CreateOptions{IdempotencyKey: "form-1", Owner: guest})
	if err != nil {
		t.Fatal(err)
	}
	year := strconv.Itoa(time.Now().UTC().Year())
	if first["reference"] != "RS-"+year+"-0001" || first["_owner"] != access.OwnerRef(guest) || first["status"] != "held" {
		t.Fatalf("got %v", first)
	}
	// The form sent again returns the same reservation.
	again, err := reservations.Create(ctx, stay("2026-05-12", "2026-05-15", 2), store.CreateOptions{IdempotencyKey: "form-1", Owner: guest})
	if err != nil || again["id"] != first["id"] {
		t.Fatalf("got %v, %v", again["id"], err)
	}

	// A second stay on the same nights is a field error on the arrival.
	_, err = reservations.Create(ctx, stay("2026-05-14", "2026-05-16", 1))
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || len(invalid.Errors.Messages("check_in")) == 0 ||
		invalid.Errors.Messages("check_in")[0] != "Garden room is already taken from 2026-05-12 to 2026-05-15 by RS-"+year+"-0001." {
		t.Fatalf("got %v", err)
	}
	// Too many guests for the room.
	_, err = reservations.Create(ctx, stay("2026-06-01", "2026-06-03", 3))
	if !errors.As(err, &invalid) || len(invalid.Errors.Messages("guests")) == 0 || invalid.Errors.Messages("guests")[0] != "Garden room sleeps 2." {
		t.Fatalf("got %v", err)
	}

	// Cancelling frees the nights; history names the change, not the values.
	id := first["id"].(string)
	if _, err := reservations.Update(ctx, id, map[string]any{"status": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if _, err := reservations.Create(ctx, stay("2026-05-14", "2026-05-16", 1)); err != nil {
		t.Fatal(err)
	}
	history, err := g.Store().History(ctx, access.SystemPrincipal("test"), content.Reservations.Name, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Snapshot != nil || strings.Join(history[0].Changed, ",") != "status" || history[0].ActorName != "Booking page" {
		t.Fatalf("got %+v", history)
	}
	if _, err := reservations.Restore(ctx, id, 1); err == nil {
		t.Fatal("a version without values was restored")
	}
}

// The API describes the data collection and its sequence.
func TestReservationsInTheAPI(t *testing.T) {
	client := newSite(t)
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPath("components.schemas.Reservation.x-pannier-kind", "data").
		AssertJSONPath("components.schemas.Reservation.x-pannier-history", "changes").
		AssertJSONPath("components.schemas.Reservation.properties.reference.readOnly", true).
		AssertJSONPathWhere("components.schemas.ReservationInput.properties", func(props map[string]any) bool {
			_, hasReference := props["reference"]
			return !hasReference
		})
}

// Confirm and Cancel, the reservations' record actions (ADR 0050, section
// 3): granted per action in roles, offered while they apply, and run as
// the person, so the reservation's rules and history apply.
func TestReservationActions(t *testing.T) {
	client := newSite(t)
	ctx := client.Context()
	g := pannier.From(ctx)
	sys := g.System("Booking page")
	room, err := sys.Collection(content.Rooms.Name).Create(ctx, map[string]any{"name": "Garden room", "sleeps": 2})
	if err != nil {
		t.Fatal(err)
	}
	res, err := sys.Collection(content.Reservations.Name).Create(ctx, map[string]any{
		"room": room["id"], "check_in": "2026-05-12", "check_out": "2026-05-15", "guests": 2,
		"guest_name": "Ada Lovelace", "guest_email": "ada@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res["id"].(string)
	client.Command("pannier:role desk --label Desk --allow reservations=read,update --allow rooms=read --allow @actions/app.confirm=run").AssertSuccessful()
	client.Command("pannier:user desk@example.com --role desk --password long-enough-password").AssertSuccessful()
	out := client.Command("pannier:token desk@example.com").AssertSuccessful()
	desk := client.WithToken(regexp.MustCompile(`pannier_1_[A-Za-z0-9_-]{43}`).FindString(out.Stdout))

	// Cancel is not the desk's; Confirm is, while the reservation is held.
	desk.PostJSON("/api/v1/reservations/"+id+"/actions/app.cancel", nil).AssertForbidden()
	desk.PostJSON("/api/v1/reservations/"+id+"/actions/app.confirm", nil).AssertOK().AssertJSONPath("data.status", "confirmed")
	desk.PostJSON("/api/v1/reservations/"+id+"/actions/app.confirm", nil).AssertStatus(409)

	// The confirmation names the guest and the room.
	msg, err := g.RunAction(ctx, access.SystemPrincipal("Test"), content.Reservations.Name, id, "app.cancel", map[string]any{"reason": "Changed plans"})
	if err != nil || msg != "" {
		t.Fatalf("cancel: %q, %v", msg, err)
	}
	got, _ := sys.Collection(content.Reservations.Name).Get(ctx, id)
	if got["status"] != "cancelled" {
		t.Errorf("status %v", got["status"])
	}
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPath("paths./api/v1/reservations/{id}/actions/{action}.post.operationId", "runReservationAction")
}
