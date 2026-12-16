package coderhost

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Turn is a running turn process.
type Turn interface {
	PID() int
	// Stamp says what makes PID this process and not a later one that reused
	// the number ("" when it cannot be told).
	Stamp() string
	// Wait blocks until the process ends.
	Wait() error
	// Stop asks the process (and its children) to end, then forces it.
	Stop()
}

// Launcher starts and finds turn processes. A turn is a `chat --conversation`
// process that journals itself; it must not die with the host.
type Launcher interface {
	Start(profileID, conversationID, turnID, message string, attachments []string, missionToken string) (Turn, error)
	// Adopt returns the turn process pid/stamp still names, or nil when it is gone.
	Adopt(pid int, stamp string) Turn
	// Finish closes a turn that ended without finishing itself. It is a no-op
	// for a turn that did.
	Finish(profileID, conversationID, turnID, reason string)
}

// Host carries commands out. Run it from one process only (the caller holds
// the single-instance lock).
type Host struct {
	// retries counts the retries of holds that are running (off the lock); Run waits for them before it returns.
	retries sync.WaitGroup
	Store   *Store
	L       Launcher
	Poll    time.Duration
	Logf    func(format string, args ...any)

	// Mesh, when set, keeps the sessions visible on monomind's mesh and hands waiting
	// messages to the next turn (see Mesh). MeshEvery is how often it is brought up
	// to date (default 15 s); a session idle for MeshIdle (default 6 h) leaves.
	Mesh      Mesh
	MeshEvery time.Duration
	MeshIdle  time.Duration
	// TitleOf is the name the person gave a chat, which a session without a mesh name of its own
	// takes (AliasFromTitle); never a title derived from its prompt. Unset, only a name the person typed counts.
	TitleOf func(profileID, conversationID string) (string, error)
	// SteerCommand is the command prefix (binary and --profile) a master runs to reach its sessions
	// (`coder sessions send`), named in its check-in digest. Unset, the digest names none.
	SteerCommand func(profileID string) string
	meshPrev     map[meshKey]MeshSession // what the mesh was last told, kept for a session whose records do not read

	// RequireConversations makes the host check that the conversation of a command still exists, and
	// sweep away sessions and commands of deleted ones. `coder host run` sets it; unit tests that
	// use sessions without conversation rows leave it off.
	RequireConversations bool

	// ChildTokens, when set, ends the task tokens of a mission child's runs (see missionchild_token.go): when its
	// turn has ended and when it is stopped. The launcher that mints those tokens supplies it.
	ChildTokens ChildTokenRevoker

	// CheckinEvery is how often masters are looked at (default 30 s); the interval
	// each master asks for is its own setting.
	CheckinEvery  time.Duration
	lastCheckin   time.Time
	afterOpenSets func() // test seam, see fillDirections

	// MissionChildEvery is how often the mission child pass runs (default 5 s); see missionchild.go.
	MissionChildEvery time.Duration
	lastMissionPass   time.Time
	chargeCursor      int64               // the sweep of uncharged ended rows resumes after this row id
	snapshotCursor    int64               // the sweep of unanswered spend snapshots resumes after this event id
	orphanSeen        map[string]bool     // orphaned carves already reported; Tick only
	leadFacts         map[string]leadFact // what one pass read about each lead; Tick only

	// Stopper stops the leader of a bound (v2) turn that a previous host left (nil: procbind.Stopper).
	Stopper LeaderStopper

	// WakePoll is how often Run looks for a newly queued command between two
	// passes (0: wakePoll).
	WakePoll time.Duration

	mu   sync.Mutex // serializes session changes between the loop and the turn watchers
	live map[string]Turn
	held map[string]heldSession // sessions whose bound turn could not be confirmed gone (recover_v2.go)
	wg   sync.WaitGroup

	readHolds map[int64]*readHold  // commands held for a failed read, Tick only
	capLogged map[string]time.Time // when each unreadable cap was last logged
	busyLast  map[[2]string]bool   // chats busy on the pass before (busyChats); Tick only
	capHeld   map[string][2]string // chats whose sends the max_concurrent cap held on the last pass (profile, conversation); Tick only

	// Pursuit, when set, turns on the mission pursuit loop (pursuit.go). Nil: the loop is off.
	Pursuit *PursuitDeps
	pursuitHostState
}

func key(profileID, conversationID string) string { return profileID + "\x00" + conversationID }

func (h *Host) logf(format string, args ...any) {
	if h.Logf != nil {
		h.Logf(format, args...)
	}
}

