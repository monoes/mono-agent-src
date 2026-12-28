package profile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestProfileGetIncludesBrowserWhenPresent(t *testing.T) {
	dbPath := newProfileDocsCLITestDB(t)

	hook := func(_ context.Context, profileID string) (*ProfileBrowserInfo, error) {
		if profileID != "default" {
			t.Errorf("ProfileBrowser called with %q, want default", profileID)
		}
		return &ProfileBrowserInfo{
			Instance: "edge-1",
			Label:    "Edge Work",
			Bound:    true,
			Tabs:     []string{"GitHub", "Calendar"},
		}, nil
	}

	t.Run("json output includes browser", func(t *testing.T) {
		var runErr error
		out := captureStdout(t, func() {
			d := testDeps(&testConfig{DBPath: dbPath, JSONOutput: true})
			d.ProfileBrowser = hook
			cmd := NewCommand(d)
			cmd.SetArgs([]string{"get", "default"})
			runErr = cmd.Execute()
		})
		if runErr != nil {
			t.Fatalf("profile get --json: %v", runErr)
		}
		var got profileJSON
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("unmarshal %q: %v", out, err)
		}
		if got.Browser == nil || got.Browser.Label != "Edge Work" || !got.Browser.Bound || len(got.Browser.Tabs) != 2 {
			t.Fatalf("browser = %+v", got.Browser)
		}
	})

	t.Run("human output prints browser and tab titles", func(t *testing.T) {
		var runErr error
		out := captureStdout(t, func() {
			d := testDeps(&testConfig{DBPath: dbPath, JSONOutput: false})
			d.ProfileBrowser = hook
			cmd := NewCommand(d)
			cmd.SetArgs([]string{"get", "default"})
			runErr = cmd.Execute()
		})
		if runErr != nil {
			t.Fatalf("profile get: %v", runErr)
		}
		for _, want := range []string{"browser: Edge Work (bound, 2 tabs)", "  - GitHub", "  - Calendar"} {
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("json omits browser when hook returns nil", func(t *testing.T) {
		var runErr error
		out := captureStdout(t, func() {
			d := testDeps(&testConfig{DBPath: dbPath, JSONOutput: true})
			d.ProfileBrowser = func(context.Context, string) (*ProfileBrowserInfo, error) { return nil, nil }
			cmd := NewCommand(d)
			cmd.SetArgs([]string{"get", "default"})
			runErr = cmd.Execute()
		})
		if runErr != nil {
			t.Fatalf("profile get --json: %v", runErr)
		}
		if strings.Contains(out, `"browser"`) {
			t.Errorf("expected browser key to be omitted when nil, got:\n%s", out)
		}
	})
}
