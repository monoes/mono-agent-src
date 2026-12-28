package browserctl

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/testdb"
)

func TestAuditDecideSiteItemIfStaleGuardDoesNotWriteAllowRule(t *testing.T) {
	actAsHuman(t)
	db := testdb.Open(t).DB
	ctx := context.Background()
	id, err := AskSite(ctx, db, "p1", KindOther, "https://guard-test.example/page", nil)
	if err != nil {
		t.Fatal(err)
	}
	stale := &RowGuard{ReadOnly: "stale-ro", Editable: "stale-ed"}
	_, err = DecideSiteItemIf(ctx, db, "p1", id, true, stale)
	if !errors.Is(err, ErrItemChanged) {
		t.Fatalf("DecideSiteItemIf with stale guard = %v, want ErrItemChanged", err)
	}
	p, err := LoadPermissions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sited(RuleAllow)) != 0 {
		t.Fatalf("stale RowGuard approval must NOT have added RuleAllow: %+v", p.Sites)
	}
}

func TestAuditDecideSubmitItemIfRacedReturnsStateError(t *testing.T) {
	actAsHuman(t)
	db := testdb.Open(t).DB
	ctx := context.Background()
	it, err := CreateSubmitItem(ctx, db, SubmitRequest{
		Profile:  "p1",
		URL:      "https://example.com/form",
		Via:      "click",
		TabID:    1,
		Instance: "inst",
	})
	if err != nil {
		t.Fatal(err)
	}
	// First decision succeeds.
	if _, err := DecideSubmitItem(ctx, db, "p1", it.ID, false); err != nil {
		t.Fatal(err)
	}
	// Second decision must return *SubmitStateError, never nil.
	_, err = DecideSubmitItem(ctx, db, "p1", it.ID, true)
	var stateErr *SubmitStateError
	if !errors.As(err, &stateErr) {
		t.Fatalf("second DecideSubmitItem = %v, want *SubmitStateError", err)
	}
}
