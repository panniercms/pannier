package testkit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/laraveltest"
)

// AgentToken makes a user with the role and an agent token for them, with
// the extra pannier:token flags.
func AgentToken(t *testing.T, client *laraveltest.Client, email, role, flags string) string {
	t.Helper()
	return TokenWith(t, client, email, role, "--agent "+flags)
}

// clientTransport sends the SDK client's requests to the application under
// test, with the token.
type clientTransport struct {
	client *laraveltest.Client
	token  string
	header http.Header
}

func (rt clientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.RequestURI = req.URL.RequestURI()
	if rt.token != "" {
		req.Header.Set("Authorization", "Bearer "+rt.token)
	}
	for k, v := range rt.header {
		req.Header[k] = v
	}
	if req.Body != nil {
		data, _ := io.ReadAll(req.Body)
		req.Body = io.NopCloser(strings.NewReader(string(data)))
	}
	res := rt.client.Do(req)
	return &http.Response{
		StatusCode: res.Status, Header: res.Header, Body: io.NopCloser(strings.NewReader(res.Body)),
		Request: req, ProtoMajor: 1, ProtoMinor: 1,
	}, nil
}

// Connect opens an MCP session to /mcp as token, at the protocol version
// ("" for the newest).
func Connect(t *testing.T, client *laraveltest.Client, token, protocol string) *sdk.ClientSession {
	t.Helper()
	c := sdk.NewClient(&sdk.Implementation{Name: "test-client", Title: "Test Agent", Version: "1.0"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint:             "http://localhost/mcp",
		HTTPClient:           &http.Client{Transport: clientTransport{client: client, token: token}},
		DisableStandaloneSSE: true,
	}
	session, err := c.Connect(context.Background(), transport, &sdk.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// Call calls a tool and returns its structured result and whether it is
// an error.
func Call(t *testing.T, s *sdk.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	var out map[string]any
	data, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: structured content %s: %v (text %s)", name, data, err, text)
	}
	return out, res.IsError
}

// MustCall is Call for a tool that must succeed.
func MustCall(t *testing.T, s *sdk.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	out, isErr := Call(t, s, name, args)
	if isErr {
		t.Fatalf("%s refused: %v", name, out)
	}
	return out
}
