package verifier

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// searchPath is where a criterion's program is looked up: the fixed system path, then (a machine checker) the app's PATH.
func (k *Checker) searchPath() string {
	if k.programPath == "" {
		return finish.SystemPath
	}
	return finish.SystemPath + string(os.PathListSeparator) + k.programPath
}

// absoluteFolders keeps the absolute, clean entries of a PATH: a relative one (".", "bin") would be looked up in a folder that
// depends on where the app was started.
func absoluteFolders(path string) string {
	var keep []string
	for _, d := range filepath.SplitList(path) {
		if filepath.IsAbs(d) && filepath.Clean(d) == d && !strings.ContainsRune(d, 0) {
			keep = append(keep, d)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

// lookProgram is the first executable regular file called name in path's folders, or "" (as programOutside looks).
func lookProgram(name, path string) string {
	for _, d := range filepath.SplitList(path) {
		c := filepath.Join(d, name)
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}
