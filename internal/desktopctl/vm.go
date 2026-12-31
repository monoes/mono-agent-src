package desktopctl

import (
	"context"
	"errors"
	"strings"
)

// The disposable VM is reached through the same broker as this machine's
// desktop, so its actions have the same rules, approvals, record, limits, lease
// and stop. The operations have names of their own: a helper that does not know
// them refuses, and can never carry one out on the real desktop.
const (
	OpVMApps    = "vm_apps"
	OpVMRequest = "vm_request"
	OpVMSee     = "vm_see"
	OpVMAct     = "vm_act"
)

var vmOps = map[string]string{OpVMApps: OpApps, OpVMRequest: OpRequest, OpVMSee: OpSee, OpVMAct: OpAct}

// vmSession keeps observations, refusals and loops of the VM apart from those
// of this machine. The lease and a session's narrowing are not split by it.
const vmSession = "vm:"

func hostSession(session string) string { return strings.TrimPrefix(session, vmSession) }

// vmCall turns a vm_* operation into the plain one for a VM caller.
func (b *Broker) vmCall(c Caller, op string) (Caller, string, error) {
	plain, ok := vmOps[op]
	if !ok {
		return c, op, nil
	}
	if b.DriverFor == nil {
		return c, op, Errorf(CodeUnavailable, "this helper has no VM driver")
	}
	c.VM, c.Session = true, vmSession+c.Session
	return c, plain, nil
}

// vmApp is the identity of a VM app that is not running. VM identities never
// match an app of this machine.
func vmApp(name string) App { return App{Name: name, BundleID: "vm." + strings.ToLower(name)} }

func notRunning(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == CodeInvalid && strings.HasPrefix(e.Msg, "no running app")
}

// wholeScreen refuses a VM screenshot unless everything it can show may be
// looked at: it is the whole screen, not one window.
func (b *Broker) wholeScreen(ctx context.Context, c Caller) error {
	apps, err := b.driver(c).Apps(ctx)
	if err != nil {
		return driverError(err)
	}
	for _, a := range apps {
		if a.Presentation == "background" {
			continue
		}
		if CategoryOf(a) == CategoryBrowser || b.mayLook(c, a) != nil {
			return Errorf(CodeForbidden, "a VM screenshot shows the whole VM screen, and %s on it may not be captured", quote(a.Name))
		}
	}
	return nil
}
