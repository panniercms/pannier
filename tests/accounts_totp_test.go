package tests

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/passkeytest"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover ADR 0038's phase 2b through the admin: setting TOTP up
// on Account after proving who you are, the code asked for after a correct
// password, each step used once, the limit on wrong codes, recovery codes,
// a reset that does not skip the code, administrators removing a user's
// second factor, the command, and a secret no key reads.

// totpStart is a time early in a 30-second step, so a test's requests stay
// in one step unless it travels.
var totpStart = time.Date(2026, 12, 10, 12, 0, 5, 0, time.UTC)

// setUpTOTP sets TOTP up for the signed-in user of client, as Account does,
// and returns the secret and the recovery codes shown once.
func setUpTOTP(t *testing.T, client *laraveltest.Client) (string, []string) {
	t.Helper()
	res := client.From("/admin/account").PostJSON("/admin/account/two-factor/setup", nil).AssertOK()
	var setup struct {
		Secret, Grouped, URI string
		QR                   struct {
			Size int
			Path string
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &setup); err != nil || len(setup.Secret) != 32 {
		t.Fatalf("got %s, %v", res.Body, err)
	}
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") || !strings.Contains(setup.URI, "secret="+setup.Secret) || setup.QR.Size < 29 || setup.QR.Path == "" {
		t.Fatalf("got %+v, want an otpauth URI and a QR code", setup)
	}
	if res.Header.Get("Cache-Control") == "" || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		t.Fatal("the secret's response may be cached")
	}
	page := client.From("/admin/account").PostJSON("/admin/account/two-factor", map[string]any{"code": totpCode(t, client, setup.Secret, 0)}).
		AssertRedirect("/admin/account").AssertProp("secondFactor.on", true).AssertProp("secondFactor.recoveryLeft", float64(10))
	codes := strings.Split(page.Prop[string]("flash.recoveryCodes"), "\n")
	if len(codes) != 10 {
		t.Fatalf("got %d recovery codes, want 10", len(codes))
	}
	// Shown once.
	client.Get("/admin/account").AssertProp("flash.recoveryCodes", "")
	return setup.Secret, codes
}

