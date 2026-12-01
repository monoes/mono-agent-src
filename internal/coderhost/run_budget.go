package coderhost

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/tasks"
)

// The run's budget counts the boss, its sessions and the judge (tasks.RunBudget). Every turn in the tree of an open-ended run
// starts only while the run's budget covers it:
//   - the boss's own turn runs under what is left of the run's budget (the lower of that and its session's own cap), and is
//     refused once the run's budget is used up;
//   - a turn of a session below the boss runs under its own cap, carved out of the boss's budget and already counted in
//     the run's total, and is refused once the run is committed past its budget.
//
// The refusal is the run waiting: nothing here stops the run.

// runBudgetSpent is the refusal of a turn by the run's budget. It matches errBudgetUsedUp (the callers that wait for a
// budget treat both alike) and tasks.ErrRunBudgetSpent.
type runBudgetSpent struct{ rb tasks.RunBudget }

func (e runBudgetSpent) Error() string { return e.rb.Words() }
func (e runBudgetSpent) Is(target error) bool {
	return target == errBudgetUsedUp || target == tasks.ErrRunBudgetSpent || target == tasks.ErrLimit
}

// runTurnCap lowers the cap of a turn (capUSD, capped: the session's own) to what the run's budget allows.
func (s *Store) runTurnCap(profileID, conversationID string, capUSD float64, capped bool) (float64, bool, error) {
	rb, ok, err := tasks.NewStore(s.db).RunBudgetOfConversation(context.Background(), profileID, conversationID)
	if err != nil {
		return 0, capped, fmt.Errorf("the run's budget could not be read, so the turn was not started: %w", err)
	}
	if !ok || !rb.Bounded() {
		return capUSD, capped, nil
	}
	if !rb.IsBoss {
		if rb.Over() {
			return 0, true, runBudgetSpent{rb}
		}
		return capUSD, capped, nil
	}
	if rb.Spent() {
		return 0, true, runBudgetSpent{rb}
	}
	if left := rb.LeftUSD(); !capped || left < capUSD {
		return left, true, nil
	}
	return capUSD, true, nil
}