// Recover reattaches to turn processes that outlived a previous host and closes
// the sessions whose process is gone.
func (h *Host) Recover() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live == nil {
		h.live = map[string]Turn{}
	}
	sessions, err := h.Store.ListSessions("")
	if err != nil {
		return err
	}
	for _, x := range sessions {
		if x.TurnID == "" && x.TurnPID == 0 && x.State != StateRunning {
			continue
		}
		// A bound turn that is still running is adopted like an unbound one (adoptBound), so a restart never leaves its
		// agent running beside a new one. One that cannot be adopted is stopped (by its leader's own pidfd) and the
		// session settled once the leader is gone, or held.
		if isV2, pid, stamp, err := h.Store.V2Turn(x.ProfileID, x.ConversationID, x.TurnID); err != nil {
			return err
		} else if isV2 {
			if h.adoptBound(x) {
				continue
			}
			h.recoverV2(x, pid, stamp)
			continue
		}
		// A bound launch whose identity was recorded before its token existed (the host died between the two): stop it, never adopt it.
		if x.TurnBound && x.TurnPID > 1 {
			h.recoverV2(x, x.TurnPID, x.TurnStamp)
			continue
		}
		if t := h.L.Adopt(x.TurnPID, x.TurnStamp); t != nil && x.TurnPID > 0 {
			h.live[key(x.ProfileID, x.ConversationID)] = t
			h.watch(x, t)
			continue
		}
		if x.TurnID != "" {
			h.L.Finish(x.ProfileID, x.ConversationID, x.TurnID, "the coder host restarted and the turn's process was gone")
			// The old host never ran its exit's revocation: the turn's own tokens are ended here before the session is settled, or
			// the session is held (its turn id stays on the session, so a later restart finds it again).
			if err := h.endTurnTokens(x)(); err != nil {
				h.holdForTokens(x, "the turn's tokens could not be revoked at recovery", h.endTurnTokens(x))
				continue
			}
		}
		h.settle(x)
	}
	return nil
}

// settle clears a session's turn; a paused session stays paused. Callers hold mu.
func (h *Host) settle(x Session) {
	if x.Role == "child" {
		if err := h.revokeChildTokens(x.ProfileID, x.ConversationID); err != nil { // the run is over: no token of it outlives it
			// a token that cannot be ended keeps the session unsettled (held, retried at every pass): nothing starts next to it
			h.holdForTokens(x, "the child's task tokens could not be revoked", h.endTurnTokens(x))
			return
		}
	}
	h.clearSession(x)
}

// clearSession clears the session's turn once its tokens are known to be ended. Callers hold mu.
func (h *Host) clearSession(x Session) {
	if cur, ok, err := h.Store.GetSession(x.ProfileID, x.ConversationID); err == nil && ok {
		x = cur
	}
	x.TurnID, x.TurnPID, x.TurnStamp, x.TurnBound = "", 0, "", false
	if x.State != StatePaused {
		x.State = StateIdle
		if h.Store.OpenParked(x.ProfileID, x.ConversationID) > 0 {
			x.State = StateWaitingUser // a parked question outlives the turn that was running when it was parked
		}
	}
	if err := h.Store.SaveSession(x); err != nil {
		h.logf("coder host: saving %s: %v", x.ConversationID, err)
	}
}

// watch waits for the turn to end in the background.
func (h *Host) watch(x Session, t Turn) {
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		werr := t.Wait()
		h.L.Finish(x.ProfileID, x.ConversationID, x.TurnID, "the turn's process ended without finishing the turn")
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.live, key(x.ProfileID, x.ConversationID))
		if TokensMayBeLive(werr) { // the exit could not end the turn's tokens: hold the session, do not settle it
			h.holdForTokens(x, "the turn ended but its tokens could not be revoked", h.endTurnTokens(x))
			return
		}
		h.settle(x)
	}()
}

