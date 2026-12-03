package coderhost

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The check-in scheduler. It is deterministic code, not a model that sleeps: at
// each pass it looks at a master's children and, when the settings say it is
// time (or something happened), queues one short turn for the master with a
// digest of what it saw. Everything in the digest comes from the host's own
// records (ids, state words, turn status words, ages); no text an agent wrote
// reaches it, so a child cannot steer its master through its own status.

// Turns the host makes by itself carry the id prefix "checkin-"; CheckinStreak counts them. A later path that
// starts turns without a person (a wake-up from a message, a schedule) must use its own recognizable prefix and
// be counted the same way, or it would reset the limit.
//
// MinCheckinGap is the shortest time between two check-ins of one master, event
// triggers included.
const MinCheckinGap = time.Minute

// childFact is what is known of one child at a pass.
type childFact struct {
	ID       string `json:"id"`
	State    State  `json:"state"`
	Queued   int    `json:"queued"`
	LastTurn string `json:"last_turn"`   // id of its newest turn
	Status   string `json:"last_status"` // its status: active, completed, failed, cancelled, interrupted
	Silent   bool   `json:"silent"`      // running with no journal event for silent_minutes
	SilentMi int    `json:"-"`
}

type snapshot struct {
	Children []childFact  `json:"children"`
	Mission  *missionFact `json:"mission,omitempty"` // the master's own open task session, if any
	// EnqFail marks a snapshot kept after a check-in that could not be queued: its changes are still unannounced, so
	// the next try is by the timer (the interval), not at once by an event.
	EnqFail bool `json:"enqFail,omitempty"`
	// Rewake counts the wake-ups of a stuck mission lead with nothing changed since (checkin_rewake.go). It is kept
	// here so a host restart neither resets nor loses it, and is not part of the change signal.
	Rewake int `json:"rewake,omitempty"`
	// Boss is the tree of an open-ended run's boss (checkin_boss.go), with its count of wakes that found nothing new.
	Boss *bossFact `json:"boss,omitempty"`
	// Wait says why a stuck lead that was due a retry was not woken (waitBudget: its turn would be refused). It is
	// not part of the change signal.
	Wait string `json:"wait,omitempty"`
}

// waitBudget is snapshot.Wait for a lead whose next turn the budget would refuse.
const waitBudget = "budget"

// checkinPass looks at every master once. It never runs a turn: it queues a send.
func (h *Host) checkinPass(now time.Time) {
	if err := h.Store.RaiseBlockedTaskItems(); err != nil {
		h.logf("coder host: check-in: raising the blocked tasks' person items: %v", err)
	}
	sessions, err := h.Store.ListSessions("")
	if err != nil {
		h.logf("coder host: check-in: %v", err)
		return
	}
	// A boss's conversation is checked in on by the boss's own rules while its run is running, and not at all after. When
	// that does not read, every boss's conversation is left out of this pass (never looked at as an attended chat) and the
	// others are still looked at; when not even that reads, the pass ends.
	bosses, err := h.Store.bossRows("")
	if err != nil {
		h.logf("coder host: check-in: the bosses do not read: %v", err)
		if bosses, err = h.Store.bossConversations(); err != nil {
			h.logf("coder host: check-in: the bosses' conversations do not read: %v", err)
			return
		}
	}
	kids := map[string][]Session{}
	for _, x := range sessions {
		if x.Parent != "" && x.State != StateStopped && hostID.MatchString(x.ConversationID) {
			kids[x.ProfileID+"\x00"+x.Parent] = append(kids[x.ProfileID+"\x00"+x.Parent], x)
		}
	}
	for _, m := range sessions {
		children := kids[m.ProfileID+"\x00"+m.ConversationID]
		if boss, ok := bosses[m.ProfileID+"\x00"+m.ConversationID]; ok {
			if boss != 0 {
				h.bossCheckin(now, m, children, boss)
			}
			continue
		}
		if m.Role == "child" || (len(children) > 0 && m.Role != "master") {
			continue
		}
		// A master with children is looked at as before. A session without children (a mission lead) only
		// when checkinOne finds a running task session with open work bound to it.
		h.checkinOne(now, m, children)
	}
}

