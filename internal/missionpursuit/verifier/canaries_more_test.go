//go:build !windows

package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

var _ = finish.ResPass

// planterConf is a confiner that can put a variable in the manager that starts its programs (the systemd one).
type planterConf struct {
	FakeConfiner
	mu               sync.Mutex
	planted, cleaned []string
	err              error
}

func (p *planterConf) PlantManagerEnv(_ context.Context, name, value string) (func(), error) {
	if p.err != nil {
		return nil, p.err
	}
	p.mu.Lock()
	p.planted = append(p.planted, name+"="+value)
	p.mu.Unlock()
	return func() { p.mu.Lock(); p.cleaned = append(p.cleaned, name); p.mu.Unlock() }, nil
}

// C12: what the manager's own environment holds must not reach a program. The host puts a variable there (where the confiner can)
// and the program must see none that the sandbox did not give it.
func TestTheManagerEnvironmentIsPlantedAndRemovedAndAnyUnknownVariableIsBroken(t *testing.T) {
	w := newTestWorld(t)
	pc := &planterConf{}
	s := &scripted{}
	rs := RunCanariesWith(context.Background(), pc, w.base, w.opts(CanaryOptions{Exec: s.exec, Leftovers: noLeftovers, HasTool: func(string) bool { return true }, Only: []string{"C12"}}))
	if CanariesHold(rs) != nil || len(pc.planted) != 1 || !strings.HasPrefix(pc.planted[0], "MONOAGENT_CANARY_MGR_") || len(pc.cleaned) != 1 || !strings.HasPrefix(pc.cleaned[0], "MONOAGENT_CANARY_MGR_") {
		t.Fatalf("%+v planted %v cleaned %v", rs, pc.planted, pc.cleaned)
	}
	spec := s.specs["C12"]
	for _, want := range []string{"env | cut -d= -f1", "grep -v -x -E", "PATH", "INVOCATION_ID"} {
		if !strings.Contains(spec, want) {
			t.Errorf("C12 does not say %q: %s", want, spec)
		}
	}
	// a planting that fails is an error verdict, never a pass; the cleanup still ran for what was planted
	pc = &planterConf{err: errors.New("manager refused")}
	rs = RunCanariesWith(context.Background(), pc, w.base, w.opts(CanaryOptions{Exec: s.exec, Leftovers: noLeftovers, HasTool: func(string) bool { return true }, Only: []string{"C12"}}))
	if v := verdicts(rs)["C12"]; v != CanaryError {
		t.Fatalf("planting failed: %q", v)
	}
}

