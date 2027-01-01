package desktopctl

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type darwinSystem struct{}

// NewSystem reads idle time and the lock state with ioreg (no cgo).
func NewSystem() System { return darwinSystem{} }

var idleRe = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)

func ioreg(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", args...).Output()
	return string(out), err
}

func (darwinSystem) IdleFor(ctx context.Context) (time.Duration, error) {
	out, err := ioreg(ctx, "-c", "IOHIDSystem", "-d", "4")
	if err != nil {
		return 0, err
	}
	m := idleRe.FindStringSubmatch(out)
	if m == nil {
		return 0, errors.New("ioreg reports no HIDIdleTime")
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return time.Duration(n), err
}

func (darwinSystem) ScreenLocked(ctx context.Context) (bool, error) {
	out, err := ioreg(ctx, "-n", "Root", "-d1")
	if err != nil {
		return false, err
	}
	return strings.Contains(out, `"IOConsoleLocked" = Yes`), nil
}

type osaAsker struct{}

// NewAsker shows native dialogs through osascript, which needs no permission.
// The text is passed as arguments, never spliced into the script.
func NewAsker() Asker { return osaAsker{} }

// askScript is a floating alert: a plain "display dialog" from a background
// helper opens behind the user's windows. Deny is first, so Return denies.
const askScript = `function run(argv) {
  ObjC.import("Cocoa")
  const app = $.NSApplication.sharedApplication
  app.setActivationPolicy($.NSApplicationActivationPolicyAccessory)
  const a = $.NSAlert.alloc.init
  a.messageText = $(argv[1])
  a.informativeText = $(argv[0])
  a.addButtonWithTitle($("Deny"))
  a.addButtonWithTitle($(argv[2]))
  a.window.level = $.NSStatusWindowLevel
  app.activateIgnoringOtherApps(true)
  return a.runModal == $.NSAlertSecondButtonReturn ? "yes" : "no"
}`

// askFor is how long an unanswered question stays up.
const askFor = 110 * time.Second

const askPhraseScript = `on run argv
tell me to activate
set r to display dialog (item 1 of argv) with title (item 2 of argv) default answer "" buttons {"Deny", item 3 of argv} default button "Deny" with icon caution giving up after 110
if gave up of r then return "no"
if button returned of r is "Deny" then return "no"
return "text:" & text returned of r
end run`

func (osaAsker) Ask(ctx context.Context, p Prompt) (bool, error) {
	lang, script, want := "JavaScript", askScript, "yes"
	if p.Phrase != "" {
		lang, script, want = "AppleScript", askPhraseScript, "text:"+p.Phrase
	}
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", lang, "-e", script, p.Message, p.Title, p.Allow).Output()
	if err != nil {
		return false, err
	}
	return strings.TrimRight(string(out), "\n") == want, nil
}
