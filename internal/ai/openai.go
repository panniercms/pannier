package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// openAIProvider calls any service that speaks OpenAI's Chat Completions
// format at the administrator's base URL, over plain HTTP: the format is a
// de facto standard and changes slowly (ADR 0053, section 2). JSON answers
// use response_format with a JSON schema; an image goes as a data URL. The
// reasoning setting and priority processing go only when the
// administrator chose them: not every model or service takes them.
type openAIProvider struct {
	http      *http.Client
	base      string
	key       string
	model     string
	reasoning string
	tier      string
}

// maxBody is the most of an answer Pannier reads.
const maxBody = 4 << 20

func newOpenAI(cfg Config) *openAIProvider {
	o := &openAIProvider{http: cfg.HTTP, base: strings.TrimRight(cfg.BaseURL, "/"), key: cfg.Key, model: cfg.Model, reasoning: cfg.Reasoning}
	if cfg.Speed == SpeedFast {
		o.tier = "priority"
	}
	return o
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type chatRequest struct {
	Model          string         `json:"model"`
	Messages       []chatMessage  `json:"messages"`
	ResponseFormat map[string]any `json:"response_format,omitempty"`
	// ReasoningEffort is OpenAI's reasoning setting; a model without
	// reasoning refuses it, so it goes only when set.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// ServiceTier "priority" asks for priority processing; only when set.
	ServiceTier string `json:"service_tier,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content *string `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

func (o *openAIProvider) Text(ctx context.Context, system, text string) (Answer, error) {
	return o.send(ctx, chatRequest{Messages: []chatMessage{{"system", system}, {"user", text}}})
}

func (o *openAIProvider) Image(ctx context.Context, system, text string, img Image) (Answer, error) {
	url := "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
	return o.send(ctx, chatRequest{Messages: []chatMessage{{"system", system}, {"user", []map[string]any{
		{"type": "image_url", "image_url": map[string]any{"url": url}},
		{"type": "text", "text": text},
	}}}})
}

func (o *openAIProvider) JSON(ctx context.Context, system, text string, schema map[string]any) (Answer, error) {
	return o.send(ctx, chatRequest{
		Messages: []chatMessage{{"system", system}, {"user", text}},
		ResponseFormat: map[string]any{"type": "json_schema", "json_schema": map[string]any{
			"name": "answer", "strict": true, "schema": schema,
		}},
	})
}

func (o *openAIProvider) send(ctx context.Context, req chatRequest) (Answer, error) {
	req.Model, req.ReasoningEffort, req.ServiceTier = o.model, o.reasoning, o.tier
	body, err := json.Marshal(req)
	if err != nil {
		return Answer{}, err
	}
	var res chatResponse
	if err := o.do(ctx, http.MethodPost, "/chat/completions", body, &res); err != nil {
		return Answer{}, err
	}
	answer := Answer{InputTokens: res.Usage.PromptTokens, OutputTokens: res.Usage.CompletionTokens}
	if len(res.Choices) == 0 {
		return answer, &Error{Kind: BadAnswer}
	}
	choice := res.Choices[0]
	switch {
	case choice.Message.Refusal != nil && *choice.Message.Refusal != "", choice.FinishReason == "content_filter":
		return answer, &Error{Kind: Refused}
	case choice.FinishReason == "length", choice.Message.Content == nil || strings.TrimSpace(*choice.Message.Content) == "":
		return answer, &Error{Kind: BadAnswer}
	}
	answer.Text = *choice.Message.Content
	return answer, nil
}

// Models lists the service's models by ID, sorted.
func (o *openAIProvider) Models(ctx context.Context) ([]Model, error) {
	var res struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := o.do(ctx, http.MethodGet, "/models", nil, &res); err != nil {
		return nil, err
	}
	out := make([]Model, 0, len(res.Data))
	for _, m := range res.Data {
		if m.ID != "" && len(out) < 500 {
			out = append(out, Model{ID: m.ID, Name: m.ID})
		}
	}
	slices.SortFunc(out, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// do sends one request and reads its JSON answer into out. A failure is a
// plain Error; the response body is never shown.
func (o *openAIProvider) do(ctx context.Context, method, path string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.base+path, reader)
	if err != nil {
		return &Error{Kind: BadRequest, err: err}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if o.key != "" {
		req.Header.Set("Authorization", "Bearer "+o.key)
	}
	res, err := o.http.Do(req)
	if err != nil {
		return transportError(ctx, err)
	}
	defer func() { _ = res.Body.Close() }() // The body is read; a close error loses nothing.
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return transportError(ctx, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := ofStatus(res.StatusCode, serviceError(res.StatusCode, data))
		// A 400 that names a setting the administrator chose says which,
		// so they know what to change.
		if res.StatusCode == http.StatusBadRequest {
			switch {
			case o.reasoning != "" && namesSetting(string(data), "reasoning_effort"):
				e.setting = FieldReasoning
			case o.tier != "" && namesSetting(string(data), "service_tier"):
				e.setting = FieldSpeed
			}
		}
		return e
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{Kind: BadAnswer, err: err}
	}
	return nil
}

// serviceError is the cause of a refused request, for the server's log: the
// status and the code, type and message of OpenAI's error object, so an
// administrator can tell a wrong key from a missing permission or an
// unpaid account. The page still shows only the plain sentence.
func serviceError(status int, data []byte) error {
	e := errorObject(data)
	msg := e.Message
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "…"
	}
	return fmt.Errorf("the service answered %d (type %q, code %v): %s", status, e.Type, e.Code, msg)
}

// apiError is the error object OpenAI answers with, which Anthropic's
// resembles; not every service answers with this shape.
type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
	Param   string `json:"param"`
}

func errorObject(data []byte) apiError {
	var body struct {
		Error apiError `json:"error"`
	}
	_ = json.Unmarshal(data, &body) // Any other shape names nothing.
	return body.Error
}

// namesSetting reports whether an error body names one of the request's
// settings: as the error's param, or in its message.
func namesSetting(data string, names ...string) bool {
	e := errorObject([]byte(data))
	msg := strings.ToLower(e.Message)
	for _, name := range names {
		if strings.EqualFold(e.Param, name) || strings.Contains(msg, name) {
			return true
		}
	}
	return false
}
