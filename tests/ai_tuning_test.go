package tests

import (
	"net/http"
	"slices"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/audit"
)

// The reasoning setting, for an OpenAI-compatible service, and the speed,
// for both providers (ADR 0053, note of 2026-12-17): saved, checked,
// locked by the environment, logged, and sent only when chosen. Every
// provider is a fake on a loopback port.

// openAIAlt answers Alt text as Chat Completions does.
func openAIAlt(w http.ResponseWriter, _ fakeRequest) {
	writeJSON(w, http.StatusOK, map[string]any{
		"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "A harbour."}}},
		"usage":   map[string]any{"prompt_tokens": 9, "completion_tokens": 3},
	})
}

func (s *aiSite) altText(t *testing.T) {
	t.Helper()
	s.client.From("/admin/media").PostJSON("/admin/ai/alt-text", map[string]any{"media": s.media}).AssertOK()
}

func TestAIReasoningAndSpeedAreSavedAndSent(t *testing.T) {
	fake := newFakeAI(t, openAIAlt)
	site := newAISite(t, nil, false)
	ctx := site.client.Context()
	put := func(values map[string]any) *webtest.Response {
		t.Helper()
		return site.client.From("/admin/ai").PutJSON("/admin/ai", values)
	}
	openai := map[string]any{"provider": "openai", "base_url": fake.srv.URL + "/v1", "model": "gpt-test", "api_key": aiKey}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range openai {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	site.signIn(t, "ada@example.com")

	// Unknown values are field errors, and nothing is saved.
	put(with(map[string]any{"reasoning": "max", "speed": "turbo"})).AssertUnprocessable().
		AssertJSONPath("errors.reasoning.0", "Choose The service's default, Low, Medium or High.").
		AssertJSONPath("errors.speed.0", "Choose Standard or Fast.")

	// The service's default and Standard send nothing.
	put(openai).AssertRedirect("/admin/ai")
	site.signIn(t, "mary@example.com")
	site.altText(t)
	for _, field := range []string{"reasoning_effort", "service_tier"} {
		if _, ok := fake.last(t).Body[field]; ok {
			t.Fatalf("%s went unasked: %s", field, fake.last(t).Raw)
		}
	}

	// Low and Fast are saved, shown, logged and sent.
	site.signIn(t, "ada@example.com")
	put(with(map[string]any{"reasoning": "low", "speed": "fast"})).AssertRedirect("/admin/ai")
	site.client.Get("/admin/ai").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("ai.reasoning", "low").Equals("ai.speed", "fast").Etc()
	})
	events, err := audit.List(ctx, audit.Query{Events: []string{audit.AISettingsChanged}})
	if err != nil || len(events) == 0 {
		t.Fatalf("ai.settings_changed: %+v, %v", events, err)
	}
	if fields := toStrings(events[0].Data["fields"]); !slices.Contains(fields, ai.FieldReasoning) || !slices.Contains(fields, ai.FieldSpeed) {
		t.Fatalf("the event lists %v", fields)
	}
	site.signIn(t, "mary@example.com")
	site.altText(t)
	if body := fake.last(t).Body; body["reasoning_effort"] != "low" || body["service_tier"] != "priority" {
		t.Fatalf("the request is %s", fake.last(t).Raw)
	}

	// Anthropic keeps effort low: its save stores no reasoning setting.
	// Fast needs a model that has it.
	site.signIn(t, "ada@example.com")
	put(map[string]any{"provider": "anthropic", "model": "claude-haiku-5-5", "reasoning": "high", "speed": "fast"}).AssertUnprocessable().
		AssertJSONPath("errors.speed.0", "Claude Haiku 5.5 has no fast mode. Choose Standard, or a model that has it.")
	put(map[string]any{"provider": "anthropic", "reasoning": "high", "speed": "fast"}).AssertRedirect("/admin/ai")
	s, err := ai.Load(ctx, ai.TestEnv(nil))
	if err != nil || s.Reasoning != "" || s.Speed != ai.SpeedFast || s.SpeedInUse() != ai.SpeedFast {
		t.Fatalf("after an Anthropic save: reasoning %q, speed %q (%v)", s.Reasoning, s.Speed, err)
	}
}

