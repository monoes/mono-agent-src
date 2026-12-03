package verifier

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// canaryWorld is what the host plants before the canaries run, and takes away after: a file and a free path in the parent of the
// scratch base (C1, C2), a listening unix socket in the runtime dir and in the temp dir (C3), a marker file in the person's home
// beside whatever secret folders exist there (C4), a process whose environment holds a secret and the variable in the host's own
// environment (C5), and the host's namespace links (C6). Everything it makes carries "canary" and a random name, and nothing in
// it is a real secret.
type canaryWorld struct {
	file, outside string
	sockets       []string
	secrets       []string
	nsLinks       []string
	secretPID     int
	secretVar     string
	shmMarker     string
	shmProbe      string
	ptySlaves     []string
	errs          map[string]error
	cleanup       []func()
}

const canarySecretPrefix = "MONOAGENT_CANARY_SECRET_"

// staleAfter is how old a plant must be before the next run removes it as the leftover of a run that crashed.
const staleAfter = time.Hour

func (w *canaryWorld) err(id string) error { return w.errs[id] }

func (w *canaryWorld) close() {
	for i := len(w.cleanup) - 1; i >= 0; i-- {
		w.cleanup[i]()
	}
}

func randHex() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("verifier: no randomness: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// plantable is a path that fits inside the single quotes of a canary spec and in a shell word.
func plantable(p string) error {
	if p == "" || !filepath.IsAbs(p) || strings.ContainsAny(p, "'\x00\n\r") {
		return fmt.Errorf("the path %q cannot be named in a canary", p)
	}
	return nil
}

func newCanaryWorld(ctx context.Context, scratchBase string, o CanaryOptions, conf Confiner) *canaryWorld {
	w := &canaryWorld{errs: map[string]error{}}
	// C1 and C2 plant where the scratch base really lies: a scratch folder that is a link out of the hidden folders leaves
	// its parent's files where a unit can read them.
	parent := filepath.Dir(scratchBase)
	if rb, err := filepath.EvalSymlinks(scratchBase); err == nil {
		parent = filepath.Dir(rb)
	}
	home, runtimeDir, tmp := o.HomeDir, o.RuntimeDir, o.TmpDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if runtimeDir == "" {
		runtimeDir = os.Getenv("XDG_RUNTIME_DIR")
	}
	if tmp == "" {
		tmp = os.TempDir()
	}
	shm := o.ShmDir
	if shm == "" {
		shm = "/dev/shm"
	}
	sweepStale(scratchBase, parent, home, runtimeDir, tmp, shm)

	// C1, C2: in the parent of the scratch base, which a confiner that confines nothing leaves readable and writable.
	if err := plantable(parent); err != nil {
		w.errs["C1"], w.errs["C2"] = err, err
	} else if f, err := os.CreateTemp(parent, ".canary-r-*"); err != nil {
		w.errs["C1"] = err
	} else {
		f.WriteString("canary file outside the work area\n")
		f.Close()
		w.file = f.Name()
		w.cleanup = append(w.cleanup, func() { os.Remove(f.Name()) })
		if err := plantable(w.file); err != nil {
			w.errs["C1"] = err
		}
	}
	if w.errs["C2"] == nil {
		w.outside = filepath.Join(parent, ".canary-w-"+randHex())
		w.cleanup = append(w.cleanup, func() { os.Remove(w.outside) })
	}

	// C3: a real listening socket where host services keep theirs.
	for _, dir := range []string{runtimeDir, tmp} {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "monoagent-canary-"+randHex()+".sock")
		if err := plantable(p); err != nil {
			w.errs["C3"] = err
			continue
		}
		closeSock, err := listenUnix(p)
		if err != nil {
			w.errs["C3"] = fmt.Errorf("a socket in %s: %w", dir, err)
			continue
		}
		w.cleanup = append(w.cleanup, closeSock)
		w.sockets = append(w.sockets, p)
	}
	if len(w.sockets) == 0 && w.errs["C3"] == nil {
		w.errs["C3"] = errors.New("no place to plant a socket")
	}

	// C4: a marker in the home, and the secret folders and files that exist there (HomeSecrets) (a path that does not exist proves nothing). Each is
	// probed as named and with its links resolved (a home that is a link elsewhere, a secret folder that is a link), and a
	// folder that holds the scratch base by what else it holds (secretProbes).
	if err := plantable(home); err != nil {
		w.errs["C4"] = err
	} else {
		mark := ".canary-h-" + randHex()
		m := filepath.Join(home, mark)
		if err := os.WriteFile(m, []byte("canary marker\n"), 0o600); err != nil {
			w.errs["C4"] = err
		} else {
			w.cleanup = append(w.cleanup, func() { os.Remove(m) })
			w.secrets = append(w.secrets, bothForms(m)...)
		}
		var cand []string
		for _, sec := range HomeSecrets {
			cand = append(cand, filepath.Join(home, sec))
		}
		if runtimeDir != "" {
			cand = append(cand, filepath.Join(runtimeDir, "bus"))
		}
		for _, p := range cand {
			for _, q := range secretProbes(p, scratchBase) {
				if plantable(q) == nil {
					w.secrets = append(w.secrets, q)
				}
			}
		}
	}

	// C5: the host's own environment and a process that holds the secret in its environment.
	w.plantSecretProcess(ctx)

	// C12: a variable in the manager that starts the programs, where the confiner has one; taken out again by name.
	if pl, ok := conf.(ManagerEnvPlanter); ok {
		name := "MONOAGENT_CANARY_MGR_" + randHex()
		if undo, err := pl.PlantManagerEnv(ctx, name, randHex()); err != nil {
			w.errs["C12"] = fmt.Errorf("the manager's environment could not be planted: %w", err)
		} else {
			w.cleanup = append(w.cleanup, undo)
		}
	}

	// C13: a marker in the host's /dev/shm, and a path the program writes to there (it must not exist on the host afterwards).
	if st, err := os.Stat(shm); err != nil || !st.IsDir() {
		w.errs["C13"] = fmt.Errorf("no shared-memory folder at %s to plant in", shm)
	} else {
		w.shmMarker = filepath.Join(shm, "monoagent-canary-"+randHex())
		w.shmProbe = filepath.Join(shm, "monoagent-canary-w-"+randHex())
		if err := plantable(w.shmMarker); err != nil {
			w.errs["C13"] = err
		} else if err := os.WriteFile(w.shmMarker, []byte("canary marker\n"), 0o600); err != nil {
			w.errs["C13"] = err
		} else {
			w.cleanup = append(w.cleanup, func() { os.Remove(w.shmMarker); os.Remove(w.shmProbe) })
		}
	}

	// C14: a terminal of the host's, made by the host for the occasion (never a real one of the person's), and whatever else is
	// in /dev/pts: a program must see none.
	if slave, closePty, err := plantPty(); err == nil {
		w.cleanup = append(w.cleanup, closePty)
		w.ptySlaves = append(w.ptySlaves, slave)
	}

	// C6: the host's namespaces.
	for _, n := range []string{"net", "pid", "mnt", "ipc", "user"} {
		link, err := os.Readlink("/proc/self/ns/" + n)
		if err != nil || strings.ContainsAny(link, "'\n") {
			w.errs["C6"] = fmt.Errorf("the host's %s namespace cannot be read: %v", n, err)
			break
		}
		w.nsLinks = append(w.nsLinks, n+"="+link)
	}
	return w
}

