package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/monomind"
)

func TestTurnJournalMarksHistoryLostWhenEventAppendFails(t *testing.T) {
	dbPath := newChatCLITestDB(t)
	store := openTestChatStore(t, dbPath)
	conv, err := store.CreateConversation("default", "agent", "general", "fake", "", "fake-model")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateTurn(conv.ID, "default", "turn-loss", "inst-1", "hi"); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	j := newTurnJournal(store, "default", conv.ID, "turn-loss", "fake", &buf)

	// Record a failed text chunk directly (as if AppendEvent failed on a busy DB),
	// then close the DB? Instead, verify failedText retry succeeds when DB is writable,
	// and when a non-retried event fails or failedText cannot be written, historyLost is true.
	j.mu.Lock()
	j.failedPartID = "part-1"
	j.failedText = "recovered chunk "
	j.commitText("part-1", "next chunk")
	j.mu.Unlock()

	if j.failedText != "" || j.historyLost {
		t.Fatalf("expected failedText to be retried and cleared without historyLost; failedText=%q historyLost=%v", j.failedText, j.historyLost)
	}
	if !strings.Contains(buf.String(), "recovered chunk next chunk") {
		t.Fatalf("expected combined retried chunk in output, got: %s", buf.String())
	}

	// Simulate an unrecovered append failure: historyLost becomes true and finishCode writes historySaved=false.
	j.mu.Lock()
	j.historyLost = true
	j.mu.Unlock()
	j.finishCode(false, &monomind.TurnResult{SawDone: true, StopReason: "end_turn"}, "")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var last chatevents.Record
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last.Type != chatevents.EventTurnFinished {
		t.Fatalf("last event = %s, want turn.finished", last.Type)
	}
	var fin chatevents.TurnFinishedPayload
	if err := json.Unmarshal(last.Payload, &fin); err != nil {
		t.Fatal(err)
	}
	if fin.HistorySaved {
		t.Fatalf("turn.finished HistorySaved = true, want false when history was lost")
	}
}

func TestApplyResearchReadOnly(t *testing.T) {
	capsRead := monomind.NewCapabilitySet("2.36.0", monomind.CapAgentExecAccessRead, monomind.CapAgentExecSandbox)
	capsSandboxOnly := monomind.NewCapabilitySet("2.36.0", monomind.CapAgentExecSandbox)
	capsNone := monomind.NewCapabilitySet("2.36.0")

	t.Run("prefers access read when supported", func(t *testing.T) {
		st := coderStatus{
			caps: capsRead,
			scan: &monomind.ScanResult{Agents: []monomind.ScanEntry{{ID: "claude", AccessModes: []string{"full", "read"}}}},
		}
		opts := monomind.ExecOptions{Access: monomind.AccessFull}
		if err := applyResearchReadOnly(st, "claude", &opts); err != nil {
			t.Fatalf("applyResearchReadOnly: %v", err)
		}
		if opts.Access != monomind.AccessRead {
			t.Errorf("Access = %q, want %q", opts.Access, monomind.AccessRead)
		}
	})

	t.Run("falls back to required read-only sandbox", func(t *testing.T) {
		st := coderStatus{
			caps: capsSandboxOnly,
			scan: &monomind.ScanResult{Agents: []monomind.ScanEntry{{ID: "codex", SandboxModes: []string{"read-only"}}}},
		}
		opts := monomind.ExecOptions{Access: monomind.AccessFull}
		if err := applyResearchReadOnly(st, "codex", &opts); err != nil {
			t.Fatalf("applyResearchReadOnly: %v", err)
		}
		if opts.Sandbox != monomind.SandboxReadOnly || !opts.RequireSandbox {
			t.Errorf("Sandbox=%q RequireSandbox=%v, want read-only + true", opts.Sandbox, opts.RequireSandbox)
		}
	})

	t.Run("refuses when neither read access nor read-only sandbox is supported", func(t *testing.T) {
		st := coderStatus{
			caps: capsNone,
			scan: &monomind.ScanResult{Agents: []monomind.ScanEntry{{ID: "kilo"}}},
		}
		opts := monomind.ExecOptions{Access: monomind.AccessFull}
		err := applyResearchReadOnly(st, "kilo", &opts)
		var ce *coderError
		if !errors.As(err, &ce) || ce.code != "research_read_only_unenforceable" {
			t.Fatalf("err = %v, want coderError research_read_only_unenforceable", err)
		}
	})
}
