package doomsday

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/types"
)

func TestClassifySafeAuditRow(t *testing.T) {
	cases := []struct {
		name       string
		kind       string
		payload    string
		wantOK     bool
		wantClass  store.FeedClass
		wantOp     string
		wantResult string
		wantRef    string
	}{
		{
			name:      "strategy proposal surfaces safe direction id only",
			kind:      types.KindProposal,
			payload:   `{"direction":"dir-1","key":"abcd","title":"TOPSECRET title"}`,
			wantOK:    true,
			wantClass: feedClassStrategy,
			wantOp:    "proposal",
			wantRef:   "dir-1",
		},
		{
			name:       "strategy novelty surfaces closed outcome",
			kind:       types.KindNovelty,
			payload:    `{"direction":"dir-2","outcome":"accepted"}`,
			wantOK:     true,
			wantClass:  feedClassStrategy,
			wantOp:     "novelty",
			wantResult: "accepted",
			wantRef:    "dir-2",
		},
		{
			name:       "strategy direction state surfaces closed target state",
			kind:       types.KindDirectionState,
			payload:    `{"direction":"dir-3","from":"proposed","to":"active"}`,
			wantOK:     true,
			wantClass:  feedClassStrategy,
			wantOp:     "direction.state",
			wantResult: "active",
			wantRef:    "dir-3",
		},
		{
			name:       "strategy epoch begin surfaces trigger and epoch ref",
			kind:       types.KindEpochBegin,
			payload:    `{"epoch":"p1/1/1","trigger":"timer","model":"claude/opus"}`,
			wantOK:     true,
			wantClass:  feedClassStrategy,
			wantOp:     "epoch.begin",
			wantResult: "timer",
			wantRef:    "p1/1/1",
		},
		{
			name:       "strategy ops decision",
			kind:       "ops.strategy.propose.approved",
			payload:    `{"ApprovalID":"ap-7","Note":"SECRET_USER_PII"}`,
			wantOK:     true,
			wantClass:  feedClassStrategy,
			wantOp:     ops.OpStrategyPropose,
			wantResult: "approved",
			wantRef:    "ap-7",
		},
		{
			name:      "strategy counter consume",
			kind:      "counter.consume",
			payload:   "strategy_proposals prop-1 1",
			wantOK:    true,
			wantClass: store.ClassSpend,
			wantOp:    ops.KindStrategyProposals,
			wantRef:   "prop-1",
		},
		{
			name:      "merge event",
			kind:      "merge.begin",
			payload:   "some private branch name",
			wantOK:    true,
			wantClass: feedClassMerge,
			wantOp:    "begin",
		},
		{
			name:    "unknown boss note remains redacted",
			kind:    "boss.note",
			payload: "TOPSECRETVALUE",
			wantOK:  false,
		},
		{
			name:    "unknown ops kind remains redacted",
			kind:    "ops.unknown.approved",
			payload: "{}",
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := classifySafeAuditRow(10, tc.kind, tc.payload)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v, want %v (got=%+v)", ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.Class != tc.wantClass || got.Op != tc.wantOp || got.Result != tc.wantResult || got.Ref != tc.wantRef {
				t.Fatalf("got %+v, want class=%q op=%q result=%q ref=%q", got, tc.wantClass, tc.wantOp, tc.wantResult, tc.wantRef)
			}
		})
	}
}

func TestFeedSurfacesSafeBossEventsAndStillRedactsSecrets(t *testing.T) {
	w, db := newWire(t, func() error { return nil }, fakeKernel{}, nil)
	w.start(t)
	ctx := context.Background()
	sq := w.w.Store

	// Append a strategy.* row via the real strategy audit writer.
	tx, err := db.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := sq.AppendStrategyAuditTx(ctx, tx, "p1", 1, types.KindProposal, `{"direction":"dir-9","key":"deadbeef"}`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// Append a strategy ops row, a merge row, and an unknown secret row.
	if _, err := sq.AppendAudit(ctx, "p1", 1, "ops.strategy.propose.approved", `{"ApprovalID":"ap-42","Detail":"SECRET_EMAIL@example.com"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := sq.AppendAudit(ctx, "p1", 1, "merge.begin", "SECRET_BRANCH_NAME"); err != nil {
		t.Fatal(err)
	}
	if _, err := sq.AppendAudit(ctx, "p1", 1, "boss.note", "TOPSECRET_BOSS_NOTE"); err != nil {
		t.Fatal(err)
	}

	// Wire a ReadEngine without witness so the raw AppendAudit rows above verify as unanchored.
	w.w.DB = db.DB
	re := w.w.ReadEngine()
	re.HeadAnchor = nil
	r := newRig()
	r.deps.Engine = func() Engine { return re }

	// Text mode
	textOut, err := run(t, r.deps, "", "feed", "--limit", "20")
	if err != nil {
		t.Fatalf("feed text: %v\n%s", err, textOut)
	}
	for _, want := range []string{
		"strategy strategy.proposal proposal ref=dir-9",
		"strategy ops.strategy.propose.approved strategy.propose approved ref=ap-42",
		"merge merge.begin begin",
		"other (redacted)",
	} {
		if !strings.Contains(textOut, want) {
			t.Errorf("feed text missing %q:\n%s", want, textOut)
		}
	}
	for _, leak := range []string{"SECRET_EMAIL", "SECRET_BRANCH_NAME", "TOPSECRET_BOSS_NOTE"} {
		if strings.Contains(textOut, leak) {
			t.Errorf("feed text leaked %q:\n%s", leak, textOut)
		}
	}

	// JSON mode
	r.deps.JSONOutput = func() bool { return true }
	jsonOut, err := run(t, r.deps, "", "feed", "--limit", "20")
	if err != nil {
		t.Fatalf("feed json: %v\n%s", err, jsonOut)
	}
	var page FeedPage
	if err := json.Unmarshal([]byte(jsonOut), &page); err != nil {
		t.Fatalf("feed json unmarshal: %v\n%s", err, jsonOut)
	}
	byKind := map[string]FeedRow{}
	for _, it := range page.Items {
		byKind[it.Kind] = it
	}
	if row, ok := byKind[types.KindProposal]; !ok || row.Class != "strategy" || row.Ref != "dir-9" {
		t.Errorf("strategy.proposal row: %+v", row)
	}
	if row, ok := byKind["ops.strategy.propose.approved"]; !ok || row.Class != "strategy" || row.Result != "approved" || row.Ref != "ap-42" {
		t.Errorf("ops.strategy.propose.approved row: %+v", row)
	}
	if row, ok := byKind["merge.begin"]; !ok || row.Class != "merge" {
		t.Errorf("merge.begin row: %+v", row)
	}
	if row, ok := byKind[store.RedactedKind]; !ok || row.Class != "other" {
		t.Errorf("unknown row should remain redacted: %+v", row)
	}
	for _, leak := range []string{"SECRET_EMAIL", "SECRET_BRANCH_NAME", "TOPSECRET_BOSS_NOTE"} {
		if strings.Contains(jsonOut, leak) {
			t.Errorf("feed json leaked %q:\n%s", leak, jsonOut)
		}
	}
}
