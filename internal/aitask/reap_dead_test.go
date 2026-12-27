package aitask

import (
	"context"
	"testing"
	"time"
)

func TestReapDeadRunningMovesDeadAndStaleNoHolderToNeedsUser(t *testing.T) {
	svc, _ := newService(t)
	now := time.Now().UTC()
	svc.Store.Now = func() time.Time { return now }

	// 1. Running task with a live holder stays running.
	if _, err := svc.Store.Insert(Task{ID: "at-live", Kind: "generic", ConversationID: "c1", Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SetHolder("at-live", 1001); err != nil {
		t.Fatal(err)
	}

	// 2. Running task with a dead holder moves to needs_user.
	if _, err := svc.Store.Insert(Task{ID: "at-dead", Kind: "generic", ConversationID: "c2", Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SetHolder("at-dead", 1002); err != nil {
		t.Fatal(err)
	}

	// 3. Running task with no holder_pid (0) older than NoHolderTTL moves to needs_user.
	old := now.Add(-NoHolderTTL - time.Minute)
	svc.Store.Now = func() time.Time { return old }
	if _, err := svc.Store.Insert(Task{ID: "at-noholder-old", Kind: "generic", ConversationID: "c3", Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}

	// 4. Running task with no holder_pid (0) younger than NoHolderTTL stays running.
	svc.Store.Now = func() time.Time { return now }
	if _, err := svc.Store.Insert(Task{ID: "at-noholder-fresh", Kind: "generic", ConversationID: "c4", Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}

	orig := isHolderAlive
	defer func() { isHolderAlive = orig }()
	isHolderAlive = func(pid int) bool { return pid == 1001 }

	reaped, err := svc.Store.ReapDeadRunning(context.Background())
	if err != nil {
		t.Fatalf("ReapDeadRunning: %v", err)
	}
	if len(reaped) != 2 {
		t.Fatalf("reaped = %+v, want 2 tasks", reaped)
	}
	check := func(id, want string) {
		t.Helper()
		got, err := svc.Store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want {
			t.Errorf("%s status = %q, want %q", id, got.Status, want)
		}
	}
	check("at-live", StatusRunning)
	check("at-dead", StatusNeedsUser)
	check("at-noholder-old", StatusNeedsUser)
	check("at-noholder-fresh", StatusRunning)
}
