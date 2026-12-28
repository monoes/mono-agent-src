package orgdecide

import (
	"context"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/testdb"
)

func TestLatestForOrdersSameSecondDecisionsCorrectly(t *testing.T) {
	db := testdb.Open(t).DB
	ctx := context.Background()
	// Exact whole second ("...00Z") followed by fractional nanosecond in the same
	// second ("...00.5Z"): RFC3339Nano text ordering previously put 'Z' > '.'.
	now := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	st := NewStore(db)
	st.now = func() time.Time { return now }

	if err := st.Record(ctx, &Decision{
		ProfileID: "p", OrgName: "growth", ItemKind: KindHIL, ItemRef: "hil-1",
		Class: "c", Tier: "low", Level: "supervised", Resolver: "rule", Verdict: VerdictEscalated,
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(500 * time.Millisecond)
	if err := st.Record(ctx, &Decision{
		ProfileID: "p", OrgName: "growth", ItemKind: KindHIL, ItemRef: "hil-1",
		Class: "c", Tier: "low", Level: "autonomous", Resolver: "model:m", Verdict: VerdictApproved,
	}); err != nil {
		t.Fatal(err)
	}

	latest, err := st.LatestFor(ctx, "p", "growth", KindHIL, "hil-1")
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || latest.Verdict != VerdictApproved || latest.Level != "autonomous" {
		t.Fatalf("LatestFor returned stale same-second decision: %+v", latest)
	}
}
