package verifier

import (
	"bytes"
	"context"
	"path"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/gitsafe"
)

// A mission's work folder is usually a git work tree, and a real one holds far more than the work: build output, caches,
// node_modules. A snapshot of all of it hits the snapshot's limits and every check is refused. So the machine checker
// snapshots, in a git work tree, only what git lists there: the tracked files and the untracked ones no ignore rule covers
// (`git ls-files -co --exclude-standard`). git runs hardened (gitsafe: no hooks, no fsmonitor, no pager, no program named by
// the repository's configuration); ls-files reads the index and the ignore rules and runs no content filter. The snapshot's
// limits still apply to what is kept. Outside a git work tree, or when git cannot list it, the whole folder is snapshotted.

// gitKeep is the Keep of root's git listing, or nil (the whole folder) when root is not in a git work tree.
func gitKeep(ctx context.Context, root string) finish.Keep {
	out, err := gitListing(ctx, root, "rev-parse", "--is-inside-work-tree")
	if err != nil || string(bytes.TrimSpace(out)) != "true" {
		return nil
	}
	out, err = gitListing(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil
	}
	listed := map[string]bool{}
	dirs := map[string]bool{}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) == 0 {
			continue
		}
		rel := path.Clean(string(p))
		listed[rel] = true
		for d := path.Dir(rel); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	if len(listed) == 0 {
		return nil // nothing listed (a folder an outer repository ignores): the whole folder, under the limits
	}
	return func(rel string, dir bool) bool {
		if listed[rel] || (dir && dirs[rel]) {
			return true
		}
		// A listed path that is a folder (a submodule) is kept whole.
		for d := path.Dir(rel); d != "." && d != "/"; d = path.Dir(d) {
			if listed[d] {
				return true
			}
		}
		return false
	}
}

// gitListing runs a hardened git in root and returns its standard output.
func gitListing(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := gitsafe.Command(ctx, append([]string{"-C", filepath.Clean(root)}, args...)...)
	cmd.Stdin, cmd.Stderr = nil, nil
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0") // a listing writes no index refresh into the work folder
	return cmd.Output()
}
