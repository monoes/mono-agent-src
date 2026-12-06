package dynorg

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/monomind"
)

// MaxWait caps one org_wait (and a waiting org_spawn), so each call returns
// inside the lead's tool timeout. A wait returns as soon as one of the workers
// it covers finishes, so a long cap costs nothing when work is quick and saves
// the lead a model call every few minutes when it is slow (#1828).
const MaxWait = 15 * time.Minute

// maxReport caps a worker's report journaled as agent.message.
const maxReport = 8000

// Config configures a turn's conductor.
type Config struct {
	Cwd        string
	Limits     Limits
	Staffer    *Staffer
	Base       monomind.ExecOptions // Bin, Settings, MaxTurns, Timeout, StartupTimeout, EffortFlag for every worker
	ReadAccess bool                 // monomind has --access read (agent-exec-access-read)
	Exec       ExecFunc
	Emit       Emitter
	Outcome    Outcome // nil = don't record
	Now        func() time.Time
	// Answers brings the user's answers to workers' questions (#256); nil
	// gives workers no ask_user tool.
	Answers AnswerSource
	// Remember keeps a worker for the conversation's later turns after
	// each of its runs (#230, veterans.go); nil keeps nothing.
	Remember func(Veteran)

	// Quality records worker results and the lead's ratings (#230); nil
	// records nothing.
	Quality *Quality

	// Writers is WritersIsolated to give each writer its own git worktree
	// (worktree.go); anything else keeps the write lease. TurnID names the
	// worktrees and branches.
	Writers string
	TurnID  string

	// Mission turns the lead into a mission planner (mission_plan.go); nil
	// leaves it as it was.
	Mission *MissionConfig
	// Missions connects the conductor to a profile's task store for mission
	// tasks (mission_sched.go); nil: org_spawn has no task_id.
	Missions *MissionRun
	// Doomsday puts org_merge under a run's dispatch gate (doomsday_merge.go); nil
	// (the default) leaves merges as they were.
	Doomsday *DoomsdayMerge
	// UI turns on the ui_render tool for the lead and the workers (ui_tool.go); nil leaves it off.
	UI *UIConfig
	// DoomsdayFor finds the run a merge belongs to when Doomsday is not fixed: nil result, no run (merges are
	// as they were); an error refuses the merge. It is set only by an engine built with the mode.
	DoomsdayFor func(ctx context.Context) (*DoomsdayMerge, error)
}

// Conductor runs one lead turn's workers.
type Conductor struct {
	cfg     Config
	ctx     context.Context
	cancel  context.CancelFunc
	slots   chan struct{}
	write   *lease
	browser *lease
	wg      sync.WaitGroup

	mu sync.Mutex
	// closeMu serialises mission_finish proposals (mission_close.go).
	closeMu sync.Mutex
	// beforeRecord is a test seam: it runs right before mission_evaluate/mission_reevaluate write their record.
	beforeRecord func()
	workers      map[string]*worker
	order        []string
	spawned      int
	// taskRuns: tasks that already had a worker this turn; a retry of one does not count
	// against Limits.MaxAgents in a mission turn (mission_cap.go).
	taskRuns map[int64]bool
	seq      int // the highest worker number so far, veterans included
	cost     float64
	// costEstimated: some of cost is estimated from tokens (estimate.go).
	costEstimated bool
	// The lead's own file edits (#260): the call ids of its edit tool
	// calls in flight, whether it holds the write lease for them, and the
	// warnings for edits it made while a writer held the lease.
	leadEdits    map[string]bool
	leadHolds    bool
	leadWarnings []string
	// iso is set when writers get their own worktrees (worktree.go);
	// mergeMu runs org_merge calls one at a time.
	iso     *isolation
	mergeMu sync.Mutex
	// subagents journals the workers' native subagents (monomind#387).
	subagents Subagents
	// ui is the live A2UI registry of the ui_render tool (ui_tool.go).
	ui *uiState
	// uiProgress debounces the mission cards' progress updates (ui_system.go).
	uiProgress progressTracker
	// The workers' profile context (ProfileContext), kept once per turn and
	// asked for again after org_roster: its database queries and the
	// extension probe would otherwise run at every spawn (profileContext).
	profileMu    sync.Mutex
	profileText  string
	profileFresh bool
	// msched is the scheduler's state (mission_sched.go).
	msched missionState
	// ownerID names this Conductor on the reservations and cap-run registrations it makes (mission_account.go):
	// 128 random bits, never derived from the process id. execSeq numbers its runs, so an exec id is never reused.
	ownerID string
	execSeq atomic.Int64
	// slMu guards startless (mission_account.go): per session, the start-less failures in a row.
	slMu      sync.Mutex
	startless map[int64]*startlessState
	// settingNoted: the "setting unreadable" notice went out (once per Conductor).
	settingNoted atomic.Bool
}

