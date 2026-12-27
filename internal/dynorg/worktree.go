package dynorg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/monomind"
)

// Isolated writers (#230). With the coder setting `--org-writers isolated`
// each writing worker gets its own git worktree on its own branch instead
// of queueing for the one write lease, and the lead merges the branches
// back with org_merge.
//
// Where the worktrees live: <chat folder>/.monoagent-worktrees/<turn>/<worker>.
// It is inside the folder the chat already owns (writable, the same disk,
// so `git worktree add` is cheap, and inside what the runtimes already
// allow), not a sibling folder the chat may not be able to create. The
// folder is listed in the repository's own .git/info/exclude, so it never
// shows in `git status` or gets added, and the user's tracked .gitignore
// is left alone. Tools that don't read git's excludes (jest's haste map,
// some globs and file watchers) do see the worktrees while they exist.
// Everything removed is checked to be inside that folder.
//
// Branches are monoagent/<turn>/<worker>, cut from the chat folder's HEAD
// when the worker is spawned: the lead's uncommitted edits are not in
// them. After each run the worker's changes are committed on its branch
// as a checkpoint: hooks are skipped (--no-verify) and so is signing, so
// merged work never passed the repository's pre-commit hooks. A commit is
// only ever made in a folder that is the top of a worktree on the worker's
// own branch, so git can never fall through to the chat folder's
// repository and commit the user's own work.
//
// Cleanup: at the end of the turn, and when a turn that is no longer
// running left worktrees behind (`chat history reconcile`, and the start
// of the next isolated turn in the same folder), each worktree is removed.
// A running turn holds a lock file in its folder, and cleanup skips a
// locked folder. A worktree with changes that can't be committed is kept.
// Its branch goes too only once another branch contains it; otherwise it
// is kept and journaled (a notice, or the reconcile result), never
// deleted. Files the repository ignores (build output, local config) go
// with the worktree; they are journaled first.
//
// A folder that is not in a git repository (or one with no commit yet)
// keeps the write lease, with a notice.

// Writers settings: WritersShared is the one-writer lease (the default).
const (
	WritersShared   = "shared"
	WritersIsolated = "isolated"
)

// WorktreeDirName is the folder under the chat folder that holds the
// worktrees.
const WorktreeDirName = ".monoagent-worktrees"

// BranchPrefix starts every worker branch.
const BranchPrefix = "monoagent/"

// turnLockName is the lock file a running turn holds in its folder.
const turnLockName = ".lock"

// Notice codes.
const (
	// NoticeWritersShared: isolated writers were asked for but this turn (or
	// this worker) runs under the write lease, with the reason.
	NoticeWritersShared = "org_writers_shared"
	// NoticeGitConfigRefused: the repository's local git configuration names
	// a program, so no worktree was made or touched (a security refusal, not
	// a git failure).
	NoticeGitConfigRefused = "org_git_config_refused"
	// NoticeBranchKept: a worker's branch has commits that were never
	// merged, so it outlives its worktree.
	NoticeBranchKept = "org_branch_kept"
	// NoticeIgnoredRemoved: files git ignores were removed with a worktree.
	NoticeIgnoredRemoved = "org_ignored_removed"
	// NoticeCheckpointFailed: a worker's changes could not be committed on
	// its branch.
	NoticeCheckpointFailed = "org_checkpoint_failed"
)

// ToolMerge is the lead's merge tool, given with isolated writers, and in a turn without them while a
// branch an earlier turn's isolated writer handed back is unmerged (StoredMergeOffered).
const ToolMerge = "org_merge"

// gitTimeout bounds one git command.
var gitTimeout = 2 * time.Minute

// treeID is what a turn or worker id must look like to name a folder and
// a branch component: no dots or slashes, so never "..", ".lock" or a path.
var treeID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

// maxIgnoredListed caps the ignored paths a notice names.
const maxIgnoredListed = 10

