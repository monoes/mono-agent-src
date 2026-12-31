package desktop

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/replay"
)

func (d Deps) replayCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "replay",
		Short: "Save this session's verified desktop actions as a replay script, and run one",
		Long: "A replay finds each element by its structure and stops at anything missing, ambiguous or uncertain.\n" +
			"Steps that send, delete or buy are asked on screen again, whatever grant you hold. No secret is saved.",
	}
	cmd.AddCommand(d.replaySave(), d.replayShow(), d.replayRun())
	return cmd
}

func replayDir() (string, error) {
	home, err := desktopctl.Home()
	if err != nil {
		return "", err
	}
	return desktopctl.PathsUnder(home).Replays, nil
}

// replayPath is a saved name, or a script file given by path.
func (d Deps) replayPath(arg string) (string, error) {
	if strings.ContainsAny(arg, `/\`) || filepath.Ext(arg) == ".json" {
		return arg, nil
	}
	dir := d.ReplayDir
	if dir == "" {
		var err error
		if dir, err = replayDir(); err != nil {
			return "", err
		}
	}
	p, err := replay.Path(dir, arg)
	if err != nil {
		return "", &clicore.Error{Code: 3, Msg: err.Error()}
	}
	return p, nil
}

func (d Deps) loadReplay(arg string) (*replay.Script, error) {
	p, err := d.replayPath(arg)
	if err != nil {
		return nil, err
	}
	s, err := replay.Load(p)
	if os.IsNotExist(err) {
		return nil, &clicore.Error{Code: 2, Msg: "no replay " + arg}
	}
	return s, err
}

func (d Deps) replaySave() *cobra.Command {
	var o replay.Options
	cmd := &cobra.Command{Use: "save <name>", Short: "Save what this session did as a replay", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := d.replayPath(args[0])
			if err != nil {
				return err
			}
			res, err := d.call(cmd.Context(), false, desktopctl.Request{Op: desktopctl.OpHistory})
			if err != nil {
				return err
			}
			s, err := replay.FromRun(args[0], res.History, o)
			if err != nil {
				return &clicore.Error{Code: 3, Msg: err.Error()}
			}
			if err := replay.Save(path, s); err != nil {
				return err
			}
			return d.emit(cmd.OutOrStdout(), map[string]any{"path": path, "replay": s}, func() {
				say(cmd.OutOrStdout(), "saved %d steps to %s; inputs: %s", len(s.Steps), path, strings.Join(s.Inputs, ", "))
			})
		}}
	cmd.Flags().IntVar(&o.Last, "last", 0, "Save only the last n actions")
	cmd.Flags().BoolVar(&o.KeepText, "keep-text", false, "Store typed text that does not look sensitive (default: every value is an input)")
	return cmd
}

func (d Deps) replayShow() *cobra.Command {
	return &cobra.Command{Use: "show <name|file>", Short: "Print a replay script", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := d.loadReplay(args[0])
			if err != nil {
				return err
			}
			return d.emit(cmd.OutOrStdout(), s, func() {
				for i, st := range s.Steps {
					name := ""
					if st.Target != nil {
						name = st.Target.Role + " " + st.Target.Name
					}
					say(cmd.OutOrStdout(), "%d. %s %s in %s (level %d) %s", i+1, st.Action, name, st.App, st.Level, st.Input)
				}
			})
		}}
}

func (d Deps) replayRun() *cobra.Command {
	var values []string
	cmd := &cobra.Command{Use: "run <name|file>", Short: "Run a replay; it stops at the first doubt", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := d.loadReplay(args[0])
			if err != nil {
				return err
			}
			inputs := map[string]string{}
			for _, v := range values {
				name, value, ok := strings.Cut(v, "=")
				if !ok {
					return &clicore.Error{Code: 3, Msg: "--input is name=value"}
				}
				inputs[name] = value
			}
			connect := d.Client
			if connect == nil {
				connect = desktopctl.NewClient
			}
			c, err := connect(true)
			if err != nil {
				return cliError(err)
			}
			rep := replay.Run(cmd.Context(), c, s, inputs)
			if err := d.emit(cmd.OutOrStdout(), rep, func() {
				for _, st := range rep.Steps {
					say(cmd.OutOrStdout(), "%d. %s in %s: %s", st.Step, st.Action, st.App, st.Delivery)
				}
			}); err != nil {
				return err
			}
			if !rep.Done {
				return &clicore.Error{Code: 3, Msg: "the replay stopped: " + rep.Stopped}
			}
			return nil
		}}
	cmd.Flags().StringArrayVar(&values, "input", nil, "A value for a replay input, name=value")
	return cmd
}
