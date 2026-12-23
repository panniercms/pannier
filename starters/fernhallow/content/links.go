package content

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/urls"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"
)

// A booking's page and its forms (handlers/booking.go) are at signed
// addresses that only the guest has: in their browser after booking, and
// in their emails. Each address carries the booking's key, made with the
// application's key from the booking and its revision (bookings.go), so
// once the guest or the stay changes the earlier addresses open nothing: a
// booking given to another guest shows the earlier one nothing, and nobody
// pays from a page for the booking as it was. Each lasts LinkFor; an
// expired one offers a confirmed stay's guest a new one, at the booking's
// address.

// LinkFor is how long a booking's address lasts.
const LinkFor = 30 * 24 * time.Hour

// GuestKey is a booking's key for its guest and its stay as they are now:
// its revision. b needs its id and revision.
func GuestKey(ctx context.Context, b store.Record) (string, error) {
	e, err := crypt.From(ctx)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, e.Keys()[0])
	m.Write([]byte("fernhallow guest\x00" + str(b["id"]) + "\x00" + strconv.Itoa(toInt(b["revision"]))))
	return hex.EncodeToString(m.Sum(nil)[:12]), nil
}

// GuestLink is a signed address of the booking's routes ("book.stay",
// "book.pay", "book.release"), for its guest and in their language, lasting
// LinkFor. b needs its id, reference, language and revision.
func GuestLink(ctx context.Context, route string, b store.Record, params ...any) (string, error) {
	key, err := GuestKey(ctx, b)
	if err != nil {
		return "", err
	}
	return urls.TemporarySignedRoute(ctx, pannier.RouteName(ctx, LanguageOf(b), route), LinkFor, append([]any{"reference", str(b["reference"]), "guest", key}, params...)...)
}
