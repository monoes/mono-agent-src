package extensioncli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

const (
	profileBrowserMaxTabs     = 20
	profileBrowserMaxTitleLen = 120
	profileBrowserTimeout     = 2 * time.Second
)

// ProfileBrowserInfo is a read-only summary of the browser serving a profile:
// its identity, whether it is explicitly bound to that profile (vs default
// fallback), and non-empty page titles of its open tabs (no URLs/query strings).
type ProfileBrowserInfo struct {
	Instance string   `json:"instance"`
	Label    string   `json:"label"`
	Bound    bool     `json:"bound"`
	Tabs     []string `json:"tabs,omitempty"`
}

// profileBrowserBridge is the read-only slice of extension.RemoteSender used by
// ProbeProfileBrowser, isolated for unit testing.
type profileBrowserBridge interface {
	ResolveTarget(t extension.Target) (extension.ConnInfo, error)
	SendCommandTo(t extension.Target, cmd *extension.Command, timeout time.Duration) (*extension.Response, error)
}

// ProbeProfileBrowser asks the running bridge (best-effort, short timeout,
// read-only) which browser resolves for profileID and collects its non-empty
// tab titles. Returns (nil, nil) when no bridge is running, bridge access is
// refused, or no browser is bound or connected for the profile.
func ProbeProfileBrowser(ctx context.Context, profileID string) (*ProfileBrowserInfo, error) {
	if strings.TrimSpace(profileID) == "" {
		return nil, nil
	}
	if err := extension.PortRefusal(); err != nil {
		return nil, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, profileBrowserTimeout)
	defer cancel()
	st, base, ok := findRunningBridgeCtx(probeCtx)
	if !ok || !st.Connected {
		return nil, nil
	}
	return probeProfileBrowser(extension.NewRemoteSender(base), profileID)
}

func probeProfileBrowser(b profileBrowserBridge, profileID string) (*ProfileBrowserInfo, error) {
	info, err := b.ResolveTarget(extension.Target{Profile: profileID})
	if err != nil {
		var noBrowser *extension.NoBrowserError
		if errors.Is(err, extension.ErrNoExtension) ||
			errors.As(err, &noBrowser) ||
			errors.Is(err, extension.ErrBridgeTooOld) ||
			errors.Is(err, extension.ErrRelayUnauthorized) {
			return nil, nil
		}
		return nil, err
	}

	label := strings.TrimSpace(info.Label)
	if label == "" {
		label = info.Instance
	}

	out := &ProfileBrowserInfo{
		Instance: info.Instance,
		Label:    label,
		Bound:    info.RunsProfile(profileID),
	}

	resp, err := b.SendCommandTo(
		extension.Target{Instance: info.Instance, Profile: profileID},
		&extension.Command{Type: extension.CmdListTabs},
		profileBrowserTimeout,
	)
	if err != nil || resp == nil {
		return out, nil
	}
	out.Tabs = extractTabTitles(resp.Data)
	return out, nil
}

func extractTabTitles(data any) []string {
	if data == nil {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var payload struct {
		Tabs []struct {
			Title string `json:"title"`
		} `json:"tabs"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	titles := make([]string, 0, min(len(payload.Tabs), profileBrowserMaxTabs))
	for _, tab := range payload.Tabs {
		title := strings.Join(strings.Fields(tab.Title), " ")
		if title == "" {
			continue
		}
		titles = append(titles, truncateTitle(title, profileBrowserMaxTitleLen))
		if len(titles) >= profileBrowserMaxTabs {
			break
		}
	}
	if len(titles) == 0 {
		return nil
	}
	return titles
}

func truncateTitle(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-3]) + "..."
}
