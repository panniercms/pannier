package tests

import (
	"slices"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/passkeytest"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover requiring a second factor per role (ADR 0038, note of
// 2026-12-11): off for every role by default, on with the Roles screen or
// pannier:role --require-second-factor, and then people of the role without
// TOTP or a passkey are sent to set one up and may not remove their last.

func TestNoRoleRequiresASecondFactorByDefault(t *testing.T) {
	client := newClient(t)
	roles, err := accounts.ListRoles(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.RequireSecondFactor {
			t.Fatalf("the %s role requires two-step sign-in by default", r.Name)
		}
		history, _ := version.List(client.Context(), r.TableName(), r.ID)
		for _, v := range history {
			if _, ok := v.Snapshot["require_second_factor"]; ok {
				t.Fatalf("the %s role's history names require_second_factor: %+v", r.Name, v)
			}
		}
	}
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/").AssertOK()
}

func TestRoleCommandRequiresSecondFactor(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role editor --require-second-factor --allow *=read").AssertSuccessful().
		AssertErrorOutputContains("1 person with the editor role has no two-step sign-in yet")
	editor, err := accounts.FindRole(client.Context(), "editor")
	if err != nil || !editor.RequireSecondFactor {
		t.Fatalf("got %+v, %v; want the editor role to require it", editor, err)
	}
	// Versioned as a role change, which Activity shows.
	history, _ := version.List(client.Context(), editor.TableName(), editor.ID)
	if !slices.Contains(history[0].Changed, "require_second_factor") || history[0].Snapshot["require_second_factor"] != true ||
		history[0].ActorName != "Command line" {
		t.Fatalf("got %+v; want a version naming require_second_factor", history[0])
	}
	ada := client.NewBrowser()
	testkit.SignIn(ada, "ada@example.com", "long-enough-password")
	ada.Get("/admin/activity?group=people").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("groups.0.entries.0.event", "role.updated").
			Equals("groups.0.entries.0.title", "Editor").
			Equals("groups.0.entries.0.data.require_second_factor", true).Etc()
	})

	// Without the flag, an update keeps it.
	client.Command("pannier:role editor --allow *=read,update").AssertSuccessful()
	if editor, _ = accounts.FindRole(client.Context(), "editor"); !editor.RequireSecondFactor {
		t.Fatal("an update without the flag turned it off")
	}
	client.Command("pannier:role editor --require-second-factor=false --allow *=read").AssertSuccessful()
	if editor, _ = accounts.FindRole(client.Context(), "editor"); editor.RequireSecondFactor {
		t.Fatal("--require-second-factor=false left it on")
	}
	history, _ = version.List(client.Context(), editor.TableName(), editor.ID)
	if _, ok := history[0].Snapshot["require_second_factor"]; ok || !slices.Contains(history[0].Changed, "require_second_factor") {
		t.Fatalf("got %+v; want a version turning it off", history[0])
	}
	client.Command("pannier:role editor --require-second-factor=maybe").AssertFailed()

	// A new role with it on; a copy keeps it.
	client.Command("pannier:role reviewer --label Reviewer --require-second-factor --allow *=read").AssertSuccessful()
	copied, err := accounts.DuplicateRole(client.Context(), console, "reviewer", func(_, label string) string { return label + " (copy)" })
	if err != nil || !copied.RequireSecondFactor {
		t.Fatalf("got %+v, %v; want the copy to require it too", copied, err)
	}
}

