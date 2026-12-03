//go:build !windows

package sdconfine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/monoes/mono-agent/internal/missionpursuit/verifier"
)

// What a unit may see of the computer beyond the root (read-only through ProtectSystem=strict) and its working area: the
// toolchain folder of the ONE program the criterion names, and for go the module cache, both read-only. The home folders are an
// empty tmpfs in a unit (ProtectHome=tmpfs, and a tmpfs of its own over a home outside /home: Spec.Homes), so a program installed under one (go from mise) cannot run without a bind; a program
// anywhere else is already visible and needs nothing new.
//
// An allowlist decides what under the home may be bound, by the program's real path (its links followed):
//   - a mise install, <home>/.local/share/mise/installs/<tool>/<version>/...: the version folder.
//   - a Go root (a folder holding bin/go and pkg/tool) at <home>/sdk/go<version> or in the default module cache's toolchains,
//     <home>/go/pkg/mod/golang.org/toolchain@<version>: the Go root, for any program in its bin folder.
//   - <home>/go/bin/<program> or <home>/.cargo/bin/<program>: that one file only (~/.cargo holds credentials).
//   - one of rustup's proxies (cargo, rustc and the others of rustupProxies), a link to <home>/.cargo/bin/rustup: rustup, bound
//     at its own path and at the path of every proxy in ~/.cargo/bin (rustup acts by the name it is started as, and cargo
//     starts rustc and rustdoc by name), and of ~/.rustup only its toolchains, settings.toml and update-hashes. Cargo is told to
//     stay offline (CARGO_NET_OFFLINE) and rustup where its folder is (RUSTUP_HOME).
//
// Any other link under a home from outside the folder shown to a file of another name is refused (a multi-call program),
// since the unit starts the real file; a link inside it is started as itself. Everything else under a home is refused, ~/.local/bin, the rest of ~/.local/share, ~/tools and links into a repository
// included, as is a mise shim (it would run mise, not the tool). Behind the allowlist the old denylist still holds: never the
// home itself or anything that holds it, the root or a top-level folder, any folder that is, holds or lies inside a secret
// folder of the home (homeSecrets), the app's database folder (Config.Protect), the project folder or the working area; nor a
// program file, or a folder from it up to the home, that is writable by the group or others or owned by someone other than
// this user or root.
//
// For go, the module cache is bound too (the same owner checks, up to the home), and go is told to stay offline
// (GOPROXY=off, GOTOOLCHAIN=local) and to keep its build cache and temporary files in the working area's scratch folder. A
// public module cache is readable by the project's test code by design (owner decision 2026-11-30). Where it may hold private
// modules (Config.GoModCacheWithheld) it is not bound: go runs offline without it and the criterion's result says why.

// homeSecrets are the folders and files of the home a unit never sees (verifier.HomeSecrets, which C4 probes).
var homeSecrets = verifier.HomeSecrets

// allowRule is the rule a program under the home outside the allowlist breaks; every such refusal names it.
const allowRule = "the program %s lies under the home folder outside the toolchain folders a unit may see (a mise install's version " +
	"folder, a Go root in ~/sdk or the module cache's toolchains, one program of ~/go/bin or ~/.cargo/bin)"

// accessRules are what the bind-list builder needs to know about this computer.
type accessRules struct {
	home     string   // the user's home folder ("" refuses every program under a home)
	uid      int      // this user: the owner, with root, a program and its folders may have
	protect  []string // more folders never bound: the app's database folder, the project folder, the working area
	modCache string   // the module cache go would use for this user ("" none)
	// modCacheWithheld is why the module cache is not bound ("" it is): it may hold private modules.
	modCacheWithheld string
}

// programAccess is what one criterion's unit gets for its program.
type programAccess struct {
	binds []string // read-only binds (BindReadOnlyPaths), real paths
	ids   []pathID // what each bind was when it was checked, in the order of binds
	env   []string // K=V entries set in (or replacing those of) the criterion's environment
	// pathDir is the program's own folder where it was bound: added LAST to the criterion's PATH, so a program that starts
	// itself again (go test runs go) finds it and nothing of that folder shadows a system program.
	pathDir string
	// exec is the program's real path where it was bound ("" not bound): the unit starts that, since a link the program was
	// found as (e.g. ~/.local/bin/go into a mise install) is not visible in the unit.
	exec string
	// at are files bound read-only at another path, source then target: rustup at the path of each of its proxies.
	at   [][2]string
	note string // what was withheld from the program on purpose, for the criterion's result ("" nothing)
}

// pathID is a bound path's device and inode when it was checked.
type pathID struct{ dev, ino uint64 }

