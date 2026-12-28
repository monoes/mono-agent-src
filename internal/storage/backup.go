package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupsDir returns the backups directory next to the database in dbDir.
func BackupsDir(dbDir string) string {
	return filepath.Join(dbDir, "backups")
}

// LatestBackup returns the path of the newest .db snapshot inside
// BackupsDir(dbDir), or "" if none exist.
func LatestBackup(dbDir string) string {
	dir := BackupsDir(dbDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type candidate struct {
		path    string
		modTime time.Time
		name    string
	}
	var found []candidate
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		found = append(found, candidate{
			path:    filepath.Join(dir, e.Name()),
			modTime: info.ModTime(),
			name:    e.Name(),
		})
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].modTime.Equal(found[j].modTime) {
			return found[i].modTime.After(found[j].modTime)
		}
		return found[i].name > found[j].name
	})
	return found[0].path
}

// Backup writes a consistent SQLite snapshot of d using VACUUM INTO.
// When destPath is empty, it writes a timestamped file under d.backupsDir().
func (d *Database) Backup(ctx context.Context, destPath string) (string, error) {
	if !d.isFileBacked() {
		return "", errors.New("storage.Backup: database is not file-backed")
	}
	conn, err := d.DB.Conn(ctx)
	if err != nil {
		return "", fmt.Errorf("storage.Backup: get conn: %w", err)
	}
	defer conn.Close()

	if destPath == "" {
		stamp := migrateNow().UTC().Format("20060102T150405")
		for n := 0; n < 1000; n++ {
			name := fmt.Sprintf("backup-%s.db", stamp)
			if n > 0 {
				name = fmt.Sprintf("backup-%s-%03d.db", stamp, n)
			}
			path, err := d.writeSnapshotAs(ctx, conn, name)
			if err == nil || !errors.Is(err, os.ErrExist) {
				return path, err
			}
		}
		return "", fmt.Errorf("storage.Backup: could not allocate unique backup filename for %s", stamp)
	}

	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return "", fmt.Errorf("storage.Backup: resolve dest: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o700); err != nil {
		return "", fmt.Errorf("storage.Backup: mkdir dest: %w", err)
	}
	f, err := os.OpenFile(absDest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("storage.Backup: create dest: %w", err)
	}
	f.Close()
	if _, err := conn.ExecContext(ctx, `VACUUM INTO ?`, absDest); err != nil {
		_ = os.Remove(absDest)
		return "", fmt.Errorf("storage.Backup: vacuum into: %w", err)
	}
	return absDest, nil
}

// VerifyBackup runs PRAGMA quick_check on backupPath read-only and returns an
// error if the file is missing, unreadable, empty, lacks a SQLite header, or is
// not an intact SQLite database.
func VerifyBackup(ctx context.Context, backupPath string) error {
	absPath, err := filepath.Abs(backupPath)
	if err != nil {
		return fmt.Errorf("storage.VerifyBackup: resolve path: %w", err)
	}
	fi, err := os.Stat(absPath)
	if err != nil {
		return fmt.Errorf("storage.VerifyBackup: stat: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("storage.VerifyBackup: %s is not a regular file", absPath)
	}
	if fi.Size() < 16 {
		return fmt.Errorf("storage.VerifyBackup: %s is empty or truncated (%d bytes)", absPath, fi.Size())
	}
	hdrFile, err := os.Open(absPath)
	if err != nil {
		return fmt.Errorf("storage.VerifyBackup: open header: %w", err)
	}
	var hdr [16]byte
	_, herr := io.ReadFull(hdrFile, hdr[:])
	_ = hdrFile.Close()
	if herr != nil || string(hdr[:]) != "SQLite format 3\x00" {
		return fmt.Errorf("storage.VerifyBackup: %s is not a SQLite database file", absPath)
	}
	dsn := fmt.Sprintf("file:%s?mode=ro", (&url.URL{Path: absPath}).EscapedPath())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("storage.VerifyBackup: open: %w", err)
	}
	defer db.Close()

	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&result); err != nil {
		return fmt.Errorf("storage.VerifyBackup: quick_check: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(result), "ok") {
		return fmt.Errorf("storage.VerifyBackup: quick_check failed: %s", result)
	}
	return nil
}

