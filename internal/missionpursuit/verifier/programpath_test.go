//go:build !windows

package verifier

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// recordingConfiner refuses every placement and keeps the program the sandbox asked it to start: nothing runs.
type recordingConfiner struct {
	FakeConfiner
	mu    sync.Mutex
	progs []string
}

func (r *recordingConfiner) Place(cmd *exec.Cmd) (func(), error) {
	_, prog, _, ok := finish.UnwrapLimitsHelper(cmd.Args)
	r.mu.Lock()
	if ok {
		r.progs = append(r.progs, prog)
	}
	r.mu.Unlock()
	return nil, errors.New("recorded, not started")
}

func toolIn(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A machine checker looks a program that is not on the system path up on the app's PATH and hands the confiner its absolute
// path (the confiner then decides what of its folder a unit may see). Without a PATH the program is not found, as before.
func TestAMachineCheckerFindsAProgramOnTheAppsPath(t *testing.T) {
	r := newRig(t, true)
	apps := t.TempDir()
	tool := toolIn(t, apps, "monoagent-test-tool")
	run := func(path string) (*recordingConfiner, Result) {
		rc := &recordingConfiner{}
		k, err := NewMachine(MachineConfig{ScratchBase: r.base, Confiner: rc, NetDenyAvailable: func() bool { return true }, ProgramPath: path})
		if err != nil {
			t.Fatal(err)
		}
		res, err := k.RunMachine(context.Background(), r.root, []Criterion{{ID: "c1", Kind: "command", Spec: "monoagent-test-tool --x"}})
		if err != nil {
			t.Fatal(err)
		}
		return rc, res
	}
	rc, res := run("relative:" + apps)
	if len(rc.progs) != 1 || rc.progs[0] != tool {
		t.Fatalf("the confiner was asked to start %v, want %s (%+v)", rc.progs, tool, res)
	}
	rc, res = run("")
	if len(rc.progs) != 0 || len(res.Criteria) != 1 || !strings.Contains(res.Criteria[0].Detail, "not on the system path") {
		t.Fatalf("without the app's PATH: placed %v, %+v", rc.progs, res)
	}
}

// The app's PATH never reaches into the project or the scratch folder.
func TestTheAppsPathIntoTheProjectIsRefused(t *testing.T) {
	r := newRig(t, true)
	toolIn(t, r.root, "monoagent-test-tool")
	rc := &recordingConfiner{}
	k, err := NewMachine(MachineConfig{ScratchBase: r.base, Confiner: rc, NetDenyAvailable: func() bool { return true }, ProgramPath: r.root})
	if err != nil {
		t.Fatal(err)
	}
	res, err := k.RunMachine(context.Background(), r.root, []Criterion{{ID: "c1", Kind: "command", Spec: "monoagent-test-tool"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.progs) != 0 || res.Criteria[0].Result != ResError || !strings.Contains(res.Criteria[0].Detail, "project") {
		t.Fatalf("placed %v: %+v", rc.progs, res)
	}
}

func TestTheSystemPathComesFirstAndRelativeFoldersAreDropped(t *testing.T) {
	if got := absoluteFolders(".:bin:/a/b:/c/../d:/e"); got != "/a/b:/e" {
		t.Fatalf("%q", got)
	}
	k := &Checker{programPath: "/opt/x"}
	if got := k.searchPath(); got != finish.SystemPath+":/opt/x" {
		t.Fatalf("%q", got)
	}
	if _, err := os.Stat("/bin/sh"); err == nil {
		if p := lookProgram("sh", k.searchPath()); !strings.HasPrefix(p, "/usr/") && !strings.HasPrefix(p, "/bin/") {
			t.Fatalf("sh found at %q", p)
		}
	}
}
