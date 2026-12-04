package doomsday

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// A check row is counted by its outcome word, not by how its detail ends (#1861): a failed check whose detail ends in
// " pass" is not a passed check, so the host does not drive a finish the operator began.
func TestAFailedCheckWhoseDetailEndsInPassIsNotAPass(t *testing.T) {
	r, _ := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.w.Chained().AppendAudit(ctx, "p1", 1, KindFinishChecked, "round=1 fail: c0: fail (the output was pass"); err != nil {
		t.Fatal(err)
	}
	if line, err := r.fe.advanceStoppedFinish(ctx); err != nil || line != "" {
		t.Fatalf("the host drove a finish the operator began: %q %v", line, err)
	}
	if f, err := r.w.Chained().FinishLedger("p1", 1).Facts(ctx); err != nil || f.Round.N != 0 {
		t.Fatalf("the finish was frozen: %+v %v", f, err)
	}
	if n, err := failedFinishChecks(ctx, r.w.DB, "p1", 1); err != nil || n != 1 {
		t.Fatalf("failed checks %d %v, want 1", n, err)
	}
}

// A check the host could not run (here the run's unit cannot take a criterion) is its own outcome (#1861): it closes the
// request and lifts the hold, the boss is told it does not count, and it uses up none of the boss's MaxFinishChecks.
func TestACheckThatCouldNotRunDoesNotUseUpTheBossChecks(t *testing.T) {
	r, top := checkRig(t, failingCharterJSON)
	ctx := context.Background()
	r.fe.SandboxFor = func(int64) func(context.Context, int64) (finish.Sandbox, func(), error) {
		return func(context.Context, int64) (finish.Sandbox, func(), error) {
			return finish.Sandbox{}, nil, errors.New("no containment kernel is wired")
		}
	}
	for i := 1; i <= MaxFinishChecks+1; i++ {
		res, err := r.w.BossFinishBegin(ctx, top)
		if err != nil || !res.Accepted {
			t.Fatalf("request %d: %+v %v", i, res, err)
		}
		line, err := r.fe.DriveFinish(ctx)
		if err != nil || !strings.Contains(line, "could not run") {
			t.Fatalf("request %d: %q %v", i, line, err)
		}
		if r.w.FinishHeld(ctx) {
			t.Fatalf("request %d: the run is still held after a check that could not run", i)
		}
		if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
			t.Fatalf("request %d: the request was checked again: %q %v", i, line, err)
		}
	}
	if n, err := failedFinishChecks(ctx, r.w.DB, "p1", 1); err != nil || n != 0 {
		t.Fatalf("failed checks %d %v, want 0", n, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("the run: %+v", run)
	}
	cmds, err := coderhost.NewStore(r.w.DB).Pending()
	if err != nil {
		t.Fatal(err)
	}
	var told int
	for _, c := range cmds {
		if c.ConversationID == "conv-boss" && strings.Contains(c.Message, "could not be checked") && strings.Contains(c.Message, "does not count") {
			told++
		}
	}
	if told != MaxFinishChecks+1 {
		t.Fatalf("the boss was told %d time(s), want %d", told, MaxFinishChecks+1)
	}
	if got := finishDecideItems(t, r); len(got) != 1 || got[0].ConversationID != "conv-boss" || got[0].RefID != top {
		t.Fatalf("the person was not told the finish could not be checked: %+v", got)
	}
}

// A boss check that failed does not pin the finish's subject (#1861): the boss's request checked its own working folder,
// and the person who then finishes from the terminal may still name another subject.
func TestAFailedBossCheckLeavesThePersonFreeToNameTheSubject(t *testing.T) {
	r := newFinRig(t, failingCharterJSON)
	if _, err := r.w.DB.Exec(`INSERT OR IGNORE INTO profiles (id, name) VALUES ('p1', 'P1')`); err != nil {
		t.Fatal(err)
	}
	a, err := ai.NewAIStore(r.w.DB)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := a.CreateConversationAccess("p1", "agent", "", "claude", "", "m1", "workspace", r.subject, "")
	if err != nil {
		t.Fatal(err)
	}
	top := r.topLead(t, conv.ID)
	r.start(t)
	if err := r.boss(t, top); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || !strings.Contains(line, "failed") {
		t.Fatalf("%q %v", line, err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.fe.FinishAdvance(ctx, FinishOptions{Subject: other}); err != nil {
		t.Fatalf("the person's subject was refused: %v", err)
	}
	if got, err := r.fe.subjectRoot(1, ""); err != nil || got != abs(other) {
		t.Fatalf("the finish's subject is %q (%v), want the person's %q", got, err, other)
	}
}

// finishDecideItems are the open person items that ask the person to decide the run's finish.
func finishDecideItems(t *testing.T, r *finRig) []coderhost.PersonItem {
	t.Helper()
	items, err := coderhost.NewStore(r.w.DB).OpenPersonItems("p1")
	if err != nil {
		t.Fatal(err)
	}
	var out []coderhost.PersonItem
	for _, it := range items {
		if it.Kind == coderhost.ItemFinishDecide {
			out = append(out, it)
		}
	}
	return out
}

// After the boss's last failed check the person gets an item in their inbox (#1861), not only the boss a message. The item
// does not hold back the person's own `doomsday finish --begin`, and it goes when the run stops.
func TestAfterTheLastFailedCheckThePersonIsTold(t *testing.T) {
	r, top := checkRig(t, failingCharterJSON)
	ctx := context.Background()
	for round := 1; round <= MaxFinishChecks; round++ {
		if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
			t.Fatalf("round %d: %+v %v", round, res, err)
		}
		if _, err := r.fe.DriveFinish(ctx); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		want := 0
		if round == MaxFinishChecks {
			want = 1
		}
		if got := finishDecideItems(t, r); len(got) != want {
			t.Fatalf("round %d: %d item(s) for the person, want %d: %+v", round, len(got), want, got)
		}
	}
	if got := finishDecideItems(t, r); got[0].ConversationID != "conv-boss" || got[0].RefID != top {
		t.Fatalf("the item: %+v", got[0])
	}
	if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
		t.Fatalf("the person's finish was held back by the item that asks for it: %+v %v", res, err)
	}
	if got := finishDecideItems(t, r); len(got) != 0 {
		t.Fatalf("the item is still open after the run stopped: %+v", got)
	}
}
