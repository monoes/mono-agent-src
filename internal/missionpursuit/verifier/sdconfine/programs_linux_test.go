//go:build linux

package sdconfine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// Through Place: a go criterion on a computer whose go lives under the home (mise) gets the version folder and the module cache
// read-only, and go's offline settings; without them the unit's home is an empty tmpfs and `go test ./...` cannot start.
func TestPlaceBindsGoFromTheHomeAndItsModuleCacheReadOnly(t *testing.T) {
	h := newFakeHome(t)
	f := newFakeSys()
	c := newConfiner(t, f, Config{Home: h.home, GoModCache: h.modCache})
	c.sys.uid = os.Getuid()
	cmd := sandboxCmd(h.gobin, "test", "./...")
	if _, err := c.Place(cmd); err != nil {
		t.Fatal(err)
	}
	lim := finish.Limits{CPUSeconds: 7, AddressSpace: 5 << 30, OpenFiles: 33, FileSize: 4096, Procs: 3001}
	want := []string{"/usr/bin/systemd-run", "--user", "--quiet", "--wait", "--pipe", "--unit=monoagent-check-4242-100-0000000000000001"}
	for _, p := range Properties(Spec{Work: testWork, Lim: lim, Caps: c.caps, PrivatePIDs: true, ReadOnly: []string{h.goroot, h.modCache}}) {
		want = append(want, "-p", p)
	}
	tmp := testWork + "/scratch/tmp"
	want = append(want, "--working-directory="+testWork+"/subject", "--", "/usr/bin/env", "-i",
		"PATH=/usr/local/bin:/usr/bin:/bin:"+filepath.Join(h.goroot, "bin"), "HOME="+testWork+"/scratch/home", "TMPDIR="+tmp, "LANG=C",
		"GOPROXY=off", "GOTOOLCHAIN=local", "GOCACHE="+tmp+"/go-build", "GOTMPDIR="+tmp, "GOMODCACHE="+h.modCache,
		h.gobin, "test", "./...")
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("argv:\n%s\nwant\n%s", strings.Join(cmd.Args, "\n"), strings.Join(want, "\n"))
	}
	for _, a := range cmd.Args {
		if a == "BindReadOnlyPaths="+h.home || strings.HasPrefix(a, "BindPaths="+h.home) {
			t.Fatalf("the home is bound: %s", a)
		}
	}
}

// A refusal is a placement error: nothing is started, and the criterion says why (the task waits for the person).
func TestPlaceRefusesAProgramItMayNotShow(t *testing.T) {
	h := newFakeHome(t)
	f := newFakeSys()
	c := newConfiner(t, f, Config{Home: h.home, GoModCache: h.modCache})
	c.sys.uid = os.Getuid()
	tool := filepath.Join(h.home, ".ssh", "go")
	writeExe(t, tool)
	cmd := sandboxCmd(tool, "version")
	before := snapshot(cmd)
	if _, err := c.Place(cmd); err == nil || !strings.Contains(err.Error(), "not started") {
		t.Fatalf("placed: %v", err)
	}
	if snapshot(cmd) != before || len(f.called()) != 0 {
		t.Fatalf("the command was changed or a unit started: %v", f.called())
	}
	// an unknown home: nothing under a home folder is shown
	c.cfg.Home = ""
	if _, err := c.Place(sandboxCmd(h.gobin, "version")); err == nil {
		t.Fatal("go under a home was placed with no home known")
	}
}

// Where the module cache may hold private modules, Place does not bind it and the criterion's result says why.
func TestPlaceWithholdsAPrivateModuleCacheAndSaysWhy(t *testing.T) {
	h := newFakeHome(t)
	f := newFakeSys()
	c := newConfiner(t, f, Config{Home: h.home, GoModCache: h.modCache, GoModCacheWithheld: "GOPRIVATE is set in go's settings file"})
	c.sys.uid = os.Getuid()
	c.TakeNotes()
	cmd := sandboxCmd(h.gobin, "test", "./...")
	if _, err := c.Place(cmd); err != nil {
		t.Fatal(err)
	}
	for _, a := range cmd.Args {
		if strings.Contains(a, h.modCache) {
			t.Fatalf("the module cache reaches the unit: %s", a)
		}
	}
	notes := c.TakeNotes()
	if len(notes) != 1 || !strings.Contains(notes[0], "GOPRIVATE") {
		t.Fatalf("notes %v", notes)
	}
	if c.TakeNotes() != nil {
		t.Fatal("the notes are not cleared")
	}
}

// A program found as a link (~/.local/bin/go into a mise install) is started by its real path: the link's folder is not bound,
// so the unit could not start the link.
func TestPlaceStartsAProgramFoundAsALinkByItsRealPath(t *testing.T) {
	h := newFakeHome(t)
	f := newFakeSys()
	c := newConfiner(t, f, Config{Home: h.home, GoModCache: h.modCache})
	c.sys.uid = os.Getuid()
	bin := filepath.Join(h.home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "go")
	if err := os.Symlink(h.gobin, link); err != nil {
		t.Fatal(err)
	}
	cmd := sandboxCmd(link, "test", "./...")
	if _, err := c.Place(cmd); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(h.gobin)
	if err != nil {
		t.Fatal(err)
	}
	n := len(cmd.Args)
	if got := cmd.Args[n-3:]; got[0] != real || got[1] != "test" {
		t.Fatalf("the unit starts %v, want %s", got, real)
	}
	for _, a := range cmd.Args {
		if strings.Contains(a, bin) {
			t.Fatalf("the link's folder reaches the unit: %s", a)
		}
	}
}
