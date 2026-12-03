package connections

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// authorize hands authURL to the person: it reports it (a progress event of
// kind "url"), opens it with open and says that the flow now waits. Nothing
// goes to stdout, which carries the command's result. A nil progress writes
// the same to stderr.
func authorize(authURL string, open func(string) error, progress func(msg, kind string)) {
	say := progress
	if say == nil {
		say = func(msg, kind string) {
			if kind == "url" {
				msg = "Open this URL to authorize: " + msg
			}
			fmt.Fprintln(os.Stderr, "→ "+msg)
		}
	}
	say(authURL, "url")
	if err := open(authURL); err != nil {
		say("Could not open the browser automatically: open the URL above yourself.", "info")
	}
	say("Waiting for you to authorize in the browser…", "info")
}

// openBrowser opens u in the system's default browser.
func openBrowser(u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", u).Start()
	case "windows":
		// Not `cmd /c start`: cmd reads the & of a query string as its own.
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	default:
		return exec.Command("xdg-open", u).Start()
	}
}
