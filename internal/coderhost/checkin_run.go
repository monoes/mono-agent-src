package coderhost

import (
	"context"

	"github.com/monoes/mono-agent/internal/tasks"
)

// A session below the boss of an open-ended run (a mission lead, a worker, a direction or research session the boss's tree
// spawned) has no person attending it. When the run has a budget and the session's spend is counted in the run's total (it
// and every session between it and the boss hold a cap carved from the one above), the run's own limits bound its
// host-made turns rather than the streak limit of an attended chat (Settings.CheckinLimit): they run only while the run is
// live (runLive: the run and the boss's session run, the run's budget is not used up, the boss is not paused for want of
// progress) and stop at RunCheckinBackstop in a row. Below a live run with no budget, or for a session with no cap of its
// own on that chain, CheckinLimit still applies. Once the run is not live the session gets none. A session in no run keeps
// CheckinLimit.
//
// Membership is read from the host's own rows each time a turn is about to run or be queued: the coder sessions' parent
// links up to the root conversation, and whether that root is a boss's (bossOf).

// RunCheckinBackstop is the most host-made turns in a row one session below a live run's boss may have without a person.
// The run's budget, Stop, the finish and the boss's pause are what bound the run; this only keeps a fault from looping a
// session for ever.
const RunCheckinBackstop = 500

// runAbove finds the boss above the session in the coder tree. below is false when the session's root is not a boss's
// conversation or is the session itself (the boss has rules of its own). boss is the boss's task session while its run and
// its session run, else 0. capped says that the session and every session between it and the boss have a cap of their
// own (budget_usd > 0), so what they spend is carved from a hold the run's total counts.
func (s *Store) runAbove(profileID, conversationID string) (boss int64, below, capped bool, err error) {
	root, seen := conversationID, map[string]bool{}
	capped = true
	for i := 0; ; i++ {
		if seen[root] || i > maxTreeWalk {
			return 0, false, false, nil // a broken chain is no run's
		}
		seen[root] = true
		x, ok, err := s.GetSession(profileID, root)
		if err != nil {
			return 0, false, false, err
		}
		if !ok || x.Parent == "" {
			break
		}
		if capped {
			b, err := s.Budget(profileID, root)
			if err != nil {
				return 0, false, false, err
			}
			capped = b > 0
		}
		root = x.Parent
	}
	if root == conversationID {
		return 0, false, false, nil
	}
	boss, isBoss, err := s.bossOf(profileID, root)
	if err != nil || !isBoss {
		return 0, false, false, err
	}
	return boss, true, capped, nil
}

// runLive says why the run of the boss session (0: its run is not running) is not live, or "".
func (s *Store) runLive(profileID string, boss int64) string {
	if boss == 0 {
		return "the open-ended run above the session is not running: it gets no host-made turns"
	}
	if why := s.bossWakeBlocked(profileID, boss); why != "" {
		return why
	}
	paused, err := s.BossWakePaused(profileID, boss)
	if err != nil {
		return readFailed + "whether the run's boss is paused does not read: " + err.Error()
	}
	if paused {
		return "the boss of the open-ended run above the session is paused: it gets no host-made turns"
	}
	return ""
}

// checkinLimitOf is the number of host-made turns in a row, with no message from a person between, after which the
// session waits: settings.CheckinLimit, or RunCheckinBackstop below the boss of a live open-ended run that has a budget,
// for a session whose spend the run's total counts (runAbove's capped). stop says why the session may have none at all
// now (below a run that is not live, or a read that failed), else "".
func (s *Store) checkinLimitOf(profileID, conversationID string, settings Settings) (limit int, stop string) {
	boss, below, capped, err := s.runAbove(profileID, conversationID)
	if err != nil {
		return 0, readFailed + "the session's place in an open-ended run does not read: " + err.Error()
	}
	if !below {
		return settings.CheckinLimit, ""
	}
	if why := s.runLive(profileID, boss); why != "" {
		return 0, why
	}
	if !capped {
		return settings.CheckinLimit, ""
	}
	rb, ok, err := tasks.NewStore(s.db).RunBudgetOf(context.Background(), profileID, boss)
	if err != nil {
		return 0, readFailed + "the run's budget does not read: " + err.Error()
	}
	if !ok || !rb.Bounded() {
		return settings.CheckinLimit, ""
	}
	return RunCheckinBackstop, ""
}

// EffectiveCheckinLimit is checkinLimitOf for a view: the limit the host applies to the session's host-made turns in a
// row now, and why it may have none at all (stop), else "".
func (s *Store) EffectiveCheckinLimit(profileID, conversationID string, settings Settings) (limit int, stop string) {
	return s.checkinLimitOf(profileID, conversationID, settings)
}

// streakLimit says whether a session with streak host-made turns in a row is at its limit (checkinLimitOf), and why it
// may have none at all now (stop), else "".
func (s *Store) streakLimit(profileID, conversationID string, settings Settings, streak int) (atLimit bool, stop string) {
	limit, stop := s.checkinLimitOf(profileID, conversationID, settings)
	return stop == "" && streak >= limit, stop
}