type worker struct {
	id      string
	staff   Staff
	brief   string
	files   []string
	model   Model
	status  string
	report  string
	errText string
	session string
	// billed is the cost its claude session had reached when its last run that reported one ended (sessioncost.go).
	billed  sessionCost
	cancel  context.CancelFunc
	done    chan struct{}
	changed map[string]bool
	inTok   int64
	outTok  int64
	hasTok  bool
	cost    float64
	hasCost bool
	// liveCost is what the running exec has cost so far (not yet in cost); a mission's
	// session is charged for it as it grows (recordSpend).
	liveCost float64
	// costEstimated: some of cost is estimated from tokens (estimate.go).
	costEstimated bool
	started       time.Time
	// followups counts org_message runs, capped at MaxFollowups.
	followups int
	// reportRead says, per waiter (the lead "", or a parent worker's id), the run whose report it was given:
	// the done channel of that run. org_wait gives each report to each waiter once (#1828).
	reportRead map[string]chan struct{}
	// askedThisRun counts this run's ask_user calls (capped at
	// MaxQuestions); questionSeq numbers its questions across runs, so an
	// id never repeats within the turn (#256). hasSlot says whether it holds
	// a concurrency slot right now: it lets go of the slot and its leases
	// while it waits for an answer.
	askedThisRun int
	questionSeq  int
	openQuestion string
	hasSlot      bool
	// The spawn tree (#230, tree.go): the worker that spawned it (nil =
	// the lead), whether the lead let it spawn, and whether it must run
	// confined (a research worker's sub-worker). runCtx is its current
	// run's context, which its sub-workers' runs derive from, so they end
	// with it.
	parent      *worker
	allowSpawn  bool
	mustConfine bool
	runCtx      context.Context
	// suspended counts the waits (a question, its sub-workers) it holds
	// nothing for; held is what it gave up for them.
	suspended int
	held      []heldLease
	// veteran: loaded from an earlier turn of the conversation, and cwd
	// the folder its session ran in (veterans.go).
	veteran  bool
	cwd      string
	since    string // the turn it first ran in, kept with a veteran ("" = this turn)
	notReady bool   // a veteran whose model is no longer ready
	treeDone bool   // a veteran's worktree was tried (veteranWorktree)
	// unconfined: a research worker whose read-only sandbox could not be
	// applied at run time; it runs holding the write lease instead.
	unconfined bool
	// confinement is what confines its current run (chatevents.Confinement*).
	confinement string
	// unusable holds the models (runtime/model) that couldn't run this
	// worker (auth, quota, …), so a retry doesn't try them again.
	unusable map[string]bool
	stream   workerStream // its text and live usage (workerstream.go)
	leases   []heldLease  // the leases it holds, for agent.status (lease.go)
	// worktree, branch and workDir are set for an isolated writer
	// (worktree.go): it runs in workDir, inside worktree, on branch.
	// merging is set while org_merge commits and merges its branch.
	worktree, branch, workDir string
	verifyTree                string // a verifier's detached checkout of the executor's branch
	merging                   bool
	merged                    bool // org_merge brought its branch into the chat folder

	// treeBase is the commit its worktree was cut from, and treeFrom the earlier branch of its mission task it
	// continues ("" when it was cut from the chat folder's HEAD): what its run adds is treeBase..branch.
	treeBase, treeFrom string
	// task is the mission task it works, if any (mission_exec.go).
	task *missionBind
	// retired: the operator retired this mission worker (mission_retire.go); it takes no follow-up.
	retired bool
	// missionSession and missionTask are the mission task a veteran worked in an earlier turn. A veteran
	// has no task binding (it runs as an ordinary agent), but the operator can still retire it, and a
	// later save writes the same link back.
	missionSession, missionTask int64
	// missionGen is the claim number of the task this worker started under (0 until its first run mints a
	// token), so a later claim by another worker cannot undo its retirement.
	missionGen int
}

