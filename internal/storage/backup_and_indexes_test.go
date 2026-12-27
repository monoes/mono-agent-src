package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileFKIndexes_CreatedAndUsed(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatalf("NewDatabase: %v", err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatalf("ApplyMigrations: %v", err)
	}

	wantIndexes := []string{
		"idx_ai_chat_events_turn_id",
		"idx_ai_chat_events_conversation_id",
		"idx_posts_person_id",
		"idx_person_links_person_a",
		"idx_people_tags_tag_id",
	}
	for _, name := range wantIndexes {
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil {
			t.Fatalf("checking index %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("expected index %s to exist, got count=%d", name, n)
		}
	}

	// Verify EXPLAIN QUERY PLAN for ai_chat_events(turn_id) uses SEARCH, not SCAN.
	rows, err := db.DB.Query(`EXPLAIN QUERY PLAN SELECT 1 FROM ai_chat_events WHERE turn_id = 't1'`)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer rows.Close()
	var plans []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plans = append(plans, detail)
	}
	joined := strings.Join(plans, "; ")
	if !strings.Contains(joined, "idx_ai_chat_events_turn_id") {
		t.Errorf("query plan did not use idx_ai_chat_events_turn_id: %s", joined)
	}
}

func TestBackupVerifyAndRestoreDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "monoagent.db")

	db, err := NewDatabase(dbPath)
	if err != nil {
		t.Fatalf("NewDatabase: %v", err)
	}
	if err := db.ApplyMigrations(); err != nil {
		db.Close()
		t.Fatalf("ApplyMigrations: %v", err)
	}
	if _, err := db.DB.Exec(`CREATE TABLE test_restore (k TEXT PRIMARY KEY, v TEXT)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO test_restore (k, v) VALUES ('hello', 'world')`); err != nil {
		db.Close()
		t.Fatal(err)
	}

	backupPath, err := db.Backup(ctx, "")
	if err != nil {
		db.Close()
		t.Fatalf("Backup: %v", err)
	}
	db.Close()

	if got := LatestBackup(dir); got != backupPath {
		t.Fatalf("LatestBackup = %q, want %q", got, backupPath)
	}

	// Verify ExplainOpenError names the backups folder and newest snapshot.
	explained := ExplainOpenError(errors.New("SQLITE_CORRUPT: database disk image is malformed"), dir)
	if !strings.Contains(explained.Error(), BackupsDir(dir)) || !strings.Contains(explained.Error(), backupPath) {
		t.Errorf("ExplainOpenError = %q, want backups dir and latest snapshot", explained.Error())
	}

	// Corrupt the live DB and leave a stale -wal file.
	if err := os.WriteFile(dbPath, []byte("not a sqlite db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", []byte("stale wal"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Refuses restoring from a corrupt backup.
	badBackup := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(badBackup, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreDatabase(ctx, dbPath, badBackup); err == nil {
		t.Fatal("expected RestoreDatabase to reject corrupt backup")
	}

	// Restores cleanly from the valid backup, keeping damaged file aside and removing -wal.
	damagedCopy, err := RestoreDatabase(ctx, dbPath, backupPath)
	if err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	if damagedCopy == "" {
		t.Fatal("expected damagedCopy path")
	}
	if _, err := os.Stat(damagedCopy); err != nil {
		t.Fatalf("damaged copy missing: %v", err)
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("stale -wal should have been removed, stat err=%v", err)
	}

	reopened, err := NewDatabase(dbPath)
	if err != nil {
		t.Fatalf("reopen restored db: %v", err)
	}
	defer reopened.Close()
	var val string
	if err := reopened.DB.QueryRow(`SELECT v FROM test_restore WHERE k = 'hello'`).Scan(&val); err != nil {
		t.Fatalf("query restored row: %v", err)
	}
	if val != "world" {
		t.Fatalf("restored value = %q, want world", val)
	}
}
