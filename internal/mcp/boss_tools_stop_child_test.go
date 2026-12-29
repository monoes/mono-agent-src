package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/agenttokens"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

func TestSessionSpawnSchemaEnums(t *testing.T) {
	s, _ := twoProfileServer(t)
	defs := toolDefs(t, s)
	def, ok := defs["session_spawn"]
	if !ok {
		t.Fatal("session_spawn tool not found")
	}
	schema, _ := def["inputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)

	// Check reason enum.
	reasonProp, _ := props["reason"].(map[string]any)
	reasonEnum := toStringSlice(t, reasonProp["enum"])
	wantReasons := []string{"parallel", "long_running", "isolation", "different_access_or_model", "context_overflow"}
	if !slices.Equal(reasonEnum, wantReasons) {
		t.Fatalf("reason enum = %v, want %v", reasonEnum, wantReasons)
	}

	// Check access enum (must only advertise coding and workspace, never full or scoped).
	accessProp, _ := props["access"].(map[string]any)
	accessEnum := toStringSlice(t, accessProp["enum"])
	wantAccess := []string{"coding", "workspace"}
	if !slices.Equal(accessEnum, wantAccess) {
		t.Fatalf("access enum = %v, want %v", accessEnum, wantAccess)
	}
}

func toStringSlice(t *testing.T, v any) []string {
	t.Helper()
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			s, ok := e.(string)
			if !ok {
				t.Fatalf("enum element %v is not a string", e)
			}
			out[i] = s
		}
		return out
	default:
		t.Fatalf("expected enum slice, got %T (%v)", v, v)
		return nil
	}
}

func TestBossStopChildTool(t *testing.T) {
	m, _ := newAskFixture(t)
	installBossRoute(t, &bossCharters{live: true, askOK: true})

	// m.other (tokOther) is the parent lead of m.se (child session).
	// File a critical ask on m.se so there is an open person item belonging to m.se.
	askCritical(t, m)
	before, err := m.store.OpenPersonItems(m.profile)
	if err != nil || len(before) == 0 {
		t.Fatalf("expected open person item before stop, got %+v %v", before, err)
	}

	// Worker / verifier bound token is refused.
	for _, role := range []string{agenttokens.RoleWorker, agenttokens.RoleVerifier} {
		if _, err := m.asBound(t, role, "session_boss_stop_child", map[string]any{"session": m.se.ID}); err == nil {
			t.Errorf("bound %s was allowed to stop child", role)
		}
	}
	t.Setenv(agenttokens.EnvMissionToken, "")
	// No token is refused.
	if _, err := m.as(t, "", "session_boss_stop_child", map[string]any{"session": m.se.ID}); err == nil || !strings.Contains(err.Error(), "no_session") {
		t.Fatalf("no token: %v", err)
	}
	// Child cannot stop its own session.
	if _, err := m.as(t, m.tokM, "session_boss_stop_child", map[string]any{"session": m.se.ID}); err == nil || !strings.Contains(err.Error(), "not_yours") {
		t.Fatalf("stopping own session: %v", err)
	}

	// Boss (tokOther) cleanly stops descendant m.se.
	out, err := m.as(t, m.tokOther, "session_boss_stop_child", map[string]any{"session": m.se.ID, "reason": "blocked"})
	if err != nil {
		t.Fatalf("session_boss_stop_child failed: %v", err)
	}
	var res coderhost.BossStopChildResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("decode result %q: %v", out, err)
	}
	if res.Session != m.se.ID || res.State != string(tasks.SessionStopped) || len(res.StoppedSessions) != 1 || res.ClosedPersonItems < 1 {
		t.Fatalf("unexpected stop result: %+v", res)
	}

	// Verify task session is stopped and open person items are cleared.
	se, err := tasks.NewStore(m.f.Side.DB).GetSession(context.Background(), m.profile, m.se.ID, tasks.Actor{Kind: tasks.Human, Name: "you"})
	if err != nil || se.State != tasks.SessionStopped {
		t.Fatalf("session state = %v err = %v, want stopped", se.State, err)
	}
	after, err := m.store.OpenPersonItems(m.profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("expected 0 open person items after stop, got %+v", after)
	}
}