func TestRequiredSecondFactorSendsToSetup(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	plain := testkit.Token(t, client, "edith@example.com", "editor")
	client.Command("pannier:role editor --require-second-factor --allow *=read,create,update,publish,preview").AssertSuccessful()

	// After the password: straight to setting it up, and nothing else.
	testkit.SignIn(client, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor/required")
	client.Get("/admin/two-factor/required").AssertOK().AssertInertia("SecondFactorRequired").
		AssertProp("role", "Editor").AssertProp("done", false).AssertProp("required", true)
	for _, path := range []string{"/admin/", "/admin/collections/articles", "/admin/account", "/admin/users", "/admin/activity"} {
		client.Get(path).AssertRedirect("/admin/two-factor/required")
	}
	client.From("/admin/account").PostJSON("/admin/account/tokens", map[string]any{"name": "Laptop"}).
		AssertForbidden().AssertJSONPath("message", "Your role, Editor, requires two-step sign-in. Set it up before you continue.")
	client.GetJSON("/admin/notifications/summary").AssertForbidden()

	// API tokens are a separate credential and keep working.
	client.NewBrowser().WithToken(plain).GetJSON("/api/v1/articles").AssertOK()

	// Setting up an app is allowed; the recovery codes are shown once on
	// the same page, which then opens the admin.
	res := client.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor/setup", nil).AssertOK()
	secret, _ := res.JSON[map[string]any]()["secret"].(string)
	page := client.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor", map[string]any{"code": totpCode(t, client, secret, 0)}).
		AssertRedirect("/admin/two-factor/required").AssertProp("done", true)
	if codes := page.Prop[string]("flash.recoveryCodes"); codes == "" {
		t.Fatal("the recovery codes are not shown")
	}
	client.Get("/admin/two-factor/required").AssertRedirect("/admin/")
	client.Get("/admin/").AssertOK()

	// Signing out works while it is asked for.
	other := client.NewBrowser()
	other.Command("pannier:user grace@example.com --name Grace --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(other, "grace@example.com", "long-enough-password").AssertRedirect("/admin/two-factor/required")
	other.From("/admin/two-factor/required").PostJSON("/admin/logout", nil).AssertRedirect("/admin/login")
	other.Get("/admin/").AssertRedirect("/admin/login")
}

func TestRequiredSecondFactorAcceptsAPasskey(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role editor --require-second-factor --allow *=read").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor/required")
	a := passkeytest.New(passkeyOrigin)
	addPasskey(t, client, a)
	client.Get("/admin/two-factor/required").AssertRedirect("/admin/")
	client.Get("/admin/").AssertOK()
	// With a passkey, the next sign-in goes straight in.
	testkit.SignIn(client.NewBrowser(), "edith@example.com", "long-enough-password").AssertRedirect("/admin/")
}

func TestRequiredSecondFactorCannotBeRemovedLast(t *testing.T) {
	// On the real clock: the WebAuthn library checks a challenge's expiry
	// against it.
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith := mustUser(t, client, "edith@example.com")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	setUpTOTP(t, client)
	client.Command("pannier:role editor --require-second-factor --allow *=read").AssertSuccessful()

	// The last one stays, with a clear message.
	client.From("/admin/account").Delete("/admin/account/two-factor").AssertRedirect("/admin/account").
		AssertProp("flash.error", "Your role, Editor, requires two-step sign-in, so you cannot remove your last way to use it. Add a passkey or set up an authenticator app first.")
	if on, _ := accounts.HasSecondFactor(client.Context(), edith.ID); !on {
		t.Fatal("the last second factor was removed")
	}

	// With a passkey too, the app may go; then the passkey is the last.
	a := passkeytest.New(passkeyOrigin)
	id := addPasskey(t, client, a)
	client.From("/admin/account").Delete("/admin/account/two-factor").AssertRedirect("/admin/account").
		AssertProp("flash.status", "Two-step sign-in is off. You sign in with your password alone.")
	client.From("/admin/account").Delete("/admin/account/passkeys/"+id).AssertRedirect("/admin/account").
		AssertProp("flash.error", "Your role, Editor, requires two-step sign-in, so you cannot remove your last way to use it. Add a passkey or set up an authenticator app first.")
	if n, _ := accounts.CountPasskeys(client.Context(), edith.ID); n != 1 {
		t.Fatalf("got %d passkeys, want the last one kept", n)
	}

	// In Greek for someone who reads the admin in Greek.
	client.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	client.From("/admin/account").Delete("/admin/account/passkeys/"+id).AssertRedirect("/admin/account").
		AssertProp("flash.error", "Ο ρόλος σας, Editor, απαιτεί σύνδεση σε δύο βήματα, οπότε δεν μπορείτε να αφαιρέσετε τον τελευταίο τρόπο που έχετε γι’ αυτήν. Προσθέστε πρώτα ένα κλειδί πρόσβασης ή ρυθμίστε μια εφαρμογή ελέγχου ταυτότητας.")

	// An administrator may still remove it (a lost device); Edith is then
	// sent to set one up again.
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	ada := client.NewBrowser()
	testkit.SignIn(ada, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	page := "/admin/users/" + edith.ID
	ada.From(page).Delete(page+"/passkeys/"+id).AssertRedirect(page).AssertProp("flash.error", "")
	ada.Get("/admin/users").AssertProp("users.1.missingSecondFactor", true)
	client.Get("/admin/").AssertRedirect("/admin/two-factor/required")

	// Turning the requirement off lets people in again.
	client.Command("pannier:role editor --require-second-factor=false --allow *=read").AssertSuccessful()
	client.Get("/admin/").AssertOK()
}

// The last administrator, with no second factor, turns it on for their own
// role: they are sent to set one up, not locked out.
func TestLastAdministratorTurningItOnIsNotLockedOut(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	admin, _ := accounts.FindRole(client.Context(), "admin")

	page := client.Get("/admin/roles/admin").AssertOK().AssertProp("selected.role.requireSecondFactor", false)
	if n := page.Prop[float64]("selected.role.withoutSecondFactor"); n != 1 {
		t.Fatalf("got %v people without a second factor, want 1", n)
	}
	client.From("/admin/roles/admin").PatchJSON("/admin/roles/admin", map[string]any{
		"label": admin.Label, "description": admin.Description, "super": true,
		"permissions": map[string]any{}, "require_second_factor": true,
	})
	// Saved, and the next page is setting it up, not a locked door. (The
	// test client asks for JSON, so the page after the save refuses with
	// the reason; the admin's own requests are sent to the setup page.)
	if admin, _ = accounts.FindRole(client.Context(), "admin"); !admin.RequireSecondFactor {
		t.Fatal("the administrator role does not require it")
	}
	client.Get("/admin/roles").AssertRedirect("/admin/two-factor/required")
	client.Get("/admin/two-factor/required").AssertOK().AssertProp("role", "Administrator")

	// Setting it up works with the session they have, and the admin opens.
	res := client.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor/setup", nil).AssertOK()
	secret, _ := res.JSON[map[string]any]()["secret"].(string)
	client.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor", map[string]any{"code": totpCode(t, client, secret, 0)}).
		AssertRedirect("/admin/two-factor/required").AssertProp("done", true)
	client.Get("/admin/roles").AssertOK()

	// After 5 minutes, setting up asks who they are first, as on Account,
	// and their password still proves it.
	other := client.NewBrowser()
	other.Command("pannier:user ben@example.com --name Ben --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(other, "ben@example.com", "long-enough-password").AssertRedirect("/admin/two-factor/required")
	other.Get("/admin/roles").AssertRedirect("/admin/two-factor/required")
	client.Travel(6 * time.Minute)
	other.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor/setup", nil).AssertForbidden().AssertJSONPath("confirm", true)
	other.From("/admin/two-factor/required").PostJSON("/admin/account/confirm", map[string]any{"password": "long-enough-password"}).AssertOK()
	other.From("/admin/two-factor/required").PostJSON("/admin/account/two-factor/setup", nil).AssertOK()
}
