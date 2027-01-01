//go:build !windows

package main

import (
	"os"
	"syscall"
)

func rootOwned(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
