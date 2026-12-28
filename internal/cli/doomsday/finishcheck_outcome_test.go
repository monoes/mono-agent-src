package doomsday

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// noKernel is a SandboxFor whose unit cannot take a criterion: every check is a fault.
func noKernel(int64) func(context.Context, int64) (finish.Sandbox, func(), error) {
	return func(context.Context, int64) (finish.Sandbox, func(), error) {
		return finish.Sandbox{}, nil, errors.New("no containment kernel is wired")
	}
}

// A check the host could not run (here the run's unit cannot take a criterion) is its own outcome (#1861): it closes the
// request and lifts the hold, the boss is told it does not count, and it uses up none of the boss's MaxFinishChecks.
func TestACheckThatCouldNotRunDoesNotUseUpTheBossChecks(t *testing.T) {
	r, top := checkRig(t, failingCharterJSON)
	ctx := context.Background()
	r.fe.SandboxFor = noKernel
	for i := 1; i <= MaxFinishFaults; i++ {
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
	if told != MaxFinishFaults {
		t.Fatalf("the boss was told %d time(s), want %d", told, MaxFinishFaults)
	}
	if got := finishDecideItems(t, r); len(got) != 1 || got[0].ConversationID != "conv-boss" || got[0].RefID != top {
		t.Fatalf("the person was not told the finish could not be checked: %+v", got)
	}
}

// After MaxFinishFaults checks in a row that could not run, the boss's next request is refused without a check (#1861): a
// host that can never check does not cost a boss turn per request for good. A check that ran in between ends the streak.
func TestFaultsInARowStopTheBossRequestsAndACheckThatRanResetsThem(t *testing.T) {
	r, top := checkRig(t, failingCharterJSON)
	ctx := context.Background()
	kernel := r.fe.SandboxFor
	ask := func(what string, sandbox func(int64) func(context.Context, int64) (finish.Sandbox, func(), error), want string) {
		t.Helper()
		r.fe.SandboxFor = sandbox
		if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
			t.Fatalf("%s: %+v %v", what, res, err)
		}
		if line, err := r.fe.DriveFinish(ctx); err != nil || !strings.Contains(line, want) {
			t.Fatalf("%s: %q %v", what, line, err)
		}
	}
	for i := 1; i < MaxFinishFaults; i++ {
		ask("a fault before the fail", noKernel, "could not run")
	}
	ask("a check that ran", kernel, "failed")
	for i := 1; i <= MaxFinishFaults; i++ {
		ask("a fault after the fail", noKernel, "could not run")
	}
	var before int
	if err := r.w.DB.QueryRow(`SELECT COUNT(*) FROM doomsday_audit WHERE profile = 'p1' AND generation = 1 AND kind IN (?, ?)`, KindFinishRequest, KindFinishChecked).Scan(&before); err != nil {
		t.Fatal(err)
	}
	res, err := r.w.BossFinishBegin(ctx, top)
	if err != nil || res.Accepted || !strings.Contains(res.Refused, "could not run the check the last 3 times") {
		t.Fatalf("the request after %d faults in a row: %+v %v", MaxFinishFaults, res, err)
	}
	if r.w.FinishHeld(ctx) {
		t.Fatal("a refused request holds the run")
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
		t.Fatalf("a refused request was checked: %q %v", line, err)
	}
	var after int
	if err := r.w.DB.QueryRow(`SELECT COUNT(*) FROM doomsday_audit WHERE profile = 'p1' AND generation = 1 AND kind IN (?, ?)`, KindFinishRequest, KindFinishChecked).Scan(&after); err != nil || after != before {
		t.Fatalf("the refused request wrote request or check rows: %d then %d %v", before, after, err)
	}
	if n, err := failedFinishChecks(ctx, r.w.DB, "p1", 1); err != nil || n != 1 {
		t.Fatalf("failed checks %d %v, want 1 (the refusal costs no check)", n, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("the run: %+v", run)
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

const slowCharterJSON = `{"goal":"ship it","limits":{"budget_micro":5000000},
"criteria":[{"kind":"command","command":"sleep 30","expected":"exit:0"},{"kind":"rubric","text":"the docs read well"}],
"pins":{"boss":{"provider":"p","model":"m","version":"1"},"verifier":{"provider":"p","model":"v","version":"2"},"judging_policy":"j1"}}`

// The check has a total deadline below the hold (#1861): a check that overruns it ends as a check the host could not run,
// so the hold is lifted and none of the boss's checks is used up. A criterion killed at the deadline is not a failed one.
func TestACheckThatOverrunsItsDeadlineIsAFault(t *testing.T) {
	if finishCheckMax >= finishHoldMax {
		t.Fatalf("the check's deadline %s is not below the hold %s", finishCheckMax, finishHoldMax)
	}
	r, top := checkRig(t, slowCharterJSON)
	ctx := context.Background()
	scratch := t.TempDir()
	r.fe.SandboxFor = func(int64) func(context.Context, int64) (finish.Sandbox, func(), error) {
		return func(context.Context, int64) (finish.Sandbox, func(), error) {
			// the criterion's own limit is longer than the check's deadline
			return finish.Sandbox{Scratch: scratch, Timeout: 5 * time.Second, Place: func(*exec.Cmd) (func(), error) { return func() {}, nil }}, func() {}, nil
		}
	}
	r.fe.CheckTimeout = 300 * time.Millisecond
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	began := time.Now()
	line, err := r.fe.DriveFinish(ctx)
	if err != nil || !strings.Contains(line, "could not run") || !strings.Contains(line, "did not finish within") {
		t.Fatalf("%q %v", line, err)
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Fatalf("the check took %s, past its deadline", took)
	}
	if r.w.FinishHeld(ctx) {
		t.Fatal("the run is still held after a check that overran")
	}
	if n, err := failedFinishChecks(ctx, r.w.DB, "p1", 1); err != nil || n != 0 {
		t.Fatalf("failed checks %d %v, want 0", n, err)
	}
	if n, err := finishFaultStreak(ctx, r.w.DB, "p1", 1); err != nil || n != 1 {
		t.Fatalf("fault streak %d %v, want 1", n, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("the run: %+v", run)
	}
}

const rubricOnlyCharterJSON = `{"goal":"ship it","limits":{"budget_micro":5000000},
"criteria":[{"kind":"rubric","text":"the docs read well"}],
"pins":{"boss":{"provider":"p","model":"m","version":"1"},"verifier":{"provider":"p","model":"v","version":"2"},"judging_policy":"j1"}}`

func TestRubricOnlyCharterRefusesDuplicateFinishRequest(t *testing.T) {
	r, top := checkRig(t, rubricOnlyCharterJSON)
	ctx := context.Background()
	res, err := r.w.BossFinishBegin(ctx, top)
	if err != nil || !res.Accepted {
		t.Fatalf("first request: %+v %v", res, err)
	}
	line, err := r.fe.DriveFinish(ctx)
	if err != nil || !strings.Contains(line, "held for person") {
		t.Fatalf("DriveFinish: %q %v", line, err)
	}
	if got := finishDecideItems(t, r); len(got) != 1 {
		t.Fatalf("expected 1 finish_decide item, got %+v", got)
	}
	// A second finish request on the same rubric-only run must be refused instead of looping.
	res2, err := r.w.BossFinishBegin(ctx, top)
	if err != nil || res2.Accepted || !strings.Contains(res2.Refused, "no machine criteria") {
		t.Fatalf("second request: %+v %v", res2, err)
	}
	if line2, err := r.fe.DriveFinish(ctx); err != nil || line2 != "" {
		t.Fatalf("refused second request should leave nothing to drive: %q %v", line2, err)
	}
}
