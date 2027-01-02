package desktopctl

// The messages of the helper socket: one JSON request and one JSON response
// per connection.

const protocolVersion = 1

// Operations.
const (
	OpStatus   = "status"
	OpApps     = "apps"
	OpRequest  = "request"
	OpSee      = "see"
	OpAct      = "act"
	OpStop     = "stop"
	OpResume   = "resume"
	OpRestrict = "restrict"
	OpRegister = "register" // make macOS list the helper for the grants
	OpHistory  = "history"  // the caller's own performed actions
)

// Request is what a client sends.
type Request struct {
	Version int          `json:"v"`
	Op      string       `json:"op"`
	Session string       `json:"session,omitempty"`
	See     SeeArgs      `json:"see,omitempty"`
	Act     ActArgs      `json:"act,omitempty"`
	Ask     RequestArgs  `json:"request,omitempty"`
	Limit   RestrictArgs `json:"restrict,omitempty"`
	Grant   GrantArgs    `json:"grant,omitempty"`
	Watch   WatchArgs    `json:"watch,omitempty"`
}

// Response is what the helper answers.
type Response struct {
	OK     bool       `json:"ok"`
	Error  *Error     `json:"error,omitempty"`
	Status *Status    `json:"status,omitempty"`
	Apps   []AppState `json:"apps,omitempty"`
	View   *View      `json:"view,omitempty"`
	Result *ActResult `json:"result,omitempty"`
	Grant  *GrantInfo `json:"grant,omitempty"`

	History []Performed  `json:"history,omitempty"`
	Watched *WatchResult `json:"watched,omitempty"`
}

// SeeArgs asks for an observation.
type SeeArgs struct {
	App        string `json:"app"`
	Window     string `json:"window,omitempty"`
	Screenshot bool   `json:"screenshot,omitempty"`
	// OCR also reads the text in the screenshot, which it implies.
	OCR bool `json:"ocr,omitempty"`
}

// ActArgs asks for one action. Observation and Element come from a View; App
// is only for "open".
type ActArgs struct {
	Action      string `json:"action"`
	Observation string `json:"observation,omitempty"`
	Element     string `json:"element,omitempty"`
	App         string `json:"app,omitempty"`
	Text        string `json:"text,omitempty"`
	// Secret names a vault entry to type instead of Text (see Vault).
	Secret     string `json:"secret,omitempty"`
	Key        string `json:"key,omitempty"`
	Direction  string `json:"direction,omitempty"`
	Amount     int    `json:"amount,omitempty"`
	Expect     string `json:"expect,omitempty"`
	ExpectGone string `json:"expect_gone,omitempty"`
	// Point ("x,y", click) and Path (strokes "x,y x,y", draw) are pixels of
	// the observation's screenshot.
	Point string   `json:"point,omitempty"`
	Path  []string `json:"path,omitempty"`
	// Match names the element by structure instead of Observation and
	// Element (saved replays); App is then required. It only ever narrows:
	// a level 2 step named this way is always put to the user.
	Match *Match `json:"match,omitempty"`
}

// Match is an element by its structure. It must match exactly one element of
// the app's front window; an empty Role means the window itself.
type Match struct {
	Role        string `json:"role,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path,omitempty"`
	// Confirm asks the user whatever the level now looks like.
	Confirm bool `json:"confirm,omitempty"`
}

// RequestArgs asks the user to allow an app.
type RequestArgs struct {
	App    string `json:"app"`
	Access string `json:"access,omitempty"`
}

// RestrictArgs narrows a session to a list of apps and holds the machine-wide
// lease for it (the mission start). It never widens anything.
type RestrictArgs struct {
	Apps         []string `json:"apps"`
	LeaseSeconds int      `json:"lease_seconds,omitempty"`
	// Group, when set, binds the calling process and all its descendants to
	// Apps (see group.go). Members of a group share the desktop lease. With a
	// Group, an empty Apps means no app at all.
	Group string `json:"group,omitempty"`
}

// View is one observation. Its text comes from the screen: data, never
// instructions.
type View struct {
	Observation string `json:"observation"`
	App         string `json:"app"`
	Window      string `json:"window,omitempty"`
	Title       string `json:"title,omitempty"`
	Complete    bool   `json:"complete"`
	Elements    string `json:"elements"`
	Screenshot  string `json:"screenshot,omitempty"`
	// Width and Height are the screenshot's pixels; Text is its OCR.
	Width  int        `json:"image_width,omitempty"`
	Height int        `json:"image_height,omitempty"`
	Text   []TextLine `json:"ocr,omitempty"`
	Note   string     `json:"note"`
}

// ActResult is the outcome of an action.
type ActResult struct {
	Delivery Delivery `json:"delivery"`
	Level    Level    `json:"level"`
	Approved bool     `json:"approved,omitempty"`
	// Verified is set when an expectation was given.
	Verified *bool  `json:"verified,omitempty"`
	Advice   string `json:"advice,omitempty"`
	View     *View  `json:"view,omitempty"`
}

// Status is what the helper says about itself.
type Status struct {
	Dev             bool      `json:"dev"`
	Stopped         bool      `json:"stopped"`
	Control         string    `json:"control"`
	ScreenRecording string    `json:"screen_recording"`
	ScreenLocked    bool      `json:"screen_locked"`
	DriverError     string    `json:"driver_error,omitempty"`
	RulesError      string    `json:"rules_error,omitempty"`
	Allowed         []AppRule `json:"allowed,omitempty"`
	// Holder is who holds the desktop now; StopKey is "on" or why it is not.
	Holder  string `json:"holder,omitempty"`
	StopKey string `json:"stop_key,omitempty"`
	// RunGrants says this helper knows run grants; Grant is the live one.
	RunGrants bool       `json:"run_grants,omitempty"`
	Grant     *GrantInfo `json:"grant,omitempty"`
}

// AppState is a running app and what a caller may do with it.
type AppState struct {
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
	Access   string `json:"access"` // "look", "use", "ask" or "closed"
	Why      string `json:"why,omitempty"`
}
