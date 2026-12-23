// Package mcp serves Pannier's agent tools over the Model Context Protocol
// (ADR 0039): Streamable HTTP at Config.Agents.Path and stdio through
// pannier:mcp. It is the only package that imports the MCP SDK
// (github.com/modelcontextprotocol/go-sdk), so no SDK type reaches Pannier's
// public API.
//
// The tools themselves are plain Go functions in the root package
// (agents.go), on the local API. This package authenticates the agent
// token, checks the request, marks where the call came from (audit.Agent,
// with the client's self-reported name) and adapts the tools to the SDK.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
)

// Protocols are the MCP versions Pannier speaks, newest first: 2026-07-28,
// and 2025-11-25 for clients that still use its handshake. Older ones are
// refused by the SDK's negotiation.
var Protocols = []string{"2026-07-28", "2025-11-25"}

// Tool is one agent tool: its description for the model and the function
// that runs it.
type Tool struct {
	Name, Title, Description string
	// Input and Output are JSON Schemas of the arguments and the
	// structured result.
	Input, Output map[string]any
	// The hints clients show the person and use to decide what to confirm.
	ReadOnly, Destructive, Idempotent bool
	// Call runs the tool with the call's arguments. ctx carries the
	// application, the agent's origin and the client's name.
	Call func(ctx context.Context, args json.RawMessage) Result
}

// Result is a tool's answer: Value as structured content, and Text (or
// Value's JSON when Text is empty) for clients that read only text. Error
// marks a refusal or failure the model should read and act on.
type Result struct {
	Value any
	Text  string
	Error bool
}

// Server describes the MCP server for every transport.
type Server struct {
	// Name and Version identify the server to clients.
	Name, Version string
	// Instructions tell the model what the server is for.
	Instructions string
	// Tools lists the tools t may use; tools it can never use are left
	// out, so the model does not try them.
	Tools func(ctx context.Context, t *accounts.Token) []Tool
	// Origins are the browser origins allowed to call the HTTP endpoint;
	// requests without an Origin header (native clients) are always
	// allowed.
	Origins []string
	// MaxBody is the largest request body, and MaxUploadBody the largest
	// for a call of UploadTool.
	MaxBody, MaxUploadBody int64
	UploadTool             string
}

// Authenticate returns the agent token whose text is plain. A missing or
// unknown token is an *AuthError with status 401; an API token, an expired
// one or one whose user may no longer act is refused with the reason.
func Authenticate(ctx context.Context, plain string) (*accounts.Token, error) {
	t, err := accounts.FindToken(ctx, plain, accounts.AudienceAgent)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, &AuthError{Status: http.StatusUnauthorized, Message: i18n.M("server.agents.tokenUnknown")}
	}
	return t, nil
}

// AuthError refuses a request before any tool runs.
type AuthError struct {
	Status  int
	Message i18n.Message
}

func (e *AuthError) Error() string { return i18n.English(e.Message) }

// StatusCode is the HTTP status of the refusal.
func (e *AuthError) StatusCode() int { return e.Status }

// build returns an SDK server with t's tools. base is the context the
// tools run in: the application's services and the origin. recheck, when
// set, authenticates the token again before each call, for a stdio
// session that outlives a request.
func (s *Server) build(base context.Context, t *accounts.Token, recheck func(ctx context.Context) error) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: s.Name, Title: s.Name, Version: s.Version}, &sdk.ServerOptions{
		Instructions: s.Instructions,
		// Only tools: no logging, prompts or resources.
		Capabilities:              &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		SupportedProtocolVersions: Protocols,
		// The tool list depends on the token, so only its client may keep it.
		SetCacheable: func(_ context.Context, _ sdk.Request, c *sdk.Cacheable) {
			c.CacheScope, c.TTLMs = "private", 0
		},
	})
	for _, tool := range s.Tools(base, t) {
		server.AddTool(sdkTool(tool), func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			ctx = values{Context: ctx, base: base}
			if recheck != nil {
				if err := recheck(ctx); err != nil {
					return errorResult(err), nil
				}
			}
			o, _ := audit.OriginOf(ctx)
			o.Client = ClientName(req.ClientInfo())
			res := tool.Call(audit.WithOrigin(ctx, o), req.Params.Arguments)
			return toResult(res), nil
		})
	}
	return server
}

func sdkTool(t Tool) *sdk.Tool {
	out := &sdk.Tool{
		Name: t.Name, Title: t.Title, Description: t.Description,
		InputSchema: t.Input,
		Annotations: &sdk.ToolAnnotations{
			Title: t.Title, ReadOnlyHint: t.ReadOnly, IdempotentHint: t.Idempotent,
			DestructiveHint: &t.Destructive, OpenWorldHint: new(false),
		},
	}
	if t.Output != nil {
		out.OutputSchema = t.Output
	}
	return out
}

