package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/agentdesktop"
)

// buildDir assembles the Linux or Windows helper folder: the helper and the
// pinned driver beside it. UNTESTED on those systems.
func buildDir(ctx context.Context, o Options, pin agentdesktop.Pin) (*Result, error) {
	windows := strings.HasPrefix(o.Platform, "windows/")
	if windows && !o.Dev {
		return nil, errors.New("on Windows only `setup --dev` works: the helper cannot yet check that an install is the administrator's")
	}
	name, exe := "monoagent-desktop", desktopctl.HelperExe
	if o.Dev {
		name += "-dev"
	}
	if windows {
		exe += ".exe"
	}
	dir := filepath.Join(o.Staging, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := helperBinary(ctx, o, filepath.Join(dir, exe)); err != nil {
		return nil, err
	}
	if err := fetchDriver(ctx, o, pin, dir); err != nil {
		return nil, err
	}
	rules := filepath.Join(o.Staging, "rules.json")
	if err := writeRules(rules, o.Allow, o.Full); err != nil {
		return nil, err
	}
	res := &Result{App: dir, Rules: rules}
	if !o.Dev {
		res.Steps = LinuxInstallCommands(dir, pin, rules)
	}
	return res, nil
}

// LinuxInstallCommands are what the user runs for the root-owned install.
func LinuxInstallCommands(dir string, pin agentdesktop.Pin, rules string) []string {
	const dst, rulesDst = "/usr/lib/monoagent-desktop", "/etc/monoagent/desktop"
	files := []string{shellQuote(filepath.Join(dir, desktopctl.HelperExe))}
	for name := range pin.Files {
		files = append(files, shellQuote(filepath.Join(dir, name)))
	}
	return []string{
		"sudo install -d -o root -g root -m 755 " + dst + " " + rulesDst,
		"sudo install -o root -g root -m 755 " + strings.Join(files, " ") + " " + dst + "/",
		"sudo install -o root -g root -m 644 " + shellQuote(rules) + " " + rulesDst + "/rules.json",
	}
}

// CopyDir copies the files of a helper folder into dst (the development
// install).
func CopyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o700); err != nil {
			return err
		}
	}
	return nil
}
