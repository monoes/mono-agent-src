package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
)

// browser select · scroll · hover · back · forward: choosing in a dropdown and
// moving about the page and its history.

// cmdSelectOption is the extension's choose-in-a-dropdown command.
const cmdSelectOption = "select_option"

func init() {
	browserSubcommands = append(browserSubcommands, newBrowserSelectCmd, newBrowserScrollCmd, newBrowserHoverCmd,
		newBrowserBackCmd, newBrowserForwardCmd)
}

func newBrowserSelectCmd(cfg *globalConfig) *cobra.Command {
	var ref, hilID string
	var add bool
	cmd := &cobra.Command{
		Use:   "select <selector> <option>...",
		Short: "Choose an option of a dropdown (<select>), by value or label",
		Long: "Choose the option the argument names, by value or visible label, in the <select> the\n" +
			"selector matches; a multi-select takes several. Custom drop-downs that are not a\n" +
			"<select> are opened and picked with click. Run by an agent on a page that is not\n" +
			"local, choosing an option saying submit/send/post/publish/pay/buy/confirm/order/\n" +
			"sign up/apply, in any form (a page may save it at once), waits for approval (exit 3);\n" +
			"then run\n" +
			"`browser select --hil <id>`.",
		Example: `  monoagentcli --profile <id> browser select "#country" Germany
  monoagentcli --profile <id> browser select --ref r1a2b-3 "Next week"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if hilID != "" {
				return runApprovedAction(cmd, cfg, hilID, browserctl.ViaSelect)
			}
			r, err := openBrowser(cmd, cfg, false)
			if err != nil {
				return err
			}
			defer r.Close()
			var sel string
			var done struct {
				Selected []string `json:"selected"`
			}
			if err := r.act(func() error {
				s, values, err := r.target(ref, args)
				if err != nil {
					return err
				}
				sel = s
				if err := r.s.CheckSelector(sel); err != nil {
					return err
				}
				if err := r.s.GuardChoice(cmd.Context(), r.db.DB, sel, values, add); err != nil {
					return err
				}
				return r.s.Call(cmdSelectOption, map[string]interface{}{"selector": sel, "values": values, "append": add}, browserctl.DefaultTimeout, &done)
			}); err != nil {
				return err
			}
			return r.out(map[string]any{"tabId": r.s.TabID(), "selector": sel, "selected": done.Selected}, func() {
				fmt.Fprintf(cmd.OutOrStdout(), "Selected %q in %s\n", done.Selected, sel)
			})
		},
	}
	cmd.Flags().BoolVar(&add, "append", false, "In a multi-select, keep what is already chosen")
	cmd.Flags().StringVar(&hilID, "hil", "", hilUsage)
	takesRef(cmd, &ref, -1)
	cmd.Args = heldArgs(&hilID, cmd.Args)
	return cmd
}

func newBrowserScrollCmd(cfg *globalConfig) *cobra.Command {
	var ref, to string
	var x, y int
	cmd := &cobra.Command{
		Use:   "scroll [<selector>]",
		Short: "Scroll the page, to an element, or inside one",
		Long: "With no selector, scroll the page: --by pixels down (negative: up; default 600),\n" +
			"--to top or bottom. With a selector, bring that element into view; with --by or --to\n" +
			"as well, scroll inside it (a list or a panel with its own scroll bar). Prints the\n" +
			"position reached and the full height.",
		Example: `  monoagentcli --profile <id> browser scroll --by 800
  monoagentcli --profile <id> browser scroll "#comments"
  monoagentcli --profile <id> --json browser scroll ".results" --to bottom`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && ref != "" {
				return errInvalidInput("pass a selector or --ref, not both")
			}
			if to != "" && to != "top" && to != "bottom" {
				return errInvalidInput("--to is top or bottom")
			}
			moved := cmd.Flags().Changed("by") || cmd.Flags().Changed("x")
			if to != "" && moved {
				return errInvalidInput("use --to or --by/--x, not both")
			}
			r, err := openBrowser(cmd, cfg, false)
			if err != nil {
				return err
			}
			defer r.Close()
			var done struct {
				Within bool    `json:"within"`
				Y      float64 `json:"scrollY"`
				Height float64 `json:"height"`
			}
			if err := r.act(func() error {
				sel := ""
				if ref != "" || len(args) == 1 {
					var err error
					if sel, _, err = r.target(ref, args); err != nil {
						return err
					}
					if err := r.s.CheckSelector(sel); err != nil {
						return err
					}
				}
				const far = 1 << 30
				params := map[string]interface{}{"behavior": "instant"}
				switch {
				case to == "top":
					params["y"] = -far
				case to == "bottom":
					params["y"] = far
				case moved:
					params["x"], params["y"] = x, y
				case sel == "":
					params["y"] = 600
				}
				within := sel != "" && (to != "" || moved)
				if sel != "" {
					params["selector"], params["within"] = sel, within
				}
				if err := r.s.Call(extension.CmdScroll, params, browserctl.DefaultTimeout, &done); err != nil {
					return err
				}
				if within && !done.Within {
					return fmt.Errorf("this browser's extension is older than scrolling inside an element: update it, or reload it from the browser's extensions page")
				}
				return nil
			}); err != nil {
				return err
			}
			return r.out(map[string]any{"tabId": r.s.TabID(), "scrollY": done.Y, "height": done.Height}, func() {
				fmt.Fprintf(cmd.OutOrStdout(), "Scrolled to %.0f of %.0f px\n", done.Y, done.Height)
			})
		},
	}
	cmd.Flags().IntVar(&y, "by", 0, "Pixels to scroll down (negative: up)")
	cmd.Flags().IntVar(&x, "x", 0, "Pixels to scroll right (negative: left)")
	cmd.Flags().StringVar(&to, "to", "", "top or bottom")
	cmd.Flags().StringVar(&ref, "ref", "", refUsage)
	return cmd
}

func newBrowserHoverCmd(cfg *globalConfig) *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:     "hover <selector>",
		Short:   "Move the pointer over an element (menus and tooltips that open on hover)",
		Example: `  monoagentcli --profile <id> browser hover "nav .products"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openBrowser(cmd, cfg, false)
			if err != nil {
				return err
			}
			defer r.Close()
			var sel string
			if err := r.act(func() error {
				var err error
				if sel, _, err = r.target(ref, args); err != nil {
					return err
				}
				return r.s.Hover(sel)
			}); err != nil {
				return err
			}
			return r.out(map[string]any{"tabId": r.s.TabID(), "hovered": sel}, func() {
				fmt.Fprintf(cmd.OutOrStdout(), "Hovering over %s\n", sel)
			})
		},
	}
	takesRef(cmd, &ref, 0)
	return cmd
}

func newBrowserBackCmd(cfg *globalConfig) *cobra.Command {
	return newBrowserHistoryCmd(cfg, "back", "Go back one page in the tab's history", -1)
}

func newBrowserForwardCmd(cfg *globalConfig) *cobra.Command {
	return newBrowserHistoryCmd(cfg, "forward", "Go forward one page in the tab's history", 1)
}

func newBrowserHistoryCmd(cfg *globalConfig, use, short string, delta int) *cobra.Command {
	return &cobra.Command{
		Use:     use,
		Short:   short,
		Example: "  monoagentcli --profile <id> --json browser " + use,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := openBrowser(cmd, cfg, false)
			if err != nil {
				return err
			}
			defer r.Close()
			if err := r.act(func() error { _, err := r.s.History(delta); return err }); err != nil {
				return err
			}
			if err := r.s.BeforeAct(cmd.Context(), r.db.DB); err != nil {
				return r.err(err)
			}
			return r.printTab("Loaded")
		},
	}
}
