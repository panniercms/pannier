package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/passkeytest"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0038's phase 2a below the admin: registering and
// signing in with passkeys whose answers passkeytest builds in code, the
// checks the library makes for Pannier (origin, relying party, user
// verification, counters), and the rules on how many ways in a user keeps.

const testOrigin = "http://localhost"

func openPasskeys(t *testing.T) (context.Context, RelyingParty) {
	t.Helper()
	ctx := testdb.Open(t, append(append([]db.Migration{version.Migration, version.CauseMigration}, audit.Migrations...), Migrations...)...)
	rp, err := NewRelyingParty(testOrigin, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, rp
}

// register adds a passkey for u with a, as Account does.
func register(t *testing.T, ctx context.Context, rp RelyingParty, a *passkeytest.Authenticator, u User, name string) Passkey {
	t.Helper()
	options, c, err := BeginRegistration(ctx, rp, u)
	if err != nil {
		t.Fatal(err)
	}
	answer, _, err := a.Create(options)
	if err != nil {
		t.Fatal(err)
	}
	p, err := FinishRegistration(ctx, u.Principal(), rp, c, u.ID, answer, name, "Passkey")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// signIn signs in with a, as the sign-in page does.
func signIn(t *testing.T, ctx context.Context, rp RelyingParty, a *passkeytest.Authenticator) (User, Passkey, error) {
	t.Helper()
	options, c, err := BeginSignIn(rp, false)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := a.Get(options)
	if err != nil {
		t.Fatal(err)
	}
	return FinishSignIn(ctx, rp, c, answer, "192.0.2.1")
}

func refusedFor(t *testing.T, err error, reason string) *PasskeyError {
	t.Helper()
	var refused *PasskeyError
	if !errors.As(err, &refused) || refused.Reason != reason {
		t.Fatalf("got %v, want a passkey refused as %q", err, reason)
	}
	return refused
}

func TestRelyingPartyComesFromAppURL(t *testing.T) {
	rp, err := NewRelyingParty("https://Example.com:8443/", "", nil)
	if err != nil || rp.ID != "example.com" || !slices.Equal(rp.Origins, []string{"https://example.com:8443"}) {
		t.Fatalf("got %+v, %v", rp, err)
	}
	// An admin on a subdomain may use the parent domain.
	rp, err = NewRelyingParty("https://example.com", "example.com", []string{"https://admin.example.com"})
	if err != nil || rp.ID != "example.com" || rp.Origins[0] != "https://admin.example.com" {
		t.Fatalf("got %+v, %v", rp, err)
	}
	for _, bad := range []struct{ url, id string }{
		{"", ""}, {"http://127.0.0.1:8000", ""}, {"https://example.com", "other.org"}, {"https://example.com", "ample.com"},
	} {
		if _, err := NewRelyingParty(bad.url, bad.id, nil); err == nil {
			t.Errorf("NewRelyingParty(%q, %q) was accepted", bad.url, bad.id)
		}
	}
}

func TestPasskeyRegistersAndSignsIn(t *testing.T) {
	ctx, rp := openPasskeys(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	a := passkeytest.New(testOrigin)
	a.CounterStep = 1
	p := register(t, ctx, rp, a, ada, "")
	if p.Name != "iCloud Keychain" || p.AAGUID == nil || p.SignCount != 1 {
		t.Fatalf("got %+v, want a passkey named after its known AAGUID", p)
	}
	// An Ed25519 passkey from an authenticator nobody knows gets the
	// fallback name.
	ed := passkeytest.New(testOrigin)
	ed.EdDSA, ed.AAGUID = true, [16]byte{1}
	if p := register(t, ctx, rp, ed, ada, ""); p.Name != "Passkey" {
		t.Fatalf("got %q, want the fallback name", p.Name)
	}

	u, used, err := signIn(t, ctx, rp, a)
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != ada.ID || used.ID != p.ID || used.SignCount != 2 || used.LastUsedAt == nil || *used.LastUsedIP != "192.0.2.1" {
		t.Fatalf("got %+v and %+v", u, used)
	}
	if _, _, err := signIn(t, ctx, rp, ed); err != nil {
		t.Fatal(err)
	}

	// The versions name the passkey and never hold its key.
	history, err := version.List(ctx, p.TableName(), p.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("got %d versions, %v", len(history), err)
	}
	snap := history[0].Snapshot
	for _, key := range []string{"public_key", "credential_id", "sign_count"} {
		if _, ok := snap[key]; ok {
			t.Errorf("the snapshot holds %q: %v", key, snap)
		}
	}
	if snap["name"] != "iCloud Keychain" || snap["aaguid"] != *p.AAGUID {
		t.Fatalf("got %v", snap)
	}
}

func TestPasskeyAnswersAreChecked(t *testing.T) {
	ctx, rp := openPasskeys(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	a := passkeytest.New(testOrigin)
	a.CounterStep = 1
	register(t, ctx, rp, a, ada, "Laptop")

	// Another origin, another relying party, a registration's client data,
	// no user verification.
	for name, change := range map[string]func(*passkeytest.Authenticator){
		"origin":            func(a *passkeytest.Authenticator) { a.Origin = "http://evil.localhost" },
		"relying party":     func(a *passkeytest.Authenticator) { a.RPID = "example.com" },
		"type":              func(a *passkeytest.Authenticator) { a.Type = "webauthn.create" },
		"user verification": func(a *passkeytest.Authenticator) { a.NoUserVerification = true },
	} {
		t.Run(name, func(t *testing.T) {
			bad := *a
			change(&bad)
			if name == "relying party" {
				bad.Credentials[0].RPID = "example.com"
				defer func() { bad.Credentials[0].RPID = "localhost" }()
			}
			_, _, err := signIn(t, ctx, rp, &bad)
			refused := refusedFor(t, err, PasskeyInvalid)
			if refused.User == nil || refused.User.ID != ada.ID {
				t.Fatalf("got %+v, want the passkey's user named", refused)
			}
		})
	}

	// An answer to a challenge that expired.
	options, c, err := BeginSignIn(rp, true)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := a.Get(options)
	if err != nil {
		t.Fatal(err)
	}
	c.Data.Expires = time.Now().Add(-time.Second)
	if _, _, err := FinishSignIn(ctx, rp, c, answer, ""); err == nil {
		t.Fatal("an expired challenge was accepted")
	}
	if _, err := DecodeCeremony(c.Encode(), CeremonySignIn, time.Now()); err == nil {
		t.Fatal("an expired ceremony was decoded")
	}
	if _, err := DecodeCeremony(c.Encode(), CeremonyRegister, time.Now().Add(-time.Hour)); err == nil {
		t.Fatal("a ceremony was decoded for another purpose")
	}

	// A passkey this site does not know.
	stranger := passkeytest.New(testOrigin)
	if _, _, err := stranger.Create([]byte(`{"publicKey":{"rp":{"id":"localhost"},"user":{"id":"eA"},"challenge":"AAAAAAAAAAAAAAAAAAAAAA"}}`)); err != nil {
		t.Fatal(err)
	}
	_, _, err = signIn(t, ctx, rp, stranger)
	if refused := refusedFor(t, err, PasskeyUnknown); refused.User != nil {
		t.Fatalf("got %+v, want no user for an unknown passkey", refused)
	}

	// A registration without user verification is refused.
	weak := passkeytest.New(testOrigin)
	weak.NoUserVerification = true
	options, c, err = BeginRegistration(ctx, rp, ada)
	if err != nil {
		t.Fatal(err)
	}
	answer, _, err = weak.Create(options)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FinishRegistration(ctx, ada.Principal(), rp, c, ada.ID, answer, "", "Passkey"); err == nil {
		t.Fatal("a passkey without user verification was added")
	}
}

// A counter that goes backwards is refused and the stored one kept; a
// synced passkey that always reports 0 is accepted.
func TestPasskeyCounters(t *testing.T) {
	ctx, rp := openPasskeys(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	a := passkeytest.New(testOrigin)
	a.CounterStep = 5
	p := register(t, ctx, rp, a, ada, "Key")
	if _, _, err := signIn(t, ctx, rp, a); err != nil {
		t.Fatal(err)
	}
	clone := *a
	clone.Credentials = []*passkeytest.Credential{{}}
	*clone.Credentials[0] = *a.Credentials[0]
	clone.Credentials[0].Counter = 1 // a copy that was used less
	_, _, err := signIn(t, ctx, rp, &clone)
	if refused := refusedFor(t, err, PasskeyCounter); refused.User == nil || refused.Passkey == nil || refused.Passkey.ID != p.ID {
		t.Fatalf("got %+v, want the user and passkey named", refused)
	}
	keys, _ := ListPasskeys(ctx, ada.ID)
	if keys[0].SignCount != 10 {
		t.Fatalf("got counter %d, want 10 kept", keys[0].SignCount)
	}
	e, err := RecordPasskeyFailure(ctx, refusedFor(t, err, PasskeyCounter), CeremonySignIn)
	if err != nil || e.Outcome != audit.Denied || e.Data["passkey"] != PasskeyCounter || e.ActorID != ada.ID {
		t.Fatalf("got %+v, %v", e, err)
	}

	synced := passkeytest.New(testOrigin)
	synced.Synced = true
	register(t, ctx, rp, synced, ada, "Phone")
	for range 3 {
		if _, used, err := signIn(t, ctx, rp, synced); err != nil || used.SignCount != 0 || !used.BackupState {
			t.Fatalf("got %+v, %v; want a synced passkey accepted at 0", used, err)
		}
	}
}

func TestConfirmWithAPasskey(t *testing.T) {
	ctx, rp := openPasskeys(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	grace := newAdmin(t, ctx, "grace", access.Admin)
	a := passkeytest.New(testOrigin)
	register(t, ctx, rp, a, ada, "Laptop")
	g := passkeytest.New(testOrigin)
	register(t, ctx, rp, g, grace, "Laptop")

	options, c, err := BeginConfirm(ctx, rp, ada)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := a.Get(options)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FinishConfirm(ctx, rp, c, ada, answer, ""); err != nil {
		t.Fatal(err)
	}
	// Grace's passkey does not confirm Ada.
	options, c, _ = BeginConfirm(ctx, rp, ada)
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	_ = jsonUnmarshal(options, &o)
	answer, err = g.Sign(g.Credentials[0], o.PublicKey.Challenge, "localhost")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FinishConfirm(ctx, rp, c, ada, answer, ""); err == nil {
		t.Fatal("another user's passkey confirmed Ada")
	}
	// A sign-in ceremony does not confirm.
	_, c, _ = BeginSignIn(rp, false)
	if _, err := FinishConfirm(ctx, rp, c, ada, answer, ""); err == nil {
		t.Fatal("a sign-in ceremony confirmed Ada")
	}
}

// A user removes their password only with two passkeys, and cannot then go
// below two; nor can an administrator for them.
func TestPasswordAndTwoPasskeys(t *testing.T) {
	ctx, rp := openPasskeys(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	grace := newAdmin(t, ctx, "grace", access.Admin)
	var conflict *store.ConflictError
	if _, err := RemovePassword(ctx, ada.Principal(), ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want removing the password refused without passkeys", err)
	}
	first := register(t, ctx, rp, passkeytest.New(testOrigin), ada, "Laptop")
	if _, err := RemovePassword(ctx, ada.Principal(), ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want removing the password refused with one passkey", err)
	}
	second := register(t, ctx, rp, passkeytest.New(testOrigin), ada, "Phone")
	u, err := RemovePassword(ctx, ada.Principal(), ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.HasPassword() || u.RememberToken != nil {
		t.Fatalf("got %+v, want no password and no remember token", u)
	}
	history, _ := version.List(ctx, u.TableName(), u.ID)
	if len(history) == 0 || !slices.Equal(history[0].Changed, []string{"password"}) || history[0].Snapshot["password"] != false {
		t.Fatalf("got %+v, want a version naming the password", history)
	}
	if _, err := RemovePassword(ctx, ada.Principal(), ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want a second removal refused", err)
	}

	// Two passkeys and no password: neither Ada nor Grace may remove one.
	if _, err := DeletePasskey(ctx, ada.Principal(), ada.ID, first.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want Ada kept at two passkeys", err)
	}
	if _, err := DeletePasskey(ctx, grace.Principal(), ada.ID, first.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want Grace refused too", err)
	}
	// With a third, one may go.
	register(t, ctx, rp, passkeytest.New(testOrigin), ada, "Key")
	if _, err := DeletePasskey(ctx, grace.Principal(), ada.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	// A passkey is only found under its own user.
	if _, err := DeletePasskey(ctx, ada.Principal(), grace.ID, second.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v, want another user's passkey not found", err)
	}
	if _, err := RenamePasskey(ctx, ada.Principal(), ada.ID, second.ID, "  Work phone "); err != nil {
		t.Fatal(err)
	}
	var invalid *store.InvalidError
	if _, err := RenamePasskey(ctx, ada.Principal(), ada.ID, second.ID, " "); !errors.As(err, &invalid) {
		t.Fatalf("got %v, want an empty name refused", err)
	}

	// Deleting the user records each passkey's deletion.
	if err := DeleteUser(ctx, grace.Principal(), ada.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := CountPasskeys(ctx, ada.ID); n != 0 {
		t.Fatalf("got %d passkeys left", n)
	}
	history, _ = version.List(ctx, Passkey{}.TableName(), second.ID)
	if len(history) != 3 || history[0].Op != version.Deleted || history[1].Op != version.Updated {
		t.Fatalf("got %+v, want created, renamed and deleted", history)
	}
}

func TestServiceAccountsHaveNoPasskeys(t *testing.T) {
	ctx, rp := openPasskeys(t)
	bot, err := CreateServiceAccount(ctx, access.SystemPrincipal("Test"), NewServiceAccount{Name: "Bot", Role: access.Editor})
	if err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if _, _, err := BeginRegistration(ctx, rp, bot); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want a service account refused", err)
	}
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