// isolation is a turn's worktree setup.
type isolation struct {
	cwd     string // the chat folder, where merges happen
	prefix  string // the chat folder relative to the repository's top ("" or "sub/dir/")
	base    string // <cwd>/.monoagent-worktrees
	turnDir string // <base>/<turn>
	turn    string
	unlock  func() // releases the turn's lock file
}

// MergeToolSpec is org_merge's spec.
func MergeToolSpec() monomind.ToolSpec {
	return monomind.ToolSpec{
		Name: ToolMerge,
		Description: "Merge a finished writer's branch into your working tree. On a conflict the merge is aborted, " +
			"your tree is left as it was, and the error lists the conflicting files. The writer's commits skipped the " +
			"repository's hooks, so run its checks after merging.",
		Schema: obj(map[string]any{"agent_id": str("The writing worker.")}, "agent_id"),
	}
}

// StoredMergeToolSpec is org_merge's spec in a turn without isolated writers (StoredMergeOffered): it merges only a
// branch an earlier turn's isolated writer left unmerged. Its description is what tells MissionPrompt that this turn's
// writers are not isolated (mergeIsolated).
func StoredMergeToolSpec() monomind.ToolSpec {
	return monomind.ToolSpec{
		Name: ToolMerge,
		Description: "Merge into your working tree a writer branch an earlier turn left unmerged (writers are not isolated " +
			"this turn): give the branch mission_next or mission_finish names, or the worker id that made it. On a conflict " +
			"the merge is aborted, your tree is left as it was, and the error lists the conflicting files. The writer's " +
			"commits skipped the repository's hooks, so run its checks after merging.",
		Schema: obj(map[string]any{"agent_id": str("The branch, or the worker that made it.")}, "agent_id"),
	}
}

// mergeIsolated says whether the turn's tools give org_merge for isolated writers (MergeToolSpec), not only for
// branches an earlier turn left (StoredMergeToolSpec).
func mergeIsolated(tools []monomind.ToolSpec) bool {
	for _, t := range tools {
		if t.Name == ToolMerge {
			return t.Description == MergeToolSpec().Description
		}
	}
	return false
}

// IsolatedLeadPrompt is added to the lead's prompt when its writers are
// isolated.
const IsolatedLeadPrompt = " Writers are isolated this turn: each writing worker (coding, qa, automation) gets its own git " +
	"worktree on its own branch, cut from the last commit (not your uncommitted edits), so writers run in parallel " +
	"and don't wait for a lease. After you read a writer's report, org_merge it to bring its branch into your working " +
	"tree. A conflict aborts the merge, leaves your tree as it was and lists the files: resolve it with an org_message " +
	"follow-up to the worker or by editing yourself. Commit your own edits first if a writer needs them or a merge " +
	"touches them. The writers' commits skip the repository's hooks, so run the project's checks after merging. " +
	"The worktrees sit in " + WorktreeDirName + "/ inside this folder until the turn ends: git ignores them, but " +
	"tools that don't read git's excludes (jest, some globs, file watchers) may see duplicate files there, so point " +
	"such tools away from it. Branches you don't merge are kept after the turn."

// initWriters sets up isolated writers when the setting asks for them, or
// journals why this turn keeps the write lease.
func (c *Conductor) initWriters() {
	if c.cfg.Writers != WritersIsolated {
		return
	}
	iso, err := newIsolation(c.ctx, c.cfg.Cwd, c.cfg.TurnID)
	if err != nil {
		c.cfg.Emit.Emit(chatevents.EventNotice, chatevents.NoticePayload{
			Code: NoticeWritersShared, Severity: chatevents.SeverityWarning,
			Message: "Writers share the folder under the write lease this turn: " + err.Error() + ".",
		})
		return
	}
	c.iso = iso
}

// Isolated reports whether this turn's writers get their own worktrees.
func (c *Conductor) Isolated() bool { return c.iso != nil }

