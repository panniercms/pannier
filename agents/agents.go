// Package agents is the settings of Pannier's tools for AI agents
// (ADR 0039): an MCP server over Streamable HTTP, and pannier:mcp over
// stdio. Both act as an agent token, made under Account or Users with the
// kind "Agent token", and save drafts unless the token may publish. See
// docs/agents.md.
//
// Turn them on in the site's configuration:
//
//	Agents: &agents.Config{},
//
// Leave Config.Agents nil to keep them off.
package agents

import "time"

// Config turns on Pannier's tools for AI agents: an MCP server at Path
// over Streamable HTTP, and pannier:mcp over stdio. Every field is
// optional; a zero field takes its default.
type Config struct {
	// Path is where the MCP endpoint is served. It defaults to /mcp.
	Path string
	// Origins are the browser origins, such as "https://studio.example.com",
	// that may call the endpoint. Requests without an Origin header, as
	// agents' native clients send, are always allowed; any other origin is
	// refused, so a web page cannot drive the endpoint from a visitor's
	// browser.
	Origins []string
	// CallsPerMinute is how many tool calls each token may make a minute.
	// It defaults to 120.
	CallsPerMinute int
	// WritesPerMinute and WritesPerDay limit each token's writes. They
	// default to 30 and 500, so a looping agent cannot fill the history.
	WritesPerMinute, WritesPerDay int
	// MaxUpload is the largest file upload_media accepts, in bytes. It
	// defaults to 10 MiB; the media library's own limit applies too.
	MaxUpload int64
	// MaxResult is the most JSON a tool result holds, in bytes. A longer
	// list is cut at a record with "truncated": true. It defaults to 256
	// KiB.
	MaxResult int
	// CallTimeout is how long one tool call may run before it is cancelled
	// and its transaction rolled back. It defaults to 30 seconds.
	CallTimeout time.Duration
}

// The defaults of Config.
const (
	DefaultPath            = "/mcp"
	DefaultCallsPerMinute  = 120
	DefaultWritesPerMinute = 30
	DefaultWritesPerDay    = 500
	DefaultMaxUpload       = 10 << 20
	DefaultMaxResult       = 256 << 10
	DefaultCallTimeout     = 30 * time.Second
)
