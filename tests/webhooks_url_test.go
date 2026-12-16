package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/version"
)

// Webhook URLs are stored encrypted with APP_KEY, as the secrets and
// headers are (ADR 0045, note of 2026-12-11): a URL often carries a token
// in its path or query. Versions keep it masked; people who may only read
// webhooks see it masked; pannier:reencrypt and pannier:doctor cover it.

const hookURL = "https://hooks.example.com/services/T0/B0/xoxb-very-secret?token=abc"

// rawURL is what the url column holds.
func rawURL(t *testing.T, client interface{ Context() context.Context }, id string) string {
	t.Helper()
	var rows []struct {
		URL string `db:"url"`
	}
	if err := db.Table(webhooks.Table).Select("url").WhereEq("id", id).GetInto(client.Context(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("read url: %v", err)
	}
	return rows[0].URL
}

func TestWebhookURLIsEncryptedAtRest(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, nil)
	ctx := client.Context()
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Slack", URL: hookURL, Events: []string{"record.*"}})
	if raw := rawURL(t, client, w.ID); strings.Contains(raw, "hooks.example.com") || strings.HasPrefix(raw, "http") {
		t.Fatalf("the url column holds %q", raw)
	}
	if w.URL != hookURL || w.MaskedURL != "https://hooks.example.com/…" {
		t.Fatalf("read back as %q, masked %q", w.URL, w.MaskedURL)
	}
	// A new path or query is a change of URL, though the masked form is the same.
	hooks := cms.System("Tests").Webhooks()
	if _, err := hooks.Update(ctx, w.ID, pannier.WebhookInput{Name: "Slack", URL: hookURL + "x", Events: []string{"record.*"}}); err != nil {
		t.Fatal(err)
	}
	versions, err := version.List(ctx, access.Webhooks, w.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions %v %v", versions, err)
	}
	for _, v := range versions {
		raw, _ := json.Marshal(v.Snapshot)
		if strings.Contains(string(raw), "xoxb") || v.Snapshot["url"] != "https://hooks.example.com/…" {
			t.Fatalf("a version holds %s", raw)
		}
	}
	if !strings.Contains(strings.Join(versions[0].Changed, ","), "url") {
		t.Fatalf("the update changed %v", versions[0].Changed)
	}

	// Someone who may only read webhooks sees the URL masked; someone who
	// may change them, whole.
	client.Command("pannier:role hookreader --label Reader --allow @webhooks=read").AssertSuccessful()
	client.Command("pannier:user reader@example.com --role hookreader --password long-enough-password").AssertSuccessful()
	client.Command("pannier:role hookeditor --label Hooks --allow @webhooks=read,update").AssertSuccessful()
	client.Command("pannier:user hooks@example.com --role hookeditor --password long-enough-password").AssertSuccessful()
	reader := cms.As(principalOf(t, client, "reader@example.com")).Webhooks()
	list, err := reader.List(ctx)
	if err != nil || len(list) != 1 || list[0].URL != "https://hooks.example.com/…" {
		t.Fatalf("a reader listed %+v %v", list, err)
	}
	if got, err := reader.Get(ctx, w.ID); err != nil || got.URL != "https://hooks.example.com/…" {
		t.Fatalf("a reader got %+v %v", got, err)
	}
	if got, err := cms.As(principalOf(t, client, "hooks@example.com")).Webhooks().Get(ctx, w.ID); err != nil || got.URL != hookURL+"x" {
		t.Fatalf("an editor got %+v %v", got, err)
	}
	testkit.SignIn(client, "reader@example.com", "long-enough-password")
	client.Get("/admin/webhooks/"+w.ID).AssertProp("webhook.url", "https://hooks.example.com/…").
		AssertProp("webhook.urlMasked", "https://hooks.example.com/…")
}

func TestMaskURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com":           "https://example.com",
		"https://example.com/":          "https://example.com",
		"https://example.com:8443/hook": "https://example.com:8443/…",
		"http://example.com/?token=1":   "http://example.com/…",
		"https://user:pw@example.com":   "https://example.com/…",
		"https://example.com#frag":      "https://example.com/…",
		"":                              "",
		"not a url":                     "…",
	} {
		if got := webhooks.MaskURL(in); got != want {
			t.Errorf("MaskURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// The migration encrypts the URLs saved in the clear before it, and masks
// those the versions kept; running it again changes nothing.
func TestWebhookURLMigrationEncryptsPlainRows(t *testing.T) {
	client, cms, _ := testkit.WebhookApp(t, nil)
	ctx := client.Context()
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "Slack", URL: hookURL, Events: []string{"record.*"}})
	// As a site saved it before the migration.
	if _, err := db.Table(webhooks.Table).WhereEq("id", w.ID).Update(ctx, db.Values{"url": hookURL}); err != nil {
		t.Fatal(err)
	}
	versions, _ := version.List(ctx, access.Webhooks, w.ID)
	snap := versions[0].Snapshot
	snap["url"] = hookURL
	if _, err := db.Table(version.Table).WhereEq("id", versions[0].ID).Update(ctx, db.Values{"snapshot": db.NewJSON(snap)}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := webhooks.URLMigration.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if raw := rawURL(t, client, w.ID); strings.HasPrefix(raw, "http") {
			t.Fatalf("the url column holds %q", raw)
		}
		if got, _ := webhooks.Find(ctx, w.ID); got.URL != hookURL {
			t.Fatalf("read back as %q", got.URL)
		}
		versions, _ = version.List(ctx, access.Webhooks, w.ID)
		if versions[0].Snapshot["url"] != "https://hooks.example.com/…" {
			t.Fatalf("the version keeps %v", versions[0].Snapshot["url"])
		}
	}
}

// A URL sealed with a key of APP_PREVIOUS_KEYS is still read, the doctor
// says so and pannier:reencrypt moves it; one no key reads is reported, and
// its messages fail without a request.
func TestWebhookURLUnderAnotherKey(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	client, cms, _ := testkit.WebhookApp(t, nil, "APP_PREVIOUS_KEYS", otherKey)
	ctx := client.Context()
	rec := testkit.NewReceiver(t)
	w, _ := testkit.CreateWebhook(t, client, cms, pannier.WebhookInput{Name: "CDN", URL: rec.Srv.URL + "/hook", Events: []string{"record.*"}})

	if _, err := db.Table(webhooks.Table).WhereEq("id", w.ID).Update(ctx, db.Values{"url": other.EncryptString(rec.Srv.URL + "/hook")}); err != nil {
		t.Fatal(err)
	}
	if got, _ := webhooks.Find(ctx, w.ID); got.URL != rec.Srv.URL+"/hook" || got.KeyState(ctx) != "previous_key" {
		t.Fatalf("read with the previous key: %q %s", got.URL, got.KeyState(ctx))
	}
	client.Command("pannier:doctor").AssertOutputContains("its URL, secret or headers are readable only with a key of APP_PREVIOUS_KEYS")
	client.Command("pannier:reencrypt").AssertSuccessful().AssertErrorOutputContains("Moved 1 value(s)")
	if got, _ := webhooks.Find(ctx, w.ID); got.KeyState(ctx) != "ok" {
		t.Fatalf("after reencrypt: %s", got.KeyState(ctx))
	}

	stranger, _ := crypt.New("base64:"+strings.Repeat("A", 43)+"=", crypt.AES256GCM)
	if _, err := db.Table(webhooks.Table).WhereEq("id", w.ID).Update(ctx, db.Values{"url": stranger.EncryptString(rec.Srv.URL + "/hook")}); err != nil {
		t.Fatal(err)
	}
	if got, _ := webhooks.Find(ctx, w.ID); !got.URLUnreadable() || got.KeyState(ctx) != "unreadable" {
		t.Fatalf("an unreadable URL: %+v", got)
	}
	client.Command("pannier:doctor").AssertOutputContains("its URL cannot be read with APP_KEY or APP_PREVIOUS_KEYS")
	client.Command("pannier:reencrypt").AssertErrorOutputContains("enter their URLs again")
	result, err := cms.System("Tests").Webhooks().Test(ctx, w.ID)
	if err != nil || result.Delivered || result.Error != webhooks.ErrSecret {
		t.Fatalf("a test to an unreadable URL: %+v %v", result, err)
	}
	if len(rec.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
	// Saving the URL again mends it.
	if _, err := cms.System("Tests").Webhooks().Update(ctx, w.ID, pannier.WebhookInput{Name: "CDN", URL: rec.Srv.URL + "/hook", Events: []string{"record.*"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := webhooks.Find(ctx, w.ID); got.URL != rec.Srv.URL+"/hook" || got.KeyState(ctx) != "ok" {
		t.Fatalf("after saving again: %+v", got)
	}
}
