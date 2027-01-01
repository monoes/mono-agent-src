//go:build !linux && !windows

package agentdesktop

import "context"

const exeName = "agent-desktop"

func driverEnv(_ context.Context, home, state string) []string {
	return []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + home, "AGENT_DESKTOP_HOME=" + state}
}
