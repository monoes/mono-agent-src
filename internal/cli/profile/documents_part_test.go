package profile

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

// `documents capture --part` reads one section of a capture without the
// screenshot; the whole view stays what the app reads.
func TestDocumentsCaptureParts(t *testing.T) {
	dbPath := newProfileDocsCLITestDB(t)
	dir := writeCapture(t, map[string]string{
		"meta.json":      `{"title":"T","url":"https://example.test/"}`,
		"readable.md":    "0123456789",
		"screenshot.png": "\x89PNG fake",
	})
	db, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO vault_documents (id, seq, filename, path, size_bytes, source, profile_id, url, capture_dir, created_at)
		VALUES ('cap-1', 1, 'T', ?, 1, 'capture', 'default', 'https://example.test/', ?, datetime('now'))`, dir+"/readable.md", dir); err != nil {
		t.Fatal(err)
	}
	db.DB.Close()

	whole, err := runProfileCmd(t, dbPath, "documents", "capture", "cap-1")
	if err != nil || !strings.Contains(whole, "data:image/png;base64,") {
		t.Fatalf("the whole view: %.200s %v", whole, err)
	}
	part, err := runProfileCmd(t, dbPath, "documents", "capture", "cap-1", "--offset", "2", "--limit", "3")
	if err != nil || !strings.Contains(part, `"text":"234"`) || !strings.Contains(part, `"next_offset":5`) || strings.Contains(part, "base64") {
		t.Fatalf("a section: %s %v", part, err)
	}
	shot, err := runProfileCmd(t, dbPath, "documents", "capture", "cap-1", "--part", "screenshot")
	if err != nil || !strings.Contains(shot, "screenshot.png") || strings.Contains(shot, "base64") {
		t.Fatalf("the screenshot's path: %s %v", shot, err)
	}
	if _, err := runProfileCmd(t, dbPath, "documents", "capture", "cap-1", "--part", "html"); err == nil {
		t.Fatal("an unknown part was accepted")
	}
}