// totpCode is the code of secret at the application's time, steps away.
func totpCode(t *testing.T, client *laraveltest.Client, secret string, steps int64) string {
	t.Helper()
	code, err := accounts.TOTPCode(secret, accounts.TOTPStep(client.Now())+steps)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func secondStep(client *laraveltest.Client, code string, recovery bool) *webtest.Response {
	return client.From("/admin/two-factor").PostJSON("/admin/two-factor", map[string]any{"code": code, "recovery": recovery})
}

func TestTOTPSetUpAndSignIn(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/account").AssertProp("secondFactor.on", false)

	// Setting up needs proof of who you are in the last 5 minutes.
	client.Travel(6 * time.Minute)
	client.From("/admin/account").PostJSON("/admin/account/two-factor/setup", nil).AssertForbidden().AssertJSONPath("confirm", true)
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "long-enough-password"}).AssertOK()

	// A wrong code does not turn it on.
	client.From("/admin/account").PostJSON("/admin/account/two-factor/setup", nil).AssertOK()
	client.From("/admin/account").PostJSON("/admin/account/two-factor", map[string]any{"code": "000000"}).AssertInvalid("code")
	client.Get("/admin/account").AssertProp("secondFactor.on", false)
	if on, _ := accounts.HasSecondFactor(client.Context(), edith.ID); on {
		t.Fatal("a setup not confirmed is asked for at sign-in")
	}

	secret, codes := setUpTOTP(t, client)

	// The secret is encrypted at rest, and no version, event or log holds it.
	f, _, _ := accounts.FindFactors(client.Context(), edith.ID)
	if f.TOTPSecret == nil || strings.Contains(*f.TOTPSecret, secret) {
		t.Fatal("the secret is stored in the clear")
	}
	for _, c := range f.RecoveryCodes.V {
		for _, plain := range codes {
			if strings.Contains(c.Hash, strings.ReplaceAll(plain, "-", "")) {
				t.Fatal("a recovery code is stored in the clear")
			}
		}
	}
	assertNowhere(t, client, secret)
	for _, c := range codes {
		assertNowhere(t, client, c)
	}
	history, err := version.List(client.Context(), "pannier_users", edith.ID)
	if err != nil || history[0].Snapshot["second_factor"] != true || !slices.Equal(history[0].Changed, []string{"second_factor"}) {
		t.Fatalf("got %+v, %v; want a version naming second_factor", history[0], err)
	}

	// Signing in: the password alone signs nobody in.
	guest := client.NewBrowser()
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	guest.Get("/admin/").AssertGuest()
	guest.Get("/admin/two-factor").AssertOK().AssertInertia("TwoFactor").AssertProp("email", "edith@example.com").
		AssertProp("unreadable", false)

	// One step either side is accepted; this one, two steps late, is not.
	secondStep(guest, totpCode(t, client, secret, -2), false).AssertInvalidMessage("code",
		"This code is not right. Check that the clock of the device with the app is correct, and enter the newest code.")
	// The setup's own step was used, so it is refused as reused.
	secondStep(guest, totpCode(t, client, secret, 0), false).AssertInvalidMessage("code", "This code was already used. Wait for the next one.")
	client.Travel(30 * time.Second)
	secondStep(guest, totpCode(t, client, secret, 1), false).AssertRedirect("/admin/")
	guest.Get("/admin/").AssertOK().AssertAuthenticated()

	signedIn := events(t, client, audit.SignedIn)
	if signedIn[0].ActorID != edith.ID || signedIn[0].Data["second_factor"] != "totp" {
		t.Fatalf("got %+v, want a sign-in with a code", signedIn[0])
	}
	failed := events(t, client, audit.SignInFailed)
	if len(failed) != 2 || failed[0].Data["reason"] != "second_factor" || failed[0].Data["refused"] != accounts.FactorReused ||
		failed[1].Data["refused"] != accounts.FactorInvalid || failed[0].ActorID != edith.ID {
		t.Fatalf("got %+v", failed)
	}

	// The same code in another browser, in the same step, is refused.
	other := client.NewBrowser()
	testkit.SignIn(other, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	secondStep(other, totpCode(t, client, secret, 1), false).AssertInvalid("code")
	other.Get("/admin/").AssertGuest()

	// A passkey-free waiting sign-in ends after 5 minutes.
	client.Travel(6 * time.Minute)
	secondStep(other, totpCode(t, client, secret, 0), false).AssertRedirect("/admin/login")
	other.Get("/admin/").AssertGuest()
}

