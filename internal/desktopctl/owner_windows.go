//go:build windows

package desktopctl

import "io/fs"

// Windows ownership is not checked yet: no rules file is trusted there.
func ownedBy(fs.FileInfo, int) bool { return false }
