package desktopctl

import (
	"slices"
	"time"

	"github.com/monoes/mono-agent/internal/procchain"
)

// A group is a mission: the process that starts its turn and every process
// under it. The helper finds them by the kernel's ancestry, not by what a
// caller says about itself, so a worker with its own session cannot step out of
// the mission's app list. A process that detaches from its parents does leave
// the group, and is then held by the rules and the user's allowances alone.

// ProcTable reads the process table.
type ProcTable interface {
	// Ancestors lists pid and its parents, nearest first.
	Ancestors(pid int) []int
	// Stamp tells one process from a later one with the same pid; "" is gone.
	Stamp(pid int) string
}

type realProcs struct{}

func (realProcs) Ancestors(pid int) []int {
	chain, _ := procchain.ChainOf(pid)
	return chain
}

func (realProcs) Stamp(pid int) string { return procchain.Stamp(pid) }

// missionLease is how long a mission may hold the desktop; it is given up as
// soon as its processes are gone.
const (
	missionLease  = 12 * time.Hour
	missionPrefix = "mission:"
)

// binding is one process tree bound to a mission.
type binding struct {
	stamp, group string
	apps         []string
}

func (b *Broker) procs() ProcTable {
	if b.Procs != nil {
		return b.Procs
	}
	return realProcs{}
}

// bind holds the caller's process tree to a mission's apps.
func (b *Broker) bind(c Caller, args RestrictArgs) error {
	stamp := b.procs().Stamp(c.PID)
	if c.PID <= 1 || stamp == "" {
		return Errorf(CodeUnavailable, "the calling process cannot be identified, so it cannot be held to a mission")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bound == nil {
		b.bound = map[int]binding{}
	}
	apps := append([]string{}, args.Apps...)
	if old, ok := b.bound[c.PID]; ok && old.stamp == stamp { // only narrower
		apps = slices.DeleteFunc(apps, func(n string) bool { return !listed(old.apps, App{Name: n, BundleID: n}) })
		args.Group = old.group
	}
	b.bound[c.PID] = binding{stamp: stamp, group: args.Group, apps: apps}
	return nil
}

// group is the mission the caller is part of: the outermost bound ancestor
// names it, and an app must be on every bound ancestor's list.
func (b *Broker) group(c Caller) (name string, apps []string, ok bool) {
	b.mu.Lock()
	n := len(b.bound)
	b.mu.Unlock()
	if n == 0 || c.PID <= 1 {
		return "", nil, false
	}
	for _, pid := range b.procs().Ancestors(c.PID) {
		b.mu.Lock()
		bd, found := b.bound[pid]
		b.mu.Unlock()
		if !found || b.procs().Stamp(pid) != bd.stamp {
			continue
		}
		if ok {
			apps = slices.DeleteFunc(apps, func(n string) bool { return !listed(bd.apps, App{Name: n, BundleID: n}) })
		} else {
			apps = append([]string{}, bd.apps...)
		}
		name, ok = bd.group, true
	}
	return name, apps, ok
}

// reap forgets the trees whose root is gone and frees the desktop of a mission
// that has none left.
func (b *Broker) reap() {
	b.mu.Lock()
	defer b.mu.Unlock()
	live := map[string]bool{}
	gone := map[string]bool{}
	for pid, bd := range b.bound {
		if b.procs().Stamp(pid) != bd.stamp {
			delete(b.bound, pid)
			gone[bd.group] = true
			continue
		}
		live[bd.group] = true
	}
	for g := range gone {
		if !live[g] {
			b.Lease.Release(missionPrefix + g)
		}
	}
}

// acquire takes the desktop for an action: a mission as a whole, else the one
// session.
func (b *Broker) acquire(c Caller, now time.Time) error {
	b.reap()
	if g, _, ok := b.group(c); ok {
		return b.Lease.Acquire(missionPrefix+g, missionLease, now)
	}
	return b.Lease.Acquire(hostSession(c.Session), actLease, now)
}

// holder is who has the desktop now.
func (b *Broker) holder() string {
	b.reap()
	return b.Lease.Holder(time.Now())
}
