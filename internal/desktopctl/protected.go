package desktopctl

import "strings"

// Categories of app agents are kept out of. A later open-ended grant may open
// terminals and browsers (and password managers when ticked at launch); own
// and security are never opened by anything.
const (
	CategoryNone     = ""
	CategoryOwn      = "own"
	CategorySecurity = "security"
	CategoryPassword = "password_manager"
	CategoryTerminal = "terminal"
	CategoryBrowser  = "browser"
)

// matched against the lower-cased app name and bundle id.
var categories = []struct {
	category string
	names    []string
	bundles  []string
}{
	{CategoryOwn, []string{"monoagent", "monoagent desktop helper", "monoagent desktop helper (dev)", "monoagent-desktop-helper",
		"agent-desktop", "osascript", "script editor", "system events", "automator", "shortcuts", "claude", "codex", "chatgpt"},
		[]string{"me.monoes.", "com.apple.scripteditor", "com.apple.systemevents", "com.apple.automator", "com.apple.shortcuts",
			"com.anthropic.", "com.openai."}},
	{CategorySecurity, []string{"securityagent", "coreautha", "usernotificationcenter", "loginwindow", "system settings",
		"system preferences", "keychain access", "software update", "installer"},
		[]string{"com.apple.securityagent", "com.apple.localauthentication", "com.apple.systempreferences", "com.apple.loginwindow",
			"com.apple.keychainaccess", "com.apple.installer"}},
	{CategoryPassword, []string{"1password", "1password 7", "bitwarden", "lastpass", "dashlane", "keepassxc", "passwords",
		"enpass", "nordpass", "proton pass"},
		[]string{"com.1password.", "com.agilebits.", "com.bitwarden.", "com.lastpass.", "com.dashlane.", "org.keepassxc.",
			"com.apple.passwords", "in.sinew.", "com.nordpass.", "me.proton.pass"}},
	// Editors with a built-in terminal count as terminals.
	{CategoryTerminal, []string{"terminal", "iterm2", "iterm", "warp", "ghostty", "kitty", "alacritty", "wezterm", "hyper",
		"code", "visual studio code", "cursor", "windsurf", "zed", "orca"},
		[]string{"com.apple.terminal", "com.googlecode.iterm2", "dev.warp.", "com.mitchellh.ghostty", "net.kovidgoyal.kitty",
			"org.alacritty", "com.github.wez.wezterm", "co.zeit.hyper", "com.microsoft.vscode", "com.todesktop.", "dev.zed."}},
	{CategoryBrowser, []string{"safari", "google chrome", "chromium", "firefox", "microsoft edge", "brave browser", "arc",
		"opera", "vivaldi", "orion"},
		[]string{"com.apple.safari", "com.google.chrome", "org.chromium.", "org.mozilla.firefox", "com.microsoft.edgemac",
			"com.brave.browser", "company.thebrowser.", "com.operasoftware.", "com.vivaldi.", "com.kagi."}},
}

// CategoryOf classifies an observed app.
func CategoryOf(a App) string {
	name, bundle := strings.ToLower(strings.TrimSpace(a.Name)), strings.ToLower(a.BundleID)
	for _, c := range categories {
		for _, n := range c.names {
			if name == n {
				return c.category
			}
		}
		for _, b := range c.bundles {
			if bundle != "" && (bundle == b || (strings.HasSuffix(b, ".") && strings.HasPrefix(bundle, b))) {
				return c.category
			}
		}
	}
	return CategoryNone
}

// forbiddenReason is why the category is closed to an ordinary caller, or "".
// Browsers are not closed: their native parts may be used (see risk.go).
func forbiddenReason(category string) string {
	switch category {
	case CategoryOwn:
		return "agents never control monoagent's own windows, script runners or other agent apps"
	case CategorySecurity:
		return "agents never control system security windows or settings"
	case CategoryPassword:
		return "agents never open password managers"
	case CategoryTerminal:
		return "agents do not control terminals or editors with a terminal; use your own shell tool, under its own rules"
	}
	return ""
}
