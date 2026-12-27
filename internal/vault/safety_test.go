package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/monoes/mono-agent/internal/fsconfine"
	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/monoes/mono-agent/internal/storage"
)

func newFullVaultTestDB(t *testing.T) *storage.Database {
	t.Helper()
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatalf("NewDatabase: %v", err)
	}
	if err := db.ApplyMigrations(); err != nil {
		db.Close()
		t.Fatalf("ApplyMigrations: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRegister_HonorsFSConfine(t *testing.T) {
	home := setHomeForTest(t)
	db := newFullVaultTestDB(t).DB

	workdir := filepath.Join(home, "work")
	outside := filepath.Join(home, "Pictures")
	if err := os.MkdirAll(workdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideImg := filepath.Join(outside, "private.png")
	insideImg := filepath.Join(workdir, "ok.png")
	if err := os.WriteFile(outsideImg, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(insideImg, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := ContextWithProfileID(context.Background(), "p1")
	ctx = fsconfine.WithRoot(ctx, workdir)
	ctx = fsconfine.GuardHiddenHome(ctx, fsconfine.Guard{})

	if _, err := Register(ctx, db, outsideImg, "test", "", ""); !errors.Is(err, fsconfine.ErrOutsideWorkdir) {
		t.Fatalf("Register outside workdir: got err=%v, want ErrOutsideWorkdir", err)
	}

	id, err := Register(ctx, db, insideImg, "test", "", "")
	if err != nil {
		t.Fatalf("Register inside workdir: %v", err)
	}
	if id == "" {
		t.Fatal("expected non-empty vault id")
	}
	Wait()
}

func TestRegister_SkipsExistingOrphanFileWithoutOverwriting(t *testing.T) {
	setHomeForTest(t)
	db := newFullVaultTestDB(t).DB
	ctx := ContextWithProfileID(context.Background(), "p1")

	vdir := profiledir.VaultDir(db, "p1")
	if err := os.MkdirAll(vdir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(vdir, "img-001.png")
	if err := os.WriteFile(orphan, []byte("original-orphan"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(t.TempDir(), "new.png")
	if err := os.WriteFile(src, []byte("new-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	id, err := Register(ctx, db, src, "test", "", "")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if id != "img-002" {
		t.Fatalf("id = %q, want img-002", id)
	}
	gotOrphan, err := os.ReadFile(orphan)
	if err != nil {
		t.Fatalf("reading orphan: %v", err)
	}
	if string(gotOrphan) != "original-orphan" {
		t.Fatalf("orphan was overwritten: got %q", gotOrphan)
	}
	Wait()
}

func TestRegisterDocument_SkipsExistingOrphanFileWithoutOverwriting(t *testing.T) {
	setHomeForTest(t)
	db := newFullVaultTestDB(t).DB
	ctx := ContextWithProfileID(context.Background(), "p1")

	docsDir := filepath.Join(profiledir.VaultDir(db, "p1"), "documents")
	if err := os.MkdirAll(docsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(docsDir, "doc-001.pdf")
	if err := os.WriteFile(orphan, []byte("original-doc"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(t.TempDir(), "resume.pdf")
	if err := os.WriteFile(src, []byte("new-doc"), 0o600); err != nil {
		t.Fatal(err)
	}

	id, err := RegisterDocument(ctx, db, src, "upload")
	if err != nil {
		t.Fatalf("RegisterDocument: %v", err)
	}
	if id != "doc-002" {
		t.Fatalf("id = %q, want doc-002", id)
	}
	gotOrphan, err := os.ReadFile(orphan)
	if err != nil {
		t.Fatalf("reading orphan: %v", err)
	}
	if string(gotOrphan) != "original-doc" {
		t.Fatalf("orphan doc was overwritten: got %q", gotOrphan)
	}
}

func TestMoveFiles_RefusesDestinationCollision(t *testing.T) {
	db := newVaultTestDB(t)
	fromDir := t.TempDir()
	toDir := t.TempDir()

	srcPath := filepath.Join(fromDir, "img-001.png")
	destPath := filepath.Join(toDir, "img-001.png")
	if err := os.WriteFile(srcPath, []byte("from-src"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destPath, []byte("existing-dest"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vault_images (id, path, filename, profile_id) VALUES ('img-001', ?, 'img-001.png', 'p1')`, srcPath); err != nil {
		t.Fatal(err)
	}

	moved, errs := MoveFiles(context.Background(), db, "p1", fromDir, toDir)
	if moved != 0 || len(errs) != 1 {
		t.Fatalf("moved=%d errs=%v, want moved=0 and 1 error", moved, errs)
	}
	gotDest, _ := os.ReadFile(destPath)
	if string(gotDest) != "existing-dest" {
		t.Fatalf("destination file was clobbered: %q", gotDest)
	}
	if _, err := os.Stat(srcPath); err != nil {
		t.Fatalf("source file should remain intact: %v", err)
	}
}

func TestMoveFiles_CrossDeviceFallback(t *testing.T) {
	db := newVaultTestDB(t)
	fromDir := t.TempDir()
	toDir := t.TempDir()

	srcPath := filepath.Join(fromDir, "img-001.png")
	if err := os.WriteFile(srcPath, []byte("cross-fs-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vault_images (id, path, filename, profile_id) VALUES ('img-001', ?, 'img-001.png', 'p1')`, srcPath); err != nil {
		t.Fatal(err)
	}

	origRename := renameFile
	renameFile = func(oldpath, newpath string) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameFile = origRename })

	moved, errs := MoveFiles(context.Background(), db, "p1", fromDir, toDir)
	if moved != 1 || len(errs) != 0 {
		t.Fatalf("moved=%d errs=%v, want moved=1 errs=0", moved, errs)
	}
	destPath := filepath.Join(toDir, "img-001.png")
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("reading moved file: %v", err)
	}
	if string(got) != "cross-fs-bytes" {
		t.Fatalf("got %q, want cross-fs-bytes", got)
	}
	if _, err := os.Stat(srcPath); !os.IsNotExist(err) {
		t.Fatalf("source should be removed after cross-fs copy + db update, stat err=%v", err)
	}
	var dbPath string
	if err := db.QueryRow(`SELECT path FROM vault_images WHERE id = 'img-001'`).Scan(&dbPath); err != nil {
		t.Fatal(err)
	}
	if dbPath != destPath {
		t.Fatalf("db path = %q, want %q", dbPath, destPath)
	}
}

func TestMoveFiles_RollsBackRenameOnDBUpdateFailure(t *testing.T) {
	db := newVaultTestDB(t)
	fromDir := t.TempDir()
	toDir := t.TempDir()

	srcPath := filepath.Join(fromDir, "img-001.png")
	if err := os.WriteFile(srcPath, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vault_images (id, path, filename, profile_id) VALUES ('img-001', ?, 'img-001.png', 'p1')`, srcPath); err != nil {
		t.Fatal(err)
	}
	// Trigger an error on UPDATE so the post-rename DB write fails.
	if _, err := db.Exec(`CREATE TRIGGER fail_update BEFORE UPDATE ON vault_images BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}

	moved, errs := MoveFiles(context.Background(), db, "p1", fromDir, toDir)
	if moved != 0 || len(errs) != 1 {
		t.Fatalf("moved=%d errs=%v, want moved=0 errs=1", moved, errs)
	}
	if _, err := os.Stat(srcPath); err != nil {
		t.Fatalf("source file should have been moved back on DB update failure: %v", err)
	}
	destPath := filepath.Join(toDir, "img-001.png")
	if _, err := os.Stat(destPath); !os.IsNotExist(err) {
		t.Fatalf("destination file should not exist after rollback: stat err=%v", err)
	}
}
