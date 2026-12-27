package orgbridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/orgdesign"
	"github.com/monoes/mono-agent/internal/orggrant"
	"github.com/monoes/mono-agent/internal/workflow"
)

// orgs-6: when starting an automation role's workflow fails, dispatch retries
// and then sends the sender a failure reply so it does not wait indefinitely.
func TestReceiverDispatchStartFailureRetriesAndRepliesToSender(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	// Point endpoint at a workflow that does not exist so CreateUnownedExecution fails.
	ep, err := orggrant.NewStore(db).CreateEndpoint(ctx, "p", "growth", "bot", "wf-missing")
	if err != nil {
		t.Fatal(err)
	}
	hqRoot := t.TempDir()
	if _, err := orgdesign.Save(hqRoot, &orgdesign.Doc{
		Name: "hq", Status: "stopped", Schedule: json.RawMessage("null"),
		Roles: []orgdesign.Role{{ID: "ceo", Title: "CEO", Type: "boss", Responsibilities: []string{"x"}}},
	}); err != nil {
		t.Fatal(err)
	}

	prevDelay := dispatchRetryDelay
	dispatchRetryDelay = 0
	t.Cleanup(func() { dispatchRetryDelay = prevDelay })

	var sent []monomind.InboxMessage
	var sentOrg string
	inboxFunc = func(_ context.Context, _, org string, msg monomind.InboxMessage) (*monomind.InboxReceipt, error) {
		sentOrg = org
		sent = append(sent, msg)
		return &monomind.InboxReceipt{}, nil
	}
	t.Cleanup(func() { inboxFunc = monomind.OrgInbox })

	rcv := &Receiver{
		DB:     db,
		Store:  workflow.NewSQLiteWorkflowStore(db),
		RootOf: func(string) string { return hqRoot },
		Logf:   func(string, ...interface{}) {},
	}

	d := EndpointDelivery{
		OrgName:   "growth",
		Run:       "run-1",
		From:      "hq:ceo",
		To:        "growth:bot",
		Subject:   "publish post",
		Body:      "please publish",
		MessageID: "msg-fail-1",
	}

	rcv.dispatchWithRetry(ctx, *ep, d)

	// Verify it retried maxDispatchAttempts times (each recorded an error ledger row).
	var errRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM org_bridge_calls WHERE endpoint_id = ? AND status = ?`, ep.ID, StatusError).Scan(&errRows); err != nil {
		t.Fatal(err)
	}
	if errRows != maxDispatchAttempts {
		t.Fatalf("expected %d retried error ledger rows, got %d", maxDispatchAttempts, errRows)
	}

	// Verify the sender received a failure reply with status=failed.
	if len(sent) != 1 {
		t.Fatalf("expected 1 failure reply to sender, got %d", len(sent))
	}
	if sentOrg != "hq" || sent[0].To != "ceo" || sent[0].From != "growth:bot" || sent[0].Subject != "re: publish post" {
		t.Fatalf("unexpected reply routing: org=%q msg=%+v", sentOrg, sent[0])
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(sent[0].Body), &payload); err != nil {
		t.Fatalf("reply body is not JSON: %v (%q)", err, sent[0].Body)
	}
	if payload["status"] != "failed" || !strings.Contains(payload["error"], "start workflow") {
		t.Fatalf("unexpected reply payload: %+v", payload)
	}
}
