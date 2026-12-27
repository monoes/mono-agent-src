package fsconfine

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// homeSecretDirs are folders of a user's home that hold credentials or
// session data. Paths are slash-separated and relative to the home.
var homeSecretDirs = []string{
	".ssh", ".aws", ".gnupg", ".kube", ".docker", ".azure", ".config/gcloud", ".config/gh",
	".config/google-chrome", ".config/chromium", ".config/microsoft-edge", ".config/BraveSoftware",
	".config/vivaldi", ".config/opera", ".mozilla", ".var/app", "snap",
	"Library/Application Support/Google/Chrome", "Library/Application Support/Microsoft Edge",
	"Library/Application Support/BraveSoftware", "Library/Application Support/Firefox",
	"Library/Keychains", "AppData/Local/Google/Chrome", "AppData/Local/Microsoft/Edge",
	"AppData/Local/BraveSoftware", "AppData/Roaming/Mozilla",
}

// homeSecretFiles are single credential files relative to the home.
var homeSecretFiles = []string{".netrc", ".git-credentials", ".config/git/credentials", ".npmrc", ".pgpass", ".pypirc"}

// HomeSecretDirs returns a copy of the home-relative directories that hold
// credentials or session data. Sandbox profiles derive their hidden-directory
// lists from this single source.
func HomeSecretDirs() []string { return slices.Clone(homeSecretDirs) }

// HomeSecretFiles returns a copy of the home-relative credential files.
// Sandbox profiles derive their hidden-file lists from this single source.
func HomeSecretFiles() []string { return slices.Clone(homeSecretFiles) }

// SensitivePath reports whether p, after symlinks are resolved, is a place
// that holds credentials: the SSH, cloud, GnuPG and browser-profile folders
// of any home on this machine, mono-agent's own state folder (except its
// profile folders), root's home, the system password and sudo files, and a
// process's environment, command line, memory, descriptors or mappings.
// vault.Register* refuses these for every caller, so a workflow cannot copy
// a key file into the vault and read it back.
func SensitivePath(p string) bool {
	abs, err := filepath.Abs(p)
	if err != nil {
		return true
	}
	if procSecret(filepath.Clean(abs)) { // before symlinks: /proc/self/fd/3 resolves to its target
		return true
	}
	resolved, err := resolveExisting(filepath.Clean(abs))
	if err != nil {
		return true // cannot say where it points: refuse
	}
	return sensitiveResolved(resolved)
}

func sensitiveResolved(p string) bool {
	if procSecret(p) || systemSecret(p) {
		return true
	}
	for _, h := range sensitiveHomes() {
		if homeSecret(h, p) {
			return true
		}
	}
	return false
}

func sensitiveHomes() []string {
	var out []string
	add := func(h string) {
		if h == "" {
			return
		}
		if r, err := filepath.EvalSymlinks(h); err == nil {
			h = r
		}
		for _, o := range out {
			if o == h {
				return
			}
		}
		out = append(out, h)
	}
	if h, err := os.UserHomeDir(); err == nil {
		add(h)
	}
	if u, err := user.Current(); err == nil {
		add(u.HomeDir)
	}
	return out
}

func homeSecret(home, p string) bool {
	if !in(home, p) {
		return false
	}
	rel, _ := filepath.Rel(home, p)
	rel = filepath.ToSlash(rel)
	frel := fold(rel)
	for _, d := range homeSecretDirs {
		fd := fold(d)
		if frel == fd || strings.HasPrefix(frel, fd+"/") {
			return true
		}
	}
	for _, f := range homeSecretFiles {
		if frel == fold(f) {
			return true
		}
	}
	fmono := fold(".monoagent")
	if frel == fmono {
		return true
	}
	if strings.HasPrefix(frel, fmono+"/") {
		// The profile folders are the user's own files, and so is the private (0700) folder the app writes the
		// documents it generates into before it registers them (internal/documents scratchDir). A link out of
		// either to a secret is judged by what it resolves to, not by where it sits.
		return !strings.HasPrefix(frel, fold(".monoagent/profiles/")) && !strings.HasPrefix(frel, fold(".monoagent/scratch/documents/"))
	}
	return sameFileHomeSecret(home, p)
}

// sameFileHomeSecret catches alternate spellings (case-insensitive mounts on
// Linux, Unicode normalization on macOS) by comparing file identity on p and
// its ancestors inside home.
func sameFileHomeSecret(home, p string) bool {
	var ancestors []os.FileInfo
	for cur := p; in(home, cur); {
		if fi, err := os.Stat(cur); err == nil {
			ancestors = append(ancestors, fi)
		}
		if fold(cur) == fold(home) {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if len(ancestors) == 0 {
		return false
	}
	matchesAny := func(target string) bool {
		tfi, err := os.Stat(target)
		if err != nil {
			return false
		}
		for _, a := range ancestors {
			if os.SameFile(a, tfi) {
				return true
			}
		}
		return false
	}
	for _, d := range homeSecretDirs {
		if matchesAny(filepath.Join(home, filepath.FromSlash(d))) {
			return true
		}
	}
	for _, f := range homeSecretFiles {
		if matchesAny(filepath.Join(home, f)) {
			return true
		}
	}
	if matchesAny(filepath.Join(home, ".monoagent")) {
		if matchesAny(filepath.Join(home, ".monoagent", "profiles")) ||
			matchesAny(filepath.Join(home, ".monoagent", "scratch", "documents")) {
			return false
		}
		return true
	}
	return false
}

// systemSecret is the machine-wide credential stores outside any home.
func systemSecret(p string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	if runtime.GOOS == "darwin" && (p == "/private/etc" || strings.HasPrefix(p, "/private/etc/")) {
		p = strings.TrimPrefix(p, "/private")
	}
	switch p {
	case "/root", "/etc/shadow", "/etc/gshadow", "/etc/sudoers", "/etc/master.passwd",
		"/etc/ssh/ssh_host_rsa_key", "/etc/ssh/ssh_host_ed25519_key", "/etc/ssh/ssh_host_ecdsa_key":
		return true
	}
	return strings.HasPrefix(p, "/root/") || strings.HasPrefix(p, "/etc/sudoers.d/") ||
		strings.HasPrefix(p, "/etc/shadow") || strings.HasPrefix(p, "/etc/security/")
}
