package agents

import (
	"testing"
	"time"
)

// The defaults are those docs/agents.md gives.
func TestDefaults(t *testing.T) {
	if DefaultPath != "/mcp" || DefaultCallsPerMinute != 120 || DefaultWritesPerMinute != 30 || DefaultWritesPerDay != 500 ||
		DefaultMaxUpload != 10<<20 || DefaultMaxResult != 256<<10 || DefaultCallTimeout != 30*time.Second {
		t.Error("a default differs from docs/agents.md")
	}
}
