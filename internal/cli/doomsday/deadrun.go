package doomsday

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/stop"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// A run whose containment unit is gone cannot start a turn: every placement in it fails ("the unit is gone"), for every
// chat of the profile, while the run still reads as running. That is what a reboot leaves (the unit did not survive it),
// and on macOS a run's process group a later host cannot join. The owner's rule (#1817): the app may stop such a run by
// itself and say why; it never resumes it. The coder host checks once when it starts (StopDeadRun) and stops a dead run
// through the ordinary Stop order with its own cause, then ends the run's sessions and writes the reason into the chat.

// deadRunCause starts the cause the Stop order records for a run the app stopped because its unit is gone.
const deadRunCause = "unit gone"

// deadUnitReason says why generation gen of a running run cannot start a turn in this host, "" when it can or when that is
// not proven. Only a proof counts: an unreadable unit file or a unit whose identity cannot be proven is not a dead unit.
func (w Wiring) deadUnitReason(gen int64) string {
	rec, ok, err := w.RunDir.ReadUnitFile(uint64(gen))
	if err != nil || !ok {
		return ""
	}
	if w.Kernel != nil {
		if p, err := stop.ProveUnit(w.Kernel, rec); err == nil && p.Gone {
			if p.Cg != nil {
				p.Cg.Close()
			}
			why := "the run's containment unit is gone"
			if p.Note != "" {
				why += " (" + p.Note + ")"
			}
			return why
		} else if err == nil && p.Cg != nil {
			p.Cg.Close()
		}
	}
	return stop.StrandedUnit(w.RunDir, uint64(gen), os.Getpid())
}

// DeadRun is what StopDeadRun did: the generation it stopped and why, with the stop's own lines.
type DeadRun struct {
	Generation int64
	Why        string
	Stopped    bool
	Lines      []string
}

// StopDeadRun stops the profile's running run when its unit is proven gone, and says why. With no running run, or a run
// whose unit is alive (or not proven gone), it changes nothing and returns ok false. It never starts or resumes a run.
func (w Wiring) StopDeadRun(ctx context.Context) (DeadRun, bool, error) {
	if w.Store == nil {
		return DeadRun{}, false, nil
	}
	runs, err := w.Store.OpenRuns(ctx, w.Profile)
	if err != nil {
		return DeadRun{}, false, err
	}
	var run *store.Run
	for i := range runs {
		if runs[i].State == store.StateRunning {
			run = &runs[i]
		}
	}
	if run == nil {
		return DeadRun{}, false, nil
	}
	why := w.deadUnitReason(run.Generation)
	if why == "" {
		return DeadRun{}, false, nil
	}
	out := DeadRun{Generation: run.Generation, Why: cleanLine(why)}
	if w.Tokens == nil {
		return out, true, errors.New("token revocation is not wired; the dead run was not stopped")
	}
	rep := w.Stopper("host", w.ender()).Stop(ctx, uint64(run.Generation), run.CharterID, deadRunCause+": "+out.Why)
	out.Stopped = runEnded(rep)
	if !out.Stopped {
		out.Lines = rep.Lines()
		return out, true, nil
	}
	at := w.clock().Now()
	verdict := "stopped by the app: " + out.Why
	o := StopOutcome{Runs: []RunRef{{CharterID: run.CharterID, Generation: run.Generation}}, MarkerRecorded: true, IntentRecorded: true}
	ar := w.endRunSessions(ctx, o, verdict, deadRunMessage(out.Why, at), at)
	out.Lines = ar.Lines
	return out, true, nil
}

// deadRunMessage is the transcript message of a run the app stopped: when, and why. The run is not resumed: a new run is
// started from the chat.
func deadRunMessage(why string, at time.Time) string {
	return "Open-ended run stopped by the app at " + at.UTC().Format("2006-01-02 15:04:05") + " UTC: " + cleanLine(why) +
		". No turn of it could start. It is not resumed; start a new run from this chat to go on."
}

// String is the line the host prints for it.
func (d DeadRun) String() string {
	if !d.Stopped {
		return fmt.Sprintf("open-ended run (generation %d) cannot start a turn: %s; it is being stopped: %s", d.Generation, d.Why, strings.Join(d.Lines, "; "))
	}
	return fmt.Sprintf("open-ended run (generation %d) stopped by the app: %s", d.Generation, d.Why)
}
