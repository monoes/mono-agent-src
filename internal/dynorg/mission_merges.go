package dynorg

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/tasks"
)

// Writer branches a mission has not merged yet are kept in the task store, not in the
// Conductor: when an isolated writer's run leaves commits on its branch, or hands its task to
// review, a "branch" artifact (ref = the branch) is attached to the task, and org_merge attaches a "merge" artifact with the same ref
// once the branch is in. A run that did not hand its task back leaves an "attempt" artifact instead (#1862). mission_finish's merges_remaining is computed from them, so a
// restarted lead lists the same branches. Only the operator's process writes either kind (the
// store refuses an agent), so a worker cannot mark its own branch merged.

// recordCheckpoint records, right after the host committed an isolated writer's worktree, what the run left on its
// branch, whatever the run's outcome (#1823): the branch, so the work outlives a run that failed, was cut or was
// refused for want of evidence (a later run starts from it), and the run's new commits (treeBase..branch, the newest
// few) as commit artifacts, the evidence the gate asks of a code task. A run that handed its task back records its
// branch even with no new commit, as before. The branch of a run that did not hand its task back is recorded as an
// attempt, not as a branch to merge: a dependent and mission_finish wait for it only while its task is not settled
// (#1862).
func (c *Conductor) recordCheckpoint(ctx context.Context, mc *MissionRun, w *worker, handedBack bool) {
	b := w.task
	c.mu.Lock()
	branch, base := w.branch, w.treeBase
	c.mu.Unlock()
	if b == nil || b.verifier || branch == "" {
		return
	}
	var commits []string
	if c.iso != nil && base != "" {
		out, err := gitRun(ctx, c.iso.cwd, "rev-list", "--no-merges", "--reverse", fmt.Sprintf("--max-count=%d", maxCheckpointCommits), base+"..refs/heads/"+branch)
		if err == nil {
			commits = strings.Fields(out)
		}
	}
	if len(commits) == 0 && !handedBack {
		return // the run left nothing on its branch
	}
	d, err := mc.Store.SessionTask(ctx, mc.ProfileID, b.session, b.task.ID, missionActor())
	if err != nil {
		c.notice("mission.artifact", fmt.Sprintf("Task #%d: the work of %s on %s could not be recorded: %v", b.task.ID, w.id, branch, err), chatevents.SeverityWarning)
		return
	}
	kind := tasks.ArtifactAttempt
	if handedBack {
		kind = tasks.ArtifactBranch
	}
	// a follow-up run on the same branch that succeeds after one that did not records it again, as a branch
	if a := unmergedBranch(d); a == nil || a.Ref != branch || a.Kind != kind {
		c.recordBranch(ctx, mc, w, kind)
	}
	held := map[string]bool{}
	for _, a := range d.Artifacts {
		if a.Kind == tasks.ArtifactCommit {
			held[strings.ToLower(a.Ref)] = true
		}
	}
	for _, id := range commits {
		if held[strings.ToLower(id)] {
			continue
		}
		art := tasks.ArtifactInput{Kind: tasks.ArtifactCommit, Ref: id, Note: fmt.Sprintf("committed on %s for worker %s", branch, w.id)}
		if _, err := mc.Store.AddArtifact(ctx, mc.ProfileID, b.session, b.task.ID, art, hostActor()); err != nil {
			c.notice("mission.artifact", fmt.Sprintf("Task #%d: the commit %s of %s could not be attached: %v", b.task.ID, boundText(id, 12), w.id, err), chatevents.SeverityWarning)
		}
	}
}

// maxCheckpointCommits is how many of a run's newest commits recordCheckpoint attaches (the evidence gate examines the
// newest five of a task).
const maxCheckpointCommits = 5

// recordBranch records w's branch as an artifact of kind (tasks.ArtifactBranch or tasks.ArtifactAttempt).
func (c *Conductor) recordBranch(ctx context.Context, mc *MissionRun, w *worker, kind string) {
	b := w.task
	c.mu.Lock()
	branch, tree := w.branch, w.worktree
	c.mu.Unlock()
	if b == nil || b.verifier || branch == "" {
		return
	}
	art := tasks.ArtifactInput{Kind: kind, Ref: branch, Note: fmt.Sprintf("worker %s, worktree %s", w.id, tree)}
	if _, err := mc.Store.AddArtifact(ctx, mc.ProfileID, b.session, b.task.ID, art, hostActor()); err != nil {
		c.notice("mission.artifact", fmt.Sprintf("Task #%d: the branch %s of %s could not be recorded: %v", b.task.ID, branch, w.id, err), chatevents.SeverityWarning)
	}
}