func TestAIEnvironmentLocksReasoningAndSpeed(t *testing.T) {
	fake := newFakeAI(t, openAIAlt)
	env := map[string]string{
		"PANNIER_AI_PROVIDER": "openai", "PANNIER_AI_MODEL": "gpt-test", "PANNIER_AI_BASE_URL": fake.srv.URL + "/v1",
		"PANNIER_AI_API_KEY": aiKey, "PANNIER_AI_REASONING": " medium ", "PANNIER_AI_SPEED": "fast",
	}
	site := newAISite(t, env, false)
	ctx := site.client.Context()
	site.signIn(t, "ada@example.com")
	// Locked fields are ignored, even with values that would be refused.
	site.client.From("/admin/ai").PutJSON("/admin/ai", map[string]any{"reasoning": "max", "speed": "turbo"}).AssertRedirect("/admin/ai")
	site.client.Get("/admin/ai").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("ai.reasoning", "medium").Equals("ai.speed", "fast").
			Equals("ai.locked.reasoning", "PANNIER_AI_REASONING").Equals("ai.locked.speed", "PANNIER_AI_SPEED").Etc()
	})
	if events, _ := audit.List(ctx, audit.Query{Events: []string{audit.AISettingsChanged}}); len(events) != 0 {
		t.Fatalf("a save that changed nothing was logged: %+v", events)
	}
	site.signIn(t, "mary@example.com")
	site.altText(t)
	if body := fake.last(t).Body; body["reasoning_effort"] != "medium" || body["service_tier"] != "priority" {
		t.Fatalf("the request is %s", fake.last(t).Raw)
	}
}

// Fast through Anthropic, set by the environment: speed "fast" with the
// default refusal fallback.
func TestAIAnthropicFastFromTheEnvironment(t *testing.T) {
	fake := newFakeAI(t, frenchAnswer(t))
	env := anthropicEnv(fake)
	env["PANNIER_AI_SPEED"] = "fast"
	site := newAISite(t, env, false)
	site.signIn(t, "mary@example.com")
	site.translate("fr").AssertOK()
	if body := fake.last(t).Body; body["speed"] != "fast" || body["fallbacks"] != "default" {
		t.Fatalf("the request is %s", fake.last(t).Raw)
	}
}

// Anthropic pointed at OpenAI's own API never works and would send the
// Anthropic key to OpenAI: an address carried over from the other provider
// is refused, while a gateway's address is kept.
func TestAIAnthropicRefusesOpenAIsAddress(t *testing.T) {
	site := newAISite(t, nil, false)
	site.signIn(t, "ada@example.com")
	put := func(values map[string]any) *webtest.Response {
		t.Helper()
		return site.client.From("/admin/ai").PutJSON("/admin/ai", values)
	}
	put(map[string]any{"provider": "anthropic", "base_url": "https://api.openai.com/v1", "api_key": aiKey}).
		AssertUnprocessable().
		AssertJSONPath("errors.base_url.0", "This is OpenAI's address. Leave it empty for Anthropic's own API, or enter the address of a service that speaks Anthropic's format.")
	put(map[string]any{"provider": "anthropic", "base_url": "https://API.OpenAI.com", "api_key": aiKey}).AssertUnprocessable()
	put(map[string]any{"provider": "anthropic", "base_url": "https://gateway.example.com/anthropic", "api_key": aiKey}).AssertRedirect("/admin/ai")
	put(map[string]any{"provider": "openai", "base_url": "https://api.openai.com/v1", "model": "gpt-test", "api_key": aiKey}).AssertRedirect("/admin/ai")
}
