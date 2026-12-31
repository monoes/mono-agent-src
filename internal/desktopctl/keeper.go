package desktopctl

import "context"

// Keeper is the coder host's side of a run grant: it names the turn processes
// it starts and renews the grant while the run goes on. It grants nothing; the
// helper believes it only if the grant names this process.
type Keeper struct {
	PID  int
	Call func(ctx context.Context, req Request) (Response, error)
	// Running says the run is still running within its budget.
	Running func(ctx context.Context, run GrantRun) (bool, error)
}

func (k *Keeper) grant(ctx context.Context) *GrantInfo {
	res, err := k.Call(ctx, Request{Op: OpRunGrant, Grant: GrantArgs{Action: GrantStatus}})
	if err != nil || res.Grant == nil || res.Grant.Keeper != k.PID {
		return nil
	}
	return res.Grant
}

func (k *Keeper) send(ctx context.Context, a GrantArgs) {
	// A lost message only takes away: the grant lapses.
	_, _ = k.Call(ctx, Request{Op: OpRunGrant, Grant: a})
}

// Started names a turn process of the run.
func (k *Keeper) Started(ctx context.Context, role, conversation string, run GrantRun, pid int) {
	if role != "" && k.grant(ctx) != nil {
		k.send(ctx, GrantArgs{Action: GrantEnroll, Role: role, Conversation: conversation, Run: run, PID: pid})
	}
}

// Tick renews the grant, or ends it when the run no longer runs. A state that
// cannot be read does neither, so the grant lapses.
func (k *Keeper) Tick(ctx context.Context) {
	g := k.grant(ctx)
	if g == nil || !g.Bound {
		return
	}
	switch running, err := k.Running(ctx, g.Run); {
	case err != nil:
	case running:
		k.send(ctx, GrantArgs{Action: GrantRenew})
	default:
		k.send(ctx, GrantArgs{Action: GrantEnd})
	}
}

// Launch is what the start of an open-ended run asks a desktop grant for.
type Launch struct {
	Profile, Goal, Budget string
	Passwords, Secrets    []string // apps and vault entry names ticked at launch
	SecretUses            int
}

// LaunchInfo is what the launch checks found that the user should know.
type LaunchInfo struct{ Notes []string }
