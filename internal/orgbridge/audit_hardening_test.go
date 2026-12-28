package orgbridge

import (
	"context"
	"testing"
	"time"
)

func TestAskedRoleRepliedRejectsCrossOrgSpoofing(t *testing.T) {
	if !askedRoleReplied("growth", "cfo", "cfo") {
		t.Error("bare role should match same bare role")
	}
	if !askedRoleReplied("growth", "cfo", "growth:cfo") {
		t.Error("same org prefix should match bare role")
	}
	if askedRoleReplied("growth", "cfo", "other-org:cfo") {
		t.Error("cross-org role other-org:cfo must not match bare asked role cfo in growth")
	}
	if askedRoleReplied("growth", "finance:cfo", "growth:cfo") {
		t.Error("explicit org-qualified asked role must not match different org")
	}
	if !askedRoleReplied("growth", "finance:cfo", "finance:cfo") {
		t.Error("exact org-qualified match should succeed")
	}
}

func TestWakerRejectsAskReplyFromWrongRole(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	resumed := 0
	w := &Waker{
		DB:     db,
		Mux:    NewMux(func(ctx context.Context, _, _, _ string, _ func([]byte)) error { <-ctx.Done(); return nil }),
		Resume: func(string) error { resumed++; return nil },
		RootOf: func(string) string { return "/r" },
	}
	seedWaitingExecution(t, db, "exec-spoof")
	asks := NewAskStore(db)
	ask := Ask{
		ID:             NewAskID(),
		ProfileID:      "p",
		OrgName:        "growth",
		RoleID:         "cfo",
		EndpointRoleID: "bot",
		ExecutionID:    "exec-spoof",
		NodeID:         "n",
		DeadlineAt:     time.Now().Add(time.Hour),
	}
	if err := asks.Create(ctx, ask); err != nil {
		t.Fatal(err)
	}

	// Wrong role in same org and same role name in different org must both be ignored.
	w.Handle(ctx, "p", "growth", Event{Type: "message", From: "intern", To: "bot", Subject: "re: ask:" + ask.ID, Msg: "spoof"})
	w.Handle(ctx, "p", "growth", Event{Type: "message", From: "evil:cfo", To: "bot", Subject: "re: ask:" + ask.ID, Msg: "spoof"})
	got, _ := asks.Get(ctx, ask.ID)
	if got.Status != AskWaiting || resumed != 0 {
		t.Fatalf("ask accepted spoofed reply: status=%s resumed=%d", got.Status, resumed)
	}

	// Asked role in same org succeeds.
	w.Handle(ctx, "p", "growth", Event{Type: "message", From: "growth:cfo", To: "bot", Subject: "re: ask:" + ask.ID, Msg: "approved"})
	got, _ = asks.Get(ctx, ask.ID)
	if got.Status != AskReplied || resumed != 1 {
		t.Fatalf("ask did not accept real role reply: status=%s resumed=%d", got.Status, resumed)
	}
}
