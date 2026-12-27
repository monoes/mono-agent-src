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
	if realBase, err := filepath.EvalSymlinks(base); err == nil {
		base = realBase
	}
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

// The allowlist: only a toolchain root under the home is ever shown; everything else under a home is refused, naming the rule.
const allowRuleText = "outside the toolchain folders a unit may see"

func TestAPlainProgramUnderTheHomeIsRefusedByTheAllowlist(t *testing.T) {
	h := newFakeHome(t)
	repo := filepath.Join(h.home, "src", "repo")
	writeExe(t, filepath.Join(repo, "tool"))
	link := filepath.Join(h.home, ".local", "bin", "tool")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "tool"), link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(h.home, "tools", "rg", "rg"),                         // ~/tools
		filepath.Join(h.home, ".local", "bin", "monoagentcli"),             // ~/.local/bin
		filepath.Join(h.home, ".local", "share", "monoagent", "monoagent"), // ~/.local/share, not mise installs
		filepath.Join(h.home, ".local", "share", "mise", "bin", "x"),       // mise, not an install
	} {
		writeExe(t, p)
		refused(t, p, h, h.rules(), allowRuleText)
	}
	refused(t, link, h, h.rules(), allowRuleText) // a link into a repo
}

func TestAMiseInstallGetsItsVersionFolder(t *testing.T) {
	h := newFakeHome(t)
	ver := filepath.Join(h.home, ".local", "share", "mise", "installs", "ripgrep", "14.1.0")
	tool := filepath.Join(ver, "ripgrep-14.1.0-x86_64", "rg")
	writeExe(t, tool)
	acc, err := programBinds(tool, h.work, h.rules())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(acc.binds, []string{ver}) || len(acc.env) != 0 || acc.pathDir != filepath.Dir(tool) {
		t.Fatalf("%+v", acc)
	}
}