// MaxFollowups caps org_message runs per worker, so follow-ups can't stand
// in for new workers past the turn's agent cap.
const MaxFollowups = 3

// errBudgetRefused is execOnce's refusal to start a run once the workers'
// budget is spent. It is the org's cap, not the model's failure, so it is
// not recorded as a model outcome.
var errBudgetRefused = errors.New("budget")

// errUnconfined is execOnce's refusal of a research run whose read-only
// sandbox was not applied at run time (#261).
var errUnconfined = errors.New("the read-only sandbox was not applied")

// errBudgetSpent is returned when the workers' budget has run out.
func (c *Conductor) budgetErrLocked() error {
	if b := c.cfg.Limits.BudgetUSD; b > 0 && c.cost >= b {
		if c.costEstimated {
			return fmt.Errorf("the workers' budget of $%.2f for this turn is spent (≈$%.2f, partly estimated from token counts)", b, c.cost)
		}
		return fmt.Errorf("the workers' budget of $%.2f for this turn is spent ($%.2f)", b, c.cost)
	}
	return nil
}

// New starts a conductor for one lead turn; Close ends it.
func New(ctx context.Context, cfg Config) *Conductor {
	if cfg.Limits.MaxAgents <= 0 || cfg.Limits.MaxConcurrent <= 0 {
		d := DefaultLimits()
		if cfg.Limits.MaxAgents <= 0 {
			cfg.Limits.MaxAgents = d.MaxAgents
		}
		if cfg.Limits.MaxConcurrent <= 0 {
			cfg.Limits.MaxConcurrent = d.MaxConcurrent
		}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Exec == nil {
		cfg.Exec = monomind.Exec
	}
	cctx, cancel := context.WithCancel(ctx)
	c := &Conductor{
		cfg: cfg, ctx: cctx, cancel: cancel,
		slots: make(chan struct{}, cfg.Limits.MaxConcurrent),
		write: newLease(), browser: newLease(),
		workers: map[string]*worker{}, leadEdits: map[string]bool{},
		ownerID: newOwnerID(),
	}
	c.initWriters()
	c.noteLeadMission(cctx)
	return c
}

// Close cancels every worker still running and waits for them to finish.
// The lead's turn is over, so nothing is left to read their reports.
func (c *Conductor) Close() {
	c.cancel()
	c.wg.Wait()
	c.missionClose()
	c.leadStopsEditing()
	c.cleanupWorktrees()
}

// WorkerInfo is what the lead's tools report about a worker.
type WorkerInfo struct {
	ID      string   `json:"agent_id"`
	Role    string   `json:"role"`
	Status  string   `json:"status"`
	Runtime string   `json:"runtime"`
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
	Access  string   `json:"access"`
	Skills  []string `json:"skills,omitempty"`
	Why     string   `json:"why,omitempty"`
	Report  string   `json:"report,omitempty"`
	Error   string   `json:"error,omitempty"`
	Files   []string `json:"files_changed,omitempty"`
	// ParentID is the worker that spawned it ("" = the lead); AllowSpawn
	// says it may spawn sub-workers; Veteran marks a worker from an earlier
	// turn (#230).
	ParentID   string `json:"parent_id,omitempty"`
	AllowSpawn bool   `json:"allow_spawn,omitempty"`
	Veteran    bool   `json:"veteran,omitempty"`
	// ReportRead: the worker's latest report was given to this waiter by an earlier org_wait, so it is left out.
	ReportRead bool `json:"report_already_read,omitempty"`
	// Question is the question a waiting_user worker asked the user (#256).
	Question string `json:"question,omitempty"`
	// Branch is an isolated writer's branch (#230).
	Branch string `json:"branch,omitempty"`
}

func (c *Conductor) infoLocked(w *worker, withReport bool) WorkerInfo {
	info := WorkerInfo{
		ID: w.id, Role: w.staff.Role, Status: w.status, Runtime: w.model.Runtime, Model: w.model.Model,
		Effort: w.staff.Effort, Access: w.staff.Access, Error: w.errText, Files: sortedKeys(w.changed),
		Question: w.openQuestion, Branch: w.branch,
	}
	info.ParentID, info.AllowSpawn, info.Veteran = parentID(w), w.allowSpawn, w.veteran
	for _, s := range w.staff.Skills {
		info.Skills = append(info.Skills, s.Name)
	}
	if withReport {
		info.Report = w.report
	}
	return info
}

// Spawn staffs and starts a worker. With req.Wait it also waits for it
// (up to MaxWait).
func (c *Conductor) Spawn(ctx context.Context, req SpawnRequest) (WorkerInfo, error) {
	return c.spawn(ctx, req, nil)
}

// spawn starts a worker for the lead (parent nil) or a sub-worker for
// parent (tree.go). The limits count the whole tree.
func (c *Conductor) spawn(ctx context.Context, req SpawnRequest, parent *worker) (WorkerInfo, error) {
	if parent != nil {
		var err error
		if req, err = childRequest(parent, req); err != nil {
			return WorkerInfo{}, err
		}
	}
	c.mu.Lock()
	free := c.capFreeLocked(req)
	if !free && c.spawned >= c.cfg.Limits.MaxAgents {
		c.mu.Unlock()
		return WorkerInfo{}, c.capError()
	}
	if err := c.budgetErrLocked(); err != nil {
		c.mu.Unlock()
		return WorkerInfo{}, err
	}
	c.mu.Unlock()

	var task *missionBind
	if req.TaskID != 0 {
		var err error
		prepare := func(ctx context.Context, r SpawnRequest, p *worker) (*missionBind, SpawnRequest, error) {
			return c.missionPrepare(ctx, r, p)
		}
		if req.verify {
			prepare = c.verifyPrepare
		}
		if task, req, err = prepare(ctx, req, parent); err != nil {
			return WorkerInfo{}, err
		}
	}
	st, err := c.cfg.Staffer.Staff(ctx, req)
	if err != nil {
		return WorkerInfo{}, err
	}
	if parent != nil {
		if err := c.fitChild(parent, req, &st); err != nil {
			return WorkerInfo{}, err
		}
	}
	claimNo := 0
	if task != nil && !task.verifier { // a verifier holds no claim: it only checks
		// The claim returns its own number, taken in the transaction that wrote it: nothing that happens to the task
		// afterwards (given back, retired, claimed by another worker) can change it.
		var err error
		if claimNo, err = c.missionClaimN(ctx, task); err != nil {
			return WorkerInfo{}, err
		}
	}
	c.mu.Lock()
	if !free && c.spawned >= c.cfg.Limits.MaxAgents { // another spawn won the race
		c.mu.Unlock()
		c.missionUnclaim(task, "the turn's worker cap was reached first")
		return WorkerInfo{}, c.capError()
	}
	c.countSpawnLocked(req, free)
	c.seq++
	w := &worker{
		id: fmt.Sprintf("w%d", c.seq), staff: st, brief: req.Brief, files: req.Files,
		model: st.Model, status: chatevents.AgentQueued, changed: map[string]bool{}, started: c.cfg.Now(),
		parent: parent, allowSpawn: req.AllowSpawn && parent == nil, cwd: c.cfg.Cwd,
		mustConfine: parent != nil && st.Access == ProfileResearch && parent.staff.Access == ProfileResearch,
		task:        task, missionGen: claimNo,
	}
	c.workers[w.id] = w
	c.order = append(c.order, w.id)
	c.mu.Unlock()
	if task != nil && !task.verifier {
		c.missionStarted(task, task.executor+":"+w.id)
	}

	c.addWorktree(w)
	if task != nil && task.sharedBrief != nil {
		c.mu.Lock()
		if w.branch == "" { // its worktree could not be made: it works in the chat folder, and its brief says so (#1862)
			req.Brief = task.sharedBrief()
			w.brief = req.Brief
		}
		c.mu.Unlock()
	}
	skills := make([]string, len(st.Skills))
	for i, s := range st.Skills {
		skills[i] = s.Name
	}
	c.cfg.Emit.Emit(chatevents.EventAgentSpawned, chatevents.AgentSpawnedPayload{
		AgentID: w.id, ParentID: parentID(w), AllowSpawn: w.allowSpawn, Role: st.Role, AgentType: st.AgentType, Skills: skills,
		Runtime: st.Model.Runtime, Model: st.Model.Model, Fidelity: st.Model.Fidelity, Effort: st.Effort, Access: st.Access,
		Brief: boundText(req.Brief, 2000), Why: strings.Join(st.Why, "; "), PickConfidence: st.PickConf, JevConfidence: st.JevConf,
		Branch: w.branch,
	})
	c.emitMessage(w.id, "brief", orLead(parent), w.id, req.Brief)
	c.cfg.Emit.Emit(chatevents.EventAgentStatus, chatevents.AgentStatusPayload{AgentID: w.id, To: chatevents.AgentQueued, Branch: w.branch})

	c.mu.Lock()
	ctx2, cancel, done := c.prepareRunLocked(w)
	c.mu.Unlock()
	c.launch(w, ctx2, cancel, done, req.Brief, "", true)
	if req.Wait {
		infos := c.waitFor(ctx, parent, []string{w.id}, MaxWait, waitAny)
		if len(infos) == 1 {
			return infos[0], nil
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	info := c.infoLocked(w, false)
	info.Why = strings.Join(st.Why, "; ")
	return info, nil
}

// Wait blocks until the workers finish or timeout passes, then reports on
// each, every report included; ids empty means every worker. It is not
// org_wait, which returns when one finishes and gives each report once.
func (c *Conductor) Wait(ctx context.Context, ids []string, timeout time.Duration) []WorkerInfo {
	return c.wait(ctx, nil, ids, timeout, waitAll)
}

// How a wait ends and what it reports.
type waitMode int

const (
	// waitAny is org_wait: it ends when one of the workers has a report the
	// waiter has not read, and gives each report to a waiter once (#1828).
	waitAny waitMode = iota
	// waitAgain is waitAny that also gives the reports already read.
	waitAgain
	// waitAll ends when every worker has finished and gives every report.
	waitAll
)

// wait is a wait of a waiter (the lead nil, or a worker for its sub-workers);
// ids empty means every worker. It ends as mode says, when none of the workers
// is running, or when timeout passes.
func (c *Conductor) wait(ctx context.Context, waiter *worker, ids []string, timeout time.Duration, mode waitMode) []WorkerInfo {
	if timeout <= 0 || timeout > MaxWait {
		timeout = MaxWait
	}
	key := ""
	if waiter != nil {
		key = waiter.id
	}
	c.mu.Lock()
	if len(ids) == 0 {
		ids = slices.Clone(c.order)
	}
	c.mu.Unlock()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		cases := c.waitCases(ids, key, mode)
		if cases == nil {
			break
		}
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(deadline.C)},
			reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ctx.Done())})
		if i, _, _ := reflect.Select(cases); i >= len(cases)-2 {
			break // the deadline or the context
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []WorkerInfo{}
	for _, id := range ids {
		w := c.workers[id]
		if w == nil {
			out = append(out, WorkerInfo{ID: id, Status: "unknown", Error: "no such worker"})
			continue
		}
		// A veteran that hasn't run this turn has no new report.
		withReport := !running(w.status) && w.done != nil
		read := withReport && mode == waitAny && w.reportRead[key] == w.done
		info := c.infoLocked(w, withReport && !read)
		info.ReportRead = read
		if withReport && !read && mode != waitAll {
			if w.reportRead == nil {
				w.reportRead = map[string]chan struct{}{}
			}
			w.reportRead[key] = w.done
		}
		out = append(out, info)
	}
	return out
}

