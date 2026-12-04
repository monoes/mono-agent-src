package task

import (
	"context"
	"database/sql"
	"fmt"
	"io"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/missionpursuit"
)

// fillPursuitWaitView fills a pursuit_waiting item (#1833): the mission, the reason its pursuit waits for the person in plain words
// and what they can do, all host-written. When the goal check's criteria wait for the person's answers it names the check, which
// `task session goal check` shows with its dossier and `task session goal answer` answers.
func fillPursuitWaitView(ctx context.Context, v *personItemView, db *sql.DB, profileID string, it coderhost.PersonItem) {
	v.SessionID = it.RefID
	_ = db.QueryRowContext(ctx, `SELECT title FROM task_sessions WHERE id = ? AND profile_id = ?`, it.RefID, profileID).Scan(&v.Title)
	pr, err := missionpursuit.NewStore(db).GetProgress(ctx, profileID, it.RefID)
	if err != nil {
		return
	}
	v.Waiting, v.WaitingWhy = pr.Waiting, pr.Why
	v.Next = missionpursuit.NextLine(false, pr.Waiting, pr.Seen, true)
	v.NextAction = missionpursuit.NextAction(false, pr.Waiting, pr.Seen, true)
	if pr.Waiting != "goal-answer" {
		return
	}
	if f, err := missionpursuit.ReadCheckFacts(ctx, db, it.RefID, 0); err == nil && f.AwaitingPerson {
		v.CheckID = f.LatestID
	}
}

func writePursuitWaitLine(w io.Writer, v personItemView) {
	fmt.Fprintf(w, "%s  session #%d  %s  (%s)\n", v.Kind, v.SessionID, taskCut(v.Title, 60), orNone(v.Waiting))
	if v.WaitingWhy != "" {
		fmt.Fprintf(w, "    %s\n", v.WaitingWhy)
	}
	if v.CheckID != 0 {
		fmt.Fprintf(w, "    goal check #%d waits for your answers: task session goal check %d shows it and how to answer (task session goal answer)\n", v.CheckID, v.SessionID)
	}
	if v.Next != "" {
		fmt.Fprintf(w, "    next: %s\n", v.Next)
	}
}
