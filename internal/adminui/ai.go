package adminui

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/jsonbody"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// AI in the editor (ADR 0053): the AI settings screen beside Mail, the
// tasks (Translate and Alt text in phase 1; Shorten, Rewrite, Fix spelling
// and Search engine fields in phase 2), answered with JSON for the form to
// fill in unsaved, and the System page's section. The key never
// reaches the page: it gets whether one is saved, when and by whom, and the
// last four characters of a long one.

// aiPerMinute is how many AI requests one person may make a minute, on top
// of the site's own limits: a burst of clicks, not a day's work.
const aiPerMinute = 20

// aiPage is the AI settings screen. Whoever may read the mail settings
// sees it; whoever may change them may change it.
func (h *Handlers) aiPage(r *web.Request) *web.Response {
	if h.AI == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Mail); err != nil {
		return h.fail(r, err)
	}
	s, err := h.AI.Settings(r)
	if err != nil {
		return h.fail(r, err)
	}
	month, err := ai.MonthUsage(r, time.Now())
	if err != nil {
		return h.fail(r, err)
	}
	return inertia.Render("AI", inertia.Props{
		"ai": h.aiSettingsProps(r, s),
		"usage": map[string]any{
			"tokens": month.Tokens, "requests": month.Request, "start": month.Start,
		},
		"providers":    ai.Providers,
		"defaultModel": ai.DefaultModel,
		"fastModels":   ai.FastModels,
		"edge":         ai.AltTextEdge,
		"can":          map[string]any{"update": h.decision(r, h.Store.Can(r, principal(r), access.Update, access.Mail))},
	})
}

// aiSettingsProps are the settings as the page shows them, without the key.
func (h *Handlers) aiSettingsProps(r *web.Request, s ai.Settings) map[string]any {
	return map[string]any{
		"provider": s.ProviderOrDefault(), "model": s.Model, "modelInUse": s.ModelOrDefault(), "base_url": s.BaseURL,
		"monthly_tokens": s.MonthlyTokens, "daily_requests": s.DailyRequests,
		"reasoning": s.Reasoning, "speed": s.Speed,
		"key": map[string]any{
			"state": s.KeyState(r), "hint": s.KeyHint, "setAt": s.KeySetAt, "setBy": s.KeySetBy,
		},
		"locked": s.Locked, "on": s.On(r), "updatedAt": s.UpdatedAt, "updatedBy": s.UpdatedBy,
	}
}

// updateAI saves the AI settings.
func (h *Handlers) updateAI(r *web.Request) *web.Response {
	if h.AI == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[ai.Input](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if _, err := ai.Save(r, h.Store.Authorizer(), principal(r), h.AI.Env, in); err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			recordDenied(r, access.Update, access.Mail, denied.Decision.Reason)
		}
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.ai.saved"))
	return web.Back()
}

// aiModels lists the models the saved key may use, from the provider's
// models endpoint, for the model picker.
func (h *Handlers) aiModels(r *web.Request) *web.Response {
	if h.AI == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Update, access.Mail); err != nil {
		return h.aiFailed(r, err)
	}
	s, err := h.AI.Settings(r)
	if err != nil {
		return h.aiFailed(r, err)
	}
	provider, err := s.Open(r, h.AI.HTTP)
	if err != nil {
		return h.aiFailed(r, err)
	}
	models, err := provider.Models(r)
	if err != nil {
		return h.aiFailed(r, err)
	}
	if models == nil {
		models = []ai.Model{}
	}
	return web.JSON(map[string]any{"models": models})
}

type translateInput struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// From is the source locale, and Locale the one being edited.
	From   string `json:"from"`
	Locale string `json:"locale"`
}

