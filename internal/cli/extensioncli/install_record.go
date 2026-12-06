package extensioncli

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/extension"
)

// installRecord is what `extension install` last unpacked from the extension
// built into the CLI: the digest of the files it wrote (extensionDigest) and
// their version. It lives beside the folder, not in it, so it is no part of
// the extension and of its digest. A folder whose digest still matches holds
// exactly what MonoAgent unpacked, so an update loses nothing the user made
// (extensionInfo.Updatable). --zip removes it: that copy is the user's own.
type installRecord struct {
	Digest  string `json:"digest"`
	Version string `json:"version"`
}

// installRecordPath is the record of the folder dir.
func installRecordPath(dir string) string {
	return filepath.Join(filepath.Dir(dir), filepath.Base(dir)+".install.json")
}

// recordBundledInstall notes that dir now holds the bundled extension. Best
// effort: without it the next update asks the user first, as before.
func recordBundledInstall(dir string) {
	digest, err := extensionDigest(bundledExtension)
	if err != nil {
		return
	}
	b, _ := json.Marshal(installRecord{Digest: digest, Version: manifestVersion(bundledExtension)})
	_ = os.WriteFile(installRecordPath(dir), b, 0o644)
}

// forgetInstall removes dir's record: what is there now is not the bundled
// extension.
func forgetInstall(dir string) error {
	if err := os.Remove(installRecordPath(dir)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// updatable reports whether info's copy, whose files digest to got, is an
// older bundled copy nobody changed: dir's record names exactly those files,
// and the bundled extension is a newer version.
func updatable(dir string, info extensionInfo, got string) bool {
	if !info.Installed || info.Current || info.Version == "" || got == "" {
		return false
	}
	raw, err := os.ReadFile(installRecordPath(dir))
	if err != nil {
		return false
	}
	var rec installRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Digest != got || rec.Version != info.Version {
		return false
	}
	want := manifestVersion(bundledExtension)
	return want != "" && extension.VersionOlder(info.Version, want)
}
