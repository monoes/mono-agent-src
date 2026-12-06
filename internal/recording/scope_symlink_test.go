package recording

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/capture"
	"github.com/monoes/mono-agent/internal/testhome"
)

// Where the home folder's path goes through a symlink, ResolveDraftDir returns the draft's real path, and that path passed back
// in (as the extension's record.save and record.verify pass it to DraftProfile) still resolves, so the draft's profile is read.
// Revert proof: with the lexical check against the unresolved drafts folder only, the second lookup is refused and the profile
// is "".
func TestAResolvedDraftPathResolvesAgainBehindASymlinkedHome(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real-home")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "home-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	testhome.SetHome(t, link)
	drafts, err := DraftsDir()
	if err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(drafts, "rec-1")
	if err := os.MkdirAll(draft, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := `{"source":"` + SourceRecording + `","url":"https://example.com/","profile":"p-work"}`
	if err := os.WriteFile(filepath.Join(draft, capture.MetaFile), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := ResolveDraftDir("rec-1")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ResolveDraftDir(dir); err != nil || again != dir {
		t.Fatalf("the resolved path %s resolved again to %q, %v", dir, again, err)
	}
	if p := DraftProfile(dir); p != "p-work" {
		t.Fatalf("DraftProfile(%s) = %q, want p-work", dir, p)
	}
	// still refused: a path outside the drafts folder, by either name
	for _, out := range []string{filepath.Join(real, "elsewhere"), filepath.Join(link, "elsewhere")} {
		if err := os.MkdirAll(out, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := ResolveDraftDir(out); err == nil {
			t.Fatalf("a folder outside the drafts folder was accepted: %s", out)
		}
	}
}
