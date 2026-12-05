package dynorg

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/tasks"
)

// pendingBranch is a writer branch the store holds a "branch" (or "attempt") artifact for and
// no later "merge" artifact.
type pendingBranch struct {
	task    int64
	branch  string
	worker  string // the worker id the artifact's note names
	attempt bool   // the branch of a run that did not succeed (an attempt artifact)
}

// pendingBranches lists the unmerged writer branches of a session, read from the store (so
// any Conductor sees the same list). Only the newest branch of a task counts. With
// settledOnly it skips tasks that are not done or verified. The branch of a run that did not
// succeed (an attempt) counts only while its task is not settled: a task done or verified
// after it was finished without it (#1862).
func (c *Conductor) pendingBranches(ctx context.Context, mc *MissionRun, sid int64, all []tasks.Task, settledOnly bool) []pendingBranch {
	var out []pendingBranch
	for _, t := range all {
		if t.Kind == tasks.KindEpic || (settledOnly && !settled(t)) {
			continue
		}
		d, err := mc.Store.SessionTask(ctx, mc.ProfileID, sid, t.ID, missionActor())
		if err != nil {
			continue
		}
		branch := unmergedBranch(d)
		if branch == nil || (branch.Kind == tasks.ArtifactAttempt && settled(d.Task)) {
			continue
		}
		out = append(out, pendingBranch{task: t.ID, branch: branch.Ref, worker: branchWorker(branch.Note), attempt: branch.Kind == tasks.ArtifactAttempt})
	}
	return out
}

// StoredMergeOffered says whether a turn without isolated writers still gets org_merge: a writer branch an earlier turn
// handed back is unmerged. Such a branch holds back the tasks that depend on its task (#1824) and keeps mission_finish
// open, and only org_merge brings it into the chat folder, so the lead gets the tool for it (#1862). An attempt never
// needs it: it holds nothing back once its task is settled. It is read once, when the turn's tools are made; a turn
// without isolated writers records no new branch.
func (c *Conductor) StoredMergeOffered(ctx context.Context) bool {
	if c.iso != nil {
		return false // the turn has org_merge already
	}
	mc, err := c.missions()
	if err != nil {
		return false
	}
	sid, err := c.sessionOf(ctx, mc, 0)
	if err != nil {
		return false
	}
	plan, err := mc.Store.PlanOfSession(ctx, mc.ProfileID, sid, missionActor())
	if err != nil {
		return false
	}
	for _, p := range c.pendingBranches(ctx, mc, sid, plan.Tasks, false) {
		if !p.attempt {
			return true
		}
	}
	return false
}

// storedBranch finds the unmerged branch org_merge's agent_id names, for a Conductor that
// holds no such worker: the id is the writer's worker id or its branch. Several matches
// (worker ids repeat from turn to turn) are refused with the branches listed.
func (c *Conductor) storedBranch(ctx context.Context, id string) (*pendingBranch, error) {
	mc, err := c.missions()
	if err != nil {
		return nil, fmt.Errorf("no worker %q", id)
	}
	sid, err := c.sessionOf(ctx, mc, 0)
	if err != nil {
		return nil, fmt.Errorf("no worker %q", id)
	}
	plan, err := mc.Store.PlanOfSession(ctx, mc.ProfileID, sid, missionActor())
	if err != nil {
		return nil, fmt.Errorf("no worker %q: %v", id, err)
	}
	var match []pendingBranch
	for _, p := range c.pendingBranches(ctx, mc, sid, plan.Tasks, false) {
		if p.worker == id || p.branch == id {
			match = append(match, p)
		}
	}
	switch len(match) {
	case 0:
		return nil, fmt.Errorf("no worker %q, and the mission has no unmerged branch of it", id)
	case 1:
		return &match[0], nil
	}
	var names []string
	for _, p := range match {
		names = append(names, p.branch)
	}
	return nil, fmt.Errorf("%q matches several unmerged branches (%s): give the branch as agent_id", id, strings.Join(names, ", "))
}

// storedMergeRepo is where org_merge merges in a turn without isolated writers: the chat folder and its place in
// the repository, which is all Merge reads of an isolation (no worktree folder, no turn lock). Only a mission has
// stored branches to merge.
func (c *Conductor) storedMergeRepo(ctx context.Context) (*isolation, error) {
	if _, err := c.missions(); err != nil {
		return nil, fmt.Errorf("writers are not isolated this turn, so there is nothing to merge: they edit the chat folder directly")
	}
	prefix, err := gitRun(ctx, c.cfg.Cwd, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("the chat folder is not in a git repository, so there is nothing to merge")
	}
	return &isolation{cwd: c.cfg.Cwd, prefix: strings.TrimSpace(prefix)}, nil
}

// hasTaskWorkerLocked is taskWorker for a caller that holds c.mu.
func (c *Conductor) hasTaskWorkerLocked(taskID int64) bool {
	for _, id := range c.order {
		if w := c.workers[id]; w != nil && w.task != nil && w.task.task.ID == taskID && running(w.status) {
			return true
		}
	}
	return false
}

// unmergedDependency is why a task waits for the branch of a task it depends on ("" = it does not). An isolated
// writer's work reaches the chat folder only when the lead merges its branch, and every worktree is cut from the chat
// folder's last commit, so a dependent started before that merge would work on a tree without the work it depends on
// (#1824). The lead merges (org_merge); nothing is merged for it. Read from the store, so a branch of an earlier turn
// counts too.
func (c *Conductor) unmergedDependency(ctx context.Context, mc *MissionRun, sid int64, deps []int64) string {
	if len(deps) == 0 {
		return ""
	}
	of := make([]tasks.Task, len(deps)) // pendingBranches reads each task's artifacts by its id
	for i, id := range deps {
		of[i] = tasks.Task{ID: id}
	}
	var waits []string
	for _, p := range c.pendingBranches(ctx, mc, sid, of, false) {
		waits = append(waits, fmt.Sprintf("merge task #%d first (org_merge with agent_id %s)", p.task, p.branch))
	}
	if len(waits) == 0 {
		return ""
	}
	return "its dependencies' work is not in the chat folder yet: " + strings.Join(waits, "; ")
}
