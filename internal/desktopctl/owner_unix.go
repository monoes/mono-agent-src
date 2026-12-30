//go:build !windows

package desktopctl

import (
	"io/fs"
	"syscall"
)

func ownedBy(fi fs.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}