// newIsolation checks that cwd is in a git repository with a commit to
// branch from, makes sure the worktree folder is excluded, and takes the
// turn's lock.
func newIsolation(ctx context.Context, cwd, turn string) (*isolation, error) {
	if !treeID.MatchString(turn) {
		return nil, fmt.Errorf("the turn id %q can't name a branch", turn)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New("git is not installed")
	}
	prefix, err := gitRun(ctx, cwd, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, errors.New("the chat folder is not in a git repository")
	}
	if _, err := gitRun(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return nil, errors.New("the repository has no commit to branch from yet")
	}
	base, err := safeBase(cwd)
	if err != nil {
		return nil, err
	}
	if err := excludeWorktrees(ctx, cwd); err != nil {
		return nil, err
	}
	turnDir := filepath.Join(base, turn)
	unlock, err := daemonhb.LockFile(filepath.Join(turnDir, turnLockName))
	if err != nil {
		return nil, fmt.Errorf("can't lock %s: %v", turnDir, err)
	}
	return &isolation{cwd: cwd, prefix: strings.TrimSpace(prefix), base: base, turnDir: turnDir, turn: turn, unlock: unlock}, nil
}

// safeBase is cwd's worktree folder, refused when it is anything but a
// plain folder inside cwd (a symlink could point removals elsewhere).
func safeBase(cwd string) (string, error) {
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", fmt.Errorf("the chat folder can't be resolved: %v", err)
	}
	base := filepath.Join(real, WorktreeDirName)
	if fi, err := os.Lstat(base); err == nil && !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", base)
	}
	return base, nil
}

// excludeWorktrees lists the worktree folder in the repository's
// info/exclude (once), so git never sees the worktrees as untracked files.
func excludeWorktrees(ctx context.Context, cwd string) error {
	p, err := gitRun(ctx, cwd, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("can't find the repository's exclude file: %v", err)
	}
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) { // relative to cwd
		p = filepath.Join(cwd, p)
	}
	const line = WorktreeDirName + "/"
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading %s: %v", p, err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("writing %s: %v", p, err)
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("writing %s: %v", p, err)
	}
	defer f.Close()
	sep := ""
	if len(b) > 0 && !bytes.HasSuffix(b, []byte("\n")) {
		sep = "\n"
	}
	_, err = f.WriteString(sep + "# mono-agent: isolated org writers (#230)\n" + line + "\n")
	return err
}

// branchName is the branch of a turn's worker.
func branchName(turn, worker string) string { return BranchPrefix + turn + "/" + worker }

// addWorktree gives a writing worker its own worktree and branch. When it
// can't, the worker keeps the write lease and the journal says why.
func (c *Conductor) addWorktree(w *worker) {
	if w.task != nil && w.task.verifier {
		c.addVerifierTree(w)
		return
	}
	if c.iso == nil || !writes(w.staff.Access) || !treeID.MatchString(w.id) {
		return
	}
	path := filepath.Join(c.iso.turnDir, w.id)
	branch := branchName(c.iso.turn, w.id)
	// A mission task's later run starts from the branch its earlier run left unmerged, not from HEAD, so a run that
	// was cut or refused is not redone from scratch (#1823).
	from, start := c.retryBranch(w), "HEAD"
	if from != "" {
		start = "refs/heads/" + from
	}
	err := refuseProgramConfig(c.ctx, c.iso.cwd)
	if err == nil {
		_, err = gitRun(c.ctx, c.iso.cwd, "worktree", "add", "--quiet", "-b", branch, path, start)
	}
	if isConfigRefusal(err) {
		c.cfg.Emit.Emit(chatevents.EventNotice, chatevents.NoticePayload{
			Code: NoticeGitConfigRefused, Severity: chatevents.SeverityWarning,
			Message: fmt.Sprintf("The repository's local git configuration names a program, so git was not run for %s (%v); it works in the chat folder instead.", w.id, err),
		})
		return
	}
	if err != nil {
		c.cfg.Emit.Emit(chatevents.EventNotice, chatevents.NoticePayload{
			Code: NoticeWritersShared, Severity: chatevents.SeverityWarning,
			Message: fmt.Sprintf("%s works in the chat folder under the write lease: its worktree could not be created (%v).", w.id, err),
		})
		return
	}
	base, _ := gitRun(c.ctx, path, "rev-parse", "--verify", "HEAD^{commit}")
	c.mu.Lock()
	w.worktree, w.branch = path, branch
	w.treeBase, w.treeFrom = strings.TrimSpace(base), from
	w.workDir = filepath.Join(path, filepath.FromSlash(c.iso.prefix))
	c.mu.Unlock()
}

