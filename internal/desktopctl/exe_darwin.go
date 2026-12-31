package desktopctl

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/unix"
)

// exeOf asks the kernel which file a process runs (libproc's proc_pidpath).
func exeOf(pid int) (string, error) {
	const callPIDInfo, pidPathInfo = 2, 11
	buf := make([]byte, 4096)
	_, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, callPIDInfo, uintptr(pid), pidPathInfo, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 {
		return "", errno
	}
	path, _, _ := bytes.Cut(buf, []byte{0})
	return string(path), nil
}
