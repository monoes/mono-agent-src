package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/agentdesktop"
)

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestExtractTakesOnlyPinnedFilesAndChecksThem(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"./agent-desktop": "driver", "../evil": "x"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	dir := t.TempDir()
	tarball := filepath.Join(dir, "d.tar.gz")
	os.WriteFile(tarball, buf.Bytes(), 0o600)
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o700)
	pin := agentdesktop.Pin{Tarball: sum(buf.Bytes()), Files: map[string]string{"agent-desktop": sum([]byte("driver"))}}
	if err := Extract(tarball, pin, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
		t.Fatal("wrote outside the folder")
	}
	pin.Tarball = sum([]byte("other"))
	if err := Extract(tarball, pin, out); err == nil {
		t.Fatal("want a digest mismatch")
	}
}

func TestInstallCommandsAreRootOwned(t *testing.T) {
	all := strings.Join(InstallCommands("/tmp/it's.app", "/tmp/rules.json"), "\n")
	for _, want := range []string{"chown -R root:wheel", desktopctl.SystemApp, desktopctl.SystemRules, `'/tmp/it'\''s.app'`} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
}

func TestTheRulesItWritesAreValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	if err := writeRules(path, []string{"Notes", " "}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	r, err := desktopctl.ParseRules(b)
	if err != nil || r.Access(desktopctl.App{Name: "notes"}) != desktopctl.AccessUse {
		t.Fatal(r, err)
	}
}