// workDir is where w runs: its worktree, else the chat folder.
func (c *Conductor) workDir(w *worker) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if w.workDir != "" {
		return w.workDir
	}
	return c.cfg.Cwd
}

// worktreeRule is the part of w's prompt about its worktree, or "".
func (c *Conductor) worktreeRule(w *worker) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if w.branch == "" {
		return ""
	}
	cut := "cut from the last commit"
	if w.treeFrom != "" {
		cut = "cut from " + w.treeFrom + ", which holds what an earlier run of your task left: build on it, don't start over"
	}
	rule := "- You work alone in your own git worktree on branch " + w.branch + ", " + cut + ". " +
		"Edit files only there, stay on that branch, and don't push. Your changes are committed on it for you when " +
		"your run ends (also when it is cut short), and the lead merges your branch.\n"
	if w.task != nil && !w.task.verifier {
		rule += "- That commit is attached to your task as its evidence for you: you need not commit or attach it, and you " +
			"don't finish the task yourself. Your last message is your report; the task goes to review with it.\n"
	}
	return rule
}

// commitWorktree commits whatever w changed in its worktree during its
// run, and journals a failure.
func (c *Conductor) commitWorktree(w *worker) error {
	return c.commitWorktreeIn(context.WithoutCancel(c.ctx), w)
}

// commitWorktreeIn is commitWorktree in ctx: a merge's checkpoint step passes the context its git commands are
// placed in (doomsday_place.go), so the worker folder's commit starts inside the run's unit too.
func (c *Conductor) commitWorktreeIn(ctx context.Context, w *worker) error {
	c.mu.Lock()
	dir, branch, role, brief := w.worktree, w.branch, w.staff.Role, w.brief
	c.mu.Unlock()
	if dir == "" {
		return nil
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(brief), "\n")
	err := commitAll(ctx, dir, branch, fmt.Sprintf("%s (%s): %s", w.id, role, clipText(subject, 60)))
	if err != nil {
		c.cfg.Emit.Emit(chatevents.EventNotice, chatevents.NoticePayload{
			Code: NoticeCheckpointFailed, Severity: chatevents.SeverityWarning,
			Message: fmt.Sprintf("%s's changes could not be committed on %s: %v", w.id, branch, err),
		})
	}
	return err
}

