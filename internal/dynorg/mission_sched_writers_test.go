package dynorg

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
	"github.com/monoes/mono-agent/internal/tasks/gitevidence"
)

// A task started as often as one task may be is blocked for the operator, who is told, instead of staying Ready with
// nobody starting it (#1825). Moving it unblocks it for another round.
func TestMissionTaskAtTheStartLimitIsBlockedAndThePersonIsTold(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.mc.MaxAttempts = 1000
	r.mc.MaxSpawnsPerTask = 1000
	a := r.add(spec{title: "a"})
	r.approve()
	r.ex.fail[a.ID] = 1000
	for i := 0; i < maxStartsPerTask; i++ {
		c := r.conductor(Limits{MaxAgents: 20, MaxConcurrent: 5}) // every turn is a new Conductor
		if err := r.spawnTask(c, a.ID); err != nil {
			t.Fatalf("start %d: %v", i+1, err)
		}
		r.reclaim(c, a.ID)
	}
	res := r.next(r.c)
	if len(res.Started) != 0 {
		t.Fatalf("a task at the start limit started: %+v", res)
	}
	tk := r.task(a.ID)
	if !tk.Blocked || tk.Status != tasks.StatusReady {
		t.Fatalf("the task at the start limit is not blocked: %+v (waiting %+v)", tk, res.Waiting)
	}
	if n := countNotices(r.em, "mission.start_limit"); n != 1 {
		t.Fatalf("the person was told %d times", n)
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	if !slices.ContainsFunc(d.Events, func(e tasks.Event) bool { return e.Kind == "blocked" && strings.HasPrefix(e.Note, startLimitNote) }) {
		t.Fatalf("no blocked event with the reason: %+v", d.Events)
	}
	// the operator moves it: unblocked, it gets another round
	if _, err := r.store.Move(tbg, "default", a.ID, tasks.StatusReady, tasks.Placement{Top: true}, operator); err != nil {
		t.Fatal(err)
	}
	if r.task(a.ID).Blocked {
		t.Fatal("the move did not unblock it")
	}
	if err := r.spawnTask(r.c, a.ID); err != nil {
		t.Fatalf("an unblocked task did not start again: %v", err)
	}
}

// With isolated writers a dependent task waits until the lead merged the branch of the task it depends on, with a
// reason that says so; it starts once the merge is recorded (#1824).
func TestMissionDependentWaitsForItsDependencysBranchToBeMerged(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	b := r.add(spec{title: "b", files: "b.go", deps: []int64{a.ID}})
	r.approve()
	r.verdicts(func(int64) (bool, string) { return true, "ok" })
	w := r.isolatedWriter(a, "monoagent/t1/w1")
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	r.verified(a.ID)
	eventually(t, "a's verifier to end", func() bool { return r.c.taskWorker(a.ID) == nil })

	res := r.next(r.c)
	if slices.Contains(r.startedIDs(res), b.ID) {
		t.Fatalf("b started before a's branch was merged: %+v", res)
	}
	if why := r.waitingReason(res, b.ID); !strings.Contains(why, "merge task #") || !strings.Contains(why, "monoagent/t1/w1") {
		t.Fatalf("b's waiting reason: %q", why)
	}
	if err := r.spawnTask(r.c, b.ID); err == nil || !strings.Contains(err.Error(), "merge task #") {
		t.Fatalf("org_spawn of b before the merge: %v", err)
	}
	r.c.recordMerge(tbg, w, nil, w.id)
	if res := r.next(r.c); !slices.Contains(r.startedIDs(res), b.ID) {
		t.Fatalf("b did not start after the merge: %+v", res)
	}
}

// mission_next starts the first verifier of a task handed back to review, without the lead calling mission_verify
// (#1826); a task whose verifier already ran is left to the retry rule.
func TestMissionNextStartsTheFirstVerifier(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	hold := make(chan struct{})
	r.verdicts(func(int64) (bool, string) { <-hold; return true, "ok" })
	r.next(r.c)
	r.ex.release(a.ID)
	r.waitStatus(a.ID, tasks.StatusReview)
	eventually(t, "the worker to end", func() bool { return r.c.taskWorker(a.ID) == nil })
	if r.c.verifierLive(a.ID) {
		t.Fatal("a verifier runs before mission_next")
	}
	res := r.next(r.c)
	if !r.c.verifierLive(a.ID) || !strings.Contains(res.Note, "verifier started") {
		t.Fatalf("mission_next did not start the first verifier: %+v", res)
	}
	// a second pass while it runs starts no other
	r.next(r.c)
	close(hold)
	r.verified(a.ID)
	eventually(t, "the verifier to end", func() bool { return !r.c.verifierLive(a.ID) })
	vruns := func() int { r.ex.mu.Lock(); defer r.ex.mu.Unlock(); return len(r.ex.vruns[a.ID]) }
	if runs := vruns(); runs != 1 {
		t.Fatalf("verifier runs: %d", runs)
	}
	r.next(r.c)
	time.Sleep(20 * time.Millisecond)
	if runs := vruns(); runs != 1 {
		t.Fatalf("a verified task got another verifier: %d runs", runs)
	}
}

// writeInWorktree makes every run of task id's worker on c write text to file in its worktree, after it notes what
// the file held when the run began.
func (r *missionRig) writeInWorktree(c *Conductor, id int64, file string, text func(run int) string) (seen func() []string) {
	var mu sync.Mutex
	var found []string
	run := 0
	r.ex.onRun = func(ctx context.Context, task int64, on func(monomind.Event)) {
		if task != id {
			return
		}
		w := c.taskWorker(task)
		c.mu.Lock()
		dir := w.workDir
		c.mu.Unlock()
		p := filepath.Join(dir, file)
		mu.Lock()
		before, _ := os.ReadFile(p)
		found = append(found, string(before))
		run++
		n := run
		mu.Unlock()
		if err := os.WriteFile(p, []byte(text(n)), 0o644); err != nil {
			r.t.Error(err)
		}
	}
	return func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(found) }
}

