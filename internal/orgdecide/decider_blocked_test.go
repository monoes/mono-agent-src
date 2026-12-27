package orgdecide

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

// monomind never runs a Fable model, so a Fable default denied every item the
// model decider was asked about.
func TestDefaultDeciderModelIsOneMonomindRuns(t *testing.T) {
	if f := monomind.ModelFamily(DefaultDeciderRuntime, DefaultDeciderModel); f != "opus" && f != "sonnet" {
		t.Fatalf("default decider model %q is family %q, want opus or sonnet", DefaultDeciderModel, f)
	}
}

// A saved blocked model is kept, and the failure says how to change it: by
// monomind's model-blocked code, or an older monomind's refusal.
func TestModelDeciderExplainsABlockedModel(t *testing.T) {
	refusal := `Model "claude-fable-5-1" is blocked: Claude Fable and GPT Astra models are never assigned or routed.`
	cases := []struct {
		name, code, message string
		explained           bool
	}{
		{"model-blocked", "model-blocked", "blocked", true},
		{"older monomind", "unsafe", refusal, true},
		{"another refusal", "unsafe", "full access is refused in this folder", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &ModelDecider{Runtime: "claude", Model: "claude-fable-5-1", Exec: func(context.Context, monomind.ExecOptions, func(monomind.Event)) (*monomind.TurnResult, error) {
				return &monomind.TurnResult{ExitCode: 2, Err: &monomind.ProtocolError{Code: c.code, Message: c.message, Fatal: true}}, nil
			}}
			_, err := d.Decide(context.Background(), Prompt{Allowed: []string{"approve", "deny"}})
			if err == nil || !strings.Contains(err.Error(), c.message) {
				t.Fatalf("err = %v, want monomind's message", err)
			}
			if got := strings.Contains(err.Error(), "--decider-model"); got != c.explained {
				t.Fatalf("err = %v, explained = %v", err, got)
			}
		})
	}
}
