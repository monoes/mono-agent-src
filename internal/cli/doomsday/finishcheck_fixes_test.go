package doomsday

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestBuildRunCharterAcceptsCommandChecks(t *testing.T) {
	ch, err := BuildRunCharter(RunSpec{
		Goal:      "ship feature",
		BudgetUSD: 5,
		Criteria:  []string{"code is clean"},
		Checks:    []string{"go test ./...", "echo ok=>ok"},
		Boss:      Pin{Provider: "claude", Model: "opus", Version: "1"},
		Verifier:  Pin{Provider: "codex", Model: "o3", Version: "1"},
	})
	if err != nil {
		t.Fatalf("BuildRunCharter: %v", err)
	}
	if len(ch.Criteria) != 3 {
		t.Fatalf("len(Criteria) = %d, want 3", len(ch.Criteria))
	}
	if ch.Criteria[0].Kind != "rubric" {
		t.Errorf("criterion 0 = %+v, want rubric", ch.Criteria[0])
	}
	if ch.Criteria[1].Kind != "command" || ch.Criteria[1].Command != "go test ./..." || ch.Criteria[1].Expected != "exit:0" {
		t.Errorf("criterion 1 = %+v, want command 'go test ./...' => 'exit:0'", ch.Criteria[1])
	}
	if ch.Criteria[2].Kind != "command" || ch.Criteria[2].Command != "echo ok" || ch.Criteria[2].Expected != "ok" {
		t.Errorf("criterion 2 = %+v, want command 'echo ok' => 'ok'", ch.Criteria[2])
	}
}

func TestStoreEngineRefusesWhenCoderBoxOn(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE configs (name TEXT PRIMARY KEY, config_data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO configs (name, config_data) VALUES ('coder_mode', '{"enabled":true,"box":"compat"}')`); err != nil {
		t.Fatal(err)
	}
	e := &StoreEngine{
		DB:      db,
		Profile: "default",
		Binding: func(context.Context) (bool, error) { return true, nil },
	}
	err = e.RequireBinding(context.Background())
	if err == nil || !strings.Contains(err.Error(), "turn the sandbox off (coder set --box off) to start an open-ended run") {
		t.Fatalf("RequireBinding with coder.box=compat: err = %v", err)
	}

	// Turning box off clears the refusal.
	if _, err := db.Exec(`UPDATE configs SET config_data = '{"enabled":true,"box":"off"}' WHERE name = 'coder_mode'`); err != nil {
		t.Fatal(err)
	}
	if err := e.RequireBinding(context.Background()); err != nil {
		t.Fatalf("RequireBinding with coder.box=off: unexpected err = %v", err)
	}
}
