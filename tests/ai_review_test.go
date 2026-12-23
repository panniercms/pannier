package tests

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes of the review of AI in the editor (ADR 0053, note of
// 2026-12-17): a key goes only where it was set, Translate checks the
// record as a save does, limits hold under concurrent requests, and the
// text tasks follow the store's locale rules and leave alone what code and
// record actions set. Every provider is a fake on a loopback port.

// A saved key is bound to the provider and address it was saved for:
// changing either without a new key removes it, so the key never reaches
// the new address.
func TestAISavedKeyIsBoundToItsAddress(t *testing.T) {
	first := newFakeAI(t, frenchAnswer(t))
	second := newFakeAI(t, frenchAnswer(t))
	site := newAISite(t, nil, false)
	ctx := site.client.Context()
	put := func(values map[string]any) {
		t.Helper()
		site.client.From("/admin/ai").PutJSON("/admin/ai", values).AssertRedirect("/admin/ai")
	}
	site.signIn(t, "ada@example.com")
	put(map[string]any{"provider": "anthropic", "api_key": aiKey, "base_url": first.srv.URL})

	// The address changes, the key field stays empty: the key is gone and
	// AI is off, and nothing reaches either address.
	put(map[string]any{"provider": "anthropic", "base_url": second.srv.URL})
	s, err := ai.Load(ctx, ai.TestEnv(nil))
	if err != nil || s.KeyState(ctx) != ai.KeyNone || s.On(ctx) || s.BaseURL != second.srv.URL {
		t.Fatalf("after a new address the key is %q, on %v, address %q (%v)", s.KeyState(ctx), s.On(ctx), s.BaseURL, err)
	}
	if keys, _ := db.Table(ai.SettingsTable).WhereNotNull("api_key").Count(ctx); keys != 0 {
		t.Fatal("the key is still stored")
	}
	site.client.Get("/admin/ai/models").AssertStatus(http.StatusServiceUnavailable)
	site.signIn(t, "mary@example.com")
	site.translate("fr").AssertStatus(http.StatusServiceUnavailable)
	if first.count()+second.count() != 0 {
		t.Fatalf("the providers got %d and %d requests", first.count(), second.count())
	}
	events, _ := audit.List(ctx, audit.Query{Events: []string{audit.AISettingsChanged}})
	if len(events) != 2 || !strings.Contains(strings.Join(toStrings(events[0].Data["fields"]), ","), "api_key") {
		t.Fatalf("the removal is not logged: %+v", events)
	}

	// A new key in the same save as the address is kept, and used there.
	site.signIn(t, "ada@example.com")
	const second2 = "sk-ant-second-key-0123456789"
	put(map[string]any{"provider": "anthropic", "base_url": second.srv.URL, "api_key": second2})
	site.signIn(t, "mary@example.com")
	site.translate("fr").AssertOK()
	if got := second.last(t).Header.Get("Authorization"); got != "Bearer "+second2 {
		t.Fatalf("the second address got %q", got)
	}

	// Changing the provider removes it too; the same values keep it.
	site.signIn(t, "ada@example.com")
	put(map[string]any{"provider": "anthropic", "base_url": second.srv.URL + "/", "monthly_tokens": 1000})
	if s, _ := ai.Load(ctx, ai.TestEnv(nil)); s.KeyState(ctx) != ai.KeySet {
		t.Fatal("saving the same address removed the key")
	}
	put(map[string]any{"provider": "openai", "base_url": second.srv.URL + "/v1", "model": "local-model"})
	if s, _ := ai.Load(ctx, ai.TestEnv(nil)); s.KeyState(ctx) != ai.KeyNone {
		t.Fatal("a new provider kept the key")
	}
}

func toStrings(v any) []string {
	var out []string
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		for _, s := range list {
			if s, ok := s.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// saveAIRow writes the settings row as an earlier save left it.
func saveAIRow(t *testing.T, site *aiSite, provider, baseURL, key string) {
	t.Helper()
	ctx := site.client.Context()
	sealed, err := crypt.EncryptString(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.Table(ai.SettingsTable).Insert(ctx, db.Values{
		"id": uuid.Must(uuid.NewV7()).String(), "provider": provider, "model": "", "base_url": baseURL,
		"api_key": sealed, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
}

// A key from the environment goes only to the provider and address the
// environment sets: a saved address does not apply while it is set, and
// the screen shows those fields as set by the environment.
func TestAIEnvironmentKeyGoesOnlyWhereTheEnvironmentSays(t *testing.T) {
	first := newFakeAI(t, frenchAnswer(t))
	second := newFakeAI(t, frenchAnswer(t))
	site := newAISite(t, anthropicEnv(first), false)
	ctx := site.client.Context()
	saveAIRow(t, site, "anthropic", second.srv.URL, "sk-ant-saved-key-0123456789")

	site.signIn(t, "ada@example.com")
	site.client.From("/admin/ai").PutJSON("/admin/ai", map[string]any{"provider": "openai", "base_url": second.srv.URL + "/v1", "model": "m"}).
		AssertRedirect("/admin/ai")
	site.client.Get("/admin/ai").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("ai.provider", ai.Anthropic).Equals("ai.base_url", first.srv.URL).
			Equals("ai.locked.provider", "PANNIER_AI_API_KEY").Equals("ai.locked.base_url", "PANNIER_AI_BASE_URL").Etc()
	})
	site.signIn(t, "mary@example.com")
	site.translate("fr").AssertOK()
	if second.count() != 0 || first.count() != 1 {
		t.Fatalf("the saved address got %d requests, the environment's %d", second.count(), first.count())
	}
	if got := first.last(t).Header.Get("Authorization"); got != "Bearer "+aiKey {
		t.Fatalf("the environment's address got %q", got)
	}

	// Without PANNIER_AI_BASE_URL, the provider's own address: never the
	// saved one, whatever the saved provider.
	s, err := ai.Load(ctx, ai.TestEnv(map[string]string{"PANNIER_AI_API_KEY": aiKey}))
	if err != nil || s.BaseURL != "" || s.ProviderOrDefault() != ai.Anthropic || s.Locked[ai.FieldBaseURL] != "PANNIER_AI_API_KEY" {
		t.Fatalf("with only the key in the environment: provider %q, address %q, locked %v (%v)", s.ProviderOrDefault(), s.BaseURL, s.Locked, err)
	}
}

// An environment that holds an empty PANNIER_AI_API_KEY means no key: the
// saved one does not apply, and AI is off. (The server's own environment
// reads an empty variable as unset, as Laravel reads every variable: the
// field is then not locked, and the saved key applies and can be removed.)
func TestAIEmptyEnvironmentKeyTurnsAIOff(t *testing.T) {
	fake := newFakeAI(t, frenchAnswer(t))
	site := newAISite(t, nil, false)
	ctx := site.client.Context()
	saveAIRow(t, site, "anthropic", fake.srv.URL, aiKey)
	if s, _ := ai.Load(ctx, ai.TestEnv(nil)); !s.On(ctx) {
		t.Fatal("the saved key does not apply")
	}
	s, err := ai.Load(ctx, ai.TestEnv(map[string]string{"PANNIER_AI_API_KEY": ""}))
	if err != nil || s.KeyState(ctx) != ai.KeyNone || s.On(ctx) || s.HasKey() || s.KeyHint != "" {
		t.Fatalf("with an empty key in the environment: %q, on %v (%v)", s.KeyState(ctx), s.On(ctx), err)
	}
	if _, err := s.Open(ctx, nil); ai.KindOf(err) != ai.Unset {
		t.Fatalf("Open with an empty key: %v", err)
	}
}

// Translate checks the record as a save would: a role that may update
// only its own records translates its own, never someone else's.
func TestAITranslateChecksTheRecord(t *testing.T) {
	fake := newFakeAI(t, frenchAnswer(t))
	site := newAISite(t, anthropicEnv(fake), false)
	ctx := site.client.Context()
	if _, err := accounts.UpdateRole(ctx, access.SystemPrincipal("Test"), "translator", accounts.RoleInput{
		Label: "Translator",
		Permissions: map[string][]access.Action{
			"pages": {access.Read, access.Create, access.Own(access.Update)}, access.AI: {access.Use},
		},
	}); err != nil {
		t.Fatal(err)
	}
	mary, err := accounts.FindUserByEmail(ctx, "mary@example.com")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := engine.Store(site.cms).CreateIn(ctx, mary.Principal(), "pages", "en", map[string]any{"title": "Hello harbour"})
	if err != nil {
		t.Fatal(err)
	}
	site.signIn(t, "mary@example.com")
	translate := func(id string) *webtest.Response {
		return site.client.From("/admin/collections/pages/"+id).PostJSON("/admin/ai/translate", map[string]any{
			"collection": "pages", "id": id, "from": "en", "locale": "fr",
		})
	}
	translate(site.page).AssertForbidden()
	if fake.count() != 0 {
		t.Fatal("someone else's page reached the provider")
	}
	events, _ := audit.List(ctx, audit.Query{Events: []string{audit.AIRefused}})
	if len(events) != 1 || events[0].Data["reason"] != "permission" || events[0].Data["task"] != ai.TaskTranslate {
		t.Fatalf("ai.refused: %+v", events)
	}
	translate(mine["id"].(string)).AssertOK()
	if fake.count() != 1 {
		t.Fatalf("the provider got %d requests, want 1", fake.count())
	}
}

// With one request a day, two at the same time: one is answered, the other
// gets the limit's sentence and never reaches the provider. The fake holds
// the first answer until a second request arrives, or a while.
func TestAIDailyLimitHoldsUnderConcurrentRequests(t *testing.T) {
	fake := newFakeAI(t, nil)
	answer := frenchAnswer(t)
	fake.set(func(w http.ResponseWriter, req fakeRequest) {
		for deadline := time.Now().Add(1500 * time.Millisecond); fake.count() < 2 && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		answer(w, req)
	})
	site := newAISite(t, anthropicEnv(fake), false)
	site.signIn(t, "ada@example.com")
	site.client.From("/admin/ai").PutJSON("/admin/ai", map[string]any{"daily_requests": 1}).AssertRedirect("/admin/ai")

	browsers := []*laraveltest.Client{site.client.NewBrowser(), site.client.NewBrowser()}
	for _, b := range browsers {
		testkit.SignIn(b, "mary@example.com", testkit.Password).AssertRedirect("/admin/")
	}
	messages := make([]string, 2)
	got := burst(2, func(i int) *webtest.Response {
		res := browsers[i].From("/admin/collections/pages/"+site.page).PostJSON("/admin/ai/translate", map[string]any{
			"collection": "pages", "id": site.page, "from": "en", "locale": "fr",
		})
		if res.Status == http.StatusTooManyRequests {
			messages[i], _ = res.JSON[map[string]any]()["message"].(string)
		}
		return res
	})
	if got[http.StatusOK] != 1 || got[http.StatusTooManyRequests] != 1 {
		t.Fatalf("two requests with one allowed got %v", got)
	}
	if fake.count() != 1 {
		t.Fatalf("the provider got %d requests, want 1", fake.count())
	}
	if !strings.Contains(strings.Join(messages, ""), "You have used today's 1 AI request.") {
		t.Fatalf("messages: %q", messages)
	}
	rows, _ := db.Table(ai.UsageTable).Count(site.client.Context())
	pending, _ := db.Table(ai.UsageTable).WhereEq("failure", string(ai.Pending)).Count(site.client.Context())
	if rows != 1 || pending != 0 {
		t.Fatalf("usage rows: %d, %d pending", rows, pending)
	}
}

// The text tasks follow the store's locale rules: a field that is the same
// in every language is saved in the default locale, so a role limited to
// German may not have AI change it. Fields that code or record actions set
// are never offered nor sent.
func TestAITextTasksFollowTheLocaleRules(t *testing.T) {
	fake := newFakeAI(t, editAnswer(t, func(s string) string { return s + "!" }))
	site := newAISite(t, anthropicEnv(fake), false, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "pages" {
				c.Fields = append(c.Fields, schema.LongText("status_note", schema.Localized, schema.SetByActions))
			}
		}
	})
	ctx := site.client.Context()
	if _, err := accounts.UpdateRole(ctx, access.SystemPrincipal("Test"), "translator", accounts.RoleInput{
		Label: "Translator", Locales: []string{"de"},
		Permissions: map[string][]access.Action{"pages": {access.Read, access.Update}, access.AI: {access.Use}},
	}); err != nil {
		t.Fatal(err)
	}
	site.signIn(t, "mary@example.com")
	site.edit(ai.TaskRewrite, "shared", "de", "SHARED-VALUE", "").AssertForbidden()
	site.edit(ai.TaskShorten, "summary", "de", "Eine Zusammenfassung", "").AssertOK()
	site.edit(ai.TaskShorten, "status_note", "de", "Bestätigt", "").AssertUnprocessable()
	if fake.count() != 1 {
		t.Fatalf("the provider got %d requests, want 1", fake.count())
	}

	mary, _ := accounts.FindUserByEmail(ctx, "mary@example.com")
	svc := &ai.Service{Store: engine.Store(site.cms)}
	edit, err := svc.EditableFields(ctx, mary.Principal(), "pages", "de")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "status_note"} {
		if slices.Contains(edit, name) {
			t.Fatalf("the menu is offered on %s: %v", name, edit)
		}
	}
	fields, _ := svc.TranslateFields(ctx, mary.Principal(), "pages")
	for _, f := range fields {
		if f.Name == "status_note" {
			t.Fatal("Translate sends a field record actions set")
		}
	}
}

// The cause names only the tasks of the fields the save changed: a search
// title AI suggested that equals the saved one is not a change, so its task
// is not named beside the rewrite that was.
func TestAICauseKeepsTheTasksOfTheFieldsItKeeps(t *testing.T) {
	fake := newFakeAI(t, frenchAnswer(t))
	site := newAISite(t, anthropicEnv(fake), false)
	site.signIn(t, "mary@example.com")
	url := "/admin/collections/pages/" + site.page
	site.client.From(url).PatchJSON(url, map[string]any{
		"summary": "Welcome to the old harbour.", schema.SEOTitle: "Hello harbour | Site",
		"_ai": map[string]any{
			"tasks": []string{ai.TaskRewrite, ai.TaskSEO}, "fields": []string{"summary", schema.SEOTitle},
			"by": map[string]string{"summary": ai.TaskRewrite, schema.SEOTitle: ai.TaskSEO}, "model": "anthropic/claude-opus-5-5",
		},
	}).AssertRedirect(url)
	history, err := version.List(site.client.Context(), "pages", site.page)
	if err != nil {
		t.Fatal(err)
	}
	cause := history[0].Cause.AI
	if cause == nil || strings.Join(cause.Fields, ",") != "summary" || strings.Join(cause.Tasks, ",") != ai.TaskRewrite {
		t.Fatalf("the cause is %+v", cause)
	}
}
