package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/browserctl"
)

// browser observe, and the --ref flag of the verbs that act on an element: a
// ref observe printed instead of a CSS selector.

func init() { browserSubcommands = append(browserSubcommands, newBrowserObserveCmd) }

// refUsage is the --ref flag's help.
const refUsage = "An element `browser observe` numbered, instead of a CSS selector"

// takesRef gives cmd the --ref flag: with it the selector argument is left
// out. rest is how many arguments follow the selector (-1: at least one).
func takesRef(cmd *cobra.Command, ref *string, rest int) {
	cmd.Flags().StringVar(ref, "ref", "", refUsage)
	cmd.Args = func(c *cobra.Command, args []string) error {
		n := rest
		if *ref == "" {
			n++
		}
		if rest < 0 {
			least := 1
			if *ref == "" {
				least = 2
			}
			return cobra.MinimumNArgs(least)(c, args)
		}
		return cobra.ExactArgs(n)(c, args)
	}
}

// target is the element a verb acts on: the one ref names, else the selector
// in args[0]; rest is what follows it.
func (r *browserRun) target(ref string, args []string) (selector string, rest []string, err error) {
	if ref == "" {
		return args[0], args[1:], nil
	}
	selector, err = r.s.ResolveRef(ref)
	return selector, args, err
}

func newBrowserObserveCmd(cfg *globalConfig) *cobra.Command {
	var max int
	cmd := &cobra.Command{
		Use:   "observe",
		Short: "Number the elements on screen that can be acted on, with the visible text",
		Long: "Print the buttons, links and fields in the tab's viewport, each with a ref, and the\n" +
			"visible text. Pass a ref to click, type, select, scroll, hover, press, text, html or\n" +
			"attr with --ref instead of a CSS selector. A ref holds until the next observe of the\n" +
			"tab, and only while that element is still there. Scroll and observe again to see\n" +
			"more. Password fields are not listed.\n" + readRules,
		Example: `  monoagentcli --profile <id> --json browser observe
  monoagentcli --profile <id> browser click --ref r1a2b-4
  monoagentcli --profile <id> browser type --ref r1a2b-2 "hello"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if max < 0 {
				return errInvalidInput("--max must be positive")
			}
			r, err := openBrowser(cmd, cfg, false)
			if err != nil {
				return err
			}
			defer r.Close()
			var o browserctl.Observation
			if err := r.act(func() error {
				var err error
				o, err = r.s.Observe(max)
				return err
			}); err != nil {
				return err
			}
			out := map[string]any{"tabId": r.s.TabID(), "untrusted": true, "url": o.URL, "title": o.Title, "elements": o.Elements,
				"text": o.Text, "textTruncated": o.TextTruncated, "scroll": o.Scroll, "omitted": o.Omitted}
			return r.out(out, func() {
				printPageContent(cmd.OutOrStdout(), browserctl.Origin(o.URL), func(w io.Writer) { printObservation(w, o) })
			})
		},
	}
	cmd.Flags().IntVar(&max, "max", browserctl.DefaultObserveChars, "At most this many characters of visible text")
	return cmd
}

func printObservation(w io.Writer, o browserctl.Observation) {
	oneLine := func(s string) string { return browserCut(strings.Join(strings.Fields(s), " "), 120) }
	for _, e := range o.Elements {
		fmt.Fprintf(w, "%s  %-6s %s %q", e.Ref, e.Kind, e.Role, oneLine(e.Label))
		if e.Value != "" {
			fmt.Fprintf(w, " = %q", oneLine(e.Value))
		}
		if e.Checked != "" {
			fmt.Fprintf(w, " checked=%s", oneLine(e.Checked))
		}
		if len(e.Options) > 0 {
			fmt.Fprintf(w, " options: %s", oneLine(strings.Join(e.Options, " | ")))
		}
		fmt.Fprintln(w)
	}
	if o.Omitted > 0 {
		fmt.Fprintf(w, "(%d more elements not listed)\n", o.Omitted)
	}
	fmt.Fprintf(w, "scrolled %.0f of %.0f px\n\n%s\n", o.Scroll.Y, o.Scroll.Height, o.Text)
}
