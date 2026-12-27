// Package update is `monoagentcli update`: the CLI's self-update, the
// desktop app's update (--app) and the restart of a daemon left on the old
// version. Everything the command needs from the CLI around it comes in
// through Deps, so it can be tested in isolation.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/autostart"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/release"
	"github.com/monoes/mono-agent/internal/updatecheck"
	"github.com/spf13/cobra"
)

// SumsAssetName is the checksum manifest published with every
// release (see .github/workflows/release.yml "Flatten and checksum").
const SumsAssetName = updatecheck.SumsAssetName

// Deps is what the update command takes from the CLI around it.
type Deps struct {
	// JSONOutput reports the global --json flag; it is read when the command runs.
	JSONOutput func() bool
	// Version is this binary's version ("dev" for a build with none).
	Version func() string
	// ReleaseClient builds the signed-manifest client.
	ReleaseClient func() *release.Client
	// LatestReleaseURL is GitHub's latest-release endpoint (the legacy path).
	LatestReleaseURL string
	// InvalidInput builds the CLI's invalid-input error (exit code 3).
	InvalidInput func(format string, a ...interface{}) error
	// WriteJSON writes the --json result.
	WriteJSON func(w io.Writer, v any) error
	// StartDetached starts a process that outlives this one (update --app's relaunch).
	StartDetached func(name string, args ...string) error
	// Refusal says why this process is not the operator's own terminal ("" when it is):
	// the CLI's opgate.Refusal. Nil refuses (clicore.OperatorRefusal). Everything but
	// --check asks it.
	Refusal func() string

	// The daemon restart after an update (daemonAfterUpdate).

	// Heartbeat reads this home's daemon heartbeat; nil: daemonhb.Read.
	Heartbeat func() (daemonhb.Heartbeat, bool)
	// RestartBlockers reads the database the command is pointed at, opened without migrating it:
	// how many executions the daemon with this pid owns, which a restart ends, and whether the
	// settings saved with `api config` can be used. A database that cannot be read is err.
	RestartBlockers func(ctx context.Context, pid int) (inFlight int, settingsErr, err error)
	// Installer is the auto-start service manager.
	Installer func() autostart.Installer
	// Bridge reports the extension bridge that answers, and RestartBridge restarts its user service when it is still pid and
	// still owned by unit (bridge.go). Nil: the bridge is left alone.
	Bridge        func(ctx context.Context) (BridgeState, bool)
	RestartBridge func(ctx context.Context, unit string, pid int) error
	// Say, when set, is told a line before each restart and wait that can take long (set by the commands themselves).
	Say func(string)
	// LookPath finds a program on PATH; nil: exec.LookPath. ProbeVersion asks a CLI for its version in a scratch
	// environment; nil: it runs `<path> --json version` there (stale.go).
	// SelfPath is the path of the binary an update replaces; nil: where this process was started from.
	SelfPath     func() (string, error)
	LookPath     func(name string) (string, error)
	ProbeVersion func(ctx context.Context, path string) (string, error)
	// ServicePID is the pid of the process the registered service runs; nil: autostart.ServiceMainPID.
	ServicePID func(ctx context.Context, in autostart.Installer) (int, error)
	// VerifyWait and VerifyTick bound the wait for the restarted daemon's heartbeat; zero: 15s and 250ms.
	VerifyWait, VerifyTick time.Duration
}

