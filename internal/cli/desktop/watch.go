package desktop

import (
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func (d Deps) watch() *cobra.Command {
	var a desktopctl.WatchArgs
	cmd := &cobra.Command{
		Use:   "watch <app>",
		Short: "Capture an allowed app's window for a while and keep the frames that change",
		Long: "For something that changes by itself (video, progress, games). " + desktopctl.Ladder + "\n" +
			"At most 60 seconds and 12 frames, 250 ms or more apart. Stop ends it at once. Frames are deleted after 24 h.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a.App = args[0]
			res, err := d.call(cmd.Context(), true, desktopctl.Request{Op: desktopctl.OpWatch, Watch: a})
			if err != nil {
				return err
			}
			w := res.Watched
			return d.emit(cmd.OutOrStdout(), w, func() {
				out := cmd.OutOrStdout()
				say(out, "app %s: %d frame(s) that changed, of %d captures (%s)", w.App, len(w.Frames), w.Captures, w.Note)
				for _, f := range w.Frames {
					say(out, "%6.2fs  %s", float64(f.AtMS)/1000, f.Path)
				}
				if w.Full {
					say(out, "ended early: that is the most frames one watch keeps")
				}
				if w.Ended != "" {
					say(out, "ended early: %s", w.Ended)
				}
			})
		}}
	f := cmd.Flags()
	f.IntVar(&a.Seconds, "seconds", 10, "How long to watch, at most 60")
	f.IntVar(&a.IntervalMS, "interval", 1000, "Milliseconds between captures, at least 250")
	f.StringVar(&a.Window, "window", "", "Window id (default: the front window)")
	return cmd
}