// MergeResult is org_merge's result.
type MergeResult struct {
	AgentID string   `json:"agent_id"`
	Branch  string   `json:"branch"`
	Merged  bool     `json:"merged"`
	Commit  string   `json:"commit,omitempty"`
	Files   []string `json:"files_merged,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// Merge merges a finished writer's branch into the chat folder. A conflict
// aborts the merge (the tree is left as it was) and is returned as an
// error listing the conflicting files. Merges run one at a time, and a
// worker being merged can't take a follow-up. In a turn without isolated writers only a branch the
// mission's store holds is merged (StoredMergeOffered), by its branch or the worker id that made it.
func (c *Conductor) Merge(ctx context.Context, id string) (_ MergeResult, retErr error) {
	iso := c.iso
	if iso == nil {
		var err error
		if iso, err = c.storedMergeRepo(ctx); err != nil {
			return MergeResult{}, err
		}
	}
	c.mergeMu.Lock()
	defer c.mergeMu.Unlock()
	c.mu.Lock()
	var w *worker
	if c.iso != nil { // a worker of a turn without isolated writers has no branch of its own
		w = c.workers[id]
	}
	var stored *pendingBranch
	if w == nil {
		// A new Conductor (a later turn) has no worker in memory: the mission's store
		// still knows the branch the writer handed in.
		c.mu.Unlock()
		p, err := c.storedBranch(ctx, id)
		if err != nil {
			return MergeResult{}, err
		}
		stored = p
		c.mu.Lock()
	}
	switch {
	case stored != nil:
		if c.hasTaskWorkerLocked(stored.task) {
			c.mu.Unlock()
			return MergeResult{}, fmt.Errorf("%s is still working; org_wait for it first", id)
		}
	case w == nil:
		c.mu.Unlock()
		return MergeResult{}, fmt.Errorf("no worker %q", id)
	case w.branch == "":
		c.mu.Unlock()
		return MergeResult{}, fmt.Errorf("%s has no branch of its own: it edited the chat folder directly", id)
	case running(w.status):
		c.mu.Unlock()
		return MergeResult{}, fmt.Errorf("%s is still working; org_wait for it first", id)
	}
	var branch string
	if stored != nil {
		branch = stored.branch
		if !validBranch(branch) { // a store-sourced ref goes to git only in the shape of our own branches
			c.mu.Unlock()
			return MergeResult{}, fmt.Errorf("the stored branch %q of %s is not one of ours (monoagent/<turn>/<worker>): nothing was merged", boundText(branch, 80), id)
		}
	} else {
		branch = w.branch
		w.merging = true // claimed with the running check: no follow-up starts now
	}
	// The merge writes the chat folder, so it takes the write lease like any
	// edit there (the lead's own edits, an unconfined researcher).
	holds := c.leadHolds
	c.mu.Unlock()
	defer func() {
		if w != nil {
			c.mu.Lock()
			w.merging = false
			c.mu.Unlock()
		}
	}()
	// Under a run's gate the merge is a begun operation of four steps (doomsday_merge.go); a merge
	// that has not begun is refused here, before the write lease or any git command.
	mo, err := c.beginMerge(ctx, repoTop(iso), branch, id)
	if err != nil {
		return MergeResult{}, err
	}
	defer mo.end(ctx, &retErr)
	ctx = mo.placed(ctx)
	if !holds {
		if !c.write.tryAcquire() {
			c.mu.Lock()
			writers := c.writersLocked()
			c.mu.Unlock()
			return MergeResult{}, fmt.Errorf("%s holds the write lease on the chat folder; org_wait for it, then merge", strings.Join(writers, ", "))
		}
		defer c.write.release()
	}
	// From here git runs to the end even if the turn is stopped (gitTimeout
	// still bounds each command): a merge killed halfway leaves
	// .git/index.lock and a half-updated tree that `merge --abort` can't fix.
	ctx = context.WithoutCancel(ctx)
	res := MergeResult{AgentID: id, Branch: branch}
	if err := mo.run(MergeStepCheckpoint, func() error {
		if stored != nil {
			if _, err := gitRun(ctx, iso.cwd, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
				return fmt.Errorf("the branch %s of %s no longer exists in the repository, so nothing was merged", branch, id)
			}
		} else if err := c.commitWorktreeIn(ctx, w); err != nil {
			return fmt.Errorf("%s's latest changes could not be committed on %s, so nothing was merged: %v", id, branch, err)
		}
		return nil
	}); err != nil {
		return res, err
	}
	var before, target, targetTip string
	target = "refs/heads/" + branch
	if err := mo.run(MergeStepPin, func() error {
		if err := refuseProgramConfig(ctx, iso.cwd); err != nil {
			return fmt.Errorf("%s was not merged: %v", branch, err)
		}
		if op := inProgressGitOp(ctx, iso.cwd); op != "" {
			return fmt.Errorf("cannot merge %s: %s is already in progress in the chat folder; finish or abort it first", branch, op)
		}
		before, _ = gitRun(ctx, iso.cwd, "rev-parse", "HEAD")
		tip, err := gitRun(ctx, iso.cwd, "rev-parse", "--verify", "refs/heads/"+branch)
		if err != nil {
			return fmt.Errorf("the branch %s could not be pinned, so nothing was merged: %v", branch, err)
		}
		targetTip = strings.TrimSpace(tip)
		if mo == nil {
			return nil
		}
		target = targetTip // the pinned tip, not the branch name
		return mo.pin(ctx, strings.TrimSpace(before), target, branch, repoFingerprint(ctx, repoTop(iso)))
	}); err != nil {
		return res, err
	}
	msg := fmt.Sprintf("Merge %s (%s)", branch, id)
	if err := mo.run(MergeStepMerge, func() error {
		_, err := gitRun(ctx, iso.cwd, withIdentity(ctx, iso.cwd, "-c", "commit.gpgsign=false", "-c", "merge.verifySignatures=false", "merge", "--no-ff", "--no-edit", "-m", msg, target)...)
		if err == nil {
			return nil
		}
		out, _ := gitRun(ctx, iso.cwd, "diff", "--name-only", "--diff-filter=U")
		conflicts := strings.Fields(out)
		aborted := false
		if mh, merging := gitRun(ctx, iso.cwd, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); merging == nil && targetTip != "" && strings.TrimSpace(mh) == targetTip {
			aerr := refuseProgramConfig(ctx, iso.cwd)
			if aerr == nil {
				_, aerr = gitRun(ctx, iso.cwd, "merge", "--abort") // the step's own undo: never a new step
			}
			mo.aborted(aerr == nil)
			if aerr != nil {
				return fmt.Errorf("merging %s failed and the merge could not be aborted (%v); run `git merge --abort` in the chat folder", branch, aerr)
			}
			aborted = true
		}
		if aborted && len(conflicts) > 0 {
			return fmt.Errorf("merging %s conflicts in %d file(s): %s. The merge was aborted and your working tree is as it was; "+
				"send %s a follow-up to rebase onto your changes, or resolve it yourself", branch, len(conflicts), strings.Join(conflicts, ", "), id)
		}
		return fmt.Errorf("merging %s failed: %v", branch, err)
	}); err != nil {
		return res, err
	}
	err = mo.run(MergeStepRecord, func() error {
		after, _ := gitRun(ctx, iso.cwd, "rev-parse", "HEAD")
		res.Merged = true
		if stored != nil {
			c.recordMerge(ctx, nil, stored, id)
		} else {
			c.mu.Lock()
			w.merged = true
			c.mu.Unlock()
			c.recordMerge(ctx, w, nil, id)
		}
		if strings.TrimSpace(before) == strings.TrimSpace(after) {
			res.Note = "already up to date: the branch has nothing your tree doesn't"
			return nil
		}
		res.Commit = strings.TrimSpace(after)
		files, _ := gitRun(ctx, iso.cwd, "diff", "--name-only", strings.TrimSpace(before), res.Commit)
		res.Files = strings.Fields(files)
		res.Note = "the worker's commits skipped the repository's hooks; run the project's checks"
		return nil
	})
	return res, err
}

// inProgressGitOp reports a git operation already in progress in cwd (merge,
// cherry-pick, revert, or rebase), or "" if none is detected.
func inProgressGitOp(ctx context.Context, cwd string) string {
	for _, ref := range []struct{ name, label string }{
		{"MERGE_HEAD", "a merge"},
		{"CHERRY_PICK_HEAD", "a cherry-pick"},
		{"REVERT_HEAD", "a revert"},
	} {
		if _, err := gitRun(ctx, cwd, "rev-parse", "--verify", "--quiet", ref.name); err == nil {
			return ref.label
		}
	}
	for _, dir := range []string{"rebase-merge", "rebase-apply"} {
		p, err := gitRun(ctx, cwd, "rev-parse", "--git-path", dir)
		if err != nil {
			continue
		}
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if _, err := os.Stat(p); err == nil {
			return "a rebase"
		}
	}
	return ""
}