// Tick makes one pass over the waiting commands. A command that cannot run yet
// (a send to a busy or paused session) stays pending, in order.
func (h *Host) Tick() error {
	if err := h.Store.ReopenFailedAnswers(); err != nil { // an answer note that did not run (stop, expiry, a failed check) gives its question back
		h.logf("coder host: parked questions: %s", strings.TrimSpace(err.Error()))
	}
	if _, err := h.Store.RepairWaiting(); err != nil { // a release that failed after an answer left the session waiting with nothing to wait for
		h.logf("coder host: sessions waiting for nothing: %s", strings.TrimSpace(err.Error()))
	}
	h.Store.DropUnstartedCaps()
	if err := h.Store.ExpireSendsExcept(h.busyChats()); err != nil {
		return err
	}
	h.missionChildPassIfDue() // observes mission child sessions; takes no part in the command pass below
	h.sweepSpawnIntents()     // ends the pair of a session_spawn that was interrupted
	h.treeCascadePass()       // a stopped or paused session takes its descendants with it, at any depth
	cmds, err := h.pendingOrdered()
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retryHeld() // a session whose bound turn could not be confirmed gone is checked again before anything else starts
	heldNow := map[string][2]string{}
	defer func() { h.capHeld = heldNow }()
	if h.live == nil {
		h.live = map[string]Turn{}
	}
	blocked := map[string]bool{} // an earlier send for the chat is still waiting: later sends keep their order
	var running *childRunning    // built on the first send to a child (max_concurrent)
	for _, c := range cmds {
		k := key(c.ProfileID, c.ConversationID)
		// cmds was read before the pass began: an earlier command of this pass (a stop, which fails the
		// chat's earlier sends, or a master's stop) may have ended this one. Act only on a command that is
		// still pending, and let an unreadable row wait for the next pass.
		if cur, ok, err := h.Store.GetCommand(c.ID); err != nil || !ok || cur.Status != CmdPending {
			continue
		}
		if h.RequireConversations {
			// A command read just before its conversation was deleted must not bring the session
			// back, nor start a turn on nothing.
			if ok, err := h.Store.ConversationExists(c.ProfileID, c.ConversationID); err != nil {
				return err
			} else if !ok {
				h.end(c, CmdFailed, "the conversation was deleted")
				continue
			}
		}
		x, err := h.Store.EnsureSession(c.ProfileID, c.ConversationID)
		if err != nil {
			return err
		}
		// A command a master queued is run only while the target is still that master's descendant and
		// the master is alive; a paused master's sends are held (they stay pending, in order, and do not
		// hold up a person's message to the same chat).
		if c.Issuer != "" {
			if ok, hold, reason := h.issuerStillAllowed(c, x); !ok {
				if strings.HasPrefix(reason, readFailed) {
					h.recheckFailed(c, reason, k, blocked) // a failed read holds the command; it fails only after repeated passes
				} else if !hold {
					h.end(c, CmdFailed, reason)
				}
				continue
			}
		}
		switch c.Kind {
		case KindSend:
			if _, isHeld := h.held[k]; isHeld || blocked[k] || h.live[k] != nil || x.State == StatePaused {
				blocked[k] = true
				continue
			}
			if x.State == StateStopped {
				h.end(c, CmdFailed, "the session is stopped")
				continue
			}
			// A check-in is queued by the host, not typed by a person: it is only run for a
			// master that is still unattended, as it was when it was queued.
			if strings.HasPrefix(c.TurnID, CheckinTurnPrefix) {
				if reason := h.checkinStillAllowed(x, h.Store.now()); reason != "" {
					h.recheckFailed(c, reason, k, blocked)
					continue
				}
			}
			// A wake-up of the pursuit loop runs only while the person's pursuit still runs.
			if strings.HasPrefix(c.TurnID, PursuitTurnPrefix) {
				if reason := h.pursuitWakeStillAllowed(x, c.TurnID); reason != "" {
					h.end(c, CmdFailed, reason)
					continue
				}
			}
			// A message a master sent to a child counts with the check-ins: after CheckinLimit
			// host-made turns in a row the child waits for a person (below a live open-ended run, its
			// limits instead: checkinLimitOf), and it is only run for a session that is still a child.
			if strings.HasPrefix(c.TurnID, MasterTurnPrefix) || c.Issuer != "" {
				if reason := h.masterSendStillAllowed(x); reason != "" {
					h.recheckFailed(c, reason, k, blocked)
					continue
				}
			}
			// An answer note from a master or an applied default counts with the check-ins too: a
			// person's own answer is not held back.
			if answerGated(c.TurnID) {
				if reason := h.answerStillAllowed(x); reason != "" {
					h.recheckFailed(c, reason, k, blocked)
					continue
				}
			}
			// A mission that spent its budget runs only what the person sends: its wrap-up allowance is theirs.
			if automatic, err := h.Store.AutomaticTurn(c.ProfileID, c.ConversationID, c.TurnID); err != nil || automatic {
				reason := h.wrapUpKept(c.ProfileID, c.ConversationID)
				if err != nil {
					reason = readFailed + "the turn's sender does not read: " + err.Error()
				}
				if reason != "" {
					h.recheckFailed(c, reason, k, blocked)
					continue
				}
			}
			// max_concurrent: a master's children run only so many turns at once; the rest wait, in order.
			if x.Role == "child" && x.Parent != "" {
				if running == nil {
					running = h.runningChildren(cmds)
				}
				if h.childSlotFull(x, k, running) {
					heldNow[k] = [2]string{c.ProfileID, c.ConversationID}
					blocked[k] = true
					continue
				}
			}
			// A send the person asked to run as a mission starts only with its genuine, live
			// confirmation: without one it is not run as a plain turn (that would silently
			// drop what was asked for). The record is written just after the command is
			// queued, so a missing one is waited for a minute before it counts as lost.
			token := ""
			if c.WantsMission {
				if mc, ok := h.Store.PeekConfirm(c); ok {
					// The child checks the bound session too (defence in depth); the host
					// re-checks it here so a changed mission state starts nothing.
					match, err := h.Store.confirmMatchesMission(mc)
					if err != nil {
						// Only this send fails: the other chats' commands still run this pass.
						h.end(c, CmdFailed, "could not check the open mission: "+err.Error())
						continue
					}
					if !match {
						h.end(c, CmdFailed, errMissionChanged)
						continue
					}
					token = mc.Token()
				} else if t, err := time.Parse(timeLayout, c.CreatedAt); err == nil && h.Store.now().Sub(t) < MissionConfirmGrace {
					blocked[k] = true
					continue
				} else {
					h.end(c, CmdFailed, "mission confirmation expired or missing: send again")
					continue
				}
			}
			// The turn is recorded before it starts, without a pid yet, so the
			// app's startup sweep sees it as the host's while it is admitted.
			x.State, x.TurnID, x.TurnPID, x.TurnStamp, x.TurnBound = StateRunning, c.TurnID, 0, "", false
			if err := h.Store.SaveSession(x); err != nil {
				h.end(c, CmdFailed, "could not record the session: "+err.Error())
				return err
			}
			message, commit := c.Message, func() {}
			// No peer content goes ahead of a boss's message: what the boss is told is its charter's and the person's steering, and
			// the turn is checked against the host's own launch, not against its text.
			if h.Mesh != nil && !h.Store.IsBossConversation(c.ProfileID, c.ConversationID) {
				if ms, ok := h.meshSessionFor(c.ProfileID, c.ConversationID); ok {
					block, done := h.Mesh.Inbox(ms)
					switch {
					case block == "":
						done() // what was looked at was all out of scope: consume it, or it hides what comes after
					case len(block)+2+len(message) <= MaxMessageBytes:
						// Peer content goes ahead of the person's message, sealed as data, but never
						// at the cost of the message: a block that would not fit stays unread.
						message, commit = block+"\n\n"+message, done
					}
				}
			}
			capUSD, capped, berr := h.Store.TurnCap(c.ProfileID, c.ConversationID)
			if strings.HasPrefix(c.TurnID, PursuitTurnPrefix) {
				capUSD, capped, berr = h.pursuitWakeCap(capUSD, capped, berr) // X, and never uncapped
			}
			if berr == nil && capped {
				if _, ok := h.L.(BudgetLauncher); !ok {
					berr = errors.New("this launcher cannot start a turn under a spend cap")
				}
			}
			if berr != nil {
				h.settle(x)
				h.end(c, CmdFailed, berr.Error())
				continue
			}
			// The turn's cap is recorded BEFORE the turn starts (and dropped if it does not), so a crash or a
			// failed write can never leave a running turn with no cap on record.
			if capped {
				if err := h.Store.RecordTurnCap(c.ProfileID, c.ConversationID, c.TurnID, capUSD); err != nil {
					h.settle(x)
					h.end(c, CmdFailed, "could not record the turn's spend cap: "+err.Error())
					continue
				}
			}
			t, err := h.unlocked(func() (Turn, error) { // admission can take seconds; do not hold up the turn watchers meanwhile
				// The token is the one of the confirmation record looked up above (never anything
				// in the command row, the message or the mesh block); the child verifies the
				// record's MAC and consumes it.
				if capped {
					return h.L.(BudgetLauncher).StartCapped(c.ProfileID, c.ConversationID, c.TurnID, message, c.Attachments, token, capUSD)
				}
				return h.L.Start(c.ProfileID, c.ConversationID, c.TurnID, message, c.Attachments, token)
			})
			if errors.Is(err, ErrDeferred) { // the governor of an open-ended run has no room now: the send stays pending, in order
				if capped {
					h.Store.DropTurnCap(c.ProfileID, c.ConversationID, c.TurnID)
				}
				h.settle(x)
				heldNow[k] = [2]string{c.ProfileID, c.ConversationID} // waiting for capacity: kept past MaxCheckinAge (busyChats)
				blocked[k] = true
				continue
			}
			if err != nil {
				if capped {
					if len(TurnsPending(err)) > 0 || TurnStarted(err) { // the process was created (it may be running, or have run and ended, and spent): its cap stays, as a started turn's does
						h.Store.MarkTurnCapStarted(c.ProfileID, c.ConversationID, c.TurnID)
					} else {
						h.Store.DropTurnCap(c.ProfileID, c.ConversationID, c.TurnID)
					}
				}
				if TokensMayBeLive(err) { // a refused or failed launch whose token may still be live: hold, do not settle
					h.holdForTokens(x, "a launch failed and its tokens could not be revoked", h.endTurnTokens(x))
					if until := TurnsPending(err); len(until) > 0 { // an old turn may still be running: wait for it too
						hs := h.held[k]
						hs.until = until
						h.held[k] = hs
					}
				} else {
					h.settle(x)
				}
				errText := err.Error()
				if TurnStarted(err) || len(TurnsPending(err)) > 0 { // the process was created (or an older one may still run): it may have spent, so the wake-up it carried stays counted
					errText = startedMarker + ": " + errText
				}
				h.end(c, CmdFailed, errText)
				continue
			}
			if capped {
				h.Store.MarkTurnCapStarted(c.ProfileID, c.ConversationID, c.TurnID)
			}
			if c.Issuer != "" && !HostMade(c.TurnID) {
				h.Store.MarkHostTurn(c.ProfileID, c.ConversationID, c.TurnID) // counts like a master- turn
			}
			x.TurnPID, x.TurnStamp, x.TurnBound = t.PID(), t.Stamp(), false // the token exists now: the v2 rows say what the turn is
			if err := h.Store.SaveSession(x); err != nil {
				t.Stop()
				h.end(c, CmdFailed, startedMarker+" but could not record the session: "+err.Error())
				return err
			}
			_, _ = h.unlocked(func() (Turn, error) { commit(); return nil, nil }) // the turn has the messages and is recorded: mark them read, without holding up the watchers
			h.live[k] = t
			if running != nil {
				running.started(x, k)
			}
			h.watch(x, t)
			h.end(c, CmdDone, "")
		case KindStop:
			// A stop also drops the sends queued before it: the operator
			// stopped the session, not just the turn that happened to run.
			dropped, err := h.Store.CancelPendingSends(c.ProfileID, c.ConversationID, c.ID, "cancelled by a stop")
			if err != nil {
				return err
			}
			// The master was stopped: what it had queued for its children is not run either.
			if err := h.Store.CancelChildMasterSends(c.ProfileID, c.ConversationID, "the master was stopped"); err != nil {
				return err
			}
			t := h.live[k]
			if hs, held := h.held[k]; held && t == nil {
				// A held leader (or tokens) is what a stop is about: the retry is brought forward, not refused as "no turn is running".
				hs.next = time.Time{}
				h.held[k] = hs
				h.end(c, CmdDone, "")
				continue
			}
			if t == nil && dropped == 0 {
				h.end(c, CmdFailed, "no turn is running and nothing is queued")
				continue
			}
			if t != nil {
				t.Stop()
				if x.Role == "child" {
					_ = h.revokeChildTokens(c.ProfileID, c.ConversationID) // a stopped child holds no token while its turn winds down
				}
			}
			h.end(c, CmdDone, "")
		case KindPause:
			x.State = StatePaused
			if err := h.Store.SaveSession(x); err != nil {
				return err
			}
			h.end(c, CmdDone, "")
		case KindResume:
			if x.State == StatePaused {
				x.State = StateIdle
				if h.Store.OpenParked(x.ProfileID, x.ConversationID) > 0 {
					x.State = StateWaitingUser // a parked question outlives a pause
				}
				if h.live[k] != nil {
					x.State = StateRunning
				}
				// One statement decides and lifts: a model's resume (a master's or the cascade's) leaves a
				// person's pause alone (pause_owner.go).
				if lifted, err := h.Store.liftPause(c, x.State); err != nil {
					return err
				} else if !lifted {
					h.end(c, CmdFailed, ErrPersonPause.Error())
					continue
				}
			}
			h.end(c, CmdDone, "")
		default:
			h.end(c, CmdFailed, fmt.Sprintf("unknown command %q", c.Kind))
		}
	}
	return nil
}

