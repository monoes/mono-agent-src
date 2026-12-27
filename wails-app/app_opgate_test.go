//go:build !windows

package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

const opGateListJSON = `{"gates":[{"name":"doomsday","description":"Open-ended mode","enabled":true}],"disabled":[]}`

func TestAppOpGateListAndSet(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	bin, argsLog := chatFakeCLI(t,
		fakeChatReply{match: "config opgate", stdout: opGateListJSON + "\n"},
	)
	a, _ := newCLIChatApp(t, bin)
	a.selectForTest("work")

	if got := a.OpGateList(); got != opGateListJSON {
		t.Fatalf("OpGateList = %q, want %q", got, opGateListJSON)
	}
	if got := a.OpGateSet("doomsday", false); got != opGateListJSON {
		t.Fatalf("OpGateSet(disable) = %q, want %q", got, opGateListJSON)
	}
	if got := a.OpGateSet("doomsday", true); got != opGateListJSON {
		t.Fatalf("OpGateSet(enable) = %q, want %q", got, opGateListJSON)
	}
	var calls []string
	for _, line := range readArgsLog(t, argsLog) {
		calls = append(calls, strings.TrimPrefix(line, "--profile work --json "))
	}
	want := "config opgate list|config opgate disable doomsday|config opgate enable doomsday"
	if strings.Join(calls, "|") != want {
		t.Fatalf("CLI calls = %q, want %q", strings.Join(calls, "|"), want)
	}
}

func TestAppOpGateSetRefusesNonOperatorUnconditionally(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "an agent is running this command" })
	opgate.SetDisabledForTest(t, "doomsday")
	bin, argsLog := chatFakeCLI(t)
	a, _ := newCLIChatApp(t, bin)
	a.selectForTest("work")

	got := a.OpGateSet("doomsday", false)
	if !strings.Contains(got, `"error"`) || !strings.Contains(got, "operator") {
		t.Fatalf("OpGateSet for non-operator = %q, want operator error", got)
	}
	if calls := readArgsLog(t, argsLog); len(calls) != 0 {
		t.Fatalf("expected 0 CLI calls when refused, got %d: %v", len(calls), calls)
	}
}
