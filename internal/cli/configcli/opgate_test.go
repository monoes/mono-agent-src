package configcli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/storage"
)

func openTestDB(t *testing.T) func() (*storage.Database, error) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatalf("new test db: %v", err)
	}
	if err := db.ApplyMigrations(); err != nil {
		db.Close()
		t.Fatalf("migrate test db: %v", err)
	}
	db.Close()
	return func() (*storage.Database, error) {
		return storage.NewDatabase(dbPath)
	}
}

func TestConfigOpGateReservedConfig(t *testing.T) {
	if !operator.ReservedConfig(opgate.ConfigName) {
		t.Fatalf("operator.ReservedConfig(%q) = false, want true", opgate.ConfigName)
	}
}

func TestConfigOpGateListDisableEnable(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	openDB := openTestDB(t)
	newCmd := func(jsonOut bool) (*bytes.Buffer, func(args ...string) error) {
		var buf bytes.Buffer
		return &buf, func(args ...string) error {
			cmd := NewCommand(Deps{
				JSONOutput:      func() bool { return jsonOut },
				OpenDB:          openDB,
				RequireOperator: func(string) error { return nil },
			})
			cmd.SetOut(&buf)
			cmd.SetErr(&buf)
			cmd.SetArgs(args)
			return cmd.Execute()
		}
	}

	// Default list: all enabled.
	buf, run := newCmd(true)
	if err := run("opgate", "list"); err != nil {
		t.Fatalf("opgate list: %v", err)
	}
	var listResp struct {
		Gates []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Enabled     bool   `json:"enabled"`
		} `json:"gates"`
		Disabled []string `json:"disabled"`
	}
	if err := json.Unmarshal(buf.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v (raw=%q)", err, buf.String())
	}
	if len(listResp.Gates) == 0 {
		t.Fatal("expected non-empty gates list")
	}
	if len(listResp.Disabled) != 0 {
		t.Fatalf("default disabled = %v, want empty", listResp.Disabled)
	}
	for _, g := range listResp.Gates {
		if !g.Enabled {
			t.Fatalf("gate %q disabled by default", g.Name)
		}
	}

	// Disable doomsday.
	buf, run = newCmd(true)
	if err := run("opgate", "disable", "doomsday"); err != nil {
		t.Fatalf("opgate disable doomsday: %v", err)
	}
	if err := json.Unmarshal(buf.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal disable: %v", err)
	}
	if len(listResp.Disabled) != 1 || listResp.Disabled[0] != "doomsday" {
		t.Fatalf("disabled after disable = %v, want [doomsday]", listResp.Disabled)
	}

	// Unknown gate fails with invalid input.
	_, run = newCmd(true)
	if err := run("opgate", "disable", "no_such_gate"); err == nil {
		t.Fatal("expected error for unknown gate name")
	}

	// Re-enable doomsday.
	buf, run = newCmd(true)
	if err := run("opgate", "enable", "doomsday"); err != nil {
		t.Fatalf("opgate enable doomsday: %v", err)
	}
	if err := json.Unmarshal(buf.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal enable: %v", err)
	}
	if len(listResp.Disabled) != 0 {
		t.Fatalf("disabled after enable = %v, want empty", listResp.Disabled)
	}
}

func TestConfigOpGateRefusesNonOperatorUnconditionally(t *testing.T) {
	// Even if a gate is disabled, opgate enable/disable uses unconditional opgate.Refusal().
	opgate.SetForTest(t, func(bool) string { return "an agent is running this command" })
	opgate.SetDisabledForTest(t, "doomsday", "coder")
	openDB := openTestDB(t)

	for _, verb := range []string{"disable", "enable"} {
		cmd := NewCommand(Deps{
			JSONOutput:      func() bool { return true },
			OpenDB:          openDB,
			RequireOperator: func(string) error { return nil }, // even if Deps.RequireOperator were permissive, unconditional opgate.Refusal() must refuse
		})
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs([]string{"opgate", verb, "doomsday"})
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("opgate %s succeeded for non-operator, want refusal", verb)
		}
		if !strings.Contains(err.Error(), "operator") {
			t.Fatalf("opgate %s error = %q, want operator refusal", verb, err.Error())
		}
	}
}