func (h *Host) checkinOne(now time.Time, m Session, children []Session) {
	// The session has to be free: a turn running, a pause, a command queued all mean
	// the master is being dealt with already. Nothing is recorded, so it is looked at
	// again on the next pass (one catch-up, never a pile).
	if !m.Unattended || m.State != StateIdle || m.TurnID != "" || h.Store.PendingFor(m.ProfileID, m.ConversationID) > 0 {
		return
	}
	// A mission budget that does not read still lets the look be recorded; nothing is queued below until it reads.
	if why := h.checkinTargetStillValid(m, len(children)); why != "" && !strings.HasPrefix(why, readFailed) {
		return
	}
	settings, err := h.Store.GetSettings(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: check-in for %s: settings: %v", m.ConversationID, err)
		return
	}
	prev, err := h.Store.GetCheckin(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		return
	}
	cur := h.snapshotOf(now, m.ProfileID, children, settings.SilentMinutes)
	curJSON, _ := json.Marshal(cur)
	nowStr := now.UTC().Format(timeLayout)
	remember := func() error {
		return h.Store.SaveCheckin(m.ProfileID, m.ConversationID, Checkin{At: nowStr, Snapshot: string(curJSON)})
	}

	// The mission is read only when a look is about to be recorded or acted on, after the cheap early
	// returns; a failed read keeps the last look's value so a transient error does not read as a change.
	withMission := func() {
		var was snapshot
		_ = json.Unmarshal([]byte(prev.Snapshot), &was)
		mission, ok := h.missionSince(m.ProfileID, m.ConversationID, was.Mission)
		if !ok {
			mission = was.Mission
		} else if mission != nil {
			mission.carryStalls(was.Mission)
			mission.Reeval = reevalReasons(was.Mission, mission)
		}
		cur.Mission = mission
		curJSON, _ = json.Marshal(cur)
	}

	last, _ := time.Parse(timeLayout, prev.At)
	if prev.At == "" || now.Before(last) {
		withMission()
		// First sight of this master, or the clock went back past the last look:
		// remember the children as they are and check in after one interval.
		if err := remember(); err != nil {
			h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		}
		return
	}
	// Spacing is measured from the end of the master's own last turn as well as from the
	// last check-in, so a long turn is not followed at once by another.
	streak, lastTurnEnd, lastFailed, err := h.Store.CheckinStreak(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		return // the limit cannot be checked, so nothing is queued
	}
	if now.Sub(last) < MinCheckinGap || (!lastTurnEnd.IsZero() && now.Sub(lastTurnEnd) < MinCheckinGap) || !withinActiveHours(settings.ActiveHours, now) {
		return
	}
	// Enough check-ins in a row with nobody having written to this master: it waits for a person (checkinLimitOf). A stuck
	// lead that was woken as often as it may be is still reported first, so a low limit does not hide it.
	atLimit, stop := h.Store.streakLimit(m.ProfileID, m.ConversationID, settings, streak)
	atLimit = atLimit || stop != ""
	withMission()
	var before snapshot
	_ = json.Unmarshal([]byte(prev.Snapshot), &before)
	events := triggeredEvents(before, cur, settings.CheckinTriggers)
	if lastFailed || before.EnqFail {
		events = nil // after a check-in turn that did not complete, or one that could not be queued, only the timer brings the next
	}
	interval := time.Duration(settings.CheckinMinutes) * time.Minute
	due := settings.CheckinMinutes > 0 && now.Sub(last) >= interval && (!lastFailed || now.Sub(lastTurnEnd) >= interval)
	changed := lookChanged(cur, prev.Snapshot)
	// The stuck-lead count carries over an unchanged look; a change or a person's turn (streak 0) resets it.
	if !changed && streak > 0 {
		cur.Rewake = before.Rewake
	}
	if before.Rewake > 0 && cur.Rewake == 0 {
		h.Store.dropStalled(m.ProfileID, m.ConversationID)
	}
	curJSON, _ = json.Marshal(cur)
	stuck := settings.SkipIfUnchanged && settings.CheckinMinutes > 0 && !changed && len(events) == 0 && len(children) == 0 &&
		!lastTurnEnd.IsZero() && cur.Mission.stuck()
	rewake := false
	// A mission lead whose last turn ended cleanly and moved the mission, with work still open, gets its next turn
	// MinCheckinGap after that turn rather than an interval later (#1826). Each such turn needs progress of its own (the
	// look is recorded with it), and the check-in limit and the budget bound them like any check-in.
	next := settings.CheckinMinutes > 0 && len(children) == 0 && !lastTurnEnd.IsZero() && !lastFailed &&
		cur.Mission.open() && cur.Mission.movedSince(before.Mission) && h.lastTurnCompleted(m)

	if stuck && cur.Rewake >= MaxRewakes {
		// Woken as often as it may be with nothing moving: it waits for the person, who is told.
		if err := h.Store.raiseStalled(m.ProfileID, m.ConversationID, cur.Mission.Sess); err != nil {
			h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		}
		if due && !lastFailed && !atLimit {
			if err := remember(); err != nil {
				h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
			}
		}
		return
	}
	if atLimit {
		return
	}
	switch {
	case len(events) > 0:
	case next && h.turnFits(m):
	case due && (!settings.SkipIfUnchanged || changed):
	case stuck && now.Sub(lastTurnEnd) >= RewakeBackoff[cur.Rewake]:
		if _, _, err := h.Store.TurnCap(m.ProfileID, m.ConversationID); errors.Is(err, errBudgetUsedUp) {
			// The turn would be refused: no retry is spent on it. The look records why the lead waits, and the
			// retry comes once the budget allows a turn again.
			cur.Wait = waitBudget
			curJSON, _ = json.Marshal(cur)
			h.logf("coder host: check-in for %s: the stuck lead is not woken: %v", m.ConversationID, err)
			if err := remember(); err != nil {
				h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
			}
			return
		}
		rewake = true
	case due && !lastFailed:
		// Nothing changed and the settings say skip: this counts as a look.
		if err := remember(); err != nil {
			h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		}
		return
	default:
		return
	}
	// The master may have been given something to do since it was read at the top of the
	// pass; the view is read again so a check-in does not start behind a person's message.
	if fresh, ok, err := h.Store.GetSession(m.ProfileID, m.ConversationID); err != nil || !ok || h.checkinTargetStillValid(fresh, len(children)) != "" ||
		fresh.State != StateIdle || fresh.TurnID != "" || h.Store.PendingFor(m.ProfileID, m.ConversationID) > 0 {
		return
	}
	reason := "scheduled"
	switch {
	case len(events) > 0:
		reason = strings.Join(events, ", ")
	case next && !due:
		reason = "your last turn moved the mission and work is still open"
	}
	if rewake {
		cur.Rewake++
		curJSON, _ = json.Marshal(cur)
		reason = fmt.Sprintf("no progress since the last check-in, retry %d of %d", cur.Rewake, MaxRewakes)
	}
	turn := make([]byte, 8)
	_, _ = rand.Read(turn)
	// The check-in and the new baseline are written in ONE transaction: either both stand or neither does. A reason is
	// therefore never used up by a check-in that was not sent, and never sent twice for want of a baseline that was not
	// saved (a failure or a crash between two writes cannot leave the command queued with the old baseline).
	if _, err := h.Store.EnqueueWithCheckin(Command{
		ProfileID: m.ProfileID, ConversationID: m.ConversationID, Kind: KindSend,
		TurnID: "checkin-" + hex.EncodeToString(turn), Message: digestText(reason, cur) + h.steerLine(m.ProfileID, len(cur.Children)),
	}, Checkin{At: nowStr, Snapshot: string(curJSON)}); err != nil {
		h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		// Nothing was queued and the look is not recorded: the changes it found (a re-evaluation reason among them)
		// are found again at the next look. Only the time moves on, and the old snapshot is marked so that an event does
		// not bring the retry before the interval: a queue that keeps failing is tried once per interval.
		retry := before
		retry.EnqFail = true
		b, _ := json.Marshal(retry)
		if err := h.Store.SaveCheckin(m.ProfileID, m.ConversationID, Checkin{At: nowStr, Snapshot: string(b)}); err != nil {
			h.logf("coder host: check-in for %s: %v", m.ConversationID, err)
		}
	}
}