// RestoreDatabase replaces dbPath with a verified copy of backupPath.
// Callers must ensure no daemon or other process holds dbPath open.
// The existing dbPath (if any) and its -wal/-shm/-journal side files are moved
// aside to <dbPath>.damaged-<ts> (with a unique suffix if needed) so nothing is
// destroyed before the replacement rename succeeds, and the backup is copied
// atomically via a temp file + fsync + rename. Returns the path where the old
// file was kept aside (or "" if dbPath did not exist).
func RestoreDatabase(ctx context.Context, dbPath, backupPath string) (string, error) {
	if err := VerifyBackup(ctx, backupPath); err != nil {
		return "", fmt.Errorf("storage.RestoreDatabase: %w", err)
	}
	absDB, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("storage.RestoreDatabase: resolve db path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absDB), 0o700); err != nil {
		return "", fmt.Errorf("storage.RestoreDatabase: mkdir: %w", err)
	}

	// Copy backup to a sibling temp file first so we never disturb the existing
	// DB if copying fails (e.g., disk full).
	tmpPath := fmt.Sprintf("%s.restore-%d.tmp", absDB, time.Now().UnixNano())
	if err := copyFileAtomic(backupPath, tmpPath); err != nil {
		return "", fmt.Errorf("storage.RestoreDatabase: copy backup: %w", err)
	}

	var damagedCopy string
	type movedSide struct{ orig, aside string }
	var movedSides []movedSide
	if _, err := os.Stat(absDB); err == nil {
		stamp := migrateNow().UTC().Format("20060102T150405")
		damagedCopy = fmt.Sprintf("%s.damaged-%s", absDB, stamp)
		if _, serr := os.Stat(damagedCopy); serr == nil {
			for n := 1; n < 1000; n++ {
				cand := fmt.Sprintf("%s.damaged-%s-%03d", absDB, stamp, n)
				if _, serr := os.Stat(cand); os.IsNotExist(serr) {
					damagedCopy = cand
					break
				}
			}
		}
		if err := os.Rename(absDB, damagedCopy); err != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("storage.RestoreDatabase: move damaged db aside: %w", err)
		}
	}
	// Move any WAL/SHM/journal side files aside rather than deleting them
	// before the rename succeeds: this preserves uncheckpointed WAL frames
	// alongside damagedCopy and allows full rollback if os.Rename fails.
	for _, side := range []string{"-wal", "-shm", "-journal"} {
		orig := absDB + side
		if _, err := os.Stat(orig); err != nil {
			continue
		}
		aside := fmt.Sprintf("%s.restore-side-%d%s", absDB, time.Now().UnixNano(), side)
		if damagedCopy != "" {
			aside = damagedCopy + side
		}
		if err := os.Rename(orig, aside); err == nil {
			movedSides = append(movedSides, movedSide{orig: orig, aside: aside})
		}
	}
	if err := os.Rename(tmpPath, absDB); err != nil {
		_ = os.Remove(tmpPath)
		for _, s := range movedSides {
			_ = os.Rename(s.aside, s.orig)
		}
		if damagedCopy != "" {
			_ = os.Rename(damagedCopy, absDB)
		}
		return "", fmt.Errorf("storage.RestoreDatabase: install restored db: %w", err)
	}
	if damagedCopy == "" {
		// No live DB existed; clean up any orphaned side files we moved aside.
		for _, s := range movedSides {
			_ = os.Remove(s.aside)
		}
	}
	return damagedCopy, nil
}

func copyFileAtomic(src, dst string) (retErr error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		cerr := out.Close()
		if retErr == nil {
			retErr = cerr
		}
		if retErr != nil {
			_ = os.Remove(dst)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}