func toResult(r Result) *sdk.CallToolResult {
	text := r.Text
	if text == "" {
		data, err := json.Marshal(r.Value)
		if err != nil {
			data = []byte(`{"error":"internal"}`)
		}
		text = string(data)
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}, StructuredContent: r.Value, IsError: r.Error}
}

// errorResult is a refusal before the tool ran, such as a token revoked
// during a stdio session.
func errorResult(err error) *sdk.CallToolResult {
	return toResult(Result{Value: map[string]any{"error": "unauthorized", "reason": err.Error()}, Error: true})
}

// ClientName is a client's own name and version, such as "Claude Code
// 2.4", at most audit.MaxClient bytes; "" when it sent none.
func ClientName(impl *sdk.Implementation) string {
	if impl == nil {
		return ""
	}
	name := strings.TrimSpace(impl.Title)
	if name == "" {
		name = strings.TrimSpace(impl.Name)
	}
	if v := strings.TrimSpace(impl.Version); v != "" && name != "" {
		name += " " + v
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if len(name) > audit.MaxClient {
		name = strings.ToValidUTF8(name[:audit.MaxClient], "")
	}
	return name
}

// values is a context whose cancellation is the SDK's and whose values
// are the SDK's, then base's: the tools need the application's services,
// which a context the SDK derives may not carry.
type values struct {
	context.Context
	base context.Context
}

func (v values) Value(key any) any {
	if got := v.Context.Value(key); got != nil {
		return got
	}
	return v.base.Value(key)
}

// --- Streamable HTTP --------------------------------------------------------

type serverKey struct{}

// HTTP returns the handler for the Streamable HTTP endpoint (ADR 0039):
// POST only, stateless, JSON responses. It checks the Origin header and
// the agent token, and limits the body, before the SDK reads the call.
// The request's context must carry its origin (api.Origin with
// audit.Agent).
func (s *Server) HTTP() http.Handler {
	sdkHandler := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		server, _ := r.Context().Value(serverKey{}).(*sdk.Server)
		return server
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: max(s.MaxUploadBody, s.MaxBody)})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		if r.Method != http.MethodPost {
			h.Set("Allow", http.MethodPost)
			fail(w, http.StatusMethodNotAllowed, i18n.English(i18n.M("server.agents.postOnly")))
			return
		}
		if o := r.Header.Get("Origin"); o != "" && !slices.Contains(s.Origins, strings.TrimRight(o, "/")) {
			fail(w, http.StatusForbidden, i18n.English(i18n.M("server.agents.origin")))
			return
		}
		plain, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		t, err := Authenticate(r.Context(), strings.TrimSpace(plain))
		if err != nil {
			status, msg := http.StatusInternalServerError, i18n.English(i18n.M("server.agents.failed"))
			var coded interface{ StatusCode() int }
			if errors.As(err, &coded) {
				status, msg = coded.StatusCode(), err.Error()
			}
			if status == http.StatusUnauthorized {
				h.Set("WWW-Authenticate", `Bearer realm="pannier"`)
			}
			fail(w, status, msg)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max(s.MaxUploadBody, s.MaxBody)))
		if err != nil {
			fail(w, http.StatusRequestEntityTooLarge, i18n.English(i18n.M("server.agents.tooLarge")))
			return
		}
		if int64(len(body)) > s.MaxBody && !calls(body, s.UploadTool) {
			fail(w, http.StatusRequestEntityTooLarge, i18n.English(i18n.M("server.agents.tooLarge")))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		ctx := r.Context()
		ctx = context.WithValue(ctx, serverKey{}, s.build(ctx, t, nil))
		sdkHandler.ServeHTTP(noStore{w}, r.WithContext(ctx))
	})
}

// noStore keeps every response out of caches: the SDK sets its own
// Cache-Control, which this replaces as the headers are written.
type noStore struct{ http.ResponseWriter }

func (w noStore) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

func (w noStore) Write(p []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store")
	return w.ResponseWriter.Write(p)
}

// Flush passes on to the writer, for streamed responses.
func (w noStore) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap gives http.ResponseController the writer underneath.
func (w noStore) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// calls reports whether a JSON-RPC body is a call of the tool name.
func calls(body []byte, name string) bool {
	var msg struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	return name != "" && json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" && msg.Params.Name == name
}

func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": msg})
}

// --- Stdio -------------------------------------------------------------------

// Stdio serves the tools to one client over in and out, newline-delimited
// JSON-RPC, until the client closes in or ctx ends. It acts as the agent
// token plain, checked again before every call, so revoking it or its
// expiry stops a running session.
func (s *Server) Stdio(ctx context.Context, plain string, in io.ReadCloser, out io.WriteCloser) error {
	t, err := Authenticate(ctx, plain)
	if err != nil {
		return err
	}
	recheck := func(ctx context.Context) error {
		_, err := Authenticate(ctx, plain)
		return err
	}
	server := s.build(ctx, t, recheck)
	err = server.Run(ctx, &sdk.IOTransport{Reader: in, Writer: out, MaxLineLength: int(max(s.MaxUploadBody, s.MaxBody)) + 1<<20})
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
