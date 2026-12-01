package verifier

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// gitRepo makes root a git work tree with a.txt tracked, new.txt untracked, and an ignored build folder holding a file larger
// than a whole snapshot may be (sparse, so it takes no disk).
func gitRepo(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "a.txt"}} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("build/\nnode_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "build", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "build", "deep", "out.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(finish.MaxSnapshotBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// In a git work tree the machine checker snapshots what git lists: the tracked and the untracked-not-ignored files, never the
// ignored build output, which on its own is over the snapshot's limit.
func TestRunMachineSnapshotsWhatGitListsInAWorkTree(t *testing.T) {
	r := newRig(t, true)
	gitRepo(t, r.root)
	cs := []Criterion{crit("c1", "file", "a.txt", "exists"), crit("c2", "file", "new.txt", "exists"), crit("c3", "file", ".gitignore", "exists"),
		crit("c4", "file", "build/deep/out.bin", "absent"), crit("c5", "file", "build", "absent")}
	res, err := r.machine().RunMachine(context.Background(), r.root, cs)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomePassedMachine || res.SubjectFiles != 3 {
		t.Fatalf("result %s", dump(res))
	}

	// The goal checker still snapshots the whole folder (its own limits refuse it here).
	if res := r.run(crit("c1", "file", "a.txt", "exists")); res.Outcome != OutcomeCannotCheck || res.Reason != ReasonSnapshotRefused {
		t.Fatalf("goal checker: %s", dump(res))
	}
}

// A file added to the listing while the criteria ran makes the check stale: the listing is read again for the recheck.
func TestRunMachineInAWorkTreeSeesANewFileAsAChange(t *testing.T) {
	r := newRig(t, true)
	gitRepo(t, r.root)
	k := r.machine()
	k.cfg.afterCriteria = func() { os.WriteFile(filepath.Join(r.root, "later.txt"), []byte("x"), 0o644) }
	res, err := k.RunMachine(context.Background(), r.root, []Criterion{crit("c1", "file", "a.txt", "exists")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeStale {
		t.Fatalf("result %s", dump(res))
	}
	// ... but ignored build output changing does not.
	k = r.machine()
	k.cfg.afterCriteria = func() { os.WriteFile(filepath.Join(r.root, "build", "more.o"), []byte("x"), 0o644) }
	if res, err = k.RunMachine(context.Background(), r.root, []Criterion{crit("c1", "file", "a.txt", "exists")}); err != nil || res.Outcome != OutcomePassedMachine {
		t.Fatalf("ignored change: %s %v", dump(res), err)
	}
}

func TestMachineCapsAreTheMissionsNotTheGoalCheckers(t *testing.T) {
	r := newRig(t, true)
	k := r.machine()
	if k.crit != 15*time.Minute || k.tot != 45*time.Minute {
		t.Fatalf("machine caps %s / %s, want 15m / 45m", k.crit, k.tot)
	}
	k, err := NewMachine(MachineConfig{ScratchBase: r.base, CriterionTimeout: time.Hour, TotalTimeout: 2 * time.Hour})
	if err != nil || k.crit != MachineCriterionTimeout || k.tot != MachineTotalTimeout {
		t.Fatalf("raised caps: %v %s / %s", err, k.crit, k.tot)
	}
	if k, _ = NewMachine(MachineConfig{ScratchBase: r.base, CriterionTimeout: time.Second, TotalTimeout: time.Minute}); k.crit != time.Second || k.tot != time.Minute {
		t.Fatalf("lowered caps %s / %s", k.crit, k.tot)
	}
	if g := r.checker(); g.crit != 2*time.Minute || g.tot != 20*time.Minute {
		t.Fatalf("goal checker caps %s / %s", g.crit, g.tot)
	}
}