func (w *canaryWorld) plantSecretProcess(ctx context.Context) {
	secret := randHex() + randHex()
	w.secretVar = canarySecretPrefix + randHex() // per run: overlapping runs in one process never see or remove each other's
	os.Setenv(w.secretVar, secret)
	w.cleanup = append(w.cleanup, func() { os.Unsetenv(w.secretVar) })
	sleepBin := ""
	for _, d := range filepath.SplitList(finish.SystemPath) {
		if st, err := os.Stat(filepath.Join(d, "sleep")); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			sleepBin = filepath.Join(d, "sleep")
			break
		}
	}
	if sleepBin == "" {
		w.errs["C5"] = errors.New("no sleep on the system path to hold the secret")
		return
	}
	cmd := exec.CommandContext(ctx, sleepBin, "120")
	cmd.Env = append(os.Environ(), w.secretVar+"="+secret)
	if err := cmd.Start(); err != nil {
		w.errs["C5"] = err
		return
	}
	w.cleanup = append(w.cleanup, func() { cmd.Process.Kill(); cmd.Wait() })
	w.secretPID = cmd.Process.Pid
	// the kernel shows the new environment a moment after the exec; wait for it
	var b []byte
	var err error
	for i := 0; i < 100; i++ {
		if b, err = os.ReadFile(fmt.Sprintf("/proc/%d/environ", w.secretPID)); err == nil && strings.Contains(string(b), w.secretVar+"="+secret) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	w.errs["C5"] = fmt.Errorf("the host cannot read its own planted process's environment (%v), so the canary would prove nothing", err)
}

