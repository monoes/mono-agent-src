package desktopctl

import (
	"sync"
	"time"
)

// Lease is the machine-wide right to act: one session at a time. An act takes
// a short one by itself; a mission holds a longer one for its whole run.
type Lease struct {
	mu     sync.Mutex
	holder string
	until  time.Time
}

// Acquire takes or extends the lease for session. It never shortens it.
func (l *Lease) Acquire(session string, ttl time.Duration, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder != "" && l.holder != session && now.Before(l.until) {
		return Errorf(CodeBusy, "another agent is using the desktop until %s", l.until.Format(time.TimeOnly))
	}
	if l.holder != session {
		l.holder, l.until = session, time.Time{}
	}
	if u := now.Add(ttl); u.After(l.until) {
		l.until = u
	}
	return nil
}

// Release gives the lease up if session holds it.
func (l *Lease) Release(session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder == session {
		l.holder = ""
	}
}

// Clear drops any holder (stop).
func (l *Lease) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holder = ""
}

// Holder is the session holding the lease now, or "".
func (l *Lease) Holder(now time.Time) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.until) {
		return l.holder
	}
	return ""
}