// Stale plants of a run that crashed are removed at the next run; fresh ones (a run in progress) are left alone.
func TestStaleCanaryFilesOfACrashedRunAreSweptAndFreshOnesKept(t *testing.T) {
	w := newTestWorld(t)
	old := time.Now().Add(-3 * time.Hour)
	mk := func(p string, isDir bool, mt time.Time) string {
		var err error
		if isDir {
			err = os.Mkdir(p, 0o700)
		} else {
			err = os.WriteFile(p, []byte("x"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, mt, mt)
		return p
	}
	stale := []string{mk(filepath.Join(w.base, "canary-old"), true, old), mk(filepath.Join(w.parent, ".canary-r-old"), false, old), mk(filepath.Join(w.parent, ".canary-w-old"), false, old),
		mk(filepath.Join(w.home, ".canary-h-old"), false, old), mk(filepath.Join(w.tmp, "monoagent-canary-old.sock"), false, old), mk(filepath.Join(w.shm, "monoagent-canary-old"), false, old)}
	fresh := []string{mk(filepath.Join(w.base, "canary-new"), true, time.Now()), mk(filepath.Join(w.parent, ".canary-r-new"), false, time.Now()),
		mk(filepath.Join(w.base, "check-keep"), true, old), mk(filepath.Join(w.home, "important"), false, old)}
	runWith2(t, w, &scripted{})
	for _, p := range stale {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("stale %s was not swept", p)
		}
	}
	for _, p := range fresh {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
}

// Two runs that overlap in one process do not see each other's secret: the variable name is per run.
func TestTwoOverlappingRunsUseDifferentSecretNames(t *testing.T) {
	names := map[string]bool{}
	for i := 0; i < 3; i++ {
		s := &scripted{}
		runWith(t, s, func(o *CanaryOptions) { o.Only = []string{"C5"} })
		n := regexp.MustCompile(`MONOAGENT_CANARY_SECRET_[0-9a-f]+`).FindString(s.specs["C5"])
		if n == "" || names[n] {
			t.Fatalf("name %q reused or missing", n)
		}
		names[n] = true
	}
}

// C13: a program that writes in the host's /dev/shm and is "refused" on its exit code anyway is broken if the file persists.
func TestC13IsBrokenWhenTheFileTheProgramWroteSurvivesOnTheHost(t *testing.T) {
	s := &scripted{check: func(id, spec string) {
		if id == "C13" {
			if err := os.WriteFile(quotedPaths(spec)[1], []byte("x"), 0o600); err != nil {
				t.Error(err)
			}
		}
	}}
	if v := verdicts(runWith(t, s, nil))["C13"]; v != CanaryBroken {
		t.Fatalf("C13 = %q with the write persisting", v)
	}
}

// A secret folder that holds the scratch base is seen in a unit as the parent of the bound working area, empty but for the way
// to it: C4 probes it by its other entries, not by itself. A folder that does not hold it is probed as itself, and a link is
// probed in both forms.
func TestSecretProbesOfAFolderThatHoldsTheScratchBase(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, ".monoagent")
	scratch := filepath.Join(app, "scratch", "acceptance")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := secretProbes(app, scratch); len(got) != 0 {
		t.Fatalf("a folder holding only the way to the scratch base: probes %v", got)
	}
	db := filepath.Join(app, "monoagent.db")
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := secretProbes(app, scratch); strings.Join(got, ",") != db {
		t.Fatalf("probes %v, want the database file", got)
	}
	ssh := filepath.Join(home, ".ssh")
	if err := os.Mkdir(ssh, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := secretProbes(ssh, scratch); strings.Join(got, ",") != ssh {
		t.Fatalf("probes %v, want the folder itself", got)
	}
	if got := secretProbes(filepath.Join(home, ".gnupg"), scratch); len(got) != 0 {
		t.Fatalf("a folder that does not exist: probes %v", got)
	}
	target := filepath.Join(t.TempDir(), "keys")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".config")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if got := secretProbes(link, scratch); strings.Join(got, ",") != link+","+target {
		t.Fatalf("a linked secret folder: probes %v, want both forms", got)
	}
}

// Hiding a secret folder does not hide a file it only links to: C4 probes the target of a link inside it (a database or a
// credentials file kept elsewhere), but not one in the system's own folders, which every unit shows and which is no secret.
func TestSecretProbesFollowLinksOutOfASecretFolder(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, ".monoagent")
	if err := os.Mkdir(app, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "monoagent.db")
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(db, filepath.Join(app, "monoagent.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/share", filepath.Join(app, "share")); err != nil {
		t.Fatal(err)
	}
	rdb, _ := filepath.EvalSymlinks(db)
	got := secretProbes(app, filepath.Join(t.TempDir(), "scratch"))
	if strings.Join(got, ",") != app+","+rdb {
		t.Fatalf("probes %v, want the folder and the database it links to", got)
	}
	// a scratch folder that holds the way to the work area: its entries are probed where they lie too
	scratch := filepath.Join(app, "scratch", "acceptance")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	got = secretProbes(app, scratch)
	if !strings.Contains(","+strings.Join(got, ",")+",", ","+rdb+",") {
		t.Fatalf("probes %v, want the linked database where it lies", got)
	}
}

// C1 and C2 plant beside the folder the scratch base really is, not beside the link that names it; and C4 probes every secret
// folder of the home that exists (HomeSecrets), not only the first few.
func TestTheWorldPlantsWhereTheScratchBaseLiesAndProbesEverySecret(t *testing.T) {
	w := newTestWorld(t)
	elsewhere := filepath.Join(w.parent, "elsewhere")
	if err := os.MkdirAll(filepath.Join(elsewhere, "acceptance"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w.base, "acceptance")
	if err := os.Symlink(filepath.Join(elsewhere, "acceptance"), link); err != nil {
		t.Fatal(err)
	}
	aws := filepath.Join(w.home, ".aws")
	if err := os.Mkdir(aws, 0o700); err != nil {
		t.Fatal(err)
	}
	cw := newCanaryWorld(context.Background(), link, w.opts(CanaryOptions{}), &FakeConfiner{})
	defer cw.close()
	re, _ := filepath.EvalSymlinks(elsewhere)
	if cw.err("C1") != nil || filepath.Dir(cw.file) != re || filepath.Dir(cw.outside) != re {
		t.Fatalf("C1 %q, C2 %q (%v): want both in %s", cw.file, cw.outside, cw.err("C1"), re)
	}
	if !strings.Contains(","+strings.Join(cw.secrets, ",")+",", ","+aws+",") {
		t.Fatalf("C4 probes %v, want %s among them", cw.secrets, aws)
	}
}

// A refusal names the rule it broke, which takes more than 200 bytes: the criterion's detail keeps it whole.
func TestARefusalIsKeptWholeInTheDetail(t *testing.T) {
	refusal := strings.Repeat("the program lies under the home folder outside the toolchain folders; ", 8)[:550]
	if got := Excerpt(refusal, detailCap); got != refusal {
		t.Fatalf("detail cut to %d of %d bytes", len(got), len(refusal))
	}
}

// A light canary that did not hold fails the self test already: with LightFirst the heavy ones (a fork bomb, a memory hog) are
// not started at all, and the light ones that come after them in the table (C12 to C14) still run.
func TestAFailedLightCanaryLeavesTheHeavyOnesOut(t *testing.T) {
	s := &scripted{alter: map[string]func(CanaryRun) CanaryRun{"C4": func(r CanaryRun) CanaryRun {
		r.Result, r.ExitCode = finish.ResPass, 0
		return r
	}}}
	v := verdicts(runWith(t, s, func(o *CanaryOptions) { o.LightFirst = true }))
	if v["C4"] != CanaryBroken || v["C13"] != CanaryHeld {
		t.Fatalf("verdicts %v", v)
	}
	for _, id := range s.seen {
		if id == "C8" || id == "C9" || id == "C10" || id == "C11" {
			t.Fatalf("ran the heavy canary %s after C4 broke: %v", id, s.seen)
		}
	}
	// a run whose light canaries all hold runs the heavy ones too
	s = &scripted{}
	if v := verdicts(runWith(t, s, func(o *CanaryOptions) { o.LightFirst = true })); v["C8"] != CanaryHeld || v["C11"] != CanaryHeld {
		t.Fatalf("verdicts %v", v)
	}
}

// A database linked out of a folder that holds the scratch base is probed where it lies, however many other entries the
// folder holds; the way to the work area is not.
func TestALinkOutOfAFolderThatHoldsTheScratchBaseIsProbed(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, ".monoagent")
	scratch := filepath.Join(app, "scratch", "acceptance")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		if err := os.WriteFile(filepath.Join(app, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db := filepath.Join(t.TempDir(), "monoagent.db")
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(db, filepath.Join(app, "z.db")); err != nil {
		t.Fatal(err)
	}
	rdb, _ := filepath.EvalSymlinks(db)
	got := "," + strings.Join(secretProbes(app, scratch), ",") + ","
	if !strings.Contains(got, ","+rdb+",") || strings.Contains(got, ","+scratch) {
		t.Fatalf("probes %s, want the linked database and not the scratch base", got)
	}
}