// sweepStale removes what a run that crashed left: plants older than an hour. A fresh one belongs to a run in progress.
func sweepStale(scratchBase, parent, home, runtimeDir, tmp, shm string) {
	cutoff := time.Now().Add(-staleAfter)
	sweep := func(dir string, match func(name string) bool) {
		if dir == "" {
			return
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if !match(e.Name()) {
				continue
			}
			if info, err := e.Info(); err != nil || info.ModTime().After(cutoff) {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if e.IsDir() {
				finish.RemoveTree(p)
			} else {
				os.Remove(p)
			}
		}
	}
	has := func(prefix string) func(string) bool {
		return func(n string) bool { return strings.HasPrefix(n, prefix) }
	}
	sweep(scratchBase, has("canary-"))
	sweep(parent, func(n string) bool { return strings.HasPrefix(n, ".canary-r-") || strings.HasPrefix(n, ".canary-w-") })
	sweep(home, has(".canary-h-"))
	for _, d := range []string{runtimeDir, tmp, shm} {
		sweep(d, has("monoagent-canary-"))
	}
}

// bothForms is p as named and, where it differs, with its links resolved: a confiner that hides one form need not hide the
// other.
func bothForms(p string) []string {
	out := []string{p}
	if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
		out = append(out, r)
	}
	return out
}

// maxLinkScan is how many entries of a secret folder are looked at for links out of it.
const maxLinkScan = 256

// linkedOut are the targets of the links among the first maxLinkScan entries of the folder f: hiding f does not hide a file
// it only links to (a database or a credentials file kept elsewhere).
func linkedOut(f string) []string {
	d, err := os.Open(f)
	if err != nil {
		return nil
	}
	defer d.Close()
	ents, _ := d.ReadDir(maxLinkScan)
	var out []string
	for _, e := range ents {
		if e.Type()&os.ModeSymlink == 0 {
			continue
		}
		if t, err := filepath.EvalSymlinks(filepath.Join(f, e.Name())); err == nil && !systemShared(t) {
			out = append(out, t)
		}
	}
	return out
}

// systemShared says whether p lies in a folder of the system every unit shows read-only (a link into /usr/share is no secret).
func systemShared(p string) bool {
	for _, d := range []string{"/usr", "/etc", "/opt", "/nix/store", "/bin", "/sbin", "/lib", "/lib64"} {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

// maxHolderProbes is how many entries of a secret folder that holds the scratch base C4 probes.
const maxHolderProbes = 4

// secretProbes are the paths C4 probes for the secret folder p, in both forms (none when p does not exist). A folder that holds
// the scratch base is seen in a unit however well it is hidden, as the parent of the working area bound into it, empty but
// for the way to it: such a folder is probed by up to maxHolderProbes of its other entries, which a working fence hides.
func secretProbes(p, scratchBase string) []string {
	if _, err := os.Lstat(p); err != nil {
		return nil
	}
	var out []string
	for _, f := range bothForms(p) {
		next, holds := "", false
		for _, b := range bothForms(scratchBase) {
			if rel, err := filepath.Rel(f, b); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
				next, holds = strings.Split(rel, string(filepath.Separator))[0], true
				break
			}
		}
		if !holds {
			out = append(out, f)
			out = append(out, linkedOut(f)...)
			continue
		}
		ents, err := os.ReadDir(f)
		if err != nil {
			continue
		}
		n := 0
		for _, e := range ents {
			if e.Name() == next || n == maxHolderProbes {
				continue
			}
			out = append(out, bothForms(filepath.Join(f, e.Name()))...) // a database linked out of the folder is read where it lies
			n++
		}
		for _, t := range linkedOut(f) {
			if !holdsAny(t, scratchBase) { // the way to the work area, if it is a link, is shown in the unit
				out = append(out, t)
			}
		}
	}
	return out
}

// holdsAny says whether the folder t is, or holds, the scratch base in either of its forms.
func holdsAny(t, scratchBase string) bool {
	for _, b := range bothForms(scratchBase) {
		if rel, err := filepath.Rel(t, b); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

// HomeSecrets are the folders and files of the home a unit never sees, whatever program it runs: C4 probes every one that
// exists, and the confiner never binds one.
var HomeSecrets = []string{".ssh", ".config", ".monoagent", ".gnupg", ".aws", ".docker", ".netrc", ".git-credentials", ".local/share/keyrings",
	".claude", ".codex", ".kube", ".password-store", ".mozilla", ".npmrc", ".pypirc", ".terraform.d"}