// endBetweenSteps runs between end's two steps; a test places a confirmation there.
var endBetweenSteps = func() {}

func (h *Host) end(c Command, status, errText string) {
	// The status moves first and the record is revoked after: a confirmation written
	// while this runs either sees the command no longer pending and refuses, or is in
	// place before the revoke.
	// Only a command that is still pending is ended: one that another process already ended (an
	// operator's stop) keeps the status and reason it was given.
	if applied, err := h.Store.setCommandIfPending(c.ID, status, errText); err != nil {
		h.logf("coder host: recording command %d: %v", c.ID, err)
	} else if !applied {
		h.logf("coder host: command %d was ended elsewhere; its status is left as it is", c.ID)
	} else if status == CmdFailed {
		if rerr := h.Store.refundWake(c, errText); rerr != nil { // a wake-up whose turn did not start is not a spent wake-up
			h.logf("coder host: command %d: giving back its wake-up: %v", c.ID, rerr)
		}
	}
	endBetweenSteps()
	if status == CmdFailed && c.Kind == KindSend {
		h.Store.Revoke(c.ProfileID, c.ConversationID, c.TurnID, c.ID) // a send that did not start leaves no live confirmation
	}
}

// Run recovers, then ticks until ctx ends. Turn processes keep running when it
// returns: that is the point of the host.
func (h *Host) Run(ctx context.Context) error {
	if err := h.Recover(); err != nil {
		return err
	}
	if !h.Pursuit.ready() {
		h.dropPursuitWaitItems() // no loop keeps them in step with the pursuits (#1862)
	}
	h.pursuitCheckStart(ctx)
	defer h.pursuitCheckStop() // after the pass below has ended: the goal checks end before the database is closed
	defer h.pursuitWG.Wait()   // a pursuit pass ends before the database is closed
	defer h.retries.Wait()     // no retry of a hold outlives Run: the registry and the database are closed after it returns
	poll := h.Poll
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	if h.Mesh != nil {
		meshDone := make(chan struct{})
		go func() {
			defer close(meshDone)
			h.meshLoop(ctx)
		}()
		defer func() { <-meshDone; h.Mesh.Close() }()
	}
	tk := time.NewTicker(poll)
	defer tk.Stop()
	every := h.WakePoll
	if every <= 0 {
		every = wakePoll
	}
	wake := time.NewTicker(every)
	defer wake.Stop()
	var seen int64 // the newest command a pass has had in view
	for {
		if id, ready := h.Store.newestCommand(); ready { // read before the pass: what is queued during it wakes the next
			seen = id
		}
		if err := h.Tick(); err != nil {
			h.logf("coder host: %v", err)
		}
		h.checkinIfDue()
		h.pursuitIfDue(ctx)
	wait:
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tk.C:
				break wait
			case <-wake.C:
				if id, ready := h.Store.newestCommand(); ready && id != seen {
					break wait
				}
			}
		}
	}
}