func TestAGoRootInSdkOrTheToolchainCacheGetsTheGoRoot(t *testing.T) {
	h := newFakeHome(t)
	for _, root := range []string{
		filepath.Join(h.home, "sdk", "go1.27.4"),
		filepath.Join(h.home, "go", "pkg", "mod", "golang.org", "toolchain@v0.0.1-go1.27.4.linux-amd64"),
	} {
		writeExe(t, filepath.Join(root, "bin", "go"))
		writeExe(t, filepath.Join(root, "bin", "gofmt"))
		if err := os.MkdirAll(filepath.Join(root, "pkg", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, prog := range []string{"go", "gofmt"} {
			acc, err := programBinds(filepath.Join(root, "bin", prog), h.work, h.rules())
			if err != nil {
				t.Fatal(err)
			}
			if acc.binds[0] != root {
				t.Fatalf("%s: binds %v", prog, acc.binds)
			}
		}
	}
	// a folder with bin/go but no pkg/tool, or one outside the allowed places, is not a Go root
	for _, root := range []string{filepath.Join(h.home, "sdk", "notgo"), filepath.Join(h.home, "sdk", "go1.0", "nested")} {
		writeExe(t, filepath.Join(root, "bin", "go"))
		if err := os.MkdirAll(filepath.Join(root, "pkg", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
		refused(t, filepath.Join(root, "bin", "go"), h, h.rules(), allowRuleText)
	}
	writeExe(t, filepath.Join(h.home, "sdk", "go1.9", "bin", "go"))
	refused(t, filepath.Join(h.home, "sdk", "go1.9", "bin", "go"), h, h.rules(), allowRuleText)
}

func TestGoBinAndCargoBinBindOnlyTheOneProgram(t *testing.T) {
	h := newFakeHome(t)
	for _, tool := range []string{filepath.Join(h.home, "go", "bin", "gotestsum"), filepath.Join(h.home, ".cargo", "bin", "cargo-nextest")} {
		writeExe(t, tool)
		acc, err := programBinds(tool, h.work, h.rules())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(acc.binds, []string{tool}) || acc.pathDir != filepath.Dir(tool) {
			t.Fatalf("%s: %+v", tool, acc)
		}
	}
	// a program one folder deeper is not one of ~/go/bin or ~/.cargo/bin
	deep := filepath.Join(h.home, ".cargo", "bin", "sub", "x")
	writeExe(t, deep)
	refused(t, deep, h, h.rules(), allowRuleText)
}

func TestAMiseShimIsRefusedWithAHint(t *testing.T) {
	h := newFakeHome(t)
	mise := filepath.Join(h.home, ".local", "bin", "mise")
	writeExe(t, mise)
	shim := filepath.Join(h.home, ".local", "share", "mise", "shims", "go")
	if err := os.MkdirAll(filepath.Dir(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mise, shim); err != nil {
		t.Fatal(err)
	}
	refused(t, shim, h, h.rules(), "mise shim")
	refused(t, shim, h, h.rules(), "version bin folder")
	// a shim to a mise outside the home is refused too: mise would run in the unit, not the tool
	sys := filepath.Join(filepath.Dir(h.home), "usr", "bin", "mise")
	writeExe(t, sys)
	shim2 := filepath.Join(h.home, ".local", "share", "mise", "shims", "rg")
	if err := os.Symlink(sys, shim2); err != nil {
		t.Fatal(err)
	}
	r := h.rules()
	refused(t, shim2, h, r, "mise shim")
	// a file shim in the shims folder says the same
	fileShim := filepath.Join(h.home, ".local", "share", "mise", "shims", "node")
	writeExe(t, fileShim)
	refused(t, fileShim, h, r, "mise shim")
}

func TestTheNewSecretFoldersAreDenied(t *testing.T) {
	h := newFakeHome(t)
	for _, s := range []string{".claude", ".codex", ".kube", ".password-store", ".mozilla", ".npmrc", ".pypirc", ".terraform.d"} {
		b := filepath.Join(h.home, s, "x")
		if err := h.rules().refuse(b, h.work); err == nil || !strings.Contains(err.Error(), s) {
			t.Errorf("%s: %v", s, err)
		}
	}
}

func TestABoundPathSwappedAfterTheCheckIsRefused(t *testing.T) {
	h := newFakeHome(t)
	acc, err := programBinds(h.gobin, h.work, h.rules())
	if err != nil {
		t.Fatal(err)
	}
	if err := acc.recheck(); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	// the version folder renamed away and a link put in its place
	if err := os.Rename(h.goroot, h.goroot+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(h.goroot+".old", h.goroot); err != nil {
		t.Fatal(err)
	}
	if err := acc.recheck(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a link in place of the version folder: %v", err)
	}
	// another folder of the same name
	if err := os.Remove(h.goroot); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.goroot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := acc.recheck(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("another folder: %v", err)
	}
}

func TestEveryFolderFromTheModuleCacheUpToTheHomeIsChecked(t *testing.T) {
	h := newFakeHome(t)
	if err := os.Chmod(filepath.Join(h.home, "go"), 0o777); err != nil {
		t.Fatal(err)
	}
	refused(t, h.gobin, h, h.rules(), "written by others")
}

func TestTheModuleCacheIsWithheldWhenItMayHoldPrivateModules(t *testing.T) {
	h := newFakeHome(t)
	r := h.rules()
	r.modCacheWithheld = "GOPRIVATE is set in the app's environment"
	acc, err := programBinds(h.gobin, h.work, r)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(acc.binds, []string{h.goroot}) {
		t.Fatalf("binds %v", acc.binds)
	}
	tmp := filepath.Join(h.work, "scratch", "tmp")
	if got := strings.Join(acc.env, " "); strings.Contains(got, h.modCache) || !strings.Contains(got, "GOMODCACHE="+filepath.Join(tmp, "gomod")) || !strings.Contains(got, "GOPROXY=off") {
		t.Fatalf("env %v", acc.env)
	}
	if !strings.Contains(acc.note, "GOPRIVATE") || !strings.Contains(acc.note, "vendored") {
		t.Fatalf("note %q", acc.note)
	}
}

func TestPrivateModulesIsFoundInTheEnvironmentGoFlagsAndTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if got := PrivateModules(get, home); got != "" {
		t.Fatalf("none set: %q", got)
	}
	for _, k := range []string{"GOPRIVATE", "GONOSUMDB", "GONOPROXY"} {
		env = map[string]string{k: "example.com/*"}
		if got := PrivateModules(get, home); !strings.Contains(got, k) || !strings.Contains(got, "environment") {
			t.Fatalf("%s: %q", k, got)
		}
	}
	env = map[string]string{"GOFLAGS": "-mod=mod -modcacherw GONOSUMDB=x"}
	if got := PrivateModules(get, home); !strings.Contains(got, "GOFLAGS") {
		t.Fatalf("GOFLAGS: %q", got)
	}
	env = map[string]string{}
	if err := os.MkdirAll(filepath.Join(home, ".config", "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "go", "env"), []byte("GOPRIVATE=git.corp/*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := PrivateModules(get, home); !strings.Contains(got, "GOPRIVATE") || !strings.Contains(got, "settings file") {
		t.Fatalf("settings file: %q", got)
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
	refused(t, tool, h, h.rules(), allowRuleText)
	if err := h.rules().refuse(h.home, h.work); err == nil || !strings.Contains(err.Error(), "holds the home folder") {
		t.Fatalf("the home: %v", err)
	}
}

func TestAFolderHoldingDotSSHIsNeverBound(t *testing.T) {
	h := newFakeHome(t)
	// the folder above the home holds ~/.ssh
	if err := h.rules().refuse(filepath.Dir(h.home), h.work); err == nil || !strings.Contains(err.Error(), "holds the home folder") {
		t.Fatalf("the folder above the home: %v", err)
	}
	// ~/.local/share holds the keyrings (the second layer, behind the allowlist)
	if err := h.rules().refuse(filepath.Join(h.home, ".local", "share"), h.work); err == nil || !strings.Contains(err.Error(), "keyrings") {
		t.Fatalf("~/.local/share: %v", err)
	}
	// and a folder inside a secret one
	if err := h.rules().refuse(filepath.Join(h.home, ".ssh", "bin"), h.work); err == nil || !strings.Contains(err.Error(), ".ssh") {
		t.Fatalf("~/.ssh/bin: %v", err)
	}
	tool := filepath.Join(h.home, ".ssh", "bin", "tool")
	writeExe(t, tool)
	refused(t, tool, h, h.rules(), allowRuleText)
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
	refused(t, link, h, h.rules(), allowRuleText)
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
	db := filepath.Join(h.home, ".local", "share", "mise")
	r := h.rules()
	r.protect = []string{db}
	refused(t, h.gobin, h, r, db)
	work := filepath.Join(h.goroot, "work") // the working area inside the folder to bind
	if err := h.rules().refuse(h.goroot, work); err == nil || !strings.Contains(err.Error(), work) {
		t.Fatalf("the working area: %v", err)
	}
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

// With no home known, a program in the system's folders still runs (it needs no bind); one anywhere else is refused, since
// a home need not lie under /home or /root.
func TestAnUnknownHomeStillRunsASystemProgram(t *testing.T) {
	sh, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Skip("no /bin/sh")
	}
	acc, err := programBinds(sh, "/w", accessRules{uid: os.Getuid()})
	if err != nil || len(acc.binds) != 0 {
		t.Fatalf("%s: %+v, %v", sh, acc, err)
	}
	other := filepath.Join(t.TempDir(), "tool")
	writeExe(t, other)
	if _, err := programBinds(other, "/w", accessRules{uid: os.Getuid()}); err == nil || !strings.Contains(err.Error(), "home folder is not known") {
		t.Fatalf("%s outside the system's folders: %v", other, err)
	}
}

// A multi-call program acts by the name it is started as: started by its real path, a link of another name to it would run
// as the program itself, so such a link under the home is refused (rustup's proxies aside: see the next test), and so is a
// link of a name that is not one of rustup's proxies to rustup.
func TestALinkToAProgramOfAnotherNameUnderTheHomeIsRefused(t *testing.T) {
	h := newFakeHome(t)
	multi := filepath.Join(h.home, "go", "bin", "multi")
	writeExe(t, multi)
	tool := filepath.Join(h.home, "go", "bin", "tool")
	if err := os.Symlink("multi", tool); err != nil {
		t.Fatal(err)
	}
	refused(t, tool, h, h.rules(), "act by the name they are started as")
	rustup := filepath.Join(h.home, ".cargo", "bin", "rustup")
	writeExe(t, rustup)
	other := filepath.Join(h.home, ".cargo", "bin", "cargo-nextest")
	if err := os.Symlink("rustup", other); err != nil {
		t.Fatal(err)
	}
	refused(t, other, h, h.rules(), "act by the name they are started as")
	// a link of the same name (~/.local/bin/go into a mise install) still runs
	link := filepath.Join(h.home, ".local", "bin", "go")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(h.gobin, link); err != nil {
		t.Fatal(err)
	}
	if acc, err := programBinds(link, h.work, h.rules()); err != nil || acc.exec != h.gobin {
		t.Fatalf("a same-name link: %+v, %v", acc, err)
	}
}

// rustupHome lays out rustup in the fake home: ~/.cargo/bin/rustup, cargo and rustc linked to it, and ~/.rustup with a
// toolchain, its settings and its update hashes (and a downloads folder that is not shown).
func rustupHome(t *testing.T, h fakeHome) (rustup, cargo, rh string) {
	t.Helper()
	rustup = filepath.Join(h.home, ".cargo", "bin", "rustup")
	writeExe(t, rustup)
	for _, n := range []string{"cargo", "rustc"} {
		if err := os.Symlink("rustup", filepath.Join(h.home, ".cargo", "bin", n)); err != nil {
			t.Fatal(err)
		}
	}
	rh = filepath.Join(h.home, ".rustup")
	writeExe(t, filepath.Join(rh, "toolchains", "1.98.1-x86_64-unknown-linux-gnu", "bin", "cargo"))
	for _, d := range []string{"update-hashes", "downloads"} {
		if err := os.MkdirAll(filepath.Join(rh, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rh, "settings.toml"), []byte("version = \"12\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(h.home, ".cargo"), filepath.Join(h.home, ".cargo", "bin"), rh, filepath.Join(rh, "toolchains"),
		filepath.Join(rh, "update-hashes"), filepath.Join(rh, "downloads")} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(rh, "settings.toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	return rustup, filepath.Join(h.home, ".cargo", "bin", "cargo"), rh
}

// One of rustup's proxies (cargo, a link to rustup) runs: rustup is bound at its own path and at every proxy's path of its
// folder, so the unit starts it as cargo and cargo finds rustc as rustup too; of ~/.rustup only the toolchains, the settings and
// the update hashes are shown; cargo stays offline and rustup is told where its folder is.
func TestARustupProxyRunsAsItselfWithRustupsToolchains(t *testing.T) {
	h := newFakeHome(t)
	rustup, cargo, rh := rustupHome(t, h)
	acc, err := programBinds(cargo, h.work, h.rules())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{rustup, filepath.Join(rh, "toolchains"), filepath.Join(rh, "settings.toml"), filepath.Join(rh, "update-hashes")}
	if !reflect.DeepEqual(acc.binds, want) {
		t.Fatalf("binds %v, want %v", acc.binds, want)
	}
	if acc.exec != cargo || acc.pathDir != filepath.Dir(cargo) {
		t.Fatalf("starts %s with %s on PATH, want cargo by its own name", acc.exec, acc.pathDir)
	}
	at := map[string]string{}
	for _, b := range acc.at {
		at[b[1]] = b[0]
	}
	for _, n := range []string{"cargo", "rustc", "rustdoc"} {
		if at[filepath.Join(h.home, ".cargo", "bin", n)] != rustup {
			t.Fatalf("rustup is not shown as %s: %v", n, acc.at)
		}
	}
	if !reflect.DeepEqual(acc.env, []string{"RUSTUP_HOME=" + rh, "CARGO_NET_OFFLINE=true"}) {
		t.Fatalf("env %v", acc.env)
	}
	if err := acc.recheck(); err != nil {
		t.Fatal(err)
	}
	// rustup's folder and its settings are owner checked like the program's own folder
	if err := os.Chmod(filepath.Join(rh, "settings.toml"), 0o666); err != nil {
		t.Fatal(err)
	}
	refused(t, cargo, h, h.rules(), "written by others")
	if err := os.Chmod(filepath.Join(rh, "settings.toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rh, 0o777); err != nil {
		t.Fatal(err)
	}
	refused(t, cargo, h, h.rules(), "written by others")
	if err := os.Chmod(rh, 0o755); err != nil {
		t.Fatal(err)
	}
	// with no ~/.rustup there is no toolchain to show, and it says so
	if err := os.Rename(rh, rh+"-gone"); err != nil {
		t.Fatal(err)
	}
	refused(t, cargo, h, h.rules(), "rustup's folder")
}

// A home that is a link (/home/u to /var/home/u) holds what is installed in it: its programs are bound by the allowlist and
// checked up to the resolved home, and its secret folders are never bound.
func TestAHomeThatIsALinkStillHoldsItsProgramsAndSecrets(t *testing.T) {
	h := newFakeHome(t)
	link := filepath.Join(filepath.Dir(h.home), "linked-home")
	if err := os.Symlink(h.home, link); err != nil {
		t.Fatal(err)
	}
	r := h.rules()
	r.home = link
	acc, err := programBinds(filepath.Join(link, ".local", "share", "mise", "installs", "go", "1.27.4", "bin", "go"), h.work, r)
	if err != nil || len(acc.binds) == 0 || acc.binds[0] != h.goroot {
		t.Fatalf("go under a linked home: %+v, %v", acc, err)
	}
	writeExe(t, filepath.Join(h.home, "tools", "x"))
	if _, err := programBinds(filepath.Join(link, "tools", "x"), h.work, r); err == nil || !strings.Contains(err.Error(), "outside the toolchain folders") {
		t.Fatalf("a program outside the allowlist under a linked home: %v", err)
	}
}

// A link inside the folder that is shown (mise's python to python3.12, npm to npm-cli.js) is started as itself, with its
// own folder on PATH, so the program finds the rest of its install (npm finds node).
func TestALinkInsideTheShownFolderIsStartedAsItself(t *testing.T) {
	h := newFakeHome(t)
	ver := filepath.Join(h.home, ".local", "share", "mise", "installs", "node", "22.1.0")
	cli := filepath.Join(ver, "lib", "node_modules", "npm", "bin", "npm-cli.js")
	writeExe(t, cli)
	writeExe(t, filepath.Join(ver, "bin", "node"))
	npm := filepath.Join(ver, "bin", "npm")
	if err := os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", npm); err != nil {
		t.Fatal(err)
	}
	acc, err := programBinds(npm, h.work, h.rules())
	if err != nil || acc.exec != npm || acc.pathDir != filepath.Dir(npm) || !reflect.DeepEqual(acc.binds, []string{ver}) {
		t.Fatalf("npm in a mise install: %+v, %v", acc, err)
	}
}

// A program outside the home and the system's folders is visible as it is, but runs only on the owner checks a bound one
// passes: a file or folder others may write is refused.
func TestAProgramOutsideTheHomeAndTheSystemIsOwnerChecked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "srv", "tools")
	if hidden(dir, "") {
		t.Skip("the temporary folder lies in a home folder here; run with TMPDIR outside /home")
	}
	tool := filepath.Join(dir, "lint")
	writeExe(t, tool)
	r := accessRules{home: "/nonexistent-home", uid: os.Getuid()}
	if _, err := programBinds(tool, "/nonexistent-work", r); err != nil {
		t.Fatalf("an owned program outside the home: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := programBinds(tool, "/nonexistent-work", r); err == nil || !strings.Contains(err.Error(), "written by others") {
		t.Fatalf("a program in a folder others may write: %v", err)
	}
}

// The folder that holds a link inside the shown folder passes the owner checks too: whoever may write it may point the link
// at another file of the install.
func TestALinksFolderThatOthersMayWriteIsRefused(t *testing.T) {
	h := newFakeHome(t)
	ver := filepath.Join(h.home, ".local", "share", "mise", "installs", "node", "22.1.0")
	writeExe(t, filepath.Join(ver, "lib", "node_modules", "npm", "bin", "npm-cli.js"))
	writeExe(t, filepath.Join(ver, "bin", "node"))
	npm := filepath.Join(ver, "bin", "npm")
	if err := os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", npm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(npm), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := programBinds(npm, h.work, h.rules()); err == nil || !strings.Contains(err.Error(), "written by others") {
		t.Fatalf("a link in a folder others may write: %v", err)
	}
}