// NewCommand is `monoagentcli update`.
func NewCommand(d Deps) *cobra.Command {
	var check, force bool
	var current, app string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update monoagentcli to the latest release",
		Long: "Downloads the latest release, verifies it against the release's SHA256SUMS.txt and replaces this binary.\n\n" +
			"--check only reports whether a newer release exists (nothing is downloaded). --current compares against another " +
			"version instead of this binary's — the desktop app asks about its own version this way.\n\n" +
			"--app updates the desktop app at that executable path, and the CLI bundled with it, instead of this binary: " +
			"every asset is verified against SHA256SUMS.txt and the files are swapped all-or-nothing. With --json, progress is " +
			"NDJSON on stderr ({\"kind\":\"line\",\"message\":…}) and the result is one JSON object on stdout.\n\n" +
			"A running daemon keeps the code it started with, so update restarts one that runs another version, through the " +
			"service manager it is registered with, unless a workflow execution or OpenAI-compatible API turn is in flight or the saved `api config` settings cannot be used: " +
			"it then says so and leaves the restart to `monoagentcli daemon restart`. On Windows, a Scheduled Task created by an older version " +
			"does not report its daemon PID, so update leaves the restart to `monoagentcli daemon restart` until `monoagentcli daemon install` is re-run. When the restart leaves no daemon running (and a " +
			"rollback did not bring one back), update exits 7; --check and --app exit 0 as before (--app --json carries the daemon outcome).\n\n" +
			"Everything but --check is the user's own: " + clicore.OperatorOnlyHelp,
		Example: `  monoagentcli update
  monoagentcli --json update --check
  monoagentcli --json update --check --current v0.72.0
  monoagentcli --json update --app /opt/MonoAgent/MonoAgent-linux-amd64 --current v0.72.0`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if check && app != "" {
				return d.InvalidInput("--check and --app are separate: check with --check, install with --app")
			}
			if check {
				return d.runCheck(cmd, current)
			}
			if why := clicore.OperatorRefusal(d.Refusal); why != "" {
				return clicore.OperatorOnly("update replaces the program and restarts the daemon, which only the user decides (--check is open): %s; run it yourself in your terminal or the app", why)
			}
			if app != "" {
				return d.runApp(cmd, app, current)
			}
			if current != "" {
				return d.InvalidInput("--current goes with --check or --app")
			}
			return d.run(cmd)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Only report whether a newer release exists; download nothing")
	cmd.Flags().StringVar(&current, "current", "", "Version to compare against (default: this binary's)")
	cmd.Flags().BoolVar(&force, "force", false, "Install a release older than the installed one (downgrade)")
	cmd.Flags().StringVar(&app, "app", "", "Update the desktop app at this executable path (and the CLI bundled with it) instead of this binary")
	return cmd
}

// Check is `update --check --json`.
type Check struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url"`
	Error           string `json:"error,omitempty"`
	Detail          string `json:"detail,omitempty"` // raw cause of an unreachable server
}

// runUpdateCheck reports the latest release. A release that cannot be
// fetched is a result (error field, exit 0) in --json mode — the caller is
// polling, not failing.
func (d Deps) runCheck(cmd *cobra.Command, current string) error {
	if current == "" {
		current = d.Version()
	}
	res := Check{CurrentVersion: current}
	force, _ := cmd.Flags().GetBool("force")
	release, err := FetchLatest(cmd.Context(), d.ReleaseClient(), d.LatestReleaseURL, force)
	if err != nil {
		if !d.JSONOutput() {
			return withDetail(cmd, err)
		}
		res.Error = err.Error()
		var ue *UnreachableError
		if errors.As(err, &ue) {
			res.Detail = ue.Err.Error()
		}
		return d.WriteJSON(cmd.OutOrStdout(), res)
	}
	res.LatestVersion = release.Tag
	res.ReleaseURL = release.URL
	res.UpdateAvailable = newerRelease(release.Tag, current)
	if d.JSONOutput() {
		return d.WriteJSON(cmd.OutOrStdout(), res)
	}
	out := cmd.OutOrStdout()
	switch {
	case res.UpdateAvailable:
		fmt.Fprintf(out, "Update available: %s → %s\n%s\n", current, release.Tag, release.URL)
	case IsDevVersion(current):
		fmt.Fprintf(out, "Latest release is %s (this is a dev build)\n", release.Tag)
	default:
		fmt.Fprintf(out, "Already on the latest version (%s)\n", current)
	}
	return nil
}

