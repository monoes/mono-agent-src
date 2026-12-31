package doomsday

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestTheDesktopRoleAndRunStateComeFromTheRunningRun(t *testing.T) {
	r := newBossRig(t)
	ctx := context.Background()
	front := r.chat(t, ai.AccessFull).ID
	ref, err := r.starter().MakeBoss(ctx, front, "g")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	role := func(conv string) string {
		got, _, err := DesktopRole(ctx, r.db.DB, "p1", conv)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := role(ref.ConversationID); got != "" {
		t.Fatalf("before the run: %q", got)
	}
	exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('p1', 1, 'c1', 'running', x'00')`)
	exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, ref.SessionID)
	if got := role(ref.ConversationID); got != desktopctl.RoleBoss {
		t.Fatalf("boss: %q", got)
	}
	if got := role(front); got != "" {
		t.Fatalf("the person's own chat: %q", got)
	}
	run := desktopctl.GrantRun{Profile: "p1", Charter: "c1", Generation: 1}
	if ok, err := DesktopRunRunning(ctx, r.db.DB, run); err != nil || !ok {
		t.Fatal(ok, err)
	}
	exec(`UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'p1'`)
	if ok, err := DesktopRunRunning(ctx, r.db.DB, run); err != nil || ok {
		t.Fatal(ok, err)
	}
	if got := role(ref.ConversationID); got != "" {
		t.Fatalf("after the run: %q", got)
	}
}
