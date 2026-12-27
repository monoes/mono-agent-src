package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/daemonhb"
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
	// RetryVersion and RetryAfter record a timed-out upgrade re-init so
	// subsequent starts reuse the intact setup immediately until RetryAfter
	// instead of blocking every turn on upgradeInitTimeout.
	RetryVersion string    `json:"retry_version,omitempty"`
	RetryAfter   time.Time `json:"retry_after,omitempty"`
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

// initLockPath returns a per-folder lock file path so concurrent coder turns
// starting on the same fresh profile/workspace serialize their `monomind init`
// calls instead of racing on `.monomind/locks/platforms.lock`.
func initLockPath(dir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(home, ".monoagent", "coder-inits", hex.EncodeToString(sum[:16])+".lock"), nil
}

// acquireInitLock waits for an exclusive per-folder init lock until acquired
// or ctx is cancelled.
func acquireInitLock(ctx context.Context, lockPath string) (func(), error) {
	for {
		release, err := daemonhb.LockFile(lockPath)
		if err == nil {
			return release, nil
		}
		if !errors.Is(err, daemonhb.ErrHeld) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// runMonomindInit is a seam for tests to verify concurrent init serialization.
var runMonomindInit = monomind.InitWorkspace

// upgradeInitTimeout bounds a re-init triggered only by a monomind version
// bump when the folder already has a complete, intact init stamp: if the new
// monomind's init stalls (e.g. re-indexing hundreds of Second Brain documents),
// the already-initialized folder still works and should not block coder/doomsday
// startup for InitTimeout (10 minutes).
const (
	upgradeInitTimeout  = 15 * time.Second
	upgradeRetryBackoff = 10 * time.Minute
)

// initNow is a seam for tests to control retry-backoff timestamps.
var initNow = time.Now

// initWorkspaceOnce is monomind.InitWorkspace, skipped when the same monomind
// (path and version) already set dir up for target and every file of that
// setup is still there. A skipped setup reports nothing created.
func initWorkspaceOnce(ctx context.Context, bin, dir, target string) (*monomind.WorkspaceInit, error) {
	if target == "" { // only writes AGENTS.md, without monomind
		return runMonomindInit(ctx, bin, dir, target)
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
		return runMonomindInit(ctx, bin, dir, target)
	}
	want := initStamp{Folder: dir, Target: target, Bin: bin, Version: vi.Version}
	old, hasOld := readInitStamp(path)
	if hasOld && (old.matches(want) || old.skipUpgrade(want, initNow())) {
		return &monomind.WorkspaceInit{Root: dir, Created: []string{}, Skipped: old.Files}, nil
	}

	if lockPath, lockErr := initLockPath(dir); lockErr == nil {
		release, err := acquireInitLock(ctx, lockPath)
		if err != nil {
			return nil, err
		}
		defer release()
		// Re-check stamp after acquiring the lock: another concurrent turn
		// for the same folder+target may have just finished initializing it
		// (or recorded an upgrade retry backoff).
		old, hasOld = readInitStamp(path)
		if hasOld && (old.matches(want) || old.skipUpgrade(want, initNow())) {
			return &monomind.WorkspaceInit{Root: dir, Created: []string{}, Skipped: old.Files}, nil
		}
	}

	// If every file from a prior version's stamp is still intact, bound the
	// upgrade re-init so a slow Second Brain index pass cannot stall startup.
	upgradeOnly := hasOld && old.filesIntact(want)
	initCtx := ctx
	var cancel context.CancelFunc
	if upgradeOnly {
		initCtx, cancel = context.WithTimeout(ctx, upgradeInitTimeout)
		defer cancel()
	}

	res, err := runMonomindInit(initCtx, bin, dir, target)
	if err != nil {
		if upgradeOnly && (errors.Is(initCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)) {
			old.RetryVersion = want.Version
			old.RetryAfter = initNow().Add(upgradeRetryBackoff)
			if werr := writeInitStamp(path, old); werr != nil {
				fmt.Fprintf(os.Stderr, "note: could not record upgrade init backoff: %v\n", werr)
			}
			fmt.Fprintf(os.Stderr, "note: monomind upgrade init in %s timed out; reusing existing initialized setup\n", dir)
			return &monomind.WorkspaceInit{Root: dir, Created: []string{}, Skipped: old.Files}, nil
		}
		return res, err
	}
	want.Files = setupFiles(dir, res)
	if err := writeInitStamp(path, want); err != nil {
		fmt.Fprintf(os.Stderr, "note: could not record the folder setup, so it will run again: %v\n", err)
	}
	return res, nil
}

// skipUpgrade reports that an upgrade re-init for want.Version already timed
// out recently and the prior setup is still intact, so we should reuse it
// immediately without blocking until RetryAfter.
func (s initStamp) skipUpgrade(want initStamp, now time.Time) bool {
	return s.filesIntact(want) && s.RetryVersion == want.Version && now.Before(s.RetryAfter)
}

// filesIntact reports that s is for the same folder/target/bin and every
// recorded setup file still exists on disk (even if monomind upgraded).
func (s initStamp) filesIntact(want initStamp) bool {
	if s.Folder != want.Folder || s.Target != want.Target || s.Bin != want.Bin || len(s.Files) == 0 {
		return false
	}
	for _, f := range s.Files {
		if !present(s.Folder, f) {
			return false
		}
	}
	return true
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