// An isolated writer that does not commit or attach anything itself still hands its code task to review: the host's
// commit of its worktree is attached as the evidence the gate asks for (#1823).
func TestMissionIsolatedWritersHandBackCarriesTheHostsCommit(t *testing.T) {
	repo := newRepo(t)
	r := newRig(t, rigOpts{})
	r.store.SetEvidenceChecker(gitevidence.Checker(repo))
	a := r.add(spec{title: "a", files: "a.txt", noEvidence: true})
	r.approve()
	c := r.isolatedConductor(repo, "t1")
	r.writeInWorktree(c, a.ID, "a.txt", func(int) string { return "the work\n" })
	if res := r.next(c); !slices.Contains(r.startedIDs(res), a.ID) {
		t.Fatalf("a did not start: %+v", res)
	}
	eventually(t, "the run to start", func() bool { return r.ex.runCount(a.ID) > 0 })
	r.ex.mu.Lock()
	brief := r.ex.prompts[a.ID]
	r.ex.mu.Unlock()
	if !strings.Contains(brief, "attached for you") || strings.Contains(brief, "task finish") {
		t.Fatalf("the brief does not say what the isolated writer's evidence is:\n%s", brief)
	}
	r.ex.release(a.ID)
	eventually(t, "the worker to end", func() bool { return c.taskWorker(a.ID) == nil })
	if got := r.task(a.ID); got.Status != tasks.StatusReview {
		d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
		t.Fatalf("the hand-back was refused: %+v\n%+v", got, d.Events)
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	var commit, branch string
	for _, art := range d.Artifacts {
		switch art.Kind {
		case tasks.ArtifactCommit:
			commit = art.Ref
		case tasks.ArtifactBranch:
			branch = art.Ref
		}
	}
	if branch == "" || commit == "" || gitT(t, repo, "rev-parse", "refs/heads/"+branch) != commit {
		t.Fatalf("the branch %q and its commit %q are not recorded: %+v", branch, commit, d.Artifacts)
	}
}

// A run that ends without handing its task back (here it fails) keeps its work: the branch and its commit are
// recorded at once, and the task's next run starts from that branch instead of the last commit (#1823).
func TestMissionIsolatedWritersCutRunKeepsItsWorkForTheNextRun(t *testing.T) {
	repo := newRepo(t)
	r := newRig(t, rigOpts{})
	r.store.SetEvidenceChecker(gitevidence.Checker(repo))
	a := r.add(spec{title: "a", files: "a.txt", noEvidence: true})
	r.approve()
	c := r.isolatedConductor(repo, "t1")
	seen := r.writeInWorktree(c, a.ID, "a.txt", func(n int) string { return fmt.Sprintf("run %d\n", n) })
	r.ex.fail[a.ID] = 1 // the first run fails after it wrote
	r.next(c)
	eventually(t, "the first run to end", func() bool { return c.taskWorker(a.ID) == nil })
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	first := unmergedBranch(d)
	if first == nil {
		t.Fatalf("a failed run's branch was not recorded: %+v", d.Artifacts)
	}
	if !slices.ContainsFunc(d.Artifacts, func(art tasks.Artifact) bool { return art.Kind == tasks.ArtifactCommit }) {
		t.Fatalf("a failed run's commit was not recorded: %+v", d.Artifacts)
	}
	r.reclaim(c, a.ID)
	if res := r.next(c); !slices.Contains(r.startedIDs(res), a.ID) {
		t.Fatalf("the retry did not start: %+v", res)
	}
	r.ex.release(a.ID)
	eventually(t, "the retry to end", func() bool { return c.taskWorker(a.ID) == nil })
	if got := seen(); len(got) != 2 || got[1] != "run 1\n" {
		t.Fatalf("the retry did not start from the first run's work: %q", got)
	}
	if got := r.task(a.ID); got.Status != tasks.StatusReview {
		t.Fatalf("the retry's hand-back: %+v", got)
	}
	d, _ = r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	last := unmergedBranch(d)
	if last == nil || last.Ref == first.Ref || gitT(t, repo, "merge-base", "--is-ancestor", "refs/heads/"+first.Ref, "refs/heads/"+last.Ref) != "" {
		t.Fatalf("the retry's branch %+v does not hold the first run's %s", last, first.Ref)
	}
	if first.Kind != tasks.ArtifactAttempt || last.Kind != tasks.ArtifactBranch {
		t.Fatalf("the failed run's branch is a %s and the handed-back run's a %s: want attempt, then branch", first.Kind, last.Kind)
	}
}

// A run that finished but whose hand-back the evidence gate refused did not succeed either: its branch is recorded again as
// an attempt, which the next run starts from and which holds nothing back once the task is settled without it (#1862).
func TestMissionARunRefusedForWantOfEvidenceLeavesAnAttempt(t *testing.T) {
	repo := newRepo(t)
	r := newRig(t, rigOpts{})
	r.store.SetEvidenceChecker(gitevidence.Checker(repo))
	a := r.add(spec{title: "a", files: "a.txt", noEvidence: true})
	r.approve()
	c := r.isolatedConductor(repo, "t1")
	r.writeInWorktree(c, a.ID, "other.txt", func(int) string { return "not the declared file\n" })
	r.next(c)
	eventually(t, "the run to start", func() bool { return r.ex.runCount(a.ID) > 0 })
	r.ex.release(a.ID)
	eventually(t, "the run to end", func() bool { return c.taskWorker(a.ID) == nil })
	if got := r.task(a.ID); got.Status == tasks.StatusReview {
		t.Fatalf("the hand-back without evidence was taken: %+v", got)
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	if att := unmergedBranch(d); att == nil || att.Kind != tasks.ArtifactAttempt {
		t.Fatalf("the refused run's branch is not the newest record, as an attempt: %+v", d.Artifacts)
	}
	r.reclaim(c, a.ID)
	if _, err := r.store.Move(tbg, "default", a.ID, tasks.StatusDone, tasks.Placement{}, operator); err != nil {
		t.Fatal(err)
	}
	plan, _ := r.store.PlanOfSession(tbg, "default", r.sid, operator)
	if got := c.mergesRemaining(tbg, r.mc, r.sid, plan.Tasks); len(got) != 0 {
		t.Fatalf("mission_finish waits for the refused run's branch: %v", got)
	}
}

// A writer whose worktree could not be made works in the chat folder under the write lease: its brief is the shared
// folder's, which tells it to commit, attach and finish itself, not that the host does it on its branch (#1862).
func TestMissionWriterWithoutItsWorktreeGetsTheSharedFolderBrief(t *testing.T) {
	repo := newRepo(t)
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.txt", noEvidence: true})
	r.approve()
	c := r.isolatedConductor(repo, "t1")
	gitT(t, repo, "branch", "monoagent/t1/w1") // the worker's branch name is taken, so its worktree cannot be made
	if res := r.next(c); !slices.Contains(r.startedIDs(res), a.ID) {
		t.Fatalf("a did not start: %+v", res)
	}
	eventually(t, "the run to start", func() bool { return r.ex.runCount(a.ID) > 0 })
	w := c.taskWorker(a.ID)
	c.mu.Lock()
	branch, brief := w.branch, w.brief
	c.mu.Unlock()
	r.ex.mu.Lock()
	prompt := r.ex.prompts[a.ID]
	r.ex.mu.Unlock()
	r.ex.release(a.ID)
	if branch != "" {
		t.Fatalf("the worker has a worktree on %s: the test's premise does not hold", branch)
	}
	for what, text := range map[string]string{"the run's prompt": prompt, "the worker's brief": brief} {
		if strings.Contains(text, "attached for you") || !strings.Contains(text, "task finish") {
			t.Errorf("%s says the host commits for a worker without a worktree:\n%s", what, text)
		}
	}
}

// The branch of a run that did not succeed is kept for the task's next run (#1823), but under a kind of its own: once the
// task is done without it, it holds back no dependent and is no merge mission_finish waits for (#1862).
func TestMissionAFailedRunsBranchDoesNotGateOnceTheTaskIsDoneWithoutIt(t *testing.T) {
	repo := newRepo(t)
	r := newRig(t, rigOpts{})
	r.store.SetEvidenceChecker(gitevidence.Checker(repo))
	a := r.add(spec{title: "a", files: "a.txt", noEvidence: true})
	b := r.add(spec{title: "b", deps: []int64{a.ID}})
	r.approve()
	c := r.isolatedConductor(repo, "t1")
	r.writeInWorktree(c, a.ID, "a.txt", func(n int) string { return fmt.Sprintf("run %d\n", n) })
	r.ex.fail[a.ID] = 1 // the run fails after it wrote
	r.next(c)
	eventually(t, "the run to end", func() bool { return c.taskWorker(a.ID) == nil })
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	if att := unmergedBranch(d); att == nil || att.Kind != tasks.ArtifactAttempt || att.Actor != "host" {
		t.Fatalf("the failed run's branch is not recorded as an attempt by the host: %+v", d.Artifacts)
	}
	if slices.ContainsFunc(d.Artifacts, func(art tasks.Artifact) bool { return art.Kind == tasks.ArtifactBranch }) {
		t.Fatalf("the failed run's branch is recorded as one to merge: %+v", d.Artifacts)
	}
	r.reclaim(c, a.ID)
	// the operator finishes the task without the failed run's work
	if _, err := r.store.Move(tbg, "default", a.ID, tasks.StatusDone, tasks.Placement{}, operator); err != nil {
		t.Fatal(err)
	}
	plan, _ := r.store.PlanOfSession(tbg, "default", r.sid, operator)
	if got := c.mergesRemaining(tbg, r.mc, r.sid, plan.Tasks); len(got) != 0 {
		t.Fatalf("mission_finish waits for the failed run's branch: %v", got)
	}
	if res := r.next(c); !slices.Contains(r.startedIDs(res), b.ID) {
		t.Fatalf("b waits for the failed run's branch: %q", r.waitingReason(res, b.ID))
	}
}
