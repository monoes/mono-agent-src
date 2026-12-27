package gemini

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/browser"
	"github.com/monoes/mono-agent/internal/fsconfine"
)

// TestUploadImage_RefusesFilesOutsideOrgWorkdir: the reference image is a
// local file handed to a web page, so in a run a role's grant started it may
// only come from the role's workdir (C-46). The refusal comes before the
// page is used (this page has no browser behind it).
func TestUploadImage_RefusesFilesOutsideOrgWorkdir(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "secret.png")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := fsconfine.WithRoot(context.Background(), root)
	var page browser.PageInterface = browser.NewRodPage(nil)
	for _, p := range []string{outside, "../secret.png"} {
		_, err := (&GeminiBot{}).methodUploadImage(ctx, page, p)
		if !errors.Is(err, fsconfine.ErrOutsideWorkdir) {
			t.Errorf("%q: err = %v, want ErrOutsideWorkdir", p, err)
		}
	}
}

func TestDownloadImages_ConfinedToOrgWorkdir(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	root := filepath.Join(base, "work")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := fsconfine.WithRoot(context.Background(), root)

	// Default downloadDir in a confined run lands inside <root>/downloads/gemini.
	got, err := resolveDownloadDir(ctx, "")
	if err != nil {
		t.Fatalf("resolveDownloadDir default: %v", err)
	}
	want := filepath.Join(root, "downloads", "gemini")
	if got != want {
		t.Fatalf("resolveDownloadDir default = %q, want %q", got, want)
	}

	var page browser.PageInterface = browser.NewRodPage(nil)
	for _, p := range []string{outside, "../outside", "~/.ssh"} {
		if _, err := (&GeminiBot{}).methodDownloadImages(ctx, page, []string{"data:image/png;base64,AA=="}, p); !errors.Is(err, fsconfine.ErrOutsideWorkdir) {
			t.Errorf("methodDownloadImages(%q): err = %v, want ErrOutsideWorkdir", p, err)
		}
		if _, err := (&GeminiBot{}).methodExtractAndDownloadImages(ctx, page, p); !errors.Is(err, fsconfine.ErrOutsideWorkdir) {
			t.Errorf("methodExtractAndDownloadImages(%q): err = %v, want ErrOutsideWorkdir", p, err)
		}
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("outside dir was created despite confinement")
	}
}
