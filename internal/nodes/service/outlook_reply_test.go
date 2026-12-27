package service

import (
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// TestOutlookReplyReturnsInReplyToNotMessageID verifies that operation "reply"
// does not report the original message's Graph id as "message_id" (Graph's
// /reply endpoint returns no new message id).
func TestOutlookReplyReturnsInReplyToNotMessageID(t *testing.T) {
	_ = outlookServer(t, `{}`)
	out, err := (&OutlookMailNode{}).Execute(t.Context(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "tok",
		"operation":    "reply",
		"message_id":   "ORIG-123",
		"body":         "Thanks!",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out) == 0 || len(out[0].Items) == 0 {
		t.Fatalf("expected 1 output item, got %+v", out)
	}
	j := out[0].Items[0].JSON
	if _, hasMsgID := j["message_id"]; hasMsgID {
		t.Errorf("reply output must not set message_id (would collide with original message): %v", j)
	}
	if got := j["in_reply_to"]; got != "ORIG-123" {
		t.Errorf("in_reply_to = %v, want ORIG-123", got)
	}
}
