package missionpursuit

import (
	"context"
	"database/sql"
	"fmt"
)

// The work of a session tree as the host recorded it, for the progress judge of both modes (#1818): the judge is given facts the
// app records itself (counts of tasks by the host's own buckets, evidence rows of verified tasks, the newest evidence id), never a
// word an agent wrote.

// WorkFacts counts the tasks of a session and of the sessions below it (at most four levels, epics left out), in the scorer's
// buckets: done only when the host verified it; failed when archived or blocked after a failed verification; blocked otherwise;
// everything else open. Evidence is the artifact rows of verified tasks and EvidenceSeq the highest artifact id of any task of
// the tree (a change signal only: an agent can add rows).
type WorkFacts struct {
	Done, Failed, Blocked, Open int
	Evidence                    int
	EvidenceSeq                 int64
}

// workTreeCTE is the session and the sessions below it, of one profile, four levels deep at most.
const workTreeCTE = `WITH RECURSIVE tree(id, d) AS (SELECT id, 0 FROM task_sessions WHERE id = ?1 AND profile_id = ?2
	UNION SELECT s.id, tree.d + 1 FROM task_sessions s JOIN tree ON s.parent_session_id = tree.id WHERE s.profile_id = ?2 AND tree.d < 4) `

// ReadWorkFacts reads the work of the session tree rooted at root, in one read-only transaction.
func ReadWorkFacts(ctx context.Context, db *sql.DB, profileID string, root int64) (WorkFacts, error) {
	var f WorkFacts
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return f, fmt.Errorf("missionpursuit: reading the work: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // read only
	var total int
	err = tx.QueryRowContext(ctx, workTreeCTE+`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN t.status = 'done' AND t.verified = 1 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN t.status = 'archived' OR (t.status <> 'done' AND t.blocked = 1 AND t.retries > 0) THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN t.status NOT IN ('done', 'archived') AND t.blocked = 1 AND t.retries = 0 THEN 1 ELSE 0 END), 0)
		FROM tasks t WHERE t.session_id IN (SELECT id FROM tree) AND t.kind <> 'epic'`, root, profileID).Scan(&total, &f.Done, &f.Failed, &f.Blocked)
	if err != nil {
		return f, fmt.Errorf("missionpursuit: reading the work: %w", err)
	}
	f.Open = max(total-f.Done-f.Failed-f.Blocked, 0)
	err = tx.QueryRowContext(ctx, workTreeCTE+`SELECT
		COALESCE(SUM(CASE WHEN t.kind <> 'epic' AND t.status = 'done' AND t.verified = 1 THEN 1 ELSE 0 END), 0), COALESCE(MAX(a.id), 0)
		FROM task_artifacts a JOIN tasks t ON t.id = a.task_id WHERE t.session_id IN (SELECT id FROM tree)`, root, profileID).Scan(&f.Evidence, &f.EvidenceSeq)
	if err != nil {
		return f, fmt.Errorf("missionpursuit: reading the evidence: %w", err)
	}
	return f, nil
}

// Line is the work in fixed words and numbers.
func (f WorkFacts) Line() string {
	return fmt.Sprintf("work (host record): %d tasks verified done, %d open, %d blocked, %d failed; %d evidence rows on verified tasks", f.Done, f.Open, f.Blocked, f.Failed, f.Evidence)
}

// CheckEvidence is what the latest goal check recorded about one criterion, in fixed words, ids and closed enums: its result
// (machine) or the person's answer (rubric).
func CheckEvidence(gc GoalChecks, criterion string) string {
	l := gc.Latest
	if l == nil {
		return "no goal check yet"
	}
	head := fmt.Sprintf("goal check %d (round %d, %s)", l.ID, l.Round, orState(l.Outcome, l.State))
	for _, c := range l.Machine {
		if c.ID == criterion {
			return fmt.Sprintf("%s: measured by the host: %s", head, c.Result)
		}
	}
	for _, c := range l.Rubric {
		if c.ID == criterion {
			return fmt.Sprintf("%s: the person's answer: %s", head, c.Result)
		}
	}
	return head + ": not measured"
}

func orState(outcome, state string) string {
	if outcome != "" {
		return outcome
	}
	return state
}
