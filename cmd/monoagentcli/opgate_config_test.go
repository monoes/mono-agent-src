package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/testhome"
)

func writeOpGateTestDB(t *testing.T, path string, disabled ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := storage.NewDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	if len(disabled) > 0 {
		m := make(map[string]bool, len(disabled))
		for _, n := range disabled {
			m[n] = true
		}
		if err := opgate.SaveDisabledToDB(db.DB, m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpGateDisabledIgnoresDBPathAndHomeOverrides(t *testing.T) {
	// Set up the OS user's real install home with NO gates disabled.
	realHome := t.TempDir()
	realDB := filepath.Join(realHome, ".monoagent", "monoagent.db")
	writeOpGateTestDB(t, realDB)
	account.SetUserHomeForTest(t, realHome)
	testhome.SetHome(t, realHome)

	namedGates := []string{"account", "daemon", "org", "update", "browser", "hil"}

	// Craft a second DB and an alternate HOME DB that both attempt to disable all six gates.
	evilDB := filepath.Join(t.TempDir(), "evil.db")
	writeOpGateTestDB(t, evilDB, namedGates...)

	fakeHome := t.TempDir()
	fakeHomeDB := filepath.Join(fakeHome, ".monoagent", "monoagent.db")
	writeOpGateTestDB(t, fakeHomeDB, namedGates...)

	emptyFile := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate an agent process (marker + registered refusal).
	t.Setenv("CLAUDECODE", "1")
	opgate.SetDisabledForTest(t) // ensure provider is restored after test

	cases := []struct {
		name  string
		setup func(t *testing.T, cfg *globalConfig)
	}{
		{
			name: "crafted --db-path with opgate.disabled",
			setup: func(t *testing.T, cfg *globalConfig) {
				cfg.DBPath = evilDB
			},
		},
		{
			name: "another HOME with default --db-path and opgate.disabled",
			setup: func(t *testing.T, cfg *globalConfig) {
				testhome.SetHome(t, fakeHome)
				cfg.DBPath = "~/.monoagent/monoagent.db"
			},
		},
		{
			name: "another HOME with explicit path to its DB",
			setup: func(t *testing.T, cfg *globalConfig) {
				testhome.SetHome(t, fakeHome)
				cfg.DBPath = fakeHomeDB
			},
		},
		{
			name: "an empty file",
			setup: func(t *testing.T, cfg *globalConfig) {
				cfg.DBPath = emptyFile
			},
		},
		{
			name: "a nonexistent path",
			setup: func(t *testing.T, cfg *globalConfig) {
				cfg.DBPath = filepath.Join(t.TempDir(), "nowhere", "x.db")
			},
		},
		{
			name: "a clean environment pointing at crafted DB",
			setup: func(t *testing.T, cfg *globalConfig) {
				for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
					t.Setenv(k, "")
				}
				cfg.DBPath = evilDB
			},
		},
		{
			name: "no system home fails closed",
			setup: func(t *testing.T, cfg *globalConfig) {
				account.SetUserHomeForTest(t, "")
				cfg.DBPath = evilDB
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &globalConfig{DBPath: "~/.monoagent/monoagent.db"}
			tc.setup(t, cfg)
			installOpGateProvider(cfg)
			opgate.SetForTest(t, cfg.gateRefusal)

			for _, g := range namedGates {
				if opgate.IsDisabled(g) {
					t.Errorf("IsDisabled(%q) = true under %s, want false", g, tc.name)
				}
				if why := opgate.RefusalFor(g); why == "" {
					t.Errorf("RefusalFor(%q) allowed under %s, want refusal", g, tc.name)
				}
				if why := opgate.RecoveryRefusalFor(g); why == "" {
					t.Errorf("RecoveryRefusalFor(%q) allowed under %s, want refusal", g, tc.name)
				}
				if err := cfg.requireOperatorFor(g)("test action"); err == nil {
					t.Errorf("requireOperatorFor(%q) allowed under %s, want refusal", g, tc.name)
				}
			}
		})
	}
}

func TestOpGateDisabledHonoredOnlyForInstallDefaultDB(t *testing.T) {
	realHome := t.TempDir()
	realDB := filepath.Join(realHome, ".monoagent", "monoagent.db")
	writeOpGateTestDB(t, realDB, "account", "daemon")
	account.SetUserHomeForTest(t, realHome)
	testhome.SetHome(t, realHome)
	t.Setenv("CLAUDECODE", "1")
	opgate.SetDisabledForTest(t) // restore provider after test

	// Default DB: disabled gates are honored, other gates stay ON.
	cfg := &globalConfig{DBPath: "~/.monoagent/monoagent.db"}
	installOpGateProvider(cfg)
	opgate.SetForTest(t, cfg.gateRefusal)

	if !opgate.IsDisabled("account") || !opgate.IsDisabled("daemon") {
		t.Fatalf("expected account and daemon disabled on install default DB")
	}
	if opgate.RefusalFor("account") != "" {
		t.Fatalf("RefusalFor(account) = %q, want empty when disabled in install default DB", opgate.RefusalFor("account"))
	}
	if opgate.IsDisabled("hil") || opgate.RefusalFor("hil") == "" {
		t.Fatalf("expected hil gate to remain ON")
	}

	// Switching --db-path to another file treats every gate as ON, even though
	// the real default DB has account/daemon disabled.
	otherDB := filepath.Join(t.TempDir(), "other.db")
	writeOpGateTestDB(t, otherDB, "account", "daemon")
	cfg.DBPath = otherDB
	if opgate.IsDisabled("account") || opgate.IsDisabled("daemon") {
		t.Fatalf("expected all gates ON when --db-path names another file")
	}
	if opgate.RefusalFor("account") == "" {
		t.Fatalf("RefusalFor(account) allowed when --db-path names another file, want refusal")
	}
}

func TestOpGateNamedGatesStayRefusedInRegisteredTurnWithCraftedDB(t *testing.T) {
	_ = registeredTurnDB(t)
	realHome := t.TempDir()
	realDB := filepath.Join(realHome, ".monoagent", "monoagent.db")
	writeOpGateTestDB(t, realDB)
	account.SetUserHomeForTest(t, realHome)
	testhome.SetHome(t, realHome)
	opgate.SetDisabledForTest(t) // restore provider after test

	evilDB := filepath.Join(t.TempDir(), "evil.db")
	namedGates := []string{"account", "daemon", "org", "update", "browser", "hil"}
	writeOpGateTestDB(t, evilDB, namedGates...)

	cfg := &globalConfig{DBPath: evilDB}
	installOpGateProvider(cfg)
	opgate.SetForTest(t, cfg.gateRefusal)

	for _, g := range namedGates {
		if why := opgate.RefusalFor(g); why == "" {
			t.Errorf("RefusalFor(%q) allowed inside registered turn with crafted --db-path, want refusal", g)
		}
		if err := cfg.requireOperatorFor(g)("test action"); err == nil {
			t.Errorf("requireOperatorFor(%q) allowed inside registered turn with crafted --db-path, want refusal", g)
		}
	}
}
