package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/statedir"
)

// initStamp records a `monomind init` that succeeded, so that the next chat on
// the folder does not pay for it again (seconds, with a registry lookup). It is
// kept under ~/.monoagent, not in the folder. All it can decide is whether init
// runs: the binary is checked against the folder before it is even read.
type initStamp struct {
	Folder  string `json:"folder"`
	Target  string `json:"target"`
	Bin     string `json:"bin"`
	Version string `json:"version"`
	// Files is what init reported and left there; one gone means init runs again.
	Files []string `json:"files"`
}

// initAnchors are setup files init does not always report.
var initAnchors = []string{".monomind/config.yaml", ".mcp.json", "CLAUDE.md", "AGENTS.md", ".claude/settings.json", ".swarm/memory.db"}

func initStampPath(dir, target string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(dir + "\x00" + target))
	return filepath.Join(home, ".monoagent", "coder-inits", hex.EncodeToString(sum[:16])+".json"), nil
}

// initWorkspaceOnce is monomind.InitWorkspace, skipped when the same monomind
// (path and version) already set dir up for target and every file of that
// setup is still there. A skipped setup reports nothing created.
func initWorkspaceOnce(ctx context.Context, bin, dir, target string) (*monomind.WorkspaceInit, error) {
	if target == "" { // only writes AGENTS.md, without monomind
		return monomind.InitWorkspace(ctx, bin, dir, target)
	}
	if bin == "" {
		var err error
		if bin, err = monomind.Find(); err != nil {
			return nil, err
		}
	}
	if err := monomind.CheckOutside(bin, dir); err != nil { // before anything runs it
		return nil, err
	}
	path, pathErr := initStampPath(dir, target)
	vi, hsErr := monomind.Handshake(ctx, bin)
	if pathErr != nil || hsErr != nil {
		return monomind.InitWorkspace(ctx, bin, dir, target)
	}
	want := initStamp{Folder: dir, Target: target, Bin: bin, Version: vi.Version}
	if old, ok := readInitStamp(path); ok && old.matches(want) {
		return &monomind.WorkspaceInit{Root: dir, Created: []string{}, Skipped: old.Files}, nil
	}
	res, err := monomind.InitWorkspace(ctx, bin, dir, target)
	if err != nil {
		return res, err
	}
	want.Files = setupFiles(dir, res)
	if err := writeInitStamp(path, want); err != nil {
		fmt.Fprintf(os.Stderr, "note: could not record the folder setup, so it will run again: %v\n", err)
	}
	return res, nil
}

// matches reports that s records want's setup and nothing of it is gone.
func (s initStamp) matches(want initStamp) bool {
	if s.Folder != want.Folder || s.Target != want.Target || s.Bin != want.Bin || s.Version != want.Version || len(s.Files) == 0 {
		return false
	}
	for _, f := range s.Files {
		if !present(s.Folder, f) {
			return false
		}
	}
	return true
}

func present(dir, rel string) bool {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// setupFiles is the paths res names, and the anchors, that exist in dir.
func setupFiles(dir string, res *monomind.WorkspaceInit) []string {
	var out []string
	for _, f := range slices.Concat(res.Created, res.Skipped, initAnchors) {
		if strings.HasPrefix(f, "platform ") { // "platform claude: CLAUDE.md"
			_, f, _ = strings.Cut(f, ": ")
		}
		if f = strings.TrimSuffix(f, "/"); f != "" && present(dir, f) {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func readInitStamp(path string) (initStamp, bool) {
	var s initStamp
	b, err := os.ReadFile(path)
	return s, err == nil && json.Unmarshal(b, &s) == nil
}

func writeInitStamp(path string, s initStamp) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := statedir.WriteFile(tmp, b); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