// programBinds builds the bind list and environment for prog (an absolute path) run in the working area work. It is pure but
// for reading the file system.
func programBinds(prog, work string, r accessRules) (programAccess, error) {
	var acc programAccess
	if r.home != "" {
		// The program's path is compared resolved, so the home is too: a home that is a link (/home/u to /var/home/u) would
		// otherwise not hold the programs installed in it, nor its secret folders.
		if rh, err := filepath.EvalSymlinks(r.home); err == nil {
			r.home = rh
		}
	}
	real, err := filepath.EvalSymlinks(prog)
	if err != nil {
		if hidden(prog, r.home) {
			return acc, fmt.Errorf("the program %s cannot be resolved: %v", prog, err)
		}
		real = prog // not there: nothing is bound, and it fails to start as it would anyway
	}
	if err := r.notShim(prog, real); err != nil {
		return acc, err
	}
	// With no home known, where a home lies cannot be told (it need not be under /home or /root), so only a program in the
	// system's own folders runs.
	if r.home == "" && !systemProgram(real) {
		return acc, fmt.Errorf("the program %s is outside the system's folders, and the home folder is not known", real)
	}
	isGo := filepath.Base(real) == "go"
	bound, viaLink := false, false
	if hidden(real, r.home) {
		b, err := r.allowed(real)
		if err != nil {
			return acc, err
		}
		// A link inside the folder that is shown (python to python3.12, npm to npm-cli.js in a mise install) is started as
		// itself. A link from outside it is not shown in the unit, which then starts the real file: only where the names
		// match, since some programs act by the name they are started as (rustup's cargo would run as rustup).
		proxy := false
		if within(prog, b) && prog != real {
			viaLink = true
		} else if filepath.Base(real) != filepath.Base(prog) {
			if proxy = r.rustupProxy(prog, real); !proxy {
				return acc, fmt.Errorf("some programs act by the name they are started as, so a link to a file of another name "+
					"outside the folder the unit is shown is not run (rustup's proxies are, from ~/.cargo/bin): put the folder that "+
					"holds the program itself on the app's PATH; %s is a link to %s", prog, real)
			}
		}
		if err := acc.bind(b, func() error {
			if err := ownedFile(real, r.uid); err != nil {
				return err
			}
			if err := r.refuse(b, work); err != nil {
				return err
			}
			if viaLink {
				// the link's own folder: whoever may write it may point the link at another file of the install
				if err := ownedDirs(r.home, filepath.Dir(prog), r.uid); err != nil {
					return err
				}
			}
			return ownedDirs(r.home, filepath.Dir(real), r.uid)
		}); err != nil {
			return programAccess{}, err
		}
		bound = true
		if proxy {
			if err := acc.rustup(real, work, r); err != nil {
				return programAccess{}, err
			}
			acc.exec = filepath.Join(filepath.Dir(real), filepath.Base(prog))
		}
	}
	if isGo {
		tmp := filepath.Join(work, "scratch", "tmp")
		acc.env = append(acc.env, "GOPROXY=off", "GOTOOLCHAIN=local", "GOCACHE="+filepath.Join(tmp, "go-build"), "GOTMPDIR="+tmp)
		if r.modCacheWithheld != "" {
			acc.env = append(acc.env, "GOMODCACHE="+filepath.Join(tmp, "gomod"))
			acc.note = "the module cache is not shown to go because " + r.modCacheWithheld + " (it may hold private modules); go runs " +
				"offline without it, so a module that is not vendored is missing"
		} else if mc, ok, err := r.goModCache(); err != nil {
			return programAccess{}, err
		} else if ok {
			if hidden(mc, r.home) {
				if err := acc.bind(mc, func() error {
					if err := r.refuse(mc, work); err != nil {
						return err
					}
					return ownedDirs(r.home, mc, r.uid)
				}); err != nil {
					return programAccess{}, err
				}
			}
			acc.env = append(acc.env, "GOMODCACHE="+mc)
		}
	}
	switch {
	case bound && viaLink:
		acc.pathDir, acc.exec = filepath.Dir(prog), prog
	case bound && acc.exec != "": // a rustup proxy, started by its own name
		acc.pathDir = filepath.Dir(real)
	case bound:
		acc.pathDir, acc.exec = filepath.Dir(real), real
	case !systemProgram(real):
		// A program outside the home and the system's folders (a PATH folder such as /usr/local/go/bin is a system one; /srv
		// or /var/tmp is not) is visible as it is, but it is run only on the same owner checks as one that is bound.
		if _, err := os.Lstat(real); err == nil {
			if err := ownedFile(real, r.uid); err != nil {
				return programAccess{}, err
			}
			if err := ownedDirs("/", filepath.Dir(real), r.uid); err != nil {
				return programAccess{}, err
			}
		}
	}
	return acc, nil
}

// rustupProxies are the names rustup acts as: its links in ~/.cargo/bin.
var rustupProxies = []string{"cargo", "cargo-clippy", "cargo-fmt", "cargo-miri", "clippy-driver", "rls", "rust-analyzer", "rust-gdb",
	"rust-gdbgui", "rust-lldb", "rustc", "rustdoc", "rustfmt"}

