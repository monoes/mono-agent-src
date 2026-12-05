package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// unitNeedsHost is coderhost.RunTurnsNeedTheHost: whether an open-ended run's turns run in a process group the host makes
// (macOS), which a new host cannot take over. A variable so a test can set it on any platform.
var unitNeedsHost = coderhost.RunTurnsNeedTheHost

// restartWouldStopARun is why `coder host restart` must not stop the running host (#1861): "" when it may. Where a run's turns run
// in a process group the host makes, a restart stops every open-ended run that is open, so it is refused until those runs are
// stopped. With no host running nothing is stopped. Runs that cannot be read refuse too: the restart cannot tell what it would
// stop.
func restartWouldStopARun(cfg *Deps) string {
	if !unitNeedsHost() || !hostRunning(cfg) {
		return ""
	}
	db, err := cfg.OpenDB()
	if err != nil {
		return fmt.Sprintf("the open-ended runs could not be read (%v), so it cannot tell whether a restart would stop one", err)
	}
	defer db.Close()
	profiles, err := coderhost.OpenRunProfiles(context.Background(), db.DB)
	if err != nil {
		return fmt.Sprintf("the open-ended runs could not be read (%v), so it cannot tell whether a restart would stop one", err)
	}
	if len(profiles) == 0 {
		return ""
	}
	stops := make([]string, len(profiles))
	for i, p := range profiles {
		stops[i] = "`monoagentcli " + DBPathFlag(cfg.DBPath()) + "--profile " + p + " doomsday stop`"
	}
	return "an open-ended run is open, and its turns run in a process group that a new host cannot take over, so a restart would stop it. " +
		"Stop the run first (" + strings.Join(stops, ", ") + "), then restart the host"
}
