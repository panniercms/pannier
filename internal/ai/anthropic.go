package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// anthropicProvider calls Anthropic's Messages API through the official Go
// SDK (ADR 0053, section 2), which retries rate limits and overloads and
// types the responses. Requests run at effort low, send no thinking or
// sampling settings, ask for JSON with structured outputs, and opt into
// the server-side refusal fallback where the model has one. Fast sends
// speed "fast", which only some models have (FastModels).
type anthropicProvider struct {
	client anthropic.Client
	model  string
	fast   bool
}

// maxTokens is the ceiling of an answer: a translated article fits, and a
// request this size stays well within the SDK's non-streaming limits.
const maxTokens = 16000

func newAnthropic(cfg Config) *anthropicProvider {
	model := cfg.Model
	if model == "" {
		model = DefaultModel
	}
	opts := []option.RequestOption{
		// Only the settings' key: nothing from the server's environment
		// (ANTHROPIC_API_KEY, a profile on disk) or its base URL.
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(cfg.Key),
		option.WithHTTPClient(cfg.HTTP),
		option.WithMaxRetries(2),
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(cfg.BaseURL, "/")+"/"))
	}
	return &anthropicProvider{client: anthropic.NewClient(opts...), model: model, fast: cfg.Speed == SpeedFast}
}

func (a *anthropicProvider) Text(ctx context.Context, system, text string) (Answer, error) {
	return a.send(ctx, system, []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(text)}, nil)
}

func (a *anthropicProvider) Image(ctx context.Context, system, text string, img Image) (Answer, error) {
	return a.send(ctx, system, []anthropic.BetaContentBlockParamUnion{
		anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data: base64.StdEncoding.EncodeToString(img.Data), MediaType: anthropic.BetaBase64ImageSourceMediaType(img.MediaType),
		}),
		anthropic.NewBetaTextBlock(text),
	}, nil)
}

func (a *anthropicProvider) JSON(ctx context.Context, system, text string, schema map[string]any) (Answer, error) {
	return a.send(ctx, system, []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(text)}, schema)
}

func (a *anthropicProvider) send(ctx context.Context, system string, content []anthropic.BetaContentBlockParamUnion, schema map[string]any) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	params := anthropic.BetaMessageNewParams{
		Model:     a.model,
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(content...)},
		// Short, well-specified tasks: the most capable model at low
		// effort (ADR 0053, section 2).
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortLow},
	}
	if schema != nil {
		params.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
	}
	if a.fast {
		// Fast mode: sooner, at twice the price, with a rate limit of its
		// own. A 429 says so like any other; it is never retried at
		// standard speed behind the administrator's back.
		params.Speed = anthropic.BetaMessageNewParamsSpeedFast
	}
	if fallbackModel(a.model) {
		// A request a safety check declines is served by another model,
		// not dropped (ADR 0053, section 2). The default form sets no
		// speed for the fallback, so under this beta the fallback runs
		// fast only where the organisation can use fast mode on that
		// model, and at standard speed otherwise: a fast request never
		// fails because its fallback model has no fast mode.
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	msg, err := a.client.Beta.Messages.New(ctx, params)
	if err != nil {
		return Answer{}, a.error(ctx, err)
	}
	answer := Answer{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return answer, &Error{Kind: Refused}
	case anthropic.BetaStopReasonMaxTokens:
		return answer, &Error{Kind: BadAnswer}
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	answer.Text = text.String()
	if strings.TrimSpace(answer.Text) == "" {
		return answer, &Error{Kind: BadAnswer}
	}
	return answer, nil
}

// fallbackModel reports whether a model takes the server-side refusal
// fallback in its default form.
func fallbackModel(model string) bool {
	for _, prefix := range []string{"claude-opus-5", "claude-sonnet-5-5", "claude-fable-5", "claude-mythos-5"} {
		if model == prefix || strings.HasPrefix(model, prefix+"-") {
			return true
		}
	}
	return false
}

// error is anthropicError, and on a fast request a 400 that names the
// speed says that the model has no fast mode.
func (a *anthropicProvider) error(ctx context.Context, err error) error {
	out := anthropicError(ctx, err)
	var (
		apierr *anthropic.Error
		e      *Error
	)
	if errors.As(out, &e) && a.fast && e.Kind == BadRequest && errors.As(err, &apierr) &&
		apierr.StatusCode == http.StatusBadRequest && namesSetting(apierr.RawJSON(), "speed", "fast mode", "fast_mode") {
		e.setting = FieldSpeed
	}
	return out
}

// anthropicError turns the SDK's error into a plain failure.
func anthropicError(ctx context.Context, err error) error {
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		if apierr.StatusCode == 529 {
			return &Error{Kind: Unavailable, Status: apierr.StatusCode, err: err}
		}
		return ofStatus(apierr.StatusCode, err)
	}
	return transportError(ctx, err)
}

// Models lists the models the key may use, newest first as the API lists
// them, keeping those that take images, structured outputs and effort
// (what the tasks send) and are not retired.
func (a *anthropicProvider) Models(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var out []Model
	pager := a.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for pager.Next() {
		m := pager.Current()
		caps := m.Capabilities
		if m.Lifecycle == anthropic.ModelInfoLifecycleRetired || !caps.ImageInput.Supported || !caps.StructuredOutputs.Supported || !caps.Effort.Low.Supported {
			continue
		}
		name := m.DisplayName
		if name == "" {
			name = m.ID
		}
		out = append(out, Model{ID: m.ID, Name: name})
		if len(out) >= 100 {
			break
		}
	}
	if err := pager.Err(); err != nil {
		return nil, anthropicError(ctx, err)
	}
	return out, nil
}
