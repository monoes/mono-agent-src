package doomsday

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// The coder host serves every profile of the database, but its gate governs the open-ended runs of one profile: the one the host
// was started for. A turn of another profile that has no open-ended run starts plainly, as on a host without the mode. A profile
// that has one is not governed here (its unit, stamp, tickets and stop marker are its own host's), so every dispatch of it is
// refused, as is every dispatch of a profile whose runs cannot be counted.

var _ coderhost.ProfileGate = (*HostGate)(nil)

// Governs implements coderhost.ProfileGate: true for the gate's own profile (and a dispatch that names none). Another profile is
// not governed: false when it has no open-ended run, an error wrapping coderhost.ErrDispatchRefused when it has one or its runs
// cannot be counted.
func (g *HostGate) Governs(profile string) (bool, error) {
	if profile == "" || profile == g.Profile {
		return true, nil
	}
	if g.ForeignOpenRuns == nil {
		return false, g.foreignRefusal(profile, fmt.Errorf("its open-ended runs cannot be counted here"))
	}
	n, err := g.ForeignOpenRuns(context.Background(), profile)
	if err != nil {
		return false, g.foreignRefusal(profile, fmt.Errorf("its open-ended runs cannot be counted: %w", err))
	}
	if n > 0 {
		return false, g.foreignRefusal(profile, nil)
	}
	return false, nil
}

// foreignRefusal is the refusal of every dispatch of profile, which this host does not govern: why is nil when the profile has
// an open-ended run, else why its runs could not be counted.
func (g *HostGate) foreignRefusal(profile string, why error) error {
	what := "has an open-ended run"
	if why != nil {
		what = "may have an open-ended run (" + why.Error() + ")"
	}
	return fmt.Errorf("%w: profile %s %s, and this coder host governs profile %s, so the turn was not started. "+
		"Stop the run with `monoagentcli %s--profile %s doomsday stop`, or restart the host for that profile "+
		"(`monoagentcli %scoder host stop`, then send from profile %s)",
		coderhost.ErrDispatchRefused, profile, what, g.Profile, g.DBFlag, profile, g.DBFlag, profile)
}

// OpenRunCount is HostGate.ForeignOpenRuns over db: the count of the profile's runs that are not quiescent. It reads the state
// column only, without the run rows' MACs, which verify under that profile's own key.
func OpenRunCount(db *sql.DB) func(ctx context.Context, profile string) (int, error) {
	return func(ctx context.Context, profile string) (int, error) {
		var n int
		err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_runs WHERE profile = ? AND state <> 'quiescent'`, profile).Scan(&n)
		return n, err
	}
}
