package desktopctl

import "context"

// App is a running application as the driver observes it.
type App struct {
	Name     string `json:"name"`
	PID      int    `json:"pid"`
	BundleID string `json:"bundle_id,omitempty"`
	// Presentation is "background" for processes with no windows of their own.
	Presentation string `json:"presentation,omitempty"`
}

// Node is one element of an accessibility tree.
type Node struct {
	Ref         string   `json:"ref_id,omitempty"`
	Role        string   `json:"role"`
	Name        string   `json:"name,omitempty"`
	Value       string   `json:"value,omitempty"`
	Description string   `json:"description,omitempty"`
	States      []string `json:"states,omitempty"`
	Children    []*Node  `json:"children,omitempty"`
	Bounds      *Rect    `json:"bounds,omitempty"`
}

// HasState reports whether the driver gave the node this state token.
func (n *Node) HasState(s string) bool {
	for _, have := range n.States {
		if have == s {
			return true
		}
	}
	return false
}

// Snapshot is one observation of a window.
type Snapshot struct {
	App         string
	WindowID    string
	WindowTitle string
	Complete    bool
	Tree        *Node
	// Bounds is the window's frame on screen; nil when unknown.
	Bounds *Rect
}

// SnapshotRequest names what to observe; an empty WindowID means the app's
// front window.
type SnapshotRequest struct{ App, WindowID string }

// Permissions are the grants the driver reports for its own process tree:
// "granted", "denied", "not_required" or "unknown".
type Permissions struct {
	Accessibility   string `json:"accessibility"`
	ScreenRecording string `json:"screen_recording"`
}

// Action kinds.
const (
	ActClick    = "click"
	ActType     = "type"
	ActSetValue = "set-value"
	ActSelect   = "select"
	ActScroll   = "scroll"
	ActPress    = "press"
	ActOpen     = "open"
	ActDraw     = "draw"
)

// Action is one mutation handed to the driver. Ref is a driver ref from the
// snapshot taken just before.
type Action struct {
	Kind, Ref, Text, Key, Direction, App, WindowID string
	Amount                                         int
	// AtPoint makes a click one at Point, relative to the window. A draw is
	// one segment from Point to To on screen; Focus brings the window
	// forward first.
	AtPoint, Focus bool
	Point, To      Point
}

// Delivery is the driver's disposition. State is not_delivered,
// delivery_uncertain, delivered_unverified, delivered_verified or unknown;
// Retry is safe, unsafe or unknown.
type Delivery struct {
	State string `json:"delivery"`
	Retry string `json:"retry"`
}

// MayRepeat is true only when the driver proved nothing was delivered.
func (d Delivery) MayRepeat() bool { return d.State == "not_delivered" && d.Retry == "safe" }

// DriverError is a failure the driver reported.
type DriverError struct {
	Code, Message, Suggestion string
	Delivery                  Delivery
}

func (e *DriverError) Error() string { return "desktop driver: " + e.Code + ": " + e.Message }

// Driver is the one thing that touches the screen. The macOS implementation
// wraps agent-desktop (package agentdesktop); a VM backend and the Linux and
// Windows drivers implement the same interface.
type Driver interface {
	Permissions(ctx context.Context) (Permissions, error)
	// RequestPermissions makes the OS register this process for the grants.
	RequestPermissions(ctx context.Context) error
	Apps(ctx context.Context) ([]App, error)
	Snapshot(ctx context.Context, r SnapshotRequest) (*Snapshot, error)
	// Screenshot writes a PNG of the app's window to path.
	Screenshot(ctx context.Context, r SnapshotRequest, path string) error
	Act(ctx context.Context, a Action) (Delivery, error)
}
