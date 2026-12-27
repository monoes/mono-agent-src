package people

import (
	"bytes"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/testdb"
)

func TestMessagesAddStatusDraftAndValidation(t *testing.T) {
	dbPath := testdb.Path(t)
	db, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO people (id, platform_username, platform, full_name, profile_id) VALUES ('p1', 'elena@cloudforge.example', 'GENERIC', 'Elena', 'default')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	deps := Deps{
		OpenDB:       func() (*storage.Database, error) { return storage.NewDatabase(dbPath) },
		ProfileID:    func() string { return "default" },
		JSONOutput:   func() bool { return false },
		InvalidInput: clicore.InvalidInput,
	}

	// 1. Valid --status draft stores status='draft' (never 'sent').
	cmd := deps.newPeopleMessagesAddCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"p1", "--source", "manual", "--direction", "outbound", "--status", "draft", "--subject", "Follow up", "--body", "Draft body"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("messages add --status draft: %v", err)
	}

	db2, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var gotStatus string
	if err := db2.DB.QueryRow(`SELECT status FROM person_messages WHERE person_id = 'p1' AND profile_id = 'default'`).Scan(&gotStatus); err != nil {
		t.Fatalf("query status: %v", err)
	}
	if gotStatus != "draft" {
		t.Fatalf("status = %q, want %q", gotStatus, "draft")
	}

	// 2. Invalid --status is rejected.
	bad := deps.newPeopleMessagesAddCmd()
	bad.SetArgs([]string{"p1", "--source", "manual", "--status", "bogus", "--body", "hi"})
	if err := bad.Execute(); err == nil {
		t.Fatal("expected error for invalid --status")
	}
}
