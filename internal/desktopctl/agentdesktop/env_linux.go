// UNTESTED: compile-checked only.

package agentdesktop

import (
	"context"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

const exeName = "agent-desktop"

func driverEnv(ctx context.Context, home, state string) []string {
	return append(desktopctl.SessionEnv(ctx), "PATH=/usr/bin:/bin", "HOME="+home, "AGENT_DESKTOP_HOME="+state)
}
