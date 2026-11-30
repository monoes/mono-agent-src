//go:build !windows

package sdconfine

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeHome is a home folder laid out like this computer's: go from mise, a module cache, and the secret folders.
type fakeHome struct {
	home, goroot, gobin, modCache, work string
}

func newFakeHome(t *testing.T) fakeHome {
	t.Helper()
	base := t.TempDir()
	h := fakeHome{home: filepath.Join(base, "home")}
	h.work = filepath.Join(h.home, "work", "crit-1")
	h.goroot = filepath.Join(h.home, ".local", "share", "mise", "installs", "go", "1.27.4")
	h.gobin = filepath.Join(h.goroot, "bin", "go")
	h.modCache = filepath.Join(h.home, "go", "pkg", "mod")
	for _, d := range []string{filepath.Join(h.goroot, "bin"), filepath.Join(h.goroot, "pkg", "tool", "linux_amd64"), h.modCache,
		filepath.Join(h.home, ".ssh"), filepath.Join(h.home, ".config"), filepath.Join(h.home, ".local", "share", "keyrings"), h.work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExe(t, h.gobin)
	// whatever the umask, the folders are the owner's alone to write
	if err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			err = os.Chmod(p, 0o755)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return h
}

func writeExe(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func (h fakeHome) rules() accessRules {
	return accessRules{home: h.home, uid: os.Getuid(), modCache: h.modCache}
}

func TestGoFromMiseGetsItsVersionFolderAndTheModuleCacheReadOnlyAndStaysOffline(t *testing.T) {
	h := newFakeHome(t)
	acc, err := programBinds(h.gobin, h.work, h.rules())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{h.goroot, h.modCache}; !reflect.DeepEqual(acc.binds, want) {
		t.Fatalf("binds %v, want %v", acc.binds, want)
	}
	tmp := filepath.Join(h.work, "scratch", "tmp")
	want := []string{"GOPROXY=off", "GOTOOLCHAIN=local", "GOCACHE=" + filepath.Join(tmp, "go-build"), "GOTMPDIR=" + tmp, "GOMODCACHE=" + h.modCache}
	if !reflect.DeepEqual(acc.env, want) {
		t.Fatalf("env %v, want %v", acc.env, want)
	}
	if acc.pathDir != filepath.Join(h.goroot, "bin") {
		t.Fatalf("path dir %q", acc.pathDir)
	}
	for _, k := range []string{"GOFLAGS", "GOPATH"} {
		if strings.Contains(strings.Join(acc.env, "\n"), k+"=") {
			t.Fatalf("%s is set: %v", k, acc.env)
		}
	}
}

func TestAProgramOutsideTheHomeNeedsNothingNew(t *testing.T) {
	h := newFakeHome(t)
	for _, p := range []string{"/usr/bin/sh", "/bin/sh", "/usr/bin/no-such-program"} {
		acc, err := programBinds(p, h.work, h.rules())
		if err != nil || len(acc.binds) != 0 || len(acc.env) != 0 || acc.pathDir != "" {
			t.Fatalf("%s: %+v %v", p, acc, err)
		}
	}
}

func TestAPlainProgramUnderTheHomeGetsOnlyItsOwnFolder(t *testing.T) {
	h := newFakeHome(t)
	tool := filepath.Join(h.home, "tools", "rg", "rg")
	writeExe(t, tool)
	acc, err := programBinds(tool, h.work, h.rules())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(acc.binds, []string{filepath.Dir(tool)}) || len(acc.env) != 0 {
		t.Fatalf("%+v", acc)
	}
}

func TestNoModuleCacheYetBindsOnlyGo(t *testing.T) {
	h := newFakeHome(t)
	r := h.rules()
	r.modCache = filepath.Join(h.home, "nope", "pkg", "mod")
	acc, err := programBinds(h.gobin, h.work, r)
	if err != nil || !reflect.DeepEqual(acc.binds, []string{h.goroot}) || strings.Contains(strings.Join(acc.env, " "), "GOMODCACHE") {
		t.Fatalf("%+v %v", acc, err)
	}
}

func refused(t *testing.T, prog string, h fakeHome, r accessRules, why string) {
	t.Helper()
	acc, err := programBinds(prog, h.work, r)
	if err == nil {
		t.Fatalf("%s was not refused: %+v", prog, acc)
	}
	if !strings.Contains(err.Error(), why) {
		t.Fatalf("%s: %v, want it to say %q", prog, err, why)
	}
}

func TestTheHomeItselfIsNeverBound(t *testing.T) {
	h := newFakeHome(t)
	tool := filepath.Join(h.home, "tool")
	writeExe(t, tool)
	refused(t, tool, h, h.rules(), "holds the home folder")
}

func TestAFolderHoldingDotSSHIsNeverBound(t *testing.T) {
	h := newFakeHome(t)
	// the folder above the home holds ~/.ssh
	if err := h.rules().refuse(filepath.Dir(h.home), h.work); err == nil || !strings.Contains(err.Error(), "holds the home folder") {
		t.Fatalf("the folder above the home: %v", err)
	}
	// ~/.local/share holds the keyrings
	tool := filepath.Join(h.home, ".local", "share", "tool")
	writeExe(t, tool)
	refused(t, tool, h, h.rules(), "keyrings")
	// and a folder inside a secret one
	tool = filepath.Join(h.home, ".ssh", "bin", "tool")
	writeExe(t, tool)
	refused(t, tool, h, h.rules(), ".ssh")
}

func TestASymlinkIntoASecretFolderIsRefused(t *testing.T) {
	h := newFakeHome(t)
	real := filepath.Join(h.home, ".config", "tool")
	writeExe(t, real)
	link := filepath.Join(h.home, "bin", "tool")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	refused(t, link, h, h.rules(), ".config")
	// a link from the system folders into the home is followed the same way
	r := h.rules()
	r.modCache = filepath.Join(h.home, ".config", "gomod")
	if err := os.MkdirAll(r.modCache, 0o755); err != nil {
		t.Fatal(err)
	}
	refused(t, h.gobin, h, r, ".config")
}

func TestAWritableProgramOrFolderIsRefused(t *testing.T) {
	h := newFakeHome(t)
	if err := os.Chmod(h.gobin, 0o775); err != nil {
		t.Fatal(err)
	}
	refused(t, h.gobin, h, h.rules(), "written by others")
	if err := os.Chmod(h.gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(h.gobin), 0o757); err != nil {
		t.Fatal(err)
	}
	refused(t, h.gobin, h, h.rules(), "written by others")
}

func TestAProgramOfAnotherOwnerIsRefused(t *testing.T) {
	h := newFakeHome(t)
	r := h.rules()
	r.uid = os.Getuid() + 4321 // the files are ours, so to this rule they belong to someone else
	if os.Getuid() == 0 {
		t.Skip("root owns the files, and root is allowed")
	}
	refused(t, h.gobin, h, r, "owned by neither")
}

func TestTheDatabaseProjectAndScratchFoldersAreNeverBound(t *testing.T) {
	h := newFakeHome(t)
	db := filepath.Join(h.home, "data", "monoagent")
	tool := filepath.Join(h.home, "data", "tool")
	writeExe(t, tool)
	r := h.rules()
	r.protect = []string{db}
	refused(t, tool, h, r, db)
	tool = filepath.Join(h.work, "tool") // the working area
	writeExe(t, tool)
	refused(t, tool, h, h.rules(), h.work)
}

func TestAnUnknownHomeRefusesEveryProgramUnderAHome(t *testing.T) {
	h := newFakeHome(t)
	r := h.rules()
	r.home = ""
	refused(t, h.gobin, h, r, "home folder is not known")
}

func TestTheRootAndTopLevelFoldersAreNeverBound(t *testing.T) {
	r := accessRules{home: "/home/u", uid: 1000}
	for _, b := range []string{"/", "/home", "/root", "/usr", "/opt"} {
		if r.refuse(b, "/w") == nil {
			t.Errorf("%s may be bound", b)
		}
	}
	if err := r.refuse("/home/u/.local/share/mise/installs/go/1.27.4", "/w"); err != nil {
		t.Fatal(err)
	}
}

func TestUserGoModCacheFollowsGoEnv(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if got := UserGoModCache(get, home); got != filepath.Join(home, "go", "pkg", "mod") {
		t.Fatalf("default %q", got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".config", "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "go", "env"), []byte("GOPATH=/opt/gp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UserGoModCache(get, home); got != "/opt/gp/pkg/mod" {
		t.Fatalf("go env file %q", got)
	}
	env["GOPATH"] = "/srv/a:/srv/b"
	if got := UserGoModCache(get, home); got != "/srv/a/pkg/mod" {
		t.Fatalf("GOPATH %q", got)
	}
	env["GOMODCACHE"] = "/cache/mod"
	if got := UserGoModCache(get, home); got != "/cache/mod" {
		t.Fatalf("GOMODCACHE %q", got)
	}
	env = map[string]string{"GOMODCACHE": "relative"}
	if got := UserGoModCache(get, ""); got != "" {
		t.Fatalf("relative %q", got)
	}
}
