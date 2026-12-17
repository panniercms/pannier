package pannier_test

import (
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/testkit"
)

// pannier:doctor's look at AI (ADR 0053, section 9): off without a key, a
// saved key no APP_KEY can read, and AI on without HTTPS in production.
func TestDoctorChecksAI(t *testing.T) {
	client, cms := testkit.NewAppWith(t, nil, laravel.Options{}, nil)
	ctx := client.Context()
	check := func(env map[string]string, appEnv, appURL string) map[string]doctor.Result {
		t.Helper()
		cms.SetAIEnv(ai.TestEnv(env))
		cfg := &config.Config{}
		cfg.App.Env, cfg.App.URL = config.Environment(appEnv), appURL
		out := map[string]doctor.Result{}
		for _, r := range cms.CheckAI(&doctor.Env{Ctx: ctx, Config: cfg, Wait: 5 * time.Second}) {
			out[r.Name] = r
		}
		return out
	}
	if r := check(nil, "local", "http://localhost")["ai"]; r.Status != doctor.StatusOK || r.Message != "off: no provider key is set" {
		t.Fatalf("ai = %+v, want off", r)
	}

	key := map[string]string{"PANNIER_AI_API_KEY": "sk-test-key-0123456789"}
	if r := check(key, "production", "http://example.com")["ai"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "without HTTPS") {
		t.Fatalf("ai = %+v, want a warning: production without HTTPS", r)
	}
	if r := check(key, "production", "https://example.com")["ai"]; r.Status != doctor.StatusOK || r.Message != "on: anthropic/claude-opus-5-5" {
		t.Fatalf("ai = %+v, want on with the default model", r)
	}
	remote := map[string]string{
		"PANNIER_AI_API_KEY": "sk-test-key-0123456789", "PANNIER_AI_PROVIDER": "openai",
		"PANNIER_AI_MODEL": "llama", "PANNIER_AI_BASE_URL": "http://models.example.com/v1",
	}
	if r := check(remote, "production", "https://example.com")["ai"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "models.example.com") {
		t.Fatalf("ai = %+v, want a warning: the provider over plain HTTP", r)
	}
	remote["PANNIER_AI_BASE_URL"] = "http://localhost:11434/v1"
	if r := check(remote, "production", "https://example.com")["ai"]; r.Status != doctor.StatusOK || r.Message != "on: openai/llama" {
		t.Fatalf("ai = %+v, want on: a server on this machine needs no HTTPS", r)
	}
	if r, ok := check(remote, "production", "https://example.com")["ai settings"]; ok {
		t.Fatalf("ai settings = %+v, want nothing to say", r)
	}

	// A reasoning or speed value from the environment that does not apply
	// is not sent, and said.
	remote["PANNIER_AI_REASONING"] = "maximum"
	if r := check(remote, "local", "http://localhost")["ai settings"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "PANNIER_AI_REASONING") {
		t.Fatalf("ai settings = %+v, want a warning for an unknown reasoning setting", r)
	}
	fast := map[string]string{"PANNIER_AI_API_KEY": "sk-test-key-0123456789", "PANNIER_AI_MODEL": "claude-haiku-5-5", "PANNIER_AI_SPEED": "fast"}
	if r := check(fast, "local", "http://localhost")["ai settings"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "claude-haiku-5-5 has no fast mode") {
		t.Fatalf("ai settings = %+v, want a warning for fast on a model without it", r)
	}

	// A saved key that no key in APP_KEY or APP_PREVIOUS_KEYS can read.
	now := time.Now().UTC()
	if err := db.Table(ai.SettingsTable).Insert(ctx, db.Values{
		"id": "0193e4a0-0000-7000-8000-000000000001", "provider": "anthropic", "model": "", "base_url": "",
		"api_key": "not-a-sealed-key", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	results := check(nil, "local", "http://localhost")
	if r := results["ai key"]; r.Status != doctor.StatusFail || !strings.Contains(r.Message, "cannot be read") {
		t.Fatalf("ai key = %+v, want a failure for a key no APP_KEY reads", r)
	}
	if r, ok := results["ai"]; ok {
		t.Fatalf("ai = %+v, want only the key's failure", r)
	}
}
