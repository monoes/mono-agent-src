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
	if err := writeRules(path, []string{"Notes", " "}, nil); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	r, err := desktopctl.ParseRules(b)
	if err != nil || r.Access(desktopctl.App{Name: "notes"}) != desktopctl.AccessUse {
		t.Fatal(r, err)
	}
}

func TestALinuxFolderHoldsTheHelperAndThePinnedDriver(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "agent-desktop", Mode: 0o755, Size: 6, Typeflag: tar.TypeReg})
	tw.Write([]byte("driver"))
	tw.Close()
	gz.Close()
	dir := t.TempDir()
	tarball, helper := filepath.Join(dir, "d.tar.gz"), filepath.Join(dir, "helper")
	os.WriteFile(tarball, buf.Bytes(), 0o600)
	os.WriteFile(helper, []byte("helper"), 0o700)
	pin := agentdesktop.Pin{Tarball: sum(buf.Bytes()), Files: map[string]string{"agent-desktop": sum([]byte("driver"))}}
	o := Options{Staging: filepath.Join(dir, "staging"), Platform: "linux/amd64", Tarball: tarball, HelperBinary: helper}
	res, err := buildDir(t.Context(), o, pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := agentdesktop.Verify(res.App, pin.Files); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(res.Steps, "\n"); !strings.Contains(all, "-o root -g root") || !strings.Contains(all, "/etc/monoagent/desktop/rules.json") {
		t.Fatal(all)
	}
	o.Platform = "windows/amd64"
	if _, err := buildDir(t.Context(), o, pin); err == nil {
		t.Fatal("a release install on Windows cannot be trusted yet")
	}
}

func TestEveryPinnedPlatformHasFileDigests(t *testing.T) {
	for platform, pin := range agentdesktop.Pins {
		if len(pin.Tarball) != 64 || len(pin.Files) == 0 {
			t.Errorf("%s: %+v", platform, pin)
		}
		for name, digest := range pin.Files {
			if len(digest) != 64 {
				t.Errorf("%s %s: %q", platform, name, digest)
			}
		}
	}
}

func TestTheHelperHasAnIcon(t *testing.T) {
	if !strings.Contains(infoPlist(true), "<key>CFBundleIconFile</key><string>AppIcon</string>") || !bytes.HasPrefix(appIcon, []byte("icns")) {
		t.Fatal("no icon")
	}
}
