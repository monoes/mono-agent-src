package setup

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// PackagedInstall writes the rules for installing the helper that ships inside
// the desktop app, and returns the shell command an administrator runs for the
// root-owned install. everything lists every app as never asking. Without it,
// rules already on this machine are the user's and stay. tmp is a folder of the
// caller's own, kept until the command has run.
func PackagedInstall(app, tmp string, everything bool) (string, error) {
	var full []string
	if everything {
		full = []string{"*"}
	}
	rules := filepath.Join(tmp, "rules.json")
	if err := writeRules(rules, nil, full); err != nil {
		return "", err
	}
	_, err := os.Stat(desktopctl.SystemRules)
	return adminCommand(app, rules, everything || os.IsNotExist(err)), nil
}

// adminCommand is InstallCommands as one command for a shell that is already
// root; the last of them installs the rules.
func adminCommand(app, rules string, withRules bool) string {
	cmds := InstallCommands(app, rules)
	if !withRules {
		cmds = cmds[:len(cmds)-1]
	}
	for i := range cmds {
		cmds[i] = "/usr/bin/" + strings.TrimPrefix(cmds[i], "sudo ")
		cmds[i] = strings.Replace(cmds[i], "/usr/bin/chown ", "/usr/sbin/chown ", 1)
		cmds[i] = strings.Replace(cmds[i], "/usr/bin/chmod ", "/bin/chmod ", 1)
	}
	return strings.Join(cmds, " && ")
}
