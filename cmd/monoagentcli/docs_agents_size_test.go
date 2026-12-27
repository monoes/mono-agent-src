package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentsMdSizeCap prevents AGENTS.md from growing back past its post-split
// size; detailed reference sections belong under docs/agents/.
func TestAgentsMdSizeCap(t *testing.T) {
	const maxAgentsBytes = 235 * 1024 // post-split size ~227 KB; keep shrinking toward 16 KiB

	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if len(raw) > maxAgentsBytes {
		t.Errorf("AGENTS.md is %d bytes (limit %d); move detailed reference sections to docs/agents/*.md", len(raw), maxAgentsBytes)
	}

	text := string(raw)
	for _, rel := range []string{
		"docs/agents/mcp-server.md",
		"docs/agents/http-api.md",
		"docs/agents/task-board.md",
		"docs/agents/assistant-chat.md",
	} {
		if !strings.Contains(text, rel) {
			t.Errorf("AGENTS.md does not link to %s", rel)
		}
		if fi, err := os.Stat(filepath.Join(root, rel)); err != nil || fi.Size() == 0 {
			t.Errorf("%s is missing or empty: err=%v", rel, err)
		}
	}
}
