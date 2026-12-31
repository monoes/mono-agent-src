// wails-app/app_desktop_control.go
//
// Desktop control while agents work: what the helper is doing, the Stop button
// and the apps of a mission chat. The helper decides what is allowed; these
// bindings ask it, and write the mission's list through the CLI.
package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

// desktopControlClient is what the bindings need of the helper.
type desktopControlClient interface {
	Call(context.Context, desktopctl.Request) (desktopctl.Response, error)
}

// desktopControlHooks are variables for tests.
var (
	desktopClient = func(autostart bool) (desktopControlClient, error) { return desktopctl.NewClient(autostart) }
	// desktopInstalled reports the helper and where its record is.
	desktopInstalled = func() (record string, ok bool) {
		home, err := desktopctl.Home()
		if err != nil {
			return "", false
		}
		_, _, ok = desktopctl.InstalledApp(home)
		return desktopctl.PathsUnder(home).Record, ok
	}
)

type desktopActivity struct {
	Time  string            `json:"time"`
	Event string            `json:"event"`
	Data  map[string]string `json:"data,omitempty"`
}

type desktopControlState struct {
	Installed bool              `json:"installed"`
	Running   bool              `json:"running"`
	Stopped   bool              `json:"stopped"`
	Holder    string            `json:"holder,omitempty"`
	StopKey   string            `json:"stopKey,omitempty"`
	Activity  []desktopActivity `json:"activity,omitempty"`
}

func desktopCall(timeout time.Duration, autostart bool, req desktopctl.Request) (desktopctl.Response, error) {
	c, err := desktopClient(autostart)
	if err != nil {
		return desktopctl.Response{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.Call(ctx, req)
}

func desktopJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return aiError(err)
	}
	return string(b)
}

// GetDesktopControl is what desktop control is doing now. It never starts the
// helper.
func (a *App) GetDesktopControl() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	record, ok := desktopInstalled()
	st := desktopControlState{Installed: ok}
	if !ok {
		return desktopJSON(st)
	}
	if res, err := desktopCall(3*time.Second, false, desktopctl.Request{Op: desktopctl.OpStatus}); err == nil && res.Status != nil {
		st.Running, st.Stopped, st.Holder, st.StopKey = true, res.Status.Stopped, res.Status.Holder, res.Status.StopKey
	}
	entries, _ := desktopctl.RecentRecord(record, 20)
	for i := len(entries) - 1; i >= 0; i-- { // newest first
		st.Activity = append(st.Activity, desktopActivity{Time: entries[i].Time, Event: entries[i].Event, Data: entries[i].Data})
	}
	return desktopJSON(st)
}

// StopDesktopControl stops all desktop control. It only takes away, so it has
// no gate, not even a sign-in.
func (a *App) StopDesktopControl() string {
	if _, err := desktopCall(10*time.Second, true, desktopctl.Request{Op: desktopctl.OpStop}); err != nil {
		return aiError(err)
	}
	return `{"ok":true}`
}

// ResumeDesktopControl asks the helper to lift a stop; it asks the user in its
// own dialog.
func (a *App) ResumeDesktopControl() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if _, err := desktopCall(3*time.Minute, true, desktopctl.Request{Op: desktopctl.OpResume}); err != nil {
		return aiError(err)
	}
	return `{"ok":true}`
}

// ListDesktopApps lists the running apps a mission can be given.
func (a *App) ListDesktopApps() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	res, err := desktopCall(30*time.Second, true, desktopctl.Request{Op: desktopctl.OpApps})
	if err != nil {
		return aiError(err)
	}
	return desktopJSON(map[string]any{"apps": res.Apps})
}

// SetMissionDesktopApps sets the apps of a mission chat (before its first
// message; later they can only be removed), then has the helper ask the user
// on screen for each one it does not allow yet. refused names those the user
// did not allow or that are closed.
func (a *App) SetMissionDesktopApps(conversationID string, apps []string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.RefusalFor("coder"); why != "" {
		return taskRefusal("only the user can choose a mission's desktop apps: " + why + " (operator_only)")
	}
	if apps == nil {
		apps = []string{}
	}
	if len(apps) > 0 {
		if bad := authorityConfirm(a, "Let this mission use these desktop apps? "+strings.Join(apps, ", ")+"."); bad != "" {
			return bad
		}
	}
	patch, err := json.Marshal(map[string][]string{"desktop_apps": apps})
	if err != nil {
		return aiError(err)
	}
	out := a.jsonResult("coder", "sessions", "settings", "set", "--patch="+string(patch), "--", conversationID)
	var set struct {
		Error any `json:"error"`
	}
	if json.Unmarshal([]byte(out), &set) != nil || set.Error != nil {
		return out
	}
	refused := []string{}
	for _, app := range apps {
		if _, err := desktopCall(3*time.Minute, true, desktopctl.Request{Op: desktopctl.OpRequest, Ask: desktopctl.RequestArgs{App: app}}); err != nil {
			refused = append(refused, app+": "+err.Error())
		}
	}
	return desktopJSON(map[string]any{"apps": apps, "refused": refused})
}
