package health

import (
	"context"
	"strings"
	"testing"
)

func TestCheckProfileBrowser(t *testing.T) {
	ctx := context.Background()

	t.Run("no profile skips and asks for --profile", func(t *testing.T) {
		called := false
		env := &Env{
			ProfileBrowser: func(context.Context, string) (ProfileBrowserInfo, bool, error) {
				called = true
				return ProfileBrowserInfo{}, false, nil
			},
		}
		res := checkProfileBrowser(ctx, env)
		if res.Status != StatusSkip || !strings.Contains(res.Summary, "pass --profile") || called {
			t.Fatalf("res = %+v, called = %v", res, called)
		}
	})

	t.Run("nil hook skips", func(t *testing.T) {
		res := checkProfileBrowser(ctx, &Env{ProfileID: "work"})
		if res.Status != StatusSkip {
			t.Fatalf("res = %+v, want skip", res)
		}
	})

	t.Run("bound browser with tabs", func(t *testing.T) {
		env := &Env{
			ProfileID: "work",
			ProfileBrowser: func(_ context.Context, id string) (ProfileBrowserInfo, bool, error) {
				if id != "work" {
					t.Errorf("profileID = %q, want work", id)
				}
				return ProfileBrowserInfo{
					Instance: "edge-1",
					Label:    "Edge Work",
					Bound:    true,
					Tabs:     []string{"GitHub", "Linear"},
				}, true, nil
			},
		}
		res := checkProfileBrowser(ctx, env)
		if res.Status != StatusOK || res.Summary != "Edge Work (bound, 2 tabs)" {
			t.Fatalf("res = %+v", res)
		}
		if !strings.Contains(res.Detail, "GitHub") || !strings.Contains(res.Detail, "Linear") {
			t.Errorf("detail = %q, want tab titles", res.Detail)
		}
	})

	t.Run("default browser with one tab", func(t *testing.T) {
		env := &Env{
			ProfileID: "personal",
			ProfileBrowser: func(context.Context, string) (ProfileBrowserInfo, bool, error) {
				return ProfileBrowserInfo{
					Instance: "chrome-1",
					Label:    "Chrome",
					Bound:    false,
					Tabs:     []string{"Docs"},
				}, true, nil
			},
		}
		res := checkProfileBrowser(ctx, env)
		if res.Status != StatusOK || res.Summary != "Chrome (fallback, 1 tab)" || !strings.Contains(res.Detail, "Docs") {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("no browser connected", func(t *testing.T) {
		env := &Env{
			ProfileID: "work",
			ProfileBrowser: func(context.Context, string) (ProfileBrowserInfo, bool, error) {
				return ProfileBrowserInfo{}, false, nil
			},
		}
		res := checkProfileBrowser(ctx, env)
		if res.Status != StatusInfo || res.Summary != "no browser bound or connected" {
			t.Fatalf("res = %+v", res)
		}
	})
}