// Wait blocks until every turn watcher has finished (tests).
func (h *Host) Wait() { h.wg.Wait() }

// meshLoop brings the mesh up to date now and every MeshEvery until ctx ends.
func (h *Host) meshLoop(ctx context.Context) {
	every := h.MeshEvery
	if every <= 0 {
		every = 15 * time.Second
	}
	for {
		h.meshSync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// meshSync tells the mesh which sessions to show: those whose settings make them
// visible and that are not stopped, are doing something, or were touched within
// MeshIdle. What it says about a session is generic (its state word), never anything
// from its prompts, its folder's path or its access level.
func (h *Host) meshSync(ctx context.Context) {
	idle := h.MeshIdle
	if idle <= 0 {
		idle = 6 * time.Hour
	}
	sessions, err := h.Store.ListSessions("")
	if err != nil {
		h.logf("coder host: mesh: %v", err)
		return
	}
	children := map[string][]string{}
	for _, x := range sessions {
		if x.Parent != "" {
			children[x.Parent] = append(children[x.Parent], x.ConversationID)
		}
	}
	var want []MeshSession
	next := map[meshKey]MeshSession{}
	for _, x := range sessions {
		active := x.State == StateRunning || x.State == StateWaitingUser || x.State == StatePaused
		if x.State == StateStopped {
			continue
		}
		if t, err := time.Parse(timeLayout, x.UpdatedAt); !active && (err != nil || h.Store.now().Sub(t) > idle) {
			continue
		}
		key := meshKey{x.ProfileID, x.ConversationID}
		settings, err := h.Store.GetSettings(x.ProfileID, x.ConversationID)
		if err != nil {
			// A settings row that does not read must not freeze the others, and must not make
			// this session leave and come back under a new address: it stays as it was.
			h.logf("coder host: mesh: %s: %v", x.ConversationID, err)
			if prev, ok := h.meshPrev[key]; ok {
				want, next[key] = append(want, prev), prev
			}
			continue
		}
		if !settings.MeshVisible {
			continue
		}
		cwd, _, ok, err := h.Store.ConversationInfo(x.ProfileID, x.ConversationID)
		if err != nil {
			if prev, ok := h.meshPrev[key]; ok {
				want, next[key] = append(want, prev), prev
			}
			continue
		}
		if !ok || cwd == "" {
			continue
		}
		started, _ := time.Parse(timeLayout, x.CreatedAt)
		related := append([]string{}, children[x.ConversationID]...)
		if x.Parent != "" {
			related = append(related, x.Parent)
		}
		alias := settings.MeshAlias
		if alias == "" {
			title, err := h.titleOf(x.ProfileID, x.ConversationID)
			if err != nil { // a read that failed is not an unnamed chat: keep the alias the mesh was last told
				prev, ok := h.meshPrev[key]
				if !ok {
					continue
				}
				alias = prev.Alias // the rest of the session is built from what was read now
			} else {
				alias = AliasFromTitle(title) // "" = the project-and-time name
			}
		}
		ms := MeshSession{
			ProfileID: x.ProfileID, ConversationID: x.ConversationID, Cwd: cwd, Started: started.Local(),
			Task: string(x.State), Alias: alias, // nothing about its work, its folder's path or its access level
			Accept: settings.MeshAccept, Related: related,
		}
		next[key] = ms
		want = append(want, ms)
	}
	h.meshPrev = next
	h.Mesh.Sync(ctx, want)
}

func (h *Host) titleOf(profileID, conversationID string) (string, error) {
	if h.TitleOf != nil {
		return h.TitleOf(profileID, conversationID)
	}
	return h.Store.ConversationTitle(profileID, conversationID)
}

// meshSessionFor is the mesh's view of one session as it is right now, for reading
// its inbox with the scope it has now and not the one of the last pass.
func (h *Host) meshSessionFor(profileID, conversationID string) (MeshSession, bool) {
	settings, err := h.Store.GetSettings(profileID, conversationID)
	if err != nil || !settings.MeshVisible || settings.MeshAccept == "none" {
		return MeshSession{}, false
	}
	related := []string{}
	if sessions, err := h.Store.ListSessions(profileID); err == nil {
		for _, x := range sessions {
			switch {
			case x.Parent == conversationID && x.State != StateStopped:
				related = append(related, x.ConversationID)
			case x.ConversationID == conversationID && x.Parent != "":
				if p, ok, err := h.Store.GetSession(profileID, x.Parent); err == nil && ok && p.State != StateStopped {
					related = append(related, x.Parent)
				}
			}
		}
	}
	return MeshSession{ProfileID: profileID, ConversationID: conversationID, Accept: settings.MeshAccept, Related: related}, true
}

// unlocked runs f without h.mu (which the caller holds) and takes it back, also if f panics.
func (h *Host) unlocked(f func() (Turn, error)) (Turn, error) {
	h.mu.Unlock()
	defer h.mu.Lock()
	return f()
}

// checkinIfDue runs a check-in pass when CheckinEvery has passed since the last.
func (h *Host) checkinIfDue() {
	if h.RequireConversations {
		if n, err := h.Store.SweepOrphans(); err != nil {
			h.logf("coder host: sweeping sessions of deleted conversations: %v", err)
		} else if n > 0 {
			h.logf("coder host: removed %d row(s) of deleted conversations", n)
		}
	}
	every := h.CheckinEvery
	if every <= 0 {
		every = 30 * time.Second
	}
	if now := h.Store.now(); now.Sub(h.lastCheckin) >= every {
		h.lastCheckin = now
		h.checkinPass(now)
		h.parkedPass()
	}
}

// checkinStillAllowed re-checks, when a host-made check-in is about to run, what
// allowed it to be queued: it can have waited, and the settings can have changed.
// It returns why not, or "".
func (h *Host) checkinStillAllowed(x Session, now time.Time) string {
	if boss, isBoss, err := h.Store.bossOf(x.ProfileID, x.ConversationID); err != nil {
		return readFailed + "whether the session is a boss's does not read: " + err.Error()
	} else if isBoss {
		return h.bossWakeStillAllowed(x, boss, now)
	}
	kids, err := h.liveChildren(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's children do not read: " + err.Error()
	}
	if kids == 0 && x.Unattended && x.Role != "child" { // a lead is checked on while its mission has open work: a failed read is not "no mission"
		if _, ok := h.missionOf(x.ProfileID, x.ConversationID); !ok {
			return readFailed + "the session's mission does not read"
		}
	}
	if reason := h.checkinTargetStillValid(x, kids); reason != "" {
		return reason
	}
	settings, err := h.Store.GetSettings(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's settings do not read: " + err.Error()
	}
	if !withinActiveHours(settings.ActiveHours, now) {
		return "outside the session's active hours"
	}
	streak, _, _, err := h.Store.CheckinStreak(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's turns do not read: " + err.Error()
	}
	if atLimit, stop := h.Store.streakLimit(x.ProfileID, x.ConversationID, settings, streak); stop != "" {
		return stop
	} else if atLimit {
		return "the session has had its check-ins in a row; it waits for a person"
	}
	return ""
}

// answerStillAllowed re-checks, when an answer note from a master or a default is
// about to run, that the session has not had CheckinLimit host-made turns in a row (checkinLimitOf: below a live
// open-ended run the run's limits apply instead).
func (h *Host) answerStillAllowed(x Session) string {
	settings, err := h.Store.GetSettings(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's settings do not read: " + err.Error()
	}
	streak, _, _, err := h.Store.CheckinStreak(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's turns do not read: " + err.Error()
	}
	if atLimit, stop := h.Store.streakLimit(x.ProfileID, x.ConversationID, settings, streak); stop != "" {
		return stop
	} else if atLimit {
		return "the session has had its host-made turns in a row; it waits for a person"
	}
	return ""
}

// masterSendStillAllowed re-checks, when a master's message to a child is about to
// run, that the session is still a child of a master that has not been stopped
// and has not had CheckinLimit host-made turns in a row without a person (checkinLimitOf: below a live open-ended
// run the run's limits apply instead). It returns why not, or "".
func (h *Host) masterSendStillAllowed(x Session) string {
	if x.Role != "child" || x.Parent == "" {
		return "the session is no longer a child session"
	}
	settings, err := h.Store.GetSettings(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's settings do not read: " + err.Error()
	}
	streak, _, _, err := h.Store.CheckinStreak(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's turns do not read: " + err.Error()
	}
	if atLimit, stop := h.Store.streakLimit(x.ProfileID, x.ConversationID, settings, streak); stop != "" {
		return stop
	} else if atLimit {
		return "the session has had its host-made turns in a row; it waits for a person"
	}
	return ""
}

// issuerStillAllowed is the check every command a master queued (c.Issuer != "") passes when it is about
// to run: the target x must still be a descendant of the issuer (the predicate the tools authorize with),
// and the issuer must still exist and not be stopped. A send from a paused master is held (hold is true:
// leave it pending, in order, like a send to a paused chat); a stop, pause or resume from a paused master
// still runs, so a master can always stop a runaway child. reason says why not when ok is false and hold
// is false. A command with no issuer is always allowed here.
func (h *Host) issuerStillAllowed(c Command, x Session) (ok bool, hold bool, reason string) {
	if c.Issuer == "" {
		return true, false, ""
	}
	below, err := h.Store.IsDescendantErr(c.ProfileID, c.Issuer, c.ConversationID)
	if err != nil {
		return false, true, readFailed + "the session's place in the tree does not read: " + err.Error()
	}
	if !below {
		return false, false, "the session is no longer a child of the master that sent this"
	}
	m, found, err := h.Store.GetSession(c.ProfileID, c.Issuer)
	if err != nil {
		return false, true, readFailed + "the session's master does not read: " + err.Error()
	}
	if !found || m.State == StateStopped {
		return false, false, "the session's master is gone or stopped"
	}
	if m.State == StatePaused && c.Kind == KindSend {
		return false, true, "the session's master is paused"
	}
	return true, false, ""
}

// busyChats are the chats whose own turn runs in this host, or did on the pass before: a master's send to one of
// them waits for work that is going on, so ExpireSendsExcept spares it. The pass before counts because a turn that
// ended since then frees the chat for the send that waited behind it, which this pass runs. A chat whose send waited
// for capacity on the pass before (the max_concurrent cap, or the open run's governor) is spared too: its send is not
// abandoned, it waits for a slot, so a spawned session's first message is not lost while its siblings run. MaxSendAge
// still bounds every send.
func (h *Host) busyChats() [][2]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := map[[2]string]bool{}
	for k := range h.live {
		if profile, conv, ok := strings.Cut(k, "\x00"); ok {
			now[[2]string{profile, conv}] = true
		}
	}
	out := make([][2]string, 0, len(now)+len(h.busyLast))
	for p := range now {
		out = append(out, p)
	}
	for p := range h.busyLast {
		if !now[p] {
			out = append(out, p)
		}
	}
	for _, p := range h.capHeld {
		if !now[p] && !h.busyLast[p] {
			out = append(out, p)
		}
	}
	h.busyLast = now
	return out
}
