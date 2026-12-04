package update

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/monoes/mono-agent/internal/release"

	"github.com/monoes/mono-agent/internal/testhome"
)

// Tests never touch the real ~/.monoagent.
// The fixtures here serve the GitHub-API (legacy) path; shipped builds have it
// off (release.AllowLegacyGitHubUpdates), so the tests opt in.
func TestMain(m *testing.M) {
	release.AllowLegacyGitHubUpdates = true
	// On macOS the temp folder lies under a symlink (/var -> /private/var). The update resolves the binaries it finds
	// (realPath), so a fake keyed by a test's unresolved path would never be asked: the tests get the real temp folder.
	if runtime.GOOS == "darwin" {
		if real, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
			_ = os.Setenv("TMPDIR", real)
		}
	}
	testhome.Main(m)
}
