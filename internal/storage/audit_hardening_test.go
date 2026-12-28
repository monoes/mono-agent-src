package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyBackupRejectsZeroByteAndNonSQLite(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackup(context.Background(), empty); err == nil {
		t.Fatal("VerifyBackup accepted a 0-byte file")
	}

	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, []byte("not a sqlite database file at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackup(context.Background(), junk); err == nil {
		t.Fatal("VerifyBackup accepted a non-SQLite file")
	}
}

func TestRestoreDatabasePreservesWALSideFilesWithDamagedCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "live.db")
	db, err := NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	backupPath, err := db.Backup(context.Background(), filepath.Join(dir, "good.db"))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an uncheckpointed -wal side file next to the live DB.
	walContent := []byte("wal-side-bytes")
	if err := os.WriteFile(dbPath+"-wal", walContent, 0o600); err != nil {
		t.Fatal(err)
	}

	damaged, err := RestoreDatabase(context.Background(), dbPath, backupPath)
	if err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	if damaged == "" {
		t.Fatal("expected damagedCopy path")
	}
	gotWAL, err := os.ReadFile(damaged + "-wal")
	if err != nil {
		t.Fatalf("expected -wal side file moved alongside damagedCopy: %v", err)
	}
	if string(gotWAL) != string(walContent) {
		t.Fatalf("damaged -wal content = %q, want %q", gotWAL, walContent)
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("stale -wal remained next to restored db: %v", err)
	}
}
