package pannier

import "github.com/panniercms/pannier/agents"

// The agents' names before they moved to package pannier/agents (ADR 0054,
// step 3). They go in the next release. go fix -inline ./... rewrites a
// site's uses of them, Config{Agents: &pannier.Agents{…}} included. See
// docs/upgrading.md.

// Agents turns on Pannier's tools for AI agents.
//
// Deprecated: use agents.Config.
//
//go:fix inline
type Agents = agents.Config

// DefaultAgentsPath is where the MCP endpoint is served unless
// Agents.Path says otherwise.
//
// Deprecated: use agents.DefaultPath.
//
//go:fix inline
const DefaultAgentsPath = agents.DefaultPath

// DefaultAgentCallsPerMinute is how many tool calls each token may make a
// minute unless Agents.CallsPerMinute says otherwise.
//
// Deprecated: use agents.DefaultCallsPerMinute.
//
//go:fix inline
const DefaultAgentCallsPerMinute = agents.DefaultCallsPerMinute

// DefaultAgentWritesPerMinute is how many writes each token may make a
// minute unless Agents.WritesPerMinute says otherwise.
//
// Deprecated: use agents.DefaultWritesPerMinute.
//
//go:fix inline
const DefaultAgentWritesPerMinute = agents.DefaultWritesPerMinute

// DefaultAgentWritesPerDay is how many writes each token may make a day
// unless Agents.WritesPerDay says otherwise.
//
// Deprecated: use agents.DefaultWritesPerDay.
//
//go:fix inline
const DefaultAgentWritesPerDay = agents.DefaultWritesPerDay

// DefaultAgentMaxUpload is the largest file upload_media accepts unless
// Agents.MaxUpload says otherwise.
//
// Deprecated: use agents.DefaultMaxUpload.
//
//go:fix inline
const DefaultAgentMaxUpload = agents.DefaultMaxUpload

// DefaultAgentMaxResult is the most JSON a tool result holds unless
// Agents.MaxResult says otherwise.
//
// Deprecated: use agents.DefaultMaxResult.
//
//go:fix inline
const DefaultAgentMaxResult = agents.DefaultMaxResult

// DefaultAgentCallTimeout is how long one tool call may run unless
// Agents.CallTimeout says otherwise.
//
// Deprecated: use agents.DefaultCallTimeout.
//
//go:fix inline
const DefaultAgentCallTimeout = agents.DefaultCallTimeout
