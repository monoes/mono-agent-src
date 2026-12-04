package doomsday

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// The coder host serves every profile of the database, but its gate governs the open-ended runs of one profile: the one the host
// was started for. A turn of any other profile is never refused because of that, whatever the chat's mode: it starts plainly, as on
// a host without the mode. When that profile has open-ended runs of its own, the host says so on stderr and names them, once
// for each set of runs it sees.

var _ coderhost.ProfileGate = (*HostGate)(nil)

// Governs implements coderhost.ProfileGate: true for the gate's own profile (and a dispatch that names none), false for any other.
func (g *HostGate) Governs(profile string) bool {
	if profile == "" || profile == g.Profile {
		return true
	}
	if note := g.foreignRunsNote(profile); note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
	return false
}

// foreignRunsNote is the warning about profile's open-ended runs, or "" when it has none, its runs cannot be read, or the same
// runs were already named.
func (g *HostGate) foreignRunsNote(profile string) string {
	runs, err := g.Store.OpenRuns(context.Background(), profile)
	if err != nil {
		return ""
	}
	names := make([]string, len(runs))
	for i, r := range runs {
		names[i] = fmt.Sprintf("generation %d (%s, %s)", r.Generation, r.CharterID, r.State)
	}
	list := strings.Join(names, ", ")
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.warned == nil {
		g.warned = map[string]string{}
	}
	if g.warned[profile] == list {
		return ""
	}
	g.warned[profile] = list
	if list == "" {
		return ""
	}
	return fmt.Sprintf("doomsday: warning: profile %s has open-ended runs this coder host does not govern (it governs profile %s): %s. "+
		"Its turns start anyway; `monoagentcli --profile %s doomsday stop` closes them.", profile, g.Profile, list, profile)
}
