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

const askScript = `on run argv
tell me to activate
set r to display dialog (item 1 of argv) with title (item 2 of argv) buttons {"Deny", item 3 of argv} default button "Deny" with icon caution giving up after 110
if gave up of r then return "no"
if button returned of r is "Deny" then return "no"
return "yes"
end run`

const askPhraseScript = `on run argv
tell me to activate
set r to display dialog (item 1 of argv) with title (item 2 of argv) default answer "" buttons {"Deny", item 3 of argv} default button "Deny" with icon caution giving up after 110
if gave up of r then return "no"
if button returned of r is "Deny" then return "no"
return "text:" & text returned of r
end run`

func (osaAsker) Ask(ctx context.Context, p Prompt) (bool, error) {
	script, want := askScript, "yes"
	if p.Phrase != "" {
		script, want = askPhraseScript, "text:"+p.Phrase
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, p.Message, p.Title, p.Allow).Output()
	if err != nil {
		return false, err
	}
	return strings.TrimRight(string(out), "\n") == want, nil
}
