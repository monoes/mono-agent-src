package openaiapi

import (
	"fmt"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tlsserve"
)

// Class is how much a runtime's turn can do on this machine, weakest
// confinement last. chat-only < sandboxed < unconfined in power. The zero
// Class is invalid on purpose: a class that was never set is allowed by no
// policy.
type Class int

const (
	// ChatOnly: monomind's allow-list gate is the only tool gate, so with no
	// caller tools nothing native is reachable (claude).
	ChatOnly Class = iota + 1
	// Sandboxed: writes are confined to the turn's folder (codex under
	// workspace-write) or blocked altogether (antigravity under read-only),
	// while reads and the network may stay open.
	Sandboxed
	// Unconfined: the runtime's native tools run as the OS user (hermes, or
	// any runtime whose sandbox monomind cannot vouch for).
	Unconfined
)

func (c Class) String() string {
	switch c {
	case ChatOnly:
		return "chat-only"
	case Sandboxed:
		return "sandboxed"
	}
	return "unconfined"
}

// TurnSandboxFor returns the sandbox mode Exec should ask for on a chat turn
// of runtime e: workspace-write when monomind can apply it without relying on
// the CLI's own approval rules, otherwise read-only by the same test, or ""
// when neither applies.
func TurnSandboxFor(e monomind.ScanEntry, caps *monomind.CapabilitySet) string {
	for _, mode := range []string{monomind.SandboxWorkspaceWrite, monomind.SandboxReadOnly} {
		if _, status := monomind.SandboxArgs(caps, e.SandboxModes, e.ID, mode); status == monomind.SandboxStatusSandboxed && !e.RuleBasedSandbox(mode) {
			return mode
		}
	}
	return ""
}

// ClassifyRuntime decides a runtime's class from its `agent scan` entry and
// the handshake, before any turn runs. It fails closed: anything it cannot
// vouch for is Unconfined.
//
//   - native_sandbox "monomind": monomind enforces the access mode itself, so
//     claude's default scoped access exposes no native tool: ChatOnly.
//   - otherwise, when TurnSandboxFor finds a non-rule-based sandbox mode
//     (workspace-write or read-only) that Exec can apply to this runtime:
//     Sandboxed. Rule-based modes (copilot's allow/deny rules, approvals "on")
//     are not a boundary.
//   - otherwise Unconfined.
func ClassifyRuntime(e monomind.ScanEntry, caps *monomind.CapabilitySet) Class {
	if e.NativeSandbox == "monomind" {
		return ChatOnly
	}
	if TurnSandboxFor(e, caps) != "" {
		return Sandboxed
	}
	return Unconfined
}

// ClassFromNativeSandbox maps the start event's native_sandbox, the
// confinement the turn really runs with, to a class.
func ClassFromNativeSandbox(native string) Class {
	switch native {
	case "monomind":
		return ChatOnly
	case "workspace-write", "read-only":
		return Sandboxed
	}
	// "restricted" is the CLI's own approval rules, not a boundary, and
	// "full", "none" and anything new or missing are not confinement at all.
	return Unconfined
}

// ImageClass is the confinement class of an image-generation turn on m.
// Image turns need to write files into the turn's folder (workspace-write), so
// a runtime whose sandbox mode is not workspace-write (for example antigravity
// under read-only) runs unconfined for image generation.
func (m ModelInfo) ImageClass() Class {
	if m.Class < Sandboxed {
		return m.Class
	}
	if m.SandboxMode == monomind.SandboxWorkspaceWrite {
		return m.Class
	}
	return Unconfined
}

// Policy is what a listener serves.
type Policy struct {
	// Max is the strongest class the listener serves.
	Max Class
	// ContextMax is the strongest class a key created with --context may use.
	// Such a request puts excerpts of the profile's own knowledge, which
	// includes captured web pages nobody vetted, into the system prompt, and
	// only a runtime with no native tools can safely read that, so the zero
	// value means chat-only. It never raises Max.
	ContextMax Class
	// AutoMax is the strongest class the auto model may pick. A prompt can steer
	// which model Jev picks, and the author of a prompt need not be the holder
	// of the key, so auto stays among chat-only models until the operator gives
	// it more: the zero value means chat-only. It never raises Max.
	AutoMax Class
}

// ParsePolicy reads a --confinement value: chat-only, sandboxed or any.
func ParsePolicy(s string) (Policy, error) {
	switch s {
	case "chat-only":
		return Policy{Max: ChatOnly}, nil
	case "sandboxed":
		return Policy{Max: Sandboxed}, nil
	case "any":
		return Policy{Max: Unconfined}, nil
	}
	return Policy{}, fmt.Errorf("unknown confinement %q: use chat-only, sandboxed or any", s)
}

// DefaultPolicy is what a listener bound to addr serves when the operator
// set nothing: everything on loopback (same-user trust), chat-only anywhere
// else.
func DefaultPolicy(addr string) Policy {
	if tlsserve.IsLoopbackAddr(addr) {
		return Policy{Max: Unconfined}
	}
	return Policy{Max: ChatOnly}
}

// Allows reports whether a runtime of class c may be served.
func (p Policy) Allows(c Class) bool { return c >= ChatOnly && c <= p.Max }

// ForContextKey is the policy for a request made with a key created with
// --context: the listener's, capped at ContextMax (chat-only when unset).
func (p Policy) ForContextKey() Policy {
	limit := p.ContextMax
	if limit == 0 {
		limit = ChatOnly
	}
	if p.Max > limit {
		p.Max = limit
	}
	return p
}

// ForAuto is the policy the auto model picks within: p, capped at AutoMax
// (chat-only when unset). For a context key call it on ForContextKey's result, so
// that the key's own cap applies too.
func (p Policy) ForAuto() Policy {
	limit := p.AutoMax
	if limit == 0 {
		limit = ChatOnly
	}
	if p.Max > limit {
		p.Max = limit
	}
	return p
}

func (p Policy) String() string {
	switch p.Max {
	case ChatOnly:
		return "chat-only"
	case Sandboxed:
		return "sandboxed"
	case Unconfined:
		return "any"
	}
	return "none"
}
