package crawl

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/integrations"
	"github.com/monoes/mono-agent/internal/statedir"
	"github.com/spf13/cobra"
)

// NewCommand returns `crawl` with its `capture` subcommand.
func NewCommand(d Deps) *cobra.Command {
	var waitSecs int

	cmd := &cobra.Command{
		Use:   "crawl <url>",
		Short: "Capture a website for AI-assisted crawling automation",
		Long: `Open a URL in your own browser through the MonoAgent Bridge extension and capture its HTML for Claude Code analysis.

Claude will then write a monoagent automation package that you can
install and run as a reusable automation node — no API key required.

Steps (automated by Claude when you use /action-template-generator):
  1. monoagentcli crawl <url>                          ← you are here
  2. /action-template-generator                        ← Claude Code skill
  3. monoagentcli automation validate <id>
  4. monoagentcli automation install <id> --dry-run, then ask the operator to run
     "monoagentcli automation install <id> --local" themselves
  5. monoagentcli node run <id>.<action_type>

For the full guide:  monoagentcli ref crawling`,
		Args: cobra.ExactArgs(1),
		Example: `  monoagentcli crawl https://www.producthunt.com/posts/new-product
  monoagentcli crawl https://github.com/someuser
  monoagentcli crawl https://somesite.com/profile --wait 12`,
		RunE: func(cmd *cobra.Command, args []string) error {
			rawURL := args[0]

			if waitSecs < 0 || waitSecs > 120 {
				return clicore.InvalidInput("--wait must be between 0 and 120 seconds, got %d", waitSecs)
			}

			// file://, javascript:, and friends would point the browser at local or
			// non-web content; only plain web pages make sense to crawl.
			parsed, err := clicore.WebURL(rawURL)
			if err != nil {
				return err
			}
			if d.RenderHTML == nil {
				return fmt.Errorf("crawl: HTML renderer is not configured")
			}

			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve home dir: %w", err)
			}
			captureDir := filepath.Join(home, ".monoagent", "captures")
			if err := statedir.MkdirAll(captureDir); err != nil {
				return fmt.Errorf("create capture dir: %w", err)
			}
			htmlFile := filepath.Join(captureDir, clicore.CaptureFileName(parsed.Hostname(), time.Now()))

			out := cmd.OutOrStdout()
			fmt.Fprintf(cmd.ErrOrStderr(), "Opening %s in your browser through the extension...\n", parsed.Hostname())
			html, err := d.RenderHTML(cmd.Context(), rawURL, time.Duration(waitSecs)*time.Second)
			if err != nil {
				return err
			}
			if err := os.WriteFile(htmlFile, []byte(html), statedir.FilePerm); err != nil {
				return fmt.Errorf("save HTML: %w", err)
			}

			// Check whether the Claude skill is installed.
			claudeDir := filepath.Join(home, ".claude")
			skillInstalled := false
			if _, err := os.Stat(integrations.ClaudeSkillFile(filepath.Join(claudeDir, "skills"), integrations.ClaudeSkillNames[0])); err == nil {
				skillInstalled = true
			}

			if d.JSONOutput() {
				return clicore.WriteJSONTo(out, map[string]any{
					"url": rawURL, "html_file": htmlFile, "html_size": len(html), "skill_ready": skillInstalled,
				})
			}

			// Print structured output Claude can read and act on.
			fmt.Fprintf(out, "\n[MONOAGENT_CRAWL]\n")
			fmt.Fprintf(out, "url:       %s\n", rawURL)
			fmt.Fprintf(out, "html_file: %s\n", htmlFile)
			fmt.Fprintf(out, "html_size: %d bytes\n", len(html))
			fmt.Fprintf(out, "skill_ready: %v\n", skillInstalled)
			fmt.Fprintf(out, "[/MONOAGENT_CRAWL]\n\n")

			if skillInstalled {
				fmt.Fprintf(out, "Next — run the Claude Code skill:\n")
				fmt.Fprintf(out, "  /action-template-generator\n\n")
				fmt.Fprintf(out, "When prompted, provide the HTML file path:\n")
				fmt.Fprintf(out, "  %s\n\n", htmlFile)
				fmt.Fprintf(out, "After the skill writes the package, validate and install it:\n")
				fmt.Fprintf(out, "  monoagentcli automation validate <id>\n")
				fmt.Fprintf(out, "  monoagentcli automation install <id> --dry-run\n")
				fmt.Fprintf(out, "Then ask the operator to run, in their own terminal:\n")
				fmt.Fprintf(out, "  monoagentcli automation install <id> --local\n")
			} else {
				fmt.Fprintf(out, "Claude skill not installed. Run once:\n")
				fmt.Fprintf(out, "  monoagentcli init --claude\n\n")
				fmt.Fprintf(out, "Then run:\n")
				fmt.Fprintf(out, "  /action-template-generator\n")
				fmt.Fprintf(out, "  (provide html_file: %s)\n", htmlFile)
			}

			return nil
		},
	}

	cmd.AddCommand(d.newCrawlCaptureCmd())

	cmd.Flags().IntVar(&waitSecs, "wait", 8, "Seconds to wait for JS rendering")

	return cmd
}
