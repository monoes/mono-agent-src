package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/agentdesktop"
	"github.com/monoes/mono-agent/internal/desktopctl/setup"
)

func paths() (desktopctl.Paths, string, error) {
	home, err := desktopctl.Home()
	if err != nil {
		return desktopctl.Paths{}, "", err
	}
	return desktopctl.PathsUnder(home), home, nil
}

func writeStopMarker() error {
	p, _, err := paths()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.StopFile, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func (d Deps) doctor() *cobra.Command {
	return &cobra.Command{Use: "doctor", Short: "Check the helper install, its grants and the record", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, supported := agentdesktop.Pins[runtime.GOOS+"/"+runtime.GOARCH]
			report := map[string]any{"supported": supported, "tested": runtime.GOOS == "darwin", "stop_key": false}
			var lines []string
			add := func(l string) { lines = append(lines, l) }
			p, home, err := paths()
			if err != nil {
				return err
			}
			app, dev, ok := desktopctl.InstalledApp(home)
			report["installed"], report["app"], report["dev"] = ok, app, dev
			switch {
			case !supported:
				add(desktopctl.Unsupported)
			case !ok:
				add("helper: not installed. Run `monoagentcli desktop setup` (or `setup --dev` to try it)")
			default:
				if runtime.GOOS != "darwin" {
					add("WARNING: desktop control on " + runtime.GOOS + " has never been run; it is only compile-checked.")
				}
				add("helper: " + app)
				if dev {
					add("WARNING: DEVELOPMENT INSTALL. It is writable by your own processes, so an agent with a shell can replace the helper or its rules. Use it to try things, then install the root-owned one.")
				}
				res, err := d.call(cmd.Context(), true, desktopctl.Request{Op: desktopctl.OpStatus})
				if err != nil {
					report["helper_error"] = err.Error()
					add("helper does not answer: " + err.Error())
				} else {
					s := res.Status
					report["status"] = s
					add("control grant: " + s.Control + ", screen recording grant: " + s.ScreenRecording)
					if s.DriverError != "" {
						add("driver: " + s.DriverError)
					}
					if s.RulesError != "" {
						add("rules: " + s.RulesError + " (nothing is allowed by rule)")
					}
					if s.Stopped {
						add("STOPPED: `monoagentcli desktop resume` asks to lift it")
					}
				}
			}
			if n, err := desktopctl.VerifyRecord(p.Record); err == nil {
				report["record_entries"] = n
			} else if !os.IsNotExist(err) {
				report["record_error"] = err.Error()
				add("record: " + err.Error())
			}
			add("stop: `monoagentcli desktop stop`, the Stop button in the app, quit the helper, or Esc twice while agents are on the desktop (only when `desktop status` says the stop key is on). Actions also wait while you use the keyboard or pointer.")
			return d.emit(cmd.OutOrStdout(), report, func() {
				for _, l := range lines {
					say(cmd.OutOrStdout(), "%s", l)
				}
			})
		}}
}

func (d Deps) setupCmd() *cobra.Command {
	var o setup.Options
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Assemble the helper app and print the commands that install it (never runs sudo)",
		Long: "Builds the helper app in a staging folder, downloads the pinned agent-desktop release, checks its SHA-256 and prints the sudo commands for the root-owned install.\n" +
			"--dev instead installs a clearly weaker development helper under ~/Applications, to try things out.\n" +
			"Rebuilding the helper makes macOS ask for both permissions again.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := d.require("set up the desktop helper"); err != nil {
				return err
			}
			p, home, err := paths()
			if err != nil {
				return err
			}
			o.Platform = runtime.GOOS + "/" + runtime.GOARCH
			if o.Staging == "" {
				o.Staging = filepath.Join(p.Dir, "staging")
			}
			if o.HelperBinary == "" && o.Source == "" {
				if exe, err := os.Executable(); err == nil && !o.Dev {
					if c := filepath.Join(filepath.Dir(exe), desktopctl.HelperExe); regular(c) {
						o.HelperBinary = c
					}
				}
			}
			res, err := setup.Build(cmd.Context(), o)
			if err != nil {
				return err
			}
			if o.Dev {
				dst := desktopctl.DevHelperDir(home)
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if runtime.GOOS == "darwin" {
					if out, err := exec.CommandContext(cmd.Context(), "/usr/bin/ditto", res.App, dst).CombinedOutput(); err != nil {
						return cliError(desktopctl.Errorf(desktopctl.CodeUnavailable, "copying the app: %v: %s", err, out))
					}
				} else if err := setup.CopyDir(res.App, dst); err != nil {
					return err
				}
				res.App = dst
				// Apps named on the command line replace the file; otherwise
				// an existing one is the user's and stays.
				if _, err := os.Stat(p.DevRules); os.IsNotExist(err) || len(o.Allow)+len(o.Full) > 0 {
					b, err := os.ReadFile(res.Rules)
					if err != nil {
						return err
					}
					if err := os.WriteFile(p.DevRules, b, 0o600); err != nil {
						return err
					}
				}
				res.Rules = p.DevRules
				res.Steps = []string{"monoagentcli desktop doctor   # starts the helper"}
				if runtime.GOOS == "darwin" {
					res.Steps = append(res.Steps, "grant both permissions to \""+desktopctl.HelperName+" (dev)\" in System Settings")
				}
			}
			return d.emit(cmd.OutOrStdout(), res, func() {
				out := cmd.OutOrStdout()
				say(out, "app: %s\nrules: %s", res.App, res.Rules)
				if o.Dev {
					say(out, "WARNING: DEVELOPMENT INSTALL, writable by your own processes. Weaker than the root-owned install.")
					say(out, "If a helper is already running, quit it first: pkill -f %s", desktopctl.HelperExe)
				} else {
					say(out, "\nNothing is installed yet. Read the rules file, then run:")
				}
				for _, s := range res.Steps {
					say(out, "  %s", s)
				}
			})
		}}
	f := cmd.Flags()
	f.BoolVar(&o.Dev, "dev", false, "Install a user-writable development helper (weaker)")
	f.StringVar(&o.Source, "source", "", "mono-agent source folder to build the helper from (default: the current folder)")
	f.StringVar(&o.HelperBinary, "helper-binary", "", "Prebuilt helper binary instead of building one")
	f.StringVar(&o.Tarball, "driver-archive", "", "An agent-desktop release already downloaded (its SHA-256 is still checked)")
	f.StringVar(&o.Staging, "staging", "", "Folder to assemble in (default ~/.monoagent/desktop/staging)")
	f.StringSliceVar(&o.Allow, "allow", nil, "Apps to list in the rules file (comma separated)")
	f.StringSliceVar(&o.Full, "full", nil, "Apps agents may operate without ever asking, sends and deletes included; '*' is every app, terminals and browsers too")
	return cmd
}

func regular(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
