package coderhost

import (
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/tasks"
)

func (f *mcFix) orgMode(t *testing.T, conv string) string {
	t.Helper()
	var mode string
	if err := f.st.db.QueryRow(`SELECT org_mode FROM ai_chat_conversations WHERE id = ?`, conv).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	return mode
}

// A direction a lead spawns plans, runs workers and spawns in its turn, so its chat is made a dynamic org (#1813). A research
// session runs scoped (read only, and a scoped chat has no org), a task session does its scope itself, and a plain child of a
// master is made as before: all three stay solo.
func TestASpawnedDirectionIsADynamicOrgAndNothingElseIs(t *testing.T) {
	f := newMC(t, true)
	for kind, want := range map[string]string{tasks.SessionKindDirection: ai.OrgModeDynamic, tasks.SessionKindResearch: ai.OrgModeSolo, tasks.SessionKindTask: ai.OrgModeSolo} {
		r := req("Kind "+kind, f.bigScope())
		r.Kind = kind
		out, err := f.again(f.scope(), r)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := f.orgMode(t, out.ConversationID); got != want {
			t.Fatalf("a spawned %s session's org mode = %q, want %q", kind, got, want)
		}
	}
}

func TestAPlainSpawnStaysSolo(t *testing.T) {
	st := newStoreT(t)
	c, _ := master(t, st, "workspace")
	kid := spawn(t, st, c)
	var mode string
	if err := st.db.QueryRow(`SELECT org_mode FROM ai_chat_conversations WHERE id = ?`, kid).Scan(&mode); err != nil || mode != ai.OrgModeSolo {
		t.Fatalf("a plain child's org mode = %q %v", mode, err)
	}
}
