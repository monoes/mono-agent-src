package chat

import (
	"context"
	"regexp"
	"sort"
	"testing"

	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/mcp"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// Every tool the boss's prompt and first turn name is one its turn has: the org and mission tools the conductor gives the
// boss's session (chat_org.go) and the session_boss_* tools the MCP server lists in a boss's turn (exposeBossTools). A name
// the turn does not have would send the boss after a tool that is not there.
func TestEveryToolTheBossPromptNamesIsInItsTurn(t *testing.T) {
	r := newSteerRig(t, true)
	if _, err := r.db.Exec(`UPDATE task_sessions SET state = 'running' WHERE conversation_id = ?`, r.bossCon.ID); err != nil {
		t.Fatal(err)
	}
	m := &dynorg.MissionConfig{Store: tasks.NewStore(r.db), ProfileID: "default", ConversationID: r.bossCon.ID, Actor: "mission-lead", Access: "coding", Confirmed: true}
	have := map[string]bool{}
	for _, list := range [][]string{specNames(dynorg.ToolSpecs(false)), specNames(dynorg.MissionPlanToolSpecs(m)),
		specNames(dynorg.MissionRunToolSpecs(context.Background(), m)), specNames(dynorg.UIToolSpecs()), mcp.BossToolNames()} {
		for _, n := range list {
			have[n] = true
		}
	}
	if !have["mission_session_spawn"] || !have["session_boss_pending"] {
		t.Fatalf("the boss's turn lacks its core tools: %v", have)
	}
	text := bossSystemPrompt() + BossFirstTurnText(BossFirstTurn{RunID: "default/1", CharterHash: "c1c1c1c1", Goal: "g"}) + steerHeader
	var missing []string
	seen := map[string]bool{}
	for _, n := range regexp.MustCompile(`\b(?:session_boss|session|mission|org)_[a-z_]+\b`).FindAllString(text, -1) {
		if !have[n] && !seen[n] {
			missing = append(missing, n)
		}
		seen[n] = true
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("the boss's prompt names tools its turn does not have: %v", missing)
	}
	if len(seen) < 5 {
		t.Fatalf("only %d tool names found in the prompt: the pattern no longer matches it", len(seen))
	}
}

func specNames(specs []monomind.ToolSpec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.Name)
	}
	return out
}
