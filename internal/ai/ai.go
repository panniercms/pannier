// Package ai is AI in the editor (ADR 0053): the providers Pannier asks for
// suggestions, the site's AI settings with the key encrypted with APP_KEY,
// the usage rows and limits, and the tasks (Translate and Alt text;
// Shorten, Rewrite, Fix spelling and Search engine fields) that build what
// is sent and read what comes back.
//
// One small interface, Provider, has a method per kind of request: text in
// and text out, an image and text in and text out, text in and JSON out.
// Two providers implement it: Anthropic, through the official Go SDK, and
// any service that speaks OpenAI's Chat Completions format, over plain
// HTTP. No SDK type leaves this package.
//
// Nothing here saves content: a task's answer is a suggestion the admin
// puts in a form, which the person saves as usual.
package ai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/netguard"
)

// The providers.
const (
	// Anthropic is the default provider (ADR 0053, section 2).
	Anthropic = "anthropic"
	// OpenAI is any service that speaks OpenAI's Chat Completions format at
	// a base URL the administrator sets: OpenAI, Mistral, OpenRouter, Azure
	// OpenAI or a local Ollama.
	OpenAI = "openai"
)

// Providers lists the providers, the default first.
var Providers = []string{Anthropic, OpenAI}

// DefaultModel is Anthropic's default model, used at effort low.
const DefaultModel = "claude-opus-5-5"

// Timeout is how long a request may take, retries included.
const Timeout = 60 * time.Second

// Image is an image sent with a request: a resized copy, never the
// original file.
type Image struct {
	// MediaType is image/jpeg or image/png.
	MediaType string
	Data      []byte
}

// Answer is what a provider answered, with the tokens it counted.
type Answer struct {
	// Text is the answer: plain text, or JSON for Provider.JSON.
	Text string
	// InputTokens and OutputTokens are the provider's own counts.
	InputTokens, OutputTokens int64
}

// Model is a model the provider offers, for the model picker.
type Model struct {
	ID string `json:"id"`
	// Name is the provider's display name, or the ID.
	Name string `json:"name"`
}

// Provider asks a model for an answer. Each method sends the fixed
// instructions as the system prompt and text as the one user message; no
// method gives the model tools.
type Provider interface {
	// Text sends text and returns text.
	Text(ctx context.Context, system, text string) (Answer, error)
	// Image sends an image and text and returns text.
	Image(ctx context.Context, system, text string, img Image) (Answer, error)
	// JSON sends text and returns JSON that matches schema, a JSON Schema
	// object.
	JSON(ctx context.Context, system, text string, schema map[string]any) (Answer, error)
	// Models lists the models the key may use.
	Models(ctx context.Context) ([]Model, error)
}

// Config is what a provider is made with.
type Config struct {
	Provider string
	Key      string
	Model    string
	// BaseURL is the service's address: required for OpenAI, optional for
	// Anthropic (its own API by default).
	BaseURL string
	// HTTP is the client requests go through; nil uses one that refuses
	// cloud metadata addresses and follows no redirects.
	HTTP *http.Client
}

// New returns the provider cfg names.
func New(cfg Config) (Provider, error) {
	if cfg.HTTP == nil {
		cfg.HTTP = httpClient()
	}
	switch cfg.Provider {
	case Anthropic, "":
		return newAnthropic(cfg), nil
	case OpenAI:
		if cfg.BaseURL == "" {
			return nil, &Error{Kind: Unset}
		}
		return newOpenAI(cfg), nil
	}
	return nil, &Error{Kind: Unset}
}

// httpClient is the client providers use: a local, self-hosted server is
// allowed (ADR 0053, section 4), cloud metadata addresses never are, and
// redirects are not followed, so the key goes only where it was set. Every
// task shares it, so connections are reused, with few idle ones kept and
// none for longer than IdleTimeout: a server that holds connections open
// leaves no socket behind per request.
var httpClient = sync.OnceValue(func() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: netguard.Control(true)}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: Timeout, ForceAttemptHTTP2: true,
			MaxIdleConns: 8, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 16, IdleConnTimeout: IdleTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
})

// IdleTimeout is how long a connection to a provider is kept open
// between requests.
const IdleTimeout = 30 * time.Second

// ErrorKind says why a request failed, in terms a person can act on.
type ErrorKind string

// The kinds of failure.
const (
	// Refused is a request the provider declined, after its own fallback.
	Refused ErrorKind = "refused"
	// KeyRefused is a key the provider does not accept.
	KeyRefused ErrorKind = "key_refused"
	// RateLimited is the provider's rate limit.
	RateLimited ErrorKind = "rate_limited"
	// Unavailable is the service down, overloaded or unreachable.
	Unavailable ErrorKind = "unavailable"
	// TimedOut is a request that took longer than Timeout.
	TimedOut ErrorKind = "timeout"
	// BadRequest is a request the provider refused as wrong, such as an
	// unknown model.
	BadRequest ErrorKind = "bad_request"
	// BadAnswer is an answer that could not be read, or was cut short.
	BadAnswer ErrorKind = "bad_answer"
	// Unset is AI that is not set up.
	Unset ErrorKind = "unset"
)

// Error is a provider's failure as a plain sentence: never the provider's
// response body, which could hold anything.
type Error struct {
	Kind ErrorKind
	// Status is the HTTP status the provider answered, or 0.
	Status int
	err    error
}

func (e *Error) Error() string { return i18n.English(e.Message()) }

// Unwrap returns the cause, for logs.
func (e *Error) Unwrap() error { return e.err }

// StatusCode is the admin's status for the failure: 502 for the provider's
// failures, 503 when AI is not set up.
func (e *Error) StatusCode() int {
	if e.Kind == Unset {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadGateway
}

// Message is the sentence the admin shows.
func (e *Error) Message() i18n.Message {
	switch e.Kind {
	case Refused:
		return i18n.M("server.ai.refused")
	case KeyRefused:
		return i18n.M("server.ai.keyRefused")
	case RateLimited:
		return i18n.M("server.ai.rateLimited")
	case TimedOut:
		return i18n.M("server.ai.timeout")
	case BadRequest:
		return i18n.M("server.ai.badRequest")
	case BadAnswer:
		return i18n.M("server.ai.badAnswer")
	case Unset:
		return i18n.M("server.ai.off")
	}
	return i18n.M("server.ai.unavailable")
}

// ofStatus is the failure an HTTP status means.
func ofStatus(status int, err error) *Error {
	kind := Unavailable
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusPaymentRequired:
		kind = KeyRefused
	case status == http.StatusTooManyRequests:
		kind = RateLimited
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		kind = TimedOut
	case status >= 400 && status < 500:
		kind = BadRequest
	}
	return &Error{Kind: kind, Status: status, err: err}
}

// transportError is the failure of a request that got no answer.
func transportError(ctx context.Context, err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Kind: TimedOut, err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Kind: TimedOut, err: err}
	}
	return &Error{Kind: Unavailable, err: err}
}

// KindOf returns the kind of a provider's failure, or "".
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}