// retryBranch is the branch a mission task's earlier run left unmerged, for its next worktree to start from: valid,
// still in the repository. "" means HEAD.
func (c *Conductor) retryBranch(w *worker) string {
	mc, err := c.missions()
	if err != nil || w.task == nil || w.task.verifier || c.iso == nil {
		return ""
	}
	d, err := mc.Store.SessionTask(c.ctx, mc.ProfileID, w.task.session, w.task.task.ID, missionActor())
	if err != nil {
		return ""
	}
	a := unmergedBranch(d)
	if a == nil || !validBranch(a.Ref) {
		return ""
	}
	if _, err := gitRun(c.ctx, c.iso.cwd, "rev-parse", "--verify", "--quiet", "refs/heads/"+a.Ref); err != nil {
		return ""
	}
	return a.Ref
}

// recordMerge notes in the store that org_merge brought a writer's branch in: of the worker
// (w), or, for a Conductor that holds no worker, of the stored branch (stored).
func (c *Conductor) recordMerge(ctx context.Context, w *worker, stored *pendingBranch, from string) {
	mc, err := c.missions()
	if err != nil {
		return
	}
	var session, task int64
	var branch string
	switch {
	case stored != nil:
		sid, err := c.sessionOf(ctx, mc, 0)
		if err != nil {
			return
		}
		session, task, branch = sid, stored.task, stored.branch
	case w != nil && w.task != nil && !w.task.verifier:
		c.mu.Lock()
		branch = w.branch
		c.mu.Unlock()
		session, task = w.task.session, w.task.task.ID
	default:
		return
	}
	// A settled integration task checked the tree before this merge. Requeue it
	// before marking the branch merged, so mission_finish cannot close on a
	// verdict about an older tree. Failure leaves the pending merge intact.
	plan, err := mc.Store.PlanOfSession(ctx, mc.ProfileID, session, missionActor())
	if err != nil {
		c.notice("mission.integration", fmt.Sprintf("The merge of %s could not invalidate the integration checks: %v", branch, err), chatevents.SeverityWarning)
		return
	}
	for _, t := range plan.Tasks {
		if !isIntegration(t) || (t.Status != tasks.StatusInProgress && t.Status != tasks.StatusReview && t.Status != tasks.StatusDone) {
			continue
		}
		if _, err := mc.Store.Move(ctx, mc.ProfileID, t.ID, tasks.StatusReady, tasks.Placement{}, operatorActor()); err != nil {
			c.notice("mission.integration", fmt.Sprintf("Task #%d must check the merged tree, but could not be requeued: %v", t.ID, err), chatevents.SeverityWarning)
			return
		}
		_, _ = mc.Store.SessionComment(ctx, mc.ProfileID, session, t.ID, "A writer branch was merged after this integration check started: run and verify the checks again on the merged tree.", missionActor())
	}
	art := tasks.ArtifactInput{Kind: tasks.ArtifactMerge, Ref: branch, Note: "merged by org_merge from " + from}
	if _, err := mc.Store.AddArtifact(ctx, mc.ProfileID, session, task, art, hostActor()); err != nil {
		c.notice("mission.artifact", fmt.Sprintf("Task #%d: the merge of %s could not be recorded: %v", task, branch, err), chatevents.SeverityWarning)
	}
}

// mergesRemaining lists the writer branches of settled tasks that org_merge has not brought
// in, read from the store. Only the branch of the run that handed the task to review (the
// latest) counts: an earlier run's branch was sent back with its failure and is not merged.
func (c *Conductor) mergesRemaining(ctx context.Context, mc *MissionRun, sid int64, all []tasks.Task) []string {
	var out []string
	for _, p := range c.pendingBranches(ctx, mc, sid, all, true) {
		out = append(out, fmt.Sprintf("%s (%s, task #%d)", p.worker, p.branch, p.task))
	}
	return out
}

// branchWorker is the worker id a branch artifact's note names ("worker w3, worktree ...").
func branchWorker(note string) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(note, "worker "), ",")
	return strings.TrimSpace(id)
}