// aiTranslate is "Translate from <locale>" on a record in another locale:
// the target locale's values, which the form fills in unsaved.
func (h *Handlers) aiTranslate(r *web.Request) *web.Response {
	if h.AI == nil || h.viewingAs(r) {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[translateInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	out, err := h.AI.Translate(r, principal(r), in.Collection, in.ID, in.From, in.Locale)
	if err != nil {
		return h.aiFailed(r, err)
	}
	return web.JSON(out)
}

type altTextInput struct {
	Media string `json:"media"`
	// Collection and ID name the record whose image field asked, for its
	// title; empty in the media library.
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Locale     string `json:"locale"`
}

// aiAltText is "Write alt text" in the media library and an image field's
// menu: one alt text, which the form fills in unsaved.
func (h *Handlers) aiAltText(r *web.Request) *web.Response {
	if h.AI == nil || h.viewingAs(r) {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[altTextInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	out, err := h.AI.AltTextFor(r, principal(r), in.Media, in.Collection, in.ID, in.Locale)
	if err != nil {
		return h.aiFailed(r, err)
	}
	return web.JSON(out)
}

type textInput struct {
	// Task is shorten, rewrite or fix_spelling.
	Task       string `json:"task"`
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Field      string `json:"field"`
	// Locale is the locale being edited.
	Locale string `json:"locale"`
	// Instruction is the person's few words for Rewrite.
	Instruction string `json:"instruction"`
	// Value is the field's value as the form holds it.
	Value any `json:"value"`
}

// aiText is Shorten, Rewrite and Fix spelling in a text field's menu: the
// field's new value, which the form shows beside the old one before it
// fills it in, unsaved.
func (h *Handlers) aiText(r *web.Request) *web.Response {
	if h.AI == nil || h.viewingAs(r) {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[textInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	out, err := h.AI.EditText(r, principal(r), in.Task, in.Collection, in.ID, in.Field, in.Locale, in.Instruction, in.Value)
	if err != nil {
		return h.aiFailed(r, err)
	}
	return web.JSON(out)
}

type seoAIInput struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Locale     string `json:"locale"`
	// Values are the form's values; only the title and the main text
	// field are read.
	Values map[string]any `json:"values"`
}

// aiSEO is "Suggest" in the Search engines card: a search title and
// description, which the form fills in unsaved.
func (h *Handlers) aiSEO(r *web.Request) *web.Response {
	if h.AI == nil || h.viewingAs(r) {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[seoAIInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	out, err := h.AI.SuggestSEO(r, principal(r), in.Collection, in.ID, in.Locale, in.Values)
	if err != nil {
		return h.aiFailed(r, err)
	}
	return web.JSON(out)
}

// aiDocument is what the editor of a saved record of c knows of AI's
// phase 2 tasks for the person: the fields whose menu offers Shorten,
// Rewrite and Fix spelling, and the search engine fields Suggest fills.
// Nil when AI is not theirs.
func (h *Handlers) aiDocument(r *web.Request, c *schema.Collection) map[string]any {
	p := principal(r)
	if h.sharedAI(r, p) == nil {
		return nil
	}
	locale := h.contentLocale(r)
	edit, err := h.AI.EditableFields(r, p, c.Name, locale)
	if err != nil {
		return nil
	}
	seo, err := h.AI.SEOFields(r, p, c.Name, locale)
	if err != nil {
		return nil
	}
	if edit == nil {
		edit = []string{}
	}
	if seo == nil {
		seo = []string{}
	}
	return map[string]any{"edit": edit, "seo": seo, "instruction": ai.MaxInstruction}
}

// aiFailed answers a task that did not run with one sentence: a refusal,
// a limit, a provider's failure in plain words, never its response.
func (h *Handlers) aiFailed(r *web.Request, err error) *web.Response {
	var (
		provider *ai.Error
		limit    *ai.LimitError
		invalid  *store.InvalidError
		denied   *store.DeniedError
	)
	switch {
	case errors.Is(err, store.ErrUnknownCollection), errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrNoMedia):
		return bulkProblem(http.StatusNotFound, h.text(r, i18n.M("server.bulk.gone")))
	case errors.Is(err, store.ErrNotImage):
		return bulkProblem(http.StatusUnprocessableEntity, h.text(r, i18n.M("server.ai.notImage")))
	case errors.As(err, &provider):
		if provider.Kind != ai.Unset {
			// The cause stays in the server's log, never on the page:
			// the provider's status and its own words, which tell a wrong
			// key from a missing permission or an unpaid account.
			laravel.Report(r, err)
			if cause := errors.Unwrap(provider); cause != nil {
				slog.WarnContext(r, "pannier: the AI provider's answer", "status", provider.Status, "cause", cause.Error())
			}
		}
		return bulkProblem(provider.StatusCode(), h.text(r, provider.Message()))
	case errors.As(err, &limit):
		return bulkProblem(limit.StatusCode(), h.text(r, limit.Text))
	case errors.As(err, &invalid):
		return bulkProblem(http.StatusUnprocessableEntity, h.refusal(r, err))
	case errors.As(err, &denied):
		return bulkProblem(http.StatusForbidden, h.reason(r, denied.Decision))
	}
	laravel.Report(r, err)
	return bulkProblem(http.StatusInternalServerError, h.text(r, i18n.M("server.ai.unavailable")))
}

// viewingAs reports whether an administrator is viewing the admin as
// someone else, which is read-only (ADR 0043): no AI then.
func (h *Handlers) viewingAs(r *web.Request) bool {
	shown, _ := h.viewing(r)
	return shown != nil
}

// sharedAI is what every page knows of AI for the person: whether its
// controls show, and the model. Nil when AI is off or not theirs.
func (h *Handlers) sharedAI(r *web.Request, p access.Principal) any {
	if h.AI == nil || h.viewingAs(r) || !h.Store.Can(r, p, access.Use, access.AI).Allowed {
		return nil
	}
	s, err := h.AI.Settings(r)
	if err != nil || !s.On(r) {
		return nil
	}
	// edge is the longer side of the copy Alt text sends, which the
	// admin says beside its button.
	return map[string]any{"model": s.ModelRef(), "edge": ai.AltTextEdge}
}

// formAI is what a form reports of AI's suggestions in a save: the cause,
// and the task that filled each field.
type formAI struct {
	cause version.AICause
	by    map[string]string
}

// aiNote reads the "_ai" a form sends with a save (ADR 0053, section 7):
// the tasks, the fields AI filled that the person did not edit, the model,
// and in "by" the task that filled each field. It returns the zero note
// when there is none to keep.
func aiNote(input map[string]any) formAI {
	raw, _ := input["_ai"].(map[string]any)
	delete(input, "_ai")
	if raw == nil {
		return formAI{}
	}
	strs := func(v any, keep func(string) bool) []string {
		list, _ := v.([]any)
		var out []string
		for _, item := range list {
			if s, ok := item.(string); ok && keep(s) && !slices.Contains(out, s) && len(out) < 200 {
				out = append(out, s)
			}
		}
		return out
	}
	tasks := strs(raw["tasks"], func(s string) bool { return slices.Contains(ai.Tasks, s) })
	fields := strs(raw["fields"], func(s string) bool { return s != "" && len(s) <= 100 && !strings.HasPrefix(s, "_") })
	model, _ := raw["model"].(string)
	model = strings.TrimSpace(model)
	if len(model) > 200 || len(tasks) == 0 || len(fields) == 0 {
		return formAI{}
	}
	var by map[string]string
	if m, ok := raw["by"].(map[string]any); ok {
		by = map[string]string{}
		for field, v := range m {
			if task, ok := v.(string); ok && slices.Contains(fields, field) && slices.Contains(tasks, task) {
				by[field] = task
			}
		}
	}
	return formAI{cause: version.AICause{Tasks: tasks, Fields: fields, Model: model}, by: by}
}

// withAI returns ctx carrying the form's AI note for the record id of
// subject, when it has one.
func withAI(ctx context.Context, subject, id string, note formAI) context.Context {
	if len(note.cause.Fields) == 0 {
		return ctx
	}
	return store.WithAI(ctx, subject, id, note.cause, note.by)
}

// aiSystem is the System page's section on AI: the provider and model, the
// limits and this month's usage per model and per person (the page is for
// full access only). Nil without AI.
func (h *Handlers) aiSystem(r *web.Request) any {
	if h.AI == nil {
		return nil
	}
	s, err := h.AI.Settings(r)
	if err != nil {
		laravel.Report(r, err)
		return nil
	}
	month, err := ai.MonthUsage(r, time.Now())
	if err != nil {
		laravel.Report(r, err)
		return nil
	}
	return map[string]any{
		"on": s.On(r), "provider": s.ProviderOrDefault(), "model": s.ModelOrDefault(), "baseURL": s.BaseURL,
		"monthlyTokens": s.MonthlyTokens, "dailyRequests": s.DailyRequests, "usage": month, "edge": ai.AltTextEdge,
		"locked": s.Locked,
	}
}

// aiFilter reports whether Activity offers its "AI assisted" filter: on a
// site with a provider key, or when the URL asks for it.
func (h *Handlers) aiFilter(r *web.Request) bool {
	if q := r.URL.Query().Get("ai"); q == "1" || q == "true" {
		return true
	}
	if h.AI == nil {
		return false
	}
	s, err := h.AI.Settings(r)
	return err == nil && s.HasKey()
}