// waitCases are the done channels of the workers still running, or nil when
// the wait is over: none of them is running, or (but for waitAll) one of them
// has a report the waiter has not read.
func (c *Conductor) waitCases(ids []string, key string, mode waitMode) []reflect.SelectCase {
	c.mu.Lock()
	defer c.mu.Unlock()
	var cases []reflect.SelectCase
	for _, id := range ids {
		w := c.workers[id]
		if w == nil || w.done == nil {
			continue
		}
		select {
		case <-w.done:
			if mode == waitAgain || (mode == waitAny && w.reportRead[key] != w.done) {
				return nil
			}
		default:
			cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(w.done)})
		}
	}
	return cases
}

// Message sends a follow-up to a worker that has finished: its session is
// resumed when its runtime can, else it gets its earlier report as context.
func (c *Conductor) Message(ctx context.Context, id, text string) (WorkerInfo, error) {
	return c.message(ctx, nil, id, text)
}

// message is Message from the lead (from nil), or from a worker to one of
// its own sub-workers.
func (c *Conductor) message(ctx context.Context, from *worker, id, text string) (WorkerInfo, error) {
	if strings.TrimSpace(text) == "" {
		return WorkerInfo{}, fmt.Errorf("text is required")
	}
	if err := c.retiredRefusal(ctx, id); err != nil {
		return WorkerInfo{}, err
	}
	if afterFollowupCheck != nil {
		afterFollowupCheck()
	}
	c.mu.Lock()
	var w *worker
	for {
		var err error
		if w, err = c.followupCheckLocked(from, id); err != nil {
			c.mu.Unlock()
			return WorkerInfo{}, err
		}
		if !c.needsVeteranTreeLocked(w) {
			break
		}
		// A writing veteran gets its worktree only once the follow-up is
		// allowed; the checks run again after the git call.
		w.treeDone = true
		c.mu.Unlock()
		c.addWorktree(w)
		c.mu.Lock()
	}
	prompt, resume := text, ""
	// A session resumes only in the folder it ran in (a veteran's, or an
	// isolated writer's worktree of an earlier turn, is another).
	if w.session != "" && w.model.Resume && w.cwd == orElse(w.workDir, c.cfg.Cwd) {
		resume = w.session
	} else if w.report != "" {
		prompt = "Your earlier report:\n" + w.report + "\n\nFollow-up from the lead:\n" + text
	}
	w.report, w.errText = "", ""
	w.followups++
	w.askedThisRun = 0
	w.started = c.cfg.Now()
	// Marked queued in the same critical section as the running check, so
	// two concurrent follow-ups can't both start a run.
	ctx2, cancel, done := c.prepareRunLocked(w)
	info := c.infoLocked(w, false)
	c.mu.Unlock()
	c.emitMessage(id, "followup", orLead(from), id, text)
	c.launch(w, ctx2, cancel, done, prompt, resume, false)
	return info, nil
}

