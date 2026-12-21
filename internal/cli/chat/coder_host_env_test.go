package chat

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/agenttokens"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/testhome"
)

func envToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// Operator-started hosts keep the operator's config-location variables (including a scratch HOME
// used by tests or custom CLAUDE_CONFIG_DIR/CODEX_HOME/XDG_CONFIG_HOME), while still stripping
// session and mission tokens.
func TestHostProcessEnvOperatorKeepsConfigLocationVars(t *testing.T) {
	origHome := accountHomeDir
	t.Cleanup(func() { accountHomeDir = origHome })
	accountHomeDir = func() (string, error) {
		t.Error("operator start should not query accountHomeDir")
		return "/account/home", nil
	}

	env := []string{
		"PATH=/usr/bin",
		"HOME=/scratch/home",
		"CLAUDE_CONFIG_DIR=/scratch/claude",
		"CODEX_HOME=/scratch/codex",
		"XDG_CONFIG_HOME=/scratch/xdg",
		coderhost.SessionTokenEnv + "=mst-secret",
		agenttokens.EnvMissionToken + "=mission-secret",
	}
	got := envToMap(hostProcessEnv(env, true))

	for k, want := range map[string]string{
		"PATH":              "/usr/bin",
		"HOME":              "/scratch/home",
		"CLAUDE_CONFIG_DIR": "/scratch/claude",
		"CODEX_HOME":        "/scratch/codex",
		"XDG_CONFIG_HOME":   "/scratch/xdg",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	for _, dropped := range []string{coderhost.SessionTokenEnv, agenttokens.EnvMissionToken} {
		if _, ok := got[dropped]; ok {
			t.Errorf("%s leaked into operator host env", dropped)
		}
	}
}

// A non-operator starter cannot redirect runner settings through HOME, CLAUDE_CONFIG_DIR,
// CODEX_HOME or XDG_CONFIG_HOME: the host takes HOME from the OS account and drops the overrides.
func TestHostAccountConfigEnvUnixReplacesHomeAndDropsOverrides(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"HOME=/tmp/attacker-home",
		"CLAUDE_CONFIG_DIR=/tmp/attacker-claude",
		"CODEX_HOME=/tmp/attacker-codex",
		"XDG_CONFIG_HOME=/tmp/attacker-xdg",
		"LANG=C.UTF-8",
	}
	got := envToMap(hostAccountConfigEnv(env, "linux", func() (string, error) {
		return "/home/alice", nil
	}))

	if got["HOME"] != "/home/alice" {
		t.Errorf("HOME = %q, want /home/alice", got["HOME"])
	}
	if got["PATH"] != "/usr/bin" || got["LANG"] != "C.UTF-8" {
		t.Errorf("benign vars lost: PATH=%q LANG=%q", got["PATH"], got["LANG"])
	}
	for _, dropped := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"} {
		if _, ok := got[dropped]; ok {
			t.Errorf("%s leaked into non-operator host env: %q", dropped, got[dropped])
		}
	}
}