// IsDevVersion reports a build with no release version: "dev", or a git
// describe of a commit past a tag ("v0.72.0-3-gabc123").
func IsDevVersion(v string) bool {
	v = strings.TrimSpace(v)
	return v == "" || v == "dev" || strings.Contains(v, "-g")
}

// newerRelease reports whether latest is a newer release than current,
// comparing dotted numbers (v0.10.0 > v0.9.9). Dev builds never are.
func newerRelease(latest, current string) bool {
	if IsDevVersion(current) || latest == "" {
		return false
	}
	a := strings.Split(strings.TrimPrefix(strings.TrimSpace(latest), "v"), ".")
	b := strings.Split(strings.TrimPrefix(strings.TrimSpace(current), "v"), ".")
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := versionPart(a, i), versionPart(b, i)
		if x != y {
			return x > y
		}
	}
	return false
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	n := 0
	for _, r := range parts[i] {
		if r < '0' || r > '9' {
			break // "0-rc1" compares as 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func (d Deps) run(cmd *cobra.Command) error {
	// With --json the result is one document on stdout and every progress line goes to stderr.
	out := io.Writer(os.Stdout)
	if d.JSONOutput() {
		out = cmd.ErrOrStderr()
	}
	say := func(m string) { fmt.Fprintln(out, m) }
	d.Say = say
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	v := d.Version()
	if IsDevVersion(v) {
		say("Running a dev build (no embedded version) — skipping update check.")
		return d.updateResult(cmd, AppResult{Success: true, UpToDate: true})
	}
	say("Checking for updates...")
	force, _ := cmd.Flags().GetBool("force")

	info, err := FetchLatest(ctx, d.ReleaseClient(), d.LatestReleaseURL, force)
	if err != nil {
		return withDetail(cmd, err)
	}

	latest := strings.TrimPrefix(info.Tag, "v")
	current := strings.TrimPrefix(v, "v")

	if latest == current {
		say(fmt.Sprintf("Already on latest version (%s)", v))
		d.printStale(out, d.staleCLIs(ctx, info.Tag, d.selfSkip(selfPathOrEmpty()), nil))
		res := AppResult{Success: true, UpToDate: true}
		// A daemon started before this binary was installed still runs the old code.
		if du := d.daemonAfterUpdate(ctx, v); du != nil {
			say(du.Message)
			res.Daemon = du
		}
		if bu := d.bridgeAfterUpdate(ctx, v, ""); bu != nil {
			say(bu.Message)
			res.Bridge = bu
		}
		return d.updateResult(cmd, res)
	}
	if err := release.CheckDowngrade(info.Tag, v, force); err != nil {
		return fmt.Errorf("%w; the installed binary was kept", err)
	}
	say(fmt.Sprintf("Update available: %s → %s", v, info.Tag))

	assetName := updateAssetName()
	selfBinary := selfBinaryPath
	if d.SelfPath != nil {
		selfBinary = d.SelfPath
	}
	selfPath, err := selfBinary()
	if err != nil {
		return fmt.Errorf("locate binary: %w", err)
	}
	// Found through a link (~/.local/bin/monoagentcli -> .../share/monoagentcli), the file behind it is what is replaced and
	// the link stays; replacing the link itself with a file would leave the real binary old.
	real, rerr := filepath.EvalSymlinks(selfPath)
	switch {
	case rerr == nil:
		selfPath = real
	case isLink(selfPath):
		return fmt.Errorf("the link %s cannot be followed (%v); the installed binary was kept", selfPath, rerr)
	}

	// Before the download: a directory that cannot be written fails the install after the whole binary is fetched.
	if err := checkInstallDirWritable(selfPath); err != nil {
		return err
	}

	var data []byte
	if info.Manifest != nil {
		// Signed path: the manifest signature already passed; the download
		// must match its size and sha256 before anything is replaced.
		a, err := info.Manifest.Asset(assetName, runtime.GOOS, runtime.GOARCH, "cli")
		if err != nil {
			return err
		}
		say(fmt.Sprintf("Downloading %s...", assetName))
		if data, err = d.ReleaseClient().Download(ctx, a); err != nil {
			return fmt.Errorf("%w; the installed binary was kept", err)
		}
		say(fmt.Sprintf("Signature and checksum verified: %s SHA256 %s", assetName, a.SHA256))
	} else {
		if data, err = legacyDownload(info.Legacy, assetName); err != nil {
			return err
		}
	}

	// The new binary must run and say the released version before it takes this one's place, and this one is kept until the
	// daemon restart below has shown the new one works: if the daemon service starts this very file, a new version that
	// cannot start is put back like any other.
	undoSelf, err := installBinaryKeep(data, selfPath, d.newBinaryRuns(ctx, info.Tag))
	if err != nil {
		return err
	}
	self := StaleCLI{Path: selfPath, Role: "self", Version: v, Action: "updated", undo: undoSelf}
	if exe, ok := d.daemonExe(ctx); ok && realPath(exe) == realPath(selfPath) {
		self.runsDaemon = true
	}

	say(fmt.Sprintf("Updated to %s", info.Tag))
	// Other mono-agent CLIs (the one a daemon service starts, the one on PATH) are still old: the daemon's own is replaced
	// from the verified asset, so that the restart below starts the new code; the rest is reported with its command.
	stale := d.staleCLIs(cmd.Context(), info.Tag, d.selfSkip(selfPath), data)
	d.printStale(out, stale)
	entries := append([]StaleCLI{self}, stale...)
	du := d.daemonNotReplaced(cmd.Context(), info.Tag, entries, d.selfSkip(selfPath))
	if du == nil {
		du = d.settleDaemon(cmd.Context(), entries, d.daemonAfterUpdate(cmd.Context(), info.Tag))
	}
	// the bridge is restarted after the daemon's outcome is settled: a daemon that was rolled back, or whose restart is not
	// resolved, means the new binary is in doubt, and the bridge is not restarted onto it
	bu := d.bridgeAfterUpdate(cmd.Context(), info.Tag, bridgeSkipReason(du))
	d.settleBridge(entries, bu)
	if du != nil {
		say(du.Message)
	}
	if bu != nil {
		say(bu.Message)
	}
	if du.Down() {
		return &clicore.Error{Code: ExitDaemonDown, Msg: "the update is installed but the daemon is down; " + daemonDown}
	}
	return d.updateResult(cmd, AppResult{Success: true, NewVersion: info.Tag, Daemon: du, Bridge: bu, StaleCLIs: stale})
}

// updateResult is the one JSON document of a plain `update --json`; without --json the progress lines said it all.
func (d Deps) updateResult(cmd *cobra.Command, res AppResult) error {
	if !d.JSONOutput() {
		return nil
	}
	return d.WriteJSON(cmd.OutOrStdout(), res)
}

// ExitDaemonDown is the exit code of `update` when the update left no daemon running (see DaemonUpdate.Down).
const ExitDaemonDown = 7

// legacyDownload is the pre-manifest path: the GitHub release's asset checked
// against the release's SHA256SUMS.txt.
func legacyDownload(rel *LatestRelease, assetName string) ([]byte, error) {
	var downloadURL string
	for _, a := range rel.Assets {
		if a.Name == assetName {
			downloadURL = a.BrowserDownloadURL
			break
		}
	}
	if downloadURL == "" {
		names := make([]string, 0, len(rel.Assets))
		for _, a := range rel.Assets {
			names = append(names, a.Name)
		}
		available := "(none)"
		if len(names) > 0 {
			available = strings.Join(names, ", ")
		}
		// Hard error, no architecture fallback: silently downloading an
		// amd64 binary onto an arm64 host bricks the update.
		return nil, fmt.Errorf("no binary for %s/%s in release %s (wanted %s); available assets: %s",
			runtime.GOOS, runtime.GOARCH, rel.TagName, assetName, available)
	}

	// Pre-flight: the release must publish a checksum manifest, otherwise
	// the downloaded binary cannot be verified. Hard-fail like install.sh —
	// never silently skip integrity verification.
	sumsURL := ""
	for _, a := range rel.Assets {
		if a.Name == SumsAssetName {
			sumsURL = a.BrowserDownloadURL
			break
		}
	}
	if sumsURL == "" {
		return nil, fmt.Errorf("release %s has no %s asset — cannot verify download integrity, refusing to update", rel.TagName, SumsAssetName)
	}

	fmt.Printf("Downloading %s...\n", assetName)
	data, err := getCapped(downloadURL, maxBinaryBytes)
	if err != nil {
		return nil, err
	}
	sumsData, err := getCapped(sumsURL, maxSmallBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", SumsAssetName, err)
	}
	if err := verifyReleaseDigest(data, sumsData, assetName); err != nil {
		return nil, err
	}
	fmt.Printf("Checksum verified: %s SHA256 %s\n", assetName, sha256Hex(data))
	return data, nil
}

// LatestRelease is the part of GitHub's latest-release payload we use.
type LatestRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// ReleasesRepo is the public repository the release assets are published to
// (owner/name); every release URL of the CLI is built from it. It is not the
// repository the code is built in (which may be private), and it must equal
// internal/release.ReleasesRepo.
const ReleasesRepo = "monoes/mono-agent"

// LatestReleaseURL is GitHub's latest-release endpoint.
const LatestReleaseURL = "https://api.github.com/repos/" + ReleasesRepo + "/releases/latest"

// FetchLatestRelease asks GitHub (url: its latest-release endpoint) for mono-agent's latest release.
func FetchLatestRelease(ctx context.Context, url string) (*LatestRelease, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := apiClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxSmallBytes))
		return nil, fmt.Errorf("GitHub API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var release LatestRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSmallBytes)).Decode(&release); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return &release, nil
}

