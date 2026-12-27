package orgbridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

func TestReceiverNotifyRefusedSendsOutOfChainNotice(t *testing.T) {
	var sent []monomind.InboxMessage
	orig := inboxFunc
	defer func() { inboxFunc = orig }()
	inboxFunc = func(_ context.Context, _ string, _ string, msg monomind.InboxMessage) (*monomind.InboxReceipt, error) {
		sent = append(sent, msg)
		return &monomind.InboxReceipt{}, nil
	}

	r := &Receiver{}
	r.notifyRefused(context.Background(), t.TempDir(), "growth", "bot", "growth:writer", "check", "hop limit 8 reached")
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	if sent[0].To != "writer" || sent[0].From != "growth:bot" {
		t.Errorf("unexpected addressing: %+v", sent[0])
	}
	if !strings.Contains(sent[0].Body, "[automation refused]") || !strings.Contains(sent[0].Body, "hop limit 8 reached") {
		t.Errorf("unexpected body: %q", sent[0].Body)
	}
	// Out-of-chain: must not contain a trace header.
	if _, ok := ParseTrace(sent[0].Body); ok {
		t.Errorf("refusal notice should be out-of-chain, got trace in %q", sent[0].Body)
	}
}

func TestLimitsForReadsOrgMaxHops(t *testing.T) {
	root := t.TempDir()
	orgDir := filepath.Join(root, ".monomind", "orgs")
	if err := os.MkdirAll(orgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orgDir, "growth.json"), []byte(`{"name":"growth","run_config":{"max_hops":16,"max_repeats":10}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lim := LimitsFor(root, "growth")
	if lim.MaxHops != 16 || lim.MaxRepeats != 10 {
		t.Fatalf("LimitsFor = %+v, want MaxHops=16 MaxRepeats=10", lim)
	}
}
