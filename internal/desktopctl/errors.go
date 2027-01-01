package desktopctl

import "fmt"

// Refusal codes. Every Error exits 3 in the CLI, as browserctl's do.
const (
	CodeStopped     = "desktop_stopped"
	CodeNotAllowed  = "app_not_allowed"
	CodeForbidden   = "forbidden"
	CodeDenied      = "denied"
	CodeNotApproved = "not_approved"
	CodeBusy        = "busy"
	CodeUserActive  = "user_active"
	CodeLocked      = "screen_locked"
	CodeStale       = "target_changed"
	CodeUncertain   = "delivery_uncertain"
	CodeStuck       = "stuck"
	CodeLimit       = "limit"
	CodeInvalid     = "invalid_input"
	CodeNoRules     = "rules_unavailable"
	CodeDriver      = "driver_error"
	CodeUnavailable = "helper_unavailable"
)

// Error is a refusal or failure with a stable code.
type Error struct {
	Code string `json:"code"`
	Msg  string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

// Errorf builds an Error.
func Errorf(code, format string, a ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Unsupported is the message for platforms without a helper yet.
const Unsupported = "desktop control is not available on this platform"

// ItemKindPrefix starts the node_config kind of any Human-in-Loop row desktop
// control raises. Agent-reachable hil paths refuse to decide such a row.
const ItemKindPrefix = "desktop."
