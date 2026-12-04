//go:build linux

package sdconfine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/missionpursuit/verifier"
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
	for _, p := range Properties(Spec{Work: testWork, Lim: lim, Caps: c.caps, PrivatePIDs: true, ReadOnly: []string{h.goroot, h.modCache}, Homes: c.homes}) {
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

// Through Place: cargo, a rustup proxy, is started by its own name, with rustup bound at each proxy's path and the self-check
// accepting exactly those binds.
func TestPlaceStartsARustupProxyByItsOwnName(t *testing.T) {
	h := newFakeHome(t)
	rustup, cargo, rh := rustupHome(t, h)
	c := newConfiner(t, newFakeSys(), Config{Home: h.home})
	c.sys.uid = os.Getuid()
	cmd := sandboxCmd(cargo, "test", "--offline")
	if _, err := c.Place(cmd); err != nil {
		t.Fatal(err)
	}
	n := len(cmd.Args)
	if got := cmd.Args[n-3:]; got[0] != cargo || got[1] != "test" {
		t.Fatalf("the unit starts %v, want %s", got, cargo)
	}
	for _, want := range []string{"BindReadOnlyPaths=" + rustup + ":" + cargo, "BindReadOnlyPaths=" + rustup + ":" + filepath.Join(filepath.Dir(cargo), "rustdoc"),
		"BindReadOnlyPaths=" + filepath.Join(rh, "toolchains"), "RUSTUP_HOME=" + rh, "CARGO_NET_OFFLINE=true"} {
		if !contains(cmd.Args, want) {
			t.Fatalf("argv lacks %s:\n%s", want, strings.Join(cmd.Args, "\n"))
		}
	}
	for _, a := range cmd.Args {
		if strings.Contains(a, filepath.Join(rh, "downloads")) || a == "BindReadOnlyPaths="+rh {
			t.Fatalf("more of ~/.rustup reaches the unit: %s", a)
		}
	}
}

// A home that lies outside /home, /root and /run/user is hidden by a read-only tmpfs of its own: ProtectHome does not reach
// it. The probe and every unit carry it, and the self-check refuses a list without it.
func TestAHomeOutsideTheHomeFoldersIsHiddenInEveryUnit(t *testing.T) {
	f := newFakeSys()
	c := newConfiner(t, f, Config{Home: "/usr/share"}) // any existing folder outside /home does: nothing is written there
	if !reflect.DeepEqual(c.homes, []string{"/usr/share"}) {
		t.Fatalf("homes %v", c.homes)
	}
	cmd := sandboxCmd("/usr/bin/true")
	if _, err := c.Place(cmd); err != nil {
		t.Fatal(err)
	}
	if !contains(cmd.Args, "TemporaryFileSystem=/usr/share:ro") {
		t.Fatalf("the home is not hidden:\n%s", strings.Join(cmd.Args, "\n"))
	}
	spec := Spec{Work: testWork, Lim: finish.Limits{CPUSeconds: 7}, Homes: c.homes}
	if err := CheckProperties(withoutExact("TemporaryFileSystem=/usr/share:ro")(Properties(spec)), spec); err == nil {
		t.Fatal("a list without the home's tmpfs passed the self-check")
	}
	// the probe carried it too
	f2 := newFakeSys()
	if _, err := newWith(context.Background(), Config{ScratchBase: t.TempDir(), Home: "/usr/share"}, f2.sys()); err != nil {
		t.Fatal(err)
	}
	if !has(strings.Fields(strings.Join(f2.called(), " ")), "TemporaryFileSystem=/usr/share:ro") {
		t.Fatalf("the probe does not hide the home: %v", f2.called())
	}
}

func TestOutsideHomesKeepsOnlyTheHomesProtectHomeMisses(t *testing.T) {
	got, err := outsideHomes("", "relative", "/home/x", "/root", "/run/user/1000", "/", "/nonexistent-home-x", "/usr", "/usr")
	if err != nil || !reflect.DeepEqual(got, []string{"/usr"}) {
		t.Fatalf("%v %v", got, err)
	}
	// a home linked out of /home is hidden where it lies
	dir := filepath.Join(t.TempDir(), "h")
	if err := os.Symlink("/usr/share", dir); err != nil {
		t.Fatal(err)
	}
	if got, err := outsideHomes(dir); err != nil || !reflect.DeepEqual(got, []string{"/usr/share"}) {
		t.Fatalf("a linked home: %v %v", got, err)
	}
	// a colon cannot be written in a tmpfs property: the confiner is unavailable rather than the home visible
	colon, err := os.MkdirTemp("/var/tmp", "home:")
	if err != nil {
		t.Skipf("no folder with a colon outside /home: %v", err)
	}
	defer os.Remove(colon)
	if _, err := outsideHomes(colon); !IsUnavailable(err) {
		t.Fatalf("a home with a colon: %v", err)
	}
}

// A refusal under a very long home keeps the rule it names within the 600 bytes a criterion's detail keeps (verifier's
// detailCap, with the sandbox's own prefix): the home is written as ~.
func TestARefusalUnderALongHomeKeepsItsRule(t *testing.T) {
	h := newFakeHome(t)
	long := h.home
	for len(long) < 300 {
		long = filepath.Join(long, "a-rather-long-folder-name")
	}
	if err := os.MkdirAll(long, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(long, "tools", "lint")
	writeExe(t, tool)
	c := newConfiner(t, newFakeSys(), Config{Home: long})
	c.sys.uid = os.Getuid()
	_, err := c.Place(sandboxCmd(tool))
	if err == nil {
		t.Fatal("placed")
	}
	detail := verifier.Excerpt("the criterion cannot be placed in the containment unit, so it was not started: "+err.Error(), 600)
	if !strings.Contains(detail, "one program of ~/go/bin or ~/.cargo/bin)") || !strings.Contains(detail, "~/tools/lint") {
		t.Fatalf("the rule was cut (%d bytes): %s", len(detail), detail)
	}
	// a folder whose name merely begins with the home's is not written as ~
	if got := tildeHome("the program "+long+"x/y is refused", long); !strings.Contains(got, long+"x/y") {
		t.Fatalf("%s", got)
	}
}
