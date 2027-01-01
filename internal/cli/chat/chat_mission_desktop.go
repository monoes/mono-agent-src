package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

// ─── A mission's desktop ────────────────────────────────────────────────────
//
// The operator chooses the apps when the mission starts (the desktop_apps
// setting of the mission chat). At every turn of the mission, and of the chats
// under it, the turn's process asks the desktop helper to hold it and all its
// descendants to that list, under the root chat's name, so that the whole
// mission shares one desktop lease (desktopctl/group.go).

var errNoDesktop = errors.New("this machine has no desktop helper")

// desktopRestrict binds this process to a mission. A variable for tests.
var desktopRestrict = func(ctx context.Context, group string, apps []string) error {
	home, err := desktopctl.Home()
	if err != nil {
		return errNoDesktop
	}
	if _, _, ok := desktopctl.InstalledApp(home); !ok {
		return errNoDesktop
	}
	c, err := desktopctl.NewClient(true)
	if err != nil {
		return errNoDesktop
	}
	_, err = c.Call(ctx, desktopctl.Request{Op: desktopctl.OpRestrict, Limit: desktopctl.RestrictArgs{Group: group, Apps: apps}})
	return err
}

// missionRoot is the chat at the top of conversation's tree.
func missionRoot(cs *coderhost.Store, profileID, conversationID string) (string, error) {
	seen := map[string]bool{}
	for id := conversationID; ; {
		s, ok, err := cs.GetSession(profileID, id)
		if err != nil {
			return "", err
		}
		if !ok || s.Parent == "" || seen[s.Parent] {
			return id, nil
		}
		seen[id], id = true, s.Parent
	}
}

// missionDesktop holds a mission turn to its apps and returns what its lead is
// told. Outside a mission it does nothing. warning is for the chat when the
// helper could not be told.
func missionDesktop(ctx context.Context, cfg *Deps, profileID, conversationID string, confirmed bool) (prompt, warning string) {
	db, err := cfg.OpenDB()
	if err != nil {
		return "", ""
	}
	defer db.Close()
	cs := coderhost.NewStore(db.DB)
	root, err := missionRoot(cs, profileID, conversationID)
	if err != nil {
		return "", ""
	}
	mode, err := cs.ChatMode(profileID, root)
	if err != nil || mode == coderhost.ChatModeOpen { // an open-ended run has its own grant
		return "", ""
	}
	if !confirmed && mode != coderhost.ChatModeMission {
		if s, err := openMissionSessionID(ctx, cfg, profileID, root); err != nil || s == 0 {
			return "", ""
		}
	}
	settings, err := cs.GetSettings(profileID, root)
	if err != nil {
		settings = coderhost.Settings{} // no desktop when the list cannot be read
	}
	switch err := desktopRestrict(ctx, root, settings.DesktopApps); {
	case errors.Is(err, errNoDesktop):
		return "", ""
	case err != nil:
		return "\n\nDESKTOP. Desktop control could not be set up for this mission: do not use it, and tell your workers not to.",
			fmt.Sprintf("desktop control could not be limited to this mission's apps: %v", err)
	case len(settings.DesktopApps) == 0:
		return "\n\nDESKTOP. No desktop apps were chosen for this mission, so it has no desktop control. If a task cannot be done without it, say so.", ""
	}
	return "\n\nDESKTOP. For this mission desktop control is limited to these apps: " + strings.Join(settings.DesktopApps, ", ") +
		". The limit holds for your workers too; tell them. Use it only where the browser, nodes and APIs technically cannot do the job. " +
		"One mission at a time holds the desktop and one action runs at a time: on `busy` do other work and retry later. " +
		"On `desktop_stopped` the user stopped it: do not try another route, report it.", ""
}

// guardDesktopApps lets the list grow only before the chat's first message; it
// can be narrowed at any time.
func guardDesktopApps(ctx context.Context, tx coderhost.ChatModeRow, profileID, conversationID string, from, to []string) error {
	if !slices.ContainsFunc(to, func(a string) bool { return !slices.Contains(from, a) }) {
		return nil
	}
	locked, err := coderhost.ChatModeLockedIn(ctx, tx, profileID, conversationID)
	if err != nil {
		return err
	}
	if locked {
		return clicore.InvalidInput("desktop apps are chosen before the first message of a chat; after that they can only be removed")
	}
	return nil
}
