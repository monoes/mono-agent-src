// Package setup assembles the desktop helper app in a staging directory. It
// never runs sudo: for the root-owned install it gives the commands.
package setup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/agentdesktop"
)

const releaseBase = "https://github.com/vercel-labs/agent-desktop/releases/download/v" + agentdesktop.Version + "/"

// Options of a setup.
type Options struct {
	Staging string
	Dev     bool
	// HelperBinary is a prebuilt helper; else it is built from Source.
	HelperBinary, Source string
	// Tarball is a driver release already downloaded; else it is fetched. Its
	// digest is checked either way.
	Tarball string
	// Allow lists apps to put in a new rules file.
	Allow []string
	// Full lists apps whose actions are never asked about.
	Full     []string
	Platform string // GOOS/GOARCH
}

// Result says what was built and what is left to do.
type Result struct {
	App   string   `json:"app"`
	Rules string   `json:"rules"`
	Steps []string `json:"steps"`
}

//go:embed AppIcon.icns
var appIcon []byte

// The driver the helper carries is Apache-2.0: its license travels with it.
//
//go:embed LICENSE-agent-desktop
var driverLicense []byte

// Build assembles the signed bundle and the rules file under o.Staging.
func Build(ctx context.Context, o Options) (*Result, error) {
	pin, ok := agentdesktop.Pins[o.Platform]
	if !ok || len(pin.Files) == 0 {
		return nil, errors.New(desktopctl.Unsupported)
	}
	if !strings.HasPrefix(o.Platform, "darwin/") {
		return buildDir(ctx, o, pin)
	}
	name := desktopctl.HelperName + ".app"
	if o.Dev {
		name = filepath.Base(desktopctl.DevApp(""))
	}
	app := filepath.Join(o.Staging, name)
	macos, resources := filepath.Join(app, "Contents", "MacOS"), filepath.Join(app, "Contents", "Resources")
	for _, d := range []string{macos, resources} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if err := helperBinary(ctx, o, filepath.Join(macos, desktopctl.HelperExe)); err != nil {
		return nil, err
	}
	if err := fetchDriver(ctx, o, pin, resources); err != nil {
		return nil, err
	}
	// The icon is what the user picks out, and drags, in the permission lists.
	if err := os.WriteFile(filepath.Join(resources, "AppIcon.icns"), appIcon, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(resources, "LICENSE-agent-desktop"), driverLicense, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(infoPlist(o.Dev)), 0o644); err != nil {
		return nil, err
	}
	id := desktopctl.HelperBundleID
	if o.Dev {
		id += ".dev"
	}
	args := []string{"--force", "--sign", "-", "--identifier", id}
	if !o.Dev {
		// No DYLD_ injection into the app that holds the permissions.
		args = append(args, "--options", "runtime")
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", append(args, app)...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("codesign: %w: %s", err, out)
	}
	rules := filepath.Join(o.Staging, "rules.json")
	if err := writeRules(rules, o.Allow, o.Full); err != nil {
		return nil, err
	}
	res := &Result{App: app, Rules: rules}
	if !o.Dev {
		res.Steps = InstallCommands(app, rules)
	}
	return res, nil
}

// fetchDriver puts the pinned driver files in dir.
func fetchDriver(ctx context.Context, o Options, pin agentdesktop.Pin, dir string) error {
	tarball := o.Tarball
	if tarball == "" {
		tarball = filepath.Join(o.Staging, "agent-desktop-"+pin.Target+".tar.gz")
		if err := download(ctx, releaseBase+"agent-desktop-v"+agentdesktop.Version+"-"+pin.Target+".tar.gz", tarball); err != nil {
			return err
		}
	}
	return Extract(tarball, pin, dir)
}

// InstallCommands are what the user runs for the root-owned install.
func InstallCommands(app, rules string) []string {
	dst, dir := shellQuote(desktopctl.SystemApp), shellQuote(filepath.Dir(desktopctl.SystemRules))
	return []string{
		"sudo ditto " + shellQuote(app) + " " + dst,
		"sudo chown -R root:wheel " + dst,
		"sudo chmod -R go-w " + dst,
		"sudo install -d -o root -g wheel -m 755 " + dir,
		"sudo install -o root -g wheel -m 644 " + shellQuote(rules) + " " + shellQuote(desktopctl.SystemRules),
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func writeRules(path string, allow, full []string) error {
	r := desktopctl.Rules{Version: 1, Apps: []desktopctl.AppRule{}}
	for _, a := range allow {
		if a = strings.TrimSpace(a); a != "" {
			r.Apps = append(r.Apps, desktopctl.AppRule{Name: a, Access: desktopctl.AccessUse})
		}
	}
	for _, a := range full {
		if a = strings.TrimSpace(a); a != "" {
			// First, so it wins over a plain listing of the same app.
			r.Apps = append([]desktopctl.AppRule{{Name: a, Access: desktopctl.AccessFull}}, r.Apps...)
		}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func helperBinary(ctx context.Context, o Options, dst string) error {
	if o.HelperBinary != "" {
		b, err := os.ReadFile(o.HelperBinary)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o755)
	}
	src := o.Source
	if src == "" {
		src = "."
	}
	if _, err := os.Stat(filepath.Join(src, "cmd", "monoagent-desktop-helper")); err != nil {
		return errors.New("the helper is built from the mono-agent source: run this in a checkout, or pass --source <dir> or --helper-binary <file>")
	}
	// No version control stamp: the same sources must give the same bytes, or
	// every release would look like a new helper and drop the grants.
	mode := "release"
	if o.Dev {
		mode = "dev"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -X main.mode="+mode, "-o", dst, "./cmd/monoagent-desktop-helper")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if goos, goarch, ok := strings.Cut(o.Platform, "/"); ok {
		cmd.Env = append(cmd.Env, "GOOS="+goos, "GOARCH="+goarch)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building the helper: %w: %s", err, out)
	}
	return nil
}

func download(ctx context.Context, url, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading the driver: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading the driver: %s", res.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(res.Body, 100<<20))
	return errors.Join(err, f.Close())
}

// Extract checks the tarball's digest and takes the pinned files out of it,
// checking each.
func Extract(tarball string, pin agentdesktop.Pin, dir string) error {
	b, err := os.ReadFile(tarball)
	if err != nil {
		return err
	}
	if s := sha256.Sum256(b); hex.EncodeToString(s[:]) != pin.Tarball {
		return errors.New("the driver download does not match its pinned SHA-256; nothing was taken from it")
	}
	gz, err := gzip.NewReader(strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(h.Name, "./")
		if _, wanted := pin.Files[name]; !wanted || h.Typeflag != tar.TypeReg {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(tr, 100<<20))
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return agentdesktop.Verify(dir, pin.Files)
}

func infoPlist(dev bool) string {
	name, id := desktopctl.HelperName, desktopctl.HelperBundleID
	if dev {
		name, id = name+" (dev)", id+".dev"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>` + name + `</string>
<key>CFBundleDisplayName</key><string>` + name + `</string>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleExecutable</key><string>` + desktopctl.HelperExe + `</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>1.0</string>
<key>CFBundleVersion</key><string>1</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>LSUIElement</key><true/>
<key>NSScreenCaptureUsageDescription</key><string>Agents you allow can look at the windows of the apps you allow.</string>
</dict></plist>
`
}