// The checksum helpers live in internal/updatecheck, shared with the
// desktop app's updater (wails-app/updater.go).
var (
	sha256Hex           = updatecheck.SHA256Hex
	verifyReleaseDigest = updatecheck.VerifyReleaseDigest
)

// updateAssetName returns the release asset name for the running
// platform: monoagentcli-<GOOS>-<GOARCH> (plus ".exe" on windows) —
// uniform across platforms, with no implicit amd64 fallback.
func updateAssetName() string {
	return updateAssetNameFor(runtime.GOOS, runtime.GOARCH)
}

func updateAssetNameFor(goos, goarch string) string {
	name := "monoagentcli-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// isLink says whether p is itself a symbolic link.
func isLink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func selfPathOrEmpty() string {
	p, _ := selfBinaryPath()
	return p
}

// selfSkip is the paths an update of this binary has just dealt with: this binary, as it is reached and as it really is.
func (d Deps) selfSkip(self string) []string {
	skip := []string{self}
	if exe, err := os.Executable(); err == nil {
		skip = append(skip, exe)
	}
	return skip
}

func (d Deps) printStale(w io.Writer, list []StaleCLI) {
	for _, s := range list {
		fmt.Fprintln(w, s.Message)
	}
}

func (d Deps) say(m string) {
	if d.Say != nil {
		d.Say(m)
	}
}

func selfBinaryPath() (string, error) {
	// The running executable is the binary an update must replace; argv[0] (resolved through PATH) is only the fallback,
	// since it can name another file than the one running.
	if exe, err := os.Executable(); err == nil {
		if _, err := os.Stat(exe); err == nil {
			return exe, nil
		}
	}
	arg0 := os.Args[0]
	if p, err := exec.LookPath(arg0); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs, nil
		}
	}
	if abs, err := filepath.Abs(arg0); err == nil {
		if _, err := os.Stat(abs); err == nil {
			return abs, nil
		}
	}
	return "", fmt.Errorf("cannot locate own binary (argv[0]=%s)", arg0)
}
