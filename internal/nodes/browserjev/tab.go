package browserjev

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/jevpick"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// A run on a tab that is already open (`tab_id`): nothing is opened or
// navigated, and the tab is never closed. `url` then names the site the tab
// must be on, so a run does not act on whatever happens to be in that tab. A
// run an AI started is held to the same rules as on a tab it opens, and may
// not take a tab an application holds.

// openTabFunc takes over an open tab.
type openTabFunc func(ctx context.Context, tab int) (driver, error)

// parseTabID reads `tab_id`: absent or "" is 0 (a new tab).
func parseTabID(config map[string]interface{}) (int, error) {
	var id int
	switch v := config["tab_id"].(type) {
	case nil:
		return 0, nil
	case float64:
		if v != float64(int(v)) {
			id = -1
		} else {
			id = int(v)
		}
	case int:
		id = v
	case string:
		if v = strings.TrimSpace(v); v == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			n = -1
		}
		id = n
	default:
		id = -1
	}
	if id < 0 {
		return 0, fmt.Errorf("%w: browser.jev tab_id must be a tab's number (monoagentcli browser tabs)", workflow.ErrInvalidConfig)
	}
	return id, nil
}

// takeTab takes over cfg.tab for a run held to gate: the tab is on cfg.url's
// site, allowed, and not one an application holds.
func (n *Node) takeTab(ctx context.Context, cfg runConfig, gate *runGate) (driver, error) {
	if gate.ai {
		if err := browserctl.CheckParked(vault.DBFromContext(ctx), cfg.tab); err != nil {
			return nil, fmt.Errorf("%s started this run: %w", gate.who.name, err)
		}
	}
	open := n.openTab
	if open == nil {
		open = openExistingTab
	}
	drv, err := open(ctx, cfg.tab)
	if err != nil {
		return nil, err
	}
	t, ok := drv.(tabURLer)
	if !ok {
		return nil, fmt.Errorf("tab %d: its address cannot be read", cfg.tab)
	}
	at, err := t.TabURL()
	if err != nil {
		return nil, fmt.Errorf("tab %d: reading its address: %w", cfg.tab, err)
	}
	if browserctl.Origin(at) != browserctl.Origin(cfg.url) {
		return nil, fmt.Errorf("tab %d is on %s, not on %s as url says: nothing was done", cfg.tab, browserctl.Origin(at), browserctl.Origin(cfg.url))
	}
	// Before the guard or the first look reaches it.
	if err := gate.checkPage(ctx, drv, at); err != nil {
		return nil, err
	}
	return drv, nil
}

// openExistingTab takes over tab in the run's profile's browser.
func openExistingTab(ctx context.Context, tab int) (driver, error) {
	profile, err := runProfile(ctx)
	if err != nil {
		return nil, err
	}
	db := vault.DBFromContext(ctx)
	perms := browserctl.DefaultPermissions()
	if db != nil {
		if perms, err = browserctl.LoadPermissions(db); err != nil {
			return nil, fmt.Errorf("read the browser permissions: %w", err)
		}
	}
	sender, err := browserctl.FindBridge()
	if err != nil {
		return nil, err
	}
	s, err := browserctl.Open(browserctl.Options{Profile: profile, Tab: tab, Permissions: &perms, DB: db, Sender: sender})
	if err != nil {
		return nil, fmt.Errorf("tab %d: %w", tab, err)
	}
	page := s.FollowingPage()
	b := jevpick.NewBrowser(page)
	if err := b.EmulateFocus(); err != nil {
		return nil, fmt.Errorf("tab %d: %w", tab, err)
	}
	return extDriver{b, page}, nil
}

// TabID is the tab the run drives.
func (d extDriver) TabID() int {
	if d.page == nil {
		return 0
	}
	return d.page.TabID()
}
