package captureindex

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/vault"
)

// A pass with Documents set also indexes the rows that are no capture: the
// new, changed and (with RetryFailed) failed ones. Without it, as the bridge
// runs, they are left alone.
func TestIndexProfileDocuments(t *testing.T) {
	ctx := context.Background()
	sdb, err := storage.NewDatabase(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sdb.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sdb.DB.Close() })
	db := sdb.DB

	dir := t.TempDir()
	add := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		id, _, err := vault.RegisterDiscoveredDocument(ctx, db, "default", path, name, int64(len(name)))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("a.md")
	add("bad.md")

	var seen []string
	ix := &Indexer{
		Companions: func(context.Context) bool { return false },
		IngestFile: func(_ context.Context, _ *sql.DB, _, path string) error {
			seen = append(seen, filepath.Base(path))
			if strings.HasPrefix(filepath.Base(path), "bad") {
				return errors.New("unreadable")
			}
			return nil
		},
	}
	pass := func(opts Options, indexed, failed, upToDate, waiting int, want string) {
		t.Helper()
		seen = nil
		rep, err := ix.IndexProfile(ctx, db, "default", opts)
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(seen)
		if got := strings.Join(seen, " "); got != want || rep.Indexed != indexed || rep.Failed != failed || rep.UpToDate != upToDate || rep.Waiting != waiting {
			t.Fatalf("%+v: ingested %q, report %+v", opts, got, rep)
		}
	}
	pass(Options{RetryFailed: true}, 0, 0, 0, 0, "")
	pass(Options{Documents: true}, 1, 1, 0, 0, "a.md bad.md")
	pass(Options{Documents: true}, 0, 0, 1, 1, "")
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("changed text"), 0o600); err != nil {
		t.Fatal(err)
	}
	pass(Options{Documents: true, RetryFailed: true}, 1, 1, 0, 0, "a.md bad.md")
}