// followupCheckLocked finds the worker id and checks a follow-up to it
// from the lead (from nil) or its parent may start now.
func (c *Conductor) followupCheckLocked(from *worker, id string) (*worker, error) {
	w := c.workers[id]
	if w == nil {
		return nil, fmt.Errorf("no worker %q", id)
	}
	if err := messageScope(from, w); err != nil {
		return nil, err
	}
	if err := c.veteranBlockedLocked(w); err != nil {
		return nil, err
	}
	if w.retired {
		return nil, retiredError(id)
	}
	if running(w.status) {
		return nil, fmt.Errorf("%s is still working; org_wait for it first", id)
	}
	if w.merging {
		return nil, fmt.Errorf("%s's branch is being merged; send the follow-up once org_merge returns", id)
	}
	if err := c.budgetErrLocked(); err != nil {
		return nil, err
	}
	if w.followups >= MaxFollowups {
		return nil, fmt.Errorf("%s already had its %d follow-ups this turn; spawn a new worker if the turn's limit allows", id, MaxFollowups)
	}
	return w, nil
}

// Stop cancels one worker.
func (c *Conductor) Stop(id string) (WorkerInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.workers[id]
	if w == nil {
		return WorkerInfo{}, fmt.Errorf("no worker %q", id)
	}
	if w.cancel != nil && running(w.status) {
		w.cancel()
	}
	return c.infoLocked(w, false), nil
}

func running(status string) bool {
	switch status {
	case chatevents.AgentQueued, chatevents.AgentStarting, chatevents.AgentWorking, chatevents.AgentWaitingLease, chatevents.AgentWaitingUser:
		return true
	}
	return false
}
