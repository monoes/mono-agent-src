package filelock

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockTryLockUnlock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.lock")
	f1, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f1.Close()

	f2, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()

	if err := Lock(f1); err != nil {
		t.Fatalf("Lock(f1): %v", err)
	}
	ok, err := TryLock(f2)
	if err != nil {
		t.Fatalf("TryLock(f2) while locked: %v", err)
	}
	if ok {
		t.Fatal("TryLock(f2) succeeded while f1 held the lock")
	}
	if err := Unlock(f1); err != nil {
		t.Fatalf("Unlock(f1): %v", err)
	}
	ok, err = TryLock(f2)
	if err != nil {
		t.Fatalf("TryLock(f2) after unlock: %v", err)
	}
	if !ok {
		t.Fatal("TryLock(f2) failed after f1 unlocked")
	}
	if err := Unlock(f2); err != nil {
		t.Fatalf("Unlock(f2): %v", err)
	}
}
