package main

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/browserctl"
	capturecli "github.com/monoes/mono-agent/internal/cli/capture"
	"github.com/monoes/mono-agent/internal/extension"
)

// The paths by which an agent reads a page that are not `browser` commands:
// `capture page` and `crawl <url>`. They follow the same site and tab rules.
// A person's own are as they were.

// agentCaller reports whether an agent runs this command.
func agentCaller() bool { return browserctl.AgentCaller().Kind != "" }

// agentCapture is `capture page`'s gate: nil for a person; for an agent, the
// capture of the tab the browser rules let it read (--tab, else its own tab as
// the browser commands choose it, never simply the one on screen).
func agentCapture(cfg *globalConfig) func(*cobra.Command) (*capturecli.AgentCapture, error) {
	return func(cmd *cobra.Command) (*capturecli.AgentCapture, error) {
		if !agentCaller() {
			return nil, nil
		}
		if cfg.ProfileID == "" {
			return nil, errInvalidInput("pass --profile <id>: an agent's capture is of that profile's browser")
		}
		r, err := openBrowser(cmd, cfg, false)
		if err != nil {
			return nil, err
		}
		return &capturecli.AgentCapture{
			Capture: func(req extension.CaptureRequest) (*capturecli.CaptureResult, error) {
				res, err := r.s.Capture(req)
				if err != nil {
					return nil, r.err(err)
				}
				return res, nil
			},
			Close: r.Close,
		}, nil
	}
}

// agentRenderHTML is `crawl <url>` for an agent: the page is opened as its
// `browser open` would (refused where that is, before and after any redirect),
// read once it has rendered, and closed.
func agentRenderHTML(ctx context.Context, cfg *globalConfig, rawURL string, wait time.Duration) (string, error) {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	r, err := openBrowser(cmd, cfg, true)
	if err != nil {
		return "", err
	}
	defer r.Close()
	id, err := r.s.OpenTab(rawURL, "")
	if err != nil {
		return "", r.err(err)
	}
	defer func() { _ = r.s.CloseTab() }()
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return "", ctx.Err()
	}
	// The page may have gone elsewhere while it rendered.
	if err := r.s.UseTab(id); err != nil {
		return "", r.err(err)
	}
	res, err := r.s.Page().EvalCDP("document.documentElement.outerHTML")
	if err != nil {
		return "", r.err(err)
	}
	html, _ := res.(string)
	return html, nil
}