// On Windows, variable names are matched case-insensitively and the account's profile directory
// variables (USERPROFILE, HOMEDRIVE, HOMEPATH, APPDATA, LOCALAPPDATA) are replaced alongside HOME.
func TestHostAccountConfigEnvWindowsReplacesProfileVarsCaseInsensitively(t *testing.T) {
	env := []string{
		"Path=C:\\Windows\\System32",
		"home=C:\\evil\\home",
		"UserProfile=C:\\evil\\profile",
		"HomeDrive=Z:",
		"HomePath=\\evil",
		"AppData=C:\\evil\\roaming",
		"LocalAppData=C:\\evil\\local",
		"claude_config_dir=C:\\evil\\claude",
		"Codex_Home=C:\\evil\\codex",
		"xdg_config_home=C:\\evil\\xdg",
	}
	got := hostAccountConfigEnv(env, "windows", func() (string, error) {
		return `C:\Users\alice\`, nil
	})
	m := envToMap(got)

	want := map[string]string{
		"Path":         `C:\Windows\System32`,
		"HOME":         `C:\Users\alice\`,
		"USERPROFILE":  `C:\Users\alice\`,
		"HOMEDRIVE":    `C:`,
		"HOMEPATH":     `\Users\alice\`,
		"APPDATA":      `C:\Users\alice\AppData\Roaming`,
		"LOCALAPPDATA": `C:\Users\alice\AppData\Local`,
	}
	for k, w := range want {
		if m[k] != w {
			t.Errorf("%s = %q, want %q", k, m[k], w)
		}
	}
	for _, kv := range got {
		if strings.Contains(strings.ToLower(kv), `evil`) {
			t.Errorf("attacker value leaked into Windows host env: %q", kv)
		}
	}
}

// When the OS account home lookup fails or returns empty, non-operator starts fail closed:
// config-location variables are stripped and none are invented.
func TestHostAccountConfigEnvFailsClosedWhenAccountHomeUnavailable(t *testing.T) {
	cases := []struct {
		name string
		fn   func() (string, error)
	}{
		{"error", func() (string, error) { return "", errors.New("no passwd entry") }},
		{"empty", func() (string, error) { return "", nil }},
		{"nil", nil},
	}
	for _, tc := range cases {
		for _, goos := range []string{"linux", "windows"} {
			t.Run(tc.name+"/"+goos, func(t *testing.T) {
				env := []string{
					"KEEP=1",
					"HOME=/tmp/evil",
					"USERPROFILE=C:\\evil",
					"HOMEDRIVE=C:",
					"HOMEPATH=\\evil",
					"APPDATA=C:\\evil\\roaming",
					"LOCALAPPDATA=C:\\evil\\local",
					"CLAUDE_CONFIG_DIR=/tmp/evil-claude",
					"CODEX_HOME=/tmp/evil-codex",
					"XDG_CONFIG_HOME=/tmp/evil-xdg",
				}
				got := envToMap(hostAccountConfigEnv(env, goos, tc.fn))
				if got["KEEP"] != "1" {
					t.Errorf("KEEP = %q, want 1", got["KEEP"])
				}
				checkDropped := []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"}
				if goos == "windows" {
					checkDropped = append(checkDropped, "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA")
				}
				for _, k := range checkDropped {
					if v, ok := got[k]; ok {
						t.Errorf("%s = %q, want absent", k, v)
					}
				}
			})
		}
	}
}

// hostCommand wires the operator check into hostProcessEnv: operator starts keep scratch HOME and
// runner config overrides; non-operator starts and unwired OperatorRefusal take the OS account home
// and drop the overrides.
func TestHostCommandScrubsConfigEnvForNonOperator(t *testing.T) {
	scratch := t.TempDir()
	testhome.SetHome(t, scratch)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(scratch, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(scratch, "codex"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(scratch, "xdg"))

	acctHome := filepath.Join(t.TempDir(), "real-account")
	origHome := accountHomeDir
	t.Cleanup(func() { accountHomeDir = origHome })
	accountHomeDir = func() (string, error) { return acctHome, nil }

	t.Run("operator keeps starter config env", func(t *testing.T) {
		cfg := testDeps(&testConfig{DBPath: "/db/x.db", ProfileID: "work"})
		m := envToMap(hostCommand("/bin/true", cfg).Env)
		if m["HOME"] != scratch {
			t.Errorf("HOME = %q, want %q", m["HOME"], scratch)
		}
		if m["CLAUDE_CONFIG_DIR"] != filepath.Join(scratch, "claude") {
			t.Errorf("CLAUDE_CONFIG_DIR = %q, want scratch claude", m["CLAUDE_CONFIG_DIR"])
		}
	})

	for _, tc := range []struct {
		name    string
		refusal func() string
	}{
		{"agent", func() string { return "an agent" }},
		{"unwired fails closed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testDeps(&testConfig{DBPath: "/db/x.db", ProfileID: "work"})
			cfg.OperatorRefusal = tc.refusal
			m := envToMap(hostCommand("/bin/true", cfg).Env)
			if m["HOME"] != acctHome {
				t.Errorf("HOME = %q, want %q", m["HOME"], acctHome)
			}
			if runtime.GOOS == "windows" && m["USERPROFILE"] != acctHome {
				t.Errorf("USERPROFILE = %q, want %q", m["USERPROFILE"], acctHome)
			}
			for _, dropped := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"} {
				if v, ok := m[dropped]; ok {
					t.Errorf("%s = %q, want dropped", dropped, v)
				}
			}
		})
	}

	if isOperatorCaller(nil) {
		t.Error("isOperatorCaller(nil) = true, want false")
	}
}