// rustupProxy says whether prog is one of rustup's proxies: a link of a proxy's name to <home>/.cargo/bin/rustup (real).
func (r accessRules) rustupProxy(prog, real string) bool {
	return real == filepath.Join(r.home, ".cargo", "bin", "rustup") && slices.Contains(rustupProxies, filepath.Base(prog))
}

// rustup adds what a rustup proxy needs besides rustup itself: rustup at the path of every proxy in its own folder, so the
// unit starts it by the proxy's name and cargo finds rustc and rustdoc on PATH, and of ~/.rustup (resolved) the toolchains,
// the settings and the update hashes (rustup creates that folder when it is missing, which a read-only unit cannot), each
// that exists, on the same checks as the program's own folder.
func (a *programAccess) rustup(real, work string, r accessRules) error {
	rh, err := filepath.EvalSymlinks(filepath.Join(r.home, ".rustup"))
	if err != nil {
		return fmt.Errorf("rustup's folder %s cannot be resolved: %v", filepath.Join(r.home, ".rustup"), err)
	}
	for _, n := range []string{"toolchains", "settings.toml", "update-hashes"} {
		p := filepath.Join(rh, n)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := a.bind(p, func() error {
			if err := r.refuse(p, work); err != nil {
				return err
			}
			dir := p
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
				if err := owned(p, st, r.uid); err != nil {
					return err
				}
				dir = filepath.Dir(p)
			}
			return ownedDirs(r.home, dir, r.uid)
		}); err != nil {
			return err
		}
	}
	for _, n := range rustupProxies {
		a.at = append(a.at, [2]string{real, filepath.Join(filepath.Dir(real), n)})
	}
	a.env = append(a.env, "RUSTUP_HOME="+rh, "CARGO_NET_OFFLINE=true")
	return nil
}

// bind records what b is, runs the checks, and adds it: the identity is taken BEFORE the checks, so recheck finds a path
// swapped while they ran as well as after.
func (a *programAccess) bind(b string, checks func() error) error {
	id, err := identify(b)
	if err != nil {
		return err
	}
	if err := checks(); err != nil {
		return err
	}
	a.binds, a.ids = append(a.binds, b), append(a.ids, id)
	return nil
}

