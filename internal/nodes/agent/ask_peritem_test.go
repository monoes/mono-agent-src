package agent

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/workflow"
)

// The engine hands agent.ask its prompts unresolved (PerItemConfigFields);
// each item's prompt and system prompt are resolved against that item. Before,
// the engine resolved "{{ $json.w }}" once with the first item, so every item
// was asked about the first one.
func TestAskResolvesPromptPerItem(t *testing.T) {
	var _ workflow.PerItemConfigResolver = &AskNode{}
	var mu sync.Mutex
	var prompts, systems []string
	fakeTurns(t, func(o monomind.ExecOptions) (*monomind.TurnResult, error) {
		mu.Lock()
		prompts = append(prompts, o.Prompt)
		systems = append(systems, o.SystemPrompt)
		mu.Unlock()
		return &monomind.TurnResult{ResultText: "ok"}, nil
	})
	in := []workflow.Item{
		{JSON: map[string]interface{}{"w": "apple"}},
		{JSON: map[string]interface{}{"w": "carrot"}},
		{JSON: map[string]interface{}{"w": "salmon"}},
	}
	_, err := (&AskNode{}).Execute(context.Background(), workflow.NodeInput{Items: in}, map[string]interface{}{
		"runtime": "claude", "prompt": "Classify {{ $json.w }}.", "system_prompt": "Topic: {{$json.w}}", "concurrency": 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(prompts)
	sort.Strings(systems)
	want := []string{"Classify apple.", "Classify carrot.", "Classify salmon."}
	for i, w := range want {
		if i >= len(prompts) || prompts[i] != w {
			t.Fatalf("prompts = %q, want %q", prompts, want)
		}
		if !strings.HasSuffix(systems[i], strings.TrimSuffix(strings.TrimPrefix(w, "Classify "), ".")) {
			t.Fatalf("system prompts = %q", systems)
		}
	}
}

func TestAskResolveNoSecondOrderTemplateInjection(t *testing.T) {
	var gotPrompt, gotSystem string
	fakeTurns(t, func(o monomind.ExecOptions) (*monomind.TurnResult, error) {
		gotPrompt, gotSystem = o.Prompt, o.SystemPrompt
		return &monomind.TurnResult{ResultText: "ok"}, nil
	})
	in := []workflow.Item{{JSON: map[string]interface{}{
		"text":   "hi {{ $json.secret }} and {{ user.name }}",
		"secret": "TOP_SECRET",
	}}}
	_, err := (&AskNode{}).Execute(context.Background(), workflow.NodeInput{Items: in}, map[string]interface{}{
		"runtime":       "claude",
		"prompt":        "Sum: {{$json.text}} ({{$json.missing}})",
		"system_prompt": "Sys: {{$json.text}}",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantPrompt := "Sum: hi {{ $json.secret }} and {{ user.name }} ({{$json.missing}})"
	if gotPrompt != wantPrompt {
		t.Fatalf("prompt = %q, want %q", gotPrompt, wantPrompt)
	}
	wantSystem := "Sys: hi {{ $json.secret }} and {{ user.name }}"
	if gotSystem != wantSystem {
		t.Fatalf("system_prompt = %q, want %q", gotSystem, wantSystem)
	}
}

func TestAskPartialItemsErrorKeepsSucceededItems(t *testing.T) {
	for _, conc := range []int{1, 2} {
		t.Run("concurrency_"+string(rune('0'+conc)), func(t *testing.T) {
			fakeTurns(t, func(o monomind.ExecOptions) (*monomind.TurnResult, error) {
				if o.Prompt == "bad" {
					return &monomind.TurnResult{Err: &monomind.ProtocolError{Code: "rate_limit", Message: "429"}}, nil
				}
				return &monomind.TurnResult{ResultText: "ans:" + o.Prompt}, nil
			})
			in := []workflow.Item{
				{JSON: map[string]interface{}{"text": "one"}},
				{JSON: map[string]interface{}{"text": "bad"}},
				{JSON: map[string]interface{}{"text": "three"}},
			}
			outs, err := (&AskNode{}).Execute(context.Background(), workflow.NodeInput{Items: in}, map[string]interface{}{
				"runtime": "claude", "prompt": "{{$json.text}}", "concurrency": conc,
			})
			var pe *workflow.PartialItemsError
			if !errors.As(err, &pe) {
				t.Fatalf("err = %v, want *workflow.PartialItemsError", err)
			}
			if len(pe.FailedIndexes) != 1 || pe.FailedIndexes[0] != 1 {
				t.Fatalf("FailedIndexes = %v, want [1]", pe.FailedIndexes)
			}
			if len(outs) != 1 || len(outs[0].Items) != 2 {
				t.Fatalf("outs = %+v, want 2 succeeded items", outs)
			}
			if outs[0].Items[0].JSON["agent_response"] != "ans:one" || outs[0].Items[1].JSON["agent_response"] != "ans:three" {
				t.Fatalf("succeeded items = %+v", outs[0].Items)
			}
		})
	}

	t.Run("setup error stops early", func(t *testing.T) {
		var calls atomic.Int32
		fakeTurns(t, func(o monomind.ExecOptions) (*monomind.TurnResult, error) {
			calls.Add(1)
			return &monomind.TurnResult{Err: &monomind.ProtocolError{Code: monomind.ErrMissingBinary, Message: "claude not found"}}, nil
		})
		in := []workflow.Item{
			{JSON: map[string]interface{}{"text": "a"}},
			{JSON: map[string]interface{}{"text": "b"}},
			{JSON: map[string]interface{}{"text": "c"}},
		}
		outs, err := (&AskNode{}).Execute(context.Background(), workflow.NodeInput{Items: in}, map[string]interface{}{
			"runtime": "claude", "prompt": "{{$json.text}}", "concurrency": 1,
		})
		if err == nil || !monomind.IsAgentNotSetup(err) {
			t.Fatalf("err = %v, want agent_not_setup", err)
		}
		if outs != nil {
			t.Fatalf("outs = %+v, want nil when nothing succeeded", outs)
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d, want 1 (stopped early on setup error)", calls.Load())
		}
	})
}
