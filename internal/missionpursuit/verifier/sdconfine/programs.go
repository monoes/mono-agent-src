//go:build !windows

package sdconfine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// What a unit may see of the computer beyond the root (read-only through ProtectSystem=strict) and its working area: the install
// folder of the ONE program the criterion names, and for go the module cache, both read-only. The home folders are an empty
// tmpfs in a unit (ProtectHome=tmpfs), so a program installed under one (go from mise, a tool in ~/.local/bin) cannot run
// without a bind; a program anywhere else is already visible and needs nothing new.
//
// The rule, kept narrow on purpose:
//   - the folder bound is the program's own directory, after its links are followed; for go, whose compiler and standard
//     library sit next to bin/, it is the GOROOT that holds bin/go (the version folder of a mise install).
//   - for go, the module cache is bound too, and go is told to stay offline (GOPROXY=off, GOTOOLCHAIN=local) and to keep its
//     build cache and temporary files in the working area's scratch folder.
//
// Refused (the criterion is then not run and says why): the home folder itself or anything that holds it, the root or a
// top-level folder, any folder that is, holds or lies inside a secret folder of the home (.ssh, .config, .monoagent, .gnupg,
// .aws, .docker, .netrc, .git-credentials, .local/share/keyrings), the app's database folder (Config.Protect), the project
// folder or the working area; and, for a program that needs a bind, a program file or a folder between the bound folder and it
// that is writable by the group or others or owned by someone other than this user or root.

// homeSecrets are the folders and files of the home a unit never sees, whatever program it runs.
var homeSecrets = []string{".ssh", ".config", ".monoagent", ".gnupg", ".aws", ".docker", ".netrc", ".git-credentials", ".local/share/keyrings"}

// accessRules are what the bind-list builder needs to know about this computer.
type accessRules struct {
	home     string   // the user's home folder ("" refuses every program under a home)
	uid      int      // this user: the owner, with root, a program and its folders may have
	protect  []string // more folders never bound: the app's database folder, the project folder, the working area
	modCache string   // the module cache go would use for this user ("" none)
}

// programAccess is what one criterion's unit gets for its program.
type programAccess struct {
	binds []string // read-only binds (BindReadOnlyPaths), real paths
	env   []string // K=V entries set in (or replacing those of) the criterion's environment
	// pathDir is the program's own folder where it was bound: added LAST to the criterion's PATH, so a program that starts
	// itself again (go test runs go) finds it and nothing of that folder shadows a system program.
	pathDir string
}

// programBinds builds the bind list and environment for prog (an absolute path) run in the working area work. It is pure but
// for reading the file system.
func programBinds(prog, work string, r accessRules) (programAccess, error) {
	var acc programAccess
	real, err := filepath.EvalSymlinks(prog)
	if err != nil {
		if hidden(prog, r.home) {
			return acc, fmt.Errorf("the program %s cannot be resolved: %v", prog, err)
		}
		real = prog // not there: nothing is bound, and it fails to start as it would anyway
	}
	isGo := filepath.Base(real) == "go"
	bound := false
	if hidden(real, r.home) {
		root := filepath.Dir(real)
		if isGo && filepath.Base(root) == "bin" && isGoRoot(filepath.Dir(root)) {
			root = filepath.Dir(root)
		}
		if err := ownedFile(real, r.uid); err != nil {
			return acc, err
		}
		if err := r.refuse(root, work); err != nil {
			return acc, err
		}
		if err := ownedDirs(root, filepath.Dir(real), r.uid); err != nil {
			return acc, err
		}
		acc.binds = append(acc.binds, root)
		bound = true
	}
	if isGo {
		tmp := filepath.Join(work, "scratch", "tmp")
		acc.env = append(acc.env, "GOPROXY=off", "GOTOOLCHAIN=local", "GOCACHE="+filepath.Join(tmp, "go-build"), "GOTMPDIR="+tmp)
		if mc, ok, err := r.goModCache(work); err != nil {
			return programAccess{}, err
		} else if ok {
			if hidden(mc, r.home) {
				acc.binds = append(acc.binds, mc)
			}
			acc.env = append(acc.env, "GOMODCACHE="+mc)
		}
	}
	if bound {
		acc.pathDir = filepath.Dir(real)
	}
	return acc, nil
}

// goModCache is the module cache, real and checked, or ok false where there is none.
func (r accessRules) goModCache(work string) (string, bool, error) {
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
	if !hidden(mc, r.home) {
		return mc, true, nil
	}
	if err := r.refuse(mc, work); err != nil {
		return "", false, err
	}
	if err := ownedDirs(mc, mc, r.uid); err != nil {
		return "", false, err
	}
	return mc, true, nil
}

// hidden says whether p lies where a unit sees nothing without a bind: a home folder (ProtectHome=tmpfs).
func hidden(p, home string) bool {
	for _, h := range []string{home, "/home", "/root"} {
		if h != "" && within(p, h) {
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

// ownedDirs checks every folder from top down to dir (dir lies inside top, both real paths).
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
	if st.Mode().Perm()&0o022 != 0 {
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
	return err == nil && st.IsDir()
}