// Two requests with the same code at once: only one signs in.
func TestTOTPStepWorksOnceUnderConcurrentUse(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	secret, _ := setUpTOTP(t, client)
	edith := mustUser(t, client, "edith@example.com")
	client.Travel(30 * time.Second)
	code := totpCode(t, client, secret, 0)

	var wg sync.WaitGroup
	results := make([]error, 4)
	for i := range results {
		wg.Go(func() {
			results[i] = accounts.VerifyTOTP(db.Concurrent(client.Context()), edith.ID, code, client.Now())
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("%d uses succeeded, want exactly 1 (%v)", ok, results)
	}
}

// Five wrong codes, then one try every 30 seconds; a right code after the
// pause signs in.
func TestTOTPWrongCodesAreLimited(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	secret, _ := setUpTOTP(t, client)

	guest := client.NewBrowser()
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	for range 5 {
		secondStep(guest, "123456", false).AssertInvalid("code")
	}
	secondStep(guest, totpCode(t, client, secret, 1), false).AssertTooManyRequests().AssertHeaderPresent("Retry-After")
	// The limit is per user: another browser waits too.
	other := client.NewBrowser()
	testkit.SignIn(other, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	secondStep(other, totpCode(t, client, secret, 1), false).AssertTooManyRequests()
	throttled := 0
	for _, e := range events(t, client, audit.SignInFailed) {
		if e.Data["throttled"] == true {
			throttled++
		}
	}
	if throttled != 1 {
		t.Fatalf("got %d throttled events, want one per lockout", throttled)
	}
	client.Travel(31 * time.Second)
	secondStep(guest, totpCode(t, client, secret, 0), false).AssertRedirect("/admin/")
}

func TestRecoveryCodes(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	_, codes := setUpTOTP(t, client)

	guest := client.NewBrowser()
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	secondStep(guest, "AAAA-BBBB-CCCC-DDDD", true).AssertInvalidMessage("code", "This is not one of your unused recovery codes.")
	// Typed in lower case without dashes, it works, once.
	typed := strings.ToLower(strings.ReplaceAll(codes[3], "-", ""))
	secondStep(guest, typed, true).AssertRedirect("/admin/account#two-factor").AssertProp("secondFactor.recoveryLeft", float64(9)).
		AssertProp("flash.status", "You signed in with a recovery code. You have 9 left; make new ones below when you run low.")
	if e := events(t, client, audit.SignedIn)[0]; e.Data["second_factor"] != "recovery_code" {
		t.Fatalf("got %+v", e)
	}

	other := client.NewBrowser()
	testkit.SignIn(other, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	secondStep(other, codes[3], true).AssertInvalid("code")

	// New codes replace the old ones, after proving who you are.
	client.Travel(6 * time.Minute)
	client.From("/admin/account").PostJSON("/admin/account/two-factor/recovery-codes", nil).AssertForbidden().AssertJSONPath("confirm", true)
	client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "long-enough-password"}).AssertOK()
	fresh := strings.Split(client.From("/admin/account").PostJSON("/admin/account/two-factor/recovery-codes", nil).AssertRedirect("/admin/account").
		AssertProp("secondFactor.recoveryLeft", float64(10)).Prop[string]("flash.recoveryCodes"), "\n")
	if len(fresh) != 10 || slices.Contains(fresh, codes[0]) {
		t.Fatalf("got %v", fresh)
	}
	testkit.SignIn(other, "edith@example.com", "long-enough-password")
	secondStep(other, codes[0], true).AssertInvalid("code")
	secondStep(other, fresh[0], true).AssertRedirect("/admin/account#two-factor")
	history, _ := version.List(client.Context(), "pannier_users", edith.ID)
	if !slices.Equal(history[0].Changed, []string{"recovery_codes"}) {
		t.Fatalf("got %+v", history[0])
	}
}

// A password reset does not skip the code (ADR 0038, section 7).
func TestResetDoesNotSkipTheSecondFactor(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	secret, _ := setUpTOTP(t, client)

	out := client.Command("pannier:user edith@example.com --reset").AssertSuccessful().Stdout
	link := strings.TrimSpace(out[strings.Index(out, "http"):])
	path := link[strings.Index(link, "/admin/"):]
	guest := client.NewBrowser()
	guest.Get(path).AssertRedirect("/admin/reset")
	guest.From("/admin/reset").PostJSON("/admin/reset", map[string]any{"password": "another-long-password"}).
		AssertRedirect("/admin/two-factor").
		AssertProp("flash.status", "Your password was changed. Enter a code from your authenticator app to sign in.")
	guest.Get("/admin/").AssertGuest()
	client.Travel(30 * time.Second)
	secondStep(guest, totpCode(t, client, secret, 0), false).AssertRedirect("/admin/")
	guest.Get("/admin/").AssertAuthenticated()
	if e := events(t, client, audit.SignedIn)[0]; e.Data["reset"] != true || e.Data["second_factor"] != "totp" {
		t.Fatalf("got %+v", e)
	}
}

// A passkey is two factors on its own: no code after it.
func TestPasskeySkipsTheCode(t *testing.T) {
	// On the real clock: the WebAuthn library checks a challenge's expiry
	// against it.
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	setUpTOTP(t, client)
	a := passkeytest.New(passkeyOrigin)
	addPasskey(t, client, a)

	guest := client.NewBrowser()
	// A password waiting for its code, then a passkey instead.
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	res, _ := passkeySignIn(t, guest, a)
	res.AssertOK().AssertJSONPath("location", "/admin/")
	guest.Get("/admin/").AssertAuthenticated()
	guest.Get("/admin/two-factor").AssertRedirect("/admin/")
}

// An administrator whose role covers the user's removes their second
// factor; the user signs in with the password alone again.
func TestAdministratorRemovesSecondFactor(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	setUpTOTP(t, client)

	ada := client.NewBrowser()
	ada.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(ada, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	page := "/admin/users/" + edith.ID
	ada.Get(page).AssertProp("selected.user.secondFactor", true)
	ada.From(page).PostJSON(page+"/remove-second-factor", nil).AssertRedirect(page).AssertProp("selected.user.secondFactor", false).AssertProp("flash.status",
		"Two-step sign-in of Edith was removed. They sign in with their password alone until they set it up again.")

	history, _ := version.List(client.Context(), "pannier_users", edith.ID)
	if history[0].ActorName != "Ada" || history[0].Snapshot["second_factor"] != false {
		t.Fatalf("got %+v", history[0])
	}
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "long-enough-password").AssertRedirect("/admin/")

	// An editor cannot remove an administrator's.
	testkit.SignIn(ada, "ada@example.com", "long-enough-password")
	ada.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "long-enough-password"}).AssertOK()
	setUpTOTP(t, ada)
	admin := mustUser(t, client, "ada@example.com")
	client.From("/admin/users/"+admin.ID).PostJSON("/admin/users/"+admin.ID+"/remove-second-factor", nil).AssertRedirect("/admin/users/" + admin.ID)
	if on, _ := accounts.HasSecondFactor(client.Context(), admin.ID); !on {
		t.Fatal("an editor removed an administrator's second factor")
	}

	// The command does it from the server.
	client.Command("pannier:user ada@example.com --remove-second-factor").AssertSuccessful().AssertErrorOutputContains("Removed the second factor")
	client.Command("pannier:user ada@example.com --remove-second-factor").AssertSuccessful().AssertOutputContains("has no second factor")
}

