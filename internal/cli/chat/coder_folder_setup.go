package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/statedir"
)

// What a setup did to a .gitignore that was already there (folderSetup.Gitignore).
const (
	ignoreMoved   = "moved"   // the appended rules are in info/exclude, the file is as it was
	ignoreLeft    = "left"    // the appended rules stay at its end
	ignoreChanged = "changed" // it changed in another way and was left alone: the user should look
)

// folderSetup is what coder setups added to a folder of the user's own. It is
// kept so that the app can show it, whichever command did the setup
// (`coder workspace added`).
type folderSetup struct {
	Folder string `json:"folder"`
	At     string `json:"at"` // when something was last added, RFC3339; "" when nothing was
	// Target is the setup's runtime files ("claude", "codex", …; "" is AGENTS.md alone).
	Target string `json:"target"`
	// Added are the new entries of the folder itself (a folder ends in "/"),
	// Inside the new files in folders that were already there.
	Added  []string `json:"added"`
	Inside []string `json:"inside"`
	// Git: the folder is in a git work tree. Hidden: what was added is listed in
	// Exclude, which Shared says other work trees read too.
	Git       bool   `json:"git"`
	Hidden    bool   `json:"hidden"`
	Exclude   string `json:"exclude,omitempty"`
	Shared    bool   `json:"shared"`
	Gitignore string `json:"gitignore,omitempty"` // moved | left | changed
}

// worthShowing: something in the folder differs from before.
func (s folderSetup) worthShowing() bool {
	return len(s.Added)+len(s.Inside) > 0 || s.Gitignore == ignoreLeft || s.Gitignore == ignoreChanged
}

// folderSetupPath is where dir's record is kept; ok is false for monoagent's
// own folders under ~/.monoagent, which are not the user's to be told about.
func folderSetupPath(dir string) (path string, ok bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	state := filepath.Join(home, ".monoagent")
	real := state
	if r, err := filepath.EvalSymlinks(state); err == nil {
		real = r
	}
	for _, root := range []string{state, real} {
		if rel, err := filepath.Rel(root, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", false
		}
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(state, "coder-folders", hex.EncodeToString(sum[:16])+".json"), true
}

// recordFolderSetup adds s to what is already known about its folder. A setup
// that changed nothing leaves the record, and so what the user dismissed, as it was.
func recordFolderSetup(s folderSetup) error {
	path, ok := folderSetupPath(s.Folder)
	if !ok || !s.worthShowing() {
		return nil
	}
	if old, err := loadFolderSetup(path); err == nil && old.Folder == s.Folder {
		if len(s.Added)+len(s.Inside) == 0 {
			s.Target, s.Git, s.Hidden, s.Exclude, s.Shared = old.Target, old.Git, old.Hidden, old.Exclude, old.Shared
		} else if len(old.Added)+len(old.Inside) > 0 {
			s.Hidden = s.Hidden && old.Hidden
		}
		if s.Gitignore == "" {
			s.Gitignore = old.Gitignore
		}
		s.Added = union(old.Added, s.Added)
		s.Inside = union(old.Inside, s.Inside)
	}
	s.At = time.Now().UTC().Format(time.RFC3339Nano)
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

func union(a, b []string) []string {
	out := append(append([]string{}, a...), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

func loadFolderSetup(path string) (folderSetup, error) {
	var s folderSetup
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// addedToFolder is the record of dir, without what is no longer there; an
// empty one when no setup added anything.
func addedToFolder(dir string) (folderSetup, error) {
	none := folderSetup{Folder: dir, Added: []string{}, Inside: []string{}}
	path, ok := folderSetupPath(dir)
	if !ok {
		return none, nil
	}
	s, err := loadFolderSetup(path)
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, fmt.Errorf("reading what was added to %s: %w", dir, err)
	}
	gone := func(p string) bool {
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p)))
		return errors.Is(err, fs.ErrNotExist)
	}
	s.Added = append([]string{}, slices.DeleteFunc(s.Added, gone)...)
	s.Inside = append([]string{}, slices.DeleteFunc(s.Inside, gone)...)
	if s.Folder != dir || !s.worthShowing() {
		return none, nil
	}
	return s, nil
}

// newCoderFolderAddedCmd is `coder workspace added`.
func newCoderFolderAddedCmd(cfg *Deps) *cobra.Command {
	var cwd string
	cmd := &cobra.Command{
		Use:   "added",
		Short: "Show what coder setups added to a folder of your own",
		Long: "Lists the files a coder setup added to --cwd (a folder you picked, or one your profile points at), whether " +
			"they are hidden from git, and what happened to its .gitignore. These files change how coding agents, Claude Code " +
			"among them, behave in that folder. Reads only. Prints {folder, at, target, added, inside, git, hidden, exclude, shared, gitignore} with --json.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cwd == "" {
				return clicore.InvalidInput("--cwd is required")
			}
			dir, err := resolveCoderCwd(cwd)
			if err != nil {
				return err
			}
			s, err := addedToFolder(dir)
			if err != nil {
				return err
			}
			if cfg.JSONOutput() {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(s)
			}
			if !s.worthShowing() {
				fmt.Fprintf(cmd.OutOrStdout(), "No coder setup is recorded as having added anything to %s.\n", dir)
				return nil
			}
			for _, f := range append(append([]string{}, s.Added...), s.Inside...) {
				fmt.Fprintln(cmd.OutOrStdout(), f)
			}
			if s.Hidden {
				fmt.Fprintf(cmd.OutOrStdout(), "Hidden from git through %s.\n", s.Exclude)
			}
			if s.Gitignore == ignoreLeft || s.Gitignore == ignoreChanged {
				fmt.Fprintln(cmd.OutOrStdout(), ".gitignore was changed and left that way: check it.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "The folder to ask about")
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}