func (h *Host) snapshotOf(now time.Time, profileID string, children []Session, silentMinutes int) snapshot {
	var out snapshot
	for _, c := range children {
		if !hostID.MatchString(c.ConversationID) {
			continue // an id that would not be safe in the master's prompt is left out of it
		}
		id, status := h.Store.LastTurn(profileID, c.ConversationID)
		f := childFact{ID: c.ConversationID, State: c.State, Queued: h.Store.PendingFor(profileID, c.ConversationID), LastTurn: id, Status: status}
		if c.State == StateRunning && c.TurnID != "" {
			// Quiet since the newest event of the turn that is running now (or since it began).
			if since := h.Store.TurnActivity(profileID, c.ConversationID, c.TurnID); !since.IsZero() {
				f.SilentMi = int(now.Sub(since) / time.Minute)
				f.Silent = f.SilentMi >= silentMinutes
			}
		}
		out.Children = append(out.Children, f)
	}
	sort.Slice(out.Children, func(i, j int) bool { return out.Children[i].ID < out.Children[j].ID })
	return out
}

// hostID is what a conversation id must look like to be put in a prompt.
var hostID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// triggeredEvents names the events that happened between two snapshots and that
// the settings ask to check in on. A turn counts when it newly reached an end
// state: a new turn that ended, or the one that was running at the last snapshot
// and has ended since. child_question and budget_80 are settings too, but nothing
// records a question or a spend yet, so they never fire; likewise a child is never
// "waiting for the user" yet, so child_blocked fires for a pause only.
func triggeredEvents(before, now snapshot, enabled []string) []string {
	on := map[string]bool{}
	for _, e := range enabled {
		on[e] = true
	}
	old := map[string]childFact{}
	for _, c := range before.Children {
		old[c.ID] = c
	}
	ended := func(status string) bool {
		return status == "completed" || status == "failed" || status == "interrupted"
	}
	found := map[string]bool{}
	for _, c := range now.Children {
		o, known := old[c.ID]
		if !known {
			continue
		}
		newlyEnded := ended(c.Status) && (c.LastTurn != o.LastTurn || !ended(o.Status))
		switch {
		case newlyEnded && c.Status == "completed":
			found["child_finished"] = true
		case newlyEnded:
			found["child_failed"] = true
		}
		if (c.State == StateWaitingUser || c.State == StatePaused) && o.State != c.State {
			found["child_blocked"] = true
		}
		if c.Silent && !o.Silent {
			found["child_silent"] = true
		}
	}
	var out []string
	for e := range found {
		if on[e] {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// digestText is the master's prompt for a check-in: facts only.
func digestText(reason string, s snapshot) string {
	var b strings.Builder
	if len(s.Children) == 0 {
		fmt.Fprintf(&b, "[CHECK-IN] Progress check (%s). Your mission, as the host sees it now:\n", reason)
	} else {
		fmt.Fprintf(&b, "[CHECK-IN] Progress check (%s). The sessions you coordinate, as the host sees them now:\n", reason)
	}
	childLines(&b, s)
	b.WriteString(missionLine(s.Mission))
	if len(s.Children) == 0 {
		b.WriteString("Read mission_status and move the open tasks forward. Do not redo finished work. This message was written by the host, not by the person.")
		return b.String()
	}
	b.WriteString("Review them and give each the direction it needs. Do not redo finished work. This message was written by the host, not by the person or by any of these sessions.")
	return b.String()
}

// childLines writes one line per child: its state, its last turn's status and what is queued for it.
func childLines(b *strings.Builder, s snapshot) {
	for _, c := range s.Children {
		last := "no turn yet"
		switch c.Status {
		case "active", "completed", "failed", "cancelled", "interrupted":
			last = c.Status
		case "":
		default:
			last = "unknown"
		}
		fmt.Fprintf(b, "- %s: %s; last turn %s; %d message(s) queued", c.ID, c.State, last, c.Queued)
		if c.Silent {
			fmt.Fprintf(b, "; no activity for %d min", c.SilentMi)
		}
		b.WriteString("\n")
	}
}

// withinActiveHours says whether now falls in "HH:MM-HH:MM" (local time; a window
// that crosses midnight works); "" is always.
func withinActiveHours(window string, now time.Time) bool {
	if window == "" {
		return true
	}
	var sh, sm, eh, em int
	if _, err := fmt.Sscanf(window, "%d:%d-%d:%d", &sh, &sm, &eh, &em); err != nil {
		return false // an unreadable window (not written through the settings) means no unattended turns
	}
	local := now.Local()
	cur := local.Hour()*60 + local.Minute()
	start, end := sh*60+sm, eh*60+em
	if start <= end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

// steerLine tells a master the exact command that reaches its sessions: a turn's token does not pin
// the profile and the CLI reads none from the environment, so the command carries it; and it is not
// whatever `monomind` happens to be first on the PATH. "" when the host has no command to give or
// the master has no session to reach.
func (h *Host) steerLine(profileID string, children int) string {
	if h.SteerCommand == nil || children == 0 {
		return ""
	}
	cli := h.SteerCommand(profileID)
	if cli == "" {
		return ""
	}
	return "\nTo direct a session run `" + cli + " coder sessions send <session-id> \"<message>\"`; `" + cli +
		" coder sessions status` shows them. Use this command (not `monomind`): it already names the profile."
}