// A backup restored under another APP_KEY: codes cannot be checked, a
// recovery code still signs in, and pannier:reencrypt moves a secret that
// a previous key reads.
func TestTOTPSecretUnderAnotherKey(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, map[string]string{"APP_PREVIOUS_KEYS": otherKey})
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	secret, codes := setUpTOTP(t, client)
	ctx := client.Context()

	// Sealed with the previous key: still read, and moved by reencrypt.
	if _, err := db.Table(accounts.FactorsTable).WhereEq("user_id", edith.ID).Update(ctx, db.Values{"totp_secret": other.EncryptString(secret)}); err != nil {
		t.Fatal(err)
	}
	client.Get("/admin/account").AssertProp("secondFactor.state", "previous_key")
	client.Command("pannier:doctor").AssertOutputContains("authenticator app secret needs a key of APP_PREVIOUS_KEYS")
	client.Command("pannier:reencrypt").AssertSuccessful().AssertErrorOutputContains("Moved 1 value(s)")
	client.Get("/admin/account").AssertProp("secondFactor.state", "ok")

	// Sealed with a key nobody has.
	stranger, _ := crypt.New("base64:"+strings.Repeat("A", 43)+"=", crypt.AES256GCM)
	if _, err := db.Table(accounts.FactorsTable).WhereEq("user_id", edith.ID).Update(ctx, db.Values{"totp_secret": stranger.EncryptString(secret)}); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:reencrypt").AssertFailed()
	guest := client.NewBrowser()
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	guest.Get("/admin/two-factor").AssertProp("unreadable", true)
	client.Travel(30 * time.Second)
	secondStep(guest, totpCode(t, client, secret, 0), false).AssertInvalidMessage("code",
		"Codes from your authenticator app cannot be checked on this server any more. Use a recovery code, or a passkey.")
	secondStep(guest, codes[0], true).AssertRedirect("/admin/account#two-factor").AssertProp("secondFactor.state", "unreadable").AssertProp("flash.status",
		"You signed in with a recovery code. Codes from your authenticator app cannot be checked on this server any more: turn two-step sign-in off and set it up again.")
	// Turning it off and on again works under the current key.
	guest.From("/admin/account").Delete("/admin/account/two-factor").AssertRedirect("/admin/account")
	guest.Get("/admin/account").AssertProp("secondFactor.on", false)
}

// API tokens are not asked for a code; deactivation ends a waiting sign-in;
// a service account has none.
func TestSecondFactorLeavesTokensAlone(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	plain := testkit.Token(t, client, "edith@example.com", "editor")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	setUpTOTP(t, client)
	client.NewBrowser().WithToken(plain).GetJSON("/api/v1/articles").AssertOK()

	guest := client.NewBrowser()
	testkit.SignIn(guest, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
	client.Command("pannier:user edith@example.com --deactivate").AssertSuccessful()
	guest.Get("/admin/two-factor").AssertRedirect("/admin/login")
}