// identify is b's identity, refusing a link (binds are real paths, so a link there now is a swap).
func identify(b string) (pathID, error) {
	st, err := os.Lstat(b)
	if err != nil {
		return pathID{}, fmt.Errorf("%s cannot be read: %v", b, err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if st.Mode()&os.ModeSymlink != 0 || !ok {
		return pathID{}, fmt.Errorf("%s changed after it was checked (it is a link now), so it is not bound", b)
	}
	return pathID{uint64(sys.Dev), uint64(sys.Ino)}, nil
}

// recheck refuses a bind that is no longer the path that was checked: renamed away, replaced by a link or another file, or
// reached through a link now. Place calls it last, right before handing the paths to the manager.
func (a programAccess) recheck() error {
	for i, b := range a.binds {
		id, err := identify(b)
		if err != nil {
			return err
		}
		if rb, err := filepath.EvalSymlinks(b); err != nil || rb != b || id != a.ids[i] {
			return fmt.Errorf("%s changed after it was checked, so it is not bound", b)
		}
	}
	return nil
}

// notShim refuses a mise shim: a link to the mise program, or a file in mise's shims folder. In a unit it would start mise,
// which reads its settings from the home, not the tool.
func (r accessRules) notShim(prog, real string) error {
	shims := ""
	if r.home != "" {
		shims = filepath.Join(r.home, ".local", "share", "mise", "shims")
	}
	if (filepath.Base(real) == "mise" && filepath.Base(prog) != "mise") || (shims != "" && within(real, shims)) {
		return fmt.Errorf("the program %s is a mise shim (it resolves to %s), which is not run: put the tool's version bin folder "+
			"(~/.local/share/mise/installs/<tool>/<version>/bin) on the app's PATH instead of the shims folder", prog, real)
	}
	return nil
}

// allowed is what to bind for real (a real path under a home folder) by the allowlist, or the refusal naming the rule.
func (r accessRules) allowed(real string) (string, error) {
	if r.home == "" {
		return "", fmt.Errorf("the program %s is in a home folder, and the home folder is not known", real)
	}
	h := r.home
	if installs := filepath.Join(h, ".local", "share", "mise", "installs"); within(real, installs) {
		if parts := strings.Split(strings.TrimPrefix(real, installs+"/"), "/"); len(parts) >= 3 {
			return filepath.Join(installs, parts[0], parts[1]), nil
		}
	}
	if bin := filepath.Dir(real); filepath.Base(bin) == "bin" {
		root := filepath.Dir(bin)
		sdk := filepath.Dir(root) == filepath.Join(h, "sdk") && strings.HasPrefix(filepath.Base(root), "go")
		tc := filepath.Dir(root) == filepath.Join(h, "go", "pkg", "mod", "golang.org") && strings.HasPrefix(filepath.Base(root), "toolchain@")
		if (sdk || tc) && isGoRoot(root) {
			return root, nil
		}
	}
	if d := filepath.Dir(real); d == filepath.Join(h, "go", "bin") || d == filepath.Join(h, ".cargo", "bin") {
		return real, nil
	}
	return "", fmt.Errorf(allowRule, real)
}

// goModCache is the module cache, real, or ok false where there is none (programBinds checks it as it binds it).
func (r accessRules) goModCache() (string, bool, error) {
	if r.modCache == "" {
		return "", false, nil
	}
	mc, err := filepath.EvalSymlinks(r.modCache)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil // no cache yet: go starts from an empty one in the scratch home, and stays offline
	}
	if err != nil {
		return "", false, fmt.Errorf("the module cache %s cannot be resolved: %v", r.modCache, err)
	}
	if err := SafePath(mc); err != nil {
		return "", false, err
	}
	return mc, true, nil
}

// hidden says whether p lies where a unit sees nothing without a bind: a home folder (ProtectHome=tmpfs).
func hidden(p, home string) bool {
	for _, h := range []string{home, "/home", "/root"} {
		if h == "" {
			continue
		}
		forms := []string{h}
		if rh, err := filepath.EvalSymlinks(h); err == nil && rh != h {
			forms = append(forms, rh) // /home may be a link (/home to /var/home)
		}
		for _, f := range forms {
			if within(p, f) {
				return true
			}
		}
	}
	return false
}

// systemFolders hold the programs the system installs; they are visible in every unit, so they need no bind.
var systemFolders = []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/opt", "/nix/store"}

// systemProgram says whether p lies in one of the systemFolders.
func systemProgram(p string) bool {
	for _, d := range systemFolders {
		if within(p, d) {
			return true
		}
	}
	return false
}

// within says whether p is dir or lies inside it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// refuse says why folder b may not be bound, or nil.
func (r accessRules) refuse(b, work string) error {
	if err := SafePath(b); err != nil {
		return err
	}
	if filepath.Dir(b) == "/" {
		return fmt.Errorf("the folder %s is a top-level folder, which is never bound whole", b)
	}
	if r.home == "" {
		return fmt.Errorf("the folder %s is in a home folder, and the home folder is not known", b)
	}
	if within(r.home, b) {
		return fmt.Errorf("the folder %s is or holds the home folder, which is never bound", b)
	}
	var never []string
	for _, s := range homeSecrets {
		never = append(never, filepath.Join(r.home, s))
	}
	never = append(append(never, r.protect...), work)
	for _, f := range never {
		if f == "" {
			continue
		}
		forms := []string{filepath.Clean(f)}
		if rf, err := filepath.EvalSymlinks(f); err == nil && rf != forms[0] {
			forms = append(forms, rf)
		}
		for _, g := range forms {
			if within(b, g) || within(g, b) {
				return fmt.Errorf("the folder %s is, holds or lies inside %s, which is never bound", b, g)
			}
		}
	}
	return nil
}

// ownedFile refuses a program that is not an executable regular file of this user or root that no one else can write.
func ownedFile(p string, uid int) error {
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("the program %s is not an executable file", p)
	}
	return owned(p, st, uid)
}

// ownedDirs checks every folder from dir up to top (dir lies inside top, both real paths; past "/" where it does not).
func ownedDirs(top, dir string, uid int) error {
	for d := dir; ; d = filepath.Dir(d) {
		st, err := os.Lstat(d)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("the folder %s cannot be read", d)
		}
		if err := owned(d, st, uid); err != nil {
			return err
		}
		if d == top || d == "/" {
			return nil
		}
	}
}

func owned(p string, st os.FileInfo, uid int) error {
	sticky := st.IsDir() && st.Mode()&os.ModeSticky != 0 // /tmp: no one may rename away or replace an entry of another's
	if st.Mode().Perm()&0o022 != 0 && !sticky {
		return fmt.Errorf("%s can be written by others than its owner, so it is not run", p)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || (int(sys.Uid) != uid && sys.Uid != 0) {
		return fmt.Errorf("%s is owned by neither this user nor root, so it is not run", p)
	}
	return nil
}

// isGoRoot says whether dir is a Go installation: bin/go and the toolchain's pkg/tool.
func isGoRoot(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, "pkg", "tool"))
	g, gerr := os.Lstat(filepath.Join(dir, "bin", "go"))
	return err == nil && st.IsDir() && gerr == nil && g.Mode().IsRegular()
}
