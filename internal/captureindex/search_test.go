package captureindex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/doctags"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/vault"
)

// Search names the document each passage comes from, a capture's by any of
// its files, and narrows by limit, source and tag.
func TestSearchNamesDocumentsAndFilters(t *testing.T) {
	fake, err := filepath.Abs("../monomind/testdata/fake-monomind.sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(fake, filepath.Join(bin, "monomind")); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(monomind.EnvOverride, filepath.Join(bin, "monomind"))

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
	// The fake's passages: /fake/resume.txt (0.91) and a capture's /fake/inbox/cap/readable.md (0.95).
	if _, err := db.Exec(`INSERT INTO vault_documents (id, seq, path, filename, size_bytes, source, profile_id, created_at, url, capture_dir) VALUES
		('doc-001', 1, '/fake/resume.txt', 'resume.txt', 1, 'upload', 'default', datetime('now'), NULL, NULL),
		('doc-002', 2, '/fake/inbox/cap/page.mhtml', 'A page', 1, 'capture', 'default', datetime('now'), 'https://example.test/', '/fake/inbox/cap')`); err != nil {
		t.Fatal(err)
	}
	if _, err := doctags.Add(ctx, db, "default", "doc-001", "cv"); err != nil {
		t.Fatal(err)
	}

	ids := func(opts SearchOptions) string {
		t.Helper()
		hits, err := Search(ctx, db, "default", "systems", opts)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range hits {
			out = append(out, h.ID+":"+h.Source+":"+strings.Join(h.Tags, ","))
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		opts SearchOptions
		want string
	}{
		{SearchOptions{}, "doc-002:capture: doc-001:upload:cv"},
		{SearchOptions{Limit: 1}, "doc-002:capture:"},
		{SearchOptions{Source: SourceDocuments}, "doc-001:upload:cv"},
		{SearchOptions{Source: SourceCaptures}, "doc-002:capture:"},
		{SearchOptions{Tags: []string{"cv"}}, "doc-001:upload:cv"},
		{SearchOptions{Tags: []string{"none"}}, ""},
	} {
		if got := ids(c.opts); got != c.want {
			t.Errorf("%+v = %q, want %q", c.opts, got, c.want)
		}
	}
	if _, err := Search(ctx, db, "default", "x", SearchOptions{Source: "mail"}); err == nil {
		t.Error("an unknown source was accepted")
	}
}

// A document is read only as text from inside the profile's folders, and a
// capture's part in sections.
func TestReadDocumentTextAndCaptureParts(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	testhome.SetHome(t, home)
	root := filepath.Join(home, ".monoagent", "profiles", "default")
	capDir := filepath.Join(root, "inbox", "cap")
	if err := os.MkdirAll(capDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	inside := write(filepath.Join(root, "notes.md"), "héllo wörld")
	outside := write(filepath.Join(home, "private.txt"), "not a document")
	binary := write(filepath.Join(root, "a.pdf"), "%PDF\x00\x01")
	link := filepath.Join(root, "link.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	read := func(path string) (string, error) {
		return ReadDocumentText(ctx, nil, "default", vault.DocumentEntry{Path: path})
	}
	if got, err := read(inside); err != nil || got != "héllo wörld" {
		t.Fatalf("inside: %q %v", got, err)
	}
	for _, path := range []string{outside, link} {
		if got, err := read(path); err == nil {
			t.Fatalf("read %s: %q", path, got)
		}
	}
	if _, err := read(binary); err == nil || !strings.Contains(err.Error(), ErrNotText.Error()) {
		t.Fatalf("binary: %v", err)
	}

	write(filepath.Join(capDir, "meta.json"), `{"title":"T","url":"https://example.test/","wordCount":2}`)
	write(filepath.Join(capDir, "readable.md"), "héllo wörld")
	write(filepath.Join(capDir, "screenshot.png"), "png")
	if err := os.Symlink(outside, filepath.Join(capDir, "summary.md")); err != nil {
		t.Fatal(err)
	}
	p, err := ReadCapturePart(capDir, PartReadable, 2, 3)
	if err != nil || p.Text != "llo" || p.Total != 11 || p.NextOffset != 5 {
		t.Fatalf("a section: %+v %v", p.Section, err)
	}
	if p, err = ReadCapturePart(capDir, PartTranscript, 0, 0); err != nil || p.Text != "" {
		t.Fatalf("a missing part: %+v %v", p, err)
	}
	if _, err = ReadCapturePart(capDir, PartSummary, 0, 0); err == nil {
		t.Fatal("a part that links out of the capture was read")
	}
	if err := os.Remove(filepath.Join(capDir, "summary.md")); err != nil {
		t.Fatal(err)
	}
	if p, err = ReadCapturePart(capDir, PartMeta, 0, 0); err != nil || p.Parts[PartReadable] != 11 || len(p.Parts) != 1 || p.WordCount != 2 || p.ScreenshotPath == "" || p.Section != nil {
		t.Fatalf("meta: %+v %v", p, err)
	}
	if _, err := ReadCapturePart(capDir, "html", 0, 0); err == nil {
		t.Fatal("an unknown part was accepted")
	}
}
