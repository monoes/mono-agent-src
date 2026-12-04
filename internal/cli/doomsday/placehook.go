package doomsday

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/monoes/mono-agent/internal/doomsday/stop"
)

// PlaceHook is the placement hook of a launcher that starts a tool process for a coder turn: it is called with
// the command before Start. A nil error with no run open leaves cmd untouched; with a run open cmd starts BORN in a
// ticket cgroup of the run's containment unit (no hold stub is needed for it); an error means cmd must not be started.
// profile and conv name the turn's profile and conversation for the refusal text.
type PlaceHook func(cmd *exec.Cmd, profile, conv string) error

var _ PlaceHook = (*HostGate)(nil).PlaceCmd

// PlaceCmd is the PlaceHook of the host's gate. The ticket cgroup is released when cmd is garbage collected (the
// process outlives this call); Stop's EndUnit ends what is left. It reads the open run on every call, so a run
// that starts or stops after the host was built is seen.
func (g *HostGate) PlaceCmd(cmd *exec.Cmd, profile, conv string) error {
	pl, err := g.placer(profile, conv)
	if err != nil || pl == nil {
		return err
	}
	return pl.PlaceLeased(cmd)
}

// PlaceRelease is PlaceCmd for a launcher that completes the placement itself (stop.Placement.PlaceCommit): release is
// called once Start returned (the process exists, or failed to start) and is never nil on success. It closes the ticket
// cgroup's descriptor (Linux), or puts the suspended process in the run's job and resumes it (Windows); its error means
// the process never ran and was ended, so the start failed. With no run open cmd is untouched and release does nothing;
// with a run open and a unit that cannot be placed in, the error means cmd must not be started.
// It is the shape chat.RunHooks.Place takes.
func (g *HostGate) PlaceRelease(cmd *exec.Cmd, profile, conv string) (release func() error, err error) {
	pl, gen, err := g.placerRun(profile, conv)
	if err != nil {
		return nil, err
	}
	g.noteStart(conv, gen)
	if pl == nil {
		return func() error { return nil }, nil
	}
	return pl.PlaceCommit(cmd)
}

// PlaceRequired says whether a turn must be placed: true while the profile has an open run, false with none. A launch that cannot be
// placed (legacy) is refused only when it is true, so a host with no run starts its turns as it always did. Another profile's turn
// is never placed: false. An error (the run state cannot be read, another profile that has an open run or whose runs cannot be
// counted) must refuse the launch.
func (g *HostGate) PlaceRequired(profile, conv string) (bool, error) {
	pl, err := g.placer(profile, conv)
	return pl != nil, err
}

// newPlacer is stop.NewPlacer; a seam so a test can hand the gate the placement of a unit kind the test host does not use.
var newPlacer = stop.NewPlacer

// placer returns the placer of the profile's open run, nil with no run open.
func (g *HostGate) placer(profile, conv string) (stop.Placement, error) {
	pl, _, err := g.placerRun(profile, conv)
	return pl, err
}

// placerRun is placer with the generation of the run it belongs to.
func (g *HostGate) placerRun(profile, conv string) (stop.Placement, int64, error) {
	gov, err := g.Governs(profile)
	if err != nil {
		return nil, 0, err // another profile with an open run of its own (hostgate_foreign.go)
	}
	if !gov {
		return nil, 0, nil // another profile's turn starts plainly (hostgate_foreign.go)
	}
	runs, err := g.Store.OpenRuns(context.Background(), g.Profile)
	if g.activity().failOpen(runs, err, g.RunDir, g.Store, g.Profile) {
		return nil, 0, nil // no run is known and the table cannot be listed: nothing to place
	}
	if err != nil {
		return nil, 0, fmt.Errorf("the run state cannot be read (conversation %s): %w", conv, err)
	}
	if len(runs) == 0 {
		return nil, 0, nil
	}
	pl, err := newPlacer(g.Kernel, g.RunDir, uint64(runs[0].Generation))
	if err != nil {
		return nil, 0, fmt.Errorf("conversation %s: %w", conv, err)
	}
	return pl, runs[0].Generation, nil
}
